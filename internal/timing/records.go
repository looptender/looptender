package timing

import (
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func FromRecords(cfg *config.Config, st state.File, reg *health.Registry, now time.Time) Input {
	l := cfg.Loop
	in := Input{Now: now, Current: st.Target(), History: &allowance.History{}}
	if l.Timing != nil {
		in.Timing = *l.Timing
	}
	if fb := cfg.FallbackSet; fb != nil {
		in.ProbeTTL = fb.Probe.TTL.Duration
	}
	if in.Current != First {
		switch st.TargetSetBy {
		case state.SetByHandoff, state.SetByNewThread:
			in.MovedByFailover = true
		case "":
			in.MovedByFailover = !st.LastHandoffAt.IsZero()
			if !in.MovedByFailover {
				in.Retarget = &Retarget{At: now}
			}
		}
	}
	move := func(m *state.TimingMove) *Move {
		if m == nil {
			return nil
		}
		return &Move{At: m.At, From: m.From, To: m.To, Action: m.Action, Window: m.Window, ResetsAt: m.ResetsAt}
	}
	if tr := st.Timing; tr != nil {
		in.LastMove, in.LastStepUp = move(tr.LastMove), move(tr.LastUp)
		if r := tr.Retarget; r != nil {
			in.Retarget = &Retarget{At: r.At, ResetsAt: r.ResetsAt}
		}
		in.GaveUp = move(tr.GaveUp)
	}
	if in.Retarget == nil && in.Current != First && st.TargetSetBy == state.SetByRetarget {
		in.Retarget = &Retarget{At: now}
	}
	if reg != nil {
		first := l.PrimaryCandidate()
		id := probe.UsageIdentity(first)
		if e := reg.Candidates[first.ID]; e != nil && e.Usage.For(id) {
			in.Usage = e.Usage
			if e.UsageHistory.For(id) {
				in.History = e.UsageHistory
			}
		}
	}
	return in
}

func RetargetReset(in Input) *time.Time {
	r := in.Retarget
	if r == nil || r.ResetsAt != nil || in.Usage == nil || in.Usage.At.Before(r.At) {
		return nil
	}
	for _, key := range in.Timing.Windows {
		if w := in.window(key); w != nil && w.ResetsAt != nil && w.ResetsAt.After(r.At) {
			at := w.ResetsAt.UTC()
			return &at
		}
	}
	return nil
}

func LeftConfiguration(l config.Loop, st state.File) bool {
	target := st.Target()
	return st.TargetSetBy == state.SetByTiming && target != First && (!l.TimingActive() || l.Timing.StepIndex(target) < 0)
}

func LeftText(l config.Loop, from string) string {
	if l.TimingOwnerOff() {
		return fmt.Sprintf("return to %s: timing is off on this device by the owner's switch", First)
	}
	return fmt.Sprintf("return to %s: %s is no longer a timing step", First, from)
}
