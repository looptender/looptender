//go:build unix

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	completionNote    = "Fictional task finished and checked"
	completionCodexID = "00000000-0000-4000-8000-0000000000c2"
)

func newCompletionFixture(t *testing.T) *codexRequestFixture {
	t.Helper()
	x := newLanelessCodexFixture(t)
	x.firstTurn()
	return x
}

func (x *codexRequestFixture) finishAs(session string) (int, string, string) {
	x.t.Helper()
	x.t.Setenv(codexSessionVar, session)
	defer os.Unsetenv(codexSessionVar)
	return x.sandboxed("complete", "-c", x.cfg, "--note", completionNote)
}

func (x *codexRequestFixture) finish() {
	x.t.Helper()
	if code, out, errs := x.finishAs(completionCodexID); code != exitOK || !strings.Contains(out, "completion requested, not recorded yet") || strings.Contains(out, "usage:") {
		x.t.Fatalf("complete: %d %s %s", code, out, errs)
	}
}

func (x *codexRequestFixture) completionPath() string {
	return filepath.Join(nativelane.RequestsDir(x.stateDir), nativelane.CompletionRequestName)
}

func (x *codexRequestFixture) finishPending() bool {
	_, err := os.Lstat(x.completionPath())
	return err == nil
}

func (x *codexRequestFixture) editRequest(edit func(*nativelane.CompletionRequest)) {
	x.t.Helper()
	b, err := os.ReadFile(x.completionPath())
	if err != nil {
		x.t.Fatal(err)
	}
	var r nativelane.CompletionRequest
	if err := json.Unmarshal(b, &r); err != nil {
		x.t.Fatal(err)
	}
	edit(&r)
	if b, err = json.Marshal(r); err != nil {
		x.t.Fatal(err)
	}
	write(x.t, x.completionPath(), string(b), 0o600)
}

func (x *codexRequestFixture) loaded() *config.Config {
	x.t.Helper()
	cfg, err := config.Load(x.cfg)
	if err != nil {
		x.t.Fatal(err)
	}
	return cfg
}

func (x *codexRequestFixture) settle(cfg *config.Config) {
	x.t.Helper()
	settleFixedRequests(env{ctx: x.t.Context(), stdout: io.Discard, stderr: io.Discard}, cfg, time.Now())
}

func (x *codexRequestFixture) refusedBecause(why string) {
	x.t.Helper()
	if log := x.runsLog(); x.finishPending() || !strings.Contains(log, opCompletionRefused) || !strings.Contains(log, why) {
		x.t.Fatalf("want a recorded refusal %q, pending %t:\n%s", why, x.finishPending(), log)
	}
}

func (x *codexRequestFixture) completionStatus() *awaitRequestView {
	x.t.Helper()
	var st struct {
		CompletionRequest *awaitRequestView `json:"completionRequest"`
	}
	if err := json.Unmarshal([]byte(x.must("status", "--json", "-c", x.cfg)), &st); err != nil {
		x.t.Fatal(err)
	}
	return st.CompletionRequest
}

func TestASandboxedSessionRequestsCompletionAndTheSupervisorRecordsIt(t *testing.T) {
	x := newLanelessCodexFixture(t)
	var mu sync.Mutex
	var reports []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reports = append(reports, string(b))
		mu.Unlock()
	}))
	defer hook.Close()
	t.Setenv("LOOPTENDER_WEBHOOK_URL", hook.URL)
	b, err := os.ReadFile(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, x.cfg, string(b)+"  report: {events: [complete]}\n", 0o600)
	x.firstTurn()
	goal, err := control.WriteGoal(x.stateDir, "example-coordinator", "", control.GoalSpec{Title: "Example", ObjectiveRefs: []string{"example:objective"}, AcceptanceRefs: []string{"example:acceptance"}}, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RecordUsageLedger(x.stateDir, state.UsageLedgerEntry{At: time.Now().UTC(), Target: "primary", TurnID: "example-turn", Input: int64Ptr(12000), Output: int64Ptr(345)}); err != nil {
		t.Fatal(err)
	}

	before := x.controlFile()
	x.finish()
	if after := x.controlFile(); after.Completed || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("the request changed the control record by itself")
	}
	if v := x.completionStatus(); v == nil || v.State != "pending" {
		t.Fatalf("status before the check: %+v", v)
	}
	if out := x.must("status", "-c", x.cfg); !strings.Contains(out, "is not recorded yet") {
		t.Fatalf("status before the check:\n%s", out)
	}
	if code, out, errs := x.finishAs(completionCodexID); code != exitFailed || out != "" || !strings.Contains(errs, "still pending") {
		t.Fatalf("second request: %d %s %s", code, out, errs)
	}
	x.must("tick", "--dry-run", "-c", x.cfg)
	if x.controlFile().Completed || !x.finishPending() {
		t.Fatal("a dry run used the request")
	}
	saved, err := os.ReadFile(x.completionPath())
	if err != nil {
		t.Fatal(err)
	}
	prompts, _ := os.ReadFile(filepath.Join(x.fake, "parent-prompts"))

	x.must("tick", "-c", x.cfg)
	f := x.controlFile()
	if !f.Completed || f.Note != completionNote || f.Completion == nil || f.Completion.GoalID != goal.ID || f.Completion.GoalRevision != 1 || x.finishPending() {
		t.Fatalf("completion not recorded: %+v pending %t", f, x.finishPending())
	}
	want := before
	want.Completed, want.Completion, want.Note, want.UpdatedAt = f.Completed, f.Completion, f.Note, f.UpdatedAt
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("the request changed more than the completion:\n%+v\n%+v", before, f)
	}
	if after, _ := os.ReadFile(filepath.Join(x.fake, "parent-prompts")); string(after) != string(prompts) {
		t.Fatal("the check that recorded the completion also sent a turn")
	}
	mu.Lock()
	if len(reports) != 1 || !strings.Contains(reports[0], "completion declared") || !strings.Contains(reports[0], "usage: ") || strings.Contains(reports[0], completionNote) {
		t.Fatalf("reports: %q", reports)
	}
	mu.Unlock()
	last := lastControlChange(x.stateDir)
	if last == nil || last.ControlChange.Operation != opCompletionRequested || last.ControlChange.Caller != "unavailable" {
		t.Fatalf("history: %+v", last)
	}
	if text := describeIncident(*last); !strings.Contains(text, "from a completion request") {
		t.Fatal(text)
	}
	if text := dockControlPhrase(*last); text != "Marked finished from a request file in the loop's folder" {
		t.Fatal(text)
	}
	if v := x.completionStatus(); v == nil || v.State != "applied" || v.SetAt == nil {
		t.Fatalf("status after the check: %+v", v)
	}
	if out := x.must("status", "-c", x.cfg); !strings.Contains(out, "this completion came from a request file") {
		t.Fatalf("status after the check:\n%s", out)
	}
	if !strings.Contains(x.runsLog(), `"action":"`+opCompletionRequested+`"`) {
		t.Fatal("the run log does not name the request")
	}

	write(t, x.completionPath(), string(saved), 0o600)
	x.must("tick", "-c", x.cfg)
	x.refusedBecause(completionDone.Error())
	x.must("resume", "-c", x.cfg)
	write(t, x.completionPath(), string(saved), 0o600)
	x.settle(x.loaded())
	x.refusedBecause(completionControls.Error())
	if x.controlFile().Completed {
		t.Fatal("a request was applied twice")
	}
	if v := x.completionStatus(); v != nil {
		t.Fatalf("status after the resume: %+v", v)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reports) != 1 {
		t.Fatalf("reported again: %q", reports)
	}
}

func TestEveryHoldWinsOverACompletionRequest(t *testing.T) {
	x := newCompletionFixture(t)
	x.finish()
	saved, err := os.ReadFile(x.completionPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := nativelane.RemoveCompletion(x.stateDir); err != nil {
		t.Fatal(err)
	}
	clear := x.controlFile()
	for _, tc := range []struct {
		name string
		set  func(*control.File)
		why  completionRefusal
	}{
		{"stop", func(f *control.File) { f.Stop = true }, completionStopped},
		{"pause", func(f *control.File) { f.Paused = true }, completionPaused},
		{"await-user", func(f *control.File) { f.AwaitingUser, f.Note = true, awaitQuestion }, completionHeld},
		{"question", func(f *control.File) { f.Question = &control.Question{} }, completionHeld},
		{"spent episode", func(f *control.File) { f.EpisodeHold = true }, completionHeld},
		{"unconfirmed brief", func(f *control.File) { f.BriefHold = []control.Brief{{Action: "handoff", Target: "primary"}} }, completionHeld},
		{"completed", func(f *control.File) { f.Completed = true }, completionDone},
		{"transfer", func(f *control.File) { f.PendingTransfer = &control.PendingBBTransfer{} }, completionMoving},
		{"superseded", func(f *control.File) { f.SupersededBy = "example-loop" }, completionMoving},
		{"disabled", func(f *control.File) { f.Enabled = false }, completionOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held := clear
			tc.set(&held)
			if err := control.Save(x.stateDir, held); err != nil {
				t.Fatal(err)
			}
			before := x.controlFile()
			os.Remove(filepath.Join(x.stateDir, state.LogName))
			if code, out, errs := x.finishAs(completionCodexID); code != exitFailed || out != "" || !strings.Contains(errs, "nothing requested: "+tc.why.Error()) || x.finishPending() {
				t.Fatalf("request: %d %s %s", code, out, errs)
			}
			write(t, x.completionPath(), string(saved), 0o600)
			x.editRequest(func(r *nativelane.CompletionRequest) { r.Binding.ControlAt = before.UpdatedAt })
			x.settle(x.loaded())
			x.refusedBecause(tc.why.Error())
			if after := x.controlFile(); !reflect.DeepEqual(after, before) {
				t.Fatalf("the hold changed:\n%+v\n%+v", before, after)
			}
		})
	}
}

func TestACompletionRequestIsRefusedAfterAChange(t *testing.T) {
	spec := control.GoalSpec{Title: "Example", ObjectiveRefs: []string{"example:objective"}, AcceptanceRefs: []string{"example:acceptance"}}
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, x *codexRequestFixture)
		why    completionRefusal
	}{
		{"paused and resumed", func(t *testing.T, x *codexRequestFixture) {
			x.must("pause", "-c", x.cfg)
			x.must("resume", "-c", x.cfg)
		}, completionControls},
		{"goal recorded", func(t *testing.T, x *codexRequestFixture) {
			if _, err := control.WriteGoal(x.stateDir, "example-coordinator", "", spec, "", 0); err != nil {
				t.Fatal(err)
			}
		}, completionGoal},
		{"task changed", func(t *testing.T, x *codexRequestFixture) {
			b, _ := os.ReadFile(x.cfg)
			write(t, x.cfg, strings.Replace(string(b), "Continue the fictional coordination task.", "Continue another fictional task.", 1), 0o600)
		}, completionGoal},
		{"working agreement changed", func(t *testing.T, x *codexRequestFixture) {
			previous := prompt.WorkingAgreementObserver
			t.Cleanup(func() { prompt.WorkingAgreementObserver = previous })
			prompt.WorkingAgreementObserver = func(string) prompt.WorkingAgreement {
				return prompt.WorkingAgreement{Project: "example-app", Items: "Goal: another fictional goal"}
			}
		}, completionGoal},
		{"goal unreadable", func(t *testing.T, x *codexRequestFixture) {
			write(t, filepath.Join(x.stateDir, control.GoalName), "{}", 0o600)
		}, completionGoalBad},
		{"another session", func(t *testing.T, x *codexRequestFixture) {
			write(t, filepath.Join(x.stateDir, "targets", "primary", "stdout"), `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c9"}`+"\n", 0o600)
		}, completionSession},
		{"session reset", func(t *testing.T, x *codexRequestFixture) {
			x.must("session", "reset", "-c", x.cfg)
		}, completionSession},
		{"another route", func(t *testing.T, x *codexRequestFixture) {
			st, err := state.Load(x.stateDir)
			if err != nil {
				t.Fatal(err)
			}
			st.ActiveTarget = "backup"
			if err := state.Save(x.stateDir, st); err != nil {
				t.Fatal(err)
			}
		}, completionSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCompletionFixture(t)
			x.finish()
			tc.change(t, x)
			x.settle(x.loaded())
			x.refusedBecause(tc.why.Error())
			if x.controlFile().Completed {
				t.Fatal("the loop was marked complete")
			}
		})
	}
	t.Run("goal replaced", func(t *testing.T) {
		x := newCompletionFixture(t)
		if _, err := control.WriteGoal(x.stateDir, "example-coordinator", "", spec, "", 0); err != nil {
			t.Fatal(err)
		}
		x.finish()
		os.Remove(filepath.Join(x.stateDir, control.GoalName))
		if _, err := control.WriteGoal(x.stateDir, "example-coordinator", "", spec, "", 0); err != nil {
			t.Fatal(err)
		}
		x.settle(x.loaded())
		x.refusedBecause(completionGoal.Error())
	})
	t.Run("goal revised", func(t *testing.T) {
		x := newCompletionFixture(t)
		g, err := control.WriteGoal(x.stateDir, "example-coordinator", "", spec, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		x.finish()
		if _, err := control.WriteGoal(x.stateDir, "example-coordinator", "", spec, g.ID, 1); err != nil {
			t.Fatal(err)
		}
		x.settle(x.loaded())
		x.refusedBecause(completionGoal.Error())
	})
}

func TestAHoldRequestWinsOverACompletionRequest(t *testing.T) {
	t.Run("both", func(t *testing.T) {
		x := newCompletionFixture(t)
		x.finish()
		x.ask()
		x.must("tick", "-c", x.cfg)
		if f := x.controlFile(); !f.AwaitingUser || f.Completed || f.Note != awaitQuestion {
			t.Fatalf("%+v", f)
		}
		x.refusedBecause(completionAsked.Error())
	})
	t.Run("unusable hold request", func(t *testing.T) {
		x := newCompletionFixture(t)
		x.finish()
		write(t, x.requestPath(), "{}", 0o600)
		x.settle(x.loaded())
		if f := x.controlFile(); f.AwaitingUser || f.Completed {
			t.Fatalf("%+v", f)
		}
		x.refusedBecause(completionAsked.Error())
	})
	t.Run("asked first", func(t *testing.T) {
		x := newCompletionFixture(t)
		x.ask()
		if code, _, errs := x.finishAs(completionCodexID); code != exitFailed || !strings.Contains(errs, completionAsked.Error()) || x.finishPending() {
			t.Fatal(code, errs)
		}
	})
	t.Run("asked during the check", func(t *testing.T) {
		x := newCompletionFixture(t)
		x.finish()
		x.ask()
		settleCompletionRequest(env{ctx: t.Context(), stdout: io.Discard, stderr: io.Discard}, x.loaded(), time.Now(), false)
		if x.controlFile().Completed {
			t.Fatal("completed over a request for a person")
		}
		x.refusedBecause(completionAsked.Error())
	})
}

func TestAnUnusableCompletionRequestCompletesNothing(t *testing.T) {
	x := newCompletionFixture(t)
	x.finish()
	saved, err := os.ReadFile(x.completionPath())
	if err != nil {
		t.Fatal(err)
	}
	reset := func(t *testing.T) {
		os.Remove(filepath.Join(x.stateDir, state.LogName))
		os.Remove(x.completionPath())
		write(t, x.completionPath(), string(saved), 0o600)
	}
	open := func(t *testing.T) {
		if x.controlFile().Completed {
			t.Fatal("the loop was marked complete")
		}
	}
	for name, edit := range map[string]func(*nativelane.CompletionRequest){
		"another loop": func(r *nativelane.CompletionRequest) { r.Loop = "example-other" },
		"expired":      func(r *nativelane.CompletionRequest) { r.RequestedAt = r.RequestedAt.Add(-25 * time.Hour) },
		"future":       func(r *nativelane.CompletionRequest) { r.RequestedAt = r.RequestedAt.Add(time.Hour) },
		"version":      func(r *nativelane.CompletionRequest) { r.Version = 2 },
		"no session":   func(r *nativelane.CompletionRequest) { r.Binding.Session = "" },
	} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			x.editRequest(edit)
			x.settle(x.loaded())
			open(t)
			why := map[string]string{"expired": "it expired", "future": "it is dated in the future"}[name]
			if why == "" {
				why = "it is not a request for this loop"
			}
			x.refusedBecause(why)
		})
	}
	for name, body := range map[string]string{
		"unknown field": strings.Replace(string(saved), "{", `{"resume":true,`, 1),
		"empty":         "",
		"too large":     string(saved) + strings.Repeat(" ", 64<<10),
	} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			write(t, x.completionPath(), body, 0o600)
			if v := x.completionStatus(); v == nil || v.State != "unreadable" {
				t.Fatalf("status: %+v", v)
			}
			x.settle(x.loaded())
			open(t)
			x.refusedBecause("it ")
		})
	}
	t.Run("link", func(t *testing.T) {
		reset(t)
		target := filepath.Join(t.TempDir(), "example.json")
		write(t, target, string(saved), 0o600)
		os.Remove(x.completionPath())
		if err := os.Symlink(target, x.completionPath()); err != nil {
			t.Fatal(err)
		}
		x.settle(x.loaded())
		open(t)
		x.refusedBecause("it ")
		if _, err := os.Stat(target); err != nil {
			t.Fatal("the link's target was removed", err)
		}
	})
	t.Run("reviewed completion", func(t *testing.T) {
		reset(t)
		cfg := x.loaded()
		cfg.Loop.AssignmentCompletion = true
		x.settle(cfg)
		open(t)
		x.refusedBecause(completionReviewed.Error())
	})
	t.Run("control lock held", func(t *testing.T) {
		reset(t)
		l, err := lock.AcquireNamed(x.stateDir, lock.Control)
		if err != nil {
			t.Fatal(err)
		}
		x.settle(x.loaded())
		l.Release()
		open(t)
		if !x.finishPending() {
			t.Fatal("a request that could not be decided was dropped")
		}
	})
	t.Run("not removable", func(t *testing.T) {
		reset(t)
		dir := nativelane.RequestsDir(x.stateDir)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		x.settle(x.loaded())
		open(t)
	})
	t.Run("ended between removing and saving", func(t *testing.T) {
		reset(t)
		cfg := x.loaded()
		if err := os.Chmod(x.stateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		x.settle(cfg)
		os.Chmod(x.stateDir, 0o700)
		open(t)
		if x.finishPending() {
			t.Fatal("the request was still there after it was taken")
		}
		x.settle(cfg)
		open(t)
	})
	for name, dir := range map[string]string{"link for the folder": nativelane.RequestsDir(x.stateDir), "link above the folder": nativelane.Dir(x.stateDir)} {
		t.Run(name, func(t *testing.T) {
			reset(t)
			elsewhere := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.Rename(dir, elsewhere); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, dir); err != nil {
				t.Fatal(err)
			}
			defer func() {
				os.Remove(dir)
				os.Rename(elsewhere, dir)
			}()
			x.settle(x.loaded())
			open(t)
			if !x.finishPending() {
				t.Fatal("a file was removed through a link")
			}
			if code, _, errs := x.finishAs(completionCodexID); code != exitFailed || !strings.Contains(errs, "nothing was requested") {
				t.Fatal(code, errs)
			}
		})
	}
	t.Run("usable", func(t *testing.T) {
		reset(t)
		x.settle(x.loaded())
		if !x.controlFile().Completed {
			t.Fatal("the control case was refused", x.runsLog())
		}
	})
}

func TestOnlyTheLoopsCurrentCodexSessionRequestsCompletion(t *testing.T) {
	x := newCompletionFixture(t)
	for _, id := range []string{"", "00000000-0000-4000-8000-0000000000c9"} {
		if code, _, errs := x.finishAs(id); code != exitFailed || !strings.Contains(errs, completionSession.Error()) || x.finishPending() {
			t.Fatal(id, code, errs)
		}
	}
	t.Setenv(nativelane.EnvLaneID, "docs")
	if code, _, errs := x.finishAs(completionCodexID); code != exitFailed || !strings.Contains(errs, "nothing was requested") || x.finishPending() {
		t.Fatal("a lane requested completion", code, errs)
	}
	os.Unsetenv(nativelane.EnvLaneID)
	path := filepath.Join(x.stateDir, lock.Control+".lock")
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o600)
	t.Setenv(codexSessionVar, completionCodexID)
	for _, marker := range []string{"", t.TempDir()} {
		t.Setenv("LOOPTENDER_SUPERVISED_LOOP", marker)
		if code, _, errs := x.cli("complete", "-c", x.cfg); code != exitFailed || !strings.Contains(errs, "nothing was requested") || x.finishPending() {
			t.Fatal(marker, code, errs)
		}
	}
}
