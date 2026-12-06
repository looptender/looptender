package contextwindow

import (
	"fmt"
	"time"
)

// The handoff proposal says, from the latest recorded reading only, whether
// the active target's conversation has reached the loop's
// propose_handoff_at_tokens threshold. Like Decide it is a pure function.
// It is shown in status and nowhere else: no decision, send, allowance or
// hold reads it, and nothing starts a conversation, transfers ownership,
// sets or clears a hold or spends a send because of it.
//
// A proposal is made once per crossing. The first sound reading at or
// above the threshold records a Crossing; later readings above it return
// AlreadyProposed with that Crossing. A reading at or below RearmShare of
// the threshold clears it, so the next reading at or above proposes again.
// The caller keeps the Crossing on the target's context record, which a
// target change replaces, so a new target starts with none.

// RearmShare is the share of the threshold a reading must fall to, or
// below, before a later crossing proposes again: 10% under it.
const RearmShare = 0.9

// Rules of the proposal, in the order they are tried. These names are
// stable.
const (
	ProposeRuleConfiguration = "configuration" // no threshold is set
	ProposeRuleReading       = "reading"       // the reading must be there, sound and not stale
	ProposeRuleThreshold     = "threshold"     // below the threshold
	ProposeRuleOnce          = "once"          // one proposal per crossing
	ProposeRulePropose       = "propose"       // every rule above passed
)

// Reason codes of the proposal, besides NotConfigured, NotSupported,
// NoReading, MalformedReading, EstimateFlagMissing, PastSafetyLimit and
// BelowThreshold, which mean what they mean for Decide. These are stable.
// An estimated reading proposes like a reported one; the words say which.
const (
	// ProposeRuleOnce: a crossing was already proposed and no reading has
	// fallen to the re-arm level since.
	AlreadyProposed = "already_proposed"
	// ProposeRulePropose.
	ProposeHandoff = "propose_handoff"
)

// Crossing is a proposal already made: the threshold it was made for and
// the reading that first reached it.
type Crossing struct {
	Threshold  int64
	UsedTokens int64
	At         time.Time
}

// ProposeInput is everything the proposal reads.
type ProposeInput struct {
	Now time.Time
	// Threshold is propose_handoff_at_tokens; nil: not configured.
	Threshold *int64
	// Supported: the active target's agent reports a context window reading.
	Supported bool
	// Reading is nil when none is recorded for the active target.
	Reading *Reading
	// Crossing is the one recorded for the active target, nil when none.
	Crossing *Crossing
}

// Proposal is what the rule says, and why. Crossing is what the caller
// records for the target in place of the one it passed in.
type Proposal struct {
	Propose   bool
	Rule      string
	Reason    string
	Threshold int64
	// Facts the sentence is built from, when there is a sound reading.
	UsedTokens int64
	Window     int64
	Estimated  *bool
	ReadingAt  time.Time
	// RearmBelow is the reading at or below which a later crossing
	// proposes again: RearmShare of the threshold.
	RearmBelow int64
	// BeyondWindow: the threshold is above the reading's window, so this
	// conversation can never reach it.
	BeyondWindow bool
	Crossing     *Crossing
}

// RearmLevel is the reading at or below which a crossing of threshold is
// forgotten.
func RearmLevel(threshold int64) int64 {
	return int64(float64(threshold) * RearmShare)
}

// Propose returns whether the latest reading proposes a handoff.
func Propose(in ProposeInput) Proposal {
	p := Proposal{Crossing: in.Crossing}
	no := func(rule, reason string) Proposal { p.Rule, p.Reason = rule, reason; return p }
	if in.Threshold == nil {
		p.Crossing = nil
		return no(ProposeRuleConfiguration, NotConfigured)
	}
	t := *in.Threshold
	p.Threshold, p.RearmBelow = t, RearmLevel(t)
	// A crossing of another threshold says nothing about this one.
	if p.Crossing != nil && p.Crossing.Threshold != t {
		p.Crossing = nil
	}
	r := in.Reading
	switch {
	case !in.Supported:
		return no(ProposeRuleReading, NotSupported)
	case r == nil:
		return no(ProposeRuleReading, NoReading)
	case r.Malformed || r.WindowTokens <= 0 || r.UsedTokens < 0 || r.At.IsZero() || r.At.After(in.Now):
		return no(ProposeRuleReading, MalformedReading)
	case r.Estimated == nil:
		return no(ProposeRuleReading, EstimateFlagMissing)
	}
	p.UsedTokens, p.Window, p.Estimated, p.ReadingAt = r.UsedTokens, r.WindowTokens, r.Estimated, r.At
	// A stale reading says nothing about the conversation now.
	if in.Now.Sub(r.At) > SafetyLimit {
		return no(ProposeRuleReading, PastSafetyLimit)
	}
	p.BeyondWindow = t > r.WindowTokens
	if r.UsedTokens < t {
		if p.Crossing != nil && r.UsedTokens <= p.RearmBelow {
			p.Crossing = nil
		}
		return no(ProposeRuleThreshold, BelowThreshold)
	}
	switch {
	case p.Crossing == nil:
		p.Crossing = &Crossing{Threshold: t, UsedTokens: r.UsedTokens, At: r.At}
	case !p.Crossing.At.Equal(r.At):
		// Proposed at an earlier reading. The same reading asked again
		// (status after the check that recorded it) is the proposal itself.
		return no(ProposeRuleOnce, AlreadyProposed)
	}
	p.Propose = true
	return no(ProposeRulePropose, ProposeHandoff)
}

// Text is the proposal in words. duration words a duration ("12m"). It
// names no route, account, model or successor, and keeps BB's word on
// whether the figure is an estimate: an estimate reads "about N tokens,
// estimated by BB", never as a measurement.
func (p Proposal) Text(duration func(time.Duration) string, now time.Time) string {
	figures := func() string {
		about := ""
		if p.Estimated != nil && *p.Estimated {
			about = "about "
		}
		return fmt.Sprintf("%s%s of %s tokens used (%s, %s ago)", about, digits(p.UsedTokens), digits(p.Window), p.source(), duration(now.Sub(p.ReadingAt)))
	}
	threshold := func() string { return digits(p.Threshold) + "-token" }
	switch p.Reason {
	case NotConfigured:
		return "not configured"
	case NotSupported:
		return "no proposal: this target's agent reports no context window size"
	case NoReading:
		return "no proposal: no context window reading is recorded for this thread"
	case MalformedReading:
		return "no proposal: the recorded context window reading is not one this build can read"
	case EstimateFlagMissing:
		return "no proposal: the recorded reading does not say whether BB estimated it"
	case BelowThreshold:
		s := fmt.Sprintf("no proposal: %s, below the %s threshold", figures(), threshold())
		if p.Crossing != nil {
			s += fmt.Sprintf("; proposed at %s, not again until a reading at or below %s", p.Crossing.At.UTC().Format(time.RFC3339), digits(p.RearmBelow))
		}
		if p.BeyondWindow {
			s += "; the threshold is above this conversation's window, so it will never be reached"
		}
		return s
	case PastSafetyLimit:
		return fmt.Sprintf("no proposal: the latest reading is %s old, over the %s limit, so it says nothing about the conversation now", duration(now.Sub(p.ReadingAt)), duration(SafetyLimit))
	case AlreadyProposed:
		return fmt.Sprintf("already proposed: %s, at or above the %s threshold since %s; not again until a reading at or below %s", figures(), threshold(), p.Crossing.At.UTC().Format(time.RFC3339), digits(p.RearmBelow))
	case ProposeHandoff:
		return fmt.Sprintf("propose a handoff: %s, at or above the %s threshold", figures(), threshold())
	}
	return "no proposal: " + p.Reason
}

func (p Proposal) source() string {
	return Decision{Estimated: p.Estimated}.source()
}
