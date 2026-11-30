package wakecache

import (
	"testing"
	"time"
)

func TestByTimes(t *testing.T) {
	end := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	h, m := time.Hour, time.Minute
	for _, c := range []struct {
		name     string
		ended    time.Time
		after    time.Duration
		lifetime time.Duration
		want     Label
	}{
		{"at the turn's end", end, 0, h, Warm},
		{"five minutes after", end, 5 * m, h, Warm},
		{"just inside the lifetime", end, h - time.Nanosecond, h, Warm},
		{"at the lifetime", end, h, h, Cold},
		{"well past the lifetime", end, 2 * h, h, Cold},
		{"a five-minute lifetime, a five-minute check", end, 5 * m, 5 * m, Cold},
		{"a five-minute lifetime, four minutes", end, 4 * m, 5 * m, Warm},
		{"no turn end on record", time.Time{}, 5 * m, h, Unknown},
		{"the turn ended after the wake (a clock that moved)", end, -m, h, Unknown},
		{"no lifetime", end, 5 * m, 0, Unknown},
		{"a negative lifetime", end, 5 * m, -h, Unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := ByTimes(c.ended, end.Add(c.after), c.lifetime); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
	if got := ByTimes(end, time.Time{}, h); got != Unknown {
		t.Fatalf("no wake time: %s", got)
	}
}

func TestByTokens(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	for _, c := range []struct {
		name                 string
		input, cached, write *int64
		want                 Label
	}{
		{"nearly all read from the cache", n(100000), n(98000), nil, Warm},
		{"exactly half", n(1000), n(500), nil, Warm},
		{"just under half", n(1000), n(499), nil, Cold},
		{"nothing read from the cache", n(100000), n(0), nil, Cold},
		{"all read from the cache", n(1000), n(1000), nil, Warm},
		{"no input count", nil, n(500), nil, Unknown},
		{"no cached count", n(1000), nil, nil, Unknown},
		{"no counts", nil, nil, nil, Unknown},
		{"a cache-write count: another shape, not read", n(1000), n(900), n(50), Unknown},
		{"a zero cache-write count is still another shape", n(1000), n(900), n(0), Unknown},
		{"more cached than input: another meaning, not read", n(1000), n(5000), nil, Unknown},
		{"no input", n(0), n(0), nil, Unknown},
		{"a negative count", n(1000), n(-1), nil, Unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := ByTokens(c.input, c.cached, c.write); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}
