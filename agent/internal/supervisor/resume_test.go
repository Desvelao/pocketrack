package supervisor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/compose"
	"agent/internal/runtime"
	"agent/internal/store"
)

// edit replaces the Compose file while the agent is not running.
func (e *composeEnv) edit(text string) {
	e.t.Helper()
	if err := e.s.WriteFile("demo", compose.File, text); err != nil {
		e.t.Fatal(err)
	}
}

// untouched says that a new agent left both processes alone and started nothing.
func (e *composeEnv) untouched(n int) {
	e.t.Helper()
	e.after(time.Second)
	e.after(time.Second)
	if len(e.rt.Signals) != 0 {
		e.t.Fatalf("signals %v", e.rt.Signals)
	}
	for _, spec := range e.rt.Started[n:] {
		if !slices.Contains(spec.Args, "--entrypoint=ready") { // the health check of db
			e.t.Fatalf("started %v", spec.Args)
		}
		e.rt.Exit(e.rt.Last(), 0)
	}
	e.after(time.Second)
}

func TestAChangeWhileTheAgentIsGoneWaitsForTheNextStart(t *testing.T) {
	for name, c := range map[string]struct {
		change   func(*composeEnv)
		outdated bool
	}{
		"another build": {func(e *composeEnv) { e.shelf.id = buildB }, true},
		"another volume": {func(e *composeEnv) {
			e.edit(strings.Replace(pair, `["data:/data"]`, `["data:/data", "./more:/more"]`, 1))
		}, false},
		"blocked": {func(e *composeEnv) {
			e.edit(strings.Replace(pair, "    image: db\n", "    image: db\n    privileged: true\n", 1))
		}, false},
		"missing image":   {func(e *composeEnv) { e.shelf.names = nil }, false},
		"syntax error":    {func(e *composeEnv) { e.edit("services: [") }, false},
		"renamed service": {func(e *composeEnv) { e.edit(strings.ReplaceAll(pair, "db", "store")) }, false},
		"added service":   {func(e *composeEnv) { e.edit(strings.Replace(pair, "  db:\n", "  extra: {image: db}\n  db:\n", 1)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(pair)
			db, web := e.running()
			gameRun, dbRun := e.rt.Started[web-101], e.rt.Started[db-101]
			c.change(e)
			n := len(e.rt.Started)
			e.again()
			e.untouched(n)
			i := e.want("demo", Running)
			if i.Port != 8080 || len(i.Services) != 2 || i.Services[1].Outdated != c.outdated {
				t.Fatalf("%+v", i)
			}

			// A crashed service comes back as it was.
			for pid, was := range map[int][]string{db: dbRun.Args, web: gameRun.Args} {
				n = len(e.rt.Started)
				e.rt.Exit(pid, 1)
				e.after(time.Millisecond)
				e.after(time.Second)
				if !slices.ContainsFunc(e.rt.Started[n:], func(s runtime.Spec) bool { return slices.Equal(s.Args, was) }) || e.preparing() {
					t.Fatalf("%v", e.rt.Started[n:])
				}
			}
			if _, err := os.Stat(filepath.Join(e.root, "demo", "more")); err == nil {
				t.Fatal("the new volume has to wait for its image")
			}
		})
	}
}

func TestAServerWithAnUnusableFileCanBeStoppedGently(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	db, web := e.running()
	log := filepath.Join(e.root, "demo", "logs", "web.log")
	os.WriteFile(log, []byte("password hunter22\n"), 0o600)
	e.edit("services: [")
	n := len(e.rt.Started)
	e.again()
	e.untouched(n)
	if i := e.want("demo", Running); i.Issues[0].Code != "syntax" || !i.TLS {
		t.Fatalf("%+v", i)
	}
	if text, err := e.s.Logs("demo", "", 1000); err != nil || strings.Contains(text, "hunter22") {
		t.Fatal(text, err)
	}
	if err := e.s.SetAddress("192.168.1.2"); err != nil || e.certs[len(e.certs)-1] != "192.168.1.2" {
		t.Fatal(err, e.certs)
	}
	e.s.Stop("demo")
	if !slices.Equal(e.rt.Signals, []bool{false}) || !e.rt.Statuses[db].Running {
		t.Fatal("web first, and gently", e.rt.Signals)
	}
	e.after(stopTimeout)
	e.after(time.Second)
	e.after(stopTimeout)
	e.after(time.Second)
	e.want("demo", Stopped)
	if !slices.Equal(e.rt.Signals, []bool{false, true, false, true}) || e.rt.Statuses[web].Running {
		t.Fatal(e.rt.Signals)
	}
	if _, err := e.s.Start("demo"); err == nil {
		t.Fatal("the file cannot be read")
	}
}

func TestAStoppedServerThatStillRunsIsAskedToEnd(t *testing.T) {
	for name, text := range map[string]string{"same file": pair, "syntax error": "services: ["} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(strings.Replace(pair, "    restart: always\n", "    restart: always\n    stop_grace_period: 30s\n", 1))
			e.running()
			e.s.Stop("demo")
			e.edit(text)
			e.rt.Signals = nil
			e.again()
			e.after(time.Second)
			e.after(20 * time.Second) // web has 30
			if !slices.Equal(e.rt.Signals, []bool{false}) {
				t.Fatal(e.rt.Signals)
			}
			e.after(10 * time.Second)
			if !slices.Equal(e.rt.Signals, []bool{false, true}) {
				t.Fatal(e.rt.Signals)
			}
		})
	}
}

func TestAPreparationIsNotAdoptedAsAServer(t *testing.T) {
	for name, text := range map[string]string{"same file": pair, "syntax error": "services: ["} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(pair)
			e.start("demo")
			e.rt.Exit(e.rt.Last(), 0) // the container of db is made
			e.after(time.Second)
			e.after(time.Second)
			e.rt.Exit(e.rt.Last(), 0) // its check
			e.after(time.Second)
			e.service("web", Installing)
			preparation := e.rt.Last()
			e.edit(text)
			n := len(e.rt.Started)
			e.again()
			if !slices.Equal(e.rt.Signals, []bool{true}) || e.rt.Statuses[preparation].Running {
				t.Fatal(e.rt.Signals)
			}
			e.after(time.Second)
			if text == pair {
				e.service("web", Waiting) // for db, as before
				e.rt.Exit(e.rt.Last(), 0) // its check
				e.after(time.Second)
				e.service("web", Installing)
				if !e.preparing() || len(e.rt.Started) == n {
					t.Fatalf("%v", e.args())
				}
				return
			}
			// It cannot be prepared and the server is nothing without it, so db is asked to end.
			if i := e.want("demo", Stopping); !strings.HasPrefix(i.LastError, "web: cannot start") {
				t.Fatalf("%q", i.LastError)
			}
			if e.rt.Signals[len(e.rt.Signals)-1] { // the last one asks db
				t.Fatal(e.rt.Signals)
			}
		})
	}
}

func TestTheNextStartUsesTheChange(t *testing.T) {
	e := newCompose(t)
	e.create(single)
	e.start("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.shelf.id = buildB
	e.again()
	e.s.Restart("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.after(time.Second)
	if !e.preparing() {
		t.Fatalf("%v", e.args())
	}
}

func TestANativeServerKeepsRunningWithoutItsManifest(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	st := e.saved()
	st.Projects[0].Manifest = "{" // as if a newer agent could not read it
	e.write(st)
	e.reopen()
	e.after(time.Second)
	if i := e.want("web", Running); i.Port != 8080 || i.LastError == "" {
		t.Fatalf("%+v", i)
	}
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Millisecond)
	e.after(time.Second)
	if got := e.rt.Started[1].Script; got != "run" {
		t.Fatalf("%q", got)
	}
}

func (e *env) write(st store.State) {
	e.t.Helper()
	if err := (store.Store{Path: filepath.Join(e.root, "state.json")}).Save(st); err != nil {
		e.t.Fatal(err)
	}
}

func TestARepairedFileDoesNotStartAStoppedServer(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	db, web := e.running()
	e.rt.Statuses[db], e.rt.Statuses[web] = runtime.Status{}, runtime.Status{} // as after a reboot
	e.edit("services: [")
	e.again()
	for name, u := range e.saved().Projects[0].Units {
		if u.Process != nil {
			t.Fatalf("%s still has %+v", name, u.Process)
		}
	}
	e.edit(pair)
	n := len(e.rt.Started)
	e.want("demo", Failed)
	for range 3 {
		e.after(time.Second)
	}
	e.want("demo", Failed)
	if len(e.rt.Started) != n {
		t.Fatalf("started %v", e.args())
	}
}
