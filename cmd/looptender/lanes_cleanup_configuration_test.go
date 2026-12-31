package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/gittest"
)

func TestWorktreeRemovalIgnoresRepositoryConfiguration(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	tree := filepath.Join(t.TempDir(), "example-lane")
	c.Git(t, "worktree", "add", "-q", "--detach", tree, c.First)
	c.Touch(t, tree)
	if err := gitWorktreeRemove(context.Background(), c.Repo, tree); err != nil {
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
	if err := gitWorktreeRemove(context.Background(), c.Repo, tree); err == nil {
		t.Fatal("a worktree with a submodule was removed")
	}
	if _, err := os.Stat(filepath.Join(tree, "lib", "notes.txt")); err != nil {
		t.Fatal(err)
	}
	c.RequireUnused(t)
}
