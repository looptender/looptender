package runner

import "errors"

// Identity admission and publication are separate: callers retain their existing
// turn guards, reset fences and choice of session writer. No helper here writes.
type identityPolicy struct {
	// inspect reads bounded local metadata only; admit is deterministic and pure.
	inspect func(Dir) (string, error)
	admit   func(saved string, r Reading) (string, error)
}

type admittedIdentity struct {
	saved, session string
}

var errUnsafeSession = errors.New("conflicting or invalid session identity")

// readStoppedTurn interprets only fully loaded, bounded stopped output. Callers
// must not pass an unreadable or over-limit sample. Crash recovery is opt-in and
// can recover identity, never turn completion. Headless still rejects crashes
// before this helper; Cursor uses its own observation and fresh-start rules.
func readStoppedTurn(spec *Spec, st Status) (Reading, bool) {
	if st.Phase != Finished && (st.Phase != Crashed || !spec.ReadCrashed) {
		return Reading{}, false
	}
	r := spec.Read(st)
	if st.Phase == Crashed {
		r.Completed = false
	}
	return r, true
}

func admitTurnIdentity(spec *Spec, dir Dir, r Reading) (admittedIdentity, error) {
	if r.UnsafeSession {
		return admittedIdentity{}, errUnsafeSession
	}
	p := spec.identity
	if p == nil {
		return admittedIdentity{session: r.Session}, nil
	}
	if p.inspect == nil || p.admit == nil {
		return admittedIdentity{}, errors.New("incomplete session identity policy")
	}
	saved, err := p.inspect(dir)
	if err != nil {
		return admittedIdentity{}, err
	}
	session, err := p.admit(saved, r)
	if err != nil {
		return admittedIdentity{}, err
	}
	return admittedIdentity{saved: saved, session: session}, nil
}
