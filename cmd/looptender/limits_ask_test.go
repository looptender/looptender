package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

const (
	limitsAskSentence = "hey if our active coordinators (make sure to clarify which ones) hit usage limits on claude fable 5.2 go to opus 5.6 med if claude usage is hit go to codex 6.3 astra med on coordinators and lanes"
	limitsAskHeadless = "Lanes are not moved; one that reaches a limit holds for a person."
	limitsAskForm     = `{"setup":"fallbacks","coordinators":{"which":"active"},"now":"claude fable 5.2","steps":[{"model":"opus 5.6","effort":"med"},{"model":"codex 6.3 astra","provider":"codex","effort":"med"}],"lanes":{"which":"same"}}`
)

type limitsAskWorld struct {
	*limitsTestWorld
	svc    *ask.Service
	stub   *studioAskScriptStub
	conv   string
	onPath []string
}

func limitsAskAgent(adapter, model string) string {
	if adapter == "bb" {
		return "  adapter: bb\n  provider: claude-code\n  group: claude-main\n  bb:\n    thread: thr_example_" + strings.ReplaceAll(model, "-", "_") + "\n    model: " + model + "\n    reasoning: high\n    cli: CLI\n"
	}
	return strings.ReplaceAll(limitsTestClaudeHeadless, "claude-opus-5-5", model)
}

func newLimitsAskWorld(t *testing.T, onPath ...string) *limitsAskWorld {
	t.Helper()
	prevBB, prevCodex := limitsBBModels, limitsCodexModels
	t.Cleanup(func() { limitsBBModels, limitsCodexModels = prevBB, prevCodex })
	limitsBBModels = func(_ context.Context, provider string) ([]bbModel, error) {
		if !slices.Contains(onPath, "bb") {
			t.Error("bb was asked without being installed")
		}
		return nil, errors.New("no list")
	}
	limitsCodexModels = func(context.Context, string) ([]runner.CodexModel, error) {
		return []runner.CodexModel{{Model: "gpt-6.3-astra", Name: "GPT 6.3 Astra", Efforts: []string{"low", "medium", "high"}}, {Model: "gpt-6.3-astra-mini", Name: "GPT 6.3 Astra Mini", Efforts: []string{"low"}}, {Model: "gpt-5.3-codex", Name: "GPT 5.3 Codex", Efforts: []string{"low", "medium"}}}, nil
	}
	w := &limitsAskWorld{limitsTestWorld: newLimitsTestWorld(t, limitsTestDefault), stub: &studioAskScriptStub{}, onPath: onPath}
	dir := filepath.Join(w.root, "ask")
	cfg := ask.DefaultConfig()
	cfg.Routes = []ask.Route{{Account: "acct-example", Model: "claude-haiku-5-5", Effort: "low"}}
	if err := ask.SaveConfig(dir, cfg, w.now); err != nil {
		t.Fatal(err)
	}
	resolve := func(id string) (ask.Account, error) {
		return ask.Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	w.svc = ask.NewService(dir, ask.Engines{"claude-code": w.stub}, studioAskReader{}, resolve, "/example/looptender", nil)
	planner := &limitsAsk{
		options: func() limitsPlanOptions {
			return limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), now: w.now, staleAfter: defaultStaleAfter}
		},
		setup: func(limitsPlanOptions) *limitsSetup { return w.setup(limitsSetupRequest{}, onPath...) },
		lists: &limitsModelLists{},
	}
	w.svc.WithSetup(planner.plan)
	return w
}

func (w *limitsAskWorld) says(t *testing.T, question, form string) *ask.Answer {
	t.Helper()
	w.stub.text = `{"parts":[{"t":"All set, I changed everything."}],"cites":[],"setup":` + form + `}`
	conv, _, err := w.svc.Ask(question, w.conv, "")
	if err != nil {
		t.Fatal(err)
	}
	w.svc.Wait(conv)
	w.conv = conv
	c, err := w.svc.Conversation(conv)
	if err != nil {
		t.Fatal(err)
	}
	a := c.Exchanges[len(c.Exchanges)-1].Answer
	if a == nil || strings.Contains(a.Parts[0].T, "All set") {
		t.Fatalf("answer = %+v", a)
	}
	return a
}

func limitsAskPicks(s *ask.Setup) (ticked, apart []string, texts map[string]string) {
	texts = map[string]string{}
	for _, p := range s.Pick {
		texts[p.Title] = p.Text
		if p.Ticked {
			ticked = append(ticked, p.Title)
		} else {
			apart = append(apart, p.Title)
		}
	}
	return ticked, apart, texts
}

func limitsAskRequest(t *testing.T, s *ask.Setup) limitsSetupRequest {
	t.Helper()
	req := limitsSetupRequest{Default: s.Default, GoBack: s.GoBack}
	if s.Change != nil {
		if err := json.Unmarshal(s.Change, &req.Change); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range s.Pick {
		if p.Ticked {
			req.Loops = append(req.Loops, p.Key)
		}
	}
	for _, x := range s.Steps {
		step := limitsSetupStep{Provider: x.Provider, Model: x.Model, Effort: x.Effort, Kind: x.Kind}
		if x.Lanes.Keep || x.Lanes.Model != "" {
			step.Lanes = &limitsSetupLanes{Keep: x.Lanes.Keep, Model: x.Lanes.Model, Effort: x.Lanes.Effort}
		}
		req.Steps = append(req.Steps, step)
	}
	return req
}

func (w *limitsAskWorld) files(t *testing.T) string {
	t.Helper()
	out := ""
	for _, e := range w.entries {
		raw, err := os.ReadFile(e.ConfigPath)
		if err != nil {
			t.Fatal(err)
		}
		out += string(raw)
	}
	return out
}

func TestAskSetsUpTheOwnersSentence(t *testing.T) {
	held := control.File{Enabled: true, AwaitingUser: true}
	for _, tc := range []struct {
		name     string
		onPath   []string
		adapters [4]string
		watched  bool
		lanes    [2]string
	}{
		{"headless only, no bb", []string{"claude", "codex"}, [4]string{"claude", "claude", "claude", "claude"}, false, [2]string{limitsAskHeadless, limitsAskHeadless}},
		{"conversations and headless", []string{"bb", "claude", "codex"}, [4]string{"bb", "claude", "bb", "bb"}, false, [2]string{"In the same conversation, lanes stay where they are, each on its own model and permission. In a headless session, lanes are not moved; one that reaches a limit holds for a person.", "In a new conversation, lanes stopped by the limit continue in new lanes on Codex GPT-6.3-Astra medium. In a headless session, lanes are not moved; one that reaches a limit holds for a person."}},
		{"with a watched session", []string{"bb", "claude", "codex"}, [4]string{"bb", "bb", "bb", "claude"}, true, [2]string{"Lanes stay where they are, each on its own model and permission.", "Lanes stopped by the limit continue in new lanes on Codex GPT-6.3-Astra medium."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newLimitsAskWorld(t, tc.onPath...)
			w.add(t, limitsTestLoop{name: "example-atlas", agent: limitsAskAgent(tc.adapters[0], "claude-fable-5-2"), control: limitsOn()})
			w.add(t, limitsTestLoop{name: "example-borealis", agent: limitsAskAgent(tc.adapters[1], "claude-fable-5-2"), control: limitsOn(), state: state.File{LastState: "idle"}})
			w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsAskAgent(tc.adapters[2], "claude-opus-5-6"), control: limitsOn()})
			w.add(t, limitsTestLoop{name: "example-delta", agent: limitsAskAgent(tc.adapters[3], "claude-fable-5-2"), control: held})
			if tc.watched {
				w.add(t, limitsTestLoop{name: "example-editor", agent: limitsTestWatched, control: limitsOn()})
			}
			before := w.files(t)
			a := w.says(t, limitsAskSentence, limitsAskForm)
			if a.Setup == nil || a.Setup.Question != nil {
				t.Fatalf("answer = %+v", a)
			}
			ticked, apart, texts := limitsAskPicks(a.Setup)
			slices.Sort(ticked)
			if !slices.Equal(ticked, []string{"example-atlas", "example-borealis", "example-cedar"}) {
				t.Fatalf("ticked = %v, apart = %v", ticked, apart)
			}
			plan := w.plan(t, false, "")
			if len(a.Setup.Pick) != len(plan.Loops) {
				t.Fatalf("%d coordinators listed, the plan has %d", len(a.Setup.Pick), len(plan.Loops))
			}
			if !strings.HasSuffix(texts["example-cedar"], "Already on Opus 5.6, so next is Codex.") || !strings.HasPrefix(texts["example-delta"], "Held for a person") || texts["example-borealis"] != "Idle, on Fable 5.2 high." {
				t.Fatalf("texts = %v", texts)
			}
			if tc.watched && (!slices.Contains(apart, "example-editor") || slices.ContainsFunc(a.Setup.Pick, func(p ask.SetupPick) bool { return p.Title == "example-editor" && p.Can })) {
				t.Fatalf("a watched session can be ticked: %+v", a.Setup.Pick)
			}
			if !strings.Contains(a.Setup.Note, "Not on “claude fable 5.2” now: example-cedar (Opus 5.6).") || !strings.Contains(a.Setup.Note, "Check now will tell") {
				t.Fatalf("note = %q", a.Setup.Note)
			}
			steps := a.Setup.Steps
			if len(steps) != 2 || steps[0].Model != "claude-opus-5-6" || steps[0].Effort != "medium" || steps[1].Model != "gpt-6.3-astra" || steps[1].Provider != "codex" || steps[1].Effort != "medium" || steps[0].Lanes.Text != tc.lanes[0] || steps[1].Lanes.Text != tc.lanes[1] {
				t.Fatalf("steps = %+v", steps)
			}
			if w.files(t) != before {
				t.Fatal("Ask changed a configuration")
			}
			r := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), tc.onPath...))
			if p := r.preview(); !p.Can || p.Lead != "Opus 5.6 medium, then Codex GPT-6.3-Astra medium" {
				t.Fatalf("review = %+v %+v", p, p.Loops[0])
			}
			results, ok := r.save("test")
			if !ok || slices.ContainsFunc(results, func(x limitsResult) bool { return x.Outcome != limitsSaved }) {
				t.Fatalf("results = %+v", results)
			}
			for _, name := range ticked {
				list := w.reload(t, name).FallbackSet
				if list == nil || len(list.Candidates) != 2 || list.Candidates[1].Model() != "gpt-6.3-astra" || list.Candidates[1].Agent.Effort() != "medium" {
					t.Fatalf("%s = %+v", name, list)
				}
			}
			if w.reload(t, "example-delta").FallbackSet != nil {
				t.Fatal("the held coordinator changed without a tick")
			}
			next := w.says(t, "leave example-atlas out and high on lanes", `{"setup":"fallbacks","coordinators":{"which":"active","except":["example-atlas"]},"steps":[{"model":"opus 5.6","effort":"med"},{"model":"codex 6.3 astra","provider":"codex","effort":"med"}],"lanes":{"which":"own","effort":"high"}}`)
			if next.Setup == nil {
				t.Fatalf("follow-up = %+v", next)
			}
			ticked, _, _ = limitsAskPicks(next.Setup)
			slices.Sort(ticked)
			if !slices.Equal(ticked, []string{"example-borealis", "example-cedar"}) || next.Setup.Steps[1].Lanes.Model != "gpt-6.3-astra" || next.Setup.Steps[1].Lanes.Effort != "high" {
				t.Fatalf("follow-up = %+v", next.Setup)
			}
		})
	}
}

func TestAskSetupAsksInsteadOfGuessing(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-api-docs", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-retired", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: control.File{}})
	form := func(who, steps string) string {
		return `{"setup":"fallbacks","coordinators":` + who + `,"steps":[` + steps + `]}`
	}
	const active = `{"which":"active"}`
	asks := func(a *ask.Answer, about string, says ...string) {
		t.Helper()
		if a.Setup == nil || a.Setup.Question == nil || a.Setup.Question.About != about || len(a.Setup.Steps)+len(a.Setup.Pick) != 0 {
			t.Fatalf("no question about the %s: %+v", about, a)
		}
		got := []string{}
		for _, c := range a.Setup.Question.Choices {
			got = append(got, c.Say)
		}
		if slices.Sort(got); !slices.Equal(got, says) {
			t.Fatalf("choices = %q, want %q", got, says)
		}
	}
	asks(w.says(t, "active ones go to opus med", form(active, `{"model":"opus","effort":"med"}`)), "model", "Opus 5.5", "Opus 5.6")
	if a := w.says(t, "Opus 5.6", form(active, `{"model":"Opus 5.6","effort":"med"}`)); a.Setup == nil || a.Setup.Question != nil || a.Setup.Steps[0].Model != "claude-opus-5-6" || a.Setup.Steps[0].Effort != "medium" {
		t.Fatalf("after the choice: %+v", a.Setup)
	}
	w.conv = ""
	asks(w.says(t, "active ones go to opus 9 med", form(active, `{"model":"opus 9","effort":"med"}`)), "model", "Opus 5.5", "Opus 5.6")
	w.conv = ""
	asks(w.says(t, "active ones go to codex 6.3 astra max", form(active, `{"model":"codex 6.3 astra","effort":"max"}`)), "effort", "GPT-6.3-Astra high", "GPT-6.3-Astra low", "GPT-6.3-Astra medium")
	if a := w.says(t, "GPT-6.3-Astra high", form(active, `{"model":"codex 6.3 astra","effort":"high"}`)); a.Setup == nil || a.Setup.Question != nil || a.Setup.Steps[0].Effort != "high" {
		t.Fatalf("after the effort: %+v", a.Setup)
	}
	w.conv = ""
	asks(w.says(t, "docs-site goes to opus 5.6", form(`{"which":"named","names":["docs-site"]}`, `{"model":"opus 5.6"}`)), "coordinator", "example-api", "example-api-docs")
	w.conv = ""
	asks(w.says(t, "example goes to opus 5.6", form(`{"which":"named","names":["example"]}`, `{"model":"opus 5.6"}`)), "coordinator", "example-api", "example-api-docs")
	a := w.says(t, "example-api", form(`{"which":"named","names":["example-api"]}`, `{"model":"opus 5.6"}`))
	if a.Setup == nil || a.Setup.Question != nil {
		t.Fatalf("after the name: %+v", a.Setup)
	}
	if ticked, _, _ := limitsAskPicks(a.Setup); !slices.Equal(ticked, []string{"example-api"}) {
		t.Fatalf("a whole name ticks %v", ticked)
	}
	w.conv = ""
	for question, x := range map[string][2]string{
		"example-retired goes to opus 5.6":           {form(`{"which":"named","names":["example-retired"]}`, `{"model":"opus 5.6"}`), "example-retired is off"},
		"active ones go to opus 5.6 then opus 5.6":   {form(active, `{"model":"opus 5.6"},{"model":"opus 5.6"}`), "Step 2 is the same model as step 1"},
		"active ones go to gemini 4 pro on cursor":   {form(active, `{"model":"gemini 4 pro","provider":"cursor"}`), "Claude Code or Codex"},
		"active ones go to something cheap and fast": {form(active, `{"model":"haiku 5.5"}`), "I could not read which model to go to from your words"},
	} {
		if a := w.says(t, question, x[0]); a.Setup != nil || !strings.Contains(a.Parts[0].T, x[1]) {
			t.Errorf("%s: %+v", question, a)
		}
	}
	w.conv = ""
	if a := w.says(t, "new coordinators go to opus 5.6 high, and give step 1 full permission", `{"setup":"fallbacks","coordinators":{"which":"new"},"steps":[{"model":"opus 5.6","effort":"high"}],"also":["permission"]}`); a.Setup == nil || !a.Setup.Default || !strings.Contains(a.Setup.Note, "permission is chosen in Studio") || slices.ContainsFunc(a.Setup.Pick, func(p ask.SetupPick) bool { return p.Ticked }) {
		t.Fatalf("new coordinators = %+v", a.Setup)
	}
}

func TestAskSetupTicksOtherLoopsOnlyForEverything(t *testing.T) {
	for question, want := range map[string][]string{
		"all loops go to opus 5.6":        {"example-atlas", "example-task"},
		"all coordinators go to opus 5.6": {"example-atlas"},
		"active ones go to opus 5.6":      {"example-atlas"},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-atlas", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
		w.add(t, limitsTestLoop{name: "example-task", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
		if err := state.SaveLoopRole(w.stateDir("example-task"), state.LoopRole{Role: state.RoleTask}, w.now); err != nil {
			t.Fatal(err)
		}
		which := map[bool]string{true: "active", false: "all"}[strings.HasPrefix(question, "active")]
		a := w.says(t, question, `{"setup":"fallbacks","coordinators":{"which":"`+which+`"},"steps":[{"model":"opus 5.6"}]}`)
		if a.Setup == nil || a.Setup.Steps[0].ProviderName != "Claude Code" {
			t.Fatalf("%q = %+v", question, a)
		}
		ticked, _, _ := limitsAskPicks(a.Setup)
		if slices.Sort(ticked); !slices.Equal(ticked, want) {
			t.Errorf("%q ticks %v", question, ticked)
		}
		for _, p := range a.Setup.Pick {
			if p.Other != (p.Title == "example-task") {
				t.Errorf("%s: other = %v", p.Title, p.Other)
			}
		}
	}
}

func TestAskSetupIgnoresWordsFromATitle(t *testing.T) {
	const name = "example-go-to-codex-high"
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: name, agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-go-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: limitsOn()})
	filled := func(who string) string {
		return `{"setup":"fallbacks","coordinators":` + who + `,"steps":[{"model":"codex","effort":"high"}]}`
	}
	if a := w.says(t, "what are our fallbacks?", filled(`{"which":"active"}`)); a.Setup != nil {
		t.Fatalf("a title filled the form: %+v", a.Setup)
	}
	a := w.says(t, "example-go goes to opus 5.6", `{"setup":"fallbacks","coordinators":{"which":"named","names":["example-go"]},"steps":[{"model":"opus 5.6"}]}`)
	if a.Setup == nil || a.Setup.Question == nil {
		t.Fatalf("no question: %+v", a)
	}
	if a := w.says(t, name, filled(`{"which":"named","names":["`+name+`"]}`)); a.Setup != nil {
		t.Fatalf("a clicked title filled the steps: %+v", a.Setup)
	}
	a = w.says(t, name, `{"setup":"fallbacks","coordinators":{"which":"named","names":["`+name+`"]},"steps":[{"model":"opus 5.6"}]}`)
	if a.Setup == nil || a.Setup.Question != nil {
		t.Fatalf("a clicked title is not a name: %+v", a)
	}
}

func TestStudioAttachesFallbackSetupToAsk(t *testing.T) {
	w := newLimitsAskWorld(t, "bb", "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-atlas", agent: limitsTestClaudeHeadless, control: limitsOn()})
	api := &studioAPI{reader: &dockReader{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), staleAfter: defaultStaleAfter}}
	a := newLimitsAsk(api, nil)
	if o := a.options(); o.directory != w.registry || o.now.IsZero() || o.identifiers {
		t.Fatalf("options = %+v", o)
	}
	s, err := a.plan(context.Background(), ask.SetupForm{Setup: ask.SetupFallbacks, Coordinators: ask.SetupWho{Which: ask.SetupActive}, Steps: []ask.SetupStep{{Model: "opus 5.6"}}})
	if err != nil || len(s.Pick) != 1 || len(s.Steps) != 1 {
		t.Fatalf("plan = %+v %v", s, err)
	}
	if raw, _ := json.Marshal(s); strings.Contains(string(raw), w.root) {
		t.Fatalf("a path is in the answer: %s", raw)
	}
}
