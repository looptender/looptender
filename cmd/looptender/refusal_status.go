package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

type refusalStatus struct {
	Text             string     `json:"text,omitempty"`
	LastDay          int        `json:"lastDay"`
	RecoveredLastDay int        `json:"recoveredLastDay"`
	Total            int        `json:"total"`
	Recovered        int        `json:"recovered"`
	Streak           int        `json:"streak"`
	LongestStreak    int        `json:"longestStreak"`
	LastAt           *time.Time `json:"lastAt,omitempty"`
	Question         string     `json:"question,omitempty"`
	QuestionKind     string     `json:"questionKind,omitempty"`
}

var comingOption = map[string]bool{"fresh_session": true}

func describeRefusals(g state.RefusalGauge, q *control.Question, now time.Time) refusalStatus {
	day, recovered := g.InLastDay(now)
	r := refusalStatus{LastDay: day, RecoveredLastDay: recovered, Total: g.Total, Recovered: g.Recovered, Streak: g.Streak, LongestStreak: g.LongestStreak}
	if !g.LastAt.IsZero() {
		at := g.LastAt.UTC()
		r.LastAt = &at
	}
	if g.Total > 0 {
		r.Text = fmt.Sprintf("%d in the last 24h, %d recovered by continue; current streak %d (longest %d; %d in all, last %s)", day, recovered, g.Streak, g.LongestStreak, g.Total, g.LastAt.UTC().Format(time.RFC3339))
	}
	if q != nil && (q.Kind == control.QuestionRefused || q.Kind == control.QuestionRestricted) {
		r.QuestionKind = q.Kind
		ids := make([]string, 0, len(q.Options))
		for _, o := range q.Options {
			id := o.ID
			if comingOption[o.ID] {
				id += " (coming, not yet available)"
			}
			ids = append(ids, id)
		}
		what := "the model or provider declined turn after turn"
		if q.Kind == control.QuestionRestricted {
			what = "the provider denied permission for this request or account"
		}
		r.Question = fmt.Sprintf("open since %s: %s; how should this loop proceed? Answers: %s. Until it is answered nothing is sent; looptender resume withdraws it and goes on.", q.RaisedAt.UTC().Format(time.RFC3339), what, strings.Join(ids, ", "))
	}
	return r
}
