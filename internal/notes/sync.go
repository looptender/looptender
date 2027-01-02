package notes

import (
	"context"
	"errors"
	"time"
)

var ErrNoLink = errors.New("this loop was not started from a note")

type Source interface {
	Read(ctx context.Context, note Ref) (string, error)
}

type Writer interface {
	Tick(ctx context.Context, note Ref, step Step) error
	Line(ctx context.Context, note Ref, text string) error
}

type Result struct {
	Ticked []int
	Line   string
}

func Sync(ctx context.Context, stateDir, projectDir string, writer Writer, status Status, loc *time.Location) (Result, error) {
	var result Result
	link, err := LoadLink(stateDir)
	if err != nil {
		return result, err
	}
	if link == nil {
		return result, ErrNoLink
	}
	done, err := ReadProgress(projectDir, len(link.Steps))
	if err != nil {
		return result, err
	}
	for _, write := range Plan(*link, done, status, loc) {
		switch write.Kind {
		case WriteTick:
			if err := writer.Tick(ctx, link.Note, write.Step); err != nil {
				return result, err
			}
			link.Ticked = append(link.Ticked, write.Step.Number)
			if err := saveLink(stateDir, *link); err != nil {
				return result, err
			}
			result.Ticked = append(result.Ticked, write.Step.Number)
		case WriteLine:
			link.LastLine = write.Key
			link.LineCount++
			if err := saveLink(stateDir, *link); err != nil {
				return result, err
			}
			if err := writer.Line(ctx, link.Note, write.Text); err != nil {
				return result, err
			}
			result.Line = write.Key
		}
	}
	return result, nil
}
