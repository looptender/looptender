package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

const (
	firstSessionFile    = "first-session.json"
	firstSessionVersion = 1
	firstSessionLimit   = 4096

	firstSessionByStart    = "start"
	firstSessionByStudio   = "studio"
	firstSessionByEnable   = "enable"
	firstSessionByFinish   = "finish"
	firstSessionByResume   = "resume"
	firstSessionByReset    = "session-reset"
	firstSessionByCheck    = "check"
	firstSessionByExisting = "existing"
	firstSessionByNobody   = "nobody"

	firstSessionAgentReason = "this would start the loop's first agent session, which only a person may do; a person runs looptender start or looptender enable for this loop from an ordinary terminal outside BB"
	firstSessionHoldReason  = "this would start the loop's first agent session, and no person has started this loop; the loop is held for a person"
	firstSessionUnread      = "the record of this loop's first agent session cannot be read, so no first session is started"
	firstSessionUnsaved     = "the record of this loop's first agent session cannot be saved, so no first session is started"
	firstSessionUnknownHold = "The first message to this loop's agent ended with an unknown outcome; it is never retried. Check the loop before resuming."
	firstSendNotConfirmed   = "the first message to the agent ended without a clear result"
	firstSendNotStarted     = "the first message to the agent was not started"
)

func firstSessionUnreadHold(cfgPath string) string {
	return "The record of this loop's first agent session cannot be read, so no first session is started. From your own terminal outside BB, run: looptender resume -c " + shellQuote(cfgPath)
}

func firstSessionHold(cfgPath string) string {
	return "This loop's agent has no session yet, and starting one is a person's step. From your own terminal outside BB, run: looptender resume -c " + shellQuote(cfgPath)
}

type firstSessionRecord struct {
	Version    int       `json:"version"`
	AdmittedAt time.Time `json:"admittedAt"`
	By         string    `json:"by"`
	Admitted   bool      `json:"admitted"`
	Counted    bool      `json:"counted"`
	Sent       bool      `json:"sent"`
	SentAt     time.Time `json:"sentAt,omitzero"`
}

func firstSessionPath(stateDir string) string { return filepath.Join(stateDir, firstSessionFile) }

func readFirstSession(stateDir string) (*firstSessionRecord, error) {
	b, err := snapshot.ReadFile(firstSessionPath(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec firstSessionRecord
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if len(b) > firstSessionLimit || dec.Decode(&rec) != nil || dec.More() || rec.Version != firstSessionVersion || rec.By == "" || rec.AdmittedAt.IsZero() {
		return nil, errors.New("the record of the first agent session cannot be read")
	}
	return &rec, nil
}

func saveFirstSession(stateDir string, rec firstSessionRecord) error {
	rec.Version = firstSessionVersion
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return snapshot.WriteRegular(firstSessionPath(stateDir), append(b, '\n'), 0o600)
}

func removeFirstSession(stateDir string) {
	_ = snapshot.Remove(firstSessionPath(stateDir))
}

type firstSessionCaller int

const (
	firstSessionUnattended firstSessionCaller = iota
	firstSessionPerson
	firstSessionAgent
)

func firstSessionCallerNow() firstSessionCaller {
	switch {
	case fromAgentSession():
		return firstSessionAgent
	case startFirstSessionByPerson():
		return firstSessionPerson
	}
	return firstSessionUnattended
}

var checkCaller struct {
	sync.Mutex
	depth int
	kind  firstSessionCaller
}

func enterCheckCaller() func() {
	checkCaller.Lock()
	defer checkCaller.Unlock()
	if checkCaller.depth == 0 {
		checkCaller.kind = firstSessionCallerNow()
	}
	checkCaller.depth++
	return func() {
		checkCaller.Lock()
		defer checkCaller.Unlock()
		checkCaller.depth--
	}
}

func checkCallerKind() firstSessionCaller {
	checkCaller.Lock()
	defer checkCaller.Unlock()
	if checkCaller.depth == 0 {
		return firstSessionCallerNow()
	}
	return checkCaller.kind
}

func firstSendAlreadyMade(stateDir string) bool {
	st, err := state.Load(stateDir)
	if err != nil {
		return false
	}
	return !st.LastSentAt.IsZero() || (st.LastPromptSend != nil && st.LastPromptSend.Outcome != "not_started")
}

type firstSessionGate struct {
	cfg     *config.Config
	caller  firstSessionCaller
	slot    *coordinatorLaunchSlot
	sending bool
	hold    string
}

func newFirstSessionGate(cfg *config.Config) *firstSessionGate {
	return &firstSessionGate{cfg: cfg, caller: checkCallerKind()}
}

func (g *firstSessionGate) before(target string) error {
	g.sending = false
	if target != state.Primary {
		return nil
	}
	if covered, _ := startSessionKind(g.cfg); !covered {
		return nil
	}
	if first, err := startOpensFirstSession(g.cfg); !first && err == nil {
		return nil
	}
	dir := g.cfg.Loop.StateDir
	rec, err := readFirstSession(dir)
	if err != nil {
		g.hold = firstSessionUnreadHold(g.cfg.Path())
		return adapter.ErrNotStarted{Reason: firstSessionUnread}
	}
	if rec != nil && rec.Admitted && rec.Sent {
		return nil
	}
	now := coordinatorLaunchNow().UTC()
	if rec == nil || !rec.Admitted {
		if rec == nil && firstSendAlreadyMade(dir) {
			_ = saveFirstSession(dir, firstSessionRecord{AdmittedAt: now, By: firstSessionByExisting, Admitted: true, Counted: true, Sent: true, SentAt: now})
			return nil
		}
		if g.caller != firstSessionPerson {
			if rec == nil && saveFirstSession(dir, firstSessionRecord{AdmittedAt: now, By: firstSessionByNobody}) != nil {
				return adapter.ErrNotStarted{Reason: firstSessionUnsaved}
			}
			g.hold = firstSessionHold(g.cfg.Path())
			if g.caller == firstSessionAgent {
				return adapter.ErrNotStarted{Reason: firstSessionAgentReason}
			}
			return adapter.ErrNotStarted{Reason: firstSessionHoldReason}
		}
		rec = &firstSessionRecord{AdmittedAt: now, By: firstSessionByCheck, Admitted: true}
	}
	if !rec.Counted {
		slot, why := plainStartLaunch()
		if why != "" {
			if saveFirstSession(dir, *rec) != nil {
				return adapter.ErrNotStarted{Reason: firstSessionUnsaved}
			}
			return adapter.ErrNotStarted{Reason: "this would start the loop's first agent session, which counts as a coordinator launch: " + why}
		}
		if err := slot.begin(terminalCoordinatorLaunchEntry(g.cfg.Loop.Name, "", state.Primary, g.cfg.Loop.Agent.Account, "")); err != nil {
			slot.Release()
			return adapter.ErrNotStarted{Reason: plainStartNotRecorded}
		}
		g.slot = slot
		rec.Counted = true
	}
	rec.Sent, rec.SentAt = true, now
	if err := saveFirstSession(dir, *rec); err != nil {
		_ = g.slot.end(coordinatorLaunchFailed, firstSendNotStarted)
		g.slot = nil
		return adapter.ErrNotStarted{Reason: firstSessionUnsaved}
	}
	g.sending = true
	return nil
}

func (g *firstSessionGate) after(target string, err error) {
	if !g.sending || target != state.Primary {
		return
	}
	g.sending = false
	slot := g.slot
	g.slot = nil
	dir := g.cfg.Loop.StateDir
	var refused adapter.ErrNotStarted
	var unsupported adapter.ErrUnsupported
	switch {
	case err == nil:
		_ = slot.end(coordinatorLaunchDone, "")
	case errors.As(err, &refused), errors.As(err, &unsupported):
		_ = slot.end(coordinatorLaunchFailed, firstSendNotStarted)
		if rec, rerr := readFirstSession(dir); rerr == nil && rec != nil {
			rec.Sent, rec.SentAt = false, time.Time{}
			_ = saveFirstSession(dir, *rec)
		}
	default:
		g.hold = firstSessionUnknownHold
		if slot != nil {
			_ = slot.end(coordinatorLaunchUncertain, firstSendNotConfirmed)
		} else {
			markLaunchUncertain(g.cfg.Loop.Name)
		}
		if rec, rerr := readFirstSession(dir); rerr == nil && rec != nil {
			rec.Admitted, rec.Counted = false, false
			_ = saveFirstSession(dir, *rec)
		}
	}
}

func markLaunchUncertain(loop string) {
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		return
	}
	held, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return
	}
	defer held.Release()
	rec, err := held.read()
	if err != nil {
		return
	}
	for i := len(rec.Entries) - 1; i >= 0; i-- {
		if rec.Entries[i].Loop != loop {
			continue
		}
		if rec.Entries[i].Outcome == coordinatorLaunchDone {
			entry := rec.Entries[i]
			entry.Outcome, entry.Detail = coordinatorLaunchUncertain, firstSendNotConfirmed
			_ = held.save(entry)
		}
		return
	}
}

func (g *firstSessionGate) settle(e env) {
	_ = g.slot.end(coordinatorLaunchFailed, firstSendNotStarted)
	g.slot = nil
	if g.hold == "" {
		return
	}
	note := g.hold
	g.hold = ""
	if _, err := control.Update(g.cfg.Loop.StateDir, func(f *control.File) {
		if !f.AwaitingUser {
			f.AwaitingUser, f.Note, f.AwaitingOrigin = true, note, nil
		}
	}); err != nil {
		e.errf("loop %s could not be held for a person (%v); its first agent session is still not started by a check", g.cfg.Loop.Name, err)
		return
	}
	e.errf("loop %s is held for a person: %s", g.cfg.Loop.Name, note)
}

func firstSessionEnableProblem(cfg *config.Config, path string) string {
	if covered, _ := startSessionKind(cfg); !covered {
		return ""
	}
	if first, err := startOpensFirstSession(cfg); !first && err == nil {
		return ""
	}
	rec, err := readFirstSession(cfg.Loop.StateDir)
	if err == nil && rec != nil && rec.Admitted {
		return ""
	}
	if (err == nil && rec == nil && firstSendAlreadyMade(cfg.Loop.StateDir)) || firstSessionCallerNow() == firstSessionPerson {
		return ""
	}
	return fmt.Sprintf("enable refused, nothing changed: loop %s's agent has no session yet, and turning the loop on would start its first one, which only a person may do. A person runs `looptender start -c %s` or `looptender enable -c %s` from an ordinary terminal outside BB, with no BB_THREAD_ID or supervised-loop variable set. This check is cooperative, not proof of a person.", cfg.Loop.Name, shellQuote(path), shellQuote(path))
}

func admitFirstSessionByPerson(cfg *config.Config, by string) {
	if covered, _ := startSessionKind(cfg); !covered || firstSessionCallerNow() != firstSessionPerson {
		return
	}
	if first, err := startOpensFirstSession(cfg); !first && err == nil {
		return
	}
	rec, err := readFirstSession(cfg.Loop.StateDir)
	if err == nil && rec != nil && rec.Admitted {
		return
	}
	if err == nil && rec == nil && firstSendAlreadyMade(cfg.Loop.StateDir) {
		return
	}
	_ = saveFirstSession(cfg.Loop.StateDir, firstSessionRecord{AdmittedAt: coordinatorLaunchNow().UTC(), By: by, Admitted: true})
}

func firstSessionAfterReset(cfg *config.Config, target string, had bool) {
	if covered, _ := startSessionKind(cfg); !covered || target != state.Primary || !had {
		return
	}
	now := coordinatorLaunchNow().UTC()
	_ = saveFirstSession(cfg.Loop.StateDir, firstSessionRecord{AdmittedAt: now, By: firstSessionByReset, Admitted: true, Counted: true, Sent: true, SentAt: now})
}
