package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/images"
	"agent/internal/runtime"
	"agent/internal/store"
	"agent/internal/supervisor"
)

const compose = "services: {web: {image: 'web:dev', ports: ['8080']}}\n"

type env struct {
	*Manager
	t          *testing.T
	repo, home string
}

func newEnv(t *testing.T) *env {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("there is no git")
	}
	home := t.TempDir()
	native := runtime.NewNative("/bin/sh")
	s, err := supervisor.New(supervisor.Config{Root: home + "/projects", Home: home, Store: store.Store{Path: home + "/state.json"}, Runtime: native,
		Now: time.Now, PortFree: func(int) bool { return true }, Probe: func(context.Context, int, string) (string, error) { return "", nil }})
	if err != nil {
		t.Fatal(err)
	}
	os.Mkdir(home+"/projects", 0o700)
	e := &env{&Manager{Dir: home + "/git", Shell: "/bin/sh", Env: os.Environ(), Runtime: native, Servers: s, Free: func() uint64 { return 1 << 40 }, Allow: "file"}, t, home + "/repo", home}
	os.Mkdir(e.repo, 0o700)
	e.git("init", "-q", "-b", "main")
	return e
}

func (e *env) git(args ...string) {
	e.t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	c.Dir = e.repo
	if out, err := c.CombinedOutput(); err != nil {
		e.t.Fatal(err, string(out))
	}
}

func put2(dir, name, text string) {
	os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
	os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
}

func (e *env) commit(files map[string]string) {
	e.t.Helper()
	for name, text := range files {
		if text == "" {
			os.Remove(filepath.Join(e.repo, name))
		} else {
			put2(e.repo, name, text)
		}
	}
	e.git("add", "-A", "-f")
	e.git("commit", "-q", "-m", "x")
}

func (e *env) wait() Job {
	e.t.Helper()
	for range 1000 {
		e.Tick()
		if j, err := e.Job(); err != nil {
			e.t.Fatal(err)
		} else if j.State != "running" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("still running")
	return Job{}
}

func (e *env) file(name string) string {
	b, err := os.ReadFile(filepath.Join(e.home, "projects/demo", name))
	if err != nil {
		return "missing"
	}
	return string(b)
}

func TestCloneAndUpdate(t *testing.T) {
	e := newEnv(t)
	e.commit(map[string]string{"docker-compose.yml": compose, ".env.example": "MODE=1\n", "conf/a": "a1", "conf/b": "b1", "conf/gone": "g", "volumes/data/seed": "s1", "run/hosts": "evil"})
	os.Symlink("/etc/passwd", e.repo+"/link")
	e.git("add", "-A")
	e.git("commit", "-q", "-m", "link")
	if err := e.Add(Request{ID: "demo", Name: "Demo", URL: "file://" + e.repo}); err != nil {
		t.Fatal(err)
	}
	if err := e.Add(Request{ID: "b", URL: "file://" + e.repo}); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if j := e.wait(); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	i, err := e.Servers.Get("demo")
	if err != nil || i.Source == nil || len(i.Source.Commit) != 40 || len(i.Services) != 1 {
		t.Fatalf("%+v %v", i, err)
	}
	if e.file(".env") != "MODE=1\n" || e.file("compose.yaml") != compose || e.file("run/hosts") != "missing" || e.file(".git/config") != "missing" || strings.Contains(e.file("link"), "root:") {
		t.Fatal("wrong files")
	}
	if err := e.Add(Request{ID: "demo", URL: "file://" + e.repo}); !errors.Is(err, supervisor.ErrExists) {
		t.Fatal(err)
	}

	dir := e.home + "/projects/demo"
	put2(dir, ".env", "MODE=mine\n")
	put2(dir, "conf/b", "mine")
	put2(dir, "volumes/data/seed", "played")
	e.commit(map[string]string{"conf/a": "a2", "conf/b": "b2", "conf/gone": "", "conf/new": "n", ".env": "MODE=repo\n", "volumes/data/seed": "s2"})
	if err := e.Update("demo"); err != nil {
		t.Fatal(err)
	}
	j := e.wait()
	if j.State != "done" || !slices.Equal(j.Kept, []string{"conf/b"}) {
		t.Fatalf("%+v", j)
	}
	for name, want := range map[string]string{"conf/a": "a2", "conf/b": "mine", "conf/gone": "missing", "conf/new": "n", ".env": "MODE=mine\n", "volumes/data/seed": "played"} {
		if got := e.file(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	now, _ := e.Servers.Get("demo")
	if now.Source.Commit == i.Source.Commit {
		t.Fatal("must be the new commit")
	}
	e.Update("demo")
	if j := e.wait(); !slices.Equal(j.Kept, []string{"conf/b"}) {
		t.Fatal("must be said again", j.Kept)
	}
}

func TestBadRepositories(t *testing.T) {
	e := newEnv(t)
	e.commit(map[string]string{"README": "x"})
	for _, url := range []string{"file://" + e.repo, "file:///nothing"} {
		if err := e.Add(Request{ID: "demo", URL: url}); err != nil {
			t.Fatal(err)
		}
		if j := e.wait(); j.State != "failed" || j.Error == "" || e.Servers.Exists("demo") {
			t.Fatalf("%+v", j)
		}
	}
	m := &Manager{}
	for _, r := range []Request{{ID: "a", URL: "ssh://x/y"}, {ID: "a", URL: "--upload-pack=x"}, {ID: "a", URL: "https://u:p@x/y"}, {ID: "../a", URL: "https://x/y"}, {ID: "a", URL: "https://x/y", Branch: "--x"}, {ID: "a", URL: "ext::sh -c x"}} {
		if m.check(&r) == nil {
			t.Errorf("%+v must be refused", r)
		}
	}
}

func TestCancelAndNoSpace(t *testing.T) {
	e := newEnv(t)
	e.Shell = e.home + "/shell"
	os.WriteFile(e.Shell, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700) // a clone that hangs
	if err := e.Cancel(); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	add := func() {
		if err := e.Add(Request{ID: "demo", URL: "file://" + e.repo}); err != nil {
			t.Fatal(err)
		}
	}
	add()
	if err := e.Cancel(); err != nil {
		t.Fatal(err)
	}
	if j := e.wait(); j.State != "failed" || j.Error != "cancelled" {
		t.Fatalf("%+v", j)
	}
	add() // the next task is not refused
	e.Free = func() uint64 { return 0 }
	if j := e.wait(); j.Error != images.ErrSpace.Error() {
		t.Fatalf("%+v", j)
	}
}
