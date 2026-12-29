package images

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
)

const (
	maxSmall   = 4 << 20  // a configuration or manifest is never larger
	maxSmalls  = 64 << 20 // all small files that are kept in memory
	maxEntries = 100_000
)

// Healthcheck is how an image or a Compose file says that a server works.
type Healthcheck struct {
	Test     []string
	Interval time.Duration
	Timeout  time.Duration
	Retries  int
}

// Config is what an image says about running it.
type Config struct {
	User         string
	Env          []string
	Entrypoint   []string
	Cmd          []string
	WorkingDir   string
	Volumes      map[string]struct{}
	ExposedPorts map[string]struct{}
	Healthcheck  *Healthcheck
}

// Found is an image inside an archive.
type Found struct {
	ID      string   `json:"id"` // digest of its configuration, without "sha256:"
	Names   []string `json:"names"`
	Arch    string   `json:"arch"`
	OS      string   `json:"os"`
	Size    int64    `json:"size"`
	Created string   `json:"created,omitempty"`
	Fits    bool     `json:"fits"` // this phone can run it

	config Config
	layers []string // blob ids, lowest first
	blob   string   // blob id of the configuration
}

type blob struct {
	id   string
	size int64
}

// archive is a tar file in the layout that udocker can load, without its index. finish adds the index for one image.
type archive struct {
	file   *os.File
	end    int64 // where the index begins
	Images []Found
}

var blobPath = regexp.MustCompile(`^blobs/sha256/([0-9a-f]{64})$`)

// readArchive copies what `docker save` wrote, plain or compressed with gzip, to the file. Every image gets checked and
// nothing is unpacked. The names of files that are not digests get a new one, made from salt.
func readArchive(in io.Reader, to *os.File, salt, arch string, free func() uint64) (*archive, error) {
	buffered := bufio.NewReaderSize(in, 1<<20)
	in = buffered
	if magic, _ := buffered.Peek(2); bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		z, err := gzip.NewReader(buffered)
		if err != nil {
			return nil, damaged(err)
		}
		in = z
	}
	from, out := tar.NewReader(in), tar.NewWriter(&guard{to: to, free: free, left: 0})
	blobs, links, small, kept := map[string]blob{}, map[string]string{}, map[string][]byte{}, 0
	for n := 0; ; n++ {
		h, err := from.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if n == 0 {
				return nil, errors.New("this is not an image: use a file made with docker save")
			}
			return nil, damaged(err)
		}
		if n > maxEntries {
			return nil, errors.New("the archive has too many files")
		}
		name := path.Clean(h.Name)
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return nil, fmt.Errorf("the archive has a file with the unsafe name %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			links[name] = path.Join(path.Dir(name), h.Linkname)
			continue
		case tar.TypeLink:
			links[name] = path.Clean(h.Linkname)
			continue
		case tar.TypeReg:
		default:
			continue
		}
		if _, twice := blobs[name]; twice {
			return nil, fmt.Errorf("the archive has the file %q twice", h.Name)
		}
		known := blobPath.FindStringSubmatch(name)
		id := ""
		if known != nil {
			id = known[1]
		} else {
			sum := sha256.Sum256([]byte(salt + "\x00" + name))
			id = hex.EncodeToString(sum[:])
		}
		if err := out.WriteHeader(&tar.Header{Name: "blobs/sha256/" + id, Mode: 0o600, Size: h.Size, Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		sum := sha256.New()
		var memory bytes.Buffer
		targets := []io.Writer{out, sum}
		var head start
		targets = append(targets, &head)
		if h.Size <= maxSmall && kept+int(h.Size) <= maxSmalls {
			targets, kept = append(targets, &memory), kept+int(h.Size)
		}
		if _, err := io.Copy(io.MultiWriter(targets...), from); err != nil {
			return nil, damaged(err)
		}
		if known != nil && hex.EncodeToString(sum.Sum(nil)) != id {
			return nil, fmt.Errorf("the archive is damaged: %s does not match its checksum", name)
		}
		size := h.Size
		if head.is(0x1f, 0x8b) || head.is(0x28, 0xb5) {
			size *= 3 // compressed, as registries send it; this is about what it needs on the phone
		}
		blobs[name] = blob{id, size}
		if len(targets) == 4 {
			small[name] = memory.Bytes()
		}
	}
	// gzip checks its checksum only at the very end.
	if _, err := io.Copy(io.Discard, in); err != nil {
		return nil, damaged(err)
	}
	if err := out.Flush(); err != nil {
		return nil, err
	}
	end, err := to.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	resolve := func(name string) (string, blob, bool) {
		name = path.Clean(name)
		for range 10 {
			if b, ok := blobs[name]; ok {
				return name, b, true
			}
			next, ok := links[name]
			if !ok {
				break
			}
			name = next
		}
		return "", blob{}, false
	}
	var manifest []struct {
		Config   string
		RepoTags []string
		Layers   []string
	}
	text, ok := small["manifest.json"]
	if !ok {
		return nil, errors.New("this is not an image: it has no manifest.json. Use a file made with docker save")
	}
	if err := json.Unmarshal(text, &manifest); err != nil || len(manifest) == 0 {
		return nil, errors.New("the manifest.json of the archive cannot be read")
	}
	a := &archive{file: to, end: end}
	for _, m := range manifest {
		name, b, ok := resolve(m.Config)
		text, small := small[name]
		if !ok || !small {
			return nil, errors.New("the archive has no configuration for one of its images")
		}
		var c struct {
			Architecture string
			OS           string
			Created      string
			Config       Config
		}
		if err := json.Unmarshal(text, &c); err != nil {
			return nil, errors.New("the configuration of an image cannot be read")
		}
		sum := sha256.Sum256(text)
		f := Found{ID: hex.EncodeToString(sum[:]), Names: []string{}, Arch: c.Architecture, OS: c.OS, Created: c.Created,
			Fits: c.OS == "linux" && c.Architecture == arch, config: c.Config, blob: b.id}
		for _, tag := range m.RepoTags {
			if name, err := Name(tag); err == nil {
				f.Names = append(f.Names, name)
			}
		}
		if len(m.Layers) == 0 {
			return nil, errors.New("one of the images has no content")
		}
		for _, l := range m.Layers {
			_, b, ok := resolve(l)
			if !ok {
				return nil, fmt.Errorf("the archive is not complete: %s is missing", l)
			}
			f.layers, f.Size = append(f.layers, b.id), f.Size+b.size
		}
		a.Images = append(a.Images, f)
	}
	return a, nil
}

// start remembers the first bytes that are written to it.
type start struct{ b []byte }

func (s *start) Write(p []byte) (int, error) {
	if n := 2 - len(s.b); n > 0 {
		s.b = append(s.b, p[:min(n, len(p))]...)
	}
	return len(p), nil
}

func (s *start) is(a, b byte) bool { return len(s.b) == 2 && s.b[0] == a && s.b[1] == b }

func damaged(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("the archive is not complete")
	}
	if errors.Is(err, ErrSpace) {
		return ErrSpace
	}
	return fmt.Errorf("the archive is damaged: %w", err)
}

// guard stops before the phone is full, also when a small file unpacks to a huge one.
type guard struct {
	to   io.Writer
	free func() uint64
	left int
}

func (g *guard) Write(p []byte) (int, error) {
	if g.left -= len(p); g.left < 0 {
		if g.free() < Reserve {
			return 0, ErrSpace
		}
		g.left = 32 << 20
	}
	return g.to.Write(p)
}

// finish makes the archive one that contains only this image, under the given name.
func (a *archive) finish(f Found, name string) error {
	type part struct {
		Digest string `json:"digest"`
	}
	layers := []part{}
	for _, l := range f.layers {
		layers = append(layers, part{"sha256:" + l})
	}
	manifest, _ := json.Marshal(map[string]any{"schemaVersion": 2, "config": part{"sha256:" + f.blob}, "layers": layers})
	sum := sha256.Sum256(manifest)
	digest := hex.EncodeToString(sum[:])
	index, _ := json.Marshal(map[string]any{"schemaVersion": 2, "manifests": []any{map[string]any{
		"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": "sha256:" + digest,
		"annotations": map[string]string{"org.opencontainers.image.ref.name": name}}}})
	if err := a.file.Truncate(a.end); err != nil {
		return err
	}
	if _, err := a.file.Seek(a.end, io.SeekStart); err != nil {
		return err
	}
	out := tar.NewWriter(a.file)
	for _, e := range []struct {
		name string
		data []byte
	}{{"blobs/sha256/" + digest, manifest}, {"oci-layout", []byte(`{"imageLayoutVersion":"1.0.0"}`)}, {"index.json", index}} {
		if err := out.WriteHeader(&tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := out.Write(e.data); err != nil {
			return err
		}
	}
	return out.Close()
}

// Name returns the usual short form of an image name, always with a tag.
func Name(text string) (string, error) {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(text))
	if err != nil {
		return "", fmt.Errorf("%q is not a valid image name", text)
	}
	return reference.FamiliarString(reference.TagNameOnly(named)), nil
}
