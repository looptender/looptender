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

// BBConcurrencyFileName holds the latest read-only BB host concurrency limit
// reading recorded by an active tick or online doctor check.
const BBConcurrencyFileName = "bb-concurrency.json"

const (
	maxBBConcurrencyBytes = 16 << 10
	maxBBConcurrencyValue = 100_000
)

var safeBBHostToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// BBConcurrency is the persisted snapshot of BB's host concurrency limit for
// status display without spawning a provider CLI.
type BBConcurrency struct {
	CheckedAt            time.Time `json:"checkedAt"`
	HostID               string    `json:"hostId,omitempty"`
	HostStatus           string    `json:"hostStatus,omitempty"`
	EffectiveLimit       int       `json:"effectiveLimit"`
	AutomaticLimit       int       `json:"automaticLimit,omitempty"`
	AvailableParallelism int       `json:"availableParallelism,omitempty"`
	Override             *int      `json:"override,omitempty"`
	GlobalLimit          *int      `json:"globalLimit,omitempty"`
}

func sanitizeBBConcurrency(in BBConcurrency) (BBConcurrency, bool) {
	if in.CheckedAt.IsZero() {
		return BBConcurrency{}, false
	}
	if in.EffectiveLimit < 1 || in.EffectiveLimit > maxBBConcurrencyValue {
		return BBConcurrency{}, false
	}
	if in.AutomaticLimit < 0 || in.AutomaticLimit > maxBBConcurrencyValue {
		return BBConcurrency{}, false
	}
	if in.AvailableParallelism < 0 || in.AvailableParallelism > maxBBConcurrencyValue {
		return BBConcurrency{}, false
	}
	if in.Override != nil && (*in.Override < 1 || *in.Override > maxBBConcurrencyValue) {
		return BBConcurrency{}, false
	}
	if in.GlobalLimit != nil && (*in.GlobalLimit < 1 || *in.GlobalLimit > maxBBConcurrencyValue) {
		return BBConcurrency{}, false
	}
	if !safeBBHostToken.MatchString(in.HostID) {
		in.HostID = ""
	}
	if !safeBBHostToken.MatchString(in.HostStatus) {
		in.HostStatus = ""
	}
	return in, true
}

// LoadBBConcurrency reads the cached BB host concurrency snapshot, returning
// nil, nil when absent. Corrupt, oversized, or out-of-range files return an error.
func LoadBBConcurrency(stateDir string) (*BBConcurrency, error) {
	if stateDir == "" {
		return nil, nil
	}
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, BBConcurrencyFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxBBConcurrencyBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxBBConcurrencyBytes {
		return nil, fmt.Errorf("%s: too large", BBConcurrencyFileName)
	}
	var raw BBConcurrency
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", BBConcurrencyFileName, err)
	}
	clean, ok := sanitizeBBConcurrency(raw)
	if !ok {
		return nil, fmt.Errorf("%s: invalid concurrency record", BBConcurrencyFileName)
	}
	return &clean, nil
}

// SaveBBConcurrency atomically replaces bb-concurrency.json with 0600 mode, or
// removes it when c is nil. Never creates stateDir.
func SaveBBConcurrency(stateDir string, c *BBConcurrency) error {
	if stateDir == "" {
		return nil
	}
	path := filepath.Join(stateDir, BBConcurrencyFileName)
	if c == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	clean, ok := sanitizeBBConcurrency(*c)
	if !ok {
		return fmt.Errorf("%s: invalid concurrency record", BBConcurrencyFileName)
	}
	b, err := json.Marshal(&clean)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+BBConcurrencyFileName+"-*")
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
	return snapshot.Replace(name, path)
}
