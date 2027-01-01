package main

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/timing"
)

type timingWould struct {
	Action   string     `json:"action"`
	To       string     `json:"to,omitempty"`
	Rule     string     `json:"rule"`
	Reason   string     `json:"reason"`
	Window   string     `json:"window,omitempty"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Text     string     `json:"text"`
}

func timingWouldOf(cfg *config.Config, st state.File, ctl control.File, reg *health.Registry, now time.Time) *timingWould {
	if st.ReapplyRoute || st.Timing != nil && st.Timing.Pending != nil {
		return nil
	}
	left := timing.LeftConfiguration(cfg.Loop, st)
	if (!cfg.Loop.TimingActive() && !left) || cfg.RouteList.Unreadable || cfg.TimingStepsUnavailable != "" {
		return nil
	}
	in := timing.FromRecords(cfg, st, reg, now)
	in.Resting = supervise.RestingSteps(cfg, st, now)
	if left {
		in.Timing.Steps = []string{timing.First}
	}
	in.TurnEnded = true
	in.ModelSwitch = state.ModelSwitchClaims(cfg.Loop.StateDir, in.Current)
	in.Held = !ctl.Enabled || ctl.Paused || ctl.Stop || ctl.AwaitingUser || ctl.Completed
	in.RefusalOrUnknown = true
	if c := st.LastCheck; c != nil {
		in.Held = in.Held || c.AwaitingInput
		switch decide.State(c.ObservedState) {
		case decide.Idle, decide.Active:
			in.RefusalOrUnknown = false
		case decide.Error:
			in.InError = true
		case decide.Pending, decide.Stopping:
			in.RefusalOrUnknown, in.TurnEnded = false, false
		}
	}
	if left && !in.Held && !in.RefusalOrUnknown && !in.InError && in.TurnEnded {
		return &timingWould{Action: timing.Back, To: timing.First, Rule: timing.RuleGate, Reason: "left_configuration",
			Text: "timing at the next turn boundary: " + timing.LeftText(cfg.Loop, st.Target())}
	}
	if at := timing.RetargetReset(in); at != nil {
		in.Retarget.ResetsAt = at
	}
	d := timing.Decide(in)
	return &timingWould{Action: d.Action, To: d.To, Rule: d.Rule, Reason: d.Reason, Window: d.Window, ResetsAt: d.ResetsAt,
		Text: "timing at the next turn boundary: " + d.Text(usageSpan)}
}

func timingResetAfter(cfg *config.Config, now time.Time) *time.Time {
	if cfg.Loop.Timing == nil {
		return nil
	}
	reg, err := health.Load(cfg.Loop.StateDir)
	if err != nil {
		return nil
	}
	first := cfg.Loop.PrimaryCandidate()
	e := reg.Candidates[first.ID]
	if e == nil || !e.Usage.For(probe.UsageIdentity(first)) {
		return nil
	}
	for _, key := range cfg.Loop.Timing.Windows {
		for _, w := range e.Usage.Windows {
			if w.Key == key && w.ResetsAt != nil && w.ResetsAt.After(now) {
				at := w.ResetsAt.UTC()
				return &at
			}
		}
	}
	return nil
}

func timingRecordLines(st state.File, now time.Time) []string {
	var out []string
	if st.ReapplyRoute {
		out = append(out, fmt.Sprintf("route: the loop is on %s because its route left the configuration; the next check that acts sets the thread's model and effort to %s's", st.Target(), st.Target()))
	}
	tr := st.Timing
	if tr == nil {
		return out
	}
	if m := tr.LastMove; m != nil {
		verb := map[string]string{"up": "stepped up", "down": "stepped down", "back": "returned"}[m.Action]
		if verb == "" {
			verb = "moved"
		}
		line := fmt.Sprintf("timing last moved %s: %s from %s to %s", usageAge(int64(now.Sub(m.At)/time.Second)), verb, m.From, m.To)
		if m.Window != "" && !m.ResetsAt.IsZero() {
			when := "resets " + m.ResetsAt.UTC().Format("2006-01-02 15:04Z")
			if !m.ResetsAt.After(now) {
				when = "has reset since (" + m.ResetsAt.UTC().Format("2006-01-02 15:04Z") + ")"
			}
			line += fmt.Sprintf(" for the %s window, which %s", m.Window, when)
		}
		out = append(out, line)
	}
	if g := tr.GaveUp; g != nil && g.ResetsAt.After(now) {
		out = append(out, fmt.Sprintf("timing: gave up stepping up to %s for this %s window after repeated failures; it tries again once the window resets, %s", g.To, g.Window, g.ResetsAt.UTC().Format("2006-01-02 15:04Z")))
	}
	switch {
	case tr.Capped:
	case tr.Failures > 0:
		out = append(out, fmt.Sprintf("timing: could not move to %s %d times; it tries again at each turn boundary", tr.FailedTo, tr.Failures))
	}
	if p := tr.Pending; p != nil {
		out = append(out, fmt.Sprintf("timing: a step from %s to %s was recorded and not settled; the next eligible check sets the thread to %s, the route on record; wake waits for successful repair", p.From, p.To, st.Target()))
	}
	return out
}
