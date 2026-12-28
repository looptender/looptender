//go:build unix

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	threadNote      = "Release notes are merged."
	threadConfirms  = "asked through the BB plugin as thread thr_primary, which BB does not confirm"
	threadGoalTitle = "Example"
)

var threadGoal = control.GoalSpec{Title: threadGoalTitle, ObjectiveRefs: []string{"example:objective"}, AcceptanceRefs: []string{"example:acceptance"}}

type threadRequestFixture struct {
	*fixture
	stateDir string
	via      string
}

func newThreadRequestFixture(t *testing.T) *threadRequestFixture {
	t.Helper()
	f := newFixture(t)
	previousAnswers, previousInput := stopDaemonAnswers, requestNoteStdin
	stopDaemonAnswers = func(context.Context, string) bool { return true }
	t.Cleanup(func() { stopDaemonAnswers, requestNoteStdin = previousAnswers, previousInput })
	x := &threadRequestFixture{fixture: f, stateDir: filepath.Join(f.dir, "state"), via: "bb-plugin"}
	x.save(control.File{Enabled: true, Ownership: &control.Ownership{ThreadID: "thr_primary", Generation: 3}})
	return x
}

func (x *threadRequestFixture) save(f control.File) {
	x.t.Helper()
	if err := control.Save(x.stateDir, f); err != nil {
		x.t.Fatal(err)
	}
}

func (x *threadRequestFixture) controls() control.File {
	x.t.Helper()
	f, err := control.Load(x.stateDir)
	if err != nil {
		x.t.Fatal(err)
	}
	return f
}

func (x *threadRequestFixture) request(cmd, thread string) (int, string, string) {
	x.t.Helper()
	x.t.Setenv("BB_THREAD_ID", thread)
	defer os.Setenv("BB_THREAD_ID", "")
	requestNoteStdin = strings.NewReader(threadNote + "\n")
	return x.run(cmd, "--request", "--via", x.via, "--note-stdin")
}

func (x *threadRequestFixture) ask(cmd string) {
	x.t.Helper()
	if code, out, errs := x.request(cmd, "thr_primary"); code != exitOK || !strings.Contains(out, "requested, not ") || !strings.Contains(out, "expires at ") || !x.waiting(cmd) {
		x.t.Fatalf("%s: %d %s %s", cmd, code, out, errs)
	}
}

func (x *threadRequestFixture) path(cmd string) string {
	return filepath.Join(nativelane.RequestsDir(x.stateDir), cmd+".request")
}

func (x *threadRequestFixture) waiting(cmd string) bool {
	_, err := os.Lstat(x.path(cmd))
	return err == nil
}

func (x *threadRequestFixture) edit(cmd string, change func(request, binding map[string]any)) {
	x.t.Helper()
	b, err := os.ReadFile(x.path(cmd))
	if err != nil {
		x.t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(b, &r); err != nil {
		x.t.Fatal(err)
	}
	change(r, r["binding"].(map[string]any))
	if b, err = json.Marshal(r); err != nil {
		x.t.Fatal(err)
	}
	write(x.t, x.path(cmd), string(b), 0o600)
}

func (x *threadRequestFixture) settle() {
	x.t.Helper()
	cfg, err := config.Load(x.cfg)
	if err != nil {
		x.t.Fatal(err)
	}
	x.settleWith(cfg)
}

func (x *threadRequestFixture) settleWith(cfg *config.Config) {
	x.t.Helper()
	settleFixedRequests(env{ctx: x.t.Context(), stdout: io.Discard, stderr: io.Discard}, cfg, time.Now())
}

func (x *threadRequestFixture) log() string {
	b, _ := os.ReadFile(filepath.Join(x.stateDir, state.LogName))
	return string(b)
}

func (x *threadRequestFixture) refused(cmd, why string) {
	x.t.Helper()
	if log := x.log(); x.waiting(cmd) || !strings.Contains(log, cmd+"_request_refused") || !strings.Contains(log, why) {
		x.t.Fatalf("want a recorded refusal %q, waiting %t:\n%s", why, x.waiting(cmd), log)
	}
}

func (x *threadRequestFixture) status() (text string, awaiting, completion *awaitRequestView) {
	x.t.Helper()
	code, text, errs := x.run("status")
	if code != exitOK {
		x.t.Fatal(errs)
	}
	_, raw, _ := x.run("status", "--json")
	var st struct {
		AwaitRequest      *awaitRequestView `json:"awaitRequest"`
		CompletionRequest *awaitRequestView `json:"completionRequest"`
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		x.t.Fatal(err)
	}
	return text, st.AwaitRequest, st.CompletionRequest
}

func TestABBThreadsCompletionRequestIsRecordedByTheSupervisor(t *testing.T) {
	x := newThreadRequestFixture(t)
	var mu sync.Mutex
	var reports []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reports = append(reports, string(b))
		mu.Unlock()
	}))
	defer hook.Close()
	t.Setenv("KEEPGOING_WEBHOOK_URL", hook.URL)
	raw, err := os.ReadFile(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, x.cfg, strings.Replace(string(raw), "await_user]", "await_user, complete]", 1), 0o600)
	goal, err := control.WriteGoal(x.stateDir, "example-loop", "", threadGoal, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	before := x.controls()
	x.ask("complete")
	if after := x.controls(); !reflect.DeepEqual(after, before) {
		t.Fatal("the request changed the control record by itself")
	}
	var saved struct {
		Version int            `json:"version"`
		Via     string         `json:"via"`
		Note    string         `json:"note"`
		Binding map[string]any `json:"binding"`
	}
	b, _ := os.ReadFile(x.path("complete"))
	if err := json.Unmarshal(b, &saved); err != nil || saved.Version != 2 || saved.Via != "bb-plugin" || saved.Note != threadNote ||
		saved.Binding["thread"] != "thr_primary" || saved.Binding["ownerThread"] != "thr_primary" || saved.Binding["ownerGeneration"] != float64(3) || saved.Binding["goalId"] != goal.ID || saved.Binding["goalRevision"] != float64(1) {
		t.Fatalf("%v %s", err, b)
	}
	if text, _, v := x.status(); v == nil || v.State != "pending" || v.Thread != "thr_primary" || !strings.Contains(text, threadConfirms) || strings.Contains(text, threadNote) {
		t.Fatalf("status before the check: %+v\n%s", v, text)
	}
	if code, out, errs := x.request("complete", "thr_primary"); code != exitFailed || out != "" || !strings.Contains(errs, "still pending") {
		t.Fatalf("second request: %d %s %s", code, out, errs)
	}
	if v := x.tick(); v["action"] != "none" || x.read("thr_primary.told") != "" {
		t.Fatalf("the check that recorded the completion also sent a turn: %v", v)
	}
	f := x.controls()
	if !f.Completed || f.Note != threadNote || f.Completion == nil || f.Completion.GoalID != goal.ID || x.waiting("complete") {
		t.Fatalf("completion not recorded: %+v", f)
	}
	want := before
	want.Completed, want.Completion, want.Note, want.UpdatedAt = f.Completed, f.Completion, f.Note, f.UpdatedAt
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("the request changed more than the completion:\n%+v\n%+v", before, f)
	}
	mu.Lock()
	if len(reports) != 1 || !strings.Contains(reports[0], threadConfirms) || !strings.Contains(reports[0], `"callerConfirmed":false`) || strings.Contains(reports[0], threadNote) {
		t.Fatalf("reports: %q", reports)
	}
	mu.Unlock()
	last := lastControlChange(x.stateDir)
	if last == nil || last.ControlChange.Operation != "bb_plugin_complete_requested" || last.ControlChange.Caller != "unavailable" {
		t.Fatalf("history: %+v", last)
	}
	if text := describeIncident(*last); !strings.Contains(text, "asked through the BB plugin as a thread BB does not confirm") || !strings.Contains(text, "from a completion request") || strings.Contains(text, "thr_primary") {
		t.Fatal(text)
	}
	if log := x.log(); !strings.Contains(log, `"callerConfirmed":false`) || !strings.Contains(log, `"thread":"thr_primary"`) {
		t.Fatal(log)
	}
	if text, _, v := x.status(); v == nil || v.State != "applied" || v.Thread != "thr_primary" || !strings.Contains(text, threadConfirms) {
		t.Fatalf("status after the check: %+v\n%s", v, text)
	}
	if code, _, errs := x.request("complete", "thr_primary"); code != exitFailed || !strings.Contains(errs, completionDone.Error()) {
		t.Fatal(code, errs)
	}
	x.run("resume")
	write(t, x.path("complete"), string(b), 0o600)
	x.settle()
	x.refused("complete", completionControls.Error())
	if x.controls().Completed {
		t.Fatal("a request was applied twice")
	}
}

func TestABBThreadsHoldRequestIsSetByTheSupervisorAndOnlyAPersonLiftsIt(t *testing.T) {
	x := newThreadRequestFixture(t)
	before := x.controls()
	x.ask("await-user")
	if !reflect.DeepEqual(before, x.controls()) {
		t.Fatal("the request changed the control record by itself")
	}
	if text, v, _ := x.status(); v == nil || v.State != "pending" || !strings.Contains(text, threadConfirms) {
		t.Fatalf("status before the check: %+v\n%s", v, text)
	}
	if v := x.tick(); v["action"] != "none" || x.read("thr_primary.told") != "" {
		t.Fatalf("the check that set the hold also sent a turn: %v", v)
	}
	f := x.controls()
	if !f.AwaitingUser || f.Note != threadNote || f.AwaitingOrigin != nil || x.waiting("await-user") {
		t.Fatalf("%+v", f)
	}
	last := lastControlChange(x.stateDir)
	if last == nil || last.ControlChange.Operation != "bb_plugin_await-user_requested" || !isRestrictiveHoldOp(last.ControlChange.Operation) {
		t.Fatalf("history: %+v", last)
	}
	if text := describeIncident(*last); !strings.Contains(text, "a thread BB does not confirm") || !strings.Contains(text, "from a request file") {
		t.Fatal(text)
	}
	if text, v, _ := x.status(); v == nil || v.State != "applied" || !strings.Contains(text, threadConfirms) {
		t.Fatalf("status after the check: %+v\n%s", v, text)
	}
	t.Setenv("BB_THREAD_ID", "thr_primary")
	for _, args := range [][]string{{"resume"}, {"await-user", "--withdraw", "--note", "fictional reason"}} {
		if code, out, errs := x.run(args...); code == exitOK || !x.controls().AwaitingUser {
			t.Fatalf("%v lifted the hold: %s %s", args, out, errs)
		}
	}
	os.Setenv("BB_THREAD_ID", "")
	if code, _, errs := x.request("await-user", "thr_primary"); code != exitFailed || !strings.Contains(errs, awaitHeld) {
		t.Fatal(code, errs)
	}
}

func TestEveryControlStateDecidesABBThreadsRequest(t *testing.T) {
	x := newThreadRequestFixture(t)
	clear := x.controls()
	const applied, waits = "applied", "waits"
	for _, tc := range []struct {
		name            string
		set             func(*control.File)
		complete, await string
	}{
		{"enabled", func(*control.File) {}, applied, applied},
		{"no recorded owner", func(f *control.File) { f.Ownership = nil }, applied, applied},
		{"another owner", func(f *control.File) { f.Ownership.ThreadID = "thr_other" }, applied, applied},
		{"stop", func(f *control.File) { f.Stop = true }, completionStopped.Error(), awaitStopped},
		{"pause", func(f *control.File) { f.Paused = true }, completionPaused.Error(), waits},
		{"await-user", func(f *control.File) { f.AwaitingUser = true }, completionHeld.Error(), awaitHeld},
		{"question", func(f *control.File) { f.Question, f.AwaitingUser = &control.Question{}, true }, completionHeld.Error(), awaitHeld},
		{"spent episode", func(f *control.File) { f.EpisodeHold, f.AwaitingUser = true, true }, completionHeld.Error(), awaitHeld},
		{"unconfirmed brief", func(f *control.File) {
			f.BriefHold, f.AwaitingUser = []control.Brief{{Action: "handoff", Target: "primary"}}, true
		}, completionHeld.Error(), awaitHeld},
		{"completed", func(f *control.File) { f.Completed = true }, completionDone.Error(), waits},
		{"transfer", func(f *control.File) { f.PendingTransfer = &control.PendingBBTransfer{} }, completionMoving.Error(), ""},
		{"superseded", func(f *control.File) { f.SupersededBy = "example-other" }, completionMoving.Error(), ""},
		{"disabled", func(f *control.File) { f.Enabled = false }, completionOff.Error(), waits},
	} {
		for cmd, want := range map[string]string{"complete": tc.complete, "await-user": tc.await} {
			if want == "" {
				continue
			}
			t.Run(cmd+" "+tc.name, func(t *testing.T) {
				held := clear
				owner := *clear.Ownership
				held.Ownership = &owner
				tc.set(&held)
				x.save(held)
				before := x.controls()
				os.Remove(filepath.Join(x.stateDir, state.LogName))
				os.Remove(x.path("complete"))
				os.Remove(x.path("await-user"))
				refusal := want != applied && want != waits
				code, out, errs := x.request(cmd, "thr_primary")
				if refusal {
					if code != exitFailed || out != "" || !strings.Contains(errs, "nothing requested: "+want) || x.waiting(cmd) {
						t.Fatalf("request: %d %s %s", code, out, errs)
					}
					open := clear
					openOwner := *clear.Ownership
					open.Ownership = &openOwner
					x.save(open)
					x.ask(cmd)
					saved, _ := os.ReadFile(x.path(cmd))
					x.save(held)
					before = x.controls()
					write(t, x.path(cmd), string(saved), 0o600)
					if cmd == "complete" {
						x.edit(cmd, func(_, b map[string]any) { b["controlAt"] = before.UpdatedAt })
					}
				} else if code != exitOK {
					t.Fatalf("request: %d %s %s", code, out, errs)
				}
				x.settle()
				after := x.controls()
				switch want {
				case applied:
					if x.waiting(cmd) || after.Completed != (cmd == "complete") || after.AwaitingUser != (cmd == "await-user") {
						t.Fatalf("%+v\n%s", after, x.log())
					}
				case waits:
					if !x.waiting(cmd) || !reflect.DeepEqual(before, after) || !strings.Contains(out, "the request waits until that ends") {
						t.Fatalf("%+v %s", after, out)
					}
				default:
					x.refused(cmd, want)
					if !reflect.DeepEqual(before, after) {
						t.Fatalf("the hold changed:\n%+v\n%+v", before, after)
					}
				}
			})
		}
	}
	t.Run("a wait", func(t *testing.T) {
		os.Remove(x.path("complete"))
		os.Remove(x.path("await-user"))
		x.save(clear)
		if code, _, errs := x.run("wait", "--until", "time:"+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := x.request("complete", "thr_primary"); code != exitFailed || !strings.Contains(errs, completionHeld.Error()) {
			t.Fatal(code, errs)
		}
		x.ask("await-user")
		x.settle()
		if !x.waiting("await-user") {
			t.Fatal("the request did not wait for the wait to end")
		}
	})
}

func TestEachBoundValueEndsABBThreadsRequest(t *testing.T) {
	x := newThreadRequestFixture(t)
	if _, err := control.WriteGoal(x.stateDir, "example-loop", "", threadGoal, "", 0); err != nil {
		t.Fatal(err)
	}
	set := func(key string, value any) func(map[string]any, map[string]any) {
		return func(_, b map[string]any) { b[key] = value }
	}
	const other = "thr_other"
	for _, tc := range []struct {
		name            string
		change          func(request, binding map[string]any)
		complete, await string
	}{
		{"thread", set("thread", other), completionThread.Error(), completionThread.Error()},
		{"owner", set("ownerThread", other), completionOwner.Error(), completionOwner.Error()},
		{"owner generation", set("ownerGeneration", 2), completionOwner.Error(), completionOwner.Error()},
		{"no owner then", func(_, b map[string]any) { b["ownerThread"], b["ownerGeneration"] = "", 0 }, completionOwner.Error(), completionOwner.Error()},
		{"controls", set("controlAt", "2030-01-02T03:04:05Z"), completionControls.Error(), ""},
		{"task", set("task", strings.Repeat("a", 64)), completionGoal.Error(), ""},
		{"goal", set("goalId", "goal_"+strings.Repeat("b", 32)), completionGoal.Error(), ""},
		{"goal revision", set("goalRevision", 2), completionGoal.Error(), ""},
		{"expired", func(r, _ map[string]any) { r["requestedAt"] = time.Now().Add(-25 * time.Hour) }, "it expired", "it expired"},
		{"future", func(r, _ map[string]any) { r["requestedAt"] = time.Now().Add(time.Hour) }, "it is dated in the future", "it is dated in the future"},
		{"another loop", func(r, _ map[string]any) { r["loop"] = "example-other" }, "it is not a request for this loop", "it is not a request for this loop"},
		{"another way", func(r, _ map[string]any) { r["via"] = "example" }, "it is not a request for this loop", "it is not a request for this loop"},
		{"newer version", func(r, _ map[string]any) { r["version"] = 3 }, "it is not a request for this loop", "it is not a request for this loop"},
		{"older version", func(r, _ map[string]any) { r["version"] = 1 }, "it is not a request for this loop", "it is not a request for this loop"},
		{"unknown field", func(r, _ map[string]any) { r["resume"] = true }, "it is not a request for this loop", "it is not a request for this loop"},
		{"unknown binding", set("session", "example"), "it is not a request for this loop", "it is not a request for this loop"},
		{"not a thread", set("thread", "example"), "it is not a request for this loop", "it is not a request for this loop"},
		{"unchanged", func(_, _ map[string]any) {}, "", ""},
	} {
		for cmd, why := range map[string]string{"complete": tc.complete, "await-user": tc.await} {
			if why == "" && tc.name != "unchanged" {
				continue
			}
			t.Run(cmd+" "+tc.name, func(t *testing.T) {
				os.Remove(filepath.Join(x.stateDir, state.LogName))
				os.Remove(x.path("complete"))
				os.Remove(x.path("await-user"))
				f := x.controls()
				f.Completed, f.AwaitingUser = false, false
				x.save(f)
				x.ask(cmd)
				x.edit(cmd, tc.change)
				x.settle()
				after := x.controls()
				if why == "" {
					if !after.Completed && !after.AwaitingUser {
						t.Fatal("the control case was refused", x.log())
					}
					return
				}
				x.refused(cmd, why)
				if after.Completed || after.AwaitingUser {
					t.Fatalf("%+v", after)
				}
			})
		}
	}
}

func TestAChangeAfterABBThreadAskedWins(t *testing.T) {
	for _, tc := range []struct {
		name            string
		change          func(t *testing.T, x *threadRequestFixture)
		complete, await string
	}{
		{"stopped", func(t *testing.T, x *threadRequestFixture) { x.run("stop") }, completionStopped.Error(), awaitStopped},
		{"paused", func(t *testing.T, x *threadRequestFixture) { x.run("pause") }, completionPaused.Error(), ""},
		{"paused and resumed", func(t *testing.T, x *threadRequestFixture) { x.run("pause"); x.run("resume") }, completionControls.Error(), ""},
		{"taken over", func(t *testing.T, x *threadRequestFixture) {
			t.Setenv("BB_THREAD_ID", "thr_other")
			if code, _, errs := x.run("enable", "--take-over"); code != exitOK {
				t.Fatal(errs)
			}
			os.Setenv("BB_THREAD_ID", "")
		}, completionOwner.Error(), completionOwner.Error()},
		{"goal recorded", func(t *testing.T, x *threadRequestFixture) {
			if _, err := control.WriteGoal(x.stateDir, "example-loop", "", threadGoal, "", 0); err != nil {
				t.Fatal(err)
			}
		}, completionGoal.Error(), ""},
		{"task changed", func(t *testing.T, x *threadRequestFixture) {
			b, _ := os.ReadFile(x.cfg)
			write(t, x.cfg, strings.Replace(string(b), "Continue the fictional loop.", "Continue another fictional loop.", 1), 0o600)
		}, completionGoal.Error(), ""},
		{"working agreement changed", func(t *testing.T, x *threadRequestFixture) {
			previous := prompt.WorkingAgreementObserver
			t.Cleanup(func() { prompt.WorkingAgreementObserver = previous })
			prompt.WorkingAgreementObserver = func(string) prompt.WorkingAgreement {
				return prompt.WorkingAgreement{Project: "example-app", Items: "Goal: another fictional goal"}
			}
		}, completionGoal.Error(), ""},
		{"moved to another route", func(t *testing.T, x *threadRequestFixture) {
			moveRoute(t, x, "claude-other-account")
		}, completionThread.Error(), completionThread.Error()},
	} {
		for cmd, why := range map[string]string{"complete": tc.complete, "await-user": tc.await} {
			if why == "" {
				continue
			}
			t.Run(cmd+" "+tc.name, func(t *testing.T) {
				x := newThreadRequestFixture(t)
				x.ask(cmd)
				tc.change(t, x)
				before := x.controls()
				x.settle()
				x.refused(cmd, why)
				if !reflect.DeepEqual(before, x.controls()) {
					t.Fatal("a refused request changed the controls")
				}
			})
		}
	}
}

func moveRoute(t *testing.T, x *threadRequestFixture, target string) {
	t.Helper()
	st, err := state.Load(x.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	st.ActiveTarget = target
	if err := state.Save(x.stateDir, st); err != nil {
		t.Fatal(err)
	}
}

func TestAPersonsHoldRequestWinsOverABBThreadsCompletion(t *testing.T) {
	x := newThreadRequestFixture(t)
	x.ask("complete")
	x.ask("await-user")
	x.settle()
	if f := x.controls(); !f.AwaitingUser || f.Completed {
		t.Fatalf("%+v", f)
	}
	x.refused("complete", completionAsked.Error())

	y := newThreadRequestFixture(t)
	y.ask("await-user")
	if code, _, errs := y.request("complete", "thr_primary"); code != exitFailed || !strings.Contains(errs, completionAsked.Error()) || y.waiting("complete") {
		t.Fatal(code, errs)
	}
}

func TestOnlyTheThreadTheLoopRunsInMayAsk(t *testing.T) {
	x := newThreadRequestFixture(t)
	none := func(name, thread, why string) {
		t.Helper()
		for _, cmd := range []string{"complete", "await-user"} {
			if code, out, errs := x.request(cmd, thread); code != exitFailed || out != "" || !strings.Contains(errs, "nothing requested: "+why) || x.waiting(cmd) {
				t.Fatalf("%s %s: %d %s %s", name, cmd, code, out, errs)
			}
		}
	}
	none("no thread", "", threadRequestCaller)
	none("not a thread", "example", threadRequestCaller)
	none("another thread", "thr_other", completionThread.Error())
	none("a fallback's thread", "thr_alt", completionThread.Error())
	t.Setenv(nativelane.EnvLaneID, "docs")
	none("a lane", "thr_primary", threadRequestLane)
	os.Unsetenv(nativelane.EnvLaneID)
	moveRoute(t, x, "claude-other-account")
	none("the earlier thread after a handoff", "thr_primary", completionThread.Error())
	if code, _, errs := x.request("complete", "thr_alt"); code != exitOK {
		t.Fatal("the thread the loop moved to was refused", errs)
	}
	moveRoute(t, x, "example-missing")
	os.Remove(x.path("complete"))
	none("an unknown route", "thr_primary", completionThread.Error())
	moveRoute(t, x, "")
	f := x.controls()
	f.BBTarget = "thr_other"
	x.save(f)
	none("a loop bound to another thread", "thr_primary", completionThread.Error())
	f.BBTarget = ""
	f.Ownership.Generation = 0
	x.save(f)
	none("a damaged owner", "thr_primary", completionOwnerBad.Error())
}

func TestARequestTakesItsNoteOnlyFromStandardInput(t *testing.T) {
	x := newThreadRequestFixture(t)
	t.Setenv("BB_THREAD_ID", "thr_primary")
	for _, args := range [][]string{
		{"complete", "--request", "--via", "bb-plugin", "--note", "fictional private note"},
		{"await-user", "--request", "--via", "bb-plugin", "--note", "fictional private note"},
		{"complete", "--request", "--via", "bb-plugin", "--review-file", "example.json"},
		{"await-user", "--request", "--via", "bb-plugin", "--withdraw"},
		{"complete", "--request", "--via", "bb-plugin", "extra"},
		{"complete", "--request"},
		{"complete", "--request", "--via", "example"},
		{"complete", "--via", "bb-plugin"},
		{"complete", "--note-stdin"},
		{"resume", "--request", "--via", "bb-plugin"},
		{"stop", "--request", "--via", "bb-plugin"},
	} {
		if code, out, errs := x.run(args...); code != exitUsage || out != "" || strings.Contains(errs, "fictional private note") || x.waiting("complete") || x.waiting("await-user") {
			t.Fatalf("%v: %d %s %s", args, code, out, errs)
		}
	}
	for note, ok := range map[string]bool{strings.Repeat("x", nativelane.MaxAwaitNote): true, strings.Repeat("x", nativelane.MaxAwaitNote) + "\r\n": true, strings.Repeat("x", nativelane.MaxAwaitNote+1): false, "\xff": false} {
		os.Remove(x.path("complete"))
		requestNoteStdin = strings.NewReader(note)
		if code, _, errs := x.run("complete", "--request", "--via", "bb-plugin", "--note-stdin"); (code == exitOK) != ok || x.waiting("complete") != ok {
			t.Fatal(len(note), code, errs)
		}
	}
	os.Remove(x.path("complete"))
	requestNoteStdin = strings.NewReader("not read")
	if code, _, errs := x.run("complete", "--request", "--via", "bb-plugin"); code != exitOK {
		t.Fatal(errs)
	}
	if b, _ := os.ReadFile(x.path("complete")); strings.Contains(string(b), "not read") {
		t.Fatal("a note was read without --note-stdin")
	}
}

func TestARequestSaysWhenNoSupervisorAnswers(t *testing.T) {
	x := newThreadRequestFixture(t)
	stopDaemonAnswers = func(context.Context, string) bool { return false }
	if code, out, errs := x.request("complete", "thr_primary"); code != exitOK || !strings.Contains(out, "No supervisor answered for this loop, so nothing is recorded until one runs") || !x.waiting("complete") {
		t.Fatal(code, out, errs)
	}
}

func TestABBThreadsRequestIsAppliedAtMostOnce(t *testing.T) {
	for _, cmd := range []string{"complete", "await-user"} {
		t.Run(cmd, func(t *testing.T) {
			x := newThreadRequestFixture(t)
			x.ask(cmd)
			cfg, err := config.Load(x.cfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := nativelane.RequestsDir(x.stateDir)
			os.Chmod(dir, 0o500)
			x.settleWith(cfg)
			os.Chmod(dir, 0o700)
			if f := x.controls(); f.Completed || f.AwaitingUser {
				t.Fatal("a request that cannot be removed was applied")
			}
			if !x.waiting(cmd) {
				t.Skip("this account can write in read-only folders")
			}
			os.Chmod(x.stateDir, 0o500)
			x.settleWith(cfg)
			os.Chmod(x.stateDir, 0o700)
			if f := x.controls(); f.Completed || f.AwaitingUser || x.waiting(cmd) {
				t.Fatalf("a failed save after the file was removed: %+v, waiting %t", f, x.waiting(cmd))
			}
			x.settleWith(cfg)
			if f := x.controls(); f.Completed || f.AwaitingUser {
				t.Fatal("a failed save was retried")
			}
			x.ask(cmd)
		})
	}
}

func TestARequestFolderThatIsNotTheLoopsOwnIsRefused(t *testing.T) {
	x := newThreadRequestFixture(t)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, nativelane.Dir(x.stateDir)); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"complete", "await-user"} {
		if code, _, errs := x.request(cmd, "thr_primary"); code != exitFailed || !strings.Contains(errs, nativelane.ErrFolderNotOwn.Error()) || strings.Contains(errs, x.stateDir) {
			t.Fatal(code, errs)
		}
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatal("a folder was created through a link", entries)
	}
}

func TestAReviewedCompletionAndAnArchivedLoopRefuseABBThreadsRequest(t *testing.T) {
	x := newThreadRequestFixture(t)
	x.ask("complete")
	cfg, err := config.Load(x.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Loop.AssignmentCompletion = true
	x.settleWith(cfg)
	x.refused("complete", completionReviewed.Error())

	x.run("pause")
	if code, _, errs := x.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	for _, cmd := range []string{"complete", "await-user"} {
		if code, _, errs := x.request(cmd, "thr_primary"); code != exitFailed || !strings.Contains(errs, threadRequestArchive) || x.waiting(cmd) {
			t.Fatal(cmd, code, errs)
		}
	}
}

func TestTheAssignmentReviewIsCheckedForTheRequestsThread(t *testing.T) {
	x := newThreadRequestFixture(t)
	raw, _ := os.ReadFile(x.cfg)
	write(t, x.cfg, strings.Replace(string(raw), "  name:", "  assignment_lifecycle: true\n  name:", 1), 0o600)
	if code, _, errs := x.request("await-user", "thr_primary"); code != exitFailed || !strings.Contains(errs, "assignment") || x.waiting("await-user") {
		t.Fatal("an unreviewed loop asked for a person", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "thr_primary")
	must := func(args ...string) {
		t.Helper()
		if code, _, errs := x.run(args...); code != exitOK {
			t.Fatal(args, errs)
		}
	}
	file := func(body any) string {
		t.Helper()
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "input.json")
		write(t, path, string(b), 0o600)
		return path
	}
	write(t, filepath.Join(x.bbDir, "thr_primary.show"), `{"thread":{"id":"thr_primary","status":"idle"}}`, 0o600)
	write(t, filepath.Join(x.bbDir, "thr_primary.children"), `[{"id":"thr_example_docs"}]`, 0o600)
	write(t, filepath.Join(x.bbDir, "thr_example_docs.show"), `{"thread":{"id":"thr_example_docs","parentThreadId":"thr_primary","status":"idle"}}`, 0o600)
	must("goal", "create", "--file", file(threadGoal))
	must("assignment", "review", "--file", file(map[string]any{"assignments": []any{map[string]any{"id": "docs", "lane": "thr_example_docs", "scopeRefs": []string{"example:docs"}, "authorizationRefs": []string{"example:authority"}}}}))
	revise := func(verb string, body any) {
		t.Helper()
		r, err := control.LoadAssignments(x.stateDir)
		if err != nil {
			t.Fatal(err)
		}
		must("assignment", verb, "--file", file(body), "--id", r.ID, "--revision", strconv.Itoa(len(r.Revisions)))
	}
	revise("handoff", control.AssignmentHandoff{Assignment: "docs", AssignmentRevision: 1, DeclaredBy: "thr_example_docs", DeclaredAt: time.Now().UTC(), Outcome: "waiting", Availability: "available", Blocker: "person", NextOwner: "person", EvidenceRefs: []string{"example:evidence"}, RemainingRefs: []string{"example:remaining"}, DependencyRefs: []string{"example:decision"}})
	revise("acknowledge", map[string]any{"assignment": "docs", "handoffRevision": 1})
	x.ask("await-user")
	saved, _ := os.ReadFile(x.path("await-user"))
	t.Setenv("BB_THREAD_ID", "thr_other")
	x.settle()
	if !x.controls().AwaitingUser {
		t.Fatal("the review was checked for the supervisor's own thread", x.log())
	}

	f := x.controls()
	f.AwaitingUser = false
	f.Ownership.ThreadID = "thr_other"
	x.save(f)
	write(t, x.path("await-user"), string(saved), 0o600)
	x.edit("await-user", func(_, b map[string]any) { b["ownerThread"] = "thr_other" })
	x.settle()
	if x.controls().AwaitingUser {
		t.Fatal("a thread that does not own the loop passed the owner's review")
	}
	x.refused("await-user", control.ErrOwnerConflict.Error())
}

func TestAFalseClaimIsAcceptedAsThatThreadAndSaysSo(t *testing.T) {
	x := newThreadRequestFixture(t)
	t.Setenv("BB_THREAD_TOKEN", "fictional-token-of-another-thread")
	x.ask("complete")
	x.settle()
	if !x.controls().Completed {
		t.Fatal("the documented limit changed: a claimed thread is no longer accepted")
	}
	if text, _, _ := x.status(); !strings.Contains(text, threadConfirms) {
		t.Fatal(text)
	}
	for _, body := range []string{x.log(), string(mustReadFile(t, filepath.Join(x.stateDir, control.FileName)))} {
		if strings.Contains(body, "fictional-token") {
			t.Fatal("the token was recorded")
		}
	}
}

func TestAStatusNamesNoThreadWhenTheRunLogDoesNot(t *testing.T) {
	x := newThreadRequestFixture(t)
	x.ask("complete")
	x.settle()
	os.Remove(filepath.Join(x.stateDir, state.LogName))
	if err := state.Append(x.stateDir, state.Event{At: time.Now().Add(-time.Hour), Loop: "example-loop", Event: "control", Action: opCompletionRequested, Extra: map[string]any{"thread": "thr_earlier"}}); err != nil {
		t.Fatal(err)
	}
	text, _, v := x.status()
	if v == nil || v.State != "applied" || v.Thread != "" || !strings.Contains(text, "as a thread BB does not confirm") || strings.Contains(text, "thr_earlier") {
		t.Fatalf("%+v\n%s", v, text)
	}
}

func TestARequestThatNamesThePluginsToolSaysThatWasNotChecked(t *testing.T) {
	const unchecked = "asked, as the request says, through the BB plugin's tool as thread thr_primary, where BB supplies the thread; looptender did not check that"
	for cmd, operation := range map[string]string{"complete": "bb_plugin_tool_complete_requested", "await-user": "bb_plugin_tool_await-user_requested"} {
		t.Run(cmd, func(t *testing.T) {
			x := newThreadRequestFixture(t)
			x.via = "bb-plugin-tool"
			before := x.controls()
			x.ask(cmd)
			if !reflect.DeepEqual(before, x.controls()) {
				t.Fatal("the request changed the control record by itself")
			}
			var saved struct {
				Version int    `json:"version"`
				Via     string `json:"via"`
			}
			if err := json.Unmarshal(mustReadFile(t, x.path(cmd)), &saved); err != nil || saved.Version != 2 || saved.Via != "bb-plugin-tool" {
				t.Fatalf("%v %+v", err, saved)
			}
			view := func(state string) {
				t.Helper()
				text, v, completion := x.status()
				if cmd == "complete" {
					v = completion
				}
				if v == nil || v.State != state || v.Via != "bb-plugin-tool" || v.Thread != "thr_primary" || !strings.Contains(text, unchecked) || strings.Contains(text, "does not confirm") {
					t.Fatalf("%s: %+v\n%s", state, v, text)
				}
			}
			view("pending")
			x.settle()
			if f := x.controls(); f.Completed != (cmd == "complete") || f.AwaitingUser != (cmd == "await-user") || f.Note != threadNote {
				t.Fatalf("%+v\n%s", f, x.log())
			}
			view("applied")
			last := lastControlChange(x.stateDir)
			if last == nil || last.ControlChange.Operation != operation || isRestrictiveHoldOp(operation) != (cmd == "await-user") {
				t.Fatalf("history: %+v", last)
			}
			if text := describeIncident(*last); !strings.Contains(text, "asked, as the request says, through the BB plugin's tool, where BB supplies the thread; looptender did not check that (identity withheld)") || !strings.Contains(text, "request") || strings.Contains(text, "thr_primary") || strings.Contains(text, "does not confirm") {
				t.Fatal(text)
			}
			if log := x.log(); !strings.Contains(log, `"via":"bb-plugin-tool"`) || !strings.Contains(log, `"thread":"thr_primary"`) || !strings.Contains(log, `"callerConfirmed":false`) {
				t.Fatal(log)
			}
		})
	}
}

func TestTheToolsRequestGetsNoMoreThanTheCommandsRequest(t *testing.T) {
	x := newThreadRequestFixture(t)
	x.via = "bb-plugin-tool"
	clear := x.controls()
	if code, _, errs := x.request("complete", "thr_other"); code != exitFailed || !strings.Contains(errs, completionThread.Error()) || x.waiting("complete") {
		t.Fatal("a thread the loop does not run in asked", code, errs)
	}
	for name, tc := range map[string]struct {
		set func(*control.File)
		why string
	}{
		"stop":           {func(f *control.File) { f.Stop = true }, completionStopped.Error()},
		"pause":          {func(f *control.File) { f.Paused = true }, completionPaused.Error()},
		"hold":           {func(f *control.File) { f.AwaitingUser = true }, completionHeld.Error()},
		"control change": {func(f *control.File) { f.Note = "example" }, completionControls.Error()},
	} {
		x.save(clear)
		x.ask("complete")
		f := x.controls()
		tc.set(&f)
		x.save(f)
		x.settle()
		x.refused("complete", tc.why)
		if x.controls().Completed {
			t.Fatal(name, "did not win over the tool's request")
		}
	}
	for _, args := range [][]string{{"resume"}, {"stop"}, {"pause"}, {"enable"}} {
		if code, _, _ := x.run(append(args, "--request", "--via", "bb-plugin-tool")...); code != exitUsage {
			t.Fatal(args, code)
		}
	}
}

func TestACompletionReportThatNamesThePluginsToolSaysThatWasNotChecked(t *testing.T) {
	x := newThreadRequestFixture(t)
	x.via = "bb-plugin-tool"
	reports := make(chan string, 4)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reports <- string(b)
	}))
	defer hook.Close()
	t.Setenv("KEEPGOING_WEBHOOK_URL", hook.URL)
	write(t, x.cfg, strings.Replace(string(mustReadFile(t, x.cfg)), "await_user]", "await_user, complete]", 1), 0o600)
	x.ask("complete")
	x.settle()
	select {
	case report := <-reports:
		if !strings.Contains(report, "thr_primary, where BB supplies the thread; looptender did not check that") || !strings.Contains(report, `"via":"bb-plugin-tool"`) || !strings.Contains(report, `"callerConfirmed":false`) || strings.Contains(report, threadNote) {
			t.Fatal(report)
		}
	default:
		t.Fatal("no report was sent")
	}
}
