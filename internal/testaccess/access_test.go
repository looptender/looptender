package testaccess

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnlyFolderRefusesNewRemovedAndRenamedFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder")
	}
	dir := filepath.Join(t.TempDir(), "folder")
	kept := filepath.Join(dir, "kept")
	inside := filepath.Join(dir, "inside")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	change := func(where string) map[string]error {
		file := filepath.Join(where, "new")
		return map[string]error{
			"create a file":   os.WriteFile(file, nil, 0o600),
			"create a folder": os.Mkdir(filepath.Join(where, "new-folder"), 0o700),
		}
	}
	writable := ReadOnlyFolder(t, dir)
	for what, err := range change(dir) {
		if err == nil {
			t.Errorf("could %s in a read-only folder", what)
		}
	}
	if os.Remove(kept) == nil {
		t.Error("could remove a file from a read-only folder")
	}
	if os.Rename(kept, filepath.Join(inside, "moved")) == nil {
		t.Error("could move a file out of a read-only folder")
	}
	if err := os.WriteFile(kept, []byte("two"), 0o600); err != nil {
		t.Errorf("an existing file could not be written: %v", err)
	}
	for what, err := range change(inside) {
		if err != nil {
			t.Errorf("could not %s in a folder below it: %v", what, err)
		}
	}
	if err := os.Remove(filepath.Join(inside, "new")); err != nil {
		t.Errorf("could not remove a file from a folder below it: %v", err)
	}
	writable()
	for what, err := range change(dir) {
		if err != nil {
			t.Errorf("could not %s once writable again: %v", what, err)
		}
	}
	if err := os.Remove(kept); err != nil {
		t.Error(err)
	}
}

func TestPrivateAcceptsWhatAProgramCreatesForItself(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "folder")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	Private(t, dir)
	Private(t, file)
	if privateProblem(filepath.Join(dir, "missing")) == "" {
		t.Error("a missing file passed")
	}
}
