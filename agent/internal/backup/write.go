// Package backup turns a server into one file and back. A backup is private and encrypted, and has everything that is
// needed to go on. A bundle is for other people: it has the image but no saved data and no secrets.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"agent/internal/compose"
	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/store"
	"agent/internal/supervisor"
)

const (
	backupKind = "backup"
	bundleKind = "bundle"
	// The first file says what it is. The app looks for the one of a bundle.
	backupHead = "backup.json"
	bundleHead = "bundle.json"
	imagesName = "images.tar"
	format     = 1
	minimum    = 8 // characters of a password
)

// workFactor needs 128 MB of memory for a moment, which slows down guessing. Tests use less.
var workFactor = 17

// Refused is an answer to a request that cannot work.
type Refused string

func (r Refused) Error() string { return string(r) }

func refuse(format string, args ...any) error { return Refused(fmt.Sprintf(format, args...)) }

// Head describes the file.
type Head struct {
	Format   int       `json:"format"`
	Kind     string    `json:"kind"`
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Runtime  string    `json:"runtime"`
	Manifest string    `json:"manifest,omitempty"`
	Created  time.Time `json:"created"`
	// Outside are folders that belong to a native server but are not in its own folder, relative to dir.
	Outside []string      `json:"outside,omitempty"`
	Images  []string      `json:"images,omitempty"`
	Ask     []string      `json:"ask,omitempty"` // variables of .env without their private values
	Source  *store.Source `json:"source,omitempty"`
}

// Manager makes files and reads them. Only one file waits for a decision at a time.
type Manager struct {
	Dir     string // for files that are being read; on the same storage as the projects
	Home    string
	Root    string // the folder of the agent, whose files are not those of a server
	Servers *supervisor.Supervisor
	Images  *images.Manager
	Free    func() uint64
	Now     func() time.Time
	waiting
}

// Writer is a file that is ready to be written.
type Writer struct {
	Name  string // for the file
	write func(io.Writer) error
	close func()
}

// Write writes the file.
func (w *Writer) Write(to io.Writer) error { return w.write(to) }

// Close lets the server go on.
func (w *Writer) Close() {
	if w.close != nil {
		w.close()
	}
}

// outside returns the folder of a native server and the paths of data in it. They must be plain places below home: a
// backup from somebody else must not be able to write to other files.
func (m *Manager) outside(text string) (string, []string, error) {
	man, err := manifest.Parse(text)
	if err != nil {
		return "", nil, Refused(err.Error())
	}
	if man.Dir == "" {
		return "", nil, nil // everything is in its own folder
	}
	if len(man.Data) == 0 {
		return "", nil, nil
	}
	dir := man.Dir
	if strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(m.Home, dir[2:])
	}
	rel, err := filepath.Rel(m.Home, dir)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || hidden(rel) || m.own(dir) {
		return "", nil, refuse("only folders below ~/ can be saved, and %s is not one", man.Dir)
	}
	var out []string
	for _, d := range man.Data {
		d = path.Clean(d)
		if !filepath.IsLocal(d) || d == "." || hidden(d) {
			return "", nil, refuse("data must be names inside of dir, and %q is not", d)
		}
		out = append(out, d)
	}
	return dir, out, nil
}

// own says whether dir is inside the folder of the agent, where the token is.
func (m *Manager) own(dir string) bool {
	rel, err := filepath.Rel(m.Root, dir)
	return err == nil && filepath.IsLocal(rel)
}

func hidden(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(p string) bool { return strings.HasPrefix(p, ".") })
}

// Gaps says what a backup of a native server would leave out, so that the user knows it before relying on the file.
type Gaps struct {
	Dir     string   `json:"dir"`     // a folder that is not saved at all, because nothing in it is named as data
	Missing []string `json:"missing"` // data that is not there
}

// Gaps is asked before a backup. A Compose project is saved as a whole.
func (m *Manager) Gaps(id string) (Gaps, error) {
	out := Gaps{Missing: []string{}}
	p, _, _, err := m.Servers.Saved(id)
	if err != nil || p.Kind == store.Compose {
		return out, err
	}
	man, err := manifest.Parse(p.Manifest)
	if err != nil {
		return out, Refused(err.Error())
	}
	if man.Dir != "" && len(man.Data) == 0 {
		out.Dir = man.Dir
	}
	base, data, err := m.outside(p.Manifest)
	if err != nil {
		return out, err
	}
	for _, d := range data {
		if _, err := os.Lstat(filepath.Join(base, d)); errors.Is(err, fs.ErrNotExist) {
			out.Missing = append(out.Missing, d)
		}
	}
	return out, nil
}

// Backup stops the server until Close is called.
func (m *Manager) Backup(ctx context.Context, id, password string) (*Writer, error) {
	if len([]rune(password)) < minimum {
		return nil, refuse("the password needs at least %d characters", minimum)
	}
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return nil, err
	}
	recipient.SetWorkFactor(workFactor)
	p, dir, _, err := m.Servers.Saved(id)
	if err != nil {
		return nil, err
	}
	h := Head{Format: format, Kind: backupKind, ID: p.ID, Name: p.Name, Runtime: "native", Manifest: p.Manifest, Source: p.Source, Created: m.Now().UTC()}
	base := ""
	if p.Kind == store.Compose {
		h.Runtime = store.Compose
	} else if base, h.Outside, err = m.outside(p.Manifest); err != nil {
		return nil, err
	}
	// Before the server is stopped: what is behind a link could not be restored, or would not even be saved.
	for _, d := range h.Outside {
		if at := link(m.Home, filepath.Join(base, d)); at != "" {
			return nil, refuse("%s is a link, so it cannot be saved. Set dir and data to the folders themselves, below ~/", at)
		}
	}
	release, err := m.Servers.Hold(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Writer{Name: fileName(h, "backup.age"), close: release, write: func(to io.Writer) error {
		secret, err := age.Encrypt(to, recipient)
		if err != nil {
			return err
		}
		err = pack(secret, backupHead, h, func(out *tar.Writer) error {
			if err := addTree(out, dir, "files", func(rel string) bool { return rel == "logs" || rel == "run" }); err != nil {
				return err
			}
			for i, d := range h.Outside {
				if _, err := os.Lstat(filepath.Join(base, d)); errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err := addTree(out, filepath.Join(base, d), fmt.Sprintf("outside/%d", i), nil); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err // without its end the file cannot be read, so nobody takes it for a complete one
		}
		return secret.Close()
	}}, nil
}

func fileName(h Head, end string) string {
	return h.ID + "-" + h.Created.Format("20060102-1504") + "." + end
}

func pack(to io.Writer, name string, h Head, fill func(*tar.Writer) error) error {
	z, _ := gzip.NewWriterLevel(to, gzip.BestSpeed)
	out := tar.NewWriter(z)
	text, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := addData(out, name, text); err != nil {
		return err
	}
	if err := fill(out); err != nil {
		return err
	}
	return errors.Join(out.Close(), z.Close())
}

func addData(out *tar.Writer, name string, data []byte) error {
	if err := out.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := out.Write(data)
	return err
}

// readable gives the owner access while a file is read: containers can take it away from themselves.
func readable(name string, info fs.FileInfo, need fs.FileMode) (undo func()) {
	mode := info.Mode().Perm()
	if mode&need == need || os.Chmod(name, mode|need) != nil {
		return func() {}
	}
	return func() { os.Chmod(name, mode) }
}

// addTree adds a file or a folder with everything in it.
func addTree(out *tar.Writer, root, as string, skip func(rel string) bool) error {
	var visit func(rel string) error
	visit = func(rel string) error {
		if skip != nil && skip(rel) {
			return nil
		}
		at := filepath.Join(root, rel)
		info, err := os.Lstat(at)
		if err != nil {
			return err
		}
		h := &tar.Header{Name: path.Join(as, rel), Mode: int64(info.Mode().Perm()), ModTime: info.ModTime().Truncate(time.Second)}
		switch {
		case strings.HasPrefix(info.Name(), ".l2s."):
			return nil // proot keeps hard links in such files; the links to them become files below
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(at)
			if err != nil {
				return err
			}
			if strings.Contains(path.Base(target), ".l2s.") {
				if real, err := filepath.EvalSymlinks(at); err == nil {
					if info, err := os.Stat(real); err == nil && info.Mode().IsRegular() {
						return addFile(out, h, real, info)
					}
				}
				return fmt.Errorf("cannot read %s", rel)
			}
			h.Typeflag, h.Linkname = tar.TypeSymlink, target
			return out.WriteHeader(h)
		case info.IsDir():
			defer readable(at, info, 0o500)()
			h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
			if err := out.WriteHeader(h); err != nil {
				return err
			}
			entries, err := os.ReadDir(at)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := visit(path.Join(rel, e.Name())); err != nil {
					return err
				}
			}
			return nil
		case info.Mode().IsRegular():
			return addFile(out, h, at, info)
		default:
			return nil // sockets and pipes are made again by the server
		}
	}
	return visit("")
}

func addFile(out *tar.Writer, h *tar.Header, at string, info fs.FileInfo) error {
	defer readable(at, info, 0o400)()
	f, err := os.Open(at)
	if err != nil {
		return err
	}
	defer f.Close()
	h.Typeflag, h.Size, h.Mode = tar.TypeReg, info.Size(), int64(info.Mode().Perm())
	if err := out.WriteHeader(h); err != nil {
		return err
	}
	_, err = io.CopyN(out, f, h.Size)
	return err
}

// Contents is what a bundle would have, so that the user can look at it before giving it away.
type Contents struct {
	Files  []string `json:"files"`
	Hidden []string `json:"hidden"` // variables whose values are left out
	Leaks  []string `json:"leaks"`  // files that still have something that looks private
	Images []string `json:"images"`
	Left   []string `json:"left"` // files of Compose secrets, which are not in it
	// Writable are folders in it that a container can write to, so that they may have saved data.
	Writable []string `json:"writable"`
}

type bundle struct {
	Contents
	head Head
	data map[string][]byte
}

var (
	privateFile  = regexp.MustCompile(`(?i)(\.(pem|key|p12|pfx|crt|jks|sqlite3?|db|age)$|(^|/)(id_[a-z0-9]+|\.git|\.netrc|\.npmrc|node_modules)(/|$))`)
	privateKey   = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`)
	withPassword = regexp.MustCompile(`://[^/\s:@]*:[^/\s@]+@`)
	// secretLine is a private name with a value that is not only a variable.
	secretLine = regexp.MustCompile(`(?im)^[\s"'-]*[a-z0-9_.-]*(?:pass|secret|token|credential|api_?key|private_?key)[a-z0-9_.-]*["']?[ \t]*[:=][ \t]*["']?([^\s"'#$][^\s"'#]*)`)
)

const (
	maxText    = 1 << 20
	maxBundled = 64 << 20
)

// isEnv says whether a file holds variables.
func isEnv(rel string) bool {
	base := path.Base(rel)
	return strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".env")
}

func (m *Manager) collect(id string) (*bundle, error) {
	p, dir, secrets, err := m.Servers.Saved(id)
	if err != nil {
		return nil, err
	}
	if p.Kind != store.Compose {
		return nil, supervisor.ErrKind
	}
	b := &bundle{data: map[string][]byte{}, Contents: Contents{Files: []string{}, Hidden: []string{}, Leaks: []string{}, Left: []string{}, Writable: []string{}, Images: m.Servers.Refs(id)}}
	total := int64(0)
	err = filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, at)
		if d.IsDir() {
			if rel == "logs" || rel == "run" || rel == "volumes" || privateFile.MatchString(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || privateFile.MatchString(rel) || rel == supervisor.SourceFile {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Before it is read: one file of saved data can be larger than the memory.
		if total += info.Size(); total > maxBundled {
			return refuse("the project has too many files for a bundle. %s brings it over %d MB", rel, maxBundled>>20)
		}
		text, err := os.ReadFile(at)
		if err != nil {
			return err
		}
		if isEnv(rel) {
			clean, names, values, odd := blank(string(text))
			if odd {
				b.Leaks = append(b.Leaks, rel)
			}
			text, secrets = []byte(clean), append(secrets, values...)
			for _, n := range names {
				if !slices.Contains(b.Hidden, n) {
					b.Hidden = append(b.Hidden, n)
				}
				if rel == ".env" && !slices.Contains(b.head.Ask, n) {
					b.head.Ask = append(b.head.Ask, n)
				}
			}
		}
		b.Files, b.data[rel] = append(b.Files, rel), text
		return nil
	})
	if err != nil {
		return nil, err
	}
	project := compose.Load(compose.Source{ID: p.ID, Dir: dir})
	secrets = append(secrets, b.leaveOutSecrets(dir, project.SecretFiles)...)
	for _, at := range project.Writable {
		rel, err := filepath.Rel(dir, at)
		if err != nil || slices.Contains(b.Writable, rel) {
			continue
		}
		if slices.ContainsFunc(b.Files, func(f string) bool { return rel == "." || strings.HasPrefix(f, rel+"/") }) {
			b.Writable = append(b.Writable, rel)
		}
	}
	for _, rel := range b.Files { // now all the private values are known
		text := b.data[rel]
		if len(text) > maxText || bytes.ContainsRune(text, 0) {
			continue
		}
		if slices.Contains(b.Leaks, rel) {
			continue
		}
		if withPassword.Match(text) || privateKey.Match(text) || secretLine.Match(text) ||
			slices.ContainsFunc(secrets, func(s string) bool { return bytes.Contains(text, []byte(s)) }) {
			b.Leaks = append(b.Leaks, rel)
		}
	}
	b.head.Format, b.head.Kind, b.head.ID, b.head.Name, b.head.Runtime = format, bundleKind, p.ID, p.Name, store.Compose
	b.head.Created, b.head.Images = m.Now().UTC(), b.Images
	return b, nil
}

// leaveOutSecrets takes the files of Compose secrets out of the bundle and returns what is in them.
func (b *bundle) leaveOutSecrets(dir string, declared []string) (values []string) {
	for rel, text := range b.data {
		if ext := path.Ext(rel); ext == ".yaml" || ext == ".yml" {
			for _, f := range compose.DeclaredSecrets(text) {
				if filepath.IsAbs(f) {
					declared = append(declared, f)
				} else { // as in a file of the project, or in one next to other files
					declared = append(declared, filepath.Join(dir, f), filepath.Join(dir, path.Dir(rel), f))
				}
			}
		}
	}
	real := func(at string) string {
		if to, err := filepath.EvalSymlinks(at); err == nil {
			return to
		}
		return filepath.Clean(at)
	}
	root, left := real(dir), map[string]bool{}
	for _, at := range declared {
		at = real(at)
		rel, err := filepath.Rel(root, at)
		if err != nil || !filepath.IsLocal(rel) || rel == compose.File || left[rel] {
			continue
		}
		info, err := os.Stat(at)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		left[rel] = true
		if info.Size() <= maxText {
			if text, err := os.ReadFile(at); err == nil {
				if v := strings.TrimSpace(string(text)); len(v) >= 4 {
					values = append(values, v)
				}
			}
		}
	}
	b.Left = append(b.Left, slices.Sorted(maps.Keys(left))...)
	b.Files = slices.DeleteFunc(b.Files, func(rel string) bool { return left[rel] })
	maps.DeleteFunc(b.data, func(rel string, _ []byte) bool { return left[rel] })
	if left[".env"] {
		b.head.Ask = nil
	}
	return values
}

// Look says what a bundle would have.
func (m *Manager) Look(id string) (Contents, error) {
	b, err := m.collect(id)
	if err != nil {
		return Contents{}, err
	}
	return b.Contents, nil
}

// Bundle makes a file that can be given to other people.
func (m *Manager) Bundle(id string) (*Writer, error) {
	b, err := m.collect(id)
	if err != nil {
		return nil, err
	}
	var image *images.Export
	if len(b.Images) > 0 {
		if image, err = m.Images.Export(b.Images); err != nil {
			return nil, err
		}
	}
	return &Writer{Name: fileName(b.head, "bundle.tar.gz"), write: func(to io.Writer) error {
		return pack(to, bundleHead, b.head, func(out *tar.Writer) error {
			for _, name := range b.Files {
				if err := addData(out, "files/"+name, b.data[name]); err != nil {
					return err
				}
			}
			if image == nil {
				return nil
			}
			if err := out.WriteHeader(&tar.Header{Name: imagesName, Mode: 0o600, Size: image.Size(), Typeflag: tar.TypeReg}); err != nil {
				return err
			}
			_, err := image.WriteTo(out)
			return err
		})
	}}, nil
}
