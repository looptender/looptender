package sharedpaths

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSharedPathsGuardianExecutableIdentity(t *testing.T) {
	for _, kind := range []string{"unchanged", "replace", "same-inode-content", "symlink", "mode", "removed", "closed"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fictional-program")
			if err := os.WriteFile(path, []byte("fictional original"), 0700); err != nil {
				t.Fatal(err)
			}
			p, err := openGuardianExecutable(path)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			switch kind {
			case "replace":
				if err = os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, []byte("fictional original"), 0700); err != nil {
					t.Fatal(err)
				}
			case "same-inode-content":
				if err = os.WriteFile(path, []byte("fictional modified"), 0700); err != nil {
					t.Fatal(err)
				}
				ts := p.info.ModTime().Add(time.Second)
				if err = os.Chtimes(path, ts, ts); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err = os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink("unrelated-fictional-file", path); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err = os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "removed":
				if err = os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "closed":
				if err = p.close(); err != nil {
					t.Fatal(err)
				}
			}
			err = p.check()
			if (err == nil) != (kind == "unchanged") {
				t.Fatal("incorrect identity admission", err)
			}
		})
	}
}
func TestSharedPathsGuardianExecutableAcquisition(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "regular")
	link := filepath.Join(root, "link")
	if err := os.WriteFile(regular, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"relative", root, regular, link, filepath.Join(root, "missing")} {
		if p, err := openGuardianExecutable(path); err == nil || p != nil {
			t.Fatal("invalid executable admitted", path)
		}
	}
	p, err := acquireGuardianExecutable()
	if err != nil {
		t.Fatal("self executable", err)
	}
	if err = p.check(); err != nil {
		t.Fatal(err)
	}
	if err = p.close(); err != nil {
		t.Fatal(err)
	}
	if p.check() == nil {
		t.Fatal("closed executable admitted")
	}
	var absent *guardianExecutable
	if absent.check() == nil {
		t.Fatal("missing executable admitted")
	}
}
