package manifest

import (
	"reflect"
	"testing"
)

const valid = `
id: my-web
runtime: native
install: ["pkg install -y nodejs", "npm ci"]
start: "node server.js"
port: 8080
health: /health
data: ["./data"]
join: "http://{host_ip}:8080"
`

func codes(issues []Issue) []string {
	out := []string{}
	for _, i := range issues {
		out = append(out, i.Code)
	}
	return out
}

func TestValidManifest(t *testing.T) {
	m, err := Parse(valid)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Check(); len(got) != 0 {
		t.Fatalf("unexpected issues: %v", got)
	}
	if m.Name != "my-web" {
		t.Fatalf("the name should default to the id, got %q", m.Name)
	}
}

func TestParseRejects(t *testing.T) {
	for name, text := range map[string]string{
		"empty": "", "unknown key": "id: a\nstrat: x\n", "two documents": valid + "---\nid: b\n", "wrong type": "port: many\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestCheck(t *testing.T) {
	base := Manifest{ID: "a", Runtime: "native", Start: "x", Port: 8080, Health: "/"}
	tests := map[string]struct {
		change func(*Manifest)
		want   []string
	}{
		"bad id":        {func(m *Manifest) { m.ID = "../x" }, []string{"id"}},
		"no start":      {func(m *Manifest) { m.Start = " " }, []string{"start"}},
		"no port":       {func(m *Manifest) { m.Port = 0 }, []string{"port"}},
		"low port":      {func(m *Manifest) { m.Port = 443 }, []string{"port_low"}},
		"agent port":    {func(m *Manifest) { m.Port = AgentPort }, []string{"port_reserved"}},
		"other runtime": {func(m *Manifest) { m.Runtime = "docker" }, []string{"runtime"}},
		"no health":     {func(m *Manifest) { m.Health = "" }, []string{"no_health"}},
		"relative dir":  {func(m *Manifest) { m.Dir = "../up" }, []string{"dir"}},
		"bad variable":  {func(m *Manifest) { m.Env = map[string]string{"A=B": "c"} }, []string{"env"}},
		"blocked first": {func(m *Manifest) { m.Health = ""; m.Start = "" }, []string{"start", "no_health"}},
	}
	for name, tt := range tests {
		m := base
		tt.change(&m)
		if got := codes(m.Check()); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %v, want %v", name, got, tt.want)
		}
	}
}

func TestSecrets(t *testing.T) {
	m := Manifest{Env: map[string]string{"DB_PASSWORD": "hunter22", "API_TOKEN": "hunter22-long", "MODE": "public", "KEY": "abc"}}
	if got := m.Secrets(); !reflect.DeepEqual(got, []string{"hunter22-long", "hunter22"}) {
		t.Fatalf("got %v", got)
	}
}
