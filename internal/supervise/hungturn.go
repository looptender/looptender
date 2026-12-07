package supervise

import (
	"errors"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const hungTurnEvent = "hung_turn"

func (t *tick) hungTurn(obs decide.Observation, progressed bool, in decide.Input) bool {
	stall := t.loop.Progress.StallAfter.Duration
	w := t.st.HungTurn
	keep := func(w *state.HungTurn) {
		if !t.opts.DryRun {
			t.st.HungTurn = w
		}
	}
	if !in.InWindow || (obs.State == decide.Active && obs.TurnUnknown) {
		return false
	}
	if len(t.loop.Progress.Repositories) == 0 || obs.State != decide.Active || obs.Turn == nil || progressed {
		keep(nil)
		return false
	}
	last := obs.Turn.LastActivityAt
	if last.IsZero() {
		return false
	}
	if w != nil && w.Turn != obs.Turn.ID {
		w = nil
	}
	signs := !obs.Turn.ToolsRunning && obs.Queued == 0 && obs.Background == 0 && obs.ActiveChildren == 0 && !obs.ChildrenUnverified &&
		!obs.AwaitingInput && !obs.Retrying && !obs.RetryUnverified
	if w == nil && signs && stallRuleActs(in) {
		t.networkDown()
	}
	var outageAt time.Time
	switch {
	case t.networkGated:
		outageAt = t.st.NetworkDownSince
		if outageAt.IsZero() {
			outageAt = t.now
		}
	case t.missedTime() > 0:
		if outageAt = t.now.Add(-t.usualInterval()); outageAt.Before(t.st.CheckedAt) {
			outageAt = t.st.CheckedAt
		}
	}
	if w == nil {
		if outageAt.IsZero() || !last.Before(outageAt) {
			return false
		}
		w = &state.HungTurn{Turn: obs.Turn.ID, OutageAt: outageAt}
	} else {
		copy := *w
		w = &copy
		if !outageAt.IsZero() && last.Before(outageAt) {
			w.Since = time.Time{}
		}
	}
	if t.networkGated {
		keep(w)
		return false
	}
	if !last.Before(w.OutageAt) {
		keep(nil)
		return false
	}
	if !signs || in.UnchangedFor < stall || t.now.Sub(last) < stall {
		w.Since = time.Time{}
		keep(w)
		return false
	}
	if w.Since.IsZero() {
		w.Since = t.now
		if !w.Reported && (t.opts.DryRun || t.reserveReport(hungTurnEvent)) {
			w.Reported = true
			ask := "no time is set, because the stall rule would not hold it within a year"
			after := in
			if d := decide.Decide(withoutWatch(in)); d.Action == decide.Nudge {
				after.Nudges, after.SinceWake = in.Nudges+1, 0
			}
			askAt := decide.StallHoldAt(after, t.now)
			if !askAt.IsZero() {
				ask = "it asks a person at about " + askAt.UTC().Format(time.RFC3339) + " if the turn is still silent, when the stall rule would hold it"
			}
			data := map[string]any{"target": t.res.Target, "silentSince": last, "outageAt": w.OutageAt}
			if !askAt.IsZero() {
				data["askAt"] = askAt
			}
			t.report(hungTurnEvent, fmt.Sprintf("%s: the turn on %s has logged nothing since %s, before an outage or the computer sleeping, and may be hung. %s; %s.",
				t.loop.Name, t.res.Target, last.UTC().Format(time.RFC3339), hungTurnPlan(t.loop.Progress.StopHungTurn), ask), data)
		}
	}
	keep(w)
	return true
}

func hungTurnPlan(stop bool) string {
	if stop {
		return "keepgoing holds back the nudges the stall rule would send it, and stops it once in place of the first one (progress.stop_hung_turn)"
	}
	return "keepgoing holds back the nudges the stall rule would send it, and has not stopped it"
}

func withoutWatch(in decide.Input) decide.Input {
	in.HungTurn = false
	return in
}

func stallRuleActs(in decide.Input) bool {
	d := decide.Decide(withoutWatch(in))
	return d.Action == decide.Nudge || d.StallHold
}

func (t *tick) hungStop(obs decide.Observation, hung bool) decide.HungStop {
	if !t.loop.Progress.StopHungTurn || !hung || obs.Turn == nil || obs.Turn.ID == "" {
		return decide.HungStopOff
	}
	rec, err := state.LoadHungStop(t.loop.StateDir)
	if err != nil {
		t.warn("the record of a stopped hung turn cannot be read, so the turn is not stopped: %v", err)
		return decide.HungStopMade
	}
	if rec != nil && rec.Turn == obs.Turn.ID {
		return decide.HungStopMade
	}
	return decide.HungStopDue
}

func (t *tick) stopHungTurn(a adapter.Adapter) {
	obs := t.decisionInput.Obs
	if a == nil || obs.Turn == nil || obs.Turn.ID == "" {
		return
	}
	if err := state.SaveHungStop(t.loop.StateDir, obs.Turn.ID, t.now); err != nil {
		t.warn("the stop of a hung turn could not be recorded before it was made, so it was not made: %v", err)
		return
	}
	err := a.Stop(t.ctx)
	var unsupported adapter.ErrUnsupported
	switch {
	case errors.As(err, &unsupported):
		t.warn("%s adapter cannot stop a running turn; the hung turn is waited on as before", a.Name())
	case err != nil:
		t.warn("the stop of a hung turn on %s failed, and is not made again: %v", t.res.Target, err)
	default:
		if t.reserveReport(hungTurnEvent) {
			t.report(hungTurnEvent, fmt.Sprintf("%s: keepgoing stopped the turn on %s once, after it stayed silent since before an outage or the computer sleeping. The ordinary rules recover it when it has ended; it is not stopped again.",
				t.loop.Name, t.res.Target), map[string]any{"target": t.res.Target, "stopped": true})
		}
	}
}
