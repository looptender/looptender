//go:build unix

package pinneddir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInsideCheckoutLooksAtTheOpenedFolderAndItsRealParents(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(base, "example", "loop", "state")
	checkout := filepath.Join(base, "example-checkout")
	for _, d := range []string{plain, filepath.Join(checkout, ".git"), filepath.Join(checkout, "loop", "state")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	inside := func(path string) bool {
		t.Helper()
		d, err := Open(path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		in, err := d.InsideCheckout()
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	if inside(plain) {
		t.Fatal("a folder outside any checkout reported inside one")
	}
	if !inside(filepath.Join(checkout, "loop", "state")) {
		t.Fatal("a folder inside a checkout reported outside")
	}
	if err := os.Mkdir(filepath.Join(plain, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !inside(plain) {
		t.Fatal("a folder that is itself a checkout reported outside")
	}
	if err := os.Remove(filepath.Join(plain, ".git")); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{"state", "loop"} {
		t.Run(at, func(t *testing.T) {
			d, err := Open(plain, false)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			moved := filepath.Join(base, "example", "loop")
			if at == "state" {
				moved = plain
			}
			swapIn := filepath.Join(checkout, "moved-"+at)
			if err := os.Rename(moved, swapIn); err != nil {
				t.Fatal(err)
			}
			defer os.Rename(swapIn, moved)
			if in, err := d.InsideCheckout(); err != nil || !in {
				t.Fatalf("an opened folder moved into a checkout reported %v %v", in, err)
			}
		})
	}
	repo := filepath.Join(base, "example-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	beforeStep = func(c string) {
		if c == "state" {
			_ = os.Rename(plain, plain+".aside")
			_ = os.Rename(repo, plain)
		}
	}
	defer func() { beforeStep = func(string) {} }()
	d, err := Open(plain, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if in, err := d.InsideCheckout(); err != nil || !in {
		t.Fatalf("a checkout swapped in just before the last folder opened reported %v %v", in, err)
	}
}
