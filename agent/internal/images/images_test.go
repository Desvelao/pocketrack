package images

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent/internal/runtime"
)

type entry struct{ name, data, link string }

func pack(entries ...entry) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.data)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		}
		w.WriteHeader(h)
		io.WriteString(w, e.data)
	}
	w.Close()
	return b.Bytes()
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func config(arch, note string) string {
	return fmt.Sprintf(`{"architecture":%q,"os":"linux","note":%q,"config":{"User":"node","Env":["PORT=8080"],"Cmd":["run"],
		"Volumes":{"/data":{}},"ExposedPorts":{"8080/tcp":{}},"Healthcheck":{"Test":["CMD","check"],"Interval":30000000000}}}`, arch, note)
}

func modern(arch, tags string) []entry {
	c := config(arch, tags)
	return []entry{{name: "blobs/sha256/" + sum("layer"), data: "layer"}, {name: "blobs/sha256/" + sum(c), data: c},
		{name: "manifest.json", data: fmt.Sprintf(`[{"Config":"blobs/sha256/%s","RepoTags":%s,"Layers":["blobs/sha256/%s"]}]`, sum(c), tags, sum("layer"))}}
}

type env struct {
	*Manager
	rt   *runtime.Fake
	free uint64
	used []string
	dir  string
}

func newEnv(t *testing.T) *env {
	e := &env{rt: runtime.NewFake(), free: 10 << 30, dir: t.TempDir()}
	os.MkdirAll(filepath.Join(e.dir, "udocker", "lib"), 0o700)
	os.WriteFile(filepath.Join(e.dir, "udocker", "lib", "VERSION"), nil, 0o600)
	e.open(t)
	return e
}

func (e *env) open(t *testing.T) {
	m, err := New(Setup{Dir: filepath.Join(e.dir, "images"), Data: filepath.Join(e.dir, "udocker"), Shell: "/bin/sh",
		Udocker: func() string { return "/bin/udocker" }, Runtime: e.rt, Now: func() time.Time { return time.Unix(1, 0) },
		Free: func() uint64 { return e.free }, Arch: "arm64", UsedBy: func(string) []string { return e.used }})
	if err != nil {
		t.Fatal(err)
	}
	e.Manager = m
}

func (e *env) left(t *testing.T) int {
	files, err := os.ReadDir(filepath.Join(e.dir, "images", "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func (e *env) done(code int) { e.rt.Exit(e.rt.Last(), code); e.Tick() }

func TestImport(t *testing.T) {
	e := newEnv(t)
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	z.Write(pack(modern("arm64", `["web:dev"]`)...))
	z.Close()
	u, err := e.Receive(&zipped)
	if err != nil || len(u.Images) != 1 {
		t.Fatalf("%v %v", u, err)
	}
	f := u.Images[0]
	if !f.Fits || f.Names[0] != "web:dev" || f.Size != 5 || f.config.User != "node" || f.config.Healthcheck.Interval != 30*time.Second {
		t.Fatalf("%+v", f)
	}
	if err := e.Confirm(u.ID, []Choice{{f.ID, "web:dev"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.Install(); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
	if _, ok := e.Find("web:dev"); ok {
		t.Fatal("not loaded yet")
	}
	// What udocker gets: the layer, the configuration and an index with the internal name.
	names, text := map[string]bool{}, ""
	file, _ := os.Open(e.rt.Started[0].Args[5])
	for r := tar.NewReader(file); ; {
		h, err := r.Next()
		if err != nil {
			break
		}
		names[h.Name] = true
		if h.Name == "index.json" {
			b, _ := io.ReadAll(r)
			text = string(b)
		}
	}
	if !names["blobs/sha256/"+sum("layer")] || !names["oci-layout"] || names["manifest.json"] || !strings.Contains(text, internal(f.ID)) {
		t.Fatalf("%v %s", names, text)
	}
	e.done(0)
	i, ok := e.Find("web:dev")
	if v := e.View(); !ok || i.Config.Cmd[0] != "run" || v.Job.State != "done" || v.Upload != nil || e.left(t) != 0 {
		t.Fatalf("%+v %+v", i, v)
	}
	e.open(t)
	if _, ok := e.Find("web:dev"); !ok {
		t.Fatal("must be remembered")
	}

	// A newer build with the same name.
	u, _ = e.Receive(bytes.NewReader(pack(modern("arm64", `["web:dev","web:2"]`)...)))
	e.Confirm(u.ID, []Choice{{u.Images[0].ID, "web:dev"}})
	e.done(0)
	if j, _ := e.Find("web:dev"); j.ID == i.ID || len(e.View().Images) != 2 {
		t.Fatal("the name must move to the new image and the old one must stay")
	}
	e.used = []string{"Web"}
	if err := e.Delete(u.Images[0].ID); err == nil || !strings.Contains(err.Error(), "Web") {
		t.Fatalf("got %v", err)
	}
	e.used = nil
	if err := e.Delete(i.ID); err != nil {
		t.Fatal(err)
	}
	e.done(0)
	if len(e.View().Images) != 1 {
		t.Fatal("should be deleted")
	}
}

func TestFailedCancelledAndInterruptedImportsLeaveNothing(t *testing.T) {
	for _, how := range []string{"failed", "cancelled", "interrupted"} {
		e := newEnv(t)
		u, err := e.Receive(bytes.NewReader(pack(modern("arm64", `null`)...)))
		if err != nil || len(u.Images[0].Names) != 0 {
			t.Fatal(u, err)
		}
		if err := e.Confirm(u.ID, []Choice{{u.Images[0].ID, " "}}); err == nil {
			t.Fatal("a name is needed")
		}
		if err := e.Confirm(u.ID, []Choice{{u.Images[0].ID, "web"}}); err != nil {
			t.Fatal(err)
		}
		switch how {
		case "failed":
			e.done(1)
		case "cancelled":
			e.Cancel(u.ID)
			e.Tick()
		case "interrupted":
			e.open(t)
		}
		if len(e.rt.Started) != 2 || e.rt.Started[1].Args[2] != forget {
			t.Fatalf("%s: udocker must forget the partial image", how)
		}
		if err := e.Dismiss(); !errors.Is(err, ErrBusy) {
			t.Fatalf("%s: a job that runs cannot be dismissed: %v", how, err)
		}
		e.done(0)
		if v := e.View(); len(v.Images) != 0 || v.Job.State != "failed" || v.Job.Error == "" || e.left(t) != 0 {
			t.Fatalf("%s: %+v", how, v.Job)
		}
		if err := e.Dismiss(); err != nil || e.View().Job != nil {
			t.Fatalf("%s: %v", how, err)
		}
	}
}

func TestCancelAWaitingUploadDuringAnotherJob(t *testing.T) {
	for _, job := range []string{"setup", "delete"} {
		e := newEnv(t)
		var old []string
		for _, note := range []string{`["a"]`, `["b"]`} {
			u, _ := e.Receive(bytes.NewReader(pack(modern("arm64", note)...)))
			e.Confirm(u.ID, []Choice{{u.Images[0].ID, note[2:3]}})
			e.done(0)
			old = append(old, u.Images[0].ID)
		}
		u, err := e.Receive(bytes.NewReader(pack(modern("arm64", `["c"]`)...)))
		if err != nil {
			t.Fatal(err)
		}
		if job == "setup" {
			err = e.Install()
		} else {
			err = e.Delete(old...)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Cancel(u.ID); err != nil {
			t.Fatal(err)
		}
		if e.View().Upload != nil || e.left(t) != 0 {
			t.Fatalf("%s: the upload must be gone", job)
		}
		e.done(0)
		if job == "delete" {
			e.done(0) // the second image
		}
		if v := e.View(); v.Job.State != "done" || job == "delete" && len(v.Images) != 0 {
			t.Fatalf("%s: %+v %v", job, v.Job, v.Images)
		}
	}
}

func TestOldLayoutWithLinks(t *testing.T) {
	c := config("arm64", "old")
	entries := []entry{{name: "a/layer.tar", data: "one"}, {name: "b/layer.tar", link: "../a/layer.tar"}, {name: "c.json", data: c},
		{name: "manifest.json", data: `[{"Config":"c.json","RepoTags":["old:1"],"Layers":["a/layer.tar","b/layer.tar"]}]`}}
	u, err := newEnv(t).Receive(bytes.NewReader(pack(entries...)))
	if err != nil {
		t.Fatal(err)
	}
	if f := u.Images[0]; f.ID != sum(c) || len(f.layers) != 2 || f.layers[0] != f.layers[1] || len(f.layers[0]) != 64 {
		t.Fatalf("%+v", f)
	}
}

func TestBadArchives(t *testing.T) {
	good := modern("arm64", `["web:dev"]`)
	whole := pack(good...)
	for what, data := range map[string][]byte{
		"docker save":  []byte("a picture, not an archive"),
		"not complete": whole[:514],
		"checksum":     pack(append([]entry{{name: "blobs/sha256/" + sum("x"), data: "y"}}, good...)...),
		"missing":      pack(good[1:]...),
		"manifest":     pack(good[:2]...),
		"unsafe":       pack(append([]entry{{name: "../../.bashrc", data: "y"}}, good...)...),
		"twice":        pack(append(good, good[0])...),
	} {
		e := newEnv(t)
		var refused Refused
		if _, err := e.Receive(bytes.NewReader(data)); !errors.As(err, &refused) || !strings.Contains(err.Error(), what) {
			t.Errorf("%s: got %v", what, err)
		}
		if e.left(t) != 0 {
			t.Errorf("%s: a file was left", what)
		}
	}
}

func TestWrongProcessorAndSpace(t *testing.T) {
	e := newEnv(t)
	u, _ := e.Receive(bytes.NewReader(pack(modern("amd64", `["web:dev"]`)...)))
	if err := e.Confirm(u.ID, []Choice{{u.Images[0].ID, "web"}}); err == nil || !strings.Contains(err.Error(), "linux/arm64") {
		t.Fatalf("got %v", err)
	}
	e.free = 0
	if _, err := e.Receive(bytes.NewReader(pack(modern("arm64", `["web:dev"]`)...))); !errors.Is(err, ErrSpace) || e.left(t) != 0 {
		t.Fatalf("got %v", err)
	}
}

func TestSetupGoesOnWithoutTheAgent(t *testing.T) {
	e := newEnv(t)
	os.Remove(filepath.Join(e.dir, "udocker", "lib", "VERSION"))
	u, _ := e.Receive(bytes.NewReader(pack(modern("arm64", `["web:dev"]`)...)))
	if err := e.Confirm(u.ID, []Choice{{u.Images[0].ID, "web"}}); !errors.Is(err, ErrSetup) {
		t.Fatalf("got %v", err)
	}
	e.Install()
	e.open(t)
	if len(e.rt.Signals) != 0 || e.View().Job.State != "running" {
		t.Fatal("must not be stopped")
	}
	os.WriteFile(filepath.Join(e.dir, "udocker", "lib", "VERSION"), nil, 0o600)
	e.done(0)
	if v := e.View(); !v.Ready || v.Job.State != "done" {
		t.Fatalf("%+v", v)
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{"web": "web:latest", "docker.io/library/postgres:17": "postgres:17", " a/b:c ": "a/b:c", "ghcr.io/x/y": "ghcr.io/x/y:latest"} {
		if got, err := Name(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := Name("Bad Name"); err == nil {
		t.Error("should be refused")
	}
}
