package images

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"agent/internal/store"
)

// account is what a registry wants to know. It stays in a private file of the agent.
type account struct {
	User  string `json:"user"`
	Token string `json:"token"`
}

func (m *Manager) accountsPath() string { return filepath.Join(m.cfg.Dir, "registries.json") }

func (m *Manager) accounts() map[string]account {
	out := map[string]account{}
	store.ReadJSON(m.accountsPath(), &out)
	return out
}

func (m *Manager) registries() []string {
	out := []string{}
	for host := range m.accounts() {
		out = append(out, host)
	}
	slices.Sort(out)
	return out
}

// Forget deletes the account for a registry.
func (m *Manager) Forget(host string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.accounts()
	if _, ok := all[host]; !ok {
		return ErrNotFound
	}
	delete(all, host)
	return store.WriteJSON(m.accountsPath(), all)
}

// Download gets an image from a registry. It then waits for the user like one from a file. An account is saved when it
// worked, and is used again for the same registry.
func (m *Manager) Download(text, user, token string) error {
	short, err := Name(text)
	if err != nil {
		return Refused(err.Error())
	}
	ref, err := name.ParseReference(strings.TrimSpace(text), name.WithDefaultTag("latest"))
	if err != nil {
		return Refused(fmt.Sprintf("%q is not a valid image name", text))
	}
	if ref.Context().Scheme() != "https" && !m.insecure {
		return Refused("only registries with https can be used")
	}
	host := ref.Context().RegistryStr()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return ErrBusy
	}
	who, save := account{user, token}, user != "" || token != ""
	if !save {
		who = m.accounts()[host]
	}
	ctx, stop := context.WithCancel(context.Background())
	m.drop()
	m.stop, m.cancelled = stop, false
	m.job = &Job{Kind: "download", State: "running", Name: short}
	go func() {
		defer stop()
		u, err := m.fetch(ctx, ref, short, who)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.stop = nil
		if err != nil {
			why := explain(err)
			if m.cancelled {
				why = "cancelled"
			}
			m.end(why)
			return
		}
		m.upload = u
		if save {
			all := m.accounts()
			all[host] = who
			store.WriteJSON(m.accountsPath(), all)
		}
		m.end("")
	}()
	return nil
}

// Abort ends a download.
func (m *Manager) Abort() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop == nil {
		return ErrNotFound
	}
	m.cancelled = true
	m.stop()
	return nil
}

func (m *Manager) fetch(ctx context.Context, ref name.Reference, short string, who account) (*Upload, error) {
	auth := authn.Anonymous
	if who != (account{}) {
		auth = &authn.Basic{Username: who.User, Password: who.Token}
	}
	image, err := remote.Image(ref, remote.WithContext(ctx), remote.WithAuth(auth), remote.WithTransport(m.cfg.Transport),
		remote.WithPlatform(v1.Platform{OS: "linux", Architecture: m.cfg.Arch}), remote.WithUserAgent("agent"))
	if err != nil {
		return nil, err
	}
	total, err := tarball.CalculateSize(map[name.Reference]v1.Image{ref: image})
	if err != nil {
		return nil, err
	}
	if m.cfg.Free() < uint64(total)+Reserve {
		return nil, ErrSpace
	}
	tag := ref
	if _, isTag := ref.(name.Tag); !isTag { // an archive has no place for a digest
		if tag, err = name.NewTag(ref.Context().Name() + ":latest"); err != nil {
			return nil, err
		}
	}
	reader, writer := io.Pipe()
	go func() { writer.CloseWithError(tarball.Write(tag, image, writer)) }()
	defer reader.Close()
	return m.receive(&counter{reader, func(n int64) {
		m.mu.Lock()
		m.job.Bytes, m.job.Total = n, total
		m.mu.Unlock()
	}, 0, 0})
}

// counter reports about every megabyte.
type counter struct {
	io.Reader
	tell    func(int64)
	n, told int64
}

func (c *counter) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if c.n += int64(n); c.n-c.told > 1<<20 {
		c.told = c.n
		c.tell(c.n)
	}
	return n, err
}

func explain(err error) string {
	var t *transport.Error
	if errors.As(err, &t) {
		switch t.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "the registry does not allow it. Is the name right, and does it need an account?"
		case http.StatusNotFound:
			return "the registry does not have this image"
		case http.StatusTooManyRequests:
			return "the registry wants a pause. Try again later, or use an account"
		}
	}
	if strings.Contains(err.Error(), "no child with platform") {
		return "there is no build of this image for the processor of this phone"
	}
	return err.Error()
}
