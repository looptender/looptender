package decide

import "testing"

func TestUnreadHold(t *testing.T) {
	hold := func(d int) UnreadVerdict { return UnreadVerdict{Hold: true, Deferred: d} }
	assumed := func(d int) UnreadVerdict { return UnreadVerdict{Hold: true, AssumedUnchanged: true, Deferred: d} }
	deferred := func(d int) UnreadVerdict { return UnreadVerdict{Defer: true, Deferred: d} }
	for _, c := range []struct {
		name string
		in   UnreadInput
		want UnreadVerdict
	}{
		{"timeout not reached, nothing unread", UnreadInput{Bound: 3}, UnreadVerdict{}},
		{"timeout not reached keeps the deferrals", UnreadInput{Unread: 2, ShortestRun: 9, Deferred: 2, Bound: 3}, UnreadVerdict{Deferred: 2}},
		{"Git moved: deferrals start over", UnreadInput{Deferred: 2, GitMoved: true, Bound: 3}, UnreadVerdict{}},
		{"reached with every worktree read", UnreadInput{Reached: true, Bound: 3}, hold(0)},
		{"reached with every worktree read after deferrals", UnreadInput{Reached: true, Deferred: 2, Bound: 3}, hold(2)},
		{"reached at the first check a worktree is unread", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 3}, deferred(1)},
		{"reached at the second check in a row", UnreadInput{Reached: true, Unread: 1, ShortestRun: 2, Deferred: 1, Bound: 3}, deferred(2)},
		{"reached at the bound", UnreadInput{Reached: true, Unread: 1, ShortestRun: 3, Deferred: 2, Bound: 3}, assumed(2)},
		{"unread for long before the timeout", UnreadInput{Reached: true, Unread: 1, ShortestRun: 40, Bound: 3}, assumed(0)},
		{"worktrees taking turns spend the deferrals", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: 2, Bound: 3}, assumed(2)},
		{"one fresh and one long unread", UnreadInput{Reached: true, Unread: 2, ShortestRun: 1, Bound: 3}, deferred(1)},
		{"bound of one never defers", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 1}, assumed(0)},
		{"zero bound means the default", UnreadInput{Reached: true, Unread: 1, ShortestRun: 2, Deferred: 1}, deferred(2)},
		{"zero bound at the default", UnreadInput{Reached: true, Unread: 1, ShortestRun: 3, Deferred: 2}, assumed(2)},
		{"an unreadable or missing record grants nothing", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 3, RecordUnknown: true}, assumed(2)},
		{"an unreadable record spends the deferrals before the timeout", UnreadInput{Bound: 5, RecordUnknown: true}, UnreadVerdict{Deferred: 4}},
		{"an unreadable record spends them even when Git moved", UnreadInput{GitMoved: true, Bound: 3, RecordUnknown: true}, UnreadVerdict{Deferred: 2}},
		{"a negative count reads as none", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: -4, Bound: 3}, deferred(1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := UnreadHold(c.in); got != c.want {
				t.Fatalf("UnreadHold(%+v) = %+v, want %+v", c.in, got, c.want)
			}
			if got := UnreadDeferrals(c.in); c.want.Defer && got != c.want.Deferred-1 || !c.want.Defer && got != c.want.Deferred {
				t.Fatalf("UnreadDeferrals(%+v) = %d, disagrees with UnreadHold %+v", c.in, got, c.want)
			}
		})
	}
}

func TestUnreadDeferralsResetOnlyWhenGitMoves(t *testing.T) {
	bound := 3
	deferred, held := 0, 0
	for check := 1; check <= 40; check++ {
		v := UnreadHold(UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: deferred, Bound: bound})
		deferred = v.Deferred
		if v.Hold {
			held++
		}
		if check-held > bound-1 {
			t.Fatalf("check %d: %d deferrals without Git moving, bound %d", check, check-held, bound)
		}
	}
	if v := UnreadHold(UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: deferred, GitMoved: true, Bound: bound}); !v.Defer || v.Deferred != 1 {
		t.Fatalf("Git movement did not renew the deferrals: %+v", v)
	}
}

func TestUnreadHoldIsBoundedOverConsecutiveChecks(t *testing.T) {
	for bound := 1; bound <= MaxUnreadChecks; bound++ {
		deferred := 0
		for check := 1; ; check++ {
			v := UnreadHold(UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: deferred, Bound: bound})
			if v.Hold {
				if check > bound {
					t.Fatalf("bound %d: held at check %d", bound, check)
				}
				break
			}
			deferred = v.Deferred
			if check > MaxUnreadChecks+1 {
				t.Fatalf("bound %d: never held", bound)
			}
		}
	}
}
