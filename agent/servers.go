package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"agent/internal/supervisor"
)

//go:embed manage.sh
var manageScript []byte

// writeManage puts the script for the user next to the agent. A new file replaces the old one, which may be running.
func writeManage(root string) error {
	path := filepath.Join(root, "manage.sh")
	if err := os.WriteFile(path+".new", manageScript, 0o700); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// stopServers stops every server of the agent in root and waits for it. Servers outlive their agent, so one is started
// for this if none runs.
func stopServers(root, address string, wait time.Duration) error {
	if _, err := os.Stat(filepath.Join(root, "agent", "state.json")); errors.Is(err, os.ErrNotExist) {
		return nil // it never had a server
	}
	started := false
	deadline := time.Now().Add(wait)
	for {
		var servers []supervisor.Info
		err := call(root, address, "GET", "/v1/projects", &servers)
		if err == nil {
			busy := slices.DeleteFunc(servers, func(s supervisor.Info) bool {
				return slices.Contains([]supervisor.State{supervisor.Stopped, supervisor.Failed, supervisor.Done}, s.State)
			})
			if len(busy) == 0 {
				return nil
			}
			for _, s := range busy {
				if s.State != supervisor.Stopping {
					// A refusal, such as during a backup, is tried again until the time is over.
					err = call(root, address, "POST", "/v1/projects/"+s.ID+"/stop", nil)
				}
			}
		} else if !started {
			started = true
			if startErr := startAgent(root); startErr != nil {
				return startErr
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the servers did not stop: %w", errors.Join(err, errors.New("time is over")))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// startAgent starts the agent of root in a session of its own. It does nothing if one runs: the new one gives up.
func startAgent(root string) error {
	log, err := os.OpenFile(filepath.Join(root, "agent", "agent.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(filepath.Join(root, "agent", "agent"), "serve")
	cmd.Stdout, cmd.Stderr, cmd.SysProcAttr = log, log, &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
