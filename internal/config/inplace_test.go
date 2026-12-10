package config

import (
	"strings"
	"testing"
)

func TestSwitchInPlaceValidation(t *testing.T) {
	agent := func(bb BB) Agent { return Agent{Adapter: "bb", Provider: "claude-code", BB: &bb} }
	for name, tc := range map[string]struct {
		a  Agent
		ok bool
	}{
		"model":                   {agent(BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small-model"}), true},
		"reasoning only":          {agent(BB{Thread: "thr_example", SwitchInPlace: true, Reasoning: "low"}), true},
		"nothing to change":       {agent(BB{Thread: "thr_example", SwitchInPlace: true}), false},
		"with a new thread":       {agent(BB{NewThread: true, SwitchInPlace: true, Model: "example-small-model"}), false},
		"without a thread at all": {agent(BB{SwitchInPlace: true, Model: "example-small-model"}), false},
	} {
		if errs := tc.a.validate("x."); (len(errs) == 0) != tc.ok {
			t.Errorf("%s: %v", name, errs)
		}
	}
}

func TestCheckInPlace(t *testing.T) {
	loop := func(model, reasoning string) Loop {
		return Loop{Agent: Agent{Adapter: "bb", Provider: "claude-code", BB: &BB{Thread: "thr_example", Model: model, Reasoning: reasoning}}}
	}
	cand := func(id, provider string, bb BB) Candidate {
		return Candidate{ID: id, Agent: Agent{Adapter: "bb", Provider: provider, BB: &bb}}
	}
	inPlace := cand("small", "claude-code", BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small-model", Reasoning: "low"})
	for name, tc := range map[string]struct {
		l    Loop
		c    []Candidate
		want string
	}{
		"primary names both":                    {loop("example-large-model", "high"), []Candidate{inPlace}, ""},
		"primary names no model":                {loop("", "high"), []Candidate{inPlace}, "sets no bb.model"},
		"primary names no effort":               {loop("example-large-model", ""), []Candidate{inPlace}, "sets no bb.reasoning"},
		"another thread":                        {loop("example-large-model", "high"), []Candidate{cand("other", "claude-code", BB{Thread: "thr_other", SwitchInPlace: true, Model: "example-small-model"})}, "loop's own thread"},
		"another provider":                      {loop("example-large-model", "high"), []Candidate{cand("codex", "codex", BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small-model"})}, "keeps its provider"},
		"provider left to the loop":             {loop("example-large-model", "high"), []Candidate{cand("small", "", BB{Thread: "thr_example", SwitchInPlace: true, Model: "example-small-model"})}, ""},
		"sibling on the thread without a model": {loop("example-large-model", "high"), []Candidate{inPlace, cand("legacy", "claude-code", BB{Thread: "thr_example", Reasoning: "medium"})}, "fallback legacy is on the same thread and sets no bb.model"},
		"not opted in":                          {loop("", ""), []Candidate{cand("legacy", "claude-code", BB{Thread: "thr_example", Model: "example-small-model"})}, ""},
	} {
		err := tc.l.checkInPlace(&Fallbacks{Candidates: tc.c})
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	if !inPlace.SwitchesInPlace() || cand("x", "", BB{Thread: "thr_example", Model: "m"}).SwitchesInPlace() {
		t.Error("SwitchesInPlace")
	}
}

func TestLoopSwitchInPlaceRefused(t *testing.T) {
	cfg := strings.Replace(valid, "thread: thr_example123", "thread: thr_example123\n    switch_in_place: true", 1)
	if cfg == valid {
		t.Fatal("fixture changed")
	}
	if _, err := Parse([]byte(cfg)); err == nil || !strings.Contains(err.Error(), "loop.bb.switch_in_place is for fallback candidates only") {
		t.Errorf("loop.bb.switch_in_place: %v", err)
	}
}
