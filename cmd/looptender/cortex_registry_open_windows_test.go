package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func cortexRegistryFixture(t *testing.T) (string, func(string) cortexRegistry) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, "projects")
	return base, func(slug string) cortexRegistry {
		repo := filepath.Join(root, "work", slug)
		return cortexRegistry{Projects: map[string]cortexProjectEntry{
			repo: {Slug: slug, RepoPath: repo, MemoryDir: filepath.Join(base, slug, "memory")},
		}}
	}
}

func TestCortexRegistryOpensWhileBeingReplaced(t *testing.T) {
	base, entry := cortexRegistryFixture(t)
	if err := saveCortexRegistry(base, entry("first-app")); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(base, cortexRegistryFileName))
	if err != nil {
		t.Fatal(err)
	}
	replacing, err := windows.CreateFile(name, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(replacing)
	reg, err := loadCortexRegistry(base)
	if err != nil {
		t.Fatalf("read while the replacing handle is open: %v", err)
	}
	if len(reg.Projects) != 1 {
		t.Fatalf("read %d projects, want 1", len(reg.Projects))
	}
}

func TestCortexRegistryReaderDoesNotBlockReplacement(t *testing.T) {
	base, entry := cortexRegistryFixture(t)
	if err := saveCortexRegistry(base, entry("first-app")); err != nil {
		t.Fatal(err)
	}
	reader, err := cortexRegistryOpen(filepath.Join(base, cortexRegistryFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := saveCortexRegistry(base, entry("second-app")); err != nil {
		t.Fatalf("replace while a reader has the registry open: %v", err)
	}
	old, err := io.ReadAll(reader)
	if err != nil || !strings.Contains(string(old), "first-app") {
		t.Fatalf("the open reader lost its own copy: %q %v", old, err)
	}
	now, err := os.ReadFile(filepath.Join(base, cortexRegistryFileName))
	if err != nil || !strings.Contains(string(now), "second-app") {
		t.Fatalf("the replacement was not kept: %q %v", now, err)
	}
}
