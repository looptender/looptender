package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func rejectedClaudeWindows(line []byte) ([]string, bool) {
	var ev struct {
		Info struct {
			Key     string `json:"rateLimitType"`
			Status  string `json:"status"`
			Windows map[string]struct {
				Status string `json:"status"`
			} `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return nil, false
	}
	var keys []string
	add := func(key, status string) {
		if strings.EqualFold(strings.TrimSpace(status), "rejected") {
			keys = append(keys, strings.ToLower(strings.TrimSpace(key)))
		}
	}
	add(ev.Info.Key, ev.Info.Status)
	for name, w := range ev.Info.Windows {
		add(name, w.Status)
	}
	return keys, true
}

func onlyLimitCauses(codes ...string) bool {
	for _, code := range codes {
		if code != "" && adapter.ClassifyCode(code) != decide.ErrRateLimit {
			return false
		}
	}
	return true
}

func codexLimitFailure(line []byte) bool {
	var e struct {
		Code   string
		Status *int
		Error  *struct {
			Code, Type string
			Status     *int
		}
	}
	if json.Unmarshal(line, &e) != nil || !onlyLimitCauses(e.Code) || e.Status != nil && *e.Status != 429 {
		return false
	}
	if e.Error != nil && (!onlyLimitCauses(e.Error.Code, e.Error.Type) || e.Error.Status != nil && *e.Error.Status != 429) {
		return false
	}
	return ParseCodexEvents(line).Class == decide.ErrRateLimit
}

func claudeLimitFailure(r ClaudeResult) bool {
	if r.APIErrorStatus != nil && !onlyLimitCauses(fmt.Sprint(r.APIErrorStatus)) {
		return false
	}
	if r.Subtype != "error_during_execution" && !onlyLimitCauses(r.Subtype) {
		return false
	}
	return r.IsError && r.Class() == decide.ErrRateLimit && onlyLimitCauses(r.APIError, r.TerminalReason, r.StopReason)
}

func LimitedTurnWindows(st Status, agent, session string) ([]string, bool) {
	if session == "" || st.Phase != Finished || st.Incomplete || st.Record.Abandoned || !st.ExitCodeKnown || st.Record.StartedAt.IsZero() {
		return nil, false
	}
	var keys []string
	seen, started, terminal := false, false, false
	for _, line := range bytes.Split(st.Stdout, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Type    string          `json:"type"`
			Session string          `json:"session_id"`
			Thread  string          `json:"thread_id"`
			Error   json.RawMessage `json:"error"`
		}
		if terminal || json.Unmarshal(line, &event) != nil || event.Type == "" || event.Session != "" && event.Session != session || event.Thread != "" && event.Thread != session {
			return nil, false
		}
		switch agent {
		case "claude":
			switch event.Type {
			case "result":
				var result ClaudeResult
				if json.Unmarshal(line, &result) != nil || result.SessionID != session || !claudeLimitFailure(result) || len(event.Error) > 0 && string(event.Error) != "null" {
					return nil, false
				}
				terminal = true
			case "rate_limit_event":
				windows, ok := rejectedClaudeWindows(line)
				if !ok {
					return nil, false
				}
				keys = append(keys, windows...)
			case "system", "user", "assistant", "stream_event":
				if len(event.Error) > 0 && string(event.Error) != "null" {
					return nil, false
				}
			default:
				return nil, false
			}
		case "codex":
			switch event.Type {
			case "thread.started":
				if seen || event.Thread != session {
					return nil, false
				}
				seen = true
			case "turn.started":
				if !seen || started {
					return nil, false
				}
				started = true
			case "turn.failed", "error":
				if !seen || !codexLimitFailure(line) {
					return nil, false
				}
				terminal = event.Type == "turn.failed"
			case "item.started", "item.updated", "item.completed":
				if !seen || !started {
					return nil, false
				}
			default:
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return keys, terminal
}
