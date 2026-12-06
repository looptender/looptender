package supervise

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func returnPolicy() config.SwitchBack {
	d := func(v time.Duration) config.Duration { return config.Duration{Duration: v} }
	return config.SwitchBack{Enabled: true, MinAfter: d(time.Hour), RetryEvery: d(30 * time.Minute), RetryMax: d(4 * time.Hour), MinOnRoute: d(30 * time.Minute), MaxProbesPerDay: 12}
}

func probeCount(probes []string, what string) int {
	n := 0
	for _, p := range probes {
		if p == what {
			n++
		}
	}
	return n
}

// The loop lands on its third route; the second becomes available before
// the primary's reset, so the loop returns to the second, and later to the
// primary, each at a turn boundary.
func TestReturnToTheMostPreferredAvailableRoute(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.cfg.Loop.Probe = config.Probe{Kind: "command", Command: []string{"x"}}
	obs := limited
	obs.ResetsAt = t0.Add(5 * time.Hour)
	p := w.primary(obs)
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"codex-main": true}
	if res := runTick(t, w, t0); res.Target != "codex-main" {
		t.Fatalf("setup handoff: %+v", res)
	}
	w.adapters["codex-main"].obs = decide.Observation{State: decide.Idle}

	// Within min_on_route nothing above is probed.
	before := probeCount(w.probes, "claude-other:exact")
	if res := runTick(t, w, t0.Add(20*time.Minute)); res.Target != "codex-main" || res.Action == "switch_back" {
		t.Fatalf("min_on_route: %+v", res)
	}
	if probeCount(w.probes, "claude-other:exact") != before {
		t.Fatalf("probed within min_on_route: %v", w.probes)
	}

	// claude-other recovers while the primary's reset is hours away.
	w.probeOK["claude-other"] = true
	var res Result
	for at := t0.Add(time.Hour); at.Before(t0.Add(2 * time.Hour)); at = at.Add(5 * time.Minute) {
		if res = runTick(t, w, at); res.Action == "switch_back" {
			break
		}
	}
	if res.Action != "switch_back" || res.Target != "claude-other" || res.Handoff == nil || res.Handoff.To != "claude-other" {
		t.Fatalf("return to the second route: %+v", res)
	}
	if n := probeCount(w.probes, "primary:exact"); n != 0 {
		t.Fatalf("primary probed %d times before its reported reset", n)
	}
	co := w.adapters["claude-other"]
	if len(co.sent) != 1 || !strings.Contains(co.sent[0], "prefers you") || strings.Contains(co.sent[0], "primary agent") {
		t.Fatalf("brief to the second route = %v", co.sent)
	}
	st, _ := state.Load(w.dir)
	if st.Target() != "claude-other" || st.TargetSetBy != state.SetBySwitchBack || st.PrimaryResetsAt.IsZero() {
		t.Fatalf("state after the first return: %+v", st)
	}
	if _, ok := st.Returns["claude-other"]; ok || st.Returns[state.Primary].LeftAt.IsZero() {
		t.Fatalf("return records: %+v", st.Returns)
	}

	// The primary resets just after that return: min_on_route keeps the
	// loop on claude-other for 30 minutes, and a turn is never interrupted.
	returned := res.At
	st.PrimaryResetsAt = returned.Add(5 * time.Minute)
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	w.probeOK[state.Primary] = true
	p.obs = decide.Observation{State: decide.Idle}
	if res := runTick(t, w, returned.Add(20*time.Minute)); res.Action == "switch_back" || res.Target != "claude-other" {
		t.Fatalf("within min_on_route: %+v", res)
	}
	co.obs = decide.Observation{State: decide.Active}
	if res := runTick(t, w, returned.Add(30*time.Minute)); res.Action == "switch_back" || res.Target != "claude-other" {
		t.Fatalf("mid-turn: %+v", res)
	}
	co.obs = decide.Observation{State: decide.Idle}
	if res := runTick(t, w, returned.Add(35*time.Minute)); res.Action != "switch_back" || res.Target != state.Primary {
		t.Fatalf("return to the primary: %+v", res)
	}
	if len(p.sent) != 1 || !strings.Contains(p.sent[0], "primary agent") {
		t.Fatalf("primary brief = %v", p.sent)
	}
	st, _ = state.Load(w.dir)
	if st.Returns != nil || !st.PrimaryResetsAt.IsZero() {
		t.Fatalf("records after the return to the primary: %+v", st.Returns)
	}
}

func allExactProbes(probes []string) int {
	n := 0
	for _, p := range probes {
		if strings.HasSuffix(p, ":exact") {
			n++
		}
	}
	return n
}

// Routes that keep failing are probed on a growing interval, and never more
// than the daily cap across routes.
func TestReturnProbesBackOffAndStopAtTheDailyCap(t *testing.T) {
	w, _, _ := switchBackWorld(t)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.cfg.Loop.SwitchBack.MaxProbesPerDay = 3
	setup := allExactProbes(w.probes)
	var primaryAt []time.Time
	for now := t0.Add(2 * time.Hour); now.Before(t0.Add(25 * time.Hour)); now = now.Add(10 * time.Minute) {
		n := probeCount(w.probes, "primary:exact")
		res := runTick(t, w, now)
		if probeCount(w.probes, "primary:exact") > n {
			primaryAt = append(primaryAt, now)
		}
		if res.Target != "claude-other" {
			t.Fatalf("%v: %+v", now, res)
		}
	}
	if n := allExactProbes(w.probes) - setup; n != 3 {
		t.Fatalf("%d return probes in a day, want the cap of 3: %v", n, w.probes)
	}
	if len(primaryAt) < 2 || primaryAt[1].Sub(primaryAt[0]) < 30*time.Minute {
		t.Fatalf("primary probes at %v: want at least two, spaced by retry_every", primaryAt)
	}
	// A day after the first probe the cap has room again.
	n := allExactProbes(w.probes)
	runTick(t, w, primaryAt[0].Add(24*time.Hour+time.Minute))
	if allExactProbes(w.probes) != n+1 {
		t.Fatalf("no probe after the cap's day passed: %v", w.probes)
	}
}

// With no cap a day of failures is still bounded by the backoff alone.
func TestReturnProbesBackOffWithoutACap(t *testing.T) {
	w, _, _ := switchBackWorld(t)
	w.cfg.Loop.SwitchBack = returnPolicy()
	w.cfg.Loop.SwitchBack.MaxProbesPerDay = 1000
	var at []time.Time
	for now := t0.Add(2 * time.Hour); now.Before(t0.Add(26 * time.Hour)); now = now.Add(10 * time.Minute) {
		n := probeCount(w.probes, "primary:exact")
		runTick(t, w, now)
		if probeCount(w.probes, "primary:exact") > n {
			at = append(at, now)
		}
	}
	if len(at) < 5 || len(at) > 10 {
		t.Fatalf("%d primary probes in a day: %v", len(at), at)
	}
	for i := 2; i < len(at); i++ {
		if at[i].Sub(at[i-1]) < at[i-1].Sub(at[i-2]) && at[i].Sub(at[i-1]) < 4*time.Hour {
			t.Fatalf("interval shrank: %v", at)
		}
	}
}

// Early: a limit lifted before its reported reset is noticed; without it the
// reset is waited for, as before.
func TestEarlyReturnProbeBeforeTheReportedReset(t *testing.T) {
	for _, early := range []bool{false, true} {
		w, p, _ := switchBackWorld(t)
		w.cfg.Loop.SwitchBack = returnPolicy()
		w.cfg.Loop.SwitchBack.Early = early
		w.probeOK[state.Primary] = true
		p.obs = decide.Observation{State: decide.Idle}
		res := runTick(t, w, t0.Add(time.Hour))
		if moved := res.Action == "switch_back" && res.Target == state.Primary; moved != early {
			t.Errorf("early=%v: %+v", early, res)
		}
	}
}
