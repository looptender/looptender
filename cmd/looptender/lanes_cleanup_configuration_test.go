package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/gittest"
	"github.com/looptender/looptender/internal/testtemp"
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
	testtemp.Elsewhere(t)
	f := gittest.FreshWorktreeWithAContentFilter(t)
	personalSettings(t, "filter.example.clean", "tr A-Z a-z")
	reach := codexreach.Of(config.Agent{Codex: &config.Codex{Workdir: f.Repo, Sandbox: config.CodexWorkspaceWrite}})
	if err := gitWorktreeRemove(context.Background(), reach, f.Repo, f.Tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.Tree); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the fresh worktree is still there: %v", err)
	}
}

func TestWorktreeRemovalKeepsAWorktreeWhoseFilterIsInATemporaryFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the example filter is a shell script")
	}
	temporary := testtemp.Elsewhere(t)
	f := gittest.FreshWorktreeWithAContentFilter(t)
	filter := filepath.Join(temporary, "example-filter")
	if err := os.WriteFile(filter, []byte("#!/bin/sh\nexec tr A-Z a-z\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	personalSettings(t, "filter.example.clean", filter)
	reach := codexreach.Of(config.Agent{Codex: &config.Codex{Workdir: f.Repo, Sandbox: config.CodexWorkspaceWrite}})
	var refused *gitexec.Refusal
	if err := gitWorktreeRemove(context.Background(), reach, f.Repo, f.Tree); !errors.As(err, &refused) || !strings.Contains(refused.Error(), temporary) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(f.Tree); err != nil {
		t.Fatal(err)
	}
	if err := gitWorktreeRemove(context.Background(), codexreach.Set{}, f.Repo, f.Tree); err != nil {
		t.Fatalf("without a sandboxed agent: %v", err)
	}
}

func TestACleanupAssumesACodexThreadWritesTheTemporaryFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the example filter is a shell script")
	}
	temporary := testtemp.Elsewhere(t)
	f := gittest.FreshWorktreeWithAContentFilter(t)
	programs := t.TempDir()
	for _, folder := range []string{temporary, programs} {
		if err := os.WriteFile(filepath.Join(folder, "example-filter"), []byte("#!/bin/sh\nexec tr A-Z a-z\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Loop: config.Loop{Agent: config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_example"}}}}
	inventory := func(provider string) transferInventory {
		return transferInventory{Target: inventoryThread{Provider: "claude-code", Path: t.TempDir()}, Lanes: []inventoryThread{{Provider: provider, Path: t.TempDir()}}}
	}
	clean := func(inv transferInventory) laneCleanupOutcome {
		reach := cleanupReach(cfg, inv)
		return runLaneCleanup(context.Background(), laneCleanupSpec{Worktrees: []laneCleanupWorktree{{Path: f.Tree}}},
			laneDiskInventory{Worktrees: []laneDiskWorktree{{Path: f.Tree, Repository: 1, Reclaimable: true}}}, map[int]string{1: f.Repo},
			func(ctx context.Context, repo, path string) error { return gitWorktreeRemove(ctx, reach, repo, path) })
	}
	for command, words := range map[string]string{
		filepath.Join(temporary, "example-filter"):                                                          "Set filter.example.clean to a program",
		filepath.Join(programs, "example-filter") + " --rules=" + filepath.Join(temporary, "example.rules"): "change the argument in filter.example.clean",
	} {
		personalSettings(t, "filter.example.clean", command)
		o := clean(inventory("codex"))
		if len(o.Kept) != 1 || !strings.Contains(o.Kept[0], "assumes this loop's Codex threads in BB can write") || !strings.Contains(o.Kept[0], words) {
			t.Fatalf("%q: kept %q", command, o.Kept)
		}
	}
	if o := clean(inventory("claude-code")); len(o.Kept) != 0 || o.Worktrees != 1 {
		t.Fatalf("without a Codex thread: %+v", o)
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

func personalSettings(t *testing.T, pairs ...string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", file)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for i := 0; i < len(pairs); i += 2 {
		if out, err := exec.Command("git", "config", "--file", file, pairs[i], pairs[i+1]).CombinedOutput(); err != nil {
			t.Fatalf("git config: %v %s", err, out)
		}
	}
}

func TestWorktreeRemovalFollowsTheRepositoryNotTheWorktreesFolder(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(t *testing.T, c gittest.Configured, own, mark string)
		removed bool
	}{
		"unchanged": {func(*testing.T, gittest.Configured, string, string) {}, true},
		"another shared folder": {func(t *testing.T, c gittest.Configured, own, mark string) {
			other := filepath.Join(t.TempDir(), "other.git")
			if err := os.CopyFS(other, os.DirFS(filepath.Join(c.Repo, ".git"))); err != nil {
				t.Fatal(err)
			}
			c.Git(t, "config", "--file", filepath.Join(other, "config"), "filter.example.clean", mark)
			if err := os.WriteFile(filepath.Join(own, "commondir"), []byte(other+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, false},
		"settings of its own": {func(t *testing.T, c gittest.Configured, own, mark string) {
			c.Git(t, "config", "extensions.worktreeConfig", "true")
			c.Git(t, "config", "--file", filepath.Join(own, "config.worktree"), "filter.example.clean", mark)
		}, false},
		"a sparse checkout": {func(t *testing.T, c gittest.Configured, own, mark string) {
			c.Git(t, "config", "extensions.worktreeConfig", "true")
			c.Git(t, "config", "--file", filepath.Join(own, "config.worktree"), "core.sparseCheckout", "true")
		}, true},
		"settings it does not read": {func(t *testing.T, c gittest.Configured, own, mark string) {
			c.Git(t, "config", "--file", filepath.Join(own, "config.worktree"), "filter.example.clean", mark)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			c := gittest.RepositoryWithItsOwnConfiguration(t)
			tree, ran := filepath.Join(t.TempDir(), "example-lane"), filepath.Join(t.TempDir(), "ran")
			c.Git(t, "worktree", "add", "-q", "--detach", tree, c.First)
			tc.change(t, c, filepath.Join(c.Repo, ".git", "worktrees", "example-lane"), ": > '"+filepath.ToSlash(ran)+"'; cat")
			c.Touch(t, tree)
			err := gitWorktreeRemove(context.Background(), codexreach.Set{}, c.Repo, tree)
			var refused *gitexec.Refusal
			if tc.removed && err != nil || !tc.removed && !errors.As(err, &refused) {
				t.Fatalf("got %v", err)
			}
			if _, err := os.Lstat(tree); os.IsNotExist(err) != tc.removed {
				t.Fatalf("the worktree: %v", err)
			}
			if _, err := os.Lstat(ran); !os.IsNotExist(err) {
				t.Fatalf("the worktree's own filter ran: %v", err)
			}
			c.RequireUnused(t)
		})
	}
}

func TestWorktreeRemovalRunsOnlyAPersonsFilterThatStandsAlone(t *testing.T) {
	for command, runs := range map[string]bool{
		"tr a-z a-z":              true,
		"make -s clean-filter":    false,
		"python3 -m clean_filter": false,
		"sh tools/clean.sh":       false,
		"TREE/tools/clean.sh":     false,
		"REPO/tools/clean.sh":     false,
	} {
		for _, touched := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, touched %t", command, touched), func(t *testing.T) {
				c := gittest.RepositoryWithItsOwnConfiguration(t)
				tree, ran := filepath.Join(t.TempDir(), "example-lane"), filepath.Join(t.TempDir(), "ran")
				mark := ": > '" + filepath.ToSlash(ran) + "'"
				for path, body := range map[string]string{
					"tools/clean.sh":  "#!/bin/sh\n" + mark + "; cat\n",
					"Makefile":        "clean-filter:\n\t@" + mark + "; cat\n",
					"clean_filter.py": "import sys\nopen('" + filepath.ToSlash(ran) + "', 'w')\nsys.stdout.write(sys.stdin.read())\n",
				} {
					file := filepath.Join(c.Repo, path)
					if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file, []byte(body), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				c.Git(t, "rm", "-q", "-r", "--cached", "lib", ".gitmodules")
				c.Git(t, "add", "tools", "Makefile", "clean_filter.py")
				c.Git(t, "commit", "-q", "-m", "add example tools")
				c.Git(t, "worktree", "add", "-q", "--detach", tree)
				personalSettings(t, "filter.example.clean", strings.NewReplacer("TREE", filepath.ToSlash(tree), "REPO", filepath.ToSlash(c.Repo)).Replace(command))
				if touched {
					c.Touch(t, tree)
				} else if at := time.Now().Add(time.Minute); os.Chtimes(filepath.Join(c.Repo, ".git", "worktrees", "example-lane", "index"), at, at) != nil {
					t.Fatal("the index could not be made newer than its files")
				}
				err := gitWorktreeRemove(context.Background(), codexreach.Set{}, c.Repo, tree)
				var refused *gitexec.Refusal
				if removed := runs || !touched; removed && err != nil || !removed && (!errors.As(err, &refused) || !strings.Contains(refused.Fix, "filter.example.clean")) {
					t.Fatalf("got %v", err)
				}
				if _, err := os.Lstat(ran); !os.IsNotExist(err) {
					t.Fatalf("a file of the repository ran: %v", err)
				}
				c.RequireUnused(t)
			})
		}
	}
}
