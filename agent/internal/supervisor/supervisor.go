// Package supervisor keeps servers in the state that the user asked for.
package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"agent/internal/compose"
	"agent/internal/images"
	"agent/internal/logs"
	"agent/internal/manifest"
	"agent/internal/runtime"
	"agent/internal/store"
)

// State is what a server or one of its units is doing now.
type State string

const (
	Stopped    State = "stopped"
	Waiting    State = "waiting" // for another service of the project
	Installing State = "installing"
	Starting   State = "starting"   // runs, but has not answered yet
	Running    State = "running"    // runs and answers
	Unhealthy  State = "unhealthy"  // runs, but does not answer
	Restarting State = "restarting" // ended by itself and will start again
	Stopping   State = "stopping"
	Failed     State = "failed" // given up; the user has to start it
	Done       State = "done"   // a service that did its work and ended
)

const (
	stopTimeout   = 10 * time.Second
	startTimeout  = 60 * time.Second // then a server that never answered is unhealthy
	probeInterval = 5 * time.Second
	checkInterval = 2 * time.Second
	stableAfter   = 60 * time.Second // then earlier crashes are forgotten
	maxBackoff    = 60 * time.Second
	saveRetry     = 5 * time.Second // after the state could not be saved
	maxCrashes    = 8
	badProbes     = 3 // in a row
)

var (
	ErrNotFound = errors.New("there is no such server")
	ErrExists   = errors.New("a server with this id already exists")
	ErrBusy     = errors.New("stop the server first")
	ErrKind     = errors.New("this server is not a Compose project")
	ErrHeld     = errors.New("wait until the backup of this server is done")
)

// Invalid carries the issues that block an operation.
type Invalid struct{ Issues []manifest.Issue }

func (e Invalid) Error() string {
	for _, i := range e.Issues {
		if i.Level == manifest.Blocked {
			return i.Message
		}
	}
	return "invalid server"
}

// Service is the public view of a container.
type Service struct {
	Name      string `json:"name"`
	State     State  `json:"state"`
	Image     string `json:"image"`
	Missing   bool   `json:"missing,omitempty"` // the image has to be imported
	Port      int    `json:"port,omitempty"`
	Restarts  int    `json:"restarts"`
	LastError string `json:"lastError,omitempty"`
	Outdated  bool   `json:"outdated,omitempty"` // it runs an older build of its image
}

// Info is the public view of a server.
type Info struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Runtime   string           `json:"runtime"`
	Port      int              `json:"port"`
	UDP       bool             `json:"udp,omitempty"` // devices reach Port over UDP
	Join      string           `json:"join,omitempty"`
	Scheme    string           `json:"scheme,omitempty"` // http or https, whatever answered; empty if it is not known
	State     State            `json:"state"`
	StartedAt *time.Time       `json:"startedAt,omitempty"`
	Restarts  int              `json:"restarts"`
	LastError string           `json:"lastError,omitempty"`
	Issues    []manifest.Issue `json:"issues"`
	Manifest  string           `json:"manifest,omitempty"`
	Services  []Service        `json:"services,omitempty"`
	Main      string           `json:"main,omitempty"` // the service that the server is for, whose log comes first
	TLS       bool             `json:"tls,omitempty"`  // it gets a certificate of this phone
	CPU       float64          `json:"cpu,omitempty"`  // percent of one processor core
	Memory    int64            `json:"memory,omitempty"`
	Source    *store.Source    `json:"source,omitempty"` // the Git repository that it comes from
}

type server struct {
	saved  store.Project
	broken string // why the manifest cannot be read
	name   string
	main   string
	port   int
	ports  []int // TCP
	udp    bool  // devices reach port over UDP
	// udpPorts are separate: the same number can be used once for each protocol.
	udpPorts []int
	join     string
	issues   []manifest.Issue
	secrets  []string
	units    []*unit
	failed   string
	sign     string
	project  compose.Project
	runtime  string // of a native server
	held     bool   // its files must not change now
}

// distroGarbage marks distributions in the list of containers to delete.
const distroGarbage = "distro:"

// Images is what the supervisor asks about images.
type Images interface {
	Find(name string) (images.Image, bool)
	Version() int
}

// Config has everything the supervisor needs from outside.
type Config struct {
	Root     string // the folder with the projects
	Home     string
	Store    store.Store
	Runtime  runtime.Runtime
	Now      func() time.Time
	Probe    func(ctx context.Context, port int, path string) (scheme string, err error)
	PortFree func(port int) bool
	UDPFree  func(port int) bool
	Env      []string

	// For Compose projects.
	Shell   string
	Images  Images
	Data    string        // the folder of udocker
	Distros string        // the folder of proot-distro with its containers
	Udocker func() string // the path of the program, or empty
	Free    func() uint64
	Certify func(dir, address string) error // puts a certificate for the address into a folder
	Reach   func(address string, port int) bool
	Meter   func() map[int]runtime.Usage // by the first process of a server
}

// Supervisor owns all servers. Tick moves them forward; nothing else changes by itself.
type Supervisor struct {
	cfg      Config
	mu       sync.Mutex
	servers  map[string]*server
	garbage  []string
	cleaning *runtime.Handle
	address  string // of this phone in the network of the devices
	meter    meter
	unsaved  error     // why the last save failed; until one succeeds, the file is behind
	saveAt   time.Time // then Tick tries again
	remove   func(dir string) error
	sweeping sync.WaitGroup // folders that are being deleted
}

// New loads the saved servers. The ones that still run are adopted, the ones that were killed start again.
func New(cfg Config) (*Supervisor, error) {
	saved, err := cfg.Store.Load()
	if err != nil {
		return nil, fmt.Errorf("cannot read the saved state: %w", err)
	}
	if cfg.Udocker == nil {
		cfg.Udocker = func() string { return "" }
	}
	recoverOld(cfg.Root, saved.Projects)
	s := &Supervisor{cfg: cfg, servers: map[string]*server{}, garbage: saved.Garbage, remove: removeAll}
	s.sweep(saved.Projects)
	for _, p := range saved.Projects {
		srv := &server{saved: p}
		s.servers[p.ID] = srv
		s.refresh(srv)
		s.adopt(srv)
	}
	return s, s.save()
}

// adopt takes over the processes of the agent before. The files and images may have changed meanwhile. That counts at
// the next start of the server, not for what still runs.
func (s *Supervisor) adopt(srv *server) {
	alive, busy := false, false
	for name, u := range srv.saved.Units {
		if u.Process != nil {
			st := s.cfg.Runtime.Status(*u.Process)
			alive = alive || st.Running && ran(srv.unit(name), u)
			busy = busy || st.Running || st.Leftover
		}
	}
	if srv.saved.Wanted && !alive { // nothing is left, so this is a new start
		if srv.broken != "" {
			srv.failed = srv.broken
		} else if manifest.HasBlocked(srv.issues) {
			srv.failed = Invalid{srv.issues}.Error()
		} else if err := s.write(srv); err != nil {
			srv.failed = err.Error()
		}
		if srv.saved.Wanted = srv.failed == ""; srv.saved.Wanted {
			srv.saved.Running = srv.running()
			for _, u := range srv.units {
				u.saved.Run = nil
			}
		}
	} else if srv.broken != "" {
		srv.failed = srv.broken
	}
	if alive && srv.saved.Wanted || busy && !srv.saved.Wanted {
		s.resume(srv)
	}
	for _, u := range srv.units {
		if h := u.saved.Process; h != nil {
			st := s.cfg.Runtime.Status(*h)
			switch {
			case !srv.saved.Wanted && (st.Running || st.Leftover):
				u.state = Stopping // Tick asks it to end, and forces it only after its stop timeout
			case srv.saved.Wanted && st.Running && ran(u, u.saved):
				u.state, u.startedAt = Starting, s.cfg.Now()
			default: // what an ended process left, or a preparation, which starts again from the beginning
				s.cfg.Runtime.Signal(*h, true)
				u.saved.Process = nil
			}
		}
		switch {
		case !srv.saved.Wanted || u.saved.Process != nil:
		case u.saved.Finished:
			u.state = Done
		default:
			u.state = Waiting
		}
	}
	// What is left of processes of services that are no longer in the file.
	for name, old := range srv.saved.Units {
		if srv.unit(name) == nil && old.Process != nil {
			s.cfg.Runtime.Signal(*old.Process, true)
			old.Process = nil // or the service would get a dead process when it is in the file again
			srv.saved.Units[name] = old
		}
	}
}

// save writes the state. A failure is remembered, so that Tick tries again, whoever called.
func (s *Supervisor) save() error {
	all := make([]store.Project, 0, len(s.servers))
	for _, srv := range s.servers {
		if srv.saved.Units == nil {
			srv.saved.Units = map[string]store.Unit{}
		}
		for _, u := range srv.units {
			srv.saved.Units[u.name] = u.saved
		}
		all = append(all, srv.saved)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	err := s.cfg.Store.Save(store.State{Projects: all, Garbage: s.garbage})
	switch {
	case err != nil:
		if s.unsaved == nil {
			log.Printf("cannot save the state, trying again: %v", err)
		}
		s.saveAt = s.cfg.Now().Add(saveRetry)
	case s.unsaved != nil:
		log.Print("the state is saved again")
	}
	s.unsaved = err
	return err
}

func (s *Supervisor) dir(id string) string { return filepath.Join(s.cfg.Root, id) }

// problems adds what only the supervisor can know to the server's own issues.
func (s *Supervisor) problems(id string, issues []manifest.Issue, srv *server) []manifest.Issue {
	issues = append([]manifest.Issue{}, issues...)
	for _, other := range s.sorted() {
		if port, ok := other.sharedPort(srv); ok && other.saved.ID != id {
			issues = append(issues, manifest.Issue{Level: manifest.Warning, Code: "port_shared",
				Message: fmt.Sprintf("%s also uses %s: only one of them can run", other.name, port)})
		}
	}
	return issues
}

// sharedPort names a port that two servers both want. TCP and UDP do not clash.
func (srv *server) sharedPort(other *server) (string, bool) {
	if port, ok := shared(srv.ports, other.ports); ok {
		return fmt.Sprintf("port %d", port), true
	}
	if port, ok := shared(srv.udpPorts, other.udpPorts); ok {
		return fmt.Sprintf("UDP port %d", port), true
	}
	return "", false
}

func shared(a, b []int) (int, bool) {
	for _, p := range a {
		if slices.Contains(b, p) {
			return p, true
		}
	}
	return 0, false
}

func (s *Supervisor) sorted() []*server {
	out := make([]*server, 0, len(s.servers))
	for _, srv := range s.servers {
		out = append(out, srv)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].name), strings.ToLower(out[j].name)
		return a < b || a == b && out[i].saved.ID < out[j].saved.ID
	})
	return out
}

func (srv *server) state() State {
	count := map[State]int{}
	busy := false
	for _, u := range srv.units {
		count[u.state]++
		busy = busy || u.saved.Process != nil
	}
	switch {
	case !srv.saved.Wanted && busy:
		return Stopping
	case !srv.saved.Wanted && srv.failed != "":
		return Failed
	case !srv.saved.Wanted:
		return Stopped
	}
	for _, st := range []State{Installing, Restarting, Unhealthy} {
		if count[st] > 0 {
			return st
		}
	}
	if count[Waiting]+count[Starting]+count[Stopped]+count[Stopping] > 0 {
		return Starting
	}
	return Running
}

func (s *Supervisor) info(srv *server, full bool) Info {
	if idle(srv) {
		s.refresh(srv)
	}
	kind := cmp.Or(srv.saved.Kind, srv.runtime, "native")
	i := Info{ID: srv.saved.ID, Name: srv.name, Runtime: kind, Port: srv.port, UDP: srv.udp, Join: srv.join, State: srv.state(),
		LastError: srv.failed, Issues: s.problems(srv.saved.ID, srv.issues, srv), TLS: srv.project.TLS != ""}
	if s.unsaved != nil { // one file for all servers, so it concerns each of them
		i.Issues = append(i.Issues, manifest.Issue{Level: manifest.Warning, Code: "state_unsaved",
			Message: fmt.Sprintf("the state cannot be saved, so a restarted agent may lose track of this server: %v", s.unsaved)})
	}
	i.Source = srv.saved.Source
	for _, u := range srv.units {
		i.Restarts += u.restarts
		if u.saved.Process != nil {
			now := s.meter.of[u.saved.Process.PID]
			if u.name == srv.main {
				i.Scheme = u.scheme
			}
			i.CPU, i.Memory = i.CPU+now.percent, i.Memory+now.memory
		}
		if u.name == srv.main && u.saved.Process != nil && !u.startedAt.IsZero() {
			at := u.startedAt.UTC()
			i.StartedAt = &at
		}
		if kind == store.Compose {
			i.Main = srv.main
			i.Services = append(i.Services, Service{u.name, u.state, u.image, u.missing, u.port, u.restarts, u.lastError, s.outdated(u)})
			if i.LastError == "" && u.lastError != "" {
				i.LastError = u.name + ": " + u.lastError
			}
		} else if i.LastError == "" {
			i.LastError = u.lastError
		}
	}
	if full {
		i.Manifest = srv.saved.Manifest
	}
	return i
}

// List returns all servers, by name.
func (s *Supervisor) List() []Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meter.asked = s.cfg.Now()
	out := make([]Info, 0, len(s.servers))
	for _, srv := range s.sorted() {
		out = append(out, s.info(srv, false))
	}
	return out
}

// Get returns one server with its manifest.
func (s *Supervisor) Get(id string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meter.asked = s.cfg.Now()
	srv, ok := s.servers[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	return s.info(srv, true), nil
}

// UsedBy names the servers that need an image.
func (s *Supervisor) UsedBy(image string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, srv := range s.sorted() {
		if slices.ContainsFunc(srv.units, func(u *unit) bool { return u.image == image }) {
			out = append(out, srv.name)
		}
	}
	return out
}

func (s *Supervisor) parse(text string) (manifest.Manifest, error) {
	m, err := manifest.Parse(text)
	if err != nil {
		return m, blocked("syntax", "%s", err)
	}
	planned := &server{ports: []int{m.Port}}
	if m.UDP() {
		planned = &server{udpPorts: []int{m.Port}}
	}
	if issues := s.problems(m.ID, m.Check(), planned); manifest.HasBlocked(issues) {
		return m, Invalid{issues}
	}
	return m, nil
}

// Create adds a native server without starting it.
func (s *Supervisor) Create(text string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.parse(text)
	if err != nil {
		return Info{}, err
	}
	return s.add(store.Project{ID: m.ID, Manifest: text}, "files")
}

func (s *Supervisor) add(p store.Project, folders ...string) (Info, error) {
	if _, ok := s.servers[p.ID]; ok {
		return Info{}, ErrExists
	}
	for _, d := range append(folders, "logs") {
		if err := os.MkdirAll(filepath.Join(s.dir(p.ID), d), 0o700); err != nil {
			return Info{}, err
		}
	}
	srv := &server{saved: p}
	s.refresh(srv)
	s.servers[p.ID] = srv
	if err := s.save(); err != nil {
		delete(s.servers, p.ID)
		return Info{}, err
	}
	return s.info(srv, true), nil
}

// Draft is a Compose project that the user is about to add.
type Draft struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
}

func (d Draft) text() map[string]string {
	return map[string]string{compose.File: d.Compose, compose.Env: d.Env}
}

// Check says what would happen with a Compose project, without saving anything.
func (s *Supervisor) Check(d Draft) (Info, error) {
	if !manifest.ID.MatchString(d.ID) {
		return Info{}, blocked("id", "id must have 1 to 40 lower-case letters, digits or hyphens")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := &server{saved: store.Project{ID: d.ID, Name: d.Name, Kind: store.Compose}}
	s.containers(srv, s.load(d.ID, d.text()))
	srv.sign = "draft"
	i := Info{ID: d.ID, Name: d.Name, Runtime: store.Compose, Port: srv.port, UDP: srv.udp, Join: srv.join, State: Stopped,
		Issues: s.problems(d.ID, srv.issues, srv), TLS: srv.project.TLS != ""}
	for _, u := range srv.units {
		i.Services = append(i.Services, Service{Name: u.name, State: Stopped, Image: u.image, Missing: u.missing, Port: u.port})
	}
	return i, nil
}

// CreateCompose adds a Compose project. It may still have problems, such as an image that was not imported yet, but it
// must be possible to read it.
func (s *Supervisor) CreateCompose(d Draft) (Info, error) {
	draft, err := s.Check(d)
	if err != nil {
		return Info{}, err
	}
	if slices.ContainsFunc(draft.Issues, func(i manifest.Issue) bool { return i.Code == "syntax" }) {
		return Info{}, Invalid{draft.Issues}
	}
	if d.Name = strings.TrimSpace(d.Name); d.Name == "" {
		d.Name = d.ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.servers[d.ID]; ok {
		return Info{}, ErrExists
	}
	if err := os.MkdirAll(s.dir(d.ID), 0o700); err != nil {
		return Info{}, err
	}
	for name, text := range d.text() {
		if err := store.WriteFile(filepath.Join(s.dir(d.ID), name), []byte(text), 0o600); err != nil {
			return Info{}, err
		}
	}
	return s.add(store.Project{ID: d.ID, Kind: store.Compose, Key: newKey(), Name: d.Name}, "volumes")
}

func idle(srv *server) bool {
	return !srv.saved.Wanted && !slices.ContainsFunc(srv.units, func(u *unit) bool { return u.saved.Process != nil })
}

// Update replaces the manifest of a stopped native server. Its id cannot change.
func (s *Supervisor) Update(id, text string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	if srv.saved.Kind != "" {
		return Info{}, errors.New("change the files of a Compose project instead")
	}
	if srv.held {
		return Info{}, ErrHeld
	}
	if !idle(srv) {
		return Info{}, ErrBusy
	}
	m, err := s.parse(text)
	if err != nil {
		return Info{}, err
	}
	if m.ID != id {
		return Info{}, blocked("id_changed", "the id cannot be changed")
	}
	old, garbage := *srv, s.garbage
	if srv.runtime == manifest.Distro && m.Runtime != manifest.Distro {
		s.discard(srv)
	}
	srv.saved.Manifest, srv.units, srv.failed, srv.broken = text, nil, "", ""
	s.native(srv, m)
	if err := s.save(); err != nil {
		*srv, s.garbage = old, garbage
		return Info{}, err
	}
	return s.info(srv, true), nil
}

// trashPrefix starts the name of a folder that is being deleted. No server can have such a name.
const trashPrefix = ".trash-"

// Delete removes a stopped server and its own folder. A folder named with dir is not touched.
func (s *Supervisor) Delete(id string) error {
	trash, err := s.forget(id)
	if err != nil || trash == "" {
		return err
	}
	// Without the lock and after the answer: with many files this takes long. The other servers need supervision
	// meanwhile, and the app does not wait that long. A new agent finishes it if this one ends before.
	s.sweeping.Go(func() {
		if err := s.remove(trash); err != nil {
			log.Printf("cannot delete the files of %s, trying again at the next start: %v", id, err)
		}
	})
	return nil
}

// forget removes a server from the state and moves its folder out of the way, so that a new server with the same id
// cannot get its files. It returns where the folder is now, or nothing if there was none.
func (s *Supervisor) forget(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return "", ErrNotFound
	}
	if srv.held {
		return "", ErrHeld
	}
	if !idle(srv) {
		return "", ErrBusy
	}
	trash := filepath.Join(s.cfg.Root, trashPrefix+id+"."+newKey())
	if err := os.Rename(s.dir(id), trash); os.IsNotExist(err) {
		trash = ""
	} else if err != nil {
		return "", err
	}
	before := s.garbage
	s.discard(srv)
	delete(s.servers, id)
	if err := s.save(); err != nil {
		s.servers[id], s.garbage = srv, before
		if trash != "" {
			os.Rename(trash, s.dir(id))
		}
		return "", err
	}
	return trash, nil
}

// sweep deals with folders of deletions that were interrupted. The folder of a server that is still saved goes back:
// the agent ended before the deletion counted.
func (s *Supervisor) sweep(saved []store.Project) {
	entries, _ := os.ReadDir(s.cfg.Root)
	var trash []string
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), trashPrefix)
		if !ok {
			continue
		}
		at := filepath.Join(s.cfg.Root, e.Name())
		id, _, _ := strings.Cut(rest, ".")
		if slices.ContainsFunc(saved, func(p store.Project) bool { return p.ID == id }) {
			if _, err := os.Lstat(s.dir(id)); os.IsNotExist(err) && os.Rename(at, s.dir(id)) == nil {
				continue
			}
		}
		trash = append(trash, at)
	}
	s.sweeping.Go(func() {
		for _, at := range trash {
			if err := removeAll(at); err != nil {
				log.Printf("cannot delete %s: %v", at, err)
			}
		}
	})
}

// removeAll also removes folders that a container made read-only.
func removeAll(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			os.Chmod(path, 0o700)
			if err != nil {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// Start asks for a server to run.
func (s *Supervisor) Start(id string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	if srv.saved.Wanted {
		return s.info(srv, true), nil
	}
	if err := s.start(srv); err != nil {
		return Info{}, err
	}
	return s.info(srv, true), s.save()
}

func (s *Supervisor) start(srv *server) error {
	if srv.held {
		return ErrHeld
	}
	if !idle(srv) {
		return ErrBusy
	}
	if srv.saved.Kind == store.Compose {
		srv.sign = "" // also notices files deeper in the project
		s.refresh(srv)
		if manifest.HasBlocked(srv.issues) {
			return Invalid{srv.issues}
		}
		if s.cfg.Udocker() == "" {
			return images.ErrSetup
		}
	} else {
		m, err := s.parse(srv.saved.Manifest)
		if err != nil {
			return err
		}
		srv.broken = ""
		s.native(srv, m) // a resumed server still has what it ran with
	}
	for _, other := range s.sorted() {
		if port, ok := other.sharedPort(srv); ok && other != srv && !idle(other) {
			return blocked("port_busy", "%s is in use by %s", port, other.name)
		}
	}
	for _, port := range srv.ports {
		if !s.cfg.PortFree(port) {
			return blocked("port_busy", "port %d is in use by another program", port)
		}
	}
	for _, port := range srv.udpPorts {
		if s.cfg.UDPFree != nil && !s.cfg.UDPFree(port) {
			return blocked("port_busy", "UDP port %d is in use by another program", port)
		}
	}
	if err := s.write(srv); err != nil {
		return err
	}
	// Containers of services that are no longer in the file.
	for name, u := range srv.saved.Units {
		if srv.unit(name) == nil {
			if u.HasContainer() {
				s.garbage = append(s.garbage, s.container(srv, name))
			}
			delete(srv.saved.Units, name)
		}
	}
	srv.saved.Wanted, srv.saved.Again, srv.failed = true, false, ""
	srv.saved.Running = srv.running()
	for _, u := range srv.units {
		u.state, u.crashes, u.failures, u.restarts, u.lastError, u.saved.Finished, u.saved.Run = Waiting, 0, 0, 0, "", false, nil
	}
	s.begin(srv)
	return nil
}

// Restart ends a server and starts it again. The wish is saved, so it does not need anybody who waits for the end.
func (s *Supervisor) Restart(id string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	if srv.held {
		return Info{}, ErrHeld
	}
	if idle(srv) {
		if err := s.start(srv); err != nil {
			return Info{}, err
		}
	} else {
		s.halt(srv)
		srv.saved.Again = true
	}
	return s.info(srv, true), s.save()
}

// outdated says whether a newer or older build has the name of the image that a unit runs now.
func (s *Supervisor) outdated(u *unit) bool {
	if u.imageID == "" || u.saved.Process == nil || s.cfg.Images == nil {
		return false
	}
	now, ok := s.cfg.Images.Find(u.image)
	return ok && now.ID != u.imageID
}

// Stop asks for a server to end.
func (s *Supervisor) Stop(id string) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return Info{}, ErrNotFound
	}
	s.halt(srv)
	return s.info(srv, true), s.save()
}

func (s *Supervisor) halt(srv *server) {
	srv.saved.Wanted, srv.saved.Again, srv.failed = false, false, ""
	for _, u := range srv.units {
		u.lastError = ""
		if u.saved.Process == nil {
			u.state = Stopped
		}
	}
	s.end(srv)
}

// Logs returns the end of the log of a service, or of the main one, without its secrets.
func (s *Supervisor) Logs(id, service string, max int64) (string, error) {
	s.mu.Lock()
	srv, ok := s.servers[id]
	if !ok {
		s.mu.Unlock()
		return "", ErrNotFound
	}
	if service == "" {
		service = srv.main
	}
	u := srv.unit(service)
	secrets := srv.secrets
	s.mu.Unlock()
	if u == nil {
		if service == srv.main {
			return "", nil // the file cannot be read now
		}
		return "", ErrNotFound
	}
	return logs.Tail(u.log, max, secrets)
}

// Tick looks at every server once. Call it about twice a second.
func (s *Supervisor) Tick(ctx context.Context) {
	type probe struct {
		u    *unit
		run  int
		port int
		path string
		uses string
		err  error
	}
	var probes []*probe
	s.mu.Lock()
	changed := s.clean()
	now := s.cfg.Now()
	s.measure(now)
	for _, srv := range s.servers {
		for _, u := range srv.units {
			changed = s.step(srv, u, now) || changed
			due := u.state == Starting && u.check == nil || u.answered && (u.state == Running || u.state == Unhealthy) || u.state == Unhealthy && u.check == nil
			interval := probeInterval
			if u.state == Starting {
				interval = time.Second
			}
			if due && u.port != 0 && !u.udp && now.Sub(u.lastProbe) >= interval {
				u.lastProbe = now
				probes = append(probes, &probe{u: u, run: u.run, port: u.port, path: u.path})
			}
		}
		// A main service that ended for good has done what the server is for, so the rest ends as after a stop. A state
		// from an agent before this may still say that such a server is wanted.
		if u := srv.unit(srv.main); srv.saved.Wanted && u != nil && u.state == Done {
			s.halt(srv)
			changed = true
		}
		if srv.saved.Wanted {
			changed = s.begin(srv) || changed
		} else if !idle(srv) {
			s.end(srv)
		} else if srv.saved.Again && !srv.held {
			if err := s.start(srv); err != nil {
				srv.saved.Again, srv.failed = false, err.Error()
			}
			changed = true
		}
	}
	if changed || s.unsaved != nil && !now.Before(s.saveAt) {
		s.save() // it remembers a failure itself
	}
	s.mu.Unlock()

	var wg sync.WaitGroup
	for _, p := range probes {
		wg.Go(func() { p.uses, p.err = s.cfg.Probe(ctx, p.port, p.path) })
	}
	wg.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range probes {
		if p.run == p.u.run && (p.u.state == Starting || p.u.state == Running || p.u.state == Unhealthy) {
			if p.uses != "" {
				p.u.scheme = p.uses
			}
			p.u.probed(p.err, s.cfg.Now())
		}
	}
}

// clean deletes the containers of removed servers, one after the other.
func (s *Supervisor) clean() bool {
	if s.cleaning != nil {
		if st := s.cfg.Runtime.Status(*s.cleaning); st.Running {
			return false
		}
		s.cleaning, s.garbage = nil, s.garbage[1:]
		return true
	}
	if len(s.garbage) == 0 {
		return false
	}
	name, isDistro := strings.CutPrefix(s.garbage[0], distroGarbage)
	args := []string{s.cfg.Udocker(), "--quiet", "rm", "-f", name}
	if isDistro {
		if now := s.servers[strings.TrimPrefix(name, "phone-")]; now != nil && now.runtime == manifest.Distro {
			s.garbage = s.garbage[1:] // a new server uses the name, and makes the distribution anew
			return true
		}
		args = []string{s.cfg.Shell, "-c", `proot-distro remove "$1"`, "agent", name}
	} else if args[0] == "" {
		return false
	}
	h, err := s.cfg.Runtime.Start(runtime.Spec{Args: args,
		Dir: s.cfg.Root, LogPath: os.DevNull, Env: s.cfg.Env})
	if err == nil {
		s.cleaning = &h
	}
	return false
}

// SetAddress tells where devices reach this phone. Projects with https get a certificate for it.
func (s *Supervisor) SetAddress(address string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.address = address
	var all error
	for _, srv := range s.servers {
		if !slices.ContainsFunc(srv.units, (*unit).up) {
			continue // it gets one when it starts
		}
		if err := s.certify(srv, nil); err != nil {
			all = errors.Join(all, fmt.Errorf("%s: %w", srv.name, err))
		}
	}
	return all
}

// Exposed returns the ports that the file keeps from other devices but that devices can reach now.
func (s *Supervisor) Exposed(id string) ([]int, error) {
	s.mu.Lock()
	srv, ok := s.servers[id]
	address := s.address
	var ports []int
	if ok {
		ports = srv.project.Private
	}
	s.mu.Unlock()
	if !ok {
		return nil, ErrNotFound
	}
	out := []int{}
	if address != "" && s.cfg.Reach != nil {
		for _, p := range ports {
			if s.cfg.Reach(address, p) {
				out = append(out, p)
			}
		}
	}
	return out, nil
}
