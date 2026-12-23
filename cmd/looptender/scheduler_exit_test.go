//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func schedulerConfig(t *testing.T, f *fixture, extra string) {
	t.Helper()
	write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: scheduler-example
  state_dir: state
  prompt: Continue the fictional loop.
  adapter: bb
  bb: {thread: thr_primary, cli: %q}
%s`, filepath.Join(f.dir, "bin", "bb"), extra), 0600)
}

func tickResult(t *testing.T, out string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("tick output: %v\n%s", err, out)
	}
	return v
}

func TestTickExitCodeContractForSchedulers(t *testing.T) {
	t.Run("observation failed", func(t *testing.T) {
		f := newFixture(t)
		schedulerConfig(t, f, "")
		f.run("enable")
		write(t, filepath.Join(f.dir, "bin", "bb"), "#!/bin/sh\nexit 1\n", 0700)
		for i := 0; i < 3; i++ {
			code, out, errs := f.run("tick")
			if r := tickResult(t, out); code != exitOK || r["outcome"] != "failed" || r["action"] != "none" || !strings.Contains(errs, "tick:") {
				t.Fatalf("exit %d %v %s", code, r, errs)
			}
		}
		_, status, _ := f.run("status")
		if !strings.Contains(status, "outcome failed") || !strings.Contains(status, "failed checks: 3 in a row since ") {
			t.Fatalf("status hides the failed checks:\n%s", status)
		}
		_, doctor, _ := f.run("doctor", "--json")
		if !strings.Contains(doctor, `"supervisor.failed_checks"`) || !strings.Contains(doctor, "The last 3 recorded checks in a row failed") {
			t.Fatalf("doctor hides the failed checks:\n%s", doctor)
		}
		log, err := os.ReadFile(filepath.Join(f.dir, "state", "runs.jsonl"))
		if err != nil || strings.Count(string(log), `"outcome":"failed"`) != 3 {
			t.Fatalf("run log: %v\n%s", err, log)
		}
		write(t, filepath.Join(f.dir, "bin", "bb"), fakeBB, 0700)
		if code, out, _ := f.run("tick"); code != exitOK || tickResult(t, out)["outcome"] != "succeeded" {
			t.Fatal(out)
		}
		if _, status, _ = f.run("status"); strings.Contains(status, "failed checks:") {
			t.Fatalf("count not reset:\n%s", status)
		}
		log, _ = os.ReadFile(filepath.Join(f.dir, "state", "runs.jsonl"))
		if !strings.Contains(string(log), `"outcome":"succeeded"`) {
			t.Fatalf("run log: %s", log)
		}
	})
	t.Run("fallback health unreadable", func(t *testing.T) {
		f := newFixture(t)
		f.run("enable")
		dir := loadFixture(t, f.cfg).Loop.StateDir
		write(t, filepath.Join(dir, "health.json"), "not json", 0600)
		code, out, _ := f.run("tick")
		if r := tickResult(t, out); code != exitOK || r["outcome"] != "failed" || r["reason"] != "could not read fallback health; no action taken" {
			t.Fatalf("exit %d %v", code, r)
		}
		if f.read("thr_primary.told") != "" {
			t.Fatal("acted without fallback health")
		}
	})
	t.Run("send failed", func(t *testing.T) {
		f := newFixture(t)
		schedulerConfig(t, f, "")
		f.run("enable")
		write(t, filepath.Join(f.dir, "bin", "bb"), strings.Replace(fakeBB, `"thread tell") cat >> "$d/$t.told"; echo >> "$d/$t.told"; echo '{"ok":true}' ;;`, `"thread tell") cat > /dev/null; echo '{"ok":false,"error":{"code":"unavailable"}}'; exit 1 ;;`, 1), 0700)
		code, out, _ := f.run("tick")
		if r := tickResult(t, out); code != exitOK || r["outcome"] != "failed" || r["action"] != "wake" {
			t.Fatalf("exit %d %v", code, r)
		}
	})
	t.Run("repository unreadable", func(t *testing.T) {
		f := newFixture(t)
		schedulerConfig(t, f, fmt.Sprintf("  progress: {repositories: [%q]}\n", filepath.Join(f.dir, "absent-repository")))
		f.run("enable")
		code, out, _ := f.run("tick")
		if r := tickResult(t, out); code != exitOK || r["outcome"] != "failed" || r["reason"] != "could not verify Git progress: the repository could not list its worktrees; no action taken" {
			t.Fatalf("exit %d %v", code, r)
		}
		if f.read("thr_primary.told") != "" {
			t.Fatal("an unreadable repository did not fail closed")
		}
	})
	t.Run("check could not be recorded", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		f := newFixture(t)
		schedulerConfig(t, f, "")
		f.run("enable")
		if code, _, _ := f.run("tick"); code != exitOK {
			t.Fatal(code)
		}
		dir := filepath.Join(f.dir, "state")
		if err := os.Chmod(filepath.Join(dir, "state.json"), 0o400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		if code, _, errs := f.run("tick"); code != exitFailed {
			t.Fatalf("an unrecorded check exited %d: %s", code, errs)
		}
	})
	t.Run("ok", func(t *testing.T) {
		f := newFixture(t)
		schedulerConfig(t, f, "")
		f.run("enable")
		code, out, _ := f.run("tick")
		if r := tickResult(t, out); code != exitOK || r["outcome"] != "succeeded" {
			t.Fatalf("exit %d %v", code, r)
		}
	})
}

func TestTickSurvivesRegisteredWorktreeMissingFromDisk(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	f := newFixture(t)
	repo := filepath.Join(f.dir, "project")
	gone := filepath.Join(t.TempDir(), "temporary-worktree")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	write(t, filepath.Join(repo, "a.txt"), "one\n", 0644)
	git("add", "a.txt")
	git("commit", "-q", "-m", "init")
	git("worktree", "add", "-q", "-b", "temporary", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	schedulerConfig(t, f, fmt.Sprintf("  progress: {repositories: [%q]}\n", repo))
	f.run("enable")
	for i := 0; i < 3; i++ {
		code, out, errs := f.run("tick")
		r := tickResult(t, out)
		if code != exitOK || r["outcome"] != "succeeded" || r["action"] != "wake" || r["missingWorktrees"] != float64(1) || !strings.Contains(fmt.Sprint(r["warnings"]), "git worktree prune") {
			t.Fatalf("check %d: exit %d %v %s", i, code, r, errs)
		}
		if strings.Contains(out, gone) {
			t.Fatal("tick output names the worktree path")
		}
	}
	git("worktree", "prune")
	_, out, _ := f.run("tick")
	if r := tickResult(t, out); r["missingWorktrees"] != nil || r["warnings"] != nil {
		t.Fatalf("after prune: %v", r)
	}
}

func TestCheckSaysWhichWorktreeGitCannotReadAndGoesOn(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, limits := range []string{"", "  limits: {no_progress_timeout: 2h}\n"} {
		t.Run(map[bool]string{true: "fingerprint", false: "progress allowance"}[limits == ""], func(t *testing.T) {
			f := newFixture(t)
			repo := filepath.Join(f.dir, "project")
			stale := filepath.Join(t.TempDir(), "stale-worktree")
			if err := os.Mkdir(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			git := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = repo
				cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git("init", "-q")
			write(t, filepath.Join(repo, "a.txt"), "one\n", 0644)
			git("add", "a.txt")
			git("commit", "-q", "-m", "init")
			git("worktree", "add", "-q", "-b", "stale", stale)
			if err := os.Remove(filepath.Join(stale, ".git")); err != nil {
				t.Fatal(err)
			}
			schedulerConfig(t, f, fmt.Sprintf("  progress: {repositories: [%q]}\n%s", repo, limits))
			f.run("enable")
			want := "worktree 2 of `git worktree list` in the repository is marked prunable by Git but its directory still exists"
			var out string
			var code int
			for i := 0; i < 3; i++ {
				code, out, _ = f.run("tick")
				r := tickResult(t, out)
				if code != exitOK || r["outcome"] != "succeeded" || r["action"] != "wake" || !strings.Contains(fmt.Sprint(r["warnings"]), want) || r["unreadWorktrees"] == nil {
					t.Fatalf("check %d: one unreadable worktree failed the check: exit %d %v", i, code, r)
				}
			}
			if f.read("thr_primary.told") == "" {
				t.Fatal("the loop was not supervised: no wake")
			}
			dir := filepath.Join(f.dir, "state")
			saved, err := os.ReadFile(filepath.Join(dir, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			runs, err := os.ReadFile(filepath.Join(dir, "runs.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			record, err := os.ReadFile(filepath.Join(dir, "git-unread.json"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "git-progress.json")); !os.IsNotExist(err) {
				t.Fatalf("a check that went on recorded a failed Git read: %v", err)
			}
			staleName := "stale-worktree"
			if !strings.Contains(string(runs), `"unreadWorktrees"`) || !strings.Contains(string(runs), staleName) || !strings.Contains(string(record), staleName) || !strings.Contains(string(record), `"checks":3`) {
				t.Fatalf("the run log or the record lacks the worktree's path:\n%s\n%s", runs, record)
			}
			_, status, _ := f.run("status")
			if !strings.Contains(status, "git:       "+want+", unread for 3 checks in a row") || !strings.Contains(status, staleName) {
				t.Fatalf("status:\n%s", status)
			}
			_, statusJSON, _ := f.run("status", "--json")
			if !strings.Contains(statusJSON, `"unreadWorktrees"`) {
				t.Fatalf("status --json:\n%s", statusJSON)
			}
			_, doctor, _ := f.run("doctor", "--offline", "--json")
			if !strings.Contains(doctor, `"progress.worktree_unread"`) || !strings.Contains(doctor, staleName) || !strings.Contains(doctor, "git worktree remove") {
				t.Fatalf("doctor:\n%s", doctor)
			}
			var pout, perr bytes.Buffer
			if code := run(context.Background(), []string{"panel", "list", "--json", "--directory", filepath.Join(f.dir, "registry")}, &pout, &perr); code != exitOK {
				t.Fatalf("panel: %d %s %s", code, pout.String(), perr.String())
			}
			for name, b := range map[string]string{"tick": out, "state.json": string(saved), "status --json": statusJSON, "panel": pout.String()} {
				if strings.Contains(b, stale) || strings.Contains(b, staleName) {
					t.Fatalf("%s names the worktree path", name)
				}
			}
			git("worktree", "prune")
			if _, out, _ := f.run("tick"); tickResult(t, out)["outcome"] != "succeeded" || tickResult(t, out)["unreadWorktrees"] != nil {
				t.Fatalf("after the fix: %s", out)
			}
			if b, err := os.ReadFile(filepath.Join(dir, "git-unread.json")); err != nil || strings.Contains(string(b), "worktrees") || strings.Contains(string(b), staleName) {
				t.Fatalf("the record still names a worktree once every worktree was read: %s %v", b, err)
			}
			if _, status, _ := f.run("status"); strings.Contains(status, "git:       ") {
				t.Fatalf("status still shows the worktree after the fix:\n%s", status)
			}
		})
	}
}

func TestGrownCheckBudgetIsShownByStatusAndDoctor(t *testing.T) {
	for _, tc := range []struct {
		probe, status, doctor string
		warn                  bool
	}{
		{"10s", "check budget: 3m0s\n", `"status": "ok"`, false},
		{"2m", "check budget: 3m30s (tick_timeout is not set; raised from the 3m0s default to fit fallbacks probe.timeout)\n", "may outlast a five-minute scheduler timeout", true},
		{"3m", "check budget: 4m30s (tick_timeout is not set; raised from the 3m0s default to fit fallbacks probe.timeout)\n", "may outlast a five-minute scheduler timeout", true},
	} {
		t.Run(tc.probe, func(t *testing.T) {
			f := newFixture(t)
			fb := filepath.Join(f.dir, "fallbacks.yaml")
			b, err := os.ReadFile(fb)
			if err != nil {
				t.Fatal(err)
			}
			write(t, fb, strings.Replace(string(b), "timeout: 10s", "timeout: "+tc.probe, 1), 0600)
			f.run("enable")
			_, status, _ := f.run("status")
			if !strings.Contains(status, tc.status) || strings.Contains(status, "check budget: warning:") != tc.warn {
				t.Fatalf("status:\n%s", status)
			}
			_, statusJSON, _ := f.run("status", "--json")
			var view struct {
				TickBudget struct {
					Timeout string `json:"timeout"`
					Grown   bool   `json:"grown"`
					Warning string `json:"warning"`
				} `json:"tickBudget"`
			}
			if err := json.Unmarshal([]byte(statusJSON), &view); err != nil || view.TickBudget.Grown != (tc.probe != "10s") || (view.TickBudget.Warning != "") != tc.warn {
				t.Fatalf("%v %+v", err, view)
			}
			_, doctor, _ := f.run("doctor", "--json")
			i := strings.Index(doctor, `"supervisor.tick_timeout"`)
			if i < 0 || !strings.Contains(doctor[i:min(len(doctor), i+700)], tc.doctor) {
				t.Fatalf("doctor:\n%s", doctor)
			}
			_, _, errs := f.run("validate")
			if strings.Contains(errs, "loop.tick_timeout is") != tc.warn {
				t.Fatalf("validate: %s", errs)
			}
		})
	}
}

func TestFailedProcessStatusIsAFailedCheck(t *testing.T) {
	f := newFixture(t)
	t.Setenv("HOME", t.TempDir())
	status, resume, sends := filepath.Join(f.dir, "status.sh"), filepath.Join(f.dir, "resume.sh"), filepath.Join(f.dir, "sends")
	write(t, status, "#!/bin/sh\necho fictional words\nexit 7\n", 0700)
	write(t, resume, fmt.Sprintf("#!/bin/sh\ncat >> %q\n", sends), 0700)
	write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: process-example
  state_dir: state
  prompt: Continue the fictional loop.
  adapter: process
  process: {status_command: [%q], resume_command: [%q]}
`, status, resume), 0600)
	f.run("enable")
	doctorRow := func() doctorCheck {
		t.Helper()
		_, out, _ := f.run("doctor", "--offline", "--json")
		var r doctorReport
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return doctorCheckByID(t, r, "supervisor.failed_checks")
	}
	for i := 0; i < 3; i++ {
		code, out, errs := f.run("tick")
		if r := tickResult(t, out); code != exitOK || r["outcome"] != "failed" || r["state"] != "unknown" || r["action"] != "none" || !strings.Contains(errs, "exit status 7") || strings.Contains(out+errs, "fictional words") {
			t.Fatalf("exit %d %v %s", code, r, errs)
		}
	}
	if _, out, _ := f.run("status"); !strings.Contains(out, "failed checks: 3 in a row since ") {
		t.Fatalf("status hides the failed checks:\n%s", out)
	}
	if row := doctorRow(); row.Status != "warning" || !strings.Contains(row.Message, "The last 3 recorded checks in a row failed") {
		t.Fatalf("doctor row %+v", row)
	}
	if b, err := os.ReadFile(sends); err == nil {
		t.Fatalf("a failed status command led to a send: %q", b)
	}
	write(t, status, "#!/bin/sh\necho '{\"state\":\"active\"}'\n", 0700)
	if code, out, errs := f.run("tick"); code != exitOK || tickResult(t, out)["outcome"] != "succeeded" {
		t.Fatalf("%s %s", out, errs)
	}
	if row := doctorRow(); row.Status != "ok" {
		t.Fatalf("doctor row after recovery %+v", row)
	}
}
