//go:build unix

package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/testtemp"
)

type sourceRig struct {
	repo, tree, own, ran, global, state string
}

func newSourceRig(t *testing.T, laneGit bool) sourceRig {
	t.Helper()
	testtemp.Elsewhere(t)
	dir := canonicalTemp(t)
	repo, _ := personRepo(t, dir, false)
	s := sourceRig{repo: repo, tree: filepath.Join(dir, "thread"), own: filepath.Join(repo, ".git", "worktrees", "thread"),
		ran: filepath.Join(dir, "ran"), global: filepath.Join(dir, "gitconfig"), state: filepath.Join(dir, "state")}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", s.global)
	for name, body := range map[string]string{
		".gitattributes": "notes.txt filter=example\n", "notes.txt": "stored\n", "tools/smudge.sh": "#!/bin/sh\ncat\n",
		"Makefile": "smudge:\n\t@cat\n", "smudge_filter.py": "import sys\nsys.stdout.write(sys.stdin.read())\n",
	} {
		s.write(t, filepath.Join(repo, name), body)
	}
	runGitT(t, repo, "add", ".")
	runGitT(t, repo, "commit", "-q", "-m", "example files")
	runGitT(t, repo, "worktree", "add", "-q", "--detach", s.tree)
	runGitT(t, s.tree, "commit", "-q", "--allow-empty", "-m", "example thread work")
	for _, folder := range []string{repo, s.tree} {
		s.write(t, filepath.Join(folder, "tools", "smudge.sh"), "#!/bin/sh\n"+s.mark()+"\n")
		s.write(t, filepath.Join(folder, "Makefile"), "smudge:\n\t@"+s.mark()+"\n")
		s.write(t, filepath.Join(folder, "smudge_filter.py"), "import sys\nopen('"+s.ran+"', 'w')\nsys.stdout.write(sys.stdin.read())\n")
	}
	if err := EnableWith(s.state, 3, 10, "codex", GitOptions{On: laneGit}); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s sourceRig) mark() string { return ": > '" + s.ran + "'; cat" }

func (s sourceRig) write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (s sourceRig) spawn(t *testing.T, repo string) (Lane, error) {
	t.Helper()
	d := (&fakeSpawn{}).deps(time.Now())
	d.Git = RunGit
	r := codexLaneRequest(t, s.state, repo, "docs", "HEAD")
	r.LoopAgents = []config.Agent{{Adapter: "codex", Codex: &config.Codex{Workdir: repo, Sandbox: CodexLaneSandbox}}}
	lane, err := Spawn(context.Background(), r, d)
	if _, statErr := os.Lstat(s.ran); !os.IsNotExist(statErr) {
		t.Errorf("a program of the agent's ran: %v", statErr)
	}
	return lane, err
}

func (s sourceRig) requireRefused(t *testing.T, err error, words string) {
	t.Helper()
	var refused *gitexec.Refusal
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), words) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Lstat(LaneDir(s.state, "docs")); !os.IsNotExist(err) {
		t.Fatalf("a refused lane left a folder: %v", err)
	}
	if out := runGitT(t, s.repo, "branch", "--list", "lt/docs"); out != "" {
		t.Fatalf("a refused lane left a branch: %q", out)
	}
}

func eachLaneKind(t *testing.T, run func(t *testing.T, laneGit bool)) {
	for name, laneGit := range map[string]bool{"worktree": false, "lane Git": true} {
		t.Run(name, func(t *testing.T) { run(t, laneGit) })
	}
}

func TestALaneFromALinkedWorktreeUsesTheMainRepository(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		runGitT(t, s.repo, "config", "extensions.worktreeConfig", "true")
		runGitT(t, s.repo, "config", "--file", filepath.Join(s.own, "config.worktree"), "filter.example.smudge", s.mark())
		lane, err := s.spawn(t, s.tree)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := runGitT(t, lane.Worktree, "rev-parse", "HEAD"), runGitT(t, s.tree, "rev-parse", "HEAD"); got != want {
			t.Fatalf("the lane starts at %s, want the worktree's commit %s", got, want)
		}
		if lane.Repo != s.tree {
			t.Fatalf("the record names %q", lane.Repo)
		}
		if !laneGit {
			if out, err := os.ReadFile(filepath.Join(gitDirOf(t, lane.Worktree), "config.worktree")); err == nil {
				t.Fatalf("the worktree's own settings were copied to the lane: %q", out)
			}
		}
	})
}

func gitDirOf(t *testing.T, tree string) string {
	t.Helper()
	return runGitT(t, tree, "rev-parse", "--absolute-git-dir")
}

func TestALaneIsRefusedFromAWorktreeThatNamesAnotherSharedFolder(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		other := filepath.Join(t.TempDir(), "other.git")
		if err := os.CopyFS(other, os.DirFS(filepath.Join(s.repo, ".git"))); err != nil {
			t.Fatal(err)
		}
		runGitT(t, s.repo, "config", "--file", filepath.Join(other, "config"), "filter.example.smudge", s.mark())
		s.write(t, filepath.Join(s.own, "commondir"), other+"\n")
		_, err := s.spawn(t, s.tree)
		s.requireRefused(t, err, "commondir")
	})
}

func TestALaneIsRefusedWhenItsFilterDependsOnTheRepository(t *testing.T) {
	for _, command := range []string{"REPO/tools/smudge.sh", "TREE/tools/smudge.sh", "sh tools/smudge.sh", "make -s smudge", "python3 -m smudge_filter", "cat notes.txt"} {
		t.Run(command, func(t *testing.T) {
			eachLaneKind(t, func(t *testing.T, laneGit bool) {
				s := newSourceRig(t, laneGit)
				runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", strings.NewReplacer("REPO", s.repo, "TREE", s.tree).Replace(command))
				_, err := s.spawn(t, s.tree)
				s.requireRefused(t, err, "filter.example.smudge")
			})
		})
	}
}

func TestAFilterNoFileUsesDoesNotStopALane(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		runGitT(t, s.repo, "config", "--file", s.global, "filter.unused.smudge", "python3 -m smudge_filter")
		runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", "tr a-z A-Z")
		lane, err := s.spawn(t, s.repo)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "STORED\n" {
			t.Fatalf("checked-out file %q, %v", b, err)
		}
	})
}

func TestAFilterInATemporaryFolderStopsALane(t *testing.T) {
	eachLaneKind(t, func(t *testing.T, laneGit bool) {
		s := newSourceRig(t, laneGit)
		for _, tc := range []struct {
			folder  string
			refused bool
		}{{os.TempDir(), true}, {codexreach.SharedTemporaryFolder, true}, {filepath.Join(filepath.Dir(s.repo), "programs"), false}} {
			filter := filepath.Join(tc.folder, "example-filter")
			s.write(t, filter, "#!/bin/sh\nexec tr a-z A-Z\n")
			runGitT(t, s.repo, "config", "--file", s.global, "filter.example.smudge", filter)
			lane, err := s.spawn(t, s.repo)
			if tc.refused {
				s.requireRefused(t, err, "filter.example.smudge")
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "STORED\n" {
				t.Fatalf("checked-out file %q, %v", b, err)
			}
		}
	})
}
