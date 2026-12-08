package worklog

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

type ClaudeAdapter struct{}

func (ClaudeAdapter) Name() string     { return "claude-code" }
func (ClaudeAdapter) Provider() string { return "claude-code" }

func (c ClaudeAdapter) DecodeLine(line []byte, now time.Time) ([]Event, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil, nil
	}
	if len(line) > MaxLineBytes {
		return []Event{rawFallbackEvent(c.Provider(), "line_too_large", line[:MaxRawBytes], now)}, nil
	}
	var head struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(line, &head) != nil || head.Type == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_json", line, now)}, nil
	}
	switch head.Type {
	case "system":
		if head.Subtype == "init" {
			return []Event{sanitizeEvent(Event{
				At:       now,
				Provider: c.Provider(),
				TurnID:   head.SessionID,
				Kind:     KindTurnStarted,
			}, now)}, nil
		}
		return nil, nil
	case "stream_event":
		var se struct {
			Event struct {
				Type  string `json:"type"`
				Delta struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"delta"`
			} `json:"event"`
		}
		if json.Unmarshal(line, &se) != nil {
			return []Event{rawFallbackEvent(c.Provider(), "invalid_stream_event", line, now)}, nil
		}
		if se.Event.Type == "content_block_delta" && se.Event.Delta.Type == "text_delta" && se.Event.Delta.Text != "" {
			return []Event{sanitizeEvent(Event{
				At:       now,
				Provider: c.Provider(),
				TurnID:   head.SessionID,
				Kind:     KindAssistantDelta,
				Text:     se.Event.Delta.Text,
			}, now)}, nil
		}
		return nil, nil
	case "assistant":
		return c.decodeAssistant(head.SessionID, line, now), nil
	case "user":
		return c.decodeUser(head.SessionID, line, now), nil
	case "control_request":
		return c.decodeControlRequest(head.SessionID, line, now), nil
	case "result":
		var res struct {
			Subtype    string `json:"subtype"`
			IsError    bool   `json:"is_error"`
			StopReason string `json:"stop_reason"`
		}
		if json.Unmarshal(line, &res) != nil {
			return []Event{rawFallbackEvent(c.Provider(), "invalid_result", line, now)}, nil
		}
		stopReason := res.StopReason
		if stopReason == "" {
			stopReason = res.Subtype
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     head.SessionID,
			Kind:       KindTurnEnded,
			IsError:    res.IsError,
			StopReason: stopReason,
		}, now)}, nil
	case "rate_limit_event":
		return nil, nil
	default:
		return []Event{rawFallbackEvent(c.Provider(), "unknown_claude_event", line, now)}, nil
	}
}

func (c ClaudeAdapter) decodeAssistant(sessionID string, line []byte, now time.Time) []Event {
	var msg struct {
		Message struct {
			Content []struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_assistant_message", line, now)}
	}
	var out []Event
	for _, blk := range msg.Message.Content {
		switch blk.Type {
		case "text":
			if blk.Text != "" {
				out = append(out, sanitizeEvent(Event{
					At:       now,
					Provider: c.Provider(),
					TurnID:   sessionID,
					Kind:     KindAssistantMessage,
					Text:     blk.Text,
				}, now))
			}
		case "tool_use":
			out = append(out, sanitizeEvent(Event{
				At:         now,
				Provider:   c.Provider(),
				TurnID:     sessionID,
				Kind:       KindToolCall,
				ToolCallID: blk.ID,
				ToolName:   blk.Name,
				Summary:    claudeToolSummary(blk.Name, blk.Input),
				Payload:    string(blk.Input),
			}, now))
		}
	}
	return out
}

func (c ClaudeAdapter) decodeUser(sessionID string, line []byte, now time.Time) []Event {
	var msg struct {
		Message struct {
			Content []struct {
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
				IsError   bool            `json:"is_error"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_user_message", line, now)}
	}
	var out []Event
	for _, blk := range msg.Message.Content {
		switch blk.Type {
		case "tool_result":
			text := claudeToolResultText(blk.Content)
			summary := SingleLineSummary(text)
			if summary == "" {
				if blk.IsError {
					summary = "tool failed"
				} else {
					summary = "tool completed"
				}
			}
			out = append(out, sanitizeEvent(Event{
				At:         now,
				Provider:   c.Provider(),
				TurnID:     sessionID,
				Kind:       KindToolResult,
				ToolCallID: blk.ToolUseID,
				Summary:    summary,
				Payload:    text,
				IsError:    blk.IsError,
			}, now))
		case "text":
			if blk.Text != "" {
				out = append(out, sanitizeEvent(Event{
					At:       now,
					Provider: c.Provider(),
					TurnID:   sessionID,
					Kind:     KindUserMessage,
					Text:     blk.Text,
				}, now))
			}
		}
	}
	return out
}

func (c ClaudeAdapter) decodeControlRequest(sessionID string, line []byte, now time.Time) []Event {
	var req struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype  string          `json:"subtype"`
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &req) != nil || req.RequestID == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_control_request", line, now)}
	}
	if req.Request.Subtype != "can_use_tool" {
		return []Event{rawFallbackEvent(c.Provider(), "unknown_control_request", line, now)}
	}
	return []Event{sanitizeEvent(Event{
		At:        now,
		Provider:  c.Provider(),
		TurnID:    sessionID,
		Kind:      KindPermissionRequested,
		RequestID: req.RequestID,
		ToolName:  req.Request.ToolName,
		Summary:   claudeToolSummary(req.Request.ToolName, req.Request.Input),
		Payload:   string(req.Request.Input),
		Risk:      claudeToolRisk(req.Request.ToolName),
		Options: []PermissionOption{
			{ID: "allow", Name: "Allow once", Kind: "allow_once"},
			{ID: "deny", Name: "Deny", Kind: "reject_once"},
		},
	}, now)}
}

func claudeToolRisk(toolName string) string {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "glob", "grep", "ls", "view":
		return RiskStandard
	default:
		return RiskElevated
	}
}

func claudeToolSummary(toolName string, rawInput json.RawMessage) string {
	if toolName == "" {
		toolName = "tool"
	}
	var fields map[string]any
	if json.Unmarshal(rawInput, &fields) == nil {
		for _, key := range []string{"command", "file_path", "path", "pattern", "url", "description"} {
			if v, ok := fields[key].(string); ok && strings.TrimSpace(v) != "" {
				return SingleLineSummary(toolName + ": " + v)
			}
		}
	}
	return SingleLineSummary(toolName)
}

func claudeToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &list) == nil {
		var parts []string
		for _, item := range list {
			if item.Text != "" {
				parts = append(parts, item.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}
