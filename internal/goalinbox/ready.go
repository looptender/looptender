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

type GoalKey struct {
	Source   string
	Identity string
}

func (k GoalKey) Valid() bool {
	return strings.TrimSpace(k.Source) != "" && strings.TrimSpace(k.Identity) != ""
}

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
	WaitStarted    Wait = "already_started"
	WaitUnknown    Wait = "last_start_unknown"
	WaitFailed     Wait = "last_start_failed"
	WaitUnfinished Wait = "offer_open"
	WaitBadRecord  Wait = "bad_record"
)

func unseen(r rune) bool {
	switch {
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF:
		return true
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0:
		return true
	}
	return false
}

func hidden(r rune) bool {
	return r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r >= 0xE0000 && r <= 0xE007F || unseen(r)
}

func Clean(text string) (clean string, removed int) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == 0x2028 || r == 0x2029:
			b.WriteByte('\n')
		case hidden(r):
			removed++
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), removed
}

func trimGoal(text string) string {
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	for {
		i := strings.IndexByte(text, '\n')
		if i < 0 || strings.TrimSpace(text[:i]) != "" {
			break
		}
		text = text[i+1:]
	}
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

func oneSpaced(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func NormalPhrase(p string) (string, bool) {
	if !utf8.ValidString(p) {
		return "", false
	}
	for _, r := range p {
		if hidden(r) || r == 0x2028 || r == 0x2029 {
			return "", false
		}
	}
	p = oneSpaced(p)
	n := utf8.RuneCountInString(p)
	if n < MinPhraseChars || n > MaxPhraseChars {
		return "", false
	}
	return p, true
}

func lineIsPhrase(line, phrase string) bool {
	line = oneSpaced(line)
	if strings.EqualFold(line, phrase) {
		return true
	}
	if strings.HasSuffix(line, ".") || strings.HasSuffix(line, "!") {
		return strings.EqualFold(line[:len(line)-1], phrase)
	}
	return false
}

func SplitGoal(text, phrase string) (goal string, hasPhrase bool) {
	text, _ = Clean(text)
	phrase, ok := NormalPhrase(phrase)
	if !ok {
		return trimGoal(text), false
	}
	end := len(text)
	for end > 0 {
		start := strings.LastIndexByte(text[:end], '\n') + 1
		line := text[start:end]
		if strings.TrimSpace(line) == "" {
			if start == 0 {
				break
			}
			end = start - 1
			continue
		}
		if !lineIsPhrase(line, phrase) {
			break
		}
		return trimGoal(text[:start]), true
	}
	return trimGoal(text), false
}

type Seen struct {
	Text                 string
	Phrase               string
	UnchangedSince       time.Time
	Now                  time.Time
	ReviewsWithPhrase    int
	ReviewsWithoutPhrase int
	LastEnd              State
	ChangedSinceLast     bool
}

type Ready struct {
	Readiness      Readiness
	Wait           Wait
	Goal           string
	Removed        int
	NeedsPerson    bool
	EarlierUnknown bool
	Held           bool
}

func Decide(s Seen) Ready {
	if _, ok := NormalPhrase(s.Phrase); !ok {
		return Ready{Readiness: NotReady, Wait: WaitBadPhrase}
	}
	needsPerson, earlierUnknown := false, false
	switch s.LastEnd {
	case "", Declined, Expired, Void:
	case Started:
		return Ready{Readiness: NotReady, Wait: WaitStarted}
	case Unknown:
		if !s.ChangedSinceLast {
			return Ready{Readiness: NotReady, Wait: WaitUnknown, Held: true}
		}
		needsPerson, earlierUnknown = true, true
	case Failed:
		if !s.ChangedSinceLast {
			return Ready{Readiness: NotReady, Wait: WaitFailed}
		}
		needsPerson = true
	case Offered, Reviewing, Confirmed:
		return Ready{Readiness: NotReady, Wait: WaitUnfinished}
	default:
		return Ready{Readiness: NotReady, Wait: WaitBadRecord}
	}
	_, removed := Clean(s.Text)
	goal, has := SplitGoal(s.Text, s.Phrase)
	if goal == "" {
		return Ready{Readiness: NotReady, Wait: WaitEmpty}
	}
	if has {
		if s.ReviewsWithPhrase >= ReviewsPerGoalWithPhrase {
			return Ready{Readiness: NotReady, Wait: WaitGoalCap}
		}
		return Ready{Readiness: ReadyPhrase, Goal: goal, Removed: removed, NeedsPerson: needsPerson, EarlierUnknown: earlierUnknown}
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
	return Ready{Readiness: ReadyQuiet, Goal: goal, Removed: removed, NeedsPerson: needsPerson, EarlierUnknown: earlierUnknown}
}
