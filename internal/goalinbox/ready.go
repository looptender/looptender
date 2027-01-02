package goalinbox

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultPhrase               = "build it"
	MinPhraseChars              = 2
	MaxPhraseChars              = 40
	QuietWait                   = 10 * time.Minute
	ReviewsPerGoalWithPhrase    = 3
	ReviewsPerGoalWithoutPhrase = 1
)

type Readiness string

const (
	NotReady    Readiness = "not_ready"
	ReadyPhrase Readiness = "phrase"
	ReadyQuiet  Readiness = "quiet"
)

type Wait string

const (
	NoWait         Wait = ""
	WaitEmpty      Wait = "empty"
	WaitQuiet      Wait = "quiet_wait"
	WaitAskedOnce  Wait = "asked_once"
	WaitGoalCap    Wait = "goal_cap"
	WaitBadPhrase  Wait = "bad_phrase"
	WaitClockWrong Wait = "clock"
)

func NormalPhrase(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if !utf8.ValidString(p) {
		return "", false
	}
	n := 0
	for _, r := range p {
		if r == '\n' || r == '\r' || unicode.IsControl(r) {
			return "", false
		}
		n++
	}
	if n < MinPhraseChars || n > MaxPhraseChars {
		return "", false
	}
	return p, true
}

func lineIsPhrase(line, phrase string) bool {
	line = strings.TrimSpace(line)
	if strings.EqualFold(line, phrase) {
		return true
	}
	if strings.HasSuffix(line, ".") || strings.HasSuffix(line, "!") {
		return strings.EqualFold(line[:len(line)-1], phrase)
	}
	return false
}

func SplitGoal(text, phrase string) (goal string, hasPhrase bool) {
	phrase, ok := NormalPhrase(phrase)
	if !ok {
		return text, false
	}
	end := len(text)
	for end > 0 {
		start := strings.LastIndexByte(text[:end], '\n') + 1
		line := text[start:end]
		if strings.TrimSpace(line) == "" {
			if start == 0 {
				return text, false
			}
			end = start - 1
			continue
		}
		if !lineIsPhrase(line, phrase) {
			return text, false
		}
		return strings.TrimRightFunc(text[:start], unicode.IsSpace), true
	}
	return text, false
}

type Seen struct {
	Text                 string
	Phrase               string
	UnchangedSince       time.Time
	Now                  time.Time
	ReviewsWithPhrase    int
	ReviewsWithoutPhrase int
}

type Ready struct {
	Readiness Readiness
	Wait      Wait
	Goal      string
}

func Decide(s Seen) Ready {
	if _, ok := NormalPhrase(s.Phrase); !ok {
		return Ready{Readiness: NotReady, Wait: WaitBadPhrase}
	}
	goal, has := SplitGoal(s.Text, s.Phrase)
	if strings.TrimSpace(goal) == "" {
		return Ready{Readiness: NotReady, Wait: WaitEmpty}
	}
	if has {
		if s.ReviewsWithPhrase >= ReviewsPerGoalWithPhrase {
			return Ready{Readiness: NotReady, Wait: WaitGoalCap}
		}
		return Ready{Readiness: ReadyPhrase, Goal: goal}
	}
	if s.ReviewsWithoutPhrase >= ReviewsPerGoalWithoutPhrase {
		return Ready{Readiness: NotReady, Wait: WaitAskedOnce}
	}
	if s.UnchangedSince.IsZero() || s.Now.IsZero() || s.Now.Before(s.UnchangedSince) {
		return Ready{Readiness: NotReady, Wait: WaitClockWrong}
	}
	if s.Now.Sub(s.UnchangedSince) < QuietWait {
		return Ready{Readiness: NotReady, Wait: WaitQuiet}
	}
	return Ready{Readiness: ReadyQuiet, Goal: goal}
}
