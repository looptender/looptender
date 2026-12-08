package worklog

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"time"
)

type EventAdapter interface {
	Name() string
	Provider() string
	DecodeLine(line []byte, now time.Time) ([]Event, error)
}

func Lookup(provider string) EventAdapter {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "acp", "antigravity", "agy":
		return ACPAdapter{}
	case "claude", "claude-code":
		return ClaudeAdapter{}
	default:
		return NewFallbackAdapter(provider)
	}
}

func Registered() []EventAdapter {
	return []EventAdapter{
		ACPAdapter{},
		ClaudeAdapter{},
		NewFallbackAdapter("unknown"),
	}
}

func rawFallbackEvent(provider, reason string, raw []byte, now time.Time) Event {
	return sanitizeEvent(Event{
		At:       now,
		Provider: provider,
		Kind:     KindRawFallback,
		Reason:   reason,
		Raw:      string(bytes.TrimSpace(raw)),
	}, now)
}

func DecodeStream(adapter EventAdapter, r io.Reader, now func() time.Time) ([]Event, error) {
	if now == nil {
		now = time.Now
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes*2)
	var out []Event
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if len(line) > MaxLineBytes {
			out = append(out, rawFallbackEvent(adapter.Provider(), "line_too_large", line[:MaxRawBytes], now()))
			continue
		}
		evs, err := adapter.DecodeLine(line, now())
		if err != nil {
			out = append(out, rawFallbackEvent(adapter.Provider(), "decode_error", line, now()))
			continue
		}
		out = append(out, evs...)
	}
	return out, sc.Err()
}
