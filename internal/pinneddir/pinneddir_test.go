package pinneddir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestReadsNeverCreateAndWritesCreateTheFolder(t *testing.T) {
	base := realTempDir(t)
	target := filepath.Join(base, "loop", "state")
	if _, err := Open(target, false); !errors.Is(err, ErrNotExist) {
		t.Fatalf("a missing folder opened for reading: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(base, "loop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading created a folder: %v", err)
	}
	if _, err := Open(target, true); !errors.Is(err, ErrNotExist) {
		t.Fatalf("a missing parent was created: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(base, "loop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing parent was created: %v", err)
	}
	if err := os.Mkdir(filepath.Join(base, "loop"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := Open(target, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.WriteFile("record.json", []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(target, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if b, err := d.ReadFile("record.json", 16); err != nil || string(b) != `{}` {
		t.Fatalf("read back: %q %v", b, err)
	}
	if _, err := d.ReadFile("record.json", 1); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("an oversized file was read: %v", err)
	}
	if _, err := d.ReadFile("missing.json", 16); !errors.Is(err, ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	for _, name := range []string{"", ".", "..", "a/b"} {
		if err := d.WriteFile(name, nil); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("wrote %q: %v", name, err)
		}
	}
}

func TestRefusesLinksAndRelativePaths(t *testing.T) {
	outside := realTempDir(t)
	base := realTempDir(t)
	if err := os.Symlink(outside, filepath.Join(base, "state")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(base, "state"), filepath.Join(base, "state", "child"), "relative/state", base + "/../" + filepath.Base(base), base + "/./state"} {
		for _, create := range []bool{false, true} {
			if d, err := Open(p, create); err == nil {
				d.Close()
				t.Fatalf("opened %s (create %v)", p, create)
			}
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("something was written outside: %v", entries)
	}
	d, err := Open(base, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.WriteFile(filepath.Join(outside, "record.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "record.json"), filepath.Join(base, "record.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadFile("record.json", 16); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a linked file was read: %v", err)
	}
	if err := d.WriteFile("record.json", []byte(`[]`)); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a linked file was replaced: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "record.json")); string(b) != `{}` {
		t.Fatalf("the outside file changed: %q", b)
	}
}
