package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const LaneProgressName = "lane-progress.json"

var ErrLaneProgress = errors.New("lane progress record unavailable; inspect private lane-progress.json, runtime access and host clock")

type ProgressEvidence struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}

type LaneProgress struct {
	Version    int               `json:"version"`
	Children   map[string]string `json:"children"`
	ObservedAt time.Time         `json:"observedAt"`
	Latest     *ProgressEvidence `json:"latest,omitempty"`
	Counted    *ProgressEvidence `json:"counted,omitempty"`
}

func validEvidence(e *ProgressEvidence) bool {
	if e == nil {
		return true
	}
	switch e.Kind {
	case decide.LaneStarted, decide.LaneFinished, decide.NativeLaneStarted, decide.NativeLaneFinished:
		return !e.At.IsZero()
	}
	return false
}

func LoadLaneProgress(dir string) (*LaneProgress, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, LaneProgressName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p LaneProgress
	if err != nil || json.Unmarshal(b, &p) != nil || p.Version != 1 || p.ObservedAt.IsZero() || len(p.Children) > 200 || !validEvidence(p.Latest) || !validEvidence(p.Counted) {
		return nil, ErrLaneProgress
	}
	return &p, nil
}

func ObserveLaneRoster(dir string, previous *LaneProgress, roster map[string]string, now time.Time, dryRun bool) (LaneProgress, decide.LaneEvidence, error) {
	if roster == nil || now.IsZero() || (previous != nil && now.Before(previous.ObservedAt)) {
		return LaneProgress{}, decide.LaneEvidence{}, ErrLaneProgress
	}
	p := LaneProgress{Version: 1, Children: roster, ObservedAt: now}
	var prev map[string]string
	if previous != nil {
		prev, p.Latest, p.Counted = previous.Children, previous.Latest, previous.Counted
	}
	e := decide.LaneProgress(prev, roster)
	if e.Counted() {
		p.Latest = &ProgressEvidence{Kind: e.Kind(), At: now}
	}
	if !dryRun {
		if err := saveLaneProgress(dir, p); err != nil {
			return LaneProgress{}, decide.LaneEvidence{}, err
		}
	}
	return p, e, nil
}

func saveLaneProgress(dir string, p LaneProgress) error {
	b, err := json.Marshal(p)
	if err != nil {
		return ErrLaneProgress
	}
	if err := saveAllowance(dir, LaneProgressName, b); err != nil {
		return ErrLaneProgress
	}
	return nil
}

func CountLaneProgress(dir string, p Progress, lanes *LaneProgress, e ProgressEvidence, dryRun bool) (Progress, *LaneProgress, error) {
	if e.At.IsZero() || !e.At.After(p.ChangedAt) {
		return p, lanes, nil
	}
	p.ChangedAt = e.At
	if p.ChangedAt.After(p.ObservedAt) {
		p.ChangedAt = p.ObservedAt
	}
	if lanes == nil {
		lanes = &LaneProgress{Version: 1, ObservedAt: p.ObservedAt}
	}
	next := *lanes
	next.Counted = &ProgressEvidence{Kind: e.Kind, At: p.ChangedAt}
	if !dryRun {
		b, err := json.Marshal(p)
		if err != nil {
			return Progress{}, nil, ErrProgressLedger
		}
		if err := saveAllowance(dir, ProgressName, b); err != nil {
			return Progress{}, nil, ErrProgressLedger
		}
		if err := saveLaneProgress(dir, next); err != nil {
			return p, lanes, err
		}
	}
	return p, &next, nil
}
