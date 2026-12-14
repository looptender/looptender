//go:build darwin || linux

package main

import (
	"slices"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestSubscriptionSwitchingNeverTakesAMeteredOrLocalAccount(t *testing.T) {
	cat := accounts.File{Entries: []accounts.Entry{
		{ID: "sub", Label: "example-subscription", Provider: "claude-code", Mode: "explicit_directory", Directory: "/private/example/accounts/sub"},
		{ID: "gw", Label: "example-gateway", Provider: "claude-code", Mode: "explicit_directory", Directory: "/private/example/accounts/gw", Billing: "metered", KeySource: accounts.KeySourceKeychainHelper},
		{ID: "loc", Label: "example-local", Provider: "claude-code", Mode: "explicit_directory", Directory: "/private/example/accounts/loc", Billing: "local"},
	}}
	ids := func(es []accounts.Entry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.ID)
		}
		return out
	}
	if got := ids(routerAllEntries(cat)); !slices.Equal(got, []string{"sub"}) {
		t.Fatalf("router's default set: %v", got)
	}
	if got := ids(routerSetEntries(cat)); !slices.Equal(got, []string{"sub"}) {
		t.Fatalf("router account add/list: %v", got)
	}
	order, subs, _ := routerSubscriptions(cat, []string{"sub", "gw", "loc"}, "/private/example/home", "claude-code", "codex")
	if !slices.Equal(order, []string{"sub"}) || len(subs) != 1 {
		t.Fatalf("a metered or local entry named in the set was switched to: %v", order)
	}
	for _, c := range routerDefaultLoginCandidates(cat, "/private/example/home") {
		if c.ID != "sub" {
			t.Fatalf("Studio offered %s as the default login to switch", c.ID)
		}
	}
}
