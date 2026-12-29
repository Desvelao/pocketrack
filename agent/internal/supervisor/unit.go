package supervisor

import (
	"fmt"
	"time"

	"agent/internal/compose"
	"agent/internal/images"
	"agent/internal/logs"
	"agent/internal/manifest"
	"agent/internal/runtime"
	"agent/internal/store"
)

// plan says how to run a unit. It is made again before every start of the server.
type plan struct {
	port    int // 0 if nothing can be asked
	path    string
	log     string
	needs   []compose.Dependency
	restart string
	retries int // limit of "on-failure", or 0
	stop    time.Duration
	check   *images.Healthcheck
	image   string // for the app
	missing bool
	imageID string // the build that it runs

	hash    string                       // what the preparation is made from, or empty
	prepare func() (runtime.Spec, error) // runs once for every hash
	start   func() (runtime.Spec, error)
	ask     func() runtime.Spec // runs the check
}

// unit is one process of a server: the only one of a native server, or a container.
type unit struct {
	plan
	name       string
	saved      store.Unit
	state      State
	installing bool
	startedAt  time.Time
	answered   bool
	bad        int
	lastProbe  time.Time
	udp        bool   // port is one of UDP, so only the process and its check say whether it works
	scheme     string // that answered, of the process that runs now
	crashes    int
	failures   int // the crashes that the restart policy counts: not those by a signal
	restarts   int
	retryAt    time.Time
	signalled  bool
	killAt     time.Time
	lastError  string
	checking   *runtime.Handle
	checkedAt  time.Time
	run        int // changes with every process, so that a late probe is ignored
}

func (u *unit) up() bool { return u.saved.Process != nil && !u.installing }

// ready says whether a service that needs this one can start.
func (u *unit) ready(d compose.Dependency) bool {
	switch {
	case !d.Required && u.state == Failed:
		return true
	case d.Completed:
		return u.saved.Finished
	case d.Healthy:
		return u.state == Running || u.saved.Finished
	default:
		return u.up() || u.saved.Finished
	}
}

func (srv *server) unit(name string) *unit {
	for _, u := range srv.units {
		if u.name == name {
			return u
		}
	}
	return nil
}

func (srv *server) canStart(u *unit) bool {
	for _, d := range u.needs {
		if other := srv.unit(d.Service); other != nil && !other.ready(d) {
			return false
		}
	}
	return true
}

// begin starts every unit that waits for nothing.
func (s *Supervisor) begin(srv *server) (changed bool) {
	for _, u := range srv.units {
		if srv.saved.Wanted && u.state == Waiting && srv.canStart(u) {
			s.launch(srv, u)
			changed = true
		}
	}
	return changed
}

func (s *Supervisor) launch(srv *server, u *unit) {
	u.installing = u.hash != u.saved.Installed
	make, state := u.start, Starting
	if u.installing {
		make, state = u.prepare, Installing
	}
	spec, err := make()
	if err == nil && u.installing {
		// The preparation destroys what the last one made, and Android may kill the agent at any moment. So it is on
		// disk that nothing is installed before it starts.
		before := u.saved
		u.saved.Installed, u.saved.Made, u.saved.Run = "", true, nil
		if err = s.save(); err != nil {
			u.saved = before // nothing was touched
		}
	}
	var h runtime.Handle
	if err == nil {
		logs.Rotate(u.log, logs.Limit)
		h, err = s.cfg.Runtime.Start(spec)
	}
	u.run++
	u.scheme = ""
	u.answered, u.bad, u.lastProbe, u.checkedAt, u.signalled = false, 0, time.Time{}, time.Time{}, false
	if err != nil {
		s.fail(srv, u, "cannot start: "+err.Error())
		return
	}
	u.saved.Process, u.state, u.startedAt = &h, state, s.cfg.Now()
	if !u.installing {
		u.saved.Run = s.record(u, spec)
	}
}

// fail gives a unit up, and the whole server if it cannot work without it.
func (s *Supervisor) fail(srv *server, u *unit, why string) {
	u.saved.Process, u.state, u.lastError = nil, Failed, why
	s.endCheck(u)
	needed := u.name == srv.main
	for _, other := range srv.units {
		for _, d := range other.needs {
			needed = needed || d.Service == u.name && d.Required && !other.up()
		}
	}
	if needed {
		if srv.saved.Kind == store.Compose {
			why = u.name + ": " + why
		}
		srv.saved.Wanted, srv.failed = false, why
		s.end(srv)
	}
}

// end asks the units to stop. One that others need waits until those are gone.
func (s *Supervisor) end(srv *server) {
	for _, u := range srv.units {
		s.endCheck(u)
		if u.saved.Process == nil {
			if u.state != Failed && u.state != Done {
				u.state = Stopped
			}
			continue
		}
		u.state = Stopping
		if u.signalled || srv.needed(u) {
			continue
		}
		s.cfg.Runtime.Signal(*u.saved.Process, false)
		u.signalled, u.killAt = true, s.cfg.Now().Add(u.stop)
	}
}

func (srv *server) needed(u *unit) bool {
	for _, other := range srv.units {
		if other.saved.Process == nil {
			continue
		}
		for _, d := range other.needs {
			if d.Service == u.name {
				return true
			}
		}
	}
	return false
}

func (s *Supervisor) endCheck(u *unit) {
	if u.checking != nil {
		s.cfg.Runtime.Signal(*u.checking, true)
		u.checking = nil
	}
}

func (u *unit) probed(err error, now time.Time) {
	if err == nil {
		u.state, u.answered, u.bad, u.lastError = Running, true, 0, ""
		return
	}
	u.bad++
	if u.answered && u.bad >= badProbes || !u.answered && now.Sub(u.startedAt) >= startTimeout {
		u.state, u.lastError = Unhealthy, "it does not answer: "+err.Error()
	}
}

// look runs the check of a container until it succeeds once. Later the open port is enough: a check starts a program
// in the container, which costs too much battery to do it all day.
func (s *Supervisor) look(u *unit, now time.Time) {
	if u.checking == nil {
		if u.checkedAt.IsZero() || now.Sub(u.checkedAt) >= checkInterval {
			u.checkedAt = now
			if h, err := s.cfg.Runtime.Start(u.ask()); err != nil {
				u.probed(err, now)
			} else {
				u.checking = &h
			}
		}
		return
	}
	st := s.cfg.Runtime.Status(*u.checking)
	if st.Running {
		if now.Sub(u.checkedAt) > u.check.Timeout {
			s.endCheck(u)
			u.probed(fmt.Errorf("the check takes too long"), now)
		}
		return
	}
	if st.Leftover {
		s.cfg.Runtime.Signal(*u.checking, true)
	}
	u.checking, u.checkedAt = nil, now
	if st.ExitCode != nil && *st.ExitCode == 0 {
		u.probed(nil, now)
	} else {
		u.probed(fmt.Errorf("the check failed%s", codeText(st)), now)
	}
}

// step reports whether something that is saved has changed.
func (s *Supervisor) step(srv *server, u *unit, now time.Time) bool {
	if u.saved.Process == nil {
		if srv.saved.Wanted && u.state == Restarting && !now.Before(u.retryAt) {
			s.launch(srv, u)
			return true
		}
		return false
	}
	h := *u.saved.Process
	st := s.cfg.Runtime.Status(h)
	if u.state == Stopping {
		if !st.Running && !st.Leftover {
			u.saved.Process, u.state = nil, Stopped
			return true
		}
		if u.signalled && !now.Before(u.killAt) {
			s.cfg.Runtime.Signal(h, true)
		}
		return false
	}
	if st.Running {
		if u.state == Running && now.Sub(u.startedAt) >= stableAfter {
			u.crashes, u.failures = 0, 0
		}
		if err := logs.Rotate(u.log, logs.Limit); err != nil {
			u.lastError = "cannot shorten the log: " + err.Error()
		}
		if !u.installing && !u.answered {
			if u.check != nil {
				s.look(u, now)
			} else if u.port == 0 || u.udp {
				u.probed(nil, now) // there is nothing to ask
			}
		}
		return false
	}
	if st.Leftover {
		// Its children would keep the port. Look again at the next tick.
		s.cfg.Runtime.Signal(h, true)
		return false
	}
	u.saved.Process = nil
	s.endCheck(u)
	if u.installing {
		if st.ExitCode != nil && *st.ExitCode == 0 {
			u.saved.Installed = u.hash
			s.launch(srv, u)
		} else {
			s.fail(srv, u, "the installation failed"+codeText(st)+". See the log")
		}
		return true
	}
	// Android kills with a signal, and then the policy does not count. A shell reports signals as 128 and more.
	killed := st.ExitCode == nil || *st.ExitCode < 0 || *st.ExitCode > 128
	if !killed && (u.restart == "no" || u.restart == "" || u.restart == "on-failure" && *st.ExitCode == 0) {
		if *st.ExitCode == 0 {
			u.saved.Finished, u.state, u.lastError = true, Done, ""
		} else {
			s.fail(srv, u, "it ended by itself"+codeText(st)+". See the log")
		}
		return true
	}
	u.crashes++
	if !killed {
		u.failures++
	}
	why := "it ended by itself" + codeText(st)
	// The limit of the policy can only be stricter than that of the agent.
	limited := u.retries > 0 && u.failures > u.retries
	if limited || u.crashes >= maxCrashes {
		times := u.crashes
		if limited {
			times = u.failures
		}
		s.fail(srv, u, fmt.Sprintf("%s, %d times in a row. See the log", why, times))
		return true
	}
	u.restarts++
	u.state, u.lastError, u.retryAt = Restarting, why, now.Add(backoff(u.crashes))
	return true
}

func codeText(st runtime.Status) string {
	if st.ExitCode == nil {
		return ""
	}
	if *st.ExitCode < 0 {
		return " (killed)"
	}
	return fmt.Sprintf(" (code %d)", *st.ExitCode)
}

// backoff is 1, 2, 4... seconds.
func backoff(crashes int) time.Duration {
	return min(time.Second<<min(crashes-1, 10), maxBackoff)
}

func blocked(code, format string, args ...any) error {
	return Invalid{[]manifest.Issue{{Level: manifest.Blocked, Code: code, Message: fmt.Sprintf(format, args...)}}}
}
