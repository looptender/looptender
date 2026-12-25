package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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
	for _, lanes := range []bool{true, false} {
		t.Run(fmt.Sprintf("lanes %v", lanes), func(t *testing.T) { studioCoordinatorFirstWakeIsTheComposedWake(t, lanes) })
	}
}

func studioCoordinatorFirstWakeIsTheComposedWake(t *testing.T, lanes bool) {
	x := newCoordinatorLaunchTest(t)
	req := x.request()
	req.Lanes = lanes
	rep := x.prepare(t, req)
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
	if strings.Contains(shown, "reconcile existing direct children") != lanes {
		t.Fatalf("lanes %v: wrong reconcile guidance in the first wake", lanes)
	}
	m, err := prompt.ComposeWakeWith(cfg.Loop, prompt.WakeFacts{NoChildren: !lanes})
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
	if _, err := studioCoordinatorGit(context.Background(), partial, "cat-file", "-p", blob); err == nil {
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

func TestStudioCoordinatorRefusesRepositorySettingsThatReachADriver(t *testing.T) {
	for _, tc := range []struct{ name, config, why string }{
		{"filter, mixed-case section and subsection", "[Filter \"Example\"]\n\tSmudge = sh -c 'touch MARK; cat'\n", "filter driver"},
		{"filter, upper-case key only", "[filter \"example\"]\n\tCLEAN = cat\n", "filter driver"},
		{"two filters differing only by case", "[filter \"example\"]\n\tsmudge = cat\n[filter \"Example\"]\n\tprocess = sh -c 'touch MARK'\n", "filter driver"},
		{"filter, required only", "[FILTER \"Example\"]\n\tRequired = true\n", "filter driver"},
		{"hooks folder", "[Core]\n\tHooksPath = /example/hooks\n", "hooks folder"},
		{"fsmonitor", "[core]\n\tFSMonitor = /example/monitor\n", "file-system monitor"},
		{"text conversion", "[Diff \"example\"]\n\tTextConv = cat\n", "external diff"},
		{"diff command", "[diff \"Example\"]\n\tCOMMAND = /example/diff\n", "external diff"},
		{"external diff", "[DIFF]\n\tExternal = /example/diff\n", "external diff"},
		{"merge driver", "[Merge \"example\"]\n\tDriver = cat\n", "external merge"},
		{"include", "[Include]\n\tPath = /example/extra\n", "include another"},
		{"conditional include", "[includeIf \"gitdir:/example/\"]\n\tpath = /example/extra\n", "include another"},
		{"promisor remote", "[Remote \"origin\"]\n\tPromisor = false\n", "partial clone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			mark := filepath.Join(x.root, "driver-ran")
			f, err := os.OpenFile(filepath.Join(x.project, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, werr := f.WriteString(strings.ReplaceAll(tc.config, "MARK", filepath.ToSlash(mark)))
			if err := errors.Join(werr, f.Close()); err != nil {
				t.Fatal(err)
			}
			rep := x.prepare(t, x.request())
			if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, tc.why) {
				t.Fatalf("got %+v", rep.Result)
			}
			if strings.Contains(rep.Result.Text, "/example/") || strings.Contains(rep.Result.Text, "cat") {
				t.Fatalf("the refusal repeats a setting's value: %q", rep.Result.Text)
			}
			if _, err := os.Stat(mark); err == nil {
				t.Fatal("a driver ran")
			}
		})
	}
}

func TestStudioCoordinatorRunsNoHookOrPersonFilter(t *testing.T) {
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
	home := filepath.Join(x.root, "example-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	global := "[filter \"example\"]\n\tsmudge = sh -c 'touch \"" + filterMark + "\"; cat'\n\tclean = sh -c 'touch \"" + filterMark + "\"; cat'\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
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
		if err := os.WriteFile(filepath.Join(x.project, "package.json"), []byte("{\"name\": \"example\"}\n"), 0o600); err != nil {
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

func TestStudioCoordinatorLaunchRecordNeverGoesThroughALink(t *testing.T) {
	setup := func(t *testing.T) (*coordinatorLaunchTest, string, string) {
		x := newCoordinatorLaunchTest(t)
		dir, err := coordinatorLaunchesDir()
		if err != nil {
			t.Fatal(err)
		}
		elsewhere := filepath.Join(x.root, "example-elsewhere")
		if err := os.MkdirAll(elsewhere, 0o700); err != nil {
			t.Fatal(err)
		}
		return x, dir, elsewhere
	}
	untouched := func(t *testing.T, elsewhere string) {
		t.Helper()
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Fatalf("written through the link: %v", entries)
		}
	}
	t.Run("linked lock file", func(t *testing.T) {
		x, dir, elsewhere := setup(t)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(elsewhere, "launch.lock"), filepath.Join(dir, coordinatorLaunchesLock)); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireCoordinatorLaunch(dir); err == nil {
			t.Fatal("the lock was taken through a link")
		}
		if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("got %+v", rep.Result)
		}
		untouched(t, elsewhere)
	})
	t.Run("linked history file", func(t *testing.T) {
		_, dir, elsewhere := setup(t)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(elsewhere, coordinatorLaunchesFile), filepath.Join(dir, coordinatorLaunchesFile)); err != nil {
			t.Fatal(err)
		}
		if err := saveCoordinatorLaunch(dir, coordinatorLaunchEntry{ID: "example", At: time.Now(), Outcome: coordinatorLaunchDone}); err == nil {
			t.Fatal("the history was written through a link")
		}
		untouched(t, elsewhere)
	})
	t.Run("linked parent folder", func(t *testing.T) {
		x, dir, elsewhere := setup(t)
		parent := filepath.Dir(dir)
		if err := os.MkdirAll(filepath.Dir(parent), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(parent); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, parent); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireCoordinatorLaunch(dir); err == nil {
			t.Fatal("the lock was taken below a linked parent")
		}
		if err := saveCoordinatorLaunch(dir, coordinatorLaunchEntry{ID: "example", At: time.Now(), Outcome: coordinatorLaunchDone}); err == nil {
			t.Fatal("the history was written below a linked parent")
		}
		if rep := x.prepare(t, x.request()); rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("got %+v", rep.Result)
		}
		untouched(t, elsewhere)
	})
	t.Run("folder swapped for a link after it was opened", func(t *testing.T) {
		_, dir, elsewhere := setup(t)
		held, err := acquireCoordinatorLaunch(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		moved := dir + "-moved"
		err = os.Rename(dir, moved)
		if runtime.GOOS == "windows" {
			if err == nil {
				t.Fatal("the folder was moved while its lock was held")
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, dir); err != nil {
				t.Fatal(err)
			}
		}
		_ = held.save(coordinatorLaunchEntry{ID: "example", At: time.Now(), Outcome: coordinatorLaunchDone})
		untouched(t, elsewhere)
	})
}

func TestEveryGitCallGoesThroughTheSharedHelper(t *testing.T) {
	call := regexp.MustCompile(`exec\.Command(Context)?\(`)
	var files []string
	for _, pattern := range []string{"studio_coordinator_*.go", "coordinator_launches*.go", "coordinator_task*.go"} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	if len(files) < 3 {
		t.Fatalf("launch files %v", files)
	}
	if reflect.ValueOf(studioCoordinatorGit).Pointer() != reflect.ValueOf(studioRunIsolatedGit).Pointer() {
		t.Fatal("a coordinator launch does not run Git through the isolated helper")
	}
	{
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if loc := call.FindIndex(b); loc != nil {
				t.Errorf("%s starts a program without internal/gitexec: %s", f, b[loc[0]:loc[1]])
			}
		}
	}
}

func TestStudioCoordinatorRefusedSettingFollowsGitCaseRules(t *testing.T) {
	for name, refused := range map[string]bool{
		"FILTER.Example.Smudge":            true,
		"Filter.example.PROCESS":           true,
		"filter.EXAMPLE.required":          true,
		"Core.HooksPath":                   true,
		"CORE.FSMONITOR":                   true,
		"Diff.Example.TextConv":            true,
		"diff.Example.COMMAND":             true,
		"DIFF.External":                    true,
		"Merge.Example.Driver":             true,
		"Include.Path":                     true,
		"IncludeIf.gitdir:/Example/.path":  true,
		"Extensions.PartialClone":          true,
		"Remote.Origin.Promisor":           true,
		"remote.origin.PartialCloneFilter": true,
		"Trace2.EventTarget":               true,
		"trace2.perfTarget":                true,
		"Core.Worktree":                    true,
		"Extensions.WorktreeConfig":        true,
		"Submodule.Example.Update":         true,
		"submodule.recurse":                false,
		"core.HooksPathExtra":              false,
		"diff.Example.wordRegex":           false,
		"merge.Example.name":               false,
		"core.editor":                      false,
		"remote.origin.url":                false,
		"user.email":                       false,
		"subsection.filter.example.smudge": false,
	} {
		if got := studioCoordinatorRefusedSetting(name) != ""; got != refused {
			t.Errorf("%s: refused %v, want %v", name, got, refused)
		}
	}
}

func TestStudioCoordinatorSiblingWorktreesAndSubmodulesRunNothing(t *testing.T) {
	t.Run("per-worktree settings in a sibling", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		mark := filepath.Join(x.root, "monitor-ran")
		monitor := filepath.Join(x.root, "example-monitor")
		if err := os.WriteFile(monitor, []byte("#!/bin/sh\ntouch '"+mark+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		sibling := filepath.Join(x.root, "example-sibling")
		x.git(t, "config", "extensions.worktreeConfig", "true")
		x.git(t, "worktree", "add", "-q", "--detach", sibling, "HEAD")
		cmd := exec.Command("git", "-C", sibling, "config", "--worktree", "core.fsmonitor", monitor)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "each worktree") {
			t.Fatalf("got %+v", rep.Result)
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatal("the sibling's monitor ran")
		}
	})
	t.Run("a sibling worktree sharing the checked settings", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		x.git(t, "worktree", "add", "-q", "--detach", filepath.Join(x.root, "example-sibling"), "HEAD")
		rep := x.prepare(t, x.request())
		if rep.Preview == nil {
			t.Fatalf("prepare: %+v", rep.Result)
		}
		if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "done" {
			t.Fatalf("confirm: %+v", res.Result)
		}
	})
	t.Run("submodule", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		if err := os.MkdirAll(filepath.Join(x.project, ".git", "modules", "example-lib"), 0o700); err != nil {
			t.Fatal(err)
		}
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "submodules") {
			t.Fatalf("got %+v", rep.Result)
		}
	})
	for name, path := range map[string]string{
		"alternates":      filepath.Join("objects", "info", "alternates"),
		"http alternates": filepath.Join("objects", "info", "http-alternates"),
		"grafts":          filepath.Join("info", "grafts"),
	} {
		t.Run(name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			if err := os.WriteFile(filepath.Join(x.project, ".git", path), []byte("\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			rep := x.prepare(t, x.request())
			if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "could differ") {
				t.Fatalf("got %+v", rep.Result)
			}
		})
	}
	t.Run("trace target", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		x.git(t, "config", "trace2.eventTarget", filepath.Join(x.root, "example-trace"))
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "traces") {
			t.Fatalf("got %+v", rep.Result)
		}
		if _, err := os.Stat(filepath.Join(x.root, "example-trace")); err == nil {
			t.Fatal("Git wrote a trace")
		}
	})
	t.Run("submodule setting", func(t *testing.T) {
		x := newCoordinatorLaunchTest(t)
		x.git(t, "config", "submodule.Example.url", "https://example.com/lib.git")
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "submodule") {
			t.Fatalf("got %+v", rep.Result)
		}
	})
}

func TestStudioCoordinatorEmbeddedRepositoryRunsNothing(t *testing.T) {
	setup := func(t *testing.T, gitmodules bool) (*coordinatorLaunchTest, string) {
		x := newCoordinatorLaunchTest(t)
		lib := filepath.Join(x.project, "example-lib")
		mark := filepath.Join(x.root, "clean-ran")
		x.git(t, "init", "-q", "-b", "main", "example-lib")
		if err := os.WriteFile(filepath.Join(lib, ".gitattributes"), []byte("*.txt filter=example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(lib, "file.txt")
		if err := os.WriteFile(file, []byte("example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		x.git(t, "-C", "example-lib", "add", ".")
		x.git(t, "-C", "example-lib", "commit", "-q", "-m", "test: fictional library")
		x.git(t, "-C", "example-lib", "config", "filter.example.clean", "touch '"+mark+"'; cat")
		if gitmodules {
			if err := os.WriteFile(filepath.Join(x.project, ".gitmodules"), []byte("[submodule \"example-lib\"]\n\tpath = example-lib\n\turl = ./example-lib\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			x.git(t, "add", ".gitmodules")
		}
		x.git(t, "add", "example-lib")
		x.git(t, "commit", "-q", "-m", "test: add fictional library")
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(file, later, later); err != nil {
			t.Fatal(err)
		}
		return x, mark
	}
	refused := func(t *testing.T, x *coordinatorLaunchTest, mark string) {
		t.Helper()
		rep := x.prepare(t, x.request())
		if rep.Result == nil || rep.Result.Field != "project" || !strings.Contains(rep.Result.Text, "submodules") {
			t.Fatalf("got %+v", rep.Result)
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatal("the embedded repository's clean filter ran")
		}
	}
	t.Run("gitlink with .gitmodules", func(t *testing.T) {
		x, mark := setup(t, true)
		refused(t, x, mark)
	})
	t.Run("gitlink without .gitmodules", func(t *testing.T) {
		x, mark := setup(t, false)
		refused(t, x, mark)
	})
	t.Run("gitlink staged, not committed", func(t *testing.T) {
		x, mark := setup(t, false)
		x.git(t, "reset", "-q", "--soft", "HEAD~1")
		refused(t, x, mark)
	})
	t.Run(".gitmodules only in the working tree", func(t *testing.T) {
		x, mark := setup(t, false)
		x.git(t, "rm", "-q", "--cached", "example-lib")
		x.git(t, "commit", "-q", "-m", "test: untrack fictional library")
		if err := os.WriteFile(filepath.Join(x.project, ".gitmodules"), []byte("[submodule \"example-lib\"]\n\tpath = example-lib\n\turl = ./example-lib\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		refused(t, x, mark)
	})
	t.Run("nested repository that is not tracked", func(t *testing.T) {
		x, mark := setup(t, false)
		x.git(t, "rm", "-q", "--cached", "example-lib")
		x.git(t, "commit", "-q", "-m", "test: untrack fictional library")
		x.gitArgs = nil
		rep := x.prepare(t, x.request())
		if rep.Preview == nil {
			t.Fatalf("prepare: %+v", rep.Result)
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatal("the nested repository's clean filter ran")
		}
		statuses := 0
		for _, args := range x.gitArgs {
			if slices.Contains(args, "status") {
				statuses++
				if !slices.Contains(args, "--ignore-submodules=all") || !slices.Contains(args, "--untracked-files=no") {
					t.Fatalf("status may enter another repository: %v", args)
				}
			}
		}
		if statuses == 0 {
			t.Fatal("no status check ran")
		}
	})
	t.Run("gitlink only in the base", func(t *testing.T) {
		x, mark := setup(t, false)
		x.git(t, "checkout", "-q", "--detach", "HEAD~1")
		refused(t, x, mark)
	})
}
