// Package git gets Compose projects from repositories, and newer versions of them.
package git

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"agent/internal/images"
	"agent/internal/logs"
	"agent/internal/manifest"
	"agent/internal/packages"
	"agent/internal/runtime"
	"agent/internal/store"
	"agent/internal/supervisor"
)

var (
	ErrBusy     = errors.New("wait until the current Git task is done")
	ErrNotFound = errors.New("there is no Git task")
	// errCancelled is the word that the app looks for: what the user did is not a failure to show.
	errCancelled = errors.New("cancelled")
	branches     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

const maxFile = 64 << 20

// Refused is an answer to a request that cannot work.
type Refused string

func (r Refused) Error() string { return string(r) }

// Job is the last or the current task.
type Job struct {
	ID    string   `json:"id"`    // of the server
	State string   `json:"state"` // running, done or failed
	Error string   `json:"error,omitempty"`
	Kept  []string `json:"kept"` // files that the user changed, so they were not updated
	Log   string   `json:"log,omitempty"`
}

// Request says what to get.
type Request struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Branch string `json:"branch"`
}

// Manager runs one task at a time. Tick moves it forward.
type Manager struct {
	Dir     string // for what is being cloned; on the same storage as the projects
	Shell   string
	Env     []string
	Runtime runtime.Runtime
	Servers *supervisor.Supervisor
	Free    func() uint64
	Allow   string // the protocol of git, https if empty

	mu     sync.Mutex
	job    *Job
	now    Request
	update bool
	handle *runtime.Handle
	stop   error // why the running task was killed
}

// $1 is the address, $2 the branch or empty, $3 the folder. Nothing from the repository runs, and git never asks.
const script = packages.Script + `set -e
command -v git > /dev/null || get git
export GIT_TERMINAL_PROMPT=0 GIT_CONFIG_GLOBAL=/dev/null GIT_LFS_SKIP_SMUDGE=1 GIT_ALLOW_PROTOCOL="$4"
git -c core.hooksPath=/dev/null -c core.symlinks=false -c http.lowSpeedLimit=1000 -c http.lowSpeedTime=60 clone --depth 1 --no-tags ${2:+--branch "$2"} -- "$1" "$3"
git -C "$3" rev-parse HEAD > "$3.commit"
rm -rf "$3/.git"`

// Clean removes what an earlier agent left behind.
func (m *Manager) Clean() error {
	if err := os.RemoveAll(m.Dir); err != nil {
		return err
	}
	return os.MkdirAll(m.Dir, 0o700)
}

func (m *Manager) log() string { return filepath.Join(m.Dir, "job.log") }

// Job returns the last task.
func (m *Manager) Job() (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return Job{}, ErrNotFound
	}
	j := *m.job
	if j.State != "done" {
		j.Log, _ = logs.Tail(m.log(), 4<<10, nil)
	}
	return j, nil
}

func (m *Manager) check(r *Request) error {
	r.URL = strings.TrimSpace(r.URL)
	r.Branch = strings.TrimSpace(r.Branch)
	want := "https"
	if m.Allow != "" {
		want = m.Allow
	}
	u, err := url.Parse(r.URL)
	switch {
	case err != nil || u.Scheme != want || want == "https" && u.Host == "":
		return Refused("the address must start with https://")
	case u.User != nil:
		return Refused("the address must not have a name or password in it")
	case r.Branch != "" && (!branches.MatchString(r.Branch) || strings.Contains(r.Branch, "..")):
		return Refused("this is not the name of a branch or tag")
	case !manifest.ID.MatchString(r.ID):
		return Refused("id must have 1 to 40 lower-case letters, digits or hyphens")
	}
	return nil
}

// Add clones a repository as a new project.
func (m *Manager) Add(r Request) error {
	if err := m.check(&r); err != nil {
		return err
	}
	if m.Servers.Exists(r.ID) {
		return supervisor.ErrExists
	}
	return m.begin(r, false)
}

// Update gets the newest version of a project that came from a repository.
func (m *Manager) Update(id string) error {
	p, _, _, err := m.Servers.Saved(id)
	if err != nil {
		return err
	}
	if p.Source == nil {
		return Refused("this server does not come from Git")
	}
	return m.begin(Request{ID: id, Name: p.Name, URL: p.Source.URL, Branch: p.Source.Branch}, true)
}

func (m *Manager) begin(r Request, update bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle != nil {
		return ErrBusy
	}
	if m.Free() < images.Reserve {
		return images.ErrSpace
	}
	if err := m.Clean(); err != nil {
		return err
	}
	allow := m.Allow
	if allow == "" {
		allow = "https"
	}
	m.now, m.update = r, update
	h, err := m.Runtime.Start(runtime.Spec{Args: []string{m.Shell, "-c", script, "agent", r.URL, r.Branch, m.clone(), allow},
		Dir: m.Dir, LogPath: m.log(), Env: m.Env})
	if err != nil {
		return err
	}
	m.job, m.handle, m.stop = &Job{ID: r.ID, State: "running", Kept: []string{}}, &h, nil
	return nil
}

// Cancel ends the running task. Tick cleans up when git is gone.
func (m *Manager) Cancel() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == nil {
		return ErrNotFound
	}
	m.stop = errCancelled
	m.Runtime.Signal(*m.handle, true)
	return nil
}

func (m *Manager) clone() string { return filepath.Join(m.Dir, "clone") }

// Tick looks at the running task. Call it about twice a second.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == nil {
		return
	}
	st := m.Runtime.Status(*m.handle)
	if st.Running {
		if m.stop == nil && m.Free() < images.Reserve/2 {
			m.stop = images.ErrSpace
		}
		if m.stop != nil {
			m.Runtime.Signal(*m.handle, true)
		}
		return
	}
	handle := *m.handle
	m.handle = nil
	err := errors.New("git could not get the repository. Is the address right, and is there internet?")
	switch {
	case m.stop != nil:
		if st.Leftover {
			m.Runtime.Signal(handle, true)
		}
		err = m.stop
	case st.ExitCode != nil && *st.ExitCode == 0:
		err = m.finish()
	}
	m.job.State = "done"
	if err != nil {
		m.job.State, m.job.Error = "failed", err.Error()
	}
	os.RemoveAll(m.clone())
}

// source is what a file of the repository looked like, to notice changes of the user.
type source struct {
	Files map[string]string `json:"files"` // checksums by name
}

func checksum(data []byte) string { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }

// own are places that belong to the phone and not to the repository.
func own(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return first == "logs" || first == "run" || name == supervisor.SourceFile || first == ".git"
}

func (m *Manager) finish() error {
	commit, _ := os.ReadFile(m.clone() + ".commit")
	files := map[string][]byte{}
	modes := map[string]fs.FileMode{}
	total := 0
	err := filepath.WalkDir(m.clone(), func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(m.clone(), at)
		if d.IsDir() || !d.Type().IsRegular() || own(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if total += int(info.Size()); total > maxFile {
			return Refused("the repository is too large. It should only have the Compose file and its settings")
		}
		files[name], err = os.ReadFile(at)
		modes[name] = info.Mode().Perm() | 0o600
		return err
	})
	if err != nil {
		return err
	}
	// The agent reads one name; Docker knows four.
	for _, other := range []string{"compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		if _, ok := files["compose.yaml"]; !ok && files[other] != nil {
			files["compose.yaml"], modes["compose.yaml"] = files[other], modes[other]
			delete(files, other)
		}
	}
	if files["compose.yaml"] == nil {
		return Refused("the repository has no compose.yaml in its main folder")
	}
	from := &store.Source{URL: m.now.URL, Branch: m.now.Branch, Commit: strings.TrimSpace(string(commit))}
	if m.update {
		return m.apply(files, modes, from)
	}
	if files[".env"] == nil && files[".env.example"] != nil {
		files[".env"], modes[".env"] = files[".env.example"], 0o600
	}
	dir := filepath.Join(m.Dir, "new-"+strings.ToLower(rand.Text()))
	seen := source{Files: map[string]string{}}
	for name, data := range files {
		if err := put(dir, name, data, modes[name]); err != nil {
			return err
		}
		seen.Files[name] = checksum(data)
	}
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "volumes"), 0o700), store.WriteJSON(filepath.Join(dir, supervisor.SourceFile), seen)); err != nil {
		return err
	}
	name := strings.TrimSpace(m.now.Name)
	if name == "" {
		name = m.now.ID
	}
	_, err = m.Servers.Adopt(store.Project{ID: m.now.ID, Kind: store.Compose, Name: name, Source: from}, dir, false, nil)
	return err
}

func put(dir, name string, data []byte, mode fs.FileMode) error {
	at := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		return err
	}
	return store.WriteFile(at, data, mode)
}

// apply changes the files that the user did not touch. The settings in .env and saved data always stay.
func (m *Manager) apply(files map[string][]byte, modes map[string]fs.FileMode, from *store.Source) error {
	return m.Servers.Change(m.now.ID, from, func(dir string) error {
		var seen source
		if _, err := store.ReadJSON(filepath.Join(dir, supervisor.SourceFile), &seen); err != nil {
			return err
		}
		if seen.Files == nil {
			seen.Files = map[string]string{}
		}
		root, err := os.OpenRoot(dir) // links that a container made cannot lead out of it
		if err != nil {
			return err
		}
		defer root.Close()
		names := []string{}
		for name := range files {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if name == ".env" || strings.HasPrefix(name, "volumes/") {
				continue
			}
			now, err := root.ReadFile(name)
			switch {
			case err == nil && checksum(now) == checksum(files[name]):
			case err == nil && checksum(now) != seen.Files[name], err != nil && !errors.Is(err, fs.ErrNotExist):
				m.job.Kept = append(m.job.Kept, name)
				continue // the old checksum stays, so the next update says it again
			default:
				if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
					return fmt.Errorf("cannot write %s: %w", name, err)
				}
				if err := errors.Join(root.WriteFile(name+".new", files[name], modes[name]), root.Rename(name+".new", name)); err != nil {
					return fmt.Errorf("cannot write %s: %w", name, err)
				}
			}
			seen.Files[name] = checksum(files[name])
		}
		for name, sum := range seen.Files { // gone from the repository
			if _, ok := files[name]; ok || name == ".env" || strings.HasPrefix(name, "volumes/") {
				continue
			}
			if now, err := root.ReadFile(name); err == nil && checksum(now) == sum {
				root.Remove(name)
			}
			delete(seen.Files, name)
		}
		return store.WriteJSON(filepath.Join(dir, supervisor.SourceFile), seen)
	})
}
