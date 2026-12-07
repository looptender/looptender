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

const TurnEpisodeFileName = "turn-episode.json"

const TurnEpisodeVersion = 1

const maxTurnEpisodeBytes = 4 << 10

var turnKey = regexp.MustCompile(`^[0-9a-f]{16}$`)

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
