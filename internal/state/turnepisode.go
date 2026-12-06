package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// TurnEpisodeFileName records what the supervisor needs to tell that a
// session worked and failed again between two checks, and how often that
// started a new error episode. Like idle-repeat.json it is its own record,
// not a field of state.json: a build that does not know it neither reads
// nor rewrites it, so adding it changes no state format. A build without it
// simply never starts such an episode; when a build with it runs again, a
// turn seen before the gap still names a turn that started after that check.
const TurnEpisodeFileName = "turn-episode.json"

// TurnEpisodeVersion is the layout this build reads and writes. A record
// with another version is not read.
const TurnEpisodeVersion = 1

const maxTurnEpisodeBytes = 4 << 10

var turnKey = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TurnEpisode is the content of TurnEpisodeFileName.
//
// ErrorTurnSeen is a short hash of the turn the latest errored check saw an
// error end, "" when that check could not name it or no errored check has
// been seen since the episode ended; ErrorTurnTarget is the target that
// check observed. Restarted: the current episode has already been started
// over once on this evidence; it is cleared only when the episode ends on
// recovery evidence. Episodes counts those restarts and LastAt is when the
// latest was, for status.
type TurnEpisode struct {
	Version         int       `json:"version"`
	ErrorTurnSeen   string    `json:"errorTurnSeen,omitempty"`
	ErrorTurnTarget string    `json:"errorTurnTarget,omitempty"`
	Restarted       bool      `json:"restarted,omitempty"`
	Episodes        int       `json:"episodes,omitempty"`
	LastAt          time.Time `json:"lastAt,omitzero"`
}

func (r TurnEpisode) valid() error {
	switch {
	case r.Version != TurnEpisodeVersion:
		return errors.New("version not supported by this build")
	case r.ErrorTurnSeen != "" && !turnKey.MatchString(r.ErrorTurnSeen):
		return errors.New("turn is not a key")
	case len(r.ErrorTurnTarget) > 256:
		return errors.New("target too long")
	case r.Episodes < 0:
		return errors.New("negative count")
	}
	return nil
}

// LoadTurnEpisode reads the record; an empty one when there is none. A
// record that cannot be read, is too large, has another version or is
// malformed is an error: the caller then has no earlier turn to compare
// with, which keeps the current episode.
func LoadTurnEpisode(stateDir string) (TurnEpisode, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, TurnEpisodeFileName))
	if errors.Is(err, os.ErrNotExist) {
		return TurnEpisode{Version: TurnEpisodeVersion}, nil
	}
	if err != nil {
		return TurnEpisode{}, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTurnEpisodeBytes+1))
	f.Close()
	if err != nil {
		return TurnEpisode{}, err
	}
	if len(b) > maxTurnEpisodeBytes {
		return TurnEpisode{}, fmt.Errorf("%s: too large", TurnEpisodeFileName)
	}
	var r TurnEpisode
	if err := json.Unmarshal(b, &r); err != nil {
		return TurnEpisode{}, fmt.Errorf("%s: %w", TurnEpisodeFileName, err)
	}
	if err := r.valid(); err != nil {
		return TurnEpisode{}, fmt.Errorf("%s: %w", TurnEpisodeFileName, err)
	}
	return r, nil
}

// SaveTurnEpisode replaces the record atomically.
func SaveTurnEpisode(stateDir string, r TurnEpisode) error {
	r.Version = TurnEpisodeVersion
	if err := r.valid(); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return saveAllowance(stateDir, TurnEpisodeFileName, b)
}
