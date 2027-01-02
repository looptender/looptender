package state

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestReadProgressLeavesOutOnlyTheNamedPath(t *testing.T) {
	repo, run := gitRepo(t)
	real, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(real, "notes", "b.txt")
	if err := os.Mkdir(filepath.Dir(named), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(named, "one\n")
	write(filepath.Join(real, "b.txt"), "one\n")
	run(repo, nil, "add", "notes/b.txt", "b.txt")
	run(repo, nil, "commit", "-q", "-m", "more")
	read := func(except ...string) string {
		t.Helper()
		var is func(string) bool
		if len(except) > 0 {
			is = func(path string) bool {
				if folder, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
					path = filepath.Join(folder, filepath.Base(path))
				}
				return slices.Contains(except, path)
			}
		}
		r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Except: is})
		if err != nil || len(r.Unread) > 0 {
			t.Fatalf("%v %+v", err, r.Unread)
		}
		return r.Fingerprint
	}
	clean := read()
	if with := read(named); !SameProgress(clean, with) {
		t.Fatalf("an unchanged named path changed the reading:\n%s\n%s", clean, with)
	}
	outside := filepath.Join(t.TempDir(), "elsewhere.txt")
	if with := read(outside, filepath.Dir(real), real); !SameProgress(clean, with) {
		t.Fatalf("a path outside the tree, or the tree itself, changed the reading:\n%s\n%s", clean, with)
	}
	write(named, "two, changed\n")
	if plain := read(); SameProgress(clean, plain) {
		t.Fatal("a changed tracked file is not seen")
	}
	if with := read(named); !SameProgress(clean, with) {
		t.Fatalf("the named path still counts:\n%s\n%s", clean, with)
	}
	run(repo, nil, "add", "notes/b.txt")
	if with := read(named); !SameProgress(clean, with) {
		t.Fatalf("the named path counts once staged:\n%s\n%s", clean, with)
	}
	write(filepath.Join(real, "b.txt"), "two, changed\n")
	if with := read(named); SameProgress(clean, with) {
		t.Fatal("a file of the same name in another folder was left out too")
	}
	both := read(named, filepath.Join(real, "b.txt"))
	if neither := read(); !SameProgress(neither, both) {
		t.Fatalf("two matching names were left out, where nothing should be:\n%s\n%s", neither, both)
	}
	run(repo, nil, "commit", "-q", "-m", "keep both changes")
	run(repo, nil, "rm", "-q", "notes/b.txt")
	run(repo, nil, "commit", "-q", "-m", "remove the named file")
	if err := os.Remove(filepath.Dir(named)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(named, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(named, "work.txt")
	write(inside, "one\n")
	run(repo, nil, "add", "notes/b.txt/work.txt")
	run(repo, nil, "commit", "-q", "-m", "a folder takes the name")
	base := read(named)
	write(inside, "two, changed\n")
	if with := read(named); SameProgress(base, with) {
		t.Fatal("a folder that took the name hid the files under it")
	}
}

func TestReadProgressCarriesTheExceptionThroughTheDigestSeam(t *testing.T) {
	repo, _ := gitRepo(t)
	var carried, plain bool
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		if exceptOf(ctx) != nil {
			carried = true
		} else {
			plain = true
		}
		return treeDigest(ctx, tree)
	})
	if _, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Except: func(string) bool { return false }}); err != nil || !carried || plain {
		t.Fatalf("%v carried=%v plain=%v", err, carried, plain)
	}
	if _, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{}); err != nil || !plain {
		t.Fatalf("%v plain=%v", err, plain)
	}
}

func TestReadProgressAsksOnlyTheTreeThatHoldsTheFile(t *testing.T) {
	repo := worktreesRepo(t, 2)
	lane := filepath.Join(filepath.Dir(repo), "lane-1")
	if err := os.Mkdir(filepath.Join(lane, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	asked := map[string]bool{}
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		mu.Lock()
		asked[filepath.Base(tree)] = exceptOf(ctx) != nil
		mu.Unlock()
		return treeDigest(ctx, tree)
	})
	never := func(string) bool { return false }
	if _, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Except: never, ExceptIn: filepath.Join(lane, "notes", "plan.progress.md")}); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 3 || asked["project"] || asked["lane-0"] || !asked["lane-1"] {
		t.Fatalf("trees asked about the file: %v", asked)
	}
	asked = map[string]bool{}
	if _, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Except: never, ExceptIn: filepath.Join(t.TempDir(), "plan.progress.md")}); err != nil {
		t.Fatal(err)
	}
	for tree, was := range asked {
		if was {
			t.Fatalf("%s was asked about a file it does not hold", tree)
		}
	}
}
