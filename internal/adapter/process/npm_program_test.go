package process

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testnpm"
)

func TestAnUnsafeResumeCommandIsNotStartedForAnNpmProgram(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only cmd.exe cannot take a line break")
	}
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "npm"), "resume", "", true)
	a := New(config.Process{ResumeCommand: []string{program.Path, "one\ntwo"}})
	if err := a.Send(context.Background(), "go", adapter.ModeAuto); !errors.As(err, new(adapter.ErrNotStarted)) || len(program.Calls(t)) != 0 {
		t.Errorf("err %v, calls %q, want not started", err, program.Calls(t))
	}
}
