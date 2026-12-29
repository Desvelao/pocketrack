package logs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	if got, err := Tail(path, 100, nil); got != "" || err != nil {
		t.Fatalf("missing log: %q %v", got, err)
	}
	os.WriteFile(path, []byte("first line\npassword is hunter22\nlast\n"), 0o600)
	if got, _ := Tail(path, 100, []string{"hunter22"}); got != "first line\npassword is [hidden]\nlast\n" {
		t.Fatalf("got %q", got)
	}
	if got, _ := Tail(path, 12, []string{"hunter22"}); got != "last\n" {
		t.Fatalf("a cut line should be dropped, got %q", got)
	}
}

func TestRotateKeepsAppending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	f, _ := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	defer f.Close()
	f.WriteString("0123456789")
	if err := Rotate(path, 5); err != nil {
		t.Fatal(err)
	}
	f.WriteString("new")
	now, _ := os.ReadFile(path)
	old, _ := os.ReadFile(path + ".1")
	if string(now) != "new" || string(old) != "0123456789" {
		t.Fatalf("got %q and %q", now, old)
	}
}

func TestRotateOnAFullStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	os.WriteFile(path, []byte("0123456789"), 0o600)
	if err := os.Symlink("/dev/full", path+".1"); err != nil { // every write to it fails for lack of space
		t.Fatal(err)
	}
	if err := Rotate(path, 5); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatal(info, err)
	}
	if _, err := os.Lstat(path + ".1"); err == nil {
		t.Fatal("the part of a copy must be gone")
	}
}
