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
	MoveWindows      []string           `json:"moveWindows,omitempty"`
	MoveLoginBlocked bool               `json:"moveLoginBlocked,omitempty"`
	MoveLogin        string             `json:"moveLogin,omitempty"`
	MoveModel        string             `json:"moveModel,omitempty"`
	Target           string             `json:"target"`
	Provider         string             `json:"provider,omitempty"`
	Window           decide.LimitWindow `json:"window,omitempty"`
	ResetsAt         time.Time          `json:"resetsAt"`
	ObservedAt       time.Time          `json:"observedAt"`
	ConfigDir        string             `json:"configDir,omitempty"`
}

type usageLimitRecord struct {
	*UsageLimit
	Others []UsageLimit `json:"others,omitempty"`
}

func (u UsageLimit) valid() bool { return u.Target != "" && !u.ResetsAt.IsZero() }

func LoadUsageLimit(stateDir string) (*UsageLimit, error) {
	latest, _, err := LoadUsageLimits(stateDir)
	return latest, err
}

func LoadUsageLimits(stateDir string) (latest *UsageLimit, others []UsageLimit, err error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, UsageLimitFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxUsageLimitBytes+1))
	r.Close()
	if err != nil {
		return nil, nil, err
	}
	if len(b) > maxUsageLimitBytes {
		return nil, nil, fmt.Errorf("%s: too large", UsageLimitFileName)
	}
	var rec usageLimitRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", UsageLimitFileName, err)
	}
	if rec.UsageLimit == nil && len(rec.Others) == 0 || rec.UsageLimit != nil && !rec.UsageLimit.valid() {
		return nil, nil, fmt.Errorf("%s: not a usage limit record", UsageLimitFileName)
	}
	for _, o := range rec.Others {
		if !o.valid() {
			return nil, nil, fmt.Errorf("%s: not a usage limit record", UsageLimitFileName)
		}
	}
	return rec.UsageLimit, rec.Others, nil
}

func SaveUsageLimit(stateDir string, latest *UsageLimit, others ...UsageLimit) error {
	path := filepath.Join(stateDir, UsageLimitFileName)
	if latest == nil && len(others) == 0 {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(usageLimitRecord{latest, others})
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
