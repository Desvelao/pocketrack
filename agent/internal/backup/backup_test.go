package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/compose-spec/compose-go/v2/dotenv"

	"agent/internal/images"
	"agent/internal/runtime"
	"agent/internal/store"
	"agent/internal/supervisor"
)

const password = "correct horse"

func init() { workFactor = 10 }

type env struct {
	*Manager
	t    *testing.T
	home string
	free uint64
}

func newEnv(t *testing.T) *env {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, home: home, free: 10 << 30}
	free := func() uint64 { return e.free }
	root := filepath.Join(home, "phone-server-host")
	os.MkdirAll(filepath.Join(root, "projects"), 0o700)
	rt := runtime.NewFake()
	shelf, err := images.New(images.Setup{Dir: filepath.Join(root, "images"), Data: filepath.Join(root, "udocker"), Runtime: rt, Now: time.Now,
		Udocker: func() string { return "" }, Free: free, Arch: "arm64", UsedBy: func(string) []string { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	s, err := supervisor.New(supervisor.Config{Root: filepath.Join(root, "projects"), Home: home, Store: store.Store{Path: filepath.Join(root, "state.json")},
		Runtime: rt, Now: time.Now, PortFree: func(int) bool { return true }, Probe: func(context.Context, int, string) (string, error) { return "", nil }, Images: shelf})
	if err != nil {
		t.Fatal(err)
	}
	e.Manager = &Manager{Dir: filepath.Join(root, "restore"), Root: root, Home: home, Servers: s, Images: shelf, Free: free, Now: time.Now}
	if err := e.Clean(); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) write(name, text string) {
	e.t.Helper()
	name = filepath.Join(e.home, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o700), os.WriteFile(name, []byte(text), 0o600)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) read(name string) string {
	text, err := os.ReadFile(filepath.Join(e.home, name))
	if err != nil {
		return "missing"
	}
	return string(text)
}

func (e *env) file(w *Writer, err error) []byte {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
	defer w.Close()
	var b bytes.Buffer
	if err := w.Write(&b); err != nil {
		e.t.Fatal(err)
	}
	return b.Bytes()
}

const demo = "phone-server-host/projects/demo/"

func (e *env) demo(composeText, dotenv string) {
	e.t.Helper()
	if _, err := e.Servers.CreateCompose(supervisor.Draft{ID: "demo", Name: "Demo", Compose: composeText, Env: dotenv}); err != nil {
		e.t.Fatal(err)
	}
}

const simple = "services: {web: {image: 'web:dev', ports: ['8080'], volumes: ['data:/data']}}\nvolumes: {data: {}}\n"

func TestBackupAndRestore(t *testing.T) {
	e := newEnv(t)
	e.demo(simple, "DB_PASSWORD=hunter22\n")
	e.write(demo+"volumes/data/db.sqlite", "accounts")
	e.write(demo+"volumes/data/locked/deep", "x")
	e.write(demo+"logs/web.log", "log")
	in := filepath.Join(e.home, demo, "volumes/data")
	os.WriteFile(filepath.Join(in, ".l2s.real0001"), []byte("linked"), 0o600)
	os.Symlink(filepath.Join(in, ".l2s.real0001"), filepath.Join(in, "hard"))
	os.Symlink("/data/db.sqlite", filepath.Join(in, "soft")) // only has a meaning in the container
	old := time.Unix(1_600_000_000, 0)
	os.Chtimes(filepath.Join(in, "db.sqlite"), old, old)
	os.Chmod(filepath.Join(in, "db.sqlite"), 0)
	os.Chmod(filepath.Join(in, "locked"), 0o500)
	defer os.Chmod(filepath.Join(in, "locked"), 0o700)

	if _, err := e.Backup(t.Context(), "demo", "short"); err == nil {
		t.Fatal("too short")
	}
	data := e.file(e.Backup(t.Context(), "demo", password))
	if bytes.Contains(data, []byte("hunter22")) || bytes.Contains(data, []byte("demo")) {
		t.Fatal("must be encrypted")
	}
	if info, _ := os.Stat(filepath.Join(in, "db.sqlite")); info.Mode().Perm() != 0 {
		t.Fatal("the backup must not change files")
	}
	if _, err := e.Receive(bytes.NewReader(data), "wrong password"); !errors.Is(err, ErrPassword) {
		t.Fatal(err)
	}
	for _, n := range []int{len(data) - 1, len(data) / 2, 300} {
		if _, err := e.Receive(bytes.NewReader(data[:n]), password); err == nil {
			t.Fatalf("%d of %d bytes must not be enough", n, len(data))
		}
	}
	damaged := bytes.Clone(data)
	damaged[len(damaged)-40] ^= 1
	if _, err := e.Receive(bytes.NewReader(damaged), password); err == nil {
		t.Fatal("damaged")
	}
	if left, _ := os.ReadDir(e.Dir); len(left) != 0 {
		t.Fatal("nothing may stay", left)
	}

	o, err := e.Receive(bytes.NewReader(data), password)
	if err != nil || !o.Exists || o.Name != "Demo" || o.Kind != "backup" {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := e.Confirm(o.Token, Decision{}); !errors.Is(err, supervisor.ErrExists) {
		t.Fatal(err)
	}
	os.Chmod(filepath.Join(in, "db.sqlite"), 0o600)
	e.write(demo+"volumes/data/db.sqlite", "newer")
	if _, err := e.Confirm(o.Token, Decision{Replace: true}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(in, "db.sqlite"))
	if err != nil || info.Mode().Perm() != 0 || !info.ModTime().Equal(old) {
		t.Fatal(info, err)
	}
	os.Chmod(filepath.Join(in, "db.sqlite"), 0o600)
	link, _ := os.Readlink(filepath.Join(in, "soft"))
	for name, want := range map[string]string{"volumes/data/db.sqlite": "accounts", "volumes/data/hard": "linked", ".env": "DB_PASSWORD=hunter22\n", "logs/web.log": "missing", "volumes/data/locked/deep": "x"} {
		if got := e.read(demo + name); got != want {
			t.Errorf("%s: got %q", name, got)
		}
	}
	if link != "/data/db.sqlite" {
		t.Error(link)
	}

	// On another phone, with another name.
	other := newEnv(t)
	o, err = other.Receive(bytes.NewReader(data), password)
	if err != nil || o.Exists {
		t.Fatal(o, err)
	}
	if i, err := other.Confirm(o.Token, Decision{ID: "copy", Name: "Copy"}); err != nil || i.ID != "copy" || i.Name != "Copy" {
		t.Fatal(i, err)
	}
	if left, _ := os.ReadDir(other.Dir); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestNativeDataOutside(t *testing.T) {
	const text = "id: my\nstart: run # a note\nport: 8080\ndir: ~/web\ndata: [./save, deep/world]\n"
	e := newEnv(t)
	if _, err := e.Servers.Create(text); err != nil {
		t.Fatal(err)
	}
	e.write("web/save/a", "1")
	e.write("web/deep/world/b", "2")
	e.write("web/code.js", "code")
	data := e.file(e.Backup(t.Context(), "my", password))
	e.write("web/save/a", "changed")
	e.write("web/save/later", "3")
	o, err := e.Receive(bytes.NewReader(data), password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Confirm(o.Token, Decision{ID: "second"}); err == nil || !strings.Contains(err.Error(), "already there") {
		t.Fatal("another server must not take the data", err)
	}
	if _, err := e.Confirm(o.Token, Decision{Replace: true, Name: "New: name"}); err != nil {
		t.Fatal(err)
	}
	if e.read("web/save/a") != "1" || e.read("web/save/later") != "missing" || e.read("web/deep/world/b") != "2" || e.read("web/code.js") != "code" {
		t.Fatal("wrong data")
	}
	i, _ := e.Servers.Get("my")
	if i.Name != "New: name" || !strings.Contains(i.Manifest, "# a note") {
		t.Fatalf("%+v", i)
	}

	for _, bad := range []string{"dir: /etc\ndata: [x]", "dir: '~'\ndata: [x]", "dir: ~/.ssh\ndata: [x]", "dir: ~/a/../.ssh\ndata: [x]", "dir: ~/phone-server-host/agent\ndata: [x]", "dir: ~/web\ndata: [../x]", "dir: ~/web\ndata: [.git]", "dir: ~/web\ndata: [/etc]"} {
		if _, _, err := e.outside("id: a\nstart: x\nport: 8081\n" + bad); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
	// The folder is a link to a private place.
	fresh := newEnv(t)
	fresh.write(".ssh/key", "secret")
	os.Symlink(filepath.Join(fresh.home, ".ssh"), filepath.Join(fresh.home, "web"))
	o, err = fresh.Receive(bytes.NewReader(data), password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Confirm(o.Token, Decision{}); err == nil {
		t.Fatal("must not write through a link")
	}
	if _, err := os.Stat(filepath.Join(fresh.home, ".ssh/save")); err == nil || fresh.Servers.Exists("my") {
		t.Fatal("something was written")
	}
}

type entry struct {
	name, data, link string
	kind             byte
}

func made(name string, head any, encrypted bool, entries ...entry) []byte {
	var b bytes.Buffer
	var to io.WriteCloser = struct {
		io.Writer
		io.Closer
	}{&b, io.NopCloser(nil)}
	if encrypted {
		r, _ := age.NewScryptRecipient(password)
		r.SetWorkFactor(10)
		to, _ = age.Encrypt(&b, r)
	}
	z := gzip.NewWriter(to)
	w := tar.NewWriter(z)
	text, _ := json.Marshal(head)
	for _, e := range append([]entry{{name: name, data: string(text)}}, entries...) {
		if e.kind == 0 {
			e.kind = tar.TypeReg
		}
		w.WriteHeader(&tar.Header{Name: e.name, Linkname: e.link, Mode: 0o644, Size: int64(len(e.data)), Typeflag: e.kind})
		io.WriteString(w, e.data)
	}
	w.Close()
	z.Close()
	if encrypted {
		to.Close()
	}
	return b.Bytes()
}

func TestHostileFiles(t *testing.T) {
	good := Head{Format: 1, Kind: "backup", ID: "a", Name: "a", Runtime: "compose"}
	with := func(change func(*Head)) Head { h := good; change(&h); return h }
	ok := entry{name: "files/compose.yaml", data: simple}
	for what, data := range map[string][]byte{
		"parent":      made(backupHead, good, true, entry{name: "files/../../x", data: "x"}),
		"absolute":    made(backupHead, good, true, entry{name: "/etc/x", data: "x"}),
		"elsewhere":   made(backupHead, good, true, entry{name: "outside/0/x", data: "x"}),
		"own folder":  made(backupHead, good, true, entry{name: "files/run/hosts", data: "x"}),
		"link":        made(backupHead, good, true, entry{name: "files/l", link: "../../../agent", kind: tar.TypeSymlink}, entry{name: "files/l/token", data: "x"}),
		"file twice":  made(backupHead, good, true, ok, ok),
		"device":      made(backupHead, good, true, entry{name: "files/d", kind: tar.TypeChar}),
		"hard link":   made(backupHead, good, true, entry{name: "files/d", link: "/etc/passwd", kind: tar.TypeLink}),
		"id":          made(backupHead, with(func(h *Head) { h.ID = "../x" }), true, ok),
		"newer":       made(backupHead, with(func(h *Head) { h.Format = 2 }), true, ok),
		"outside":     made(backupHead, with(func(h *Head) { h.Outside = []string{"x"} }), true, ok),
		"native":      made(backupHead, with(func(h *Head) { h.Runtime, h.Manifest = "native", "id: a\ndir: ~/.ssh\ndata: [x]\n" }), true, ok),
		"plain":       made(backupHead, good, false, ok),
		"bundle link": made(bundleHead, with(func(h *Head) { h.Kind = "bundle" }), false, entry{name: "files/l", link: "/x", kind: tar.TypeSymlink}),
		"kind":        made(bundleHead, good, false, ok),
	} {
		e := newEnv(t)
		e.write("phone-server-host/agent/token", "secret")
		if o, err := e.Receive(bytes.NewReader(data), password); err == nil {
			t.Errorf("%s: accepted %+v", what, o)
		}
		if left, _ := os.ReadDir(e.Dir); len(left) != 0 || e.read("phone-server-host/agent/token") != "secret" {
			t.Errorf("%s: something was written", what)
		}
	}
	e := newEnv(t)
	e.free = 0
	if _, err := e.Receive(bytes.NewReader(made(backupHead, good, true, ok)), password); !errors.Is(err, images.ErrSpace) {
		t.Fatal(err)
	}
}

func TestBundleHasNoSecrets(t *testing.T) {
	e := newEnv(t)
	e.demo(simple, "")
	e.write(demo+"compose.yaml", "services: {web: {build: ., ports: ['8080'], env_file: [more.env], environment: {A_TOKEN: '${A_TOKEN}'}}}\n")
	e.write(demo+".env",
		"# note\nMODE=fast\nexport A_TOKEN='tok-12345'\nDATABASE_URL=postgres://me:pw12345@db/x\nEMPTY_SECRET=\n")
	e.write(demo+"more.env", "OTHER_PASSWORD=pw-67890\nPLAIN=1\n")
	e.write(demo+"config/server.yaml", "name: x\nadmin: tok-12345\n")
	e.write(demo+"config/other.yaml", "smtp_password: \"abcdef\"\n")
	e.write(demo+"config/fine.yaml", "password: ${A_TOKEN}\ntokens:\n  - none\n")
	e.write(demo+"tls/key.pem", "PRIVATE-KEY")
	e.write(demo+"volumes/data/db", "ACCOUNTS")
	e.write(demo+"logs/web.log", "LOGTEXT")
	c, err := e.Look("demo")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(c.Hidden)
	if !slices.Equal(c.Hidden, []string{"A_TOKEN", "DATABASE_URL", "OTHER_PASSWORD"}) || !slices.Equal(c.Leaks, []string{"config/other.yaml", "config/server.yaml"}) {
		t.Fatalf("%+v", c)
	}
	// Without the two files that the user would be warned about.
	os.RemoveAll(filepath.Join(e.home, demo, "config"))
	b, err := e.collect("demo")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range b.data {
		for _, secret := range []string{"tok-12345", "pw12345", "pw-67890", "PRIVATE-KEY", "ACCOUNTS", "LOGTEXT"} {
			if strings.Contains(string(text), secret) {
				t.Errorf("%s has %s", name, secret)
			}
		}
	}

	entries := []entry{}
	for name, text := range b.data {
		entries = append(entries, entry{name: "files/" + name, data: string(text)})
	}
	other := newEnv(t)
	o, err := other.Receive(bytes.NewReader(made(bundleHead, b.head, false, entries...)), "")
	if err != nil || o.Kind != "bundle" || !slices.Equal(o.Ask, []string{"A_TOKEN", "DATABASE_URL"}) {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := other.Confirm(o.Token, Decision{Values: map[string]string{"A_TOKEN": "x\nEVIL=1"}}); err == nil {
		t.Fatal("must be one line")
	}
	if _, err := other.Confirm(o.Token, Decision{Values: map[string]string{"A_TOKEN": `it's "$x" \ # y`, "DATABASE_URL": "$plain"}}); err != nil {
		t.Fatal(err)
	}
	_, _, secrets, _ := other.Servers.Saved("demo")
	if !slices.Contains(secrets, `it's "$x" \ # y`) {
		t.Fatalf("the value changed on its way: %q in %q", secrets, other.read(demo+".env"))
	}
}

func TestBlankEveryWayToWrite(t *testing.T) {
	in := "TLS_PRIVATE_KEY=\"-----BEGIN KEY\nbody-of-the-key\n-----END KEY\"\r\n" +
		"DB_PASSWORD: yaml-style\n" +
		"# API_TOKEN=commented-out\n" +
		"#secret: commented-yaml\n" +
		"A_SECRET='quoted-one' # was old-one\n" +
		"B_SECRET=\"two words\" PLAIN=1\r\n" +
		"# Set the password: see the manual\n" +
		"MODE=fast\n"
	want := "TLS_PRIVATE_KEY=\r\nDB_PASSWORD: \n# API_TOKEN=\n#secret: \nA_SECRET=\nB_SECRET=\n PLAIN=1\r\n" +
		"# Set the password: see the manual\nMODE=fast\n"
	clean, names, _, odd := blank(in)
	if clean != want || odd || !slices.Equal(names, []string{"TLS_PRIVATE_KEY", "DB_PASSWORD", "A_SECRET", "B_SECRET"}) {
		t.Fatalf("%q %v %v", clean, names, odd)
	}
	if _, _, _, odd := blank("A_TOKEN=\"never ends\nmore"); !odd {
		t.Fatal("an open quote needs a look")
	}

	dir := t.TempDir()
	file := filepath.Join(dir, ".env")
	os.WriteFile(file, []byte(want), 0o600)
	if err := fill(dir, names, map[string]string{"TLS_PRIVATE_KEY": "k", "DB_PASSWORD": "p", "A_SECRET": "a", "B_SECRET": "b"}); err != nil {
		t.Fatal(err)
	}
	read, err := dotenv.Read(file)
	if err != nil || read["TLS_PRIVATE_KEY"] != "k" || read["DB_PASSWORD"] != "p" || read["B_SECRET"] != "b" || read["PLAIN"] != "1" {
		t.Fatalf("%v %v", read, err)
	}
}

func TestBundleWarnsAboutWhatItCannotBlank(t *testing.T) {
	e := newEnv(t)
	e.demo(simple, "")
	e.write(demo+".env", "CERT=\"-----BEGIN PRIVATE KEY-----\nabc\n\"\n")
	e.write(demo+"more.env", "A_TOKEN=\"open\n")
	c, err := e.Look("demo")
	slices.Sort(c.Leaks)
	if err != nil || !slices.Equal(c.Leaks, []string{".env", "more.env"}) {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestBundleLeavesOutSecretFiles(t *testing.T) {
	for name, text := range map[string]string{
		"loads":  "services: {web: {image: x, ports: ['8080'], secrets: [a, b]}}\nsecrets:\n  a: {file: ./db_password}\n  b: {file: '${DIR}/pw.txt'}\n",
		"broken": "services: [\nsecrets:\n",
	} {
		e := newEnv(t)
		e.demo(simple, "")
		e.write(demo+"compose.yaml", text)
		e.write(demo+"compose.other.yaml", "secrets:\n  a: {file: ./db_password}\n  b: {file: ./keys/pw.txt}\n")
		e.write(demo+".env", "DIR=./keys\n")
		e.write(demo+"db_password", "hunter2-long\n")
		e.write(demo+"keys/pw.txt", "other-value")
		e.write(demo+"copy.cfg", "x = hunter2-long\n")
		b, err := e.collect("demo")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(b.Left, []string{"db_password", "keys/pw.txt"}) || b.data["db_password"] != nil || b.data["keys/pw.txt"] != nil ||
			!slices.Equal(b.Leaks, []string{"copy.cfg"}) {
			t.Fatalf("%s: %+v", name, b.Contents)
		}
	}
}

func TestBundleSavedData(t *testing.T) {
	e := newEnv(t)
	e.demo(simple, "")
	e.write(demo+"compose.yaml", "services: {web: {image: x, ports: ['8080'], volumes: ['./data:/data', './config:/config:ro', './empty:/e', './data:/again']}}\n")
	e.write(demo+"data/world", "ACCOUNTS")
	e.write(demo+"config/a.yaml", "x: 1\n")
	c, err := e.Look("demo")
	if err != nil || !slices.Equal(c.Writable, []string{"data"}) || !slices.Contains(c.Files, "data/world") {
		t.Fatalf("%+v %v", c, err)
	}
	e.write(demo+"data/huge", "")
	if err := os.Truncate(filepath.Join(e.home, demo, "data/huge"), 1<<40); err != nil {
		t.Fatal(err)
	}
	var refused Refused
	if _, err := e.Look("demo"); !errors.As(err, &refused) {
		t.Fatal(err)
	}
}

func TestContentsOfAnUnreadableProject(t *testing.T) {
	e := newEnv(t)
	e.demo(simple, "")
	e.write(demo+"compose.yaml", "services: [\n")
	c, err := e.Look("demo")
	text, _ := json.Marshal(c)
	if err != nil || strings.Contains(string(text), "null") {
		t.Fatalf("%s %v", text, err)
	}
}

func TestBackupRefusesLinks(t *testing.T) {
	for name, at := range map[string]string{"the folder": "web", "data": "web/world", "the way to data": "web/deep"} {
		e := newEnv(t)
		if _, err := e.Servers.Create("id: my\nstart: run\nport: 8080\ndir: ~/web\ndata: [world, deep/more]\n"); err != nil {
			t.Fatal(err)
		}
		e.write("elsewhere/more/a", "1")
		link := filepath.Join(e.home, at)
		os.MkdirAll(filepath.Dir(link), 0o700)
		if err := os.Symlink(filepath.Join(e.home, "elsewhere"), link); err != nil {
			t.Fatal(err)
		}
		var refused Refused
		if _, err := e.Backup(t.Context(), "my", password); !errors.As(err, &refused) || !strings.Contains(err.Error(), "is a link") {
			t.Fatal(name, err)
		}
	}
}

func TestBackupSaysWhatIsNotInIt(t *testing.T) {
	e := newEnv(t)
	for _, text := range []string{"id: a\nstart: run\nport: 8080\ndir: ~/a\n", "id: b\nstart: run\nport: 8081\ndir: ~/b\ndata: [save, sav]\n"} {
		if _, err := e.Servers.Create(text); err != nil {
			t.Fatal(err)
		}
	}
	e.write("b/save/x", "1")
	if g, err := e.Gaps("a"); err != nil || g.Dir != "~/a" || len(g.Missing) != 0 {
		t.Fatalf("%+v %v", g, err)
	}
	if g, err := e.Gaps("b"); err != nil || g.Dir != "" || !slices.Equal(g.Missing, []string{"sav"}) {
		t.Fatalf("%+v %v", g, err)
	}
}
