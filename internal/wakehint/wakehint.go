package wakehint

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
)

const (
	Version            = 1
	FileName           = "wake-hint.json"
	LockName           = "wake-hint"
	DefaultMinInterval = 15 * time.Second
	MinIntervalFloor   = 1 * time.Second
	DefaultMaxPerHour  = 60
	MaxPerHourCeiling  = 240
	MaxEventIDLen      = 64
	MaxSeenEventIDs    = 64
	MaxRecentDelays    = 32
	RateWindow         = time.Hour
	clockTolerance     = time.Minute
	maxRecordBytes     = 256 * 1024
)

type Source string

const (
	SourceHeadlessExit Source = "headless_exit"
	SourceBBPlugin     Source = "bb_plugin"
	SourceHook         Source = "hook"
	SourceCLI          Source = "cli"
	SourceScheduler    Source = "scheduler"
)

var allowedSources = []Source{
	SourceHeadlessExit,
	SourceBBPlugin,
	SourceHook,
	SourceCLI,
	SourceScheduler,
}

func AllowedSources() []Source {
	out := make([]Source, len(allowedSources))
	copy(out, allowedSources)
	return out
}

func (s Source) Valid() bool {
	return slices.Contains(allowedSources, s)
}

func ParseSource(raw string) (Source, error) {
	s := Source(raw)
	if !s.Valid() {
		return "", fmt.Errorf("invalid wake hint source %q; allowed: headless_exit, bb_plugin, hook, cli, scheduler", raw)
	}
	return s, nil
}

type Verdict string

const (
	VerdictRun         Verdict = "run"
	VerdictCoalesced   Verdict = "coalesced"
	VerdictRateLimited Verdict = "rate_limited"
	VerdictDuplicate   Verdict = "duplicate"
	VerdictExpired     Verdict = "expired"
)

type Hint struct {
	Source     Source    `json:"source"`
	EventID    string    `json:"eventId,omitempty"`
	ReceivedAt time.Time `json:"receivedAt"`
	ExpiresAt  time.Time `json:"expiresAt,omitempty"`
}

type Policy struct {
	MinInterval time.Duration
	MaxPerHour  int
}

type SourceMetrics struct {
	Recorded    int `json:"recorded,omitempty"`
	Triggered   int `json:"triggered,omitempty"`
	Coalesced   int `json:"coalesced,omitempty"`
	Duplicated  int `json:"duplicated,omitempty"`
	RateLimited int `json:"rateLimited,omitempty"`
	Expired     int `json:"expired,omitempty"`
}

type DelaySample struct {
	Source      Source    `json:"source"`
	ReceivedAt  time.Time `json:"receivedAt"`
	TriggeredAt time.Time `json:"triggeredAt"`
	DelayMs     int64     `json:"delayMs"`
}

type Metrics struct {
	BySource     map[Source]SourceMetrics `json:"bySource,omitempty"`
	RecentDelays []DelaySample            `json:"recentDelays,omitempty"`
}

type MetricsSummary struct {
	TotalRecorded    int                      `json:"totalRecorded"`
	TotalTriggered   int                      `json:"totalTriggered"`
	TotalCoalesced   int                      `json:"totalCoalesced"`
	TotalDuplicated  int                      `json:"totalDuplicated"`
	TotalRateLimited int                      `json:"totalRateLimited"`
	TotalExpired     int                      `json:"totalExpired"`
	SampleCount      int                      `json:"sampleCount"`
	MinDelayMs       *int64                   `json:"minDelayMs,omitempty"`
	MedianDelayMs    *int64                   `json:"medianDelayMs,omitempty"`
	MaxDelayMs       *int64                   `json:"maxDelayMs,omitempty"`
	BySource         map[Source]SourceMetrics `json:"bySource,omitempty"`
}

type File struct {
	Version         int         `json:"version"`
	Pending         bool        `json:"pending"`
	CoalescedCount  int         `json:"coalescedCount"`
	FirstPendingAt  time.Time   `json:"firstPendingAt,omitempty"`
	LastHintAt      time.Time   `json:"lastHintAt,omitempty"`
	LastSource      Source      `json:"lastSource,omitempty"`
	LastTriggeredAt time.Time   `json:"lastTriggeredAt,omitempty"`
	RecentTriggers  []time.Time `json:"recentTriggers,omitempty"`
	SeenEventIDs    []string    `json:"seenEventIds,omitempty"`
	Metrics         *Metrics    `json:"metrics,omitempty"`
}

func (f File) Summary() MetricsSummary {
	return f.Metrics.Summary()
}

func (m *Metrics) Summary() MetricsSummary {
	var out MetricsSummary
	if m == nil {
		return out
	}
	if len(m.BySource) > 0 {
		out.BySource = make(map[Source]SourceMetrics, len(m.BySource))
		for src, sm := range m.BySource {
			out.BySource[src] = sm
			out.TotalRecorded += sm.Recorded
			out.TotalTriggered += sm.Triggered
			out.TotalCoalesced += sm.Coalesced
			out.TotalDuplicated += sm.Duplicated
			out.TotalRateLimited += sm.RateLimited
			out.TotalExpired += sm.Expired
		}
	}
	if len(m.RecentDelays) > 0 {
		delays := make([]int64, len(m.RecentDelays))
		for i, d := range m.RecentDelays {
			v := d.DelayMs
			if v < 0 {
				v = 0
			}
			delays[i] = v
		}
		slices.Sort(delays)
		n := len(delays)
		minVal := delays[0]
		maxVal := delays[n-1]
		var medVal int64
		if n%2 == 1 {
			medVal = delays[n/2]
		} else {
			medVal = (delays[n/2-1] + delays[n/2]) / 2
		}
		out.SampleCount = n
		out.MinDelayMs = &minVal
		out.MedianDelayMs = &medVal
		out.MaxDelayMs = &maxVal
	}
	return out
}

type Result struct {
	Verdict        Verdict       `json:"verdict"`
	Source         Source        `json:"source"`
	EventID        string        `json:"eventId,omitempty"`
	Pending        bool          `json:"pending"`
	CoalescedCount int           `json:"coalescedCount"`
	RetryAfter     time.Duration `json:"retryAfter,omitempty"`
	Recorded       bool          `json:"recorded"`
	Triggered      bool          `json:"triggered"`
	State          File          `json:"-"`
}

func ValidateEventID(id string) error {
	if id == "" {
		return nil
	}
	if len(id) > MaxEventIDLen {
		return fmt.Errorf("event-id exceeds %d characters", MaxEventIDLen)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == ':' || c == '-' {
			continue
		}
		return fmt.Errorf("event-id contains invalid character %q; allowed: [A-Za-z0-9._:-]+", c)
	}
	return nil
}

func ValidateHint(h Hint) error {
	if !h.Source.Valid() {
		return fmt.Errorf("invalid wake hint source %q; allowed: headless_exit, bb_plugin, hook, cli, scheduler", h.Source)
	}
	return ValidateEventID(h.EventID)
}

func NormalizePolicy(p Policy) (Policy, error) {
	if p.MinInterval < 0 {
		return Policy{}, errors.New("min-interval must not be negative")
	}
	if p.MaxPerHour < 0 {
		return Policy{}, errors.New("max-per-hour must not be negative")
	}
	if p.MinInterval == 0 {
		p.MinInterval = DefaultMinInterval
	} else if p.MinInterval < MinIntervalFloor {
		p.MinInterval = MinIntervalFloor
	}
	if p.MaxPerHour == 0 {
		p.MaxPerHour = DefaultMaxPerHour
	} else if p.MaxPerHour > MaxPerHourCeiling {
		p.MaxPerHour = MaxPerHourCeiling
	}
	return p, nil
}

func Evaluate(prev File, hint Hint, policy Policy, now time.Time) (File, Result, error) {
	if err := ValidateHint(hint); err != nil {
		return prev, Result{}, err
	}
	pol, err := NormalizePolicy(policy)
	if err != nil {
		return prev, Result{}, err
	}
	if now.IsZero() {
		now = hint.ReceivedAt
	}
	if now.IsZero() {
		return prev, Result{}, errors.New("evaluation time is required")
	}
	now = now.UTC()
	if now.Unix() < 0 {
		return prev, Result{}, errors.New("evaluation time must not be negative")
	}
	if !hint.ReceivedAt.IsZero() && hint.ReceivedAt.UTC().Unix() < 0 {
		return prev, Result{}, errors.New("hint receivedAt must not be negative")
	}
	if !hint.ExpiresAt.IsZero() && hint.ExpiresAt.UTC().Unix() < 0 {
		return prev, Result{}, errors.New("hint expiresAt must not be negative")
	}

	if !hint.ExpiresAt.IsZero() && !now.Before(hint.ExpiresAt.UTC()) {
		next := cloneFile(prev)
		next.Version = Version
		recordSourceVerdict(&next, hint.Source, VerdictExpired)
		return next, Result{
			Verdict:        VerdictExpired,
			Source:         hint.Source,
			EventID:        hint.EventID,
			Pending:        prev.Pending,
			CoalescedCount: prev.CoalescedCount,
			Recorded:       false,
			State:          next,
		}, nil
	}

	if hint.EventID != "" && slices.Contains(prev.SeenEventIDs, hint.EventID) {
		next := cloneFile(prev)
		next.Version = Version
		recordSourceVerdict(&next, hint.Source, VerdictDuplicate)
		return next, Result{
			Verdict:        VerdictDuplicate,
			Source:         hint.Source,
			EventID:        hint.EventID,
			Pending:        prev.Pending,
			CoalescedCount: prev.CoalescedCount,
			Recorded:       false,
			State:          next,
		}, nil
	}

	next := cloneFile(prev)
	next.Version = Version
	next.RecentTriggers = pruneTriggers(next.RecentTriggers, now)
	if hint.EventID != "" {
		next.SeenEventIDs = appendEventID(next.SeenEventIDs, hint.EventID)
	}
	receivedAt := now
	if !hint.ReceivedAt.IsZero() && !hint.ReceivedAt.UTC().After(now) {
		receivedAt = hint.ReceivedAt.UTC()
	}
	next.LastHintAt = now
	if next.Pending && !next.FirstPendingAt.IsZero() && next.LastHintAt.Before(next.FirstPendingAt) {
		next.LastHintAt = next.FirstPendingAt
	}
	next.LastSource = hint.Source

	retryAfter := rateLimitRetryAfter(next, pol, now)
	if retryAfter > 0 {
		if !next.Pending {
			next.Pending = true
			next.FirstPendingAt = receivedAt
		}
		next.CoalescedCount++
		recordSourceVerdict(&next, hint.Source, VerdictRateLimited)
		return next, Result{
			Verdict:        VerdictRateLimited,
			Source:         hint.Source,
			EventID:        hint.EventID,
			Pending:        next.Pending,
			CoalescedCount: next.CoalescedCount,
			RetryAfter:     retryAfter,
			Recorded:       true,
			State:          next,
		}, nil
	}

	if prev.Pending {
		next.Pending = true
		next.CoalescedCount++
		recordSourceVerdict(&next, hint.Source, VerdictCoalesced)
		return next, Result{
			Verdict:        VerdictCoalesced,
			Source:         hint.Source,
			EventID:        hint.EventID,
			Pending:        next.Pending,
			CoalescedCount: next.CoalescedCount,
			Recorded:       true,
			State:          next,
		}, nil
	}

	next.Pending = true
	next.FirstPendingAt = receivedAt
	next.CoalescedCount = 0
	recordSourceVerdict(&next, hint.Source, VerdictRun)
	return next, Result{
		Verdict:        VerdictRun,
		Source:         hint.Source,
		EventID:        hint.EventID,
		Pending:        next.Pending,
		CoalescedCount: next.CoalescedCount,
		Recorded:       true,
		State:          next,
	}, nil
}

func MarkTriggered(prev File, now time.Time) File {
	now = now.UTC()
	next := cloneFile(prev)
	next.Version = Version
	receivedAt := prev.FirstPendingAt
	if receivedAt.IsZero() {
		receivedAt = prev.LastHintAt
	}
	if receivedAt.IsZero() {
		receivedAt = now
	}
	receivedAt = receivedAt.UTC()
	delayMs := now.Sub(receivedAt).Milliseconds()
	if delayMs < 0 || now.Before(receivedAt) {
		delayMs = 0
		receivedAt = now
	}
	if prev.LastSource.Valid() {
		m := ensureMetrics(&next)
		sm := m.BySource[prev.LastSource]
		sm.Triggered++
		m.BySource[prev.LastSource] = sm
		m.RecentDelays = appendDelaySample(m.RecentDelays, DelaySample{
			Source:      prev.LastSource,
			ReceivedAt:  receivedAt,
			TriggeredAt: now,
			DelayMs:     delayMs,
		})
	}
	next.Pending = false
	next.CoalescedCount = 0
	next.FirstPendingAt = time.Time{}
	next.LastTriggeredAt = now
	next.RecentTriggers = pruneTriggers(next.RecentTriggers, now)
	next.RecentTriggers = append(next.RecentTriggers, now)
	if len(next.RecentTriggers) > MaxPerHourCeiling {
		next.RecentTriggers = next.RecentTriggers[len(next.RecentTriggers)-MaxPerHourCeiling:]
	}
	return next
}

func Load(stateDir string) (File, error) {
	path := filepath.Join(stateDir, FileName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: Version}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return File{}, fmt.Errorf("%s must not be a symlink", FileName)
	}
	if !info.Mode().IsRegular() {
		return File{}, fmt.Errorf("%s must be a regular file", FileName)
	}
	if info.Size() > maxRecordBytes {
		return File{}, fmt.Errorf("%s exceeds %d bytes", FileName, maxRecordBytes)
	}
	reader, err := control.OpenPrivateSnapshot(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: Version}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, maxRecordBytes+1))
	if err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if len(raw) > maxRecordBytes {
		return File{}, fmt.Errorf("%s exceeds %d bytes", FileName, maxRecordBytes)
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if err := validateTrailingJSON(dec); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if err := validateFile(f); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return f, nil
}

func Save(stateDir string, f File) error {
	if err := validateFile(f); err != nil {
		return fmt.Errorf("%s: %w", FileName, err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return control.WritePrivateFile(filepath.Join(stateDir, FileName), append(b, '\n'))
}

func Record(stateDir string, hint Hint, policy Policy, now time.Time) (Result, error) {
	return record(stateDir, hint, policy, now, false)
}

func RecordAndConsume(stateDir string, hint Hint, policy Policy, now time.Time) (Result, error) {
	return record(stateDir, hint, policy, now, true)
}

func record(stateDir string, hint Hint, policy Policy, now time.Time, consumeOnRun bool) (Result, error) {
	if err := ValidateHint(hint); err != nil {
		return Result{}, err
	}
	if _, err := NormalizePolicy(policy); err != nil {
		return Result{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	l, err := lock.AcquireNamed(stateDir, LockName)
	if err != nil {
		return Result{}, err
	}
	defer l.Release()

	_, statErr := os.Lstat(filepath.Join(stateDir, FileName))
	existed := statErr == nil

	prev, err := Load(stateDir)
	if err != nil {
		return Result{}, err
	}
	next, res, err := Evaluate(prev, hint, policy, now)
	if err != nil {
		return Result{}, err
	}
	if !res.Recorded {
		if existed {
			if err := Save(stateDir, next); err != nil {
				return Result{}, err
			}
		}
		return res, nil
	}
	if consumeOnRun && res.Verdict == VerdictRun {
		next = MarkTriggered(next, now)
		res.Pending = next.Pending
		res.CoalescedCount = next.CoalescedCount
		res.Triggered = true
		res.State = next
	}
	if err := Save(stateDir, next); err != nil {
		return Result{}, err
	}
	return res, nil
}

func Consume(stateDir string, now time.Time) (File, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	l, err := lock.AcquireNamed(stateDir, LockName)
	if err != nil {
		return File{}, false, err
	}
	defer l.Release()

	prev, err := Load(stateDir)
	if err != nil {
		return File{}, false, err
	}
	if !prev.Pending {
		return prev, false, nil
	}
	next := MarkTriggered(prev, now)
	if err := Save(stateDir, next); err != nil {
		return File{}, false, err
	}
	return next, true, nil
}

func ConsumePending(stateDir string, policy Policy, now time.Time) (bool, Result, error) {
	pol, err := NormalizePolicy(policy)
	if err != nil {
		return false, Result{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	path := filepath.Join(stateDir, FileName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false, Result{}, nil
	} else if err != nil {
		return false, Result{}, fmt.Errorf("%s: %w", FileName, err)
	}
	l, err := lock.AcquireNamed(stateDir, LockName)
	if err != nil {
		return false, Result{}, err
	}
	defer l.Release()

	prev, err := Load(stateDir)
	if err != nil {
		return false, Result{}, err
	}
	if !prev.Pending {
		return false, Result{
			Source:         prev.LastSource,
			Pending:        false,
			CoalescedCount: prev.CoalescedCount,
			State:          prev,
		}, nil
	}
	pruned := cloneFile(prev)
	pruned.RecentTriggers = pruneTriggers(pruned.RecentTriggers, now)
	if retryAfter := rateLimitRetryAfter(pruned, pol, now); retryAfter > 0 {
		return false, Result{
			Verdict:        VerdictRateLimited,
			Source:         prev.LastSource,
			Pending:        true,
			CoalescedCount: prev.CoalescedCount,
			RetryAfter:     retryAfter,
			State:          prev,
		}, nil
	}
	next := MarkTriggered(prev, now)
	if err := Save(stateDir, next); err != nil {
		return false, Result{}, err
	}
	return true, Result{
		Verdict:        VerdictRun,
		Source:         next.LastSource,
		Pending:        next.Pending,
		CoalescedCount: next.CoalescedCount,
		Recorded:       true,
		Triggered:      true,
		State:          next,
	}, nil
}

func validateTrailingJSON(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON content")
		}
		return err
	}
	return nil
}

func validateFile(f File) error {
	if f.Version != Version {
		return fmt.Errorf("unsupported version %d", f.Version)
	}
	if f.CoalescedCount < 0 {
		return errors.New("coalescedCount must not be negative")
	}
	if f.LastSource != "" && !f.LastSource.Valid() {
		return fmt.Errorf("invalid lastSource %q", f.LastSource)
	}
	if len(f.SeenEventIDs) > MaxSeenEventIDs {
		return fmt.Errorf("seenEventIds exceeds %d entries", MaxSeenEventIDs)
	}
	for _, id := range f.SeenEventIDs {
		if id == "" {
			return errors.New("seenEventIds contains empty entry")
		}
		if err := ValidateEventID(id); err != nil {
			return err
		}
	}
	if err := validateTimestamp("firstPendingAt", f.FirstPendingAt); err != nil {
		return err
	}
	if err := validateTimestamp("lastHintAt", f.LastHintAt); err != nil {
		return err
	}
	if err := validateTimestamp("lastTriggeredAt", f.LastTriggeredAt); err != nil {
		return err
	}
	if !f.FirstPendingAt.IsZero() && !f.LastHintAt.IsZero() && f.LastHintAt.Before(f.FirstPendingAt) {
		return errors.New("lastHintAt must not precede firstPendingAt")
	}
	for _, ts := range f.RecentTriggers {
		if ts.IsZero() || ts.Unix() < 0 {
			return errors.New("recentTriggers contains invalid timestamp")
		}
	}
	if f.Metrics != nil {
		if err := validateMetrics(f.Metrics); err != nil {
			return err
		}
	}
	return nil
}

func validateTimestamp(name string, t time.Time) error {
	if !t.IsZero() && t.Unix() < 0 {
		return fmt.Errorf("%s must not be negative", name)
	}
	return nil
}

func validateMetrics(m *Metrics) error {
	for src, sm := range m.BySource {
		if !src.Valid() {
			return fmt.Errorf("metrics.bySource contains invalid source %q", src)
		}
		if sm.Recorded < 0 || sm.Triggered < 0 || sm.Coalesced < 0 || sm.Duplicated < 0 || sm.RateLimited < 0 || sm.Expired < 0 {
			return fmt.Errorf("metrics.bySource[%q] contains negative counter", src)
		}
	}
	if len(m.RecentDelays) > MaxRecentDelays {
		return fmt.Errorf("metrics.recentDelays exceeds %d entries", MaxRecentDelays)
	}
	for _, d := range m.RecentDelays {
		if !d.Source.Valid() {
			return fmt.Errorf("metrics.recentDelays contains invalid source %q", d.Source)
		}
		if d.ReceivedAt.IsZero() || d.ReceivedAt.Unix() < 0 {
			return errors.New("metrics.recentDelays contains invalid receivedAt")
		}
		if d.TriggeredAt.IsZero() || d.TriggeredAt.Unix() < 0 {
			return errors.New("metrics.recentDelays contains invalid triggeredAt")
		}
		if d.TriggeredAt.Before(d.ReceivedAt) {
			return errors.New("metrics.recentDelays triggeredAt must not precede receivedAt")
		}
		if d.DelayMs < 0 {
			return errors.New("metrics.recentDelays delayMs must not be negative")
		}
	}
	return nil
}

func ensureMetrics(f *File) *Metrics {
	if f.Metrics == nil {
		f.Metrics = &Metrics{}
	}
	if f.Metrics.BySource == nil {
		f.Metrics.BySource = make(map[Source]SourceMetrics)
	}
	return f.Metrics
}

func recordSourceVerdict(f *File, src Source, v Verdict) {
	if !src.Valid() {
		return
	}
	m := ensureMetrics(f)
	sm := m.BySource[src]
	switch v {
	case VerdictRun:
		sm.Recorded++
	case VerdictCoalesced:
		sm.Recorded++
		sm.Coalesced++
	case VerdictRateLimited:
		sm.Recorded++
		sm.RateLimited++
	case VerdictDuplicate:
		sm.Duplicated++
	case VerdictExpired:
		sm.Expired++
	}
	m.BySource[src] = sm
}

func appendDelaySample(samples []DelaySample, s DelaySample) []DelaySample {
	out := append(samples, s)
	if len(out) > MaxRecentDelays {
		out = out[len(out)-MaxRecentDelays:]
	}
	return out
}

func cloneFile(f File) File {
	out := f
	if len(f.RecentTriggers) > 0 {
		out.RecentTriggers = make([]time.Time, len(f.RecentTriggers))
		copy(out.RecentTriggers, f.RecentTriggers)
	}
	if len(f.SeenEventIDs) > 0 {
		out.SeenEventIDs = make([]string, len(f.SeenEventIDs))
		copy(out.SeenEventIDs, f.SeenEventIDs)
	}
	if f.Metrics != nil {
		m := &Metrics{}
		if len(f.Metrics.BySource) > 0 {
			m.BySource = make(map[Source]SourceMetrics, len(f.Metrics.BySource))
			for k, v := range f.Metrics.BySource {
				m.BySource[k] = v
			}
		}
		if len(f.Metrics.RecentDelays) > 0 {
			m.RecentDelays = make([]DelaySample, len(f.Metrics.RecentDelays))
			copy(m.RecentDelays, f.Metrics.RecentDelays)
		}
		out.Metrics = m
	}
	return out
}

func pruneTriggers(triggers []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-RateWindow)
	var kept []time.Time
	for _, t := range triggers {
		u := t.UTC()
		if u.After(cutoff) && u.Sub(now) <= clockTolerance {
			kept = append(kept, u)
		}
	}
	return kept
}

func appendEventID(seen []string, id string) []string {
	out := append(seen, id)
	if len(out) > MaxSeenEventIDs {
		out = out[len(out)-MaxSeenEventIDs:]
	}
	return out
}

func rateLimitRetryAfter(f File, pol Policy, now time.Time) time.Duration {
	var retry time.Duration
	if !f.LastTriggeredAt.IsZero() {
		elapsed := now.Sub(f.LastTriggeredAt.UTC())
		if elapsed < pol.MinInterval && elapsed >= -clockTolerance {
			retry = pol.MinInterval - elapsed
		}
	}
	if len(f.RecentTriggers) >= pol.MaxPerHour {
		oldest := f.RecentTriggers[0].UTC()
		for _, t := range f.RecentTriggers[1:] {
			if t.UTC().Before(oldest) {
				oldest = t.UTC()
			}
		}
		capWait := oldest.Add(RateWindow).Sub(now)
		if capWait <= 0 {
			capWait = time.Nanosecond
		}
		if capWait > retry {
			retry = capWait
		}
	}
	return retry
}
