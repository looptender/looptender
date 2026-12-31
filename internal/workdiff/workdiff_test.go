package workdiff

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Example",
		"GIT_AUTHOR_EMAIL=example@example.com",
		"GIT_COMMITTER_NAME=Example",
		"GIT_COMMITTER_EMAIL=example@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setupTestRepoAndWorktree(t *testing.T) (repoDir, laneRoot, wtDir string) {
	t.Helper()
	root := t.TempDir()
	repoDir = filepath.Join(root, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	testGit(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("line 1\nline 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, repoDir, "add", "README.md")
	testGit(t, repoDir, "commit", "-m", "initial")

	laneRoot = filepath.Join(root, "lane-dir")
	if err := os.MkdirAll(laneRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	wtDir = filepath.Join(laneRoot, "worktree")
	testGit(t, repoDir, "worktree", "add", "-b", "lt/feature-a", "--", wtDir, "main")

	if err := os.WriteFile(filepath.Join(repoDir, "main-only.txt"), []byte("upstream\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, repoDir, "add", "main-only.txt")
	testGit(t, repoDir, "commit", "-m", "main advances")

	if err := os.WriteFile(filepath.Join(wtDir, "README.md"), []byte("line 1\nline 2 updated\nline 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, "added.go"), []byte("package example\n\nfunc Hello() string { return \"hi\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, wtDir, "add", "README.md", "added.go")
	testGit(t, wtDir, "commit", "-m", "lane work")

	if err := os.WriteFile(filepath.Join(wtDir, "untracked.txt"), []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repoDir, laneRoot, wtDir
}

func TestReadBasicDiffBranchAheadBehindAndDirty(t *testing.T) {
	_, laneRoot, wtDir := setupTestRepoAndWorktree(t)

	res, err := Read(context.Background(), wtDir, Options{
		AllowedRoot: laneRoot,
		BaseRef:     "main",
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if res.Branch != "lt/feature-a" || res.Detached {
		t.Fatalf("branch = %q detached = %v", res.Branch, res.Detached)
	}
	if !res.BaseResolved || res.Base != "main" {
		t.Fatalf("base = %q resolved = %v", res.Base, res.BaseResolved)
	}
	if res.Ahead != 1 || res.Behind != 1 {
		t.Fatalf("ahead=%d behind=%d, want 1/1", res.Ahead, res.Behind)
	}
	if !res.Dirty || res.UntrackedFiles != 1 {
		t.Fatalf("dirty=%v untracked=%d", res.Dirty, res.UntrackedFiles)
	}
	if len(res.Files) != 3 {
		t.Fatalf("files = %+v", res.Files)
	}
	byPath := map[string]FileStat{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	if got := byPath["README.md"]; got.Status != "modified" || got.Additions != 2 || got.Deletions != 1 {
		t.Fatalf("README.md stat = %+v", got)
	}
	if got := byPath["added.go"]; got.Status != "added" || got.Additions != 3 || got.Deletions != 0 {
		t.Fatalf("added.go stat = %+v", got)
	}
	if got := byPath["untracked.txt"]; got.Status != "untracked" {
		t.Fatalf("untracked.txt stat = %+v", got)
	}
	if res.Truncated {
		t.Fatalf("expected truncated=false")
	}
	if !strings.Contains(res.Diff, "+line 2 updated") || !strings.Contains(res.Diff, "+func Hello()") {
		t.Fatalf("diff missing expected hunks:\n%s", res.Diff)
	}
}

func TestReadTruncationByBytesLinesAndFiles(t *testing.T) {
	_, laneRoot, wtDir := setupTestRepoAndWorktree(t)
	var big strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&big, "generated line %04d with enough content to exceed byte cap\n", i)
	}
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("extra-%02d.txt", i)
		if err := os.WriteFile(filepath.Join(wtDir, name), []byte(big.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testGit(t, wtDir, "add", ".")
	testGit(t, wtDir, "commit", "-m", "many files")

	resBytes, err := Read(context.Background(), wtDir, Options{
		AllowedRoot:  laneRoot,
		BaseRef:      "main",
		MaxDiffBytes: 256,
		MaxDiffLines: 500,
		MaxFiles:     3,
	})
	if err != nil {
		t.Fatalf("Read byte cap: %v", err)
	}
	if !resBytes.Truncated || resBytes.DiffBytes > 256 {
		t.Fatalf("byte cap failed: truncated=%v bytes=%d", resBytes.Truncated, resBytes.DiffBytes)
	}
	if !resBytes.FilesTruncated || len(resBytes.Files) != 3 || resBytes.OmittedFiles < 1 {
		t.Fatalf("file cap failed: len=%d omitted=%d trunc=%v", len(resBytes.Files), resBytes.OmittedFiles, resBytes.FilesTruncated)
	}

	resLines, err := Read(context.Background(), wtDir, Options{
		AllowedRoot:  laneRoot,
		BaseRef:      "main",
		MaxDiffBytes: 64 << 10,
		MaxDiffLines: 12,
		MaxFiles:     50,
	})
	if err != nil {
		t.Fatalf("Read line cap: %v", err)
	}
	if !resLines.Truncated || resLines.DiffLines != 12 {
		t.Fatalf("line cap failed: truncated=%v lines=%d", resLines.Truncated, resLines.DiffLines)
	}
}

func TestReadSymlinkAndPathContainment(t *testing.T) {
	repoDir, laneRoot, wtDir := setupTestRepoAndWorktree(t)

	if _, err := Read(context.Background(), repoDir, Options{AllowedRoot: laneRoot, BaseRef: "main"}); !errors.Is(err, ErrContainment) {
		t.Fatalf("outside allowed root: got %v, want ErrContainment", err)
	}

	if _, err := Read(context.Background(), filepath.Join(laneRoot, "..", "repo"), Options{AllowedRoot: laneRoot, BaseRef: "main"}); !errors.Is(err, ErrContainment) {
		t.Fatalf("dotdot traversal: got %v, want ErrContainment", err)
	}

	linkWT := filepath.Join(laneRoot, "link-wt")
	if err := os.Symlink(wtDir, linkWT); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(context.Background(), linkWT, Options{AllowedRoot: laneRoot, BaseRef: "main"}); !errors.Is(err, ErrContainment) {
		t.Fatalf("symlink worktree: got %v, want ErrContainment", err)
	}

	subDir := filepath.Join(wtDir, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(context.Background(), subDir, Options{AllowedRoot: laneRoot, BaseRef: "main"}); !errors.Is(err, ErrContainment) {
		t.Fatalf("subdir inheriting parent repo: got %v, want ErrContainment", err)
	}
}

func TestReadZeroGitWrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper test is unix-only")
	}
	_, laneRoot, wtDir := setupTestRepoAndWorktree(t)
	logFile := filepath.Join(t.TempDir(), "git-invocations.log")
	wrapper := filepath.Join(t.TempDir(), "git-wrapper.sh")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", logFile, realGit)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Read(context.Background(), wtDir, Options{
		AllowedRoot:    laneRoot,
		BaseRef:        "main",
		GitBin:         wrapper,
		CommandTimeout: time.Minute,
		TotalTimeout:   2 * time.Minute,
	})
	if err != nil {
		t.Fatalf("Read with wrapper: %v", err)
	}
	if res.Branch != "lt/feature-a" {
		t.Fatalf("unexpected branch: %q", res.Branch)
	}
	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) == 0 {
		t.Fatal("expected git invocations")
	}
	forbidden := []string{"fetch", "merge-tree", "add", "commit", "checkout", "reset", "clean", "gc", "prune", "push", "pull", "rebase", "cherry-pick", "stash", "worktree add"}
	for _, line := range lines {
		if !strings.Contains(line, "--no-optional-locks") {
			t.Errorf("git invocation missing --no-optional-locks: %s", line)
		}
		if strings.Contains(" "+line+" ", " diff ") && !strings.Contains(line, "--no-textconv") {
			t.Errorf("git diff invocation missing --no-textconv: %s", line)
		}
		for _, bad := range forbidden {
			if strings.Contains(" "+line+" ", " "+bad+" ") {
				t.Errorf("forbidden git command %q in: %s", bad, line)
			}
		}
	}
}

func TestReadSubprocessTimeoutBounded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper test is unix-only")
	}
	_, laneRoot, wtDir := setupTestRepoAndWorktree(t)
	slowGit := filepath.Join(t.TempDir(), "slow-git.sh")
	if err := os.WriteFile(slowGit, []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := Read(context.Background(), wtDir, Options{
		AllowedRoot:    laneRoot,
		BaseRef:        "main",
		GitBin:         slowGit,
		CommandTimeout: 100 * time.Millisecond,
		TotalTimeout:   300 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on timed out git, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestCapDiffOutputInteriorInvalidUTF8AndTrailingSplit(t *testing.T) {
	var raw []byte
	raw = append(raw, []byte("header\n")...)
	raw = append(raw, 0xff)
	raw = append(raw, []byte(" after-invalid\n")...)
	line := []byte("+0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n")
	for len(raw) < DefaultMaxDiffBytes-4 {
		raw = append(raw, line...)
	}
	raw = append(raw, []byte("tail-")...)
	raw = append(raw, 0xe2, 0x80)

	start := time.Now()
	text, lines, trunc := capDiffOutput(raw, true, 10000)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("capDiffOutput took too long on 256 KiB invalid UTF-8 input: %v", elapsed)
	}
	if !trunc {
		t.Fatal("expected truncated=true")
	}
	if lines == 0 || !strings.Contains(text, "\ufffd after-invalid\n") {
		t.Fatalf("interior invalid byte was not preserved as replacement rune: lines=%d", lines)
	}
	if !strings.Contains(text, "+0123456789abcdef") {
		t.Fatal("lines after interior invalid byte were dropped")
	}
	if !strings.HasSuffix(text, "tail-") {
		t.Fatalf("trailing split UTF-8 bytes should have been trimmed cleanly; tail=%q", text[len(text)-16:])
	}
}
