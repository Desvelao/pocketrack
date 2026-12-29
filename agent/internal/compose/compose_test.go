package compose

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"agent/internal/images"
	"agent/internal/manifest"
)

func demo() images.Image {
	return images.Image{ID: strings.Repeat("a", 64), Config: &images.Config{User: "node", Entrypoint: []string{"docker-entrypoint.sh"},
		Cmd: []string{"node", "dist-server/main.js"}, Volumes: map[string]struct{}{"/data": {}},
		ExposedPorts: map[string]struct{}{"8080/tcp": {}, "8081/tcp": {}}}}
}

func load(t *testing.T, text, env string) Project {
	t.Helper()
	return Load(Source{ID: "web", Dir: t.TempDir(), Text: map[string]string{File: text, Env: env},
		Find: func(n string) (images.Image, bool) { return demo(), !strings.HasPrefix(n, "missing") }})
}

func codes(p Project, l manifest.Level) []string {
	out := []string{}
	for _, i := range p.Issues {
		if i.Level == l {
			out = append(out, i.Code)
		}
	}
	return out
}

func TestWebApp(t *testing.T) {
	text, err := os.ReadFile("testdata/web-app.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p := load(t, string(text), "BIND_ADDRESS=0.0.0.0\nPORT=443\nDATABASE_PASSWORD=very-secret\n")
	if b := codes(p, manifest.Blocked); len(b) != 0 {
		t.Fatalf("%v", p.Issues)
	}
	if got := codes(p, manifest.Warning); !slices.Equal(got, []string{"port_private"}) || !strings.Contains(p.Issues[0].Message, "8081") {
		t.Fatalf("the panel can be reached by devices: %v", p.Issues)
	}
	if got := codes(p, manifest.Adapted); !slices.Equal(got, []string{"port_changed"}) {
		t.Fatalf("443 becomes 8080: %v", p.Issues)
	}
	if len(p.Services) != 1 || p.Main != "web" || p.Port != 8080 || !slices.Equal(p.Private, []int{8081}) {
		t.Fatalf("%+v", p)
	}
	s := p.Services[0]
	if !slices.Equal(s.Args, []string{"docker-entrypoint.sh", "node", "dist-server/main.js"}) || s.Restart != "unless-stopped" || s.Ref != "web-app:0.1.0" {
		t.Fatalf("%+v", s)
	}
	if len(s.Mounts) != 1 || !strings.HasSuffix(s.Mounts[0].Host, "/volumes/data") || s.Mounts[0].Target != "/data" || !s.Mounts[0].Seed {
		t.Fatalf("%+v", s.Mounts)
	}
	if !slices.Contains(s.Env, "TZ=Etc/UTC") || !slices.Equal(p.Secrets, []string{"very-secret"}) {
		t.Fatalf("%v %v", s.Env, p.Secrets)
	}
	// With its proxy for https, which wants ports that a phone does not give.
	p = load(t, string(text), "COMPOSE_PROFILES=https\nSITE_ADDRESS=myapp")
	if got := codes(p, manifest.Blocked); !slices.Equal(got, []string{"port_low", "port_low"}) || p.Main != "https" {
		t.Fatalf("%v", p.Issues)
	}
	for _, text := range p.Files {
		if !strings.Contains(text, "{$SITE_ADDRESS}") || !strings.Contains(p.Hosts, "127.0.0.1 localhost https web") {
			t.Fatalf("%s %s", text, p.Hosts)
		}
	}
}

func TestIssues(t *testing.T) {
	const ok = "services:\n  a:\n    image: x\n    ports: [\"8080:8080\"]\n"
	for _, c := range []struct{ name, text, env, code string }{
		{"empty", " ", "", "syntax"},
		{"yaml", "services: [", "", "syntax"},
		{"unknown key", ok + "    prots: [1]\n", "", "syntax"},
		{"no services", "services: {}\n", "", "syntax"},
		{"env", ok, "a b c", "syntax"},
		{"missing image", "services:\n  a:\n    image: missing\n    ports: [8080]\n", "", "image_missing"},
		{"build", "services:\n  missing:\n    build: .\n    image: missing\n    ports: [8080]\n", "", "build"},
		{"variable", ok + "    environment: {A: \"${NOPE}\"}\n", "", "variable_missing"},
		{"required variable", ok + "    environment: {A: \"${NOPE:?say it}\"}\n", "", "syntax"},
		{"privileged", ok + "    privileged: true\n", "", "privileged"},
		{"devices", ok + "    devices: [/dev/kvm]\n", "", "devices"},
		{"socket", ok + "    volumes: [\"/var/run/docker.sock:/var/run/docker.sock\"]\n", "", "docker_socket"},
		{"outside", ok + "    volumes: [\"../../other:/x\"]\n", "", "outside"},
		{"absolute", ok + "    volumes: [\"/etc:/x\"]\n", "", "outside"},
		{"root", ok + "    volumes: [\"data:/\"]\nvolumes: {data: {}}\n", "", "mount"},
		{"file", ok + "    volumes: [\"./a.conf:/a.conf\"]\n", "", "file_missing"},
		{"low port", "services:\n  a:\n    image: x\n    ports: [\"8080:80\"]\n", "", "port_low"},
		{"agent port", "services:\n  a:\n    image: x\n    ports: [7070]\n", "", "port_reserved"},
		{"no port", "services:\n  a:\n    image: x\n", "", "port"},
		{"shared", ok + "  b:\n    image: x\n    ports: [\"8081:8080\"]\n", "", "port_shared"},
		{"settings", ok + "x-phone-host: {helth: /}\n", "", "syntax"},
		{"tls", ok + "x-phone-host: {tls: ../x}\n", "", "outside"},
		{"service", ok + "x-phone-host: {service: b}\n", "", "service"},
		{"compose file", ok, "COMPOSE_FILE=../x.yaml", "syntax"},
		{"loop", "services:\n  a:\n    image: x\n    depends_on: [b]\n  b:\n    image: x\n    depends_on: [a]\n", "", "syntax"},
	} {
		if got := codes(load(t, c.text, c.env), manifest.Blocked); !slices.Contains(got, c.code) {
			t.Errorf("%s: got %v, want %s", c.name, got, c.code)
		}
	}
	if p := load(t, ok, ""); len(codes(p, manifest.Blocked)) != 0 {
		t.Errorf("%v", p.Issues)
	}
}

func TestServiceWithDatabase(t *testing.T) {
	p := load(t, `
services:
  web:
    image: web
    command: ["serve", "a b"]
    ports: ["8080:8080"]
    environment: {URL: "db:5432", PASSWORD: "pa$$word"}
    depends_on:
      db: {condition: service_healthy}
      setup: {condition: service_completed_successfully}
  db:
    image: postgres:17
    expose: ["5432"]
    healthcheck: {test: "pg_isready -h 127.0.0.1", interval: 2s}
    networks: {back: {aliases: [database]}}
    secrets: [pass]
    volumes: [data:/data/deep, conf:/data]
  setup: {image: web, entrypoint: ["/setup"]}
networks: {back: {}}
volumes: {data: {}, conf: {}}
secrets: {pass: {environment: DB_PASS}}
x-phone-host: {health: /health, join: "https://{host_ip}:8080", tls: volumes/data/tls}
`, "DB_PASS=hunter22")
	if len(codes(p, manifest.Blocked)) != 0 {
		t.Fatalf("%v", p.Issues)
	}
	names := []string{}
	for _, s := range p.Services {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"db", "setup", "web"}) || p.Main != "web" || p.Health != "/health" || !strings.HasSuffix(p.TLS, "/volumes/data/tls") {
		t.Fatalf("%v %+v", names, p)
	}
	db, setup, web := p.Services[0], p.Services[1], p.Services[2]
	if db.Check == nil || !slices.Equal(db.Check.Test, []string{"/bin/sh", "-c", "pg_isready -h 127.0.0.1"}) || db.Port != 5432 {
		t.Fatalf("%+v", db)
	}
	if db.Mounts[0].Target != "/data" || db.Mounts[1].Target != "/data/deep" || db.Mounts[2].Target != "/run/secrets/pass" || p.Files[db.Mounts[2].Host] != "hunter22" {
		t.Fatalf("%+v", db.Mounts)
	}
	if !slices.Equal(setup.Args, []string{"/setup"}) || !slices.Equal(web.Args, []string{"docker-entrypoint.sh", "serve", "a b"}) {
		t.Fatalf("%v %v", setup.Args, web.Args)
	}
	if !reflect.DeepEqual(web.Needs, []Dependency{{"db", true, false, true}, {"setup", false, true, true}}) || !slices.Contains(web.Env, "PASSWORD=pa$word") {
		t.Fatalf("%+v", web)
	}
	// The image keeps /data, and the file does not say where: it must survive a new container.
	if len(web.Mounts) != 1 || filepath.Base(web.Mounts[0].Host) != "v-web-data" {
		t.Fatalf("%+v", web.Mounts)
	}
	if !strings.Contains(p.Hosts, "database") || !slices.Contains(p.Private, 5432) {
		t.Fatalf("%s %v", p.Hosts, p.Private)
	}
}

func TestOverrideFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, File), []byte("services:\n  a:\n    image: x\n    ports: [8080]\n"), 0o600)
	os.WriteFile(filepath.Join(dir, Override), []byte("services:\n  a:\n    environment: [ADMIN_HOST=127.0.0.1]\n"), 0o600)
	p := Load(Source{ID: "g", Dir: dir, Find: func(string) (images.Image, bool) { return demo(), true }})
	if len(p.Services) != 1 || !slices.Equal(p.Services[0].Env, []string{"ADMIN_HOST=127.0.0.1"}) {
		t.Fatalf("%+v", p)
	}
}

func TestUnset(t *testing.T) {
	for text, want := range map[string][]string{"$A ${B} $$C ${D:-x} ${E:-${F}} $${G}": {"A", "B"}, "a$": nil, "${": nil, "${X:+${Y}}z$Z": {"Z"}} {
		if got := unset(text); !slices.Equal(got, want) {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestRestartPolicy(t *testing.T) {
	const base = "services:\n  a:\n    image: x\n    ports: [\"8080:8080\"]\n"
	for _, c := range []struct {
		text, policy string
		retries      int
	}{
		{"", "", 0},
		{"    restart: \"no\"\n", "no", 0},
		{"    restart: always\n", "always", 0},
		{"    restart: on-failure\n", "on-failure", 0},
		{"    restart: on-failure:3\n", "on-failure", 3},
		{"    restart: on-failure:0\n", "on-failure", 0},
		{"    deploy: {restart_policy: {condition: on-failure, max_attempts: 2}}\n", "on-failure", 2},
	} {
		p := load(t, base+c.text, "")
		if len(codes(p, manifest.Blocked)) != 0 || p.Services[0].Restart != c.policy || p.Services[0].Retries != c.retries {
			t.Errorf("%q: %+v %v", c.text, p.Services, p.Issues)
		}
	}
	for _, value := range []string{"sometimes", "on-failure:", "on-failure:x", "on-failure:-1", "on-failure:1:2", "always:3"} {
		p := load(t, base+"    restart: \""+value+"\"\n", "")
		if !slices.Contains(codes(p, manifest.Blocked), "restart") {
			t.Errorf("%s: %v", value, p.Issues)
		}
	}
}

func TestSecretValuesAreHidden(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "password"), []byte("hunter22-and-more\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "short"), []byte("abc\n"), 0o600)
	p := Load(Source{ID: "x", Dir: dir, Text: map[string]string{File: `
services:
  web:
    image: web
    secrets: [db, short]
  other:
    image: web
    environment: {API_TOKEN: hunter22}
secrets:
  db: {file: ./password}
  short: {file: ./short}
`}})
	if !slices.Equal(p.Secrets, []string{"hunter22-and-more", "hunter22"}) {
		t.Fatalf("%q %v", p.Secrets, p.Issues)
	}
}

func TestReadOnlyIsNotKept(t *testing.T) {
	for text, want := range map[string]int{
		`volumes: ["./config:/config:ro", "data:/data:ro", "/etc/localtime:/etc/localtime:ro"]`: 1,
		`volumes: [{type: bind, source: ./config, target: /config, read_only: true}]`:           1,
		`read_only: true`:               1,
		`volumes: ["./config:/config"]`: 0,
	} {
		p := load(t, "services:\n  web:\n    image: web\n    "+text+"\nvolumes: {data: {}}\n", "")
		got := codes(p, manifest.Warning)
		if n := len(slices.DeleteFunc(got, func(c string) bool { return c != "read_only" })); n != want {
			t.Errorf("%s: %v", text, p.Issues)
		}
	}
}
