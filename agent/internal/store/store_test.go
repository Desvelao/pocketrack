package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"agent/internal/runtime"
)

func TestRoundTrip(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "state.json")}
	if got, err := s.Load(); err != nil || got.Projects != nil {
		t.Fatalf("a missing file should be empty: %v %v", got, err)
	}
	want := State{[]Project{{ID: "a", Manifest: "id: a", Wanted: true,
		Units: map[string]Unit{Main: {Installed: "x", Process: &runtime.Handle{PID: 5, StartTime: 9}}}}}, []string{"old"}}
	for range 2 {
		if err := s.Save(want); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
	if info, _ := os.Stat(s.Path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path), ".tmp-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestDamagedFileIsAnError(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "state.json")}
	os.WriteFile(s.Path, []byte("{"), 0o600)
	if _, err := s.Load(); err == nil {
		t.Fatal("expected an error, not a silent loss of every project")
	}
}

func TestReadsVersion1(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "state.json")}
	os.WriteFile(s.Path, []byte(`{"version":1,"projects":[
		{"id":"a","manifest":"id: a","wanted":true,"installed":"h","process":{"pid":5,"startTime":9}},
		{"id":"b","manifest":"id: b","wanted":false}]}`), 0o600)
	got, err := s.Load()
	if err != nil || len(got.Projects) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	a := got.Projects[0]
	if u := a.Units[Main]; !a.Wanted || a.Manifest != "id: a" || u.Installed != "h" || u.Process == nil || u.Process.PID != 5 {
		t.Fatalf("got %+v", a)
	}
	if got.Projects[1].Units[Main].Process != nil {
		t.Fatal("b does not run")
	}
}

func TestNewerVersionIsAnError(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "state.json")}
	os.WriteFile(s.Path, []byte(`{"version":3,"projects":[]}`), 0o600)
	if _, err := s.Load(); err == nil {
		t.Fatal("an older agent must not overwrite a newer state")
	}
}
