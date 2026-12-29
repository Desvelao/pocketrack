package supervisor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/runtime"
	"agent/internal/store"
)

const single = "services:\n  web: {image: web, ports: [8080], restart: always}\n"

var buildA, buildB = strings.Repeat("ab", 32), strings.Repeat("cd", 32)

// peek shows what is on disk at the moment a process starts.
type peek struct {
	*runtime.Fake
	before func(runtime.Spec)
}

func (p peek) Start(s runtime.Spec) (runtime.Handle, error) {
	p.before(s)
	return p.Fake.Start(s)
}

func (e *env) saved() store.State {
	e.t.Helper()
	st, err := (store.Store{Path: filepath.Join(e.root, "state.json")}).Load()
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *env) stop(id string) {
	e.t.Helper()
	e.s.Stop(id)
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.want(id, Stopped)
}

func (e *composeEnv) preparing() bool { return slices.Contains(e.args(), createScript) }

// built has build A installed and stopped.
func built(t *testing.T) *composeEnv {
	e := newCompose(t)
	e.create(single)
	e.start("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.stop("demo")
	return e
}

func TestRollbackAfterAnUnfinishedPreparationMakesTheContainerAgain(t *testing.T) {
	for name, interrupt := range map[string]func(*composeEnv){
		"stopped": func(e *composeEnv) { e.stop("demo") },
		"failed": func(e *composeEnv) {
			e.rt.Exit(e.rt.Last(), 1)
			e.after(time.Second)
			e.want("demo", Failed)
		},
		"agent killed": func(e *composeEnv) {
			e.rt.Exit(e.rt.Last(), -1) // Android killed everything
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := built(t)
			e.shelf.id = buildB
			e.start("demo")
			if !e.preparing() {
				t.Fatal("B has to be installed")
			}
			interrupt(e)
			e.shelf.id = buildA
			n := len(e.rt.Started)
			e.again()
			if name == "agent killed" {
				e.after(time.Second)
			} else {
				e.start("demo")
			}
			if len(e.rt.Started) != n+1 || !e.preparing() {
				t.Fatalf("the container of A is gone and has to be made again: %v", e.args())
			}
		})
	}
}

func TestNothingIsInstalledOnDiskWhenAPreparationStarts(t *testing.T) {
	e := built(t)
	var seen []store.Unit
	c := e.config()
	c.Images, c.Shell, c.Udocker = e.shelf, "/bin/sh", func() string { return "/bin/udocker" }
	c.Runtime = peek{e.rt, func(runtime.Spec) { seen = append(seen, e.saved().Projects[0].Units["web"]) }}
	e.open(c)
	e.shelf.id = buildB
	e.start("demo")
	if len(seen) != 1 || seen[0].Installed != "" || !seen[0].Made {
		t.Fatalf("%+v", seen)
	}
}

func TestRevertingAFailedInstallInstallsAgain(t *testing.T) {
	e := newEnv(t)
	e.add(web + "install: [one]\n")
	e.start("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.stop("web")
	e.s.Update("web", web+"install: [two]\n")
	e.start("web")
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Second)
	e.s.Update("web", web+"install: [one]\n")
	e.start("web")
	if got := e.rt.Started[len(e.rt.Started)-1].Script; got != "set -e\none" {
		t.Fatalf("script %q", got)
	}
}

func TestNoPreparationWhileTheStateCannotBeSaved(t *testing.T) {
	e := newEnv(t)
	e.add(web + "install: [one]\n")
	e.start("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.stop("web")
	e.s.Update("web", web+"install: [two]\n")
	path := filepath.Join(e.root, "state.json")
	os.Remove(path)
	os.MkdirAll(filepath.Join(path, "in the way"), 0o700)
	n := len(e.rt.Started)
	if _, err := e.s.Start("web"); err == nil || len(e.rt.Started) != n {
		t.Fatal("nothing may be destroyed before it is saved", err)
	}
	e.want("web", Failed)
	os.RemoveAll(path)
	e.s.Update("web", web+"install: [one]\n")
	e.start("web")
	if got := e.rt.Started[n].Script; got != "run" {
		t.Fatalf("nothing was touched, but got %q", got)
	}
}

// cleaned runs the agent until it has deleted everything and returns all the commands that it ever ran.
func (e *composeEnv) cleaned() []string {
	for range 6 {
		n := len(e.rt.Started)
		e.after(time.Second)
		if len(e.rt.Started) > n {
			e.rt.Exit(e.rt.Last(), 0)
		}
	}
	var out []string
	for _, spec := range e.rt.Started {
		if !slices.Contains(spec.Args, createScript) {
			out = append(out, strings.Join(spec.Args, " "))
		}
	}
	return out
}

func TestDeletingAfterAFailedPreparationRemovesTheContainer(t *testing.T) {
	for name, remove := range map[string]func(*composeEnv){
		"server": func(e *composeEnv) {
			if err := e.s.Delete("demo"); err != nil {
				e.t.Fatal(err)
			}
		},
		"service": func(e *composeEnv) {
			if err := e.s.WriteFile("demo", "compose.yaml", strings.Replace(single, "web:", "other:", 1)); err != nil {
				e.t.Fatal(err)
			}
			e.start("demo")
			e.stop("demo")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(single)
			container := "demo-" + e.s.servers["demo"].saved.Key + "-web"
			e.start("demo")
			e.rt.Exit(e.rt.Last(), 1) // the first one, so it never was installed
			e.after(time.Second)
			e.again()
			remove(e)
			if got := e.cleaned(); !slices.Contains(got, "/bin/udocker --quiet rm -f "+container) {
				t.Fatalf("%v", got)
			}
		})
	}
}

// A state that was written before Made existed.
func TestAnOlderStateIsNotInstalledAgainAndIsStillCleanedUp(t *testing.T) {
	e := built(t)
	st := e.saved()
	u := st.Projects[0].Units["web"]
	u.Made = false // omitted, as such a state has no such field
	st.Projects[0].Units["web"] = u
	if err := (store.Store{Path: filepath.Join(e.root, "state.json")}).Save(st); err != nil {
		t.Fatal(err)
	}
	e.again()
	e.start("demo")
	if e.preparing() {
		t.Fatal("it is installed")
	}
	e.stop("demo")
	if err := e.s.Delete("demo"); err != nil {
		t.Fatal(err)
	}
	if got := e.cleaned(); !strings.Contains(got[len(got)-1], " rm -f demo-") {
		t.Fatalf("%v", got)
	}
}
