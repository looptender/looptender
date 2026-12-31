package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestLimitsProviderLaneRuleNeedsAPersonAndItsOwnStep(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-birch", control: limitsOn()})
	step, err := parseLimitsStep("codex:gpt-5.3-codex:medium,permission=accept-edits,lanes=new-provider", nil)
	if err != nil || step.NativeLanes != config.LanesNewProvider || step.Lanes != nil {
		t.Fatal(step, err)
	}
	req := limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{step}}
	for _, scenario := range []string{"thread", "supervised", "BB", "default"} {
		s := w.setup(req, "claude", "codex")
		switch scenario {
		case "thread":
			s.caller = "thr_example"
		case "supervised":
			s.within = "example-cedar"
		case "BB":
			s.req.Loops = []string{w.key("example-birch")}
		case "default":
			s.req.Default = true
		}
		r, err := s.review("test")
		if err == nil && r.preview().Loops[0].Change != limitsRefused {
			t.Fatalf("%s saved the rule", scenario)
		}
	}
	r := limitsMustReview(t, w.setup(req, "claude", "codex"))
	c := r.preview().Loops[0]
	if c.Change != limitsChanged {
		t.Fatal(c.Text)
	}
	check := func(text string) {
		t.Helper()
		for _, want := range []string{"future", "Codex", "account", "original task", "unfinished work", "worktree", "handoff folder", "editing files only", "medium effort", "daily start", "five moves", "cannot start"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
	}
	check(strings.Join(c.Changes, " "))
	limitsTestSaved(t, r)
	cfg := w.reload(t, "example-cedar")
	if cfg.FallbackSet.Candidates[0].Lanes != config.LanesNewProvider {
		t.Fatal("lost new-provider")
	}
	var out bytes.Buffer
	lanesWriteReview(&out, cfg, "claude-code", true, nil, 2, 7, nativelane.GitOptions{})
	check(out.String())
	if !strings.Contains(out.String(), "2 running and 7 starts") {
		t.Fatal(out.String())
	}
	req.Steps[0].NativeLanes = config.LanesStay
	limitsTestSaved(t, limitsMustReview(t, w.setup(req, "claude", "codex")))
	if got := w.reload(t, "example-cedar").FallbackSet.Candidates[0].Lanes; got != config.LanesStay {
		t.Fatal("rule not revoked", got)
	}
}
