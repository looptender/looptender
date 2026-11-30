//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The create follows no link in any component: a folder swapped for a link
// after the checks makes it fail, and nothing appears behind the link.
func TestCreateDecisionsRecordEmptyFollowsNoLink(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(root, "real")
	os.MkdirAll(filepath.Join(real, "inner"), 0o700)
	target := filepath.Join(root, "repo", "docs")
	os.MkdirAll(target, 0o700)

	ok := filepath.Join(real, "inner", "decisions.md")
	if err := createDecisionsRecordEmpty(ok); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(ok); err != nil || info.Size() != 0 || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("created: %v %v", info, err)
	}
	if createDecisionsRecordEmpty(ok) == nil {
		t.Fatal("an existing file was created over")
	}
	// A middle folder swapped for a link.
	os.Rename(filepath.Join(real, "inner"), filepath.Join(real, "moved"))
	os.Symlink(target, filepath.Join(real, "inner"))
	if createDecisionsRecordEmpty(filepath.Join(real, "inner", "swapped.md")) == nil {
		t.Fatal("created through a linked folder")
	}
	if _, err := os.Lstat(filepath.Join(target, "swapped.md")); err == nil {
		t.Fatal("a file appeared behind the link")
	}
	// A link at the final name.
	os.Symlink(filepath.Join(target, "final.md"), filepath.Join(real, "final.md"))
	if createDecisionsRecordEmpty(filepath.Join(real, "final.md")) == nil {
		t.Fatal("created through a link at the final name")
	}
	if _, err := os.Lstat(filepath.Join(target, "final.md")); err == nil {
		t.Fatal("a file appeared behind the final link")
	}
}
