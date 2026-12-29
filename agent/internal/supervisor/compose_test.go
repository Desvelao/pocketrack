package supervisor

import (
	"bytes"
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"agent/internal/images"
	"agent/internal/runtime"
	"agent/internal/store"
)

const pair = `
services:
  web:
    image: web
    ports: ["8080:8080", "127.0.0.1:8081:8081"]
    volumes: ["data:/data"]
    environment: {DB_PASSWORD: hunter22}
    depends_on: {db: {condition: service_healthy}}
    restart: always
  db:
    image: db
    expose: ["5432"]
    healthcheck: {test: [CMD, ready]}
    restart: always
volumes: {data: {}}
x-phone-host: {health: /ok, tls: volumes/data/tls}
`

type shelf struct {
	names   []string
	version int
	id      string
}

func (s *shelf) Version() int { return s.version }
func (s *shelf) Find(name string) (images.Image, bool) {
	return images.Image{ID: cmp.Or(s.id, strings.Repeat("ab", 32)), Names: []string{name}, Config: &images.Config{Cmd: []string{"/run me", "-x"}}}, slices.Contains(s.names, name)
}

type composeEnv struct {
	*env
	shelf *shelf
	certs []string
}

func newCompose(t *testing.T) *composeEnv {
	e := &composeEnv{env: &env{t: t, rt: runtime.NewFake(), now: time.Unix(1000, 0), free: true, root: t.TempDir()}, shelf: &shelf{names: []string{"web:latest", "db:latest"}}}
	e.again()
	return e
}

func (e *composeEnv) again() {
	c := e.config()
	c.Data = filepath.Join(e.root, "udocker")
	c.Images, c.Shell, c.Udocker = e.shelf, "/bin/sh", func() string { return "/bin/udocker" }
	c.Certify = func(dir, address string) error {
		e.certs = append(e.certs, address)
		return os.MkdirAll(dir, 0o700) // as the real one does
	}
	c.Reach = func(address string, port int) bool { return port == 8081 }
	e.open(c)
}

func (e *composeEnv) create(text string) Info {
	e.t.Helper()
	i, err := e.s.CreateCompose(Draft{ID: "demo", Name: "Demo", Compose: text})
	if err != nil {
		e.t.Fatal(err)
	}
	return i
}

func (e *composeEnv) service(name string, want State) Service {
	e.t.Helper()
	i, _ := e.s.Get("demo")
	for _, s := range i.Services {
		if s.Name == name {
			if s.State != want {
				e.t.Fatalf("%s is %q (%s), want %q", name, s.State, s.LastError, want)
			}
			return s
		}
	}
	e.t.Fatalf("no service %s", name)
	return Service{}
}

func (e *composeEnv) args() []string { return e.rt.Started[len(e.rt.Started)-1].Args }

// running brings both services up and returns the process ids of db and web.
func (e *composeEnv) running() (int, int) {
	e.t.Helper()
	e.start("demo")
	e.service("db", Installing)
	e.service("web", Waiting)
	e.rt.Exit(e.rt.Last(), 0) // the container of db is made
	e.after(time.Second)
	db := e.rt.Last()
	e.service("db", Starting)
	e.after(time.Second) // the check starts
	if a := e.args(); !slices.Contains(a, "--entrypoint=ready") {
		e.t.Fatalf("%v", a)
	}
	e.service("web", Waiting)
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.service("db", Running)
	e.service("web", Installing)
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	web := e.rt.Last()
	e.after(time.Second)
	e.want("demo", Running)
	return db, web
}

func TestServicesStartAndStopInOrder(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	db, web := e.running()
	run := strings.Join(e.rt.Started[web-101].Args, "|")
	dir := filepath.Join(e.root, "demo")
	for _, want := range []string{"/bin/udocker|--quiet|run|--nobanner|-v|" + dir + "/run/hosts:/etc/hosts", "-v|" + dir + "/volumes/data:/data",
		"-e|DB_PASSWORD=hunter22", "--entrypoint=env|demo-", "-web|/run me|-x"} {
		if !strings.Contains(run, want) {
			t.Errorf("%s is missing in %s", want, run)
		}
	}
	if hosts, _ := os.ReadFile(filepath.Join(dir, "run", "hosts")); !strings.Contains(string(hosts), "127.0.0.1 localhost db web") {
		t.Errorf("%s", hosts)
	}
	if !slices.Equal(e.certs, []string{""}) { // only web, after its volume is made
		t.Errorf("%v", e.certs)
	}
	e.s.SetAddress("192.168.1.2")
	if ports, _ := e.s.Exposed("demo"); e.certs[len(e.certs)-1] != "192.168.1.2" || !slices.Equal(ports, []int{8081}) {
		t.Errorf("%v %v", e.certs, ports)
	}
	e.s.Stop("demo")
	if len(e.rt.Signals) != 1 {
		t.Fatal("db has to wait for web")
	}
	e.rt.Exit(web, 0)
	e.after(time.Second)
	e.want("demo", Stopping)
	if len(e.rt.Signals) != 2 {
		t.Fatal("now db has to stop")
	}
	e.rt.Exit(db, 0)
	e.after(time.Second)
	e.want("demo", Stopped)

	// The containers are there now.
	before := len(e.rt.Started)
	e.start("demo")
	e.service("db", Starting)
	if len(e.rt.Started) != before+1 {
		t.Fatal("must not make the container again")
	}
}

func TestCertificateWaitsForTheVolumeOfAnotherService(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	volume := filepath.Join(e.root, "demo", "volumes", "data")
	untouched := func() {
		t.Helper()
		if _, err := os.Stat(volume); !errors.Is(err, os.ErrNotExist) || len(e.certs) != 0 {
			t.Fatalf("the image of web cannot fill its volume any more: %v %v", err, e.certs)
		}
	}
	e.start("demo")
	e.rt.Exit(e.rt.Last(), 0) // the container of db is made
	e.after(time.Second)
	e.service("db", Starting)
	untouched()
	e.after(time.Second) // the check starts
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.service("web", Installing)
	if err := e.s.SetAddress("192.168.1.2"); err != nil {
		t.Fatal(err)
	}
	untouched()
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.service("web", Running)
	if !slices.Equal(e.certs, []string{"192.168.1.2"}) {
		t.Fatalf("%v", e.certs)
	}
}

func TestCertificateIsThereForWhoSeesTheFolder(t *testing.T) {
	for name, c := range map[string]struct{ mounts, tls string }{
		"shared volume":          {`["data:/data"]`, "volumes/data/tls"},
		"folder around volumes":  {`["./volumes:/all"]`, "volumes/data/tls"},
		"part of the volume":     {`["./volumes/data/tls:/tls"]`, "volumes/data/tls"},
		"folder of no volume":    {`["./tls:/tls"]`, "tls"},
		"folder of nobody":       {`[]`, "tls"},
		"name that only matches": {`[]`, "volumes/database"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(`
services:
  web: {image: web, ports: [8080], volumes: ["data:/data"], depends_on: [db]}
  db: {image: db, volumes: ` + c.mounts + `}
volumes: {data: {}}
x-phone-host: {tls: ` + c.tls + `}
`)
			e.start("demo")
			e.rt.Exit(e.rt.Last(), 0) // the container of db is made
			e.after(time.Second)
			e.service("db", Starting)
			if len(e.certs) == 0 {
				t.Fatal("db starts without a certificate")
			}
			if err := e.s.SetAddress("192.168.1.2"); err != nil || e.certs[len(e.certs)-1] != "192.168.1.2" {
				t.Fatalf("db has no certificate for the new address: %v %v", err, e.certs)
			}
		})
	}
}

func TestANewAgentAdoptsAllServices(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	db, web := e.running()
	n := len(e.rt.Started)
	e.again()
	e.after(time.Second)
	e.service("web", Running)
	e.rt.Exit(db, 1)
	e.rt.Exit(web, -1)
	e.again()
	e.after(time.Second)
	e.service("db", Starting)
	e.service("web", Waiting)
	if len(e.rt.Started) <= n {
		t.Fatal("must start again")
	}
}

func TestMissingImage(t *testing.T) {
	e := newCompose(t)
	e.shelf.names = []string{"web:latest"}
	if i := e.create(pair); !i.Services[0].Missing || i.Issues[0].Code != "image_missing" {
		t.Fatalf("%+v", i)
	}
	var invalid Invalid
	if _, err := e.s.Start("demo"); !errors.As(err, &invalid) {
		t.Fatalf("got %v", err)
	}
	e.shelf.names, e.shelf.version = append(e.shelf.names, "db:latest"), 1
	if i := e.want("demo", Stopped); i.Services[0].Missing {
		t.Fatal("the import must be noticed")
	}
	e.start("demo")
	if used := e.s.UsedBy("db:latest"); !slices.Equal(used, []string{"Demo"}) {
		t.Fatalf("%v", used)
	}
}

func TestOneTimeServicesAndPolicies(t *testing.T) {
	e := newCompose(t)
	e.create(`
services:
  web: {image: web, ports: ["8080:8080"], depends_on: {setup: {condition: service_completed_successfully}}, restart: always}
  setup: {image: db}
  extra: {image: db}
`)
	e.start("demo")
	made := len(e.rt.Started) // extra and setup are being made
	e.rt.Exit(101, 0)
	e.rt.Exit(102, 0)
	e.after(time.Second)
	if made != 2 || len(e.rt.Started) != 4 {
		t.Fatalf("%d %d", made, len(e.rt.Started))
	}
	e.service("web", Waiting)
	setup, extra := 103, 104
	if strings.Contains(strings.Join(e.rt.Started[2].Args, " "), "-extra") {
		setup, extra = extra, setup
	}
	e.rt.Exit(extra, 3)
	e.after(time.Second)
	e.service("extra", Failed)
	e.want("demo", Starting) // nobody needs it
	e.rt.Exit(setup, 0)
	e.after(time.Second)
	e.service("setup", Done)
	e.service("web", Installing)
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.after(time.Second)
	e.want("demo", Running)
}

func TestANeededServiceThatFailsStopsTheProject(t *testing.T) {
	e := newCompose(t)
	e.create("services:\n  web: {image: web, ports: [8080], depends_on: {setup: {condition: service_completed_successfully}}}\n  setup: {image: db}\n")
	e.start("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
	e.rt.Exit(e.rt.Last(), 5)
	e.after(time.Second)
	if i := e.want("demo", Failed); !strings.Contains(i.LastError, "setup") || !strings.Contains(i.LastError, "code 5") {
		t.Fatalf("%q", i.LastError)
	}
}

// chain is a project whose main service does not come back after it ended with code 0.
const chain = `
services:
  web: {image: web, ports: [8080], depends_on: [db]}
  db: {image: db, depends_on: [cache], restart: always}
  cache: {image: db, restart: always, stop_grace_period: 30s}
`

// chained brings the chain up and returns the process ids of cache, db and web.
func (e *composeEnv) chained() (int, int, int) {
	e.t.Helper()
	e.start("demo")
	pid := func(name string) int { return e.s.servers["demo"].unit(name).saved.Process.PID }
	for _, name := range []string{"cache", "db", "web"} {
		e.service(name, Installing)
		e.rt.Exit(pid(name), 0) // its container is made
		e.after(time.Second)
	}
	e.after(time.Second)
	e.want("demo", Running)
	return pid("cache"), pid("db"), pid("web")
}

// ends follows db and cache until they are gone, one after the other.
func (e *composeEnv) ends(cache, db int) {
	e.t.Helper()
	e.after(time.Second)
	e.want("demo", Stopping)
	if !slices.Equal(e.rt.Signals, []bool{false}) {
		e.t.Fatal("db first, and gently", e.rt.Signals)
	}
	e.service("cache", Stopping)
	e.rt.Exit(db, 0)
	e.after(time.Second)
	e.after(20 * time.Second) // cache has 30
	if !slices.Equal(e.rt.Signals, []bool{false, false}) {
		e.t.Fatal("then cache, with its own time", e.rt.Signals)
	}
	e.rt.Exit(cache, 0)
	e.after(time.Second)
}

func TestAMainServiceThatEndsStopsTheProject(t *testing.T) {
	for name, text := range map[string]string{
		"no policy":  chain,
		"on-failure": strings.Replace(chain, "depends_on: [db]", "depends_on: [db], restart: on-failure", 1),
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(text)
			cache, db, web := e.chained()
			e.rt.Exit(web, 0)
			e.ends(cache, db)
			if i := e.want("demo", Stopped); i.LastError != "" {
				t.Fatalf("%q", i.LastError)
			}
			n := len(e.rt.Started)
			e.start("demo")
			if len(e.rt.Started) != n+3 {
				t.Fatal("all have to start again at once", e.rt.Started[n:])
			}
		})
	}
}

func TestARestartWhileTheRestOfAProjectEnds(t *testing.T) {
	e := newCompose(t)
	e.create(chain)
	cache, db, web := e.chained()
	e.rt.Exit(web, 0)
	e.after(time.Second)
	if _, err := e.s.Restart("demo"); err != nil {
		t.Fatal(err)
	}
	e.again()
	n := len(e.rt.Started)
	e.rt.Exit(db, 0)
	e.after(time.Second)
	e.rt.Exit(cache, 0)
	e.after(time.Second)
	e.after(time.Second)
	e.want("demo", Running)
	if len(e.rt.Started) != n+3 {
		t.Fatalf("%v", e.rt.Started[n:])
	}
}

func TestANewAgentEndsTheRestOfAProjectWhoseMainServiceEnded(t *testing.T) {
	for name, forget := range map[string]func(*store.Project){
		"while it was ending": func(*store.Project) {},
		// An older agent left the server wanted.
		"state of an older agent": func(p *store.Project) { p.Wanted = true },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompose(t)
			e.create(chain)
			cache, db, web := e.chained()
			e.rt.Exit(web, 0)
			e.after(time.Second)
			st, err := (store.Store{Path: filepath.Join(e.root, "state.json")}).Load()
			if err != nil {
				t.Fatal(err)
			}
			forget(&st.Projects[0])
			e.write(st)
			e.rt.Signals = nil
			n := len(e.rt.Started)
			e.again()
			e.ends(cache, db)
			e.want("demo", Stopped)
			if len(e.rt.Started) != n {
				t.Fatalf("%v", e.rt.Started[n:])
			}
		})
	}
}

func TestRemovedProjectsLeaveNoContainer(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	db, web := e.running()
	e.s.Stop("demo")
	e.rt.Exit(web, 0)
	e.rt.Exit(db, 0)
	e.after(time.Second)
	e.want("demo", Stopped)
	locked := filepath.Join(e.root, "demo", "volumes", "data", "locked")
	os.MkdirAll(filepath.Join(locked, "x"), 0o700)
	os.Chmod(locked, 0o500)
	if err := e.s.Delete("demo"); err != nil {
		t.Fatal(err)
	}
	n := len(e.rt.Started)
	e.again() // the agent is killed before it could clean up
	for range 6 {
		e.after(time.Second)
		if len(e.rt.Started) > n {
			e.rt.Exit(e.rt.Last(), 0)
		}
	}
	if len(e.rt.Started) != n+2 || e.args()[2] != "rm" || len(e.s.garbage) != 0 {
		t.Fatalf("%d %v", len(e.rt.Started)-n, e.s.garbage)
	}
}

func TestFiles(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	e.add(web)
	dir := filepath.Join(e.root, "demo")
	os.MkdirAll(filepath.Join(dir, "volumes", "data"), 0o700)
	os.WriteFile(filepath.Join(dir, "volumes", "data", "server.yaml"), []byte("a: 1"), 0o640)
	os.WriteFile(filepath.Join(dir, "volumes", "data", "accounts"), []byte{0, 1}, 0o600)
	os.WriteFile(filepath.Join(dir, "logs", "web.txt"), nil, 0o600)
	os.Symlink("/etc/passwd", filepath.Join(dir, "link.txt"))
	if got, err := e.s.Files("demo"); err != nil || !slices.Equal(got, []string{"compose.yaml", ".env", "volumes/data/server.yaml"}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, name := range []string{"../state.json", "/etc/passwd", "link.txt", "volumes/data/accounts", "volumes", "none"} {
		if _, err := e.s.ReadFile("demo", name); err == nil {
			t.Errorf("%s must not be read", name)
		}
	}
	for _, name := range []string{"../x", "/tmp/x", ".", "run/hosts", "./logs/x", "volumes"} {
		if err := e.s.WriteFile("demo", name, "x"); err == nil {
			t.Errorf("%s must not be written", name)
		}
	}
	if err := e.s.WriteFile("demo", "volumes/data/server.yaml", "a: 2"); err != nil {
		t.Fatal(err)
	}
	if text, _ := e.s.ReadFile("demo", "volumes/data/server.yaml"); text != "a: 2" {
		t.Fatalf("%q", text)
	}
	if info, _ := os.Stat(filepath.Join(dir, "volumes", "data", "server.yaml")); info.Mode().Perm() != 0o640 {
		t.Fatal(info.Mode())
	}
	if err := e.s.WriteFile("demo", "compose.yaml", "services: ["); err != nil {
		t.Fatal(err)
	}
	if i := e.want("demo", Stopped); i.Issues[0].Code != "syntax" {
		t.Fatalf("%v", i.Issues)
	}
	if _, err := e.s.Files("web"); !errors.Is(err, ErrKind) {
		t.Fatalf("got %v", err)
	}
}

func TestCheckSavesNothing(t *testing.T) {
	e := newCompose(t)
	i, err := e.s.Check(Draft{ID: "demo", Compose: pair})
	if err != nil || len(i.Services) != 2 || len(e.s.List()) != 0 {
		t.Fatalf("%v %v", i, err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "demo")); err == nil {
		t.Fatal("no folder yet")
	}
	if _, err := e.s.CreateCompose(Draft{ID: "demo", Compose: "x"}); err == nil {
		t.Fatal("it cannot be read")
	}
	if _, err := e.s.Check(Draft{ID: "../x", Compose: pair}); err == nil {
		t.Fatal("not a name for a folder")
	}
}

func TestVersion1StateGoesOn(t *testing.T) {
	e := newEnv(t)
	e.rt.Statuses[55] = runtime.Status{Running: true}
	os.WriteFile(filepath.Join(e.root, "state.json"), []byte(`{"version":1,"projects":[{"id":"web","manifest":"id: web\nstart: run\nport: 8080\n","wanted":true,"process":{"pid":55,"startTime":1}}]}`), 0o600)
	e.reopen()
	e.after(time.Second)
	e.want("web", Running)
	if st, _ := (store.Store{Path: filepath.Join(e.root, "state.json")}).Load(); len(e.rt.Started) != 0 || st.Projects[0].Units["server"].Process.PID != 55 {
		t.Fatal("the update must not restart a server")
	}
}

// job is a project of one service that may end.
func job(restart string) string {
	return "services:\n  web: {image: web, ports: [8080], restart: \"" + restart + "\"}\n"
}

// crash lets the service end and waits for it to start again.
func (e *composeEnv) crash(code int) {
	e.t.Helper()
	e.rt.Exit(e.rt.Last(), code)
	e.after(time.Millisecond)
	e.service("web", Restarting)
	e.after(maxBackoff)
}

// gone lets the service end for the last time.
func (e *composeEnv) gone(code int, want string) {
	e.t.Helper()
	e.rt.Exit(e.rt.Last(), code)
	e.after(time.Millisecond)
	if i := e.want("demo", Failed); !strings.Contains(i.LastError, want) {
		e.t.Fatalf("%q", i.LastError)
	}
}

// started starts the project of one service and makes its container.
func (e *composeEnv) started(restart string) {
	e.t.Helper()
	e.create(job(restart))
	e.start("demo")
	e.rt.Exit(e.rt.Last(), 0)
	e.after(time.Second)
}

func TestOnFailureLeavesASuccessfulServiceFinished(t *testing.T) {
	for _, restart := range []string{"on-failure", "on-failure:3"} {
		t.Run(restart, func(t *testing.T) {
			e := newCompose(t)
			e.create("services:\n  web: {image: web, ports: [8080], depends_on: {db: {condition: service_completed_successfully}}}\n" +
				"  db: {image: db, restart: \"" + restart + "\"}\n")
			e.start("demo")
			e.rt.Exit(e.rt.Last(), 0) // the container of db is made
			e.after(time.Second)
			e.rt.Exit(e.rt.Last(), 1)
			e.after(time.Millisecond)
			e.service("db", Restarting)
			e.after(time.Second)
			e.rt.Exit(e.rt.Last(), 0)
			e.after(time.Millisecond)
			e.service("db", Done)
			e.after(time.Second)
			e.service("web", Installing)
		})
	}
}

func TestOnFailureStopsAfterItsRetries(t *testing.T) {
	e := newCompose(t)
	e.started("on-failure:2")
	e.crash(1)
	e.crash(1)
	e.gone(1, "3 times in a row")
	// A new start has all retries again.
	e.start("demo")
	e.crash(1)
}

func TestOnFailureWithoutALimitHasThatOfTheAgent(t *testing.T) {
	for _, restart := range []string{"on-failure", "on-failure:20"} {
		t.Run(restart, func(t *testing.T) {
			e := newCompose(t)
			e.started(restart)
			for range maxCrashes - 1 {
				e.crash(1)
			}
			e.gone(1, "8 times in a row")
		})
	}
}

func TestRetriesDoNotCountKillsAndAreForgottenAfterAStableRun(t *testing.T) {
	e := newCompose(t)
	e.started("on-failure:1")
	e.crash(-1)
	e.crash(137)
	e.crash(1)
	e.after(time.Second) // it answers
	e.after(stableAfter)
	e.crash(1)
	e.gone(1, "2 times in a row")
}

func TestANewAgentKeepsTheRetryLimit(t *testing.T) {
	for _, old := range []bool{false, true} {
		e := newCompose(t)
		e.started("on-failure:1")
		if old { // an older agent saved the value of the file
			path := filepath.Join(e.root, "state.json")
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			changed := regexp.MustCompile(`"restart":\s*"on-failure",\s*"retries":\s*1`).ReplaceAll(text, []byte(`"restart": "on-failure:1"`))
			if bytes.Equal(text, changed) {
				t.Fatalf("%s", text)
			}
			if err := os.WriteFile(path, changed, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		e.edit(job("always")) // the change waits for the next start
		e.again()
		e.crash(1)
		e.gone(1, "2 times in a row")
	}
}

func TestTheMainServiceIsNamed(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	if i := e.want("demo", Stopped); i.Main != "web" {
		t.Fatalf("%q", i.Main)
	}
}

func TestDeleteFile(t *testing.T) {
	e := newCompose(t)
	e.create(pair)
	dir := filepath.Join(e.root, "demo")
	for _, name := range []string{"compose.override.yaml", "logs/web.txt", SourceFile} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
		os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}
	os.Symlink("compose.yaml", filepath.Join(dir, "link.yaml"))
	for _, name := range []string{"compose.yaml", "./compose.yaml", "logs/web.txt", SourceFile, "link.yaml", "../x", "nothing.txt", "."} {
		if err := e.s.DeleteFile("demo", name); err == nil {
			t.Errorf("%s was deleted", name)
		}
	}
	if err := e.s.DeleteFile("demo", "compose.override.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "compose.override.yaml")); err == nil {
		t.Fatal("still there")
	}
}
