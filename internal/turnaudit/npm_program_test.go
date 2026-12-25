package turnaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/testnpm"
	"github.com/looptender/looptender/internal/winbatch"
)

func TestTheAuditRefusesAnNpmProgramItCannotInstruct(t *testing.T) {
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "npm"), "claude", `{"result":"[]"}`, true)
	t.Setenv("PATH", filepath.Dir(program.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	judge := ClaudeCLI{Model: "example-model"}
	_, err := judge.Judge(context.Background(), SystemPrompt, "turns", 0.1)
	calls := program.Calls(t)
	if runtime.GOOS == "windows" {
		if !errors.Is(err, winbatch.ErrUnsafe) || len(calls) != 0 {
			t.Errorf("err %v, calls %q, want a refusal", err, calls)
		}
		if out := Run(context.Background(), judge, []Candidate{{}}, 0.1); out.FailedCalls != 1 || !strings.Contains(out.StartRefused, "line break") {
			t.Errorf("%+v, want the reason nothing was started", out)
		}
		return
	}
	if err != nil || len(calls) != 1 || calls[0].Args[len(calls[0].Args)-1] != SystemPrompt {
		t.Errorf("err %v, calls %q", err, calls)
	}
}
