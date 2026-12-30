//go:build unix

package main

import (
	"fmt"
	"os"
	"os/exec"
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

func TestStatusAndDoctorNameThePipeThatStopsAProgressRead(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.dir, "project")
	notes := filepath.Join(repo, "docs", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(notes), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, notes, "example\n", 0o600)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "example"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write(t, notes, "altered\n", 0o600)
	pipeIn(t, repo, "docs/.gitattributes")
	schedulerConfig(t, f, fmt.Sprintf("  progress: {repositories: [%q], unread_worktree_checks: 1}\n", repo))
	f.run("enable")
	_, tick, _ := f.run("tick")
	_, status, _ := f.run("status")
	_, statusJSON, _ := f.run("status", "--json")
	_, doctor, _ := f.run("doctor", "--offline")
	for name, out := range map[string]string{"tick": tick, "status": status, "status --json": statusJSON, "doctor": doctor} {
		if !strings.Contains(out, "named pipe in place of a .gitattributes file") {
			t.Errorf("%s does not say why:\n%s", name, out)
		}
		if named := strings.Contains(out, "docs/.gitattributes"); named != (name == "status" || name == "doctor") {
			t.Errorf("%s: pipe named %v", name, named)
		}
	}
}
