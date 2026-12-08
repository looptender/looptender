package worklog

import (
	"bytes"
	"strings"
	"time"
)

type FallbackAdapter struct {
	provider string
}

func NewFallbackAdapter(provider string) FallbackAdapter {
	p := strings.TrimSpace(provider)
	if p == "" {
		p = "unknown"
	}
	return FallbackAdapter{provider: p}
}

func (f FallbackAdapter) Name() string     { return "raw-fallback" }
func (f FallbackAdapter) Provider() string { return f.provider }

func (f FallbackAdapter) DecodeLine(line []byte, now time.Time) ([]Event, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil, nil
	}
	if len(line) > MaxLineBytes {
		return []Event{rawFallbackEvent(f.provider, "line_too_large", line[:MaxRawBytes], now)}, nil
	}
	return []Event{rawFallbackEvent(f.provider, "unsupported_provider", line, now)}, nil
}
