package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type Sparse struct {
	Tree    string
	Outside string
}

var SparseLayouts = map[string][]string{
	"folders":      {"set", "--cone", "--no-sparse-index", "inside"},
	"patterns":     {"set", "--no-cone", "--no-sparse-index", "/inside/"},
	"sparse index": {"set", "--cone", "--sparse-index", "inside"},
}

func SparseCheckout(t testing.TB, layout string, linked bool) Sparse {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	repo := filepath.Join(root, "example-app")
	for _, name := range []string{"inside", "outside"} {
		if err := os.MkdirAll(filepath.Join(repo, name), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{"one.txt", "two.txt"} {
			if err := os.WriteFile(filepath.Join(repo, name, file), []byte("example\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	run(t, repo, nil, "init", "-q")
	run(t, repo, nil, "add", ".")
	run(t, repo, nil, "commit", "-q", "-m", "example")
	s := Sparse{Tree: repo}
	if linked {
		s.Tree = filepath.Join(root, "example lane")
		run(t, repo, nil, "worktree", "add", "-q", "--detach", s.Tree)
	}
	run(t, s.Tree, nil, append([]string{"sparse-checkout"}, SparseLayouts[layout]...)...)
	s.Outside = filepath.Join(s.Tree, "outside", "one.txt")
	if _, err := os.Lstat(s.Outside); !os.IsNotExist(err) {
		t.Fatalf("a file outside the sparse folders is checked out: %v", err)
	}
	return s
}

func (s Sparse) WriteOutside(t testing.TB, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.Outside), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s Sparse) Status(t testing.TB) string {
	t.Helper()
	return run(t, s.Tree, []string{"GIT_OPTIONAL_LOCKS=0"}, "-c", "advice.sparseIndexExpanded=false", "status", "--porcelain")
}
