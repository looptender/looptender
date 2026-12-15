package control

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type ProjectGoal struct {
	Version   int                   `json:"version"`
	ID        string                `json:"id"`
	Project   string                `json:"project"`
	Revisions []ProjectGoalRevision `json:"revisions"`
}

type ProjectGoalRevision struct {
	Revision   uint64            `json:"revision"`
	RecordedAt time.Time         `json:"recordedAt"`
	Writer     string            `json:"writer"`
	Surface    string            `json:"surface"`
	Goal       string            `json:"goal"`
	DoneWhen   string            `json:"doneWhen"`
	Next       []ProjectGoalItem `json:"next"`
}

type ProjectGoalItem struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	State string `json:"state"`
}

var projectGoalItemID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func ParseProjectGoal(raw []byte, project string) (*ProjectGoal, error) {
	var g ProjectGoal
	invalid := errors.New("invalid project goal history")
	if len(raw) > GoalRecordLimit || !utf8.Valid(raw) || decodeGoalJSON(raw, &g) != nil ||
		g.Version != 2 || !goalID.MatchString(g.ID) || !ValidCortexSlug(project) || g.Project != project ||
		len(g.Revisions) == 0 || len(g.Revisions) > maxGoalRevisions {
		return nil, invalid
	}
	for i, r := range g.Revisions {
		if r.Revision != uint64(i+1) || r.RecordedAt.IsZero() || r.RecordedAt.Location() != time.UTC ||
			r.Writer != "person" || (r.Surface != "terminal" && r.Surface != "studio") {
			return nil, invalid
		}
		if !projectGoalText(r.Goal, 300) || !projectGoalText(r.DoneWhen, 200) || len(r.Next) > 12 {
			return nil, invalid
		}
		seen := map[string]bool{}
		for _, item := range r.Next {
			if !projectGoalItemID.MatchString(item.ID) || seen[item.ID] || item.Text == "" || !projectGoalText(item.Text, 160) ||
				(item.State != "ready" && item.State != "waiting_person" && item.State != "done") {
				return nil, invalid
			}
			seen[item.ID] = true
		}
	}
	return &g, nil
}

func projectGoalText(text string, limit int) bool {
	return len(text) <= limit && strings.TrimSpace(text) == text && strings.IndexFunc(text, unicode.IsControl) < 0
}
