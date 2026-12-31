package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/control"
)

func TestAskTakesOrdinaryWordings(t *testing.T) {
	const (
		opus     = `{"model":"opus 5.6","effort":"med"}`
		astra    = `{"model":"codex 6.3 astra","provider":"codex","effort":"med"}`
		both     = opus + `,` + astra
		active   = `{"which":"active"}`
		whole    = "Opus 5.6 medium, then Codex GPT-6.3-Astra medium"
		keep     = `,"lanes":{"which":"keep"}`
		takesOut = "Takes out Codex GPT-5.3-Codex."
		swaps    = "Puts Codex GPT-5.3-Codex before Sonnet 5.5."
	)
	form := func(op, who, steps, rest string) string {
		return `{"setup":"fallbacks","op":"` + op + `","coordinators":` + who + `,"steps":[` + steps + `]` + rest + `}`
	}
	replace := form("replace", active, both, "")
	remove := form("remove", active, `{"model":"codex"}`, "")
	swap := form("add_before", active, `{"model":"codex"}`, `,"before":{"model":"sonnet"}`)
	for _, tc := range []struct{ typed, form, want string }{
		{limitsAskSentence, limitsAskForm, whole},
		{"our active collaborators go to opus 5.6 med then codex 6.3 astra med", replace, whole},
		{"active cordinators go to opus 5.6 med then codex 6.3 astra med", replace, whole},
		{"active coordinators go to opus 5.6 then codex 6.3 astra, both on medium", replace, whole},
		{"active coordinators go to opus 5.6 with medium thinking", form("replace", active, opus, ""), "Opus 5.6 medium"},
		{"active coordinators go to medium opus 5.6", form("replace", active, opus, ""), "Opus 5.6 medium"},
		{"get rid of codex for our coordinators", remove, takesOut},
		{"codex before sonnet for our coordinators", swap, swaps},
		{"opus 5.6 before codex 5.3 for our coordinators", form("add_before", active, `{"model":"opus 5.6"}`, `,"before":{"model":"codex 5.3"}`), "Puts Opus 5.6 before Codex GPT-5.3-Codex."},
		{"active coordinators go to opus 5.6 meduim", form("replace", active, `{"model":"opus 5.6","effort":"meduim"}`, ""), "Opus 5.6 medium"},
		{"active coordinators go to atsra 6.3", form("replace", active, `{"model":"atsra 6.3"}`, ""), "asks model: No model here is called “atsra 6.3”."},

		{"add fallbacks for our active coordinators: opus 5.6 med then codex 6.3 astra med", replace, whole + " | guessed op"},
		{"active coordinators go to opus 5.6 med then codex 6.3 astra med but not the lanes", form("replace", active, both, keep), whole + ", lanes keep"},
		{"active coordinators go to opus 5.6 med, leave the lanes alone, and if claude runs out go to codex 6.3 astra med", form("replace", active, both, keep), whole + ", lanes keep"},
		{"when claude runs out move everyone to codex 6.3 astra med", form("replace", active, astra, ""), "Codex GPT-6.3-Astra medium"},
		{"set fallbacks to opus 5.6 med then codex 6.3 astra med", replace, whole + " | guessed coordinator"},
		{"the coordinator should go to opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium"},
		{"everybody goes to opus 5.6 med then codex 6.3 astra med", replace, whole},
		{"active coordinators go to opus 5.6 and codex 6.3 astra, medium effort", replace, whole},
		{"active coordinators go to opus 5.6 meduim", form("replace", active, `{"model":"opus 5.6","effort":"medium"}`, ""), "Opus 5.6 medium"},
		{"any coordinator I start from here on goes to opus 5.6 med", form("replace", `{"which":"new"}`, opus, ""), "default list, Opus 5.6 medium"},
		{"coordinators I create next go to opus 5.6 med", form("replace", `{"which":"new"}`, opus, ""), "default list, Opus 5.6 medium"},
		{"our coordinators should stop using codex", remove, takesOut},
		{"our coordinator doesn't need codex any more", remove, takesOut},
		{"no more codex for our coordinators", remove, takesOut},
		{"swap sonnet and codex for our coordinators", swap, swaps},
		{"prefer codex over sonnet for our coordinators", swap, swaps},
		{"move sonnet after codex for our coordinators", swap, swaps},
		{"remove the old fallbacks of our coordinators and go to opus 5.6 med then codex 6.3 astra med", replace, whole},

		{"example-api goes to opus 5.6 med", form("replace", active, opus, ""), "example-api only, Opus 5.6 medium | guessed coordinator"},
		{"active coordinators except example-api go to opus 5.6 med", form("replace", active, opus, ""), "example-site only, Opus 5.6 medium | guessed coordinator"},
		{"active coordinators go to astra (6.2)", form("replace", active, `{"model":"astra"}`, ""), "asks model: No model here is called “astra 6.2”."},
		{"active coordinators go to opsu 5.6", form("replace", active, `{"model":"opus 5.6"}`, ""), "asks model: “opus 5.6” is not in your words as it is written."},
		{"example-api goes to opus 5.6", form("remove", `{"which":"named","names":["example-api"]}`, `{"model":"codex"},{"model":"opus 5.6"}`, ""), "asks model: “codex” is not in your words as it is written."},
		{"codex 5.3 for our coordinators", form("remove", active, `{"model":"codex 5.3"}`, ""), "asks op: I could not tell what to do with GPT-5.3-Codex."},
		{"put opus 5.6 before something for our coordinators", form("add_before", active, `{"model":"opus 5.6"}`, ""), "asks model: I could not read which step it goes before."},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		for _, name := range []string{"example-api", "example-site"} {
			w.add(t, limitsTestLoop{name: name, agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, control: limitsOn()})
		}
		w.add(t, limitsTestLoop{name: "example-held", agent: limitsAskAgent("claude", "claude-fable-5-2"), control: control.File{Enabled: true, AwaitingUser: true}})
		a := w.says(t, tc.typed, tc.form)
		if got := limitsAskOutcome(a); got != tc.want {
			t.Errorf("%q\n got %s\nwant %s", tc.typed, got, tc.want)
		}
		if a.Setup != nil && a.Setup.Question == nil && len(a.Setup.Guessed) > 0 && a.Setup.Note == "" {
			t.Errorf("%q: a guess is not said", tc.typed)
		}
	}
}

func limitsAskOutcome(a *ask.Answer) string {
	if a.Setup == nil {
		return "nothing: " + a.Parts[0].T
	}
	if q := a.Setup.Question; q != nil {
		return "asks " + q.About + ": " + q.Lead
	}
	out := a.Setup.ChangeText
	if a.Setup.Default {
		out = "default list, "
		if !strings.Contains(a.Setup.Note, "This is the default list, which coordinators you start later get.") {
			out = "default list unsaid, "
		}
	}
	names, lanes := []string{}, ""
	for _, s := range a.Setup.Steps {
		names = append(names, limitsShortWords(s.Provider, s.Model, s.Effort))
		if s.Lanes.Keep {
			lanes = ", lanes keep"
		}
	}
	out += strings.Join(names, ", then ") + lanes
	ticked, _, _ := limitsAskPicks(a.Setup)
	if len(ticked) == 1 {
		out = ticked[0] + " only, " + out
	}
	if len(a.Setup.Guessed) > 0 {
		out += " | guessed " + strings.Join(a.Setup.Guessed, " ")
	}
	return out
}

func TestAskOffersBothWhenTwoStepsFit(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	own := strings.TrimSuffix(limitsTestHeadlessSteps, "\n") + `
  - id: astra
    provider: codex
    adapter: codex
    group: codex-b
    codex: {cli: CLI, workdir: WORKDIR, model: gpt-6.3-astra}
`
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: own, control: limitsOn()})
	a := w.says(t, "take codex out for our coordinators", `{"setup":"fallbacks","op":"remove","coordinators":{"which":"active"},"steps":[{"model":"codex"}]}`)
	if a.Setup == nil || a.Setup.Question == nil {
		t.Fatalf("answer = %+v", a)
	}
	last := a.Setup.Question.Choices[len(a.Setup.Question.Choices)-1]
	if last.Label != "Both" {
		t.Fatalf("choices = %+v", a.Setup.Question.Choices)
	}
	a = w.says(t, last.Say, `{"setup":"fallbacks","op":"remove","coordinators":{"which":"active"},"steps":[{"model":"GPT 5.3 Codex"},{"model":"GPT 6.3 Astra"}]}`)
	if got := limitsAskOutcome(a); got != "example-api only, Takes out Codex GPT-5.3-Codex and Codex GPT-6.3-Astra." {
		t.Fatalf("both = %s", got)
	}
}

func TestAskSaysWhyNoTickedCoordinatorCanTakeAChange(t *testing.T) {
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, control: limitsOn()})
	a := w.says(t, "take sonnet and codex out for our coordinators", `{"setup":"fallbacks","op":"remove","coordinators":{"which":"active"},"steps":[{"model":"sonnet"},{"model":"codex"}]}`)
	if a.Setup != nil || a.Parts[0].T != "Nothing was set up. example-api: That would leave it with no fallbacks. Keep at least one step." {
		t.Fatalf("answer = %+v %+v", a.Parts, a.Setup)
	}
}

func TestAskMarksAFormThatContradictsTheWords(t *testing.T) {
	const (
		opus    = `{"model":"opus 5.6","effort":"med"}`
		astra   = `{"model":"codex 6.3 astra","effort":"med"}`
		haiku   = `{"model":"haiku 5.5","effort":"low"}`
		short   = `{"model":"haiku"}`
		active  = `{"which":"active"}`
		api     = `{"which":"named","names":["example-api"]}`
		order   = "Your words name these steps in another order, so check the order."
		adds    = "I took this as adding to the list, not as a new list."
		apart   = "You named example-site, and this does not tick it, so check the ticks."
		last    = "Your words say last, and this puts it first, so check the order."
		asksNot = "asks op: You said “not” before Opus 5.6, and I read it as a step."
	)
	form := func(op, who, steps, rest string) string {
		return `{"setup":"fallbacks","op":"` + op + `","coordinators":` + who + `,"steps":[` + steps + `]` + rest + `}`
	}
	for _, tc := range []struct{ typed, form, want, says string }{
		{"active coordinators go to opus 5.6 med then codex 6.3 astra med", form("replace", active, astra+","+opus, ""), "Codex GPT-6.3-Astra medium, then Opus 5.6 medium | guessed op", order},
		{"active coordinators go to opus 5.6 med then codex 6.3 astra med", form("replace", active, opus, ""), "Opus 5.6 medium | guessed op", "You also said “codex 6.3 astra”. No step here has that, so check the steps."},
		{"example-api and example-site go to opus 5.6 med", form("replace", api, opus, ""), "example-api only, Opus 5.6 medium | guessed coordinator", apart},
		{"put haiku 5.5 low last for our coordinators", form("add_first", active, haiku, ""), "Puts Haiku 5.5 low first. | guessed op", last},
		{"put haiku last for our coordinators", form("replace", active, short, ""), "Adds Haiku 5.5 as the last step. | guessed op", adds},
		{"our coordinators also get haiku", form("replace", active, short, ""), "Adds Haiku 5.5 as the last step. | guessed op", adds},
		{"haiku as an extra step for our coordinators", form("replace", active, short, ""), "Adds Haiku 5.5 as the last step. | guessed op", adds},
		{"move sonnet after codex for our coordinators", form("add_before", active, `{"model":"sonnet"}`, `,"before":{"model":"codex"}`), "nothing: This is already the order. You said “after”, and this may be the other way round, so check the order.", ""},
		{"active coordinators go to opus 5.6 med, lanes too", form("replace", active, opus, `,"lanes":{"which":"keep"}`), "Opus 5.6 medium, lanes keep | guessed lanes", "You named lanes, and this leaves them where they are"},
		{"example-api next goes to opus 5.6 med", form("replace", `{"which":"new"}`, opus, ""), "default list, Opus 5.6 medium | guessed coordinator", "You named example-api, and this does not tick it, so check the ticks."},
		{"dont use opus 5.6 for example-api", form("replace", api, opus, ""), asksNot, ""},

		{"if claude runs out go to codex 6.3 astra med", form("remove", active, astra, ""), "Codex GPT-6.3-Astra medium | guessed coordinator op", "I took this as a new list, not as taking a step out."},
		{"i don't want example-api to go to sonnet 5.5", form("remove", api, `{"model":"sonnet 5.5"}`, ""), "asks op: I could not tell what to do with Sonnet 5.5.", ""},
		{"example-api should not go to codex", form("remove", api, `{"model":"codex"}`, ""), "asks op: I could not tell what to do with GPT-5.3-Codex.", ""},
		{"nobody should go to sonnet 5.5 on example-api", form("remove", api, `{"model":"sonnet 5.5"}`, ""), "asks op: I could not tell what to do with Sonnet 5.5.", ""},
		{"example-api must not end up going to sonnet 5.5", form("remove", api, `{"model":"sonnet 5.5"}`, ""), "asks op: I could not tell what to do with Sonnet 5.5.", ""},
		{"avoid going to sonnet 5.5 on example-api", form("remove", api, `{"model":"sonnet 5.5"}`, ""), "asks op: I could not tell what to do with Sonnet 5.5.", ""},
		{"cancel the move to sonnet 5.5 for example-api", form("remove", api, `{"model":"sonnet 5.5"}`, ""), "asks op: I could not tell what to do with Sonnet 5.5.", ""},
		{"don't move example-api to opus 5.6", form("replace", api, opus, ""), asksNot, ""},
		{"active coordinators never go to opus 5.6 med, then codex 6.3 astra med", form("replace", active, opus+","+astra, ""), asksNot, ""},
		{"move codex after sonnet for our coordinators", form("add_before", active, `{"model":"codex"}`, `,"before":{"model":"sonnet"}`), "Puts Codex GPT-5.3-Codex before Sonnet 5.5. | guessed op", "You said “after”, and this may be the other way round, so check the order."},
		{"put haiku 5.5 low first for our coordinators", form("add_last", active, haiku, ""), "Adds Haiku 5.5 low as the last step. | guessed op", "Your words say first, and this puts it last, so check the order."},
		{"put sonnet before codex for our coordinators", form("add_before", active, `{"model":"codex"}`, `,"before":{"model":"sonnet"}`), "Puts Codex GPT-5.3-Codex before Sonnet 5.5. | guessed op", "You said “before”"},
		{"active coordinators go to opus 5.6 extra high", form("replace", active, `{"model":"opus 5.6","effort":"extra high"}`, ""), "Opus 5.6 xhigh", ""},
		{"active coordinators go to opus 5.6 med instead of sonnet", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"when sonnet 5.5 hits the limit our coordinators go to opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"our coordinators on sonnet 5.5 go to opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"don't wait, move our coordinators to opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"our coordinators should not use codex but go to opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"for our coordinators never codex but opus 5.6 med", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"don't use codex go to opus 5.6 med for our coordinators", form("replace", active, opus, ""), "Opus 5.6 medium", ""},
		{"active coordinators go to opus 5.6", form("replace", active, `{"model":"opus 5.6","effort":"high"}`, ""), "Opus 5.6", "I left out the effort “high”, because you did not say it."},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		for _, name := range []string{"example-api", "example-site"} {
			w.add(t, limitsTestLoop{name: name, agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, control: limitsOn()})
		}
		a := w.says(t, tc.typed, tc.form)
		if got := limitsAskOutcome(a); got != tc.want {
			t.Errorf("%q\n got %s\nwant %s", tc.typed, got, tc.want)
			continue
		}
		if a.Setup == nil {
			continue
		}
		if q := a.Setup.Question; q != nil && len(q.Choices) < 2 {
			t.Errorf("%q: choices = %+v", tc.typed, q.Choices)
		}
		if a.Setup.Question == nil && (!strings.Contains(a.Setup.Note, tc.says) || len(a.Setup.Guessed) > 0 && a.Setup.Note == "") {
			t.Errorf("%q: note = %q, want %q", tc.typed, a.Setup.Note, tc.says)
		}
	}
}

func TestAskAnswersAQuestionWithoutASetup(t *testing.T) {
	const form = `{"setup":"fallbacks","op":"replace","coordinators":{"which":"named","names":["example-api"]},"steps":[{"model":"opus 5.6"}]}`
	w := limitsAskThree(t)
	a := w.says(t, "what happens when example-api hits a limit on opus 5.6?", form)
	if a.Setup != nil || !strings.HasPrefix(a.Parts[0].T, "example-api: ") || strings.Contains(a.Parts[0].T, "example-site") || !strings.HasSuffix(a.Parts[0].T, limitsBasisText+" Nothing was set up. To set fallbacks, this works: “active coordinators: Opus medium, then Codex medium”.") {
		t.Fatalf("answer = %+v %+v", a.Parts, a.Setup)
	}
	for _, request := range []string{"can you move example-api to opus 5.6?", "how do I move example-api to opus 5.6 at a limit?"} {
		if a = w.says(t, request, form); a.Setup == nil {
			t.Fatalf("%s: a request that is a question = %+v", request, a.Parts)
		}
	}
}

func TestAskPointsToTheEditorWhenAStepNeedsAPermission(t *testing.T) {
	const says = "A new step needs a permission here. Choose it in Studio's fallbacks editor."
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	for name, tt := range map[string]struct {
		own, model string
		want       bool
	}{
		"nothing readable": {limitsTestCodexSteps("account: \"\""), "haiku 5.5", true},
		"plan leaves":      {limitsTestThree, "haiku 5.5", true},
		"readable":         {limitsTestHeadlessSteps, "haiku 5.5", false},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-api", agent: full, own: strings.Replace(tt.own, ", account: \"\"", "", 1), control: limitsOn()})
		a := w.says(t, "our coordinators go to "+tt.model, `{"setup":"fallbacks","op":"replace","coordinators":{"which":"active"},"steps":[{"model":"`+tt.model+`"}]}`)
		if a.Setup == nil || a.Setup.Question != nil {
			t.Fatalf("%s: %+v %+v", name, a.Parts, a.Setup)
		}
		c := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex")).preview().Loops[0]
		if got := strings.Contains(a.Setup.Pick[0].Text, says); got != tt.want || (c.Change == limitsRefused) != tt.want {
			t.Errorf("%s: row %q, review %s %q", name, a.Setup.Pick[0].Text, c.Change, c.Text)
		}
	}
}
