package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func start(t *testing.T, n *Native, script string) (Handle, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "log")
	h, err := n.Start(Spec{Script: script, Dir: t.TempDir(), LogPath: log, Env: append(os.Environ(), "WORD=hello")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.Signal(h, true) })
	return h, log
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func TestExitCodeAndLog(t *testing.T) {
	n := NewNative("/bin/sh")
	h, log := start(t, n, "echo $WORD; exit 3")
	waitFor(t, "exit", func() bool { st := n.Status(h); return st.ExitCode != nil && *st.ExitCode == 3 && !st.Running })
	if data, _ := os.ReadFile(log); string(data) != "hello\n" {
		t.Fatalf("log %q", data)
	}
}

func TestSignalReachesChildren(t *testing.T) {
	n := NewNative("/bin/sh")
	h, _ := start(t, n, "sleep 60 & sleep 60")
	if !n.Status(h).Running {
		t.Fatal("should be running")
	}
	n.Signal(h, false)
	waitFor(t, "whole group ended", func() bool { st := n.Status(h); return !st.Running && !st.Leftover })
}

func TestLeftoverChildrenAreSeenAndForced(t *testing.T) {
	n := NewNative("/bin/sh")
	h, _ := start(t, n, "(trap '' TERM; sleep 60) & sleep 0.1; exit 1")
	waitFor(t, "leftover", func() bool { st := n.Status(h); return !st.Running && st.Leftover })
	n.Signal(h, true)
	waitFor(t, "forced", func() bool { return !n.Status(h).Leftover })
}

func TestAnotherAgentRecognisesTheProcess(t *testing.T) {
	h, _ := start(t, NewNative("/bin/sh"), "sleep 60")
	later := NewNative("/bin/sh")
	if !later.Status(h).Running {
		t.Fatal("should be adopted")
	}
	reused := h
	reused.StartTime++
	if later.Status(reused).Running {
		t.Fatal("a reused process id must not count")
	}
	if err := later.Signal(reused, true); err != nil || !later.Status(h).Running {
		t.Fatal("a stranger must not be stopped")
	}
}

func TestTheEndAlwaysHasAnExitCode(t *testing.T) {
	n := NewNative("/bin/sh")
	log := filepath.Join(t.TempDir(), "log")
	for range 200 {
		h, err := n.Start(Spec{Script: "exit 3", LogPath: log})
		if err != nil {
			t.Fatal(err)
		}
		st := n.Status(h)
		for st.Running {
			st = n.Status(h)
		}
		if st.ExitCode == nil || *st.ExitCode != 3 {
			t.Fatalf("%+v", st)
		}
	}
}
