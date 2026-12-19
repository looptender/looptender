package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
)

func TestProviderRestrictionClearPersonOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	if err := accounts.RecordProviderRestriction(dir, accounts.ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0,
		Loop:       "example-loop",
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		key  string
		val  string
	}{
		{"bb thread", "BB_THREAD_ID", "thr_example_agent"},
		{"supervised loop", control.SupervisedLoopVar, "/example/state"},
		{"legacy supervised loop", "KEEPGOING_SUPERVISED_LOOP", "/example/state"},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Setenv("BB_THREAD_ID", "")
			t.Setenv(control.SupervisedLoopVar, "")
			t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
			t.Setenv(tc.key, tc.val)
			var out, errOut bytes.Buffer
			e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
			code := accountsCommand(e, []string{"clear-restriction", "--directory", dir, "--provider", "claude-code"}, nil)
			if code != exitFailed || !strings.Contains(errOut.String(), "only a person") {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
			f, err := accounts.LoadProviderRestrictions(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := accounts.ProviderRestrictionFor(f, "claude-code"); !ok {
				t.Fatal("restriction was cleared by refused caller")
			}
		})
	}

	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")

	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	if code := accountsCommand(e, []string{"clear-restriction", "--directory", dir}, nil); code != exitUsage {
		t.Fatalf("missing provider: code=%d stderr=%q", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := accountsCommand(e, []string{"clear-restriction", "--directory", dir, "--provider", "claude", "--json"}, nil); code != exitOK {
		t.Fatalf("clear json: code=%d stderr=%q", code, errOut.String())
	}
	var got providerRestrictionClearOut
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, out.String())
	}
	if got.Outcome != "cleared" || got.Provider != "claude-code" || got.RecordedAt == nil || !got.RecordedAt.Equal(t0) {
		t.Fatalf("got = %+v", got)
	}

	out.Reset()
	errOut.Reset()
	if code := accountsCommand(e, []string{"clear-restriction", "--directory", dir, "--provider", "claude-code"}, nil); code != exitOK {
		t.Fatalf("second clear: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "No provider-wide restriction is recorded for claude-code") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}

	if err := os.WriteFile(filepath.Join(dir, accounts.ProviderRestrictionsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := accountsCommand(e, []string{"clear-restriction", "--directory", dir, "--provider", "claude-code"}, nil); code != exitFailed {
		t.Fatalf("corrupt store: code=%d stderr=%q", code, errOut.String())
	}
}

func TestProviderRestrictionStatusTextAndJSON(t *testing.T) {
	acctDir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(acctDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prev := providerRestrictionsAccountsDir
	providerRestrictionsAccountsDir = acctDir
	t.Cleanup(func() { providerRestrictionsAccountsDir = prev })

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ev := evidence.Detail{
		Source:     "claude_result",
		Category:   "restricted",
		Code:       "account_on_hold",
		HTTPStatus: evidence.Number(403),
	}
	if err := accounts.RecordProviderRestriction(acctDir, accounts.ProviderRestriction{
		Provider:   "claude-code",
		RecordedAt: t0,
		Loop:       "loop-a",
		Evidence:   &ev,
	}); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(stateDir, func(f *control.File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Version: 1,
		Loop: config.Loop{
			Name:     "loop-b",
			StateDir: stateDir,
			Agent:    config.Agent{Adapter: "bb", Provider: "claude-code", BB: &config.BB{Thread: "thr_example_b"}},
		},
	}

	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	if code := status(e, cfg, t0.Add(time.Minute), false, time.Hour); code != exitOK {
		t.Fatalf("status text: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "provider:  claude-code restricted since 2026-06-01T12:00:00Z") || !strings.Contains(out.String(), "looptender accounts clear-restriction --provider claude-code") {
		t.Fatalf("status text missing provider restriction:\n%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := status(e, cfg, t0.Add(time.Minute), true, time.Hour); code != exitOK {
		t.Fatalf("status json: code=%d stderr=%q", code, errOut.String())
	}
	var parsed struct {
		ProviderRestriction *providerRestrictionStatus `json:"providerRestriction"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal status json: %v", err)
	}
	if parsed.ProviderRestriction == nil || !parsed.ProviderRestriction.Active || parsed.ProviderRestriction.Provider != "claude-code" || parsed.ProviderRestriction.Evidence == nil || parsed.ProviderRestriction.Evidence.Code != "account_on_hold" {
		t.Fatalf("parsed = %+v", parsed.ProviderRestriction)
	}

	cfgCodex := &config.Config{
		Version: 1,
		Loop: config.Loop{
			Name:     "loop-codex",
			StateDir: stateDir,
			Agent:    config.Agent{Adapter: "bb", Provider: "codex", BB: &config.BB{Thread: "thr_example_x"}},
		},
	}
	out.Reset()
	errOut.Reset()
	if code := status(e, cfgCodex, t0.Add(time.Minute), true, time.Hour); code != exitOK {
		t.Fatalf("codex status json: code=%d stderr=%q", code, errOut.String())
	}
	parsed.ProviderRestriction = nil
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.ProviderRestriction != nil {
		t.Fatalf("codex loop should not show claude-code restriction: %+v", parsed.ProviderRestriction)
	}

	if err := os.WriteFile(filepath.Join(acctDir, accounts.ProviderRestrictionsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := status(e, cfgCodex, t0.Add(time.Minute), false, time.Hour); code != exitOK {
		t.Fatalf("corrupt status text: code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "provider:  restriction record unreadable") {
		t.Fatalf("expected unreadable warning in status:\n%s", out.String())
	}
}
