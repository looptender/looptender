package state

import (
	"context"
	"os"
	"path/filepath"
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
		r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Except: except})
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
}
