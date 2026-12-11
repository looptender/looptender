package decide

import "testing"

func TestUnreadHold(t *testing.T) {
	hold := UnreadVerdict{Hold: true}
	assumed := UnreadVerdict{Hold: true, AssumedUnchanged: true}
	deferred := UnreadVerdict{Defer: true}
	for _, c := range []struct {
		name string
		in   UnreadInput
		want UnreadVerdict
	}{
		{"timeout not reached, nothing unread", UnreadInput{Bound: 3}, UnreadVerdict{}},
		{"timeout not reached, a worktree unread", UnreadInput{Unread: 2, ShortestRun: 9, Bound: 3}, UnreadVerdict{}},
		{"reached with every worktree read", UnreadInput{Reached: true, Bound: 3}, hold},
		{"reached with every worktree read after deferrals", UnreadInput{Reached: true, Deferred: 2, Bound: 3}, hold},
		{"reached at the first check a worktree is unread", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 3}, deferred},
		{"reached at the second check in a row", UnreadInput{Reached: true, Unread: 1, ShortestRun: 2, Deferred: 1, Bound: 3}, deferred},
		{"reached at the bound", UnreadInput{Reached: true, Unread: 1, ShortestRun: 3, Deferred: 2, Bound: 3}, assumed},
		{"unread for long before the timeout", UnreadInput{Reached: true, Unread: 1, ShortestRun: 40, Bound: 3}, assumed},
		{"worktrees taking turns spend the deferrals", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Deferred: 2, Bound: 3}, assumed},
		{"one fresh and one long unread", UnreadInput{Reached: true, Unread: 2, ShortestRun: 1, Deferred: 0, Bound: 3}, deferred},
		{"bound of one never defers", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 1}, assumed},
		{"zero bound means the default", UnreadInput{Reached: true, Unread: 1, ShortestRun: 2, Deferred: 1}, deferred},
		{"zero bound at the default", UnreadInput{Reached: true, Unread: 1, ShortestRun: 3, Deferred: 2}, assumed},
		{"an unreadable record grants nothing", UnreadInput{Reached: true, Unread: 1, ShortestRun: 1, Bound: 3, RecordUnknown: true}, assumed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := UnreadHold(c.in); got != c.want {
				t.Fatalf("UnreadHold(%+v) = %+v, want %+v", c.in, got, c.want)
			}
		})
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
			deferred++
			if check > MaxUnreadChecks+1 {
				t.Fatalf("bound %d: never held", bound)
			}
		}
	}
}
