//go:build unix

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func pipeIn(t *testing.T, tree, name string) {
	t.Helper()
	path := filepath.Join(tree, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLanesInventoryNamesThePipeThatStopsACount(t *testing.T) {
	f := newLanesFixture(t)
	pipeIn(t, f.laneB, "new/.gitignore")
	_, r, _ := f.run(t, f.runner(t, f.prs(), nil))
	at := slices.IndexFunc(r.Worktrees, func(w laneDiskWorktree) bool { return w.Path == f.laneB })
	if at < 0 {
		t.Fatalf("worktrees %+v", r.Worktrees)
	}
	if w := r.Worktrees[at]; w.Reclaimable || !strings.HasPrefix(w.Reason, laneUncounted+": ") || !strings.Contains(w.Reason, `"new/.gitignore"`) {
		t.Fatalf("worktree %+v", w)
	}
}

func TestTransferInventoryNamesThePipeThatStopsACount(t *testing.T) {
	f := newInventoryFixture(t, true)
	pipeIn(t, f.laneA, ".gitattributes")
	runner, _ := f.runner(t, `[]`, nil)
	code, r, _, _ := f.run(t, runner)
	if code != exitFailed || r.Complete || !slices.ContainsFunc(r.Notes, func(note string) bool { return strings.Contains(note, `".gitattributes"`) }) {
		t.Fatalf("%d, notes %q", code, r.Notes)
	}
}
