package control

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestObserveMemoryDirTable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(root, "plain.md")
	if err := os.WriteFile(regularFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(root, "sym-mem")
	hasSymlink := true
	if err := os.Symlink(memDir, symDir); err != nil {
		if runtime.GOOS == "windows" {
			hasSymlink = false
		} else {
			t.Fatal(err)
		}
	}
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	inRepo := filepath.Join(repoDir, "memory")
	if err := os.MkdirAll(inRepo, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, FileName), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	inState := filepath.Join(stateDir, "mem")
	if err := os.MkdirAll(inState, 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		path      string
		wantState string
		wantSub   string
	}{
		{"present", memDir, MemoryDirPresent, ""},
		{"missing", filepath.Join(root, "absent-dir"), MemoryDirMissing, ""},
		{"regular file", regularFile, MemoryDirUnsupported, "not a directory"},
		{"inside git worktree", inRepo, MemoryDirUnsupported, "Git worktree"},
		{"inside loop state dir", inState, MemoryDirUnsupported, "state directory"},
		{"relative", "memory/example", MemoryDirUnsupported, "absolute"},
		{"newline", filepath.Join(root, "bad\ndir"), MemoryDirUnsupported, "graphic"},
	}
	if hasSymlink {
		cases = append(cases, struct {
			name      string
			path      string
			wantState string
			wantSub   string
		}{"symlink dir", symDir, MemoryDirUnsupported, "symbolic link"})
	}
	for _, tc := range cases {
		o := ObserveMemoryDir(tc.path)
		if o.State != tc.wantState || (tc.wantSub != "" && !strings.Contains(o.Reason, tc.wantSub)) {
			t.Errorf("%s: got (%q, %q), want (%q, contains %q)", tc.name, o.State, o.Reason, tc.wantState, tc.wantSub)
		}
	}
}

func TestMemoryDirRoundTripAndClearLeavesDirIntact(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "memory-example")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	now := time.Date(2030, 5, 1, 10, 0, 0, 0, time.UTC)
	o := ObserveMemoryDir(memDir)
	if o.State != MemoryDirPresent {
		t.Fatalf("unexpected observation: %+v", o)
	}
	if err := SaveMemoryDir(stateDir, MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: o.Stamp}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadMemoryDir(stateDir)
	if err != nil || got == nil || got.Path != memDir || got.Version != 1 {
		t.Fatalf("load mismatch: %+v %v", got, err)
	}
	if err := ClearMemoryDir(stateDir); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadMemoryDir(stateDir); got != nil || err != nil {
		t.Fatalf("expected nil after clear: %+v %v", got, err)
	}
	if _, err := os.Stat(memDir); err != nil {
		t.Fatalf("ClearMemoryDir must never remove the directory itself: %v", err)
	}
}

func TestMemoryDirUnderCortexMemoryRejectsSymlinkSlugAndMemory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projectsBase := filepath.Join(root, "projects")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(projectsBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}

	// Real non-symlink <projectsBase>/<slug>/memory and child file are allowed.
	realMem := filepath.Join(projectsBase, "good-app", "memory")
	if err := os.MkdirAll(realMem, 0o700); err != nil {
		t.Fatal(err)
	}
	if !MemoryDirUnderCortexMemory(realMem, projectsBase) {
		t.Fatalf("expected real %s to be allowed", realMem)
	}
	if !MemoryDirUnderCortexMemory(filepath.Join(realMem, "decisions.md"), projectsBase) {
		t.Fatalf("expected file under %s to be allowed", realMem)
	}

	// Regular file at <slug>/memory must be refused.
	fileMemSlug := filepath.Join(projectsBase, "file-mem")
	if err := os.MkdirAll(fileMemSlug, 0o700); err != nil {
		t.Fatal(err)
	}
	fileMem := filepath.Join(fileMemSlug, "memory")
	if err := os.WriteFile(fileMem, []byte("not a dir\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if MemoryDirUnderCortexMemory(fileMem, projectsBase) {
		t.Fatalf("expected non-dir %s to be refused", fileMem)
	}

	// Symlink at <slug>/memory and symlink at <slug> must both be refused.
	symMemSlug := filepath.Join(projectsBase, "sym-mem")
	if err := os.MkdirAll(symMemSlug, 0o700); err != nil {
		t.Fatal(err)
	}
	symMem := filepath.Join(symMemSlug, "memory")
	if err := os.Symlink(outside, symMem); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable on windows: %v", err)
		}
		t.Fatal(err)
	}
	if MemoryDirUnderCortexMemory(symMem, projectsBase) {
		t.Fatalf("expected symlinked memory dir %s to be refused", symMem)
	}
	if MemoryDirUnderCortexMemory(filepath.Join(symMem, "decisions.md"), projectsBase) {
		t.Fatalf("expected file under symlinked memory dir %s to be refused", symMem)
	}

	symSlug := filepath.Join(projectsBase, "sym-slug")
	if err := os.Symlink(outside, symSlug); err != nil {
		t.Fatal(err)
	}
	if MemoryDirUnderCortexMemory(filepath.Join(symSlug, "memory"), projectsBase) {
		t.Fatalf("expected symlinked slug dir %s/memory to be refused", symSlug)
	}
}
