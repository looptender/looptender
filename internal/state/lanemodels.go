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

const LaneModelsName = "lane-models.json"

const (
	LaneModelsVersion = 1
	MaxLaneModels     = 200
	maxLaneModelBytes = 64 << 10
)

var ErrLaneModels = errors.New("lane models unavailable")

var (
	laneModelProvider = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	laneModelModel    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
	laneModelEffort   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
)

type LaneModels struct {
	Version   int         `json:"version"`
	CheckedAt time.Time   `json:"checkedAt"`
	Lanes     []LaneModel `json:"lanes"`
}

type LaneModel struct {
	Key      string    `json:"key"`
	Provider string    `json:"provider,omitempty"`
	Model    string    `json:"model,omitempty"`
	Effort   string    `json:"effort,omitempty"`
	ReadAt   time.Time `json:"readAt"`
}

func (l LaneModel) Reported() bool { return l.Model != "" }

func (l LaneModel) valid() bool {
	return laneKeyPattern.MatchString(l.Key) && !l.ReadAt.IsZero() &&
		(l.Provider == "" || laneModelProvider.MatchString(l.Provider)) &&
		(l.Model == "" || laneModelModel.MatchString(l.Model)) &&
		(l.Effort == "" || laneModelEffort.MatchString(l.Effort))
}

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
