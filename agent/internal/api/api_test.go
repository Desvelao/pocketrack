package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent/internal/backup"
	"agent/internal/certs"
	"agent/internal/git"
	"agent/internal/images"
	"agent/internal/runtime"
	"agent/internal/store"
	"agent/internal/supervisor"
)

func newAPI(t *testing.T, token string) http.Handler {
	root := t.TempDir()
	s, err := supervisor.New(supervisor.Config{Root: root, Store: store.Store{Path: filepath.Join(root, "s.json")},
		Runtime: runtime.NewFake(), Now: time.Now, PortFree: func(int) bool { return true },
		Probe: func(context.Context, int, string) (string, error) { return "", nil }})
	if err != nil {
		t.Fatal(err)
	}
	m, err := images.New(images.Setup{Dir: filepath.Join(root, "images"), Data: filepath.Join(root, "udocker"), Runtime: runtime.NewFake(),
		Now: time.Now, Udocker: func() string { return "" }, Free: func() uint64 { return 1 << 40 }, UsedBy: s.UsedBy})
	if err != nil {
		t.Fatal(err)
	}
	b := &backup.Manager{Dir: filepath.Join(root, "restore"), Home: root, Servers: s, Images: m, Free: func() uint64 { return 1 << 40 }, Now: time.Now}
	g := &git.Manager{Dir: filepath.Join(root, "git"), Runtime: runtime.NewFake(), Servers: s, Free: func() uint64 { return 1 << 40 }}
	if err := errors.Join(b.Clean(), g.Clean()); err != nil {
		t.Fatal(err)
	}
	return New(Parts{s, m, &certs.Authority{Dir: filepath.Join(root, "ca"), Now: time.Now}, b, g, func() Status { return Status{Version: "test"} }}, token)
}

func call(h http.Handler, method, path, body, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTokenIsAlwaysNeeded(t *testing.T) {
	h := newAPI(t, "right")
	for _, path := range []string{"/v1/status", "/v1/projects", "/v1/images", "/v1/ca", "/nothing"} {
		for _, auth := range []string{"", "right", "Bearer ", "Bearer wrong"} {
			if w := call(h, "GET", path, "", auth); w.Code != 401 {
				t.Errorf("%s with %q: %d", path, auth, w.Code)
			}
		}
	}
	if w := call(h, "GET", "/v1/status", "", "Bearer right"); w.Code != 200 {
		t.Fatalf("got %d", w.Code)
	}
	if w := call(newAPI(t, ""), "GET", "/v1/status", "", "Bearer "); w.Code != 401 {
		t.Fatal("an empty token must not open the API")
	}
}

func TestProjectLifecycle(t *testing.T) {
	h := newAPI(t, "t")
	const text = "id: web\nstart: run\nport: 8080\nhealth: /\n"
	steps := []struct {
		method, path, body string
		code               int
		contains           string
	}{
		{"GET", "/v1/projects", "", 200, "[]"},
		{"POST", "/v1/projects", "id: web\n", 422, `"code":"start"`},
		{"POST", "/v1/projects", strings.Repeat("a", maxBody+1), 413, "too large"},
		{"POST", "/v1/projects", text, 201, `"state":"stopped"`},
		{"POST", "/v1/projects", text, 409, "already exists"},
		{"GET", "/v1/projects/web", "", 200, `"manifest":"id: web`},
		{"POST", "/v1/projects/web/start", "", 200, `"state":"starting"`},
		{"DELETE", "/v1/projects/web", "", 409, "stop the server"},
		{"GET", "/v1/projects/web/logs?bytes=0", "", 400, "bytes"},
		{"GET", "/v1/projects/web/logs", "", 200, ""},
		{"POST", "/v1/projects/web/stop", "", 200, `"state":"stopping"`},
		{"GET", "/v1/projects/none", "", 404, "no such"},
		{"POST", "/v1/projects/none/start", "", 404, "no such"},
	}
	for _, s := range steps {
		w := call(h, s.method, s.path, s.body, "Bearer t")
		if w.Code != s.code || !strings.Contains(w.Body.String(), s.contains) {
			t.Errorf("%s %s: %d %.200s", s.method, s.path, w.Code, w.Body)
		}
	}
}

func TestComposeImagesAndAddress(t *testing.T) {
	h := newAPI(t, "t")
	const draft = `{"id":"demo","name":"Demo","compose":"services: {web: {image: g, ports: [8080]}}"}`
	for _, s := range []struct {
		method, path, body string
		code               int
		contains           string
	}{
		{"POST", "/v1/compose/check", draft, 200, `"code":"image_missing"`},
		{"POST", "/v1/compose/check", "{", 400, "cannot be read"},
		{"GET", "/v1/projects/demo", "", 404, ""},
		{"POST", "/v1/compose", draft, 201, `"runtime":"compose"`},
		{"POST", "/v1/compose", draft, 409, "already exists"},
		{"POST", "/v1/projects/demo/start", "", 422, "has to be imported"},
		{"GET", "/v1/projects/demo/files", "", 200, `["compose.yaml",".env"]`},
		{"PUT", "/v1/projects/demo/files/conf/a.yaml", "x: 1", 204, ""},
		{"GET", "/v1/projects/demo/files/conf/a.yaml", "", 200, "x: 1"},
		{"DELETE", "/v1/projects/demo/files/conf/a.yaml", "", 204, ""},
		{"DELETE", "/v1/projects/demo/files/conf/a.yaml", "", 404, ""},
		{"DELETE", "/v1/projects/demo/files/compose.yaml", "", 422, "cannot be deleted"},
		{"GET", "/v1/projects/demo/files/..%2f..%2fs.json", "", 404, "no such text file"},
		{"GET", "/v1/projects/demo/exposed", "", 200, "[]"},
		{"GET", "/v1/projects/demo/logs?service=other", "", 404, ""},
		{"GET", "/v1/images", "", 200, `"ready":false`},
		{"POST", "/v1/images/uploads", "not an image", 422, "docker save"},
		{"POST", "/v1/images/uploads/x/confirm", "{}", 404, ""},
		{"DELETE", "/v1/images/x", "", 404, ""},
		{"PUT", "/v1/host-address", `{"address":"8.8.8.8"}`, 422, "private"},
		{"PUT", "/v1/host-address", `{"address":"192.168.43.1"}`, 204, ""},
		{"GET", "/v1/ca", "", 200, "BEGIN CERTIFICATE"},
	} {
		w := call(h, s.method, s.path, s.body, "Bearer t")
		if w.Code != s.code || !strings.Contains(w.Body.String(), s.contains) {
			t.Errorf("%s %s: %d %.200s", s.method, s.path, w.Code, w.Body)
		}
	}
}

func TestNewRoutes(t *testing.T) {
	h := newAPI(t, "t")
	const draft = `{"id":"demo","name":"Demo","compose":"services: {web: {image: g, ports: [8080]}}"}`
	for _, s := range []struct {
		method, path, body string
		code               int
		contains           string
	}{
		{"POST", "/v1/compose", draft, 201, ""},
		{"POST", "/v1/projects/demo/restart", "", 422, "has to be imported"},
		{"POST", "/v1/projects/none/restart", "", 404, ""},
		{"POST", "/v1/projects/demo/backup", `{"password":"short"}`, 422, "characters"},
		{"POST", "/v1/projects/none/backup", `{"password":"long enough"}`, 404, ""},
		{"POST", "/v1/projects/demo/backup", `{"password":"long enough"}`, 200, "age-encryption"},
		{"GET", "/v1/projects/demo/bundle/contents", "", 200, `"compose.yaml"]`},
		{"GET", "/v1/projects/demo/bundle", "", 422, "imported first"},
		{"POST", "/v1/restore", "nonsense", 422, "not a backup"},
		{"POST", "/v1/restore/x/confirm", "{}", 404, ""},
		{"DELETE", "/v1/restore/x", "", 404, ""},
		{"GET", "/v1/git", "", 404, ""},
		{"POST", "/v1/git", `{"id":"a","url":"http://x/y"}`, 422, "https://"},
		{"POST", "/v1/git", `{"id":"a","url":"https://me:secret@x/y"}`, 422, "password"},
		{"POST", "/v1/projects/demo/update", "", 422, "does not come from Git"},
		{"GET", "/v1/storage", "", 200, `"id":"demo"`},
		{"POST", "/v1/storage/cleanup", `{"images":["x"]}`, 404, ""},
		{"POST", "/v1/storage/cleanup", `{}`, 204, ""},
		{"POST", "/v1/images/x/restore", "", 404, ""},
		{"POST", "/v1/images/download", `{"name":"BAD NAME"}`, 422, "valid"},
		{"DELETE", "/v1/images/download", "", 404, ""},
		{"DELETE", "/v1/registries/x", "", 404, ""},
	} {
		w := call(h, s.method, s.path, s.body, "Bearer t")
		if w.Code != s.code || !strings.Contains(w.Body.String(), s.contains) {
			t.Errorf("%s %s: %d %.200s", s.method, s.path, w.Code, w.Body)
		}
	}
}

func TestPushCode(t *testing.T) {
	h := newAPI(t, "t")
	make := func() string {
		var c PushCode
		json.Unmarshal(call(h, "POST", "/v1/push-code", "", "Bearer t").Body.Bytes(), &c)
		return "Bearer push-" + c.Code
	}
	try := func(method, path, auth string, want int) {
		t.Helper()
		if w := call(h, method, path, "not an image", auth); w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
	}
	try("POST", "/v1/images/uploads", "Bearer push-", 401) // there is none yet
	good := make()
	for _, p := range [][2]string{{"GET", "/v1/status"}, {"GET", "/v1/images"}, {"POST", "/v1/push-code"}, {"GET", "/v1/projects"}, {"POST", "/v1/restore"}, {"DELETE", "/v1/images/uploads/x"}} {
		try(p[0], p[1], good, 403)
	}
	try("POST", "/v1/images/uploads", good, 422) // accepted, but not an image, so the code can be used again
	try("POST", "/v1/images/uploads", good, 422)
	for range codeTries {
		try("POST", "/v1/images/uploads", "Bearer push-WRONG", 401)
	}
	try("POST", "/v1/images/uploads", good, 401) // too many wrong ones
	good = make()
	call(h, "DELETE", "/v1/push-code", "", "Bearer t")
	try("POST", "/v1/images/uploads", good, 401)

	now := time.Unix(0, 0)
	c := &code{now: func() time.Time { return now }}
	text := c.make().Code
	now = now.Add(codeLife)
	if c.valid(text) {
		t.Fatal("too old")
	}
}
