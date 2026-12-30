package main

import (
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStatus(t *testing.T) {
	root := t.TempDir()
	check := func(address string, want int, words ...string) {
		t.Helper()
		var out strings.Builder
		code, err := status(root, address, &out)
		if code != want || (err != nil) != (want == statusNoAnswer) {
			t.Fatalf("code %d, error %v, output %q", code, err, out.String())
		}
		for _, w := range words {
			if !strings.Contains(out.String(), w) {
				t.Errorf("no %q in %q", w, out.String())
			}
		}
	}
	check("127.0.0.1:1", statusNotRunning, "not running")
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatal("asking for the status made files")
	}

	var tokens []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.Header.Get("Authorization"))
		io.WriteString(w, `{"version":"1.2.3","uptimeSeconds":90,"diskFree":2000000000,"diskTotal":8000000000,"udocker":true}`)
	}))
	defer server.Close()
	address := server.Listener.Addr().String()
	write := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(root, "agent", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("lock", []byte("4321"))
	write("token", []byte("secret\n"))
	write("tls/cert.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	check(address, statusNotRunning, "not running") // the lock of an agent that ended

	lock, err := os.Open(filepath.Join(root, "agent", "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	check(address, statusRunning, "pid 4321", "version 1.2.3", "uptime 1m30s", "2.0 GB free of 8.0 GB", "docker support installed")
	if len(tokens) != 1 || tokens[0] != "Bearer secret" {
		t.Fatalf("tokens %q", tokens)
	}

	// Another program on the port, with a certificate that is not the one of the agent, gets no token.
	write("tls/cert.pem", []byte("-----BEGIN CERTIFICATE-----\n-----END CERTIFICATE-----\n"))
	check(address, statusNoAnswer, "pid 4321")
	if len(tokens) != 1 {
		t.Fatal("the token was sent to a program that is not the agent")
	}
}

func TestStopServers(t *testing.T) {
	root := t.TempDir()
	if err := stopServers(root, "127.0.0.1:1", time.Second); err != nil {
		t.Fatalf("an agent that never had a server has nothing to stop: %v", err)
	}
	state := "running"
	var asked []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		if r.Method == "POST" {
			state = "stopped"
			return
		}
		fmt.Fprintf(w, `[{"id":"web","state":%q},{"id":"old","state":"failed"}]`, state)
	}))
	defer server.Close()
	os.MkdirAll(filepath.Join(root, "agent", "tls"), 0o700)
	for name, data := range map[string][]byte{"state.json": nil, "token": []byte("secret"),
		"tls/cert.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})} {
		if err := os.WriteFile(filepath.Join(root, "agent", name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := stopServers(root, server.Listener.Addr().String(), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /v1/projects", "POST /v1/projects/web/stop", "GET /v1/projects"}
	if !slices.Equal(asked, want) {
		t.Fatalf("asked %v", asked)
	}
}
