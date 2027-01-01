//go:build unix

package nativelane

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreatingALaneRunsCheckoutFiltersAndNoHooks(t *testing.T) {
	for name, laneGit := range map[string]bool{"worktree": false, "lane Git": true} {
		t.Run(name, func(t *testing.T) {
			dir := canonicalTemp(t)
			global := filepath.Join(dir, "gitconfig")
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			repo, _ := personRepo(t, dir, false)
			hooks, ran := filepath.Join(repo, "example-hooks"), filepath.Join(dir, "hook-ran")
			if err := os.Mkdir(hooks, 0o700); err != nil {
				t.Fatal(err)
			}
			for path, body := range map[string]string{
				filepath.Join(hooks, "post-checkout"):         "#!/bin/sh\n: > '" + ran + "'\n",
				filepath.Join(hooks, "reference-transaction"): "#!/bin/sh\n: > '" + ran + "'\n",
				filepath.Join(repo, ".gitattributes"):         "notes.txt filter=example\n",
				filepath.Join(repo, "notes.txt"):              "stored\n",
			} {
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			runGitT(t, repo, "add", ".")
			runGitT(t, repo, "commit", "-q", "-m", "fictional hooks")
			runGitT(t, repo, "config", "--file", global, "core.hooksPath", hooks)
			runGitT(t, repo, "config", "--file", global, "filter.example.smudge", "sed s/stored/filtered/")
			runGitT(t, repo, "config", "core.hooksPath", "example-hooks")
			runGitT(t, repo, "branch", "example-control")
			if err := os.Remove(ran); err != nil {
				t.Fatalf("a plain git command did not run the example hook: %v", err)
			}

			state := filepath.Join(dir, "state")
			if err := EnableWith(state, 3, 10, "codex", GitOptions{On: laneGit}); err != nil {
				t.Fatal(err)
			}
			d := (&fakeSpawn{}).deps(time.Now())
			d.Git = RunGit
			lane, err := Spawn(t.Context(), codexLaneRequest(t, state, repo, "docs", "main"), d)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Errorf("creating the lane ran a hook: %v", err)
			}
			if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "filtered\n" {
				t.Errorf("checked-out file %q, %v", b, err)
			}
		})
	}
}
