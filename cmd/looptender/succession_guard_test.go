//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

// exampleOldOwner is the earlier loop's owner thread in these fixtures:
// the coordinator that hands off.
const exampleOldOwner = "thr_example_old_owner"

// handOff enables the loop at path from its owner thread and has that
// thread set an await-user on it, as a coordinator that handed off does:
// the one hold its own thread could take back.
func handOff(t *testing.T, path string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", exampleOldOwner)
	for _, args := range [][]string{{"enable", "-c", path, "--allow-second-loop"}, {"await-user", "-c", path, "--note", "handed off to a new thread"}} {
		if code, _, errs := runWith(args...); code != exitOK {
			t.Fatalf("%v: %s", args, errs)
		}
	}
	t.Setenv("BB_THREAD_ID", "")
}

// guardWorld is successionWorld with the predecessor's configuration
// edited: an enabled predecessor its owner thread holds with its own
// await-user, and the fixture's loop as successor.
func guardWorld(t *testing.T, edit func(string) string) (*fixture, string, *config.Config) {
	t.Helper()
	f := newFixture(t)
	old := secondLoop(t, f, "example-old", edit)
	handOff(t, old)
	oldCfg, err := config.Load(old)
	if err != nil {
		t.Fatal(err)
	}
	return f, old, oldCfg
}

func setQuestion(t *testing.T, dir, kind string) {
	t.Helper()
	if _, err := control.Update(dir, func(c *control.File) {
		q, err := control.NewQuestion(kind, "test", "primary", time.Now(), nil, *c)
		if err != nil {
			t.Fatal(err)
		}
		c.AwaitingUser, c.Question = true, q
	}); err != nil {
		t.Fatal(err)
	}
}

func editState(t *testing.T, dir string, edit func(*state.File)) {
	t.Helper()
	st, err := state.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	edit(&st)
	if err := state.Save(dir, st); err != nil {
		t.Fatal(err)
	}
}

func writeProgress(t *testing.T, dir string, changed, observed time.Time) {
	t.Helper()
	b, _ := json.Marshal(state.Progress{Version: 1, Sources: "example-sources", Fingerprint: "example-fingerprint", ChangedAt: changed, ObservedAt: observed})
	write(t, filepath.Join(dir, state.ProgressName), string(b), 0o600)
}

// Every hold kind and recorded cause, set through the loop's real records,
// and whether archive --succeeded-by may continue the loop without a person.
func TestSuccessionGuardOverEveryHold(t *testing.T) {
	const progress = "  progress: {repositories: [.]}\n  limits: {no_progress_timeout: 1h}\n"
	now := time.Now()
	for _, tc := range []struct {
		name  string
		edit  func(string) string
		setup func(t *testing.T, dir string)
		hold  string // "" allowed
	}{
		// Allowed: the owner thread's own await-user, which it could take
		// back, is the world's state (a coordinator that handed off).
		{name: "own await-user set by the owner thread (handed off)"},
		{name: "not held: still supervising (the archive waits for a hold)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser = false })
		}},
		{name: "disabled only (enable is open to the owner thread)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Enabled = false, false })
		}},
		{name: "stall: nudges spent with no error", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.LastState, s.Nudges = "idle", 3 })
		}},

		// Refused: holds the earlier loop's own thread could not clear.
		{name: "paused: a person's or the thread's own; only a resume clears it", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Paused = false, true })
		}, hold: control.SuccessionHoldPaused},
		{name: "own await-user set on top of another await-user (a check's)", setup: func(t *testing.T, dir string) {
			cfg := filepath.Join(filepath.Dir(dir), "keepgoing.yaml")
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "target gone (archived, deleted, or not found)" })
			t.Setenv("BB_THREAD_ID", exampleOldOwner)
			if code, _, errs := runWith("await-user", "-c", cfg, "--note", "handed off"); code != exitOK {
				t.Fatal(errs)
			}
			t.Setenv("BB_THREAD_ID", "")
			// The record says it is the thread's own question; what is under
			// it is not, so it is refused.
			if h, _ := control.LoadSelfHold(dir, control.OwnQuestionFileName); h == nil || !h.Before.AwaitingUser {
				t.Fatalf("own question not recorded over the earlier await-user: %+v", h)
			}
		}, hold: control.SuccessionHoldAwaitingPerson},
		{name: "stop requested", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Stop = false, true })
		}, hold: control.SuccessionHoldStopped},
		{name: "completed", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Completed = false, true })
		}, hold: control.SuccessionHoldCompleted},
		{name: "pending transfer", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) {
				c.PendingTransfer = &control.PendingBBTransfer{Version: 1, ID: "move_0123456789abcdef0123456789abcdef", From: "thr_primary", To: "thr_example_destination"}
			})
		}, hold: control.SuccessionHoldPendingTransfer},
		{name: "await-user set by someone else (a note naming a refusal is never read)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "provider denied permission; refused" })
		}, hold: control.SuccessionHoldAwaitingPerson},
		{name: "await-user a check raised for a person (pending interaction, target gone, session lost)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "target gone (archived, deleted, or not found)" })
		}, hold: control.SuccessionHoldAwaitingPerson},
		{name: "per-episode allowance spent", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.EpisodeHold = true, true })
		}, hold: control.SuccessionHoldAwaitingPerson},
		{name: "own await-user set on top of a pause", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser = false })
			runWith("pause", "-c", filepath.Join(filepath.Dir(dir), "keepgoing.yaml"))
			t.Setenv("BB_THREAD_ID", exampleOldOwner)
			runWith("await-user", "-c", filepath.Join(filepath.Dir(dir), "keepgoing.yaml"), "--note", "handed off")
			t.Setenv("BB_THREAD_ID", "")
		}, hold: control.SuccessionHoldPaused},
		{name: "own await-user set on top of a person's await-user", setup: func(t *testing.T, dir string) {
			cfg := filepath.Join(filepath.Dir(dir), "keepgoing.yaml")
			if code, _, errs := runWith("await-user", "-c", cfg, "--note", "a person's question"); code != exitOK {
				t.Fatal(errs)
			}
			t.Setenv("BB_THREAD_ID", exampleOldOwner)
			if code, _, errs := runWith("await-user", "-c", cfg, "--note", "handed off"); code != exitOK {
				t.Fatal(errs)
			}
			t.Setenv("BB_THREAD_ID", "")
		}, hold: control.SuccessionHoldAwaitingPerson},
		{name: "own await-user whose origin the history cannot confirm", setup: func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, incident.FileName)); err != nil {
				t.Fatal(err)
			}
		}, hold: control.SuccessionHoldOriginUnknown},
		{name: "own-question record unreadable", setup: func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, control.OwnQuestionFileName), "{not json", 0o600)
		}, hold: control.SuccessionHoldUnavailable},
		{name: "a wait in force", setup: func(t *testing.T, dir string) {
			ctl, _ := control.Load(dir)
			if err := control.SaveSelfHold(dir, control.WaitFileName, control.SelfHold{Caller: "owner_thread", Thread: exampleOldOwner, SetAt: now, Until: "network", After: ctl}); err != nil {
				t.Fatal(err)
			}
		}, hold: control.SuccessionHoldWaiting},
		{name: "refusal streak recovered", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.Refusals.Total, s.Refusals.Recovered = 3, 3 })
		}},
		{name: "progress timeout not reached at the last observation", edit: func(b string) string { return b + progress }, setup: func(t *testing.T, dir string) {
			// Held for days since: time in which nothing was checked does not count.
			writeProgress(t, dir, now.Add(-72*time.Hour), now.Add(-72*time.Hour+30*time.Minute))
		}},
		{name: "deadline in the future", edit: func(b string) string { return b + "  limits: {deadline: '2099-01-01T00:00:00Z'}\n" }},

		{name: "restricted question", setup: func(t *testing.T, dir string) { setQuestion(t, dir, control.QuestionRestricted) }, hold: control.SuccessionHoldRestricted},
		{name: "restricted marker", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.DeclineHeldTarget, s.DeclineHeldAt = "primary", now })
		}, hold: control.SuccessionHoldRestricted},
		{name: "refused question", setup: func(t *testing.T, dir string) { setQuestion(t, dir, control.QuestionRefused) }, hold: control.SuccessionHoldRefused},
		{name: "refused turn unrecovered", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.Refusals.Streak, s.Refusals.Total = 1, 1 })
		}, hold: control.SuccessionHoldRefusalUnrecovered},
		{name: "unconfirmed brief", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) {
				c.AwaitingUser, c.BriefHold = true, []control.Brief{{Action: "handoff", Target: "codex-main"}}
			})
		}, hold: control.SuccessionHoldUnknownOutcome},
		{name: "new-thread creation with an unknown outcome", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.NewThreadIntent = &state.NewThreadIntent{} })
		}, hold: control.SuccessionHoldUnknownOutcome},
		{name: "lane successor creation with an unknown outcome", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) {
				s.ChildSuccessors = &state.ChildSuccessors{Coordinator: "thr_primary", Intent: &state.ChildSuccessorIntent{}}
			})
		}, hold: control.SuccessionHoldUnknownOutcome},
		{name: "auth error or error after re-prompts (last state error)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.EpisodeHold = true, true })
			editState(t, dir, func(s *state.File) { s.LastState, s.Reprompts = "error", 3 })
		}, hold: control.SuccessionHoldError},
		{name: "deadline passed", edit: func(b string) string { return b + "  limits: {deadline: '2001-01-01T00:00:00Z'}\n" }, hold: control.SuccessionHoldDeadline},
		{name: "send limit spent", edit: func(b string) string { return b + "  limits: {max_sends: 1}\n" }, setup: func(t *testing.T, dir string) {
			if _, err := state.Reserve(dir, 1, 0, state.SendIntent{Action: "wake", Target: "primary"}); err != nil {
				t.Fatal(err)
			}
		}, hold: control.SuccessionHoldSendLimit},
		{name: "no progress within the timeout", edit: func(b string) string { return b + progress }, setup: func(t *testing.T, dir string) {
			writeProgress(t, dir, now.Add(-3*time.Hour), now.Add(-time.Hour))
		}, hold: control.SuccessionHoldNoProgress},
		{name: "state record unreadable", setup: func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, state.FileName), "{not json", 0o600)
		}, hold: control.SuccessionHoldUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, tc.edit)
			if tc.setup != nil {
				tc.setup(t, oldCfg.Loop.StateDir)
			}
			newCfg, err := config.Load(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg)
			s, _ := control.LoadSuccession(newCfg.Loop.StateDir)
			if tc.hold == "" {
				if code != exitOK || s == nil || s.Override != nil {
					t.Fatalf("allowed: %d %s %+v", code, errs, s)
				}
				return
			}
			if code != exitFailed || s != nil || !strings.Contains(errs, control.SuccessionHoldText(tc.hold)) || !strings.Contains(errs, acceptPredecessorHoldFlag) || !strings.Contains(errs, "nothing written") {
				t.Fatalf("refused: %d %q %+v", code, errs, s)
			}
			if tc.hold == control.SuccessionHoldPaused && !strings.Contains(errs, "a person who paused it in order to hand it on continues it here with --accept-predecessor-hold from an ordinary terminal outside BB") {
				t.Fatalf("refused: %d %q %+v", code, errs, s)
			}
			if _, err := os.Stat(filepath.Join(oldCfg.Loop.StateDir, "succeeded-by.json")); !os.IsNotExist(err) {
				t.Fatalf("the predecessor was marked: %v", err)
			}
		})
	}
}

// Only a person overrides: a caller with no BB identity and no supervisor
// marker. Every BB thread is refused, whatever it is, and so is a process a
// loop's supervisor started. The override is recorded, shown in status and
// in the timeline, and changes nothing on the earlier loop.
func TestSuccessionGuardOverride(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"the predecessor's owner thread", map[string]string{"BB_THREAD_ID": exampleOldOwner}},
		{"the predecessor's target thread", map[string]string{"BB_THREAD_ID": "thr_primary"}},
		{"a lane of the predecessor", map[string]string{"BB_THREAD_ID": "thr_lane_example"}},
		{"another coordinator or any other thread", map[string]string{"BB_THREAD_ID": "thr_operator_example"}},
		{"the successor's own thread", map[string]string{"BB_THREAD_ID": "thr_successor_example"}},
		{"a supervised process", map[string]string{control.SupervisedLoopVar: "/private/example/other-loop/state"}},
	} {
		t.Run("refused from "+tc.name, func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, nil)
			succ := secondLoop(t, f, "example-next", func(b string) string { return strings.Replace(b, "thr_primary", "thr_successor_example", 1) })
			setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			code, _, errs := runWith("archive", "-c", old, "--succeeded-by", succ, "--accept-predecessor-hold")
			succCfg, _ := config.Load(succ)
			// The owner thread passes the ownership check and meets the
			// override rule; other threads are already refused as callers
			// that do not own the loop. Either way nothing is written.
			want := "different thread from the predecessor's owner"
			if tc.env["BB_THREAD_ID"] == exampleOldOwner || tc.env["BB_THREAD_ID"] == "" {
				want = "is a person's: it is accepted only from an ordinary terminal outside BB"
			}
			if s, _ := control.LoadSuccession(succCfg.Loop.StateDir); code != exitFailed || s != nil || !strings.Contains(errs, want) {
				t.Fatalf("%d %s %+v", code, errs, s)
			}
		})
	}
	f, old, oldCfg := guardWorld(t, nil)
	succ := secondLoop(t, f, "example-next", func(b string) string { return strings.Replace(b, "thr_primary", "thr_successor_example", 1) })
	setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
	t.Setenv("BB_THREAD_ID", "")
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", succ, "--accept-predecessor-hold"); code != exitOK {
		t.Fatalf("a person: %d %s", code, errs)
	}
	succCfg, _ := config.Load(succ)
	s, _ := control.LoadSuccession(succCfg.Loop.StateDir)
	if s == nil || s.Override == nil || s.Override.Hold != control.SuccessionHoldRestricted || s.Override.By != "person" {
		t.Fatalf("record: %+v", s)
	}
	runs, _ := os.ReadFile(filepath.Join(succCfg.Loop.StateDir, "runs.jsonl"))
	if !strings.Contains(string(runs), `"action":"succession_override"`) || !strings.Contains(string(runs), `"by":"person"`) {
		t.Fatalf("runs: %s", runs)
	}
	// The predecessor's hold and question stay where they are.
	if ctl, _ := control.Load(oldCfg.Loop.StateDir); !ctl.AwaitingUser || ctl.Question == nil {
		t.Fatalf("predecessor changed: %+v", ctl)
	}
	// Status and the timeline show it.
	_, text, _ := runWith("status", "-c", succ)
	if !strings.Contains(text, "continued despite: restricted") || !strings.Contains(text, "accepted by a person") {
		t.Fatalf("status: %s", text)
	}
	_, js, _ := runWith("status", "-c", succ, "--json")
	var st struct {
		ContinuedFrom *continuedFromView `json:"continuedFrom"`
	}
	if json.Unmarshal([]byte(js), &st) != nil || st.ContinuedFrom == nil || st.ContinuedFrom.Override == nil || st.ContinuedFrom.Override.Hold != "restricted" {
		t.Fatalf("status --json: %s", js)
	}
	if _, tl, errs := runWith("timeline", "-c", succ); !strings.Contains(tl, "succession override: a person continued an earlier loop") {
		t.Fatalf("timeline: %s %s", tl, errs)
	}
	// Without a succession the flag is a usage error.
	g := newFixture(t)
	if code, _, _ := g.run("archive", "--accept-predecessor-hold"); code != exitUsage {
		t.Fatalf("archive without --succeeded-by: %d", code)
	}
}

// The guard is judged, and the record saved, under the earlier loop's tick
// and control locks: while either is held nothing is written and the
// command says to try again (exit 75).
func TestSuccessionGuardTakesThePredecessorsLocks(t *testing.T) {
	for _, name := range []string{lock.Tick, lock.Control} {
		t.Run(name, func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, nil)
			held, err := lock.AcquireNamed(oldCfg.Loop.StateDir, name)
			if err != nil {
				t.Fatal(err)
			}
			code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg)
			held.Release()
			newCfg, _ := config.Load(f.cfg)
			if s, _ := control.LoadSuccession(newCfg.Loop.StateDir); code != exitSkipped || s != nil || !strings.Contains(errs, "try again") {
				t.Fatalf("%d %s %+v", code, errs, s)
			}
			if _, err := os.Stat(filepath.Join(oldCfg.Loop.StateDir, "succeeded-by.json")); !os.IsNotExist(err) {
				t.Fatalf("marked: %v", err)
			}
		})
	}
}

// transfer supersede still fences the predecessor, but does not link a
// successor loop past the guard; it says so.
func TestSupersedeDoesNotLinkPastTheGuard(t *testing.T) {
	f, old, oldCfg := guardWorld(t, nil)
	setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
	dir := os.Getenv(registryDirEnv)
	for _, c := range []string{old, f.cfg} {
		if code, out, errs := registryRun(t, dir, "add", "-c", c); code != exitOK && !strings.Contains(out+errs, "already") {
			t.Fatal(out, errs)
		}
	}
	var out bytes.Buffer
	supersedeSuccession(env{context.Background(), &out, &out}, oldCfg, "thr_primary", time.Now())
	newCfg, _ := config.Load(f.cfg)
	if s, _ := control.LoadSuccession(newCfg.Loop.StateDir); s != nil || !strings.Contains(out.String(), "was not recorded as continuing this one") || !strings.Contains(out.String(), acceptPredecessorHoldFlag) || strings.Contains(out.String(), "resume") || !strings.Contains(out.String(), "This loop is superseded") {
		t.Fatalf("%+v %s", s, out.String())
	}
}

// A fresh loop (no --succeeds) on a BB thread a held loop declared as its
// successor is refused, naming that loop; with that loop not held, or the
// declaration cleared, it is set up as before.
func TestInitOnADeclaredSuccessorThreadNeedsTheGuard(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	t.Setenv("BB_THREAD_ID", "")
	if code, _, errOut := f.run(t, f.args(), ""); code != 0 {
		t.Fatal(errOut)
	}
	pred := filepath.Join(f.destination, config.FileName)
	predCfg, _ := config.Load(pred)
	for _, args := range [][]string{{"registry", "add", "-c", pred}, {"successor", "-c", pred, "--thread", "thr_next_example"}} {
		if code, out, errs := runWith(args...); code != exitOK {
			t.Fatalf("%v: %s %s", args, out, errs)
		}
	}
	dest := filepath.Join(f.root, "private", "example-fresh")
	fresh := []string{"--non-interactive", "--name", "example-fresh", "--agent", "bb", "--thread", "thr_next_example", "--provider", "claude-code", "--project", f.project, "--directory", dest, "--task", "Fictional task.", "--dry-run"}
	if code, out, errOut := f.run(t, fresh, ""); code != 0 {
		t.Fatalf("not held: %d %s %s", code, out, errOut)
	}
	if _, err := control.Update(predCfg.Loop.StateDir, func(c *control.File) {
		q, _ := control.NewQuestion(control.QuestionRefused, "test", "primary", time.Now(), nil, *c)
		c.AwaitingUser, c.Question = true, q
	}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.run(t, append(append([]string{}, fresh...), "--json"), "")
	if code != exitFailed || !strings.Contains(errOut, "BB thread thr_next_example is declared as where loop example-loop's work continues") || !strings.Contains(out, `"code":"predecessor_held"`) || !strings.Contains(out, `"successionHold":"refused"`) {
		t.Fatalf("held: %d %s %s", code, out, errOut)
	}
	// Another thread is not affected.
	other := append([]string{}, fresh...)
	other[6] = "thr_unrelated_example"
	if code, _, errOut := f.run(t, other, ""); code != 0 {
		t.Fatalf("unrelated thread: %s", errOut)
	}
	if code, _, errs := runWith("successor", "-c", pred, "--clear"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errOut := f.run(t, fresh, ""); code != 0 {
		t.Fatalf("declaration cleared: %s", errOut)
	}
}

// A succession declared while the earlier loop was clear is judged again
// when the new loop is turned on and at the archive step: a refusal raised
// on the earlier loop since then refuses enable and start, and a new loop
// already running has its succession cancelled with the reason, the
// earlier loop left unarchived, and is itself held for a person.
func TestSuccessionGuardIsJudgedAgainAtStartAndArchive(t *testing.T) {
	t.Run("enable and start", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
			t.Fatal(errs)
		}
		setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRefused)
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitFailed || !strings.Contains(errs, "enable refused, nothing changed") || !strings.Contains(errs, "long streak of turns") {
			t.Fatalf("enable: %d %s", code, errs)
		}
		if code, _, errs := f.run("start", "--background", "--json", "--allow-second-loop"); code != exitFailed || !strings.Contains(errs, "start refused, nothing changed") {
			t.Fatalf("start: %d %s", code, errs)
		}
		newCfg, _ := config.Load(f.cfg)
		if ctl, _ := control.Load(newCfg.Loop.StateDir); ctl.Enabled {
			t.Fatal("enabled")
		}
	})
	for _, heldAtDeclaration := range []bool{true, false} {
		t.Run(fmt.Sprintf("archive step held at declaration %v", heldAtDeclaration), func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, nil)
			if !heldAtDeclaration {
				// Supervising when declared: the archive waits for a hold, and
				// the hold that comes is a refusal.
				if code, _, errs := runWith("resume", "-c", old); code != exitOK {
					t.Fatal(errs)
				}
			}
			if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
				t.Fatal(errs)
			}
			if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
				t.Fatal(errs)
			}
			setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
			f.tick()
			notArchived(t, oldCfg)
			newCfg, _ := config.Load(f.cfg)
			s := successionOf(t, newCfg)
			if s.CancelledAt == nil || !strings.Contains(s.Cancelled, "no person overrode that hold (restricted)") {
				t.Fatalf("succession: %+v", s)
			}
			if ctl, _ := control.Load(newCfg.Loop.StateDir); !ctl.AwaitingUser || !strings.Contains(ctl.Note, "succession hold: restricted") {
				t.Fatalf("new loop not held: %+v", ctl)
			}
			if ctl, _ := control.Load(oldCfg.Loop.StateDir); ctl.Question == nil || ctl.Question.Kind != control.QuestionRestricted {
				t.Fatalf("earlier loop changed: %+v", ctl)
			}
		})
	}
	t.Run("a person's override for that hold", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatalf("enable after override: %s", errs)
		}
		f.tick()
		if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a == nil {
			t.Fatal("not archived after a person's override")
		}
	})
}

// A check of a running new loop judges the earlier loop before it sends
// anything: enabled while the earlier loop was clear, then the earlier loop
// is refused; the next tick sends nothing, cancels the succession and
// holds the new loop.
func TestSuccessionGuardRunsBeforeTheFirstSend(t *testing.T) {
	f, old, oldCfg := guardWorld(t, nil)
	if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
		t.Fatal(errs)
	}
	setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRefused)
	r := f.tick()
	if r["action"] != "await_user" || !strings.Contains(fmt.Sprint(r["reason"]), "succession hold (refused)") {
		t.Fatalf("tick: %v", r)
	}
	newCfg, _ := config.Load(f.cfg)
	st, _ := state.Load(newCfg.Loop.StateDir)
	if !st.LastSentAt.IsZero() || !st.LastSendAttemptAt.IsZero() {
		t.Fatalf("sent: %+v", st)
	}
	if used, _ := state.LoadLedger(newCfg.Loop.StateDir); used.Seq != 0 {
		t.Fatalf("a send was recorded: %+v", used)
	}
	notArchived(t, oldCfg)
	if s := successionOf(t, newCfg); s.CancelledAt == nil {
		t.Fatalf("not cancelled: %+v", s)
	}
	if ctl, _ := control.Load(newCfg.Loop.StateDir); !ctl.AwaitingUser {
		t.Fatal("new loop not held")
	}
}

// The handoff that must keep working: the earlier coordinator's own thread
// set await-user on its loop; a person continues it the way the plugin does
// (init --succeeds with no BB thread identity and no override), starts the
// new loop, and its first check archives the earlier loop.
func TestSuccessionOfAnOwnAwaitUserThroughThePluginPath(t *testing.T) {
	f, old, oldCfg := guardWorld(t, nil)
	project := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(project, "no-hooks"), "commit", "--allow-empty", "-q", "-m", "test: initialize fictional project"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	dest := filepath.Join(f.dir, "private", "example-next")
	t.Setenv("BB_THREAD_ID", "")
	code, out, errs := runWith("init", "--non-interactive", "--json", "--name", "example-next", "--agent", "bb", "--thread", "thr_next_example", "--provider", "claude-code", "--project", project, "--directory", dest, "--task", "Continue the fictional example task.", "--succeeds", old)
	if code != exitOK {
		t.Fatalf("init: %d %s %s", code, out, errs)
	}
	next := filepath.Join(dest, config.FileName)
	nextCfg, err := config.Load(next)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runWith("enable", "-c", next); code != exitOK {
		t.Fatalf("enable: %s", errs)
	}
	if code, out, errs := runWith("tick", "-c", next); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	a, _ := control.LoadArchive(oldCfg.Loop.StateDir)
	if a == nil || a.ContinuedIn == nil || a.ContinuedIn.Loop != "example-next" {
		t.Fatalf("not archived: %+v", a)
	}
	if s := successionOf(t, nextCfg); s.Override != nil || s.CancelledAt != nil {
		t.Fatalf("succession: %+v", s)
	}
}

// When a person accepted a predecessor's hold (--accept-predecessor-hold),
// adding a further restrictive hold (pause or await-user/note) without ever
// resuming or enabling the predecessor does not cancel archival. Resuming,
// raising a new unaccepted hold (such as stop or restricted), or losing
// history still cancels archival.
func TestAcceptedPredecessorRestrictiveHoldDoesNotCancelArchival(t *testing.T) {
	t.Run("pause with note on accepted error predecessor still archives", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		// Operator adds a restrictive pause + note while retiring the old loop.
		if code, _, errs := runWith("pause", "-c", old, "--note", "retiring after handoff"); code != exitOK {
			t.Fatal(errs)
		}
		f.tick()
		if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a == nil || a.ContinuedIn == nil {
			t.Fatalf("expected predecessor archived after restrictive pause, got %+v", a)
		}
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt != nil || s.ArchivedAt == nil {
			t.Fatalf("succession: %+v", s)
		}
	})

	t.Run("resume then pause on accepted error predecessor cancels archival", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		for _, op := range []string{"resume", "pause"} {
			if code, _, errs := runWith(op, "-c", old); code != exitOK {
				t.Fatal(errs)
			}
		}
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "control record changed") {
			t.Fatalf("expected cancellation after resume+pause, got %+v", s)
		}
	})

	t.Run("stop on accepted error predecessor cancels archival", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := runWith("stop", "-c", old); code != exitOK {
			t.Fatal(errs)
		}
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil {
			t.Fatalf("expected cancellation after stop, got %+v", s)
		}
	})

	t.Run("new unaccepted hold (restricted) on accepted error predecessor cancels archival", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "restricted") {
			t.Fatalf("expected cancellation for new restricted hold, got %+v", s)
		}
	})

	t.Run("unrecorded out-of-band control edit fails closed", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		if _, err := control.Update(oldCfg.Loop.StateDir, func(c *control.File) { c.Paused = true }); err != nil {
			t.Fatal(err)
		}
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "control record changed") {
			t.Fatalf("expected fail-closed cancellation, got %+v", s)
		}
	})

	t.Run("recorded pause followed by unrecorded control edit leaving Gate unchanged fails closed", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := runWith("pause", "-c", old, "--note", "recorded pause"); code != exitOK {
			t.Fatal(errs)
		}
		// Out-of-band edit changes UpdatedAt/Note while keeping f.Gate() identical.
		if _, err := control.Update(oldCfg.Loop.StateDir, func(c *control.File) { c.Note = "unrecorded note" }); err != nil {
			t.Fatal(err)
		}
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "control record changed") {
			t.Fatalf("expected fail-closed cancellation after unrecorded edit, got %+v", s)
		}
	})

	t.Run("recorded await-user followed by unrecorded resume and tick re-hold fails closed", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := runWith("await-user", "-c", old, "--note", "recorded hold"); code != exitOK {
			t.Fatal(errs)
		}
		// Simulate resume whose incident.Append failed, followed by a supervisor tick re-holding.
		if _, err := control.Update(oldCfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser = false }); err != nil {
			t.Fatal(err)
		}
		if _, err := control.Update(oldCfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser = true }); err != nil {
			t.Fatal(err)
		}
		if err := incident.Append(oldCfg.Loop.StateDir, incident.Record{
			Kind:           "tick",
			CheckStartedAt: time.Now().UTC(),
			Build:          version,
			Action:         "await_user",
			Outcome:        "succeeded",
			ControlBefore:  &incident.Controls{Enabled: true},
			ControlAfter:   &incident.Controls{Enabled: true, AwaitingUser: true},
		}); err != nil {
			t.Fatal(err)
		}
		f.tick()
		notArchived(t, oldCfg)
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "control record changed") {
			t.Fatalf("expected fail-closed cancellation after unrecorded resume+tick, got %+v", s)
		}
	})

	t.Run("pruned old TierRoutine history before declaration still allows restrictive pause", func(t *testing.T) {
		f, old, oldCfg := guardWorld(t, nil)
		editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
		base := time.Now().UTC().Add(-2 * time.Hour)
		for i := 0; i < incident.MaxRecords+10; i++ {
			if err := incident.Append(oldCfg.Loop.StateDir, incident.Record{
				Kind:           "tick",
				CheckStartedAt: base.Add(time.Duration(i) * time.Second),
				Build:          version,
				Action:         "none",
				Outcome:        "succeeded",
				DryRun:         i%2 == 0,
			}); err != nil {
				t.Fatal(err)
			}
		}
		jBefore, err := incident.Load(oldCfg.Loop.StateDir)
		if err != nil || jBefore.Pruned.Routine.Count == 0 || jBefore.Dropped != jBefore.Pruned.Routine.Count {
			t.Fatalf("fixture did not prune routine history: %+v err=%v", jBefore.Pruned, err)
		}
		if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := runWith("pause", "-c", old, "--note", "retiring with long routine history"); code != exitOK {
			t.Fatal(errs)
		}
		f.tick()
		if a, _ := control.LoadArchive(oldCfg.Loop.StateDir); a == nil || a.ContinuedIn == nil {
			t.Fatalf("expected predecessor archived despite pre-declaration routine pruning, got %+v", a)
		}
		newCfg, _ := config.Load(f.cfg)
		if s := successionOf(t, newCfg); s.CancelledAt != nil || s.ArchivedAt == nil {
			t.Fatalf("succession: %+v", s)
		}
	})

	t.Run("pruned Key or Activity history at or after declaration fails closed", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			kind string
		}{
			{name: "TierKey", kind: "control"},
			{name: "TierActivity", kind: "tick"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, old, oldCfg := guardWorld(t, nil)
				editState(t, oldCfg.Loop.StateDir, func(s *state.File) { s.LastState = "error" })
				if code, _, errs := runWith("archive", "-c", old, "--succeeded-by", f.cfg, "--accept-predecessor-hold"); code != exitOK {
					t.Fatal(errs)
				}
				if code, _, errs := f.run("enable", "--allow-second-loop"); code != exitOK {
					t.Fatal(errs)
				}
				if code, _, errs := runWith("pause", "-c", old, "--note", "held"); code != exitOK {
					t.Fatal(errs)
				}
				ctlAfter, err := control.Load(oldCfg.Loop.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				gate := incident.Gate(ctlAfter.Gate())
				now := time.Now().UTC()
				if now.Before(ctlAfter.UpdatedAt) {
					now = ctlAfter.UpdatedAt
				}
				for i := 0; i < incident.MaxRecords+10; i++ {
					var rec incident.Record
					if tc.kind == "control" {
						before := &incident.Controls{Enabled: true, Paused: i%2 == 0, AwaitingUser: i%2 != 0}
						after := &incident.Controls{Enabled: true, Paused: i%2 != 0, AwaitingUser: i%2 == 0}
						if i == incident.MaxRecords+9 {
							after = gate
						}
						rec = incident.Record{
							Kind:           "control",
							CheckStartedAt: now,
							Build:          version,
							ControlBefore:  before,
							ControlAfter:   after,
							ControlChange:  &incident.ControlChange{Operation: "pause", SaveObservedAt: now},
						}
					} else {
						rec = incident.Record{
							Kind:           "control",
							CheckStartedAt: now,
							Build:          version,
							ControlBefore:  gate,
							ControlAfter:   gate,
							ControlChange:  &incident.ControlChange{Operation: "pause", SaveObservedAt: now},
						}
					}
					if err := incident.Append(oldCfg.Loop.StateDir, rec); err != nil {
						t.Fatal(err)
					}
				}
				jAfter, err := incident.Load(oldCfg.Loop.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				if (tc.name == "TierKey" && jAfter.Pruned.Key.Count == 0) || (tc.name == "TierActivity" && jAfter.Pruned.Activity.Count == 0) {
					t.Fatalf("%s: fixture did not prune expected tier: %+v", tc.name, jAfter.Pruned)
				}
				f.tick()
				notArchived(t, oldCfg)
				newCfg, _ := config.Load(f.cfg)
				if s := successionOf(t, newCfg); s.CancelledAt == nil || !strings.Contains(s.Cancelled, "control record changed") {
					t.Fatalf("%s: expected fail-closed cancellation after pruning, got %+v", tc.name, s)
				}
			})
		}
	})
}
