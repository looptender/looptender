package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	quietTree = "1111111111111111"
	slowTree  = "2222222222222222"
)

func treesFingerprint(quiet, slow string) string {
	fp := "kg3|m=0|" + quietTree + "=" + quiet
	if slow != "" {
		fp += "|" + slowTree + "=" + slow
	}
	return fp
}

type slowWorktree struct {
	quiet, slow string
	unread      bool
	strict      bool
	leftOut     []bool
}

func (s *slowWorktree) read(_ []string, leaveOut map[string]bool) (state.ProgressRead, error) {
	s.leftOut = append(s.leftOut, leaveOut[slowTree])
	if !s.unread {
		return state.ProgressRead{Fingerprint: treesFingerprint(s.quiet, s.slow)}, nil
	}
	code := state.GitTimedOut
	if leaveOut[slowTree] {
		code = state.GitBackedOff
	}
	u := state.UnreadTree{Key: slowTree, Path: "/example/volume/lane-7", Repository: 2, Repositories: 3, Worktree: 5, Code: code}
	if s.strict {
		return state.ProgressRead{}, u.Problem()
	}
	return state.ProgressRead{Fingerprint: treesFingerprint(s.quiet, ""), Unread: []state.UnreadTree{u}}, nil
}

func slowTick(t *testing.T, w *world, s *slowWorktree, at time.Time) (Result, error) {
	t.Helper()
	w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: time.Hour}
	w.cfg.Loop.Progress.Repositories = []string{"/example/a", "/example/b", "/example/c"}
	opts := w.opts(at)
	opts.ReadProgress = s.read
	return Tick(context.Background(), w.cfg, opts)
}

func TestASlowWorktreeForTwoHoursKeepsTheLoopSupervised(t *testing.T) {
	for _, strict := range []bool{true, false} {
		t.Run(map[bool]string{true: "control: a whole-check failure, as before", false: "unread worktree"}[strict], func(t *testing.T) {
			w := newWorld(t, true, false)
			f := w.primary(decide.Observation{State: decide.Idle})
			s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb", strict: strict}
			if _, err := slowTick(t, w, s, t0); err != nil {
				t.Fatal(err)
			}
			s.unread = true
			baseline := len(f.sent)
			failed, observed, deferred := 0, 0, 0
			heldAt := time.Duration(0)
			for at := 5 * time.Minute; at <= 2*time.Hour; at += 5 * time.Minute {
				res, err := slowTick(t, w, s, t0.Add(at))
				if err != nil {
					failed++
					if !strings.Contains(res.Reason, "could not verify Git progress") {
						t.Fatalf("+%s: %+v %v", at, res, err)
					}
					continue
				}
				if res.State != "not observed" {
					observed++
				}
				if res.ProgressHoldDeferred {
					deferred++
				}
				if res.Action == "await_user" && heldAt == 0 {
					heldAt = at
					if !strings.Contains(res.Reason, "treated as unchanged") {
						t.Fatalf("+%s: hold does not say the unread worktree was treated as unchanged: %q", at, res.Reason)
					}
				}
				for _, text := range append([]string{res.Reason}, res.Warnings...) {
					if strings.Contains(text, "/example/volume") {
						t.Fatalf("+%s: the check's reason or warnings name the path: %q", at, text)
					}
				}
			}
			if strict {
				if failed != 24 || len(f.sent) != baseline || heldAt != 0 {
					t.Fatalf("control: %d failed checks, %d sends, held at %s; want every check failed and nothing done", failed, len(f.sent)-baseline, heldAt)
				}
				return
			}
			if failed != 0 || observed < 11 || len(f.sent) == baseline {
				t.Fatalf("%d failed, %d observed, %d sends: the loop was not supervised", failed, observed, len(f.sent))
			}
			if heldAt != time.Hour || deferred != 0 {
				t.Fatalf("held at +%s after %d deferrals; the worktree was unread for 12 checks before the timeout, so the hold is due at once", heldAt, deferred)
			}
			rec, err := state.LoadUnread(w.dir)
			if err != nil || rec == nil || len(rec.Worktrees) != 1 || rec.Worktrees[0].Path != "/example/volume/lane-7" || rec.Worktrees[0].Checks != 12 || rec.Worktrees[0].LeaveOut != 3 {
				t.Fatalf("record %+v %v", rec, err)
			}
			skipped := 0
			for _, left := range s.leftOut {
				if left {
					skipped++
				}
			}
			if len(s.leftOut) != 13 || skipped != 8 {
				t.Fatalf("backoff left the slow worktree out of %d of %d reads", skipped, len(s.leftOut))
			}
		})
	}
}

func TestANoProgressHoldWaitsForAFreshlyUnreadWorktreeBoundedly(t *testing.T) {
	for _, bound := range []int{0, 1, 2, 5} {
		t.Run(fmt.Sprintf("bound %d", bound), func(t *testing.T) {
			w := newWorld(t, true, false)
			w.primary(decide.Observation{State: decide.Idle})
			w.cfg.Loop.Progress.UnreadChecks = bound
			want := bound
			if want == 0 {
				want = decide.DefaultUnreadChecks
			}
			s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb"}
			for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
				if res, err := slowTick(t, w, s, t0.Add(at)); err != nil || res.Action == "await_user" {
					t.Fatalf("+%s: %+v %v", at, res, err)
				}
			}
			s.unread = true
			for k := 1; ; k++ {
				at := time.Hour + time.Duration(k-1)*5*time.Minute
				res, err := slowTick(t, w, s, t0.Add(at))
				if err != nil {
					t.Fatal(err)
				}
				if res.Action == "await_user" {
					if k != want || res.ProgressHoldDeferred || !strings.Contains(res.Reason, "treated as unchanged") {
						t.Fatalf("held at check %d with the worktree unread, want %d: %+v", k, want, res)
					}
					break
				}
				if !res.ProgressHoldDeferred || k >= want {
					t.Fatalf("check %d not held and not deferred: %+v", k, res)
				}
			}
		})
	}
}

func TestWorktreesTakingTurnsCannotDeferTheHoldLonger(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb"}
	for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
		if _, err := slowTick(t, w, s, t0.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	for k := 1; k <= 3; k++ {
		s.unread = true
		if k > 1 {
			if err := os.Remove(filepath.Join(w.dir, state.UnreadName)); err != nil {
				t.Fatal(err)
			}
			rec := state.NextUnread(nil, nil, t0)
			rec.ChangedAt, rec.Deferred = t0, k-1
			if err := state.SaveUnread(w.dir, &rec); err != nil {
				t.Fatal(err)
			}
		}
		res, err := slowTick(t, w, s, t0.Add(time.Hour+time.Duration(k-1)*5*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if k < 3 && !res.ProgressHoldDeferred {
			t.Fatalf("check %d: %+v", k, res)
		}
		if k == 3 && res.Action != "await_user" {
			t.Fatalf("a fresh worktree each check deferred the hold a third time: %+v", res)
		}
	}
}

func TestUnreadWorktreeDoesNotHideOtherProgressOrStopAndPause(t *testing.T) {
	w := newWorld(t, true, false)
	f := w.primary(decide.Observation{State: decide.Idle})
	s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb"}
	if _, err := slowTick(t, w, s, t0); err != nil {
		t.Fatal(err)
	}
	s.unread = true
	s.quiet = "200.c.cc"
	if _, err := slowTick(t, w, s, t0.Add(50*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if p, err := state.LoadProgress(w.dir); err != nil || !p.ChangedAt.Equal(t0.Add(50*time.Minute)) {
		t.Fatalf("progress in a readable worktree was not counted while another was unread: %+v %v", p, err)
	}
	if res, err := slowTick(t, w, s, t0.Add(80*time.Minute)); err != nil || res.Action == "await_user" {
		t.Fatalf("%+v %v", res, err)
	}
	if p, _ := state.LoadProgress(w.dir); !p.ChangedAt.Equal(t0.Add(50 * time.Minute)) {
		t.Fatalf("the unread worktree reset the timer: %+v", p)
	}
	if _, err := control.Update(w.dir, func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	sent := len(f.sent)
	if res, err := slowTick(t, w, s, t0.Add(85*time.Minute)); err != nil || len(f.sent) != sent || res.Action == "wake" {
		t.Fatalf("pause did not win: %+v %v", res, err)
	}
}

func TestAnUnreadableRecordGrantsNoDeferral(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb"}
	for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
		if _, err := slowTick(t, w, s, t0.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(w.dir, state.UnreadName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.unread = true
	res, err := slowTick(t, w, s, t0.Add(time.Hour))
	if err != nil || res.Action != "await_user" || res.ProgressHoldDeferred {
		t.Fatalf("%+v %v", res, err)
	}
}
