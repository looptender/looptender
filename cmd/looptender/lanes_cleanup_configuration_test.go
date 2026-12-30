package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/gittest"
)

func TestWorktreeRemovalUsesNoHooksOrFileSystemMonitor(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	tree := filepath.Join(t.TempDir(), "example-lane")
	c.Git(t, "worktree", "add", "-q", "--detach", tree, c.First)
	c.Git(t, "config", "filter.example.clean", "cat")
	c.Touch(t, tree)
	if err := gitWorktreeRemove(context.Background(), codexreach.Set{}, c.Repo, tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the worktree is still there: %v", err)
	}
	c.RequireUnused(t)
}

func TestWorktreeRemovalKeepsAWorktreeWithSubmodules(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	tree := filepath.Join(t.TempDir(), "example-lane")
	c.Git(t, "worktree", "add", "-q", "--detach", tree, "HEAD")
	if err := os.CopyFS(filepath.Join(tree, "lib"), os.DirFS(c.Submodule)); err != nil {
		t.Fatal(err)
	}
	if err := gitWorktreeRemove(context.Background(), codexreach.Set{}, c.Repo, tree); err == nil {
		t.Fatal("a worktree with a submodule was removed")
	}
	if _, err := os.Stat(filepath.Join(tree, "lib", "notes.txt")); err != nil {
		t.Fatal(err)
	}
	c.RequireUnused(t)
}

func TestWorktreeRemovalKeepsAWorktreeWhoseGitFolderTheAgentCanWrite(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	tree := filepath.Join(t.TempDir(), "example-lane")
	c.Git(t, "worktree", "add", "-q", "--detach", tree, c.First)
	c.Touch(t, tree)
	reach := codexreach.Of(config.Agent{Codex: &config.Codex{Workdir: filepath.Dir(c.Repo), Sandbox: config.CodexWorkspaceWrite}})
	err := gitWorktreeRemove(context.Background(), reach, c.Repo, tree)
	var exposed *codexreach.Exposure
	if !errors.As(err, &exposed) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatal(err)
	}
	c.RequireUnused(t)
	o := runLaneCleanup(context.Background(), laneCleanupSpec{Worktrees: []laneCleanupWorktree{{Path: tree}}},
		laneDiskInventory{Worktrees: []laneDiskWorktree{{Path: tree, Repository: 1, Reclaimable: true}}}, map[int]string{1: c.Repo},
		func(ctx context.Context, repo, path string) error { return gitWorktreeRemove(ctx, reach, repo, path) })
	if len(o.Kept) != 1 || !strings.Contains(o.Kept[0], exposed.Found()) || !strings.Contains(o.Kept[0], exposed.Fix()) {
		t.Fatalf("kept %q", o.Kept)
	}
}

func TestWorktreeRemovalRunsThePersonsFiltersOutsideTheAgentsFolders(t *testing.T) {
	f := gittest.FreshWorktreeWithAContentFilter(t)
	reach := codexreach.Of(config.Agent{Codex: &config.Codex{Workdir: f.Repo, Sandbox: config.CodexWorkspaceWrite}})
	if err := gitWorktreeRemove(context.Background(), reach, f.Repo, f.Tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.Tree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the fresh worktree is still there: %v", err)
	}
}

func TestWorktreeRemovalRunsNoFilterFromTheWorktree(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	tree := filepath.Join(t.TempDir(), "example-lane")
	c.Git(t, "worktree", "add", "-q", "--detach", tree, c.First)
	ran := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(tree, "clean.sh"), []byte(": > '"+filepath.ToSlash(ran)+"'; cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	c.Git(t, "config", "filter.example.clean", "sh clean.sh")
	c.Touch(t, tree)
	if err := gitWorktreeRemove(context.Background(), codexreach.Set{}, c.Repo, tree); err == nil {
		t.Fatal("a worktree with an untracked file was removed")
	}
	if _, err := os.Lstat(ran); !os.IsNotExist(err) {
		t.Fatalf("a filter from the worktree ran: %v", err)
	}
}
