package images

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"agent/internal/runtime"
)

func TestFilesOfAnImageThatIsNotListedCanBeDeleted(t *testing.T) {
	root := t.TempDir()
	fake := runtime.NewFake()
	m, err := New(Setup{Dir: filepath.Join(root, "images"), Data: filepath.Join(root, "udocker"), Runtime: fake,
		Now: nil, Udocker: func() string { return "udocker" }, UsedBy: func(string) []string { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "udocker", "repos", "phone", "0123456789ab")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "layer"), []byte("1234"), 0o600)
	left := m.Orphans()
	if len(left) != 1 || left[0].ID != "0123456789ab" || left[0].Size != 4 {
		t.Fatal(left)
	}
	if err := m.Delete("ffffffffffff"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := m.Delete("../../../etc"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := m.Delete(left[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(fake.Started) != 1 || m.Orphans() != nil {
		t.Fatal("not deleted, or listed while it is", fake.Started)
	}
}
