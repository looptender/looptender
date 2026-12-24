package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const AgentUnreadName = "agent-unread.json"

const agentUnreadVersion = 1

var ErrAgentUnread = errors.New("the record of an agent that could not be read (agent-unread.json) cannot be read")

type AgentUnread struct {
	Version     int         `json:"version"`
	Target      string      `json:"target"`
	Since       time.Time   `json:"since"`
	CountedFrom time.Time   `json:"countedFrom"`
	LongGaps    int         `json:"longGaps,omitempty"`
	LastAt      time.Time   `json:"lastAt"`
	Checks      int         `json:"checks"`
	Causes      []string    `json:"causes,omitempty"`
	Told        bool        `json:"told,omitempty"`
	RecoveredAt time.Time   `json:"recoveredAt,omitzero"`
	Report      *OnceReport `json:"report,omitempty"`
}

func LoadAgentUnread(dir string) (*AgentUnread, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, AgentUnreadName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var u AgentUnread
	if err != nil || json.Unmarshal(b, &u) != nil || u.Version != agentUnreadVersion || u.Target == "" || u.Since.IsZero() {
		return nil, ErrAgentUnread
	}
	return &u, nil
}

func SaveAgentUnread(dir string, u *AgentUnread) error {
	if u == nil {
		err := snapshot.Remove(filepath.Join(dir, AgentUnreadName))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	u.Version = agentUnreadVersion
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return saveAllowance(dir, AgentUnreadName, b)
}
