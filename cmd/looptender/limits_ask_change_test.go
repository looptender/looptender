package main

import (
	"context"
	"path/filepath"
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
	if a := w.says(t, "add haiku 5.5 low as the last step for example-api", strings.Replace(haikuLast, "add_last", "replace", 1)); a.Setup == nil || a.Setup.Op != ask.SetupAddLast || !slices.Equal(a.Setup.Guessed, []string{ask.SetupAboutOp}) || !strings.HasPrefix(a.Setup.Note, "I took this as adding to the list") {
		t.Fatalf("one added step replaced the list: %+v", a.Setup)
	}
	w.conv = ""
	if a := w.says(t, "remove haiku for example-api", `{"setup":"fallbacks","op":"remove","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"haiku"}]}`); a.Setup != nil || !strings.Contains(a.Parts[0].T, "no list here has “haiku”") {
		t.Fatalf("a step that is not there: %+v", a)
	}
}

func TestAskSaysWhenTheOrderIsAlreadyThat(t *testing.T) {
	const swap = `{"setup":"fallbacks","op":"add_before","coordinators":{"which":"active"},"steps":[{"model":"sonnet"}],"before":{"model":"codex"}}`
	const whole = `{"setup":"fallbacks","op":"replace","coordinators":{"which":"active"},"steps":[{"model":"sonnet 5.5","effort":"medium"},{"model":"gpt-5.3-codex"}]}`
	for says, form := range map[string]string{"sonnet before codex for the active coordinators": swap, "active coordinators go to sonnet 5.5 medium, then gpt-5.3-codex": whole} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
		if a := w.says(t, says, form); a.Setup != nil || len(a.Parts) != 1 || a.Parts[0].T != "This is already the order." {
			t.Errorf("%s: %+v %+v", says, a.Parts, a.Setup)
		}
		w.conv = ""
		w.add(t, limitsTestLoop{name: "example-site", agent: limitsTestClaudeHeadless, own: limitsTestReversed, control: limitsOn()})
		a := w.says(t, says, form)
		if a.Setup == nil || len(a.Setup.Pick) != 2 {
			t.Fatalf("%s, one of two: %+v", says, a.Parts)
		}
		for _, p := range a.Setup.Pick {
			if strings.Contains(p.Text, "This is already the order.") != strings.Contains(p.Title, "example-api") {
				t.Errorf("%s: %+v", says, p)
			}
		}
	}
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	if a := w.says(t, "active coordinators go to sonnet 5.5 high, then gpt-5.3-codex", strings.Replace(whole, "medium", "high", 1)); a.Setup == nil || strings.Contains(a.Setup.Pick[0].Text, "This is already the order.") {
		t.Fatalf("another effort is a change: %+v %+v", a.Parts, a.Setup)
	}
}

func TestAskNeverOpensMoreThanTheListHad(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsTestCodexWith(limitsTestOpen), own: limitsTestCodexSteps("sandbox: workspace-write"), control: limitsOn()})
	a := w.says(t, "add gpt-5.3-codex as the last step for example-api", `{"setup":"fallbacks","op":"add_last","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"gpt-5.3-codex"}]}`)
	if a.Setup == nil || a.Setup.Question != nil {
		t.Fatalf("answer = %+v %+v", a.Parts, a.Setup)
	}
	r := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex"))
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "Step 2 gets no network access, as in the list it had.") {
		t.Fatalf("text = %q", c.Text)
	}
	limitsTestSaved(t, r)
	limitsTestReach(t, w.reload(t, "example-api").FallbackSet.Candidates[1].Agent, false)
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

func (w *limitsAskWorld) saysTicked(t *testing.T, question, rerun, form string, ticked ...string) *ask.Answer {
	t.Helper()
	w.stub.text = `{"parts":[],"cites":[],"setup":` + form + `}`
	keys := []string{}
	for _, name := range ticked {
		keys = append(keys, w.key(name))
	}
	conv, _, err := w.svc.AskTicked(question, w.conv, rerun, keys)
	if err != nil {
		t.Fatal(err)
	}
	w.svc.Wait(conv)
	c, err := w.svc.Conversation(conv)
	if err != nil {
		t.Fatal(err)
	}
	return c.Exchanges[len(c.Exchanges)-1].Answer
}

func limitsAskThree(t *testing.T) *limitsAskWorld {
	w := newLimitsAskWorld(t, "claude", "codex")
	for _, name := range []string{"example-api", "example-docs", "example-site"} {
		w.add(t, limitsTestLoop{name: name, agent: limitsTestClaudeHeadless, control: limitsOn()})
	}
	return w
}

func limitsAskTicks(t *testing.T, a *ask.Answer, want ...string) {
	t.Helper()
	if a == nil || a.Setup == nil || a.Setup.Question != nil {
		t.Fatalf("answer = %+v", a)
	}
	ticked, _, _ := limitsAskPicks(a.Setup)
	if slices.Sort(ticked); !slices.Equal(ticked, want) {
		t.Fatalf("ticked = %q, want %q", ticked, want)
	}
}

func TestAskKeepsTheTicksAPersonChanged(t *testing.T) {
	const form = `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"low"}]}`
	without := func(name string) string {
		return strings.Replace(form, `"active"`, `"active","except":["`+name+`"]`, 1)
	}
	w := limitsAskThree(t)
	limitsAskTicks(t, w.says(t, "active ones go to opus 5.6 low", form), "example-api", "example-docs", "example-site")
	limitsAskTicks(t, w.saysTicked(t, "make it high", "", strings.Replace(form, "low", "high", 1), "example-site"), "example-site")
	limitsAskTicks(t, w.saysTicked(t, "leave example-api out", "", without("example-api"), "example-api", "example-docs"), "example-docs")
	limitsAskTicks(t, w.saysTicked(t, "put example-api back", "", form, "example-docs"), "example-api", "example-docs")
	limitsAskTicks(t, w.saysTicked(t, "leave example-docs out", "", form, "example-api", "example-docs"), "example-api")
}

func TestAskKeepsTheTicksWhenTheWordsNameNobody(t *testing.T) {
	const form = `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"low"}]}`
	named := strings.Replace(form, `"active"`, `"named","names":["example-api","example-docs","example-site"]`, 1)
	for name, tt := range map[string]struct {
		says, form string
		want       []string
	}{
		"another which":     {"make it high", strings.Replace(form, "low", "high", 1), []string{"example-site"}},
		"names instead":     {"make it high", strings.Replace(named, "low", "high", 1), []string{"example-site"}},
		"everything":        {"make it high", strings.Replace(strings.Replace(form, "low", "high", 1), "active", "all", 1), []string{"example-site"}},
		"new ones":          {"make it high", strings.Replace(strings.Replace(form, "low", "high", 1), "active", "new", 1), []string{"example-site"}},
		"everyone":          {"actually everyone", form, []string{"example-api", "example-docs", "example-site"}},
		"everyone, by name": {"actually everyone", strings.Replace(form, `"active"`, `"named","names":["example-site"]`, 1), []string{"example-api", "example-docs", "example-site"}},
		"left out, by name": {"leave example-site out and keep it low", strings.Replace(named, `,"example-site"`, "", 1), nil},
	} {
		w := limitsAskThree(t)
		limitsAskTicks(t, w.says(t, "active ones go to opus 5.6 low", form), "example-api", "example-docs", "example-site")
		a := w.saysTicked(t, tt.says, "", tt.form, "example-site")
		if a.Setup == nil || a.Setup.Default {
			t.Fatalf("%s: %+v %+v", name, a.Parts, a.Setup)
		}
		ticked, _, _ := limitsAskPicks(a.Setup)
		if slices.Sort(ticked); !slices.Equal(ticked, tt.want) {
			t.Errorf("%s: ticked = %q, want %q", name, ticked, tt.want)
		}
	}
	w := limitsAskThree(t)
	w.says(t, "active ones go to opus 5.6 low", form)
	limitsAskTicks(t, w.saysTicked(t, "leave example-api out", "", strings.Replace(named, `"example-api",`, "", 1), "example-api", "example-docs"), "example-docs")
	w = limitsAskThree(t)
	w.says(t, "active ones except example-docs go to opus 5.6 low", strings.Replace(form, `"active"`, `"active","except":["example-docs"]`, 1))
	limitsAskTicks(t, w.saysTicked(t, "make it high", "", strings.Replace(strings.Replace(named, `"example-docs",`, "", 1), "low", "high", 1), "example-api", "example-site"), "example-api", "example-site")
}

func TestAskTakesNoTicksFromAnotherRequest(t *testing.T) {
	named := func(name, model string) string {
		return `{"setup":"fallbacks","coordinators":{"which":"named","names":["` + name + `"]},"steps":[{"model":"` + model + `"}]}`
	}
	w := limitsAskThree(t)
	limitsAskTicks(t, w.says(t, "example-api goes to opus 5.6", named("example-api", "opus 5.6")), "example-api")
	if a := w.saysTicked(t, "example-site goes to opus", "", named("example-site", "opus"), "example-api"); a.Setup == nil || a.Setup.Question == nil {
		t.Fatalf("no question: %+v", a)
	}
	limitsAskTicks(t, w.saysTicked(t, "Opus 5.6", "", named("example-site", "Opus 5.6"), "example-api"), "example-site")
}

func TestAskALargerModelKeepsThePersonsTicks(t *testing.T) {
	w := limitsAskThree(t)
	cfg := ask.DefaultConfig()
	cfg.Routes = []ask.Route{{Account: "acct-example", Model: "claude-haiku-5-5", Effort: "low"}, {Account: "acct-example", Model: "claude-sonnet-5-5", Effort: "low"}}
	if err := ask.SaveConfig(filepath.Join(w.root, "ask"), cfg, w.now); err != nil {
		t.Fatal(err)
	}
	const form = `{"setup":"fallbacks","coordinators":{"which":"active","except":["example-docs"]},"steps":[{"model":"opus 5.6"}]}`
	limitsAskTicks(t, w.says(t, "active ones except example-docs go to opus 5.6", form), "example-api", "example-site")
	c, err := w.svc.Conversation(w.conv)
	if err != nil {
		t.Fatal(err)
	}
	limitsAskTicks(t, w.saysTicked(t, "", c.Exchanges[0].ID, form, "example-site"), "example-site")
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
