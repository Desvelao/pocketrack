package supervisor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agent/internal/compose"
	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/packages"
	"agent/internal/runtime"
	"agent/internal/store"
)

func hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// refresh makes the plans of a server that does not run, if something changed. A native server keeps its manifest, a
// Compose project may have been edited in Termux.
func (s *Supervisor) refresh(srv *server) {
	if srv.saved.Kind != store.Compose {
		if srv.units == nil {
			m, err := manifest.Parse(srv.saved.Manifest)
			if err != nil {
				srv.broken = err.Error()
			}
			if m.ID == "" {
				m.ID, m.Name = srv.saved.ID, srv.saved.ID
			}
			s.native(srv, m)
		}
		return
	}
	sign := s.sign(srv)
	if srv.units != nil && sign == srv.sign {
		return
	}
	srv.sign = sign
	s.containers(srv, s.load(srv.saved.ID, nil))
}

func (s *Supervisor) load(id string, text map[string]string) compose.Project {
	source := compose.Source{ID: id, Dir: s.dir(id), Text: text}
	if s.cfg.Images != nil {
		source.Find = s.cfg.Images.Find
	}
	return compose.Load(source)
}

// sign changes when the files or the images change.
func (s *Supervisor) sign(srv *server) string {
	out := ""
	if s.cfg.Images != nil {
		out = fmt.Sprint(s.cfg.Images.Version())
	}
	entries, _ := os.ReadDir(s.dir(srv.saved.ID))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			out += fmt.Sprintf("|%s %d %d", e.Name(), info.Size(), info.ModTime().UnixNano())
		}
	}
	return out
}

// set gives a server its units and keeps what was saved about each.
func (srv *server) set(units []*unit) {
	for _, u := range units {
		u.state = Stopped
		u.saved = srv.saved.Units[u.name]
		if old := srv.unit(u.name); old != nil {
			u.lastError = old.lastError
			if old.state == Failed {
				u.state = Failed
			}
		}
	}
	srv.units = units
}

func (s *Supervisor) native(srv *server, m manifest.Manifest) {
	srv.name, srv.main, srv.port, srv.udp, srv.join = m.Name, store.Main, m.Port, m.UDP(), m.Join
	if srv.ports, srv.udpPorts = []int{m.Port}, nil; srv.udp {
		srv.ports, srv.udpPorts = nil, []int{m.Port}
	}
	srv.issues, srv.secrets, srv.runtime = m.Check(), m.Secrets(), m.Runtime
	u := &unit{name: store.Main}
	u.udp = m.UDP()
	u.port, u.path, u.log = m.Port, m.Health, filepath.Join(s.dir(srv.saved.ID), "logs", "server.log")
	u.restart, u.stop = "always", stopTimeout
	if m.Runtime == manifest.Distro {
		u.hash = hash(append([]string{m.Runtime, m.Distro, m.Dir}, m.Install...)...)
	} else if len(m.Install) > 0 {
		u.hash = hash(append([]string{m.Dir}, m.Install...)...)
	}
	spec := func(script string) (runtime.Spec, error) {
		dir := filepath.Join(s.dir(srv.saved.ID), "files")
		if m.Dir != "" {
			dir = m.Dir
			if dir == "~" || strings.HasPrefix(dir, "~/") {
				dir = filepath.Join(s.cfg.Home, dir[1:])
			}
		}
		env := append(slices.Clone(s.cfg.Env), fmt.Sprintf("PORT=%d", m.Port))
		for k, v := range m.Env {
			env = append(env, k+"="+v)
		}
		return runtime.Spec{Script: script, Dir: dir, LogPath: u.log, Env: env}, nil
	}
	if m.Runtime == manifest.Distro {
		s.distro(srv, u, m, spec)
		srv.set([]*unit{u})
		return
	}
	u.prepare = func() (runtime.Spec, error) {
		if u.hash == "" {
			return spec(":") // the install steps were removed
		}
		return spec("set -e\n" + strings.Join(m.Install, "\n"))
	}
	u.start = func() (runtime.Spec, error) { return spec(m.Start) }
	srv.set([]*unit{u})
}

// $1 is the name of the container, $2 its image and $3 the commands that run once inside.
const distroScript = packages.Script + `set -e
command -v proot-distro > /dev/null || get proot-distro
proot-distro remove "$1" > /dev/null 2>&1 || true
proot-distro install --name "$1" "$2"
name=$1
script=$3
shift 3
exec proot-distro login "$@" "$name" -- /bin/sh -c "$script"`

// folder is where a distribution sees the folder of its server.
const folder = "/srv"

func distroName(id string) string { return "phone-" + id }

// distro runs a native server inside a Linux distribution of its own. It sees the folder of the server and nothing else
// of Termux.
func (s *Supervisor) distro(srv *server, u *unit, m manifest.Manifest, spec func(string) (runtime.Spec, error)) {
	name := distroName(srv.saved.ID)
	inside := func() ([]string, runtime.Spec, error) {
		out, err := spec(":")
		if err == nil {
			err = os.MkdirAll(out.Dir, 0o700) // it cannot be shown inside otherwise
		}
		options := []string{"--isolated", "--bind", out.Dir + ":" + folder, "--work-dir", folder, "--env", fmt.Sprintf("PORT=%d", m.Port)}
		for _, k := range slices.Sorted(maps.Keys(m.Env)) {
			options = append(options, "--env", k+"="+m.Env[k])
		}
		return options, out, err
	}
	u.prepare = func() (runtime.Spec, error) {
		options, out, err := inside()
		if err == nil && s.cfg.Free != nil && s.cfg.Free() < distroSize+images.Reserve {
			err = images.ErrSpace
		}
		install := "set -e\n" + strings.Join(append(slices.Clone(m.Install), ":"), "\n")
		out.Args = append([]string{s.cfg.Shell, "-c", distroScript, "agent", name, m.Distro, install}, options...)
		return out, err
	}
	u.start = func() (runtime.Spec, error) {
		options, out, err := inside()
		out.Args = append([]string{s.cfg.Shell, "-c", `name=$1; script=$2; shift 2; exec proot-distro login "$@" "$name" -- /bin/sh -c "$script"`,
			"agent", name, m.Start}, options...)
		return out, err
	}
}

// distroSize is about what a small distribution needs.
const distroSize = 500 << 20

// $1 is the name of the container and $2 its image. Then follow pairs: a folder of the image, and the volume that gets
// its files if it is new, as Docker does it.
const createScript = `set -e
name=$1
image=$2
shift 2
"$UDOCKER" --quiet rm -f "$name" > /dev/null 2>&1 || true
"$UDOCKER" --quiet create --name="$name" "$image"
root="$UDOCKER_DIR/containers/$name/ROOT"
while [ $# -gt 0 ]; do
  if [ -d "$root$1" ] && [ ! -L "$root$1" ] && [ ! -e "$2" ]; then
    mkdir -p "$(dirname "$2")"
    rm -rf "$2.new"
    cp -a "$root$1" "$2.new"
    chmod u+rwx "$2.new"
    mv "$2.new" "$2"
  fi
  shift 2
done`

func (s *Supervisor) container(srv *server, service string) string {
	return srv.saved.ID + "-" + srv.saved.Key + "-" + service
}

func (s *Supervisor) containers(srv *server, p compose.Project) {
	srv.project = p
	srv.name, srv.main, srv.port, srv.ports, srv.join = srv.saved.Name, p.Main, p.Port, p.Ports, p.Join
	srv.udp, srv.udpPorts = p.UDP, p.UDPPorts
	srv.issues, srv.secrets = p.Issues, p.Secrets
	units := []*unit{}
	for _, c := range p.Services {
		u := &unit{name: c.Name}
		u.port, u.udp, u.needs, u.stop = c.Port, c.UDP, c.Needs, c.StopTime
		u.restart, u.retries = c.Restart, c.Retries
		if c.Name == p.Main {
			u.path = p.Health
		}
		u.log = filepath.Join(s.dir(srv.saved.ID), "logs", c.Name+".log")
		u.image, u.imageID, u.missing, u.check = c.Ref, c.Image.ID, c.Missing, c.Check
		name := s.container(srv, c.Name)
		seeds := []string{}
		for _, m := range c.Mounts {
			if m.Seed {
				seeds = append(seeds, m.Target, m.Host)
			}
		}
		if !c.Missing {
			u.hash = hash(append([]string{c.Image.ID}, seeds...)...)
		}
		spec := func(args ...string) runtime.Spec {
			return runtime.Spec{Args: args, Dir: s.dir(srv.saved.ID), LogPath: u.log, Env: append(slices.Clone(s.cfg.Env), "UDOCKER="+s.cfg.Udocker())}
		}
		u.prepare = func() (runtime.Spec, error) {
			if c.Missing {
				return runtime.Spec{}, errors.New("its image is missing")
			}
			if s.cfg.Free != nil && s.cfg.Free() < uint64(c.Image.Size)+images.Reserve {
				return runtime.Spec{}, images.ErrSpace
			}
			return spec(append([]string{s.cfg.Shell, "-c", createScript, "agent", name, c.Image.Internal()}, seeds...)...), nil
		}
		run := func(command []string) runtime.Spec {
			args := []string{s.cfg.Udocker(), "--quiet", "run", "--nobanner", "-v", filepath.Join(s.runDir(srv), "hosts") + ":/etc/hosts"}
			for _, m := range c.Mounts {
				args = append(args, "-v", m.Host+":"+m.Target)
			}
			for _, e := range c.Env {
				args = append(args, "-e", e)
			}
			if c.User != "" {
				args = append(args, "--user="+c.User)
			}
			if c.Dir != "" {
				args = append(args, "--workdir="+c.Dir)
			}
			// udocker splits this one option at spaces.
			if command[0] == "" || strings.ContainsAny(command[0], " \t\n") {
				command = append([]string{"env"}, command...)
			}
			args = append(args, "--entrypoint="+command[0], name)
			return spec(append(args, command[1:]...)...)
		}
		u.start = func() (runtime.Spec, error) {
			if s.cfg.Udocker() == "" {
				return runtime.Spec{}, images.ErrSetup
			}
			for _, m := range c.Mounts {
				if m.Create {
					if err := os.MkdirAll(m.Host, 0o700); err != nil {
						return runtime.Spec{}, err
					}
				}
			}
			if err := s.certify(srv, c.Mounts); err != nil {
				return runtime.Spec{}, err
			}
			return run(c.Args), nil
		}
		u.ask = func() runtime.Spec {
			sp := run(c.Check.Test)
			sp.LogPath = os.DevNull
			return sp
		}
		units = append(units, u)
	}
	srv.set(units)
}

func (s *Supervisor) runDir(srv *server) string { return filepath.Join(s.dir(srv.saved.ID), "run") }

// write puts the files that the containers of a project need in place.
func (s *Supervisor) write(srv *server) error {
	if srv.saved.Kind != store.Compose {
		return nil
	}
	if err := os.MkdirAll(s.runDir(srv), 0o700); err != nil {
		return err
	}
	if err := store.WriteFile(filepath.Join(s.runDir(srv), "hosts"), []byte(srv.project.Hosts), 0o644); err != nil {
		return err
	}
	for path, text := range srv.project.Files {
		if err := store.WriteFile(path, []byte(text), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// certify makes the folder for the certificate, which must not take from a new volume the files of its image: it gets
// them only while it does not exist. A unit whose own mounts show the folder gets the certificate all the same.
func (s *Supervisor) certify(srv *server, mounts []compose.Mount) error {
	tls := srv.project.TLS
	if tls == "" || s.cfg.Certify == nil {
		return nil
	}
	shown := slices.ContainsFunc(mounts, func(m compose.Mount) bool { return within(tls, m.Host) || within(m.Host, tls) })
	if !shown && srv.unseeded(tls) {
		return nil // a later start makes it
	}
	if err := s.cfg.Certify(tls, s.address); err != nil {
		return fmt.Errorf("cannot make the certificate: %w", err)
	}
	return nil
}

// unseeded says whether a volume around the folder still waits for the container that fills it.
func (srv *server) unseeded(dir string) bool {
	for _, c := range srv.project.Services {
		if u := srv.unit(c.Name); u == nil || u.saved.Installed == u.hash {
			continue
		}
		for _, m := range c.Mounts {
			if m.Seed && within(dir, m.Host) {
				if _, err := os.Stat(m.Host); errors.Is(err, fs.ErrNotExist) {
					return true
				}
			}
		}
	}
	return false
}

// within says whether a path is a folder or something inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}
