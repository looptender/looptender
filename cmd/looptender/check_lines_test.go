package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func TestCheckLines(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.Local)
	enabled := control.File{Enabled: true}
	for name, tc := range map[string]struct {
		ctl     control.File
		st      state.File
		adapter string
		res     supervise.Result
		err     error
		want    string
	}{
		"a wake": {ctl: enabled, res: supervise.Result{State: "idle", Action: "wake", Reason: "idle"},
			want: "12:00:00  idle: woke the agent (idle). The next wake can come at the next check, by 12:05."},
		"spaced": {ctl: enabled, st: state.File{IdleSpacing: &state.IdleSpacing{LastWakeAt: now.Add(-5 * time.Minute), WaitUntil: now.Add(20 * time.Minute), Wait: "idle_unchanged"}},
			res:  supervise.Result{State: "idle", Action: "none", Reason: decide.IdleSpacedReason},
			want: "12:00:00  idle: nothing sent (" + decide.IdleSpacedReason + "). The next idle wake can come from 12:20, or sooner if something looptender watches changes."},
		"at a limit": {ctl: enabled, st: state.File{LimitResetsAt: now.Add(26 * time.Hour)}, res: supervise.Result{State: "error", Action: "none", Reason: "waiting for the reset"},
			want: "12:00:00  error: nothing sent (waiting for the reset). The next wake can come at the next check, by 12:05. The usage limit resets at 17 Nov 14:00."},
		"complete": {ctl: control.File{Enabled: true, Completed: true}, res: supervise.Result{State: "not observed", Action: "none", Reason: "completed"},
			want: "12:00:00  not observed: nothing sent (completed). The loop is complete, so no more wakes come. Press Ctrl-C to end this command."},
		"held by this check": {ctl: control.File{Enabled: true, AwaitingUser: true}, res: supervise.Result{Control: "enabled", State: "idle", Action: "await_user", Reason: "no progress after 3 nudges."},
			want: "12:00:00  idle: held the loop for a person (no progress after 3 nudges). No wake comes until the loop is resumed."},
		"observed": {ctl: enabled, adapter: config.SessionpipeAdapter, res: supervise.Result{State: "active", Action: "none", Reason: "working"},
			want: "12:00:00  active: nothing sent (working). The next check comes by 12:05; this session is only observed, never woken."},
		"a failed send": {ctl: enabled, res: supervise.Result{State: "idle", Action: "wake", Reason: "idle"}, err: errors.New("fictional failure"),
			want: "12:00:00  idle: the check did not finish; it had tried this: woke the agent (idle). The next wake can come at the next check, by 12:05."},
		"warnings stay on the line": {ctl: enabled, res: supervise.Result{State: "active", Action: "none", Reason: "active", Warnings: []string{"first\nwarning", "second"}},
			want: "12:00:00  active: nothing sent (active). The next wake can come at the next check, by 12:05. Warning: first warning; second"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := control.Save(dir, tc.ctl); err != nil {
				t.Fatal(err)
			}
			if err := state.Save(dir, tc.st); err != nil {
				t.Fatal(err)
			}
			cfg := &config.Config{Loop: config.Loop{StateDir: dir}}
			cfg.Loop.Adapter = tc.adapter
			cfg.Loop.Daemon.Interval.Duration = 5 * time.Minute
			var out bytes.Buffer
			(&checkLines{&out}).print(cfg, tc.res, tc.err, now)
			if got := out.String(); got != tc.want+"\n" {
				t.Errorf("got  %swant %s", got, tc.want)
			}
		})
	}
}

func TestStartJSONNeedsAMode(t *testing.T) {
	var errs bytes.Buffer
	if code := startCommand(env{t.Context(), io.Discard, &errs}, []string{"--json", "-c", "/example/looptender.yaml"}, nil); code != exitUsage || !strings.Contains(errs.String(), "--json needs --background or --foreground") {
		t.Fatalf("%d %s", code, errs.String())
	}
}

func TestAdoptedBuildKeepsTheChosenCheckOutput(t *testing.T) {
	b, err := json.Marshal(adoptPayload{JSONChecks: true})
	if err != nil {
		t.Fatal(err)
	}
	var p adoptPayload
	if err := json.Unmarshal(b, &p); err != nil || !p.JSONChecks {
		t.Fatalf("%s %v", b, err)
	}
}
