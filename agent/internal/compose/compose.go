// Package compose turns a Docker Compose project into processes that this phone can run, and says what does not fit.
package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/sirupsen/logrus"
	"go.yaml.in/yaml/v3"

	"agent/internal/images"
	"agent/internal/manifest"
)

func init() { logrus.SetOutput(io.Discard) } // what it warns about is in the issues

const (
	File     = "compose.yaml"
	Override = "compose.override.yaml"
	Env      = ".env"
)

// Dependency is another service that has to be ready first.
type Dependency struct {
	Service   string
	Healthy   bool // it must answer
	Completed bool // it must have ended well
	Required  bool
}

// Mount shows a file or folder of the phone inside a container.
type Mount struct {
	Host, Target string
	Create       bool // the folder is made if it is missing
	Seed         bool // a new folder gets what the image has at this place
}

// Service is one container.
type Service struct {
	Name     string
	Image    images.Image
	Ref      string // the name of the image
	Missing  bool   // the image was not imported yet
	Args     []string
	Env      []string
	User     string
	Dir      string
	Mounts   []Mount
	Port     int  // to see whether it answers, or 0
	UDP      bool // the port is one of UDP, which cannot be asked whether it answers
	Needs    []Dependency
	Restart  string              // the policy, without the retry count
	Retries  int                 // how often "on-failure" starts it again, or 0 for no limit of its own
	Check    *images.Healthcheck // only if another service waits for it
	StopTime time.Duration
}

// Project is everything needed to run a Compose project.
type Project struct {
	Services []Service // a service comes after those it needs
	Main     string    // the service that devices open
	Port     int
	Health   string
	Join     string
	TLS      string            // the folder for the certificate, or empty
	UDP      bool              // devices reach the main service over UDP
	Ports    []int             // every TCP port that the file publishes
	UDPPorts []int             // every UDP port that the file publishes
	Private  []int             // ports that the file keeps from other devices
	Files    map[string]string // what has to be written before the start, by path
	Hosts    string            // the content of /etc/hosts
	Secrets  []string
	// SecretFiles are the files of the top-level secrets, as absolute paths.
	SecretFiles []string
	// Writable are the folders of the project that a container can write to, where it may keep saved data.
	Writable []string
	Issues   []manifest.Issue
}

// Settings is the x-phone-host block. Docker ignores it.
type Settings struct {
	Service string `yaml:"service"`
	Port    int    `yaml:"port"`
	Health  string `yaml:"health"`
	// Protocol of Port: "tcp" or "udp". Empty if the ports of the file say it.
	Protocol string `yaml:"protocol"`
	Join     string `yaml:"join"`
	TLS      string `yaml:"tls"`
}

// Source is where the project comes from.
type Source struct {
	ID   string
	Dir  string            // the folder of the project
	Text map[string]string // files that are not saved yet, by name
	Find func(name string) (images.Image, bool)
}

func (s Source) read(name string) ([]byte, error) {
	if text, ok := s.Text[name]; ok {
		return []byte(text), nil
	}
	return os.ReadFile(filepath.Join(s.Dir, name))
}

type builder struct {
	Source
	out Project
	run string // files that the agent writes
}

func (b *builder) add(l manifest.Level, code, format string, args ...any) {
	b.out.Issues = append(b.out.Issues, manifest.Issue{Level: l, Code: code, Message: fmt.Sprintf(format, args...)})
}

// Load never fails: whatever is wrong is one of the issues.
func Load(s Source) Project {
	b := &builder{Source: s, run: filepath.Join(s.Dir, "run")}
	b.out.Issues, b.out.Files = []manifest.Issue{}, map[string]string{}
	if err := b.load(); err != nil {
		b.add(manifest.Blocked, "syntax", "%s", strings.ReplaceAll(err.Error(), s.Dir+"/", ""))
	}
	manifest.Sort(b.out.Issues)
	return b.out
}

func (b *builder) load() error {
	env := map[string]string{}
	text, err := b.read(Env)
	if err == nil {
		if env, err = dotenv.UnmarshalBytesWithLookup(text, nil); err != nil {
			return fmt.Errorf(".env: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	names := []string{File}
	if list := env["COMPOSE_FILE"]; list != "" {
		names = strings.Split(list, ":")
	} else if _, err := b.read(Override); err == nil {
		names = append(names, Override)
	}
	details := types.ConfigDetails{WorkingDir: b.Dir, Environment: env}
	var trees []*yaml.Node
	for _, name := range names {
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the file %q is outside of the project", name)
		}
		text, err := b.read(name)
		if err != nil {
			return fmt.Errorf("cannot read %s", name)
		}
		if len(bytes.TrimSpace(text)) == 0 {
			return fmt.Errorf("%s is empty", name)
		}
		tree := new(yaml.Node)
		if err := yaml.Unmarshal(text, tree); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		trees = append(trees, tree)
		details.ConfigFiles = append(details.ConfigFiles, types.ConfigFile{Filename: filepath.Join(b.Dir, name), Content: text})
	}
	var profiles []string
	for p := range strings.SplitSeq(env["COMPOSE_PROFILES"], ",") {
		if p = strings.TrimSpace(p); p != "" {
			profiles = append(profiles, p)
		}
	}
	project, err := loader.LoadWithContext(context.Background(), details, loader.WithProfiles(profiles),
		func(o *loader.Options) { o.SetProjectName(b.ID, true) })
	if err != nil {
		return err
	}
	if len(project.Services) == 0 {
		return errors.New("there is no service to run")
	}
	for _, f := range project.Secrets {
		if f.File != "" {
			b.out.SecretFiles = append(b.out.SecretFiles, f.File)
		}
	}
	b.variables(trees, project, env)
	settings, err := settings(project)
	if err != nil {
		return err
	}
	order, err := sorted(project)
	if err != nil {
		return err
	}
	b.hosts(project)
	for _, name := range order {
		b.service(project, project.Services[name])
	}
	// The longest first, so that hiding one cannot leave a part of another. Whoever adds to them does not have to care.
	sort.SliceStable(b.out.Secrets, func(i, j int) bool { return len(b.out.Secrets[i]) > len(b.out.Secrets[j]) })
	b.ports(project, settings)
	return nil
}

func settings(p *types.Project) (Settings, error) {
	var s Settings
	raw, ok := p.Extensions["x-phone-host"]
	if !ok {
		return s, nil
	}
	text, err := yaml.Marshal(raw)
	if err != nil {
		return s, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(text))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("x-phone-host: %w", err)
	}
	if s.Health != "" && !strings.HasPrefix(s.Health, "/") {
		return s, errors.New("x-phone-host: health must start with /")
	}
	if s.Protocol != "" && s.Protocol != "tcp" && s.Protocol != "udp" {
		return s, errors.New("x-phone-host: protocol must be tcp or udp")
	}
	return s, nil
}

// sorted returns the services so that each one comes after those it needs.
func sorted(p *types.Project) ([]string, error) {
	var out []string
	state := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		s, ok := p.Services[name]
		if !ok || state[name] == 2 {
			return nil
		}
		if state[name] == 1 {
			return fmt.Errorf("the service %s waits for itself", name)
		}
		state[name] = 1
		needs := s.GetDependencies()
		sort.Strings(needs)
		for _, n := range needs {
			if err := visit(n); err != nil {
				return err
			}
		}
		state[name] = 2
		out = append(out, name)
		return nil
	}
	names := p.ServiceNames()
	sort.Strings(names)
	for _, n := range names {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// hosts leads the names of all services to this phone, because containers share its network.
func (b *builder) hosts(p *types.Project) {
	names := []string{"localhost"}
	extra := ""
	add := func(n string) {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	services := p.ServiceNames()
	sort.Strings(services)
	for _, name := range services {
		s := p.Services[name]
		add(name)
		add(s.ContainerName)
		add(s.Hostname)
		for _, n := range s.Networks {
			if n != nil {
				for _, a := range n.Aliases {
					add(a)
				}
			}
		}
		for host, addresses := range s.ExtraHosts {
			for _, a := range addresses {
				if net.ParseIP(a) != nil {
					extra += a + " " + host + "\n"
				} else {
					add(host) // host-gateway
				}
			}
		}
	}
	b.out.Hosts = "127.0.0.1 " + strings.Join(names, " ") + "\n::1 localhost\n" + extra
}

func (b *builder) inside(path string) bool {
	rel, err := filepath.Rel(b.Dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

var plain = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// folder makes a name for a folder. It cannot be empty or lead somewhere else.
func folder(name string) string {
	return "v" + strings.TrimLeft(plain.ReplaceAllString("/"+name, "-"), ".")
}

func (b *builder) service(p *types.Project, s types.ServiceConfig) {
	out := Service{Name: s.Name, User: s.User, Dir: s.WorkingDir, StopTime: 10 * time.Second}
	block := func(code, format string, args ...any) {
		b.add(manifest.Blocked, code, "%s: "+format, append([]any{s.Name}, args...)...)
	}
	warn := func(code, format string, args ...any) {
		b.add(manifest.Warning, code, "%s: "+format, append([]any{s.Name}, args...)...)
	}
	if !plainName.MatchString(s.Name) {
		block("service_name", "the name may only have letters, digits, hyphens, points and underscores")
	}
	if s.StopGracePeriod != nil {
		out.StopTime = min(max(time.Duration(*s.StopGracePeriod), time.Second), time.Minute)
	}
	var ok bool
	if out.Restart, out.Retries, ok = ParseRestart(s.Restart); !ok {
		block("restart", "restart %q is not valid. Use no, always, unless-stopped, on-failure or on-failure:3", s.Restart)
	}

	// What a phone cannot do.
	if s.Privileged {
		block("privileged", "privileged containers need root")
	}
	if len(s.Devices) > 0 {
		block("devices", "devices need root")
	}
	if s.Provider != nil {
		block("provider", "providers are not supported")
	}
	if s.GetScale() != 1 {
		warn("scale", "only one copy runs")
	}
	if s.MemLimit != 0 || s.CPUS != 0 || s.PidsLimit != 0 || s.Deploy != nil && (s.Deploy.Resources.Limits != nil) {
		warn("limits", "limits for memory and processor are ignored")
	}
	if len(s.CapAdd) > 0 || s.NetworkMode == "none" {
		warn("isolation", "capabilities and network isolation are ignored")
	}
	for name := range s.Networks {
		if name != "default" {
			warn("networks", "networks do not separate anything on a phone")
			break
		}
	}
	if len(s.PreStart)+len(s.PostStart)+len(s.PreStop) > 0 {
		warn("hooks", "hooks are ignored")
	}

	b.image(p, s, &out, block)
	b.environment(s, &out, block)
	b.mounts(p, s, &out, block, warn)
	b.command(s, &out, block)

	for name, d := range s.DependsOn {
		if _, ok := p.Services[name]; ok {
			out.Needs = append(out.Needs, Dependency{name, d.Condition == types.ServiceConditionHealthy,
				d.Condition == types.ServiceConditionCompletedSuccessfully, d.Required})
		}
	}
	sort.Slice(out.Needs, func(i, j int) bool { return out.Needs[i].Service < out.Needs[j].Service })
	for _, other := range p.Services {
		if d, ok := other.DependsOn[s.Name]; ok && d.Condition == types.ServiceConditionHealthy {
			out.Check = check(s.HealthCheck, out.Image.Config)
		}
	}
	b.out.Services = append(b.out.Services, out)
}

// ParseRestart splits a restart policy such as "on-failure:3". Only "on-failure" can have a retry count.
func ParseRestart(value string) (policy string, retries int, ok bool) {
	policy, count, counted := strings.Cut(value, ":")
	switch policy {
	case "", "no", "always", "unless-stopped":
		return policy, 0, !counted
	case "on-failure":
		if !counted {
			return policy, 0, true
		}
		n, err := strconv.Atoi(count)
		return policy, n, err == nil && n >= 0
	}
	return policy, 0, false
}

var plainName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func (b *builder) image(p *types.Project, s types.ServiceConfig, out *Service, block func(string, string, ...any)) {
	ref := s.Image
	if ref == "" {
		ref = p.Name + "-" + s.Name // as Compose names what it builds
	}
	ref, _, _ = strings.Cut(ref, "@")
	name, err := images.Name(ref)
	if err != nil {
		block("image_name", "%s", err)
		return
	}
	out.Ref = name
	found := false
	if b.Find != nil {
		out.Image, found = b.Find(name)
	}
	switch {
	case found:
	case s.Build != nil:
		out.Missing = true
		block("build", "a phone cannot build images. Build it on a PC and import it as %s", name)
	default:
		out.Missing = true
		block("image_missing", "the image %s has to be imported", name)
	}
	if out.Image.Config == nil {
		out.Image.Config = &images.Config{}
	}
}

func (b *builder) environment(s types.ServiceConfig, out *Service, block func(string, string, ...any)) {
	for _, f := range s.EnvFiles {
		if !b.inside(f.Path) {
			block("outside", "the file %s is outside of the project", f.Path)
		}
	}
	all := map[string]string{}
	for name, value := range s.Environment {
		if value == nil {
			continue
		}
		if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(*value, 0) {
			block("env", "invalid environment variable %q", name)
			continue
		}
		all[name] = *value
		out.Env = append(out.Env, name+"="+*value)
	}
	sort.Strings(out.Env)
	b.out.Secrets = append(b.out.Secrets, manifest.Secrets(all)...)
}

func (b *builder) mounts(p *types.Project, s types.ServiceConfig, out *Service, block, warn func(string, string, ...any)) {
	targets := map[string]bool{}
	mount := func(m Mount) {
		m.Target = filepath.Clean(m.Target)
		if !filepath.IsAbs(m.Target) || m.Target == "/" || strings.Contains(m.Host+m.Target, ":") {
			block("mount", "nothing can be put at %q", m.Target)
			return
		}
		targets[m.Target] = true
		out.Mounts = append(out.Mounts, m)
	}
	var readOnly []string // udocker cannot mount anything that way
	for _, v := range s.Volumes {
		ignored := v.Source == "/etc/localtime" || v.Source == "/etc/timezone"
		if v.ReadOnly && !ignored && (v.Type == types.VolumeTypeVolume || v.Type == types.VolumeTypeBind) {
			readOnly = append(readOnly, v.Target)
		}
		switch v.Type {
		case types.VolumeTypeVolume:
			name := v.Source
			if name == "" {
				name = s.Name + v.Target
			}
			host := filepath.Join(b.Dir, "volumes", name)
			if !plainName.MatchString(name) {
				host = filepath.Join(b.Dir, "volumes", folder(name))
			}
			if v.Volume != nil && v.Volume.Subpath != "" {
				block("volume", "a part of a volume cannot be used alone")
				continue
			}
			mount(Mount{Host: host, Target: v.Target, Create: true, Seed: v.Volume == nil || !v.Volume.NoCopy})
		case types.VolumeTypeBind:
			host := filepath.Clean(v.Source)
			switch {
			case strings.HasSuffix(host, "docker.sock"):
				block("docker_socket", "there is no Docker on a phone, so it cannot be controlled")
			case host == "/etc/localtime" || host == "/etc/timezone":
				warn("time_zone", "%s is ignored: set TZ instead", host)
			case !b.inside(host):
				block("outside", "the folder %s is outside of the project", host)
			default:
				_, err := os.Stat(host)
				if err != nil && filepath.Ext(host) != "" {
					rel, _ := filepath.Rel(b.Dir, host)
					block("file_missing", "the file %s is missing. Add it to the project", rel)
				}
				if info, err := os.Stat(host); !v.ReadOnly && (err != nil && filepath.Ext(host) == "" || err == nil && info.IsDir()) {
					b.out.Writable = append(b.out.Writable, host)
				}
				mount(Mount{Host: host, Target: v.Target, Create: err != nil})
			}
		case types.VolumeTypeTmpfs:
			warn("tmpfs", "%s is kept in the storage instead of the memory", v.Target)
		default:
			block("volume", "volumes of the type %s are not supported", v.Type)
		}
	}
	if len(readOnly) > 0 {
		warn("read_only", "the server can change %s although it is read-only in the file", strings.Join(readOnly, ", "))
	}
	if s.ReadOnly {
		warn("read_only", "read_only is ignored: the server can change the files of its container")
	}
	if len(s.Tmpfs) > 0 {
		warn("tmpfs", "%s is kept in the storage instead of the memory", strings.Join(s.Tmpfs, ", "))
	}
	// A folder that the image itself wants to keep would be lost with the container.
	var keep []string
	for target := range out.Image.Config.Volumes {
		if !targets[filepath.Clean(target)] {
			keep = append(keep, target)
		}
	}
	sort.Strings(keep)
	for _, target := range keep {
		mount(Mount{Host: filepath.Join(b.Dir, "volumes", folder(s.Name+target)), Target: target, Create: true, Seed: true})
	}

	file := func(kind, source string, f types.FileObjectConfig, target string) {
		host := filepath.Join(b.run, kind+folder(source))
		switch {
		case f.File != "":
			if !b.inside(f.File) {
				block("outside", "the file %s is outside of the project", f.File)
				return
			}
			if _, err := os.Stat(f.File); err != nil {
				rel, _ := filepath.Rel(b.Dir, f.File)
				block("file_missing", "the file %s is missing. Add it to the project", rel)
			}
			host = f.File
			if kind == "secret" {
				b.hide(host)
			}
		case f.Content != "" || f.Environment == "" && !bool(f.External):
			b.out.Files[host] = f.Content
		case f.Environment != "":
			value, ok := p.Environment[f.Environment]
			if !ok {
				block("variable_missing", "%s has no value. Set it in .env", f.Environment)
			}
			b.out.Files[host] = value
			if len(value) >= 4 {
				b.out.Secrets = append(b.out.Secrets, value)
			}
		default:
			block("external", "%s has to be part of the project", source)
			return
		}
		mount(Mount{Host: host, Target: target})
	}
	for _, c := range s.Configs {
		target := c.Target
		if target == "" {
			target = "/" + c.Source
		}
		file("config", c.Source, types.FileObjectConfig(p.Configs[c.Source]), target)
	}
	for _, c := range s.Secrets {
		target := c.Target
		if target == "" {
			target = c.Source
		}
		if !filepath.IsAbs(target) {
			target = "/run/secrets/" + target
		}
		file("secret", c.Source, types.FileObjectConfig(p.Secrets[c.Source]), target)
	}
	// A folder comes before what is mounted inside of it.
	sort.SliceStable(out.Mounts, func(i, j int) bool { return len(out.Mounts[i].Target) < len(out.Mounts[j].Target) })
}

// secretFileLimit is larger than any password or key.
const secretFileLimit = 64 << 10

// hide adds what is in the file of a secret to the values that logs do not show.
func (b *builder) hide(path string) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > secretFileLimit {
		return
	}
	data, err := os.ReadFile(path)
	if value := strings.TrimSpace(string(data)); err == nil && len(value) >= 4 {
		b.out.Secrets = append(b.out.Secrets, value)
	}
}

func (b *builder) command(s types.ServiceConfig, out *Service, block func(string, string, ...any)) {
	entry, cmd := out.Image.Config.Entrypoint, out.Image.Config.Cmd
	if s.Entrypoint != nil {
		entry, cmd = s.Entrypoint, nil
	}
	if s.Command != nil {
		cmd = s.Command
	}
	out.Args = append(slices.Clone(entry), cmd...)
	if len(out.Args) == 0 && !out.Missing {
		block("command", "neither the image nor the file says what to run")
	}
}

func check(own *types.HealthCheckConfig, image *images.Config) *images.Healthcheck {
	h := images.Healthcheck{}
	if image != nil && image.Healthcheck != nil {
		h = *image.Healthcheck
	}
	if own != nil {
		if own.Disable {
			return nil
		}
		if len(own.Test) > 0 {
			h.Test = own.Test
		}
		if own.Interval != nil {
			h.Interval = time.Duration(*own.Interval)
		}
		if own.Timeout != nil {
			h.Timeout = time.Duration(*own.Timeout)
		}
		if own.Retries != nil {
			h.Retries = int(*own.Retries)
		}
	}
	if len(h.Test) < 2 || h.Test[0] == "NONE" {
		return nil
	}
	if h.Test[0] == "CMD-SHELL" {
		h.Test = []string{"/bin/sh", "-c", h.Test[1]}
	} else {
		h.Test = h.Test[1:]
	}
	if h.Timeout <= 0 {
		h.Timeout = 30 * time.Second
	}
	return &h
}

func private(ip string) bool {
	parsed := net.ParseIP(ip)
	return parsed != nil && parsed.IsLoopback()
}

// ports finds the port that devices open. Containers use the network of the phone directly, so the port on the left of
// "8000:80" means nothing here, and neither does the address before it.
func (b *builder) ports(p *types.Project, x Settings) {
	type socket struct {
		n   int
		udp bool
	}
	owner := map[socket]string{}
	needed := map[string]bool{}
	for _, s := range b.out.Services {
		for _, n := range s.Needs {
			needed[n.Service] = true
		}
	}
	best := -1
	for i := range b.out.Services {
		s := &b.out.Services[i]
		config := p.Services[s.Name]
		published := map[socket]bool{}
		hidden := map[int]bool{}
		var udp []int // published over UDP
		for _, port := range config.Ports {
			n := int(port.Target)
			at := socket{n, port.Protocol == "udp"}
			if other, ok := owner[at]; ok && other != s.Name {
				b.add(manifest.Blocked, "port_shared", "%s and %s both use port %d. One of them has to change", other, s.Name, n)
			}
			if !published[at] {
				b.port(s.Name, n, at.udp)
			}
			owner[at], published[at] = s.Name, true
			switch {
			case at.udp:
				udp = append(udp, n)
			case s.Port == 0:
				s.Port = n
			}
			if port.Published != "" && port.Published != strconv.Itoa(n) {
				b.add(manifest.Adapted, "port_changed", "%s: port %s becomes %d, because there is no port mapping", s.Name, port.Published, n)
			}
			switch {
			case !private(port.HostIP):
			case at.udp:
				b.add(manifest.Warning, "port_private",
					"UDP port %d is only for this device in the file, but on a phone other devices can reach it if the server listens on all addresses", n)
			default:
				hidden[n] = true
			}
		}
		// A TCP port can say whether the server answers, so it comes before any UDP port.
		if s.Port == 0 && len(udp) > 0 {
			s.Port, s.UDP = udp[0], true
		}
		for _, e := range config.Expose {
			n, protocol, _ := strings.Cut(e, "/")
			if port, err := strconv.Atoi(n); err == nil && !published[socket{port, protocol == "udp"}] {
				if protocol != "udp" {
					hidden[port] = true
				}
				if s.Port == 0 {
					s.Port, s.UDP = port, protocol == "udp"
				}
			}
		}
		for e := range s.Image.Config.ExposedPorts {
			n, protocol, _ := strings.Cut(e, "/")
			if port, err := strconv.Atoi(n); err == nil && protocol != "udp" && !published[socket{port, false}] {
				hidden[port] = true
			}
		}
		if x.Service == s.Name || x.Service == "" && len(published) > 0 && (best < 0 || needed[b.out.Services[best].Name] && !needed[s.Name]) {
			best = i
		}
		for _, n := range slices.Sorted(maps.Keys(hidden)) {
			b.out.Private = append(b.out.Private, n)
		}
	}
	for at := range owner {
		if at.udp {
			b.out.UDPPorts = append(b.out.UDPPorts, at.n)
		} else {
			b.out.Ports = append(b.out.Ports, at.n)
		}
	}
	slices.Sort(b.out.Ports)
	slices.Sort(b.out.UDPPorts)
	if x.Service != "" && (best < 0 || b.out.Services[best].Name != x.Service) {
		b.add(manifest.Blocked, "service", "x-phone-host: there is no service %s", x.Service)
		return
	}
	if best < 0 {
		best = len(b.out.Services) - 1
	}
	main := &b.out.Services[best]
	if x.Port != 0 {
		main.Port = x.Port
		// Without a protocol, a port that the file only has for UDP is meant as that.
		main.UDP = x.Protocol == "udp" || x.Protocol == "" && owner[socket{x.Port, true}] != "" && owner[socket{x.Port, false}] == ""
		if _, ok := owner[socket{x.Port, main.UDP}]; !ok {
			b.port(main.Name, x.Port, main.UDP)
		}
	} else if x.Protocol != "" {
		main.UDP = x.Protocol == "udp"
	}
	list := &b.out.Ports
	if main.UDP {
		list = &b.out.UDPPorts
	}
	if main.Port != 0 && !slices.Contains(*list, main.Port) {
		*list = append(*list, main.Port)
	}
	if main.UDP && x.Health != "" {
		b.add(manifest.Warning, "health_udp", "x-phone-host: health is ignored, because the port is one of UDP")
		x.Health = ""
	}
	// Nothing can ask a UDP port, so the check of the image or the file is the only way to know more than that it runs.
	for i := range b.out.Services {
		if s := &b.out.Services[i]; s.UDP && s.Check == nil {
			s.Check = check(p.Services[s.Name].HealthCheck, s.Image.Config)
		}
	}
	b.out.Main, b.out.Port, b.out.UDP, b.out.Health, b.out.Join = main.Name, main.Port, main.UDP, x.Health, x.Join
	if main.Port == 0 {
		b.add(manifest.Blocked, "port", "no service has a port. Add ports, or x-phone-host with a port")
	}
	b.out.Private = slices.DeleteFunc(b.out.Private, func(n int) bool { return n == main.Port && !main.UDP })
	for _, n := range b.out.Private {
		b.add(manifest.Warning, "port_private",
			"port %d is only for this device in the file, but on a phone other devices can reach it if the server listens on all addresses", n)
	}
	if x.TLS != "" {
		dir := filepath.Join(b.Dir, x.TLS)
		if filepath.IsAbs(x.TLS) || !b.inside(dir) || dir == b.Dir {
			b.add(manifest.Blocked, "outside", "x-phone-host: tls has to be a folder of the project")
			return
		}
		b.out.TLS = dir
	}
}

func (b *builder) port(service string, n int, udp bool) {
	switch {
	case n < 1 || n > 65535:
		b.add(manifest.Blocked, "port", "%s: %d is not a port", service, n)
	case n < 1024:
		b.add(manifest.Blocked, "port_low", "%s: Android does not allow port %d. The server has to use 1024 or higher", service, n)
	case n == manifest.AgentPort && !udp: // the agent listens on TCP
		b.add(manifest.Blocked, "port_reserved", "%s: port %d is used by the agent", service, n)
	}
}

// variables finds ${NAME} without a value or default. Compose would go on with an empty text.
func (b *builder) variables(trees []*yaml.Node, p *types.Project, env map[string]string) {
	missing := map[string]bool{}
	for _, tree := range trees {
		if len(tree.Content) == 0 {
			continue
		}
		services := child(tree.Content[0], "services")
		if services == nil {
			continue
		}
		for name := range p.Services {
			walk(child(services, name), 0, func(text string) {
				for _, v := range unset(text) {
					if _, ok := env[v]; !ok {
						missing[v] = true
					}
				}
			})
		}
	}
	names := []string{}
	for n := range missing {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		b.add(manifest.Blocked, "variable_missing", "%s has no value. Set it in .env", n)
	}
}

func child(n *yaml.Node, key string) *yaml.Node {
	if n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func walk(n *yaml.Node, depth int, visit func(string)) {
	if n == nil || depth > 50 {
		return
	}
	switch n.Kind {
	case yaml.AliasNode:
		walk(n.Alias, depth+1, visit)
	case yaml.ScalarNode:
		visit(n.Value)
	default:
		for _, c := range n.Content {
			walk(c, depth+1, visit)
		}
	}
}

func isName(c byte, first bool) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || !first && c >= '0' && c <= '9'
}

// unset returns the variables that a text uses without saying what happens if they are missing.
func unset(text string) []string {
	var out []string
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '$' {
			continue
		}
		i++
		if text[i] == '$' {
			continue
		}
		braces := text[i] == '{'
		if braces {
			i++
		}
		start := i
		for i < len(text) && isName(text[i], i == start) {
			i++
		}
		name := text[start:i]
		if !braces {
			if name != "" {
				out = append(out, name)
			}
			i--
			continue
		}
		if i < len(text) && text[i] == '}' {
			out = append(out, name)
			continue
		}
		for depth := 1; i < len(text); i++ { // a default, maybe with more variables
			if text[i] == '{' {
				depth++
			} else if text[i] == '}' {
				if depth--; depth == 0 {
					break
				}
			}
		}
	}
	return out
}

// DeclaredSecrets returns the files of the top-level secrets as one file writes them. It also reads files that are not
// part of the project that runs, such as one for another system, or a project that cannot be loaded.
func DeclaredSecrets(text []byte) []string {
	var doc struct {
		Secrets map[string]yaml.Node `yaml:"secrets"`
	}
	if yaml.Unmarshal(text, &doc) != nil {
		return nil
	}
	var out []string
	for _, n := range doc.Secrets {
		var secret struct {
			File string `yaml:"file"`
		}
		if n.Decode(&secret) == nil && secret.File != "" {
			out = append(out, secret.File)
		}
	}
	return out
}
