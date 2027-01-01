package sessionpipe

import (
	"github.com/looptender/looptender/internal/config"
)

type answerer int

const (
	answererUnknown answerer = iota
	answeredByNamed
	answeredByAnother
)

func answeredBy(harness, id string, head []byte) answerer {
	ref, ok := answerSession(head)
	if !ok {
		return answererUnknown
	}
	gotHarness, gotID, valid := config.SplitSessionpipeRef(ref)
	if !valid {
		return answererUnknown
	}
	if gotHarness == harness && gotID == id {
		return answeredByNamed
	}
	return answeredByAnother
}

func answerSession(head []byte) (string, bool) {
	i := skipSpace(head, 0)
	if i >= len(head) || head[i] != '{' {
		return "", false
	}
	i++
	for {
		i = skipSpace(head, i)
		key, next, ok := plainString(head, i)
		if !ok {
			return "", false
		}
		i = skipSpace(head, next)
		if i >= len(head) || head[i] != ':' {
			return "", false
		}
		i = skipSpace(head, i+1)
		if key == "session" {
			value, _, ok := plainString(head, i)
			return value, ok
		}
		if i, ok = skipScalar(head, i); !ok {
			return "", false
		}
		i = skipSpace(head, i)
		if i >= len(head) || head[i] != ',' {
			return "", false
		}
		i++
	}
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func plainString(b []byte, i int) (string, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	start := i + 1
	for j := start; j < len(b); j++ {
		switch {
		case b[j] == '"':
			return string(b[start:j]), j + 1, true
		case b[j] == '\\' || b[j] < 0x20:
			return "", i, false
		}
	}
	return "", i, false
}

func skipScalar(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	if b[i] == '"' {
		for j := i + 1; j < len(b); j++ {
			switch b[j] {
			case '\\':
				j++
			case '"':
				return j + 1, true
			}
		}
		return i, false
	}
	if b[i] == '{' || b[i] == '[' {
		return i, false
	}
	j := i
	for j < len(b) && b[j] != ',' && b[j] != '}' && b[j] != ' ' && b[j] != '\t' && b[j] != '\n' && b[j] != '\r' {
		j++
	}
	if j == i || j >= len(b) {
		return i, false
	}
	return j, true
}
