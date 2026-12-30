package supervise

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
)

const lanesTag = "[looptender:lanes "

func noLanesWorld(t *testing.T) (*world, *fakeAdapter) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.LaneSlots = 4
	return w, w.primary(workingLanes())
}

func ticksUntil(t *testing.T, w *world, from, to int) Result {
	t.Helper()
	var res Result
	for m := from; m <= to; m += 5 {
		res = runTick(t, w, t0.Add(time.Duration(m)*time.Minute))
	}
	return res
}

func tickEvents(t *testing.T, dir string) []state.Event {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, state.LogName))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []state.Event
	for sc := bufio.NewScanner(f); sc.Scan(); {
		var ev state.Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Event == "tick" {
			out = append(out, ev)
		}
	}
	return out
}

func TestLanesLineRidesAnOrdinaryWakeAfterTheOtherLines(t *testing.T) {
	old := prompt.AwayWakeLine
	prompt.AwayWakeLine = func(config.Loop) string { return awayLineFixture }
	defer func() { prompt.AwayWakeLine = old }()
	for _, form := range []string{"without prompt_goal", "full", "short"} {
		t.Run(form, func(t *testing.T) {
			w, p := noLanesWorld(t)
			p.convKey, p.convKnown = "thr_primary", true
			if form != "without prompt_goal" {
				w.cfg.Loop.PromptGoal, w.cfg.Loop.PromptGoalOnChange = true, form == "short"
				if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", control.GoalSpec{Title: "fictional-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}, "", 0); err != nil {
					t.Fatal(err)
				}
			}
			ticksUntil(t, w, 0, 60)
			if len(p.sent) != 13 || strings.Contains(strings.Join(p.sent[:6], "\n"), lanesTag) {
				t.Fatalf("%d sent", len(p.sent))
			}
			m := p.sent[12]
			i := strings.Index(m, "\n[looptender:lanes working=0 slots=4 none_for=60m ready=unknown]\nNo lane has been working for the time shown")
			if i < 0 || strings.Count(m, lanesTag) != 1 || strings.Index(m, awayLineFixture) > i || !strings.Contains(m, awayLineFixture) {
				t.Fatalf("%q", m)
			}
		})
	}
}

func TestLanesLineChangesNoDecisionAndNoSend(t *testing.T) {
	run := func(slots int) (actions []string, w *world, p *fakeAdapter) {
		w, p = noLanesWorld(t)
		w.cfg.Loop.Progress.LaneSlots = slots
		for m := 0; m < 24*60; m += 5 {
			res := runTick(t, w, t0.Add(time.Duration(m)*time.Minute))
			actions = append(actions, res.Action+": "+res.Reason)
		}
		return actions, w, p
	}
	plain, pw, pp := run(0)
	keyed, kw, kp := run(4)
	if strings.Join(plain, "\n") != strings.Join(keyed, "\n") || len(pp.sent) != len(kp.sent) || len(kp.sent) != 288 {
		t.Fatalf("%d sends without the key, %d with it", len(pp.sent), len(kp.sent))
	}
	for i := range kp.sent {
		if strings.Contains(pp.sent[i], lanesTag) || strings.Contains(kp.sent[i], lanesTag) != (i >= 6) {
			t.Fatalf("send %d: %q, without the key %q", i, kp.sent[i], pp.sent[i])
		}
	}
	for name, dir := range map[string]string{"without the key": pw.dir, "with the key": kw.dir} {
		lines := 0
		for _, ev := range tickEvents(t, dir) {
			if ev.LanesWorking == nil || *ev.LanesWorking != 0 || ev.LanesVerified == nil || !*ev.LanesVerified || ev.LanesLine && ev.Action != "wake" {
				t.Fatalf("%s: %+v", name, ev)
			}
			if ev.LanesLine {
				lines++
			}
		}
		if want := map[string]int{"without the key": 0, "with the key": 282}[name]; lines != want {
			t.Fatalf("%s: %d wakes marked, want %d", name, lines, want)
		}
	}
	if _, err := os.Stat(filepath.Join(pw.dir, state.LaneIdleName)); !os.IsNotExist(err) {
		t.Fatalf("a loop without the key keeps the record: %v", err)
	}
}

func TestLanesLineSilent(t *testing.T) {
	laneState := func(execution string, pending bool) func(*testing.T, *world, *fakeAdapter) {
		return func(_ *testing.T, _ *world, p *fakeAdapter) {
			p.obs.DirectChildren.States["thr_example_b"] = decide.ChildState{Execution: execution, PendingInteraction: pending}
		}
	}
	for name, mut := range map[string]func(*testing.T, *world, *fakeAdapter){
		"without the key":            func(_ *testing.T, w *world, _ *fakeAdapter) { w.cfg.Loop.Progress.LaneSlots = 0 },
		"incomplete list":            func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.DirectChildren.Complete = false },
		"no list from the adapter":   func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.DirectChildren = nil },
		"a lane starting":            laneState("starting", false),
		"a lane stopping":            laneState("stopping", false),
		"a lane pending":             laneState("pending", false),
		"a lane in an unknown state": laneState("example-new-state", false),
		"a pending interaction":      laneState("idle", true),
		"a Looptender lane with an unknown outcome": func(t *testing.T, w *world, _ *fakeAdapter) {
			laneCaps(t, w, 2, 5, nativelane.Unknown)
		},
		"the day's cap": func(t *testing.T, w *world, _ *fakeAdapter) { laneCaps(t, w, 2, 1, nativelane.Settled) },
		"a Looptender lane at a usage limit": func(t *testing.T, w *world, _ *fakeAdapter) {
			laneCaps(t, w, 2, 5, nativelane.Errored)
			editLanes(t, w, func(l *nativelane.Lane) { l.Route, l.ErrorClass = "example-other", string(decide.ErrRateLimit) })
			if err := state.SaveUsageLimit(w.dir, nil, state.UsageLimit{Target: "example-other", ResetsAt: t0.Add(5 * time.Hour), ObservedAt: t0}); err != nil {
				t.Fatal(err)
			}
		},
		"the device overloaded": func(t *testing.T, _ *world, _ *fakeAdapter) {
			pinAdmission(t, decide.DeferAtOff)
			setHost(t, true, 150)
		},
		"an unreadable record": func(t *testing.T, w *world, _ *fakeAdapter) {
			if err := os.WriteFile(filepath.Join(w.dir, state.LaneIdleName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := noLanesWorld(t)
			ticksUntil(t, w, 0, 55)
			mut(t, w, p)
			res := ticksUntil(t, w, 60, 60)
			if res.Action != "wake" || len(p.sent) != 13 {
				t.Fatalf("the wake was not exercised: %+v, %d sent", res, len(p.sent))
			}
			if strings.Contains(p.sent[12], lanesTag) || !strings.Contains(p.sent[11], lanesTag) || res.LanesLine {
				t.Fatalf("%q after %q", p.sent[12], p.sent[11])
			}
		})
	}
}

func editLanes(t *testing.T, w *world, edit func(*nativelane.Lane)) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(nativelane.Dir(w.dir), "*.json"))
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var f nativelane.File
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	for i := range f.Lanes {
		edit(&f.Lanes[i])
	}
	b, _ = json.Marshal(f)
	if err := os.WriteFile(matches[0], b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLanesLineStaysOffLanesThatCannotBeRead(t *testing.T) {
	for name, mut := range map[string]func(*testing.T, *world, *fakeAdapter){
		"unverified children": func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.ChildrenUnverified = true },
		"a lane request waiting": func(t *testing.T, w *world, _ *fakeAdapter) {
			laneCaps(t, w, 2, 5)
			dir := nativelane.RequestsDir(w.dir)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "docs-next.request.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"an unreadable lane record": func(t *testing.T, w *world, _ *fakeAdapter) {
			laneCaps(t, w, 2, 5)
			matches, _ := filepath.Glob(filepath.Join(nativelane.Dir(w.dir), "*.json"))
			if err := os.WriteFile(matches[0], []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := noLanesWorld(t)
			ticksUntil(t, w, 0, 55)
			mut(t, w, p)
			res := ticksUntil(t, w, 60, 60)
			if res.LanesLine || len(p.sent) != 12 {
				t.Fatalf("%+v, %d sent", res, len(p.sent))
			}
			evs := tickEvents(t, w.dir)
			if last := evs[len(evs)-1]; *last.LanesVerified && *last.LanesWorking == 0 {
				t.Fatalf("counted as verified with none working: %+v", last)
			}
		})
	}
}

func TestLanesLineWithALaneInError(t *testing.T) {
	w, p := noLanesWorld(t)
	ticksUntil(t, w, 0, 55)
	p.obs.DirectChildren.States["thr_example_b"] = decide.ChildState{Execution: "error"}
	p.obs.ErroredChildren = []string{"thr_example_b"}
	ticksUntil(t, w, 60, 60)
	if m := p.sent[len(p.sent)-1]; !strings.Contains(m, lanesTag) || !strings.Contains(m, "[keepgoing:child-errors count=1]") {
		t.Fatalf("%q", m)
	}
}

func TestLanesLineNeverSharesAMessageWithAUsageWarningOrAReply(t *testing.T) {
	w, p := noLanesWorld(t)
	if err := state.SaveUsageWatchSetting(w.dir, &state.UsageWatchSetting{Account: "example-claude-a", Every: "30m", WarnWithin: "12h", SetAt: t0}); err != nil {
		t.Fatal(err)
	}
	u := &usageReads{reset: t0.Add(72 * time.Hour), used: 10}
	for m := 0; m <= 60; m += 5 {
		if m == 60 {
			u.used = 97
		}
		usageTick(t, w, u, t0.Add(time.Duration(m)*time.Minute))
	}
	if m := p.sent[len(p.sent)-1]; !strings.Contains(m, "[keepgoing:usage-burn") || strings.Contains(m, lanesTag) {
		t.Fatalf("usage warning: %q", m)
	}

	w, p = noLanesWorld(t)
	ticksUntil(t, w, 0, 55)
	queueReply(t, w.dir, "Continue with the fictional orchard page.", reply.Binding{Target: state.Primary}, t0.Add(56*time.Minute))
	ticksUntil(t, w, 60, 60)
	if m := p.sent[len(p.sent)-1]; !strings.Contains(m, "fictional orchard page") || strings.Contains(m, lanesTag) {
		t.Fatalf("reply: %q", m)
	}

	w, p = noLanesWorld(t)
	ticksUntil(t, w, 0, 55)
	p.onObserve = func() {
		p.onObserve = nil
		queueReply(t, w.dir, "Then open the fictional orchard page.", reply.Binding{Target: state.Primary}, t0.Add(time.Hour))
	}
	res := ticksUntil(t, w, 60, 60)
	if m := p.sent[len(p.sent)-1]; res.Reason != decide.IdleWakeReason || !strings.Contains(m, "fictional orchard page") || strings.Contains(m, lanesTag) {
		t.Fatalf("a reply left during the check: %s %q", res.Reason, m)
	}
}

func TestLanesLineOnlyOnOrdinaryWakes(t *testing.T) {
	for name, tc := range map[string]struct {
		fallbacks bool
		obs       decide.Observation
		action    string
	}{
		"stall nudge":     {obs: decide.Observation{State: decide.Active}, action: "nudge"},
		"error re-prompt": {obs: decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, action: "reprompt"},
		"refusal":         {obs: decide.Observation{State: decide.Error, ErrorClass: decide.ErrRefused}, action: "reprompt"},
		"handoff brief":   {fallbacks: true, obs: decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(9 * time.Hour)}, action: "handoff"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, true, tc.fallbacks)
			w.cfg.Loop.Progress.LaneSlots = 4
			w.cfg.Loop.Progress.Repositories = []string{"/example/orchard"}
			w.probeOK = map[string]bool{"claude-other": true, "codex-main": true, "same-account": true}
			p := w.primary(workingLanes())
			tick := func(m int) Result {
				o := w.opts(t0.Add(time.Duration(m) * time.Minute))
				o.Fingerprint = func([]string) (string, error) { return "same", nil }
				res, err := Tick(context.Background(), w.cfg, o)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			for m := 0; m <= 55; m += 5 {
				tick(m)
			}
			children := p.obs.DirectChildren
			p.obs = tc.obs
			p.obs.DirectChildren = children
			seen := false
			before := len(p.sent)
			for m := 60; m <= 120 && !seen; m += 5 {
				seen = tick(m).Action == tc.action
			}
			if !seen {
				t.Fatalf("no %s followed", tc.action)
			}
			sent := append([]string{}, p.sent[before:]...)
			for id, a := range w.adapters {
				if id != state.Primary {
					sent = append(sent, a.sent...)
				}
			}
			if len(sent) == 0 || strings.Contains(strings.Join(sent, "\n"), lanesTag) {
				t.Fatalf("%q", sent)
			}
		})
	}
}

func TestLanesLineWaitsUntilAWakeFollowsARefusalCleanly(t *testing.T) {
	w, p := declinedWorld(t, decide.ErrRestricted)
	w.cfg.Loop.Progress.LaneSlots = 4
	children := workingLanes().DirectChildren
	p.obs.DirectChildren = children
	runTick(t, w, t0)
	resume(t, w)
	p.obs = decide.Observation{State: decide.Idle, DirectChildren: children}
	before := len(p.sent)
	ticksUntil(t, w, 5, 180)
	if len(p.sent) == before {
		t.Fatal("no wake followed")
	}
	for _, m := range p.sent[before:] {
		if strings.Contains(m, lanesTag) {
			t.Fatalf("a wake after a restriction carries the line: %q", m)
		}
	}
	p.obs.TurnCompletedAt = t0.Add(181 * time.Minute)
	before = len(p.sent)
	ticksUntil(t, w, 185, 250)
	if len(p.sent) == before || !strings.Contains(p.sent[len(p.sent)-1], lanesTag) {
		t.Fatalf("the line did not return after a turn ended normally: %q", p.sent[before:])
	}
}

func TestLaneIdleRecordFollowsTheChecks(t *testing.T) {
	since := func(t *testing.T, w *world) time.Time {
		t.Helper()
		r, err := state.LoadLaneIdle(w.dir)
		if err != nil {
			t.Fatal(err)
		}
		if r == nil {
			return time.Time{}
		}
		return r.Since
	}
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	for name, tc := range map[string]struct {
		mut  func(*testing.T, *world, *fakeAdapter)
		undo func(*world, *fakeAdapter)
		mid  time.Time
		next int
		then time.Time
	}{
		"an unverified check leaves it": {
			mut:  func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs.ChildrenUnverified = true },
			undo: func(_ *world, p *fakeAdapter) { p.obs.ChildrenUnverified = false },
			mid:  t0, next: 20, then: t0},
		"a working lane clears it": {
			mut:  func(_ *testing.T, _ *world, p *fakeAdapter) { p.obs = workingLanes("thr_example_a") },
			undo: func(_ *world, p *fakeAdapter) { p.obs = workingLanes() },
			next: 20, then: at(20)},
		"a working lane in an incomplete list clears it": {
			mut: func(_ *testing.T, _ *world, p *fakeAdapter) {
				p.obs = workingLanes("thr_example_a")
				p.obs.ChildrenUnverified = true
			},
			undo: func(_ *world, p *fakeAdapter) { p.obs = workingLanes() },
			next: 20, then: at(20)},
		"another session restarts it": {
			mut: func(_ *testing.T, w *world, _ *fakeAdapter) {
				w.cfg.Loop.Agent.BB = &config.BB{Thread: "thr_example_next"}
			},
			undo: func(*world, *fakeAdapter) {},
			mid:  at(15), next: 20, then: at(15)},
		"a gap in checks restarts it": {
			mut: func(*testing.T, *world, *fakeAdapter) {}, undo: func(*world, *fakeAdapter) {},
			mid: t0, next: 90, then: at(90)},
	} {
		t.Run(name, func(t *testing.T) {
			w, p := noLanesWorld(t)
			ticksUntil(t, w, 0, 10)
			if got := since(t, w); !got.Equal(t0) {
				t.Fatalf("set at %v, want the first check", got)
			}
			tc.mut(t, w, p)
			ticksUntil(t, w, 15, 15)
			if got := since(t, w); !got.Equal(tc.mid) {
				t.Fatalf("at 15 minutes: %v, want %v", got, tc.mid)
			}
			tc.undo(w, p)
			ticksUntil(t, w, tc.next, tc.next)
			if got := since(t, w); !got.Equal(tc.then) {
				t.Fatalf("at %d minutes: %v, want %v", tc.next, got, tc.then)
			}
		})
	}
}

func TestUnverifiedChecksDoNotCountTowardTheMinutes(t *testing.T) {
	w, p := noLanesWorld(t)
	p.obs.ChildrenUnverified = true
	ticksUntil(t, w, 0, 25)
	if r, err := state.LoadLaneIdle(w.dir); r != nil || err != nil {
		t.Fatalf("%+v %v", r, err)
	}
	p.obs.ChildrenUnverified = false
	ticksUntil(t, w, 30, 35)
	p.obs.ChildrenUnverified = true
	ticksUntil(t, w, 40, 55)
	p.obs.ChildrenUnverified = false
	ticksUntil(t, w, 60, 60)
	if r, err := state.LoadLaneIdle(w.dir); err != nil || r == nil || !r.Since.Equal(t0.Add(time.Hour)) {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestAnUnreadableLaneIdleRecordIsLeftAsItIs(t *testing.T) {
	w, _ := noLanesWorld(t)
	path := filepath.Join(w.dir, state.LaneIdleName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runTick(t, w, t0)
	if b, _ := os.ReadFile(path); string(b) != "{" || !strings.Contains(strings.Join(res.Warnings, "\n"), state.LaneIdleName) {
		t.Fatalf("%s %+v", b, res.Warnings)
	}
}

func TestALooptenderLaneSinceTheRunBeganRestartsIt(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	for name, edit := range map[string]func(*nativelane.Lane){
		"started since":  func(l *nativelane.Lane) { l.SpawnedAt, l.SettledAt = at(12), nil },
		"finished since": func(l *nativelane.Lane) { end := at(12); l.SettledAt = &end },
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := noLanesWorld(t)
			ticksUntil(t, w, 0, 10)
			laneCaps(t, w, 2, 5, nativelane.Errored)
			editLanes(t, w, edit)
			ticksUntil(t, w, 15, 25)
			if r, err := state.LoadLaneIdle(w.dir); err != nil || r == nil || !r.Since.Equal(at(15)) {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
}

func TestLaneCountsAreRecordedAtEveryCheck(t *testing.T) {
	w, p := noLanesWorld(t)
	w.cfg.Loop.Progress.LaneSlots = 0
	p.obs = workingLanes("thr_example_a", "thr_example_b")
	runTick(t, w, t0)
	p.obs.DirectChildren.Complete = false
	runTick(t, w, t0.Add(5*time.Minute))
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0.Add(10*time.Minute))
	var got []string
	for _, ev := range tickEvents(t, w.dir) {
		n := "unread"
		if ev.LanesWorking != nil {
			n = fmt.Sprint(*ev.LanesWorking)
		}
		got = append(got, fmt.Sprintf("%s/%t", n, *ev.LanesVerified))
	}
	if want := "2/true 2/false unread/false"; strings.Join(got, " ") != want {
		t.Fatalf("%v, want %s", got, want)
	}
}

func TestAWakeThatFailedIsNotMarkedAsCarryingTheLine(t *testing.T) {
	w, p := noLanesWorld(t)
	ticksUntil(t, w, 0, 55)
	p.sendErr = errors.New("connection lost after the request was written")
	if _, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Hour))); err == nil {
		t.Fatal("the send did not fail")
	}
	evs := tickEvents(t, w.dir)
	if !strings.Contains(p.sent[len(p.sent)-1], lanesTag) || evs[len(evs)-1].LanesLine {
		t.Fatalf("%+v", evs[len(evs)-1])
	}
}
