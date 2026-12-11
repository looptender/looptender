package main

import (
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
)

func TestStudioPlaceAccounts(t *testing.T) {
	now := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	pct := func(v float64) *float64 { return &v }
	row := func(id, provider string, used ...float64) studioAccount {
		a := studioAccount{ID: id, Label: "Example " + id, Provider: provider, State: "reported", Windows: []studioWindow{}}
		for _, u := range used {
			a.Windows = append(a.Windows, studioWindow{Name: "Weekly", UsedPercent: pct(u)})
		}
		if len(used) == 0 {
			a.State = "unavailable"
		}
		return a
	}
	use := func(handle string, basis ...string) accountuse.AccountUse {
		u := accountuse.AccountUse{Handle: handle, Entries: []accountuse.AccountRef{{Handle: handle}}}
		for i, b := range basis {
			u.Loops = append(u.Loops, accountuse.LoopUse{Loop: "example-loop-" + handle + string(rune('a'+i)), Basis: b, BBThread: true})
		}
		return u
	}
	type want struct {
		provider string
		inUse    []string
		basis    string
		router   string
		next     string
		state    string
		skipped  []string
		text     string
	}
	cases := []struct {
		name      string
		items     []studioAccount
		uses      []accountuse.AccountUse
		switching *studioSwitching
		want      []want
		uses2     map[string]string
	}{
		{
			name:  "nothing observed stays unknown",
			items: []studioAccount{row("c1", "claude-code", 100), row("c2", "claude-code", 32), row("x1", "codex", 0)},
			uses:  []accountuse.AccountUse{use("c1"), use("c2"), use("x1")},
			want: []want{
				{provider: "claude-code", inUse: []string{}, basis: "unknown", state: "unknown", text: "In use: unknown. Next: unknown."},
				{provider: "codex", inUse: []string{}, basis: "unknown", state: "unknown", text: "In use: unknown. Next: unknown."},
			},
			uses2: map[string]string{},
		},
		{
			name:  "a used-up account in between is skipped and named, the order unchanged",
			items: []studioAccount{row("c1", "claude-code", 40), row("c2", "claude-code", 100), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c3", state: "account", skipped: []string{"c2"}, text: "In use: Example c1. Next: Example c3, after used-up Example c2."}},
			uses2: map[string]string{"c1": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:  "the account in use may be used up itself, and the first in order is next",
			items: []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 100)},
			uses:  []accountuse.AccountUse{use("c1"), use("c2", accountuse.BasisStated)},
			want:  []want{{provider: "claude-code", inUse: []string{"c2"}, basis: "loops", next: "c1", state: "account", text: "In use: Example c2. Next: Example c1."}},
			uses2: map[string]string{"c2": studioUseInUse, "c1": studioUseNext},
		},
		{
			name:  "no other account has room",
			items: []studioAccount{row("x1", "codex", 0), row("x2", "codex", 100)},
			uses:  []accountuse.AccountUse{use("x1", accountuse.BasisObserved), use("x2")},
			want:  []want{{provider: "codex", inUse: []string{"x1"}, basis: "loops", state: "none", skipped: []string{"x2"}, text: "In use: Example x1. Next: none; Example x2 used up."}},
			uses2: map[string]string{"x1": studioUseInUse},
		},
		{
			name:  "an account without a reading before any with room makes next unknown",
			items: []studioAccount{row("c1", "claude-code", 50), row("c2", "claude-code"), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", state: "unknown", text: "In use: Example c1. Next: unknown, no fresh reading."}},
			uses2: map[string]string{"c1": studioUseInUse},
		},
		{
			name:  "an assumed or unknown loop says nothing",
			items: []studioAccount{row("c1", "claude-code", 50), row("c2", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisUnknown, "assumed"), use("c2")},
			want:  []want{{provider: "claude-code", inUse: []string{}, basis: "unknown", state: "unknown", text: "In use: unknown. Next: unknown."}},
			uses2: map[string]string{},
		},
		{
			name:      "with switching on, the router's recent answer sits beside the loops' accounts",
			items:     []studioAccount{row("c1", "claude-code", 100), row("c2", "claude-code", 30), row("c3", "claude-code", 5)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-5 * time.Minute)},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c2"}, basis: "loops_and_router", router: "c2", next: "c3", state: "account", text: "In use: Example c1, Example c2 (router). Next: Example c3."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:      "a loop's own account is never next when the router answered a session elsewhere",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10), row("c3", "claude-code", 30)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			switching: &studioSwitching{On: true, serving: "c3", servingAt: now.Add(-time.Minute)},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c3"}, basis: "loops_and_router", router: "c3", next: "c2", state: "account", text: "In use: Example c1, Example c3 (router). Next: Example c2."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c3": studioUseInUse, "c2": studioUseNext},
		},
		{
			name:      "the router alone",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-time.Minute)},
			want:      []want{{provider: "claude-code", inUse: []string{"c2"}, basis: "router", router: "c2", next: "c1", state: "account", text: "In use: Example c2 (router). Next: Example c1."}},
			uses2:     map[string]string{"c2": studioUseInUse, "c1": studioUseNext},
		},
		{
			name:      "the router and a loop on the same account",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisStated), use("c2")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute)},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops_and_router", router: "c1", next: "c2", state: "account", text: "In use: Example c1 (router, and a loop). Next: Example c2."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseNext},
		},
		{
			name:      "an old router answer or switching off falls back to the loops",
			items:     []studioAccount{row("c1", "claude-code", 50), row("c2", "claude-code", 30)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-2 * time.Hour)},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c2", state: "account", text: "In use: Example c1. Next: Example c2."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseNext},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := studioAccounts{Items: slices.Clone(c.items)}
			order := make([]string, 0, len(out.Items))
			for _, a := range out.Items {
				order = append(order, a.ID)
			}
			studioPlaceAccounts(&out, c.uses, c.switching, now)
			for i, a := range out.Items {
				if a.ID != order[i] {
					t.Fatalf("the order changed: %v", out.Items)
				}
				if a.Use != c.uses2[a.ID] {
					t.Errorf("%s use %q, want %q", a.ID, a.Use, c.uses2[a.ID])
				}
			}
			if len(out.Providers) != len(c.want) {
				t.Fatalf("providers: %+v", out.Providers)
			}
			for i, w := range c.want {
				p := out.Providers[i]
				if p.Provider != w.provider || !slices.Equal(p.InUse, w.inUse) || p.InUseBasis != w.basis || p.Router != w.router || p.Next != w.next || p.NextState != w.state || !slices.Equal(p.Skipped, w.skipped) || p.Text != w.text {
					t.Errorf("provider %d: %+v, want %+v", i, p, w)
				}
			}
		})
	}
}
