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
	"github.com/looptender/looptender/internal/decide"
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
			if _, err := control.Update(filepath.Join(dir, "state"), func(f *control.File) {
				f.AwaitingUser, f.Note = true, "target gone: the observed session ended"
			}); err != nil {
				t.Fatal(err)
			}
			for _, when := range []string{"before a check of a loop an earlier build held", "after a check of it"} {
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

func TestALoopCarriesOnWhenTheSameClosedChatIsOpenedAgain(t *testing.T) {
	for _, extra := range []string{"", "    limits_file: limits.jsonl\n"} {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("LOOPTENDER_REGISTRY_DIR", t.TempDir())
		t.Setenv("KEEPGOING_REGISTRY_DIR", "")
		dir := t.TempDir()
		cfg, events := filepath.Join(dir, "looptender.yaml"), filepath.Join(dir, "events.jsonl")
		write(t, cfg, "version: 1\nloop:\n  name: example-observed\n  state_dir: state\n  adapter: sessionpipe\n  sessionpipe:\n    session: claude-code:"+observedOwnSession+"\n    events_file: events.jsonl\n"+extra, 0o600)
		write(t, filepath.Join(dir, "limits.jsonl"), "", 0o600)
		command := func(args ...string) string {
			t.Helper()
			var out, errOut bytes.Buffer
			if code := run(context.Background(), append(args, "-c", cfg), &out, &errOut); code != exitOK {
				t.Fatalf("%v: exit %d\n%s\n%s", args, code, out.String(), errOut.String())
			}
			return out.String()
		}
		told := ""
		tell := func(line string) { told += line; write(t, events, told, 0o600) }
		closed := func(when string) {
			t.Helper()
			if out := command("tick"); !strings.Contains(out, `"action":"none"`) || !strings.Contains(out, decide.ChatClosedReason) {
				t.Fatalf("%s: the check printed %s, want it waiting for the chat", when, out)
			}
			summary, _, _ := strings.Cut(command("status"), "details:\n")
			for _, want := range []string{"enabled; " + decide.ChatClosedReason, "last check: "} {
				if !strings.Contains(summary, want) {
					t.Fatalf("%s: the summary lacks %q:\n%s", when, want, summary)
				}
			}
		}
		start := time.Now().Add(-time.Minute)
		tell(observedEvent("session.started", 1, start, map[string]any{"source": "startup"}))
		tell(observedEvent("session.ended", 2, start.Add(time.Second), map[string]any{"reason": "other"}))
		command("enable")
		closed("closed")
		closed("still closed")
		tell(strings.ReplaceAll(observedEvent("session.started", 9, start.Add(2*time.Second), map[string]any{"source": "startup"}), observedOwnSession, "another-fictional-session"))
		closed("a new session in the same file")
		tell(observedEvent("session.started", 3, start.Add(3*time.Second), map[string]any{"source": "resume"}))
		if out := command("tick"); strings.Contains(out, "chat closed") || !strings.Contains(out, `"state":"idle"`) {
			t.Fatalf("opened again: the check printed %s, want it read between turns", out)
		}
		if out := command("status"); strings.Contains(out, "chat closed") || strings.Contains(out, "awaiting user;") {
			t.Fatalf("opened again: status says\n%s", out)
		}
	}
}

func TestTheNextStepForAClosedChatIsToOpenItAgain(t *testing.T) {
	st := statusOut{ControlState: "enabled", TargetConfigured: true, TargetAgent: agentRef{Observed: true}, Control: control.File{Enabled: true}}
	st.Daemon.State = "responsive"
	st.State.LastCheck = &state.Check{Action: "none", Reason: decide.ChatClosedReason}
	want := "open the chat again in its own program and the loop carries on by itself"
	if got := statusNextStep(st); !strings.HasPrefix(got, want) {
		t.Fatalf("next step %q", got)
	}
	for name, change := range map[string]func(*statusOut){
		"paused":       func(s *statusOut) { s.ControlState = "paused" },
		"not observed": func(s *statusOut) { s.TargetAgent.Observed = false },
		"open":         func(s *statusOut) { s.State.LastCheck = &state.Check{Action: "none", Reason: "between turns"} },
	} {
		other := st
		change(&other)
		if got := statusNextStep(other); strings.HasPrefix(got, want) {
			t.Errorf("control: %s: next step %q", name, got)
		}
	}
}
