package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/gittest"
)

func TestAFreshWorktreeWithAContentFilterHasNoChanges(t *testing.T) {
	f := gittest.FreshWorktreeWithAContentFilter(t)
	counts := func(want int) {
		t.Helper()
		for name, count := range map[string]func(context.Context, string) (int, error){"tracked": DirtyCount, "all": ChangedCount} {
			if n, err := count(context.Background(), f.Tree); err != nil || n != want {
				t.Fatalf("%s changes: %d, %v; want %d", name, n, err, want)
			}
		}
	}
	read := func() string {
		t.Helper()
		print, err := Fingerprint([]string{f.Tree})
		if err != nil {
			t.Fatal(err)
		}
		return print
	}
	counts(0)
	counts(0)
	before := read()
	f.RequireFilterUnused(t)
	if out := f.Status(t); out != "" {
		t.Fatalf("git status reports %q", out)
	}
	counts(0)
	if !SameProgress(before, read()) {
		t.Fatal("a plain git status in the worktree counted as progress")
	}
	if err := os.WriteFile(filepath.Join(f.Tree, "one.bin"), []byte("EDITED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	counts(1)
	if SameProgress(before, read()) {
		t.Fatal("an edited filtered file was not progress")
	}
	f.RequireFilterUnused(t)
}

func TestAnEditInAFreshWorktreeWithAContentFilterIsSeen(t *testing.T) {
	f := gittest.FreshWorktreeWithAContentFilter(t)
	for _, name := range []string{"two words.bin", "plain.txt"} {
		if err := os.WriteFile(filepath.Join(f.Tree, name), []byte("EDITED\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := DirtyCount(context.Background(), f.Tree); err != nil || n != 2 {
		t.Fatalf("%d changes, %v; want 2", n, err)
	}
	f.RequireFilterUnused(t)
}

func TestAStagedRenameCountsAsTwoChanges(t *testing.T) {
	repo, run := gitRepo(t)
	run(repo, nil, "mv", "a.txt", "b.txt")
	if n, err := ChangedCount(context.Background(), repo); err != nil || n != 2 {
		t.Fatalf("%d changes, %v; want 2", n, err)
	}
}
