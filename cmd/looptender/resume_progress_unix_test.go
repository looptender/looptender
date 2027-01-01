//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func spentProgressFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	project := newSetupFixture(t).project
	f := newFixture(t)
	original, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(original)+fmt.Sprintf("  progress: {repositories: [%q]}\n  limits: {no_progress_timeout: 1h}\n", project), 0600)
	dir := archiveFixtureDir(t, f)
	baselineProgress(t, f, dir, time.Now().Add(-2*time.Hour))
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	asPerson(t)
	withReplyChain(t, false)
	return f, dir
}

func baselineProgress(t *testing.T, f *fixture, dir string, at time.Time) {
	t.Helper()
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	repos := state.ProgressRepositories(cfg.Loop.Progress.Repositories)
	fp, err := state.Fingerprint(repos)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.ObserveProgress(dir, nil, state.ProgressSources(repos), fp, at, false); err != nil {
		t.Fatal(err)
	}
}

func holdAtProgressLimit(t *testing.T, f *fixture, dir string) {
	t.Helper()
	if got := f.tick(); got["action"] != "await_user" || !ctlOf(t, f).AwaitingUser {
		t.Fatalf("the limit did not hold the loop: %v", got)
	}
}

func progressBytes(t *testing.T, dir string) string {
	t.Helper()
	return string(resumeBytes(t, filepath.Join(dir, state.ProgressName)))
}

func progressNow(t *testing.T, dir string) state.Progress {
	t.Helper()
	p, err := state.LoadProgress(dir)
	if err != nil || p == nil {
		t.Fatalf("%+v %v", p, err)
	}
	return *p
}

func progressTickAt(t *testing.T, f *fixture, at time.Time) string {
	t.Helper()
	code, out, errs := f.run("tick", "--now", at.Format(time.RFC3339Nano))
	if code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if strings.Contains(out, `"action":"await_user"`) || strings.Contains(out, `"action": "await_user"`) {
		return "await_user"
	}
	return out
}

func TestPersonsResumeStartsAFreshProgressLimit(t *testing.T) {
	f, dir := spentProgressFixture(t)
	holdAtProgressLimit(t, f, dir)
	changed := progressNow(t, dir).ChangedAt
	if code, out, errs := f.run("status"); code != exitOK || !strings.Contains(out, "a person's Resume continues it with a fresh limit of 1 h") {
		t.Fatalf("status: %s %s", out, errs)
	}
	code, out, errs := f.run("resume")
	if code != exitOK || !strings.Contains(out, "a fresh limit of 1 h") {
		t.Fatalf("resume: %d %s %s", code, out, errs)
	}
	p := progressNow(t, dir)
	resumed := p.TimeoutStart()
	if !p.ChangedAt.Equal(changed) || time.Since(resumed) > time.Minute || !resumed.Equal(p.ObservedAt) {
		t.Fatalf("saved limit: %+v", p)
	}
	for m := 10; m < 60; m += 10 {
		if got := progressTickAt(t, f, resumed.Add(time.Duration(m)*time.Minute)); got == "await_user" {
			t.Fatalf("held %d minutes into a fresh hour", m)
		}
	}
	if got := progressTickAt(t, f, resumed.Add(time.Hour+time.Second)); got != "await_user" {
		t.Fatalf("not held after a full period: %s", got)
	}
}

func TestResumeByAnAgentNeverRenewsTheProgressLimit(t *testing.T) {
	for name, set := range map[string]func(*testing.T){
		"owning thread that is not the target": func(t *testing.T) { t.Setenv("BB_THREAD_ID", "thr_exampleowner") },
		"another loop's supervised session":    func(t *testing.T) { t.Setenv(control.SupervisedLoopVar, "/example/other-loop") },
		"earlier supervisor marker":            func(t *testing.T) { t.Setenv("KEEPGOING_SUPERVISED_LOOP", "/example/other-loop") },
		"parent process with a marker":         func(t *testing.T) { withReplyChain(t, true) },
	} {
		t.Run(name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			holdAtProgressLimit(t, f, dir)
			set(t)
			setControl(t, dir, func(c *control.File) {
				c.Ownership = &control.Ownership{ThreadID: "thr_exampleowner", Generation: 1}
			})
			before := progressBytes(t, dir)
			code, out, errs := f.run("resume")
			if after := progressBytes(t, dir); after != before {
				t.Fatalf("renewed: %s", after)
			}
			if code == exitOK && !strings.Contains(out, "only a person's Resume renews it") {
				t.Fatalf("resume did not say the limit stands: %s", out)
			}
			if code != exitOK && !ctlOf(t, f).AwaitingUser {
				t.Fatalf("refused resume cleared the hold: %s", errs)
			}
			f.run("tick")
			if !ctlOf(t, f).AwaitingUser {
				t.Fatal("an agent's resume let the loop run past its limit")
			}
		})
	}
}

func TestOwnQuestionAndSelfResumeNeverRenewTheProgressLimit(t *testing.T) {
	f, dir := spentProgressFixture(t)
	setControl(t, dir, func(c *control.File) {
		c.Ownership = &control.Ownership{ThreadID: "thr_exampleowner", Generation: 1}
	})
	t.Setenv("BB_THREAD_ID", "thr_exampleowner")
	before := progressBytes(t, dir)
	if code, _, errs := f.run("await-user", "--note", "which example branch?"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("await-user", "--withdraw", "--note", "found it"); code != exitOK {
		t.Fatal(errs)
	}
	if progressBytes(t, dir) != before {
		t.Fatal("a withdrawn question renewed the limit")
	}
	if code, _, errs := f.run("await-user", "--note", "which example branch?"); code != exitOK {
		t.Fatal(errs)
	}
	setControl(t, dir, func(c *control.File) { control.ApplySelfResume(c, control.HoldOriginOwnerRequest, time.Now()) })
	if progressBytes(t, dir) != before {
		t.Fatal("a self-resume renewed the limit")
	}
	holdAtProgressLimit(t, f, dir)
	if code, _, _ := f.run("await-user", "--note", "which example branch?"); code != exitOK {
		t.Fatal("await-user on a held loop")
	}
	if code, _, errs := f.run("await-user", "--withdraw", "--note", "found it"); code != exitOK {
		t.Fatal(errs)
	}
	if !ctlOf(t, f).AwaitingUser {
		t.Fatal("withdrawing a question cleared the limit's hold")
	}
}

func TestTakeOverNeverRenewsTheProgressLimit(t *testing.T) {
	path, dir := selfResumeTransferFixture(t, control.File{AwaitingUser: true})
	now := time.Now().UTC()
	if _, err := state.ObserveProgress(dir, nil, "sources", "same", now.Add(-2*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	p := progressNow(t, dir)
	if _, err := state.ObserveProgress(dir, &p, "sources", "same", now.Add(-time.Hour), false); err != nil {
		t.Fatal(err)
	}
	before := progressBytes(t, dir)
	t.Setenv("BB_THREAD_ID", "thr_destination")
	if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over"); code != exitOK {
		t.Fatal(out)
	}
	if c, _ := control.Load(dir); !c.AwaitingUser || progressBytes(t, dir) != before {
		t.Fatalf("a takeover released or renewed the limit: %+v", c)
	}
}

func TestResumeBelowTheProgressLimitChangesNoElapsedTime(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*control.File)
	}{
		{"paused", func(c *control.File) { c.Paused = true }},
		{"stopped", func(c *control.File) { c.Stop = true }},
		{"awaiting a person", func(c *control.File) { c.AwaitingUser = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			baselineProgress(t, f, dir, time.Now().Add(-20*time.Minute))
			f.tick()
			setControl(t, dir, tc.set)
			before := progressBytes(t, dir)
			code, out, errs := f.run("resume")
			if code != exitOK || strings.Contains(out, "fresh limit") || progressBytes(t, dir) != before {
				t.Fatalf("%d %s %s", code, out, errs)
			}
		})
	}
}

func TestProgressLimitRenewedWhileAnotherHoldRemains(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*control.File)
		keep func(*testing.T, *fixture, string)
	}{
		{"paused", func(c *control.File) { c.Paused = true }, func(t *testing.T, f *fixture, dir string) {
			if code, _, errs := f.run("resume", "--await-user-only", "--since", sinceOf(t, dir)); code != exitOK {
				t.Fatal(errs)
			}
		}},
		{"stopped", func(c *control.File) { c.Stop = true }, func(t *testing.T, f *fixture, dir string) {
			if code, _, errs := f.run("resume", "--keep-stop"); code != exitOK {
				t.Fatal(errs)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			holdAtProgressLimit(t, f, dir)
			setControl(t, dir, tc.set)
			tc.keep(t, f, dir)
			c := ctlOf(t, f)
			if c.AwaitingUser || c.Supervising() {
				t.Fatalf("the other hold did not stay: %+v", c)
			}
			ago := 3 * time.Hour
			c.UpdatedAt = c.UpdatedAt.Add(-ago)
			writeControl(t, dir, c)
			p := progressNow(t, dir)
			p.ChangedAt, p.ObservedAt = p.ChangedAt.Add(-ago), p.ObservedAt.Add(-ago)
			writeProgressLedger(t, dir, p)
			f.tick()
			if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "due: false") {
				t.Fatalf("held time counted: %s", out)
			}
			if code, _, errs := f.run("resume"); code != exitOK {
				t.Fatal(errs)
			}
			resumed := ctlOf(t, f).UpdatedAt
			if got := progressTickAt(t, f, resumed.Add(59*time.Minute)); got == "await_user" {
				t.Fatal("time held after the renewal counted")
			}
			if got := progressTickAt(t, f, resumed.Add(time.Hour+time.Minute)); got != "await_user" {
				t.Fatalf("not held after a full period: %s", got)
			}
		})
	}
}

func TestResumeIsRefusedWhenTheProgressLimitCannotBeRenewed(t *testing.T) {
	f, dir := spentProgressFixture(t)
	holdAtProgressLimit(t, f, dir)
	if os.Geteuid() == 0 {
		t.Skip("needs an unprivileged user")
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	_, err = renewProgressLimit(cfg, ctlOf(t, f), replyByPerson, time.Now().UTC())
	if chmod := os.Chmod(dir, 0700); chmod != nil {
		t.Fatal(chmod)
	}
	if err == nil {
		t.Fatal("an unsaved renewal was reported as saved")
	}
}

func TestUnrenewedResumeContinuesAfterALongerProgressTimeoutOrGitProgress(t *testing.T) {
	for _, tc := range []struct {
		name, limit string
		commit      bool
		held        bool
	}{
		{name: "same timeout", limit: "1h", held: true},
		{name: "longer than the time used", limit: "5h"},
		{name: "longer but already used", limit: "90m", held: true},
		{name: "removed", limit: "0s"},
		{name: "Git changed", limit: "1h", commit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			holdAtProgressLimit(t, f, dir)
			withReplyChain(t, true)
			body, err := os.ReadFile(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			write(t, f.cfg, strings.Replace(string(body), "no_progress_timeout: 1h", "no_progress_timeout: "+tc.limit, 1), 0600)
			if tc.commit {
				cfg, err := config.Load(f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				gitOut(t, cfg.Loop.Progress.Repositories[0], "-c", "user.name=Example", "-c", "user.email=person@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "test: example progress")
			}
			if code, _, errs := f.run("resume"); code != exitOK {
				t.Fatal(errs)
			}
			f.run("tick")
			if held := ctlOf(t, f).AwaitingUser; held != tc.held {
				t.Fatalf("held %t, want %t", held, tc.held)
			}
		})
	}
}

func TestRegisteredResumeRenewsTheProgressLimitForAPersonOnly(t *testing.T) {
	for _, tc := range []struct {
		name, origin, caller, marker string
		agentParent, renewed         bool
	}{
		{name: "Studio", origin: panelChangeOrigin, agentParent: true, renewed: true},
		{name: "Studio on a paired device", origin: remoteOrigin, agentParent: true, renewed: true},
		{name: "Telegram", origin: "telegram", agentParent: true, renewed: true},
		{name: "client in a terminal", renewed: true},
		{name: "client under an agent", agentParent: true},
		{name: "client in a BB thread", caller: "thr_exampleowner"},
		{name: "Studio started from a BB thread", origin: panelChangeOrigin, caller: "thr_exampleowner"},
		{name: "Studio started from a supervised session", origin: panelChangeOrigin, marker: "/example/other-loop"},
		{name: "BB plugin", origin: "bb_plugin"},
		{name: "BB plugin form", origin: "bb_plugin_form"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := spentProgressFixture(t)
			registryDir := os.Getenv(registryDirEnv)
			if code, out, errs := registryRun(t, registryDir, "add", "-c", f.cfg); code != exitOK {
				t.Fatal(out, errs)
			}
			r, err := registry.Load(registryDir)
			if err != nil || len(r.Entries) != 1 {
				t.Fatalf("%+v %v", r, err)
			}
			holdAtProgressLimit(t, f, dir)
			setControl(t, dir, func(c *control.File) {
				c.Ownership = &control.Ownership{ThreadID: "thr_exampleowner", Generation: 1}
			})
			withReplyChain(t, tc.agentParent)
			if tc.marker != "" {
				t.Setenv(control.SupervisedLoopVar, tc.marker)
			}
			released := copyAnswered(t, dir)
			before := progressBytes(t, dir)
			prepared, _ := clientResume(context.Background(), registryDir, r.Entries[0].ID, "prepare-resume", "", false, tc.caller, tc.origin, "", time.Now, nil, false)
			if prepared.Ticket == "" {
				t.Fatalf("prepare: %+v", prepared)
			}
			done, code := clientResume(context.Background(), registryDir, r.Entries[0].ID, "resume", prepared.Ticket, false, tc.caller, tc.origin, "", time.Now, nil, false)
			if code != exitOK || done.ControlSave != "confirmed" {
				t.Fatalf("resume: %d %+v", code, done)
			}
			if renewed := progressBytes(t, dir) != before; renewed != tc.renewed {
				t.Fatalf("renewed %t, want %t", renewed, tc.renewed)
			}
			if got := released(); got != tc.renewed {
				t.Fatalf("the hold after a copy answered: released %t, want %t", got, tc.renewed)
			}
			f.run("tick")
			if held := ctlOf(t, f).AwaitingUser; held == tc.renewed {
				t.Fatalf("held after the next check: %t", held)
			}
		})
	}
}

func TestClientPrepareResumeSaysWhatItsResumeDoesToTheProgressLimit(t *testing.T) {
	for name, agent := range map[string]bool{"a person's terminal": false, "a terminal under an agent": true} {
		t.Run(name, func(t *testing.T) {
			dir, _, entry, _, _ := spentLoop(t)
			withReplyChain(t, agent)
			before := progressBytes(t, entry.StateDir)
			text, ticket := prepareResumeText(t, dir, entry.ID)
			if !strings.Contains(text, resumeLimitsText(runtime.GOOS, "1 h", !agent)) {
				t.Fatalf("review: %s", text)
			}
			if progressBytes(t, entry.StateDir) != before {
				t.Fatal("preparing changed the limit")
			}
			var out, errs bytes.Buffer
			if code := run(context.Background(), []string{"client", "resume", "--directory", dir, "--id", entry.ID, "--ticket", ticket}, &out, &errs); code != exitOK {
				t.Fatalf("resume: %d %s %s", code, out.String(), errs.String())
			}
			if renewed := progressBytes(t, entry.StateDir) != before; renewed == agent {
				t.Fatalf("renewed %t under an agent %t", renewed, agent)
			}
		})
	}
}

func TestStudioSaysWhatResumeDoesAtTheProgressLimit(t *testing.T) {
	f, dir := spentProgressFixture(t)
	holdAtProgressLimit(t, f, dir)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if line := progressRenewalLine(runtime.GOOS, cfg, ctlOf(t, f)); line != "The time limit without Git progress was reached. Resume continues with a fresh limit of 1 h." {
		t.Fatalf("review: %q", line)
	}
	now := time.Now()
	limits := dockLimits(&statusOut{ProgressAllowance: &progressAllowanceStatus{Timeout: "1h0m0s", ChangedAt: &now, Due: true, Lanes: true}}, now)
	if len(limits) != 1 || !strings.Contains(limits[0].Effect, "Resume then continues it with a fresh limit of 1 h.") || !strings.Contains(limits[0].Effect, "Lane extensions already used stay used") {
		t.Fatalf("%+v", limits)
	}
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatal(errs)
	}
	if line := progressRenewalLine(runtime.GOOS, cfg, ctlOf(t, f)); line != "" {
		t.Fatalf("offered after the renewal: %q", line)
	}
}

func writeControl(t *testing.T, dir string, c control.File) {
	t.Helper()
	resumeWrite(t, filepath.Join(dir, control.FileName), mustJSON(t, c))
}

func writeProgressLedger(t *testing.T, dir string, p state.Progress) {
	t.Helper()
	resumeWrite(t, filepath.Join(dir, state.ProgressName), mustJSON(t, p))
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
