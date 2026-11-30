package main

import (
	"strings"
	"testing"
)

func TestResolveCurrent(t *testing.T) {
	n := func(key, thread, state string, mod ...func(*currentNode)) currentNode {
		c := currentNode{Key: "/state/" + key, Loop: key, Thread: thread, ControlState: state}
		for _, m := range mod {
			m(&c)
		}
		return c
	}
	succ := func(to ...string) func(*currentNode) {
		return func(c *currentNode) {
			for _, k := range to {
				c.Successors = append(c.Successors, "/state/"+k)
			}
		}
	}
	superseded := func(th string) func(*currentNode) { return func(c *currentNode) { c.SupersededBy = th } }
	declared := func(th string) func(*currentNode) { return func(c *currentNode) { c.Declared = th } }
	archived := func(c *currentNode) { c.Archived = true }
	unreadable := func(c *currentNode) { c.Unreadable = "its control record could not be read" }
	inProject := func(c *currentNode) { c.Projects = []string{"/projects/example"} }
	successionUnknown := func(c *currentNode) { c.SuccessionUnknown = true }
	archiveUnreadable := func(c *currentNode) { c.Unreadable = "its archive record (archive.json) could not be read" }
	cases := []struct {
		name       string
		nodes      []currentNode
		starts     []string
		outcome    string
		current    []string
		superseded []string // "from>to:via"
		problem    string
	}{
		{"one live loop", []currentNode{n("coord", "thr_one", "enabled")}, []string{"coord"}, currentFound, []string{"coord"}, nil, ""},
		{"a succession is followed", []currentNode{n("old", "thr_old", "awaiting user", succ("new")), n("new", "thr_new", "enabled")}, []string{"old", "new"}, currentFound, []string{"new"}, []string{"old>new:succession"}, ""},
		{"a chain of three", []currentNode{n("a", "thr_a", "archived", archived, succ("b")), n("b", "thr_b", "paused", succ("c")), n("c", "thr_c", "enabled")}, []string{"a"}, currentFound, []string{"c"}, []string{"a>b:succession", "b>c:succession"}, ""},
		{"a supersession names the successor thread", []currentNode{n("old", "thr_old", "superseded", superseded("thr_new")), n("new", "thr_new", "enabled")}, []string{"old"}, currentFound, []string{"new"}, []string{"old>new:supersede"}, ""},
		{"a declaration is followed to the loop on its thread", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_new")), n("new", "thr_new", "disabled")}, []string{"old"}, currentFound, []string{"new"}, []string{"old>new:declared"}, ""},
		{"a declaration with no successor loop yet", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_new"))}, []string{"old"}, currentPending, nil, nil, ""},
		{"a succession wins over a declaration", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_other"), succ("new")), n("new", "thr_new", "enabled")}, []string{"old"}, currentFound, []string{"new"}, []string{"old>new:succession"}, ""},
		{"a declaration of the loop's own thread is no move", []currentNode{n("coord", "thr_one", "enabled", declared("thr_one"))}, []string{"coord"}, currentFound, []string{"coord"}, nil, ""},
		{"two live loops on one project", []currentNode{n("a", "thr_a", "enabled"), n("b", "thr_b", "enabled")}, []string{"a", "b"}, currentAmbiguous, []string{"a", "b"}, nil, "2 lines of work"},
		{"two loops continue one", []currentNode{n("old", "thr_old", "paused", succ("b", "c")), n("b", "thr_b", "enabled"), n("c", "thr_c", "enabled")}, []string{"old"}, currentAmbiguous, nil, nil, "continued by more than one loop: b, c"},
		{"two loops on the named successor thread", []currentNode{n("old", "thr_old", "superseded", superseded("thr_new")), n("b", "thr_new", "enabled"), n("c", "thr_new", "paused")}, []string{"old"}, currentAmbiguous, nil, nil, "more than one loop"},
		{"a successor that is not registered", []currentNode{n("old", "thr_old", "paused", succ("gone"))}, []string{"old"}, currentBroken, nil, nil, "not registered"},
		{"a cycle", []currentNode{n("a", "thr_a", "paused", succ("b")), n("b", "thr_b", "paused", succ("a"))}, []string{"a"}, currentCycle, nil, []string{"a>b:succession", "b>a:succession"}, "returns to loop a"},
		{"an unreadable loop on the chain", []currentNode{n("old", "thr_old", "paused", succ("new")), n("new", "thr_new", "", unreadable)}, []string{"old"}, currentBroken, nil, []string{"old>new:succession"}, "could not be read"},
		{"an archived line of work", []currentNode{n("done", "thr_done", "completed", archived)}, []string{"done"}, currentArchived, []string{"done"}, nil, ""},
		{"an archived loop beside a live one is not a rival", []currentNode{n("done", "thr_done", "completed", archived), n("live", "thr_live", "enabled")}, []string{"done", "live"}, currentFound, []string{"live"}, nil, ""},
		{"nothing matches", []currentNode{n("a", "thr_a", "enabled")}, nil, currentNone, nil, nil, ""},
		// F1: never "current" past a record that could not be read.
		{"an unreadable archive record on the loop asked about", []currentNode{n("coord", "thr_one", "awaiting user", archiveUnreadable, inProject)}, []string{"coord"}, currentBroken, nil, nil, "archive.json"},
		{"another loop's unreadable continued-from.json unsettles a live answer", []currentNode{n("coord", "thr_one", "enabled"), n("other", "thr_other", "enabled", successionUnknown)}, []string{"coord"}, currentBroken, []string{"coord"}, nil, "continued-from.json could not be read"},
		{"it unsettles a pending answer too", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_new")), n("other", "thr_other", "paused", successionUnknown)}, []string{"old"}, currentBroken, nil, nil, "may continue"},
		// F2: a succession whose earlier loop still supervises is not settled.
		{"a succession from a loop that is still enabled", []currentNode{n("old", "thr_old", "enabled", succ("new")), n("new", "thr_new", "enabled")}, []string{"old", "new"}, currentAmbiguous, []string{"old", "new"}, nil, "old is still enabled, so both may be supervising"},
		{"a succession from an archived loop is settled even if its control still says enabled", []currentNode{n("old", "thr_old", "enabled", archived, succ("new")), n("new", "thr_new", "enabled")}, []string{"old"}, currentFound, []string{"new"}, []string{"old>new:succession"}, ""},
		// F3: a registered loop whose configuration is gone is reported.
		{"an unavailable loop is listed beside a current one", []currentNode{n("coord", "thr_one", "enabled"), n("gone", "", "", unreadable)}, []string{"coord"}, currentFound, []string{"coord"}, nil, "1 registered loop(s) could not be read and were not considered: gone"},
		{"with nothing else found, an unavailable loop makes the answer broken, not none", []currentNode{n("gone", "", "", unreadable)}, nil, currentBroken, nil, nil, "not considered: gone"},
	}
	for _, c := range cases {
		starts := make([]string, len(c.starts))
		for i, s := range c.starts {
			starts[i] = "/state/" + s
		}
		got := resolveCurrent(c.nodes, starts)
		var cur, sup []string
		for _, r := range got.Current {
			cur = append(cur, r.Loop)
		}
		for _, s := range got.Superseded {
			sup = append(sup, s.Loop+">"+s.To.Loop+":"+s.Via)
		}
		if got.Outcome != c.outcome || strings.Join(cur, ",") != strings.Join(c.current, ",") || strings.Join(sup, ",") != strings.Join(c.superseded, ",") || (c.problem != "" && !strings.Contains(strings.Join(got.Problems, "; "), c.problem)) {
			t.Errorf("%s: got %s current=%v superseded=%v problems=%v", c.name, got.Outcome, cur, sup, got.Problems)
		}
		if c.outcome == currentPending && (len(got.Pending) != 1 || got.Pending[0].ToThread != "thr_new" || got.Pending[0].Via != viaDeclared) {
			t.Errorf("%s: pending %+v", c.name, got.Pending)
		}
	}
}
