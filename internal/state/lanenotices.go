package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	LaneNoticesName     = "lane-notices.json"
	LaneNoticesVersion  = 1
	LaneNoticesOn       = "auto"
	LaneNoticesOff      = "off"
	maxLaneNotices      = 4 * MaxMovedChildren
	maxLaneNoticesBytes = 128 << 10
	maxCarriedMoves     = 8
)

var ErrLaneNotices = errors.New("the record of lanes whose notifications a move turned off (lane-notices.json) is unreadable or not this build's; it is left as it is")

var laneThreadPattern = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

type LaneNotice struct {
	Restore   string    `json:"restore"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Candidate string    `json:"candidate,omitempty"`
	Working   bool      `json:"working,omitempty"`
	At        time.Time `json:"at"`
}

type LanesAhead struct {
	From      string    `json:"from"`
	To        string    `json:"to"`
	Candidate string    `json:"candidate"`
	At        time.Time `json:"at"`
}

type LaneNotices struct {
	Version  int                   `json:"version"`
	Lanes    map[string]LaneNotice `json:"lanes,omitempty"`
	Ahead    *LanesAhead           `json:"ahead,omitempty"`
	Carried  []ChildMove           `json:"carried,omitempty"`
	Finished []string              `json:"finished,omitempty"`
	Loud     int                   `json:"loud,omitempty"`
	LoudAt   time.Time             `json:"loudAt,omitzero"`
}

func (f *LaneNotices) HasRoom(lane string) bool {
	_, known := f.Lanes[lane]
	return known || len(f.Lanes) < maxLaneNotices
}

func (f *LaneNotices) NoteFinished(lane string) {
	if !slices.Contains(f.Finished, lane) && len(f.Finished) < maxLaneNotices {
		f.Finished = append(f.Finished, lane)
	}
}

func (f *LaneNotices) Carry(m ChildMove) bool {
	if len(f.Carried) >= maxCarriedMoves {
		return false
	}
	f.Carried = append(f.Carried, ChildMove{From: m.From, To: m.To, Candidate: m.Candidate, At: m.At, Listed: m.Listed, Remaining: slices.Clone(m.Remaining)})
	return true
}

func (f *LaneNotices) Told(lanes []string) {
	f.Finished = slices.DeleteFunc(f.Finished, func(id string) bool { return slices.Contains(lanes, id) })
}

func (f *LaneNotices) valid() bool {
	if f.Version != LaneNoticesVersion || len(f.Lanes) > maxLaneNotices || len(f.Finished) > maxLaneNotices || f.Loud < 0 || (f.Loud > 0) == f.LoudAt.IsZero() {
		return false
	}
	pair := func(from, to string) bool {
		return laneThreadPattern.MatchString(from) && laneThreadPattern.MatchString(to) && from != to
	}
	for id, l := range f.Lanes {
		if !laneThreadPattern.MatchString(id) || l.Restore != LaneNoticesOn || !pair(l.From, l.To) || l.At.IsZero() {
			return false
		}
	}
	if a := f.Ahead; a != nil && (!pair(a.From, a.To) || a.Candidate == "" || a.At.IsZero()) {
		return false
	}
	if len(f.Carried) > maxCarriedMoves || slices.ContainsFunc(f.Carried, func(m ChildMove) bool {
		return !pair(m.From, m.To) || m.Candidate == "" || m.Transfer != "" || m.At.IsZero() || len(m.Remaining) > MaxMovedChildren || !m.Listed && len(m.Remaining) > 0 ||
			slices.ContainsFunc(m.Remaining, func(id string) bool { return !laneThreadPattern.MatchString(id) })
	}) {
		return false
	}
	return !slices.ContainsFunc(f.Finished, func(id string) bool { return !laneThreadPattern.MatchString(id) })
}

func LoadLaneNotices(dir string) (*LaneNotices, error) {
	path := filepath.Join(dir, LaneNoticesName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxLaneNoticesBytes {
		return nil, ErrLaneNotices
	}
	b, err := snapshot.ReadRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || len(b) > maxLaneNoticesBytes {
		return nil, ErrLaneNotices
	}
	var f LaneNotices
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || !f.valid() {
		return nil, ErrLaneNotices
	}
	return &f, nil
}

func SaveLaneNotices(dir string, f *LaneNotices) error {
	f.Version = LaneNoticesVersion
	if !f.valid() {
		return ErrLaneNotices
	}
	b, err := json.Marshal(f)
	if err != nil || len(b) >= maxLaneNoticesBytes {
		return ErrLaneNotices
	}
	return saveAllowance(dir, LaneNoticesName, b)
}
