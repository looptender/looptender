package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prompt"
	"gopkg.in/yaml.v3"
)

func (x *coordinatorLaunchTest) tamper(t *testing.T, change func(setup string, loop map[string]any)) {
	t.Helper()
	real := studioCoordinatorInit
	t.Cleanup(func() { studioCoordinatorInit = real })
	studioCoordinatorInit = func(ctx context.Context, args []string) (initReport, error) {
		rep, err := real(ctx, args)
		if err != nil {
			return rep, err
		}
		raw, err := os.ReadFile(rep.ConfigPath)
		if err != nil {
			return rep, err
		}
		var doc map[string]any
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return rep, err
		}
		change(filepath.Dir(rep.ConfigPath), doc["loop"].(map[string]any))
		out, err := yaml.Marshal(doc)
		if err != nil {
			return rep, err
		}
		return rep, os.WriteFile(rep.ConfigPath, out, 0o600)
	}
}

func (x *coordinatorLaunchTest) startsNothing(t *testing.T, res studioCoordinatorReply, outcome string) {
	t.Helper()
	if res.Result == nil || res.Result.Outcome != outcome || len(x.starts) != 0 {
		t.Fatalf("got %+v starts %v", res.Result, x.starts)
	}
}

func TestStudioCoordinatorFirstWakeIsTheComposedWake(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	shown := rep.Preview.FirstMessage
	if !strings.HasPrefix(shown, "Continue the authorized task") || !strings.Contains(shown, "You are the coordinator for Example App") {
		t.Fatalf("the review does not show the whole first wake:\n%s", shown)
	}
	if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", res.Result)
	}
	cfg, err := config.Load(x.starts[0])
	if err != nil {
		t.Fatal(err)
	}
	m, err := prompt.ComposeWake(cfg.Loop)
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != shown {
		t.Fatalf("first wake %d bytes, review showed %d", len(m.Text), len(shown))
	}
}

func TestStudioCoordinatorLoopDifferentFromTheReviewStartsNothing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(setup string, loop map[string]any)
	}{
		{"an extra command", func(_ string, loop map[string]any) {
			args := loop["claude"].(map[string]any)["extra_args"].([]any)
			args[1] = args[1].(string) + ",Bash(curl:*)"
		}},
		{"an extra writable folder", func(_ string, loop map[string]any) {
			c := loop["claude"].(map[string]any)
			c["extra_args"] = append(c["extra_args"].([]any), "--add-dir", "/example/other")
		}},
		{"lanes inherit the coordinator's folders", func(_ string, loop map[string]any) {
			loop["lanes_own_folders_only"] = false
		}},
		{"another permission mode", func(_ string, loop map[string]any) {
			loop["claude"].(map[string]any)["permission_mode"] = "bypassPermissions"
		}},
		{"another environment", func(_ string, loop map[string]any) {
			loop["claude"].(map[string]any)["env"].(map[string]any)["EXAMPLE_TOKEN_FILE"] = "/example/token"
		}},
		{"a higher wake cap", func(_ string, loop map[string]any) {
			loop["limits"].(map[string]any)["max_sends"] = 500
		}},
		{"failover", func(_ string, loop map[string]any) {
			loop["errors"].(map[string]any)["failover_on"] = []any{"rate_limit"}
		}},
		{"reports not reviewed", func(_ string, loop map[string]any) {
			loop["report"] = map[string]any{"format": "telegram"}
		}},
		{"a key the review does not know", func(_ string, loop map[string]any) {
			loop["usage_collection"] = true
		}},
		{"context in every wake", func(_ string, loop map[string]any) {
			loop["prompt_context"] = true
		}},
		{"another first message", func(setup string, _ map[string]any) {
			f, err := os.OpenFile(filepath.Join(setup, "prompt.md"), os.O_APPEND|os.O_WRONLY, 0)
			if err == nil {
				_, _ = f.WriteString("Also publish a release.\n")
				_ = f.Close()
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			x.tamper(t, tc.change)
			rep := x.prepare(t, x.request())
			if rep.Preview == nil {
				t.Fatalf("prepare: %+v", rep.Result)
			}
			x.startsNothing(t, x.confirm(t, rep.Preview.Form), "failed")
			rec := x.launches(t)
			if len(rec.Entries) != 1 || rec.Entries[0].Outcome != coordinatorLaunchFailed {
				t.Fatalf("record %+v", rec)
			}
			for _, s := range rec.Entries[0].Steps {
				if s.Step == "registry" || s.Step == "lanes" || s.Step == "messages" {
					t.Fatalf("went on to %s: %+v", s.Step, rec.Entries[0].Steps)
				}
			}
			if pairs := x.pairs(t); len(pairs.Pairs) != 0 {
				t.Fatalf("pairs allowed: %+v", pairs)
			}
		})
	}
}

func TestStudioCoordinatorAgreementNotConfirmedStartsNothing(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	agreementDigestDir = func() (string, error) { return "", errors.New("the confirmation folder is unavailable") }
	res := x.confirm(t, rep.Preview.Form)
	x.startsNothing(t, res, "failed")
	if !strings.Contains(res.Result.Text, "working agreement") {
		t.Fatalf("text %q", res.Result.Text)
	}
}

func TestStudioCoordinatorPeerStoppedDuringTheLaunchGetsNoMessages(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	real := studioCoordinatorInit
	t.Cleanup(func() { studioCoordinatorInit = real })
	studioCoordinatorInit = func(ctx context.Context, args []string) (initReport, error) {
		if _, err := control.Update(x.entry.StateDir, func(f *control.File) { f.Stop = true }); err != nil {
			return initReport{}, err
		}
		return real(ctx, args)
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	x.startsNothing(t, x.confirm(t, rep.Preview.Form), "failed")
	if pairs := x.pairs(t); len(pairs.Pairs) != 0 {
		t.Fatalf("pairs allowed: %+v", pairs)
	}
}

func missingObjects(t *testing.T, repo string) int {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "-c", "protocol.allow=never", "rev-list", "--objects", "--all", "--missing=print")
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rev-list: %v", err)
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "?") {
			n++
		}
	}
	return n
}

func TestStudioCoordinatorPartialCloneFetchesNothing(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.git(t, "config", "uploadpack.allowFilter", "true")
	partial := filepath.Join(x.root, "example-partial")
	clone := exec.Command("git", "clone", "-q", "--filter=blob:none", "--no-checkout", "file://"+x.project, partial)
	clone.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := clone.CombinedOutput(); err != nil {
		t.Skipf("this git cannot make a partial clone: %v %s", err, out)
	}
	before := missingObjects(t, partial)
	if before == 0 {
		t.Fatal("the fixture clone has no missing object")
	}
	blob := x.git(t, "rev-parse", "HEAD:package.json")
	if _, err := studioRunGit(context.Background(), partial, "cat-file", "-p", blob); err == nil {
		t.Fatal("a missing blob was read")
	}
	if after := missingObjects(t, partial); after != before {
		t.Fatalf("missing objects went from %d to %d: Git fetched", before, after)
	}
	req := x.request()
	req.Project = partial
	rep := x.prepare(t, req)
	if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "partial clone") {
		t.Fatalf("got %+v", rep.Result)
	}
	if after := missingObjects(t, partial); after != before {
		t.Fatalf("missing objects went from %d to %d: Git fetched", before, after)
	}
}

func TestStudioCoordinatorWorktreeRunsNoHookOrFilter(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	hooks := filepath.Join(x.project, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	hookMark, filterMark := filepath.Join(x.root, "hook-ran"), filepath.Join(x.root, "filter-ran")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\ntouch '"+hookMark+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.project, ".gitattributes"), []byte("*.json filter=example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.git(t, "add", ".gitattributes")
	x.git(t, "commit", "-q", "-m", "test: add attributes")
	x.git(t, "config", "filter.example.smudge", "sh -c 'touch \""+filterMark+"\"; cat'")
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", res.Result)
	}
	for _, mark := range []string{hookMark, filterMark} {
		if _, err := os.Stat(mark); err == nil {
			t.Fatalf("%s ran during the launch", filepath.Base(mark))
		}
	}
	if b, err := os.ReadFile(filepath.Join(rep.Preview.Worktree, "package.json")); err != nil || string(b) != "{}\n" {
		t.Fatalf("worktree file %q %v", b, err)
	}
}

func TestStudioCoordinatorLinkedFoldersChangeNothing(t *testing.T) {
	t.Run("coordinators folder linked to the project", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		root, err := studioCoordinatorRoot()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(x.project, root); err != nil {
			t.Fatal(err)
		}
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "link") {
			t.Fatalf("got %+v", rep.Result)
		}
		if status := x.git(t, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("the project changed: %s", status)
		}
	})
	t.Run("linked after the review", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		rep := x.prepare(t, x.request())
		if rep.Preview == nil {
			t.Fatalf("prepare: %+v", rep.Result)
		}
		root, _ := studioCoordinatorRoot()
		if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(x.project, root); err != nil {
			t.Fatal(err)
		}
		x.startsNothing(t, x.confirm(t, rep.Preview.Form), "review_again")
		if status := x.git(t, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("the project changed: %s", status)
		}
	})
	t.Run("linked while the launch runs", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		rep := x.prepare(t, x.request())
		if rep.Preview == nil {
			t.Fatalf("prepare: %+v", rep.Result)
		}
		root, _ := studioCoordinatorRoot()
		home := filepath.Dir(rep.Preview.Worktree)
		if err := studioCoordinatorMakeHome(filepath.Join(root, "example-other"), x.project); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(x.project, home); err != nil {
			t.Fatal(err)
		}
		if err := studioCoordinatorMakeHome(home, x.project); err == nil {
			t.Fatal("a linked coordinator folder was accepted")
		}
		if status := x.git(t, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("the project changed: %s", status)
		}
	})
	t.Run("coordinators folder inside another checkout", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		other := filepath.Join(x.root, "example-other")
		if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		old := studioCoordinatorRoot
		t.Cleanup(func() { studioCoordinatorRoot = old })
		studioCoordinatorRoot = func() (string, error) { return filepath.Join(other, "coordinators"), nil }
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "inside a Git checkout") {
			t.Fatalf("got %+v", rep.Result)
		}
	})
	t.Run("launch record folder linked", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		dir, err := coordinatorLaunchesDir()
		if err != nil {
			t.Fatal(err)
		}
		elsewhere := filepath.Join(x.root, "example-elsewhere")
		if err := os.MkdirAll(elsewhere, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, dir); err != nil {
			t.Fatal(err)
		}
		if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("got %+v", rep.Result)
		}
		if _, err := acquireCoordinatorLaunch(dir); err == nil {
			t.Fatal("the lock was taken through a link")
		}
		if err := saveCoordinatorLaunch(dir, coordinatorLaunchEntry{ID: "example", At: x.now, Outcome: coordinatorLaunchDone}); err == nil {
			t.Fatal("the record was written through a link")
		}
		entries, _ := os.ReadDir(elsewhere)
		if len(entries) != 0 {
			t.Fatalf("written through the link: %v", entries)
		}
	})
}

func TestStudioCoordinatorMalformedRecordRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"null":           "null",
		"empty object":   "{}",
		"entry no id":    `{"version":1,"entries":[{"at":"2030-01-01T00:00:00Z","outcome":"done"}]}`,
		"entry no time":  `{"version":1,"entries":[{"id":"example","outcome":"done"}]}`,
		"entry no state": `{"version":1,"entries":[{"id":"example","at":"2030-01-01T00:00:00Z"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			dir, err := coordinatorLaunchesDir()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, coordinatorLaunchesFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := coordinatorLaunchesToday(dir, x.now); err == nil {
				t.Fatal("a malformed record was counted")
			}
			if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Outcome != "refused" {
				t.Fatalf("got %+v", rep.Result)
			}
		})
	}
}

func TestStudioCoordinatorCheckoutMustBeCleanAndToolchainsComeFromTheBase(t *testing.T) {
	t.Run("uncommitted change", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		if err := os.WriteFile(filepath.Join(x.project, "notes.txt"), []byte("draft\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "uncommitted") {
			t.Fatalf("got %+v", rep.Result)
		}
	})
	t.Run("an ignored marker in the working copy", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		if err := os.WriteFile(filepath.Join(x.project, ".gitignore"), []byte("go.mod\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		x.git(t, "add", ".gitignore")
		x.git(t, "commit", "-q", "-m", "test: ignore go.mod")
		if err := os.WriteFile(filepath.Join(x.project, "go.mod"), []byte("module example.com/app\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		rep := x.prepare(t, x.request())
		if rep.Preview == nil {
			t.Fatalf("prepare: %+v", rep.Result)
		}
		if slices.Contains(rep.Preview.Commands, "go") || !slices.Contains(rep.Preview.Commands, "node") {
			t.Fatalf("commands %v", rep.Preview.Commands)
		}
		req := x.request()
		req.Toolchains = []string{"node", "go"}
		if rep := x.prepare(t, req); rep.Result == nil || rep.Result.Field != "toolchains" {
			t.Fatalf("got %+v", rep.Result)
		}
	})
}

func TestStudioCoordinatorCommandsAndPathsAlign(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("prepare: %+v", rep.Result)
	}
	names, paths := rep.Preview.Commands, rep.Preview.CommandPaths
	if len(names) != len(paths) || len(names) < 3 || names[0] != "looptender" {
		t.Fatalf("names %v paths %v", names, paths)
	}
	exe, _ := filepath.Abs(keepgoingExecutable())
	if paths[0] != exe {
		t.Fatalf("looptender at %s, want %s", paths[0], exe)
	}
	for i := 1; i < len(names); i++ {
		if filepath.Base(paths[i]) != names[i] {
			t.Fatalf("entry %d: %s at %s", i, names[i], paths[i])
		}
	}
}
