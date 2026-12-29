package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/runtime"
	"agent/internal/store"
)

func TestRestartSurvivesTheAgent(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	if _, err := e.s.Restart("web"); err != nil { // one that does not run just starts
		t.Fatal(err)
	}
	e.after(time.Second)
	e.want("web", Running)
	first := e.rt.Last()
	if i, err := e.s.Restart("web"); err != nil || i.State != Stopping {
		t.Fatal(i.State, err)
	}
	e.reopen() // killed while it waits
	e.want("web", Stopping)
	e.rt.Exit(first, 0)
	e.after(time.Second)
	e.after(time.Second)
	e.after(time.Second)
	e.want("web", Running)
	if e.rt.Last() == first {
		t.Fatal("must be a new process")
	}

	// Whoever stops it meanwhile wins.
	e.s.Restart("web")
	e.s.Stop("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.after(time.Second)
	e.want("web", Stopped)
}

func TestARestartThatFailsSaysWhy(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	e.start("web")
	e.s.Restart("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.free = false
	e.after(time.Second)
	e.after(time.Second)
	if i := e.want("web", Failed); !strings.Contains(i.LastError, "8080") {
		t.Fatal(i.LastError)
	}
}

func hold(t *testing.T, e *env, id string) func() {
	t.Helper()
	release, err := e.s.Hold(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestHold(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	release := hold(t, e, "web")
	if _, err := e.s.Start("web"); !errors.Is(err, ErrHeld) {
		t.Fatal(err)
	}
	if err := e.s.Delete("web"); !errors.Is(err, ErrHeld) {
		t.Fatal(err)
	}
	if _, err := e.s.Hold(context.Background(), "web"); !errors.Is(err, ErrHeld) {
		t.Fatal(err)
	}
	release()
	e.after(time.Second)
	e.want("web", Stopped) // it did not run before

	e.start("web")
	e.after(time.Second)
	short, done := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer done()
	if _, err := e.s.Hold(short, "web"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("it did not end, so nothing may read its files", err)
	}
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.after(time.Second)
	e.after(time.Second)
	e.want("web", Running) // back, although the backup failed

	first := e.rt.Last()
	e.rt.Exit(first, 0)
	go func() { time.Sleep(20 * time.Millisecond); e.s.Tick(context.Background()) }()
	hold(t, e, "web")
	e.after(time.Minute)
	e.want("web", Stopped)
	e.reopen() // the agent was killed during the backup
	e.after(time.Second)
	e.after(time.Second)
	e.want("web", Running)
}

func TestOutdated(t *testing.T) {
	e := newCompose(t)
	e.create(strings.Replace(pair, "condition: service_healthy", "condition: service_started", 1))
	e.running2()
	if e.service("web", Running).Outdated {
		t.Fatal("nothing changed")
	}
	e.shelf.id = strings.Repeat("cd", 32)
	if !e.service("web", Running).Outdated {
		t.Fatal("another build has the name now")
	}
}

// running2 brings the services up when nothing waits for a check.
func (e *composeEnv) running2() {
	e.t.Helper()
	e.start("demo")
	for range 8 {
		for pid, st := range e.rt.Statuses {
			if a := e.rt.Started[pid-101].Args; st.Running && slices.Contains(a, createScript) {
				e.rt.Exit(pid, 0)
			}
		}
		e.after(time.Second)
	}
	e.want("demo", Running)
}

func TestAdopt(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	put := func(name, text string) string {
		dir := filepath.Join(t.TempDir(), "new")
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
		return dir
	}
	p := store.Project{ID: "demo", Kind: store.Compose, Name: "New"}
	mark := filepath.Join(e.root, "demo", "mark")
	os.WriteFile(mark, nil, 0o600)
	from := put("compose.yaml", pair)
	if _, err := e.s.Adopt(p, from, false, nil); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	broken := errors.New("no")
	if _, err := e.s.Adopt(p, from, true, func() (func(), error) { return nil, broken }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); err != nil || e.want("demo", Stopped).Name != "Demo" {
		t.Fatal("the old server must be back", err)
	}
	if _, err := os.Stat(filepath.Join(from, "compose.yaml")); err != nil {
		t.Fatal("the new files must still be there", err)
	}
	e.start("demo")
	if _, err := e.s.Adopt(p, from, true, nil); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	e.s.Stop("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	if i, err := e.s.Adopt(p, from, true, nil); err != nil || i.Name != "New" || len(i.Services) != 2 {
		t.Fatal(i, err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("the old files must be gone")
	}

	// The agent was killed after the old folder was moved away and before the new one came.
	dir := filepath.Join(e.root, "demo")
	os.Rename(dir, dir+".old")
	e.again()
	if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
		t.Fatal("must be put back", err)
	}
}

func TestAReplacementThatIsInterrupted(t *testing.T) {
	for name, saved := range map[string]bool{"before it is saved": false, "while the old folder is deleted": true} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(pair)
			dir := filepath.Join(e.root, "demo")
			os.WriteFile(filepath.Join(dir, "mark"), nil, 0o600)
			from := filepath.Join(t.TempDir(), "new")
			os.MkdirAll(from, 0o700)
			os.WriteFile(filepath.Join(from, "compose.yaml"), []byte(pair), 0o600)
			die := func() { panic("killed") }
			var move func() (func(), error)
			if saved {
				e.s.remove = func(string) error { die(); return nil }
			} else {
				move = func() (func(), error) { die(); return nil, nil }
			}
			func() {
				defer func() { recover() }()
				e.s.Adopt(store.Project{ID: "demo", Kind: store.Compose, Name: "New"}, from, true, move)
				t.Fatal("not killed")
			}()

			e.again()
			e.s.sweeping.Wait()
			want := "Demo"
			if saved {
				want = "New"
			}
			i := e.want("demo", Stopped)
			_, err := os.Stat(filepath.Join(dir, "mark"))
			if i.Name != want || (err == nil) == saved {
				t.Fatal(i.Name, err)
			}
			left, _ := filepath.Glob(filepath.Join(e.root, "*demo*"))
			if !slices.Equal(left, []string{dir}) {
				t.Fatal(left)
			}
		})
	}
}

func TestSpaceAndLeftovers(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	key := e.s.servers["demo"].saved.Key
	make := func(name string, bytes int) {
		dir := filepath.Join(e.root, "udocker", "containers", "id-"+name)
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "f"), make([]byte, bytes), 0o600)
		os.Symlink(dir, filepath.Join(e.root, "udocker", "containers", name))
	}
	make("demo-"+key+"-web", 10)
	make("gone-abcdefgh-web", 20)
	make("mine", 40) // the user made it with udocker
	os.WriteFile(filepath.Join(e.root, "demo", "volumes", "v"), []byte("12345"), 0o600)
	servers, left := e.s.Space()
	if len(servers) != 1 || servers[0].Containers != 10 || servers[0].Files < 5 {
		t.Fatalf("%+v", servers)
	}
	if len(left) != 1 || left[0] != (Leftover{"gone-abcdefgh-web", 20}) {
		t.Fatalf("%+v", left)
	}
	e.s.Discard([]string{"gone-abcdefgh-web", "mine", "demo-" + key + "-web"})
	if !slices.Equal(e.s.garbage, []string{"gone-abcdefgh-web"}) {
		t.Fatal(e.s.garbage)
	}
}

func TestDistro(t *testing.T) {
	e := newEnv(t)
	c := e.config()
	c.Shell, c.Distros = "/bin/sh", filepath.Join(e.root, "distros")
	os.MkdirAll(filepath.Join(c.Distros, "phone-web"), 0o700)
	os.WriteFile(filepath.Join(c.Distros, "phone-web", "f"), []byte("1234"), 0o600)
	e.open(c)
	e.add("id: web\nruntime: distro\ndistro: debian:stable\ninstall: [apt-get install -y nginx]\nstart: nginx\nport: 8080\nenv: {B: two words, A: '1'}\n")
	if i := e.want("web", Stopped); i.Runtime != "distro" {
		t.Fatal(i.Runtime)
	}
	if servers, _ := e.s.Space(); servers[0].Containers != 4 {
		t.Fatalf("%+v", servers)
	}
	e.start("web")
	a := e.rt.Started[0].Args
	bind := filepath.Join(e.root, "web", "files") + ":/srv"
	if a[2] != distroScript || a[4] != "phone-web" || a[5] != "debian:stable" || !strings.Contains(a[6], "nginx") || !slices.Contains(a, "--isolated") || !slices.Contains(a, bind) {
		t.Fatalf("%q", a)
	}
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	a = e.rt.Started[1].Args
	if a[5] != "nginx" || !slices.Equal(a[len(a)-6:], []string{"--env", "PORT=8080", "--env", "A=1", "--env", "B=two words"}) {
		t.Fatalf("%q", a)
	}
	e.after(time.Second)
	e.want("web", Running)
	e.s.Stop("web")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	if err := e.s.Delete("web"); err != nil {
		t.Fatal(err)
	}
	e.after(time.Second)
	if a := e.rt.Started[len(e.rt.Started)-1].Args; a[len(a)-1] != "phone-web" || !strings.Contains(a[2], "remove") {
		t.Fatalf("%q", a)
	}
	for _, bad := range []string{"", "--help", "a b", "x;y"} {
		if _, err := e.s.Create("id: b\nruntime: distro\ndistro: '" + bad + "'\nstart: x\nport: 8081\n"); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestMeter(t *testing.T) {
	e := newEnv(t)
	c := e.config()
	ticks := uint64(0)
	c.Meter = func() map[int]runtime.Usage {
		ticks += 150
		return map[int]runtime.Usage{101: {Ticks: ticks, Memory: 7}}
	}
	e.open(c)
	e.add(web)
	e.start("web")
	e.after(time.Second)
	e.s.List()
	e.after(meterEvery)
	e.s.List()
	e.after(meterEvery)
	if i := e.want("web", Running); i.CPU != 50 || i.Memory != 7 {
		t.Fatal(i.CPU, i.Memory)
	}
	e.after(time.Minute)
	seen := ticks
	e.after(time.Minute)
	if ticks != seen {
		t.Fatal("nobody looks, so nothing is measured")
	}
}

func TestDeleteDoesNotKeepOthersWaiting(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	removed := false
	e.s.remove = func(dir string) error {
		removed = true
		if len(e.s.List()) != 0 { // would hang if Delete still had the lock
			t.Error("the server is still there")
		}
		if _, err := os.Stat(filepath.Join(e.root, "web")); !os.IsNotExist(err) {
			t.Error("the name is not free yet")
		}
		return errors.New("the agent is killed here")
	}
	if err := e.s.Delete("web"); err != nil {
		t.Fatal(err)
	}
	e.s.sweeping.Wait()
	if !removed {
		t.Fatal("the files stay")
	}
	e.reopen()
	e.s.sweeping.Wait()
	if left, _ := filepath.Glob(filepath.Join(e.root, trashPrefix+"*")); len(left) != 0 {
		t.Fatal("left behind:", left)
	}
}

func TestDeleteThatWasNotSavedKeepsTheFiles(t *testing.T) {
	e := newEnv(t)
	e.add(web)
	// The agent ended after it moved the folder, before the state was saved.
	if err := os.Rename(filepath.Join(e.root, "web"), filepath.Join(e.root, trashPrefix+"web.abc")); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if _, err := os.Stat(filepath.Join(e.root, "web", "logs")); err != nil {
		t.Fatal(err)
	}
}

func TestDistroThatIsNotNeeded(t *testing.T) {
	e := newEnv(t)
	c := e.config()
	c.Shell, c.Distros = "/bin/sh", filepath.Join(e.root, "distros")
	for _, name := range []string{"phone-web", "phone-old", "debian"} {
		os.MkdirAll(filepath.Join(c.Distros, name), 0o700)
		os.WriteFile(filepath.Join(c.Distros, name, "f"), []byte("12"), 0o600)
	}
	e.open(c)
	e.add("id: web\nruntime: distro\ndistro: debian:stable\ninstall: [false]\nstart: x\nport: 8080\n")
	if _, left := e.s.Space(); len(left) != 1 || left[0] != (Leftover{"phone-old", 2}) {
		t.Fatalf("%+v", left)
	}
	if err := e.s.Discard([]string{"phone-old", "phone-web", "debian"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.s.garbage, []string{distroGarbage + "phone-old"}) {
		t.Fatal(e.s.garbage)
	}
	// The install steps fail: the distribution is there although nothing was installed.
	e.start("web")
	e.rt.Exit(e.rt.Last(), 1)
	e.after(time.Second)
	e.s.Stop("web")
	e.after(time.Second)
	if err := e.s.Delete("web"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.s.garbage, distroGarbage+"phone-web") {
		t.Fatal(e.s.garbage)
	}
}
