package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func limitsTestList(l []config.Candidate) string {
	words := []string{}
	for _, x := range l {
		words = append(words, limitsAgentWords(x.Agent))
	}
	return strings.Join(words, ", ")
}

func limitsTestOne(t *testing.T, w *limitsTestWorld, name string, steps ...limitsSetupStep) *limitsLoopChange {
	t.Helper()
	return limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key(name)}, Steps: steps}, "claude", "codex")).preview().Loops[0]
}

const limitsTestThree = `version: 1
candidates:
  - id: sonnet
    provider: claude-code
    adapter: claude
    group: claude-sonnet
    switch_at: 0.8
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, effort: high, permission_mode: plan}
  - id: codex
    provider: codex
    adapter: codex
    group: codex-a
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5.3-codex, sandbox: workspace-write}
`

func TestLimitsChangeAppliesToEachCoordinatorsOwnList(t *testing.T) {
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}
	sonnet := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5"}
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex"}
	for name, tt := range map[string]struct {
		change limitsSetupChange
		want   string
		refuse string
	}{
		"last":              {limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{haiku}}, "Sonnet 5.5 high, Codex GPT-5.3-Codex, Haiku 5.5 low", ""},
		"first":             {limitsSetupChange{Op: limitsAddFirst, Steps: []limitsSetupStep{haiku}}, "Haiku 5.5 low, Sonnet 5.5 high, Codex GPT-5.3-Codex", ""},
		"before a provider": {limitsSetupChange{Op: limitsAddBefore, Steps: []limitsSetupStep{haiku}, Before: &limitsSetupPlace{Provider: "codex"}}, "Sonnet 5.5 high, Haiku 5.5 low, Codex GPT-5.3-Codex", ""},
		"before a model":    {limitsSetupChange{Op: limitsAddBefore, Steps: []limitsSetupStep{codex}, Before: &limitsSetupPlace{Provider: "claude-code", Model: "claude-sonnet-5-5"}}, "Codex GPT-5.3-Codex, Sonnet 5.5 high", ""},
		"moved but once":    {limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{sonnet}}, "Codex GPT-5.3-Codex, Sonnet 5.5 high", ""},
		"out":               {limitsSetupChange{Op: limitsRemove, Steps: []limitsSetupStep{codex}}, "Sonnet 5.5 high", ""},
		"out but missing":   {limitsSetupChange{Op: limitsRemove, Steps: []limitsSetupStep{haiku}}, "", "Its list has no Haiku 5.5 to take out."},
		"nothing left":      {limitsSetupChange{Op: limitsRemove, Steps: []limitsSetupStep{sonnet, codex}}, "", "That would leave it with no fallbacks."},
		"before nothing":    {limitsSetupChange{Op: limitsAddBefore, Steps: []limitsSetupStep{codex}, Before: &limitsSetupPlace{Provider: "codex"}}, "", "no other step on Codex to put this before"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestThree, control: limitsOn()})
			r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Change: &tt.change}, "claude", "codex"))
			c := r.preview().Loops[0]
			if tt.refuse != "" {
				if c.Change != limitsRefused || !strings.Contains(c.Text, tt.refuse) {
					t.Fatalf("loop = %s %q", c.Change, c.Text)
				}
				return
			}
			if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
				t.Fatalf("results = %+v", got)
			}
			list := w.reload(t, "example-cedar").FallbackSet.Candidates
			if got := limitsTestList(list); got != tt.want {
				t.Fatalf("list = %q, want %q", got, tt.want)
			}
			for _, x := range list {
				if x.ID == "sonnet" && (x.Claude.PermissionMode != "plan" || x.SwitchAt != 0.8 || x.Group != "claude-sonnet") {
					t.Fatalf("the step that was there changed: %+v", x)
				}
			}
		})
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestThree, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-delta", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n", control: limitsOn()})
	p := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-cedar"), w.key("example-delta")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{haiku}}}, "claude", "codex")).preview()
	if p.Loops[0].After != "Sonnet 5.5 high, then Codex GPT-5.3-Codex, then Haiku 5.5 low" || p.Loops[1].After != "Sonnet 5.5 medium, then Codex GPT-5.3-Codex, then Haiku 5.5 low" || p.Lead != "" || len(p.Steps) != 0 {
		t.Fatalf("two lists = %q / %q, lead %q", p.Loops[0].After, p.Loops[1].After, p.Lead)
	}
	if d := p.Default; d.Before != "Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium" || d.After != d.Before+", then Haiku 5.5 low in a session of its own, then Haiku 5.5 low in the same conversation" || d.Change != limitsChanged {
		t.Fatalf("default = %+v", d)
	}
	for _, req := range []limitsSetupRequest{
		{Default: true, Change: &limitsSetupChange{Op: "shuffle", Steps: []limitsSetupStep{haiku}}},
		{Default: true, Change: &limitsSetupChange{Op: limitsAddBefore, Steps: []limitsSetupStep{haiku}}},
		{Default: true, Steps: []limitsSetupStep{haiku}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{haiku}}},
		{Default: true, Change: &limitsSetupChange{Op: limitsAddLast}},
	} {
		if _, err := w.setup(req).review("test"); err == nil {
			t.Fatalf("%+v was accepted", req.Change)
		}
	}
}

func TestLimitsReviewNamesEveryChangedField(t *testing.T) {
	share := func(v float64) *float64 { return &v }
	sonnet := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "high"}
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex", Permission: limitsPermissionEdit}
	with := func(s limitsSetupStep, change func(*limitsSetupStep)) limitsSetupStep { change(&s); return s }
	for name, tt := range map[string]struct {
		steps []limitsSetupStep
		want  []string
	}{
		"nothing":            {[]limitsSetupStep{sonnet, codex}, []string{}},
		"permission":         {[]limitsSetupStep{with(sonnet, func(s *limitsSetupStep) { s.Permission = limitsPermissionFull }), codex}, []string{"Step 1 gets another permission: full. It was its own setting, plan."}},
		"earlier":            {[]limitsSetupStep{with(sonnet, func(s *limitsSetupStep) { s.SwitchAt = share(0.7) }), codex}, []string{"Step 1 moves on early, at 70% used. It was 80%."}},
		"no longer early":    {[]limitsSetupStep{with(sonnet, func(s *limitsSetupStep) { s.SwitchAt = share(0) }), codex}, []string{"Step 1 no longer moves on early. It did at 80% used."}},
		"early on a new one": {[]limitsSetupStep{sonnet, with(codex, func(s *limitsSetupStep) { s.SwitchAt = share(0.55) })}, []string{"Step 2 moves on early, at 55% used."}},
		"lost effort":        {[]limitsSetupStep{with(sonnet, func(s *limitsSetupStep) { s.Effort = "" }), codex}, []string{"Step 1 has no effort set any more. It was high."}},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestThree, control: limitsOn()})
		c := limitsTestOne(t, w, "example-cedar", tt.steps...)
		if !slices.Equal(c.Changes, tt.want) || (c.Change == limitsSame) != (name == "nothing") || c.Changes == nil {
			t.Errorf("%s: %s %q, want %q", name, c.Change, c.Changes, tt.want)
		}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwnSame, control: limitsOn()})
	c := limitsTestOne(t, w, "example-moved", with(sonnet, func(s *limitsSetupStep) { s.Kind = limitsKindNew; s.Effort = "medium" }), limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"})
	if want := []string{"Step 1 now starts a new conversation. Before, it carried on in the same conversation."}; !slices.Equal(c.Changes, want) {
		t.Fatalf("kind = %q", c.Changes)
	}
}

func limitsTestCatalog(w *limitsTestWorld) (*accounts.File, []accounts.Entry) {
	entries := []accounts.Entry{}
	for i, e := range []accounts.Entry{{Label: "Example one", Provider: "claude-code"}, {Label: "Example two", Provider: "claude-code"}, {Label: "Example paid", Provider: "claude-code", Billing: "metered"}, {Label: "Example codex", Provider: "codex"}} {
		e.ID, e.Mode, e.Directory = strings.Repeat(string(rune('a'+i)), 32), "explicit_directory", filepath.Join(w.root, "account-"+string(rune('a'+i)))
		_ = os.MkdirAll(e.Directory, 0o700)
		entries = append(entries, e)
	}
	return &accounts.File{SchemaVersion: 1, Salt: strings.Repeat("cd", 32), Entries: entries}, entries
}

func TestLimitsReviewNamesAnAccountThatChanges(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	own := strings.Replace(limitsTestHeadlessSteps, "    group: claude-sonnet\n", "    group: claude-sonnet\n    account: "+entries[0].ID+"\n", 1)
	own = strings.Replace(own, "effort: medium,", "effort: medium, env: {CLAUDE_CONFIG_DIR: "+entries[0].Directory+"},", 1)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	review := func(account string) (*limitsReview, *limitsLoopChange) {
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Account: account}}}, "claude", "codex")
		s.catalog = catalog
		r := limitsMustReview(t, s)
		return r, r.preview().Loops[0]
	}
	if _, c := review(""); !slices.Equal(c.Changes, []string{"Step 1 stays on Example one."}) {
		t.Fatalf("left out: %q %s", c.Changes, c.Text)
	}
	if _, c := review(catalog.Handle(entries[1].ID)); !slices.Equal(c.Changes, []string{"Step 1 now uses Example two. It used Example one."}) || !strings.Contains(c.Before, "on Example one") || !strings.Contains(c.After, "on Example two") {
		t.Fatalf("another account: %q %q %q %s", c.Changes, c.Before, c.After, c.Text)
	}
	if _, c := review(catalog.Handle(entries[2].ID)); c.Change != limitsRefused || !strings.Contains(c.Text, "is paid by use") {
		t.Fatalf("a paid account: %s", c.Text)
	}
	if _, c := review(catalog.Handle(entries[3].ID)); c.Change != limitsRefused || !strings.Contains(c.Text, "is not a Claude Code account") {
		t.Fatalf("an account of another provider: %s", c.Text)
	}
	r, c := review(limitsUsualAccount)
	if !slices.Equal(c.Changes, []string{"Step 1 now uses its usual account. It used Example one."}) {
		t.Fatalf("the usual account: %q %s", c.Changes, c.Text)
	}
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]; x.Account != "" || x.Claude.Env["CLAUDE_CONFIG_DIR"] != "" {
		t.Fatalf("step = %+v %+v", x, x.Claude.Env)
	}
	if err := os.WriteFile(filepath.Join(entries[1].Directory, "settings.json"), []byte(`{"apiKeyHelper":"/example/print-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, c := review(catalog.Handle(entries[1].ID)); c.Change != limitsRefused || !strings.Contains(c.Text, "holds an API key") {
		t.Fatalf("a folder with a key: %s", c.Text)
	}
}

func TestLimitsSetupKeepsTheBillingOfAStepOnAnotherAccount(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	own := strings.Replace(limitsTestHeadlessSteps, "    group: claude-sonnet\n", "    group: claude-sonnet\n    billing: subscription\n    account: "+entries[0].ID+"\n", 1)
	own = strings.Replace(own, "effort: medium,", "effort: medium, env: {CLAUDE_CONFIG_DIR: "+entries[0].Directory+"},", 1)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	for _, account := range []string{catalog.Handle(entries[1].ID), limitsUsualAccount} {
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Account: account}}}, "claude", "codex")
		s.catalog = catalog
		limitsTestSaved(t, limitsMustReview(t, s))
		if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]; x.Billing != "subscription" {
			t.Errorf("billing on %s = %q", account, x.Billing)
		}
	}
}

func TestLimitsSetupAgentsCannotRaiseAStepWithoutAPermissionWord(t *testing.T) {
	sonnet := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}
	review := func(agent bool, permission string) (*limitsTestWorld, *limitsReview) {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestThree, control: limitsOn()})
		step := sonnet
		step.Permission = permission
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{step}}, "claude", "codex")
		if agent {
			s.within = w.stateDir("example-cedar")
		}
		return w, limitsMustReview(t, s)
	}
	for _, agent := range []bool{true, false} {
		w, r := review(agent, "")
		if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
			t.Fatalf("agent %t: %+v", agent, got)
		}
		if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0].Claude; x.PermissionMode != "plan" || x.Effort != "low" {
			t.Fatalf("agent %t: step = %+v", agent, x)
		}
	}
	for _, word := range []string{limitsPermissionEdit, limitsPermissionAuto, limitsPermissionFull} {
		if _, r := review(true, word); r.loops[0].Change != limitsRefused || !strings.Contains(r.loops[0].Text, "only a person can allow") {
			t.Fatalf("an agent chose %s: %s %s", word, r.loops[0].Change, r.loops[0].Text)
		}
		if _, r := review(false, word); r.loops[0].Change != limitsChanged {
			t.Fatalf("a person chose %s: %s", word, r.loops[0].Text)
		}
	}
}

func TestLimitsSetupRefusesAPermissionAnArgumentOverrides(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	own := strings.Replace(limitsTestThree, "permission_mode: plan", "extra_args: [--dangerously-skip-permissions]", 1)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	c := limitsTestOne(t, w, "example-cedar", limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Permission: limitsPermissionEdit})
	if c.Change != limitsRefused || !strings.Contains(c.Text, "--dangerously-skip-permissions") {
		t.Fatalf("loop = %s %s", c.Change, c.Text)
	}
}

func TestLimitsSetupRefusesWhatWouldBePaidByUse(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	agent := strings.Replace(limitsTestClaudeHeadless, "    effort: high\n", "    effort: high\n    env: {CLAUDE_CONFIG_DIR: ACCOUNT_DIR}\n", 1) + "  billing: metered\n  metered: {daily_ceiling_usd: 10, allow: [{route: primary, daily_ceiling_usd: 5}]}\n"
	w.add(t, limitsTestLoop{name: "example-paid", agent: agent, control: limitsOn()})
	if c := limitsTestOne(t, w, "example-paid", limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5"}); c.Change != limitsRefused || !strings.Contains(c.Text, "it would be paid by use") {
		t.Fatalf("loop = %s %s", c.Change, c.Text)
	}
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn()})
	c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: limitsTestSteps()}, "claude", "codex")).loops[0]
	if err := limitsWouldLoad(c.cfg, c.configYAML, c.listYAML, c.listed); err != nil {
		t.Fatal(err)
	}
	if err := limitsWouldLoad(c.cfg, c.configYAML, c.listYAML, c.listed+1); err == nil || !strings.Contains(err.Error(), "would be left out") {
		t.Fatalf("a step that is left out: %v", err)
	}
	limited := strings.Replace(limitsTestClaudeHeadless, "    effort: high\n", "    effort: high\n    max_budget_usd: 5\n", 1)
	w.add(t, limitsTestLoop{name: "example-limited", agent: limited, control: limitsOn()})
	if c := limitsTestOne(t, w, "example-limited", limitsTestSteps()[1]); c.Change != limitsRefused || !strings.Contains(c.Text, "spending limit for each turn") {
		t.Fatalf("loop = %s %s", c.Change, c.Text)
	}
}

func TestLimitsSetupReadsThePermissionOfANewConversation(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwn, control: limitsOn(), health: w.passed("codex-new"),
		state: state.File{ActiveTarget: "codex-new", NewThreads: map[string]state.CreatedThread{"codex-new": {Thread: "thr_example_opened", Title: "Example", CreatedAt: w.now, From: "primary"}}}})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-moved")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}}}, "claude", "codex")
	asked := []string{}
	s.threadPermission = func(_, thread string) string { asked = append(asked, thread); return limitsPermissionEdit }
	if c := limitsMustReview(t, s).loops[0]; c.Change != limitsChanged || !slices.Equal(asked, []string{"thr_example_opened"}) {
		t.Fatalf("loop = %s %s, asked %q", c.Change, c.Text, asked)
	}
}

func TestLimitsSetupKeepsCommentsInAChangedStep(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	own := strings.Replace(limitsTestThree, "    switch_at: 0.8\n", "    switch_at: 0.8 # chosen by hand\n", 1)
	own = strings.Replace(own, "  - id: sonnet\n", "  # the usual one\n  - id: sonnet\n", 1)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}}}, "claude", "codex"))
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	raw, _ := os.ReadFile(filepath.Join(w.root, "example-cedar-fallbacks.yaml"))
	for _, want := range []string{"# chosen by hand", "# the usual one", "effort: low"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("%q is gone:\n%s", want, raw)
		}
	}
}
