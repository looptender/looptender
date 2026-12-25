package testturn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
)

func TestEndWaitsForTheRunnerOfATurnTheTestStarted(t *testing.T) {
	began := time.Now()
	for name, c := range map[string]struct {
		rec  runner.Record
		want string
	}{
		"its runner still lives":         {runner.Record{PID: os.Getpid(), StartedAt: began, Liveness: "lock"}, "targets/primary"},
		"its runner is gone":             {runner.Record{StartedAt: began, Liveness: "lock"}, ""},
		"a turn from before the test":    {runner.Record{PID: os.Getpid(), StartedAt: began.Add(-time.Hour), Liveness: "lock"}, ""},
		"a record dated in the future":   {runner.Record{PID: os.Getpid(), StartedAt: began.Add(time.Hour), Liveness: "lock"}, ""},
		"a record with no starting time": {runner.Record{PID: os.Getpid(), Liveness: "lock"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			turn := filepath.Join(root, "targets", "primary")
			b, _ := json.Marshal(c.rec)
			if err := os.MkdirAll(turn, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(turn, "run.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
			err := End(root, began, 20*time.Millisecond)
			if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error naming %q", err, c.want)
			}
		})
	}
}
