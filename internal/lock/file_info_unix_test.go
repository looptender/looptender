//go:build darwin || linux

package lock

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileInfoUsesHeldDescriptorAfterPathReplacement(t *testing.T) {
	dir := t.TempDir()
	l, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Release() })
	path := filepath.Join(dir, Tick+".lock")
	original, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Deliberate noncooperating replacement verifies which file is inspected;
	// it does not claim to fence path replacement or secure a transaction.
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	replacement, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.FileInfo()
	if err != nil || got == nil || !os.SameFile(original, got) || os.SameFile(replacement, got) {
		t.Fatalf("must inspect held descriptor, not replacement: info=%v err=%v", got, err)
	}
}
