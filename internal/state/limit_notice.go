package state

import (
	"errors"
	"fmt"
	"time"
)

const (
	LimitNoticeName    = "limit-notice.json"
	limitNoticeVersion = 1
)

type LimitNotice struct {
	Version int       `json:"version"`
	Target  string    `json:"target"`
	At      time.Time `json:"at"`
	Ended   bool      `json:"ended,omitempty"`
}

func (n *LimitNotice) valid() bool {
	return n.Version == limitNoticeVersion && n.Target != "" && !n.At.IsZero()
}

func LoadLimitNotice(stateDir string) (*LimitNotice, error) {
	var n LimitNotice
	found, err := loadSmallRecord(stateDir, LimitNoticeName, &n)
	if err != nil || !found {
		return nil, err
	}
	if !n.valid() {
		return nil, fmt.Errorf("%s: invalid record", LimitNoticeName)
	}
	return &n, nil
}

func SaveLimitNotice(stateDir string, n *LimitNotice) error {
	if n == nil {
		return errors.New(LimitNoticeName + ": nothing to save")
	}
	n.Version = limitNoticeVersion
	if !n.valid() {
		return errors.New(LimitNoticeName + ": invalid record")
	}
	return saveSmallRecord(stateDir, LimitNoticeName, n)
}
