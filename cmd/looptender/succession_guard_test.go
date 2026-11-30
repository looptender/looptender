//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

// guardWorld is successionWorld with the predecessor's configuration
// edited: a paused, enabled predecessor and the fixture's loop as successor.
func guardWorld(t *testing.T, edit func(string) string) (*fixture, string, *config.Config) {
	t.Helper()
	f := newFixture(t)
	old := secondLoop(t, f, "example-old", edit)
	for _, args := range [][]string{{"enable", "-c", old, "--allow-second-loop"}, {"pause", "-c", old}} {
		if code, _, errs := runWith(args...); code != exitOK {
			t.Fatalf("%v: %s", args, errs)
		}
	}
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
		{name: "paused"},
		{name: "stop requested", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.Stop = true })
		}},
		{name: "disabled", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.Enabled = false })
		}},
		{name: "completed", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.Completed = true })
		}},
		{name: "await-user with a note naming a refusal (notes are never read)", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.Note = true, "provider denied permission; refused" })
		}},
		{name: "per-episode allowance spent", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) { c.AwaitingUser, c.EpisodeHold = true, true })
		}},
		{name: "stall: nudges spent with no error", setup: func(t *testing.T, dir string) {
			editState(t, dir, func(s *state.File) { s.LastState, s.Nudges = "idle", 3 })
		}},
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
			if s, _ := control.LoadSuccession(succCfg.Loop.StateDir); code != exitFailed || s != nil || !strings.Contains(errs, "is a person's: it is accepted only from an ordinary terminal outside BB") {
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
