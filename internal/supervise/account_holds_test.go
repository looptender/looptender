package supervise

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

const (
	northAccount = "0123456789abcdef0123456789abcdef"
	southAccount = "fedcba9876543210fedcba9876543210"
)

func holdsDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func holdsTick(t *testing.T, w *world, dir string, at time.Time) Result {
	t.Helper()
	opts := w.opts(at)
	opts.ProviderRestrictionsDir = dir
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func refusedWorld(t *testing.T, name, account string, ev evidence.Detail) (*world, *fakeAdapter) {
	t.Helper()
	w, p := declinedWorld(t, decide.ErrRestricted)
	w.cfg.Loop.Name, w.cfg.Loop.Provider, w.cfg.Loop.Account = name, "claude-code", account
	p.obs.Evidence = ev
	return w, p
}

func idleWorld(t *testing.T, name, account string) (*world, *fakeAdapter) {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.Loop.Name, w.cfg.Loop.Provider, w.cfg.Loop.Account = name, "claude-code", account
	return w, w.primary(decide.Observation{State: decide.Idle})
}

func lastHold(t *testing.T, w *world) map[string]any {
	t.Helper()
	for i := len(w.reports) - 1; i >= 0; i-- {
		if w.reports[i].Type == "await_user" {
			return w.reports[i].Data
		}
	}
	t.Fatalf("no await_user report in %s", w.reportTypes())
	return nil
}

var onHold = evidence.Detail{Source: "claude_result", Category: "restricted", Code: "account_on_hold", HTTPStatus: evidence.Number(403)}

func TestProviderHoldReportsNameTheRefusedAccount(t *testing.T) {
	dir := holdsDir(t)
	a, _ := refusedWorld(t, "orchard-export", northAccount, onHold)
	if res := holdsTick(t, a, dir, t0); res.Action != "await_user" || res.Reason != decide.RestrictedReason {
		t.Fatalf("orchard-export: %+v", res)
	}
	if data := lastHold(t, a); data["account"] != northAccount || data["hold"] != "restricted" {
		t.Fatalf("orchard-export report = %+v", data)
	}
	f, err := accounts.LoadProviderRestrictions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := accounts.ProviderRestrictionFor(f, "claude-code"); !ok || r.Account != northAccount {
		t.Fatalf("recorded = %+v %v", r, ok)
	}

	b, p := idleWorld(t, "orchard-docs", southAccount)
	if res := holdsTick(t, b, dir, t0.Add(time.Minute)); res.Action != "await_user" || res.Reason != decide.ProviderRestrictedReason || len(p.sent) != 0 {
		t.Fatalf("orchard-docs: %+v sent=%v", res, p.sent)
	}
	if data := lastHold(t, b); data["account"] != northAccount || data["hold"] != "provider_restricted" {
		t.Fatalf("orchard-docs report = %+v", data)
	}
}

func TestProviderHoldReportNamesNoAccountTheRouteDidNotState(t *testing.T) {
	dir := holdsDir(t)
	a, _ := refusedWorld(t, "orchard-export", "", onHold)
	holdsTick(t, a, dir, t0)
	if data := lastHold(t, a); data["account"] != nil {
		t.Fatalf("report = %+v", data)
	}
}

var unpaid = evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(402)}

func holdNorth(t *testing.T, dir string) {
	t.Helper()
	if err := accounts.RecordAccountHold(dir, accounts.AccountHold{Account: northAccount, Provider: "claude-code", RecordedAt: t0, Loop: "orchard-export", SetBy: accounts.HoldSetBySignal}); err != nil {
		t.Fatal(err)
	}
}

func northHeld(t *testing.T, dir string) bool {
	t.Helper()
	f, err := accounts.LoadAccountHolds(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, held := f.Holds[northAccount]
	return held
}

func TestBillingRefusalHoldsOnlyTheStatedAccount(t *testing.T) {
	dir := holdsDir(t)
	export, p := refusedWorld(t, "orchard-export", northAccount, unpaid)
	if res := holdsTick(t, export, dir, t0); res.Action != "await_user" || res.Reason != decide.RestrictedReason || res.Handoff != nil || len(p.sent) != 0 {
		t.Fatalf("the refused loop: %+v sent=%v", res, p.sent)
	}
	touched(t, export)
	if data := lastHold(t, export); data["hold"] != "restricted" || data["account"] != northAccount {
		t.Fatalf("the refused loop's report = %+v", data)
	}
	f, err := accounts.LoadAccountHolds(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h := f.Holds[northAccount]; len(f.Holds) != 1 || h.Loop != "orchard-export" || h.Provider != "claude-code" || h.SetBy != accounts.HoldSetBySignal || h.Evidence == nil || h.Evidence.Code != "billing_error" {
		t.Fatalf("holds = %+v", f.Holds)
	}
	if _, err := os.Stat(filepath.Join(dir, accounts.ProviderRestrictionsFileName)); !os.IsNotExist(err) {
		t.Fatalf("the whole provider was recorded too: %v", err)
	}

	for name, account := range map[string]string{"orchard-docs": southAccount, "orchard-site": ""} {
		w, p := idleWorld(t, name, account)
		if res := holdsTick(t, w, dir, t0.Add(time.Minute)); res.Action != "wake" || len(p.sent) != 1 {
			t.Fatalf("%s should carry on: %+v sent=%v", name, res, p.sent)
		}
	}

	same, q := idleWorld(t, "orchard-tests", northAccount)
	if res := holdsTick(t, same, dir, t0.Add(time.Minute)); res.Action != "await_user" || res.Reason != decide.AccountHeldReason || res.Handoff != nil || len(q.sent) != 0 {
		t.Fatalf("a loop on the held account: %+v sent=%v", res, q.sent)
	}
	touched(t, same)
	if data := lastHold(t, same); data["hold"] != "account_held" || data["account"] != northAccount {
		t.Fatalf("its report = %+v", data)
	}
}

func TestOtherRestrictionsStillHoldTheWholeProvider(t *testing.T) {
	for name, tc := range map[string]struct {
		account string
		ev      evidence.Detail
	}{
		"billing on a route that states no account": {"", unpaid},
		"an account on hold":                        {northAccount, onHold},
		"a bare 403":                                {northAccount, evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(403)}},
	} {
		dir := holdsDir(t)
		a, _ := refusedWorld(t, "orchard-export", tc.account, tc.ev)
		holdsTick(t, a, dir, t0)
		if northHeld(t, dir) {
			t.Errorf("%s: only the account was held", name)
		}
		b, p := idleWorld(t, "orchard-docs", southAccount)
		if res := holdsTick(t, b, dir, t0.Add(time.Minute)); res.Action != "await_user" || res.Reason != decide.ProviderRestrictedReason || len(p.sent) != 0 {
			t.Errorf("%s: orchard-docs %+v sent=%v", name, res, p.sent)
		}
	}
}

func TestLoopOnAHeldAccountIgnoresHealthyFallbacksAtALimit(t *testing.T) {
	dir := holdsDir(t)
	holdNorth(t, dir)
	w, p := declinedWorld(t, decide.ErrRateLimit)
	w.cfg.Loop.Account = northAccount
	if res := holdsTick(t, w, dir, t0); res.Action != "await_user" || res.Reason != decide.AccountHeldReason || res.Handoff != nil || len(p.sent) != 0 {
		t.Fatalf("%+v sent=%v", res, p.sent)
	}
	touched(t, w)
}

func routesOnNorthAndSouth(w *world) {
	for i := range w.cfg.FallbackSet.Candidates {
		c := &w.cfg.FallbackSet.Candidates[i]
		switch c.ID {
		case "claude-other":
			c.Account = northAccount
		case "same-account":
			c.Account, c.Group = southAccount, "claude-account-c"
		}
	}
	w.cfg.FallbackSet.Redundancy = config.Redundancy{MinHealthy: 1, Span: "candidate"}
	w.cfg.FallbackSet.Candidates[0], w.cfg.FallbackSet.Candidates[1] = w.cfg.FallbackSet.Candidates[1], w.cfg.FallbackSet.Candidates[0]
}

func probed(w *world, id string) bool {
	for _, p := range w.probes {
		if strings.HasPrefix(p, id+":") {
			return true
		}
	}
	return false
}

func TestHandoffAndProbesSkipAHeldAccount(t *testing.T) {
	dir := holdsDir(t)
	holdNorth(t, dir)
	w, p := declinedWorld(t, decide.ErrRateLimit)
	routesOnNorthAndSouth(w)
	w.probeOK["same-account"] = true
	res := holdsTick(t, w, dir, t0)
	if res.Action != "handoff" || res.Handoff == nil || res.Handoff.To != "same-account" {
		t.Fatalf("handoff: %+v", res)
	}
	if r := res.Redundancy; r == nil || slices.Contains(r.Healthy, "claude-other") || slices.Contains(r.Eligible, "claude-other") {
		t.Fatalf("a held route counts as a fallback: %+v", r)
	}
	if probed(w, "claude-other") || len(p.sent) != 0 {
		t.Fatalf("probes=%v sent=%v", w.probes, p.sent)
	}

	idle, _ := idleWorld(t, "orchard-docs", southAccount)
	routesOnNorthAndSouth(idle)
	idle.probeOK["claude-other"], idle.probeOK["codex-main"] = true, true
	holdsTick(t, idle, dir, t0)
	if probed(idle, "claude-other") || !probed(idle, "codex-main") {
		t.Fatalf("scheduled probes = %v", idle.probes)
	}
}

func TestSwitchBackSkipsAHeldAccount(t *testing.T) {
	dir := holdsDir(t)
	w, p, _ := switchBackWorld(t)
	w.cfg.Loop.Account = northAccount
	holdNorth(t, dir)
	w.probeOK["primary"] = true
	if res := holdsTick(t, w, dir, t0.Add(2*time.Hour+time.Minute)); res.Action == "switch_back" || res.Target != "claude-other" || probed(w, "primary") || len(p.sent) != 0 {
		t.Fatalf("%+v probes=%v sent=%v", res, w.probes, p.sent)
	}
	if _, cleared, err := accounts.ClearAccountHold(dir, northAccount); err != nil || !cleared {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	if res := holdsTick(t, w, dir, t0.Add(4*time.Hour)); res.Action != "switch_back" {
		t.Fatalf("after the clear: %+v", res)
	}
}

func TestPersonMoveOntoAHeldAccountIsRefused(t *testing.T) {
	dir := holdsDir(t)
	holdNorth(t, dir)
	w, _ := idleWorld(t, "orchard-docs", southAccount)
	routesOnNorthAndSouth(w)
	w.probeOK["claude-other"] = true
	if err := control.IssueMove(w.dir, control.MoveRequest{ID: "move-example", Route: "claude-other", From: state.Primary, RequestedAt: t0}, decide.PersonMoveTTL); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMove(w.dir, control.MoveRequest{ID: "move-example", Route: "claude-other", From: state.Primary, RequestedAt: t0}); err != nil {
		t.Fatal(err)
	}
	if res := holdsTick(t, w, dir, t0.Add(time.Minute)); res.Handoff != nil || res.Target != state.Primary {
		t.Fatalf("%+v", res)
	}
	for _, e := range w.reports {
		if e.Type == personMoveReason && e.Data["outcome"] == "refused" && strings.Contains(e.Text, "held after a plan or billing refusal") {
			return
		}
	}
	t.Fatalf("no refusal reported: %+v", w.reports)
}

func TestAccountHoldDryRunUnreadableAndControls(t *testing.T) {
	dir := holdsDir(t)
	dry, _ := refusedWorld(t, "orchard-export", northAccount, unpaid)
	opts := dry.opts(t0)
	opts.DryRun, opts.ProviderRestrictionsDir = true, dir
	if _, err := Tick(context.Background(), dry.cfg, opts); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatalf("a dry run wrote %v %v", left, err)
	}

	if err := os.WriteFile(filepath.Join(dir, accounts.AccountHoldsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, p := idleWorld(t, "orchard-docs", "")
	w.cfg.Loop.Provider = "codex"
	if res := holdsTick(t, w, dir, t0); res.Action != "await_user" || res.Reason != decide.AccountHoldsUnreadableReason || len(p.sent) != 0 {
		t.Fatalf("unreadable: %+v sent=%v", res, p.sent)
	}
	if data := lastHold(t, w); data["hold"] != "account_holds_unreadable" {
		t.Fatalf("report = %+v", data)
	}
	for _, tc := range []struct {
		set    func(*control.File)
		reason string
	}{
		{func(f *control.File) { f.AwaitingUser, f.Paused = false, true }, "paused"},
		{func(f *control.File) { f.Paused, f.Stop = false, true }, "stop requested; session not running"},
	} {
		if _, err := control.Update(w.dir, tc.set); err != nil {
			t.Fatal(err)
		}
		if res := holdsTick(t, w, dir, t0.Add(time.Minute)); res.Action != "none" || res.Reason != tc.reason {
			t.Fatalf("want %q: %+v", tc.reason, res)
		}
	}
}

func TestClearedAccountHoldIsNotRecordedAgainFromTheOldRefusal(t *testing.T) {
	dir := holdsDir(t)
	w, p := refusedWorld(t, "orchard-export", northAccount, unpaid)
	holdsTick(t, w, dir, t0)
	if !northHeld(t, dir) {
		t.Fatal("setup: not held")
	}
	if _, cleared, err := accounts.ClearAccountHold(dir, northAccount); err != nil || !cleared {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	holdsTick(t, w, dir, t0.Add(time.Minute))
	if northHeld(t, dir) {
		t.Fatal("a check before the resume recorded the cleared hold again")
	}
	resume(t, w)
	if res := holdsTick(t, w, dir, t0.Add(2*time.Minute)); res.Action != "reprompt" || res.Reason != decide.DeclineAcknowledgedReason || len(p.sent) != 1 || northHeld(t, dir) {
		t.Fatalf("the one try: %+v sent=%v held=%v", res, p.sent, northHeld(t, dir))
	}
	if res := holdsTick(t, w, dir, t0.Add(time.Hour)); res.Action != "await_user" || res.Reason != decide.RestrictedReason || len(p.sent) != 1 || !northHeld(t, dir) {
		t.Fatalf("refused again: %+v sent=%v held=%v", res, p.sent, northHeld(t, dir))
	}
}
