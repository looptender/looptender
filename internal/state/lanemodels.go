package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// LaneModelsName is the private record of what each direct lane of a BB loop
// was started with: its provider, and the model and effort level of its
// first turn request, by the lane's hashed key. It is evidence for a person:
// no decision, wake or hold reads it, and nothing in state.json, the run
// graph, the incident history or a report carries it. It is its own file,
// so a build that does not know it neither reads nor rewrites it and the
// state format does not change. Removing it changes nothing but what status
// can show, and the next checks read the lanes again.
const LaneModelsName = "lane-models.json"

const (
	// LaneModelsVersion is the layout this build reads and writes.
	LaneModelsVersion = 1
	// MaxLaneModels bounds the entries kept: the most direct children one
	// listing verifies.
	MaxLaneModels     = 200
	maxLaneModelBytes = 64 << 10
)

// ErrLaneModels means the file is present but cannot be used.
var ErrLaneModels = errors.New("lane models unavailable")

var (
	laneModelProvider = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	laneModelModel    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
	laneModelEffort   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
)

// LaneModels is the file's content. CheckedAt is the last check that
// reconciled it with a complete listing of direct lanes.
type LaneModels struct {
	Version   int         `json:"version"`
	CheckedAt time.Time   `json:"checkedAt"`
	Lanes     []LaneModel `json:"lanes"`
}

// LaneModel is one direct lane. Provider, Model and Effort are plain names
// as BB reported them, each empty when it was not reported. ReadAt is when
// the lane's first turn request was read.
type LaneModel struct {
	Key      string    `json:"key"`
	Provider string    `json:"provider,omitempty"`
	Model    string    `json:"model,omitempty"`
	Effort   string    `json:"effort,omitempty"`
	ReadAt   time.Time `json:"readAt"`
}

// Reported says the lane's model is on record.
func (l LaneModel) Reported() bool { return l.Model != "" }

func (l LaneModel) valid() bool {
	return laneKeyPattern.MatchString(l.Key) && !l.ReadAt.IsZero() &&
		(l.Provider == "" || laneModelProvider.MatchString(l.Provider)) &&
		(l.Model == "" || laneModelModel.MatchString(l.Model)) &&
		(l.Effort == "" || laneModelEffort.MatchString(l.Effort))
}

// SaveLaneModels replaces the file. Entries that are not valid are dropped,
// one entry is kept per key, and at most MaxLaneModels are kept, in key
// order.
func SaveLaneModels(dir string, checkedAt time.Time, lanes []LaneModel) error {
	f := LaneModels{Version: LaneModelsVersion, CheckedAt: checkedAt.UTC(), Lanes: []LaneModel{}}
	sorted := append([]LaneModel(nil), lanes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	for _, l := range sorted {
		if len(f.Lanes) >= MaxLaneModels {
			break
		}
		if n := len(f.Lanes); !l.valid() || (n > 0 && f.Lanes[n-1].Key == l.Key) {
			continue
		}
		l.ReadAt = l.ReadAt.UTC()
		f.Lanes = append(f.Lanes, l)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return ErrLaneModels
	}
	return saveAllowance(dir, LaneModelsName, b)
}

// LoadLaneModels reads the file. A missing file is nil with no error; one
// that is oversized, malformed, of another version, out of key order, or
// carries a bad key or a value that is not a plain name is ErrLaneModels.
func LoadLaneModels(dir string) (*LaneModels, error) {
	path := filepath.Join(dir, LaneModelsName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxLaneModelBytes {
		return nil, ErrLaneModels
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxLaneModelBytes {
		return nil, ErrLaneModels
	}
	var f LaneModels
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || f.Version != LaneModelsVersion || f.CheckedAt.IsZero() || f.Lanes == nil || len(f.Lanes) > MaxLaneModels {
		return nil, ErrLaneModels
	}
	prev := ""
	for _, l := range f.Lanes {
		if !l.valid() || l.Key <= prev {
			return nil, ErrLaneModels
		}
		prev = l.Key
	}
	return &f, nil
}
