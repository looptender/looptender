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
	State  string    `json:"state"`
	At     time.Time `json:"at"`
	Until  time.Time `json:"until,omitempty"`
	Person bool      `json:"person,omitempty"`
}

const DefaultBackoff = 5 * time.Minute

type hold struct {
	err    error
	until  time.Time
	person bool
}

func holdKind(err error) (person, backoff bool) {
	switch {
	case errors.Is(err, ErrUnknownSubscription):
		return false, false
	case errors.Is(err, ErrDenied), errors.Is(err, ErrPrompt):
		return true, false
	default:
		return false, true
	}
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
	Backoff       time.Duration
}

type Reader struct {
	cfg     Config
	subs    map[string]Subscription
	osName  string
	now     func() time.Time
	ownUID  func() int
	mu      sync.Mutex
	cached  map[string]core.Login
	states  map[string]State
	holds   map[string]hold
	flights map[string]*sync.Mutex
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
		cfg:     cfg,
		subs:    subs,
		osName:  osName,
		now:     now,
		ownUID:  ownUID,
		cached:  make(map[string]core.Login),
		states:  make(map[string]State),
		holds:   make(map[string]hold),
		flights: make(map[string]*sync.Mutex),
	}
}

func (r *Reader) Retry(subscription string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for id := range r.holds {
		if subscription == "" || id == subscription {
			delete(r.holds, id)
			if st, ok := r.states[id]; ok {
				st.Until, st.Person = time.Time{}, false
				r.states[id] = st
			}
			n++
		}
	}
	return n
}

func (r *Reader) flight(subscription string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.flights[subscription]
	if !ok {
		m = &sync.Mutex{}
		r.flights[subscription] = m
	}
	return m
}

func (r *Reader) ready(subscription string, now time.Time) (core.Login, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.cached[subscription]; ok && c.Authorization != "" && c.Expires.After(now) {
		return c, true, nil
	}
	if h, ok := r.holds[subscription]; ok {
		if h.person || now.Before(h.until) {
			return core.Login{}, true, h.err
		}
		delete(r.holds, subscription)
	}
	return core.Login{}, false, nil
}

func (r *Reader) Usable(subscription string) (usable, known bool) {
	r.mu.Lock()
	_, ok := r.subs[subscription]
	r.mu.Unlock()
	if !ok {
		return false, true
	}
	got, done, err := r.ready(subscription, r.now())
	if !done {
		return false, false
	}
	return err == nil && got.Authorization != "", true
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
	st := State{State: StateOf(err), At: at}
	person, backoff := holdKind(err)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case person:
		st.Person = true
		r.holds[subscription] = hold{err: err, person: true}
	case backoff:
		wait := r.cfg.Backoff
		if wait <= 0 {
			wait = DefaultBackoff
		}
		st.Until = at.Add(wait)
		r.holds[subscription] = hold{err: err, until: st.Until}
	}
	r.states[subscription] = st
}

func (r *Reader) SetSubscriptions(subs []Subscription) {
	next := make(map[string]Subscription, len(subs))
	for _, s := range subs {
		if s.ID != "" {
			next[s.ID] = s
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, old := range r.subs {
		if s, ok := next[id]; !ok || s != old {
			delete(r.cached, id)
			delete(r.states, id)
			delete(r.holds, id)
		}
	}
	r.subs = next
}

func (r *Reader) Login(ctx context.Context, subscription string) (core.Login, error) {
	r.mu.Lock()
	sub, ok := r.subs[subscription]
	r.mu.Unlock()
	if !ok {
		return core.Login{}, &Error{Subscription: subscription, Kind: ErrUnknownSubscription}
	}
	if got, done, err := r.ready(subscription, r.now()); done {
		return got, err
	}
	f := r.flight(subscription)
	f.Lock()
	defer f.Unlock()
	now := r.now()
	if got, done, err := r.ready(subscription, now); done {
		return got, err
	}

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
	delete(r.holds, subscription)
	r.states[subscription] = State{State: StateReadable, At: now}
	r.mu.Unlock()
	return got, nil
}

func (r *Reader) Invalidate(subscription string) {
	r.mu.Lock()
	delete(r.cached, subscription)
	r.mu.Unlock()
}
