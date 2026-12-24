package report

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/testnpm"
)

func TestABBPushReachesAnNpmProgramAsWritten(t *testing.T) {
	t.Setenv("BB_CLI", "")
	for _, body := range []string{"two words", "x&echo.>planted", `said "one" & "two"`} {
		t.Run(body, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			program := testnpm.Install(t, filepath.Join(root, "Example Person", "npm"), "bb", "{}", false)
			args := []string{"push-notifications", "send", "--title", "Loop: example", "--body", body}
			_, err := bbPushRun(context.Background(), program.Path, maxBBPushReply, args...)
			calls := program.Calls(t)
			if err != nil || len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, args) {
				t.Errorf("err %v, calls %q, want %q", err, calls, args)
			}
			if planted, _ := filepath.Glob(filepath.Join(root, "planted*")); len(planted) != 0 {
				t.Error("the text of a notice ran as a command")
			}
		})
	}
}
