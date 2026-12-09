package worklog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

type GrokBuildAdapter struct{}

func (GrokBuildAdapter) Name() string     { return "grok-build" }
func (GrokBuildAdapter) Provider() string { return "cursor" }

func (g GrokBuildAdapter) DecodeLine(line []byte, now time.Time) ([]Event, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil, nil
	}
	if len(line) > MaxLineBytes {
		return []Event{rawFallbackEvent(g.Provider(), "line_too_large", line[:MaxRawBytes], now)}, nil
	}
	var head struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		SessionID string `json:"session_id"`
		TurnID    string `json:"turn_id"`
	}
	if json.Unmarshal(line, &head) != nil || head.Type == "" {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_json", line, now)}, nil
	}
	turnID := head.TurnID
	if turnID == "" {
		turnID = head.SessionID
	}
	switch head.Type {
	case "system":
		if head.Subtype == "init" {
			return []Event{sanitizeEvent(Event{
				At:       now,
				Provider: g.Provider(),
				TurnID:   turnID,
				Kind:     KindTurnStarted,
			}, now)}, nil
		}
		return nil, nil
	case "turn.started":
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     KindTurnStarted,
		}, now)}, nil
	case "user":
		return g.decodeUser(turnID, line, now), nil
	case "assistant":
		return g.decodeAssistant(head.Subtype, turnID, line, now), nil
	case "assistant.delta", "text.delta", "message.delta":
		var d struct {
			Delta string `json:"delta"`
			Text  string `json:"text"`
		}
		if json.Unmarshal(line, &d) != nil {
			return []Event{rawFallbackEvent(g.Provider(), "invalid_delta", line, now)}, nil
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
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     KindAssistantDelta,
			Text:     text,
		}, now)}, nil
	case "tool_call":
		return g.decodeToolCall(head.Subtype, turnID, line, now), nil
	case "permission_request", "permission.requested", "approval.requested", "control_request":
		return g.decodeApprovalRequest(head.Type, turnID, line, now), nil
	case "permission_resolved", "permission.resolved", "approval.resolved":
		return g.decodeApprovalResolved(turnID, line, now), nil
	case "result", "turn.completed":
		return g.decodeResult(turnID, line, now), nil
	case "error", "turn.failed":
		return g.decodeError(head.Type, turnID, line, now), nil
	case "thinking":
		return nil, nil
	case "connection":
		if head.Subtype == "reconnecting" || head.Subtype == "reconnected" {
			return nil, nil
		}
		return []Event{rawFallbackEvent(g.Provider(), "unknown_grok_event", line, now)}, nil
	case "retry":
		if head.Subtype == "starting" || head.Subtype == "resuming" {
			return nil, nil
		}
		return []Event{rawFallbackEvent(g.Provider(), "unknown_grok_event", line, now)}, nil
	default:
		return []Event{rawFallbackEvent(g.Provider(), "unknown_grok_event", line, now)}, nil
	}
}

func (g GrokBuildAdapter) decodeUser(turnID string, line []byte, now time.Time) []Event {
	var msg struct {
		Text    string `json:"text"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_user_message", line, now)}
	}
	rawContent := bytes.TrimSpace(msg.Message.Content)
	if len(rawContent) == 0 || bytes.Equal(rawContent, []byte("null")) {
		if msg.Text == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     KindUserMessage,
			Text:     msg.Text,
		}, now)}
	}
	var s string
	if json.Unmarshal(rawContent, &s) == nil {
		if s == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     KindUserMessage,
			Text:     s,
		}, now)}
	}
	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
		IsError   bool            `json:"is_error"`
	}
	if json.Unmarshal(rawContent, &blocks) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_user_message", line, now)}
	}
	var out []Event
	for _, blk := range blocks {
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
				Provider:   g.Provider(),
				TurnID:     turnID,
				Kind:       KindToolResult,
				ToolCallID: blk.ToolUseID,
				Summary:    summary,
				Payload:    text,
				IsError:    blk.IsError,
			}, now))
		case "", "text":
			if blk.Text != "" {
				out = append(out, sanitizeEvent(Event{
					At:       now,
					Provider: g.Provider(),
					TurnID:   turnID,
					Kind:     KindUserMessage,
					Text:     blk.Text,
				}, now))
			}
		}
	}
	return out
}

func (g GrokBuildAdapter) decodeAssistant(subtype, turnID string, line []byte, now time.Time) []Event {
	var msg struct {
		Text    string `json:"text"`
		Delta   string `json:"delta"`
		Partial bool   `json:"partial"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_assistant_message", line, now)}
	}
	textKind := KindAssistantMessage
	if subtype == "delta" || msg.Partial || msg.Delta != "" {
		textKind = KindAssistantDelta
	}
	rawContent := bytes.TrimSpace(msg.Message.Content)
	if len(rawContent) == 0 || bytes.Equal(rawContent, []byte("null")) {
		text := msg.Delta
		if text == "" {
			text = msg.Text
		}
		if text == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     textKind,
			Text:     text,
		}, now)}
	}
	var s string
	if json.Unmarshal(rawContent, &s) == nil {
		if s == "" {
			return nil
		}
		return []Event{sanitizeEvent(Event{
			At:       now,
			Provider: g.Provider(),
			TurnID:   turnID,
			Kind:     textKind,
			Text:     s,
		}, now)}
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(rawContent, &blocks) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_assistant_message", line, now)}
	}
	var out []Event
	for _, blk := range blocks {
		switch blk.Type {
		case "", "text", "output_text":
			if blk.Text != "" {
				out = append(out, sanitizeEvent(Event{
					At:       now,
					Provider: g.Provider(),
					TurnID:   turnID,
					Kind:     textKind,
					Text:     blk.Text,
				}, now))
			}
		case "tool_use":
			out = append(out, sanitizeEvent(Event{
				At:         now,
				Provider:   g.Provider(),
				TurnID:     turnID,
				Kind:       KindToolCall,
				ToolCallID: blk.ID,
				ToolName:   blk.Name,
				ToolKind:   grokInferToolKind(blk.Name),
				Summary:    grokToolSummary(blk.Name, blk.Input),
				Payload:    string(bytes.TrimSpace(blk.Input)),
			}, now))
		}
	}
	return out
}

func (g GrokBuildAdapter) decodeToolCall(subtype, turnID string, line []byte, now time.Time) []Event {
	var env struct {
		CallID     string                     `json:"call_id"`
		ToolCallID string                     `json:"tool_call_id"`
		ID         string                     `json:"id"`
		Status     string                     `json:"status"`
		Name       string                     `json:"name"`
		ToolName   string                     `json:"tool_name"`
		ToolKind   string                     `json:"tool_kind"`
		Args       json.RawMessage            `json:"args"`
		Input      json.RawMessage            `json:"input"`
		Result     json.RawMessage            `json:"result"`
		Output     json.RawMessage            `json:"output"`
		Error      json.RawMessage            `json:"error"`
		IsError    bool                       `json:"is_error"`
		ToolCall   map[string]json.RawMessage `json:"tool_call"`
	}
	if json.Unmarshal(line, &env) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_grok_tool_call", line, now)}
	}
	callID := env.CallID
	if callID == "" {
		callID = env.ToolCallID
	}
	if callID == "" {
		callID = env.ID
	}

	toolName := env.ToolName
	if toolName == "" {
		toolName = env.Name
	}
	toolKind := env.ToolKind
	argsRaw := env.Args
	if len(bytes.TrimSpace(argsRaw)) == 0 {
		argsRaw = env.Input
	}
	resultRaw := env.Result
	if len(bytes.TrimSpace(resultRaw)) == 0 {
		resultRaw = env.Output
	}
	errRaw := env.Error

	if len(env.ToolCall) > 0 {
		keys := make([]string, 0, len(env.ToolCall))
		for k := range env.ToolCall {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		key := keys[0]
		body := bytes.TrimSpace(env.ToolCall[key])
		if key == "function" {
			var fn struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
				Result    json.RawMessage `json:"result"`
			}
			if json.Unmarshal(body, &fn) != nil {
				return []Event{rawFallbackEvent(g.Provider(), "invalid_grok_tool_call", line, now)}
			}
			if fn.Name != "" {
				toolName = fn.Name
			} else {
				toolName = "function"
			}
			toolKind = grokInferToolKind(toolName)
			if len(bytes.TrimSpace(fn.Arguments)) > 0 {
				argsRaw = grokUnwrapJSONString(fn.Arguments)
			}
			if len(bytes.TrimSpace(fn.Result)) > 0 {
				resultRaw = fn.Result
			}
		} else {
			var nested struct {
				Args   json.RawMessage `json:"args"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(body, &nested) != nil {
				return []Event{rawFallbackEvent(g.Provider(), "invalid_grok_tool_call", line, now)}
			}
			inferredName, inferredKind := grokToolCallKeyInfo(key, nested.Args)
			if toolName == "" {
				toolName = inferredName
			}
			if toolKind == "" {
				toolKind = inferredKind
			}
			if len(bytes.TrimSpace(nested.Args)) > 0 {
				argsRaw = nested.Args
			}
			if len(bytes.TrimSpace(nested.Result)) > 0 {
				resultRaw = nested.Result
			}
			if len(bytes.TrimSpace(nested.Error)) > 0 {
				errRaw = nested.Error
			}
		}
	}

	if toolName == "" {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_grok_tool_call", line, now)}
	}
	if toolKind == "" {
		toolKind = grokInferToolKind(toolName)
	}

	status := strings.ToLower(strings.TrimSpace(env.Status))
	if status == "" {
		status = strings.ToLower(strings.TrimSpace(subtype))
	}
	terminal := grokStatusTerminal(status) || grokStatusTerminal(subtype)

	summary := grokToolSummary(toolName, argsRaw)
	payload := string(bytes.TrimSpace(argsRaw))
	kind := KindToolCall
	isErr := env.IsError

	if terminal {
		kind = KindToolResult
		resErr, resStatus, resPayload, resNote := grokInspectToolResult(resultRaw, errRaw)
		if resErr {
			isErr = true
		}
		if resStatus != "" {
			status = resStatus
		}
		if status == "failed" || status == "error" || status == "rejected" || status == "declined" {
			isErr = true
		}
		if resPayload != "" {
			payload = resPayload
		}
		if resNote != "" {
			summary += " (" + resNote + ")"
		} else if status != "" && status != "completed" {
			summary += " (" + status + ")"
		}
	} else if status != "" && status != "started" {
		summary += " (" + status + ")"
	}

	return []Event{sanitizeEvent(Event{
		At:         now,
		Provider:   g.Provider(),
		TurnID:     turnID,
		Kind:       kind,
		ToolCallID: callID,
		ToolName:   toolName,
		ToolKind:   toolKind,
		Status:     status,
		Summary:    summary,
		Payload:    payload,
		IsError:    isErr,
	}, now)}
}

func (g GrokBuildAdapter) decodeApprovalRequest(eventType, turnID string, line []byte, now time.Time) []Event {
	if eventType == "control_request" {
		var req struct {
			RequestID json.RawMessage `json:"request_id"`
			ID        json.RawMessage `json:"id"`
			Request   struct {
				Subtype  string          `json:"subtype"`
				ToolName string          `json:"tool_name"`
				ToolKind string          `json:"tool_kind"`
				Input    json.RawMessage `json:"input"`
				CallID   string          `json:"call_id"`
			} `json:"request"`
		}
		if json.Unmarshal(line, &req) != nil {
			return []Event{rawFallbackEvent(g.Provider(), "invalid_control_request", line, now)}
		}
		reqID := acpDecodeID(req.RequestID)
		if reqID == "" {
			reqID = acpDecodeID(req.ID)
		}
		if reqID == "" {
			return []Event{rawFallbackEvent(g.Provider(), "invalid_control_request", line, now)}
		}
		if req.Request.Subtype != "can_use_tool" {
			return []Event{rawFallbackEvent(g.Provider(), "unknown_control_request", line, now)}
		}
		toolName := req.Request.ToolName
		if toolName == "" {
			toolName = "approval"
		}
		toolKind := req.Request.ToolKind
		if toolKind == "" {
			toolKind = grokInferToolKind(toolName)
		}
		return []Event{sanitizeEvent(Event{
			At:         now,
			Provider:   g.Provider(),
			TurnID:     turnID,
			Kind:       KindPermissionRequested,
			RequestID:  reqID,
			ToolCallID: req.Request.CallID,
			ToolName:   toolName,
			ToolKind:   toolKind,
			Summary:    grokToolSummary(toolName, req.Request.Input),
			Payload:    string(bytes.TrimSpace(req.Request.Input)),
			Risk:       grokToolRisk(toolKind, toolName),
			Options: []PermissionOption{
				{ID: "approve", Name: "Approve once", Kind: "allow_once"},
				{ID: "deny", Name: "Deny", Kind: "reject_once"},
			},
		}, now)}
	}

	var req struct {
		ID         json.RawMessage `json:"id"`
		RequestID  json.RawMessage `json:"request_id"`
		CallID     string          `json:"call_id"`
		ToolCallID string          `json:"tool_call_id"`
		ToolName   string          `json:"tool_name"`
		Name       string          `json:"name"`
		ToolKind   string          `json:"tool_kind"`
		Kind       string          `json:"kind"`
		Command    json.RawMessage `json:"command"`
		Path       string          `json:"path"`
		Reason     string          `json:"reason"`
		Summary    string          `json:"summary"`
		Args       json.RawMessage `json:"args"`
		Input      json.RawMessage `json:"input"`
		Options    []struct {
			ID       string `json:"id"`
			OptionID string `json:"option_id"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(line, &req) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_approval_request", line, now)}
	}
	reqID := acpDecodeID(req.RequestID)
	if reqID == "" {
		reqID = acpDecodeID(req.ID)
	}
	if reqID == "" {
		reqID = strings.TrimSpace(req.CallID)
	}
	if reqID == "" {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_approval_request", line, now)}
	}
	toolCallID := req.CallID
	if toolCallID == "" {
		toolCallID = req.ToolCallID
	}
	toolName := req.ToolName
	if toolName == "" {
		toolName = req.Name
	}
	toolKind := req.ToolKind
	if toolKind == "" {
		toolKind = req.Kind
	}
	if toolName == "" {
		if toolKind != "" {
			toolName = toolKind
		} else {
			toolName = "approval"
		}
	}
	if toolKind == "" {
		toolKind = grokInferToolKind(toolName)
	}
	rawInput := req.Input
	if len(bytes.TrimSpace(rawInput)) == 0 {
		rawInput = req.Args
	}
	cmd := codexCommandString(req.Command)
	summary := strings.TrimSpace(req.Summary)
	if summary == "" {
		switch {
		case cmd != "":
			summary = toolName + ": " + cmd
		case strings.TrimSpace(req.Path) != "":
			summary = toolName + ": " + req.Path
		case len(bytes.TrimSpace(rawInput)) > 0:
			summary = grokToolSummary(toolName, rawInput)
		case strings.TrimSpace(req.Reason) != "":
			summary = toolName + ": " + req.Reason
		default:
			summary = toolName
		}
	}
	payload := string(bytes.TrimSpace(rawInput))
	if payload == "" {
		switch {
		case cmd != "":
			payload = cmd
		case req.Path != "":
			payload = req.Path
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
		Provider:   g.Provider(),
		TurnID:     turnID,
		Kind:       KindPermissionRequested,
		RequestID:  reqID,
		ToolCallID: toolCallID,
		ToolName:   toolName,
		ToolKind:   toolKind,
		Summary:    summary,
		Payload:    payload,
		Risk:       grokToolRisk(toolKind, toolName),
		Options:    opts,
	}, now)}
}

func (g GrokBuildAdapter) decodeApprovalResolved(turnID string, line []byte, now time.Time) []Event {
	var res struct {
		RequestID json.RawMessage `json:"request_id"`
		ID        json.RawMessage `json:"id"`
		Decision  string          `json:"decision"`
		OptionID  string          `json:"option_id"`
		By        string          `json:"by"`
	}
	if json.Unmarshal(line, &res) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_approval_resolved", line, now)}
	}
	reqID := acpDecodeID(res.RequestID)
	if reqID == "" {
		reqID = acpDecodeID(res.ID)
	}
	if reqID == "" {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_approval_resolved", line, now)}
	}
	decision := DecisionDeny
	switch strings.ToLower(strings.TrimSpace(res.Decision)) {
	case "approve", "approved", "allow", "allow_once", "accept":
		decision = DecisionApprove
	}
	return []Event{sanitizeEvent(Event{
		At:        now,
		Provider:  g.Provider(),
		TurnID:    turnID,
		Kind:      KindPermissionResolved,
		RequestID: reqID,
		Decision:  decision,
		OptionID:  res.OptionID,
		By:        res.By,
	}, now)}
}

func (g GrokBuildAdapter) decodeResult(turnID string, line []byte, now time.Time) []Event {
	var res struct {
		Subtype    string          `json:"subtype"`
		IsError    bool            `json:"is_error"`
		StopReason string          `json:"stop_reason"`
		Result     string          `json:"result"`
		Error      json.RawMessage `json:"error"`
		Usage      json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(line, &res) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_result", line, now)}
	}
	isErr := res.IsError || (res.Subtype != "" && res.Subtype != "success" && res.Subtype != "completed")
	stopReason := res.StopReason
	if stopReason == "" {
		stopReason = res.Subtype
	}
	if stopReason == "" {
		if isErr {
			stopReason = "error"
		} else {
			stopReason = "completed"
		}
	}
	summary := grokUsageSummary(res.Usage)
	payload := ""
	if summary != "" {
		payload = string(bytes.TrimSpace(res.Usage))
	}
	reason := ""
	if isErr {
		reason = grokExtractErrorText(res.Error)
		if reason == "" {
			reason = strings.TrimSpace(res.Result)
		}
	}
	return []Event{sanitizeEvent(Event{
		At:         now,
		Provider:   g.Provider(),
		TurnID:     turnID,
		Kind:       KindTurnEnded,
		IsError:    isErr,
		StopReason: stopReason,
		Reason:     reason,
		Summary:    summary,
		Payload:    payload,
	}, now)}
}

func (g GrokBuildAdapter) decodeError(eventType, turnID string, line []byte, now time.Time) []Event {
	var e struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(line, &e) != nil {
		return []Event{rawFallbackEvent(g.Provider(), "invalid_grok_error", line, now)}
	}
	stopReason := "error"
	if eventType == "turn.failed" {
		stopReason = "failed"
	}
	var parts []string
	rawErr := bytes.TrimSpace(e.Error)
	if len(rawErr) > 0 && !bytes.Equal(rawErr, []byte("null")) {
		var errObj struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Status  *int   `json:"status"`
			Message string `json:"message"`
		}
		var errStr string
		if json.Unmarshal(rawErr, &errObj) == nil {
			if errObj.Code != "" {
				stopReason = errObj.Code
				parts = append(parts, errObj.Code)
			} else if e.Code != "" {
				stopReason = e.Code
				parts = append(parts, e.Code)
			} else if errObj.Type != "" {
				stopReason = errObj.Type
				parts = append(parts, errObj.Type)
			}
			if errObj.Status != nil {
				parts = append(parts, fmt.Sprintf("http %d", *errObj.Status))
			}
			if errObj.Message != "" {
				parts = append(parts, errObj.Message)
			}
		} else if json.Unmarshal(rawErr, &errStr) == nil && errStr != "" {
			if e.Code != "" {
				stopReason = e.Code
				parts = append(parts, e.Code)
			}
			parts = append(parts, errStr)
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
		Provider:   g.Provider(),
		TurnID:     turnID,
		Kind:       KindTurnEnded,
		IsError:    true,
		StopReason: stopReason,
		Reason:     strings.Join(parts, ": "),
	}, now)}
}

func grokToolCallKeyInfo(key string, rawArgs json.RawMessage) (string, string) {
	switch key {
	case "shellToolCall", "bashToolCall", "runTerminalCommandToolCall":
		return "shell", "execute"
	case "readToolCall", "readFileToolCall":
		return "read", "read"
	case "writeToolCall", "writeFileToolCall":
		return "write", "edit"
	case "editToolCall", "editFileToolCall", "updateNotebookToolCall":
		return "edit", "edit"
	case "deleteToolCall", "deleteFileToolCall":
		return "delete", "delete"
	case "grepToolCall", "searchToolCall":
		return "grep", "search"
	case "globToolCall":
		return "glob", "search"
	case "lsToolCall", "listDirToolCall":
		return "ls", "read"
	case "webSearchToolCall":
		return "web_search", "search"
	case "mcpToolCall":
		var a struct {
			Server string `json:"server"`
			Tool   string `json:"tool"`
			Name   string `json:"name"`
		}
		if json.Unmarshal(rawArgs, &a) == nil {
			return codexMCPToolName(a.Server, a.Tool, a.Name), "mcp"
		}
		return "mcp_tool_call", "mcp"
	default:
		trimmed := strings.TrimSuffix(key, "ToolCall")
		if trimmed == "" {
			trimmed = key
		}
		return trimmed, grokInferToolKind(trimmed)
	}
}

func grokInferToolKind(toolName string) string {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "read_file", "readtoolcall", "view", "ls", "list_dir", "lstoolcall":
		return "read"
	case "grep", "greptoolcall", "glob", "globtoolcall", "search", "web_search", "websearchtoolcall":
		return "search"
	case "write", "write_file", "writetoolcall", "edit", "edit_file", "edittoolcall", "apply_patch":
		return "edit"
	case "delete", "delete_file", "deletetoolcall":
		return "delete"
	case "shell", "bash", "execute", "command_execution", "shelltoolcall":
		return "execute"
	case "mcp", "mcp_tool_call", "mcptoolcall":
		return "mcp"
	default:
		return ""
	}
}

func grokToolRisk(toolKind, toolName string) string {
	candidate := strings.ToLower(strings.TrimSpace(toolKind))
	if candidate == "" {
		candidate = strings.ToLower(strings.TrimSpace(toolName))
	}
	switch candidate {
	case "read", "read_file", "readtoolcall", "search", "web_search", "websearchtoolcall", "think", "glob", "globtoolcall", "grep", "greptoolcall", "ls", "lstoolcall", "list_dir", "view":
		return RiskStandard
	default:
		return RiskElevated
	}
}

func grokStatusTerminal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "success", "failed", "error", "declined", "rejected", "cancelled", "canceled":
		return true
	default:
		return false
	}
}

func grokUnwrapJSONString(raw json.RawMessage) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	var s string
	if json.Unmarshal(raw, &s) == nil {
		b := []byte(strings.TrimSpace(s))
		if json.Valid(b) {
			return b
		}
	}
	return raw
}

func grokToolSummary(toolName string, rawArgs json.RawMessage) string {
	if toolName == "" {
		toolName = "tool"
	}
	var fields map[string]any
	if json.Unmarshal(rawArgs, &fields) == nil {
		for _, key := range []string{"command", "path", "file_path", "target_file", "pattern", "query", "url", "description"} {
			if v, ok := fields[key].(string); ok && strings.TrimSpace(v) != "" {
				return SingleLineSummary(toolName + ": " + v)
			}
		}
	}
	return SingleLineSummary(toolName)
}

func grokInspectToolResult(rawResult, rawErr json.RawMessage) (bool, string, string, string) {
	rawErr = bytes.TrimSpace(rawErr)
	if len(rawErr) > 0 && !bytes.Equal(rawErr, []byte("null")) {
		return true, "failed", string(rawErr), "failed"
	}
	rawResult = bytes.TrimSpace(rawResult)
	if len(rawResult) == 0 || bytes.Equal(rawResult, []byte("null")) {
		return false, "", "", ""
	}
	var env struct {
		Success  json.RawMessage `json:"success"`
		Error    json.RawMessage `json:"error"`
		Rejected json.RawMessage `json:"rejected"`
		ExitCode *int            `json:"exit_code"`
		Exit     *int            `json:"exitCode"`
	}
	if json.Unmarshal(rawResult, &env) != nil {
		return false, "", string(rawResult), ""
	}
	if rej := bytes.TrimSpace(env.Rejected); len(rej) > 0 && !bytes.Equal(rej, []byte("null")) {
		return true, "rejected", string(rej), "rejected"
	}
	if errPart := bytes.TrimSpace(env.Error); len(errPart) > 0 && !bytes.Equal(errPart, []byte("null")) {
		note := "error"
		if code, ok := grokExitCode(errPart); ok {
			note = fmt.Sprintf("exit %d", code)
		}
		return true, "failed", string(errPart), note
	}
	if succ := bytes.TrimSpace(env.Success); len(succ) > 0 && !bytes.Equal(succ, []byte("null")) {
		if code, ok := grokExitCode(succ); ok {
			isErr := code != 0
			status := "completed"
			if isErr {
				status = "failed"
			}
			return isErr, status, string(succ), fmt.Sprintf("exit %d", code)
		}
		return false, "completed", string(succ), ""
	}
	if env.ExitCode != nil {
		isErr := *env.ExitCode != 0
		status := "completed"
		if isErr {
			status = "failed"
		}
		return isErr, status, string(rawResult), fmt.Sprintf("exit %d", *env.ExitCode)
	}
	if env.Exit != nil {
		isErr := *env.Exit != 0
		status := "completed"
		if isErr {
			status = "failed"
		}
		return isErr, status, string(rawResult), fmt.Sprintf("exit %d", *env.Exit)
	}
	return false, "", string(rawResult), ""
}

func grokExitCode(raw json.RawMessage) (int, bool) {
	var o struct {
		ExitCode *int `json:"exitCode"`
		Exit     *int `json:"exit_code"`
	}
	if json.Unmarshal(raw, &o) != nil {
		return 0, false
	}
	if o.ExitCode != nil {
		return *o.ExitCode, true
	}
	if o.Exit != nil {
		return *o.Exit, true
	}
	return 0, false
}

func grokExtractErrorText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Code != "" && obj.Message != "" {
			return obj.Code + ": " + obj.Message
		}
		if obj.Message != "" {
			return obj.Message
		}
		return obj.Code
	}
	return string(raw)
}

func grokUsageSummary(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	type spec struct {
		keys  []string
		label string
	}
	order := []spec{
		{keys: []string{"input_tokens", "inputTokens"}, label: "in"},
		{keys: []string{"cached_input_tokens", "cache_read_input_tokens", "cacheReadTokens"}, label: "cached"},
		{keys: []string{"cache_write_input_tokens", "cacheWriteTokens"}, label: "cache_write"},
		{keys: []string{"output_tokens", "outputTokens"}, label: "out"},
		{keys: []string{"reasoning_output_tokens", "reasoningTokens"}, label: "reasoning"},
	}
	var parts []string
	for _, s := range order {
		for _, k := range s.keys {
			v, ok := fields[k]
			if !ok {
				continue
			}
			if n, valid := codexPositiveInt(v); valid {
				parts = append(parts, s.label+"="+strconv.FormatInt(n, 10))
				break
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "usage: " + strings.Join(parts, " ")
}
