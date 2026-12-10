//go:build unix

package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/state"
)

func TestStatusRouteAccountDescribesTheCurrentRoute(t *testing.T) {
	f := newFixture(t)
	observedAccountsDir = t.TempDir()
	t.Cleanup(func() { observedAccountsDir = "" })
	stateDir := filepath.Join(f.dir, "state")
	routeAccount := func(target string) json.RawMessage {
		t.Helper()
		if err := state.Save(stateDir, state.File{ActiveTarget: target}); err != nil {
			t.Fatal(err)
		}
		code, out, errs := f.run("status", "--json")
		if code != exitOK {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		var v struct {
			RouteAccount json.RawMessage `json:"routeAccount"`
		}
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatal(err)
		}
		return v.RouteAccount
	}
	if got := routeAccount(state.Primary); len(got) == 0 {
		t.Fatal("a BB Claude primary has no account line")
	}
	if got := routeAccount("claude-other-account"); len(got) == 0 {
		t.Fatal("a BB Claude fallback has no account line")
	}
	if got := routeAccount("codex-main"); len(got) != 0 {
		t.Fatalf("a loop on its Codex fallback described its Claude primary's account: %s", got)
	}
}
