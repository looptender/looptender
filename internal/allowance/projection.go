package allowance

import (
	"math"
	"time"
)

const (
	DefaultMinSpan     = 6 * time.Hour
	DefaultMinReadings = 3
	DefaultMaxAhead    = 4
	DefaultRounding    = 0.01
)

type Rules struct {
	MinSpan     time.Duration
	MinReadings int
	MaxAge      time.Duration
	MaxAhead    float64
	Rounding    float64
}

func DisplayRules(maxAge time.Duration) Rules {
	return Rules{MinSpan: DefaultMinSpan, MinReadings: DefaultMinReadings, MaxAge: maxAge, MaxAhead: DefaultMaxAhead, Rounding: DefaultRounding}
}

const (
	NoHistory      = "no_history"
	NoResetTime    = "no_reset_time"
	WindowReset    = "window_reset"
	TooFewReadings = "too_few_readings"
	NewestTooOld   = "newest_too_old"
	SpanTooShort   = "span_too_short"
	TooEarly       = "too_early"
	UsedWentDown   = "used_went_down"
)

type Projection struct {
	Projected      bool
	Reason         string
	Readings       int
	Ignored        int
	Span           time.Duration
	NewestAt       time.Time
	ResetsAt       time.Time
	UsedUpSince    *time.Time
	UsedAtReset    float64
	RunsOutAt      *time.Time
	WithinRounding bool
}

func Project(s *Series, now time.Time, r Rules) Projection {
	if s == nil || len(s.Samples) == 0 {
		return Projection{Reason: NoHistory}
	}
	samples := make([]Sample, 0, len(s.Samples))
	for _, x := range s.Samples {
		if !x.At.After(now) {
			samples = append(samples, x)
		}
	}
	p := Projection{Readings: len(samples), Ignored: len(s.Samples) - len(samples), ResetsAt: s.ResetsAt}
	if !s.ResetsAt.After(now) {
		p.Reason = WindowReset
		return p
	}
	if len(samples) == 0 {
		p.Reason = TooFewReadings
		return p
	}
	oldest, newest := samples[0], samples[len(samples)-1]
	p.Span, p.NewestAt = newest.At.Sub(oldest.At), newest.At
	if newest.Used >= 1 {
		since := newest.At
		for i := len(samples) - 1; i >= 0 && samples[i].Used >= 1; i-- {
			since = samples[i].At
		}
		p.Projected, p.UsedUpSince, p.UsedAtReset = true, &since, 1
		return p
	}
	ahead := s.ResetsAt.Sub(newest.At)
	switch {
	case len(samples) < max(2, r.MinReadings):
		p.Reason = TooFewReadings
	case r.MaxAge > 0 && now.Sub(newest.At) > r.MaxAge:
		p.Reason = NewestTooOld
	case p.Span < r.MinSpan || p.Span <= 0:
		p.Reason = SpanTooShort
	case wentDown(samples):
		p.Reason = UsedWentDown
	case r.MaxAhead > 0 && ahead.Seconds() > r.MaxAhead*p.Span.Seconds():
		p.Reason = TooEarly
	}
	if p.Reason != "" {
		return p
	}
	slope, slack := fit(samples)
	p.Projected = true
	p.UsedAtReset = newest.Used + slope*ahead.Seconds()
	if p.UsedAtReset < 1 {
		return p
	}
	low := math.Max(0, slope-r.Rounding*slack)
	if newest.Used-r.Rounding+low*ahead.Seconds() < 1 {
		p.WithinRounding = true
		return p
	}
	t := newest.At.Add(time.Duration(math.Round((1-newest.Used)/slope)) * time.Second)
	p.RunsOutAt = &t
	return p
}

func fit(samples []Sample) (slope, slack float64) {
	t0 := samples[0].At
	var mt, mu float64
	for _, x := range samples {
		mt += x.At.Sub(t0).Seconds()
		mu += x.Used
	}
	n := float64(len(samples))
	mt, mu = mt/n, mu/n
	var sxy, sxx, sabs float64
	for _, x := range samples {
		dt := x.At.Sub(t0).Seconds() - mt
		sxy += dt * (x.Used - mu)
		sxx += dt * dt
		sabs += math.Abs(dt)
	}
	return math.Max(0, sxy/sxx), sabs / sxx
}

func wentDown(samples []Sample) bool {
	for i := 1; i < len(samples); i++ {
		if samples[i].Used < samples[i-1].Used-1e-9 {
			return true
		}
	}
	return false
}
