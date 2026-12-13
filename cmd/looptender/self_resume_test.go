package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
)

func selfResumeTransferFixture(t *testing.T, before control.File) (string, string) {
	t.Helper()
	path, dir := transferApplyFixture(t)
	t.Setenv(control.SupervisedLoopVar, "")
	before.Enabled = true
	before.Ownership = &control.Ownership{ThreadID: "thr_source", Generation: 7}
	if err := control.Save(dir, before); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func runControl(t *testing.T, path, caller, cmd string) (int, string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", caller)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := controlCmd(env{ctx: context.Background(), stdout: &out, stderr: &out}, cfg, cmd, "")
	return code, out.String()
}

func lastControlOperation(t *testing.T, dir string) string {
	t.Helper()
	r := lastControlChange(dir)
	if r == nil {
		t.Fatal("no control change recorded")
	}
	return r.ControlChange.Operation
}

func TestTransferTakeOverKeepsTheControlStateItHad(t *testing.T) {
	tests := []struct {
		name         string
		before       control.File
		wantAwaiting bool
		wantPaused   bool
		wantStop     bool
		wantText     string
	}{
		{"running stays running", control.File{}, false, false, false, "the loop carries on"},
		{"a person's pause stays", control.File{Paused: true, Note: "PRIVATE-NOTE"}, false, true, false, "still paused"},
		{"a stop stays", control.File{Stop: true}, false, false, true, "still stop requested"},
		{"an earlier await-user stays", control.File{AwaitingUser: true, Note: "PRIVATE-NOTE"}, true, false, false, "already awaiting a person"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, dir := selfResumeTransferFixture(t, tc.before)
			t.Setenv("BB_THREAD_ID", "thr_destination")
			code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over")
			if code != exitOK || !strings.Contains(out, tc.wantText) {
				t.Fatal(code, out)
			}
			c, _ := control.Load(dir)
			if c.AwaitingUser != tc.wantAwaiting || c.Paused != tc.wantPaused || c.Stop != tc.wantStop || c.AwaitingOrigin != nil || c.PendingTransfer != nil {
				t.Fatalf("control after take-over: %+v", c)
			}
			if c.Note != tc.before.Note {
				t.Fatalf("note changed: %q", c.Note)
			}
		})
	}
}

func TestTransferTakeOverJSONReportsNoHold(t *testing.T) {
	path, _ := selfResumeTransferFixture(t, control.File{})
	t.Setenv("BB_THREAD_ID", "thr_destination")
	code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over", "--json")
	var r struct {
		AwaitingUser bool `json:"awaitingUser"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || r.AwaitingUser {
		t.Fatal(code, out)
	}
}

func TestSelfResumeAfterAPersonsMove(t *testing.T) {
	path, dir := selfResumeTransferFixture(t, control.File{})
	t.Setenv("BB_THREAD_ID", "thr_source")
	if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination"); code != exitOK || !strings.Contains(out, "may resume it with looptender resume") {
		t.Fatal(code, out)
	}
	c, _ := control.Load(dir)
	want := control.HoldOrigin{Kind: control.HoldOriginTransfer, Thread: "thr_destination", Generation: 8}
	if !c.AwaitingUser || c.AwaitingOrigin == nil || c.AwaitingOrigin.Kind != want.Kind || c.AwaitingOrigin.Thread != want.Thread || c.AwaitingOrigin.Generation != want.Generation {
		t.Fatalf("hold after a person's move: %+v", c.AwaitingOrigin)
	}
	for _, caller := range []string{"thr_source", "thr_lane"} {
		if code, out := runControl(t, path, caller, "resume"); code == exitOK {
			t.Fatal(caller, "resumed:", out)
		}
	}
	t.Setenv(control.SupervisedLoopVar, dir)
	if code, out := runControl(t, path, "", "resume"); code == exitOK || !strings.Contains(out, "not self-resumable") {
		t.Fatal("a supervised process with no thread resumed:", out)
	}
	t.Setenv(control.SupervisedLoopVar, "")
	code, out := runControl(t, path, "thr_destination", "resume")
	if code != exitOK || !strings.Contains(out, "self-resume: thr_destination, the owning thread at owner generation 8, cleared the hold its transfer left") {
		t.Fatal(code, out)
	}
	c, _ = control.Load(dir)
	if c.AwaitingUser || c.SelfResumed == nil || c.SelfResumed.Hold != control.HoldOriginTransfer || c.SelfResumed.Thread != "thr_destination" || c.SelfResumed.Generation != 8 {
		t.Fatalf("after self-resume: %+v", c)
	}
	if op := lastControlOperation(t, dir); op != "self_resume" {
		t.Fatal(op)
	}
}

func TestSelfResumeOfOwnRequestLeavesOtherHolds(t *testing.T) {
	path, dir := selfResumeTransferFixture(t, control.File{})
	t.Setenv("BB_THREAD_ID", "thr_destination")
	if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over"); code != exitOK {
		t.Fatal(out)
	}
	if code, out := runControl(t, path, "thr_destination", "await-user"); code != exitOK {
		t.Fatal(out)
	}
	c, _ := control.Load(dir)
	if c.AwaitingOrigin == nil || c.AwaitingOrigin.Kind != control.HoldOriginOwnerRequest || c.AwaitingOrigin.Generation != c.Ownership.Generation {
		t.Fatalf("own request not recorded: %+v", c.AwaitingOrigin)
	}
	if code, out := runControl(t, path, "", "pause"); code != exitOK {
		t.Fatal(out)
	}
	code, out := runControl(t, path, "thr_destination", "resume")
	if code != exitOK || !strings.Contains(out, "its own await-user request") || !strings.Contains(out, "still paused") {
		t.Fatal(code, out)
	}
	c, _ = control.Load(dir)
	if c.AwaitingUser || !c.Paused {
		t.Fatalf("self-resume lifted the wrong hold: %+v", c)
	}
}

func TestSelfResumeRefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, path, dir string)
	}{
		{"a person's await-user", func(t *testing.T, path, dir string) {
			if code, out := runControl(t, path, "", "await-user"); code != exitOK {
				t.Fatal(out)
			}
		}},
		{"a person adds a hold to the owner's request", func(t *testing.T, path, dir string) {
			runControl(t, path, "thr_destination", "await-user")
			if code, out := runControl(t, path, "", "await-user"); code != exitOK {
				t.Fatal(out)
			}
		}},
		{"a stale generation", func(t *testing.T, path, dir string) {
			runControl(t, path, "thr_destination", "await-user")
			control.Update(dir, func(f *control.File) { f.Ownership.Generation++ })
		}},
		{"a refusal hold on top of the owner's request", func(t *testing.T, path, dir string) {
			runControl(t, path, "thr_destination", "await-user")
			control.Update(dir, func(f *control.File) {
				f.AwaitingUser, f.Note, f.AwaitingOrigin = true, "fixture refusal", nil
			})
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, dir := selfResumeTransferFixture(t, control.File{})
			t.Setenv("BB_THREAD_ID", "thr_destination")
			if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over"); code != exitOK {
				t.Fatal(out)
			}
			tc.setup(t, path, dir)
			before, _ := control.Load(dir)
			code, out := runControl(t, path, "thr_destination", "resume")
			if code == exitOK || !strings.Contains(out, "not self-resumable") {
				t.Fatal(code, out)
			}
			after, _ := control.Load(dir)
			if !after.AwaitingUser || !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Fatal("a refused self-resume changed the holds")
			}
		})
	}
}

func TestSelfResumeOfAHoldAnEarlierApplyLeft(t *testing.T) {
	for _, extra := range []string{"", "fixture refusal"} {
		t.Run(map[string]string{"": "plain", "fixture refusal": "with_a_refusal_on_top"}[extra], func(t *testing.T) {
			path, dir := selfResumeTransferFixture(t, control.File{})
			t.Setenv("BB_THREAD_ID", "thr_source")
			if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination"); code != exitOK {
				t.Fatal(out)
			}
			control.Update(dir, func(f *control.File) { f.AwaitingOrigin, f.Note = nil, extra })
			c, _ := control.Load(dir)
			if got := earlierTransferHold(dir, c); got != (extra == "") {
				t.Fatalf("earlier transfer hold = %v", got)
			}
			code, out := runControl(t, path, "thr_destination", "resume")
			if (code == exitOK) != (extra == "") {
				t.Fatal(code, out)
			}
		})
	}
}

func TestEarlierTransferHoldNeedsTheTransferAsTheLastChange(t *testing.T) {
	path, dir := selfResumeTransferFixture(t, control.File{AwaitingUser: true})
	t.Setenv("BB_THREAD_ID", "thr_source")
	if code, out := callTransferApply(t, path, nil, "apply", "--from", "thr_source", "--thread", "thr_destination"); code != exitOK {
		t.Fatal(out)
	}
	c, _ := control.Load(dir)
	if earlierTransferHold(dir, c) {
		t.Fatal("a hold that was there before the transfer counted as the transfer's")
	}
	j, _ := incident.Load(dir)
	if len(j.Records) == 0 {
		t.Fatal("no history")
	}
}

func TestStopSaysArchiveEndsTheDaemon(t *testing.T) {
	answers := true
	old := stopDaemonAnswers
	stopDaemonAnswers = func(context.Context, string) bool { return answers }
	t.Cleanup(func() { stopDaemonAnswers = old })
	path, _ := selfResumeTransferFixture(t, control.File{})
	code, out := runControl(t, path, "", "stop")
	if code != exitOK || !strings.Contains(out, ": stop requested\n"+stopDaemonNote+"\n") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := runControl(t, path, "", "pause"); code != exitOK || strings.Contains(out, stopDaemonNote) {
		t.Fatalf("pause: %d %s", code, out)
	}
	answers = false
	if code, out := runControl(t, path, "", "stop"); code != exitOK || strings.Contains(out, "daemon") {
		t.Fatalf("stop with no daemon: %d %s", code, out)
	}
}

func TestStopOnANeverStartedLoopNamesNoDaemon(t *testing.T) {
	path, _ := selfResumeTransferFixture(t, control.File{})
	code, out := runControl(t, path, "", "stop")
	if code != exitOK || strings.Contains(out, stopDaemonNote) {
		t.Fatalf("%d %s", code, out)
	}
}
