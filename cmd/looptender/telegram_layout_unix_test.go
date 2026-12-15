//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestALoopIsDescribedByItsProjectUntilItIsArchived(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	file, err := registry.Load(filepath.Join(f.dir, "registry"))
	if err != nil || len(file.Entries) != 1 {
		t.Fatalf("registry = %+v %v", file, err)
	}
	if project, live := describeTelegramLoop(file.Entries[0]); project != "example-app" || !live {
		t.Fatalf("describe = %q %t", project, live)
	}
	if err := os.WriteFile(filepath.Join(f.stateDir, control.ArchiveFileName), []byte(`{"version":1,"at":"2026-12-15T00:00:00Z","hold":"stop"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, live := describeTelegramLoop(file.Entries[0]); live {
		t.Fatal("an archived loop reads as live")
	}
}
