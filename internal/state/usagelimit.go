package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const UsageLimitFileName = "usage-limit.json"

const maxUsageLimitBytes = 16 << 10

type UsageLimit struct {
	Target     string             `json:"target"`
	Provider   string             `json:"provider,omitempty"`
	Window     decide.LimitWindow `json:"window,omitempty"`
	ResetsAt   time.Time          `json:"resetsAt"`
	ObservedAt time.Time          `json:"observedAt"`
	ConfigDir  string             `json:"configDir,omitempty"`
}

func LoadUsageLimit(stateDir string) (*UsageLimit, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, UsageLimitFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxUsageLimitBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxUsageLimitBytes {
		return nil, fmt.Errorf("%s: too large", UsageLimitFileName)
	}
	var u UsageLimit
	if err := json.Unmarshal(b, &u); err != nil {
		return nil, fmt.Errorf("%s: %w", UsageLimitFileName, err)
	}
	if u.Target == "" || u.ResetsAt.IsZero() {
		return nil, fmt.Errorf("%s: not a usage limit record", UsageLimitFileName)
	}
	return &u, nil
}

func SaveUsageLimit(stateDir string, u *UsageLimit) error {
	path := filepath.Join(stateDir, UsageLimitFileName)
	if u == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+UsageLimitFileName+"-*")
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
