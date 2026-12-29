// Package images keeps the Docker images of this phone. It checks archives and lets udocker load them.
package images

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agent/internal/logs"
	"agent/internal/packages"
	"agent/internal/runtime"
	"agent/internal/store"
)

// Reserve always stays free.
const Reserve = 300 << 20

var (
	ErrNotFound = errors.New("there is no such image")
	ErrBusy     = errors.New("wait until the current image task is done")
	ErrSetup    = errors.New("install Docker support first")
	ErrSpace    = errors.New("there is not enough free space on this phone")
)

// Refused is an answer to a request that cannot work.
type Refused string

func (r Refused) Error() string { return string(r) }

// Image is one that udocker has loaded.
type Image struct {
	ID       string    `json:"id"`
	Names    []string  `json:"names"`         // none if a newer image took them
	Was      []string  `json:"was,omitempty"` // the names that newer images took, so that it can get them back
	Arch     string    `json:"arch"`
	Size     int64     `json:"size"`
	Created  string    `json:"created,omitempty"`
	Imported time.Time `json:"imported"`
	UsedBy   []string  `json:"usedBy,omitempty"`
	Config   *Config   `json:"config,omitempty"` // only in the file
}

// Internal is the name in udocker. It cannot load a name twice, and names such as my-app:dev are used again and again.
func (i Image) Internal() string { return internal(i.ID) }

func internal(id string) string { return "phone/" + id[:12] + ":v1" }

// Upload is an archive that waits for the user's decision.
type Upload struct {
	ID     string  `json:"id"`
	Images []Found `json:"images"`
	path   string
	file   *archive
}

// Choice is an image of an upload and the name that it gets.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Job is work that takes a while. Only one runs at a time, and the last one stays readable.
type Job struct {
	Kind  string `json:"kind"`  // setup, import, download or delete
	State string `json:"state"` // running, done or failed
	Name  string `json:"name,omitempty"`
	Error string `json:"error,omitempty"`
	Bytes int64  `json:"bytes,omitempty"` // that a download has brought so far
	Total int64  `json:"total,omitempty"`
	Log   string `json:"log,omitempty"`
}

// View is what the app shows.
type View struct {
	Ready  bool    `json:"ready"` // udocker is installed
	Images []Image `json:"images"`
	Upload *Upload `json:"upload,omitempty"`
	Job    *Job    `json:"job,omitempty"`
	// Registries are the ones with a saved account.
	Registries []string `json:"registries"`
}

type index struct {
	Images []Image  `json:"images"`
	Active *process `json:"active,omitempty"`
}

type process struct {
	Kind   string         `json:"kind"`
	Image  string         `json:"image,omitempty"`
	Handle runtime.Handle `json:"handle"`
}

// Setup has everything the manager needs from outside.
type Setup struct {
	Dir     string // where the index and the uploads are
	Data    string // the folder of udocker
	Shell   string
	Udocker func() string // the path of the program, or empty
	Runtime runtime.Runtime
	Now     func() time.Time
	Free    func() uint64
	Arch    string
	Env     []string
	// UsedBy names the servers that need an image.
	UsedBy func(name string) []string
	// Transport reaches registries.
	Transport http.RoundTripper
}

// Manager owns the images. Tick moves its job forward.
type Manager struct {
	cfg       Setup
	mu        sync.Mutex
	index     index
	receiving bool
	upload    *Upload
	job       *Job
	queue     []Choice
	cancelled bool
	stop      context.CancelFunc // ends a download
	insecure  bool               // only for tests
	version   int
}

// New reads the index and cleans up what an earlier agent left behind.
func New(cfg Setup) (*Manager, error) {
	m := &Manager{cfg: cfg}
	if err := os.RemoveAll(m.uploads()); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.uploads(), 0o700); err != nil {
		return nil, err
	}
	if _, err := store.ReadJSON(m.path(), &m.index); err != nil {
		return nil, fmt.Errorf("cannot read the list of images: %w", err)
	}
	if a := m.index.Active; a != nil {
		if a.Kind == "setup" {
			m.job = &Job{Kind: a.Kind, State: "running"} // goes on by itself
		} else {
			cfg.Runtime.Signal(a.Handle, true)
			m.index.Active = nil
			m.job = &Job{Kind: a.Kind, State: "running", Error: "the agent was stopped meanwhile"}
			m.run("clean", a.Image, forget, a.Image)
		}
	}
	return m, nil
}

func (m *Manager) path() string    { return filepath.Join(m.cfg.Dir, "images.json") }
func (m *Manager) uploads() string { return filepath.Join(m.cfg.Dir, "uploads") }
func (m *Manager) log() string     { return filepath.Join(m.cfg.Dir, "job.log") }

// Ready says whether udocker and the programs that it downloads are there.
func (m *Manager) Ready() bool {
	_, err := os.Stat(filepath.Join(m.cfg.Data, "lib", "VERSION"))
	return err == nil && m.cfg.Udocker() != ""
}

// Find returns the image with a name as Name returns it.
func (m *Manager) Find(name string) (Image, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range m.index.Images {
		if slices.Contains(i.Names, name) {
			return i, true
		}
	}
	return Image{}, false
}

// View returns everything that the app shows about images.
func (m *Manager) View() View {
	m.mu.Lock()
	v := View{Ready: m.Ready(), Images: []Image{}, Upload: m.upload, Registries: m.registries()}
	for _, i := range m.index.Images {
		i.Config = nil
		v.Images = append(v.Images, i)
	}
	if m.job != nil {
		j := *m.job
		v.Job = &j
	}
	m.mu.Unlock()
	if v.Job != nil && v.Job.State != "done" {
		v.Job.Log, _ = logs.Tail(m.log(), 4<<10, nil)
	}
	// Outside of the lock: the servers ask this package for images while they hold theirs.
	for n := range v.Images {
		v.Images[n].UsedBy = m.usedBy(v.Images[n].Names)
	}
	return v
}

func (m *Manager) usedBy(names []string) []string {
	var out []string
	for _, name := range names {
		for _, who := range m.cfg.UsedBy(name) {
			if !slices.Contains(out, who) {
				out = append(out, who)
			}
		}
	}
	return out
}

func (m *Manager) busy() bool {
	return m.receiving || m.job != nil && m.job.State == "running"
}

// Receive reads an archive and shows what is in it. It replaces an earlier upload that nobody confirmed.
func (m *Manager) Receive(in io.Reader) (*Upload, error) {
	m.mu.Lock()
	if m.busy() {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	m.receiving = true
	m.drop()
	m.mu.Unlock()
	u, err := m.receive(in)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.receiving, m.upload = false, u
	return u, err
}

func (m *Manager) receive(in io.Reader) (*Upload, error) {
	id := strings.ToLower(rand.Text())
	path := filepath.Join(m.uploads(), id+".tar")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	var a *archive
	if err == nil {
		if a, err = readArchive(in, file, id, m.cfg.Arch, m.cfg.Free); err != nil {
			file.Close()
			os.Remove(path)
		}
	}

	if err != nil {
		if errors.Is(err, ErrSpace) {
			return nil, err
		}
		return nil, Refused(err.Error())
	}
	return &Upload{ID: id, Images: a.Images, path: path, file: a}, nil
}

func (m *Manager) drop() {
	if m.upload != nil {
		m.upload.file.file.Close()
		os.Remove(m.upload.path)
		m.upload = nil
	}
}

// Confirm loads the chosen images, one after the other.
func (m *Manager) Confirm(id string, choices []Choice) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return ErrBusy
	}
	if m.upload == nil || m.upload.ID != id {
		return ErrNotFound
	}
	if !m.Ready() {
		return ErrSetup
	}
	if len(choices) == 0 {
		return Refused("choose at least one image")
	}
	queue, names := []Choice{}, map[string]bool{}
	var largest int64
	for _, c := range choices {
		f := m.found(c.ID)
		if f == nil {
			return ErrNotFound
		}
		if !f.Fits {
			return Refused(fmt.Sprintf("the image is for %s/%s, this phone needs linux/%s", f.OS, f.Arch, m.cfg.Arch))
		}
		name, err := Name(c.Name)
		if err != nil {
			return Refused(err.Error())
		}
		if strings.Contains(name, "@") {
			return Refused("the name must not have a digest")
		}
		if names[name] {
			return Refused("two images cannot have the same name")
		}
		names[name], largest = true, max(largest, f.Size)
		queue = append(queue, Choice{c.ID, name})
	}
	// udocker unpacks the archive before it moves the layers to their place.
	if m.cfg.Free() < uint64(largest)+Reserve {
		return ErrSpace
	}
	m.queue, m.cancelled = queue, false
	os.Remove(m.log())
	m.job = &Job{Kind: "import", State: "running"}
	m.next()
	return nil
}

func (m *Manager) found(id string) *Found {
	for i := range m.upload.Images {
		if m.upload.Images[i].ID == id {
			return &m.upload.Images[i]
		}
	}
	return nil
}

// next loads the first image of the queue, or ends the job.
func (m *Manager) next() {
	for len(m.queue) > 0 {
		c := m.queue[0]
		m.job.Name = c.Name
		if m.name(c) {
			m.queue = m.queue[1:]
			continue
		}
		if err := m.upload.file.finish(*m.found(c.ID), internal(c.ID)); err != nil {
			m.end(err.Error())
			return
		}
		m.run("import", c.ID, load, c.ID, m.upload.path)
		return
	}
	m.end("")
}

// name gives a loaded image its name and takes it from the one that had it. False if the image is not loaded yet.
func (m *Manager) name(c Choice) bool {
	at := slices.IndexFunc(m.index.Images, func(i Image) bool { return i.ID == c.ID })
	if at < 0 {
		return false
	}
	m.give(at, c.Name)
	m.index.Images[at].Imported = m.cfg.Now().UTC()
	m.save()
	return true
}

func (m *Manager) give(at int, name string) {
	same := func(n string) bool { return n == name }
	for i := range m.index.Images {
		old := &m.index.Images[i]
		if i != at && slices.Contains(old.Names, name) {
			old.Names, old.Was = slices.DeleteFunc(old.Names, same), append(slices.DeleteFunc(old.Was, same), name)
		}
	}
	to := &m.index.Images[at]
	to.Names, to.Was = append(slices.DeleteFunc(to.Names, same), name), slices.DeleteFunc(to.Was, same)
}

// Restore gives an older build its names back. The build that had them stays and can get them back the same way.
func (m *Manager) Restore(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	at := slices.IndexFunc(m.index.Images, func(i Image) bool { return i.ID == id })
	if at < 0 {
		return ErrNotFound
	}
	if m.busy() {
		return ErrBusy
	}
	if len(m.index.Images[at].Was) == 0 {
		return Refused("no newer build took the name of this image")
	}
	for _, name := range slices.Clone(m.index.Images[at].Was) {
		m.give(at, name)
	}
	return m.save()
}

func (m *Manager) end(why string) {
	m.job.State, m.job.Error = "done", why
	if why != "" {
		m.job.State = "failed"
	}
	m.queue = nil
	if m.job.Kind == "import" {
		m.drop()
	}
	m.save()
}

// Version changes with every change of the list.
func (m *Manager) Version() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

func (m *Manager) save() error {
	m.version++
	return store.WriteJSON(m.path(), m.index)
}

// Cancel forgets an upload, also while it is being loaded. Another job that runs goes on.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.upload == nil || m.upload.ID != id {
		return ErrNotFound
	}
	if m.job != nil && m.job.State == "running" && m.job.Kind == "import" {
		m.cancelled, m.queue = true, nil
		if a := m.index.Active; a != nil && a.Kind == "import" {
			m.cfg.Runtime.Signal(a.Handle, true)
		}
		return nil
	}
	m.drop()
	return nil
}

// Dismiss forgets how the last job ended, once the user has seen it.
func (m *Manager) Dismiss() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return ErrBusy
	}
	m.job = nil
	return nil
}

// Delete removes images that no server needs, all of them or none.
func (m *Manager) Delete(ids ...string) error {
	names := map[string][]string{}
	m.mu.Lock()
	for _, id := range ids {
		at := slices.IndexFunc(m.index.Images, func(i Image) bool { return i.ID == id })
		switch {
		case at >= 0:
			names[id] = slices.Clone(m.index.Images[at].Names)
		case m.orphan(id):
			names[id] = nil
		default:
			m.mu.Unlock()
			return ErrNotFound
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		if used := m.usedBy(names[id]); len(used) > 0 {
			return Refused("it is used by " + strings.Join(used, ", "))
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return ErrBusy
	}
	if len(ids) == 0 {
		return nil
	}
	m.job = &Job{Kind: "delete", State: "running"}
	os.Remove(m.log())
	m.queue = []Choice{}
	for id, n := range names {
		m.queue = append(m.queue, Choice{id, strings.Join(n, ", ")})
	}
	m.forgetNext()
	return nil
}

// forgetNext deletes the first image of the queue. It leaves the list first: half of an image is of no use.
func (m *Manager) forgetNext() {
	if len(m.queue) == 0 {
		m.end("")
		return
	}
	c := m.queue[0]
	m.queue, m.job.Name = m.queue[1:], c.Name
	m.index.Images = slices.DeleteFunc(m.index.Images, func(i Image) bool { return i.ID == c.ID })
	m.run("delete", c.ID, forget, c.ID)
}

// Install gets udocker and the programs that it needs. This is the only step that uses the internet.
func (m *Manager) Install() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return ErrBusy
	}
	os.Remove(m.log())
	m.job = &Job{Kind: "setup", State: "running"}
	m.run("setup", "", install)
	return nil
}

const (
	install = packages.Script + `set -e
get udocker python
udocker install`

	// $1 is the id of the image, $2 the archive. udocker says that all is well even if it loaded nothing.
	clean = `set -e
name="phone/$(printf %.12s "$1")"
dir="$UDOCKER_DIR/repos/$name"
rm -rf "$UDOCKER_TMP"
mkdir -p "$UDOCKER_TMP"
if [ -e "$dir" ]; then "$UDOCKER" rmi -f "$name:v1" || true; rm -rf "$dir"; fi
`
	forget = clean
	load   = clean + `"$UDOCKER" load -i "$2"
rm -rf "$UDOCKER_TMP"
[ -s "$dir/v1/ancestry" ]`
)

// run starts a script as the current step of the job.
func (m *Manager) run(kind, image, script string, args ...string) {
	env := append(slices.Clone(m.cfg.Env), "UDOCKER="+m.cfg.Udocker(), "UDOCKER_TMP="+filepath.Join(m.cfg.Dir, "tmp"))
	if kind == "setup" {
		env = m.cfg.Env // containers that run now keep files in the usual folder
	}
	h, err := m.cfg.Runtime.Start(runtime.Spec{Args: append([]string{m.cfg.Shell, "-c", script, "agent"}, args...),
		Dir: m.cfg.Dir, LogPath: m.log(), Env: env})
	if err != nil {
		m.end("cannot start: " + err.Error())
		return
	}
	m.index.Active = &process{kind, image, h}
	m.save()
}

// Tick looks at the running job. Call it about twice a second.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.index.Active
	if a == nil {
		return
	}
	st := m.cfg.Runtime.Status(a.Handle)
	if st.Running {
		return
	}
	if st.Leftover {
		m.cfg.Runtime.Signal(a.Handle, true)
		return
	}
	m.index.Active = nil
	ok := st.ExitCode != nil && *st.ExitCode == 0
	switch a.Kind {
	case "setup":
		if m.Ready() && (ok || st.ExitCode == nil) {
			m.end("")
		} else {
			m.end("the installation failed. Is there internet?")
		}
	case "import":
		if ok && !m.cancelled {
			f := m.found(a.Image)
			c := f.config
			m.index.Images = append(m.index.Images, Image{ID: f.ID, Arch: f.Arch, Size: f.Size, Created: f.Created, Config: &c})
			m.next()
			return
		}
		m.job.Error = "udocker could not load the image"
		if m.cancelled {
			m.job.Error = "cancelled"
		}
		m.run("clean", a.Image, forget, a.Image)
	case "clean":
		m.end(m.job.Error)
	case "delete":
		if ok {
			m.forgetNext()
		} else {
			m.end("udocker could not delete the image")
		}
	}
}
