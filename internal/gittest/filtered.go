package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type Filtered struct {
	Repo string
	Tree string
	used string
}

func FreshWorktreeWithAContentFilter(t testing.TB) Filtered {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	f := Filtered{Repo: filepath.Join(root, "example-app"), Tree: filepath.Join(root, "example lane"), used: filepath.Join(root, "used")}
	if err := os.Mkdir(f.Repo, 0o700); err != nil {
		t.Fatal(err)
	}
	run(t, f.Repo, nil, "init", "-q")
	run(t, f.Repo, nil, "config", "filter.example.clean", "tr A-Z a-z")
	run(t, f.Repo, nil, "config", "filter.example.smudge", "tr a-z A-Z")
	for name, body := range map[string]string{".gitattributes": "*.bin filter=example\n", "one.bin": "ONE\n", "two words.bin": "TWO\n", "three.bin": "THREE\n", "plain.txt": "plain\n"} {
		if err := os.WriteFile(filepath.Join(f.Repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run(t, f.Repo, nil, "add", ".")
	run(t, f.Repo, nil, "commit", "-q", "-m", "example")
	run(t, f.Repo, nil, "worktree", "add", "-q", "--detach", f.Tree)
	index := strings.TrimSpace(run(t, f.Tree, nil, "rev-parse", "--path-format=absolute", "--git-path", "index"))
	info, err := os.Stat(filepath.Join(f.Tree, "one.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(index, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	run(t, f.Repo, nil, "config", "filter.example.clean", ": > '"+filepath.ToSlash(f.used)+"'; tr A-Z a-z")
	return f
}

func (f Filtered) RequireFilterUnused(t testing.TB) {
	t.Helper()
	if _, err := os.Lstat(f.used); !os.IsNotExist(err) {
		t.Fatalf("the content filter ran: %v", err)
	}
}

func (f Filtered) Status(t testing.TB) string {
	t.Helper()
	out := run(t, f.Tree, nil, "status", "--porcelain")
	if err := os.Remove(f.used); err != nil {
		t.Fatalf("a plain git status did not run the content filter: %v", err)
	}
	return out
}
