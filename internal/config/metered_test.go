package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/looptender/looptender/internal/testpath"
)

func TestMeteredAllowance(t *testing.T) {
	const agent = "  claude:\n    workdir: /private/example/app\n    env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}\n"
	for _, tc := range []struct{ name, agent, extra, refused string }{
		{"allowed with both ceilings", agent, "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: primary, daily_ceiling_usd: 5}]}\n", ""},
		{"an allowance for a route in the order", agent, "  metered: {daily_ceiling_usd: 10, allow: [{route: example-gateway, daily_ceiling_usd: 5}]}\n", ""},
		{"no loop ceiling", agent, "  billing: metered\n  metered: {allow: [{route: primary, daily_ceiling_usd: 5}]}\n", "the loop's daily spend ceiling must be a positive amount"},
		{"no route ceiling", agent, "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: primary}]}\n", "metered route primary needs a positive daily spend ceiling"},
		{"infinite ceiling", agent, "  billing: metered\n  metered: {daily_ceiling_usd: .inf, allow: [{route: primary, daily_ceiling_usd: 5}]}\n", "the loop's daily spend ceiling must be a positive amount"},
		{"another route allowed", agent, "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: example-gateway, daily_ceiling_usd: 5}]}\n", "metered_not_allowed"},
		{"repeated", agent, "  metered: {daily_ceiling_usd: 10, allow: [{route: a, daily_ceiling_usd: 5}, {route: a, daily_ceiling_usd: 50}]}\n", "allow[1].route a is repeated"},
		{"empty", agent, "  metered: {daily_ceiling_usd: 10, allow: []}\n", "allow must list at least one route"},
		{"unknown key", agent, "  metered: {daily_ceiling_usd: 10, allow: [{route: a, daily_ceiling_usd: 5}], raise: true}\n", "field raise not found"},
		{"its own budget flag", agent + "    extra_args: [--max-budget-usd, \"500\"]\n", "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: primary, daily_ceiling_usd: 5}]}\n", "metered_own_budget"},
		{"its own budget flag, joined", agent + "    extra_args: [--max-budget-usd=500]\n", "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: primary, daily_ceiling_usd: 5}]}\n", "metered_own_budget"},
		{"the flag on a subscription loop stays as it was", agent + "    extra_args: [--max-budget-usd=500]\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(loopYAML("claude", tc.agent, tc.extra)))
			if (tc.refused == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.refused)) {
				t.Fatalf("err %v, want %q", err, tc.refused)
			}
		})
	}
}

func TestAStandardListRouteIsUsedOnlyByTheLoopThatAllowsIt(t *testing.T) {
	r, err := ParseRoutes([]byte(testpath.InText(`version: 1
routes:
  - id: never-seen-gateway
    provider: claude-code
    model: example-model
    group: never-seen-gateway
    enter: headless
    billing: metered
    account_dir: /private/example/accounts/never-seen-gateway
`, "/private")))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    model: example-model\n", "  group: example-subscription\n  metered: {daily_ceiling_usd: 10, allow: [{route: never-seen-gateway, daily_ceiling_usd: 5}]}\n")))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(cfg.Loop)
	if len(skipped) != 0 || fb == nil || fb.Candidates[0].Billing != "metered" {
		t.Fatalf("skipped %+v", skipped)
	}
}

func TestMeteredApprovalsRoundTripAndUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example", MeteredApprovalsFileName)
	want := MeteredApproval{Loop: "example-loop", DailyCeilingUSD: 10, Routes: map[string]MeteredRouteApproval{"primary": {DailyCeilingUSD: 5, AccountDir: "/private/example/a"}}}
	for _, dir := range []string{"/private/example/one", "/private/example/two"} {
		if err := ApproveMetered(path, dir, want, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := WithdrawMetered(path, "/private/example/one"); err != nil {
		t.Fatal(err)
	}
	a, err := LoadMeteredApprovals(path)
	if err != nil || len(a.Loops) != 1 || a.Loops["/private/example/two"].Routes["primary"].DailyCeilingUSD != 5 {
		t.Fatalf("%+v %v", a, err)
	}
	if err := writeFileAtomic(path, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadMeteredApprovals(path); !errors.Is(err, ErrMeteredApprovalsUnreadable) {
		t.Fatalf("err %v", err)
	}
	if err := ApproveMetered(path, "/private/example/two", want, 0); err == nil {
		t.Fatal("an unreadable file was replaced")
	}
	agent := Agent{Claude: &Claude{Env: map[string]string{"CLAUDE_CONFIG_DIR": "/private/example/a"}}}
	l := Loop{StateDir: "/private/example/two", Metered: &Metered{DailyCeilingUSD: 10, Allow: []MeteredAllow{{Route: "primary", DailyCeilingUSD: 5}}}}
	if p, refused := l.ApprovedMeteredPolicy(a, ErrMeteredApprovalsUnreadable, map[string]Agent{"primary": agent}); len(p.Routes) != 0 || !strings.HasPrefix(refused["primary"], MeteredNotApproved) {
		t.Fatalf("%+v %+v", p, refused)
	}
}

func TestAWithdrawalIsNeverLostToAnotherLoopsApproval(t *testing.T) {
	for range 20 {
		path := filepath.Join(t.TempDir(), MeteredApprovalsFileName)
		if err := ApproveMetered(path, "/private/example/one", MeteredApproval{DailyCeilingUSD: 1}, 0); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 9)
		start := make(chan struct{})
		for i := range 8 {
			wg.Go(func() {
				<-start
				errs <- ApproveMetered(path, fmt.Sprintf("/private/example/other-%d", i), MeteredApproval{DailyCeilingUSD: 1}, 0)
			})
		}
		wg.Go(func() { <-start; errs <- WithdrawMetered(path, "/private/example/one") })
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		a, err := LoadMeteredApprovals(path)
		if _, kept := a.Loops["/private/example/one"]; err != nil || kept || len(a.Loops) != 8 {
			t.Fatalf("%+v %v", a, err)
		}
	}
}

func TestAnApprovalBegunBeforeAWithdrawalDoesNotOverrideIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), MeteredApprovalsFileName)
	seen, _ := LoadMeteredApprovals(path)
	if err := WithdrawMetered(path, "/private/example/one"); err != nil {
		t.Fatal(err)
	}
	if err := ApproveMetered(path, "/private/example/one", MeteredApproval{DailyCeilingUSD: 1}, seen.Withdrawals["/private/example/one"]); !errors.Is(err, ErrMeteredWithdrawn) {
		t.Fatalf("err %v", err)
	}
	now, _ := LoadMeteredApprovals(path)
	if len(now.Loops) != 0 {
		t.Fatalf("%+v", now)
	}
	if err := ApproveMetered(path, "/private/example/one", MeteredApproval{DailyCeilingUSD: 1}, now.Withdrawals["/private/example/one"]); err != nil {
		t.Fatal(err)
	}
}
