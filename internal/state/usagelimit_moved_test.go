package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestStateSnapshotUsageLimitMovedAway(t *testing.T) {
	dir, away := t.TempDir(), t.TempDir()
	at := time.Date(2026, 11, 23, 5, 0, 0, 0, time.UTC)
	limit := &UsageLimit{Target: Primary, ResetsAt: at.Add(time.Hour), ObservedAt: at}
	if err := SaveUsageLimit(dir, limit); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, UsageLimitFileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadUsageLimit(dir); err == nil {
		t.Fatal("a damaged record was read")
	}
	if err := os.Rename(path, filepath.Join(away, UsageLimitFileName)); err != nil {
		t.Fatal(err)
	}
	_, err := LoadUsageLimit(dir)
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Fatal("a record that vanished without its marker read as absent")
		}
		if err := os.Rename(path+".present", filepath.Join(away, UsageLimitFileName+".present")); err != nil {
			t.Fatal(err)
		}
		_, err = LoadUsageLimit(dir)
	} else if _, statErr := os.Lstat(path + ".present"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a marker outside Windows: %v", statErr)
	}
	if err != nil {
		t.Fatalf("after the move: %v", err)
	}
	if err := SaveUsageLimit(dir, limit); err != nil {
		t.Fatal(err)
	}
	if u, err := LoadUsageLimit(dir); err != nil || u == nil || u.Target != Primary {
		t.Fatalf("the next limit was not recorded: %+v %v", u, err)
	}
}
