//go:build !windows

package ask

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	fakeInitAsk   = `{"type":"system","subtype":"init","tools":["mcp__ask__snapshot","mcp__ask__record"]}`
	fakeInitBash  = `{"type":"system","subtype":"init","tools":["mcp__ask__snapshot","Bash"]}`
	fakeToolUse   = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_example","name":"mcp__ask__snapshot","input":{}}]}}`
	fakeSuccess   = `{"type":"result","subtype":"success","is_error":false,"result":"{\"parts\":[{\"t\":\"fictional answer\"}]}","total_cost_usd":0.001,"usage":{"input_tokens":10,"output_tokens":5}}`
	fakeSleepLong = "exec sleep 30"
)

func fakeClaude(t *testing.T, lines []string, tail string) EngineTurn {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("#!/bin/sh\ncat >/dev/null\n")
	for _, l := range lines {
		b.WriteString("printf '%s\\n' '" + l + "'\n")
	}
	b.WriteString(tail + "\n")
	exe := filepath.Join(dir, "claude")
	if err := os.WriteFile(exe, []byte(b.String()), 0o700); err != nil {
		t.Fatal(err)
	}
	return EngineTurn{Executable: exe, Env: []string{"PATH=/usr/bin:/bin"}, Workdir: t.TempDir(), Model: "claude-haiku-5-5", ToolNames: ToolNames(), MaxToolCalls: 8, Timeout: 20 * time.Second, Prompt: "q"}
}

func TestClaudeRunAnswersWithOnlyAsksTools(t *testing.T) {
	res := Claude{}.Run(context.Background(), fakeClaude(t, []string{fakeInitAsk, fakeToolUse, fakeSuccess}, "exit 0"))
	if res.Outcome != Answered || !strings.Contains(res.Text, "fictional answer") || res.ToolCalls != 1 || len(res.LoadedTools) != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestClaudeRunStopsATurnThatLoadsAnotherTool(t *testing.T) {
	start := time.Now()
	res := Claude{}.Run(context.Background(), fakeClaude(t, []string{fakeInitBash}, fakeSleepLong))
	if res.Outcome != Unknown || res.ErrorClass != "tool_restriction" || res.Text != "" {
		t.Fatalf("result = %+v", res)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("the turn was not stopped: %v", time.Since(start))
	}
	after := Claude{}.Run(context.Background(), fakeClaude(t, []string{fakeInitBash, fakeSuccess}, "exit 0"))
	if after.Outcome != Unknown || after.ErrorClass != "tool_restriction" || after.Text != "" {
		t.Fatalf("an answer after a forbidden tool list was kept: %+v", after)
	}
}

func TestClaudeRunRefusesAnAnswerWithoutAnInitEvent(t *testing.T) {
	res := Claude{}.Run(context.Background(), fakeClaude(t, []string{fakeSuccess}, "exit 0"))
	if res.Outcome != Unknown || res.ErrorClass != "tool_restriction" || res.Text != "" {
		t.Fatalf("result = %+v", res)
	}
}

func TestClaudeRunTimeCap(t *testing.T) {
	turn := fakeClaude(t, []string{fakeInitAsk}, fakeSleepLong)
	turn.Timeout = 300 * time.Millisecond
	if res := (Claude{}).Run(context.Background(), turn); res.Outcome != TimeCap {
		t.Fatalf("result = %+v", res)
	}
}

func TestClaudeRunToolCap(t *testing.T) {
	turn := fakeClaude(t, []string{fakeInitAsk, fakeToolUse, fakeToolUse, fakeToolUse}, fakeSleepLong)
	turn.MaxToolCalls = 1
	if res := (Claude{}).Run(context.Background(), turn); res.Outcome != ToolCap || res.ToolCalls != 3 {
		t.Fatalf("result = %+v", res)
	}
}

func TestClaudeRunStoppedByParent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	if res := (Claude{}).Run(ctx, fakeClaude(t, []string{fakeInitAsk}, fakeSleepLong)); res.Outcome != Stopped {
		t.Fatalf("result = %+v", res)
	}
}

func TestClaudeRunMissingProgramIsNotStarted(t *testing.T) {
	turn := fakeClaude(t, nil, "exit 0")
	turn.Executable = filepath.Join(t.TempDir(), "versions", "9.0.1")
	res := Claude{}.Run(context.Background(), turn)
	if res.Outcome != Unavailable || res.ErrorClass != "program" || !res.NotStarted {
		t.Fatalf("result = %+v", res)
	}
	turn = fakeClaude(t, nil, "exit 0")
	if err := os.Chmod(turn.Executable, 0o600); err != nil {
		t.Fatal(err)
	}
	res = Claude{}.Run(context.Background(), turn)
	if res.Outcome != Unavailable || res.ErrorClass != "start" || !res.NotStarted {
		t.Fatalf("result = %+v", res)
	}
}

func TestARemovedClaudeVersionIsNotCounted(t *testing.T) {
	f := newFixture(t, []Route{haiku, sonnet})
	gone := filepath.Join(t.TempDir(), "versions", "9.0.1")
	f.svc.engines = Engines{"claude-code": Claude{}}
	f.svc.accounts = func(id string) (Account, error) {
		return Account{ID: id, Label: "Example " + id, Provider: "claude-code", Executable: gone, Env: []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}}, nil
	}
	ex := f.ask(t, "what needs me?", "", "")
	if ex.Outcome != Unavailable || ex.RouteIndex != 0 || ex.ToolCalls != 0 {
		t.Fatalf("exchange = %+v", ex)
	}
	if st := f.svc.Status(); st.Today != 0 || len(st.ByAccount) != 0 {
		t.Fatalf("a turn that never started was counted: today %d, by account %+v", st.Today, st.ByAccount)
	}
}
