package state

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/gittest"
	"github.com/looptender/looptender/internal/userdir"
)

func folderState(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := fmt.Sprintf("%v %d %d", info.Mode(), info.Size(), info.ModTime().UnixNano())
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += fmt.Sprintf(" %x", sha256.Sum256(b))
		}
		files[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestReadingProgressWritesNothingInTheRepository(t *testing.T) {
	c := gittest.RepositoryWithItsOwnConfiguration(t)
	c.Git(t, "update-index", "--split-index")
	c.Touch(t, c.Repo)
	before := folderState(t, c.Repo)
	if _, err := Fingerprint([]string{c.Repo}); err != nil {
		t.Fatal(err)
	}
	if n, err := ChangedCount(context.Background(), c.Repo); err != nil || n != 0 {
		t.Fatalf("%d changes, %v", n, err)
	}
	if after := folderState(t, c.Repo); !maps.Equal(before, after) {
		for path, was := range before {
			if after[path] != was {
				t.Errorf("%s changed from %s to %s", path, was, after[path])
			}
		}
		t.Fatalf("%d entries before, %d after", len(before), len(after))
	}
	c.RequireUnused(t)
	views, err := userdir.State(gitexec.ViewsDirName)
	if err != nil {
		t.Fatal(err)
	}
	if left, err := filepath.Glob(filepath.Join(views, "read-*")); err != nil || len(left) != 0 {
		t.Fatalf("left %v behind, %v", left, err)
	}
}

func writeInfo(t *testing.T, repo, name, body string) {
	t.Helper()
	dir := filepath.Join(repo, ".git", "info")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadThroughAPrivateFolderMatchesTheRepository(t *testing.T) {
	kinds := map[string]func(t *testing.T, repo string, run func(string, []string, ...string)) string{
		"plain": func(_ *testing.T, repo string, _ func(string, []string, ...string)) string { return repo },
		"packed": func(_ *testing.T, repo string, run func(string, []string, ...string)) string {
			run(repo, nil, "gc", "-q")
			return repo
		},
		"split index": func(_ *testing.T, repo string, run func(string, []string, ...string)) string {
			run(repo, nil, "update-index", "--split-index")
			return repo
		},
		"line endings": func(_ *testing.T, repo string, run func(string, []string, ...string)) string {
			run(repo, nil, "config", "core.autocrlf", "true")
			return repo
		},
		"linked worktree": func(_ *testing.T, repo string, run func(string, []string, ...string)) string {
			tree := filepath.Join(filepath.Dir(repo), "example [lane]")
			run(repo, nil, "worktree", "add", "-q", "-b", "example-lane", tree)
			run(tree, nil, "update-index", "--split-index")
			return tree
		},
		"own excludes": func(t *testing.T, repo string, _ func(string, []string, ...string)) string {
			writeInfo(t, repo, "exclude", "loose.txt\n")
			return repo
		},
		"linked excludes": func(t *testing.T, repo string, _ func(string, []string, ...string)) string {
			target, link := filepath.Join(filepath.Dir(repo), "patterns"), filepath.Join(repo, ".git", "info", "exclude")
			if err := os.WriteFile(target, []byte("loose.txt\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(link)
			if err := os.Symlink(target, link); err != nil {
				t.Skip("symbolic links are not available")
			}
			return repo
		},
		"own attributes": func(t *testing.T, repo string, run func(string, []string, ...string)) string {
			tree := filepath.Join(filepath.Dir(repo), "example-lane")
			run(repo, nil, "worktree", "add", "-q", "--detach", tree)
			writeInfo(t, repo, "attributes", "*.txt eol=crlf\n")
			return tree
		},
		"attributes file": func(t *testing.T, repo string, run func(string, []string, ...string)) string {
			file := filepath.Join(filepath.Dir(repo), "attributes")
			if err := os.WriteFile(file, []byte("*.txt eol=crlf\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			run(repo, nil, "config", "core.attributesFile", filepath.ToSlash(file))
			return repo
		},
		"excludes file": func(t *testing.T, repo string, run func(string, []string, ...string)) string {
			if err := os.WriteFile(filepath.Join(repo, "example patterns"), []byte("loose.txt\nexample*\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			run(repo, nil, "config", "core.excludesFile", "example patterns")
			return repo
		},
		"personal patterns": func(t *testing.T, repo string, _ func(string, []string, ...string)) string {
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			if err := os.Mkdir(filepath.Join(dir, "git"), 0o700); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"ignore": "loose.txt\n", "attributes": "*.txt eol=crlf\n"} {
				if err := os.WriteFile(filepath.Join(dir, "git", name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			return repo
		},
		"shared objects": func(_ *testing.T, repo string, run func(string, []string, ...string)) string {
			tree := filepath.Join(filepath.Dir(repo), "shared")
			run(repo, nil, "clone", "-q", "--shared", repo, tree)
			return tree
		},
	}
	for name, prepare := range kinds {
		t.Run(name, func(t *testing.T) {
			repo, run := gitRepo(t)
			for _, file := range []string{"b.txt", "c.txt", "d.txt"} {
				if err := os.WriteFile(filepath.Join(repo, file), []byte("one\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run(repo, nil, "add", ".")
			run(repo, nil, "commit", "-q", "-m", "more")
			tree := prepare(t, repo, run)
			os.WriteFile(filepath.Join(tree, "a.txt"), []byte("two\n"), 0o600)
			os.WriteFile(filepath.Join(tree, "b.txt"), []byte("one\r\n"), 0o600)
			os.WriteFile(filepath.Join(tree, "new.txt"), []byte("new\n"), 0o600)
			os.WriteFile(filepath.Join(tree, "loose.txt"), []byte("loose\n"), 0o600)
			os.Remove(filepath.Join(tree, "c.txt"))
			run(tree, nil, "add", "new.txt")
			cmd := exec.Command("git", "-C", tree, "--no-optional-locks", "status", "--porcelain", "--no-renames", "--untracked-files=normal")
			want, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			view, err := openView(context.Background(), tree)
			if err != nil {
				t.Fatal(err)
			}
			defer view.Close()
			got, err := gitStatus(context.Background(), tree, view, "--untracked-files=normal")
			if err != nil || got != strings.TrimRight(string(want), "\n") || got == "" {
				t.Fatalf("got %q, %v; git says %q", got, err, want)
			}
		})
	}
}

func TestAnEditInTheSameInstantAsTheIndexIsSeen(t *testing.T) {
	repo, run := gitRepo(t)
	run(repo, nil, "config", "core.trustctime", "false")
	name, index := filepath.Join(repo, "a.txt"), filepath.Join(repo, ".git", "index")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{name, index} {
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := DirtyCount(context.Background(), repo); err != nil || n != 1 {
		t.Fatalf("%d changes, %v", n, err)
	}
}

func TestARefreshedIndexIsKeptForTheNextReadAndReplacedWhenTheRepositoryChanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	repo, run := gitRepo(t)
	name := filepath.Join(repo, "a.txt")
	views, err := userdir.State(gitexec.ViewsDirName)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := DirtyCount(context.Background(), repo); err != nil || n != 0 {
		t.Fatalf("%d changes, %v", n, err)
	}
	if _, err := os.Lstat(filepath.Dir(views)); !os.IsNotExist(err) {
		t.Fatalf("a read before anything is set up left a state folder: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(views), 0o700); err != nil {
		t.Fatal(err)
	}
	kept := func(changes int) string {
		t.Helper()
		if n, err := DirtyCount(context.Background(), repo); err != nil || n != changes {
			t.Fatalf("%d changes, %v; want %d", n, err, changes)
		}
		found, err := filepath.Glob(filepath.Join(views, "index-*"))
		if err != nil || len(found) > 1 {
			t.Fatalf("kept %v, %v", found, err)
		}
		if len(found) == 0 {
			return ""
		}
		return found[0]
	}
	touched := time.Now().Add(-time.Hour)
	if err := os.Chtimes(name, touched, touched); err != nil {
		t.Fatal(err)
	}
	first := kept(0)
	was, err := os.Stat(first)
	if err != nil {
		t.Fatalf("the refreshed index was not kept: %v", err)
	}
	if next := kept(0); next != first {
		t.Fatalf("the next read kept %q, not %q", next, first)
	}
	if is, err := os.Stat(first); err != nil || !is.ModTime().Equal(was.ModTime()) {
		t.Fatalf("the next read refreshed the kept index again: %v", err)
	}
	if err := os.WriteFile(name, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept(1)
	run(repo, nil, "commit", "-q", "-a", "-m", "two")
	if err := os.Chtimes(name, touched, touched); err != nil {
		t.Fatal(err)
	}
	if second := kept(0); second == "" || second == first {
		t.Fatalf("kept %q after the repository's index changed, was %q", second, first)
	}
}
