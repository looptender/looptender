package worklog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type CodexAdapter struct{}

func (CodexAdapter) Name() string     { return "codex" }
func (CodexAdapter) Provider() string { return "codex" }

type codexFileChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

func (c CodexAdapter) DecodeLine(line []byte, now time.Time) ([]Event, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil, nil
	}
	if len(line) > MaxLineBytes {
		return []Event{rawFallbackEvent(c.Provider(), "line_too_large", line[:MaxRawBytes], now)}, nil
	}
	var head struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		TurnID   string `json:"turn_id"`
	}
	if json.Unmarshal(line, &head) != nil || head.Type == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_json", line, now)}, nil
	}
	turnID := head.TurnID
	if turnID == "" {
		turnID = head.ThreadID
	}
	switch head.Type {
	case "thread.started":
		return nil, nil
	case "turn.started":
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: c.Provider(),
			TurnID:   turnID,
			Kind:     KindTurnStarted,
		}, now)}, nil
	case "turn.completed":
		var res struct {
			StopReason string          `json:"stop_reason"`
			Usage      json.RawMessage `json:"usage"`
		}
		if json.Unmarshal(line, &res) != nil {
			return []Event{rawFallbackEvent(c.Provider(), "invalid_turn_completed", line, now)}, nil
		}
		stopReason := res.StopReason
		if stopReason == "" {
			stopReason = "completed"
		}
		summary := codexUsageSummary(res.Usage)
		payload := ""
		if summary != "" {
			payload = string(bytes.TrimSpace(res.Usage))
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       KindTurnEnded,
			IsError:    false,
			StopReason: stopReason,
			Summary:    summary,
			Payload:    payload,
		}, now)}, nil
	case "turn.failed", "error":
		return c.decodeError(head.Type, turnID, line, now), nil
	case "item.started", "item.updated", "item.completed":
		return c.decodeItem(head.Type, turnID, line, now), nil
	case "agent_message.delta", "item.agent_message.delta", "response.output_text.delta":
		var d struct {
			Delta string `json:"delta"`
			Text  string `json:"text"`
		}
		if json.Unmarshal(line, &d) != nil {
			return []Event{rawFallbackEvent(c.Provider(), "invalid_delta", line, now)}, nil
		}
		text := d.Delta
		if text == "" {
			text = d.Text
		}
		if text == "" {
			return nil, nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: c.Provider(),
			TurnID:   turnID,
			Kind:     KindAssistantDelta,
			Text:     text,
		}, now)}, nil
	case "approval.requested", "exec_approval_request", "apply_patch_approval_request", "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return c.decodeApprovalRequest(head.Type, turnID, line, now), nil
	case "approval.resolved":
		return c.decodeApprovalResolved(turnID, line, now), nil
	default:
		return []Event{rawFallbackEvent(c.Provider(), "unknown_codex_event", line, now)}, nil
	}
}

func (c CodexAdapter) decodeError(eventType, turnID string, line []byte, now time.Time) []Event {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Status  *int   `json:"status"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &e) != nil {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_codex_error", line, now)}
	}
	stopReason := "error"
	if eventType == "turn.failed" {
		stopReason = "failed"
	}
	var parts []string
	if e.Error != nil {
		if e.Error.Code != "" {
			stopReason = e.Error.Code
			parts = append(parts, e.Error.Code)
		} else if e.Code != "" {
			stopReason = e.Code
			parts = append(parts, e.Code)
		} else if e.Error.Type != "" {
			stopReason = e.Error.Type
			parts = append(parts, e.Error.Type)
		}
		if e.Error.Status != nil {
			parts = append(parts, fmt.Sprintf("http %d", *e.Error.Status))
		}
		if e.Error.Message != "" {
			parts = append(parts, e.Error.Message)
		}
	} else {
		if e.Code != "" {
			stopReason = e.Code
			parts = append(parts, e.Code)
		}
		if e.Message != "" {
			parts = append(parts, e.Message)
		}
	}
	return []Event{sanitizeEvent(Event{
		At:         now,
		Provider:   c.Provider(),
		TurnID:     turnID,
		Kind:       KindTurnEnded,
		IsError:    true,
		StopReason: stopReason,
		Reason:     strings.Join(parts, ": "),
	}, now)}
}

func (c CodexAdapter) decodeItem(eventType, turnID string, line []byte, now time.Time) []Event {
	var env struct {
		Item json.RawMessage `json:"item"`
	}
	if json.Unmarshal(line, &env) != nil || len(bytes.TrimSpace(env.Item)) == 0 {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_codex_item", line, now)}
	}
	var item struct {
		ID               string            `json:"id"`
		Type             string            `json:"type"`
		Text             string            `json:"text"`
		Content          json.RawMessage   `json:"content"`
		Status           string            `json:"status"`
		Command          json.RawMessage   `json:"command"`
		AggregatedOutput string            `json:"aggregated_output"`
		ExitCode         *int              `json:"exit_code"`
		Changes          []codexFileChange `json:"changes"`
		Server           string            `json:"server"`
		Tool             string            `json:"tool"`
		Name             string            `json:"name"`
		Arguments        json.RawMessage   `json:"arguments"`
		Result           json.RawMessage   `json:"result"`
		Error            json.RawMessage   `json:"error"`
		Query            string            `json:"query"`
		Message          string            `json:"message"`
	}
	if json.Unmarshal(env.Item, &item) != nil || item.Type == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_codex_item", line, now)}
	}
	switch item.Type {
	case "agent_message":
		text := codexItemText(item.Text, item.Content)
		if text == "" {
			return nil
		}
		kind := KindAssistantMessage
		if eventType != "item.completed" {
			kind = KindAssistantDelta
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: c.Provider(),
			TurnID:   turnID,
			Kind:     kind,
			Text:     text,
		}, now)}
	case "user_message":
		text := codexItemText(item.Text, item.Content)
		if text == "" || eventType == "item.updated" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: c.Provider(),
			TurnID:   turnID,
			Kind:     KindUserMessage,
			Text:     text,
		}, now)}
	case "command_execution":
		cmd := codexCommandString(item.Command)
		terminal := eventType == "item.completed" || codexStatusTerminal(item.Status)
		kind := KindToolCall
		payload := cmd
		isErr := false
		summary := "command_execution"
		if cmd != "" {
			summary += ": " + cmd
		}
		if terminal {
			kind = KindToolResult
			isErr = item.Status == "failed" || item.Status == "declined" || (item.ExitCode != nil && *item.ExitCode != 0)
			if item.ExitCode != nil {
				summary += fmt.Sprintf(" (exit %d)", *item.ExitCode)
			} else if item.Status != "" {
				summary += " (" + item.Status + ")"
			}
			if item.AggregatedOutput != "" {
				payload = item.AggregatedOutput
			}
		} else if item.Status != "" {
			summary += " (" + item.Status + ")"
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       kind,
			ToolCallID: item.ID,
			ToolName:   "command_execution",
			ToolKind:   "execute",
			Status:     item.Status,
			Summary:    summary,
			Payload:    payload,
			IsError:    isErr,
		}, now)}
	case "file_change":
		terminal := eventType == "item.completed" || codexStatusTerminal(item.Status)
		kind := KindToolCall
		isErr := false
		if terminal {
			kind = KindToolResult
			isErr = item.Status == "failed" || item.Status == "declined"
		}
		payloadBytes, _ := json.Marshal(item.Changes)
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       kind,
			ToolCallID: item.ID,
			ToolName:   "file_change",
			ToolKind:   "edit",
			Status:     item.Status,
			Summary:    codexFileChangeSummary(item.Changes, item.Status),
			Payload:    string(payloadBytes),
			IsError:    isErr,
		}, now)}
	case "mcp_tool_call":
		name := codexMCPToolName(item.Server, item.Tool, item.Name)
		terminal := eventType == "item.completed" || codexStatusTerminal(item.Status)
		kind := KindToolCall
		payload := string(bytes.TrimSpace(item.Arguments))
		isErr := false
		summary := name
		if terminal {
			kind = KindToolResult
			errRaw := bytes.TrimSpace(item.Error)
			hasErr := len(errRaw) > 0 && !bytes.Equal(errRaw, []byte("null"))
			isErr = item.Status == "failed" || item.Status == "declined" || hasErr
			if hasErr {
				payload = string(errRaw)
			} else if resRaw := bytes.TrimSpace(item.Result); len(resRaw) > 0 && !bytes.Equal(resRaw, []byte("null")) {
				payload = string(resRaw)
			}
		}
		if item.Status != "" {
			summary += " (" + item.Status + ")"
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       kind,
			ToolCallID: item.ID,
			ToolName:   name,
			ToolKind:   "mcp",
			Status:     item.Status,
			Summary:    summary,
			Payload:    payload,
			IsError:    isErr,
		}, now)}
	case "web_search":
		terminal := eventType == "item.completed" || codexStatusTerminal(item.Status)
		kind := KindToolCall
		if terminal {
			kind = KindToolResult
		}
		summary := "web_search"
		if strings.TrimSpace(item.Query) != "" {
			summary += ": " + item.Query
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       kind,
			ToolCallID: item.ID,
			ToolName:   "web_search",
			ToolKind:   "search",
			Status:     item.Status,
			Summary:    summary,
			Payload:    item.Query,
		}, now)}
	case "reasoning", "todo_list":
		return nil
	case "error":
		summary := strings.TrimSpace(item.Message)
		if summary == "" {
			summary = "error"
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   c.Provider(),
			TurnID:     turnID,
			Kind:       KindToolResult,
			ToolCallID: item.ID,
			ToolName:   "error",
			ToolKind:   "error",
			Status:     "failed",
			Summary:    summary,
			Payload:    item.Message,
			IsError:    true,
		}, now)}
	default:
		return []Event{rawFallbackEvent(c.Provider(), "unknown_codex_item", line, now)}
	}
}

func (c CodexAdapter) decodeApprovalRequest(eventType, turnID string, line []byte, now time.Time) []Event {
	var req struct {
		ID        json.RawMessage   `json:"id"`
		RequestID json.RawMessage   `json:"request_id"`
		CallID    string            `json:"call_id"`
		ItemID    string            `json:"item_id"`
		ToolName  string            `json:"tool_name"`
		ToolKind  string            `json:"tool_kind"`
		Kind      string            `json:"kind"`
		Command   json.RawMessage   `json:"command"`
		Cwd       string            `json:"cwd"`
		Reason    string            `json:"reason"`
		Summary   string            `json:"summary"`
		Changes   []codexFileChange `json:"changes"`
		Input     json.RawMessage   `json:"input"`
		Options   []struct {
			ID       string `json:"id"`
			OptionID string `json:"option_id"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(line, &req) != nil {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_approval_request", line, now)}
	}
	reqID := acpDecodeID(req.RequestID)
	if reqID == "" {
		reqID = acpDecodeID(req.ID)
	}
	if reqID == "" {
		reqID = strings.TrimSpace(req.CallID)
	}
	if reqID == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_approval_request", line, now)}
	}
	toolCallID := req.CallID
	if toolCallID == "" {
		toolCallID = req.ItemID
	}
	toolName := req.ToolName
	toolKind := req.ToolKind
	if toolKind == "" {
		toolKind = req.Kind
	}
	switch eventType {
	case "exec_approval_request", "item/commandExecution/requestApproval":
		if toolName == "" {
			toolName = "command_execution"
		}
		if toolKind == "" {
			toolKind = "execute"
		}
	case "apply_patch_approval_request", "item/fileChange/requestApproval":
		if toolName == "" {
			toolName = "file_change"
		}
		if toolKind == "" {
			toolKind = "edit"
		}
	}
	if toolName == "" {
		if toolKind != "" {
			toolName = toolKind
		} else {
			toolName = "approval"
		}
	}
	cmd := codexCommandString(req.Command)
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		switch {
		case cmd != "":
			summary = toolName + ": " + cmd
		case len(req.Changes) > 0:
			summary = codexFileChangeSummary(req.Changes, "")
		case strings.TrimSpace(req.Reason) != "":
			summary = toolName + ": " + req.Reason
		default:
			summary = toolName
		}
	}
	payload := string(bytes.TrimSpace(req.Input))
	if payload == "" {
		switch {
		case cmd != "":
			payload = cmd
		case len(req.Changes) > 0:
			b, _ := json.Marshal(req.Changes)
			payload = string(b)
		case req.Reason != "":
			payload = req.Reason
		}
	}
	opts := make([]PermissionOption, 0, len(req.Options))
	for _, o := range req.Options {
		id := o.ID
		if id == "" {
			id = o.OptionID
		}
		if id == "" {
			continue
		}
		opts = append(opts, PermissionOption{ID: id, Name: o.Name, Kind: o.Kind})
	}
	if len(opts) == 0 {
		opts = []PermissionOption{
			{ID: "approve", Name: "Approve once", Kind: "allow_once"},
			{ID: "deny", Name: "Deny", Kind: "reject_once"},
		}
	}
	return []Event{sanitizeEvent(Event{
		At:         now,
		Provider:   c.Provider(),
		TurnID:     turnID,
		Kind:       KindPermissionRequested,
		RequestID:  reqID,
		ToolCallID: toolCallID,
		ToolName:   toolName,
		ToolKind:   toolKind,
		Summary:    summary,
		Payload:    payload,
		Risk:       codexToolRisk(toolKind, toolName),
		Options:    opts,
	}, now)}
}

func (c CodexAdapter) decodeApprovalResolved(turnID string, line []byte, now time.Time) []Event {
	var res struct {
		RequestID json.RawMessage `json:"request_id"`
		ID        json.RawMessage `json:"id"`
		Decision  string          `json:"decision"`
		OptionID  string          `json:"option_id"`
		By        string          `json:"by"`
	}
	if json.Unmarshal(line, &res) != nil {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_approval_resolved", line, now)}
	}
	reqID := acpDecodeID(res.RequestID)
	if reqID == "" {
		reqID = acpDecodeID(res.ID)
	}
	if reqID == "" {
		return []Event{rawFallbackEvent(c.Provider(), "invalid_approval_resolved", line, now)}
	}
	decision := DecisionDeny
	switch strings.ToLower(strings.TrimSpace(res.Decision)) {
	case "approve", "approved", "allow", "allow_once", "accept":
		decision = DecisionApprove
	}
	return []Event{sanitizeEvent(Event{
		At:        now,
		Provider:  c.Provider(),
		TurnID:    turnID,
		Kind:      KindPermissionResolved,
		RequestID: reqID,
		Decision:  decision,
		OptionID:  res.OptionID,
		By:        res.By,
	}, now)}
}

func codexToolRisk(toolKind, toolName string) string {
	candidate := strings.ToLower(strings.TrimSpace(toolKind))
	if candidate == "" {
		candidate = strings.ToLower(strings.TrimSpace(toolName))
	}
	switch candidate {
	case "read", "search", "web_search", "think", "glob", "grep", "ls", "view":
		return RiskStandard
	default:
		return RiskElevated
	}
}

func codexStatusTerminal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "failed", "declined", "cancelled", "canceled":
		return true
	default:
		return false
	}
}

func codexItemText(text string, rawContent json.RawMessage) string {
	if text != "" {
		return text
	}
	if len(bytes.TrimSpace(rawContent)) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(rawContent, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(rawContent, &blocks) == nil {
		var parts []string
		for _, blk := range blocks {
			if blk.Text != "" {
				parts = append(parts, blk.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func codexCommandString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var argv []string
	if json.Unmarshal(raw, &argv) == nil {
		return strings.Join(argv, " ")
	}
	return string(raw)
}

func codexFileChangeSummary(changes []codexFileChange, status string) string {
	if len(changes) == 0 {
		if status != "" {
			return "file_change (" + status + ")"
		}
		return "file_change"
	}
	first := changes[0]
	label := first.Path
	if first.Kind != "" && first.Path != "" {
		label = first.Kind + " " + first.Path
	} else if first.Kind != "" {
		label = first.Kind
	}
	summary := "file_change: " + label
	if len(changes) > 1 {
		summary += fmt.Sprintf(" (+%d more)", len(changes)-1)
	}
	if status != "" {
		summary += " (" + status + ")"
	}
	return summary
}

func codexMCPToolName(server, tool, name string) string {
	if server != "" && tool != "" {
		return server + "/" + tool
	}
	if tool != "" {
		return tool
	}
	if name != "" {
		return name
	}
	if server != "" {
		return server
	}
	return "mcp_tool_call"
}

func codexUsageSummary(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	type pair struct {
		key   string
		label string
	}
	order := []pair{
		{key: "input_tokens", label: "in"},
		{key: "cached_input_tokens", label: "cached"},
		{key: "cache_write_input_tokens", label: "cache_write"},
		{key: "output_tokens", label: "out"},
		{key: "reasoning_output_tokens", label: "reasoning"},
	}
	var parts []string
	for _, p := range order {
		v, ok := fields[p.key]
		if !ok {
			continue
		}
		if n, valid := codexPositiveInt(v); valid {
			parts = append(parts, p.label+"="+strconv.FormatInt(n, 10))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "usage: " + strings.Join(parts, " ")
}

func codexPositiveInt(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || len(s) > 11 {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
