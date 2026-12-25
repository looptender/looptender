package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/testturn"
)

func meteredFixture(t *testing.T) (*config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	testturn.EndAtCleanup(t, dir)
	account := filepath.Join(dir, "accounts", "example-gateway")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(account, "settings.json"), `{"apiKeyHelper":"/bin/echo `+plantedAPIKey+`","env":{"ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`)
	path := filepath.Join(dir, "looptender.yaml")
	write(path, `version: 1
loop:
  name: example-loop
  state_dir: state
  adapter: claude
  prompt: keep going
  billing: metered
  claude:
    workdir: `+dir+`
    env: {CLAUDE_CONFIG_DIR: `+account+`}
  metered:
    daily_ceiling_usd: 10
    allow:
      - {route: primary, daily_ceiling_usd: 5}
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, path
}

func runMetered(t *testing.T, vars map[string]string, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	old := ceilingChainAgent
	ceilingChainAgent = func() bool { return false }
	defer func() { ceilingChainAgent = old }()
	code := meteredRun(env{ctx: context.Background(), stdout: &out, stderr: &errb}, args, func(k string) (string, bool) { v, ok := vars[k]; return v, ok }, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	if strings.Contains(out.String()+errb.String(), plantedAPIKey) {
		t.Fatal("an output contains the planted key")
	}
	return code, out.String() + errb.String()
}

func TestOnlyAPersonApprovesMeteredRoutesAndClearsSpend(t *testing.T) {
	cfg, path := meteredFixture(t)
	approvals, _ := config.MeteredApprovalsPath()
	approved := func() bool {
		a, err := config.LoadMeteredApprovals(approvals)
		if err != nil {
			t.Fatal(err)
		}
		_, ok := a.Loops[cfg.Loop.StateDir]
		return ok
	}
	for _, v := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
		for _, args := range [][]string{{"approve", "-c", path}, {"clear", "-c", path, "--turn", "example"}} {
			if code, out := runMetered(t, map[string]string{v: "example"}, args...); code == exitOK || !strings.Contains(out, "refused, nothing changed") || approved() {
				t.Fatalf("%s %v: %d %s", v, args, code, out)
			}
		}
	}
	if code, out := runMetered(t, nil, "show", "-c", path); code != exitOK || !strings.Contains(out, config.MeteredNotApproved) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := runMetered(t, nil, "approve", "-c", path, "--dry-run"); code != exitOK || approved() {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK || !approved() || !strings.Contains(out, "primary: up to $5.00") {
		t.Fatalf("%d %s", code, out)
	}
	at := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)
	f, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error {
		cost := 1.25
		if err := f.Settle("primary", spentTurn("a", at, &cost), at); err != nil {
			return err
		}
		return f.Settle("primary", spentTurn("b", at, nil), at)
	})
	if err != nil {
		t.Fatal(err)
	}
	id := f.Turns[1].ID
	code, out := runMetered(t, nil, "show", "-c", path)
	if code != exitOK || !strings.Contains(out, "primary: at least an estimated $1.25 of $5.00, 1 turn unknown") || !strings.Contains(out, id) || !strings.Contains(out, "spend_unknown") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", f.Turns[0].ID); code == exitOK {
		t.Fatalf("a known turn was cleared: %s", out)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", id); code != exitOK {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := runMetered(t, nil, "show", "-c", path, "--json"); code != exitOK || strings.Contains(out, "spend_unknown") || !strings.Contains(out, `"estimatedSpentUsd": 1.25`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, _ := runMetered(t, map[string]string{"BB_THREAD_ID": "thr_example"}, "withdraw", "-c", path); code != exitOK || approved() {
		t.Fatal("any caller may withdraw")
	}
}

func TestValidateShowsTheMeteredAllowance(t *testing.T) {
	_, path := meteredFixture(t)
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"validate", "-c", path}, &out, &errb)
	if code != exitOK || !strings.Contains(out.String(), "metered (primary): allowed, up to an estimated $5.00 per UTC day") || !strings.Contains(errb.String(), config.MeteredNotApproved) {
		t.Fatalf("%d\n%s\n%s", code, out.String(), errb.String())
	}
	if strings.Contains(out.String()+errb.String(), plantedAPIKey) {
		t.Fatal("validate printed the key")
	}
}

func TestShowListsEarlierUnknownTurnsAndClearAnswersOneDatedAhead(t *testing.T) {
	cfg, path := meteredFixture(t)
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	f, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error {
		today, later := 4.9, 0.05
		f.Settle("primary", spentTurn("today", now.Add(-time.Hour), &today), now)
		f.Settle("removed-route", spentTurn("old", now.AddDate(0, 0, -3), nil), now)
		return f.Settle("primary", spentTurn("ahead", now.AddDate(0, 0, 400), &later), now.AddDate(0, 0, 400))
	})
	if err != nil {
		t.Fatal(err)
	}
	old, ahead := f.Turns[1].ID, f.Turns[2].ID
	_, out := runMetered(t, nil, "show", "-c", path)
	if !strings.Contains(out, "turn "+old+" on removed-route at 2026-12-11T12:00:00Z: unknown spend\n") || !strings.Contains(out, "turn "+ahead+" on primary at 2028-01-18T12:00:00Z: an estimated $0.05, dated ahead of the clock of the computer running Looptender") || !strings.Contains(out, "spend_clock_behind") {
		t.Fatal(out)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", ahead); code != exitOK || !strings.Contains(out, "its estimated $0.05 now counts on UTC day 2026-12-14") {
		t.Fatalf("%d %s", code, out)
	}
	if _, out := runMetered(t, nil, "show", "-c", path); !strings.Contains(out, "$4.95 of $5.00") || !strings.Contains(out, "spend_unknown") || strings.Contains(out, ahead) {
		t.Fatal(out)
	}
	if code, out := runMetered(t, nil, "clear", "-c", path, "--turn", old); code != exitOK {
		t.Fatal(out)
	}
	if _, out := runMetered(t, nil, "show", "-c", path); strings.Contains(out, "no turn starts") || strings.Contains(out, old) {
		t.Fatal(out)
	}
}
