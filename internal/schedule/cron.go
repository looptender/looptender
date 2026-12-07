package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed five-field expression: minute, hour, day of month, month
// and day of week. Each field is a bit set of the values it matches.
type Cron struct {
	minute, hour, dom, month, dow uint64
	// domAny and dowAny: the field was written starting with "*". When both
	// day fields are restricted, a day matches if either matches.
	domAny, dowAny bool
}

type cronField struct {
	name     string
	min, max int
}

var cronFields = [5]cronField{
	{"minute", 0, 59}, {"hour", 0, 23}, {"day of month", 1, 31}, {"month", 1, 12}, {"day of week", 0, 7},
}

// MaxCronLength bounds an expression's text.
const MaxCronLength = 100

// ParseCron parses a five-field expression. Names, shortcuts such as
// @daily and a seconds field are not accepted.
func ParseCron(expr string) (Cron, error) {
	if len(expr) > MaxCronLength {
		return Cron{}, errors.New("cron expression is longer than 100 characters")
	}
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return Cron{}, errors.New("cron expression needs exactly five fields: minute hour day-of-month month day-of-week")
	}
	var c Cron
	sets := [5]*uint64{&c.minute, &c.hour, &c.dom, &c.month, &c.dow}
	for i, p := range parts {
		set, err := parseCronField(p, cronFields[i])
		if err != nil {
			return Cron{}, err
		}
		*sets[i] = set
	}
	if c.dow&(1<<7) != 0 { // 7 is Sunday, as is 0
		c.dow = c.dow&^(1<<7) | 1
	}
	c.domAny = strings.HasPrefix(parts[2], "*")
	c.dowAny = strings.HasPrefix(parts[4], "*")
	return c, nil
}

func parseCronField(text string, f cronField) (uint64, error) {
	var set uint64
	for _, item := range strings.Split(text, ",") {
		bad := fmt.Errorf("cron %s field %q is not valid", f.name, item)
		lo, hi, step := f.min, f.max, 1
		rangePart := item
		if i := strings.IndexByte(item, '/'); i >= 0 {
			n, err := strconv.Atoi(item[i+1:])
			if err != nil || n < 1 || n > f.max+1 {
				return 0, bad
			}
			step, rangePart = n, item[:i]
		}
		switch {
		case rangePart == "*":
		case strings.Contains(rangePart, "-"):
			a, b, _ := strings.Cut(rangePart, "-")
			x, err1 := strconv.Atoi(a)
			y, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil || x > y {
				return 0, bad
			}
			lo, hi = x, y
		default:
			x, err := strconv.Atoi(rangePart)
			if err != nil {
				return 0, bad
			}
			lo = x
			if step == 1 {
				hi = x // a single value; "5/10" means 5 through the maximum
			}
		}
		if lo < f.min || hi > f.max {
			return 0, fmt.Errorf("cron %s field %q is outside %d-%d", f.name, item, f.min, f.max)
		}
		for v := lo; v <= hi; v += step {
			set |= 1 << uint(v)
		}
	}
	return set, nil
}

func (c Cron) matchesDay(t time.Time) bool {
	dom := c.dom&(1<<uint(t.Day())) != 0
	dow := c.dow&(1<<uint(t.Weekday())) != 0
	if c.domAny || c.dowAny {
		return dom && dow
	}
	return dom || dow
}

// cronSearchLimit bounds how far ahead Next looks. Every valid expression
// that can fire at all fires within this time (29 February included).
const cronSearchLimit = 5 * 366 * 24 * time.Hour

// Next returns the first instant strictly after after, at a whole minute,
// whose wall clock in loc matches. A wall time that does not exist in loc
// (a daylight-saving gap) never matches; one that occurs twice matches at
// its first instant only. ok is false when nothing matches within five
// years.
func (c Cron) Next(after time.Time, loc *time.Location) (time.Time, bool) {
	t := after.UTC().Truncate(time.Minute).Add(time.Minute)
	end := after.Add(cronSearchLimit)
	// jump moves to a later local boundary, starting a little early so that
	// a boundary that occurs twice (or not at all) is never stepped over.
	jump := func(to time.Time) {
		switch early := to.Add(-2 * time.Hour); {
		case early.After(t):
			to = early
		case !to.After(t):
			to = t.Add(time.Minute)
		}
		t = to.UTC().Truncate(time.Minute)
	}
	for t.Before(end) {
		l := t.In(loc)
		switch {
		case c.month&(1<<uint(l.Month())) == 0:
			jump(time.Date(l.Year(), l.Month()+1, 1, 0, 0, 0, 0, loc))
		case !c.matchesDay(l):
			jump(time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, loc))
		case c.hour&(1<<uint(l.Hour())) == 0:
			t = t.Add(time.Duration(60-l.Minute()) * time.Minute)
		case c.minute&(1<<uint(l.Minute())) == 0 || repeatedWall(t, loc):
			t = t.Add(time.Minute)
		default:
			return t, true
		}
	}
	return time.Time{}, false
}

// repeatedWall reports whether t's wall clock in loc already occurred at an
// earlier instant, as in the hour repeated when daylight saving ends.
func repeatedWall(t time.Time, loc *time.Location) bool {
	l := t.In(loc)
	for _, d := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour} {
		p := t.Add(-d).In(loc)
		if p.Year() == l.Year() && p.YearDay() == l.YearDay() && p.Hour() == l.Hour() && p.Minute() == l.Minute() {
			return true
		}
	}
	return false
}
