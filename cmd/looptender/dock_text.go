package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type dockPart struct {
	T  string     `json:"t,omitempty"`
	At *time.Time `json:"at,omitempty"`
	F  string     `json:"f,omitempty"`

	caveat bool
}

type dockText []dockPart

type dockNote struct {
	Tone string   `json:"tone"`
	Text dockText `json:"text"`
}

func caveat(text string) dockText {
	return dockText{{T: text, caveat: true}}
}

func caveatPositions(lines []dockText) []int {
	var at []int
	for i, line := range lines {
		if slices.ContainsFunc(line, func(p dockPart) bool { return p.caveat }) {
			at = append(at, i)
		}
	}
	return at
}

func txt(a ...any) dockText {
	out := dockText{}
	for _, v := range a {
		switch x := v.(type) {
		case string:
			if x != "" {
				out = append(out, dockPart{T: x})
			}
		case dockPart:
			out = append(out, x)
		case dockText:
			out = append(out, x...)
		}
	}
	return out
}

func tm(t time.Time, f string) dockPart {
	u := t.UTC()
	return dockPart{At: &u, F: f}
}

func (d dockText) render(readAt time.Time) string { return d.renderIn(readAt, time.UTC, false) }

func (d dockText) renderLocal(readAt time.Time, loc *time.Location) string {
	return d.renderIn(readAt, loc, true)
}

func (d dockText) renderIn(readAt time.Time, loc *time.Location, zone bool) string {
	var b strings.Builder
	for _, p := range d {
		if p.At == nil {
			b.WriteString(p.T)
			continue
		}
		t := p.At.In(loc)
		far := t.Sub(readAt) > 365*24*time.Hour || readAt.Sub(t) > 365*24*time.Hour
		date := "Mon 2 Jan"
		if far {
			date += " 2006"
		}
		switch p.F {
		case "date":
			b.WriteString(t.Format(date))
		case "clock":
			if !far && absDuration(t.Sub(readAt)) < 18*time.Hour {
				b.WriteString(t.Format("15:04"))
			} else {
				b.WriteString(t.Format(date + ", 15:04"))
			}
		default:
			b.WriteString(t.Format(date + ", 15:04"))
		}
		if zone {
			b.WriteString(" " + dockOffset(t))
		}
	}
	return b.String()
}

func dockOffset(t time.Time) string {
	_, off := t.Zone()
	if off == 0 {
		return "UTC"
	}
	if off%3600 == 0 {
		return t.Format("-07")
	}
	return t.Format("-07:00")
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func dockSpan(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	s := int64(d / time.Second)
	m := int64((d + 30*time.Second) / time.Minute)
	switch {
	case s < 45:
		return "under a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	}
	h, mm := m/60, m%60
	if h < 48 {
		if mm > 0 && h < 6 {
			return fmt.Sprintf("%d h %d min", h, mm)
		}
		return fmt.Sprintf("%d h", h)
	}
	days, hh := h/24, h%24
	if hh > 0 {
		return fmt.Sprintf("%d days %d h", days, hh)
	}
	return fmt.Sprintf("%d days", days)
}

func dockAgo(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < -time.Minute:
		return "in the future (check the clock of the computer running Looptender)"
	case d < 45*time.Second:
		return "just now"
	}
	return dockSpan(d) + " ago"
}

func dockUntil(now, t time.Time) dockText {
	if !t.After(now) {
		return txt(tm(t, "clock"), " (passed)")
	}
	return txt("in "+dockSpan(t.Sub(now))+" (", tm(t, "clock"), ")")
}

func dockSaneReset(now time.Time, t *time.Time) bool {
	return t != nil && !t.IsZero() && absDuration(t.Sub(now)) <= 400*24*time.Hour
}

var dockOrdinals = []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth"}

func dockOrdinal(n int) string {
	if n >= 1 && n <= len(dockOrdinals) {
		return dockOrdinals[n-1]
	}
	suffix := "th"
	if r := n % 100; r < 11 || r > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

func dockCapital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func dockPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func dockHandoffClasses(classes []string) string {
	words := []string{}
	for _, c := range classes {
		switch c {
		case "rate_limit":
			words = append(words, "usage limits")
		case "auth":
			words = append(words, "sign-in failures")
		case "overloaded":
			words = append(words, "provider overload")
		case "network":
			words = append(words, "network failures")
		case "unknown":
			words = append(words, "unclassified errors")
		default:
			words = append(words, clip(strings.ReplaceAll(c, "_", " "), 40))
		}
	}
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}
