package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSuccessorThreadRecord(t *testing.T) {
	dir := t.TempDir()
	if s, err := LoadSuccessorThread(dir); s != nil || err != nil {
		t.Fatalf("absent: %v %v", s, err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := SaveSuccessorThread(dir, SuccessorThread{Thread: "thr_successor", By: "person", DeclaredAt: at}); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSuccessorThread(dir)
	if err != nil || s.Thread != "thr_successor" || s.By != "person" || !s.DeclaredAt.Equal(at) || s.Version != 1 {
		t.Fatalf("round trip: %+v %v", s, err)
	}
	if err := SaveSuccessorThread(dir, SuccessorThread{Thread: "not a thread", By: "person", DeclaredAt: at}); err == nil {
		t.Fatal("a non-thread ID was saved")
	}
	for _, bad := range []string{`{`, `{"version":2,"thread":"thr_x","by":"person","declaredAt":"2026-01-01T00:00:00Z"}`, `{"version":1,"thread":"x","by":"person","declaredAt":"2026-01-01T00:00:00Z"}`, `{"version":1,"thread":"thr_x","declaredAt":"2026-01-01T00:00:00Z"}`} {
		os.WriteFile(filepath.Join(dir, SuccessorThreadFileName), []byte(bad), 0o600)
		if s, err := LoadSuccessorThread(dir); s != nil || err != ErrSuccessorThreadUnreadable {
			t.Fatalf("%s: %v %v", bad, s, err)
		}
	}
	if err := ClearSuccessorThread(dir); err != nil {
		t.Fatal(err)
	}
	if err := ClearSuccessorThread(dir); err != nil {
		t.Fatal("clearing nothing is not an error")
	}
}
