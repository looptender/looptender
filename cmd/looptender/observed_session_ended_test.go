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

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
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
			command("resume")
			command("tick")
			if out := command("status"); !strings.Contains(out, "enabled; chat closed") {
				t.Fatalf("resumed while still closed: %s", out)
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
	st.State.LastCheck = &state.Check{Action: "none", Reason: "a reason another rule replaced"}
	st.lastCheckCause = incident.ChatClosedCause
	want := "open the chat again in its own program and the loop carries on by itself"
	if got := statusNextStep(st); !strings.HasPrefix(got, want) {
		t.Fatalf("next step %q", got)
	}
	copyHeld := st
	copyHeld.SessionpipeWake = &sessionpipeWakeStatus{Held: true, Outcome: sessionpipe.WakeAnsweredByCopy}
	if got := statusNextStep(copyHeld); !strings.Contains(got, "open the same chat") || !strings.Contains(got, "use the session yourself") {
		t.Errorf("closed with a copy hold: %q", got)
	}
	for name, change := range map[string]func(*statusOut){
		"paused":       func(s *statusOut) { s.ControlState = "paused" },
		"not observed": func(s *statusOut) { s.TargetAgent.Observed = false },
		"open":         func(s *statusOut) { s.lastCheckCause = "idle" },
		"reason only": func(s *statusOut) {
			s.lastCheckCause, s.State.LastCheck = "", &state.Check{Action: "none", Reason: decide.ChatClosedReason}
		},
	} {
		other := st
		change(&other)
		if got := statusNextStep(other); strings.HasPrefix(got, want) {
			t.Errorf("control: %s: next step %q", name, got)
		}
	}
}

func TestAClosedChatKeepsTheCopyHoldAndSettlesOldAttention(t *testing.T) {
	for _, closeEvent := range []string{"session.ended", "session.forgotten"} {
		t.Run(closeEvent, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "targets", "primary")
			if err := os.MkdirAll(target, 0o700); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			record, err := json.Marshal(map[string]any{"startedAt": now.Add(-3 * time.Minute), "endedAt": now.Add(-2 * time.Minute), "outcome": "copy"})
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(target, "sessionpipe-ask.json"), string(record), 0o600)
			cfg := config.Sessionpipe{Session: "claude-code:" + observedOwnSession, EventsFile: filepath.Join(dir, "events.jsonl")}
			reader := sessionpipe.New(cfg, target)
			var events string
			seq := 0
			read := func(kind string, data map[string]any, held bool) decide.Observation {
				t.Helper()
				seq++
				events += observedEvent(kind, seq, now.Add(-time.Minute+time.Duration(seq)*time.Second), data)
				write(t, cfg.EventsFile, events, 0o600)
				o, err := reader.Observe(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				pw := pendingSessionpipeWake(dir, "primary", cfg, now, time.Hour)
				if (pw != nil && pw.Held) != held {
					t.Fatalf("after %s: wake %+v, want held %v", kind, pw, held)
				}
				return o
			}
			read("session.started", map[string]any{"source": "startup"}, true)
			permission := func(id string) {
				t.Helper()
				o := read("attention.needed", map[string]any{"kind": "permission", "attention_id": id}, true)
				d := decide.Decide(decide.Input{Control: decide.Control{Enabled: true}, Obs: o, ObservedOnly: true, ObservedWake: true, InWindow: true})
				if !o.AwaitingInput || d.Action != decide.None || decide.StartRequestedLanes(d, o, true, now) {
					t.Fatalf("permission: %+v, action %s", o, d.Action)
				}
			}
			permission("old")
			if o := read(closeEvent, map[string]any{"reason": "other"}, true); !o.Gone {
				t.Fatalf("close: %+v", o)
			}
			if o := read("session.started", map[string]any{"source": "resume"}, true); o.AwaitingInput || o.State != decide.Idle {
				t.Fatalf("reopen: %+v", o)
			}
			permission("new")
			read("turn.started", map[string]any{"turn_id": "later"}, true)
			read("turn.ended", map[string]any{"turn_id": "later", "reason": "stop"}, false)
		})
	}
}
