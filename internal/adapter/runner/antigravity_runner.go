package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

type AntigravityConfig struct {
	Command          []string
	Workdir          string
	Env              map[string]string
	HandshakeTimeout time.Duration
	ExitTimeout      time.Duration
	CancelTimeout    time.Duration
	WriteTimeout     time.Duration
	Model            string
	Effort           string
	ReadUsage        func(ctx context.Context) ([]AntigravityUsageBucket, error)
	PolledUsage      func() (time.Time, []AntigravityUsageBucket, bool)
	UsageBinding     func() string
	Profile          string
	Authenticate     bool
}

type Antigravity struct {
	cfg           AntigravityConfig
	dir           Dir
	turnEndedNano int64
}

func NewAntigravity(cfg AntigravityConfig, dir string) *Antigravity {
	return &Antigravity{cfg: cfg, dir: Dir(dir)}
}

func (a *Antigravity) Name() string {
	switch a.cfg.Profile {
	case ACPProfileGrok:
		return "cursor"
	case ACPProfileGeneric:
		return "acp"
	default:
		return "antigravity"
	}
}

func (a *Antigravity) evidenceSource() string {
	switch a.cfg.Profile {
	case ACPProfileGrok:
		return "grok_acp"
	case ACPProfileGeneric:
		return "acp"
	default:
		return "antigravity_acp"
	}
}

const (
	antigravityTurnName       = "acp-turn.json"
	antigravitySessionName    = "acp-session.json"
	antigravityOutcomeName    = "acp-outcome.json"
	antigravityPendingName    = "acp-pending.json"
	antigravityStartedName    = "acp-started.json"
	antigravityNotStartedName = "acp-not-started.json"
	antigravityClearedName    = "acp-cleared.json"
	antigravityTurnsDir       = "acp-turns"
	antigravitySendLock       = "acp-send"
	antigravityViewPasses     = 3
	antigravityStdoutLimit    = 1024

	antigravityDefaultHandshake = 2 * time.Minute
	antigravityDefaultExit      = 10 * time.Second
	antigravityDefaultCancel    = 10 * time.Second
	antigravityDefaultWrite     = 10 * time.Second
	antigravityMaxLimit         = 10 * time.Minute
)

var errAntigravityRecords = errors.New("antigravity: saved turn records are unavailable or inconsistent; inspect the private target directory")

var afterAntigravityOutcomeRead func()

var errAntigravityUnconfirmed = errors.New("antigravity: a turn was recorded without a confirmed worker, which may still be running; inspect the private target directory")

var errAntigravitySending = errors.New("antigravity: another send to this target is still starting its turn; nothing was changed")

var beforeAntigravitySendProbe, afterAntigravityStatusRead func()

type antigravityOutcome struct {
	turn, session               string
	returned, needsUser, failed bool
}

func (d Dir) antigravityTurnDir(turn string) Dir {
	return Dir(filepath.Join(string(d), antigravityTurnsDir, turn))
}

func (d Dir) readAntigravityObject(name string, n int) (map[string]json.RawMessage, error) {
	return d.readAntigravityObjectOpened(name, n, nil)
}

func (d Dir) readAntigravityObjectOpened(name string, n int, afterOpen func()) (map[string]json.RawMessage, error) {
	p := d.path(name)
	stat, open := snapshot.Lstat, snapshot.Open
	if name == antigravityTurnName || name == antigravityUsageReadingName {
		stat, open = snapshot.LstatRecord, snapshot.OpenRecord
	}
	info, err := stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > antigravityACPHoldLimit {
		return nil, errAntigravityRecords
	}
	f, err := open(p)
	if err != nil {
		return nil, errAntigravityRecords
	}
	defer f.Close()
	if afterOpen != nil {
		afterOpen()
	}
	b, err := io.ReadAll(io.LimitReader(f, antigravityACPHoldLimit+1))
	if err != nil || len(b) > antigravityACPHoldLimit {
		return nil, errAntigravityRecords
	}
	return parseAntigravityObject(b, n)
}

type acpObjects func(string, int) (map[string]json.RawMessage, error)

func parseAntigravityObject(b []byte, n int) (map[string]json.RawMessage, error) {
	fields, err := cursorObject(b)
	if err != nil || len(fields) != n || string(fields["version"]) != "1" {
		return nil, errAntigravityRecords
	}
	return fields, nil
}

func (d Dir) antigravityTurn() (string, bool, error) {
	return acpObjects(d.readAntigravityObject).antigravityTurn()
}

func (read acpObjects) antigravityTurn() (string, bool, error) {
	fields, err := read(antigravityTurnName, 2)
	if err != nil || fields == nil {
		return "", false, err
	}
	var turn string
	if !acpString(fields, "turn", &turn) || !validStopID(turn) {
		return "", false, errAntigravityRecords
	}
	return turn, true, nil
}

func (d Dir) saveAntigravityTurn(turn string) error {
	b, _ := json.Marshal(struct {
		Version int    `json:"version"`
		Turn    string `json:"turn"`
	}{1, turn})
	f, err := os.CreateTemp(string(d), ".acp-turn-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), d.path(antigravityTurnName))
}

func (d Dir) antigravitySession() (string, error) {
	return acpObjects(d.readAntigravityObject).antigravitySession()
}

func (read acpObjects) antigravitySession() (string, error) {
	fields, err := read(antigravitySessionName, 2)
	if err != nil || fields == nil {
		return "", err
	}
	var session string
	if !acpString(fields, "sessionId", &session) || !acpIdentifier(session) {
		return "", errAntigravityRecords
	}
	return session, nil
}

func (d Dir) rememberAntigravitySession(session string) error {
	saved, err := d.antigravitySession()
	if err != nil {
		return err
	}
	if saved == "" {
		b, _ := json.Marshal(struct {
			Version   int    `json:"version"`
			SessionID string `json:"sessionId"`
		}{1, session})
		if _, err := d.publishAntigravityOnce(antigravitySessionName, b); err != nil {
			return errAntigravityRecords
		}
		if saved, err = d.antigravitySession(); err != nil {
			return err
		}
	}
	if saved != session {
		return errAntigravityRecords
	}
	return nil
}

func (d Dir) antigravityOutcome() (antigravityOutcome, bool, error) {
	return acpObjects(d.readAntigravityObject).antigravityOutcome()
}

func (read acpObjects) antigravityOutcome() (antigravityOutcome, bool, error) {
	fields, err := read(antigravityOutcomeName, 6)
	if err != nil || fields == nil {
		return antigravityOutcome{}, false, err
	}
	var out antigravityOutcome
	flag := func(key string, v *bool) bool {
		switch string(fields[key]) {
		case "true":
			*v = true
		case "false":
		default:
			return false
		}
		return true
	}
	if !acpString(fields, "turn", &out.turn) || !validStopID(out.turn) || !acpString(fields, "sessionId", &out.session) ||
		(out.session != "" && !acpIdentifier(out.session)) ||
		!flag("returned", &out.returned) || !flag("needsUser", &out.needsUser) || !flag("failed", &out.failed) {
		return antigravityOutcome{}, false, errAntigravityRecords
	}
	return out, true, nil
}

func (d Dir) saveAntigravityOutcome(out antigravityOutcome) error {
	b, err := json.Marshal(struct {
		Version   int    `json:"version"`
		Turn      string `json:"turn"`
		SessionID string `json:"sessionId"`
		Returned  bool   `json:"returned"`
		NeedsUser bool   `json:"needsUser"`
		Failed    bool   `json:"failed"`
	}{1, out.turn, out.session, out.returned, out.needsUser, out.failed})
	if err != nil {
		return err
	}
	created, err := d.publishAntigravityOnce(antigravityOutcomeName, b)
	if err == nil && !created {
		err = errAntigravityRecords
	}
	return err
}

func (d Dir) antigravityStart(turn string) (key, pendingKey string, started, notStarted, cleared bool, err error) {
	return acpObjects(d.readAntigravityObject).antigravityStart(turn)
}

func (read acpObjects) antigravityStart(turn string) (key, pendingKey string, started, notStarted, cleared bool, err error) {
	fields, err := read(antigravityPendingName, 3)
	if err != nil {
		return "", "", false, false, false, err
	}
	if fields != nil {
		var recorded string
		if !acpString(fields, "turn", &recorded) || recorded != turn || !acpString(fields, "stopKey", &pendingKey) || !validStopID(pendingKey) {
			return "", "", false, false, false, errAntigravityRecords
		}
	}
	fields, err = read(antigravityStartedName, 3)
	if err != nil {
		return "", "", false, false, false, err
	}
	if fields != nil {
		var recorded string
		if !acpString(fields, "turn", &recorded) || recorded != turn || !acpString(fields, "stopKey", &key) || !validStopID(key) || (pendingKey != "" && key != pendingKey) {
			return "", "", false, false, false, errAntigravityRecords
		}
		started = true
	}
	fields, err = read(antigravityNotStartedName, 2)
	if err != nil {
		return "", "", false, false, false, err
	}
	if fields != nil {
		var recorded string
		if !acpString(fields, "turn", &recorded) || recorded != turn || started {
			return "", "", false, false, false, errAntigravityRecords
		}
		notStarted = true
	}
	fields, err = read(antigravityClearedName, 2)
	if err != nil {
		return "", "", false, false, false, err
	}
	if fields != nil {
		var recorded string
		if !acpString(fields, "turn", &recorded) || recorded != turn || started || notStarted {
			return "", "", false, false, false, errAntigravityRecords
		}
		cleared = true
	}
	return key, pendingKey, started, notStarted, cleared, nil
}

type antigravityView struct {
	noWorker bool
	cleared  bool
	starting bool
	reread   bool
	st       Status
	turn     string
	turnDir  Dir
	hasTurn  bool
	hold     AntigravityACPHold
	hasHold  bool
	out      antigravityOutcome
	hasOut   bool
	reset    bool
}

func (a *Antigravity) view() (antigravityView, error) {
	return a.settledView(false)
}

func (a *Antigravity) settledView(sending bool) (antigravityView, error) {
	var v antigravityView
	var err error
	settled := ""
	for range antigravityViewPasses {
		v, err = a.readView(sending, settled)
		if !v.reread || v.turn == settled {
			break
		}
		settled = v.turn
	}
	return v, err
}

func (a *Antigravity) readView(sending bool, settled string) (antigravityView, error) {
	var v antigravityView
	var err error
	if v.st, err = a.dir.statusWithOutputLimit(antigravityStdoutLimit); err != nil {
		return v, errAntigravityRecords
	}
	if afterAntigravityStatusRead != nil {
		afterAntigravityStatusRead()
	}
	if v.turn, v.hasTurn, err = a.dir.antigravityTurn(); err != nil {
		return v, err
	}
	if !v.hasTurn {
		if v.st.Phase != NeverRun {
			return v, errAntigravityRecords
		}
		if _, err := a.dir.antigravitySession(); err != nil {
			return v, err
		}
		return v, nil
	}
	v.turnDir = a.dir.antigravityTurnDir(v.turn)
	key, _, started, notStarted, cleared, err := v.turnDir.antigravityStart(v.turn)
	if err != nil {
		return v, err
	}
	switch {
	case notStarted:
		v.noWorker = true
	case cleared:
		if v.st.Phase == Running {
			return v, errAntigravityUnconfirmed
		}
		v.cleared = true
	case !started:
		if sending || v.turn == settled {
			return v, errAntigravityUnconfirmed
		}
		if beforeAntigravitySendProbe != nil {
			beforeAntigravitySendProbe()
		}
		held, err := lock.Held(string(a.dir), antigravitySendLock)
		if err == nil && held {
			v.starting = true
			return v, nil
		}
		v.reread = err == nil
		return v, errAntigravityUnconfirmed
	case v.st.Phase == NeverRun || v.st.Record.StopKey != key:
		v.reread = !sending
		return v, errAntigravityRecords
	}
	if v.out, v.hasOut, err = v.turnDir.antigravityOutcome(); err != nil {
		return v, err
	}
	if afterAntigravityOutcomeRead != nil {
		afterAntigravityOutcomeRead()
	}
	if v.hold, v.hasHold, err = v.turnDir.AntigravityACPHold(); err != nil {
		return v, errAntigravityRecords
	}
	if v.hasHold && v.hold.Turn != v.turn {
		return v, errAntigravityRecords
	}
	if v.hasOut {
		if v.out.turn != v.turn || ((v.out.returned || v.out.needsUser) && !v.hasHold) ||
			(v.hasHold && v.out.session != "" && v.out.session != v.hold.SessionID) ||
			(v.out.returned && (v.out.needsUser || v.out.failed)) {
			return v, errAntigravityRecords
		}
	}
	resetTurn, err := a.dir.antigravityResetTurn()
	if err != nil {
		return v, errAntigravityRecords
	}
	v.reset = resetTurn == v.turn
	if v.reset {
		if _, err := os.Lstat(a.dir.path(antigravitySessionName)); !errors.Is(err, os.ErrNotExist) {
			return v, errAntigravityResetIncomplete
		}
	} else if v.hasHold {
		if err := a.dir.rememberAntigravitySession(v.hold.SessionID); err != nil {
			return v, err
		}
	} else if _, err := a.dir.antigravitySession(); err != nil {
		return v, err
	}
	return v, nil
}

func (a *Antigravity) Observe(ctx context.Context) (decide.Observation, error) {
	a.setTurnEndedAt(time.Time{})
	unknown := decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown}
	if err := ctx.Err(); err != nil {
		return unknown, err
	}
	v, err := a.view()
	detail := runnerEvidence(v.st)
	unknown.Evidence = detail
	if err != nil {
		return unknown, err
	}
	if v.starting {
		return decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone, Evidence: runnerEvidence(Status{Phase: Running})}, nil
	}
	failed := decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown, Evidence: detail}
	if v.noWorker {
		if v.hasHold || v.hasOut {
			return unknown, errAntigravityRecords
		}
		return failed, nil
	}
	if v.cleared {
		detail.Source = a.evidenceSource()
		detail = evidence.Clean(detail)
		failed.Evidence = detail
		if v.hasHold && v.hold.Deferred() {
			failed.DeferredInteraction = true
		}
		return failed, nil
	}
	switch v.st.Phase {
	case NeverRun:
		return a.usageLimit(ctx, decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone, Evidence: detail}), nil
	case Running:
		return decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone, Evidence: detail}, nil
	}
	if session, err := a.dir.antigravitySession(); err == nil && a.grokHomeMoved(session) {
		failed.SessionLost = true
		return failed, nil
	}
	detail.Source = a.evidenceSource()
	detail = evidence.Clean(detail)
	failed.Evidence = detail
	if v.hasHold && v.hold.Deferred() {
		failed.DeferredInteraction = true
		return failed, nil
	}
	if v.st.Phase == Finished && v.st.ExitCodeKnown && !v.st.Incomplete && !v.st.Record.Abandoned && !v.st.Record.StartedAt.IsZero() {
		if at, ok := a.dir.FinishedAt(); ok && !at.IsZero() {
			a.setTurnEndedAt(at)
		}
	}
	returned := v.st.Phase == Finished && v.st.ExitCodeKnown && v.st.ExitCode == 0 &&
		v.hasHold && !v.hold.NeedsUser && v.hasOut && v.out.returned
	if returned {
		return a.usageLimit(ctx, decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone, Evidence: detail, TurnCompletedAt: a.dir.completedAt()}), nil
	}
	return a.classifyFailed(ctx, v, failed), nil
}

func (a *Antigravity) limits() (handshake, exit, cancel, write time.Duration) {
	clamp := func(d, def time.Duration) time.Duration {
		if d <= 0 {
			return def
		}
		return min(d, antigravityMaxLimit)
	}
	return clamp(a.cfg.HandshakeTimeout, antigravityDefaultHandshake),
		clamp(a.cfg.ExitTimeout, antigravityDefaultExit),
		clamp(a.cfg.CancelTimeout, antigravityDefaultCancel),
		clamp(a.cfg.WriteTimeout, antigravityDefaultWrite)
}

func (d Dir) pruneAntigravityTurns(keep ...string) {
	retained := map[string]bool{}
	for _, k := range keep {
		if k != "" {
			retained[k] = true
		}
	}
	turnsRoot := filepath.Join(string(d), antigravityTurnsDir)
	entries, err := os.ReadDir(turnsRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if retained[name] || !validStopID(name) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(turnsRoot, name))
	}
}

func (a *Antigravity) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(a.cfg.Command) == 0 || a.cfg.Command[0] == "" {
		return errors.New("antigravity: no ACP command is configured")
	}
	sending, err := a.holdSend()
	if err != nil {
		return err
	}
	defer sending.Release()
	v, err := a.settledView(true)
	if err != nil {
		return err
	}
	if v.noWorker && (v.hasHold || v.hasOut) {
		return errAntigravityRecords
	}
	if !v.noWorker && !v.cleared && v.st.Phase == Running {
		return adapter.ErrUnsupported{Op: fmt.Sprintf("sending to a running Antigravity turn (%s mode)", mode)}
	}
	if v.hasHold && v.hold.Deferred() {
		return errors.New("antigravity: a cancelled interaction is waiting for a person; refusing to send")
	}
	session, err := a.dir.antigravitySession()
	if err != nil {
		return err
	}
	if a.grokHomeMoved(session) {
		return errGrokHomeMoved
	}
	workdir, err := filepath.Abs(a.cfg.Workdir)
	if err != nil || a.cfg.Workdir == "" {
		return errors.New("antigravity: a working directory is required")
	}
	if _, err := acpOpenSessionFrame(session, workdir, false); err != nil {
		return errors.New("antigravity: the working directory cannot be sent")
	}
	promptSession := session
	if promptSession == "" {
		promptSession = strings.Repeat("<", 256)
	}
	if _, err := acpPromptFrame(promptSession, prompt); err != nil {
		return errors.New("antigravity: the prompt exceeds the supported message format")
	}
	turn, err := randomStopID()
	if err != nil {
		return err
	}
	stopKey, err := randomStopID()
	if err != nil {
		return err
	}
	turnDir := a.dir.antigravityTurnDir(turn)
	if err := os.MkdirAll(string(turnDir), 0o700); err != nil {
		return err
	}
	if a.cfg.Profile == ACPProfileGrok && session == "" {
		if err := a.dir.saveGrokSessionHome(grokHome(a.cfg.Env)); err != nil {
			_ = os.RemoveAll(string(turnDir))
			return errors.New("grok: could not record the GROK_HOME of the new conversation")
		}
	}
	record := func(name string, val any) error {
		b, _ := json.Marshal(val)
		if created, err := turnDir.publishAntigravityOnce(name, b); err != nil || !created {
			return errAntigravityUnconfirmed
		}
		return nil
	}
	if err := record(antigravityPendingName, struct {
		Version int    `json:"version"`
		Turn    string `json:"turn"`
		StopKey string `json:"stopKey"`
	}{1, turn, stopKey}); err != nil {
		_ = os.RemoveAll(string(turnDir))
		return errors.New("antigravity: could not record the new turn")
	}
	if err := a.dir.saveAntigravityTurn(turn); err != nil {
		_ = os.RemoveAll(string(turnDir))
		return errors.New("antigravity: could not record the new turn")
	}
	handshake, exit, cancel, write := a.limits()
	spec, _ := json.Marshal(antigravityTurnSpec{
		Turn:        turn,
		HandshakeMs: handshake.Milliseconds(),
		ExitMs:      exit.Milliseconds(),
		CancelMs:    cancel.Milliseconds(),
		WriteMs:     write.Milliseconds(),
		Model:       a.cfg.Model,
		Effort:      a.cfg.Effort,
		Profile:     a.cfg.Profile,
		SignedIn:    a.cfg.Profile == ACPProfileGrok && a.cfg.Authenticate && GrokStoredLogin(a.cfg.Env) && !a.dir.GrokAuthLatched(),
	})
	key, err := a.dir.startWithKey(a.cfg.Command, workdir, prompt, envList(a.cfg.Env), string(spec), stopKey)
	if err != nil {
		var none notSpawned
		if !errors.As(err, &none) {
			return fmt.Errorf("%w: %w", adapter.ErrSendUnconfirmed, err)
		}
		_ = record(antigravityNotStartedName, struct {
			Version int    `json:"version"`
			Turn    string `json:"turn"`
		}{1, turn})
		a.dir.pruneAntigravityTurns(turn, v.turn)
		return err
	}
	err = record(antigravityStartedName, struct {
		Version int    `json:"version"`
		Turn    string `json:"turn"`
		StopKey string `json:"stopKey"`
	}{1, turn, key})
	if err != nil {
		return fmt.Errorf("%w: %w", adapter.ErrSendUnconfirmed, err)
	}
	a.dir.pruneAntigravityTurns(turn, v.turn)
	return nil
}

func (a *Antigravity) holdSend() (*lock.Lock, error) {
	held, err := lock.AcquireNamed(string(a.dir), antigravitySendLock)
	if errors.Is(err, lock.ErrHeld) {
		return nil, errAntigravitySending
	}
	if err != nil {
		return nil, errors.New("antigravity: the send lock is unavailable" + errnoText(err))
	}
	return held, nil
}

func (a *Antigravity) Stop(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := a.dir.statusWithOutputLimit(antigravityStdoutLimit)
	if err != nil || st.Phase != Running {
		return err
	}
	if turn, ok, terr := a.dir.antigravityTurn(); terr == nil && ok {
		_, pendingKey, started, notStarted, cleared, serr := a.dir.antigravityTurnDir(turn).antigravityStart(turn)
		if serr == nil && !started && !notStarted && !cleared && pendingKey != "" && st.Record.StopKey == pendingKey {
			return a.dir.requestStop(pendingKey)
		}
	}
	return a.dir.requestStop(st.Record.StopKey)
}

func (a *Antigravity) ClearUnconfirmed(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, ok, err := a.dir.antigravityTurn(); err != nil || !ok {
		return false, errAntigravityRecords
	}
	sending, err := a.holdSend()
	if err != nil {
		return false, err
	}
	defer sending.Release()
	turn, ok, err := a.dir.antigravityTurn()
	if err != nil || !ok {
		return false, errAntigravityRecords
	}
	turnDir := a.dir.antigravityTurnDir(turn)
	_, pendingKey, started, notStarted, cleared, err := turnDir.antigravityStart(turn)
	if err != nil {
		return false, err
	}
	if started || notStarted || cleared {
		return false, nil
	}
	st, err := a.dir.statusWithOutputLimit(antigravityStdoutLimit)
	if err != nil {
		return false, errAntigravityRecords
	}
	if st.Phase == Running {
		stopKey := st.Record.StopKey
		if pendingKey != "" && stopKey == pendingKey {
			stopKey = pendingKey
		}
		if !validStopID(stopKey) {
			return false, errAntigravityUnconfirmed
		}
		if err := a.dir.requestStop(stopKey); err != nil {
			return false, err
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			st, err = a.dir.statusWithOutputLimit(antigravityStdoutLimit)
			if err != nil {
				return false, errAntigravityRecords
			}
			if st.Phase != Running {
				break
			}
			if time.Now().After(deadline) {
				return false, errAntigravityUnconfirmed
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	hold, hasHold, err := turnDir.AntigravityACPHold()
	if err != nil {
		return false, errAntigravityRecords
	}
	if hasHold {
		if hold.Turn != turn {
			return false, errAntigravityRecords
		}
		if err := a.dir.rememberAntigravitySession(hold.SessionID); err != nil {
			return false, err
		}
	}
	b, _ := json.Marshal(struct {
		Version int    `json:"version"`
		Turn    string `json:"turn"`
	}{1, turn})
	if created, err := turnDir.publishAntigravityOnce(antigravityClearedName, b); err != nil || !created {
		return false, errAntigravityRecords
	}
	return true, nil
}

func (a *Antigravity) AdoptInteraction(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	turn, ok, err := a.dir.antigravityTurn()
	if err != nil || !ok {
		return errAntigravityRecords
	}
	return a.dir.antigravityTurnDir(turn).AdoptAntigravityACPHold(turn)
}

func (a *Antigravity) TellsTurnEnd() bool { return true }

func (a *Antigravity) ConversationKey() (string, bool) {
	session, err := a.dir.antigravitySession()
	return session, err == nil
}

func (a *Antigravity) setTurnEndedAt(at time.Time) {
	if at.IsZero() {
		atomic.StoreInt64(&a.turnEndedNano, 0)
		return
	}
	if ns := at.UTC().UnixNano(); ns > 0 {
		atomic.StoreInt64(&a.turnEndedNano, ns)
		return
	}
	atomic.StoreInt64(&a.turnEndedNano, 0)
}

func (a *Antigravity) LastTurnEndedAt() (time.Time, bool) {
	ns := atomic.LoadInt64(&a.turnEndedNano)
	if ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns).UTC(), true
}
