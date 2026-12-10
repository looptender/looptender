package login

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/router/core"
)

const (
	ProviderClaude = "claude-code"
	ProviderCodex  = "codex"
)

var (
	ErrUnknownSubscription = errors.New("unknown subscription")
	ErrUnsupportedProvider = errors.New("unsupported provider")
	ErrUnsupportedStore    = errors.New("unsupported credential store")
	ErrNotFound            = errors.New("login not found")
	ErrUnavailable         = errors.New("login store unavailable")
	ErrUntrustedFile       = errors.New("untrusted credential file or directory")
	ErrInvalid             = errors.New("invalid credential payload")
	ErrExpired             = errors.New("login expired")
	ErrLocked              = errors.New("login store locked")
	ErrDenied              = errors.New("login store access denied")
	ErrPrompt              = errors.New("login store did not answer in time")
	ErrNoAccount           = errors.New("account id not readable")
)

const (
	StateReadable    = "readable"
	StateMissing     = "missing"
	StateExpired     = "expired"
	StateLocked      = "locked"
	StateDenied      = "denied"
	StatePrompt      = "prompt"
	StateNoAccount   = "no_account"
	StateInvalid     = "invalid"
	StateUntrusted   = "untrusted"
	StateUnsupported = "unsupported"
	StateUnavailable = "unavailable"
)

type State struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

func StateOf(err error) string {
	switch {
	case err == nil:
		return StateReadable
	case errors.Is(err, ErrNotFound):
		return StateMissing
	case errors.Is(err, ErrExpired):
		return StateExpired
	case errors.Is(err, ErrLocked):
		return StateLocked
	case errors.Is(err, ErrDenied):
		return StateDenied
	case errors.Is(err, ErrPrompt):
		return StatePrompt
	case errors.Is(err, ErrNoAccount):
		return StateNoAccount
	case errors.Is(err, ErrInvalid):
		return StateInvalid
	case errors.Is(err, ErrUntrustedFile):
		return StateUntrusted
	case errors.Is(err, ErrUnsupportedStore), errors.Is(err, ErrUnsupportedProvider):
		return StateUnsupported
	default:
		return StateUnavailable
	}
}

type Error struct {
	Subscription string
	Provider     string
	Kind         error
	Detail       string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("login %s (%s): %v: %s", e.Subscription, e.Provider, e.Kind, e.Detail)
	}
	return fmt.Sprintf("login %s (%s): %v", e.Subscription, e.Provider, e.Kind)
}

func (e *Error) Unwrap() error { return e.Kind }

type Subscription struct {
	ID       string
	Provider string
	Dir      string
	Account  string
}

type Config struct {
	Subscriptions []Subscription
	Now           func() time.Time
	OS            string
	Keychain      func(ctx context.Context, service string) ([]byte, error)
	OwnUID        func() int
	Home          string
	ReadAccount   bool
}

type Reader struct {
	cfg    Config
	subs   map[string]Subscription
	osName string
	now    func() time.Time
	ownUID func() int
	mu     sync.Mutex
	cached map[string]core.Login
	states map[string]State
}

var _ core.Logins = (*Reader)(nil)

func New(cfg Config) *Reader {
	subs := make(map[string]Subscription, len(cfg.Subscriptions))
	for _, s := range cfg.Subscriptions {
		if s.ID != "" {
			subs[s.ID] = s
		}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	osName := cfg.OS
	if osName == "" {
		osName = runtime.GOOS
	}
	ownUID := cfg.OwnUID
	if ownUID == nil {
		ownUID = defaultOwnUID
	}
	return &Reader{
		cfg:    cfg,
		subs:   subs,
		osName: osName,
		now:    now,
		ownUID: ownUID,
		cached: make(map[string]core.Login),
		states: make(map[string]State),
	}
}

func (r *Reader) States() map[string]State {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]State, len(r.states))
	for k, v := range r.states {
		out[k] = v
	}
	return out
}

func (r *Reader) record(subscription string, err error, at time.Time) {
	r.mu.Lock()
	r.states[subscription] = State{State: StateOf(err), At: at}
	r.mu.Unlock()
}

func (r *Reader) Login(ctx context.Context, subscription string) (core.Login, error) {
	sub, ok := r.subs[subscription]
	if !ok {
		return core.Login{}, &Error{Subscription: subscription, Kind: ErrUnknownSubscription}
	}
	now := r.now()

	r.mu.Lock()
	if c, ok := r.cached[subscription]; ok && c.Authorization != "" && c.Expires.After(now) {
		r.mu.Unlock()
		return c, nil
	}
	r.mu.Unlock()

	var (
		got core.Login
		err error
	)
	switch sub.Provider {
	case ProviderClaude:
		got, err = r.readClaude(ctx, sub)
	case ProviderCodex:
		got, err = r.readCodex(sub)
	default:
		err := &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrUnsupportedProvider}
		r.record(subscription, err, now)
		return core.Login{}, err
	}
	if err != nil {
		r.record(subscription, err, now)
		return core.Login{}, err
	}
	if !got.Expires.After(now) {
		r.Invalidate(subscription)
		err := &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrExpired}
		r.record(subscription, err, now)
		return core.Login{}, err
	}

	r.mu.Lock()
	r.cached[subscription] = got
	r.states[subscription] = State{State: StateReadable, At: now}
	r.mu.Unlock()
	return got, nil
}

func (r *Reader) Invalidate(subscription string) {
	r.mu.Lock()
	delete(r.cached, subscription)
	r.mu.Unlock()
}
