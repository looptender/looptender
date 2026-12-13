package decide

import "testing"

func TestNextAtLimit(t *testing.T) {
	codexB := LimitRoute{ID: "codex-b", Provider: "codex", Model: "gpt-5.3-codex", Enter: "headless"}
	claudeA := LimitRoute{ID: "claude-a", Provider: "claude-code", Model: "claude-opus-5-5", Enter: "new_conversation"}
	codexOff := LimitRoute{ID: "codex-c", Provider: "codex", Enter: "headless", Disabled: true}
	handoff := []string{"rate_limit"}
	base := func(list string, routes ...LimitRoute) LimitFacts {
		f := LimitFacts{List: list, FailoverOn: handoff, Provider: "codex", Routes: routes, Meets: true}
		for _, r := range routes {
			if !r.Disabled {
				f.Healthy = append(f.Healthy, r.ID)
			}
		}
		return f
	}
	with := func(f LimitFacts, edit func(*LimitFacts)) LimitFacts {
		edit(&f)
		return f
	}
	tests := []struct {
		name string
		in   LimitFacts
		want AtLimit
	}{
		{"own list, same provider", base("own", codexB), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"standard list, first ready route is another provider in a new conversation", base("standard", claudeA, codexB), AtLimit{Kind: AtLimitNext, Route: claudeA, OtherProvider: true, NewConversation: true}},
		{"standard list, order follows health not position", with(base("standard", claudeA, codexB), func(f *LimitFacts) { f.Healthy = []string{"codex-b"} }), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"no list", base("none"), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"empty list", base("own"), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyListEmpty}},
		{"standard list unreadable", with(base("standard"), func(f *LimitFacts) { f.ListUnreadable = true }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyListUnread}},
		{"every route off", base("own", codexOff), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyAllOff}},
		{"held", with(base("own", codexB), func(f *LimitFacts) { f.Held = true }), AtLimit{Kind: AtLimitHeld}},
		{"stopped wins over held", with(base("own", codexB), func(f *LimitFacts) { f.Held, f.Stopped = true, true }), AtLimit{Kind: AtLimitStopped}},
		{"handoff off", with(base("own", codexB), func(f *LimitFacts) { f.FailoverOn = []string{"server"} }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyHandoffOff}},
		{"handoff off with no list keeps the list reason", with(base("none"), func(f *LimitFacts) { f.FailoverOn = nil }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"no route passed its check", with(base("own", codexB), func(f *LimitFacts) { f.Healthy, f.Meets = nil, false }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoneReady}},
		{"fewer ready routes than redundancy needs", with(base("own", codexB), func(f *LimitFacts) { f.Meets = false }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyTooFewReady}},
		{"switch_at moves before the limit", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt = 0.85 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlySwitchAt, EarlyAt: 85}},
		{"reserve moves before the limit", with(base("own", codexB), func(f *LimitFacts) { f.Reserve = 20 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlyReserve, EarlyAt: 80}},
		{"the earlier of switch_at and reserve", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt, f.Reserve = 0.9, 15 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlyReserve, EarlyAt: 85}},
		{"switch_at with handoff off still moves early", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt, f.FailoverOn = 0.9, nil }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlySwitchAt, EarlyAt: 90, Why: AtLimitWhyHandoffOff}},
		{"switch_at with no route waits", with(base("none"), func(f *LimitFacts) { f.SwitchAt = 0.9 }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"same-provider router on, then next route", with(base("own", codexB), func(f *LimitFacts) { f.Router, f.Provider = true, "claude-code" }), AtLimit{Kind: AtLimitNext, Route: codexB, OtherProvider: true, Router: true}},
		{"same-provider router on, no list", with(base("none"), func(f *LimitFacts) { f.Router = true }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList, Router: true}},
		{"BB thread: the standard list's headless route is not usable here", with(base("standard"), func(f *LimitFacts) { f.Skipped = 1 }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNotHere}},
		{"headless loop: the same headless route is next", base("standard", codexB), AtLimit{Kind: AtLimitNext, Route: codexB}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NextAtLimit(tt.in); got != tt.want {
				t.Fatalf("NextAtLimit() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
