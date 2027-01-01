package gitexec

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitAt(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Example", "-c", "user.email=example@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(WithoutRepository(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func repositoryWithAWorktree(t *testing.T) (root, repo, tree string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, tree = filepath.Join(root, "example-app"), filepath.Join(root, "example lane")
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	gitAt(t, repo, "init", "-q")
	gitAt(t, repo, "commit", "-q", "--allow-empty", "-m", "example")
	gitAt(t, repo, "worktree", "add", "-q", "--detach", tree)
	return root, repo, tree
}

func TestTheSharedFolderIsTheRepositorysOwn(t *testing.T) {
	root, repo, tree := repositoryWithAWorktree(t)
	apart := filepath.Join(root, "apart")
	gitAt(t, root, "init", "-q", "--separate-git-dir", filepath.Join(root, "apart.git"), apart)
	gitAt(t, root, "clone", "-q", "--bare", repo, filepath.Join(root, "bare.git"))
	main := filepath.Join(repo, ".git")
	for dir, want := range map[string]Shared{
		repo:                            {Folder: main, Own: main, Top: repo},
		filepath.Join(repo, "docs"):     {Folder: main, Own: main, Top: repo},
		tree:                            {Folder: main, Own: filepath.Join(main, "worktrees", "example-lane"), Top: tree, Linked: true},
		apart:                           {Folder: filepath.Join(root, "apart.git"), Own: filepath.Join(root, "apart.git"), Top: apart},
		filepath.Join(root, "bare.git"): {Folder: filepath.Join(root, "bare.git"), Own: filepath.Join(root, "bare.git")},
	} {
		if got, err := SharedFolder(dir); err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", dir, got, err, want)
		}
	}
	if _, err := SharedFolder(filepath.Join(root, "missing")); !errors.Is(err, ErrNoGitFolder) {
		t.Fatalf("a missing folder: %v", err)
	}
}

func TestAWorktreeThatNamesAnotherSharedFolderIsRefused(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, root, repo, tree, own string){
		"another folder": func(t *testing.T, root, repo, tree, own string) {
			gitAt(t, root, "clone", "-q", "--bare", repo, filepath.Join(root, "other.git"))
			write(t, filepath.Join(own, "commondir"), filepath.Join(root, "other.git")+"\n")
		},
		"no folder": func(t *testing.T, root, repo, tree, own string) {
			if err := os.Remove(filepath.Join(own, "commondir")); err != nil {
				t.Fatal(err)
			}
		},
		"itself": func(t *testing.T, root, repo, tree, own string) { write(t, filepath.Join(own, "commondir"), ".\n") },
		"the repository names another": func(t *testing.T, root, repo, tree, own string) {
			gitAt(t, root, "clone", "-q", "--bare", repo, filepath.Join(root, "other.git"))
			write(t, filepath.Join(repo, ".git", "commondir"), filepath.Join(root, "other.git")+"\n")
		},
		"an unreadable pointer": func(t *testing.T, root, repo, tree, own string) { write(t, filepath.Join(tree, ".git"), "example\n") },
	} {
		t.Run(name, func(t *testing.T) {
			root, repo, tree := repositoryWithAWorktree(t)
			change(t, root, repo, tree, filepath.Join(repo, ".git", "worktrees", "example-lane"))
			var refused *Refusal
			if got, err := SharedFolder(tree); !errors.As(err, &refused) {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
