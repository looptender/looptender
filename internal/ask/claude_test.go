package ask

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestClaudeTurnHasOnlyAsksTools(t *testing.T) {
	turn := EngineTurn{Model: "claude-haiku-5-5", Effort: "low", ToolNames: ToolNames(), SystemPrompt: "sys"}
	argv := ClaudeArgv(turn, "/example/mcp.json")
	flag := func(name string) (string, bool) {
		i := slices.Index(argv, name)
		if i < 0 || i+1 >= len(argv) {
			return "", false
		}
		return argv[i+1], true
	}
	if v, ok := flag("--tools"); !ok || v != "" {
		t.Fatalf("--tools = %q, want empty (no built-in tools)", v)
	}
	if !slices.Contains(argv, "--strict-mcp-config") || !slices.Contains(argv, "--no-session-persistence") || !slices.Contains(argv, "--disable-slash-commands") {
		t.Fatalf("argv = %v", argv)
	}
	if v, _ := flag("--permission-mode"); v != "dontAsk" {
		t.Fatalf("--permission-mode = %q", v)
	}
	if v, ok := flag("--setting-sources"); !ok || v != "" {
		t.Fatalf("--setting-sources = %q", v)
	}
	if slices.Contains(argv, "--dangerously-skip-permissions") || slices.Contains(argv, "bypassPermissions") {
		t.Fatalf("argv bypasses permissions: %v", argv)
	}
	allowed, _ := flag("--allowedTools")
	for _, name := range strings.Split(allowed, ",") {
		if !strings.HasPrefix(name, "mcp__ask__") {
			t.Fatalf("allowed tool %q is not one of Ask's", name)
		}
	}
	if len(strings.Split(allowed, ",")) != len(ToolNames()) {
		t.Fatalf("allowed = %q", allowed)
	}
	cfg, err := ClaudeMCPConfig(ToolServer{Command: "/example/looptender", Args: []string{"ask-tools", "--mcp"}, Env: map[string]string{TokenVar: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(cfg, &parsed) != nil || len(parsed.Servers) != 1 || parsed.Servers["ask"] == nil {
		t.Fatalf("mcp config = %s", cfg)
	}
}

func TestClaudeResultClassification(t *testing.T) {
	ok := `{"type":"system","subtype":"init"}
{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.2,"resetsAt":1796648400,"status":"allowed"}}}}
{"type":"result","subtype":"success","is_error":false,"result":"{\"parts\":[{\"t\":\"hi\"}]}","total_cost_usd":0.0031,"usage":{"input_tokens":12,"cache_creation_input_tokens":800,"cache_read_input_tokens":4000,"output_tokens":90}}`
	r := ClaudeResultOf([]byte(ok))
	if r.Outcome != Answered || r.Text == "" || r.Usage.InputTokens != 812 || r.Usage.CachedTokens != 4000 || r.Usage.OutputTokens != 90 || r.Usage.ListPriceUSD == nil || *r.Usage.ListPriceUSD != 0.0031 || len(r.Usage.Windows) != 1 {
		t.Fatalf("success = %+v", r)
	}
	refused := `{"type":"result","subtype":"success","is_error":false,"stop_reason":"refusal","result":""}`
	if r := ClaudeResultOf([]byte(refused)); r.Outcome != Refused {
		t.Fatalf("refusal = %+v", r)
	}
	limited := `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":1,"resetsAt":1796648400,"status":"rejected"}}}}
{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"result":"limit"}`
	if r := ClaudeResultOf([]byte(limited)); r.Outcome != AtLimit || r.LimitResetsAt == nil {
		t.Fatalf("limit = %+v", r)
	}
	if r := ClaudeResultOf([]byte("not json")); r.Outcome != Unknown {
		t.Fatalf("garbage = %+v", r)
	}
	odd := `{"type":"result","subtype":"error_during_execution","is_error":true}`
	if r := ClaudeResultOf([]byte(odd)); r.Outcome != Unknown {
		t.Fatalf("error = %+v", r)
	}
}

func TestLoadedToolsMustBeAsksOnly(t *testing.T) {
	tools, ok := claudeInitTools([]byte(`{"type":"system","subtype":"init","tools":["mcp__ask__snapshot","mcp__ask__record"]}`))
	if !ok || !OnlyAskTools(tools) {
		t.Fatalf("ask tools rejected: %v", tools)
	}
	for _, extra := range []string{"Bash", "WebSearch", "Read", "mcp__other__read", "mcp__askx__snapshot"} {
		if OnlyAskTools(append(tools, extra)) {
			t.Fatalf("%s accepted", extra)
		}
	}
	if _, ok := claudeInitTools([]byte(`{"type":"assistant"}`)); ok {
		t.Fatal("non-init line read as init")
	}
}
