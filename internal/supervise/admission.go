package supervise

import (
	"errors"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
)

// ErrDeferredByLoad is a send refused because admission deferred new
// provider work on this check. Every path that starts provider work is gated
// before it would send; this is the backstop for one that is not.
var ErrDeferredByLoad = errors.New("new provider work deferred by this computer's load")

// AdmissionNote is a check's admission, as recorded and shown.
type AdmissionNote struct {
	Deferred bool    `json:"deferred"`
	Unknown  bool    `json:"unknown,omitempty"`
	DeferAt  string  `json:"deferAt"`
	Level    string  `json:"level"`
	Load1    float64 `json:"load1"`
	Cores    int     `json:"cores"`
	PerCore  float64 `json:"perCore"`
	Reason   string  `json:"reason"`
}

// ReadLoad is this computer's load as admission reads it.
func ReadLoad(read func() hostcheck.Load) decide.LoadReading {
	if read == nil {
		read = hostcheck.System.ReadLoad
	}
	l := read()
	return decide.LoadReading{Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, MemoryFreePercent: l.MemoryFreePercent}
}

// Admit reads this computer's admission settings and load and applies the
// rule. A settings file that cannot be read is the default, with a warning.
func Admit(read func() hostcheck.Load) (decide.Admission, decide.LoadReading, error) {
	s, err := admission.Load()
	l := ReadLoad(read)
	return decide.Admit(s.DeferAt, l), l, err
}

// admit decides this check's admission, past the stop and every hold, and
// keeps the loop's record of a deferral: written while deferring, removed by
// the first check that admits again. Never in a dry run's record.
func (t *tick) admit() {
	a, l, err := Admit(t.opts.LoadReading)
	if err != nil {
		t.warn("%v", err)
	}
	t.admission = a
	t.res.Admission = &AdmissionNote{Deferred: a.Defer, Unknown: a.Unknown, DeferAt: a.DeferAt, Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, Reason: a.Reason}
	if t.opts.DryRun {
		return
	}
	dir := t.loop.StateDir
	prev, rerr := state.LoadDeferral(dir)
	if !a.Defer {
		if prev != nil || rerr != nil {
			if err := state.SaveDeferral(dir, nil); err != nil {
				t.warn("the admission record could not be removed: %v", err)
			}
		}
		return
	}
	d := state.Deferral{Since: t.now, CheckedAt: t.now, Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, DeferAt: a.DeferAt, Reason: a.Reason}
	if prev != nil && !prev.Since.IsZero() && !prev.Since.After(t.now) {
		d.Since = prev.Since
	}
	if err := state.SaveDeferral(dir, &d); err != nil {
		t.warn("the admission record could not be saved: %v", err)
	}
}
