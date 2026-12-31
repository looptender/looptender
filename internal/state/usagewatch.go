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

const UsageWatchFileName = "usage-watch.json"

const maxUsageWatchBytes = 16 << 10

type UsageWatch struct {
	Account        string    `json:"account"`
	Provider       string    `json:"provider,omitempty"`
	CheckedAt      time.Time `json:"checkedAt"`
	Reason         string    `json:"reason,omitempty"`
	ReadAt         time.Time `json:"readAt,omitempty"`
	Bucket         string    `json:"bucket,omitempty"`
	UsedPercent    float64   `json:"usedPercent,omitempty"`
	ResetsAt       time.Time `json:"resetsAt,omitempty"`
	PercentPerHour float64   `json:"percentPerHour,omitempty"`
	ExhaustsAt     time.Time `json:"exhaustsAt,omitempty"`
	WarnedFor      time.Time `json:"warnedFor,omitempty"`
}

func LoadUsageWatch(stateDir string) (*UsageWatch, error) {
	var u UsageWatch
	found, err := loadSmallRecord(stateDir, UsageWatchFileName, &u)
	if err != nil || !found {
		return nil, err
	}
	return &u, nil
}

func SaveUsageWatch(stateDir string, u UsageWatch) error {
	return saveSmallRecord(stateDir, UsageWatchFileName, u)
}

const UsageWatchSettingName = "usage-watch-setting.json"

type UsageWatchSetting struct {
	Account    string    `json:"account"`
	Every      string    `json:"every"`
	WarnWithin string    `json:"warnWithin"`
	SetAt      time.Time `json:"setAt"`
}

var usageWatchAccount = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func (s UsageWatchSetting) Durations() (every, warnWithin time.Duration, ok bool) {
	every, err1 := time.ParseDuration(s.Every)
	warnWithin, err2 := time.ParseDuration(s.WarnWithin)
	ok = err1 == nil && err2 == nil && usageWatchAccount.MatchString(s.Account) &&
		every >= 10*time.Minute && every <= 24*time.Hour && warnWithin >= time.Hour && warnWithin <= 168*time.Hour
	return every, warnWithin, ok
}

func LoadUsageWatchSetting(stateDir string) (*UsageWatchSetting, error) {
	var s UsageWatchSetting
	found, err := loadSmallRecord(stateDir, UsageWatchSettingName, &s)
	if err != nil || !found {
		return nil, err
	}
	if _, _, ok := s.Durations(); !ok {
		return nil, fmt.Errorf("%s: not a valid setting", UsageWatchSettingName)
	}
	return &s, nil
}

func SaveUsageWatchSetting(stateDir string, s *UsageWatchSetting) error {
	if s == nil {
		if err := snapshot.Remove(filepath.Join(stateDir, UsageWatchSettingName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if _, _, ok := s.Durations(); !ok {
		return fmt.Errorf("%s: not a valid setting", UsageWatchSettingName)
	}
	return saveSmallRecord(stateDir, UsageWatchSettingName, s)
}

func loadSmallRecord(stateDir, name string, v any) (bool, error) {
	return loadRecordUpTo(stateDir, name, v, maxUsageWatchBytes)
}

func loadRecordUpTo(stateDir, name string, v any, limit int64) (bool, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	r.Close()
	if err != nil {
		return false, err
	}
	if int64(len(b)) > limit {
		return false, fmt.Errorf("%s: too large", name)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

func saveSmallRecord(stateDir, name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+name+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return snapshot.Replace(tmpName, filepath.Join(stateDir, name))
}

const SameWindow = time.Hour

func (u UsageWatch) Warned(resetsAt time.Time) bool {
	if u.WarnedFor.IsZero() {
		return false
	}
	d := resetsAt.Sub(u.WarnedFor)
	return d < SameWindow && d > -SameWindow
}
