package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const QuietLoopName = "quiet-loop.json"

const quietLoopVersion = 1

var ErrQuietLoop = errors.New("the record of since when no turn has finished (quiet-loop.json) cannot be read")

type QuietLoop struct {
	Version     int         `json:"version"`
	Target      string      `json:"target"`
	Since       time.Time   `json:"since"`
	CountedFrom time.Time   `json:"countedFrom"`
	LongGaps    int         `json:"longGaps,omitempty"`
	LastAt      time.Time   `json:"lastAt"`
	Cause       string      `json:"cause"`
	DueAt       time.Time   `json:"dueAt,omitzero"`
	Report      *OnceReport `json:"report,omitempty"`
}

func LoadQuietLoop(dir string) (*QuietLoop, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, QuietLoopName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var q QuietLoop
	if err != nil || json.Unmarshal(b, &q) != nil || q.Version != quietLoopVersion || q.Target == "" || q.Cause == "" || q.Since.IsZero() || q.LastAt.Before(q.Since) {
		return nil, ErrQuietLoop
	}
	return &q, nil
}

func SaveQuietLoop(dir string, q *QuietLoop) error {
	if q == nil {
		err := snapshot.Remove(filepath.Join(dir, QuietLoopName))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	q.Version = quietLoopVersion
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return saveAllowance(dir, QuietLoopName, b)
}

var quietWords = map[string][2]string{
	"agent_unread":        {"the agent's status could not be read", "Run `looptender doctor` for this loop."},
	"agent_not_reached":   {"the checks stopped before they could look at the agent", "Run `looptender status` for this loop: its decision reason says why."},
	"agent_pending":       {"the agent is queued or starting and has not begun to work", "Check whether its computer is paused or it is queued behind other work."},
	"agent_stopping":      {"the agent is still stopping", "Open the conversation and check that its last turn has ended."},
	"message_queued":      {"a message is queued on the conversation and has not been taken up", "Open the conversation and send or delete the queued message."},
	"provider_retry":      {"the provider's own retry of the turn has not finished", "Open the conversation and start the turn again, or stop it."},
	"state_unverified":    {"whether a turn is still running could not be verified", "Run `looptender doctor` for this loop."},
	"silent_turn":         {"a turn is running but shows no activity", "Open the conversation and stop the turn if it hangs."},
	"usage_limit":         {"the agent is at a usage limit", "Choose another model or route for the loop, or wait for the limit to reset."},
	"network":             {"the turn fails with a network error", "Check this computer's connection to the provider."},
	"provider_overloaded": {"the provider reports that it is overloaded", "Choose another model or route for the loop, or wait."},
	"refused":             {"the model or provider declines the turn", "Open the conversation and read why."},
	"error":               {"the turn ends in an error Looptender cannot act on", "Open the conversation and read the error."},
}

func (q QuietLoop) Words() (cause, action string) {
	w, ok := quietWords[q.Cause]
	if !ok {
		return "the cause is not known", "Run `looptender doctor` for this loop."
	}
	return w[0], w[1]
}

func (q QuietLoop) Due() bool { return !q.DueAt.IsZero() }
