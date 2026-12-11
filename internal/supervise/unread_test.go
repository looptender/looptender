package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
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

func (s *slowWorktree) read(_ []string, plan state.ReadPlan) (state.ProgressRead, error) {
	s.leftOut = append(s.leftOut, plan.LeaveOut[slowTree])
	if !s.unread {
		return state.ProgressRead{Fingerprint: treesFingerprint(s.quiet, s.slow)}, nil
	}
	code := state.GitTimedOut
	if plan.LeaveOut[slowTree] {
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

type turnTaking struct {
	digests map[string]string
	unread  func(check int) string
	check   int
}

func (tt *turnTaking) read(_ []string, plan state.ReadPlan) (state.ProgressRead, error) {
	tt.check++
	fp := "kg3|m=0"
	var unread []state.UnreadTree
	keys := []string{quietTree, slowTree, "3333333333333333"}
	for i, key := range keys {
		code := ""
		if plan.LeaveOut[key] {
			code = state.GitBackedOff
		} else if tt.unread != nil && tt.unread(tt.check) == key {
			code = state.GitTimedOut
		}
		if code != "" {
			unread = append(unread, state.UnreadTree{Key: key, Path: "/example/volume/lane-" + key[:1], Repository: 1, Repositories: 1, Worktree: i + 1, Code: code})
			continue
		}
		fp += "|" + key + "=" + tt.digests[key]
	}
	return state.ProgressRead{Fingerprint: fp, Unread: unread}, nil
}

func turnsTick(t *testing.T, w *world, r *rosterAdapter, tt *turnTaking, at time.Time) Result {
	t.Helper()
	opts := progressOptions(w, at, "")
	opts.ReadProgress = tt.read
	if r != nil {
		opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return r, nil }
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func alternating(check int) string {
	return []string{quietTree, slowTree, "3333333333333333"}[check%3]
}

func TestWorktreesTakingTurnsCannotDeferTheHoldLonger(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	tt := &turnTaking{digests: map[string]string{quietTree: "100.c.aa", slowTree: "100.c.bb", "3333333333333333": "100.c.cc"}}
	for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
		turnsTick(t, w, nil, tt, t0.Add(at))
	}
	tt.unread = alternating
	for k := 1; ; k++ {
		res := turnsTick(t, w, nil, tt, t0.Add(time.Hour+time.Duration(k-1)*5*time.Minute))
		if res.Action == "await_user" {
			if k != decide.DefaultUnreadChecks || !strings.Contains(res.Reason, "treated as unchanged") {
				t.Fatalf("held at check %d, want %d: %+v", k, decide.DefaultUnreadChecks, res)
			}
			return
		}
		if !res.ProgressHoldDeferred || k >= decide.DefaultUnreadChecks {
			t.Fatalf("check %d: worktrees taking turns deferred the hold again: %+v", k, res)
		}
	}
}

func TestLaneExtensionsAndUnreadDeferralsDoNotStack(t *testing.T) {
	for _, every := range []int{2, 4} {
		t.Run(fmt.Sprintf("lane flips every %d checks", every), func(t *testing.T) {
			for _, turns := range []bool{false, true} {
				w, r := progressLaneWorld(t, true)
				tt := &turnTaking{digests: map[string]string{quietTree: "100.c.aa", slowTree: "100.c.bb", "3333333333333333": "100.c.cc"}}
				if turns {
					tt.unread = alternating
				}
				interval := 30 * time.Minute
				limit := t0.Add(time.Duration(decide.DefaultLaneExtensions+1)*time.Hour + time.Duration(decide.DefaultUnreadChecks-1)*interval)
				held := time.Time{}
				for i := 0; i < 40; i++ {
					r.roster["thr_lane1"] = []string{"active", "idle"}[(i/every)%2]
					now := t0.Add(time.Duration(i) * interval)
					if res := turnsTick(t, w, r, tt, now); res.Action == "await_user" {
						held = now
						break
					}
				}
				if held.IsZero() || held.After(limit) {
					t.Fatalf("turns %t: held at %v, want by %v: (lane_extensions + 1) timeouts plus (bound - 1) intervals", turns, held, limit)
				}
			}
		})
	}
}

func TestADeferredCheckDoesNotMarkTheLaneHold(t *testing.T) {
	w, r := progressLaneWorld(t, true)
	tt := &turnTaking{digests: map[string]string{quietTree: "100.c.aa", slowTree: "100.c.bb", "3333333333333333": "100.c.cc"}}
	r.roster["thr_lane1"] = "idle"
	turnsTick(t, w, r, tt, t0)
	turnsTick(t, w, r, tt, t0.Add(30*time.Minute))
	tt.unread = func(int) string { return slowTree }
	res := turnsTick(t, w, r, tt, t0.Add(time.Hour))
	if !res.ProgressHoldDeferred {
		t.Fatalf("not deferred: %+v", res)
	}
	if lp, err := state.LoadLaneProgress(w.dir); err != nil || lp == nil || lp.HeldAt != nil {
		t.Fatalf("a deferred check marked the lane hold: %+v %v", lp, err)
	}
	tt.unread = nil
	if res := turnsTick(t, w, r, tt, t0.Add(90*time.Minute)); res.Action != "await_user" {
		t.Fatalf("%+v", res)
	}
	if lp, _ := state.LoadLaneProgress(w.dir); lp == nil || lp.HeldAt == nil || !lp.HeldAt.Equal(t0.Add(90*time.Minute)) {
		t.Fatalf("the hold was not marked: %+v", lp)
	}
}

func TestAMissingRecordGrantsNoDeferralOnceTheLoopHasRun(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	tt := &turnTaking{digests: map[string]string{quietTree: "100.c.aa", slowTree: "100.c.bb", "3333333333333333": "100.c.cc"}}
	for at := time.Duration(0); at < time.Hour; at += 5 * time.Minute {
		turnsTick(t, w, nil, tt, t0.Add(at))
		if _, err := os.Stat(filepath.Join(w.dir, state.UnreadName)); err != nil {
			t.Fatalf("+%s: the record is not kept while every worktree reads: %v", at, err)
		}
	}
	tt.unread = func(int) string { return slowTree }
	if err := os.Remove(filepath.Join(w.dir, state.UnreadName)); err != nil {
		t.Fatal(err)
	}
	if res := turnsTick(t, w, nil, tt, t0.Add(time.Hour)); res.Action != "await_user" || res.ProgressHoldDeferred {
		t.Fatalf("a deleted record deferred the hold: %+v", res)
	}
}

func TestAFreshLoopStartsWithoutARecord(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	tt := &turnTaking{digests: map[string]string{quietTree: "100.c.aa", slowTree: "100.c.bb", "3333333333333333": "100.c.cc"}, unread: func(int) string { return slowTree }}
	if res := turnsTick(t, w, nil, tt, t0); res.Action == "await_user" {
		t.Fatalf("%+v", res)
	}
	rec, err := state.LoadUnread(w.dir)
	if err != nil || rec == nil || rec.Deferred != 0 || len(rec.Worktrees) != 1 {
		t.Fatalf("a fresh loop's first record %+v %v", rec, err)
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

func TestACheckThatFailsWholeStillRecordsListingTimeouts(t *testing.T) {
	w := newWorld(t, true, false)
	w.primary(decide.Observation{State: decide.Idle})
	s := &slowWorktree{quiet: "100.c.aa", slow: "100.c.bb", unread: true}
	if _, err := slowTick(t, w, s, t0); err != nil {
		t.Fatal(err)
	}
	listed := state.RecordedList{Trees: []state.RecordedTree{{Path: "/example/a", Place: 1}}, Timeouts: 2, LeaveOut: 1}
	w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: time.Hour}
	w.cfg.Loop.Progress.Repositories = []string{"/example/a", "/example/b"}
	opts := w.opts(t0.Add(5 * time.Minute))
	opts.ReadProgress = func([]string, state.ReadPlan) (state.ProgressRead, error) {
		return state.ProgressRead{Lists: map[string]state.RecordedList{"/example/a": listed}}, &state.GitProgressError{Code: state.GitListingTimedOut, Repository: 2, Repositories: 2}
	}
	if _, err := Tick(context.Background(), w.cfg, opts); err == nil {
		t.Fatal("a check whose listing has no record did not fail")
	}
	rec, err := state.LoadUnread(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	if got := rec.Lists["/example/a"]; got.Timeouts != 2 || got.LeaveOut != 1 || !rec.At.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("the listing timeout was not recorded at a failed check: %+v", rec)
	}
	if len(rec.Worktrees) != 1 || rec.Worktrees[0].Key != slowTree || rec.Worktrees[0].Timeouts != 1 {
		t.Fatalf("the worktree backoff was lost at a failed check: %+v", rec.Worktrees)
	}
}
