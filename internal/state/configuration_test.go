package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/gittest"
)

func TestProgressReadIgnoresRepositoryConfiguration(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	before, err := Fingerprint([]string{c.Repo})
	if err != nil {
		t.Fatal(err)
	}
	for name, count := range map[string]func(context.Context, string) (int, error){"tracked": DirtyCount, "all": ChangedCount} {
		if n, err := count(context.Background(), c.Repo); err != nil || n != 0 {
			t.Fatalf("%s changes: %d, %v", name, n, err)
		}
	}
	c.RequireUnused(t)
	if err := os.WriteFile(filepath.Join(c.Repo, "notes.txt"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := Fingerprint([]string{c.Repo})
	if err != nil {
		t.Fatal(err)
	}
	if SameProgress(before, after) {
		t.Fatal("an edited tracked file was not progress")
	}
	c.RequireUnused(t)
}

func TestProgressReadIgnoresTheConfigurationOfANestedWorktree(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	c.Git(t, "worktree", "add", "-q", "--detach", filepath.Join(c.Repo, "work", "example-lane"), c.First)
	c.Touch(t, c.Repo, filepath.Join(c.Repo, "work", "example-lane"))
	read, err := ReadProgress(context.Background(), []string{c.Repo}, ReadPlan{})
	if err != nil || len(read.Unread) != 0 {
		t.Fatalf("read %+v, %v", read, err)
	}
	c.RequireUnused(t)
}

func TestChangesInsideASubmoduleAreNotProgressUntilCommitted(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	read := func() string {
		t.Helper()
		f, err := Fingerprint([]string{c.Repo})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	before := read()
	if err := os.WriteFile(filepath.Join(c.Submodule, "notes.txt"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Git(t, "-C", c.Submodule, "commit", "-q", "-a", "-m", "edit the example library")
	if !SameProgress(before, read()) {
		t.Fatal("a change inside a submodule counted as progress")
	}
	c.Git(t, "commit", "-q", "-m", "use the edited library", "--", "lib")
	if SameProgress(before, read()) {
		t.Fatal("committing the submodule's new commit was not progress")
	}
	c.RequireUnused(t)
}
