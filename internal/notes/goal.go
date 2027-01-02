package notes

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const (
	MaxNoteBytes = 64 << 10
	MaxSteps     = 40
	MaxLineRunes = 300
)

var (
	ErrNoTitle       = errors.New("the note has no title line")
	ErrNoSteps       = errors.New("the note has no steps under its title")
	ErrTooManySteps  = fmt.Errorf("the note has more than %d steps", MaxSteps)
	ErrLineTooLong   = fmt.Errorf("a line in the note is longer than %d characters", MaxLineRunes)
	ErrNoteTooLarge  = fmt.Errorf("the note is larger than %d bytes", MaxNoteBytes)
	ErrDuplicateStep = errors.New("two steps in the note have the same text")
)

type Step struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

type Goal struct {
	Title string
	Steps []Step
}

var stepMarkers = []string{"- [ ]", "- [x]", "- [X]", "☐", "☑", "◦", "•", "–", "-", "*"}

func stepText(line string) string {
	s := strings.TrimSpace(line)
	for _, marker := range stepMarkers {
		if rest, ok := strings.CutPrefix(s, marker); ok {
			return strings.TrimSpace(rest)
		}
	}
	digits := 0
	for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits < len(s) && (s[digits] == '.' || s[digits] == ')') {
		return strings.TrimSpace(s[digits+1:])
	}
	return s
}

func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u00ad' || r == '\ufffc' {
			return -1
		}
		return r
	}, s)
}

func ParseGoal(text string) (Goal, error) {
	if len(text) > MaxNoteBytes {
		return Goal{}, ErrNoteTooLarge
	}
	var goal Goal
	seen := map[string]bool{}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(printable(raw))
		if line == "" {
			continue
		}
		if len([]rune(line)) > MaxLineRunes {
			return Goal{}, ErrLineTooLong
		}
		if goal.Title == "" {
			goal.Title = line
			continue
		}
		step := stepText(line)
		if step == "" {
			continue
		}
		if seen[step] {
			return Goal{}, ErrDuplicateStep
		}
		seen[step] = true
		if len(goal.Steps) == MaxSteps {
			return Goal{}, ErrTooManySteps
		}
		goal.Steps = append(goal.Steps, Step{Number: len(goal.Steps) + 1, Text: step})
	}
	if goal.Title == "" {
		return Goal{}, ErrNoTitle
	}
	if len(goal.Steps) == 0 {
		return Goal{}, ErrNoSteps
	}
	return goal, nil
}

func (g Goal) Brief() string {
	var b strings.Builder
	b.WriteString(g.Title)
	b.WriteString("\n\nSteps:\n")
	for _, step := range g.Steps {
		fmt.Fprintf(&b, "%d. %s\n", step.Number, step.Text)
	}
	fmt.Fprintf(&b, "\nWhen a step is finished, record its number in %s in the project folder, as JSON of this shape: {\"version\":1,\"done\":[1,2]}. Keep earlier numbers in the list.\n", ProgressFile)
	return b.String()
}
