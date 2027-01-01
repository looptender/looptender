package supervise

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

const refusalStreakEvent = "refusal_streak"

const refusalContinueAction = "refusal_continue"

func (t *tick) gaugeRefusals(obs decide.Observation) state.RefusalGauge {
	t.refusalMark, t.fallbackMark = "", false
	gauge := t.st.Refusals
	g := &gauge
	if g.LastAt.After(t.now) {
		g.LastAt = t.now
	}
	if g.LastContinueAt.After(t.now) {
		g.LastContinueAt = t.now
	}
	if obs.ModelFallback > 0 {
		if g.FallbackTarget == t.res.Target && obs.ModelFallback > g.FallbackSeq {
			t.fallbackMark = true
		}
		if g.FallbackTarget != t.res.Target || obs.ModelFallback > g.FallbackSeq {
			g.FallbackSeq, g.FallbackTarget = obs.ModelFallback, t.res.Target
		}
	} else if g.FallbackTarget != t.res.Target {
		g.FallbackSeq, g.FallbackTarget = 0, t.res.Target
	}
	if g.Target != t.res.Target {
		g.Target, g.Streak, g.StreakSince, g.Seen, g.Continued, g.TurnKey = t.res.Target, 0, time.Time{}, false, false, ""
	}
	if g.Asked {
		g.Asked, g.Streak, g.StreakSince, g.Seen, g.Continued = false, 0, time.Time{}, false, false
	}
	refused := obs.State == decide.Error && obs.ErrorClass == decide.ErrRefused
	turn := refusedTurnKey(obs.ErrorTurn)
	report := 0
	switch {
	case refused && (turn != "" && turn != g.TurnKey || turn == "" && !g.Seen):
		streak := g.Refused(t.now)
		g.TurnKey = turn
		t.refusalMark = "refused"
		ask := t.loop.Refusal.AskAfterCount()
		if (ask == 0 || streak < ask) && (streak == 3 || (streak >= 10 && streak%10 == 0)) {
			report = streak
		}
	case !refused && g.Streak > 0 && !obs.Gone && obs.State == decide.Idle:
		if g.Ended(t.now, true) {
			t.refusalMark = "recovered"
		}
	}
	if t.opts.DryRun {
		t.refusalMark, t.fallbackMark = "", false
		return gauge
	}
	t.st.Refusals = gauge
	if report > 0 {
		t.reportRefusalStreak(report)
	}
	return gauge
}

func refusedTurnKey(name string) string {
	if name == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("refused-turn\x00" + name))
	return hex.EncodeToString(sum[:8])
}

func (t *tick) reportRefusalStreak(streak int) {
	if !t.loop.Report.ReportsEvent(refusalStreakEvent) || !t.reserveReport(fmt.Sprintf("%s:%d:%d", refusalStreakEvent, t.st.Refusals.StreakSince.Unix(), streak)) {
		return
	}
	g := t.st.Refusals
	day, recovered := g.InLastDay(t.now)
	ask := ""
	if n := t.loop.Refusal.AskAfterCount(); n > 0 && streak < n {
		ask = fmt.Sprintf(" At %d in a row it stops and asks you how to proceed.", n)
	}
	t.report(refusalStreakEvent, fmt.Sprintf("%s: the model or provider has declined %d turns in a row on %s. keepgoing keeps sending a plain continue in the same session, spaced up to 10 minutes apart, and never moves the work to another model, account or conversation. False flags are common, and a continue often clears them: in the last 24 hours %d turns were declined on this loop and %d recovered after a continue.%s To stop the continues, run keepgoing pause or keepgoing stop for this loop.",
		t.loop.Name, streak, t.res.Target, day, recovered, ask),
		map[string]any{"target": t.res.Target, "streak": streak, "longestStreak": g.LongestStreak, "total": g.Total, "recovered": g.Recovered, "lastDay": day, "recoveredLastDay": recovered})
}

func (t *tick) questionEvidence(kind string, usage *state.UsageAfterError) []control.Evidence {
	if usage != nil {
		return t.unknownErrorEvidence(usage)
	}
	ts := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	route := control.Evidence{Key: "route", Type: "route", Value: t.res.Target}
	if kind == control.QuestionRestricted {
		return []control.Evidence{route, {Key: "error_class", Type: "class", Value: string(decide.ErrRestricted)}, {Key: "last_at", Type: "time", Value: ts(t.now)}}
	}
	g := t.st.Refusals
	_, recovered := g.InLastDay(t.now)
	first := g.StreakSince
	if first.IsZero() {
		first = g.LastAt
	}
	return []control.Evidence{
		{Key: "declined_turns", Type: "count", Value: strconv.Itoa(g.Streak)},
		{Key: "first_at", Type: "time", Value: ts(first)},
		{Key: "last_at", Type: "time", Value: ts(g.LastAt)},
		route,
		{Key: "error_class", Type: "class", Value: string(decide.ErrRefused)},
		{Key: "current_streak", Type: "count", Value: strconv.Itoa(g.Streak)},
		{Key: "recovered_by_continue_24h", Type: "count", Value: strconv.Itoa(recovered)},
	}
}

func (t *tick) withdrawQuestion(id string) {
	removed := false
	if _, err := control.Update(t.loop.StateDir, func(f *control.File) {
		if f.Question != nil && f.Question.ID == id {
			f.Question, removed = nil, true
		}
	}); err != nil {
		t.warn("an open question could not be withdrawn: %v", err)
		return
	}
	if removed {
		t.questionRecord("question_withdrawn", id)
	}
}

func (t *tick) questionRecord(operation, id string) {
	r := incident.Record{Kind: "control", CheckStartedAt: t.now, Build: t.opts.Version, ControlChange: &incident.ControlChange{Operation: operation, QuestionID: id, SaveObservedAt: time.Now().UTC(), Caller: "unavailable"}}
	if c, err := control.Load(t.loop.StateDir); err == nil {
		r.ControlBefore, r.ControlAfter = incident.Gate(c.Gate()), incident.Gate(c.Gate())
	}
	if err := incident.Append(t.loop.StateDir, r); err != nil {
		t.warn("question history not recorded: %v", err)
	}
}
