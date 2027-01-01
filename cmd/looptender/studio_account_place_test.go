package main

import (
	"slices"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
)

func TestStudioPlaceAccounts(t *testing.T) {
	held := func(a studioAccount) studioAccount {
		a.held = true
		return a
	}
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
	openRouter := func(next string, order ...string) *studioRouterView {
		v := &studioRouterView{order: order, rooms: map[string]string{}, model: map[string]bool{}, next: next, nextState: "account"}
		for _, h := range order {
			v.rooms[h] = "open"
		}
		return v
	}
	heldRouter := func(next string, held []string, rooms map[string]string, order ...string) *studioRouterView {
		v := openRouter(next, order...)
		v.held = map[string]bool{}
		for _, h := range held {
			v.held[h] = true
		}
		for h, r := range rooms {
			v.rooms[h] = r
		}
		return v
	}
	modelRow := func(id string, used float64) studioAccount {
		a := row(id, "claude-code", 10)
		a.Windows = append(a.Windows, studioWindow{Name: "Weekly (example model)", Kind: "other", UsedPercent: pct(used)})
		return a
	}
	use := func(handle string, basis ...string) accountuse.AccountUse {
		u := accountuse.AccountUse{Handle: handle, Entries: []accountuse.AccountRef{{Handle: handle}}}
		for i, b := range basis {
			u.Loops = append(u.Loops, accountuse.LoopUse{Loop: "example-loop-" + handle + string(rune('a'+i)), Basis: b, BBThread: true})
		}
		return u
	}
	seenUse := func(handle string, ago ...time.Duration) accountuse.AccountUse {
		u := accountuse.AccountUse{Handle: handle, Entries: []accountuse.AccountRef{{Handle: handle}}}
		for i, d := range ago {
			at := now.Add(-d)
			u.Loops = append(u.Loops, accountuse.LoopUse{Loop: "example-seen-" + handle + string(rune('a'+i)), Basis: accountuse.BasisObserved, BBThread: true, ObservedAt: &at})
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
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c3", state: "account", skipped: []string{"c2"}, text: "In use: Example c1. Next in order: Example c3, after used-up Example c2."}},
			uses2: map[string]string{"c1": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:  "the account in use may be used up itself, and the first in order is next",
			items: []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 100)},
			uses:  []accountuse.AccountUse{use("c1"), use("c2", accountuse.BasisStated)},
			want:  []want{{provider: "claude-code", inUse: []string{"c2"}, basis: "loops", next: "c1", state: "account", text: "In use: Example c2. Next in order: Example c1."}},
			uses2: map[string]string{"c2": studioUseInUse, "c1": studioUseNext},
		},
		{
			name:  "no other account has room",
			items: []studioAccount{row("x1", "codex", 0), row("x2", "codex", 100)},
			uses:  []accountuse.AccountUse{use("x1", accountuse.BasisObserved), use("x2")},
			want:  []want{{provider: "codex", inUse: []string{"x1"}, basis: "loops", state: "none", skipped: []string{"x2"}, text: "In use: Example x1. Next in order: none; Example x2 used up."}},
			uses2: map[string]string{"x1": studioUseInUse},
		},
		{
			name:  "an account without a reading before any with room makes next unknown",
			items: []studioAccount{row("c1", "claude-code", 50), row("c2", "claude-code"), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", state: "unknown", text: "In use: Example c1. Next in order: unknown, no fresh reading."}},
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
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-5 * time.Minute), router: openRouter("c3", "c1", "c2", "c3")},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c2"}, basis: "loops_and_router", router: "c2", next: "c3", state: "account", text: "In use: Example c1, Example c2 (router, answered 5 min ago). Next: Example c3."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:      "a loop's own account is never next when the router answered a session elsewhere",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10), row("c3", "claude-code", 30)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			switching: &studioSwitching{On: true, serving: "c3", servingAt: now.Add(-time.Minute), router: openRouter("c2", "c1", "c2", "c3")},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c3"}, basis: "loops_and_router", router: "c3", next: "c2", state: "account", text: "In use: Example c1, Example c3 (router, answered 1 min ago). Next: Example c2."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c3": studioUseInUse, "c2": studioUseNext},
		},
		{
			name:      "a held login is passed over as login held whatever its room reads",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10), row("c3", "claude-code", 30), row("c4", "claude-code", 5)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3"), use("c4")},
			switching: &studioSwitching{On: true, router: heldRouter("c4", []string{"c2", "c3"}, map[string]string{"c3": "avoided"}, "c1", "c2", "c3", "c4")},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c4", state: "account", text: "In use: Example c1. Next: Example c4, after login held Example c2, Example c3."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c4": studioUseNext},
		},
		{
			name:      "the router alone",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-time.Minute), router: openRouter("c1", "c1", "c2")},
			want:      []want{{provider: "claude-code", inUse: []string{"c2"}, basis: "router", router: "c2", next: "c1", state: "account", text: "In use: Example c2 (router, answered 1 min ago). Next: Example c1."}},
			uses2:     map[string]string{"c2": studioUseInUse, "c1": studioUseNext},
		},
		{
			name:      "the router and a loop on the same account",
			items:     []studioAccount{row("c1", "claude-code", 20), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisStated), use("c2")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: openRouter("c2", "c1", "c2")},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops_and_router", router: "c1", next: "c2", state: "account", text: "In use: Example c1 (router, answered 1 min ago, and a loop). Next: Example c2."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseNext},
		},
		{
			name:  "99% is full by the router's threshold and is skipped",
			items: []studioAccount{row("c1", "claude-code", 40), row("c2", "claude-code", 99), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c3", state: "account", skipped: []string{"c2"}, text: "In use: Example c1. Next in order: Example c3, after used-up Example c2."}},
			uses2: map[string]string{"c1": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:  "an account past the soft threshold is passed over for one with room",
			items: []studioAccount{row("c1", "claude-code", 40), row("c2", "claude-code", 92), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c3", state: "account", text: "In use: Example c1. Next in order: Example c3, after nearly full Example c2."}},
			uses2: map[string]string{"c1": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:  "a held account is passed over whatever its room reads",
			items: []studioAccount{row("c1", "claude-code", 40), held(row("c2", "claude-code", 5)), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c3", state: "account", text: "In use: Example c1. Next in order: Example c3, after held Example c2."}},
			uses2: map[string]string{"c1": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:  "with every other account held, there is no next",
			items: []studioAccount{row("c1", "claude-code", 40), held(row("c2", "claude-code", 5))},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", state: "none", text: "In use: Example c1. Next in order: none; Example c2 held."}},
			uses2: map[string]string{"c1": studioUseInUse},
		},
		{
			name:  "with only nearly full accounts left, the first is next",
			items: []studioAccount{row("c1", "claude-code", 40), row("c2", "claude-code", 92), row("c3", "claude-code", 95)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", next: "c2", state: "account", text: "In use: Example c1. Next in order: Example c2 (nearly full)."}},
			uses2: map[string]string{"c1": studioUseInUse, "c2": studioUseNext},
		},
		{
			name:  "a model window near the limit makes next depend on the model",
			items: []studioAccount{row("c1", "claude-code", 40), modelRow("c2", 95), row("c3", "claude-code", 10)},
			uses:  []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2"), use("c3")},
			want:  []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", state: "unknown", text: "In use: Example c1. Next in order: unknown, it depends on the model."}},
			uses2: map[string]string{"c1": studioUseInUse},
		},
		{
			name:      "with switching on, next is the router's own answer, with what it passed over",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10), row("c3", "claude-code", 10), row("c4", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2"), use("c3"), use("c4")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: &studioRouterView{order: []string{"c1", "c2", "c3", "c4"}, rooms: map[string]string{"c1": "open", "c2": "full", "c3": "paused", "c4": "open"}, model: map[string]bool{}, next: "c4", nextState: "account"}},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "router", router: "c1", next: "c4", state: "account", skipped: []string{"c2"}, text: "In use: Example c1 (router, answered 1 min ago). Next: Example c4, after used-up Example c2, paused Example c3."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c4": studioUseNext},
		},
		{
			name:      "the router's next on a loop's own account is unknown",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2", accountuse.BasisObserved)},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: &studioRouterView{order: []string{"c1", "c2"}, rooms: map[string]string{"c1": "open", "c2": "open"}, model: map[string]bool{}, next: "c2", nextState: "account"}},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c2"}, basis: "loops_and_router", router: "c1", state: "unknown", text: "In use: Example c1 (router, answered 1 min ago), Example c2. Next: unknown, the router would go to an account a loop is on."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseInUse},
		},
		{
			name:      "a router whose answer depends on the model, or that reports no next, is unknown",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: &studioRouterView{order: []string{"c1", "c2"}, rooms: map[string]string{"c1": "open", "c2": "open"}, model: map[string]bool{"c2": true}, next: "c2", nextState: "account"}},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "router", router: "c1", state: "unknown", text: "In use: Example c1 (router, answered 1 min ago). Next: unknown, it depends on the model."}},
			uses2:     map[string]string{"c1": studioUseInUse},
		},
		{
			name:      "the router has not read the next login",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: &studioRouterView{order: []string{"c1", "c2"}, rooms: map[string]string{"c1": "open", "c2": "open"}, model: map[string]bool{}, nextState: "unknown"}},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "router", router: "c1", state: "unknown", text: "In use: Example c1 (router, answered 1 min ago). Next: unknown, the router has not read the next account's login."}},
			uses2:     map[string]string{"c1": studioUseInUse},
		},
		{
			name:      "an observation shows its age, the oldest when there are several",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10), row("c3", "claude-code", 10)},
			uses:      []accountuse.AccountUse{seenUse("c1", time.Hour, 3*time.Hour), seenUse("c2", 2*time.Hour), use("c3")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-time.Minute), router: openRouter("c3", "c1", "c2", "c3")},
			want:      []want{{provider: "claude-code", inUse: []string{"c1", "c2"}, basis: "loops_and_router", router: "c2", next: "c3", state: "account", text: "In use: Example c1 (seen 3 h ago), Example c2 (router, answered 1 min ago, and a loop seen 2 h ago). Next: Example c3."}},
			uses2:     map[string]string{"c1": studioUseInUse, "c2": studioUseInUse, "c3": studioUseNext},
		},
		{
			name:      "the router has nowhere to go",
			items:     []studioAccount{row("c1", "claude-code", 10), row("c2", "claude-code", 10)},
			uses:      []accountuse.AccountUse{use("c1"), use("c2")},
			switching: &studioSwitching{On: true, serving: "c1", servingAt: now.Add(-time.Minute), router: &studioRouterView{order: []string{"c1", "c2"}, rooms: map[string]string{"c1": "open", "c2": "full"}, model: map[string]bool{}, nextState: "none"}},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "router", router: "c1", state: "none", skipped: []string{"c2"}, text: "In use: Example c1 (router, answered 1 min ago). Next: none; Example c2 used up."}},
			uses2:     map[string]string{"c1": studioUseInUse},
		},
		{
			name:      "an old router answer or switching off falls back to the loops",
			items:     []studioAccount{row("c1", "claude-code", 50), row("c2", "claude-code", 30)},
			uses:      []accountuse.AccountUse{use("c1", accountuse.BasisObserved), use("c2")},
			switching: &studioSwitching{On: true, serving: "c2", servingAt: now.Add(-2 * time.Hour)},
			want:      []want{{provider: "claude-code", inUse: []string{"c1"}, basis: "loops", state: "unknown", text: "In use: Example c1. Next: unknown, the router has not said."}},
			uses2:     map[string]string{"c1": studioUseInUse},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := studioAccounts{Items: slices.Clone(c.items)}
			order := make([]string, 0, len(out.Items))
			for _, a := range out.Items {
				order = append(order, a.ID)
			}
			studioPlaceAccounts(&out, c.uses, studioLoopsRead{}, c.switching, now)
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
