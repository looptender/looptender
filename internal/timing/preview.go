package timing

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
)

// PreviewInput is what a preview reads: the timing settings to preview, the
// probe TTL, the first route's recorded readings and the period to replay.
type PreviewInput struct {
	Timing   config.Timing
	ProbeTTL time.Duration
	// History is the recorded readings of the first route's account.
	History *allowance.History
	// Since and Now bound the period replayed.
	Since, Now time.Time
	// Every is how often a check runs. The replay decides at every recorded
	// reading, at the reset a step was for, and at least this often between.
	Every time.Duration
}

// Reasons a whole preview cannot say anything. These are stable.
const (
	PreviewNoSteps         = "no_steps"
	PreviewCeilingNotAStep = "ceiling_not_a_step"
	PreviewNoWindows       = "no_windows"
	PreviewNoReading       = "no_reading"
)

// Reasons a window is not known for part of the period. These are stable.
const (
	// GapNotKept: the window's readings start after the period does. Earlier
	// ones were dropped when it reset, or were never taken.
	GapNotKept = "not_kept"
	// GapOldestDropped: the window holds as many readings as are kept, so
	// older ones of the same instance may have been dropped. Until its newest
	// reading, a check had more readings to project from than are kept.
	GapOldestDropped = "oldest_dropped"
	// GapBeforeFirst: the period starts before the first kept reading of any
	// named window. A window's readings are dropped when it resets, so only
	// each window's current instance can be replayed. Window is empty.
	GapBeforeFirst = "before_first"
)

// MinPreviewEvery bounds how often the replay decides, whatever the check
// interval, so a very short interval cannot make a preview slow.
const MinPreviewEvery = time.Minute

// PreviewMove is one move timing would have made.
type PreviewMove struct {
	At       time.Time
	From     string
	Decision Decision
	// Until is when the loop would have left the step; nil when it would
	// still be on it at the end of the period.
	Until *time.Time
	// Unknown names the named windows with no reading kept for At: they
	// might have changed this move.
	Unknown []string
}

// PreviewGap is a named window whose readings do not cover the period.
type PreviewGap struct {
	Window string    `json:"window,omitempty"` // empty for GapBeforeFirst
	Reason string    `json:"reason"`
	Until  time.Time `json:"until"` // its first kept reading
	// Newest is the window's newest kept reading, for GapOldestDropped.
	Newest *time.Time `json:"newest,omitempty"`
}

// PreviewResult is what timing would have done over the period.
type PreviewResult struct {
	// CantTell says why the preview cannot say anything; empty when it ran.
	CantTell string
	// From and To are the period replayed: from the later of Since and the
	// first kept reading of a named window, to Now.
	From, To time.Time
	Moves    []PreviewMove
	Gaps     []PreviewGap
	// Last is the decision at To, and End the route the loop would be on.
	Last Decision
	End  string
}

// Preview replays timing over the recorded readings, as if it had been on
// with these settings: the loop starts the period on its first route, every
// check ends a turn normally, nothing holds it and no other rule moves it.
// Each decision is Decide's at a check, on the reading and history recorded
// before it: a reading is stamped while the check that takes it runs, so the
// next check is the first to act on it. It is pure: it probes nothing and
// writes nothing.
func Preview(in PreviewInput) PreviewResult {
	t := in.Timing
	out := PreviewResult{To: in.Now, End: First}
	switch {
	case len(t.Steps) == 0:
		out.CantTell = PreviewNoSteps
		return out
	case t.StepIndex(t.Ceiling) < 0:
		out.CantTell = PreviewCeilingNotAStep
		return out
	case len(t.Windows) == 0:
		out.CantTell = PreviewNoWindows
		return out
	}
	var first time.Time
	for _, key := range t.Windows {
		s := in.History.Find(key)
		if s == nil || len(s.Samples) == 0 || s.Samples[0].At.After(in.Now) {
			continue
		}
		if at := s.Samples[0].At; first.IsZero() || at.Before(first) {
			first = at
		}
	}
	if first.IsZero() {
		out.CantTell = PreviewNoReading
		return out
	}
	out.From = in.Since
	if first.After(out.From) {
		out.From = first
		out.Gaps = append(out.Gaps, PreviewGap{Reason: GapBeforeFirst, Until: first})
	}
	for _, key := range t.Windows {
		s := in.History.Find(key)
		if s == nil || len(s.Samples) == 0 {
			continue
		}
		if s.Samples[0].At.After(out.From) {
			out.Gaps = append(out.Gaps, PreviewGap{Window: key, Reason: GapNotKept, Until: s.Samples[0].At})
		}
		// A full window may have dropped older readings even when its first
		// kept one starts after the period does.
		if len(s.Samples) >= allowance.MaxSamples {
			newest := s.Samples[len(s.Samples)-1].At
			out.Gaps = append(out.Gaps, PreviewGap{Window: key, Reason: GapOldestDropped, Until: s.Samples[0].At, Newest: &newest})
		}
	}
	every := in.Every
	switch {
	case every <= 0:
		every = 5 * time.Minute
	case every < MinPreviewEvery:
		every = MinPreviewEvery
	}
	cur := First
	var last, lastUp *Move
	at := out.From
	for {
		dec := Decide(previewInputAt(in, at, cur, last, lastUp))
		out.Last = dec
		if dec.Action != Stay {
			m := Move{At: at, From: cur, To: dec.To, Action: dec.Action, Window: dec.Window}
			if dec.ResetsAt != nil {
				m.ResetsAt = dec.ResetsAt.UTC()
			}
			if n := len(out.Moves); n > 0 {
				until := at
				out.Moves[n-1].Until = &until
			}
			out.Moves = append(out.Moves, PreviewMove{At: at, From: cur, Decision: dec, Unknown: out.unknownAt(at)})
			cur, last = dec.To, &m
			if m.Action == Up {
				lastUp = &m
			}
		}
		if !at.Before(in.Now) {
			break
		}
		next := at.Add(every)
		if last != nil && cur != First && last.ResetsAt.After(at) && last.ResetsAt.Before(next) {
			next = last.ResetsAt
		}
		if next.After(in.Now) {
			next = in.Now
		}
		at = next
	}
	out.End = cur
	return out
}

// unknownAt names the windows whose readings at at are not all kept: none
// kept yet, or fewer than a check then had.
func (p PreviewResult) unknownAt(at time.Time) []string {
	var out []string
	for _, g := range p.Gaps {
		if g.Reason == GapNotKept && at.Before(g.Until) || g.Reason == GapOldestDropped && g.Newest != nil && !at.After(*g.Newest) {
			out = append(out, g.Window)
		}
	}
	return out
}

// previewInputAt is the input a check at at would have built, had timing
// been on: the reading and history recorded before it, and the moves made.
func previewInputAt(in PreviewInput, at time.Time, cur string, last, lastUp *Move) Input {
	usage, hist := recordsAt(in.History, at.Add(-time.Nanosecond))
	return Input{Now: at, Timing: in.Timing, ProbeTTL: in.ProbeTTL, Current: cur, LastMove: last, LastStepUp: lastUp,
		Usage: usage, History: hist, TurnEnded: true}
}

// recordsAt is the latest reading and the history as recorded at at: the
// windows read at the newest reading time at or before at, and every kept
// reading taken by then.
func recordsAt(h *allowance.History, at time.Time) (*probe.Usage, *allowance.History) {
	if h == nil {
		return nil, &allowance.History{}
	}
	hist := &allowance.History{Identity: h.Identity}
	var newest time.Time
	for _, s := range h.Windows {
		kept := allowance.Series{Key: s.Key, ResetsAt: s.ResetsAt}
		for _, x := range s.Samples {
			if !x.At.After(at) {
				kept.Samples = append(kept.Samples, x)
				if x.At.After(newest) {
					newest = x.At
				}
			}
		}
		if len(kept.Samples) > 0 {
			hist.Windows = append(hist.Windows, kept)
		}
	}
	if newest.IsZero() {
		return nil, hist
	}
	u := &probe.Usage{At: newest, Identity: h.Identity}
	for _, s := range hist.Windows {
		if x := s.Samples[len(s.Samples)-1]; x.At.Equal(newest) {
			resets := s.ResetsAt
			u.Windows = append(u.Windows, probe.UsageWindow{Key: s.Key, Used: x.Used, ResetsAt: &resets})
		}
	}
	return u, hist
}

// previewWhy says why a whole preview cannot say anything.
var previewWhy = map[string]string{
	PreviewNoSteps:         "no steps are listed in loop.timing.steps, so there is nothing to step between",
	PreviewCeilingNotAStep: "loop.timing.ceiling is not one of loop.timing.steps",
	PreviewNoWindows:       "no windows are named in loop.timing.windows",
	PreviewNoReading:       "no reading of a named window of the first route's account is recorded",
}

// Lines is the preview in words, with times as when gives them and lengths
// of time as duration gives them.
func (p PreviewResult) Lines(when func(time.Time) string, duration func(time.Duration) string) []string {
	if p.CantTell != "" {
		return []string{"timing preview: can't tell: " + previewWhy[p.CantTell]}
	}
	out := []string{fmt.Sprintf("timing preview, from the recorded readings only, as if timing had been on from %s to %s on the first route:", when(p.From), when(p.To))}
	for _, g := range p.Gaps {
		switch g.Reason {
		case GapBeforeFirst:
			out = append(out, fmt.Sprintf("  can't tell before %s: no earlier reading is kept; a window's readings are dropped when it resets, so only each window's current instance can be replayed", when(g.Until)))
		case GapNotKept:
			out = append(out, fmt.Sprintf("  can't tell for %s before %s: no earlier reading of it is kept", g.Window, when(g.Until)))
		case GapOldestDropped:
			out = append(out, fmt.Sprintf("  %s keeps only its newest %d readings, from %s; until its newest reading a check had more to project from, so moves until then may differ", g.Window, allowance.MaxSamples, when(g.Until)))
		}
	}
	if len(p.Moves) == 0 {
		return append(out, "  it would not have moved; now: "+p.Last.Text(duration))
	}
	for _, m := range p.Moves {
		line := fmt.Sprintf("  %s: %s", when(m.At), m.Decision.Text(duration))
		switch {
		case m.Decision.Action == Back:
		case m.Until != nil:
			line += fmt.Sprintf("; for %s", duration(m.Until.Sub(m.At)))
		default:
			line += "; still on it now"
		}
		if len(m.Unknown) > 0 {
			line += fmt.Sprintf(" (can't tell whether %s would have changed this: not all its readings from then are kept)", strings.Join(m.Unknown, ", "))
		}
		out = append(out, line)
	}
	return out
}
