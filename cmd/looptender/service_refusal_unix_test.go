//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A service that cannot write the loop's state directory stops, and its
// refusal is kept outside that directory, where status still finds it.
func TestServiceThatCannotWriteItsStateStops(t *testing.T) {
	skipIfRoot(t)
	f := newFixture(t)
	stateDir := filepath.Join(f.dir, "state")
	lockDir(t, stateDir)
	code, msg := serviceStart(t, f, stateDir)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, msg)
	}
	if _, err := os.Stat(filepath.Join(stateDir, startRefusalName)); !os.IsNotExist(err) {
		t.Fatalf("written to the locked directory: %v", err)
	}
	r := loadStartRefusal(stateDir)
	if r == nil || !r.ServiceStopped || r.Reason != refusedUnwritable || r.Place != "the loop's state" {
		t.Fatalf("%+v", r)
	}
	if s := r.sentence(); !strings.Contains(s, "where the daemon keeps the loop's state") || !strings.Contains(s, "write access") || strings.Contains(s, f.dir) {
		t.Fatal(s)
	}
	// Writable again: a supervisor that starts removes the kept record.
	os.Chmod(stateDir, 0o700)
	clearStartRefused(stateDir)
	if loadStartRefusal(stateDir) != nil {
		t.Fatal("kept record not removed")
	}
}
