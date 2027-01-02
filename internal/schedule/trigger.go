package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	KindCron  = "cron"
	KindEvery = "every"
)

const (
	MinSpacing    = 15 * time.Minute
	OnTime        = 10 * time.Minute
	spacingSample = 500
)

type Trigger struct {
	Kind     string    `json:"kind"`
	Cron     string    `json:"cron,omitempty"`
	Timezone string    `json:"timezone,omitempty"`
	Every    string    `json:"every,omitempty"`
	Anchor   time.Time `json:"anchor,omitempty"`
}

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
			return compiled{}, atField(FieldTimezone, err)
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

func (t Trigger) singleStep() bool {
	if t.Kind != KindCron {
		return false
	}
	for _, item := range strings.FieldsFunc(t.Cron, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		value, step, ok := strings.Cut(item, "/")
		n, err := strconv.Atoi(step)
		if ok && err == nil && n == 1 && value != "*" && !strings.Contains(value, "-") {
			return true
		}
	}
	return false
}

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

func (t Trigger) Location() *time.Location {
	if c, err := t.compile(); err == nil && c.loc != nil {
		return c.loc
	}
	return time.UTC
}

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
			out = append(out[1:], f)
		}
		n++
		at = f
	}
	return out, n
}
