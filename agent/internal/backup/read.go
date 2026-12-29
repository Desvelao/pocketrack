package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"filippo.io/age"

	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/store"
	"agent/internal/supervisor"
)

var (
	// ErrPassword is told apart so that the app can ask again.
	ErrPassword = errors.New("the password is wrong, or the file is damaged")
	ErrNotFound = errors.New("this file is no longer waiting")
	ErrBusy     = errors.New("another file is being read")
)

const maxEntries = 1_000_000

// Offer is a file that was read completely and waits for the user's decision.
type Offer struct {
	Token   string    `json:"token"`
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Runtime string    `json:"runtime"`
	Created time.Time `json:"created"`
	Size    int64     `json:"size"`
	Exists  bool      `json:"exists"` // a server has this id
	Ask     []string  `json:"ask"`
	Images  []string  `json:"images"`
	Upload  string    `json:"upload,omitempty"` // the images of a bundle, which wait in the list of images

	head Head
	dir  string
}

type waiting struct {
	mu      sync.Mutex
	reading bool
	offer   *Offer
}

// Clean removes what an earlier agent left behind.
func (m *Manager) Clean() error {
	if err := unlock(m.Dir); err != nil {
		return err
	}
	return os.MkdirAll(m.Dir, 0o700)
}

// unlock deletes a folder, also one with read-only folders in it.
func unlock(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	filepath.WalkDir(dir, func(at string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			os.Chmod(at, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

func damaged(err error) error {
	if errors.Is(err, images.ErrSpace) {
		return images.ErrSpace
	}
	var r Refused
	if errors.As(err, &r) {
		return r
	}
	return refuse("the file is damaged or not complete: %s", err)
}

// Receive reads a file completely into a folder of its own. Nothing else changes before Confirm.
func (m *Manager) Receive(in io.Reader, password string) (*Offer, error) {
	m.mu.Lock()
	if m.reading {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	m.reading = true
	m.drop()
	m.mu.Unlock()

	token := strings.ToLower(rand.Text())
	o, err := m.read(in, password, filepath.Join(m.Dir, token))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reading = false
	if err != nil {
		unlock(filepath.Join(m.Dir, token))
		return nil, err
	}
	o.Token = token
	o.Exists = m.Servers.Exists(o.ID)
	m.offer = o
	return o, nil
}

func (m *Manager) drop() {
	if m.offer != nil {
		unlock(m.offer.dir)
		m.offer = nil
	}
}

// Drop forgets a file.
func (m *Manager) Drop(token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.offer == nil || m.offer.Token != token {
		return ErrNotFound
	}
	if m.offer.Upload != "" {
		m.Images.Cancel(m.offer.Upload)
	}
	m.drop()
	return nil
}

func (m *Manager) read(in io.Reader, password, dir string) (*Offer, error) {
	buffered := bufio.NewReaderSize(in, 64<<10)
	kind, headName := bundleKind, bundleHead
	in = buffered
	if start, _ := buffered.Peek(21); string(start) == "age-encryption.org/v1" {
		kind, headName = backupKind, backupHead
		identity, err := age.NewScryptIdentity(password)
		if err != nil {
			return nil, ErrPassword
		}
		identity.SetMaxWorkFactor(18)
		if in, err = age.Decrypt(buffered, identity); err != nil {
			return nil, ErrPassword
		}
	}
	z, err := gzip.NewReader(in)
	if err != nil {
		return nil, refuse("this is not a backup or a bundle of this app")
	}
	from := tar.NewReader(z)
	h, err := from.Next()
	if err != nil || h.Name != headName || h.Size > 4<<20 {
		return nil, refuse("this is not a backup or a bundle of this app")
	}
	var head Head
	if err := json.NewDecoder(from).Decode(&head); err != nil {
		return nil, damaged(err)
	}
	if head.Format > format {
		return nil, refuse("the file was made by a newer version of this app")
	}
	if head.Kind != kind || !manifest.ID.MatchString(head.ID) || head.Runtime != "native" && head.Runtime != store.Compose ||
		kind == bundleKind && head.Runtime != store.Compose {
		return nil, damaged(errors.New("its description is wrong"))
	}
	if head.Runtime == "native" {
		_, out, err := m.outside(head.Manifest)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(out, head.Outside) {
			return nil, damaged(errors.New("its description is wrong"))
		}
	} else if len(head.Outside) > 0 {
		return nil, damaged(errors.New("its description is wrong"))
	}

	o := &Offer{Kind: kind, ID: head.ID, Name: head.Name, Runtime: head.Runtime, Created: head.Created, head: head, dir: dir,
		Ask: append([]string{}, head.Ask...), Images: append([]string{}, head.Images...)}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	// Nothing can leave this folder, not even through links that the file itself has made.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	done := false
	defer func() {
		if !done && o.Upload != "" {
			m.Images.Cancel(o.Upload)
		}
	}()
	type later struct {
		name string
		mode fs.FileMode
		time time.Time
	}
	var folders []later
	for n := 0; ; n++ {
		h, err := from.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, damaged(err)
		}
		if n > maxEntries {
			return nil, refuse("the file has too many entries")
		}
		name := path.Clean(h.Name)
		if name == imagesName && kind == bundleKind && h.Typeflag == tar.TypeReg && o.Upload == "" {
			u, err := m.Images.Receive(from)
			if err != nil {
				return nil, err
			}
			o.Upload = u.ID
			continue
		}
		if !allowed(name, len(head.Outside)) {
			return nil, refuse("the file has an entry with the unsafe name %q", h.Name)
		}
		mode := fs.FileMode(h.Mode) & 0o777
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o700); err != nil {
				return nil, damaged(err)
			}
			folders = append(folders, later{name, mode, h.ModTime})
		case tar.TypeSymlink:
			if kind == bundleKind {
				return nil, refuse("the bundle has a link, which is not allowed")
			}
			if err := root.Symlink(h.Linkname, name); err != nil {
				return nil, damaged(err)
			}
		case tar.TypeReg:
			if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
				return nil, damaged(err)
			}
			f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, damaged(err)
			}
			size, err := io.Copy(images.Guard(f, m.Free), from)
			if err = errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
				return nil, damaged(err)
			}
			root.Chtimes(name, h.ModTime, h.ModTime)
			o.Size += size
		default:
			return nil, refuse("the file has an entry of an unknown kind: %q", h.Name)
		}
	}
	// The checksums are at the very end.
	if _, err := io.Copy(io.Discard, z); err != nil {
		return nil, damaged(err)
	}
	if _, err := io.Copy(io.Discard, in); err != nil {
		return nil, damaged(err)
	}
	slices.Reverse(folders)
	for _, f := range folders {
		root.Chtimes(f.name, f.time, f.time)
		// Not root.Chmod: Android kills the agent for its system call.
		if d, err := root.Open(f.name); err == nil {
			d.Chmod(f.mode | 0o700)
			d.Close()
		}
	}
	done = true
	return o, nil
}

func allowed(name string, outside int) bool {
	first, rest, _ := strings.Cut(name, "/")
	if !filepath.IsLocal(name) {
		return false
	}
	if first == "files" {
		top, _, _ := strings.Cut(rest, "/")
		return top != "logs" && top != "run"
	}
	number, _, _ := strings.Cut(rest, "/")
	for i := range outside {
		if first == "outside" && number == fmt.Sprint(i) {
			return true
		}
	}
	return false
}

// Decision is what the user wants to do with a file.
type Decision struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Replace bool              `json:"replace"`
	Values  map[string]string `json:"values"` // for the variables in Ask
}

// Confirm makes the server.
func (m *Manager) Confirm(token string, d Decision) (supervisor.Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.offer
	if o == nil || o.Token != token {
		return supervisor.Info{}, ErrNotFound
	}
	if d.ID == "" {
		d.ID = o.ID
	}
	if d.Name = strings.TrimSpace(d.Name); d.Name == "" {
		d.Name = o.Name
	}
	if !manifest.ID.MatchString(d.ID) {
		return supervisor.Info{}, refuse("id must have 1 to 40 lower-case letters, digits or hyphens")
	}
	p := store.Project{ID: d.ID}
	var move func() (func(), error)
	files := filepath.Join(o.dir, "files")
	if o.Runtime == store.Compose {
		p.Kind, p.Name, p.Source = store.Compose, d.Name, o.head.Source
		if err := fill(files, o.Ask, d.Values); err != nil {
			return supervisor.Info{}, err
		}
	} else {
		text, err := manifest.Rename(o.head.Manifest, d.ID, d.Name)
		if err != nil {
			return supervisor.Info{}, Refused(err.Error())
		}
		p.Manifest = text
		base, data, err := m.outside(text)
		if err != nil {
			return supervisor.Info{}, err
		}
		if !d.Replace {
			for _, name := range data {
				if _, err := os.Lstat(filepath.Join(base, name)); err == nil {
					return supervisor.Info{}, refuse("%s is already there. Replace the server, or move that away first", filepath.Join(base, name))
				}
			}
		}
		move = func() (func(), error) { return m.swap(o.dir, base, data) }
	}
	info, err := m.Servers.Adopt(p, files, d.Replace, move)
	if err != nil {
		return supervisor.Info{}, err
	}
	m.drop()
	return info, nil
}

// link returns the first part of the way from home to path that is a link, or nothing. Home itself may be one.
func link(home, path string) string {
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == "." {
		return ""
	}
	at := home
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		if info, err := os.Lstat(at); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return at
		}
	}
	return ""
}

// swap puts the data of a native server in its place. Either all of it changes or nothing.
func (m *Manager) swap(from, base string, data []string) (func(), error) {
	// No part of the way may be a link that leads somewhere else. Data itself may be one: it is replaced, not followed.
	for _, name := range data {
		if at := link(m.Home, filepath.Dir(filepath.Join(base, name))); at != "" {
			return nil, refuse("%s is a link, so nothing is restored there", at)
		}
	}
	type step struct{ from, to string }
	var steps []step
	undo := func() {
		for _, s := range slices.Backward(steps) {
			os.Rename(s.to, s.from)
		}
	}
	rename := func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		steps = append(steps, step{from, to})
		return nil
	}
	for i, name := range data {
		new := filepath.Join(from, "outside", fmt.Sprint(i))
		if _, err := os.Lstat(new); err != nil {
			continue
		}
		to := filepath.Join(base, name)
		err := os.MkdirAll(filepath.Dir(to), 0o700)
		if _, there := os.Lstat(to); err == nil && there == nil {
			aside := filepath.Join(from, fmt.Sprintf("old-%d", i))
			err = rename(to, aside) // deleted with the folder
		}
		if err == nil {
			err = rename(new, to)
		}
		if err != nil {
			undo()
			return nil, err
		}
	}
	return undo, nil
}

// fill writes the private values that a bundle does not have into .env.
func fill(dir string, ask []string, values map[string]string) error {
	file := filepath.Join(dir, ".env")
	text, err := os.ReadFile(file)
	if len(values) == 0 || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var out strings.Builder
	done := 0
	found, _ := variables(string(text))
	for _, p := range found {
		if p.comment || !slices.Contains(ask, p.name) {
			continue
		}
		v := values[p.name]
		if strings.ContainsAny(v, "\r\n\x00") {
			return refuse("the value of %s must be one line", p.name)
		}
		if strings.Contains(v, "'") {
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(v) + `"`
		} else if v != "" {
			v = "'" + v + "'"
		}
		out.Write(text[done:p.start])
		out.WriteString(v)
		done = p.end
	}
	out.Write(text[done:])
	return store.WriteFile(file, []byte(out.String()), 0o600)
}
