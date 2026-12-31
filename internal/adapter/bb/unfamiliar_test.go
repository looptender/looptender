package bb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestBBCarriesAnUnfamiliarError(t *testing.T) {
	for name, c := range map[string]struct {
		log  string
		want decide.UnfamiliarError
	}{
		"a new code":        {providerError("unknown", 400, "example_new_code", nil), decide.UnfamiliarError{Code: "example_new_code"}},
		"a new category":    {providerError("example-new", 400, "", nil), decide.UnfamiliarError{Category: "example-new"}},
		"a server error":    {providerError("unknown", 502, "example_new_code", nil), decide.UnfamiliarError{}},
		"a lost connection": {providerError("connection-failed", 400, "", nil), decide.UnfamiliarError{}},
	} {
		a, _ := newFake(`{"thread":{"status":"error"}}`, "["+turnStarted+","+c.log+"]", false)
		if obs, err := a.Observe(context.Background()); err != nil || obs.ErrorClass != decide.ErrUnknown || obs.Unfamiliar != c.want {
			t.Errorf("%s: %s %+v %v", name, obs.ErrorClass, obs.Unfamiliar, err)
		}
	}
}

func TestProviderUsageReadsWindowsAndNothingElse(t *testing.T) {
	const out = `{"codex":{"status":"ok","accountEmail":"person@example.com","windows":[{"label":"5-hour limit","usedPercent":12,"resetsAt":"2026-11-09T15:00:00Z","kind":"session"},{"label":"Weekly (Opus)","usedPercent":100,"resetsAt":"2026-11-12T15:00:00Z","kind":"weekly"},{"label":"No reset","usedPercent":100}]},"claude-code":{"status":"error"}}`
	windows, err := parseProviderUsage([]byte(out), "codex", "claude-opus-example")
	if err != nil || len(windows) != 2 || windows[0].UsedPercent != 12 || !windows[0].AllModels || windows[1].AllModels {
		t.Fatalf("%+v %v", windows, err)
	}
	for _, w := range windows {
		if strings.Contains(w.Name, "@") {
			t.Fatalf("%+v", w)
		}
	}
	if windows, err := parseProviderUsage([]byte(out), "codex", "claude-sonnet-example"); err != nil || len(windows) != 1 || windows[0].UsedPercent != 12 {
		t.Fatalf("another model's window was read: %+v %v", windows, err)
	}
	const named = `{"claude-code":{"windows":[{"label":"Example","model":"opus","usedPercent":100,"resetsAt":"2026-11-12T15:00:00Z"}]}}`
	if windows, err := parseProviderUsage([]byte(named), "claude-code", "claude-opus-example"); err != nil || len(windows) != 1 || windows[0].AllModels {
		t.Fatalf("%+v %v", windows, err)
	}
	if windows, err := parseProviderUsage([]byte(named), "claude-code", "claude-sonnet-example"); err == nil {
		t.Fatalf("%+v", windows)
	}
	for name, provider := range map[string]string{"no windows": "claude-code", "a missing provider": "acp-grok"} {
		if _, err := parseProviderUsage([]byte(out), provider, ""); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	a, _ := newFake(`{"thread":{"status":"error"}}`, "["+turnStarted+"]", false)
	if _, err := a.ProviderUsage(context.Background(), "codex", ""); err == nil || err.Error() != "machine_unknown" {
		t.Errorf("a thread on an unknown machine was read: %v", err)
	}
	a.hostID = "host_example"
	if _, err := a.ProviderUsage(context.Background(), "antigravity", ""); err == nil || err.Error() != "unsupported_provider" {
		t.Errorf("%v", err)
	}
}

func TestALaterCheckReadsTheUnfamiliarCodeAgain(t *testing.T) {
	log, dir := "["+turnStarted+","+providerError("unknown", 400, "example_new_code", nil)+"]", t.TempDir()
	for check, want := range []string{"example_new_code", "example_new_code", "code not read"} {
		if check == 2 {
			log = "[]"
		}
		a, _ := newFake(`{"thread":{"status":"error"}}`, log, false)
		a.WithStateDir(dir)
		if obs, err := a.Observe(context.Background()); err != nil || obs.Unfamiliar.Code != want {
			t.Fatalf("check %d: %+v %v", check, obs.Unfamiliar, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "bb-cursor.json")); err != nil || strings.Contains(string(b), "example_new_code") || !strings.Contains(string(b), `"unfamiliar":true`) {
			t.Fatalf("check %d kept the code or lost the mark: %s %v", check, b, err)
		}
	}
}
