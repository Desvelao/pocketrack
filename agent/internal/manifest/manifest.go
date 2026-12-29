// Package manifest reads and checks the YAML that describes a native server.
package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Manifest describes one native server.
type Manifest struct {
	ID      string   `yaml:"id"`
	Name    string   `yaml:"name"`
	Runtime string   `yaml:"runtime"`
	Distro  string   `yaml:"distro"` // for the runtime distro: an image such as debian:stable
	Dir     string   `yaml:"dir"`
	Install []string `yaml:"install"`
	Start   string   `yaml:"start"`
	Port    int      `yaml:"port"`
	Health  string   `yaml:"health"`
	// Protocol is "tcp", which is the default, or "udp" for a server that only speaks UDP.
	Protocol string            `yaml:"protocol"`
	Env      map[string]string `yaml:"env"`
	Data     []string          `yaml:"data"`
	Join     string            `yaml:"join"`
}

// Level says how serious an issue is.
type Level string

const (
	Adapted Level = "adapted" // works with a change
	Warning Level = "warning"
	Blocked Level = "blocked"
)

// Issue is one finding. Code is stable so the app can translate it.
type Issue struct {
	Level   Level  `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	// ID is how the ids of servers look. They are also names of folders and containers.
	ID         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	envPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Distro is the runtime of servers that run inside a Linux distribution.
const Distro = "distro"

var distroPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(:[A-Za-z0-9_][A-Za-z0-9_.-]*)?$`)

// AgentPort is reserved: a server on it would clash with the agent itself.
const AgentPort = 7070

// Parse reads a manifest. Unknown keys are errors, so that typing mistakes are noticed.
func Parse(text string) (Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return m, errors.New("the manifest is empty")
		}
		return m, err
	}
	if err := dec.Decode(new(Manifest)); !errors.Is(err, io.EOF) {
		return m, errors.New("only one YAML document is allowed")
	}
	if m.Runtime == "" {
		m.Runtime = "native"
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	return m, nil
}

// Check returns every problem found, blocking ones first.
func (m Manifest) Check() []Issue {
	issues := []Issue{}
	add := func(l Level, code, format string, args ...any) {
		issues = append(issues, Issue{l, code, fmt.Sprintf(format, args...)})
	}
	if !ID.MatchString(m.ID) {
		add(Blocked, "id", "id must have 1 to 40 lower-case letters, digits or hyphens")
	}
	switch {
	case m.Runtime != "native" && m.Runtime != Distro:
		add(Blocked, "runtime", "runtime %q is not supported", m.Runtime)
	case m.Runtime == Distro && !distroPattern.MatchString(m.Distro):
		add(Blocked, "distro", "distro must be the name of an image, such as debian:stable")
	case m.Runtime != Distro && m.Distro != "":
		add(Warning, "distro", "distro is ignored: set runtime to distro")
	}
	if strings.TrimSpace(m.Start) == "" {
		add(Blocked, "start", "start is required")
	}
	switch {
	case m.Port < 1 || m.Port > 65535:
		add(Blocked, "port", "port must be between 1024 and 65535")
	case m.Port < 1024:
		add(Blocked, "port_low", "port %d is below 1024, which Android does not allow", m.Port)
	case m.Port == AgentPort:
		add(Blocked, "port_reserved", "port %d is used by the agent", m.Port)
	}
	if m.Health != "" && !strings.HasPrefix(m.Health, "/") {
		add(Blocked, "health", "health must start with /")
	}
	for name, value := range m.Env {
		if !envPattern.MatchString(name) || strings.ContainsRune(value, 0) {
			add(Blocked, "env", "invalid environment variable %q", name)
		}
	}
	if m.Dir != "" && !path.IsAbs(m.Dir) && m.Dir != "~" && !strings.HasPrefix(m.Dir, "~/") {
		add(Blocked, "dir", "dir must start with / or ~/")
	}
	switch {
	case m.Protocol != "" && m.Protocol != "tcp" && !m.UDP():
		add(Blocked, "protocol", "protocol must be tcp or udp")
	case m.UDP() && m.Health != "":
		add(Warning, "health_udp", "health is ignored: a server that speaks UDP counts as running while its program runs")
	case !m.UDP() && m.Health == "":
		add(Warning, "no_health", "no health path: only the open port is checked")
	}
	Sort(issues)
	return issues
}

// UDP says whether devices reach the server over UDP.
func (m Manifest) UDP() bool { return m.Protocol == "udp" }

// Sort puts the serious issues first.
func Sort(issues []Issue) {
	rank := map[Level]int{Blocked: 0, Warning: 1, Adapted: 2}
	sort.SliceStable(issues, func(i, j int) bool { return rank[issues[i].Level] < rank[issues[j].Level] })
}

// HasBlocked says whether any issue prevents starting.
func HasBlocked(issues []Issue) bool {
	for _, i := range issues {
		if i.Level == Blocked {
			return true
		}
	}
	return false
}

var secretName = regexp.MustCompile(`(?i)(pass|secret|token|key|credential)`)

// Secrets returns the values of variables whose name suggests that they are private.
func (m Manifest) Secrets() []string { return Secrets(m.Env) }

// Secrets returns the private values of an environment.
func Secrets(env map[string]string) []string {
	var out []string
	for name, value := range env {
		if secretName.MatchString(name) && len(value) >= 4 {
			out = append(out, value)
		}
	}
	// Longest first: one secret can contain another.
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// IsSecret says whether the name of a variable suggests that its value is private.
func IsSecret(name string) bool { return secretName.MatchString(name) }

// Rename returns the manifest with another id and name. Everything else stays as it was written.
func Rename(text, id, name string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", errors.New("the manifest cannot be read")
	}
	m := doc.Content[0]
	set := func(key, value string) {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				m.Content[i+1].SetString(value)
				return
			}
		}
		k, v := &yaml.Node{}, &yaml.Node{}
		k.SetString(key)
		v.SetString(value)
		m.Content = append(m.Content, k, v)
	}
	set("id", id)
	set("name", name)
	out, err := yaml.Marshal(&doc)
	return string(out), err
}
