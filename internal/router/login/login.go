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
)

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
}

type Reader struct {
	cfg    Config
	subs   map[string]Subscription
	osName string
	now    func() time.Time
	ownUID func() int
	mu     sync.Mutex
	cached map[string]core.Login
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
	}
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
		return core.Login{}, &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrUnsupportedProvider}
	}
	if err != nil {
		return core.Login{}, err
	}
	if !got.Expires.After(now) {
		r.Invalidate(subscription)
		return core.Login{}, &Error{Subscription: sub.ID, Provider: sub.Provider, Kind: ErrExpired}
	}

	r.mu.Lock()
	r.cached[subscription] = got
	r.mu.Unlock()
	return got, nil
}

func (r *Reader) Invalidate(subscription string) {
	r.mu.Lock()
	delete(r.cached, subscription)
	r.mu.Unlock()
}
