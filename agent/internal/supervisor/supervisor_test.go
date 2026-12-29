package supervisor

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/manifest"
	"agent/internal/runtime"
	"agent/internal/store"
)

const web = "id: web\nstart: run\nport: 8080\nhealth: /health\n"

type env struct {
	t      *testing.T
	s      *Supervisor
	rt     *runtime.Fake
	now    time.Time
	probe  error
	scheme string
	free   bool
	root   string
}

func newEnv(t *testing.T) *env {
	e := &env{t: t, rt: runtime.NewFake(), now: time.Unix(1000, 0), free: true, root: t.TempDir()}
	e.reopen()
	return e
}

func (e *env) reopen() { e.open(e.config()) }

func (e *env) config() Config {
	return Config{Root: e.root, Home: "/home/me", Store: store.Store{Path: filepath.Join(e.root, "state.json")},
		Runtime: e.rt, Now: func() time.Time { return e.now },
		Probe:    func(context.Context, int, string) (string, error) { return e.scheme, e.probe },
		PortFree: func(int) bool { return e.free }}
}

func (e *env) open(c Config) {
	s, err := New(c)
	if err != nil {
		e.t.Fatal(err)
	}
	e.s = s
}

func (e *env) add(text string) {
	e.t.Helper()
	if _, err := e.s.Create(text); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) start(id string) {
	e.t.Helper()
	if _, err := e.s.Start(id); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) after(d time.Duration) {
	e.now = e.now.Add(d)
	e.s.Tick(context.Background())
}

func (e *env) want(id string, state State) Info {
	e.t.Helper()
	i, err := e.s.Get(id)
	if err != nil || i.State != state {
		e.t.Fatalf("got %q (%s) %v, want %q", i.State, i.LastError, err, state)
	}
	return i
}

func TestStartAnswerStop(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.want("web", Stopped)
	e.probe = errors.New("refused")
	e.start("web")
	e.after(time.Second)
	e.want("web", Starting)
	e.probe = nil
	e.after(time.Second)
	e.want("web", Running)
	e.s.Stop("web")
	e.want("web", Stopping)
	if _, err := e.s.Start("web"); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.want("web", Stopped)
	if len(e.rt.Started) != 1 {
		t.Fatal("a stopped server must stay stopped")
	}
}

func TestStopIsForcedAfterTheTimeout(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	e.s.Stop("web")
	e.after(stopTimeout - time.Second)
	e.want("web", Stopping)
	e.after(time.Second)
	e.after(time.Second)
	e.want("web", Stopped)
	if len(e.rt.Signals) != 2 || e.rt.Signals[0] || !e.rt.Signals[1] {
		t.Fatalf("signals %v", e.rt.Signals)
	}
}

func TestCrashesRestartWithGrowingPausesThenFail(t *testing.T) {
	e := newEnv(t)
	e.probe = errors.New("refused")
	e.add(web)
	e.start("web")
	for n := 1; n < maxCrashes; n++ {
		e.rt.Exit(e.rt.Last(), 1)
		e.after(time.Millisecond)
		if i := e.want("web", Restarting); i.Restarts != n {
			t.Fatalf("restarts %d, want %d", i.Restarts, n)
		}
		e.after(backoff(n) - time.Millisecond)
		e.want("web", Restarting)
		e.after(time.Millisecond)
		e.want("web", Starting)
	}
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Second)
	if i := e.want("web", Failed); !strings.Contains(i.LastError, "code 1") {
		t.Fatalf("error %q", i.LastError)
	}
	e.start("web")
	e.want("web", Starting)
}

func TestStableServerForgetsCrashes(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	for range maxCrashes * 2 {
		e.after(time.Second)
		e.after(stableAfter)
		e.rt.Exit(e.rt.Last(), 1)
		e.after(time.Second)
		e.want("web", Restarting)
		e.after(time.Second)
	}
}

func TestStopWhileWaitingToRestart(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Millisecond)
	e.s.Stop("web")
	e.after(time.Hour)
	e.want("web", Stopped)
}

func TestUnhealthyAndBack(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	e.after(time.Second)
	e.probe = errors.New("no")
	for range badProbes - 1 {
		e.after(probeInterval)
		e.want("web", Running)
	}
	e.after(probeInterval)
	e.want("web", Unhealthy)
	e.probe = nil
	e.after(probeInterval)
	e.want("web", Running)
}

func TestInstallRunsOnceAndAgainWhenChanged(t *testing.T) {
	e := newEnv(t)
	text := web + "install: [one, two]\n"
	e.add(text)
	run := func(want ...string) {
		t.Helper()
		before := len(e.rt.Started)
		e.start("web")
		for i, w := range want {
			if got := e.rt.Started[before+i].Script; got != w {
				t.Fatalf("script %q, want %q", got, w)
			}
			if i < len(want)-1 {
				e.want("web", Installing)
				e.rt.Exit(e.rt.Last(), 0)
				e.after(time.Second)
			}
		}
		e.s.Stop("web")
		e.rt.Exit(e.rt.Last(), 0)
		e.after(time.Second)
		e.want("web", Stopped)
	}
	run("set -e\none\ntwo", "run")
	run("run")
	if _, err := e.s.Update("web", web+"install: [three]\n"); err != nil {
		t.Fatal(err)
	}
	run("set -e\nthree", "run")
}

func TestFailedInstallDoesNotStart(t *testing.T) {
	e := newEnv(t)
	e.add(web + "install: [one]\n")
	e.start("web")
	e.rt.Exit(e.rt.Last(), 7)
	e.after(time.Second)
	e.after(time.Hour)
	e.want("web", Failed)
	if len(e.rt.Started) != 1 {
		t.Fatal("must not start")
	}
}

func TestNewAgentAdoptsOrRestarts(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	e.reopen()
	e.after(time.Second)
	e.want("web", Running)
	if len(e.rt.Started) != 1 {
		t.Fatal("a server that still runs must not start twice")
	}
	e.rt.Exit(e.rt.Last(), -1) // Android killed everything
	e.reopen()
	e.after(time.Second)
	if len(e.rt.Started) != 2 {
		t.Fatal("a killed server must start again")
	}
	e.s.Stop("web")
	e.reopen()
	e.after(time.Second)
	e.want("web", Stopping) // asked again, and it has its time
	e.after(stopTimeout)
	e.after(time.Second)
	e.want("web", Stopped)
}

func TestAnInterruptedInstallRunsAgain(t *testing.T) {
	e := newEnv(t)
	e.add(web + "install: [one]\n")
	e.start("web")
	e.reopen()
	e.after(time.Second)
	e.want("web", Installing)
	if len(e.rt.Started) != 2 {
		t.Fatalf("started %d", len(e.rt.Started))
	}
}

func TestPortConflicts(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	info, err := e.s.Create("id: other\nstart: run\nport: 8080\nhealth: /\n")
	if err != nil || len(info.Issues) != 1 || info.Issues[0].Code != "port_shared" {
		t.Fatalf("%v %v", info.Issues, err)
	}
	e.start("web")
	var invalid Invalid
	if _, err := e.s.Start("other"); !errors.As(err, &invalid) || invalid.Issues[0].Code != "port_busy" {
		t.Fatalf("got %v", err)
	}
	e2 := newEnv(t)
	e2.add(web)
	e2.free = false
	if _, err := e2.s.Start("web"); !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	e2.want("web", Stopped)
}

func TestCreateUpdateDelete(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	if _, err := e.s.Create(web); !errors.Is(err, ErrExists) {
		t.Fatalf("got %v", err)
	}
	var invalid Invalid
	if _, err := e.s.Create("id: ../../up\nstart: x\nport: 8081\n"); !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	if _, err := e.s.Update("web", strings.Replace(web, "id: web", "id: new", 1)); !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	e.start("web")
	if _, err := e.s.Update("web", web); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	if err := e.s.Delete("web"); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	e.s.Stop("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	if err := e.s.Delete("web"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "web")); !os.IsNotExist(err) {
		t.Fatal("the folder should be gone")
	}
	e.reopen()
	if len(e.s.List()) != 0 {
		t.Fatal("it should stay deleted")
	}
}

func TestStartErrorIsShown(t *testing.T) {
	e := newEnv(t)
	e.add(web + "dir: ~/missing\n")
	e.rt.Err = errors.New("no such folder")
	e.start("web")
	if i := e.want("web", Failed); !strings.Contains(i.LastError, "no such folder") {
		t.Fatalf("error %q", i.LastError)
	}
}

func TestEnvironmentAndFolder(t *testing.T) {
	e := newEnv(t)
	e.add(web + "dir: ~/mine\nenv: {MODE: fast}\n")
	e.start("web")
	got := e.rt.Started[0]
	if got.Dir != "/home/me/mine" || strings.Join(got.Env, " ") != "PORT=8080 MODE=fast" {
		t.Fatalf("got %+v", got)
	}
}

func TestTheProtocolThatAnswers(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.scheme = "https"
	e.start("web")
	if i := e.want("web", Starting); i.Scheme != "" {
		t.Fatal("nothing answered yet")
	}
	e.after(time.Second)
	if i := e.want("web", Running); i.Scheme != "https" {
		t.Fatalf("%q", i.Scheme)
	}
	e.scheme, e.probe = "", errors.New("busy") // one bad answer changes nothing
	e.after(probeInterval)
	if i := e.want("web", Running); i.Scheme != "https" {
		t.Fatalf("%q", i.Scheme)
	}
	e.scheme, e.probe = "http", nil // its settings were changed
	e.after(probeInterval)
	if i := e.want("web", Running); i.Scheme != "http" {
		t.Fatalf("%q", i.Scheme)
	}
	e.scheme = ""
	e.s.Restart("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	if i := e.want("web", Starting); i.Scheme != "" {
		t.Fatal("the old process does not count")
	}
	e.after(time.Second)
	e.after(time.Second)
	if i := e.want("web", Running); i.Scheme != "" {
		t.Fatal("the new process said nothing yet")
	}
}

func TestAFailedSaveIsTriedAgain(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e := newEnv(t)
	e.probe = errors.New("refused") // it stays "starting"
	e.add(web)
	e.start("web")
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Millisecond)
	saved := func() int {
		state, err := e.s.cfg.Store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if p := state.Projects[0].Units[store.Main].Process; p != nil {
			return p.PID
		}
		return 0
	}
	warned := func() bool {
		return slices.ContainsFunc(e.want("web", Starting).Issues, func(i manifest.Issue) bool { return i.Code == "state_unsaved" })
	}
	file := e.s.cfg.Store.Path
	broken := filepath.Join(e.root, "missing", "state.json") // writing fails, as with a full storage

	e.s.cfg.Store.Path = broken
	e.after(backoff(1)) // the crashed server starts again
	pid := e.rt.Last()
	if !warned() {
		t.Fatal("the user is not told")
	}
	e.after(saveRetry) // fails again
	e.s.cfg.Store.Path = file
	e.after(saveRetry - time.Millisecond)
	if got := saved(); got == pid || !warned() {
		t.Fatalf("saved %d too early", got)
	}
	e.after(time.Millisecond) // nothing else has changed
	if got := saved(); got != pid || warned() {
		t.Fatalf("saved %d, want %d", got, pid)
	}
	if n := strings.Count(out.String(), "cannot save the state"); n != 1 {
		t.Fatalf("logged %d times: %s", n, out.String())
	}

	// A call that reports the failure itself is tried again as well.
	e.s.cfg.Store.Path = broken
	if _, err := e.s.Stop("web"); err == nil {
		t.Fatal("the failure must be reported")
	}
	e.s.cfg.Store.Path = file
	e.after(saveRetry)
	if state, err := e.s.cfg.Store.Load(); err != nil || state.Projects[0].Wanted {
		t.Fatalf("the stop was not saved: %v", err)
	}
}
