package runner

import (
	"context"
	"path/filepath"
	"reflect"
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
