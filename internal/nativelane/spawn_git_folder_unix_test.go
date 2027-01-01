//go:build unix

package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
)

func TestALaneIsNotCreatedFromAGitFolderTheAgentCanWrite(t *testing.T) {
	for name, laneGit := range map[string]bool{"worktree": false, "lane Git": true} {
		t.Run(name, func(t *testing.T) {
			dir := canonicalTemp(t)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			work := filepath.Join(dir, "work")
			repo, _ := personRepo(t, work, false)
			marks := filepath.Join(dir, "marks")
			hooks := filepath.Join(repo, ".git", "example-hooks")
			for _, d := range []string{marks, hooks, filepath.Join(repo, ".git", "info")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			mark := func(name string) string { return ": > '" + filepath.Join(marks, name) + "'" }
			for path, body := range map[string]string{
				filepath.Join(repo, "notes.txt"):                  "example\n",
				filepath.Join(repo, ".git", "info", "attributes"): "notes.txt filter=example\n",
				filepath.Join(hooks, "post-checkout"):             "#!/bin/sh\n" + mark("hook") + "\n",
			} {
				if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			runGitT(t, repo, "add", "notes.txt")
			runGitT(t, repo, "commit", "-q", "-m", "example notes")
			for key, value := range map[string]string{"core.hooksPath": hooks, "core.fsmonitor": mark("monitor"), "filter.example.smudge": mark("smudge") + "; cat", "filter.example.clean": mark("clean") + "; cat"} {
				runGitT(t, repo, "config", key, value)
			}
			at := time.Now().Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(repo, "notes.txt"), at, at); err != nil {
				t.Fatal(err)
			}
			runGitT(t, repo, "status", "--porcelain")
			runGitT(t, repo, "worktree", "add", "-q", "--detach", filepath.Join(dir, "control"))
			for _, name := range []string{"hook", "monitor", "smudge", "clean"} {
				if err := os.Remove(filepath.Join(marks, name)); err != nil {
					t.Fatalf("plain git commands did not use the example settings: %v", err)
				}
			}

			state := filepath.Join(dir, "state")
			if err := EnableWith(state, 3, 10, "codex", GitOptions{On: laneGit}); err != nil {
				t.Fatal(err)
			}
			d := (&fakeSpawn{}).deps(time.Now())
			d.Git = RunGit
			r := codexLaneRequest(t, state, repo, "docs", "main")
			r.LoopAgents = []config.Agent{{Adapter: "codex", Codex: &config.Codex{Workdir: work, Sandbox: CodexLaneSandbox}}}
			lane, err := Spawn(context.Background(), r, d)
			var exposed *codexreach.Exposure
			if laneGit {
				if err != nil {
					t.Fatal(err)
				}
				if b, err := os.ReadFile(filepath.Join(lane.Worktree, "notes.txt")); err != nil || string(b) != "example\n" {
					t.Fatalf("checked-out file %q, %v", b, err)
				}
			} else {
				if !errors.As(err, &exposed) || exposed.Root != work {
					t.Fatalf("got %v", err)
				}
				if _, err := os.Lstat(LaneDir(state, "docs")); !os.IsNotExist(err) {
					t.Fatalf("a refused lane left a folder: %v", err)
				}
			}
			used, err := os.ReadDir(marks)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range used {
				t.Errorf("the repository's %s setting was used", e.Name())
			}
		})
	}
}
