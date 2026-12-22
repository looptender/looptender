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
	Kind string        `json:"kind"`
	At   time.Time     `json:"at"`
	Held time.Duration `json:"-"`
}

type LaneProgress struct {
	Version      int                  `json:"version"`
	Identity     string               `json:"identity"`
	Since        time.Time            `json:"since"`
	ObservedAt   time.Time            `json:"observedAt"`
	HeldAt       *time.Time           `json:"heldAt,omitempty"`
	Children     map[string]string    `json:"children"`
	Gone         map[string]time.Time `json:"gone,omitempty"`
	Latest       *ProgressEvidence    `json:"latest,omitempty"`
	Counted      *ProgressEvidence    `json:"counted,omitempty"`
	Extensions   int                  `json:"extensions,omitempty"`
	ExtendedAt   time.Time            `json:"extendedAt,omitempty"`
	GitChangedAt time.Time            `json:"gitChangedAt,omitempty"`
	GitAt        time.Time            `json:"gitAt,omitempty"`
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
		len(p.Children)+len(p.Gone) > decide.MaxLaneRoster || (p.Extensions > 0 && (p.ExtendedAt.IsZero() || p.GitChangedAt.IsZero())) || p.Extensions < 0 || !validEvidence(p.Latest) || !validEvidence(p.Counted) {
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
		p.Counted, p.Extensions, p.ExtendedAt, p.GitChangedAt, p.GitAt = previous.Counted, previous.Extensions, previous.ExtendedAt, previous.GitChangedAt, previous.GitAt
	}
	var e decide.LaneEvidence
	switch {
	case !fresh || previous == nil:
		p.Children = roster
	default:
		p.Since, p.Latest, p.Gone = previous.Since, previous.Latest, previous.Gone
		if roster != nil {
			if previous.Children != nil {
				gone, ok := decide.MergeRoster(previous.Children, previous.Gone, roster, now)
				if !ok {
					return *previous, decide.LaneEvidence{}, nil
				}
				e = decide.LaneProgress(decide.Known(previous.Children, previous.Gone), roster)
				p.Gone = gone
			}
			p.Children = roster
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

func LaneExtensionsUsed(lanes *LaneProgress) int {
	if lanes == nil || lanes.GitAt.After(lanes.ExtendedAt) {
		return 0
	}
	return lanes.Extensions
}

func GitProgressTime(p Progress, lanes *LaneProgress) time.Time {
	if LaneExtensionsUsed(lanes) == 0 || lanes.GitChangedAt.IsZero() || lanes.GitChangedAt.After(p.ChangedAt) {
		return p.ChangedAt
	}
	return lanes.GitChangedAt
}

func NoteGitProgress(dir string, now time.Time, dryRun bool) error {
	lanes, err := LoadLaneProgress(dir)
	if err != nil || lanes == nil || dryRun {
		return err
	}
	lanes.GitAt = now
	return saveLaneProgress(dir, *lanes)
}

func ExtendProgressForLanes(dir string, p Progress, lanes LaneProgress, e ProgressEvidence, timeout time.Duration, max int, now time.Time, dryRun bool) (Progress, LaneProgress, bool, error) {
	used := LaneExtensionsUsed(&lanes)
	held := min(e.Held, p.Held)
	_, ok := decide.ExtendForLanes(decide.LaneExtension{ChangedAt: p.TimeoutStart(), EvidenceAt: e.At.Add(held), Now: now, Timeout: timeout, Used: used, Max: max})
	if !ok {
		return p, lanes, false, nil
	}
	at := e.At
	if at.After(p.ObservedAt) {
		at = p.ObservedAt
	}
	held = min(held, p.ObservedAt.Sub(at))
	if used == 0 {
		lanes.GitChangedAt = p.ChangedAt
	}
	p.ChangedAt, p.Held = at, held
	lanes.Extensions, lanes.ExtendedAt = used+1, now
	lanes.Counted = &ProgressEvidence{Kind: e.Kind, At: at}
	if !dryRun {
		if err := saveLaneProgress(dir, lanes); err != nil {
			return Progress{}, LaneProgress{}, false, err
		}
		b, err := json.Marshal(p)
		if err != nil {
			return Progress{}, LaneProgress{}, false, ErrProgressLedger
		}
		if err := saveAllowance(dir, ProgressName, b); err != nil {
			return Progress{}, LaneProgress{}, false, ErrProgressLedger
		}
	}
	return p, lanes, true, nil
}
