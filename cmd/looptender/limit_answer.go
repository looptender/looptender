package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

type asLimitKey struct{}

const asLimitNotPerson = "treating an error as a limit is a person's step: it is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it"

var errWindowReset = errors.New("that window has reset; resume tries again")

var errNotAsLimit = errors.New("there is no open question about an unknown error that offers it")

const (
	issueQuestionChanged = "question_changed"
	issueNotOffered      = "as_limit_not_offered"
	issueAnswerUnsaved   = "as_limit_unsaved"
	issueWindowReset     = "window_reset"
)

func asLimitIssue(f control.File, question string, now time.Time) string {
	switch q := f.Question; {
	case q == nil || q.Kind != control.QuestionUnknownError || q.ID != question:
		return issueQuestionChanged
	case !q.Offers(control.AnswerAsLimit):
		return issueNotOffered
	case windowReset(q, now):
		return issueWindowReset
	}
	return ""
}

const unknownErrorNotPerson = "an open question about an error Looptender does not know is a person's to answer: resume it from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it, or from Studio"

var peerChainReadable = runtime.GOOS == "darwin" || runtime.GOOS == "linux"

var passUnreadableParents = runtime.GOOS == "linux"

const asLimitNotHere = "it is not available on this system, because Looptender cannot tell here which processes started a command, so not whether a person or an agent did; Treat it as a limit in Studio is the same step"

func answerByPerson() bool {
	return enrollByPerson() && (!peerChainReadable || !peerChainMarked(replyChain, os.Getpid(), os.Getuid(), passUnreadableParents))
}

func unknownErrorResume(f control.File, byPerson func() bool) error {
	if !peerChainReadable {
		byPerson = enrollByPerson
	}
	if f.Question != nil && f.Question.Kind == control.QuestionUnknownError && !byPerson() {
		return errors.New(unknownErrorNotPerson)
	}
	return nil
}

func endedByAnswer(f control.File) string {
	switch {
	case f.Stop && f.Paused:
		return "the stop and the pause"
	case f.Stop:
		return "the stop"
	case f.Paused:
		return "the pause"
	}
	return ""
}

func windowReset(q *control.Question, now time.Time) bool {
	if q.Said("looks_like_a_limit") != "true" {
		return false
	}
	reset, err := time.Parse(time.RFC3339, q.Said("usage_resets_at"))
	return err != nil || !reset.After(now)
}

func settleLimitAnswer(stateDir string, f control.File, question string, at time.Time) error {
	if question == "" {
		return state.DropLimitAnswer(stateDir)
	}
	return answerAsLimit(stateDir, f, question, at)
}

func answerAsLimit(stateDir string, f control.File, question string, at time.Time) error {
	q := f.Question
	if q == nil || q.Kind != control.QuestionUnknownError || !q.Offers(control.AnswerAsLimit) {
		return errNotAsLimit
	}
	if q.ID != question {
		return fmt.Errorf("the open question is %s, not %s; run looptender status and read it again", q.ID, question)
	}
	if windowReset(q, at) {
		return errWindowReset
	}
	a := state.LimitAnswer{Question: q.ID, Target: q.Said("route"), Model: q.Said("model"), Account: q.Said("account_key"), Turn: q.Said("error_turn"), At: at,
		Error: state.ErrorSaid{Category: q.Said("error_category"), Code: q.Said("error_code"), HTTPStatus: q.Said("http_status"), ExitCode: q.Said("exit_code")}}
	if q.Said("looks_like_a_limit") == "true" {
		if reset, err := time.Parse(time.RFC3339, q.Said("usage_resets_at")); err == nil && reset.After(at) {
			a.ResetsAt, a.Window, a.AllModels = reset, q.Said("usage_window"), q.Said("usage_all_models") == "true"
		}
	}
	return state.SaveLimitAnswer(stateDir, a)
}

type unknownErrorStatus struct {
	Question        string     `json:"question"`
	RaisedAt        time.Time  `json:"raisedAt"`
	Route           string     `json:"route"`
	Category        string     `json:"category,omitempty"`
	Code            string     `json:"code,omitempty"`
	HTTPStatus      string     `json:"httpStatus,omitempty"`
	ExitCode        string     `json:"exitCode,omitempty"`
	UsageNotRead    string     `json:"usageNotRead,omitempty"`
	UsageWindow     string     `json:"usageWindow,omitempty"`
	UsedPercent     string     `json:"usedPercent,omitempty"`
	ResetsAt        *time.Time `json:"resetsAt,omitempty"`
	LooksLikeALimit bool       `json:"looksLikeALimit"`
	Answers         []string   `json:"answers"`
}

func describeUnknownError(q *control.Question, now time.Time) *unknownErrorStatus {
	if q == nil || q.Kind != control.QuestionUnknownError {
		return nil
	}
	s := &unknownErrorStatus{Question: q.ID, RaisedAt: q.RaisedAt, Route: q.Said("route"), Category: q.Said("error_category"), Code: q.Said("error_code"), HTTPStatus: q.Said("http_status"), ExitCode: q.Said("exit_code"),
		UsageNotRead: q.Said("usage_not_read"), UsageWindow: q.Said("usage_window"), UsedPercent: q.Said("usage_percent"), LooksLikeALimit: q.Said("looks_like_a_limit") == "true"}
	if at, err := time.Parse(time.RFC3339, q.Said("usage_resets_at")); err == nil {
		s.ResetsAt = &at
	}
	for _, o := range q.Options {
		if o.ID == control.AnswerAsLimit && windowReset(q, now) {
			continue
		}
		s.Answers = append(s.Answers, o.ID)
	}
	return s
}

func (s unknownErrorStatus) usage() string {
	if s.UsageNotRead != "" || s.UsedPercent == "" {
		reason := strings.ReplaceAll(s.UsageNotRead, "_", " ")
		if reason == "" {
			reason = "no reading"
		}
		return "Usage not read (" + reason + ")."
	}
	text := s.UsedPercent + "% used in the " + s.UsageWindow + " window"
	if s.ResetsAt != nil {
		text += ", which resets at " + s.ResetsAt.UTC().Format(time.RFC3339)
	}
	if s.LooksLikeALimit {
		text += ". It looks like a limit"
	}
	return text + "."
}

func (s unknownErrorStatus) said() string {
	var parts []string
	for _, p := range [][2]string{{"category", s.Category}, {"code", s.Code}, {"HTTP status", s.HTTPStatus}, {"exit code", s.ExitCode}} {
		if p[1] != "" {
			parts = append(parts, p[0]+" "+p[1])
		}
	}
	if len(parts) == 0 {
		return "no code"
	}
	return strings.Join(parts, ", ")
}

func (s unknownErrorStatus) lines(config string) []string {
	out := []string{
		fmt.Sprintf("open since %s: Looptender does not recognise the error that ended the last turn on %s. Is it a limit?", s.RaisedAt.UTC().Format(time.RFC3339), s.Route),
		"the error said: " + s.said() + ". " + s.usage(),
	}
	for _, a := range s.Answers {
		switch a {
		case control.AnswerAsLimit:
			if !peerChainReadable {
				out = append(out, "treat it as a limit once: "+asLimitNotHere)
				continue
			}
			out = append(out, "treat it as a limit once: looptender resume --as-limit "+s.Question+" -c "+config)
		case control.AnswerTryAgain:
			out = append(out, "try again: looptender resume -c "+config)
		case control.AnswerLeaveHeld:
			out = append(out, "leave it held: do nothing; nothing is sent or moved")
		}
	}
	return out
}
