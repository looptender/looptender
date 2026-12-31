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
