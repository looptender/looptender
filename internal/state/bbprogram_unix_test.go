//go:build unix

package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBBProgramRecordMustBeThisUsersPrivateFile(t *testing.T) {
	dir := t.TempDir()
	if err := SaveBBProgram(dir, "/example/bin/bb", "/usr/bin"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, BBProgramFileName)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if rec, err := LoadBBProgram(dir); rec != nil || err == nil {
		t.Fatalf("a record others may read was used: %+v", rec)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.Rename(path, filepath.Join(other, BBProgramFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, BBProgramFileName), path); err != nil {
		t.Fatal(err)
	}
	if rec, err := LoadBBProgram(dir); rec != nil || err == nil {
		t.Fatalf("a linked record was used: %+v", rec)
	}
	if os.Getuid() != 0 {
		return
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := SaveBBProgram(dir, "/example/bin/bb", "/usr/bin"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 1, 1); err != nil {
		t.Fatal(err)
	}
	if rec, err := LoadBBProgram(dir); rec != nil || err == nil {
		t.Fatalf("another user's record was used: %+v", rec)
	}
}

func TestBBProgramSearchPathKeepsOnlySafeFolders(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, mode os.FileMode) string {
		d := filepath.Join(root, name)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d, mode); err != nil {
			t.Fatal(err)
		}
		return d
	}
	safe := mk("safe", 0o755)
	group := mk("group-writable", 0o775)
	others := mk("others-writable", 0o757)
	link := filepath.Join(root, "link-to-group-writable")
	if err := os.Symlink(group, link); err != nil {
		t.Fatal(err)
	}
	sep := string(os.PathListSeparator)
	rec := BBProgram{SearchPath: strings.Join([]string{group, "relative", safe, others, filepath.Join(root, "missing"), link, safe + "/../safe", "/usr/bin"}, sep)}
	if got, want := rec.SafeSearchPath(), safe+sep+"/usr/bin"; got != want {
		t.Fatalf("search path %q, want %q", got, want)
	}
}
