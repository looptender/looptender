package runner

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
)

const antigravityModeName = "acp-session-mode.json"

func (d Dir) antigravityModeSet(session string) (bool, error) {
	fields, err := d.readAntigravityObject(antigravityModeName, 3)
	if err != nil || fields == nil {
		return false, err
	}
	var saved, mode string
	if !acpString(fields, "sessionId", &saved) || !acpIdentifier(saved) || !acpString(fields, "mode", &mode) || !config.ValidAntigravityMode(mode) || mode == "default" {
		return false, errAntigravityRecords
	}
	return saved == session, nil
}

func (d Dir) saveAntigravityMode(session, mode string) error {
	if mode == "default" {
		return d.clearAntigravityMode()
	}
	b, err := json.Marshal(struct {
		Version   int    `json:"version"`
		SessionID string `json:"sessionId"`
		Mode      string `json:"mode"`
	}{1, session, mode})
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(d.path(antigravityModeName), b, 0600, true)
}

func (d Dir) clearAntigravityMode() error {
	err := os.Remove(d.path(antigravityModeName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
