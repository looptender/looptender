package config

import (
	"strings"
	"testing"
)

func TestLanesNeedAStepInTheSameConversation(t *testing.T) {
	for name, c := range map[string]struct {
		bb   BB
		want string
	}{
		"same":                       {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: LanesSame}, ""},
		"stay":                       {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: LanesStay}, ""},
		"another word":               {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: "all"}, "must be stay or same"},
		"not a step in place":        {BB{Thread: "thr_example", Model: "example-small", Lanes: LanesSame}, "needs bb.switch_in_place"},
		"with a new conversation":    {BB{NewThread: true, Model: "example-small", Lanes: LanesSame}, "needs bb.switch_in_place"},
		"and back":                   {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: LanesSame, LanesReturn: LanesBack}, ""},
		"and no way back":            {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: LanesSame, LanesReturn: LanesStay}, ""},
		"another way back":           {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", Lanes: LanesSame, LanesReturn: "never"}, "must be back or stay"},
		"a way back from nowhere":    {BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small", LanesReturn: LanesBack}, "needs bb.lanes"},
		"a step that names no model": {BB{Thread: "thr_example", SwitchInPlace: true, Reasoning: "low", Lanes: LanesSame}, "needs bb.model"},
	} {
		errs := Agent{Adapter: "bb", Provider: "claude-code", BB: &c.bb}.validate("x.")
		said := ""
		for _, e := range errs {
			said += e.Error()
		}
		if c.want == "" && said != "" || !strings.Contains(said, c.want) {
			t.Errorf("%s: %q, want %q", name, said, c.want)
		}
	}
	if (&BB{SwitchInPlace: true, Model: "example-small"}).MovesLanes() || (*BB)(nil).MovesLanes() {
		t.Error("lanes move without being asked to")
	}
	for back, want := range map[string]bool{"": true, LanesBack: true, LanesStay: false} {
		if got := (&BB{SwitchInPlace: true, Model: "example-small", Lanes: LanesSame, LanesReturn: back}).LanesComeBack(); got != want {
			t.Errorf("%q: %v", back, got)
		}
	}
	if (&BB{SwitchInPlace: true, Model: "example-small", LanesReturn: LanesBack}).LanesComeBack() || (*BB)(nil).LanesComeBack() {
		t.Error("lanes come back without having moved")
	}
}

func TestAStandardRouteMovesLanesOnlyWhereTheWayBackIsKnown(t *testing.T) {
	route := func(id, model, effort, lanes string) Route {
		return Route{ID: id, Provider: "claude-code", Model: model, Effort: effort, Group: id, Enter: EnterSameConversation, Lanes: lanes}
	}
	for name, c := range map[string]struct {
		model, effort string
		routes        []Route
		want          bool
	}{
		"a loop that names its model":       {"example-large", "", []Route{route("small", "example-small", "", LanesSame)}, true},
		"a loop that names both":            {"example-large", "high", []Route{route("small", "example-small", "low", LanesSame)}, true},
		"a loop that names no model":        {"", "", []Route{route("small", "example-small", "", LanesSame)}, false},
		"an effort with no way back":        {"example-large", "", []Route{route("small", "example-small", "low", LanesSame)}, false},
		"another route without an effort":   {"example-large", "high", []Route{route("small", "example-small", "low", LanesSame), route("tiny", "example-tiny", "", "")}, false},
		"a route that does not say it":      {"example-large", "high", []Route{route("small", "example-small", "low", "")}, false},
		"a route that says that lanes stay": {"example-large", "high", []Route{route("small", "example-small", "low", LanesStay)}, false},
	} {
		l := Loop{Agent: Agent{Adapter: "bb", Provider: "claude-code", Group: "first", BB: &BB{Thread: "thr_example", Model: c.model, Reasoning: c.effort}}}
		fb, _ := (&Routes{Version: 1, Routes: c.routes}).Resolve(l)
		if fb == nil || len(fb.Candidates) != len(c.routes) {
			t.Fatalf("%s: the routes themselves were left out", name)
		}
		got := fb.Candidates[0]
		if got.BB.MovesLanes() != c.want || got.SwitchesInPlace() != c.want {
			t.Errorf("%s: %+v, want %v", name, got.BB, c.want)
		}
		if rt, ok := RouteOf(l, got); !ok || (rt.Lanes == LanesSame) != c.want {
			t.Errorf("%s: written back as %q", name, rt.Lanes)
		}
	}
	r := &Routes{Version: 1, Routes: []Route{{ID: "new", Provider: "codex", Model: "example", Group: "x", Enter: EnterNewConversation, Lanes: LanesSame}}}
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "applies only to a same_conversation route") {
		t.Fatalf("%v", err)
	}
	stays := route("small", "example-small", "low", LanesSame)
	stays.LanesReturn = LanesStay
	l := Loop{Agent: Agent{Adapter: "bb", Provider: "claude-code", Group: "first", BB: &BB{Thread: "thr_example", Model: "example-large", Reasoning: "high"}}}
	fb, _ := (&Routes{Version: 1, Routes: []Route{stays}}).Resolve(l)
	if b := fb.Candidates[0].BB; !b.MovesLanes() || b.LanesComeBack() {
		t.Fatalf("%+v", b)
	}
	if rt, ok := RouteOf(l, fb.Candidates[0]); !ok || rt.LanesReturn != LanesStay {
		t.Fatalf("written back as %+v", rt)
	}
	stays.Lanes = ""
	if err := (&Routes{Version: 1, Routes: []Route{stays}}).Validate(); err == nil || !strings.Contains(err.Error(), "applies only with lanes: same") {
		t.Fatalf("%v", err)
	}
}
