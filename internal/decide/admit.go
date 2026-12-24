package decide

import (
	"fmt"
	"strings"
)

const (
	LoadOK         = "ok"
	LoadHigh       = "high"
	LoadOverloaded = "overloaded"
	LoadUnknown    = "unknown"
)

const (
	DeferAtHigh       = LoadHigh
	DeferAtOverloaded = LoadOverloaded
	DeferAtOff        = "off"
)

const DefaultDeferAt = DeferAtHigh

func ValidDeferAt(s string) bool {
	return s == DeferAtHigh || s == DeferAtOverloaded || s == DeferAtOff
}

type LoadReading struct {
	Level             string
	Load1             float64
	Cores             int
	PerCore           float64
	MemoryFreePercent int
}

type Admission struct {
	Defer   bool
	Unknown bool
	DeferAt string
	Reason  string
}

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

func Admit(deferAt string, l LoadReading) Admission {
	if !ValidDeferAt(deferAt) {
		deferAt = DefaultDeferAt
	}
	a := Admission{DeferAt: deferAt}
	if deferAt == DeferAtOff {
		a.Reason = "admission is off"
		return a
	}
	rank, known := loadRank(l.Level)
	if !known {
		a.Unknown = true
		a.Reason = "the load of the computer running Looptender could not be read; new work is admitted"
		return a
	}
	limit, _ := loadRank(deferAt)
	if rank < limit {
		a.Reason = "load below the admission level (" + deferAt + ")"
		return a
	}
	a.Defer = true
	a.Reason = "deferred: the computer running Looptender is " + loadWord(l.Level) + " (" + LoadSentence(l) + "); new work waits until the load is below " + deferAt
	return a
}

func loadWord(level string) string {
	if level == LoadHigh {
		return "busy"
	}
	return level
}

func LoadSentence(l LoadReading) string {
	s := fmt.Sprintf("load %.1f on %d cores, %.1f per core", l.Load1, l.Cores, l.PerCore)
	if l.MemoryFreePercent >= 0 && l.MemoryFreePercent < 10 {
		s += fmt.Sprintf(", memory pressure level %d of 100", l.MemoryFreePercent)
	}
	return s
}

const AdmissionSuffix = "; nothing sent, running work, stops and holds untouched"

func StartsProviderWork(a Action) bool {
	switch a {
	case Wake, Nudge, Reprompt, Handoff, SwitchBack:
		return true
	}
	return false
}

func GateAdmission(a Admission, d Decision) Decision {
	if !a.Defer || (!StartsProviderWork(d.Action) && !d.QueueDeferred) || d.HostOverloadWake {
		return d
	}
	return none(strings.TrimSuffix(a.Reason, ".") + AdmissionSuffix)
}
