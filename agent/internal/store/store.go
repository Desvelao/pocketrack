// Package store saves the agent's state so that it survives being killed at any moment.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"agent/internal/runtime"
)

// Unit is what must be remembered about one process of a server.
type Unit struct {
	Installed string          `json:"installed,omitempty"` // what the finished preparation was made from
	Made      bool            `json:"made,omitempty"`      // a preparation has started, so there may be a container
	Process   *runtime.Handle `json:"process,omitempty"`
	Finished  bool            `json:"finished,omitempty"` // it did its work and does not have to run again
	Run       *Run            `json:"run,omitempty"`      // what it was last started with, since the server was started
}

// Run is how a process was started. A new agent goes on with it, whatever the files and images say by then.
type Run struct {
	Script  string        `json:"script,omitempty"`
	Args    []string      `json:"args,omitempty"`
	Dir     string        `json:"dir"`
	Env     []string      `json:"env,omitempty"` // without the environment of the agent
	Image   string        `json:"image,omitempty"`
	ImageID string        `json:"imageId,omitempty"`
	Port    int           `json:"port,omitempty"`
	Path    string        `json:"path,omitempty"`
	Restart string        `json:"restart,omitempty"`
	Retries int           `json:"retries,omitempty"` // limit of "on-failure"
	Stop    time.Duration `json:"stop"`
	Needs   []Dependency  `json:"needs,omitempty"`
	Check   []string      `json:"check,omitempty"` // the arguments of its health check
	Timeout time.Duration `json:"timeout,omitempty"`
	UDP     bool          `json:"udp,omitempty"` // Port is one of UDP
}

// Dependency is another service that has to be ready first.
type Dependency struct {
	Service   string `json:"service"`
	Healthy   bool   `json:"healthy,omitempty"`
	Completed bool   `json:"completed,omitempty"`
	Required  bool   `json:"required,omitempty"`
}

// Running is what a new agent must know about a server whose processes live on.
type Running struct {
	Main    string   `json:"main"`
	Port    int      `json:"port,omitempty"`
	Ports   []int    `json:"ports,omitempty"`
	UDP     bool     `json:"udp,omitempty"` // devices reach Port over UDP
	UDPs    []int    `json:"udpPorts,omitempty"`
	Join    string   `json:"join,omitempty"`
	TLS     string   `json:"tls,omitempty"`
	Private []int    `json:"private,omitempty"`
	Secrets []string `json:"secrets,omitempty"` // to hide them in the logs
}

// HasContainer says whether there may be a container to delete. A state from before Made only has Installed.
func (u Unit) HasContainer() bool { return u.Made || u.Installed != "" }

// Project is what must be remembered about a server.
type Project struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind,omitempty"` // empty for native servers, or Compose
	Key      string          `json:"key,omitempty"`  // makes the names of its containers unique
	Name     string          `json:"name,omitempty"` // of a Compose project; a manifest has its own
	Manifest string          `json:"manifest,omitempty"`
	Wanted   bool            `json:"wanted"`          // the user wants it running
	Again    bool            `json:"again,omitempty"` // it starts again as soon as it has ended
	Units    map[string]Unit `json:"units,omitempty"`
	Source   *Source         `json:"source,omitempty"`
	Running  *Running        `json:"running,omitempty"` // from the last start
	// Swap says how far a replacement of the folder got, to recover one that was interrupted: Replacing or Replaced.
	Swap string `json:"swap,omitempty"`
}

const (
	Replacing = "replacing" // the folder ".old" still is the one of this server
	Replaced  = "replaced"  // the new folder is in place, ".old" is to be deleted
)

// Source is a Git repository that a project comes from.
type Source struct {
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// Compose is the kind of projects whose definition is in files of their folder.
const Compose = "compose"

// Main is the name of the only unit of a native server.
const Main = "server"

// State is everything that the supervisor remembers.
type State struct {
	Projects []Project
	// Containers of removed projects that still have to be deleted.
	Garbage []string
}

type file struct {
	Version  int       `json:"version"`
	Projects []Project `json:"projects"`
	Garbage  []string  `json:"garbage,omitempty"`
}

// first is how version 1 kept the only process of a server.
type first struct {
	Projects []Unit `json:"projects"`
}

// Store reads and writes one JSON file.
type Store struct{ Path string }

// Load returns the saved state, or an empty one if nothing was saved yet.
func (s Store) Load() (State, error) {
	var f file
	found, err := ReadJSON(s.Path, &f)
	if err != nil || !found {
		return State{}, err
	}
	if f.Version > 2 {
		return State{}, fmt.Errorf("version %d of the state is newer than this agent", f.Version)
	}
	if f.Version < 2 {
		var old first
		if _, err := ReadJSON(s.Path, &old); err != nil {
			return State{}, err
		}
		for i, u := range old.Projects {
			f.Projects[i].Units = map[string]Unit{Main: u}
		}
	}
	return State{f.Projects, f.Garbage}, nil
}

// Save replaces the file in one step: a reader sees the old state or the new one, never half of it.
func (s Store) Save(state State) error {
	return WriteJSON(s.Path, file{2, state.Projects, state.Garbage})
}

// ReadJSON reports whether the file exists.
func ReadJSON(path string, to any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(data, to)
}

// WriteJSON writes a private file atomically.
func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, data, 0o600)
}

// WriteFile writes a file atomically.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
