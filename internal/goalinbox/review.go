package goalinbox

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	WholeGoalChars = 1500
	FirstLines     = 12
)

func hiddenDirection(r rune) bool {
	switch {
	case r == 0x200E, r == 0x200F, r == 0x061C:
		return true
	case r >= 0x202A && r <= 0x202E:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

func PlainText(goal string) (text string, removed int) {
	goal = strings.ReplaceAll(goal, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(goal))
	for _, r := range goal {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == utf8.RuneError, unicode.IsControl(r), hiddenDirection(r):
			removed++
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), removed
}

type GoalView struct {
	Whole          bool
	Shown          string
	ShownLines     int
	Lines          int
	Chars          int
	ControlRemoved int
}

func View(goal string) GoalView {
	text, removed := PlainText(goal)
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	v := GoalView{ControlRemoved: removed, Chars: utf8.RuneCountInString(text)}
	if text == "" {
		v.Whole = true
		return v
	}
	lines := strings.Split(text, "\n")
	v.Lines = len(lines)
	if v.Chars <= WholeGoalChars {
		v.Whole, v.Shown, v.ShownLines = true, text, v.Lines
		return v
	}
	var shown []string
	used := 0
	for _, line := range lines {
		if len(shown) == FirstLines {
			break
		}
		n := utf8.RuneCountInString(line)
		if len(shown) > 0 {
			n++
		}
		if used+n > WholeGoalChars {
			if len(shown) == 0 {
				shown = append(shown, string([]rune(line)[:WholeGoalChars]))
			}
			break
		}
		used += n
		shown = append(shown, line)
	}
	v.Shown, v.ShownLines = strings.Join(shown, "\n"), len(shown)
	return v
}

func GoalDigest(goal string) string {
	sum := sha256.Sum256([]byte(goal))
	return hex.EncodeToString(sum[:])
}

type ReviewFacts struct {
	Source  string
	Device  string
	Project string
	Route   string
	Preset  string
	Limits  string
	Goal    string
}

func ReviewDigest(f ReviewFacts) string {
	h := sha256.New()
	for _, part := range []string{f.Source, f.Device, f.Project, f.Route, f.Preset, f.Limits, f.Goal} {
		h.Write([]byte(strconv.Itoa(len(part))))
		h.Write([]byte{':'})
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func ValidID(id string) bool {
	if len(id) != 2*IDBytes {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
