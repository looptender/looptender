package state

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	FormatChangesName     = "format-changes.json"
	FormatChangesVersion  = 1
	FormatChangesMax      = 40
	FormatChangeShown     = 7 * 24 * time.Hour
	formatChangeReread    = 24 * time.Hour
	maxFormatChangesBytes = 32 << 10
	formatTurnsKept       = 8
)

type FormatChange struct {
	App     string    `json:"app"`
	Version string    `json:"version,omitempty"`
	Source  string    `json:"source"`
	Kind    string    `json:"kind"`
	Key     string    `json:"key"`
	FirstAt time.Time `json:"firstAt"`
	LastAt  time.Time `json:"lastAt"`
}

type FormatChanges struct {
	Version     int            `json:"version"`
	Changes     []FormatChange `json:"changes"`
	JudgedTurns []string       `json:"judgedTurns,omitempty"`
}

func (c FormatChange) shape() UnrecognizedShapeObservation {
	return UnrecognizedShapeObservation{Source: c.Source, Kind: c.Kind, Key: c.Key}
}

func cleanShapes(shapes []UnrecognizedShapeObservation) []UnrecognizedShapeObservation {
	var out []UnrecognizedShapeObservation
	for _, s := range shapes {
		if s.Kind == "event_type" && CodeOnly(s.Key) == NotACode {
			continue
		}
		s.Key = SanitizeShapeKey(s.Key)
		if s.Key != "" && ValidUnrecognizedShapeSource(s.Source) && ValidUnrecognizedShapeKind(s.Kind) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (f *FormatChanges) Due(app string, shapes []UnrecognizedShapeObservation, at time.Time) bool {
	return slices.ContainsFunc(cleanShapes(shapes), func(s UnrecognizedShapeObservation) bool {
		return !slices.ContainsFunc(f.Changes, func(c FormatChange) bool {
			return c.App == app && c.shape() == s && !c.LastAt.After(at) && at.Sub(c.LastAt) < formatChangeReread
		})
	})
}

func (f *FormatChanges) Record(app, version string, shapes []UnrecognizedShapeObservation, at time.Time) {
	at, version = at.UTC(), CleanAppVersion(version)
	f.Version = FormatChangesVersion
	for _, s := range cleanShapes(shapes) {
		i := slices.IndexFunc(f.Changes, func(c FormatChange) bool { return c.App == app && c.Version == version && c.shape() == s })
		if i >= 0 {
			if at.After(f.Changes[i].LastAt) {
				f.Changes[i].LastAt = at
			}
			continue
		}
		if len(f.Changes) >= FormatChangesMax {
			oldest := 0
			for j, c := range f.Changes {
				if c.LastAt.Before(f.Changes[oldest].LastAt) {
					oldest = j
				}
			}
			f.Changes = slices.Delete(f.Changes, oldest, oldest+1)
		}
		f.Changes = append(f.Changes, FormatChange{App: app, Version: version, Source: s.Source, Kind: s.Kind, Key: s.Key, FirstAt: at, LastAt: at})
	}
}

func (f *FormatChanges) SetVersion(app, version string, shapes []UnrecognizedShapeObservation, at time.Time) bool {
	if version = CleanAppVersion(version); version == "" {
		return false
	}
	at = at.UTC()
	for _, s := range cleanShapes(shapes) {
		f.Changes = slices.DeleteFunc(f.Changes, func(c FormatChange) bool {
			return c.App == app && c.Version == "" && c.shape() == s && c.FirstAt.Equal(at)
		})
	}
	f.Record(app, version, shapes, at)
	return true
}

func (f *FormatChanges) Judged(turn string) bool { return slices.Contains(f.JudgedTurns, turn) }

func (f *FormatChanges) Judge(turn string) {
	if turn == "" || f.Judged(turn) {
		return
	}
	f.JudgedTurns = append(f.JudgedTurns, turn)
	f.JudgedTurns = f.JudgedTurns[max(0, len(f.JudgedTurns)-formatTurnsKept):]
}

func (f *FormatChanges) Recent(now time.Time) []FormatChange {
	var out []FormatChange
	for _, c := range f.Changes {
		if now.Sub(c.LastAt) < FormatChangeShown {
			out = append(out, c)
		}
	}
	return out
}

func (f *FormatChanges) valid() bool {
	if f.Version != FormatChangesVersion || len(f.Changes) > FormatChangesMax || len(f.JudgedTurns) > formatTurnsKept {
		return false
	}
	for _, c := range f.Changes {
		if !appNamePattern.MatchString(c.App) || c.Version != CleanAppVersion(c.Version) || !ValidUnrecognizedShapeSource(c.Source) ||
			!ValidUnrecognizedShapeKind(c.Kind) || !validStoredShapeKey(c.Key) || c.FirstAt.IsZero() || c.LastAt.Before(c.FirstAt) {
			return false
		}
	}
	return true
}

func LoadFormatChanges(stateDir string) (*FormatChanges, error) {
	f := FormatChanges{Version: FormatChangesVersion}
	found, err := loadRecordUpTo(stateDir, FormatChangesName, &f, maxFormatChangesBytes)
	if err != nil {
		return nil, err
	}
	if found && !f.valid() {
		return nil, fmt.Errorf("%s: invalid record", FormatChangesName)
	}
	return &f, nil
}

func SaveFormatChanges(stateDir string, f *FormatChanges) error {
	if f == nil || !f.valid() {
		return errors.New(FormatChangesName + ": invalid record")
	}
	return saveSmallRecord(stateDir, FormatChangesName, f)
}
