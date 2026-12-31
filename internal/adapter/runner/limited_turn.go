package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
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
			if key = strings.ToLower(strings.TrimSpace(key)); key != "" {
				keys = append(keys, key)
			}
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

func claudeLimitEvent(line []byte) bool {
	var ev struct {
		ClaudeResult
		APIErrorType string `json:"api_error_type"`
		Error        string `json:"error"`
		Message      struct {
			StopReason string `json:"stop_reason"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return false
	}
	if ev.APIErrorStatus != nil && !onlyLimitCauses(fmt.Sprint(ev.APIErrorStatus)) {
		return false
	}
	if ev.TerminalReason != "api_error" && !onlyLimitCauses(ev.TerminalReason) {
		return false
	}
	for _, stop := range []string{ev.StopReason, ev.Message.StopReason} {
		if stop != "stop_sequence" && !onlyLimitCauses(stop) {
			return false
		}
	}
	if !onlyLimitCauses(ev.Error, ev.APIError, ev.APIErrorType) {
		return false
	}
	if ev.Type == "assistant" {
		return true
	}
	return ev.IsError && ev.Class() == decide.ErrRateLimit && (ev.Subtype == "error_during_execution" || ev.Subtype == "success" || onlyLimitCauses(ev.Subtype))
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
			case "result", "assistant":
				if !claudeLimitEvent(line) || event.Type == "result" && event.Session != session {
					return nil, false
				}
				terminal = event.Type == "result"
			case "rate_limit_event":
				windows, ok := rejectedClaudeWindows(line)
				if !ok {
					return nil, false
				}
				keys = append(keys, windows...)
			case "system", "user", "stream_event":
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

func claudeMoveScope(obs *decide.Observation, st Status, session string) {
	keys, ok := LimitedTurnWindows(st, "claude", session)
	if ok {
		sort.Strings(keys)
		for _, key := range keys {
			window := decide.CleanLimitWindow(key, "", "")
			if !window.Known() {
				continue
			}
			if window.AllModels() {
				obs.LimitWindow = window
				obs.MoveWindows = nil
				break
			}
			if len(obs.MoveWindows) == 0 || obs.MoveWindows[len(obs.MoveWindows)-1] != key {
				obs.MoveWindows = append(obs.MoveWindows, key)
			}
			if !obs.LimitWindow.Known() || window.Model() != "" || strings.HasPrefix(window.Key, "seven_day_") {
				obs.LimitWindow = window
			}
		}
	}
	obs.MoveLoginBlocked = !obs.LimitWindow.Known()
}

func codexMoveScope(obs *decide.Observation, limits Limits, err error) {
	if err != nil {
		obs.MoveLoginBlocked = obs.ErrorClass == decide.ErrRateLimit
		return
	}
	if !limits.Blocked {
		return
	}
	obs.MoveLoginBlocked = true
	for _, window := range limits.Windows {
		if window.UsedPercent >= 100 {
			obs.LimitWindow = decide.CleanLimitWindow(window.Name, "", "")
			if obs.LimitWindow.AllModels() {
				return
			}
		}
	}
}
