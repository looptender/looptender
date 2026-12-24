package core

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/limits"
	"github.com/looptender/looptender/internal/router/route"
)

type Login struct {
	Authorization string
	Account       string
	Expires       time.Time
}

type Logins interface {
	Login(ctx context.Context, subscription string) (Login, error)
}

type Config struct {
	Order      []string
	Home       map[string]string
	HomeFor    func(client string) (string, bool)
	Stated     func(client string) bool
	Provider   func(subscription string) string
	Settings   route.Settings
	Logins     Logins
	Now        func() time.Time
	Reuse      time.Duration
	Restricted map[string]time.Time
}

type Counts struct {
	Decisions, Routed, NoRoom                           int64
	LoginUnavailable                                    int64
	StreamCuts, Timeouts, Unreachable, RetriesExhausted int64
}

type Router struct {
	cfg Config

	mu      sync.Mutex
	st      route.State
	pending map[string]route.Reason
	counts  Counts
	served  map[string]time.Time
	routed  map[string]Served
	refused map[string]Refusal
	banned  map[string]time.Time
	stated  DefaultLogin
}

const DefaultLoginKey = "default-login"

type DefaultLogin struct {
	Windows      []route.Window
	ReadAt       time.Time
	LimitedUntil time.Time
	Held         *Refusal
}

type Served struct {
	Count int64
	Last  time.Time
}

type Refusal struct {
	Status    int
	ErrorType string
	At        time.Time
}

type Standing struct {
	ID         string
	Off        string
	Until      time.Time
	Served     Served
	Refused    *Refusal
	Restricted time.Time
}

type Reading struct {
	Windows  []route.Window
	ReadAt   time.Time
	ServedAt time.Time
}

func New(cfg Config) *Router {
	if cfg.Settings == (route.Settings{}) {
		cfg.Settings = route.Defaults()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Reuse <= 0 {
		cfg.Reuse = time.Minute
	}
	r := &Router{cfg: cfg, pending: map[string]route.Reason{}, st: route.State{Pins: map[string]route.Pin{}}, served: map[string]time.Time{}, routed: map[string]Served{}, refused: map[string]Refusal{}, banned: map[string]time.Time{}}
	for id, at := range cfg.Restricted {
		if id != "" && !at.IsZero() {
			r.banned[id] = at
		}
	}
	if at, ok := r.banned[DefaultLoginKey]; ok {
		r.stated.Held = &Refusal{Status: 403, At: at}
	}
	for _, id := range cfg.Order {
		r.st.Order = append(r.st.Order, r.fresh(id))
	}
	return r
}

func (r *Router) fresh(id string) route.Subscription {
	s := route.Subscription{ID: id}
	if _, ok := r.banned[id]; ok {
		s.NeedsPerson = route.NeedsRestricted
	}
	return s
}

func (r *Router) Restrictions() map[string]time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]time.Time, len(r.banned))
	for id, at := range r.banned {
		out[id] = at
	}
	return out
}

func (r *Router) Restrict(subscription string, at time.Time) {
	if subscription == "" || at.IsZero() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.restrict(subscription, at)
}

func (r *Router) restrict(subscription string, at time.Time) {
	if was, ok := r.banned[subscription]; !ok || at.Before(was) {
		r.banned[subscription] = at
	}
	if subscription == DefaultLoginKey && r.stated.Held == nil {
		r.stated.Held = &Refusal{Status: 403, At: at}
	}
	route.Observe(&r.st, r.cfg.Settings, subscription, route.Observation{Kind: route.Restricted, At: at})
}

func (r *Router) Lift(subscription string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.banned[subscription]; !ok {
		return false
	}
	delete(r.banned, subscription)
	if subscription == DefaultLoginKey {
		r.stated.Held = nil
	}
	route.Observe(&r.st, r.cfg.Settings, subscription, route.Observation{Kind: route.Lifted, At: r.cfg.Now()})
	return true
}

func (r *Router) Counts() Counts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.counts
}

func (r *Router) SetOrder(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	have := make(map[string]route.Subscription, len(r.st.Order))
	for _, s := range r.st.Order {
		have[s.ID] = s
	}
	keep := make(map[string]bool, len(ids))
	order := make([]route.Subscription, 0, len(ids))
	for _, id := range ids {
		if keep[id] {
			continue
		}
		keep[id] = true
		s, ok := have[id]
		if !ok {
			s = r.fresh(id)
		}
		order = append(order, s)
	}
	r.st.Order = order
	for k, p := range r.st.Pins {
		if !keep[p.Subscription] {
			delete(r.st.Pins, k)
		}
	}
	for id := range r.served {
		if !keep[id] {
			delete(r.served, id)
		}
	}
	for id := range r.routed {
		if !keep[id] {
			delete(r.routed, id)
		}
	}
	for id := range r.refused {
		if !keep[id] {
			delete(r.refused, id)
		}
	}
}

func (r *Router) Standings() []Standing {
	now := r.cfg.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Standing, 0, len(r.st.Order))
	for _, s := range r.st.Order {
		st := Standing{ID: s.ID, Served: r.routed[s.ID]}
		st.Off, st.Until = route.Off(s, r.cfg.Settings, now)
		if f, ok := r.refused[s.ID]; ok {
			st.Refused = &f
		}
		st.Restricted = r.banned[s.ID]
		out = append(out, st)
	}
	return out
}

func (r *Router) Clear(subscription string) int {
	now := r.cfg.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.st.Order {
		if s.NeedsPerson != route.NeedsLogin || (subscription != "" && s.ID != subscription) {
			continue
		}
		route.Observe(&r.st, r.cfg.Settings, s.ID, route.Observation{Kind: route.Cleared, At: now})
		n++
	}
	return n
}

func (r *Router) Readings() map[string]Reading {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]Reading, len(r.st.Order))
	for _, s := range r.st.Order {
		x := Reading{ReadAt: s.ReadAt, ServedAt: r.served[s.ID]}
		x.Windows = append(x.Windows, s.Windows...)
		if len(x.Windows) == 0 && x.ServedAt.IsZero() {
			continue
		}
		out[s.ID] = x
	}
	return out
}

func (r *Router) Serving() (string, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var id string
	var at time.Time
	for sub, when := range r.served {
		if when.After(at) || (when.Equal(at) && sub < id) {
			id, at = sub, when
		}
	}
	return id, at
}

type SubscriptionRoom struct {
	ID             string
	Room           route.Room
	ModelDependent bool
}

func (r *Router) Rooms() []SubscriptionRoom {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.cfg.Now()
	out := make([]SubscriptionRoom, 0, len(r.st.Order))
	for _, s := range r.st.Order {
		out = append(out, SubscriptionRoom{ID: s.ID, Room: route.SubscriptionRoom(s, r.cfg.Settings, now), ModelDependent: route.ModelDependent(s, r.cfg.Settings, now)})
	}
	return out
}

func (r *Router) Next(exclude []string) route.Decision {
	r.mu.Lock()
	defer r.mu.Unlock()
	return route.Next(r.st, r.cfg.Settings, exclude, r.cfg.Now())
}

func (r *Router) NextUsable(provider string, exclude []string, usable func(string) (bool, bool)) (route.Decision, bool) {
	r.mu.Lock()
	tries := len(r.st.Order)
	exclude = append([]string(nil), exclude...)
	for _, s := range r.st.Order {
		if !r.serves(s.ID, provider) {
			exclude = append(exclude, s.ID)
		}
	}
	r.mu.Unlock()
	for range tries {
		d := r.Next(exclude)
		if d.Subscription == "" {
			return d, true
		}
		if usable == nil {
			return d, false
		}
		ok, known := usable(d.Subscription)
		if !known {
			return d, false
		}
		if ok {
			return d, true
		}
		exclude = append(exclude, d.Subscription)
	}
	return route.Decision{}, true
}

func (r *Router) Order() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.st.Order))
	for _, s := range r.st.Order {
		out = append(out, s.ID)
	}
	return out
}

func (r *Router) DefaultLogin() DefaultLogin {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.stated
	out.Windows = append([]route.Window(nil), r.stated.Windows...)
	if r.stated.Held != nil {
		h := *r.stated.Held
		out.Held = &h
	}
	return out
}

const (
	disagreeWithin = 2 * time.Minute
	disagreeMargin = 30
)

func (r *Router) DefaultLoginDisagrees(marked string) bool {
	now := r.cfg.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.st.Order {
		if s.ID == marked {
			return readingsDisagree(r.stated.Windows, s.Windows, now)
		}
	}
	return false
}

func readingsDisagree(a, b []route.Window, now time.Time) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Name != y.Name || x.Model != "" || y.Model != "" {
				continue
			}
			if x.At.Sub(y.At).Abs() > disagreeWithin || !x.ResetsAt.After(now) || !y.ResetsAt.After(now) {
				continue
			}
			if math.Abs(x.UsedPercent-y.UsedPercent) >= disagreeMargin {
				return true
			}
		}
	}
	return false
}

func (r *Router) isStated(client string) bool {
	return r.cfg.Stated != nil && r.cfg.Stated(client)
}

func (r *Router) home(client string) (string, bool) {
	if h, ok := r.cfg.Home[client]; ok {
		return h, true
	}
	if r.cfg.HomeFor != nil {
		return r.cfg.HomeFor(client)
	}
	return "", false
}

func conversation(client, id string) string {
	if id == "" {
		return ""
	}
	return client + "\x00" + id
}

var ownDecision = front.Decision{Own: true}

func (r *Router) Decide(ctx context.Context, ask front.Ask) (front.Decision, error) {
	now := r.cfg.Now()
	r.mu.Lock()
	r.counts.Decisions++
	r.mu.Unlock()
	home, known := r.home(ask.Client)
	if !known || !r.serves(home, ask.Provider) {
		return ownDecision, nil
	}
	stated := r.isStated(ask.Client)
	choiceHome := home
	if stated {
		r.mu.Lock()
		held, limited := r.stated.Held != nil, now.Before(r.stated.LimitedUntil)
		r.mu.Unlock()
		if held || !(ask.ExcludeOwn || limited) {
			return ownDecision, nil
		}
		choiceHome = ""
	} else if r.restricted(home) {
		return ownDecision, nil
	}
	key := conversation(ask.Client, ask.Conversation)
	exclude := append([]string(nil), ask.Exclude...)
	if ask.ExcludeOwn || stated {
		exclude = append(exclude, home)
	}
	r.mu.Lock()
	tries := len(r.st.Order)
	for _, s := range r.st.Order {
		if !r.serves(s.ID, ask.Provider) || !r.serves(s.ID, r.providerOf(home)) {
			exclude = append(exclude, s.ID)
		}
	}
	r.mu.Unlock()
	for range tries {
		r.mu.Lock()
		d := route.Choose(r.st, r.cfg.Settings, route.Request{Conversation: key, Model: ask.Model, Now: now, Exclude: exclude, Home: choiceHome})
		if d.Reason == route.NoRoom {
			r.counts.NoRoom++
			r.mu.Unlock()
			return ownDecision, nil
		}
		if key != "" {
			if ask.Retry && ask.ExcludeOwn && !stated && d.Reason == route.HardMove && r.st.Pins[key].Subscription == home {
				d.Reason = route.RetryMove
			}
			r.pending[key] = d.Reason
		}
		r.mu.Unlock()
		if d.Subscription == home {
			return front.Decision{Own: true, Expires: now.Add(r.cfg.Reuse)}, nil
		}
		if r.cfg.Logins == nil {
			return ownDecision, nil
		}
		login, err := r.cfg.Logins.Login(ctx, d.Subscription)
		if err != nil || login.Authorization == "" || !login.Expires.After(now) {
			r.mu.Lock()
			r.counts.LoginUnavailable++
			r.mu.Unlock()
			exclude = append(exclude, d.Subscription)
			continue
		}
		expires := now.Add(r.cfg.Reuse)
		if login.Expires.Before(expires) {
			expires = login.Expires
		}
		r.mu.Lock()
		r.counts.Routed++
		r.mu.Unlock()
		return front.Decision{Subscription: d.Subscription, Authorization: login.Authorization, Account: login.Account, Expires: expires}, nil
	}
	return ownDecision, nil
}

func (r *Router) Report(o front.Outcome) {
	now := r.cfg.Now()
	home, known := r.home(o.Client)
	stated := known && o.Subscription == "" && r.isStated(o.Client)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch o.Event {
	case front.StreamCut:
		r.counts.StreamCuts++
	case front.UpstreamTimeout:
		r.counts.Timeouts++
	case front.Unreachable:
		r.counts.Unreachable++
	case front.RetryExhausted:
		r.counts.RetriesExhausted++
	}
	if stated {
		r.reportStated(o, now)
		return
	}
	sub := o.Subscription
	if sub == "" {
		if !known {
			return
		}
		sub = home
	}
	if !r.serves(sub, o.Provider) {
		return
	}
	if o.Subscription != "" {
		switch {
		case o.Status >= 400:
			r.refused[sub] = Refusal{Status: o.Status, ErrorType: o.ErrorType, At: now}
		case o.Status >= 200 && o.Status < 300 && o.Event == "":
			sv := r.routed[sub]
			r.routed[sub] = Served{Count: sv.Count + 1, Last: now}
		}
	}
	set := r.cfg.Settings
	if reading := limits.For(o.Provider, o.Limits, now); len(reading.Windows) > 0 {
		route.Observe(&r.st, set, sub, route.Observation{Kind: route.Reading, At: now, Windows: reading.Windows})
	}
	key := conversation(o.Client, o.Conversation)
	switch {
	case o.Status == 429 && !o.Limit:
	case o.Status == 429:
		limit := route.Observation{Kind: route.Limited, At: now, RetryAfter: retryAfter(o.RetryAfter)}
		if o.Subscription == "" {
			limit.Conversation = key
		}
		route.Observe(&r.st, set, sub, limit)
		if o.Subscription == "" && r.pending[key] == route.RetryMove {
			r.pending[key] = route.ConfirmedRetry
			return
		}
	case o.Status == 401 && o.Subscription != "":
		route.Observe(&r.st, set, sub, route.Observation{Kind: route.Unauthorized, At: now})
	case o.Status == 403 && o.ErrorType != "":
		r.restrict(sub, now)
	case o.Status >= 200 && o.Status < 300 && o.Event == "":
		why, ok := r.pending[key]
		if !ok {
			why = route.Pinned
		}
		route.Served(&r.st, set, key, sub, why, now)
		r.served[sub] = now
	}
	delete(r.pending, key)
}

func (r *Router) reportStated(o front.Outcome, now time.Time) {
	delete(r.pending, conversation(o.Client, o.Conversation))
	if reading := limits.For(o.Provider, o.Limits, now); len(reading.Windows) > 0 {
		r.stated.Windows, r.stated.ReadAt = reading.Windows, now
	}
	switch {
	case o.Status == 429 && o.Limit:
		wait := retryAfter(o.RetryAfter)
		if wait <= 0 {
			wait = r.cfg.Settings.ShortHold
		}
		if until := now.Add(wait); until.After(r.stated.LimitedUntil) {
			r.stated.LimitedUntil = until
		}
	case o.Status == 403 && o.ErrorType != "":
		r.stated.Held = &Refusal{Status: o.Status, ErrorType: o.ErrorType, At: now}
		if _, ok := r.banned[DefaultLoginKey]; !ok {
			r.banned[DefaultLoginKey] = now
		}
	}
}

func (r *Router) restricted(subscription string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.banned[subscription]; ok {
		return true
	}
	for _, s := range r.st.Order {
		if s.ID == subscription {
			return s.NeedsPerson == route.NeedsRestricted
		}
	}
	return false
}

func (r *Router) providerOf(subscription string) string {
	if r.cfg.Provider == nil {
		return ""
	}
	return r.cfg.Provider(subscription)
}

func (r *Router) serves(subscription, provider string) bool {
	return provider == "" || r.cfg.Provider == nil || r.cfg.Provider(subscription) == provider
}

func retryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 7 || strings.Trim(v, "0123456789") != "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	return time.Duration(n) * time.Second
}
