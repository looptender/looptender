package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestResolveCurrent(t *testing.T) {
	n := func(key, thread, state string, mod ...func(*currentNode)) currentNode {
		c := currentNode{Key: "/state/" + key, Loop: key, Thread: thread, Configured: thread, Route: "primary", ControlState: state, Supervising: state == "enabled"}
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
	archived := func(c *currentNode) { c.Archived, c.Supervising = true, false }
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
		superseded []string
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
		{"an unreadable archive record on the loop asked about", []currentNode{n("coord", "thr_one", "awaiting user", archiveUnreadable, inProject)}, []string{"coord"}, currentBroken, nil, nil, "archive.json"},
		{"another loop's unreadable continued-from.json unsettles a live answer", []currentNode{n("coord", "thr_one", "enabled"), n("other", "thr_other", "enabled", successionUnknown)}, []string{"coord"}, currentBroken, []string{"coord"}, nil, "continued-from.json could not be read"},
		{"it unsettles a pending answer too", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_new")), n("other", "thr_other", "paused", successionUnknown)}, []string{"old"}, currentBroken, nil, nil, "may continue"},
		{"a succession from a loop that is still enabled", []currentNode{n("old", "thr_old", "enabled", succ("new")), n("new", "thr_new", "enabled")}, []string{"old", "new"}, currentAmbiguous, []string{"old", "new"}, nil, "old still supervises, so both may be supervising"},
		{"a lapsed archive with continuedIn on a loop enabled again", []currentNode{n("old", "thr_old", "enabled", succ("new")), n("new", "thr_new", "enabled")}, []string{"old"}, currentAmbiguous, []string{"old", "new"}, nil, "both may be supervising"},
		{"a lapsed-archive loop beside another live loop is a rival", []currentNode{n("lapsed", "thr_lapsed", "enabled"), n("live", "thr_live", "enabled")}, []string{"lapsed", "live"}, currentAmbiguous, []string{"lapsed", "live"}, nil, "2 lines of work"},
		{"a declaration from a loop that still supervises", []currentNode{n("old", "thr_old", "enabled", declared("thr_new")), n("new", "thr_new", "enabled")}, []string{"old"}, currentAmbiguous, []string{"old", "new"}, nil, "(declared), and old still supervises"},
		{"a successor on a fallback thread is found there", []currentNode{n("old", "thr_old", "awaiting user", declared("thr_fallback")), n("new", "thr_fallback", "enabled", func(c *currentNode) { c.Configured, c.Route = "thr_configured", "fallback-1" })}, []string{"old"}, currentFound, []string{"new"}, []string{"old>new:declared"}, ""},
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

func TestResolveCurrentEarlierStateByLink(t *testing.T) {
	type earlier struct {
		name        string
		state       string
		supervising bool
		archived    bool
	}
	states := []earlier{
		{"enabled", "enabled", true, false},
		{"paused", "paused", false, false},
		{"stop requested", "stop requested", false, false},
		{"awaiting user", "awaiting user", false, false},
		{"disabled", "disabled", false, false},
		{"completed", "completed", false, false},
		{"archived", "awaiting user", false, true},
		{"archive lapsed (enabled again)", "enabled", true, false},
	}
	links := []struct {
		name  string
		apply func(old *currentNode)
		via   string
	}{
		{"succession declared", func(o *currentNode) { o.Successors = []string{"/state/new"} }, viaSuccession},
		{"succession completed", func(o *currentNode) {
			o.Successors = []string{"/state/new"}
		}, viaSuccession},
		{"supersession", func(o *currentNode) {
			o.SupersededBy, o.ControlState = "thr_new", "superseded"
			o.Supervising = false
		}, viaSupersede},
		{"successor declaration", func(o *currentNode) { o.Declared = "thr_new" }, viaDeclared},
	}
	for _, st := range states {
		for _, l := range links {
			old := currentNode{Key: "/state/old", Loop: "old", Thread: "thr_old", Configured: "thr_old", Route: "primary", ControlState: st.state, Supervising: st.supervising, Archived: st.archived}
			if l.name == "succession completed" && st.supervising {
				old.Archived = false
			}
			l.apply(&old)
			nodes := []currentNode{old, {Key: "/state/new", Loop: "new", Thread: "thr_new", Configured: "thr_new", Route: "primary", ControlState: "enabled", Supervising: true}}
			got := resolveCurrent(nodes, []string{"/state/old"})
			name := st.name + " × " + l.name
			var cur []string
			for _, r := range got.Current {
				cur = append(cur, r.Loop)
			}
			if nodes[0].Supervising {
				if got.Outcome != currentAmbiguous || strings.Join(cur, ",") != "old,new" {
					t.Errorf("%s: want ambiguous with both, got %s %v %v", name, got.Outcome, cur, got.Problems)
				}
				continue
			}
			if got.Outcome != currentFound || strings.Join(cur, ",") != "new" || len(got.Superseded) != 1 || got.Superseded[0].Via != l.via {
				t.Errorf("%s: want current=new via %s, got %s %v %+v %v", name, l.via, got.Outcome, cur, got.Superseded, got.Problems)
			}
		}
	}
}

func TestCurrentTargetThread(t *testing.T) {
	cfg := &config.Config{Loop: config.Loop{Agent: config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_primary"}}}}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{
		{ID: "made-later", Agent: config.Agent{Adapter: "bb", BB: &config.BB{NewThread: true}}},
		{ID: "existing", Agent: config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_existing"}}},
		{ID: "off", Disabled: true, Agent: config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_off"}}},
	}}
	cases := []struct{ target, thread, route, missing string }{
		{"", "thr_primary", "primary", ""},
		{"existing", "thr_existing", "existing", ""},
		{"made-later", "", "made-later", "unrecorded"},
		{"gone", "", "gone", "unresolved"},
		{"off", "", "off", "unresolved"},
	}
	for _, c := range cases {
		thread, route, missing := currentTargetThread(cfg, state.File{ActiveTarget: c.target})
		if thread != c.thread || route != c.route || missing != c.missing {
			t.Errorf("target %q: got %q %q %q", c.target, thread, route, missing)
		}
	}
	nodes := []currentNode{{Key: "/state/a", Loop: "a", Route: "made-later", ControlState: "enabled", Supervising: true, ThreadUnknown: true}, {Key: "/state/b", Loop: "b", NoProjects: true}}
	got := resolveCurrent(nodes, []string{"/state/a"})
	if got.Outcome != currentFound || got.Current[0].Thread != "" || !strings.Contains(strings.Join(got.Problems, "; "), "route made-later, whose BB thread is not recorded yet") || strings.Join(got.Unscoped, ",") != "b" {
		t.Errorf("unrecorded thread: %+v", got)
	}
	if !strings.Contains(currentText(got), "loop a (route made-later, BB thread not known)") {
		t.Errorf("text: %s", currentText(got))
	}
}

func TestCurrentThreadOnlyWhenOneThreadIsSettled(t *testing.T) {
	n := func(key, loop, thread, state string, mod ...func(*currentNode)) currentNode {
		c := currentNode{Key: "/state/" + key, Loop: loop, Thread: thread, Configured: thread, Route: "primary", ControlState: state, Supervising: state == "enabled"}
		for _, m := range mod {
			m(&c)
		}
		return c
	}
	onFallback := func(c *currentNode) { c.Route, c.Thread = "fallback-example", "thr_fallback" }
	nonBB := func(c *currentNode) { c.Route, c.Thread = "headless-example", "" }
	unrecorded := func(c *currentNode) { c.Route, c.Thread, c.ThreadUnknown = "fallback-example", "", true }
	archived := func(c *currentNode) { c.Archived, c.Supervising = true, false }
	unreadable := func(why string) func(*currentNode) { return func(c *currentNode) { c.Unreadable = why } }
	for _, c := range []struct {
		name   string
		nodes  []currentNode
		starts []string
		thread string
		why    string
	}{
		{"one live loop", []currentNode{n("a", "example-loop", "thr_one", "enabled")}, []string{"a"}, "thr_one", ""},
		{"a handoff to a fallback names the fallback's thread", []currentNode{n("a", "example-loop", "thr_one", "enabled", onFallback)}, []string{"a"}, "thr_fallback", ""},
		{"two live loops with one name", []currentNode{n("a", "example-loop", "thr_a", "enabled"), n("b", "example-loop", "thr_b", "enabled")}, []string{"a", "b"}, "", ""},
		{"an archived loop", []currentNode{n("a", "example-loop", "thr_a", "paused", archived)}, []string{"a"}, "", ""},
		{"a route with no recorded BB thread", []currentNode{n("a", "example-loop", "thr_one", "enabled", unrecorded)}, []string{"a"}, "", "No single BB thread"},
		{"a route that is not a BB thread", []currentNode{n("a", "example-loop", "thr_one", "enabled", nonBB)}, []string{"a"}, "", "No single BB thread"},
		{"a pending transfer", []currentNode{n("a", "example-loop", "thr_one", "enabled", unreadable("a transfer of it is pending"))}, []string{"a"}, "", ""},
		{"another registered loop could not be read", []currentNode{n("a", "example-loop", "thr_one", "enabled"), n("b", "other-loop", "thr_b", "enabled", unreadable("its control record could not be read"))}, []string{"a"}, "", "a problem"},
	} {
		t.Run(c.name, func(t *testing.T) {
			starts := make([]string, 0, len(c.starts))
			for _, k := range c.starts {
				starts = append(starts, "/state/"+k)
			}
			ans := resolveCurrent(c.nodes, starts)
			thread, why := currentThreadOf(ans)
			if thread != c.thread || !strings.Contains(why, c.why) {
				t.Fatalf("%q %q from %+v", thread, why, ans)
			}
		})
	}
}
