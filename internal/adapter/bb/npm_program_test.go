package bb

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testnpm"
)

func TestBBAsAnNpmProgram(t *testing.T) {
	root := t.TempDir()
	reply := `{"id":"thr_example12","projectId":"proj_example1","environmentId":"env_example12"}`
	program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "bb", reply, true)
	a := New(config.BB{CLI: program.Path, Thread: "thr_example11"})
	request := SpawnRequest{Place: Place{Project: "proj_example1", Environment: "env_example12"}, Provider: "claude-code", Permission: "auto", Title: `Loop "one" & echo.>planted`, Prompt: "go\nnow"}
	if _, err := a.Spawn(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	calls := program.Calls(t)
	want := []string{"thread", "spawn", "--project", request.Project, "--environment", request.Environment, "--provider", request.Provider, "--permission-mode", request.Permission, "--title", request.Title, "--prompt-file", "-", "--json"}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) || calls[0].Stdin != request.Prompt {
		t.Errorf("calls %q, want %q", calls, want)
	}
	if a.CLIPath() != program.Path {
		t.Errorf("recorded program %q, want %q", a.CLIPath(), program.Path)
	}
	if runtime.GOOS != "windows" {
		return
	}
	request.Title = "one\ntwo"
	if _, err := a.Spawn(context.Background(), request); !errors.Is(err, ErrSpawnNotStarted) {
		t.Errorf("spawn with a line break in its title: %v, want not started", err)
	}
	if err := a.SetModel(context.Background(), "one\ntwo", ""); !errors.As(err, new(adapter.ErrNotStarted)) {
		t.Errorf("a line break in a model: %v, want not started", err)
	}
	if n := len(program.Calls(t)); n != 1 {
		t.Errorf("%d starts, want 1", n)
	}
}
