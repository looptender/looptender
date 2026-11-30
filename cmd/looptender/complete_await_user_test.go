//go:build unix

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestCompleteAwaitUserGuardRefusesSupervisedSession(t *testing.T) {
	cases := []struct {
		name      string
		owned     bool
		threadID  string
		markState bool
	}{
		{name: "target-thread-unowned", threadID: "thr_primary"},
		{name: "target-thread-owner", owned: true, threadID: "thr_primary"},
		{name: "supervised-process-marker", markState: true},
		{name: "supervised-marker-with-operator-thread", threadID: "thr_operator", markState: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			subscribeCompletion(t, f)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Loop.AssignmentCompletion {
				t.Fatal("expected assignment_completion to default to false")
			}
			if tc.owned {
				t.Setenv("BB_THREAD_ID", "thr_primary")
			}
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			t.Setenv("BB_THREAD_ID", "")
			if code, _, errs := f.run("await-user", "--note", "Fictional person check"); code != exitOK {
				t.Fatal(errs)
			}
			controlPath := filepath.Join(cfg.Loop.StateDir, control.FileName)
			before, err := os.ReadFile(controlPath)
			if err != nil {
				t.Fatal(err)
			}

			t.Setenv("BB_THREAD_ID", tc.threadID)
			if tc.markState {
				t.Setenv(control.SupervisedLoopVar, cfg.Loop.StateDir)
			} else {
				t.Setenv(control.SupervisedLoopVar, "")
			}

			code, out, errs := f.run("complete", "--note", "Fictional premature completion")
			after, err := os.ReadFile(controlPath)
			if err != nil {
				t.Fatal(err)
			}
			if code != exitFailed || !strings.Contains(errs, control.ErrSupervisedSession.Error()) {
				t.Fatalf("expected supervised-session refusal, got code=%d out=%q err=%q", code, out, errs)
			}
			if !bytes.Equal(before, after) {
				t.Fatalf("refused complete mutated control.json:\nbefore=%s\nafter=%s", before, after)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			if !ctl.AwaitingUser || ctl.Completed || ctl.OpenQuestion != nil {
				t.Fatalf("unexpected control state after refusal: %+v", ctl)
			}
			if f.hooks.types() != "keepgoing.await_user" {
				t.Fatalf("unexpected webhook events: %s", f.hooks.types())
			}
			if f.read("calls") != "" || f.read("probes") != "" {
				t.Fatalf("refused complete contacted provider: calls=%q probes=%q", f.read("calls"), f.read("probes"))
			}
		})
	}
}

func TestCompleteAwaitUserAllowsExternalCallersAndPreservesOpenQuestion(t *testing.T) {
	cases := []struct {
		name      string
		threadID  string
		markOther bool
	}{
		{name: "terminal"},
		{name: "non-target-operator-thread", threadID: "thr_operator"},
		{name: "other-loop-marker", markOther: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			if code, _, errs := f.run("await-user", "--note", "Fictional operator question"); code != exitOK {
				t.Fatal(errs)
			}

			t.Setenv("BB_THREAD_ID", tc.threadID)
			if tc.markOther {
				t.Setenv(control.SupervisedLoopVar, t.TempDir())
			} else {
				t.Setenv(control.SupervisedLoopVar, "")
			}

			code, out, errs := f.run("complete", "--note", "Fictional operator completion")
			if code != exitOK {
				t.Fatalf("expected external complete to succeed, got code=%d out=%q err=%q", code, out, errs)
			}
			if !strings.Contains(out, "completion ended the wait for a person") {
				t.Fatalf("expected wait-ended notice in output, got %q", out)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			if !ctl.Completed || ctl.AwaitingUser {
				t.Fatalf("expected completed=true and awaitingUser=false, got %+v", ctl)
			}
			if ctl.OpenQuestion == nil || ctl.OpenQuestion.Note != "Fictional operator question" {
				t.Fatalf("expected OpenQuestion preserved with prior note, got %+v", ctl.OpenQuestion)
			}
		})
	}
}

func TestCompleteWithoutAwaitUserAllowsSupervisedCaller(t *testing.T) {
	cases := []struct {
		name      string
		threadID  string
		markState bool
	}{
		{name: "target-thread", threadID: "thr_primary"},
		{name: "supervised-process-marker", markState: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			cfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}

			t.Setenv("BB_THREAD_ID", tc.threadID)
			if tc.markState {
				t.Setenv(control.SupervisedLoopVar, cfg.Loop.StateDir)
			} else {
				t.Setenv(control.SupervisedLoopVar, "")
			}

			code, out, errs := f.run("complete", "--note", "Fictional verified task")
			if code != exitOK {
				t.Fatalf("expected complete without awaitingUser to succeed, got code=%d out=%q err=%q", code, out, errs)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			if !ctl.Completed || ctl.AwaitingUser || ctl.OpenQuestion != nil {
				t.Fatalf("unexpected control state: %+v", ctl)
			}
		})
	}
}
