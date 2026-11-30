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

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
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
		{name: "unconfirmed brief", setup: func(t *testing.T, dir string) {
			control.Update(dir, func(c *control.File) {
				c.AwaitingUser, c.BriefHold = true, []control.Brief{{Action: "handoff", Target: "codex-main"}}
			})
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

// A person overrides from an ordinary terminal, and the override is
// recorded with who made it. The predecessor's own thread, a process its or
// any loop's supervisor started, and the successor's own thread are refused.
func TestSuccessionGuardOverride(t *testing.T) {
	refusedBy := []struct {
		name   string
		env    map[string]string
		reason string
	}{
		{"the predecessor's target thread", map[string]string{"BB_THREAD_ID": "thr_primary"}, "current target"},
		{"a supervised process", map[string]string{control.SupervisedLoopVar: "/private/example/other-loop/state"}, control.SupervisedLoopVar},
		{"the successor's own thread", map[string]string{"BB_THREAD_ID": "thr_successor_example"}, "the new loop's own thread"},
	}
	for _, tc := range refusedBy {
		t.Run(tc.name, func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, nil)
			succ := secondLoop(t, f, "example-next", func(b string) string { return strings.Replace(b, "thr_primary", "thr_successor_example", 1) })
			setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			code, _, errs := runWith("archive", "-c", old, "--succeeded-by", succ, "--accept-predecessor-hold")
			if code != exitFailed || !strings.Contains(errs, tc.reason) {
				t.Fatalf("%d %s", code, errs)
			}
		})
	}
	for _, by := range []string{"", "thr_operator_example"} {
		t.Run("accepted by "+by, func(t *testing.T) {
			f, old, oldCfg := guardWorld(t, nil)
			succ := secondLoop(t, f, "example-next", func(b string) string { return strings.Replace(b, "thr_primary", "thr_successor_example", 1) })
			setQuestion(t, oldCfg.Loop.StateDir, control.QuestionRestricted)
			t.Setenv("BB_THREAD_ID", by)
			code, _, errs := runWith("archive", "-c", old, "--succeeded-by", succ, "--accept-predecessor-hold")
			if code != exitOK {
				t.Fatalf("%d %s", code, errs)
			}
			succCfg, _ := config.Load(succ)
			s, _ := control.LoadSuccession(succCfg.Loop.StateDir)
			want := by
			if want == "" {
				want = "person"
			}
			if s == nil || s.Override == nil || s.Override.Hold != control.SuccessionHoldRestricted || s.Override.By != want {
				t.Fatalf("record: %+v", s)
			}
			runs, _ := os.ReadFile(filepath.Join(succCfg.Loop.StateDir, "runs.jsonl"))
			if !strings.Contains(string(runs), `"action":"succession_override"`) || !strings.Contains(string(runs), `"by":"`+want+`"`) {
				t.Fatalf("runs: %s", runs)
			}
			// The predecessor's hold and question stay where they are.
			if ctl, _ := control.Load(oldCfg.Loop.StateDir); !ctl.AwaitingUser || ctl.Question == nil {
				t.Fatalf("predecessor changed: %+v", ctl)
			}
		})
	}
	// Without a succession the flag is a usage error.
	f := newFixture(t)
	if code, _, _ := f.run("archive", "--accept-predecessor-hold"); code != exitUsage {
		t.Fatalf("archive without --succeeded-by: %d", code)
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
	if s, _ := control.LoadSuccession(newCfg.Loop.StateDir); s != nil || !strings.Contains(out.String(), "was not recorded as continuing this one") || !strings.Contains(out.String(), acceptPredecessorHoldFlag) {
		t.Fatalf("%+v %s", s, out.String())
	}
}
