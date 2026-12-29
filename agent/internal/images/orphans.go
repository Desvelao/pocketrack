package images

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// repository is the folder of an image in udocker, named by the start of its id. See internal.
var repository = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Orphans are files of images that udocker still has although the list does not, as a failed deletion leaves them.
// Delete takes their ids. There are none to see while a job runs: an import makes its folder before it is in the list.
func (m *Manager) Orphans() []Image {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return nil
	}
	var out []Image
	entries, _ := os.ReadDir(m.repositories())
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !repository.MatchString(id) || slices.ContainsFunc(m.index.Images, func(i Image) bool { return i.ID[:12] == id }) {
			continue
		}
		out = append(out, Image{ID: id, Names: []string{}, Size: sizeOf(filepath.Join(m.repositories(), id))})
	}
	return out
}

func (m *Manager) repositories() string { return filepath.Join(m.cfg.Data, "repos", "phone") }

func (m *Manager) orphan(id string) bool {
	info, err := os.Lstat(filepath.Join(m.repositories(), id))
	return repository.MatchString(id) && err == nil && info.IsDir()
}

// sizeOf counts what links lead to as well: udocker links the layers of an image into its folder.
func sizeOf(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}
