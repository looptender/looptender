package goalinbox

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	WholeGoalChars = 1500
	FirstLines     = 12
)

type GoalView struct {
	Whole          bool
	Shown          string
	ShownLines     int
	Lines          int
	Chars          int
	ControlRemoved int
}

func View(goal string, removed int) GoalView {
	text, more := Clean(goal)
	if more > removed {
		removed = more
	}
	text = trimGoal(text)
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

const EarlierUnknownNotice = "An earlier start of this goal ended with an unknown outcome and may still be running. Check that loop before you answer yes."

type ReviewFacts struct {
	Source         string
	Device         string
	Project        string
	Route          string
	Preset         string
	Limits         string
	Goal           string
	EarlierUnknown bool
}

func ReviewDigest(f ReviewFacts) string {
	h := sha256.New()
	for _, part := range []string{f.Source, f.Device, f.Project, f.Route, f.Preset, f.Limits, f.Goal, strconv.FormatBool(f.EarlierUnknown)} {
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
