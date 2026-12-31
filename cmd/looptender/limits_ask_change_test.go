package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/ask"
)

func TestAskChangesTheListEachCoordinatorHas(t *testing.T) {
	haikuLast := `{"setup":"fallbacks","op":"add_last","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"haiku 5.5","effort":"low"}]}`
	for _, tc := range []struct {
		says, form, own  string
		change, after    string
		text, want, lost string
	}{
		{"use Sonnet before Codex for example-api", `{"setup":"fallbacks","op":"add_before","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"Sonnet"}],"before":{"provider":"Codex"}}`, limitsTestReversed,
			"Puts Sonnet 5.5 before Codex.", "Sonnet 5.5 medium, then Codex GPT-5.3-Codex", "", "Sonnet 5.5 medium, Codex GPT-5.3-Codex", "takes out"},
		{"add Haiku 5.5 low as the last step for example-api", haikuLast, limitsTestHeadlessSteps,
			"Adds Haiku 5.5 low as the last step.", "Sonnet 5.5 medium, then Codex GPT-5.3-Codex, then Haiku 5.5 low", "", "Sonnet 5.5 medium, Codex GPT-5.3-Codex, Haiku 5.5 low", "takes out"},
		{"take codex out for example-api", `{"setup":"fallbacks","op":"remove","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"codex"}]}`, limitsTestHeadlessSteps,
			"Takes out Codex GPT-5.3-Codex.", "Sonnet 5.5 medium", "This takes out Codex GPT-5.3-Codex.", "Sonnet 5.5 medium", ""},
	} {
		t.Run(strings.Fields(tc.says)[0], func(t *testing.T) {
			w := newLimitsAskWorld(t, "claude", "codex")
			w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, own: tc.own, control: limitsOn()})
			a := w.says(t, tc.says, tc.form)
			if a.Setup == nil || a.Setup.Question != nil || len(a.Setup.Steps) != 0 || a.Setup.ChangeText != tc.change || a.Setup.Op == ask.SetupReplace {
				t.Fatalf("answer = %+v, setup %+v", a.Parts, a.Setup)
			}
			p := a.Setup.Pick[0]
			if !p.Ticked || p.After != tc.after || !strings.Contains(p.Text, tc.text) || tc.lost != "" && strings.Contains(p.Text, tc.lost) {
				t.Fatalf("pick = %+v", p)
			}
			r := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex"))
			if c := r.preview().Loops[0]; c.After != tc.after {
				t.Fatalf("review = %+v", c)
			}
			if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved || limitsTestList(w.reload(t, "example-api").FallbackSet.Candidates) != tc.want {
				t.Fatalf("results = %+v", got)
			}
		})
	}
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	a := w.says(t, "example-api goes to haiku 5.5 low", `{"setup":"fallbacks","op":"replace","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"haiku 5.5","effort":"low"}]}`)
	if p := a.Setup.Pick[0]; !strings.HasSuffix(p.Text, "This takes out Sonnet 5.5 medium and Codex GPT-5.3-Codex.") || p.After != "Haiku 5.5 low" || a.Setup.Change != nil {
		t.Fatalf("a whole new list = %+v", p)
	}
	w.conv = ""
	if a := w.says(t, "add haiku 5.5 low as the last step for example-api", strings.Replace(haikuLast, "add_last", "replace", 1)); a.Setup != nil {
		t.Fatalf("one added step replaced the list: %+v", a.Setup)
	}
	w.conv = ""
	if a := w.says(t, "remove haiku for example-api", `{"setup":"fallbacks","op":"remove","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"haiku"}]}`); a.Setup != nil || !strings.Contains(a.Parts[0].T, "no list here has “haiku”") {
		t.Fatalf("a step that is not there: %+v", a)
	}
}

const limitsTestReversed = `version: 1
candidates:
  - id: codex-headless
    provider: codex
    adapter: codex
    group: codex-a
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-5.3-codex}
  - id: claude-medium
    provider: claude-code
    adapter: claude
    group: claude-sonnet
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, effort: medium, permission_mode: acceptEdits}
`

func TestAskAsksWhenTheTypedNameDoesNotFit(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	limitsCodexModels = func(context.Context, string) ([]runner.CodexModel, error) {
		return []runner.CodexModel{{Model: "gpt-6.2-astra", Name: "GPT 6.2 Astra", Efforts: []string{"low", "medium"}}, {Model: "gpt-5.3-codex-mini", Name: "GPT 5.3 Codex Mini", Efforts: []string{"low"}}}, nil
	}
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, control: limitsOn()})
	form := `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"astra","effort":"med"}]}`
	for says, lead := range map[string]string{
		"active ones go to codex 6.3 astra med": "No model here is called “6.3 astra”.",
		"active ones go to astra mini med":      "No model here is called “astra mini”.",
	} {
		w.conv = ""
		if a := w.says(t, says, form); a.Setup == nil || a.Setup.Question == nil || a.Parts[0].T != lead {
			t.Errorf("%q = %+v %+v", says, a.Parts, a.Setup)
		}
	}
	w.conv = ""
	if a := w.says(t, "active ones go to codex 6.2 astra med", form); a.Setup == nil || a.Setup.Question != nil {
		t.Errorf("the right version is asked about: %+v", a.Setup)
	}
}

func TestAskSaysWhoIsOnTheDefaultList(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-follows", agent: limitsTestClaudeHeadless, routes: "  routes: standard\n", control: limitsOn()})
	a := w.says(t, "new coordinators go to opus 5.6 high", `{"setup":"fallbacks","coordinators":{"which":"new"},"steps":[{"model":"opus 5.6","effort":"high"}]}`)
	if a.Setup == nil || !strings.Contains(a.Setup.Note, "The default list is Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium now. It becomes Opus 5.6 high.") || !strings.Contains(a.Setup.Note, "example-follows is already on the default list, so this changes it too.") {
		t.Fatalf("answer = %+v %+v", a.Parts, a.Setup)
	}
	a = w.says(t, "add haiku 5.5 low as the last step for new coordinators", `{"setup":"fallbacks","op":"add_last","coordinators":{"which":"new"},"steps":[{"model":"haiku 5.5","effort":"low"}]}`)
	if a.Setup == nil || !strings.Contains(a.Setup.Note, "It becomes Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium, then Haiku 5.5 low.") {
		t.Fatalf("answer = %+v %+v", a.Parts, a.Setup)
	}
	if p := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex")).preview(); p.Default.After != "Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium, then Haiku 5.5 low" {
		t.Fatalf("review = %+v", p.Default)
	}
	both := newLimitsAskWorld(t, "claude", "codex")
	both.limitsTestWorld = newLimitsTestWorld(t, limitsTestDefault+"  - id: codex-headless\n    provider: codex\n    model: gpt-5.3-codex\n    group: codex-a\n    enter: headless\n")
	kinds := &limitsAskTurn{setup: both.setup(limitsSetupRequest{}), steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex"}}}
	kinds.defaults = kinds.setup.readDefault(&limitsSetupList{}, true).Routes
	got := []string{}
	for _, s := range kinds.shownKinds(true) {
		got = append(got, s.Kind)
	}
	if !slices.Equal(got, []string{limitsKindNew, limitsKindHeadless}) {
		t.Fatalf("kinds = %q", got)
	}
}

func TestAskKeepsTheTicksAPersonChanged(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-site", agent: limitsTestClaudeHeadless, control: limitsOn()})
	form := `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"low"}]}`
	if ticked, _, _ := limitsAskPicks(w.says(t, "active ones go to opus 5.6 low", form).Setup); len(ticked) != 2 {
		t.Fatalf("ticked = %q", ticked)
	}
	w.stub.text = `{"parts":[],"cites":[],"setup":` + strings.Replace(form, "low", "high", 1) + `}`
	conv, _, err := w.svc.AskTicked("make it high", w.conv, "", []string{w.key("example-site")})
	if err != nil {
		t.Fatal(err)
	}
	w.svc.Wait(conv)
	c, err := w.svc.Conversation(conv)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Exchanges[len(c.Exchanges)-1].Answer
	if ticked, _, _ := limitsAskPicks(a.Setup); !slices.Equal(ticked, []string{"example-site"}) {
		t.Fatalf("ticked = %q", ticked)
	}
}

func TestAskNeverGivesAStepMoreThanTheListItReplaces(t *testing.T) {
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	for name, form := range map[string]string{
		"put every coordinator on haiku 5.5 low":              `{"setup":"fallbacks","op":"replace","coordinators":{"which":"all"},"steps":[{"model":"haiku 5.5","effort":"low"}]}`,
		"add haiku 5.5 low as the first step for all of them": `{"setup":"fallbacks","op":"add_first","coordinators":{"which":"all"},"steps":[{"model":"haiku 5.5","effort":"low"}]}`,
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-own", agent: full, own: limitsTestHeadlessSteps, control: limitsOn()})
		w.add(t, limitsTestLoop{name: "example-none", agent: full, control: limitsOn()})
		a := w.says(t, name, form)
		if a.Setup == nil || a.Setup.Question != nil {
			t.Fatalf("%s: %+v %+v", name, a.Parts, a.Setup)
		}
		r := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex"))
		if c := r.preview().Loops; len(c) != 2 || !strings.Contains(c[0].Text, "Step 1 gets editing files only, as in the list it had. The coordinator has full now.") || strings.Contains(c[1].Text, "Step 1 gets") {
			t.Fatalf("%s: review = %+v", name, c)
		}
		limitsTestSaved(t, r)
		for loop, want := range map[string]string{"example-own": limitsPermissionEdit, "example-none": limitsPermissionFull} {
			if x := w.reload(t, loop).FallbackSet.Candidates[0]; limitsPermissionWord(x.Agent) != want {
				t.Errorf("%s: %s = %+v, want %s", name, loop, x.Claude, want)
			}
		}
	}
}
