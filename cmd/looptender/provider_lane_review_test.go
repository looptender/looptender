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
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn(), extra: "  errors:\n    failover_on: [rate_limit]\n"})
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
		for _, want := range []string{"future", "Codex", "account", "original task", "unfinished work", "worktree", "handoff folder", "editing files only", "medium effort", "Limits", "Also applies"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
	}
	var preview bytes.Buffer
	printLimitsPreview(&preview, r.preview(), false)
	check(preview.String())
	limitsTestSaved(t, r)
	cfg := w.reload(t, "example-cedar")
	if cfg.FallbackSet.Candidates[0].Lanes != config.LanesNewProvider {
		t.Fatal("lost new-provider")
	}
	var out bytes.Buffer
	lanesWriteReview(&out, cfg, "claude-code", true, nil, 2, 7, nativelane.GitOptions{})
	check(out.String())
	if !strings.Contains(out.String(), "2 running, 7 a day") {
		t.Fatal(out.String())
	}
	if err := nativelane.Enable(cfg.Loop.StateDir, 2, 7, "claude-code"); err != nil {
		t.Fatal(err)
	}
	data := w.plan(t, false, "example-cedar")
	limitsMatchesSchema(t, data)
	if len(data.Loops) != 1 || len(data.Loops[0].Steps) != 1 {
		t.Fatal(data.Loops)
	}
	shown := data.Loops[0].Steps[0]
	plan := shown.Lanes
	if plan.Text != "At a limit, future lanes go on in a new Codex session, without asking you each time." || len(plan.Rows) != 7 || plan.Notice != "" || plan.What != "new-provider" {
		t.Fatal(plan)
	}
	if plan.Rows[0].Label != "Account" || plan.Rows[0].Value != shown.AccountLabel {
		t.Fatal(plan.Rows[0])
	}
	plan.Rows[0].Value = "its usual account"
	for _, line := range plan.lines() {
		if !strings.Contains(out.String(), line+"\n") {
			t.Fatal("missing review line", line)
		}
	}
	out.Reset()
	writeNativeMoveStatus(&out, cfg)
	if !strings.Contains(out.String(), "At a limit, future lanes go on in a new Codex session on its usual account using gpt-5.3-codex, without asking you each time.") || strings.Contains(out.String(), "original task") {
		t.Fatal(out.String())
	}
	req.Steps[0].NativeLanes = config.LanesStay
	limitsTestSaved(t, limitsMustReview(t, w.setup(req, "claude", "codex")))
	if got := w.reload(t, "example-cedar").FallbackSet.Candidates[0].Lanes; got != config.LanesStay {
		t.Fatal("rule not revoked", got)
	}
}

func TestLimitsProviderLaneReviewWarnsAboutClaudeAuto(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "auto", 1), control: limitsOn()})
	step, err := parseLimitsStep("codex:gpt-5.3-codex:medium,permission=full,lanes=new-provider", nil)
	if err != nil {
		t.Fatal(err)
	}
	req := limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{step}}
	r := limitsMustReview(t, w.setup(req, "claude", "codex"))
	if c := r.preview().Loops[0]; !strings.Contains(strings.Join(c.Changes, "\n"), "Claude lanes on auto hold because Codex has no auto setting.") {
		t.Fatal(c.Changes, c.Text)
	}
}
