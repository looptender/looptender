package contextwindow

import (
	"fmt"
	"time"
)

const RearmShare = 0.9

const (
	ProposeRuleConfiguration = "configuration"
	ProposeRuleReading       = "reading"
	ProposeRuleHost          = "host"
	ProposeRuleThreshold     = "threshold"
	ProposeRuleOnce          = "once"
	ProposeRulePropose       = "propose"
)

const (
	AlreadyProposed       = "already_proposed"
	ProposeHandoff        = "propose_handoff"
	HostCompacts          = "host_compacts"
	HostCompactionUnknown = "host_compaction_unknown"
)

const (
	CompactionYes     = "yes"
	CompactionNo      = "no"
	CompactionUnknown = "unknown"
)

var hostCompaction = map[string]string{
	"claude-code": CompactionYes,
}

func HostCompaction(host string) string {
	if c, ok := hostCompaction[host]; ok {
		return c
	}
	return CompactionUnknown
}

type Crossing struct {
	Threshold  int64
	UsedTokens int64
	At         time.Time
}

type ProposeInput struct {
	Now        time.Time
	Threshold  *int64
	Supported  bool
	Reading    *Reading
	Crossing   *Crossing
	Host       string
	Compaction string
}

type Proposal struct {
	Propose      bool
	Rule         string
	Reason       string
	Threshold    int64
	UsedTokens   int64
	Window       int64
	Estimated    *bool
	ReadingAt    time.Time
	RearmBelow   int64
	BeyondWindow bool
	Crossing     *Crossing
	Host         string
	Compaction   string
}

func RearmLevel(threshold int64) int64 {
	return int64(float64(threshold) * RearmShare)
}

func Propose(in ProposeInput) Proposal {
	p := Proposal{Crossing: in.Crossing, Host: in.Host, Compaction: in.Compaction}
	no := func(rule, reason string) Proposal { p.Rule, p.Reason = rule, reason; return p }
	if in.Threshold == nil {
		p.Crossing = nil
		return no(ProposeRuleConfiguration, NotConfigured)
	}
	t := *in.Threshold
	p.Threshold, p.RearmBelow = t, RearmLevel(t)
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
	switch in.Compaction {
	case CompactionNo:
	case CompactionYes:
		p.Crossing = nil
		return no(ProposeRuleHost, HostCompacts)
	default:
		p.Crossing, p.Compaction = nil, CompactionUnknown
		return no(ProposeRuleHost, HostCompactionUnknown)
	}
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
		return no(ProposeRuleOnce, AlreadyProposed)
	}
	p.Propose = true
	return no(ProposeRulePropose, ProposeHandoff)
}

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
	case HostCompacts:
		return fmt.Sprintf("no proposal: %s compacts its context on its own, so context size is not a handoff reason (%s)", p.hostName(), figures())
	case HostCompactionUnknown:
		return fmt.Sprintf("no proposal: %s is not known to lack automatic compaction, and a handoff is proposed only on a host that does not compact on its own (%s)", p.hostName(), figures())
	case PastSafetyLimit:
		return fmt.Sprintf("no proposal: the latest reading is %s old, over the %s limit, so it says nothing about the conversation now", duration(now.Sub(p.ReadingAt)), duration(SafetyLimit))
	case AlreadyProposed:
		return fmt.Sprintf("already proposed: %s, at or above the %s threshold since %s; not again until a reading at or below %s", figures(), threshold(), p.Crossing.At.UTC().Format(time.RFC3339), digits(p.RearmBelow))
	case ProposeHandoff:
		return fmt.Sprintf("propose a handoff: %s, at or above the %s threshold", figures(), threshold())
	}
	return "no proposal: " + p.Reason
}

func (p Proposal) hostName() string {
	if p.Host == "" {
		return "this target's host, which BB did not name,"
	}
	return "this target's host (" + p.Host + ")"
}

func (p Proposal) source() string {
	return Decision{Estimated: p.Estimated}.source()
}
