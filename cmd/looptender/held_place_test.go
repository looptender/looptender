package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMovedProjectKeepsItsPlaceAndALaterCopyIsNew(t *testing.T) {
	root := t.TempDir()
	first, moved, copied := filepath.Join(root, "first"), filepath.Join(root, "moved"), filepath.Join(root, "copied")
	for _, dir := range []string{first, copied} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(first, "looptender.yaml")
	if err := os.WriteFile(file, []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder, changed := placeOf(first)
	config, _ := placeOf(file)
	if folder == "" || config == "" || folder == config || changed.IsZero() || time.Since(changed).Abs() > time.Hour {
		t.Fatalf("%q %q %v", folder, config, changed)
	}
	time.Sleep(50 * time.Millisecond)
	at := time.Now()
	time.Sleep(50 * time.Millisecond)
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(moved, "looptender.yaml")
	if got, _ := placeOf(moved); got != folder {
		t.Errorf("the moved folder is %q, was %q", got, folder)
	}
	if got, _ := placeOf(file); got != config {
		t.Errorf("the moved file is %q, was %q", got, config)
	}
	again := filepath.Join(copied, "looptender.yaml")
	if err := os.WriteFile(again, []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := at.Add(-24 * time.Hour)
	if err := os.Chtimes(again, old, old); err != nil {
		t.Fatal(err)
	}
	if got, _ := placeOf(again); got == config {
		t.Errorf("a copy has the place of the first file: %q", got)
	}
	if !firstChange(file, moved).Before(at) {
		t.Error("a project that was there is taken for a later one")
	}
	if firstChange(again, copied).Before(at) {
		t.Error("a later copy is taken for one that was there")
	}
	if id, changed := placeOf(filepath.Join(root, "absent")); id != "" || !changed.IsZero() {
		t.Errorf("%q %v", id, changed)
	}
}
