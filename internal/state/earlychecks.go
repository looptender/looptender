package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const EarlyChecksFileName = "early-checks.json"

const EarlyChecksVersion = 1

const MaxUnchangedEarlyChecks = 5

const ShortTurn = 2 * time.Minute

const maxEarlyChecksBytes = 4 << 10

type EarlyChecks struct {
	Version    int       `json:"version"`
	Facts      string    `json:"facts"`
	Unchanged  int       `json:"unchanged"`
	LastWakeAt time.Time `json:"lastWakeAt"`
}

func (r EarlyChecks) Off() bool { return r.Unchanged >= MaxUnchangedEarlyChecks }

type IdleWake struct {
	Before, After string
	Notice        bool
	LastTurnEnded time.Time
	At            time.Time
}

func (r EarlyChecks) AfterWake(w IdleWake) EarlyChecks {
	next := EarlyChecks{Version: EarlyChecksVersion, Facts: w.After, LastWakeAt: w.At}
	if !w.Notice && r.Facts != "" && r.Facts == w.Before && !r.longTurn(w.LastTurnEnded) {
		next.Unchanged = r.Unchanged + 1
	}
	return next
}

func (r EarlyChecks) longTurn(ended time.Time) bool {
	return !r.LastWakeAt.IsZero() && !ended.IsZero() && ended.Sub(r.LastWakeAt) >= ShortTurn
}

func EarlyChecksOff(stateDir string) bool {
	r, err := LoadEarlyChecks(stateDir)
	return err != nil || r.Off()
}

func LoadEarlyChecks(stateDir string) (EarlyChecks, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, EarlyChecksFileName))
	if errors.Is(err, os.ErrNotExist) {
		return EarlyChecks{Version: EarlyChecksVersion}, nil
	}
	if err != nil {
		return EarlyChecks{}, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxEarlyChecksBytes+1))
	f.Close()
	if err != nil {
		return EarlyChecks{}, err
	}
	if len(b) > maxEarlyChecksBytes {
		return EarlyChecks{}, fmt.Errorf("%s: too large", EarlyChecksFileName)
	}
	var r EarlyChecks
	if err := json.Unmarshal(b, &r); err != nil {
		return EarlyChecks{}, fmt.Errorf("%s: %w", EarlyChecksFileName, err)
	}
	if r.Version != EarlyChecksVersion {
		return EarlyChecks{}, fmt.Errorf("%s: version not supported by this build", EarlyChecksFileName)
	}
	if r.Unchanged < 0 || r.Facts == "" || len(r.Facts) > maxIdleRepeatFacts {
		return EarlyChecks{}, fmt.Errorf("%s: malformed", EarlyChecksFileName)
	}
	return r, nil
}

func SaveEarlyChecks(stateDir string, r EarlyChecks) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+EarlyChecksFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, filepath.Join(stateDir, EarlyChecksFileName))
}
