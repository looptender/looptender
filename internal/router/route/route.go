package route

import (
	"sort"
	"strings"
	"time"
)

type Settings struct {
	Soft        float64
	Hard        float64
	Release     float64
	Cold        time.Duration
	PlacedShare float64
	PinIdle     time.Duration
	MaxPins     int
	Stale       time.Duration
	Near        float64
	MaxHold     time.Duration
	ShortHold   time.Duration
}

func Defaults() Settings {
	return Settings{
		Soft:        90,
		Hard:        98,
		Release:     85,
		Cold:        5 * time.Minute,
		PlacedShare: 1,
		PinIdle:     7 * 24 * time.Hour,
		MaxPins:     4096,
		Stale:       5 * time.Minute,
		Near:        5,
		MaxHold:     time.Hour,
		ShortHold:   time.Minute,
	}
}

type Window struct {
	Name        string
	UsedPercent float64
	ResetsAt    time.Time
	At          time.Time
	Model       string
}

const (
	NeedsLogin      = "login_stale"
	NeedsRestricted = "restricted"
)

type Subscription struct {
	ID          string
	Disabled    bool
	NeedsPerson string
	Windows     []Window
	ReadAt      time.Time
	Placed      int
	HoldUntil   time.Time
	HoldSetAt   time.Time
	LatchUntil  time.Time
	Unavailable []string

	retryKey   string
	retryUntil time.Time
}

type Pin struct {
	Subscription string
	LastUsed     time.Time
}

type State struct {
	Order []Subscription
	Pins  map[string]Pin
}

type Request struct {
	Conversation string
	Model        string
	Now          time.Time
	Exclude      []string
	Home         string
}

type Reason string

const (
	Pinned     Reason = "pinned"
	Placed     Reason = "placed"
	SoftMove   Reason = "soft_move"
	HardMove   Reason = "hard_move"
	RetryMove  Reason = "retry_move"
	SwitchBack Reason = "switch_back"
	NoRoom     Reason = "no_room"
)

type Decision struct {
	Subscription string
	Reason       Reason
	RoomAt       time.Time
}

type level int

const (
	open level = iota
	soft
	shut
)

func counts(w Window, model string, now time.Time, set Settings) bool {
	if !w.ResetsAt.IsZero() && !w.ResetsAt.After(now) {
		return false
	}
	if w.ResetsAt.IsZero() && now.Sub(w.At) > set.MaxHold {
		return false
	}
	return w.Model == "" || strings.Contains(strings.ToLower(model), strings.ToLower(w.Model))
}

func holdEnd(s Subscription, set Settings, now time.Time) time.Time {
	if !s.HoldUntil.After(now) {
		return time.Time{}
	}
	if s.HoldSetAt.After(now) {
		if short := now.Add(set.ShortHold); short.Before(s.HoldUntil) {
			return short
		}
	}
	return s.HoldUntil
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func levelOf(s Subscription, set Settings, rq Request, placed bool) level {
	if s.Disabled || (s.NeedsPerson != "" && s.ID != rq.Home) || has(rq.Exclude, s.ID) || has(s.Unavailable, rq.Model) {
		return shut
	}
	if !holdEnd(s, set, rq.Now).IsZero() {
		return shut
	}
	extra := 0.0
	if placed {
		extra = float64(s.Placed) * set.PlacedShare
	}
	lv := windowsLevel(s.Windows, set, rq.Model, rq.Now, extra)
	if lv == open && (s.LatchUntil.After(rq.Now) || s.retryUntil.After(rq.Now)) {
		lv = soft
	}
	return lv
}

func windowsLevel(ws []Window, set Settings, model string, now time.Time, extra float64) level {
	lv := open
	for _, w := range ws {
		if !counts(w, model, now, set) {
			continue
		}
		if w.UsedPercent >= set.Hard {
			return shut
		}
		if w.UsedPercent+extra >= set.Soft {
			lv = soft
		}
	}
	return lv
}

type Room int

const (
	RoomOpen Room = iota
	RoomAvoided
	RoomFull
)

func RoomOf(ws []Window, set Settings, model string, now time.Time) Room {
	return Room(windowsLevel(ws, set, model, now, 0))
}

const (
	RoomPaused Room = iota + RoomFull + 1
	RoomUnread
)

func SubscriptionRoom(s Subscription, set Settings, now time.Time) Room {
	rq := Request{Now: now}
	if s.Disabled || s.NeedsPerson != "" || !holdEnd(s, set, now).IsZero() {
		return RoomPaused
	}
	lv := levelOf(s, set, rq, true)
	if lv == open && len(s.Windows) == 0 {
		return RoomUnread
	}
	return Room(lv)
}

func ModelDependent(s Subscription, set Settings, now time.Time) bool {
	for _, w := range s.Windows {
		if w.Model != "" && counts(w, w.Model, now, set) && w.UsedPercent >= set.Soft {
			return true
		}
	}
	return false
}

func Next(st State, set Settings, exclude []string, now time.Time) Decision {
	return place(st, set, Request{Now: now, Exclude: exclude}, Placed)
}

func roomAt(s Subscription, set Settings, rq Request) time.Time {
	if s.Disabled || s.NeedsPerson != "" || has(s.Unavailable, rq.Model) {
		return time.Time{}
	}
	at := holdEnd(s, set, rq.Now)
	for _, w := range s.Windows {
		if counts(w, rq.Model, rq.Now, set) && w.UsedPercent >= set.Hard && w.ResetsAt.After(at) {
			at = w.ResetsAt
		}
	}
	return at
}

func first(st State, set Settings, rq Request, max level, placed bool, skip string) (string, bool) {
	for _, s := range st.Order {
		if s.ID != skip && levelOf(s, set, rq, placed) <= max {
			return s.ID, true
		}
	}
	return "", false
}

func find(st State, id string) (Subscription, int) {
	for i, s := range st.Order {
		if s.ID == id {
			return s, i
		}
	}
	return Subscription{}, -1
}

func Choose(st State, set Settings, rq Request) Decision {
	pin, pinned := st.Pins[rq.Conversation]
	cur, at := find(st, pin.Subscription)
	quiet := rq.Now.Sub(pin.LastUsed)
	if rq.Conversation == "" || !pinned || at < 0 || quiet > set.PinIdle {
		return place(st, set, rq, Placed)
	}
	cold := quiet > set.Cold
	switch levelOf(cur, set, rq, false) {
	case shut:
		return place(st, set, rq, HardMove)
	case soft:
		if id, ok := first(st, set, rq, open, true, cur.ID); ok && cold {
			return Decision{Subscription: id, Reason: SoftMove}
		}
	default:
		if cold {
			for _, s := range st.Order[:at] {
				if levelOf(s, set, rq, true) == open {
					return Decision{Subscription: s.ID, Reason: SwitchBack}
				}
			}
		}
	}
	return Decision{Subscription: cur.ID, Reason: Pinned}
}

func place(st State, set Settings, rq Request, why Reason) Decision {
	for _, s := range st.Order {
		if len(s.Windows) == 0 || levelOf(s, set, rq, true) != open {
			continue
		}
		id := s.ID
		if uncertain(s, set, rq) {
			id = fewest(st, set, rq)
		}
		return Decision{Subscription: id, Reason: why}
	}
	if id, ok := first(st, set, rq, open, true, ""); ok {
		return Decision{Subscription: id, Reason: why}
	}
	if id, ok := first(st, set, rq, soft, false, ""); ok {
		return Decision{Subscription: id, Reason: why}
	}
	d := Decision{Reason: NoRoom}
	for _, s := range st.Order {
		if t := roomAt(s, set, rq); !t.IsZero() && (d.RoomAt.IsZero() || t.Before(d.RoomAt)) {
			d.RoomAt = t
		}
	}
	return d
}

func uncertain(s Subscription, set Settings, rq Request) bool {
	if rq.Now.Sub(s.ReadAt) > set.Stale {
		return true
	}
	for _, w := range s.Windows {
		if counts(w, rq.Model, rq.Now, set) && w.UsedPercent+set.Near >= set.Soft {
			return true
		}
	}
	return false
}

func fewest(st State, set Settings, rq Request) string {
	best, n := "", 0
	for _, s := range st.Order {
		if len(s.Windows) > 0 && levelOf(s, set, rq, true) == open && (best == "" || s.Placed < n) {
			best, n = s.ID, s.Placed
		}
	}
	return best
}

func Served(st *State, set Settings, conversation, id string, why Reason, now time.Time) {
	_, at := find(*st, id)
	if at < 0 {
		return
	}
	old, had := st.Pins[conversation]
	if had && old.Subscription != id && (why == SoftMove || why == HardMove || why == RetryMove) {
		if s, i := find(*st, old.Subscription); i >= 0 {
			t := latchEnd(s, set, now)
			provisional := t.IsZero() && why == RetryMove
			if t.IsZero() {
				t = now.Add(set.MaxHold)
			}
			if !provisional {
				st.Order[i].extendLatch(t)
			}
			if why == RetryMove {
				st.Order[i].retryKey = conversation
				st.Order[i].retryUntil = t
			}
		}
	}
	if conversation == "" {
		return
	}
	if !had || old.Subscription != id {
		st.Order[at].Placed++
	}
	if st.Pins == nil {
		st.Pins = map[string]Pin{}
	}
	st.Pins[conversation] = Pin{Subscription: id, LastUsed: now}
	Expire(st, set, now)
}

func (s *Subscription) extendLatch(end time.Time) {
	if end.After(s.LatchUntil) {
		s.LatchUntil = end
	}
}

func ObserveRetryLimit(st *State, set Settings, id, conversation string, windows []Window, now time.Time) bool {
	_, i := find(*st, id)
	if i < 0 || conversation == "" {
		return false
	}
	s := &st.Order[i]
	known := false
	for _, w := range windows {
		if w.UsedPercent >= set.Soft && w.ResetsAt.After(now) {
			known = true
			break
		}
	}
	if s.retryKey == conversation {
		if !known {
			s.extendLatch(s.retryUntil)
		} else if s.retryUntil.After(now) {
			s.extendLatch(latchEnd(*s, set, now))
		}
		s.retryKey, s.retryUntil = "", time.Time{}
	}
	return known
}

func latchEnd(s Subscription, set Settings, now time.Time) time.Time {
	end := holdEnd(s, set, now)
	for _, w := range s.Windows {
		if w.UsedPercent >= set.Soft && w.ResetsAt.After(end) {
			end = w.ResetsAt
		}
	}
	return end
}

func Expire(st *State, set Settings, now time.Time) {
	for i := range st.Order {
		s := &st.Order[i]
		if s.HoldSetAt.After(now) && s.HoldUntil.After(now) {
			if short := now.Add(set.ShortHold); short.Before(s.HoldUntil) {
				s.HoldUntil = short
			}
			s.HoldSetAt = now
		}
	}
	for c, p := range st.Pins {
		if _, at := find(*st, p.Subscription); at < 0 || now.Sub(p.LastUsed) > set.PinIdle {
			delete(st.Pins, c)
		} else if p.LastUsed.After(now) {
			p.LastUsed = now
			st.Pins[c] = p
		}
	}
	over := len(st.Pins) - set.MaxPins
	if set.MaxPins <= 0 || over <= 0 {
		return
	}
	keys := make([]string, 0, len(st.Pins))
	for c := range st.Pins {
		keys = append(keys, c)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := st.Pins[keys[i]], st.Pins[keys[j]]
		if !a.LastUsed.Equal(b.LastUsed) {
			return a.LastUsed.Before(b.LastUsed)
		}
		return keys[i] < keys[j]
	})
	for _, c := range keys[:over] {
		delete(st.Pins, c)
	}
}

func merge(known, read []Window, at time.Time) []Window {
	out := make([]Window, 0, len(known)+len(read))
	named := map[string]bool{}
	for i, w := range read {
		named[w.Name] = true
		if w.At.IsZero() {
			read[i].At = at
		}
	}
	for _, w := range known {
		if !named[w.Name] && (w.ResetsAt.IsZero() || w.ResetsAt.After(at)) {
			out = append(out, w)
		}
	}
	return append(out, read...)
}

type Kind int

const (
	Reading Kind = iota
	Limited
	Unauthorized
	Restricted
	ModelUnavailable
	Cleared
	Other
	Lifted
)

type Observation struct {
	Kind       Kind
	At         time.Time
	Windows    []Window
	RetryAfter time.Duration
	Model      string
}

func Observe(st *State, set Settings, id string, o Observation) {
	_, at := find(*st, id)
	if at < 0 {
		return
	}
	s := &st.Order[at]
	switch o.Kind {
	case Reading:
		if len(o.Windows) == 0 {
			return
		}
		s.Windows, s.ReadAt, s.Placed = merge(s.Windows, o.Windows, o.At), o.At, 0
		if !s.HoldUntil.After(o.At) {
			s.HoldUntil, s.HoldSetAt = time.Time{}, time.Time{}
		}
		under := true
		for _, w := range s.Windows {
			if w.UsedPercent >= set.Release && (w.ResetsAt.IsZero() || w.ResetsAt.After(o.At)) {
				under = false
			}
		}
		if under {
			s.LatchUntil = time.Time{}
			s.retryKey = ""
			s.retryUntil = time.Time{}
		}
	case Limited:
		var nearest, latest time.Time
		for _, w := range s.Windows {
			if !w.ResetsAt.After(o.At) {
				continue
			}
			if w.ResetsAt.After(latest) {
				latest = w.ResetsAt
			}
			if w.UsedPercent >= set.Soft && (nearest.IsZero() || w.ResetsAt.Before(nearest)) {
				nearest = w.ResetsAt
			}
		}
		until := o.At.Add(set.ShortHold)
		switch {
		case o.RetryAfter > 0:
			limit := latest
			if limit.IsZero() {
				limit = o.At.Add(set.MaxHold)
			}
			if until = o.At.Add(o.RetryAfter); until.After(limit) {
				until = limit
			}
		case !nearest.IsZero():
			until = nearest
		}
		if until.After(s.HoldUntil) {
			s.HoldUntil, s.HoldSetAt = until, o.At
		}
	case Unauthorized:
		if s.NeedsPerson != NeedsRestricted {
			s.NeedsPerson = NeedsLogin
		}
	case Restricted:
		s.NeedsPerson = NeedsRestricted
	case ModelUnavailable:
		if o.Model != "" && !has(s.Unavailable, o.Model) {
			s.Unavailable = append(s.Unavailable, o.Model)
		}
	case Cleared:
		if s.NeedsPerson == NeedsLogin {
			s.NeedsPerson = ""
		}
	case Lifted:
		if s.NeedsPerson == NeedsRestricted {
			s.NeedsPerson = ""
		}
	}
}

const (
	OffDisabled   = "disabled"
	OffAuth       = "auth_refused"
	OffRestricted = "restricted"
	OffLimit      = "limit"
)

func Off(s Subscription, set Settings, now time.Time) (string, time.Time) {
	switch {
	case s.Disabled:
		return OffDisabled, time.Time{}
	case s.NeedsPerson == NeedsLogin:
		return OffAuth, time.Time{}
	case s.NeedsPerson != "":
		return OffRestricted, time.Time{}
	}
	if t := holdEnd(s, set, now); !t.IsZero() {
		return OffLimit, t
	}
	full, until := false, time.Time{}
	for _, w := range s.Windows {
		if w.Model != "" || !counts(w, "", now, set) || w.UsedPercent < set.Hard {
			continue
		}
		full = true
		if w.ResetsAt.After(until) {
			until = w.ResetsAt
		}
	}
	if full {
		return OffLimit, until
	}
	return "", time.Time{}
}
