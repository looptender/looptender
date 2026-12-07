package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/looptender/looptender/internal/state"
)

const (
	GoalFull  = "full"
	GoalShort = "short"
)

const (
	GoalShortSendsMax = 12
	GoalCopyMaxAge    = 4 * time.Hour
)

type GoalFacts struct {
	Last              *state.GoalCopy
	Target            string
	Conversation      string
	ConversationKnown bool
	GoalID            string
	GoalRevision      uint64
	Now               time.Time
}

const (
	GoalReasonNoRecord        = "no_record"
	GoalReasonTarget          = "target_changed"
	GoalReasonRevision        = "goal_changed"
	GoalReasonNewConversation = "new_conversation"
	GoalReasonConversation    = "conversation_changed"
	GoalReasonShortSends      = "short_sends"
	GoalReasonAge             = "age"
	GoalReasonUnchanged       = "unchanged"
)

func ChooseGoalForm(f GoalFacts) (form, reason string) {
	l := f.Last
	switch {
	case l == nil || !l.Valid():
		return GoalFull, GoalReasonNoRecord
	case l.Target != f.Target:
		return GoalFull, GoalReasonTarget
	case l.GoalID != f.GoalID || l.GoalRevision != f.GoalRevision:
		return GoalFull, GoalReasonRevision
	case f.ConversationKnown && f.Conversation == "":
		return GoalFull, GoalReasonNewConversation
	case f.ConversationKnown && l.Conversation != "" && l.Conversation != f.Conversation:
		return GoalFull, GoalReasonConversation
	case l.ShortSends >= GoalShortSendsMax:
		return GoalFull, GoalReasonShortSends
	case f.Now.Before(l.At) || f.Now.Sub(l.At) >= GoalCopyMaxAge:
		return GoalFull, GoalReasonAge
	}
	return GoalShort, GoalReasonUnchanged
}

func ConversationHash(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("looptender-conversation\x00" + key))
	return hex.EncodeToString(sum[:8])
}

func shortGoalText(text, id string, revision uint64) string {
	return text + fmt.Sprintf("\n\nCurrent keepgoing goal: %s revision %d, unchanged since the last full copy this loop sent to this conversation. "+
		"Use that copy; if you no longer have it, the full copy can be read from this loop's private goal record.\n", id, revision)
}
