package cortexindex

import (
	"bytes"
	"fmt"
	"strings"
)

const (
	ClaudeCodeIndexBytes = 25000
	ClaudeCodeIndexLines = 200
	SizeClosePercent     = 90
	SizeLimitSource      = "claude_code"

	SizeOK    = "ok"
	SizeClose = "close"
	SizeOver  = "over"

	SizeAdvice = "Shorten lines, merge entries, or leave a note out of the index: removing a line never removes the note."
)

type Size struct {
	Bytes         int    `json:"bytes"`
	Lines         int    `json:"lines"`
	LimitBytes    int    `json:"limitBytes"`
	LimitLines    int    `json:"limitLines"`
	LimitSource   string `json:"limitSource"`
	State         string `json:"state"`
	FirstLinePast int    `json:"firstLinePast"`
	LinesPast     int    `json:"linesPast"`
	EntriesPast   int    `json:"entriesPast"`
}

func MeasureSize(index []byte) Size {
	s, _ := measure(index)
	return s
}

func measure(index []byte) (Size, []Line) {
	s := Size{Bytes: len(index), LimitBytes: ClaudeCodeIndexBytes, LimitLines: ClaudeCodeIndexLines, LimitSource: SizeLimitSource, State: SizeOK}
	var past []Line
	end := 0
	for raw := range bytes.Lines(index) {
		s.Lines++
		end += len(raw)
		if s.Lines <= s.LimitLines && end <= s.LimitBytes {
			continue
		}
		if s.FirstLinePast == 0 {
			s.FirstLinePast = s.Lines
		}
		s.LinesPast++
		if text := strings.TrimSpace(string(raw)); text != "" {
			past = append(past, Line{Number: s.Lines, Text: text})
		}
	}
	s.EntriesPast = len(past)
	switch {
	case s.LinesPast > 0:
		s.State = SizeOver
	case s.Bytes*100 >= s.LimitBytes*SizeClosePercent || s.Lines*100 >= s.LimitLines*SizeClosePercent:
		s.State = SizeClose
	}
	return s, past
}

func (s Size) Notice() string {
	limit := fmt.Sprintf("Claude Code's load limit for %s (%d lines or %d bytes, whichever comes first)", IndexName, s.LimitLines, s.LimitBytes)
	now := fmt.Sprintf("it has %d lines and %d bytes", s.Lines, s.Bytes)
	switch s.State {
	case SizeOver:
		return fmt.Sprintf("the index is over %s: %s. Past the limit, and not loaded at session start: %d lines (%d entries), from line %d. %s", limit, now, s.LinesPast, s.EntriesPast, s.FirstLinePast, SizeAdvice)
	case SizeClose:
		return fmt.Sprintf("the index is close to %s: %s. %s", limit, now, SizeAdvice)
	}
	return ""
}

func sizeFinding(s Size, past []Line) Finding {
	return Finding{Kind: FindingIndexOverLimit, Action: ActionShortenIndex, Target: IndexName, Lines: past,
		Evidence: []string{fmt.Sprintf("%s has %d lines and %d bytes; Claude Code loads the first %d lines or %d bytes, whichever comes first", IndexName, s.Lines, s.Bytes, s.LimitLines, s.LimitBytes)},
		Reason:   SizeAdvice}
}
