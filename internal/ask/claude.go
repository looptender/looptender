package ask

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/proctree"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	claudeServerName = "ask"
	claudeMaxLine    = 4 << 20
	claudeMaxOutput  = 16 << 20

	claudeInstructionsName = "instructions.txt"
)

var claudeInstructionsInFile = runtime.GOOS == "windows"

type Claude struct{}

func (Claude) Provider() string { return "claude-code" }

func ClaudeToolName(tool string) string { return "mcp__" + claudeServerName + "__" + tool }

func ClaudeMCPConfig(s ToolServer) ([]byte, error) {
	server := map[string]any{"type": "stdio", "command": s.Command, "args": s.Args}
	if len(s.Env) > 0 {
		server["env"] = s.Env
	}
	return json.Marshal(map[string]any{"mcpServers": map[string]any{claudeServerName: server}})
}

func ClaudeArgv(t EngineTurn, mcpConfigPath string) []string {
	allowed := make([]string, 0, len(t.ToolNames))
	for _, name := range t.ToolNames {
		allowed = append(allowed, ClaudeToolName(name))
	}
	exe := t.Executable
	if exe == "" {
		exe = "claude"
	}
	args := []string{exe, "-p",
		"--output-format", "stream-json", "--verbose",
		"--no-session-persistence",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", mcpConfigPath,
		"--allowedTools", strings.Join(allowed, ","),
		"--permission-mode", "dontAsk",
		"--setting-sources", "",
		"--disable-slash-commands",
		"--model", t.Model,
	}
	if t.Effort != "" {
		args = append(args, "--effort", t.Effort)
	}
	if t.SystemPromptFile != "" {
		args = append(args, "--system-prompt-file", t.SystemPromptFile)
	} else if t.SystemPrompt != "" {
		args = append(args, "--system-prompt", t.SystemPrompt)
	}
	return args
}

func (c Claude) Run(ctx context.Context, t EngineTurn) EngineResult {
	cfg, err := ClaudeMCPConfig(t.Tools)
	if err != nil {
		return EngineResult{Outcome: Unknown, ErrorClass: "config", NotStarted: true}
	}
	cfgPath := filepath.Join(t.Workdir, "mcp.json")
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		return EngineResult{Outcome: Unknown, ErrorClass: "config", NotStarted: true}
	}
	defer os.Remove(cfgPath)
	if claudeInstructionsInFile && t.SystemPrompt != "" {
		t.SystemPromptFile = filepath.Join(t.Workdir, claudeInstructionsName)
		if err := os.WriteFile(t.SystemPromptFile, []byte(t.SystemPrompt), 0o600); err != nil {
			return EngineResult{Outcome: Unknown, ErrorClass: "config", NotStarted: true}
		}
	}
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = DefaultSeconds * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	argv := ClaudeArgv(t, cfgPath)
	cmd := exec.CommandContext(rctx, argv[0], argv[1:]...)
	cmd.Dir = t.Workdir
	cmd.Env = t.Env
	cmd.Stdin = strings.NewReader(t.Prompt)
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return EngineResult{Outcome: Unknown, ErrorClass: "start", NotStarted: true}
	}
	winbatch.Quote(cmd)
	tree, err := proctree.Start(cmd)
	if err != nil {
		class := "start"
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			class = "program"
		}
		return EngineResult{Outcome: Unavailable, ErrorClass: class, NotStarted: true}
	}
	defer tree.Close()
	var (
		all      bytes.Buffer
		calls    int
		overCap  bool
		restrict bool
		tools    []string
		maxCalls = t.MaxToolCalls
	)
	if maxCalls <= 0 {
		maxCalls = DefaultToolCalls
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), claudeMaxLine)
	for sc.Scan() {
		line := sc.Bytes()
		if all.Len()+len(line) < claudeMaxOutput {
			all.Write(line)
			all.WriteByte('\n')
		}
		if loaded, ok := claudeInitTools(line); ok {
			tools = loaded
			if !OnlyAskTools(loaded) {
				restrict = true
				cancel()
			}
		}
		uses, text := claudeEvent(line)
		calls += uses
		if text != "" && t.OnText != nil {
			t.OnText(text)
		}
		if calls > maxCalls+1 && !overCap {
			overCap = true
			cancel()
		}
	}
	waitErr := cmd.Wait()
	res := ClaudeResultOf(all.Bytes())
	res.ToolCalls = calls
	res.LoadedTools = tools
	switch {
	case restrict:
		res.Outcome = Unknown
		res.ErrorClass = "tool_restriction"
		res.Text = ""
	case tools == nil && res.Outcome == Answered:
		res.Outcome = Unknown
		res.ErrorClass = "tool_restriction"
		res.Text = ""
	case ctx.Err() != nil:
		res.Outcome = Stopped
	case overCap:
		res.Outcome = ToolCap
	case errors.Is(rctx.Err(), context.DeadlineExceeded):
		res.Outcome = TimeCap
	case waitErr != nil && res.Outcome == Answered:
		res.Outcome = Unknown
	}
	return res
}

func claudeInitTools(line []byte) ([]string, bool) {
	var ev struct {
		Type    string   `json:"type"`
		Subtype string   `json:"subtype"`
		Tools   []string `json:"tools"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "system" || ev.Subtype != "init" {
		return nil, false
	}
	if ev.Tools == nil {
		ev.Tools = []string{}
	}
	return ev.Tools, true
}

func OnlyAskTools(loaded []string) bool {
	for _, name := range loaded {
		if !strings.HasPrefix(name, "mcp__"+claudeServerName+"__") {
			return false
		}
	}
	return true
}

func claudeEvent(line []byte) (toolUses int, text string) {
	var ev struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "assistant" {
		return 0, ""
	}
	var b strings.Builder
	for _, c := range ev.Message.Content {
		switch c.Type {
		case "tool_use":
			toolUses++
		case "text":
			b.WriteString(c.Text)
		}
	}
	return toolUses, b.String()
}

func ClaudeResultOf(stdout []byte) EngineResult {
	res := EngineResult{Outcome: Unknown}
	for _, w := range runner.ClaudeUsageReadings(stdout) {
		res.Usage.Windows = append(res.Usage.Windows, Window{Key: w.Key, Used: w.Used, ResetsAt: w.ResetsAt, Status: w.Status})
	}
	line, ok := runner.ClaudeResultLine(stdout)
	if !ok {
		return res
	}
	r, _ := runner.ParseClaudeResult(line)
	var extra struct {
		Result       string   `json:"result"`
		TotalCostUSD *float64 `json:"total_cost_usd"`
		Usage        struct {
			Input       int64 `json:"input_tokens"`
			Output      int64 `json:"output_tokens"`
			CacheRead   int64 `json:"cache_read_input_tokens"`
			CacheCreate int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(line, &extra)
	res.Usage.InputTokens = extra.Usage.Input + extra.Usage.CacheCreate
	res.Usage.OutputTokens = extra.Usage.Output
	res.Usage.CachedTokens = extra.Usage.CacheRead
	res.Usage.ListPriceUSD = extra.TotalCostUSD
	class := r.Class()
	switch {
	case r.Refused():
		res.Outcome = Refused
	case !r.IsError && r.Subtype == "success":
		res.Outcome = Answered
		res.Text = extra.Result
	case class == decide.ErrRateLimit:
		res.Outcome = AtLimit
		res.LimitResetsAt = earliestReset(res.Usage.Windows)
	default:
		res.ErrorClass = string(class)
	}
	return res
}

func earliestReset(ws []Window) *time.Time {
	var out *time.Time
	for _, w := range ws {
		if w.ResetsAt != nil && (w.Status == "rejected" || w.Used >= 1) && (out == nil || w.ResetsAt.Before(*out)) {
			t := *w.ResetsAt
			out = &t
		}
	}
	return out
}
