package state

import (
	"encoding/json"
	"regexp"
	"time"
)

type PromptSend struct {
	Version      int       `json:"version"`
	CheckAt      time.Time `json:"checkAt"`
	Target       string    `json:"target"`
	Action       string    `json:"action"`
	Mode         string    `json:"mode"`
	Outcome      string    `json:"outcome"`
	GoalID       string    `json:"goalId,omitempty"`
	GoalRevision uint64    `json:"goalRevision,omitempty"`
	ContextBytes int       `json:"contextBytes,omitempty"`
	Bytes        int       `json:"bytes,omitempty"`
	GoalForm     string    `json:"goalForm,omitempty"`
}

const MaxPromptBytes = 1 << 24

var promptGoalID = regexp.MustCompile(`^goal_[0-9a-f]{32}$`)

func (p *PromptSend) UnmarshalJSON(b []byte) error {
	type plain PromptSend
	var candidate plain
	if json.Unmarshal(b, &candidate) != nil || !PromptSend(candidate).Valid() {
		*p = PromptSend{}
		return nil
	}
	*p = PromptSend(candidate)
	return nil
}

func (p PromptSend) Valid() bool {
	if p.Version != 1 || p.CheckAt.IsZero() || p.Target == "" || len(p.Target) > 128 {
		return false
	}
	switch p.Action {
	case "wake", "nudge", "reprompt", "handoff", "switch_back":
	default:
		return false
	}
	if p.Mode != "auto" && p.Mode != "queue" {
		return false
	}
	if p.Outcome != "adapter_returned" && p.Outcome != "adapter_error" && p.Outcome != "not_started" {
		return false
	}
	if p.ContextBytes < 0 {
		return false
	}
	if p.Bytes < 0 || p.Bytes > MaxPromptBytes {
		return false
	}
	switch p.GoalForm {
	case "":
	case "full", "short":
		if p.GoalID == "" {
			return false
		}
	default:
		return false
	}
	if p.GoalID == "" {
		return p.GoalRevision == 0
	}
	return promptGoalID.MatchString(p.GoalID) && p.GoalRevision > 0 && p.GoalRevision <= 128
}

type GoalCopy struct {
	Version      int       `json:"version"`
	At           time.Time `json:"at"`
	Target       string    `json:"target"`
	Conversation string    `json:"conversation,omitempty"`
	GoalID       string    `json:"goalId"`
	GoalRevision uint64    `json:"goalRevision"`
	ShortSends   int       `json:"shortSends,omitempty"`
}

var goalCopyConversation = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (g *GoalCopy) UnmarshalJSON(b []byte) error {
	type plain GoalCopy
	var candidate plain
	if json.Unmarshal(b, &candidate) != nil || !GoalCopy(candidate).Valid() {
		*g = GoalCopy{}
		return nil
	}
	*g = GoalCopy(candidate)
	return nil
}

func (g GoalCopy) Valid() bool {
	return g.Version == 1 && !g.At.IsZero() && g.Target != "" && len(g.Target) <= 128 &&
		(g.Conversation == "" || goalCopyConversation.MatchString(g.Conversation)) &&
		promptGoalID.MatchString(g.GoalID) && g.GoalRevision > 0 && g.GoalRevision <= 128 &&
		g.ShortSends >= 0 && g.ShortSends <= 1<<20
}
