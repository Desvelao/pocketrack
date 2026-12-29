package supervisor

import (
	"context"
	"crypto/rand"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"agent/internal/manifest"
	"agent/internal/store"
)

// Space is what a server keeps in the storage.
type Space struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Containers int64  `json:"containers"`
	Files      int64  `json:"files"` // volumes, settings and everything else that is lost if the server is removed
	Logs       int64  `json:"logs"`
}

// Leftover is a container or distribution that belongs to no server.
type Leftover struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// SourceFile remembers where the files of a project from Git come from.
const SourceFile = ".source.json"

// containerName is how Supervisor.container makes names. Others were made by the user, who may still need them.
var containerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*-[a-z2-7]{8}-[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func size(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// Space measures every server and finds containers and distributions that nobody needs. It takes a while, so it does not hold the lock.
func (s *Supervisor) Space() ([]Space, []Leftover) {
	folder := filepath.Join(s.cfg.Data, "containers")
	of := func(name string) int64 {
		// The name is a link to the real folder.
		dir, err := filepath.EvalSymlinks(filepath.Join(folder, name))
		if err != nil {
			return 0
		}
		return size(dir)
	}
	known, distros := map[string][]string{}, map[string]string{}
	servers := []Space{}
	s.mu.Lock()
	for _, srv := range s.sorted() {
		servers = append(servers, Space{ID: srv.saved.ID, Name: srv.name})
		if srv.saved.Kind == store.Compose {
			known[srv.saved.ID] = s.containerNames(srv)
		} else if srv.runtime == manifest.Distro {
			distros[srv.saved.ID] = filepath.Join(s.cfg.Distros, distroName(srv.saved.ID))
		}
	}
	s.mu.Unlock()
	for i := range servers {
		at := &servers[i]
		for _, name := range known[at.ID] {
			at.Containers += of(name)
		}
		if dir := distros[at.ID]; dir != "" {
			at.Containers = size(dir)
		}
		at.Logs = size(filepath.Join(s.dir(at.ID), "logs"))
		at.Files = size(s.dir(at.ID)) - at.Logs
	}
	left := []Leftover{}
	containers, orphans := s.leftovers()
	for _, name := range containers {
		left = append(left, Leftover{name, of(name)})
	}
	for _, name := range orphans {
		left = append(left, Leftover{name, size(filepath.Join(s.cfg.Distros, name))})
	}
	return servers, left
}

func (s *Supervisor) containerNames(srv *server) []string {
	var out []string
	for name := range srv.saved.Units {
		out = append(out, s.container(srv, name))
	}
	for _, u := range srv.units {
		if name := s.container(srv, u.name); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// leftovers returns the containers and the distributions that no server has.
func (s *Supervisor) leftovers() (containers, distros []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var used []string
	for _, srv := range s.servers {
		switch {
		case srv.saved.Kind == store.Compose:
			used = append(used, s.containerNames(srv)...)
		case srv.runtime == manifest.Distro || srv.broken != "": // what an unreadable manifest needs is not known
			used = append(used, distroName(srv.saved.ID))
		}
	}
	free := func(name, garbage string) bool {
		return !slices.Contains(used, name) && !slices.Contains(s.garbage, garbage)
	}
	entries, _ := os.ReadDir(filepath.Join(s.cfg.Data, "containers"))
	for _, e := range entries { // names are links to folders
		if n := e.Name(); e.Type()&fs.ModeSymlink != 0 && containerName.MatchString(n) && free(n, n) {
			containers = append(containers, n)
		}
	}
	entries, _ = os.ReadDir(s.cfg.Distros)
	for _, e := range entries {
		n := e.Name()
		if id, ok := strings.CutPrefix(n, distroName("")); ok && e.IsDir() && manifest.ID.MatchString(id) && free(n, distroGarbage+n) {
			distros = append(distros, n)
		}
	}
	return containers, distros
}

// Discard deletes leftover containers and distributions. Names of others are ignored.
func (s *Supervisor) Discard(names []string) error {
	containers, distros := s.leftovers()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range names {
		switch {
		case slices.Contains(containers, n):
			s.garbage = append(s.garbage, n)
		case slices.Contains(distros, n):
			s.garbage = append(s.garbage, distroGarbage+n)
		}
	}
	// Logs that were moved away because they were too large.
	for id := range s.servers {
		old, _ := filepath.Glob(filepath.Join(s.dir(id), "logs", "*.log.1"))
		for _, path := range old {
			os.Remove(path)
		}
	}
	return s.save()
}

// Hold stops a server and keeps it stopped until release is called. Then it starts again if it ran before, also after
// the agent was killed meanwhile.
func (s *Supervisor) Hold(ctx context.Context, id string) (release func(), err error) {
	s.mu.Lock()
	srv, ok := s.servers[id]
	switch {
	case !ok:
		err = ErrNotFound
	case srv.held:
		err = ErrHeld
	case srv.broken != "":
		err = blocked("syntax", "%s", srv.broken)
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	again := srv.saved.Wanted || srv.saved.Again
	srv.held = true
	if !idle(srv) || srv.saved.Wanted {
		s.halt(srv)
	}
	srv.saved.Again = again
	err = s.save()
	s.mu.Unlock()
	release = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		srv.held = false // Tick starts it
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for err == nil {
		s.mu.Lock()
		ready := idle(srv)
		s.mu.Unlock()
		if ready {
			return release, nil
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-tick.C:
		}
	}
	release()
	return nil, err
}

// Saved returns what is remembered about a server, and its folder.
func (s *Supervisor) Saved(id string) (store.Project, string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return store.Project{}, "", nil, ErrNotFound
	}
	if idle(srv) {
		s.refresh(srv)
	}
	p := srv.saved
	p.Name = srv.name
	return p, s.dir(id), slices.Clone(srv.secrets), nil
}

// Refs returns the names of the images that a Compose project needs.
func (s *Supervisor) Refs(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{} // never null in an answer
	if srv, ok := s.servers[id]; ok {
		for _, u := range srv.units {
			if u.image != "" && !slices.Contains(out, u.image) {
				out = append(out, u.image)
			}
		}
	}
	return out
}

// Adopt makes a server from a folder that has all of its files. The folder is moved. With replace it takes the place of
// a stopped server, whose files are deleted only when the new ones are there. move does what else has to change places,
// and can still say no. It returns how to change them back.
func (s *Supervisor) Adopt(p store.Project, from string, replace bool, move func() (undo func(), err error)) (Info, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.servers[p.ID]
	switch {
	case exists && !replace:
		return Info{}, ErrExists
	case exists && old.held:
		return Info{}, ErrHeld
	case exists && !idle(old):
		return Info{}, ErrBusy
	}
	p.Wanted, p.Again, p.Units, p.Swap = false, false, nil, ""
	if p.Kind == store.Compose {
		p.Key = newKey()
	}
	srv, dir, aside := &server{saved: p}, s.dir(p.ID), s.dir(p.ID)+".old"
	// An interrupted attempt. The server itself is in its place, or New has put it back.
	if err := removeAll(aside); err != nil {
		return Info{}, err
	}
	if err := os.Rename(dir, aside); err != nil && !os.IsNotExist(err) {
		return Info{}, err
	}
	if exists {
		// Saved first: an agent that is killed before the end has to know that the old folder still counts.
		p.Swap, srv.saved.Swap = store.Replaced, store.Replaced
		old.saved.Swap = store.Replacing
		if err := s.save(); err != nil {
			old.saved.Swap = ""
			return Info{}, err
		}
	}
	garbage := s.garbage
	undo := func() {}
	back := func() {
		undo()
		os.Rename(dir, from)
		os.Rename(aside, dir)
		s.garbage = garbage
		if delete(s.servers, p.ID); exists {
			s.servers[p.ID] = old
			// Only when it is back. Otherwise the next agent has to do that.
			if _, err := os.Stat(aside); os.IsNotExist(err) {
				old.saved.Swap = ""
				s.save()
			}
		}
	}
	err := os.Rename(from, dir)
	if err == nil {
		err = os.MkdirAll(filepath.Join(dir, "logs"), 0o700)
	}
	if err == nil {
		if exists {
			s.discard(old)
		}
		s.refresh(srv)
		s.servers[p.ID] = srv
		if move != nil {
			var change func()
			if change, err = move(); err == nil {
				undo = change
			}
		}
	}
	if err == nil {
		err = s.save()
	}
	if err != nil {
		back()
		return Info{}, err
	}
	s.remove(aside)
	return s.info(srv, true), nil
}

// recoverOld finishes or takes back a replacement of a folder that was interrupted. What has to be deleted is made
// trash, which sweep removes.
func recoverOld(root string, saved []store.Project) {
	for i, p := range saved {
		dir := filepath.Join(root, p.ID)
		old := dir + ".old"
		trash := filepath.Join(root, trashPrefix+p.ID+"."+newKey())
		saved[i].Swap = ""
		if _, err := os.Stat(old); err != nil {
			continue
		}
		_, err := os.Stat(dir)
		switch {
		case err != nil:
			err = os.Rename(old, dir)
		case p.Swap == store.Replaced:
			err = os.Rename(old, trash)
		case p.Swap == store.Replacing: // the new folder is in place, but nothing knows about it
			if err = os.Rename(dir, trash); err == nil {
				err = os.Rename(old, dir)
			}
		}
		if err != nil {
			log.Printf("cannot recover %s: %v", dir, err)
			saved[i].Swap = p.Swap // the next agent tries again
		}
	}
}

// discard marks the containers of a server for deletion.
func (s *Supervisor) discard(srv *server) {
	s.garbage = slices.Clone(s.garbage)
	for name, u := range srv.saved.Units {
		switch {
		case !u.HasContainer():
		case srv.saved.Kind == store.Compose:
			s.garbage = append(s.garbage, s.container(srv, name))
		case srv.runtime == manifest.Distro:
			s.garbage = append(s.garbage, distroGarbage+distroName(srv.saved.ID))
		}
	}
}

// Exists says whether a server has this id.
func (s *Supervisor) Exists(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.servers[id]
	return ok
}

func newKey() string { return strings.ToLower(rand.Text())[:8] }

// Change lets a newer version of the source write its files. A server that runs notices them at its next start.
func (s *Supervisor) Change(id string, from *store.Source, write func(dir string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.servers[id]
	if !ok {
		return ErrNotFound
	}
	if srv.held {
		return ErrHeld
	}
	if err := write(s.dir(id)); err != nil {
		return err
	}
	srv.saved.Source = from
	return s.save()
}
