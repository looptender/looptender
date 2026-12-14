package away

import (
	"errors"
	"slices"
	"time"
)

const (
	DigestOff     = "off"
	DefaultDigest = "2h"
	MaxDigests    = 12
	MinDigestGap  = time.Hour
)

var DigestCadences = []string{DigestOff, "1h", "2h", "4h", "8h"}

var ErrDigest = errors.New("the digest cadence must be 1h, 2h, 4h, 8h or off")

type Digest struct {
	Every  string    `json:"every"`
	Sent   int       `json:"sent"`
	LastAt time.Time `json:"lastAt,omitzero"`
	Held   int       `json:"held"`
}

func DigestInterval(every string) time.Duration {
	switch every {
	case "1h":
		return time.Hour
	case "2h":
		return 2 * time.Hour
	case "4h":
		return 4 * time.Hour
	case "8h":
		return 8 * time.Hour
	}
	return 0
}

func (d Digest) valid(since time.Time) bool {
	if !slices.Contains(DigestCadences, d.Every) || d.Sent < 0 || d.Sent > MaxDigests || d.Held < 0 {
		return false
	}
	return d.LastAt.IsZero() || !d.LastAt.Before(since)
}

func (r Record) DigestEvery() string {
	if r.Digest == nil {
		return DigestOff
	}
	return r.Digest.Every
}

func (r Record) Batching() bool {
	return r.Active() && r.DigestEvery() != DigestOff
}

func (r Record) DigestDue(now time.Time) bool {
	if !r.Batching() || r.Digest.Sent >= MaxDigests {
		return false
	}
	gap := DigestInterval(r.Digest.Every)
	if gap < MinDigestGap {
		return false
	}
	from := r.Since
	if !r.Digest.LastAt.IsZero() {
		from = r.Digest.LastAt
	}
	return !now.Before(from.Add(gap))
}

func NoteDigest(r Record, now time.Time) Record {
	next := r
	d := Digest{Every: DigestOff}
	if r.Digest != nil {
		d = *r.Digest
	}
	d.Sent++
	d.LastAt, d.Held = now, 0
	next.Digest = &d
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next
}

func NoteHeld(r Record, now time.Time) Record {
	next := r
	d := Digest{Every: DigestOff}
	if r.Digest != nil {
		d = *r.Digest
	}
	d.Held++
	next.Digest = &d
	next.ChangedAt, next.Generation = now, r.Generation+1
	return next
}

func Immediate(eventType, hold string, sendLimit, allHeld bool) bool {
	switch {
	case eventType == "away":
		return true
	case hold == HoldRefused || hold == HoldRestricted:
		return true
	case sendLimit, allHeld:
		return true
	}
	return false
}
