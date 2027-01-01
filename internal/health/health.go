package health

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/snapshot"
)

const FileName = "health.json"

const historyLen = 5

type Entry struct {
	Last         *probe.Result      `json:"last,omitempty"`
	LastSched    time.Time          `json:"lastScheduledAt,omitempty"`
	ProbeDay     string             `json:"probeDay,omitempty"`
	ProbesToday  int                `json:"probesToday,omitempty"`
	History      []probe.Result     `json:"history,omitempty"`
	Usage        *probe.Usage       `json:"usage,omitempty"`
	UsageHistory *allowance.History `json:"usageHistory,omitempty"`
	NearReset    []NearResetMark    `json:"nearReset,omitempty"`
}

type NearResetMark struct {
	Key      string    `json:"key"`
	ResetsAt time.Time `json:"resetsAt"`
}

const maxNearResetMarks = 16

type Registry struct {
	Candidates map[string]*Entry `json:"candidates"`
}

func Load(stateDir string) (*Registry, error) {
	r := &Registry{Candidates: map[string]*Entry{}}
	b, err := snapshot.ReadRecord(filepath.Join(stateDir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if r.Candidates == nil {
		r.Candidates = map[string]*Entry{}
	}
	for id, e := range r.Candidates {
		if e == nil {
			delete(r.Candidates, id)
			continue
		}
		if !e.Usage.Available() {
			e.Usage = nil
		}
		if e.UsageHistory != nil && len(e.UsageHistory.Windows) == 0 {
			e.UsageHistory = nil
		}
	}
	return r, nil
}

func (r *Registry) Save(stateDir string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+FileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, filepath.Join(stateDir, FileName))
}

func (r *Registry) entry(id string) *Entry {
	e, ok := r.Candidates[id]
	if !ok {
		e = &Entry{}
		r.Candidates[id] = e
	}
	return e
}

func (r *Registry) Record(id string, res probe.Result) {
	e := r.entry(id)
	rc := res
	e.Last = &rc
	if e.Usage != nil && res.UsageIdentity != "" && e.Usage.Identity != res.UsageIdentity {
		e.Usage = nil
	}
	if e.UsageHistory != nil && res.UsageIdentity != "" && e.UsageHistory.Identity != res.UsageIdentity {
		e.UsageHistory = nil
	}
	if res.Usage.Available() {
		u := *res.Usage
		e.Usage = &u
		e.UsageHistory = allowance.Add(e.UsageHistory, &u)
	}
	e.History = append([]probe.Result{res}, e.History...)
	if len(e.History) > historyLen {
		e.History = e.History[:historyLen]
	}
	if res.Tier == probe.Scheduled {
		day := res.At.UTC().Format("2006-01-02")
		if e.ProbeDay != day {
			e.ProbeDay, e.ProbesToday = day, 0
		}
		e.ProbesToday++
		e.LastSched = res.At
	}
}

func (r *Registry) Healthy(id string, now time.Time, ttl time.Duration) bool {
	e, ok := r.Candidates[id]
	return ok && e.Last != nil && e.Last.OK && now.Sub(e.Last.At) <= ttl
}

func (r *Registry) Available(c config.Candidate, now time.Time, ttl time.Duration) bool {
	if c.BillingBasis() != billing.Metered {
		return r.Healthy(c.ID, now, ttl)
	}
	e := r.Candidates[c.ID]
	return e == nil || e.Last == nil || e.Last.OK || now.Sub(e.Last.At) > ttl
}

func (r *Registry) Due(c config.Candidate, p config.ProbePolicy, now time.Time) (bool, string) {
	if c.Disabled {
		return false, "disabled"
	}
	if p.Disabled {
		return false, "scheduled probes are off"
	}
	e := r.Candidates[c.ID]
	if e != nil && e.ProbeDay == now.UTC().Format("2006-01-02") && e.ProbesToday >= p.DailyCap {
		return false, "daily cap reached"
	}
	if e != nil && e.Last != nil && e.Last.OK && now.Sub(e.Last.At) < p.Every.Duration {
		return false, "probed recently"
	}
	if e != nil && !e.LastSched.IsZero() && now.Sub(e.LastSched) < p.Every.Duration {
		return false, "probed recently"
	}
	return true, "due"
}

type Summary struct {
	Healthy  []string `json:"healthy"`
	Eligible []string `json:"eligible"`
	Distinct int      `json:"distinct"`
	Min      int      `json:"min"`
	Span     string   `json:"span"`
	Meets    bool     `json:"meets"`
}

func Evaluate(fb *config.Fallbacks, r *Registry, now time.Time, activeID, activeGroup string) Summary {
	s := Summary{Healthy: []string{}, Eligible: []string{}, Min: fb.Redundancy.MinHealthy, Span: fb.Redundancy.Span}
	keys := map[string]bool{}
	for _, c := range fb.Candidates {
		if c.Disabled || c.ID == activeID || (activeGroup != "" && c.Group == activeGroup) {
			continue
		}
		s.Eligible = append(s.Eligible, c.ID)
		if !r.Available(c, now, fb.Probe.TTL.Duration) {
			continue
		}
		s.Healthy = append(s.Healthy, c.ID)
		switch fb.Redundancy.Span {
		case "provider":
			keys[c.Provider] = true
		case "group":
			keys[c.Group] = true
		default:
			keys[c.ID] = true
		}
	}
	s.Distinct = len(keys)
	s.Meets = s.Distinct >= s.Min && len(s.Healthy) > 0
	return s
}

func (r *Registry) IDs() []string {
	var ids []string
	for id := range r.Candidates {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

const (
	TimingDue          = "due"
	TimingNearReset    = "near_reset"
	TimingRecent       = "probed recently"
	TimingCapReached   = "daily cap reached"
	TimingScheduledOff = "scheduled probes are off"
)

func (r *Registry) TimingProbe(c config.Candidate, t config.Timing, p config.ProbePolicy, identity string, now time.Time) (bool, string, *NearResetMark) {
	if p.Disabled {
		return false, TimingScheduledOff, nil
	}
	e := r.Candidates[c.ID]
	if e != nil && e.ProbeDay == now.UTC().Format("2006-01-02") && e.ProbesToday >= p.DailyCap {
		return false, TimingCapReached, nil
	}
	if e != nil && e.Usage.For(identity) {
		for _, key := range t.Windows {
			for _, w := range e.Usage.Windows {
				if w.Key != key || w.ResetsAt == nil {
					continue
				}
				at := *w.ResetsAt
				if !now.Before(at) || at.Sub(now) > t.NearReset.Duration || !e.Usage.At.Before(at.Add(-t.NearReset.Duration)) {
					continue
				}
				if e.markedNearReset(key, at) {
					continue
				}
				return true, TimingNearReset, &NearResetMark{Key: key, ResetsAt: at.UTC()}
			}
		}
	}
	if e != nil && e.Last != nil && e.Last.OK && now.Sub(e.Last.At) < t.ProbeEvery.Duration {
		return false, TimingRecent, nil
	}
	if e != nil && !e.LastSched.IsZero() && now.Sub(e.LastSched) < t.ProbeEvery.Duration {
		return false, TimingRecent, nil
	}
	return true, TimingDue, nil
}

func (e *Entry) markedNearReset(key string, at time.Time) bool {
	for _, m := range e.NearReset {
		if m.Key == key && m.ResetsAt.Equal(at) {
			return true
		}
	}
	return false
}

func (r *Registry) MarkNearReset(id string, m NearResetMark, now time.Time) {
	e := r.entry(id)
	kept := []NearResetMark{}
	for _, x := range e.NearReset {
		if x.ResetsAt.After(now) && !(x.Key == m.Key && x.ResetsAt.Equal(m.ResetsAt)) {
			kept = append(kept, x)
		}
	}
	kept = append(kept, m)
	if len(kept) > maxNearResetMarks {
		kept = kept[len(kept)-maxNearResetMarks:]
	}
	e.NearReset = kept
}
