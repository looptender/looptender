package testaccess

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/looptender/looptender/internal/snapshot"
)

func shareWithEveryone(t *testing.T, path string) {
	t.Helper()
	rule, err := ruleFor(windows.WinWorldSid, windows.GRANT_ACCESS, windows.GENERIC_READ, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addRules(path, rule); err != nil {
		t.Fatal(err)
	}
}

func readableByEveryone(t *testing.T, path string) bool {
	t.Helper()
	found, err := grants(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range found {
		if g.sid == "S-1-1-0" {
			return true
		}
	}
	return false
}

func TestPrivateRefusesAFileSharedOnItsOwnOnWindows(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	Private(t, file)
	shareWithEveryone(t, file)
	if privateProblem(file) == "" {
		t.Fatal("a file shared with everyone passed")
	}
}

func TestARecordIsOnlyAsPrivateAsItsFolderOnWindows(t *testing.T) {
	private, shared := t.TempDir(), t.TempDir()
	shareWithEveryone(t, shared)
	for dir, want := range map[string]bool{private: false, shared: true} {
		record := filepath.Join(dir, "record.json")
		if err := snapshot.WriteFileAtomic(record, []byte("{}"), 0o600, false); err != nil {
			t.Fatal(err)
		}
		if got := readableByEveryone(t, record); got != want {
			t.Errorf("readable by everyone: %t, want %t", got, want)
		}
	}
}
