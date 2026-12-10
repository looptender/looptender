package worklog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type ACPAdapter struct{}

func (ACPAdapter) Name() string     { return "acp" }
func (ACPAdapter) Provider() string { return "acp" }

func (a ACPAdapter) DecodeLine(line []byte, now time.Time) ([]Event, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil, nil
	}
	if len(line) > MaxLineBytes {
		return []Event{rawFallbackEvent(a.Provider(), "frame_too_large", line[:MaxRawBytes], now)}, nil
	}
	var frame struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &frame); err != nil || frame.JSONRPC != "2.0" {
		return []Event{rawFallbackEvent(a.Provider(), "invalid_jsonrpc", line, now)}, nil
	}
	if frame.Error != nil {
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   a.Provider(),
			Kind:       KindTurnEnded,
			IsError:    true,
			StopReason: "error",
			Reason:     fmt.Sprintf("rpc error %d: %s", frame.Error.Code, frame.Error.Message),
		}, now)}, nil
	}
	if frame.Method == "" && len(frame.Result) > 0 {
		var res struct {
			SessionID  string `json:"sessionId"`
			StopReason string `json:"stopReason"`
		}
		if json.Unmarshal(frame.Result, &res) == nil {
			if res.StopReason != "" {
				return []Event{sanitizeEvent(Event{
					At:         now,
					Provider:   a.Provider(),
					Kind:       KindTurnEnded,
					TurnID:     res.SessionID,
					StopReason: res.StopReason,
					IsError:    res.StopReason != "end_turn",
				}, now)}, nil
			}
			if res.SessionID != "" {
				return []Event{sanitizeEvent(Event{
					At:       now,
					Provider: a.Provider(),
					Kind:     KindTurnStarted,
					TurnID:   res.SessionID,
				}, now)}, nil
			}
		}
		return nil, nil
	}
	switch frame.Method {
	case "session/prompt":
		return a.decodePrompt(frame.Params, line, now), nil
	case "session/update":
		return a.decodeUpdate(frame.Params, line, now), nil
	case "session/request_permission":
		return a.decodePermission(frame.ID, frame.Params, line, now), nil
	case "initialize", "session/new", "session/resume", "session/cancel":
		return nil, nil
	default:
		return []Event{rawFallbackEvent(a.Provider(), "unknown_acp_method", line, now)}, nil
	}
}

func (a ACPAdapter) decodePrompt(rawParams, line []byte, now time.Time) []Event {
	var p struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if json.Unmarshal(rawParams, &p) != nil {
		return []Event{rawFallbackEvent(a.Provider(), "invalid_prompt_params", line, now)}
	}
	var parts []string
	for _, blk := range p.Prompt {
		if blk.Type == "text" && blk.Text != "" {
			parts = append(parts, blk.Text)
		}
	}
	evs := []Event{sanitizeEvent(Event{
		At:       now,
		Provider: a.Provider(),
		TurnID:   p.SessionID,
		Kind:     KindTurnStarted,
	}, now)}
	if text := strings.Join(parts, "\n"); text != "" {
		evs = append(evs, sanitizeEvent(Event{
			At:       now,
			Provider: a.Provider(),
			TurnID:   p.SessionID,
			Kind:     KindUserMessage,
			Text:     text,
		}, now))
	}
	return evs
}

func (a ACPAdapter) decodeUpdate(rawParams, line []byte, now time.Time) []Event {
	var p struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if json.Unmarshal(rawParams, &p) != nil || len(p.Update) == 0 {
		return []Event{rawFallbackEvent(a.Provider(), "invalid_session_update", line, now)}
	}
	var head struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	if json.Unmarshal(p.Update, &head) != nil || head.SessionUpdate == "" {
		return []Event{rawFallbackEvent(a.Provider(), "missing_session_update_kind", line, now)}
	}
	switch head.SessionUpdate {
	case "agent_message_chunk":
		text := acpExtractContentText(p.Update)
		if text == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: a.Provider(),
			TurnID:   p.SessionID,
			Kind:     KindAssistantDelta,
			Text:     text,
		}, now)}
	case "user_message_chunk":
		text := acpExtractContentText(p.Update)
		if text == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: a.Provider(),
			TurnID:   p.SessionID,
			Kind:     KindUserMessage,
			Text:     text,
		}, now)}
	case "tool_call", "tool_call_update":
		var tc struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			Status     string          `json:"status"`
			RawInput   json.RawMessage `json:"rawInput"`
			RawOutput  json.RawMessage `json:"rawOutput"`
			Locations  []struct {
				Path string `json:"path"`
			} `json:"locations"`
		}
		if json.Unmarshal(p.Update, &tc) != nil {
			return []Event{rawFallbackEvent(a.Provider(), "invalid_tool_call", line, now)}
		}
		name := tc.Title
		if name == "" {
			name = tc.Kind
		}
		if name == "" {
			name = "tool"
		}
		summary := acpToolSummary(name, tc.Kind, tc.Status, tc.Locations)
		kind := KindToolCall
		payload := string(tc.RawInput)
		isErr := false
		if head.SessionUpdate == "tool_call_update" && (tc.Status == "completed" || tc.Status == "failed") {
			kind = KindToolResult
			isErr = tc.Status == "failed"
			if len(tc.RawOutput) > 0 {
				payload = string(tc.RawOutput)
			}
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   a.Provider(),
			TurnID:     p.SessionID,
			Kind:       kind,
			ToolCallID: tc.ToolCallID,
			ToolName:   name,
			ToolKind:   tc.Kind,
			Status:     tc.Status,
			Summary:    summary,
			Payload:    payload,
			IsError:    isErr,
		}, now)}
	case "agent_thought_chunk", "plan", "available_commands_update", "current_mode_update", "config_option_update", "session_info_update", "usage_update":
		return nil
	default:
		return []Event{rawFallbackEvent(a.Provider(), "unknown_acp_session_update", line, now)}
	}
}

func (a ACPAdapter) decodePermission(rawID, rawParams, line []byte, now time.Time) []Event {
	reqID := acpDecodeID(rawID)
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if reqID == "" || json.Unmarshal(rawParams, &p) != nil || p.ToolCall.ToolCallID == "" {
		return []Event{rawFallbackEvent(a.Provider(), "invalid_permission_request", line, now)}
	}
	opts := make([]PermissionOption, 0, len(p.Options))
	for _, o := range p.Options {
		opts = append(opts, PermissionOption{ID: o.OptionID, Name: o.Name, Kind: o.Kind})
	}
	name := p.ToolCall.Title
	if name == "" {
		name = p.ToolCall.Kind
	}
	if name == "" {
		name = "permission"
	}
	summary := name
	if p.ToolCall.Kind != "" && !strings.EqualFold(name, p.ToolCall.Kind) {
		summary = p.ToolCall.Kind + ": " + name
	}
	return []Event{sanitizeEvent(Event{
		At:         now,
		Provider:   a.Provider(),
		TurnID:     p.SessionID,
		Kind:       KindPermissionRequested,
		RequestID:  reqID,
		ToolCallID: p.ToolCall.ToolCallID,
		ToolName:   name,
		ToolKind:   p.ToolCall.Kind,
		Summary:    summary,
		Payload:    string(p.ToolCall.RawInput),
		Risk:       acpToolRisk(p.ToolCall.Kind),
		Options:    opts,
	}, now)}
}

func acpToolRisk(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "read", "search", "think":
		return RiskStandard
	default:
		return RiskElevated
	}
}

func acpToolSummary(name, kind, status string, locations []struct {
	Path string `json:"path"`
}) string {
	var parts []string
	if kind != "" && !strings.EqualFold(name, kind) {
		parts = append(parts, kind+": "+name)
	} else {
		parts = append(parts, name)
	}
	if len(locations) > 0 && locations[0].Path != "" {
		parts = append(parts, locations[0].Path)
	}
	if status != "" {
		parts = append(parts, "("+status+")")
	}
	return SingleLineSummary(strings.Join(parts, " "))
}

func acpExtractContentText(raw json.RawMessage) string {
	var u struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &u) != nil || len(u.Content) == 0 {
		return ""
	}
	var single struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(u.Content, &single) == nil && single.Text != "" {
		return single.Text
	}
	var list []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(u.Content, &list) == nil {
		var parts []string
		for _, item := range list {
			if item.Text != "" {
				parts = append(parts, item.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func acpDecodeID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return ""
}
