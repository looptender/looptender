//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/schedule"
)

func TestAScheduleOnTheDefaultLoginAcceptsOnlyTheRoutersRecordedFront(t *testing.T) {
	const front = "http://127.0.0.1:47100"
	home := scheduleHome(t)
	scheduleWriteSettings(t, home, `{"env":{"ANTHROPIC_BASE_URL":"`+front+`"}}`)
	newScheduleCLI(t)
	dir := filepath.Join(t.TempDir(), "router")
	old := config.RouterStateDir
	config.RouterStateDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { config.RouterStateDir = old })
	if _, refused := scheduleUsableRoute("example-large"); refused == nil || refused.Reason != schedule.ReasonRouteBillingMismatch {
		t.Fatalf("an unrecorded loopback address: %+v", refused)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(home, "settings.json")
	raw, _ := json.Marshal(map[string]any{"entries": map[string]any{settings: map[string]any{"path": settings, "record": map[string]any{"baseUrl": front}}}})
	if err := os.WriteFile(filepath.Join(dir, "pointer-state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, refused := scheduleUsableRoute("example-large"); refused != nil {
		t.Fatalf("the router's recorded front: %+v", refused)
	}
}
