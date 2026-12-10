package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestRemainingTakeoverSteps(t *testing.T) {
	steps := remainingTakeoverSteps("thr_source", "thr_destination", takeoverNotHeld)
	var ids []string
	for _, s := range steps {
		ids = append(ids, s.Step)
	}
	if want := []string{"start_supervisor", "rename_thread", "update_current_record", "lanes", "retire_predecessor"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("steps %v", ids)
	}
	cases := []struct {
		step, text, command string
		needsPerson         bool
	}{
		{"start_supervisor", "Start the supervisor from thr_destination; the loop is not held, so it runs from the first check", "looptender start --background -c <config>", false},
		{"rename_thread", "Rename thr_destination to say what the work is", "bb thread update thr_destination --title \"<project> · <goal> (<provider>)\"", false},
		{"update_current_record", "Update your project's record of which thread coordinates it to name thr_destination", "", false},
		{"lanes", "Re-parent or replace stalled lanes; preview replacements first", "looptender transfer replace-children -c <config> --dry-run", false},
		{"retire_predecessor", "Copy what thr_source still holds, then archive it only with a person's OK", "", true},
	}
	for i, tc := range cases {
		if got := steps[i]; got.Step != tc.step || got.Text != tc.text || got.Command != tc.command || got.NeedsPerson != tc.needsPerson {
			t.Fatalf("step %d: %+v", i, got)
		}
	}
}

func TestTransferApplyListsRemainingTakeoverSteps(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[asJSON], func(t *testing.T) {
			path, _ := transferApplyFixture(t)
			t.Setenv("BB_THREAD_ID", "thr_destination")
			args := []string{"apply", "--from", "thr_source", "--thread", "thr_destination", "--take-over"}
			if asJSON {
				args = append(args, "--json")
			}
			code, out := callTransferApply(t, path, nil, args...)
			if code != exitOK {
				t.Fatal(out)
			}
			want := remainingTakeoverSteps("thr_source", "thr_destination", takeoverPersonHold)
			if asJSON {
				var res struct {
					RemainingSteps []takeoverStep `json:"remainingSteps"`
				}
				if err := json.Unmarshal([]byte(out), &res); err != nil || !reflect.DeepEqual(res.RemainingSteps, want) {
					t.Fatalf("json %q", out)
				}
				return
			}
			for _, line := range []string{
				"Remaining takeover steps (looptender does none of them):",
				"  1. Start the supervisor from thr_destination; the loop is held, and a person lifts that hold with Resume… in Needs you in Looptender Studio: looptender start --background -c <config>\n",
				"  2. Rename thr_destination to say what the work is: bb thread update thr_destination --title",
				"  3. Update your project's record of which thread coordinates it to name thr_destination.\n",
				"  4. Re-parent or replace stalled lanes; preview replacements first: looptender transfer replace-children -c <config> --dry-run\n",
				"  5. Copy what thr_source still holds, then archive it only with a person's OK.\n",
			} {
				if !strings.Contains(out, line) {
					t.Fatalf("missing %q in %q", line, out)
				}
			}
		})
	}
}

func TestTakeoverStartStepFollowsTheHold(t *testing.T) {
	owner := &control.Ownership{ThreadID: "thr_destination", Generation: 8}
	origin := &control.HoldOrigin{Kind: control.HoldOriginTransfer, Thread: "thr_destination", Generation: 8}
	tests := []struct {
		name string
		f    control.File
		want string
		text string
	}{
		{"running", control.File{Enabled: true, Ownership: owner}, takeoverNotHeld, "the loop is not held"},
		{"the transfer's own hold", control.File{Enabled: true, AwaitingUser: true, AwaitingOrigin: origin, Ownership: owner}, takeoverSelfHold, "may run itself with looptender resume -c <config>"},
		{"the transfer's hold under a pause", control.File{Enabled: true, Paused: true, AwaitingUser: true, AwaitingOrigin: origin, Ownership: owner}, takeoverPersonHold, "Resume… in Needs you in Looptender Studio"},
		{"a person's pause", control.File{Enabled: true, Paused: true, Ownership: owner}, takeoverPersonHold, "Resume… in Needs you in Looptender Studio"},
		{"an earlier await-user", control.File{Enabled: true, AwaitingUser: true, Ownership: owner}, takeoverPersonHold, "Resume… in Needs you in Looptender Studio"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hold := takeoverHold(tc.f, "thr_destination")
			if hold != tc.want {
				t.Fatalf("hold = %q, want %q", hold, tc.want)
			}
			if got := remainingTakeoverSteps("thr_source", "thr_destination", hold)[0].Text; !strings.Contains(got, tc.text) {
				t.Fatalf("start step %q", got)
			}
		})
	}
}
