//go:build unix

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCortexWriteAllStopsOnAnErrorOrNoProgress(t *testing.T) {
	if err := cortexWriteAll(func([]byte) (int, error) { return -1, unix.EIO }, []byte("x")); !errors.Is(err, unix.EIO) {
		t.Fatalf("a failed write: %v", err)
	}
	if err := cortexWriteAll(func([]byte) (int, error) { return 0, nil }, []byte("x")); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("a write with no progress: %v", err)
	}
	var got []byte
	if err := cortexWriteAll(func(b []byte) (int, error) { got = append(got, b[0]); return 1, nil }, []byte("abc")); err != nil || string(got) != "abc" {
		t.Fatalf("short writes: %q %v", got, err)
	}
}

func TestCortexCoordinatorFilesDoNotFollowAReplacedMemoryDirectory(t *testing.T) {
	root, repo := cortexCoordinatorTestProject(t)
	mem := cortexCoordinatorTestMemory(t, repo)
	elsewhere := filepath.Join(root, "elsewhere")
	if err := os.Rename(mem, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, mem); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCortexCoordinatorFiles(mem, "example-notes"); err == nil {
		t.Fatal("the writer followed a memory directory replaced by a link")
	}
	entries, _ := os.ReadDir(elsewhere)
	if len(entries) != 0 {
		t.Fatalf("files were written through the link: %v", entries)
	}
}

func TestCortexCoordinatorFilesDoNotFollowAReplacedProjectFolder(t *testing.T) {
	root, repo := cortexCoordinatorTestProject(t)
	mem := cortexCoordinatorTestMemory(t, repo)
	project := filepath.Dir(mem)
	elsewhere := filepath.Join(root, "elsewhere-project")
	if err := os.Rename(project, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, project); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCortexCoordinatorFiles(mem, "example-notes"); err == nil {
		t.Fatal("the writer followed a project folder replaced by a link")
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, filepath.Base(mem), "MEMORY.md")); err == nil {
		t.Fatal("MEMORY.md was written through the link")
	}
}
