//go:build unix

package supervise

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

const meteredPlantedKey = "example-anthropic-key-value-0000"

func TestAMeteredClaudeStandInIsCappedRecordedAndLeaksNoKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", meteredPlantedKey)
	now := time.Now().UTC()
	if now.Hour() == 23 && now.Minute() > 50 {
		t.Skip("too close to the UTC day's end for one day's sum")
	}
	w := newWorld(t, true, false)
	bin, account := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(`{"apiKeyHelper":"/bin/echo `+meteredPlantedKey+`","env":{"ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cli, seen, asked := filepath.Join(bin, "claude"), filepath.Join(bin, "seen"), filepath.Join(bin, "asked")
	testexec.Script(t, cli, `#!/bin/sh
[ "$1" = --version ] && seen="`+asked+`" || seen="`+seen+`"
printf '%s|key=%s\n' "$*" "$ANTHROPIC_API_KEY" >> "$seen"
[ "$1" = --version ] && { echo '2.1.346 (Claude Code)'; exit; }
cat > /dev/null
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"terminal_reason":"completed","result":"done","total_cost_usd":1.25,"usage":{"input_tokens":100}}'
`)
	w.cfg.Loop.Agent = config.Agent{Adapter: "claude", Provider: "claude-code", Group: "example-gateway", Billing: "metered",
		Claude: &config.Claude{CLI: cli, Workdir: t.TempDir(), Env: map[string]string{"CLAUDE_CONFIG_DIR": account}}}
	w.cfg.Loop.Metered = &config.Metered{DailyCeilingUSD: 10, Allow: []config.MeteredAllow{{Route: "primary", DailyCeilingUSD: 2}}}
	path, _ := config.MeteredApprovalsPath()
	if err := config.ApproveMetered(path, w.dir, config.MeteredApproval{Loop: "example-loop", DailyCeilingUSD: 10,
		Routes: map[string]config.MeteredRouteApproval{"primary": {DailyCeilingUSD: 2, AccountDir: account}}}, 0); err != nil {
		t.Fatal(err)
	}
	check := func() Result {
		o := w.opts(time.Now())
		o.NewAdapter = factory.New
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	wait := func(turns int) {
		a, err := factory.New(w.cfg.Loop.Agent, w.dir, state.Primary)
		if err != nil {
			t.Fatal(err)
		}
		for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
			b, _ := os.ReadFile(seen)
			if obs, err := a.Observe(context.Background()); err == nil && obs.State == decide.Idle && strings.Count(string(b), "\n") == turns {
				return
			}
		}
		t.Fatal("the stand-in turn did not finish")
	}
	if res := check(); res.Action != "wake" {
		t.Fatalf("first %+v", res)
	}
	wait(1)
	if res := check(); res.Action != "wake" {
		t.Fatalf("second %+v", res)
	}
	wait(2)
	f, err := spendlog.Load(w.dir)
	if err != nil || len(f.Turns) == 0 || f.Turns[0].Open || f.Turns[0].CostUSD == nil || *f.Turns[0].CostUSD != 1.25 {
		t.Fatalf("%+v %v", f, err)
	}
	b, _ := os.ReadFile(seen)
	first, _, _ := strings.Cut(string(b), "\n")
	if !strings.Contains(first, "--max-budget-usd 2.00") || !strings.HasSuffix(first, "|key=") {
		t.Fatalf("the stand-in saw %q", strings.ReplaceAll(first, meteredPlantedKey, "THE PLANTED KEY"))
	}
	if b, _ := os.ReadFile(asked); string(b) != "--version|key=\n" {
		t.Errorf("the version was asked for with %q", strings.ReplaceAll(string(b), meteredPlantedKey, "THE PLANTED KEY"))
	}
	for _, root := range []string{w.dir, filepath.Dir(path)} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), meteredPlantedKey) {
					t.Errorf("%s contains the planted key", filepath.Base(p))
				}
			}
			return nil
		})
	}
}
