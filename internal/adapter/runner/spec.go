package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/lock"
)

type Spec struct {
	Name         string
	Provider     string
	DefaultCLI   string
	AccountEnv   string
	SettingNames []string
	Prompt       PromptVia
	Capabilities Capabilities

	SessionTotalVersions []string

	MaxOutput       int64
	ValidSession    func(session string) bool
	Argv            func(set Settings, session, promptFile string) []string
	Read            func(turn Status) Reading
	ReadLedgerUsage func(turn Status) *adapter.TurnUsage
	ReadCrashed     bool
	identity        *identityPolicy
	missingSession  func(Status) error
	Limits          *LimitLookup
	Probe           ProbeSpec
}

type PromptVia string

const (
	PromptStdin PromptVia = "stdin"
	PromptFile  PromptVia = "file"
)

type Capabilities struct {
	RetriesItself       bool
	FailsOverItself     bool
	SchedulesItself     bool
	ChildWork           bool
	ExactResume         bool
	Stoppable           bool
	StructuredErrors    bool
	StructuredWaiting   bool
	TurnUsage           bool
	CumulativeTurnUsage bool
	TurnSpend           bool
	TellsTurnEnd        bool
	ReportsReset        bool
}

type Settings struct {
	CLI       string
	Workdir   string
	Model     string
	Env       map[string]string
	Options   map[string]string
	ExtraArgs []string
	AddDirs   []string
	Unset     []string
}

type Reading struct {
	Session            string
	UnsafeSession      bool
	Completed          bool
	EndedNormally      bool
	Waiting            bool
	Class              decide.ErrorClass
	Unfamiliar         decide.UnfamiliarError
	ResetsAt           *time.Time
	Evidence           evidence.Detail
	Usage              *adapter.TurnUsage
	CostUSD            *float64
	Models             map[string]ModelCost
	TurnTokens         float64
	SessionTokens      float64
	NoUsage            string
	CapCrossedAtOnce   bool
	CredentialSource   string
	UnrecognizedShapes []adapter.UnrecognizedShape
}

type Limits struct {
	Blocked     bool
	ReachedType string
	ResetsAt    time.Time
	Windows     []LimitWindow
}

type LimitWindow struct {
	Name        string
	UsedPercent int
	ResetsAt    time.Time
}

type UsageReading struct {
	Key      string
	Used     float64
	ResetsAt *time.Time
	Status   string
}

type LimitLookup struct {
	Read                         func(ctx context.Context, cli string, env []string) (Limits, error)
	UsageSource                  string
	EvidenceSource, EvidenceCode string
	ProbeDetail                  string
}

type ProbeSpec struct {
	Command     func(p ProbeRequest) (argv []string, stdin string)
	Usage       func(stdout []byte) []UsageReading
	UsageSource string
	Judge       func(stdout []byte, exitCode int) ProbeVerdict
	Trim        func(stdout []byte) []byte
}

type ProbeRequest struct {
	CLI        string
	Model      string
	Prompt     string
	PromptFile string
}

type ProbeVerdict struct {
	OK                  bool
	Class               decide.ErrorClass
	Detail              string
	CredentialExpiresAt *time.Time
	ResetsAt            *time.Time
}

func (s *Spec) ObservationInputs() []string {
	in := []string{"ErrorClass", "Evidence", "State"}
	switch s.Name {
	case "claude":
		in = append(in, "LimitWindow", "MoveLoginBlocked", "MoveWindows")
	case "codex":
		in = append(in, "LimitWindow", "MoveLoginBlocked")
	}
	if s.Capabilities.StructuredWaiting {
		in = append(in, "DeferredInteraction")
	}
	if s.Limits != nil || s.Capabilities.ReportsReset {
		in = append(in, "ResetsAt")
	}
	if s.ValidSession != nil || s.Capabilities.ExactResume {
		in = append(in, "SessionLost")
	}
	if s.Capabilities.TellsTurnEnd {
		in = append(in, "TurnCompletedAt")
	}
	if s.Capabilities.StructuredErrors {
		in = append(in, "Unfamiliar")
	}
	sort.Strings(in)
	return in
}

func (s *Spec) Abilities() (can, cannot []string) {
	add := func(ok bool, yes, no string) {
		if ok {
			can = append(can, yes)
		} else {
			cannot = append(cannot, no)
		}
	}
	can = append(can, "start a turn with the prompt passed by "+string(s.Prompt))
	add(s.Capabilities.ExactResume, "continue the same session on later turns", "continue a session: every turn starts a new one")
	add(s.Capabilities.Stoppable, "stop a running turn", "stop a running turn")
	add(s.Capabilities.StructuredErrors, "classify a failed turn from its declared codes", "classify a failed turn: every failure is unknown")
	add(s.Capabilities.TellsTurnEnd, "tell a turn that finished from one that only stopped", "tell a turn that finished from one that only stopped")
	add(s.Capabilities.StructuredWaiting, "hold for a person when a turn ends waiting on one", "tell that a turn is waiting on a person")
	add(s.Probe.Command != nil, "check the account and model with a probe, so it can be a fallback", "check the account and model: it cannot be a fallback without a command probe")
	add(s.Limits != nil, "ask whether an unclassified failure is a usage limit", "tell a usage limit from another failure unless a declared code says so")
	add(s.MaxOutput > 0, "bound the output it reads", "bound the output it reads")
	add(s.Capabilities.ChildWork, "see work that outlives a turn", "see work that outlives a turn")
	add(s.Capabilities.RetriesItself || s.Capabilities.FailsOverItself || s.Capabilities.SchedulesItself, "defer to the agent's own retries, failover or scheduling", "know whether the agent retries, fails over or schedules itself")
	return can, cannot
}

var specs = []*Spec{claudeSpec, codexSpec}

func Specs() []*Spec { return append([]*Spec(nil), specs...) }

func SpecFor(name string) (*Spec, bool) {
	for _, s := range specs {
		if s.Name == name {
			return s, true
		}
	}
	return nil, false
}

func SpecForProvider(provider string) (*Spec, bool) {
	for _, s := range specs {
		if s.Provider == provider {
			return s, true
		}
	}
	return nil, false
}

func KeepsSessionFile(adapterName string) bool {
	_, ok := SpecFor(adapterName)
	return ok || adapterName == "cursor"
}

type unrecognizedShapesBox struct {
	mu    sync.Mutex
	items []adapter.UnrecognizedShape
}

type credentialSourceBox struct {
	mu    sync.Mutex
	value string
}

type Headless struct {
	spec *Spec
	set  Settings
	dir  Dir

	capped           bool
	underCheck       bool
	turnEndedNano    int64
	shapes           *unrecognizedShapesBox
	credentialSource *credentialSourceBox
}

var _ adapter.UnrecognizedShapeReader = (*Headless)(nil)
var _ adapter.CredentialSourceReader = (*Headless)(nil)

func New(a config.Agent, dir string) (h *Headless, ok bool) {
	spec, set, ok := Resolve(a)
	if !ok || (spec.Prompt != PromptStdin && spec.Prompt != PromptFile) {
		return nil, false
	}
	return &Headless{spec: spec, set: set, dir: Dir(dir), shapes: &unrecognizedShapesBox{}, credentialSource: &credentialSourceBox{}}, true
}

func Resolve(a config.Agent) (*Spec, Settings, bool) {
	if a.Adapter == config.CustomAdapter {
		if a.Custom == nil {
			return nil, Settings{}, false
		}
		spec, set := specFromDefinition(*a.Custom)
		return spec, set, true
	}
	spec, ok := SpecFor(a.Adapter)
	if !ok {
		return nil, Settings{}, false
	}
	read, ok := builtinSettings[spec.Name]
	if !ok {
		return nil, Settings{}, false
	}
	set, ok := read(a)
	return spec, set, ok
}

var builtinSettings = map[string]func(config.Agent) (Settings, bool){
	"claude": claudeSettings,
	"codex":  codexSettings,
}

func (h *Headless) Name() string { return h.spec.Name }

func (h *Headless) Spec() *Spec { return h.spec }

func (h *Headless) Args() []string {
	session, _ := h.session()
	return h.spec.Argv(h.set, session, h.dir.path("prompt"))
}

func (h *Headless) status() (st Status, unread bool, err error) {
	st, err = h.dir.statusWithOutputLimit(h.spec.MaxOutput)
	if errors.Is(err, errOutputOverLimit) {
		st.Stdout = nil
		return st, true, nil
	}
	return st, false, err
}

func (h *Headless) session() (session string, lost bool) {
	s := h.dir.Session()
	if s != "" && h.spec.ValidSession != nil && !h.spec.ValidSession(s) {
		return "", true
	}
	return s, false
}

func (h *Headless) needsSessionRecovery(st Status, reset bool) bool {
	session, lost := h.session()
	return sessionRecoveryRequired(h.spec, st, sendIdentity{session: session, lost: lost, reset: reset})
}

var afterResetSample, beforeSessionCommit, afterSessionCommit func()

func (h *Headless) ConversationKey() (string, bool) {
	if !h.spec.Capabilities.ExactResume {
		return "", true
	}
	s, lost := h.session()
	if lost {
		return "", true
	}
	return s, true
}

func (h *Headless) ResetSession() (had bool, err error) {
	guard, err := lock.AcquireNamed(string(h.dir), turnLock)
	if errors.Is(err, lock.ErrHeld) {
		return false, ErrTurnRunning
	}
	if err != nil {
		return false, err
	}
	defer guard.Release()
	st, err := h.dir.sampleStatus(h.spec.MaxOutput, guard)
	if errors.Is(err, errOutputOverLimit) {
		err = nil
	}
	if err != nil {
		return false, err
	}
	if afterResetSample != nil {
		afterResetSample()
	}
	if st.Phase == Running {
		return false, ErrTurnRunning
	}
	return h.dir.resetSession(st)
}

var ErrTurnRunning = errors.New("a turn is running or its state is busy")

var errSessionLost = errors.New("the saved session is not usable; refusing to start a new conversation in its place")

func (h *Headless) Observe(ctx context.Context) (decide.Observation, error) {
	return h.observeTurn(ctx, false, true)
}

func (h *Headless) ObserveForLaneMoves(ctx context.Context) (decide.Observation, error) {
	return h.observeTurn(ctx, true, true)
}

func (h *Headless) ObserveRecordedTurn(ctx context.Context) (decide.Observation, error) {
	return h.observeTurn(ctx, true, false)
}

func (h *Headless) observeTurn(ctx context.Context, scope, lookup bool) (obs decide.Observation, err error) {
	h.setTurnEndedAt(time.Time{})
	h.setUnrecognizedShapes(nil)
	h.setCredentialSource("")
	var guard *lock.Lock
	st, err := h.dir.sampleStatusRetained(h.spec.MaxOutput, nil, &guard)
	defer func() { guard.Release() }()
	unread := errors.Is(err, errOutputOverLimit)
	if unread {
		st.Stdout, err = nil, nil
	}
	if err != nil {
		return decide.Observation{State: decide.Unknown}, err
	}
	reset := false
	if st.Phase != NeverRun && st.Phase != Running {
		reset, err = h.dir.sessionWasReset(st.Record)
		if err != nil {
			return decide.Observation{State: decide.Unknown}, err
		}
	}
	sessionLost := h.needsSessionRecovery(st, reset)
	defer func() {
		if obs.Evidence.Source == "" {
			obs.Evidence = runnerEvidence(st)
		}
		if sessionLost && err == nil && st.Phase != Running {
			obs.SessionLost = true
		}
	}()
	switch st.Phase {
	case NeverRun:
		return decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone}, nil
	case Running:
		return decide.Observation{State: decide.Active, ErrorClass: decide.ErrNone}, nil
	case Crashed:
		return decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, nil
	}
	if unread {
		return decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, nil
	}
	r, _ := readStoppedTurn(h.spec, st)
	if beforeSessionCommit != nil {
		beforeSessionCommit()
	}
	if err := h.dir.sameGeneration(st); err != nil {
		return decide.Observation{State: decide.Unknown}, err
	}
	h.setUnrecognizedShapes(r.UnrecognizedShapes)
	h.setCredentialSource(r.CredentialSource)
	if !reset {
		id, err := admitTurnIdentity(h.spec, h.dir, r)
		if err != nil {
			return decide.Observation{State: decide.Unknown}, err
		}
		if err := h.dir.restoreCompletedSession(id.session); err != nil {
			return decide.Observation{State: decide.Unknown}, err
		}
	}
	sessionLost = h.needsSessionRecovery(st, reset)
	if st.ExitCodeKnown && !st.Incomplete && !st.Record.Abandoned && !st.Record.StartedAt.IsZero() {
		if at, ok := h.dir.FinishedAt(); ok && !at.IsZero() {
			h.setTurnEndedAt(at)
		}
	}
	guard.Release()
	guard = nil
	waiting := h.waiting(r) && !h.dir.waitAdopted(st.Record)
	if r.Completed {
		obs := decide.Observation{State: decide.Idle, ErrorClass: decide.ErrNone, DeferredInteraction: waiting, Evidence: r.Evidence}
		if h.spec.Capabilities.TellsTurnEnd && r.EndedNormally {
			obs.TurnCompletedAt = h.dir.completedAt()
		}
		return obs, nil
	}
	obs = decide.Observation{State: decide.Error, ErrorClass: r.Class, Unfamiliar: r.Unfamiliar, DeferredInteraction: waiting, Evidence: r.Evidence}
	if r.Class == decide.ErrRateLimit && r.ResetsAt != nil && !r.ResetsAt.IsZero() {
		obs.ResetsAt = r.ResetsAt.UTC()
	}
	if scope && obs.ErrorClass == decide.ErrRateLimit && h.spec.Name == "claude" {
		claudeMoveScope(&obs, st, r.Session)
	}
	if l := h.spec.Limits; lookup && l != nil && (obs.ErrorClass == decide.ErrUnknown || scope && obs.ErrorClass == decide.ErrRateLimit) && !sessionLost {
		limits, err := l.Read(ctx, h.set.CLI, envList(h.set.Env))
		if scope {
			codexMoveScope(&obs, limits, err)
		}
		if err == nil && limits.Blocked {
			if obs.ErrorClass != decide.ErrUnknown {
				if !limits.ResetsAt.IsZero() {
					obs.ResetsAt = limits.ResetsAt
				}
				return obs, nil
			}
			obs.ErrorClass, obs.ResetsAt = decide.ErrRateLimit, limits.ResetsAt
			obs.Evidence = evidence.Clean(evidence.Detail{Source: l.EvidenceSource, Code: l.EvidenceCode, ExitCode: runnerEvidence(st).ExitCode})
		}
	}
	return obs, nil
}

func (h *Headless) waiting(r Reading) bool {
	return r.Waiting && h.spec.Capabilities.StructuredWaiting
}

func (h *Headless) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	return h.sendTurn(ctx, prompt, mode, "", time.Time{}, nil)
}

func (h *Headless) StartFreshLane(ctx context.Context, prompt string, allowed func() bool) error {
	if allowed == nil {
		return errors.New("runner: missing lane start check")
	}
	return h.sendTurn(ctx, prompt, adapter.ModeAuto, "", time.Time{}, func([]string) bool {
		return allowed() && !h.dir.LaneStopRequested()
	})
}

func (h *Headless) ResumeLimited(ctx context.Context, prompt, session string, turn time.Time, allowed func([]string) bool) error {
	if allowed == nil || session == "" || turn.IsZero() {
		return errors.New("runner: missing lane resume details")
	}
	return h.sendTurn(ctx, prompt, adapter.ModeAuto, session, turn, allowed)
}

func (h *Headless) sendTurn(ctx context.Context, prompt string, mode adapter.Mode, expected string, turn time.Time, allowed func([]string) bool) error {
	st, unread, err := h.status()
	if err != nil {
		return err
	}
	if st.Phase == Running {
		return adapter.ErrUnsupported{Op: fmt.Sprintf("sending to a running headless turn (%s mode)", mode)}
	}
	if beforeSessionCommit != nil {
		beforeSessionCommit()
	}
	guard, err := acquireTurnLock(string(h.dir))
	if err != nil {
		return err
	}
	defer guard.Release()
	if err := h.dir.sameGeneration(st); err != nil {
		return err
	}
	reset, err := h.dir.sessionWasReset(st.Record)
	if err != nil {
		return err
	}
	if expected == "" && allowed != nil {
		id, err := h.dir.InspectSession()
		if err != nil || id != "" || st.Phase != NeverRun || reset || h.dir.LaneStopRequested() {
			return errors.New("runner: the lane needs a fresh turn folder")
		}
	}
	var windows []string
	if expected != "" {
		st, err = h.dir.sampleStatus(h.spec.MaxOutput, guard)
		if err != nil {
			return err
		}
		current, err := h.dir.InspectSession()
		if err != nil || current != expected || st.Phase != Finished || !st.Record.StartedAt.Equal(turn) || unread || reset || !st.ExitCodeKnown || st.Record.Abandoned || st.Incomplete {
			return errors.New("runner: the lane turn or session changed")
		}
		var strict bool
		windows, strict = LimitedTurnWindows(st, h.spec.Name, expected)
		reading, ok := readStoppedTurn(h.spec, st)
		if !strict || !ok || reading.Completed || reading.Session != expected || reading.Class != decide.ErrRateLimit {
			return errors.New("runner: no matching usage limit on the failed turn")
		}
	}
	if st.Phase == Finished && !unread && !reset {
		r, _ := readStoppedTurn(h.spec, st)
		id, err := admitTurnIdentity(h.spec, h.dir, r)
		if err != nil {
			return err
		}
		if err := h.dir.SaveSession(id.session); err != nil {
			return err
		}
	}
	session, lost := h.session()
	if err := admitSendIdentity(h.spec, st, sendIdentity{session: session, lost: lost, reset: reset}); err != nil {
		return err
	}
	if allowed != nil && session != expected {
		return errors.New("runner: lane session changed")
	}
	argv := h.spec.Argv(h.set, session, h.dir.path("prompt"))
	if afterSessionCommit != nil {
		afterSessionCommit()
	}
	if h.spec.AccountEnv != "" {
		h.dir.recordSessionHome(h.spec.AccountEnv, h.set.Env)
	}
	key := ""
	if h.spec.Capabilities.TurnSpend {
		if key, err = randomStopID(); err != nil {
			return err
		}
		h.dir.keepSessionCost(st, h.sessionCostForNext(ctx, st, session, key))
	}
	if h.spec.Capabilities.CumulativeTurnUsage && session != "" {
		if key == "" {
			if key, err = randomStopID(); err != nil {
				return err
			}
		}
		h.dir.noteCumulativeResume(session, key)
	}
	var canStart func() bool
	if allowed != nil {
		canStart = func() bool { return ctx.Err() == nil && allowed(windows) }
	}
	_, err = h.dir.startTurnGuarded(argv, h.set.Workdir, prompt, withUnset(envList(h.set.Env), h.set.Unset), "", h.spec.Prompt == PromptFile, guard, key, h.spec.Capabilities.Stoppable, canStart)
	return err
}

func (h *Headless) LatestTurnUsage() (adapter.TurnUsage, bool) {
	if !h.spec.Capabilities.TurnUsage {
		return adapter.TurnUsage{}, false
	}
	st, unread, err := h.status()
	if err != nil || unread || st.Phase != Finished || st.Incomplete || st.Record.StartedAt.IsZero() {
		return adapter.TurnUsage{}, false
	}
	r := h.spec.Read(st)
	if r.Usage == nil {
		return adapter.TurnUsage{}, false
	}
	u := *r.Usage
	sum := sha256.Sum256([]byte(waitKey(st.Record)))
	id := hex.EncodeToString(sum[:16])
	if h.spec.Capabilities.CumulativeTurnUsage {
		delta, ok := h.cumulativeTurnUsageDelta(st, r, id, u)
		delta.Input = withoutCountedParts(delta.Input, delta.CachedInput)
		delta.Output = withoutCountedParts(delta.Output, delta.ReasoningOutput)
		return delta, ok
	}
	u.ID = id
	return u, true
}

func (h *Headless) LatestLedgerTurnUsage() (adapter.TurnUsage, bool) {
	if h.spec.Capabilities.TurnUsage {
		return h.LatestTurnUsage()
	}
	if h.spec.ReadLedgerUsage == nil {
		return adapter.TurnUsage{}, false
	}
	st, unread, err := h.status()
	if err != nil || unread || st.Phase != Finished || st.Incomplete || st.Record.StartedAt.IsZero() {
		return adapter.TurnUsage{}, false
	}
	u := h.spec.ReadLedgerUsage(st)
	if u == nil {
		return adapter.TurnUsage{}, false
	}
	out := *u
	if h.spec.Capabilities.TurnSpend {
		out.CostUSD = h.dir.sessionCostBefore(st).ledgerCost(h.spec.Read(st))
	}
	sum := sha256.Sum256([]byte(waitKey(st.Record)))
	out.ID = hex.EncodeToString(sum[:16])
	return out, true
}

func (h *Headless) LatestTurnSpend() (adapter.TurnSpend, bool) {
	if !h.spec.Capabilities.TurnSpend {
		return adapter.TurnSpend{}, false
	}
	st, _, err := h.status()
	if err != nil || st.Record.StartedAt.IsZero() || (st.Phase != Finished && st.Phase != Crashed) {
		return adapter.TurnSpend{}, false
	}
	out := adapter.TurnSpend{ID: turnID(st.Record), EndedAt: st.Record.StartedAt}
	if at, ok := h.dir.FinishedAt(); ok && st.Phase == Finished {
		out.EndedAt = at
	}
	if st.Phase == Finished {
		r := h.spec.Read(st)
		if r.CostUSD != nil {
			out.NoUsage = r.NoUsage
		}
		out.CostUSD, out.Basis, out.Counted = h.dir.sessionCostBefore(st).turnCost(r, h.spec.SessionTotalVersions)
	}
	return out, true
}

func (h *Headless) TurnRunning() (bool, error) {
	st, _, err := h.status()
	return err == nil && st.Phase == Running, err
}

func (h *Headless) CapTurn(usd float64) {
	if !h.spec.Capabilities.TurnSpend {
		return
	}
	h.capped = true
	options := map[string]string{}
	for k, v := range h.set.Options {
		options[k] = v
	}
	if own, err := strconv.ParseFloat(options["max_budget_usd"], 64); err != nil || own > usd {
		options["max_budget_usd"] = strconv.FormatFloat(usd, 'f', 2, 64)
	}
	h.set.Options = options
}

func turnID(rec Record) string {
	sum := sha256.Sum256([]byte(waitKey(rec)))
	return hex.EncodeToString(sum[:12])
}

func (h *Headless) TellsTurnEnd() bool { return h.spec.Capabilities.TellsTurnEnd }

func (h *Headless) setTurnEndedAt(at time.Time) {
	if at.IsZero() {
		atomic.StoreInt64(&h.turnEndedNano, 0)
		return
	}
	if ns := at.UTC().UnixNano(); ns > 0 {
		atomic.StoreInt64(&h.turnEndedNano, ns)
		return
	}
	atomic.StoreInt64(&h.turnEndedNano, 0)
}

func (h *Headless) LastTurnEndedAt() (time.Time, bool) {
	ns := atomic.LoadInt64(&h.turnEndedNano)
	if ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns).UTC(), true
}

func (h *Headless) setUnrecognizedShapes(shapes []adapter.UnrecognizedShape) {
	if h.shapes == nil {
		return
	}
	h.shapes.mu.Lock()
	if len(shapes) == 0 {
		h.shapes.items = nil
	} else {
		h.shapes.items = append([]adapter.UnrecognizedShape(nil), shapes...)
	}
	h.shapes.mu.Unlock()
}

func (h *Headless) UnrecognizedShapes() []adapter.UnrecognizedShape {
	if h.shapes == nil {
		return nil
	}
	h.shapes.mu.Lock()
	defer h.shapes.mu.Unlock()
	if len(h.shapes.items) == 0 {
		return nil
	}
	return append([]adapter.UnrecognizedShape(nil), h.shapes.items...)
}

func (h *Headless) setCredentialSource(source string) {
	if h.credentialSource == nil {
		return
	}
	h.credentialSource.mu.Lock()
	h.credentialSource.value = source
	h.credentialSource.mu.Unlock()
}

func (h *Headless) LastCredentialSource() string {
	if h.credentialSource == nil {
		return ""
	}
	h.credentialSource.mu.Lock()
	defer h.credentialSource.mu.Unlock()
	return h.credentialSource.value
}

func (h *Headless) LastTurn() (string, bool) {
	rec, err := h.dir.record()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", true
	case err != nil || rec.StartedAt.IsZero():
		return "", false
	}
	return turnID(rec), true
}

func (h *Headless) AdoptInteraction(ctx context.Context) error {
	st, _, err := h.status()
	if err != nil || st.Phase != Finished {
		return err
	}
	return h.dir.adoptWait(st.Record)
}

func (h *Headless) Stop(ctx context.Context) error {
	if !h.spec.Capabilities.Stoppable {
		return adapter.ErrUnsupported{Op: "stopping a " + h.spec.Name + " turn"}
	}
	return h.dir.Stop()
}
