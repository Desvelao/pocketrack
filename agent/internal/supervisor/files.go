package supervisor

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"agent/internal/compose"
	"agent/internal/store"
)

const (
	// MaxFile is the largest file that can be edited.
	MaxFile  = 256 << 10
	maxFiles = 200
)

var (
	ErrFile = errors.New("there is no such text file in the project")
	// ErrMainFile protects the file that makes the folder a project.
	ErrMainFile = errors.New("the Compose file cannot be deleted")
	texts       = []string{".yaml", ".yml", ".env", ".txt", ".json", ".toml", ".conf", ".cfg", ".ini", ".properties", ".xml", ".md", ".sh", ""}
)

func (s *Supervisor) open(id string, write bool) (*os.Root, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return nil, ErrNotFound
	}
	if write && srv.held {
		return nil, ErrHeld
	}
	if srv.saved.Kind != store.Compose {
		return nil, ErrKind
	}
	// Nothing below can leave this folder, not even through links.
	return os.OpenRoot(s.dir(id))
}

// own are the folders that the agent writes itself.
func own(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return first == "logs" || first == "run"
}

// Files lists the text files of a Compose project that a user may want to change.
func (s *Supervisor) Files(id string) ([]string, error) {
	root, err := s.open(id, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := []string{compose.File, compose.Env}
	fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return nil
		}
		if d.IsDir() {
			if own(name) || strings.Count(name, "/") >= 5 || d.Name() == "node_modules" || d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if name == SourceFile {
			return nil
		}
		if len(out) >= maxFiles {
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile || !slices.Contains(texts, path.Ext(name)) || slices.Contains(out, name) {
			return nil
		}
		if path.Ext(name) == "" { // no name says what it is
			if data, err := root.ReadFile(name); err != nil || !text(data) {
				return nil
			}
		}
		out = append(out, name)
		return nil
	})
	return out, nil
}

func text(data []byte) bool { return utf8.Valid(data) && !slices.Contains(data, 0) }

// ReadFile returns a text file. The two files that every project can have are empty if they are missing.
func (s *Supervisor) ReadFile(id, name string) (string, error) {
	root, err := s.open(id, false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) && (name == compose.File || name == compose.Env) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return "", ErrFile
	}
	data, err := root.ReadFile(name)
	if err != nil || !text(data) {
		return "", ErrFile
	}
	return string(data), nil
}

// writable says whether a path may be changed or deleted.
func writable(name string) bool {
	return filepath.IsLocal(name) && name != "." && !own(path.Clean(name))
}

// DeleteFile removes a file of a Compose project. A server that runs notices it at its next start.
func (s *Supervisor) DeleteFile(id, name string) error {
	root, err := s.open(id, true)
	if err != nil {
		return err
	}
	defer root.Close()
	switch {
	case path.Clean(name) == compose.File:
		return ErrMainFile
	case !writable(name) || path.Clean(name) == SourceFile:
		return ErrFile
	}
	// Not Stat: a link is not one of the files that are listed.
	if info, err := root.Lstat(name); err != nil || !info.Mode().IsRegular() {
		return ErrFile
	}
	return root.Remove(name)
}

// WriteFile replaces a text file or makes a new one. A server that runs notices it at its next start.
func (s *Supervisor) WriteFile(id, name, content string) error {
	root, err := s.open(id, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if !writable(name) {
		return ErrFile
	}
	mode := fs.FileMode(0o600)
	if info, err := root.Stat(name); err == nil {
		if !info.Mode().IsRegular() {
			return ErrFile
		}
		mode = info.Mode().Perm()
	}
	if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
		return ErrFile
	}
	temporary := name + ".new"
	if err := root.WriteFile(temporary, []byte(content), mode); err != nil {
		return err
	}
	if err := root.Rename(temporary, name); err != nil {
		root.Remove(temporary)
		return err
	}
	return nil
}
