package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
)

// Native runs scripts as ordinary processes, each in a group of its own.
type Native struct {
	Shell string

	mu    sync.Mutex
	own   map[Handle]bool // started by this agent and not collected yet
	exits map[Handle]int
}

// NewNative uses the given shell to run scripts.
func NewNative(shell string) *Native {
	return &Native{Shell: shell, own: map[Handle]bool{}, exits: map[Handle]int{}}
}

func (n *Native) Start(s Spec) (Handle, error) {
	log, err := os.OpenFile(s.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Handle{}, err
	}
	defer log.Close()
	args := s.Args
	if len(args) == 0 {
		args = []string{n.Shell, "-c", s.Script}
	}
	// The path is complete: exec.LookPath, which Command uses for bare names, is fatal on emulators.
	if !filepath.IsAbs(args[0]) {
		return Handle{}, fmt.Errorf("cannot run %q: the path is not complete", args[0])
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = s.Dir, s.Env, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return Handle{}, err
	}
	// Wait has not been called, so the process id cannot be reused yet, even if the process already ended.
	h := Handle{PID: cmd.Process.Pid}
	h.StartTime, _, _ = stat(h.PID)
	n.mu.Lock()
	n.own[h] = true
	n.mu.Unlock()
	go func() {
		cmd.Wait()
		n.mu.Lock()
		defer n.mu.Unlock()
		n.exits[h] = cmd.ProcessState.ExitCode()
		delete(n.own, h)
	}()
	return h, nil
}

func (n *Native) Signal(h Handle, force bool) error {
	st := n.Status(h)
	if !st.Running && !st.Leftover {
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-h.PID, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("cannot stop process %d: %w", h.PID, err)
	}
	return nil
}

func (n *Native) Status(h Handle) Status {
	if h.PID <= 1 {
		return Status{}
	}
	n.mu.Lock()
	code, exited := n.exits[h]
	own := n.own[h]
	n.mu.Unlock()
	if own {
		return Status{Running: true} // or its exit code will be known in a moment
	}
	start, zombie, err := stat(h.PID)
	if err == nil && start != h.StartTime {
		return Status{} // another process has this id now
	}
	if !exited && err == nil && !zombie {
		return Status{Running: true}
	}
	// While members of the group are alive, the system does not give its id to anything else.
	st := Status{Leftover: groupAlive(h.PID)}
	if exited {
		st.ExitCode = &code
	}
	return st
}

// groupAlive ignores processes that ended and only wait to be collected.
func groupAlive(pgid int) bool {
	if syscall.Kill(-pgid, 0) != nil {
		return false
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		f, err := fields(pid)
		if err == nil && string(f[2]) == strconv.Itoa(pgid) && f[0][0] != 'Z' {
			return true
		}
	}
	return false
}

func stat(pid int) (start uint64, zombie bool, err error) {
	f, err := fields(pid)
	if err != nil {
		return 0, false, err
	}
	start, err = strconv.ParseUint(string(f[19]), 10, 64)
	return start, f[0][0] == 'Z', err
}

// Usage is what the processes of a server need.
type Usage struct {
	Ticks  uint64 // of processor time since they started, 100 per second
	Memory int64
}

// Meter measures all servers at once, by the id of their first process, which is also the id of their session.
func Meter() map[int]Usage {
	out := map[int]Usage{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		f, err := fields(pid)
		if err != nil || len(f) < 22 {
			continue
		}
		session, _ := strconv.Atoi(string(f[3]))
		user, _ := strconv.ParseUint(string(f[11]), 10, 64)
		system, _ := strconv.ParseUint(string(f[12]), 10, 64)
		pages, _ := strconv.ParseInt(string(f[21]), 10, 64)
		u := out[session]
		out[session] = Usage{u.Ticks + user + system, u.Memory + pages*int64(os.Getpagesize())}
	}
	return out
}

// fields returns /proc/<pid>/stat from the state on. The name before it can contain spaces and brackets.
func fields(pid int) ([][]byte, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return nil, err
	}
	f := bytes.Fields(data[bytes.LastIndexByte(data, ')')+1:])
	if len(f) < 20 {
		return nil, errors.New("unexpected process information")
	}
	return f, nil
}
