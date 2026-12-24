package supervise

import (
	"errors"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
)

var ErrDeferredByLoad = errors.New("new provider work deferred by the load of the computer running Looptender")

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

func ReadLoad(read func() hostcheck.Load) decide.LoadReading {
	if read == nil {
		read = hostcheck.System.ReadLoad
	}
	l := read()
	return decide.LoadReading{Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, MemoryFreePercent: l.MemoryFreePercent}
}

func Admit(read func() hostcheck.Load) (decide.Admission, decide.LoadReading, error) {
	s, err := admission.Load()
	l := ReadLoad(read)
	return decide.Admit(s.DeferAt, l), l, err
}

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
