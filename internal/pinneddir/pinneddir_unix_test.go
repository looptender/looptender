//go:build unix

package pinneddir

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func swapForLink(t *testing.T, base, outside string) {
	t.Helper()
	if err := os.Rename(filepath.Join(base, "example"), filepath.Join(base, "example-old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "example")); err != nil {
		t.Fatal(err)
	}
}

func TestAParentSwappedForALinkWhileOpeningIsNeverFollowed(t *testing.T) {
	for _, at := range []string{"example", "state"} {
		t.Run("swapped before opening "+at, func(t *testing.T) {
			base := realTempDir(t)
			outside := realTempDir(t)
			if err := os.MkdirAll(filepath.Join(base, "example", "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(outside, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			swapped := false
			beforeStep = func(c string) {
				if c == at && !swapped {
					swapped = true
					swapForLink(t, base, outside)
				}
			}
			defer func() { beforeStep = func(string) {} }()
			d, err := Open(filepath.Join(base, "example", "state"), true)
			if !swapped {
				t.Fatal("the swap never ran")
			}
			if err == nil {
				if werr := d.WriteFile("record.json", []byte(`{}`)); werr != nil {
					t.Fatal(werr)
				}
				f, lerr := d.OpenLock("record.lock")
				if lerr != nil {
					t.Fatal(lerr)
				}
				f.Close()
				d.Close()
				for _, name := range []string{"record.json", "record.lock"} {
					if _, serr := os.Lstat(filepath.Join(base, "example-old", "state", name)); serr != nil {
						t.Fatalf("%s did not land in the folder that was pinned: %v", name, serr)
					}
				}
			}
			for _, name := range []string{"record.json", "record.lock"} {
				if _, serr := os.Lstat(filepath.Join(outside, "state", name)); !errors.Is(serr, os.ErrNotExist) {
					t.Fatalf("%s followed the swapped link: %v", name, serr)
				}
			}
			if at == "example" && err == nil {
				t.Fatal("a link put in place before its component was opened was followed")
			}
		})
	}
}

func TestNeverBlocksOnAFIFO(t *testing.T) {
	dir := realTempDir(t)
	if err := syscall.Mkfifo(filepath.Join(dir, "record.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	done := make(chan error, 1)
	go func() {
		_, err := d.ReadFile("record.json", 16)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("a FIFO was read: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading blocked on a FIFO")
	}
	if err := d.WriteFile("record.json", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a FIFO was replaced: %v", err)
	}
}
