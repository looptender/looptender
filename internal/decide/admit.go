package decide

import (
	"fmt"
	"strings"
)

// Load levels of this computer, as internal/hostcheck reads them. The values
// are hostcheck's own; a test keeps them equal.
const (
	LoadOK         = "ok"
	LoadHigh       = "high"
	LoadOverloaded = "overloaded"
	LoadUnknown    = "unknown"
)

// Admission levels a person sets for this computer: the load level from
// which new provider work is deferred, or off.
const (
	DeferAtHigh       = LoadHigh
	DeferAtOverloaded = LoadOverloaded
	DeferAtOff        = "off"
)

// DefaultDeferAt is the level from which new provider work is deferred when
// the person set none: high, two runnable processes per core or more, or
// memory pressure.
const DefaultDeferAt = DeferAtHigh

// ValidDeferAt reports whether s is an admission level.
func ValidDeferAt(s string) bool {
	return s == DeferAtHigh || s == DeferAtOverloaded || s == DeferAtOff
}

// LoadReading is one reading of this computer's load.
type LoadReading struct {
	Level   string
	Load1   float64
	Cores   int
	PerCore float64
	// MemoryFreePercent is -1 when it was not read.
	MemoryFreePercent int
}

// Admission is whether new provider work may start on this check, and why.
// Defer is false when the load is below the level, when admission is off,
// and when the load could not be read: an unreadable load never stops work,
// and Unknown says it could not be read.
type Admission struct {
	Defer   bool
	Unknown bool
	DeferAt string
	Reason  string
}

// loadRank orders the levels; an unknown level has none.
func loadRank(level string) (int, bool) {
	switch level {
	case LoadOK:
		return 0, true
	case LoadHigh:
		return 1, true
	case LoadOverloaded:
		return 2, true
	}
	return 0, false
}

// Admit is the admission rule: new provider work is deferred while this
// computer's load is at or above deferAt. Off admits everything. An empty or
// unrecognised deferAt is the default. An unreadable load admits and says so.
func Admit(deferAt string, l LoadReading) Admission {
	if !ValidDeferAt(deferAt) {
		deferAt = DefaultDeferAt
	}
	a := Admission{DeferAt: deferAt}
	if deferAt == DeferAtOff {
		a.Reason = "admission is off on this computer"
		return a
	}
	rank, known := loadRank(l.Level)
	if !known {
		a.Unknown = true
		a.Reason = "this computer's load could not be read; new work is admitted"
		return a
	}
	limit, _ := loadRank(deferAt)
	if rank < limit {
		a.Reason = "load below the admission level (" + deferAt + ")"
		return a
	}
	a.Defer = true
	a.Reason = "deferred: this computer is " + loadWord(l.Level) + " (" + LoadSentence(l) + "); new work waits until the load is below " + deferAt
	return a
}

func loadWord(level string) string {
	if level == LoadHigh {
		return "busy"
	}
	return level
}

// LoadSentence is a reading in a few words.
func LoadSentence(l LoadReading) string {
	s := fmt.Sprintf("load %.1f on %d cores, %.1f per core", l.Load1, l.Cores, l.PerCore)
	if l.MemoryFreePercent >= 0 && l.MemoryFreePercent < 10 {
		s += fmt.Sprintf(", memory pressure level %d of 100", l.MemoryFreePercent)
	}
	return s
}

// AdmissionSuffix ends the reason of a decision admission deferred.
const AdmissionSuffix = "; nothing sent, running work, stops and holds untouched"

// StartsProviderWork reports whether a decision starts or extends provider
// work: a turn (wake, nudge, re-prompt or turn retry) or a move to another
// route (handoff, switch-back, a new thread). Stop and holds do not.
func StartsProviderWork(a Action) bool {
	switch a {
	case Wake, Nudge, Reprompt, Handoff, SwitchBack:
		return true
	}
	return false
}

// GateAdmission applies an admission to a decision. A deferred admission
// turns a decision that starts provider work into none, with the admission's
// reason. Every other decision stands: a stop, a hold for a person, a
// deadline or a send limit. The one wake that tells an idle session the
// computer is overloaded is kept: it is how the session learns to wait.
func GateAdmission(a Admission, d Decision) Decision {
	if !a.Defer || !StartsProviderWork(d.Action) || d.HostOverloadWake {
		return d
	}
	return none(strings.TrimSuffix(a.Reason, ".") + AdmissionSuffix)
}
