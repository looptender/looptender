package timing

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
)

type PreviewInput struct {
	Timing     config.Timing
	ProbeTTL   time.Duration
	History    *allowance.History
	Since, Now time.Time
	Every      time.Duration
}

const (
	PreviewNoSteps         = "no_steps"
	PreviewCeilingNotAStep = "ceiling_not_a_step"
	PreviewNoWindows       = "no_windows"
	PreviewNoReading       = "no_reading"
)

const (
	GapNotKept       = "not_kept"
	GapOldestDropped = "oldest_dropped"
	GapBeforeFirst   = "before_first"
)

const MinPreviewEvery = time.Minute

type PreviewMove struct {
	At       time.Time
	From     string
	Decision Decision
	Until    *time.Time
	Unknown  []string
}

type PreviewGap struct {
	Window string     `json:"window,omitempty"`
	Reason string     `json:"reason"`
	Until  time.Time  `json:"until"`
	Newest *time.Time `json:"newest,omitempty"`
}

type PreviewResult struct {
	CantTell string
	From, To time.Time
	Moves    []PreviewMove
	Gaps     []PreviewGap
	Last     Decision
	End      string
}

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

func (p PreviewResult) unknownAt(at time.Time) []string {
	var out []string
	for _, g := range p.Gaps {
		if g.Reason == GapNotKept && at.Before(g.Until) || g.Reason == GapOldestDropped && g.Newest != nil && !at.After(*g.Newest) {
			out = append(out, g.Window)
		}
	}
	return out
}

func previewInputAt(in PreviewInput, at time.Time, cur string, last, lastUp *Move) Input {
	usage, hist := recordsAt(in.History, at.Add(-time.Nanosecond))
	return Input{Now: at, Timing: in.Timing, ProbeTTL: in.ProbeTTL, Current: cur, LastMove: last, LastStepUp: lastUp,
		Usage: usage, History: hist, TurnEnded: true}
}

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

var previewWhy = map[string]string{
	PreviewNoSteps:         "no steps are listed in loop.timing.steps, so there is nothing to step between",
	PreviewCeilingNotAStep: "loop.timing.ceiling is not one of loop.timing.steps",
	PreviewNoWindows:       "no windows are named in loop.timing.windows",
	PreviewNoReading:       "no reading of a named window of the first route's account is recorded",
}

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
