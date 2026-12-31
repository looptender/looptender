package control

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"time"
)

type Question struct {
	Version   int        `json:"version"`
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	RaisedAt  time.Time  `json:"raisedAt"`
	Build     string     `json:"build"`
	Holds     string     `json:"holds"`
	Basis     string     `json:"basis"`
	Evidence  []Evidence `json:"evidence"`
	Options   []Option   `json:"options"`
	Answerers []string   `json:"answerers"`
}

type Evidence struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

type Option struct {
	ID      string `json:"id"`
	Primary bool   `json:"primary"`
	Review  bool   `json:"review"`
	Sends   bool   `json:"sends"`
}

const (
	QuestionRefused      = "refused"
	QuestionRestricted   = "restricted"
	QuestionUnknownError = "unknown_error"
)

const (
	AnswerAsLimit   = "as_limit"
	AnswerTryAgain  = "try_again"
	AnswerLeaveHeld = "leave_held"
)

var QuestionIDPattern = regexp.MustCompile(`^q_[0-9a-f]{32}$`)

func QuestionOptions(kind string) []Option {
	switch kind {
	case QuestionRefused:
		return []Option{{ID: "continue", Primary: true, Sends: true}, {ID: "fresh_session", Review: true, Sends: true}, {ID: "pause"}}
	case QuestionRestricted:
		return []Option{{ID: "resume", Review: true, Sends: true}, {ID: "pause"}, {ID: "stop"}}
	case QuestionUnknownError:
		return []Option{{ID: AnswerAsLimit, Review: true, Sends: true}, {ID: AnswerTryAgain, Primary: true, Sends: true}, {ID: AnswerLeaveHeld}}
	}
	return nil
}

func NewQuestion(kind, build, target string, at time.Time, evidence []Evidence, f File) (*Question, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	q := &Question{Version: 1, ID: "q_" + hex.EncodeToString(b[:]), Kind: kind, RaisedAt: at.UTC(), Build: build, Holds: "loop",
		Evidence: evidence, Options: QuestionOptions(kind), Answerers: []string{"person"}}
	q.Basis = QuestionBasis(kind, target, evidence, f)
	return q, nil
}

func QuestionBasis(kind, target string, evidence []Evidence, f File) string {
	h := sha256.New()
	fmt.Fprintf(h, "kind=%s\ntarget=%s\nstop=%t\npaused=%t\n", kind, target, f.Stop, f.Paused)
	for _, e := range evidence {
		fmt.Fprintf(h, "evidence=%s|%s|%s\n", e.Key, e.Type, e.Value)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (q *Question) Offers(answer string) bool {
	return q != nil && slices.ContainsFunc(q.Options, func(o Option) bool { return o.ID == answer })
}

func (q *Question) Said(key string) string {
	if q == nil {
		return ""
	}
	for _, e := range q.Evidence {
		if e.Key == key {
			return e.Value
		}
	}
	return ""
}
