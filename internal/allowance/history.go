package allowance

import (
	"encoding/json"
	"math"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/probe"
)

const (
	MaxSamples = 24
	MaxWindows = 8
	SameReset  = 5 * time.Minute
)

type History struct {
	Identity string   `json:"identity"`
	Windows  []Series `json:"windows"`
}

type Series struct {
	Key      string    `json:"key"`
	ResetsAt time.Time `json:"resetsAt"`
	Samples  []Sample  `json:"samples"`
}

type Sample struct {
	At   time.Time `json:"at"`
	Used float64   `json:"used"`
}

func (h *History) Find(key string) *Series {
	if h == nil {
		return nil
	}
	for i := range h.Windows {
		if h.Windows[i].Key == key {
			return &h.Windows[i]
		}
	}
	return nil
}

func (h *History) For(identity string) bool {
	return h != nil && identity != "" && h.Identity == identity && len(h.Windows) > 0
}

func Add(h *History, u *probe.Usage) *History {
	if !u.Available() {
		return h
	}
	clockAhead := false
	for _, w := range u.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(u.At) {
			clockAhead = true
		}
	}
	out := &History{Identity: u.Identity}
	if h != nil && h.Identity == u.Identity {
		for _, s := range h.Windows {
			if !clockAhead && !s.ResetsAt.After(u.At) {
				continue
			}
			c := s.clone()
			kept := c.Samples[:0]
			for _, x := range c.Samples {
				if !x.At.After(u.At) {
					kept = append(kept, x)
				}
			}
			if c.Samples = kept; len(c.Samples) > 0 {
				out.Windows = append(out.Windows, c)
			}
		}
	}
	for _, w := range u.Windows {
		if w.ResetsAt == nil || !w.ResetsAt.After(u.At) {
			continue
		}
		sample := Sample{At: u.At.UTC(), Used: w.Used}
		s := out.Find(w.Key)
		switch {
		case s == nil:
			out.Windows = append(out.Windows, Series{Key: w.Key, ResetsAt: w.ResetsAt.UTC(), Samples: []Sample{sample}})
			continue
		case !sample.At.After(s.Samples[len(s.Samples)-1].At):
			continue
		case absDuration(s.ResetsAt.Sub(*w.ResetsAt)) > SameReset:
			*s = Series{Key: w.Key, ResetsAt: w.ResetsAt.UTC(), Samples: []Sample{sample}}
			continue
		}
		s.ResetsAt = w.ResetsAt.UTC()
		s.Samples = append(s.Samples, sample)
		if len(s.Samples) > MaxSamples {
			s.Samples = s.Samples[len(s.Samples)-MaxSamples:]
		}
	}
	out.bound()
	if len(out.Windows) == 0 {
		return nil
	}
	return out
}

func (h *History) bound() {
	if len(h.Windows) > MaxWindows {
		sort.SliceStable(h.Windows, func(i, j int) bool { return h.Windows[i].newest().After(h.Windows[j].newest()) })
		h.Windows = h.Windows[:MaxWindows]
	}
	sort.Slice(h.Windows, func(i, j int) bool { return h.Windows[i].Key < h.Windows[j].Key })
}

func (s Series) clone() Series {
	s.Samples = append([]Sample(nil), s.Samples...)
	return s
}

func (s Series) newest() time.Time {
	if len(s.Samples) == 0 {
		return time.Time{}
	}
	return s.Samples[len(s.Samples)-1].At
}

func (h *History) UnmarshalJSON(b []byte) error {
	type plain History
	var p plain
	*h = History{}
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	identity, ok := probe.UsageToken(p.Identity)
	if !ok {
		return nil
	}
	out := History{Identity: identity}
	seen := map[string]bool{}
	for _, s := range p.Windows {
		key, ok := probe.UsageToken(s.Key)
		if !ok || seen[key] || s.ResetsAt.IsZero() || len(s.Samples) == 0 {
			continue
		}
		clean := Series{Key: key, ResetsAt: s.ResetsAt.UTC()}
		valid := true
		for _, x := range s.Samples {
			if x.At.IsZero() || math.IsNaN(x.Used) || x.Used < 0 || x.Used > 1 ||
				(len(clean.Samples) > 0 && !x.At.After(clean.Samples[len(clean.Samples)-1].At)) {
				valid = false
				break
			}
			clean.Samples = append(clean.Samples, Sample{At: x.At.UTC(), Used: x.Used})
		}
		if !valid {
			continue
		}
		if len(clean.Samples) > MaxSamples {
			clean.Samples = clean.Samples[len(clean.Samples)-MaxSamples:]
		}
		seen[key] = true
		out.Windows = append(out.Windows, clean)
	}
	out.bound()
	*h = out
	return nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
