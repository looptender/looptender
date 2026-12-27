package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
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
