package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/snapshot"
)

const HostSessionReason = hostcheck.Message + "; waiting for it, nothing sent"

const HostSessionBound = 45 * time.Minute

const HostSessionLongReason = "the login session has been unavailable for 45 min, or the account is signed out"

func (t *tick) gateHostSession(obs decide.Observation, in decide.Input, d decide.Decision) decide.Decision {
	ep := t.hostEp()
	noteConsole()
	if t.opts.DryRun || obs.State != decide.Error || obs.ErrorClass != decide.ErrAuth {
		if obs.State != decide.Error && !ep.SessionDownSince.IsZero() {
			ep.SessionDownSince = time.Time{}
			t.saveHostEpisode()
			t.res.HostSession = "restored"
		}
		return d
	}
	signInHold := d.Action == decide.AwaitUser && (d.Reason == decide.AuthErrorReason || (obs.SignInTo != "" && d.Reason == decide.SignInReason(obs.SignInTo)))
	blocked := signInHold
	switch d.Action {
	case decide.Wake, decide.Nudge, decide.Reprompt, decide.Handoff, decide.SwitchBack:
		blocked = true
	}
	if !t.hostSessionAvailable() {
		if ep.SessionDownSince.IsZero() {
			ep.SessionDownSince = t.now
			t.saveHostEpisode()
		}
		t.res.HostSession = "unavailable"
		if t.now.Sub(ep.SessionDownSince) >= HostSessionBound {
			if signInHold && obs.SignInTo == "" {
				d.Reason = HostSessionLongReason
			}
			return d
		}
		if !blocked {
			return d
		}
		t.warn("%s; the provider's sign-in failure is not acted on, and nothing is sent or handed off until it is back (at most %s)", hostcheck.Message, HostSessionBound)
		return decide.Decision{Action: decide.None, Reason: HostSessionReason}
	}
	if ep.SessionDownSince.IsZero() {
		return d
	}
	ep.SessionDownSince = time.Time{}
	t.saveHostEpisode()
	t.res.HostSession = "restored"
	if obs.SignInTo != "" || !blocked {
		return d
	}
	in.Obs.ErrorClass = decide.ErrUnknown
	return t.decide("host_session_restored", in)
}

var consoleSeen struct {
	sync.Mutex
	seen bool
}

func noteConsole() {
	if hostcheck.System.Console == nil {
		return
	}
	if present, known := hostcheck.System.Console(); known && present {
		consoleSeen.Lock()
		consoleSeen.seen = true
		consoleSeen.Unlock()
	}
}

func (t *tick) hostSessionAvailable() bool {
	ctx, cancel := context.WithTimeout(t.ctx, 3*hostcheck.Bound)
	defer cancel()
	if t.opts.HostSession != nil {
		return t.opts.HostSession(ctx)
	}
	s := hostcheck.System.ReadSession(ctx)
	consoleSeen.Lock()
	defer consoleSeen.Unlock()
	if s.Console == hostcheck.OK {
		consoleSeen.seen = true
	}
	return s.Available && !(consoleSeen.seen && s.Console == hostcheck.Unavailable)
}

func (t *tick) hostOverloadObservation(obs decide.Observation) bool {
	if t.opts.DryRun || obs.State != decide.Idle {
		return false
	}
	level := ""
	if t.opts.HostLoad != nil {
		level = t.opts.HostLoad()
	} else {
		level = hostcheck.System.ReadLoad().Level
	}
	if level != hostcheck.LoadOverloaded {
		if level != hostcheck.LoadUnknown {
			t.hostEp().OverloadToldAt = time.Time{}
			t.saveHostEpisode()
		}
		return false
	}
	if t.admission.DeferAt == decide.DeferAtOff {
		return false
	}
	return t.hostEp().OverloadToldAt.IsZero()
}

const hostEpisodeName = "host-episode.json"

type hostEpisode struct {
	SessionDownSince time.Time `json:"sessionDownSince,omitempty"`
	OverloadToldAt   time.Time `json:"overloadToldAt,omitempty"`
}

func (t *tick) hostEp() *hostEpisode {
	if t.hostEpisode == nil {
		t.hostEpisode = &hostEpisode{}
		if b, err := snapshot.ReadFile(filepath.Join(t.loop.StateDir, hostEpisodeName)); err == nil {
			_ = json.Unmarshal(b, t.hostEpisode)
		}
		t.hostEpisodeWas = *t.hostEpisode
	}
	return t.hostEpisode
}

func (t *tick) saveHostEpisode() {
	if t.hostEpisode == nil || *t.hostEpisode == t.hostEpisodeWas || t.opts.DryRun {
		return
	}
	path := filepath.Join(t.loop.StateDir, hostEpisodeName)
	if t.hostEpisode.SessionDownSince.IsZero() && t.hostEpisode.OverloadToldAt.IsZero() {
		_ = os.Remove(path)
	} else if b, err := json.Marshal(t.hostEpisode); err == nil {
		if err := snapshot.WriteFileAtomic(path, b, 0o600, false); err != nil {
			t.warn("the host episode record could not be saved: %v", err)
			return
		}
	}
	t.hostEpisodeWas = *t.hostEpisode
}
