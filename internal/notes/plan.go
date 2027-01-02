package notes

import (
	"strconv"
	"time"
)

const MaxLines = 20

type StatusKind string

const (
	StatusWorking     StatusKind = "working"
	StatusLimit       StatusKind = "limit"
	StatusNeedsPerson StatusKind = "needs_person"
	StatusPaused      StatusKind = "paused"
	StatusStopped     StatusKind = "stopped"
	StatusDone        StatusKind = "done"
)

type Status struct {
	Kind     StatusKind
	ResetsAt time.Time
}

type WriteKind string

const (
	WriteTick WriteKind = "tick"
	WriteLine WriteKind = "line"
)

type Write struct {
	Kind WriteKind
	Step Step
	Key  string
	Text string
}

func statusLine(link Link, status Status, loc *time.Location) (key, text string) {
	switch status.Kind {
	case StatusLimit:
		if status.ResetsAt.IsZero() {
			return "limit", "Looptender: paused at a usage limit. It continues by itself when the limit resets."
		}
		return "limit:" + strconv.FormatInt(status.ResetsAt.Unix(), 10), "Looptender: paused at a usage limit. It continues by itself at " + status.ResetsAt.In(loc).Format("15:04 on 2 Jan") + "."
	case StatusNeedsPerson:
		return "needs_person", "Looptender: waiting for you. Open Looptender to answer."
	case StatusPaused:
		return "paused", "Looptender: paused by you."
	case StatusStopped:
		return "stopped", "Looptender: stopped."
	case StatusDone:
		return "done", "Looptender: finished."
	case StatusWorking:
		if link.LastLine != "" && link.LastLine != "working" {
			return "working", "Looptender: working again."
		}
	}
	return "", ""
}

func Plan(link Link, done []int, status Status, loc *time.Location) []Write {
	var writes []Write
	for _, step := range link.Steps {
		if link.ticked(step.Number) {
			continue
		}
		for _, number := range done {
			if number == step.Number {
				writes = append(writes, Write{Kind: WriteTick, Step: step})
				break
			}
		}
	}
	key, text := statusLine(link, status, loc)
	if key != "" && key != link.LastLine && link.LineCount < MaxLines {
		writes = append(writes, Write{Kind: WriteLine, Key: key, Text: text})
	}
	return writes
}
