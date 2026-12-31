package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAFileNumberUsedAgainIsAnotherPlace(t *testing.T) {
	at := filepath.Join(t.TempDir(), "example")
	number := func() (string, string) {
		if err := os.WriteFile(at, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		id := fileIdentity(at)
		parts := strings.Split(id, ":")
		if !hasCreationTime(id) {
			t.Skip("this file system does not say when a file was made")
		}
		if err := os.Remove(at); err != nil {
			t.Fatal(err)
		}
		return strings.Join(parts[:2], ":"), id
	}
	first, id := number()
	time.Sleep(50 * time.Millisecond)
	for range 50 {
		again, next := number()
		if again == first {
			if next == id {
				t.Errorf("%q is the place of two files", id)
			}
			return
		}
	}
	if _, last := number(); afterDisk(afterDisk(last)) == afterDisk(afterDisk(id)) {
		t.Errorf("%q and %q were made at different times", id, last)
	}
}
