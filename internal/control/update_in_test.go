//go:build unix

package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAHoldIsSavedInTheOpenFolderAfterItsPathWasReplaced(t *testing.T) {
	base := t.TempDir()
	own, other := filepath.Join(base, "own"), filepath.Join(base, "other")
	for _, dir := range []string{own, other} {
		if _, err := Update(dir, func(f *File) { f.Enabled = true }); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(own)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.Rename(own, own+"-aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, own); err != nil {
		t.Fatal(err)
	}
	if f, err := UpdateHoldIn(root, 0, nil, func(f *File) error { f.Stop = true; return nil }); err != nil || !f.Stop || !f.Enabled {
		t.Fatalf("%+v %v", f, err)
	}
	if f, err := Load(own + "-aside"); err != nil || !f.Stop || !f.Enabled {
		t.Errorf("%+v %v", f, err)
	}
	if f, err := Load(other); err != nil || f.Stop {
		t.Errorf("%+v %v", f, err)
	}
}

func TestSavingAHoldInAnOpenFolderNeverStartsSupervision(t *testing.T) {
	dir := t.TempDir()
	if _, err := Update(dir, func(f *File) { f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := UpdateHoldIn(root, 0, nil, func(f *File) error { f.Stop, f.Enabled = false, true; return nil }); err == nil {
		t.Error("supervision was started")
	}
	if f, err := Load(dir); err != nil || !f.Stop {
		t.Errorf("%+v %v", f, err)
	}
}

func TestSavingAHoldInAnOpenFolderRefusesALinkedControlFile(t *testing.T) {
	base := t.TempDir()
	own, other := filepath.Join(base, "own"), filepath.Join(base, "other")
	if _, err := Update(other, func(f *File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, FileName), filepath.Join(own, FileName)); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(own)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := UpdateHoldIn(root, 0, nil, func(f *File) error { f.Stop = true; return nil }); err == nil {
		t.Error("the hold was saved through a link")
	}
	if f, err := Load(other); err != nil || f.Stop {
		t.Errorf("%+v %v", f, err)
	}
}
