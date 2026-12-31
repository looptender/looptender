package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAMovedFolderKeepsItsIdentityAndACopyHasItsOwn(t *testing.T) {
	root := t.TempDir()
	first, moved, copied := filepath.Join(root, "first"), filepath.Join(root, "moved"), filepath.Join(root, "copied")
	for _, dir := range []string{first, copied} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "looptender.yaml"), []byte("example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	folder, file := fileIdentity(first), fileIdentity(filepath.Join(first, "looptender.yaml"))
	if !hasCreationTime(folder) || !hasCreationTime(file) || folder == file {
		t.Fatalf("%q %q", folder, file)
	}
	if fileIdentity(copied) == folder || fileIdentity(filepath.Join(copied, "looptender.yaml")) == file {
		t.Error("a copy has the identity of the first")
	}
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	if fileIdentity(moved) != folder || fileIdentity(filepath.Join(moved, "looptender.yaml")) != file {
		t.Error("a move changed the identity")
	}
	if fileIdentity(first) != "" {
		t.Error("a path with nothing there has an identity")
	}
}
