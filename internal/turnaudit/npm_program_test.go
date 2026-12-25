package turnaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testnpm"
	"github.com/looptender/looptender/internal/winbatch"
)

const npmAuditTurns = "<turn id=\"example\">\nexample turn & \"text\"\n</turn>\n"

func npmAudit(t *testing.T, folder, reply string) (testnpm.Program, string) {
	t.Helper()
	program := testnpm.Install(t, filepath.Join(t.TempDir(), folder), "claude", reply, true)
	t.Setenv("PATH", filepath.Dir(program.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	temp := filepath.Join(t.TempDir(), "Example Person & co")
	if err := os.Mkdir(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	return program, temp
}

func wantNothingLeft(t *testing.T, temp string) {
	t.Helper()
	left, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("the audit left %v", left)
	}
}

func TestTheAuditInstructsAnNpmProgram(t *testing.T) {
	for _, folder := range []string{"npm", "Example Person", "a,b & c"} {
		for name, system := range map[string]string{"turns": SystemPrompt, "memory": CoverageSystemPrompt} {
			t.Run(name+" in "+folder, func(t *testing.T) {
				program, temp := npmAudit(t, folder, `{"result":"[]","total_cost_usd":0.01}`)
				reply, err := ClaudeCLI{Model: "example-model"}.Judge(context.Background(), system, npmAuditTurns, 0.1)
				calls := program.Calls(t)
				if err != nil || reply.Text != "[]" || reply.CostUSD != 0.01 || len(calls) != 1 {
					t.Fatalf("reply %+v, err %v, calls %q", reply, err, calls)
				}
				call := calls[0]
				at := slices.Index(call.Args, "--system-prompt-file")
				if at < 0 || at+1 >= len(call.Args) {
					t.Fatalf("no instructions file in %q", call.Args)
				}
				file := call.Args[at+1]
				want := []string{"-p", "--model", "example-model", "--output-format", "json", "--tools", "", "--no-session-persistence", "--setting-sources", "", "--strict-mcp-config", "--max-budget-usd", "0.1000", "--system-prompt-file", file}
				if !reflect.DeepEqual(call.Args, want) {
					t.Errorf("arguments %q, want %q", call.Args, want)
				}
				if call.Files[file] != system || call.Stdin != npmAuditTurns {
					t.Errorf("instructions %q, input %q", call.Files[file], call.Stdin)
				}
				if filepath.Base(call.Folder) != "work" || filepath.Base(filepath.Dir(call.Folder)) != filepath.Base(filepath.Dir(file)) {
					t.Errorf("started in %q with instructions in %q", call.Folder, file)
				}
				wantNothingLeft(t, temp)
			})
		}
	}
}

func TestTheAuditRemovesItsInstructionsWhenAnNpmProgramFails(t *testing.T) {
	program, temp := npmAudit(t, "npm", "example failure")
	_, err := ClaudeCLI{Model: "example-model"}.Judge(context.Background(), SystemPrompt, npmAuditTurns, 0.1)
	if err == nil || strings.Contains(err.Error(), "example") || len(program.Calls(t)) != 1 {
		t.Errorf("err %v, calls %q", err, program.Calls(t))
	}
	wantNothingLeft(t, temp)
}

func TestTheAuditStopsAnNpmProgramThatHangs(t *testing.T) {
	program, temp := npmAudit(t, "npm", `{"result":"[]"}`)
	program.Hang(t, 40*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := ClaudeCLI{Model: "example-model"}.Judge(ctx, SystemPrompt, npmAuditTurns, 0.1)
		ended <- err
	}()
	for deadline := time.Now().Add(30 * time.Second); len(program.Calls(t)) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the program was not started")
		}
	}
	stopped := time.Now()
	cancel()
	if err := <-ended; err == nil || time.Since(stopped) > 15*time.Second {
		t.Errorf("err %v after %s, want the program stopped", err, time.Since(stopped))
	}
	wantNothingLeft(t, temp)
}

func TestTheAuditSaysWhyAnNpmProgramWasNotStarted(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only cmd.exe refuses a line break in an argument")
	}
	program, temp := npmAudit(t, "npm", `{"result":"[]"}`)
	judge := ClaudeCLI{Model: "example\nmodel"}
	if _, err := judge.Judge(context.Background(), SystemPrompt, npmAuditTurns, 0.1); !errors.Is(err, winbatch.ErrUnsafe) {
		t.Errorf("err %v, want a refusal", err)
	}
	if out := Run(context.Background(), judge, []Candidate{{}}, 0.1); out.FailedCalls != 1 || !strings.Contains(out.StartRefused, "line break") {
		t.Errorf("%+v, want the reason nothing was started", out)
	}
	if calls := program.Calls(t); len(calls) != 0 {
		t.Errorf("calls %q", calls)
	}
	wantNothingLeft(t, temp)
}
