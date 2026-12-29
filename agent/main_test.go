package main

import (
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheLibraryOfTermuxIsAddedOnce(t *testing.T) {
	prefix := t.TempDir()
	if got := environment([]string{"A=1"}, prefix); len(got) != 1 {
		t.Fatalf("there is no library: %v", got)
	}
	os.Mkdir(filepath.Join(prefix, "lib"), 0o700)
	library := filepath.Join(prefix, "lib", "libtermux-exec.so")
	os.WriteFile(library, nil, 0o600)
	if got := environment([]string{"A=1"}, prefix); !slices.Equal(got, []string{"A=1", "LD_PRELOAD=" + library}) {
		t.Fatalf("%v", got)
	}
	if got := environment([]string{"LD_PRELOAD=x"}, prefix); !slices.Equal(got, []string{"LD_PRELOAD=x"}) {
		t.Fatalf("%v", got)
	}
	if got := environment(nil, ""); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

// Android kills the agent for the system calls behind these functions, and no test on a PC would notice.
func TestNothingThatAndroidForbids(t *testing.T) {
	forbidden := regexp.MustCompile(`(?i)\broot\.Chmod\(|\bexec\.LookPath\(|\bos\.Lchown\(|unix\.Openat2`)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		text, err := os.ReadFile(path)
		if at := forbidden.FindString(string(text)); at != "" {
			t.Errorf("%s uses %s", path, at)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProbeSaysWhichProtocolAnswers(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(404)
		}
	})
	port := func(s *httptest.Server) int { return s.Listener.Addr().(*net.TCPAddr).Port }
	plain, secure := httptest.NewServer(handler), httptest.NewUnstartedServer(handler)
	secure.Config.ErrorLog = log.New(io.Discard, "", 0)
	secure.StartTLS()
	defer secure.Close()
	for _, c := range []struct {
		port       int
		path, want string
		fails      bool
	}{{port(plain), "/health", "http", false}, {port(secure), "/health", "https", false}, {port(plain), "", "", false},
		{port(secure), "", "", false}, {port(plain), "/none", "", true}, {port(secure), "/none", "", true}} {
		if got, err := probe(t.Context(), c.port, c.path); got != c.want || (err != nil) != c.fails {
			t.Errorf("%+v: got %q, %v", c, got, err)
		}
	}
	plain.Close()
	if _, err := probe(t.Context(), port(plain), "/health"); err == nil {
		t.Error("nothing is there")
	}
}
