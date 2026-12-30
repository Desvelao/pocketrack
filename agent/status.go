package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent/internal/api"
)

// The exit codes of the status command. 3 is what service tools use for a program that does not run.
const (
	statusRunning    = 0
	statusNoAnswer   = 1
	statusNotRunning = 3
)

// status says whether an agent runs and what it tells about itself. It changes nothing: it makes no token, no
// certificate and no folder. The version is the one of the running agent, which can be older than this program.
func status(root, address string, out io.Writer) (int, error) {
	f, err := os.Open(filepath.Join(root, "agent", "lock"))
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(out, "not running")
		return statusNotRunning, nil
	}
	if err != nil {
		return statusNoAnswer, err
	}
	defer f.Close() // gives the lock back if we got it
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
		fmt.Fprintln(out, "not running")
		return statusNotRunning, nil
	}
	pid, err := io.ReadAll(f)
	if err != nil {
		return statusNoAnswer, err
	}
	fmt.Fprintf(out, "running, pid %s\n", strings.TrimSpace(string(pid)))
	var st api.Status
	if err := call(root, address, "GET", "/v1/status", &st); err != nil {
		return statusNoAnswer, fmt.Errorf("the agent does not answer: %w", err)
	}
	docker := "not installed"
	if st.Udocker {
		docker = "installed"
	}
	fmt.Fprintf(out, "version %s\nuptime %s\ndisk %.1f GB free of %.1f GB\ndocker support %s\n",
		st.Version, time.Duration(st.UptimeSeconds)*time.Second, float64(st.DiskFree)/1e9, float64(st.DiskTotal)/1e9, docker)
	return statusRunning, nil
}

// call asks the agent of root. It sends the token only to whoever has the certificate of that agent, as the app does:
// any program can take the port. The answer is read into answer, if it is not nil.
func call(root, address, method, path string, answer any) error {
	token, err := os.ReadFile(filepath.Join(root, "agent", "token"))
	if err != nil {
		return err
	}
	cert, err := os.ReadFile(filepath.Join(identity(root), "cert.pem"))
	if err != nil {
		return err
	}
	trusted := x509.NewCertPool()
	if !trusted.AppendCertsFromPEM(cert) {
		return errors.New("the certificate of the agent cannot be read")
	}
	// A transport of its own uses no proxy from the environment.
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: trusted, MinVersion: tls.VersionTLS12},
	}}
	req, err := http.NewRequest(method, "https://"+address+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(answer)
}
