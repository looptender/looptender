package notes

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

const StandInKind = "stand-in-file"

var ErrStepNotFound = errors.New("the step's line was not found exactly once in the note")

type StandIn struct{}

func (StandIn) Read(_ context.Context, note Ref) (string, error) {
	f, err := os.Open(note.ID)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxNoteBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > MaxNoteBytes {
		return "", ErrNoteTooLarge
	}
	return string(raw), nil
}

func (StandIn) Tick(_ context.Context, note Ref, step Step) error {
	raw, err := os.ReadFile(note.ID)
	if err != nil {
		return err
	}
	lines := strings.Split(string(raw), "\n")
	found := -1
	for i, line := range lines {
		if i == 0 || stepText(line) != step.Text {
			continue
		}
		if found >= 0 {
			return ErrStepNotFound
		}
		found = i
	}
	if found < 0 {
		return ErrStepNotFound
	}
	lines[found] = "☑ " + step.Text
	return os.WriteFile(note.ID, []byte(strings.Join(lines, "\n")), 0o600)
}

func (StandIn) Line(_ context.Context, note Ref, text string) error {
	f, err := os.OpenFile(note.ID, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("\n" + text + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
