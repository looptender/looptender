package adapter

import (
	"net/http"
	"time"

	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type Mode string

const (
	ModeAuto  Mode = "auto"
	ModeQueue Mode = "queue"
)

type Adapter interface {
	Name() string
	Observe(ctx context.Context) (decide.Observation, error)
	Send(ctx context.Context, prompt string, mode Mode) error
	Stop(ctx context.Context) error
}

type ConversationKeyer interface {
	ConversationKey() (key string, known bool)
}

type WakePoller interface {
	PollWake(ctx context.Context) bool
}

type Activator interface {
	Activate(ctx context.Context) error
}

type InteractionAdopter interface {
	AdoptInteraction(ctx context.Context) error
}

type TurnRetrier interface {
	RetryFailedTurn(ctx context.Context) (TurnRetry, error)
	StillFailed(ctx context.Context) (bool, error)
}

type InPlaceSwitcher interface {
	SwitchInPlace(ctx context.Context, want decide.InPlaceWant) decide.InPlaceVerdict
}

type ThreadOptionsReader interface {
	ThreadOptions(ctx context.Context) decide.ThreadOptions
}

type ModelSetter interface {
	SetModel(ctx context.Context, model, effort string) error
}

type OwnRetry struct {
	Owner  decide.RetryOwner
	ID     string
	SendAt time.Time
	Queued int
}

func (r OwnRetry) Only() bool { return r.Owner == decide.RetryOwn && r.Queued == 1 }

type ProviderRetryCanceller interface {
	OwnRetry(ctx context.Context) (OwnRetry, error)
	CancelOwnRetry(ctx context.Context, read OwnRetry) (cancelled bool, err error)
}

type ProviderRetryReleaser interface {
	ProviderRetryCanceller
	ThreadOptionsReader
}

type LaneRecoverer interface {
	InspectLane(ctx context.Context, id string) decide.LaneFacts
	RetryLane(ctx context.Context, id string) (TurnRetry, error)
	ForgetLanes()
}

type LaneSession interface {
	ModelSetter
	Send(ctx context.Context, prompt string, mode Mode) error
}

type LaneMover interface {
	ParkedLane(ctx context.Context, id string) (decide.ParkedLane, error)
	LaneNow(ctx context.Context, id string, last decide.ParkedLane) decide.ParkedLane
	SessionLimits() []decide.BlockedLimit
	SessionWorkedAt() time.Time
	LaneWorkedAt(ctx context.Context, id string) time.Time
	LaneSession(id string) (LaneSession, bool)
	CancelLaneOwnRetry(ctx context.Context, id string, read OwnRetry) (bool, error)
}

type SignalExitReporter interface {
	SignalExits() int
}

type TurnRecorder interface {
	LastTurn() (id string, ok bool)
}

type TurnEndTeller interface {
	TellsTurnEnd() bool
}

type TurnPoller interface {
	TurnPollEvery() time.Duration
	PollTurn(ctx context.Context) (decide.Observation, error)
}

type TurnEndReader interface {
	LastTurnEndedAt() (at time.Time, ok bool)
}

type LaneModelReader interface {
	ReadLaneModel(ctx context.Context, id string) (LaneModel, error)
}

type LaneModel struct {
	Provider string
	Model    string
	Effort   string
}

type ContextReader interface {
	ReadContext(ctx context.Context) (ContextReading, error)
}

type ContextReading struct {
	UsedTokens   int64
	WindowTokens int64
	Estimated    bool
	Provider     string
}

type TurnUsageReader interface {
	LatestTurnUsage() (u TurnUsage, ok bool)
}

type UsageLedgerReader interface {
	LatestLedgerTurnUsage() (u TurnUsage, ok bool)
}

type UnrecognizedShape struct {
	Source string
	Kind   string
	Key    string
}

type UnrecognizedShapeReader interface {
	UnrecognizedShapes() []UnrecognizedShape
}

type CredentialSourceReader interface {
	LastCredentialSource() string
}

type TurnUsage struct {
	ID              string   `json:"id,omitempty"`
	Input           *int64   `json:"input,omitempty"`
	CachedInput     *int64   `json:"cachedInput,omitempty"`
	CacheWriteInput *int64   `json:"cacheWriteInput,omitempty"`
	Output          *int64   `json:"output,omitempty"`
	ReasoningOutput *int64   `json:"reasoningOutput,omitempty"`
	CostUSD         *float64 `json:"costUsd,omitempty"`
}

type TurnSpendReader interface {
	TurnRecorder
	LatestTurnSpend() (s TurnSpend, ok bool)
}

type TurnSpend struct {
	ID      string
	EndedAt time.Time
	CostUSD *float64
	Basis   string
	Counted string
	NoUsage string
}

type TurnCapper interface {
	CapTurn(usd float64)
}

type CLIPather interface {
	CLIPath() string
}

type LaneStopper interface {
	LaneRoot() string
	LaneChildren(ctx context.Context, parent string, max int) (kids []LaneInfo, notChecked int, err error)
	StopLane(ctx context.Context, id string) error
	CancelLaneRetry(ctx context.Context, id string) (decide.RetryOwner, error)
	DeleteLaneQueue(ctx context.Context, id string) (deleted int, err error)
}

type LaneInfo struct {
	ID       string
	Verified bool
	Status   string
	Queued   int
}

type LaneStopError struct {
	Class string
	Err   error
}

func (e *LaneStopError) Error() string { return "lane stop " + e.Class + ": " + e.Err.Error() }
func (e *LaneStopError) Unwrap() error { return e.Err }

type TurnRetryOutcome string

const (
	TurnRetried            TurnRetryOutcome = "retried"
	TurnRetryQueued        TurnRetryOutcome = "queued"
	TurnRetryNothing       TurnRetryOutcome = "nothing_to_retry"
	TurnRetryAlreadyQueued TurnRetryOutcome = "already_queued"
)

type TurnRetry struct {
	Outcome TurnRetryOutcome
	Attempt int
}

type ErrUnsupported struct{ Op string }

func (e ErrUnsupported) Error() string { return e.Op + " is not supported by this adapter" }

var ErrSendUnconfirmed = errors.New("the agent may have started the turn, but its start was not confirmed")

type ErrNotStarted struct{ Reason string }

func (e ErrNotStarted) Error() string { return "nothing was sent: " + e.Reason }

func ClassifyCode(code string) decide.ErrorClass {
	c := strings.ToLower(strings.TrimSpace(code))
	if c == "" {
		return decide.ErrUnknown
	}
	if declined := config.DeclinedCode(c); declined != "" {
		return decide.ErrorClass(declined)
	}
	if n, err := strconv.Atoi(c); err == nil {
		switch n {
		case 429:
			return decide.ErrRateLimit
		case 401:
			return decide.ErrAuth
		case 503, 529:
			return decide.ErrOverloaded
		}
		return decide.ErrUnknown
	}
	switch c {
	case "rate_limit", "rate-limit", "rate_limited", "ratelimit", "rate_limit_event", "rate_limit_error", "usage_limit", "usage_limit_reached", "quota_exceeded", "insufficient_quota", "too_many_requests", "subscription_window_blocked":
		return decide.ErrRateLimit
	case "auth", "unauthorized", "unauthenticated", "authentication", "authentication_error", "authentication_failed", "invalid_api_key", "oauth_token_expired", "no_credential":
		return decide.ErrAuth
	case "overloaded", "overloaded_error", "service_unavailable", "capacity", "server_overloaded":
		return decide.ErrOverloaded
	case "network", "econnreset", "econnrefused", "etimedout", "enotfound", "timeout", "connection_error", "stream-disconnected", "stream_disconnected", "responsestreamdisconnected":
		return decide.ErrNetwork
	}
	return decide.ErrUnknown
}

func Classify(codes ...string) decide.ErrorClass {
	classes := make([]decide.ErrorClass, len(codes))
	unproven := UnprovenLimitStatus(codes...)
	for i, c := range codes {
		classes[i] = ClassifyCode(c)
		if unproven && classes[i] == decide.ErrRateLimit {
			classes[i] = decide.ErrUnknown
		}
	}
	return Prefer(classes...)
}

func UnprovenLimitStatus(codes ...string) bool {
	status, unfamiliar := false, false
	for _, code := range codes {
		c := strings.ToLower(strings.TrimSpace(code))
		n, err := strconv.Atoi(c)
		switch {
		case err == nil && n == http.StatusTooManyRequests:
			status = true
		case c == "" || err == nil && n >= 100 && n <= 599 || codesThatSayNothing[c]:
		case ClassifyCode(c) == decide.ErrRateLimit || limitNamesBesideA429[c]:
			return false
		case ClassifyCode(c) == decide.ErrUnknown:
			unfamiliar = true
		}
	}
	return status && unfamiliar
}

var codesThatSayNothing = map[string]bool{"unknown": true, "unavailable": true, "none": true, "null": true, "error": true, "api_error": true, "internal": true, "other": true, "server_error": true, "internalservererror": true,
	"too-many-failed-attempts": true, "responsetoomanyfailedattempts": true, "connection-failed": true, "httpconnectionfailed": true, "responsestreamconnectionfailed": true}

var limitNamesBesideA429 = map[string]bool{"rate_limit_exceeded": true, "ratelimitexceeded": true, "usage_limit_exceeded": true, "usagelimitexceeded": true, "resource_exhausted": true}

func Prefer(classes ...decide.ErrorClass) decide.ErrorClass {
	first, refused, auth := decide.ErrUnknown, false, false
	for _, cl := range classes {
		switch {
		case cl == decide.ErrRestricted:
			return cl
		case cl == decide.ErrRefused:
			refused = true
		case cl == decide.ErrAuth:
			auth = true
		case first == decide.ErrUnknown && cl != "" && cl != decide.ErrNone:
			first = cl
		}
	}
	if refused {
		return decide.ErrRefused
	}
	if auth {
		return decide.ErrAuth
	}
	return first
}

func ParseState(s string) decide.State {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "active", "running", "busy", "working":
		return decide.Active
	case "idle", "completed", "done", "waiting":
		return decide.Idle
	case "error", "failed", "errored":
		return decide.Error
	case "stopping", "cancelling", "canceling", "interrupting":
		return decide.Stopping
	case "pending", "queued", "starting":
		return decide.Pending
	}
	return decide.Unknown
}

type CheckTimer interface {
	CheckAt(time.Time)
}
