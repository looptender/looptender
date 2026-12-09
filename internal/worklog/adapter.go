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
	case "codex", "codex-cli", "openai-codex":
		return CodexAdapter{}
	case "cursor", "cursor-cli", "cursor-agent", "grok", "grok-build", "grok_build", "grokbuild":
		return GrokBuildAdapter{}
	default:
		return NewFallbackAdapter(provider)
	}
}

func Registered() []EventAdapter {
	return []EventAdapter{
		ACPAdapter{},
		ClaudeAdapter{},
		CodexAdapter{},
		GrokBuildAdapter{},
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
	br := bufio.NewReaderSize(r, 4096)
	var out []Event
	var buf []byte
	for {
		buf = buf[:0]
		tooLarge := false
		var readErr error
		for {
			frag, err := br.ReadSlice('\n')
			if !tooLarge {
				if len(buf)+len(frag) > MaxLineBytes {
					if len(buf) > MaxRawBytes {
						buf = buf[:MaxRawBytes]
					}
					need := MaxRawBytes - len(buf)
					if need > 0 {
						if need > len(frag) {
							need = len(frag)
						}
						buf = append(buf, frag[:need]...)
					}
					tooLarge = true
				} else {
					buf = append(buf, frag...)
				}
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			readErr = err
			break
		}
		line := bytes.TrimSpace(buf)
		if tooLarge {
			out = append(out, rawFallbackEvent(adapter.Provider(), "line_too_large", line, now()))
		} else if len(line) > 0 {
			evs, err := adapter.DecodeLine(line, now())
			if err != nil {
				out = append(out, rawFallbackEvent(adapter.Provider(), "decode_error", line, now()))
			} else {
				out = append(out, evs...)
			}
		}
		if readErr == io.EOF {
			return out, nil
		}
		if readErr != nil {
			return out, readErr
		}
	}
}
