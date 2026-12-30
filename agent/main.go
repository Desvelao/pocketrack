// Command agent runs in Termux and manages the servers of this phone for the Android app.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"agent/internal/api"
	"agent/internal/backup"
	"agent/internal/certs"
	"agent/internal/git"
	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/runtime"
	"agent/internal/store"
	"agent/internal/supervisor"
)

var version = "dev" // set by the build

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	// The app decides where everything is by where it puts the program: <root>/agent/agent.
	self, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(self))
	address := "127.0.0.1:" + strconv.Itoa(manifest.AgentPort)
	command := ""
	if len(os.Args) == 2 || len(os.Args) == 3 && os.Args[1] == "stop-servers" {
		command = os.Args[1]
	}
	switch command {
	case "serve":
		err = serve(home, root)
	case "stop":
		err = stop(root)
	case "status":
		var code int
		code, err = status(root, address, os.Stdout)
		if err != nil {
			log.Print(err)
		}
		os.Exit(code)
	case "stop-servers":
		// Also of an earlier folder, which the install script names.
		of := root
		if len(os.Args) == 3 {
			of = os.Args[2]
		}
		err = stopServers(of, address, time.Minute)
	case "testserver":
		err = testServer()
	case "cert":
		var text []byte
		if _, text, err = certs.Identity(identity(root), time.Now); err == nil {
			_, err = os.Stdout.Write(text)
		}
	case "version":
		fmt.Println(version)
	default:
		err = errors.New("usage: agent serve|stop|stop-servers [folder]|status|cert|testserver|version")
	}
	if err != nil {
		log.Fatal(err)
	}
}

// identity is the folder of the certificate with which the agent answers the app.
func identity(root string) string { return filepath.Join(root, "agent", "tls") }

func serve(home, root string) error {
	own, projects := filepath.Join(root, "agent"), filepath.Join(root, "projects")
	for _, d := range []string{own, projects} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	lock, err := os.OpenFile(filepath.Join(own, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("the agent is already running")
	}
	lock.Truncate(0)
	lock.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)

	if err := writeManage(root); err != nil {
		return err
	}
	token, err := os.ReadFile(filepath.Join(own, "token"))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(token))) < 32 {
		return errors.New("the token is too short")
	}
	proof, _, err := certs.Identity(identity(root), time.Now)
	if err != nil {
		return err
	}
	// Only this phone can reach the agent: this address is fixed on purpose.
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(manifest.AgentPort))
	if err != nil {
		return err
	}
	shell := findProgram("bash")
	if shell == "" {
		if shell = findProgram("sh"); shell == "" {
			return errors.New("there is no shell")
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// A folder of its own: the user may also use udocker for other things.
	data := filepath.Join(root, "udocker")
	env := append(environment(os.Environ(), os.Getenv("PREFIX")), "AGENT_BIN="+self, "UDOCKER_DIR="+data)
	native := runtime.NewNative(shell)
	udocker := func() string { return findProgram("udocker") }
	free := func() uint64 { free, _ := space(root); return free }
	ca := &certs.Authority{Dir: filepath.Join(root, "ca"), Now: time.Now}
	var sup *supervisor.Supervisor
	shelf, err := images.New(images.Setup{Dir: filepath.Join(root, "images"), Data: data, Shell: shell, Udocker: udocker,
		Runtime: native, Now: time.Now, Free: free, Arch: goruntime.GOARCH, Env: env,
		UsedBy:    func(name string) []string { return sup.UsedBy(name) },
		Transport: transport(os.Getenv("PREFIX"))})
	if err != nil {
		return err
	}
	sup, err = supervisor.New(supervisor.Config{
		Root: projects, Home: home, Store: store.Store{Path: filepath.Join(own, "state.json")},
		Runtime: native, Now: time.Now, Probe: probe, PortFree: portFree, UDPFree: udpFree, Env: env,
		Shell: shell, Images: shelf, Data: data, Distros: filepath.Join(os.Getenv("PREFIX"), "var", "lib", "proot-distro", "containers"), Udocker: udocker, Free: free, Certify: ca.Certify, Reach: reach, Meter: runtime.Meter,
	})
	if err != nil {
		return err
	}
	saves := &backup.Manager{Dir: filepath.Join(root, "restore"), Root: root, Home: home, Servers: sup, Images: shelf, Free: free, Now: time.Now}
	repos := &git.Manager{Dir: filepath.Join(root, "git"), Shell: shell, Env: env, Runtime: native, Servers: sup, Free: free}
	if err := errors.Join(saves.Clean(), repos.Clean()); err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	ticking := make(chan struct{})
	go func() {
		defer close(ticking)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				shelf.Tick()
				sup.Tick(ctx)
				repos.Tick()
			}
		}
	}()

	began := time.Now()
	// HTTP/1.1 only: the handlers that refuse or give up in the middle of a file rely on it.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	server := &http.Server{ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, Protocols: protocols,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{proof}, MinVersion: tls.VersionTLS12},
		Handler: api.New(api.Parts{Servers: sup, Images: shelf, CA: ca, Backup: saves, Git: repos, Status: func() api.Status {
			st := api.Status{Version: version, UptimeSeconds: int64(time.Since(began).Seconds()), Udocker: shelf.Ready()}
			st.DiskFree, st.DiskTotal = space(root)
			return st
		}}, strings.TrimSpace(string(token)))}
	go func() {
		<-ctx.Done()
		stopping, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		server.Shutdown(stopping)
	}()
	log.Printf("agent %s listens on %s", version, listener.Addr())
	if err := server.ServeTLS(listener, "", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	// The servers go on: the next agent, such as a newer version, takes them over.
	<-ticking
	return nil
}

func stop(root string) error {
	f, err := os.OpenFile(filepath.Join(root, "agent", "lock"), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	free := func() bool { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
	if free() {
		return nil // nobody holds it, so the number in it means nothing
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return errors.New("cannot find the running agent")
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return err
	}
	for range 100 {
		if free() {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the agent did not stop")
}

// findProgram looks in PATH. Android kills the emulator build of the agent for the system call in exec.LookPath.
func findProgram(name string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// environment adds what a login shell of Termux has and a command from another app does not: the library with which
// programs find /bin/sh and /usr/bin/env. udocker and most scripts of npm fail without it.
func environment(env []string, prefix string) []string {
	for _, e := range env {
		if strings.HasPrefix(e, "LD_PRELOAD=") {
			return env
		}
	}
	for _, name := range []string{"libtermux-exec-ld-preload.so", "libtermux-exec.so"} {
		library := filepath.Join(prefix, "lib", name)
		if _, err := os.Stat(library); prefix != "" && err == nil {
			return append(env, "LD_PRELOAD="+library)
		}
	}
	return env
}

// transport reaches registries. Android has no list of name servers and Go looks for one, so it uses the one of Termux.
func transport(prefix string) http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	servers := []string{"8.8.8.8", "8.8.4.4"}
	if text, err := os.ReadFile(filepath.Join(prefix, "etc", "resolv.conf")); prefix != "" && err == nil {
		var found []string
		for line := range strings.Lines(string(text)) {
			if f := strings.Fields(line); len(f) > 1 && f[0] == "nameserver" && net.ParseIP(f[1]) != nil {
				found = append(found, f[1])
			}
		}
		if len(found) > 0 {
			servers = found
		}
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	if prefix != "" {
		next := uint32(0)
		dialer.Resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			n := atomic.AddUint32(&next, 1)
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, net.JoinHostPort(servers[int(n)%len(servers)], "53"))
		}}
		if text, err := os.ReadFile(filepath.Join(prefix, "etc", "tls", "cert.pem")); err == nil {
			if pool := x509.NewCertPool(); pool.AppendCertsFromPEM(text) {
				t.TLSClientConfig = &tls.Config{RootCAs: pool}
			}
		}
	}
	t.DialContext = dialer.DialContext
	return t
}

func space(dir string) (free, total uint64) {
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil {
		return 0, 0
	}
	return fs.Bavail * uint64(fs.Bsize), fs.Blocks * uint64(fs.Bsize)
}

func reach(address string, port int) bool {
	c, err := net.DialTimeout("tcp4", net.JoinHostPort(address, strconv.Itoa(port)), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func portFree(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func udpFree(port int) bool {
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

var probeClient = &http.Client{
	Timeout: 2 * time.Second,
	// Only for servers on this phone, whose certificate can be for the address in the hotspot.
	Transport:     &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// probe asks the health address and says whether http or https answered. Without a health address it only opens the port,
// which says nothing about the protocol.
func probe(ctx context.Context, port int, path string) (scheme string, err error) {
	address := "127.0.0.1:" + strconv.Itoa(port)
	if path == "" {
		d := net.Dialer{Timeout: 2 * time.Second}
		c, err := d.DialContext(ctx, "tcp", address)
		if err != nil {
			return "", err
		}
		return "", c.Close()
	}
	if err = get(ctx, "http://"+address+path); err == nil {
		return "http", nil
	}
	if get(ctx, "https://"+address+path) == nil {
		return "https", nil
	}
	return "", err
}

func get(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := probeClient.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 400 {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}

// testServer is what the setup wizard starts to prove that everything works. Other devices cannot reach it.
func testServer() error {
	http.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	log.Printf("test server on port %s", os.Getenv("PORT"))
	return http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
}
