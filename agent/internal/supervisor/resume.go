package supervisor

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"agent/internal/compose"
	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/runtime"
	"agent/internal/store"
)

// ran says whether the process of a unit is the server itself and not its preparation. u is nil if the unit is no
// longer in the file. A state from before Run has no record of the start.
func ran(u *unit, saved store.Unit) bool {
	return saved.Run != nil || saved.Installed != "" || !saved.Made && (u == nil || u.hash == "")
}

// running is what a new agent needs to know about the server as it is planned now.
func (srv *server) running() *store.Running {
	return &store.Running{Main: srv.main, Port: srv.port, Ports: srv.ports, Join: srv.join, TLS: srv.project.TLS,
		Private: srv.project.Private, Secrets: srv.secrets, UDP: srv.udp, UDPs: srv.udpPorts}
}

// record is how a unit was just started.
func (s *Supervisor) record(u *unit, spec runtime.Spec) *store.Run {
	r := &store.Run{Script: spec.Script, Args: spec.Args, Dir: spec.Dir, Env: slices.Clone(spec.Env[len(s.cfg.Env):]),
		Image: u.image, ImageID: u.imageID, Port: u.port, UDP: u.udp, Path: u.path, Restart: u.restart, Retries: u.retries, Stop: u.stop}
	for _, d := range u.needs {
		r.Needs = append(r.Needs, store.Dependency(d))
	}
	if u.check != nil {
		r.Check, r.Timeout = u.ask().Args, u.check.Timeout
	}
	return r
}

// restore gives a unit the plan that it was started with.
func (s *Supervisor) restore(srv *server, u *unit, r store.Run) {
	u.image, u.imageID, u.missing = r.Image, r.ImageID, false
	u.port, u.path, u.restart, u.retries, u.stop, u.needs = r.Port, r.Path, r.Restart, r.Retries, r.Stop, nil
	u.udp = r.UDP
	// An older agent saved the value of the file, such as "on-failure:3".
	if policy, n, ok := compose.ParseRestart(r.Restart); ok {
		u.restart, u.retries = policy, max(r.Retries, n)
	}
	for _, d := range r.Needs {
		u.needs = append(u.needs, compose.Dependency(d))
	}
	spec := func() runtime.Spec {
		return runtime.Spec{Script: r.Script, Args: r.Args, Dir: r.Dir, LogPath: u.log, Env: append(slices.Clone(s.cfg.Env), r.Env...)}
	}
	u.start = func() (runtime.Spec, error) { return spec(), s.certify(srv, nil) }
	u.check, u.ask = nil, nil
	if r.Check != nil {
		u.check = &images.Healthcheck{Timeout: r.Timeout}
		u.ask = func() runtime.Spec {
			sp := spec()
			sp.Args, sp.LogPath = r.Check, os.DevNull
			return sp
		}
	}
}

// resume puts a server whose processes live on back to what it was started with: its services, their settings and
// their containers. Nothing is prepared again for what has run, so a crashed service starts as it did before. What did
// not run yet uses the files as they are now, and fails if they cannot be used.
func (s *Supervisor) resume(srv *server) {
	problem := srv.broken
	if problem == "" && manifest.HasBlocked(srv.issues) {
		problem = Invalid{srv.issues}.Error()
	}
	srv.sign = "" // it is planned anew when it has ended
	if r := srv.saved.Running; r != nil {
		srv.main, srv.port, srv.ports, srv.join = r.Main, r.Port, r.Ports, r.Join
		srv.project.TLS, srv.project.Private = r.TLS, r.Private
		srv.udp, srv.udpPorts = r.UDP, r.UDPs
		srv.secrets = append(slices.Clone(r.Secrets), srv.secrets...)
		slices.SortStableFunc(srv.secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	}
	// Services that were added to the file wait for the next start. Those that were removed are still there.
	units := slices.DeleteFunc(slices.Clone(srv.units), func(u *unit) bool {
		_, known := srv.saved.Units[u.name]
		return !known
	})
	for _, name := range slices.Sorted(maps.Keys(srv.saved.Units)) {
		if srv.unit(name) == nil {
			u := &unit{name: name, saved: srv.saved.Units[name], state: Stopped}
			u.stop, u.log = stopTimeout, filepath.Join(s.dir(srv.saved.ID), "logs", name+".log")
			units = append(units, u)
		}
	}
	for _, u := range units {
		planned := srv.unit(u.name) != nil
		switch {
		case u.saved.Run != nil:
			s.restore(srv, u, *u.saved.Run)
		case !planned || problem != "":
			why := errors.New(cmp.Or(problem, "it is no longer in the Compose file"))
			u.start, u.check = func() (runtime.Spec, error) { return runtime.Spec{}, why }, nil
		case u.saved.Process == nil || !ran(u, u.saved):
			continue // it did not run yet, or has to be prepared again
		}
		u.hash = u.saved.Installed // its container stays as it is
	}
	srv.units = units
}
