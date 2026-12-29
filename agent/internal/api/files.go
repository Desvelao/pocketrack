package api

import (
	"context"
	"encoding/base64"
	"io"
	"log"
	"net/http"
	"time"

	"agent/internal/backup"
	"agent/internal/git"
	"agent/internal/images"
	"agent/internal/supervisor"
)

func fileRoutes(mux *http.ServeMux, m *backup.Manager) {
	send := func(w http.ResponseWriter, file *backup.Writer, err error) {
		if err != nil {
			fail(w, err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file.Name+`"`)
		if err := file.Write(&slow{w, http.NewResponseController(w)}); err != nil {
			log.Printf("cannot write %s: %v", file.Name, err)
			panic(http.ErrAbortHandler) // the only way to say that the file is not complete
		}
	}
	mux.HandleFunc("POST /v1/projects/{id}/backup", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Password string `json:"password"`
		}
		if !decode(w, r, &in) {
			return
		}
		http.NewResponseController(w).SetWriteDeadline(time.Time{})
		ctx, done := context.WithTimeout(r.Context(), 90*time.Second) // a service may take a minute to stop
		defer done()
		file, err := m.Backup(ctx, r.PathValue("id"), in.Password)
		send(w, file, err)
	})
	mux.HandleFunc("GET /v1/projects/{id}/backup/contents", func(w http.ResponseWriter, r *http.Request) {
		gaps, err := m.Gaps(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, gaps)
	})
	mux.HandleFunc("GET /v1/projects/{id}/bundle/contents", func(w http.ResponseWriter, r *http.Request) {
		patiently(w)
		c, err := m.Look(r.PathValue("id"))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, c)
	})
	mux.HandleFunc("GET /v1/projects/{id}/bundle", func(w http.ResponseWriter, r *http.Request) {
		file, err := m.Bundle(r.PathValue("id"))
		send(w, file, err)
	})
	mux.HandleFunc("POST /v1/restore", func(w http.ResponseWriter, r *http.Request) {
		password, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Password"))
		o, err := m.Receive(long(w, r), string(password))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, o)
	})
	mux.HandleFunc("POST /v1/restore/{token}/confirm", func(w http.ResponseWriter, r *http.Request) {
		var d backup.Decision
		if decode(w, r, &d) {
			patiently(w) // a replaced server is deleted first
			info, err := m.Confirm(r.PathValue("token"), d)
			result(w, 201, info, err)
		}
	})
	mux.HandleFunc("DELETE /v1/restore/{token}", func(w http.ResponseWriter, r *http.Request) { done(w, m.Drop(r.PathValue("token"))) })
}

// patiently gives an answer that reads or deletes many files more time than the server does.
func patiently(w http.ResponseWriter) {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
}

// slow lets an answer go on as long as somebody reads it.
type slow struct {
	io.Writer
	c *http.ResponseController
}

func (s *slow) Write(b []byte) (int, error) {
	s.c.SetWriteDeadline(time.Now().Add(quiet))
	return s.Writer.Write(b)
}

func gitRoutes(mux *http.ServeMux, m *git.Manager) {
	job := func(w http.ResponseWriter, err error) {
		var j git.Job
		if err == nil {
			j, err = m.Job()
		}
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, j)
	}
	mux.HandleFunc("GET /v1/git", func(w http.ResponseWriter, r *http.Request) { job(w, nil) })
	mux.HandleFunc("POST /v1/git", func(w http.ResponseWriter, r *http.Request) {
		var in git.Request
		if decode(w, r, &in) {
			job(w, m.Add(in))
		}
	})
	mux.HandleFunc("DELETE /v1/git", func(w http.ResponseWriter, r *http.Request) { job(w, m.Cancel()) })
	mux.HandleFunc("POST /v1/projects/{id}/update", func(w http.ResponseWriter, r *http.Request) { job(w, m.Update(r.PathValue("id"))) })
}

// Storage is what the servers of this phone need, and what can go.
type Storage struct {
	Servers    []supervisor.Space    `json:"servers"`
	Images     []images.Image        `json:"images"` // that no server uses
	Containers []supervisor.Leftover `json:"containers"`
}

func storageRoutes(mux *http.ServeMux, p Parts) {
	mux.HandleFunc("GET /v1/storage", func(w http.ResponseWriter, r *http.Request) {
		patiently(w)
		servers, left := p.Servers.Space()
		out := Storage{servers, []images.Image{}, left}
		for _, i := range p.Images.View().Images {
			if len(i.UsedBy) == 0 {
				out.Images = append(out.Images, i)
			}
		}
		out.Images = append(out.Images, p.Images.Orphans()...)
		reply(w, 200, out)
	})
	// Only what the user has seen is deleted, and only if it is still not needed.
	mux.HandleFunc("POST /v1/storage/cleanup", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Images     []string `json:"images"`
			Containers []string `json:"containers"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := p.Images.Delete(in.Images...); err != nil {
			fail(w, err)
			return
		}
		done(w, p.Servers.Discard(in.Containers))
	})
}
