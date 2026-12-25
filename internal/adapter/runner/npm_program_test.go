package runner

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testnpm"
)

func TestATurnReachesAnNpmProgram(t *testing.T) {
	patientStart(t)
	done := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000aa","result":"done"}`
	for name, extra := range map[string][]string{
		"no space in an argument":       {"--verbose"},
		"a space in an argument":        {"--allowedTools", "Bash(git status)"},
		"a character cmd.exe acts on":   {"--allowedTools", "Read,Edit&more"},
		"an argument that adds a start": {"--append-system-prompt", "x&echo.>planted"},
		"JSON":                          {"--settings", `{"disableAllHooks":true}`},
		"JSON with a space":             {"--settings", `{"note": "one & two"}`},
		"an empty argument":             {"--setting-sources", ""},
	} {
		for _, folder := range []string{"plain", "Example Person", "a & b"} {
			t.Run(name+" in "+folder, func(t *testing.T) {
				root := t.TempDir()
				program := testnpm.Install(t, filepath.Join(root, folder, "npm"), "claude", done, true)
				clis := []string{program.Path}
				if bare := strings.TrimSuffix(program.Path, ".cmd"); bare != program.Path {
					clis = append(clis, bare)
				}
				for _, cli := range clis {
					before := len(program.Calls(t))
					dir := filepath.Join(root, "target-"+filepath.Base(cli))
					h := NewClaude(config.Claude{CLI: cli, Workdir: root, ExtraArgs: extra}, dir)
					if err := h.Send(context.Background(), "go & stop\nnow", adapter.ModeAuto); err != nil {
						t.Errorf("%s: send: %v", filepath.Base(cli), err)
						continue
					}
					waitFor(t, Dir(dir), Finished)
					calls := program.Calls(t)[before:]
					want := append([]string{"-p", "--output-format", "json"}, extra...)
					if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) || calls[0].Stdin != "go & stop\nnow" {
						t.Errorf("%s: calls %q, want %q", filepath.Base(cli), calls, want)
					}
					if planted, _ := filepath.Glob(filepath.Join(root, "planted*")); len(planted) != 0 {
						t.Errorf("%s: an argument ran as a command", filepath.Base(cli))
					}
				}
			})
		}
	}
}

func TestAnUnsafeArgumentIsNotStartedForAnNpmProgram(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only cmd.exe cannot take a line break")
	}
	patientStart(t)
	root := t.TempDir()
	done := `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-0000000000aa","result":"done"}`
	program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "claude", done, true)
	dir := filepath.Join(root, "target")
	if err := NewClaude(config.Claude{CLI: program.Path, Workdir: root}, dir).Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitFor(t, Dir(dir), Finished)
	before, err := Dir(dir).Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []config.Claude{
		{CLI: program.Path, Workdir: root},
		{CLI: "claude", Workdir: root, Env: map[string]string{"Path": filepath.Dir(program.Path)}},
	} {
		c.ExtraArgs = []string{"--append-system-prompt", "secret-text\n& echo.>planted"}
		err := NewClaude(c, dir).Send(context.Background(), "again", adapter.ModeAuto)
		var refused adapter.ErrNotStarted
		if !errors.As(err, &refused) || !errors.As(err, new(notSpawned)) || !strings.Contains(refused.Reason, "line break") || strings.Contains(refused.Reason, "secret-text") {
			t.Errorf("%s: err %v, want a refusal that names the line break and not the text", c.CLI, err)
		}
	}
	after, err := Dir(dir).Status()
	if err != nil || after.Phase != Finished || after.Record.StopKey != before.Record.StopKey {
		t.Errorf("the previous turn changed: %+v, %v", after, err)
	}
	if calls := program.Calls(t); len(calls) != 1 {
		t.Errorf("%d starts, want only the first turn", len(calls))
	}
}

func TestAnACPTurnReachesAnNpmProgram(t *testing.T) {
	patientStart(t)
	root := t.TempDir()
	program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "agent", "", false)
	dir := filepath.Join(root, "target")
	want := []string{"acp", "--label", "one & two"}
	a := NewAntigravity(AntigravityConfig{Command: append([]string{program.Path}, want...), Workdir: root, Profile: ACPProfileGeneric}, dir)
	if err := a.Send(context.Background(), "go", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitFor(t, Dir(dir), Finished)
	if calls := program.Calls(t); len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

func TestVersionAndLimitReadsReachAnNpmProgram(t *testing.T) {
	root := t.TempDir()
	program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "agent", "1.2.3 (Claude Code)\n", false)
	NewClaude(config.Claude{CLI: program.Path, Workdir: root}, filepath.Join(root, "claude")).version(context.Background())
	NewCursor(config.Cursor{CLI: program.Path, Workdir: root}, filepath.Join(root, "cursor")).version(context.Background())
	_, _ = readCodexLimits(context.Background(), program.Path, nil)
	var got []string
	for _, c := range program.Calls(t) {
		got = append(got, strings.Join(c.Args, " "))
	}
	if want := []string{"--version", "--version", "app-server"}; !reflect.DeepEqual(got, want) {
		t.Errorf("starts %q, want %q", got, want)
	}
}
