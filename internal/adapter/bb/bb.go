package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/winbatch"
)

type Adapter struct {
	cfg            config.BB
	stateDir       string
	lanePages      int
	lanesFile      string
	mem            *Cursor
	Timeout        time.Duration
	run            func(ctx context.Context, stdin string, args ...string) ([]byte, error)
	now            func() time.Time
	activeChildIDs []string
	directChildren *decide.DirectChildren
	retryEvidence  map[string]laneEvidence
	childTitles    map[string]string
	turnEndedAt    time.Time
	childProviders map[string]string
	lanes          map[string]laneSummary
	laneKey        []byte
	cliPath        string
	searchPath     string
	hostID         string
	providerID     string
	signalExits    int
	execMu         sync.Mutex
	shapes         []adapter.UnrecognizedShape
}

func (a *Adapter) CLIPath() string {
	a.execMu.Lock()
	defer a.execMu.Unlock()
	return a.cliPath
}

func New(cfg config.BB) *Adapter {
	if cfg.CLI == "" {
		cfg.CLI = config.DefaultBBCLI
	}
	a := &Adapter{cfg: cfg, Timeout: 30 * time.Second, now: time.Now}
	a.run = a.exec
	return a
}

func NewWithRunner(cfg config.BB, run func(ctx context.Context, stdin string, args ...string) ([]byte, error)) *Adapter {
	a := New(cfg)
	a.run = run
	return a
}

func (a *Adapter) WithStateDir(dir string) *Adapter {
	a.stateDir = dir
	return a
}

func (a *Adapter) Name() string { return "bb" }

func (a *Adapter) ConversationKey() (string, bool) { return a.cfg.Thread, a.cfg.Thread != "" }

type envelope struct {
	OK    *bool `json:"ok"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

type showResponse struct {
	Thread *struct {
		Status         string `json:"status"`
		Title          string `json:"title"`
		ProviderID     string `json:"providerId"`
		Queued         int    `json:"queuedMessageCount"`
		BackgroundJobs int    `json:"activeBackgroundAgentCount"`
		ArchivedAt     any    `json:"archivedAt"`
		DeletedAt      any    `json:"deletedAt"`
	} `json:"thread"`
	Environment *struct {
		HostID string `json:"hostId"`
	} `json:"environment"`
}

func (a *Adapter) Observe(ctx context.Context) (decide.Observation, error) {
	a.shapes = nil
	unknown := decide.Observation{State: decide.Unknown}
	out, err := a.showThread(ctx, a.cfg.Thread)
	if code, ok := envelopeError(out); ok {
		if code == "thread_not_found" {
			return decide.Observation{State: decide.Unknown, Gone: true}, nil
		}
		return unknown, fmt.Errorf("bb thread show: %s", code)
	}
	if err != nil {
		return unknown, fmt.Errorf("bb thread show: %w", err)
	}
	a.checkThreadFormat(out)
	var resp showResponse
	if err := json.Unmarshal(out, &resp); err != nil || resp.Thread == nil {
		return unknown, errors.New("bb thread show: unexpected JSON")
	}
	if resp.Environment != nil && IsSafeHostToken(resp.Environment.HostID) {
		a.hostID = resp.Environment.HostID
	}
	t := resp.Thread
	a.providerID = ""
	if IsSafeHostToken(t.ProviderID) {
		a.providerID = t.ProviderID
	}
	obs := decide.Observation{
		Evidence:   evidence.Clean(evidence.Detail{Source: "bb_status"}),
		State:      adapter.ParseState(t.Status),
		ErrorClass: decide.ErrNone,
		Queued:     t.Queued,
		Background: t.BackgroundJobs,
		Gone:       t.ArchivedAt != nil || t.DeletedAt != nil,
		Title:      t.Title,
	}
	if obs.Gone {
		return obs, nil
	}
	obs.ActiveChildren, obs.ChildrenUnverified, obs.AwaitingChildren, obs.ErroredChildren, obs.HealthyChildren = a.childWork(ctx)
	obs.DirectChildren = a.directChildren
	obs.ActiveChildIDs = a.activeChildIDs
	obs.ChildTitles = a.childTitles
	if len(obs.AwaitingChildren) > 0 {
		if obs.State == decide.Error {
			obs.ErrorClass = decide.ErrUnknown
		}
		return obs, nil
	}
	sig := a.signals(ctx)
	a.turnEndedAt = time.Time{}
	if sig.ok {
		a.turnEndedAt = sig.turnEndedAt
		if a.TellsTurnEnd() {
			obs.TurnCompletedAt = sig.turnCompletedAt
		}
		obs.ModelFallback = sig.fallbackSeq
		obs.ChildOutcome = sig.childOutcome
		obs.Turns = &decide.TurnCounts{Requests: sig.turnRequests, Starts: sig.turnStarts, CompletedNotices: sig.completedNotices}
	}
	if sig.ok && sig.hasError {
		obs.Evidence = sig.evidence
	} else if !sig.ok {
		obs.Evidence = evidence.Clean(evidence.Detail{})
	}
	if obs.State != decide.Stopping {
		obs.AwaitingInput = a.pendingInteraction(ctx, sig)
	}
	if obs.State == decide.Active || obs.State == decide.Error || obs.State == decide.Idle {
		obs.RetryUnverified = !sig.ok || (obs.State == decide.Active && sig.retryUnknown)
		obs.RetryKnown = sig.ok && (!sig.hasError || !sig.retryUnknown || obs.State == decide.Idle)
	}
	if obs.State == decide.Active || obs.State == decide.Error {
		obs.Retrying = sig.ok && sig.willRetry
		if obs.Retrying && a.retryExpired(obs.State, sig) {
			obs.Retrying, obs.RetryExpired = false, true
		}
		if obs.Retrying && obs.State == decide.Error && decide.RetryNoticeDead(a.retryService(ctx, a.cfg.Thread, sig.turnStartedMs, sig.turnRequestKey)) {
			obs.Retrying, obs.RetryExpired, obs.RetryDeclined = false, true, true
		}
		if sig.ok && sig.hasError {
			obs.ErrorClass = sig.class
		}
	}
	if obs.State == decide.Active && sig.ok && sig.turnStartSeq > 0 {
		obs.Turn = &decide.TurnActivity{ID: fmt.Sprintf("%s/bb-turn-%d", a.cfg.Thread, sig.turnStartSeq), LastActivityAt: sig.lastEventAt, ToolsRunning: sig.toolsRunning}
	}
	obs.TurnUnknown = obs.State == decide.Active && !sig.ok
	if obs.State != decide.Error && obs.State != decide.Idle {
		return obs, nil
	}
	if obs.State == decide.Error {
		obs.ErrorClass = sig.class
		if sig.unfamiliar != nil && sig.class == decide.ErrUnknown && !(sig.blocked && sig.resetsAt.After(a.now())) {
			obs.Unfamiliar = a.unfamiliarError(ctx, *sig.unfamiliar, sig.providerThread)
		}
		if sig.ok && sig.turnStartSeq > 0 {
			obs.ErrorTurn = fmt.Sprintf("%s/bb-turn-%d", a.cfg.Thread, sig.turnStartSeq)
			obs.ErrorTurnOutput = sig.turnOutput
		}
	}
	if sig.blocked && sig.resetsAt.After(a.now()) {
		if obs.State == decide.Idle {
			obs.State = decide.Error
		}
		if obs.ErrorClass == decide.ErrUnknown || obs.ErrorClass == decide.ErrNone || obs.ErrorClass == decide.ErrNetwork {
			obs.ErrorClass = decide.ErrRateLimit
			if sig.ok {
				obs.Evidence = evidence.Clean(evidence.Detail{Source: "bb_rate_limits", Code: "subscription_window_blocked"})
			}
		}
	}
	if obs.ErrorClass == decide.ErrRateLimit && sig.resetsAt.After(a.now()) {
		obs.ResetsAt, obs.LimitWindow, obs.LimitModel = sig.resetsAt, sig.window, sig.limitModel
	}
	obs.TurnModel = sig.model
	obs.NoResetLimit = obs.State == decide.Error && obs.ErrorClass == decide.ErrRateLimit && obs.ResetsAt.IsZero() && sig.limitWithoutReset()
	return obs, nil
}

const DefaultRetrySignalTTL = 15 * time.Minute

func (a *Adapter) retryExpired(state decide.State, sig signals) bool {
	ttl := a.cfg.RetrySignalTTL.Duration
	if ttl <= 0 {
		ttl = DefaultRetrySignalTTL
	}
	at := sig.retryAt
	if state == decide.Active {
		at = sig.lastEventAt
	}
	if sig.class == decide.ErrRateLimit && sig.resetsAt.After(at) {
		at = sig.resetsAt
	}
	return at.IsZero() || a.now().Sub(at) > ttl
}

func (a *Adapter) CheckAt(t time.Time) { a.now = func() time.Time { return t } }

func (a *Adapter) TellsTurnEnd() bool { return a.providerID == "codex" }

func (a *Adapter) LastTurnEndedAt() (time.Time, bool) {
	return a.turnEndedAt, !a.turnEndedAt.IsZero()
}

type signals struct {
	turnEndedAt      time.Time
	turnCompletedAt  time.Time
	retryAt          time.Time
	lastEventAt      time.Time
	evidence         evidence.Detail
	hasError         bool
	class            decide.ErrorClass
	unfamiliar       *errorSignal
	providerThread   string
	willRetry        bool
	retryUnknown     bool
	blocked          bool
	resetsAt         time.Time
	window           decide.LimitWindow
	limitModel       string
	limitSeq         int64
	turnSeq          int64
	model            string
	pending          bool
	ok               bool
	turnStartedMs    int64
	turnRequestKey   string
	turnStartSeq     int64
	turnOutput       bool
	toolsRunning     bool
	fallbackSeq      int64
	childOutcome     int64
	turnRequests     int64
	turnStarts       int64
	completedNotices int64
}

func (s signals) limitWithoutReset() bool {
	if !s.ok || !s.hasError || s.class != decide.ErrRateLimit || s.turnStartSeq == 0 || s.turnSeq != s.turnStartSeq {
		return false
	}
	reported := s.blocked && s.limitSeq >= s.turnStartSeq
	return !reported || s.resetsAt.IsZero() && !s.window.AllModels()
}

func (a *Adapter) signals(ctx context.Context) signals {
	c, ok := a.scan(ctx)
	blocked, resetsAt, window := c.limitReading()
	s := signals{class: decide.ErrUnknown, ok: ok, blocked: blocked, resetsAt: resetsAt, window: window, limitModel: c.LimitModel, limitSeq: c.LimitSeq, turnSeq: c.TurnSeq, model: c.Model, pending: len(c.Pending) > 0, lastEventAt: c.LastEventAt, turnEndedAt: c.TurnEndedAt, turnCompletedAt: c.TurnCompletedAt, turnStartedMs: c.TurnStartedMs, turnRequestKey: c.TurnRequestKey,
		turnStartSeq: c.TurnStartSeq, turnOutput: c.TurnStartSeq > 0 && c.OutputTurnSeq == c.TurnStartSeq, toolsRunning: c.ToolsUncertain || len(c.OpenTools) > 0, fallbackSeq: c.FallbackSeq, childOutcome: c.ChildOutcomeSeq,
		turnRequests: c.TurnRequests, turnStarts: c.TurnStarts, completedNotices: c.CompletedNotices}
	if c.CompletedNotices > 0 {
		s.childOutcome = c.OpenOutcomeSeq
	}
	if c.Error != nil {
		s.hasError = true
		s.evidence = evidence.Clean(c.Error.Evidence)
		if s.evidence.Source == "unavailable" {
			s.evidence = evidence.Clean(evidence.Detail{Source: "bb_error_summary"})
		}
		s.class, s.willRetry = c.Error.Class, c.Error.WillRetry
		s.unfamiliar, s.providerThread = c.Error, c.ProviderThread
		s.retryUnknown = !c.Error.RetryKnown
		s.retryAt = c.Error.At
	}
	return s
}

func rateLimits(raw json.RawMessage) (bool, time.Time, decide.LimitWindow, *sharedLimit) {
	var d struct {
		RateLimits struct {
			Status        string  `json:"status"`
			ReachedReason *string `json:"reachedReason"`
			Windows       []struct {
				Status      string `json:"status"`
				ResetsAtMs  int64  `json:"resetsAtMs"`
				ProviderKey string `json:"providerKey"`
				Label       string `json:"label"`
			} `json:"windows"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(raw, &d) != nil || d.RateLimits.Status != "blocked" {
		return false, time.Time{}, decide.LimitWindow{}, nil
	}
	var latest time.Time
	key, label, reason := "", "", ""
	if d.RateLimits.ReachedReason != nil {
		reason = *d.RateLimits.ReachedReason
	}
	var shared *sharedLimit
	for _, w := range d.RateLimits.Windows {
		if own := decide.CleanLimitWindow(w.ProviderKey, w.Label, ""); w.Status == "blocked" && own.AllModels() {
			at := time.Time{}
			if w.ResetsAtMs > 0 {
				at = time.UnixMilli(w.ResetsAtMs)
			}
			if shared == nil || at.After(shared.ResetsAt) {
				shared = &sharedLimit{ResetsAt: at, Window: own}
			}
		}
		if w.Status == "blocked" && w.ResetsAtMs > 0 {
			if t := time.UnixMilli(w.ResetsAtMs); t.After(latest) {
				latest, key, label = t, w.ProviderKey, w.Label
			}
		}
	}
	return true, latest, decide.CleanLimitWindow(key, label, reason), shared
}

func httpCode(p *int) string {
	if p == nil {
		return ""
	}
	return fmt.Sprint(*p)
}

func firstKnown(codes ...string) decide.ErrorClass { return adapter.Classify(codes...) }

func (a *Adapter) pendingInteraction(ctx context.Context, sig signals) bool {
	if out, err := a.run(ctx, "", "thread", "interactions", "list", a.cfg.Thread, "--json"); err == nil {
		var items []struct {
			Status *string `json:"status"`
		}
		if json.Unmarshal(out, &items) == nil {
			for _, it := range items {
				if it.Status == nil || *it.Status == "pending" {
					return true
				}
			}
			return false
		}
	}
	return sig.pending
}

func (a *Adapter) Send(ctx context.Context, prompt string, mode adapter.Mode) error {
	return a.call(ctx, prompt, "thread", "tell", a.cfg.Thread, "--message-file", "-", "--mode", string(mode), "--json")
}

func (a *Adapter) Stop(ctx context.Context) error {
	return a.call(ctx, "", "thread", "stop", a.cfg.Thread, "--json")
}

const retryReason = "keepgoing: recover the failed turn"

func (a *Adapter) RetryFailedTurn(ctx context.Context) (adapter.TurnRetry, error) {
	return a.retryThread(ctx, a.cfg.Thread)
}

func (a *Adapter) retryThread(ctx context.Context, thread string) (adapter.TurnRetry, error) {
	out, runErr := a.run(ctx, "", "thread", "retry", thread, "--reason", retryReason, "--json")
	var res struct {
		OK       *bool  `json:"ok"`
		Delivery string `json:"delivery"`
		Attempt  int    `json:"attempt"`
		Error    *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(out, &res) != nil || res.OK == nil {
		if runErr != nil {
			return adapter.TurnRetry{}, fmt.Errorf("bb thread retry: %w", runErr)
		}
		return adapter.TurnRetry{}, errors.New("bb thread retry: unreadable result")
	}
	attempt := max(0, res.Attempt)
	if *res.OK {
		switch res.Delivery {
		case "sent":
			return adapter.TurnRetry{Outcome: adapter.TurnRetried, Attempt: attempt}, nil
		case "queued":
			return adapter.TurnRetry{Outcome: adapter.TurnRetryQueued, Attempt: attempt}, nil
		}
		return adapter.TurnRetry{}, errors.New("bb thread retry: unrecognised delivery")
	}
	code := ""
	if res.Error != nil {
		code = res.Error.Code
	}
	switch code {
	case "no_failed_turn":
		return adapter.TurnRetry{Outcome: adapter.TurnRetryNothing}, nil
	case "retry_already_queued":
		return adapter.TurnRetry{Outcome: adapter.TurnRetryAlreadyQueued}, nil
	case "unknown_command":
		return adapter.TurnRetry{}, adapter.ErrUnsupported{Op: "turn retry"}
	}
	return adapter.TurnRetry{}, fmt.Errorf("bb thread retry: refused (%s)", codeToken(code))
}

func (a *Adapter) StillFailed(ctx context.Context) (bool, error) {
	out, err := a.showThread(ctx, a.cfg.Thread)
	if code, ok := envelopeError(out); ok {
		return false, fmt.Errorf("bb thread show: %s", codeToken(code))
	}
	if err != nil {
		return false, fmt.Errorf("bb thread show: %w", err)
	}
	var resp showResponse
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil {
		return false, errors.New("bb thread show: unexpected JSON")
	}
	t := resp.Thread
	return adapter.ParseState(t.Status) == decide.Error && t.Queued == 0 && t.ArchivedAt == nil && t.DeletedAt == nil, nil
}

func codeToken(code string) string {
	if code == "" || len(code) > 48 {
		return "unknown"
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return "unknown"
		}
	}
	return code
}

func (a *Adapter) Activate(ctx context.Context) error {
	if a.cfg.Model == "" && a.cfg.Reasoning == "" {
		return nil
	}
	args := []string{"thread", "update", a.cfg.Thread, "--json"}
	if a.cfg.Model != "" {
		args = append(args, "--model", a.cfg.Model)
	}
	if a.cfg.Reasoning != "" {
		args = append(args, "--reasoning-level", a.cfg.Reasoning)
	}
	return a.call(ctx, "", args...)
}

func (a *Adapter) SetModel(ctx context.Context, model, effort string) error {
	args := []string{"thread", "update", a.cfg.Thread, "--json", "--model", model}
	if effort != "" {
		args = append(args, "--reasoning-level", effort)
	}
	return a.call(ctx, "", args...)
}

func (a *Adapter) call(ctx context.Context, stdin string, args ...string) error {
	out, err := a.run(ctx, stdin, args...)
	what := "bb " + strings.Join(args[:2], " ")
	if code, ok := envelopeError(out); ok {
		return fmt.Errorf("%s: %s", what, code)
	}
	if errors.Is(err, winbatch.ErrUnsafe) {
		return adapter.ErrNotStarted{Reason: err.Error()}
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func envelopeError(out []byte) (string, bool) {
	var env envelope
	if json.Unmarshal(out, &env) != nil || env.OK == nil || *env.OK || env.Error == nil {
		return "", false
	}
	return env.Error.Code, true
}

const maxShowOutput = 8 << 20

var errShowOverflow = errors.New("response exceeds 8 MiB")

func (a *Adapter) showThread(ctx context.Context, id string) ([]byte, error) {
	out, err := a.run(ctx, "", "thread", "show", id, "--json")
	if len(out) > maxShowOutput {
		return nil, errShowOverflow
	}
	return out, err
}

type showOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (s *showOutput) Write(p []byte) (int, error) {
	if s.overflow || len(p) > maxShowOutput-s.buf.Len() {
		s.overflow = true
		s.buf = bytes.Buffer{}
		return len(p), nil
	}
	return s.buf.Write(p)
}

func (a *Adapter) exec(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.cfg.CLI, args...)
	if len(args) >= 2 && args[0] == "thread" && args[1] == "tell" {
		cmd.Env = sendEnv(os.Environ())
	}
	if a.searchPath != "" {
		base := cmd.Env
		if base == nil {
			base = os.Environ()
		}
		cmd.Env = withSearchPath(base, a.searchPath)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout showOutput
	cmd.Stdout = &stdout.buf
	if len(args) >= 2 && args[0] == "thread" && args[1] == "show" {
		cmd.Stdout = &stdout
	}
	cmd.WaitDelay = 2 * time.Second
	program := cmd.Path
	winbatch.Quote(cmd)
	err := cmd.Run()
	if cmd.Process != nil {
		if p, perr := filepath.Abs(program); perr == nil {
			a.execMu.Lock()
			a.cliPath = p
			a.execMu.Unlock()
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == -1 && ctx.Err() == nil {
		a.execMu.Lock()
		a.signalExits++
		a.execMu.Unlock()
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w: %w", errStopped, err)
	}
	if stdout.overflow && !errors.Is(err, errStopped) {
		return nil, errShowOverflow
	}
	return stdout.buf.Bytes(), err
}

const threadIdentityVar = "BB_THREAD_ID"

func withSearchPath(environ []string, searchPath string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, "PATH") {
			env = append(env, kv)
		}
	}
	return append(env, "PATH="+searchPath)
}

func sendEnv(environ []string) []string {
	env := make([]string, 0, len(environ))
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, threadIdentityVar) {
			env = append(env, kv)
		}
	}
	return env
}

func (a *Adapter) SignalExits() int {
	a.execMu.Lock()
	defer a.execMu.Unlock()
	return a.signalExits
}

var errStopped = errors.New("bb command stopped before it finished")

func (a *Adapter) ObservedThread() string { return a.cfg.Thread }
