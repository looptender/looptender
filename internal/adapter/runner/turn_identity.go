package runner

import "errors"

type identityPolicy struct {
	inspect func(Dir) (string, error)
	admit   func(saved string, r Reading) (string, error)
}

type admittedIdentity struct {
	saved, session string
}

var errUnsafeSession = errors.New("conflicting or invalid session identity")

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

type sendIdentity struct {
	session     string
	lost, reset bool
}

func sessionRecoveryRequired(spec *Spec, st Status, id sendIdentity) bool {
	return id.lost || (spec.Capabilities.ExactResume && id.session == "" &&
		(st.Phase == Finished || st.Phase == Crashed) && !st.Record.Abandoned && !id.reset)
}

func admitSendIdentity(spec *Spec, st Status, id sendIdentity) error {
	if id.lost {
		return errSessionLost
	}
	if spec.missingSession != nil {
		if st.Phase != NeverRun && id.session == "" {
			return spec.missingSession(st)
		}
		return nil
	}
	if sessionRecoveryRequired(spec, st, id) {
		return errSessionLost
	}
	return nil
}
