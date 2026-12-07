package cortexusage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	HostClaudeCode   = "claude-code"
	MaxHookPayload   = 4 << 20
	IndexFileName    = "MEMORY.md"
	CueWake          = "wake"
	CueWakePartial   = "wake_partial"
	sessionHashBytes = 8
)

type claudeCodeHook struct {
	SessionID    string          `json:"session_id"`
	EventName    string          `json:"hook_event_name"`
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
}

type recallOutput struct {
	Query        string `json:"query"`
	MatchedFiles int    `json:"matchedFiles"`
	Records      []struct {
		Path string `json:"path"`
	} `json:"records"`
	Omitted []string `json:"omittedPaths"`
	Code    string   `json:"code"`
}

type dueOutput struct {
	Cue   *string `json:"cue"`
	Items []struct {
		ID string `json:"id"`
	} `json:"items"`
	More int    `json:"more"`
	Code string `json:"code"`
}

var (
	recallCommand  = regexp.MustCompile(`(^|[\s;&|/])looptender\s+cortex\s+recall(\s|$)`)
	dueCommand     = regexp.MustCompile(`(^|[\s;&|/])looptender\s+cortex\s+due(\s|$)`)
	dueTextHeader  = regexp.MustCompile(`^(?:No open obligations match|Open obligations due) \((.*?)\)(?:: (\d+))?\.`)
	dueTextItem    = regexp.MustCompile(`^\d+\. (\S+) \(`)
	historyCommand = regexp.MustCompile(`(^|[\s;&|/])bb\s+thread\s+(show|get|log|messages|output|search|history)(\s|$)`)
)

type Resolver func(string) string

func SessionKey(raw string) string {
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:sessionHashBytes])
}

func ParseClaudeCodeHook(payload []byte, memoryDir string, resolve Resolver, now time.Time) ([]Event, error) {
	var h claudeCodeHook
	if err := json.Unmarshal(payload, &h); err != nil {
		return nil, err
	}
	if h.EventName != "" && h.EventName != "PostToolUse" {
		return nil, nil
	}
	base := Event{At: now, Session: SessionKey(h.SessionID), Host: HostClaudeCode}
	var ev *Event
	switch {
	case h.ToolName == "Read":
		ev = readEvent(base, h.ToolInput, memoryDir, resolve)
	case h.ToolName == "Bash":
		ev = bashEvent(base, h.ToolInput, h.ToolResponse)
	case strings.HasPrefix(h.ToolName, "mcp__") && strings.HasSuffix(h.ToolName, "__cortex_recall"):
		ev = recallEvent(base, ViaMCP, responseText(h.ToolResponse))
	case strings.HasPrefix(h.ToolName, "mcp__") && strings.HasSuffix(h.ToolName, "__cortex_due"):
		ev = dueEvent(base, ViaMCP, responseText(h.ToolResponse))
	}
	if ev == nil {
		return nil, nil
	}
	return []Event{*ev}, nil
}

func readEvent(base Event, input json.RawMessage, memoryDir string, resolve Resolver) *Event {
	var in struct {
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal(input, &in) != nil || in.FilePath == "" || memoryDir == "" {
		return nil
	}
	p := filepath.Clean(in.FilePath)
	if resolve != nil {
		p = resolve(p)
	}
	rel, err := filepath.Rel(memoryDir, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil
	}
	rel = filepath.ToSlash(rel)
	if strings.ToLower(filepath.Ext(rel)) != ".md" {
		return nil
	}
	base.Via = ViaRead
	if rel == IndexFileName {
		base.Kind = KindIndexRead
		return &base
	}
	base.Kind = KindOpen
	base.IDs = []string{rel}
	base.Hits = 1
	return &base
}

func bashEvent(base Event, input, response json.RawMessage) *Event {
	var in struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(input, &in) != nil || in.Command == "" {
		return nil
	}
	switch {
	case recallCommand.MatchString(in.Command):
		return recallEvent(base, ViaCLI, responseText(response))
	case dueCommand.MatchString(in.Command):
		return dueEvent(base, ViaCLI, responseText(response))
	case historyCommand.MatchString(in.Command):
		base.Kind = KindHistoryRead
		base.Via = ViaCLI
		return &base
	}
	return nil
}

func recallEvent(base Event, via, out string) *Event {
	base.Via = via
	var r recallOutput
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &r) != nil || r.Code != "" {
		base.Kind = KindRecall
		base.Unparsed = true
		return &base
	}
	if r.Query == "" {
		base.Kind = KindIndexRead
		return &base
	}
	base.Kind = KindRecall
	base.Query = r.Query
	base.Hits = r.MatchedFiles
	for _, rec := range r.Records {
		if rec.Path != "" {
			base.IDs = append(base.IDs, rec.Path)
		}
	}
	base.IDs = append(base.IDs, r.Omitted...)
	return &base
}

func dueEvent(base Event, via, out string) *Event {
	base.Kind = KindDue
	base.Via = via
	out = strings.TrimSpace(out)
	var d dueOutput
	if json.Unmarshal([]byte(out), &d) == nil {
		if d.Code != "" || d.Cue == nil || d.Items == nil {
			base.Unparsed = true
			return &base
		}
		for _, it := range d.Items {
			if it.ID != "" {
				base.IDs = append(base.IDs, it.ID)
			}
		}
		base.Hits = len(base.IDs) + max(d.More, 0)
		base.Cue = dueCue(*d.Cue, base.Hits, len(base.IDs))
		return &base
	}
	return dueTextEvent(base, out)
}

func dueTextEvent(base Event, out string) *Event {
	lines := strings.Split(out, "\n")
	m := dueTextHeader.FindStringSubmatch(lines[0])
	if m == nil {
		base.Unparsed = true
		return &base
	}
	for _, line := range lines[1:] {
		if it := dueTextItem.FindStringSubmatch(line); it != nil {
			base.IDs = append(base.IDs, it[1])
		}
	}
	base.Hits = len(base.IDs)
	if m[2] != "" {
		if n, err := strconv.Atoi(m[2]); err == nil && n >= len(base.IDs) {
			base.Hits = n
		}
	}
	base.Cue = dueCue(m[1], base.Hits, len(base.IDs))
	return &base
}

func dueCue(cue string, total, listed int) string {
	if cue != CueWake {
		return ""
	}
	if total > listed {
		return CueWakePartial
	}
	return CueWake
}

func responseText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Stdout  *string         `json:"stdout"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Stdout != nil {
			return *obj.Stdout
		}
		if len(obj.Content) > 0 {
			return blocksText(obj.Content)
		}
	}
	return blocksText(raw)
}

func blocksText(raw json.RawMessage) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Type == "text" {
			b.WriteString(bl.Text)
		}
	}
	return b.String()
}
