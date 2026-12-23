package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const ProgressName = "progress.json"

var ErrProgressLedger = errors.New("progress allowance unavailable; inspect private progress.json, runtime access and host clock")

type Progress struct {
	Version     int           `json:"version"`
	Sources     string        `json:"sources"`
	Fingerprint string        `json:"fingerprint"`
	ChangedAt   time.Time     `json:"changedAt"`
	ObservedAt  time.Time     `json:"observedAt"`
	Held        time.Duration `json:"heldNs,omitempty"`
}

func ProgressRepositories(repositories []string) []string {
	set := map[string]bool{}
	for _, repo := range repositories {
		set[filepath.Clean(repo)] = true
	}
	result := make([]string, 0, len(set))
	for repo := range set {
		result = append(result, repo)
	}
	sort.Strings(result)
	return result
}

func ProgressSources(repositories []string) string {
	b, _ := json.Marshal(ProgressRepositories(repositories))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func LoadProgress(dir string) (*Progress, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, ProgressName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p Progress
	if err != nil || json.Unmarshal(b, &p) != nil || p.Version != 1 || p.Sources == "" || p.Fingerprint == "" || p.ChangedAt.IsZero() || p.ObservedAt.IsZero() || p.Held < 0 || p.ObservedAt.Before(p.TimeoutStart()) {
		return nil, ErrProgressLedger
	}
	return &p, nil
}

func ObserveProgress(dir string, previous *Progress, sources, fingerprint string, now time.Time, dryRun bool) (Progress, error) {
	if sources == "" || fingerprint == "" || now.IsZero() || (previous != nil && now.Before(previous.ObservedAt)) {
		return Progress{}, ErrProgressLedger
	}
	p := Progress{Version: 1, Sources: sources, Fingerprint: fingerprint, ChangedAt: now, ObservedAt: now}
	if previous != nil && sources == previous.Sources {
		p.Fingerprint = Remember(previous.Fingerprint, fingerprint)
	}
	if previous != nil && (sources != previous.Sources || SameProgress(previous.Fingerprint, fingerprint)) {
		p.ChangedAt, p.Held = previous.ChangedAt, previous.Held
	}
	if !dryRun {
		b, err := json.Marshal(p)
		if err != nil {
			return Progress{}, ErrProgressLedger
		}
		if err := saveAllowance(dir, ProgressName, b); err != nil {
			return Progress{}, ErrProgressLedger
		}
	}
	return p, nil
}

func (p Progress) TimeoutStart() time.Time {
	return p.ChangedAt.Add(p.Held)
}

func (p Progress) Reached(now time.Time, timeout time.Duration) bool {
	return timeout > 0 && !now.Before(p.TimeoutStart().Add(timeout))
}

func (p Progress) RenewalUnused() bool {
	return p.Held > 0 && p.TimeoutStart().Equal(p.ObservedAt)
}

func RenewProgress(dir string, p Progress, at time.Time) error {
	at = at.Round(0)
	if at.Before(p.ObservedAt) || !at.After(p.ChangedAt) {
		return ErrProgressLedger
	}
	p.ObservedAt, p.Held = at, at.Sub(p.ChangedAt)
	b, err := json.Marshal(p)
	if err != nil {
		return ErrProgressLedger
	}
	if err := saveAllowance(dir, ProgressName, b); err != nil {
		return ErrProgressLedger
	}
	return nil
}

func CreditProgress(dir string, p Progress, d time.Duration, dryRun bool) (Progress, error) {
	if d <= 0 {
		return p, nil
	}
	p.ChangedAt = p.ChangedAt.Add(d)
	if p.TimeoutStart().After(p.ObservedAt) {
		p.ChangedAt = p.ObservedAt.Add(-p.Held)
	}
	if !dryRun {
		b, err := json.Marshal(p)
		if err != nil {
			return Progress{}, ErrProgressLedger
		}
		if err := saveAllowance(dir, ProgressName, b); err != nil {
			return Progress{}, ErrProgressLedger
		}
	}
	return p, nil
}
