package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const AgentPendingName = "agent-pending.json"

const (
	agentPendingVersion   = 1
	agentPendingMinChecks = 2
)

var ErrAgentPending = errors.New("the record of an agent that reads pending (agent-pending.json) cannot be read")

type AgentPending struct {
	Version  int       `json:"version"`
	Target   string    `json:"target"`
	Identity string    `json:"identity"`
	Since    time.Time `json:"since"`
	LastAt   time.Time `json:"lastAt"`
	Checks   int       `json:"checks"`
}

const AgentPendingLong = 3 * time.Hour

func (p AgentPending) Lasted() time.Duration { return p.LastAt.Sub(p.Since) }

func LoadAgentPending(dir string) (*AgentPending, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, AgentPendingName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var p AgentPending
	if err != nil || json.Unmarshal(b, &p) != nil || p.Version != agentPendingVersion || p.Target == "" || p.Since.IsZero() || p.LastAt.Before(p.Since) {
		return nil, ErrAgentPending
	}
	return &p, nil
}

func SaveAgentPending(dir string, p *AgentPending) error {
	if p == nil {
		err := snapshot.Remove(filepath.Join(dir, AgentPendingName))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	p.Version = agentPendingVersion
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return saveAllowance(dir, AgentPendingName, b)
}

func PendingAtLastCheck(dir string, last *Check) (*AgentPending, error) {
	if last == nil || last.DryRun || last.ObservedState != "pending" || last.AwaitingInput {
		return nil, nil
	}
	p, err := LoadAgentPending(dir)
	if err != nil || p == nil || p.Checks < agentPendingMinChecks || p.Target != last.ObservedTarget || !p.LastAt.Equal(last.At) {
		return nil, err
	}
	return p, nil
}
