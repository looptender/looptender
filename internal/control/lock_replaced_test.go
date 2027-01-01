package control

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/looptender/looptender/internal/lock"
)

func holdIn(dir string, fn func(*File) error) (File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return File{}, err
	}
	defer root.Close()
	return UpdateHoldIn(root, 0, nil, fn)
}

func TestAnUpdateReadsAgainWhenTheControlLockIsReplacedWhileItIsHeld(t *testing.T) {
	for name, update := range map[string]func(string, func(*File) error) (File, error){"update": UpdateChecked, "hold": holdIn} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Save(dir, File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			path, runs := filepath.Join(dir, "control.lock"), 0
			f, err := update(dir, func(f *File) error {
				if runs++; runs == 1 {
					if err := os.Rename(path, path+".held"); err != nil {
						t.Skip("a held lock cannot be moved here: ", err)
					}
					if _, err := UpdateChecked(dir, func(f *File) error { f.Stop = true; return nil }); err != nil {
						t.Error(err)
					}
				}
				f.Paused = true
				return nil
			})
			if err != nil || runs != 2 || !f.Stop || !f.Paused {
				t.Errorf("%d runs, %+v %v", runs, f, err)
			}
			if now, err := Load(dir); err != nil || !now.Stop || !now.Paused {
				t.Errorf("%+v %v", now, err)
			}
		})
	}
}

func TestAnUpdateFailsWhenTheControlLockKeepsBeingReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.lock")
	_, err := UpdateChecked(dir, func(f *File) error {
		if err := os.Remove(path); err != nil {
			t.Skip("a held lock cannot be removed here: ", err)
		}
		f.Stop = true
		return nil
	})
	if !errors.Is(err, errLockReplaced) {
		t.Errorf("%v", err)
	}
	if f, err := Load(dir); err != nil || f.Stop {
		t.Errorf("%+v %v", f, err)
	}
}

func TestHoldsThatRunAtOnceOverAFolderAtTheControlLockAreAllKept(t *testing.T) {
	for range 20 {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "control.lock"), 0o700); err != nil {
			t.Fatal(err)
		}
		var saved [2]bool
		var both sync.WaitGroup
		for i, set := range []func(*File){func(f *File) { f.Stop = true }, func(f *File) { f.Paused = true }} {
			both.Go(func() {
				for !saved[i] {
					_, err := holdIn(dir, func(f *File) error { set(f); return nil })
					if saved[i] = err == nil; !saved[i] && !errors.Is(err, lock.ErrHeld) {
						t.Error(err)
						return
					}
				}
			})
		}
		both.Wait()
		if f, err := Load(dir); err != nil || saved[0] && saved[1] && !(f.Stop && f.Paused) {
			t.Fatalf("%v %+v %v", saved, f, err)
		}
	}
}
