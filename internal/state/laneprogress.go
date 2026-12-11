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
	Version     int               `json:"version"`
	Identity    string            `json:"identity"`
	Since       time.Time         `json:"since"`
	ObservedAt  time.Time         `json:"observedAt"`
	HeldAt      *time.Time        `json:"heldAt,omitempty"`
	Children    map[string]string `json:"children"`
	Latest      *ProgressEvidence `json:"latest,omitempty"`
	Counted     *ProgressEvidence `json:"counted,omitempty"`
	Extensions  int               `json:"extensions,omitempty"`
	Sources     string            `json:"sources,omitempty"`
	Fingerprint string            `json:"fingerprint,omitempty"`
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
	if err != nil || json.Unmarshal(b, &p) != nil || p.Version != 1 || p.Identity == "" || p.Since.IsZero() || p.ObservedAt.IsZero() || p.ObservedAt.Before(p.Since) ||
		len(p.Children) > decide.MaxLaneRoster || p.Extensions < 0 || !validEvidence(p.Latest) || !validEvidence(p.Counted) {
		return nil, ErrLaneProgress
	}
	return &p, nil
}

type LaneFreshness struct {
	Identity           string
	Now                time.Time
	StaleAfter         time.Duration
	ProgressObservedAt time.Time
}

func (p *LaneProgress) Fresh(f LaneFreshness) bool {
	if p == nil || p.Identity != f.Identity || f.Now.Before(p.ObservedAt) {
		return false
	}
	if f.Now.Sub(p.ObservedAt) <= f.StaleAfter {
		return true
	}
	return p.HeldAt != nil && p.HeldAt.Equal(p.ObservedAt) && f.ProgressObservedAt.Equal(p.ObservedAt)
}

func (p *LaneProgress) Evidence() (ProgressEvidence, bool) {
	if p == nil || p.Latest == nil || p.Latest.At.Before(p.Since) {
		return ProgressEvidence{}, false
	}
	return *p.Latest, true
}

func ObserveLanes(dir string, previous *LaneProgress, fresh bool, identity string, roster map[string]string, now time.Time, dryRun bool) (LaneProgress, decide.LaneEvidence, error) {
	if identity == "" || now.IsZero() || (previous != nil && now.Before(previous.ObservedAt)) {
		return LaneProgress{}, decide.LaneEvidence{}, ErrLaneProgress
	}
	p := LaneProgress{Version: 1, Identity: identity, Since: now, ObservedAt: now}
	if previous != nil {
		p.Counted, p.Extensions, p.Sources, p.Fingerprint = previous.Counted, previous.Extensions, previous.Sources, previous.Fingerprint
	}
	var e decide.LaneEvidence
	switch {
	case !fresh || previous == nil:
		p.Children = roster
	default:
		p.Since, p.Latest = previous.Since, previous.Latest
		if roster != nil {
			e = decide.LaneProgress(previous.Children, roster)
			if previous.Children == nil {
				p.Children = roster
			} else if merged, ok := decide.MergeRoster(previous.Children, roster); ok {
				p.Children = merged
			}
		}
	}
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

func MarkLaneHold(dir string, p LaneProgress, now time.Time, dryRun bool) (LaneProgress, error) {
	if !p.ObservedAt.Equal(now) {
		return p, nil
	}
	at := now
	p.HeldAt = &at
	if dryRun {
		return p, nil
	}
	return p, saveLaneProgress(dir, p)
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

func LaneExtensionsUsed(p Progress, lanes *LaneProgress) int {
	if lanes == nil {
		return 0
	}
	if lanes.Sources == p.Sources && lanes.Fingerprint != "" && !SameProgress(lanes.Fingerprint, p.Fingerprint) {
		return 0
	}
	return lanes.Extensions
}

func ExtendProgressForLanes(dir string, p Progress, lanes LaneProgress, e ProgressEvidence, timeout time.Duration, max int, now time.Time, dryRun bool) (Progress, LaneProgress, bool, error) {
	used := LaneExtensionsUsed(p, &lanes)
	at, ok := decide.ExtendForLanes(decide.LaneExtension{ChangedAt: p.ChangedAt, EvidenceAt: e.At, Now: now, Timeout: timeout, Used: used, Max: max})
	if !ok {
		return p, lanes, false, nil
	}
	if at.After(p.ObservedAt) {
		at = p.ObservedAt
	}
	p.ChangedAt = at
	lanes.Extensions, lanes.Sources, lanes.Fingerprint = used+1, p.Sources, p.Fingerprint
	lanes.Counted = &ProgressEvidence{Kind: e.Kind, At: at}
	if !dryRun {
		b, err := json.Marshal(p)
		if err != nil {
			return Progress{}, LaneProgress{}, false, ErrProgressLedger
		}
		if err := saveAllowance(dir, ProgressName, b); err != nil {
			return Progress{}, LaneProgress{}, false, ErrProgressLedger
		}
		if err := saveLaneProgress(dir, lanes); err != nil {
			return p, lanes, true, err
		}
	}
	return p, lanes, true, nil
}
