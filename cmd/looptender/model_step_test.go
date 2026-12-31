package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestModelStepIsSetOutsideTheConfiguration(t *testing.T) {
	f := newDoctorFixture(t)
	before, _ := os.ReadFile(f.config)
	t.Setenv("BB_THREAD_ID", "")
	cmd := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := modelStepCommand(env{context.Background(), &out, &errs}, append([]string{"-c", f.config}, args...))
		return code, out.String() + errs.String()
	}
	if code, out := cmd(); code != exitOK || out != "model step-down: off\n" {
		t.Fatalf("%d %q", code, out)
	}
	for _, bad := range [][]string{{"--models", "only-one"}, {"--models", "claude-opus-5-5,claude-opus-4"}, {"--models", "a,../b"}, {"--models", "a,b", "--off"}} {
		if code, _ := cmd(bad...); code != exitUsage {
			t.Fatalf("accepted %v", bad)
		}
	}
	if code, out := cmd("--models", "claude-opus-example, claude-sonnet-example"); code != exitOK || out != "model step-down: on, through claude-opus-example, claude-sonnet-example, at a limit that leaves the account's other models\n" {
		t.Fatalf("%d %q", code, out)
	}
	after, _ := os.ReadFile(f.config)
	if !bytes.Equal(before, after) {
		t.Fatal("the configuration changed")
	}
	if _, err := config.Load(f.config); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveModelStep(f.state, &state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", Window: "seven_day_opus", ResetsAt: time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	printModelStep(&b, describeModelStep(f.state))
	if !strings.Contains(b.String(), "stepped down from claude-opus-example to claude-sonnet-example (seven_day_opus); steps back after 2026-03-06T09:00:00Z") {
		t.Fatal(b.String())
	}
	if code, out := cmd("--off"); code != exitOK || !strings.Contains(out, "the step back is cancelled; the conversation stays on claude-sonnet-example") {
		t.Fatalf("off: %d %q", code, out)
	}
	if rec, _ := state.LoadModelStep(f.state); rec != nil {
		t.Fatal("pending step-back kept")
	}
	if s, err := state.LoadModelStepSetting(f.state); s != nil || err != nil {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestModelStepIsTheOwnersToSet(t *testing.T) {
	f := newDoctorFixture(t)
	if _, err := control.Update(f.state, func(c *control.File) {
		c.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: 1}
	}); err != nil {
		t.Fatal(err)
	}
	run := func(caller string) int {
		t.Setenv("BB_THREAD_ID", caller)
		var out, errs bytes.Buffer
		return modelStepCommand(env{context.Background(), &out, &errs}, []string{"-c", f.config, "--models", "claude-opus-example,claude-sonnet-example"})
	}
	for _, caller := range []string{"thr_example_other", "thr_example"} {
		if code := run(caller); code == exitOK {
			t.Fatalf("%s was let set it", caller)
		}
		if s, _ := state.LoadModelStepSetting(f.state); s != nil {
			t.Fatalf("%s set it", caller)
		}
	}
	if code := run("thr_example_owner"); code != exitOK {
		t.Fatal("the owner was refused")
	}
}

func TestModelStepStandDownNoticeLapses(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	l := dockLoop{Key: "lexample", Name: "example-loop", ModelStep: &modelStepView{InForce: &state.ModelStep{From: "opus", To: "sonnet", ResetsAt: at, At: at.Add(-time.Hour),
		StoodDown: true, StoodDownAt: at, StoodDownWhy: "looptender could not confirm the conversation's model"}}}
	got := noticesOf(l, false, at.Add(time.Hour))
	if len(got) != 1 || got[0].Kind != noticeModelStep || !strings.Contains(got[0].Text, "because looptender could not confirm the conversation's model") {
		t.Fatalf("%+v", got)
	}
	if got := noticesOf(l, false, at.Add(state.StoodDownShown+time.Minute)); len(got) != 0 {
		t.Fatalf("not lapsed: %+v", got)
	}
}

func TestAModelThatCouldNotBeSetBackIsSaid(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	step := state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", ResetsAt: at.Add(time.Hour), At: at, SetBackError: "the loop was paused"}
	view := &modelStepView{InForce: &step}
	got := noticesNaming(dockLoop{Key: "lexample", Name: "example-loop", ModelStep: view}, "example-loop", false, at)
	if len(got) != 1 || got[0].Severity != sevNormal || got[0].Group != noticeModelStep+".not_set_back" || !strings.Contains(got[0].Text, "it could not be set back") {
		t.Fatalf("%+v", got)
	}
	var b strings.Builder
	printModelStep(&b, view)
	if !strings.Contains(b.String(), "the loop was paused, and the model could not be set back") {
		t.Fatal(b.String())
	}
}

func TestAFailedStepThatCouldNotBeSetBackSaysWhatRuns(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	back := state.ModelSetBack{Model: "claude-opus-example", Effort: "low", On: "claude-sonnet-example", OnEffort: "high", FailedStep: true, Tries: 1, LastAt: at}
	step := state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", ResetsAt: at.Add(time.Hour), At: at, SetBackError: "the change to claude-sonnet-example failed", SetBack: &back}
	for unread, runs := range map[bool]string{false: "it runs on claude-sonnet-example at effort high", true: "it may be on claude-sonnet-example: what it runs on could not be read"} {
		back.Unread = unread
		view := &modelStepView{InForce: &step}
		got := noticesNaming(dockLoop{Key: "lexample", Name: "example-loop", ModelStep: view}, "example-loop", false, at)
		if len(got) != 1 || got[0].Severity != sevNormal || !strings.Contains(got[0].Text, runs) || !strings.Contains(got[0].Text, "set it back to claude-opus-example at effort low") || strings.Contains(got[0].Text, "a person stepped in") {
			t.Fatalf("%+v", got)
		}
		var b strings.Builder
		printModelStep(&b, view)
		if !strings.Contains(b.String(), runs+": the change to claude-sonnet-example failed, and it could not be set back to claude-opus-example at effort low; that is tried again") {
			t.Fatal(b.String())
		}
	}
}

func TestAStepIsNotSaidToRunOnAnotherRoute(t *testing.T) {
	at := time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC)
	base := state.ModelStep{From: "claude-opus-example", To: "claude-sonnet-example", ResetsAt: at.Add(time.Hour), At: at}
	for name, c := range map[string]struct {
		edit func(*state.ModelStep)
		want string
	}{
		"a step in force": {func(*state.ModelStep) {}, "was left on "},
		"no reset":        {func(s *state.ModelStep) { s.NoReset = true }, "was left on "},
		"not set back":    {func(s *state.ModelStep) { s.SetBackError = "the loop was paused" }, "was left on "},
		"a set-back that failed": {func(s *state.ModelStep) {
			s.SetBackError = "the change failed"
			s.SetBack = &state.ModelSetBack{Model: "claude-opus-example", Effort: "low", On: "claude-sonnet-example", OnEffort: "high", LastAt: at}
		}, "first conversation was left on claude-sonnet-example at effort high"},
		"a set-back that could not be read": {func(s *state.ModelStep) {
			s.SetBackError = "the change failed"
			s.SetBack = &state.ModelSetBack{Model: "claude-opus-example", On: "claude-sonnet-example", Unread: true, LastAt: at}
		}, "first conversation may have been left on claude-sonnet-example"},
		"a failed step": {func(s *state.ModelStep) { s.Failed, s.Failure = true, "refused" }, "could not step down"},
	} {
		step := base
		c.edit(&step)
		dir := t.TempDir()
		if err := state.SaveModelStep(dir, &step); err != nil {
			t.Fatal(err)
		}
		if v := describeModelStep(dir); v == nil || v.OtherRoute {
			t.Fatalf("%s: on the first route: %+v", name, v)
		}
		if err := state.Save(dir, state.File{ActiveTarget: "claude-other"}); err != nil {
			t.Fatal(err)
		}
		view := describeModelStep(dir)
		got := noticesNaming(dockLoop{Key: "lexample", Name: "example-loop", ModelStep: view}, "example-loop", false, at)
		if len(got) != 1 {
			t.Fatalf("%s: %+v", name, got)
		}
		var b strings.Builder
		printModelStep(&b, view)
		for _, said := range []string{got[0].Text, b.String()} {
			if !strings.Contains(said, c.want) || !strings.Contains(said, "on another route") || strings.Contains(said, "runs on") || strings.Contains(said, "waits for the reset") {
				t.Errorf("%s: %q", name, said)
			}
		}
	}
}
