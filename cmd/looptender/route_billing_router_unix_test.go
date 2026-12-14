//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestValidateAcceptsTheRoutersRecordedFront(t *testing.T) {
	const front = "http://127.0.0.1:47100"
	f := billingFixture(t, "", `{"env":{"ANTHROPIC_BASE_URL":"`+front+`","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`, nil)
	settings := filepath.Join(f.root, "accounts", "example-gateway", "settings.json")
	dir := filepath.Join(t.TempDir(), "router")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"entries": map[string]any{settings: map[string]any{"path": settings, "record": map[string]any{"baseUrl": front}}}})
	if err := os.WriteFile(filepath.Join(dir, "pointer-state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	old := config.RouterStateDir
	config.RouterStateDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { config.RouterStateDir = old })
	if code, out, errOut := runValidate(t, f); code != 0 || strings.Contains(out+errOut, "billing") {
		t.Fatalf("validate %d\n%s\n%s", code, out, errOut)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	_, r, out := f.run(t, successfulDoctorRun, "--offline")
	found := false
	for _, c := range r.Checks {
		if c.ID == "agent.primary.billing" && c.Status == "warning" && strings.Contains(c.Message, "router's state could not be read") {
			found = true
		}
	}
	if !found {
		t.Fatalf("doctor did not say the router state was unread:\n%s", out)
	}
}
