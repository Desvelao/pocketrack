package images

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Guard makes a writer stop before the phone is full.
func Guard(to io.Writer, free func() uint64) io.Writer { return &guard{to: to, free: free} }

type piece struct {
	name, path string
	data       []byte
	size       int64
}

// Export is an archive of loaded images as docker save makes it. It is not written anywhere before WriteTo.
type Export struct{ pieces []piece }

// Export collects images by name. udocker keeps their layers as they were.
func (m *Manager) Export(names []string) (*Export, error) {
	type entry struct {
		Config   string
		RepoTags []string
		Layers   []string
	}
	out, manifest, seen := &Export{}, []entry{}, map[string]bool{}
	add := func(name, path string) error {
		if seen[name] {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return errors.New("a part of the image is missing. Import it again")
		}
		seen[name] = true
		out.pieces = append(out.pieces, piece{name: name, path: path, size: info.Size()})
		return nil
	}
	for _, name := range names {
		i, ok := m.Find(name)
		if !ok {
			return nil, Refused(fmt.Sprintf("the image %s has to be imported first", name))
		}
		dir := filepath.Join(m.cfg.Data, "repos", strings.TrimSuffix(i.Internal(), ":v1"), "v1")
		text, err := os.ReadFile(filepath.Join(dir, "ancestry"))
		if err != nil {
			return nil, errors.New("udocker does not have the image. Import it again")
		}
		var layers []string // the newest first
		if err := json.Unmarshal(text, &layers); err != nil {
			return nil, err
		}
		slices.Reverse(layers)
		e := entry{Config: i.ID + ".json", RepoTags: []string{name}}
		if err := add(e.Config, filepath.Join(dir, "container.json")); err != nil {
			return nil, err
		}
		for _, l := range layers {
			l = filepath.Base(l)
			if err := add(l+"/layer.tar", filepath.Join(dir, l+".layer")); err != nil {
				return nil, err
			}
			e.Layers = append(e.Layers, l+"/layer.tar")
		}
		manifest = append(manifest, e)
	}
	text, _ := json.Marshal(manifest)
	out.pieces = append(out.pieces, piece{name: "manifest.json", data: text, size: int64(len(text))})
	return out, nil
}

// Size is the exact number of bytes that WriteTo writes.
func (e *Export) Size() int64 {
	n := int64(2 * 512) // the end of the archive
	for _, p := range e.pieces {
		n += 512 + (p.size+511)/512*512
	}
	return n
}

// WriteTo writes the archive.
func (e *Export) WriteTo(w io.Writer) (int64, error) {
	out := tar.NewWriter(w)
	for _, p := range e.pieces {
		if err := out.WriteHeader(&tar.Header{Name: p.name, Mode: 0o644, Size: p.size, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
			return 0, err
		}
		if p.data != nil {
			if _, err := out.Write(p.data); err != nil {
				return 0, err
			}
			continue
		}
		f, err := os.Open(p.path)
		if err != nil {
			return 0, err
		}
		_, err = io.CopyN(out, f, p.size)
		f.Close()
		if err != nil {
			return 0, err
		}
	}
	return e.Size(), out.Close()
}
