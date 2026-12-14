//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const keyedGatewaySettings = `{"apiKeyHelper":"/private/example/print-key never-seen","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic"}}`

func writeAccountSettings(t *testing.T, dir, settings string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRoutesAddRefusesARouteWhoseAccountDirectoryDisagrees(t *testing.T) {
	r := newRoutesFixture(t)
	account := filepath.Join(t.TempDir(), "accounts", "never-seen")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAccountSettings(t, account, keyedGatewaySettings)
	code, v, errs := r.change("add", "--id", "never-seen", "--provider", "claude-code", "--model", "example-model", "--group", "never-seen", "--enter", "headless", "--account-dir", account, "--yes")
	if code == 0 || v.Refusal == nil || v.Refusal.Code != config.BillingMismatch {
		t.Fatalf("added: %d %+v %s", code, v, errs)
	}
	if _, err := os.Stat(r.list); !os.IsNotExist(err) {
		t.Fatalf("a refused add wrote the list: %v", err)
	}
	code, v, errs = r.change("add", "--id", "never-seen", "--provider", "claude-code", "--model", "example-model", "--group", "never-seen", "--enter", "headless", "--billing", "local", "--account-dir", account, "--yes")
	if code == 0 || v.Refusal == nil || v.Refusal.Code != config.BillingMismatch {
		t.Fatalf("declared local on a remote gateway: %d %+v %s", code, v, errs)
	}
}

func TestFallbacksAddRefusesACandidateWhoseAccountDirectoryDisagrees(t *testing.T) {
	f := newAddFixture(t)
	writeAccountSettings(t, f.account("claude-b"), keyedGatewaySettings)
	code, _, errOut := f.add(t, "", "--non-interactive", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "pool-b", "--model", "example-model", "--probe-model", "example-small")
	if code == exitOK || !strings.Contains(errOut, config.BillingMismatch) {
		t.Fatalf("added: %d %s", code, errOut)
	}
	if _, err := os.Stat(f.fallbacks); !os.IsNotExist(err) {
		t.Fatalf("a refused add wrote the fallbacks file: %v", err)
	}
}

func TestALeftOutFallbackIsShownInValidateStatusAndDoctor(t *testing.T) {
	f := newAddFixture(t)
	if code, _, errOut := f.add(t, "", "--non-interactive", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "pool-b", "--model", "example-model", "--probe-model", "example-small"); code != exitOK {
		t.Fatalf("add: %d %s", code, errOut)
	}
	writeAccountSettings(t, f.account("claude-b"), keyedGatewaySettings)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.FallbackSet.Candidates) != 0 || len(cfg.RouteList.Skipped) != 1 || !strings.HasPrefix(cfg.RouteList.Skipped[0].Reason, config.BillingMismatch+":") {
		t.Fatalf("not left out: %+v %+v", cfg.FallbackSet.Candidates, cfg.RouteList.Skipped)
	}
	runIt := func(args ...string) (int, string) {
		var o, e bytes.Buffer
		code := run(context.Background(), args, &o, &e)
		return code, o.String() + e.String()
	}
	code, out := runIt("validate", "-c", f.cfg)
	if code == 0 || !strings.Contains(out, "route claude-pool-b is left out of this loop's order: declared billing subscription, but the account directory is metered") {
		t.Fatalf("validate %d:\n%s", code, out)
	}
	_, out = runIt("status", "-c", f.cfg, "--json")
	var st struct {
		BillingLeftOut []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"billingLeftOut"`
	}
	if err := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &st); err != nil || len(st.BillingLeftOut) != 1 || st.BillingLeftOut[0].ID != "claude-pool-b" || !strings.HasPrefix(st.BillingLeftOut[0].Reason, config.BillingMismatch) {
		t.Fatalf("status --json: %v %+v\n%s", err, st, out)
	}
	if _, out = runIt("status", "-c", f.cfg); !strings.Contains(out, "left out: claude-pool-b") {
		t.Fatalf("status:\n%s", out)
	}
	if _, out = runIt("doctor", "-c", f.cfg, "--offline", "--json"); !strings.Contains(out, `"routes.claude-pool-b.billing"`) {
		t.Fatalf("doctor:\n%s", out)
	}
}
