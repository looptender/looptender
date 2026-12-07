package schedule

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Trigger kinds.
const (
	KindCron  = "cron"
	KindEvery = "every"
)

// Limits from the owned-schedules contract.
const (
	// MinSpacing is the shortest time allowed between two fires of one
	// schedule. It also caps a schedule at 96 fires in any 24 hours.
	MinSpacing = 15 * time.Minute
	// OnTime is how late a slot may be and still count as on time.
	OnTime = 10 * time.Minute
	// spacingSample is how many upcoming fires are checked for spacing.
	spacingSample = 500
)

// Trigger says when a schedule fires.
type Trigger struct {
	Kind     string `json:"kind"`
	Cron     string `json:"cron,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	// Every and Anchor: fires are Anchor + k*Every in absolute time.
	Every  string    `json:"every,omitempty"`
	Anchor time.Time `json:"anchor,omitempty"`
}

// compiled is a validated trigger ready to compute fires.
type compiled struct {
	cron   Cron
	loc    *time.Location
	every  time.Duration
	anchor time.Time
	kind   string
}

func loadZone(name string) (*time.Location, error) {
	if name == "" {
		return nil, errors.New("a cron schedule needs --timezone, an IANA name such as Europe/Berlin")
	}
	if name == "Local" || !strings.Contains(name, "/") && name != "UTC" {
		return nil, fmt.Errorf("time zone %q is not an IANA Area/City name (or UTC)", name)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("time zone %q is not known on this device", name)
	}
	return loc, nil
}

func (t Trigger) compile() (compiled, error) {
	switch t.Kind {
	case KindCron:
		if t.Every != "" || !t.Anchor.IsZero() {
			return compiled{}, errors.New("a cron trigger takes no interval or anchor")
		}
		c, err := ParseCron(t.Cron)
		if err != nil {
			return compiled{}, err
		}
		loc, err := loadZone(t.Timezone)
		if err != nil {
			return compiled{}, err
		}
		return compiled{kind: KindCron, cron: c, loc: loc}, nil
	case KindEvery:
		if t.Cron != "" || t.Timezone != "" {
			return compiled{}, errors.New("an interval trigger takes no cron expression or time zone")
		}
		d, err := time.ParseDuration(t.Every)
		if err != nil {
			return compiled{}, fmt.Errorf("interval %q is not a duration such as 30m or 6h", t.Every)
		}
		if d < MinSpacing || d%time.Minute != 0 {
			return compiled{}, fmt.Errorf("interval must be whole minutes and at least %s", MinSpacing)
		}
		if t.Anchor.IsZero() {
			return compiled{}, errors.New("an interval trigger needs an anchor")
		}
		return compiled{kind: KindEvery, every: d, anchor: t.Anchor.UTC()}, nil
	}
	return compiled{}, fmt.Errorf("trigger kind %q is not cron or every", t.Kind)
}

// next returns the first fire strictly after after.
func (c compiled) next(after time.Time) (time.Time, bool) {
	if c.kind == KindCron {
		return c.cron.Next(after, c.loc)
	}
	if after.Before(c.anchor) {
		return c.anchor, true
	}
	k := after.Sub(c.anchor)/c.every + 1
	return c.anchor.Add(k * c.every), true
}

// Validate checks the trigger and that its fires are at least MinSpacing
// apart.
func (t Trigger) Validate(now time.Time) error {
	c, err := t.compile()
	if err != nil {
		return err
	}
	prev, ok := c.next(now)
	if !ok {
		return errors.New("the cron expression never fires")
	}
	for i := 0; i < spacingSample; i++ {
		n, ok := c.next(prev)
		if !ok {
			break
		}
		if n.Sub(prev) < MinSpacing {
			return fmt.Errorf("fires at %s and %s are less than %s apart", prev.UTC().Format(time.RFC3339), n.UTC().Format(time.RFC3339), MinSpacing)
		}
		prev = n
	}
	return nil
}

// NextFires returns up to n fires strictly after after.
func (t Trigger) NextFires(after time.Time, n int) ([]time.Time, error) {
	c, err := t.compile()
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for len(out) < n {
		f, ok := c.next(after)
		if !ok {
			break
		}
		out = append(out, f)
		after = f
	}
	return out, nil
}

// Location is the zone fires are shown in: the cron zone, or UTC.
func (t Trigger) Location() *time.Location {
	if c, err := t.compile(); err == nil && c.loc != nil {
		return c.loc
	}
	return time.UTC
}

// slotsBetween returns the fires in (from, to], at most limit of them, and
// how many there were in all (counting stops at countLimit).
func (c compiled) slotsBetween(from, to time.Time, limit, countLimit int) ([]time.Time, int) {
	var out []time.Time
	n := 0
	for at := from; n < countLimit; {
		f, ok := c.next(at)
		if !ok || f.After(to) {
			break
		}
		if len(out) < limit {
			out = append(out, f)
		} else {
			out = append(out[1:], f) // keep the latest
		}
		n++
		at = f
	}
	return out, n
}
