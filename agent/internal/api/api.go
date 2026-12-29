// Package api is the HTTP interface that the Android app uses.
package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agent/internal/backup"
	"agent/internal/certs"
	"agent/internal/git"
	"agent/internal/images"
	"agent/internal/manifest"
	"agent/internal/supervisor"
)

const (
	maxBody    = 256 << 10
	defaultLog = 64 << 10
	maxLog     = 1 << 20
	maxUpload  = 16 << 30
	quiet      = time.Minute // an upload that sends nothing for so long is given up
)

// Parts are the packages behind the API.
type Parts struct {
	Servers *supervisor.Supervisor
	Images  *images.Manager
	CA      *certs.Authority
	Backup  *backup.Manager
	Git     *git.Manager
	Status  func() Status
}

// Status describes the agent and the phone.
type Status struct {
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	DiskFree      uint64 `json:"diskFree"`
	DiskTotal     uint64 `json:"diskTotal"`
	Udocker       bool   `json:"udocker"`
}

type problem struct {
	Error  string           `json:"error"`
	Issues []manifest.Issue `json:"issues,omitempty"`
}

// New returns the API. Every request needs the token, unknown addresses too.
func New(p Parts, token string) http.Handler {
	s, status := p.Servers, p.Status
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, status()) })
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, s.List()) })
	mux.HandleFunc("POST /v1/projects", func(w http.ResponseWriter, r *http.Request) {
		if text, ok := body(w, r); ok {
			info, err := s.Create(text)
			result(w, 201, info, err)
		}
	})
	mux.HandleFunc("GET /v1/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Get(r.PathValue("id"))
		result(w, 200, info, err)
	})
	mux.HandleFunc("PUT /v1/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		if text, ok := body(w, r); ok {
			info, err := s.Update(r.PathValue("id"), text)
			result(w, 200, info, err)
		}
	})
	mux.HandleFunc("DELETE /v1/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Delete(r.PathValue("id")); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/projects/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Start(r.PathValue("id"))
		result(w, 200, info, err)
	})
	mux.HandleFunc("POST /v1/projects/{id}/restart", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Restart(r.PathValue("id"))
		result(w, 200, info, err)
	})
	mux.HandleFunc("POST /v1/projects/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Stop(r.PathValue("id"))
		result(w, 200, info, err)
	})
	mux.HandleFunc("GET /v1/projects/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		size := int64(defaultLog)
		if q := r.URL.Query().Get("bytes"); q != "" {
			n, err := strconv.ParseInt(q, 10, 64)
			if err != nil || n < 1 || n > maxLog {
				reply(w, 400, problem{Error: "bytes must be between 1 and " + strconv.Itoa(maxLog)})
				return
			}
			size = n
		}
		text, err := s.Logs(r.PathValue("id"), r.URL.Query().Get("service"), size)
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, text)
	})

	composeRoutes(mux, s)
	imageRoutes(mux, p.Images)
	fileRoutes(mux, p.Backup)
	gitRoutes(mux, p.Git)
	storageRoutes(mux, p)
	pushing := &code{now: time.Now}
	mux.HandleFunc("POST /v1/push-code", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, pushing.make()) })
	mux.HandleFunc("DELETE /v1/push-code", func(w http.ResponseWriter, r *http.Request) {
		pushing.end()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /v1/host-address", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address string `json:"address"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Address != "" && !certs.Private(in.Address) {
			reply(w, 422, problem{Error: "this is not an address of a private network"})
			return
		}
		done(w, s.SetAddress(in.Address))
	})
	mux.HandleFunc("GET /v1/ca", func(w http.ResponseWriter, r *http.Request) {
		text, err := p.CA.PEM()
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Write(text)
	})

	want := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if text, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer push-"); ok {
			pushing.serve(w, r, text, p.Images)
			return
		}
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			reply(w, 401, problem{Error: "wrong or missing token"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func composeRoutes(mux *http.ServeMux, s *supervisor.Supervisor) {
	draft := func(code int, call func(supervisor.Draft) (supervisor.Info, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var d supervisor.Draft
			if decode(w, r, &d) {
				info, err := call(d)
				result(w, code, info, err)
			}
		}
	}
	mux.HandleFunc("POST /v1/compose/check", draft(200, s.Check))
	mux.HandleFunc("POST /v1/compose", draft(201, s.CreateCompose))
	mux.HandleFunc("GET /v1/projects/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		names, err := s.Files(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, names)
	})
	mux.HandleFunc("GET /v1/projects/{id}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		text, err := s.ReadFile(r.PathValue("id"), r.PathValue("path"))
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, text)
	})
	mux.HandleFunc("PUT /v1/projects/{id}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		if text, ok := body(w, r); ok {
			done(w, s.WriteFile(r.PathValue("id"), r.PathValue("path"), text))
		}
	})
	mux.HandleFunc("DELETE /v1/projects/{id}/files/{path...}", func(w http.ResponseWriter, r *http.Request) {
		done(w, s.DeleteFile(r.PathValue("id"), r.PathValue("path")))
	})
	mux.HandleFunc("GET /v1/projects/{id}/exposed", func(w http.ResponseWriter, r *http.Request) {
		ports, err := s.Exposed(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, ports)
	})
}

func imageRoutes(mux *http.ServeMux, m *images.Manager) {
	view := func(w http.ResponseWriter, err error) {
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, m.View())
	}
	mux.HandleFunc("GET /v1/images", func(w http.ResponseWriter, r *http.Request) { view(w, nil) })
	mux.HandleFunc("POST /v1/images/setup", func(w http.ResponseWriter, r *http.Request) { view(w, m.Install()) })
	mux.HandleFunc("DELETE /v1/images/job", func(w http.ResponseWriter, r *http.Request) { view(w, m.Dismiss()) })
	mux.HandleFunc("DELETE /v1/images/{id}", func(w http.ResponseWriter, r *http.Request) { view(w, m.Delete(r.PathValue("id"))) })
	mux.HandleFunc("DELETE /v1/images/uploads/{id}", func(w http.ResponseWriter, r *http.Request) { view(w, m.Cancel(r.PathValue("id"))) })
	mux.HandleFunc("POST /v1/images/uploads/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Images []images.Choice `json:"images"`
		}
		if decode(w, r, &in) {
			view(w, m.Confirm(r.PathValue("id"), in.Images))
		}
	})
	mux.HandleFunc("POST /v1/images/uploads", func(w http.ResponseWriter, r *http.Request) {
		_, err := m.Receive(long(w, r))
		view(w, err)
	})
	mux.HandleFunc("POST /v1/images/{id}/restore", func(w http.ResponseWriter, r *http.Request) { view(w, m.Restore(r.PathValue("id"))) })
	mux.HandleFunc("POST /v1/images/download", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name  string `json:"name"`
			User  string `json:"user"`
			Token string `json:"token"`
		}
		if decode(w, r, &in) {
			view(w, m.Download(in.Name, in.User, in.Token))
		}
	})
	mux.HandleFunc("DELETE /v1/images/download", func(w http.ResponseWriter, r *http.Request) { view(w, m.Abort()) })
	mux.HandleFunc("DELETE /v1/registries/{host}", func(w http.ResponseWriter, r *http.Request) { view(w, m.Forget(r.PathValue("host"))) })
}

// long lets a request with a large file go on. The usual limits of the server are for small ones.
func long(w http.ResponseWriter, r *http.Request) io.Reader {
	c := http.NewResponseController(w)
	c.SetWriteDeadline(time.Time{})
	return &patient{http.MaxBytesReader(w, r.Body, maxUpload), c}
}

// patient lets a request go on as long as something arrives.
type patient struct {
	io.Reader
	c *http.ResponseController
}

func (p *patient) Read(b []byte) (int, error) {
	p.c.SetReadDeadline(time.Now().Add(quiet))
	return p.Reader.Read(b)
}

func decode(w http.ResponseWriter, r *http.Request, to any) bool {
	text, ok := body(w, r)
	if ok && json.Unmarshal([]byte(text), to) != nil {
		reply(w, 400, problem{Error: "the request cannot be read"})
		return false
	}
	return ok
}

func done(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func body(w http.ResponseWriter, r *http.Request) (string, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		reply(w, 413, problem{Error: "the text is too large"})
		return "", false
	}
	return string(data), true
}

func result(w http.ResponseWriter, code int, info supervisor.Info, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, code, info)
}

func fail(w http.ResponseWriter, err error) {
	var invalid supervisor.Invalid
	var refused images.Refused
	var file backup.Refused
	var repo git.Refused
	switch {
	case errors.Is(err, backup.ErrPassword):
		reply(w, 403, problem{Error: err.Error()})
	case errors.As(err, &file), errors.As(err, &repo):
		reply(w, 422, problem{Error: err.Error()})
	case errors.Is(err, backup.ErrNotFound), errors.Is(err, git.ErrNotFound):
		reply(w, 404, problem{Error: err.Error()})
	case errors.Is(err, backup.ErrBusy), errors.Is(err, git.ErrBusy), errors.Is(err, supervisor.ErrHeld):
		reply(w, 409, problem{Error: err.Error()})
	case errors.As(err, &refused), errors.Is(err, images.ErrSpace), errors.Is(err, images.ErrSetup), errors.Is(err, supervisor.ErrKind), errors.Is(err, supervisor.ErrMainFile):
		reply(w, 422, problem{Error: err.Error()})
	case errors.Is(err, images.ErrNotFound), errors.Is(err, supervisor.ErrFile):
		reply(w, 404, problem{Error: err.Error()})
	case errors.Is(err, images.ErrBusy):
		reply(w, 409, problem{Error: err.Error()})
	case errors.As(err, &invalid):
		reply(w, 422, problem{err.Error(), invalid.Issues})
	case errors.Is(err, supervisor.ErrNotFound):
		reply(w, 404, problem{Error: err.Error()})
	case errors.Is(err, supervisor.ErrExists), errors.Is(err, supervisor.ErrBusy):
		reply(w, 409, problem{Error: err.Error()})
	default:
		reply(w, 500, problem{Error: err.Error()})
	}
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
