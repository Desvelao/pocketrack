package images

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func (e *env) load(t *testing.T, tags string) string {
	t.Helper()
	u, err := e.Receive(bytes.NewReader(pack(modern("arm64", tags)...)))
	if err != nil {
		t.Fatal(err)
	}
	id := u.Images[0].ID
	if err := e.Confirm(u.ID, []Choice{{id, "web:dev"}}); err != nil {
		t.Fatal(err)
	}
	if e.View().Job.State == "running" {
		e.done(0)
	}
	return id
}

func TestRollBackAndForth(t *testing.T) {
	e := newEnv(t)
	one, two, three := e.load(t, `["a:1"]`), e.load(t, `["a:2"]`), e.load(t, `["a:3"]`)
	now := func(want string) {
		t.Helper()
		if i, ok := e.Find("web:dev"); !ok || i.ID != want {
			t.Fatalf("got %v", i.ID)
		}
	}
	now(three)
	for _, id := range []string{one, three, two} {
		if err := e.Restore(id); err != nil {
			t.Fatal(err)
		}
		now(id)
	}
	if err := e.Restore(two); err == nil {
		t.Fatal("it has its name already")
	}
	e.open(t)
	if err := e.Restore(one); err != nil {
		t.Fatal("must be remembered", err)
	}
	if e.load(t, `["a:2"]`) != two { // the same build again
		t.Fatal("must be known")
	}
	now(two)
	if n := len(e.View().Images); n != 3 {
		t.Fatal(n)
	}

	// All or nothing.
	if err := e.Delete(one, "nothing"); err == nil || len(e.View().Images) != 3 {
		t.Fatal(err)
	}
	if err := e.Delete(one, three); err != nil {
		t.Fatal(err)
	}
	e.done(0)
	e.done(0)
	if v := e.View(); len(v.Images) != 1 || v.Job.State != "done" {
		t.Fatalf("%+v", v)
	}
}

func TestExportCanBeImported(t *testing.T) {
	e := newEnv(t)
	id := e.load(t, `["web:dev"]`)
	if _, err := e.Export([]string{"none"}); err == nil {
		t.Fatal("there is no such image")
	}
	// As udocker 1.3.17 keeps it.
	dir := filepath.Join(e.dir, "udocker", "repos", "phone", id[:12], "v1")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, sum("layer")+".layer"), []byte("layer"), 0o600)
	os.WriteFile(filepath.Join(dir, "container.json"), []byte(config("arm64", `["web:dev"]`)), 0o600)
	text, _ := json.Marshal([]string{sum("layer")})
	os.WriteFile(filepath.Join(dir, "ancestry"), text, 0o600)
	x, err := e.Export([]string{"web:dev"})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := x.WriteTo(&out); err != nil || int64(out.Len()) != x.Size() {
		t.Fatal(err, out.Len(), x.Size())
	}
	u, err := newEnv(t).Receive(&out)
	if err != nil || u.Images[0].ID != id || !slices.Equal(u.Images[0].Names, []string{"web:dev"}) {
		t.Fatalf("%+v %v", u, err)
	}
}

func (e *env) settle(t *testing.T) *Job {
	t.Helper()
	for range 200 {
		if j := e.View().Job; j.State != "running" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still running")
	return nil
}

func TestDownload(t *testing.T) {
	private := false
	reg := registry.New(registry.Logger(log.New(io.Discard, "", 0)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); private && (user != "me" || pass != "hunter22") {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(401)
			return
		}
		reg.ServeHTTP(w, r)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	index := v1.ImageIndex(empty.Index)
	for _, arch := range []string{"amd64", "arm64"} {
		i, _ := random.Image(2000, 2)
		c, _ := i.ConfigFile()
		c.Architecture, c.OS = arch, "linux"
		i, _ = mutate.ConfigFile(i, c)
		index = mutate.AppendManifests(index, mutate.IndexAddendum{Add: i, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: arch}}})
	}
	ref, _ := name.ParseReference(host + "/team/web:1")
	if err := remote.WriteIndex(ref, index); err != nil {
		t.Fatal(err)
	}
	digest, _ := index.Digest()

	e := newEnv(t)
	e.Manager.insecure, e.Manager.cfg.Transport = true, http.DefaultTransport
	for _, text := range []string{host + "/team/web:1", host + "/team/web@" + digest.String()} {
		if err := e.Download(text, "", ""); err != nil {
			t.Fatal(err)
		}
		if j := e.settle(t); j.State != "done" {
			t.Fatal(j.Error)
		}
		u := e.View().Upload
		if u == nil || len(u.Images) != 1 || !u.Images[0].Fits || len(u.Images[0].layers) != 2 {
			t.Fatalf("%+v", u)
		}
	}

	private = true
	e.Download(host+"/team/web:1", "me", "wrong")
	if j := e.settle(t); j.State != "failed" || !strings.Contains(j.Error, "account") || len(e.View().Registries) != 0 {
		t.Fatalf("%+v", j)
	}
	for range 2 { // the second time with the saved account
		e.Download(host+"/team/web:1", map[bool]string{true: "me"}[len(e.View().Registries) == 0], map[bool]string{true: "hunter22"}[len(e.View().Registries) == 0])
		if j := e.settle(t); j.State != "done" || !slices.Equal(e.View().Registries, []string{host}) {
			t.Fatalf("%+v", j)
		}
	}
	if text, _ := json.Marshal(e.View()); strings.Contains(string(text), "hunter22") {
		t.Fatal("the token must not leave the agent")
	}
	e.Forget(host)
	if len(e.View().Registries) != 0 {
		t.Fatal("must be forgotten")
	}
	private = false
	e.Download(host+"/team/none:1", "", "")
	if j := e.settle(t); !strings.Contains(j.Error, "does not have") {
		t.Fatal(j.Error)
	}
	e.Manager.insecure = false
	if err := e.Download(host+"/team/web:1", "", ""); err == nil {
		t.Fatal("no https")
	}
}
