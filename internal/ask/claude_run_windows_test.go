package ask

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testask"
)

func npmTurn(t *testing.T, behaviour string) (testask.Program, EngineTurn) {
	t.Helper()
	program := testask.Install(t, filepath.Join(t.TempDir(), "Example Person, a & b"), behaviour)
	return program, EngineTurn{Executable: program.Path, Env: os.Environ(), Workdir: t.TempDir(), Model: "claude-haiku-5-5", Effort: "low", SystemPrompt: SystemPrompt(8), ToolNames: ToolNames(), MaxToolCalls: 8, Timeout: time.Minute, Prompt: "Question: what needs me?\nsecond line & more\n"}
}

func TestAskNpmProgramAnswersWithEveryRestriction(t *testing.T) {
	program, turn := npmTurn(t, testask.Answers)
	res := Claude{}.Run(context.Background(), turn)
	if res.Outcome != Answered || !strings.Contains(res.Text, testask.AnswerText) || res.NotStarted {
		t.Fatalf("result = %+v", res)
	}
	call := program.Call(t)
	if call.Stdin != turn.Prompt || call.Instructions != turn.SystemPrompt || slices.Contains(call.Args, "--system-prompt") {
		t.Errorf("input %q, instructions %q, arguments %q", call.Stdin, call.Instructions, call.Args)
	}
	for flag, want := range map[string]string{"--tools": "", "--setting-sources": "", "--permission-mode": "dontAsk", "--model": "claude-haiku-5-5"} {
		if i := slices.Index(call.Args, flag); i < 0 || call.Args[i+1] != want {
			t.Errorf("%s is not %q in %q", flag, want, call.Args)
		}
	}
	for _, flag := range []string{"--no-session-persistence", "--strict-mcp-config", "--disable-slash-commands"} {
		if !slices.Contains(call.Args, flag) {
			t.Errorf("no %s in %q", flag, call.Args)
		}
	}
}

func stoppedNpmTurn(t *testing.T, behaviour string, stop func(testask.Program, *EngineTurn, context.CancelFunc)) EngineResult {
	t.Helper()
	program, turn := npmTurn(t, behaviour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop(program, &turn, cancel)
	done := make(chan EngineResult, 1)
	go func() { done <- Claude{}.Run(ctx, turn) }()
	ended := testask.Watch(t, program.Call(t).Leftover)
	select {
	case res := <-done:
		if !ended() {
			t.Error("a program the turn started is still running")
		}
		return res
	case <-time.After(45 * time.Second):
		t.Fatal("the turn was not stopped")
	}
	return EngineResult{}
}

func TestAskNpmProgramIsStoppedWithEverythingItStarted(t *testing.T) {
	t.Run("another tool", func(t *testing.T) {
		res := stoppedNpmTurn(t, testask.LoadsMore, func(testask.Program, *EngineTurn, context.CancelFunc) {})
		if res.Outcome != Unknown || res.ErrorClass != "tool_restriction" || res.Text != "" {
			t.Errorf("result = %+v", res)
		}
	})
	t.Run("the person", func(t *testing.T) {
		res := stoppedNpmTurn(t, testask.KeepsRunning, func(p testask.Program, _ *EngineTurn, cancel context.CancelFunc) {
			go func() {
				for !p.Started() {
					time.Sleep(20 * time.Millisecond)
				}
				time.Sleep(time.Second)
				cancel()
			}()
		})
		if res.Outcome != Stopped {
			t.Errorf("result = %+v", res)
		}
	})
	t.Run("the time cap", func(t *testing.T) {
		res := stoppedNpmTurn(t, testask.KeepsRunning, func(_ testask.Program, turn *EngineTurn, _ context.CancelFunc) { turn.Timeout = 8 * time.Second })
		if res.Outcome != TimeCap {
			t.Errorf("result = %+v", res)
		}
	})
}
