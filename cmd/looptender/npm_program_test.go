package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testnpm"
	"github.com/looptender/looptender/internal/turnaudit"
)

func TestAccountAndDoctorChecksReachAnNpmProgram(t *testing.T) {
	args := []string{"--setting-sources", "", "--settings", `{"disableAllHooks":true}`, "auth", "status", "--json"}
	for name, run := range map[string]func(string, string) ([]byte, error){
		"account": func(cli, dir string) ([]byte, error) {
			return accountExec(context.Background(), cli, args, os.Environ(), dir)
		},
		"doctor": func(cli, dir string) ([]byte, error) {
			return doctorExec(context.Background(), cli, args, nil, dir)
		},
	} {
		for _, folder := range []string{"plain", "Example Person", "a,b"} {
			t.Run(name+" in "+folder, func(t *testing.T) {
				root := t.TempDir()
				program := testnpm.Install(t, filepath.Join(root, folder, "npm"), "claude", "{}", false)
				out, err := run(program.Path, root)
				calls := program.Calls(t)
				if err != nil || string(out) != "{}" || len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, args) {
					t.Errorf("err %v, output %q, calls %q, want %q", err, out, calls, args)
				}
			})
		}
	}
}

func TestTheTurnAuditRunsWithAnNpmProgram(t *testing.T) {
	f := newCheckTurnFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-20 * time.Hour)
	f.touch(t, start.Add(-48*time.Hour))
	transcripts := t.TempDir()
	writeAuditTranscript(t, transcripts, f.repo, start, [][2]string{{"thanks", "From now on I'll run the example linter before every push."}})
	turns := projectTurns([]string{transcripts}, now.Add(-24*time.Hour), now, f.memoryDir)
	if len(turns) != 1 {
		t.Fatalf("project turns %d", len(turns))
	}
	reply := `{"result":"[{\"id\":\"` + turnaudit.TurnID(turns[0]) + `\",\"commitment\":true,\"standing\":true,\"claim\":\"Run the linter before every push.\",\"cue\":\"From now on\"}]","total_cost_usd":0.01}`
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "npm"), "claude", reply, true)
	t.Setenv("PATH", filepath.Dir(program.Path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	code, out, errOut := runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts)
	proposals, err := filepath.Glob(filepath.Join(f.memoryDir, ".proposals", "turn-audit", "*.md"))
	if code != exitOK || err != nil || len(proposals) != 1 || !strings.Contains(out, "sent 1 to the model in 1 calls") {
		t.Errorf("exit %d, output %q, errors %q, proposals %q, %v", code, out, errOut, proposals, err)
	}
}
