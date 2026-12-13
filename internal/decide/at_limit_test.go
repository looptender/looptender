package decide

import (
	"testing"
	"time"
)

func TestNextAtLimit(t *testing.T) {
	codexB := LimitRoute{ID: "codex-b", Provider: "codex", Model: "gpt-5.3-codex"}
	claudeA := LimitRoute{ID: "claude-a", Provider: "claude-code", Model: "claude-opus-5-5", NewThread: true}
	codexOff := LimitRoute{ID: "codex-c", Provider: "codex", Disabled: true}
	on := Control{Enabled: true}
	base := func(list string, routes ...LimitRoute) LimitFacts {
		f := LimitFacts{Control: on, List: list, FailoverOn: []string{"rate_limit"}, Provider: "codex", Routes: routes, Meets: true, Reading: true, NewThreadsMax: 3}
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
		{"standard list, another provider in a new thread", base("standard", claudeA, codexB), AtLimit{Kind: AtLimitNext, Route: claudeA, OtherProvider: true, NewConversation: true}},
		{"order follows health", with(base("standard", claudeA, codexB), func(f *LimitFacts) { f.Healthy = []string{"codex-b"} }), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"new-thread cap spent skips to the next ready route", with(base("standard", claudeA, codexB), func(f *LimitFacts) { f.NewThreadsUsed = 3 }), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"new-thread cap spent and no other route holds", with(base("standard", claudeA), func(f *LimitFacts) { f.NewThreadsUsed = 3 }), AtLimit{Kind: AtLimitHolds, Why: AtLimitWhyNewThreadCap}},
		{"new-thread attempt pending holds", with(base("own", codexB), func(f *LimitFacts) { f.NewThreadPending = true }), AtLimit{Kind: AtLimitHolds, Why: AtLimitWhyNewThreadOpen}},
		{"no list", base("none"), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"empty list", base("own"), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyListEmpty}},
		{"default order unreadable", with(base("standard"), func(f *LimitFacts) { f.ListUnreadable = true }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyListUnread}},
		{"every route off", base("own", codexOff), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyAllOff}},
		{"every other route shares this route's group", with(base("own"), func(f *LimitFacts) { f.SameGroup = 2 }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhySameGroup}},
		{"BB thread: only a headless route, not usable here", with(base("standard"), func(f *LimitFacts) { f.Skipped = 1 }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNotHere}},
		{"headless loop: that route is next", base("standard", codexB), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"a long wait window still names the move", with(base("own", codexB), func(f *LimitFacts) { f.WaitIfResetWithin = 48 * time.Hour }), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"handoff off", with(base("own", codexB), func(f *LimitFacts) { f.FailoverOn = []string{"server"} }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyHandoffOff}},
		{"handoff off with no list keeps the list reason", with(base("none"), func(f *LimitFacts) { f.FailoverOn = nil }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"no route passed its check", with(base("own", codexB), func(f *LimitFacts) { f.Healthy, f.Meets = nil, false }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoneReady}},
		{"fewer ready than redundancy needs", with(base("own", codexB), func(f *LimitFacts) { f.Meets = false }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyTooFewReady}},
		{"switch_at moves early", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt = 0.85 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlySwitchAt, EarlyAt: 85}},
		{"reserve moves early", with(base("own", codexB), func(f *LimitFacts) { f.Reserve = 0.2 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlyReserve, EarlyAt: 80}},
		{"the earlier of switch_at and reserve", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt, f.Reserve = 0.9, 0.15 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlyReserve, EarlyAt: 85}},
		{"no usage reading, no early move", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt, f.Reading = 0.85, false }), AtLimit{Kind: AtLimitNext, Route: codexB}},
		{"switch_at near 100% never shows 100", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt = 0.997 }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlySwitchAt, EarlyAt: 99}},
		{"switch_at with handoff off still moves early", with(base("own", codexB), func(f *LimitFacts) { f.SwitchAt, f.FailoverOn = 0.9, nil }), AtLimit{Kind: AtLimitNext, Route: codexB, Early: AtLimitEarlySwitchAt, EarlyAt: 90, Why: AtLimitWhyHandoffOff}},
		{"switch_at with no route waits", with(base("none"), func(f *LimitFacts) { f.SwitchAt = 0.9 }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList}},
		{"router flag is carried", with(base("none"), func(f *LimitFacts) { f.Router = true }), AtLimit{Kind: AtLimitWaits, Why: AtLimitWhyNoList, Router: true}},
		{"paused is held", with(base("own", codexB), func(f *LimitFacts) { f.Control.Paused = true }), AtLimit{Kind: AtLimitHeld}},
		{"awaiting a person is held", with(base("own", codexB), func(f *LimitFacts) { f.Control.AwaitingUser = true }), AtLimit{Kind: AtLimitHeld}},
		{"stop wins over held", with(base("own", codexB), func(f *LimitFacts) { f.Control.AwaitingUser, f.Control.Stop = true, true }), AtLimit{Kind: AtLimitStopped}},
		{"disabled", with(base("own", codexB), func(f *LimitFacts) { f.Control.Enabled = false }), AtLimit{Kind: AtLimitStopped, Why: AtLimitWhyDisabled}},
		{"completed", with(base("own", codexB), func(f *LimitFacts) { f.Control.Completed = true }), AtLimit{Kind: AtLimitStopped, Why: AtLimitWhyCompleted}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NextAtLimit(tt.in); got != tt.want {
				t.Fatalf("NextAtLimit() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestNextAtLimitAgreesWithDecide(t *testing.T) {
	for _, failover := range [][]string{nil, {"rate_limit"}} {
		for _, meets := range []bool{false, true} {
			for _, wait := range []time.Duration{0, 30 * time.Minute, 48 * time.Hour} {
				f := LimitFacts{Control: Control{Enabled: true}, List: "own", FailoverOn: failover, Routes: []LimitRoute{{ID: "codex-b", Provider: "codex"}}, Healthy: []string{"codex-b"}, Meets: meets, WaitIfResetWithin: wait, NewThreadsMax: 3}
				in := Input{Control: f.Control, InWindow: true, MaxReprompts: 1, Obs: Observation{State: Error, ErrorClass: ErrRateLimit},
					Failover: Failover{Eligible: len(failover) > 0, Available: meets, ResetIn: max(atLimitHypotheticalReset, wait+time.Minute), WaitIfResetWithin: wait}}
				if handoff, next := Decide(in).Action == Handoff, NextAtLimit(f).Kind == AtLimitNext; handoff != next {
					t.Fatalf("failover %v meets %v wait %v: Decide hands off %v, line says next %v", failover, meets, wait, handoff, next)
				}
			}
		}
	}
}
