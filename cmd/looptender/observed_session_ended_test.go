//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusSaysTheObservedSessionEndedAndWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
	}{
		{"never woken", ""},
		{"wake only", "    send: wake_only\n  prompt: Fictional task.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("LOOPTENDER_REGISTRY_DIR", t.TempDir())
			t.Setenv("KEEPGOING_REGISTRY_DIR", "")
			dir := t.TempDir()
			cfg, events := filepath.Join(dir, "looptender.yaml"), filepath.Join(dir, "events.jsonl")
			body := "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: claude-code:" + observedOwnSession + "\n    events_file: events.jsonl\n" + tc.extra
			if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			command := func(args ...string) string {
				t.Helper()
				var out, errOut bytes.Buffer
				if code := run(context.Background(), append(args, "-c", cfg), &out, &errOut); code != exitOK {
					t.Fatalf("%v: exit %d\n%s\n%s", args, code, out.String(), errOut.String())
				}
				return out.String()
			}
			write(t, events, observedEvent("session.started", 1, time.Now().Add(-time.Minute), map[string]any{"source": "startup"})+
				observedEvent("session.ended", 2, time.Now(), map[string]any{"reason": "other"}), 0o600)
			command("enable")
			command("tick")
			for _, when := range []string{"after the check that holds it", "after a later check of the held loop"} {
				out := command("status")
				summary, _, _ := strings.Cut(out, "details:\n")
				for _, want := range []string{"awaiting user; the observed session ended; waiting for a person", "next step: open the session again in its own program, then resume", "stop the loop if its work is finished"} {
					if !strings.Contains(summary, want) {
						t.Errorf("%s: the summary lacks %q:\n%s", when, want, summary)
					}
				}
				if strings.Contains(out, "archived, deleted") {
					t.Errorf("%s: status speaks of an archived or deleted conversation:\n%s", when, out)
				}
				var st statusOut
				if err := json.Unmarshal([]byte(command("status", "--json")), &st); err != nil {
					t.Fatal(err)
				}
				need := dockHoldNeed(&st, &dockHold{Cause: "other"}, false)
				if need.Reason != "The observed session ended or was forgotten." || !strings.HasPrefix(need.Action, "Open the session again in its own program") {
					t.Errorf("%s: Studio says %q, %q", when, need.Reason, need.Action)
				}
				command("tick")
			}
		})
	}
}

func TestAnotherHoldOnAnObservedLoopIsNotReadAsAnEndedSession(t *testing.T) {
	st := statusOut{ControlState: "awaiting user", TargetConfigured: true, TargetAgent: agentRef{Observed: true},
		Control: control.File{Enabled: true, AwaitingUser: true, Note: "Fictional question"}}
	st.State.LastCheck = &state.Check{Action: "none", Reason: "awaiting user"}
	if observedSessionEnded(&st) {
		t.Fatal("a hold with its own note reads as an ended session")
	}
	st.Control.Note = "target gone (archived, deleted, or not found)"
	if !observedSessionEnded(&st) {
		t.Fatal("a hold an earlier build wrote for an ended session is not recognized")
	}
	st.TargetAgent.Observed = false
	if observedSessionEnded(&st) {
		t.Fatal("a target that is not observed reads as an ended observed session")
	}
}
