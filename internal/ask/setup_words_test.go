package ask

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func setupTestSteps(steps string) string {
	return `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[` + steps + `]}`
}

func TestSetupTakesTheWholeNameThatWasTyped(t *testing.T) {
	for _, tc := range []struct {
		typed, model, want string
		beside             []string
	}{
		{"active ones go to codex 6.3 astra med", "astra", "6.3 astra", nil},
		{"active ones go to opus 5.6 med", "opus", "opus 5.6", nil},
		{"active ones go to opus 5 6", "opus 5", "opus 5 6", nil},
		{"active ones go to astra mini low", "astra", "astra", []string{"to", "mini"}},
		{"active ones go to step 2 opus", "opus", "opus", []string{"2"}},
		{"active ones: 1. opus 2. haiku", "opus", "opus", nil},
		{"active ones go to opus, 5.6", "opus", "opus 5.6", nil},
		{"active ones go to astra (6.3)", "astra", "astra 6.3", nil},
		{"active ones go to astra version 6.3", "astra", "astra 6.3", nil},
		{"active ones go to version 6.3 of astra", "astra", "astra 6.3", nil},
		{"active ones go to opus, 2 of them later", "opus", "opus", []string{"to"}},
	} {
		f, problem := readSetupForm([]byte(setupTestSteps(`{"model":"`+tc.model+`"}`)), setupTalkOf(Conversation{}, tc.typed))
		if problem != "" || f.Steps[0].Model != tc.want || tc.beside != nil && !slices.Equal(f.Steps[0].Beside, tc.beside) {
			t.Errorf("%q, %q = %q beside %q, %v", tc.typed, tc.model, f.Steps[0].Model, f.Steps[0].Beside, problem)
		}
	}
}

func TestSetupSaysWhenAnEffortIsAGuess(t *testing.T) {
	for typed, want := range map[string]string{
		"active ones go to opus 5.6 high":                       "high",
		"active ones go to opus 5.6 (high)":                     "high",
		"active ones go to high opus 5.6":                       "high",
		"active ones go to opus 5.6 on high":                    "high",
		"active ones go to opus 5.6 then haiku, all on high":    "high",
		"active ones go to opus 5.6 then haiku, high effort":    "high",
		"this is high priority: active ones go to opus 5.6":     "",
		"all high priority coordinators go to opus 5.6":         "",
		"active ones go to opus 5.6":                            "",
		"active ones go to opus 5.6 on extra high":              ", a guess",
		"active ones go to opus 5.6, since the stakes are high": "high, a guess",
	} {
		f, problem := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), setupTalkOf(Conversation{}, typed))
		got := f.Steps[0].Effort
		if slices.Contains(f.Guessed, SetupAboutEffort) {
			got += ", a guess"
		}
		if problem != "" || got != want {
			t.Errorf("%q = %q %s", typed, got, problem)
		}
	}
	talk := setupTalkOf(Conversation{}, "make it high")
	talk.last = &SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive}, Steps: []SetupStep{{Model: "opus 5.6"}}}
	if f, problem := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), talk); problem != "" || f.Steps[0].Effort != "high" || len(f.Guessed) > 0 {
		t.Errorf("a short follow-up lost its effort: %+v %s", f, problem)
	}
}

func TestSetupTakesOneSlipInAnEffort(t *testing.T) {
	for text, want := range map[string]string{"meduim": "medium", "medum": "medium", "mediums": "medium", "minmal": "minimal", "hihg": "", "media": "", "turbo": ""} {
		if got := SetupEffort(text); got != want {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
}

func TestSetupSaysWhatItGuessed(t *testing.T) {
	form := func(op, who, rest string) string {
		return `{"setup":"fallbacks","op":"` + op + `","coordinators":` + who + `,"steps":[{"model":"opus 5.6"}]` + rest + `}`
	}
	const (
		active = `{"which":"active"}`
		named  = `{"which":"named","names":["example-api"]}`
		codex  = `,"before":{"provider":"codex"}`
	)
	for _, tc := range []struct{ typed, form, want string }{
		{"example-api goes to opus 5.6", form("replace", `{"which":"all"}`, ""), "replace active, unclear, guessed coordinator"},
		{"example-api goes to opus 5.6", form("replace", active, ""), "replace active, unclear, guessed coordinator"},
		{"example-api goes to opus 5.6", form("replace", `{"which":"new"}`, ""), "replace active, unclear, guessed coordinator"},
		{"example-api goes to opus 5.6", form("replace", named, ""), "replace named"},
		{"new coordinators go to opus 5.6", form("replace", `{"which":"new"}`, ""), "replace new"},
		{"any coordinator I start from here on goes to opus 5.6", form("replace", `{"which":"new"}`, ""), "replace new"},
		{"active ones except example-api go to opus 5.6", form("replace", active, ""), "replace active, left out"},
		{"active ones go to opus 5.6 but not example-api", form("replace", active, ""), "replace active, left out"},
		{"active ones go to opus 5.6, leave example-api out", form("replace", active, ""), "replace active, left out"},
		{"active ones go to opus 5.6 but not the lanes", form("replace", active, `,"lanes":{"which":"keep"}`), "replace active, lanes keep"},
		{"active ones go to opus 5.6 but not the lanes", form("replace", active, ""), "replace active, lanes keep, guessed lanes"},
		{"active ones go to opus 5.6 and lanes stay", form("replace", active, `,"lanes":{"which":"same"}`), "replace active, lanes keep, guessed lanes"},
		{"active ones go to opus 5.6, lanes too", form("replace", active, `,"lanes":{"which":"same"}`), "replace active, lanes same"},
		{"active ones go to opus 5.6", form("replace", active, `,"lanes":{"which":"keep"}`), "replace active, lanes keep, guessed lanes"},
		{"active ones go to opus 5.6, not on claude if it runs out", form("replace", active, ""), "replace active"},
		{"active ones go to opus 5.6, leave example-api out", form("replace", `{"which":"active","except":["example-api"]}`, ""), "replace active"},
		{"add opus 5.6 as the last step for example-api", form("replace", named, ""), "add_last named, guessed op"},
		{"add opus 5.6 as the first step of the fallbacks for example-api", form("replace", named, ""), "add_first named, guessed op"},
		{"add opus 5.6 as the last step for example-api", form("add_last", named, ""), "add_last named"},
		{"use opus 5.6 before codex for example-api", form("replace", named, ""), "add_before named, before codex, guessed op"},
		{"use opus 5.6 before codex for example-api", form("add_before", named, codex), "add_before named, before codex"},
		{"use opus 5.6 before codex for example-api", form("add_before", named, ""), "add_before named"},
		{"use opus 5.6 before codex for example-api", form("add_before", named, `,"before":{"provider":"claude"}`), "add_before named, before "},
		{"take opus 5.6 out for example-api", form("remove", named, ""), "remove named"},
		{"no more opus 5.6 for example-api", form("remove", named, ""), "remove named"},
		{"example-api goes to opus 5.6", form("remove", named, ""), "replace named, guessed op"},
		{"opus 5.6 for example-api", form("remove", named, ""), "remove named, ask"},
		{"example-api goes to opus 5.6", form("add_last", named, ""), "add_last named, guessed op"},
		{"example-api goes to opus 5.6", form("add_before", named, codex), "add_before named, before , guessed op"},
		{"example-api goes to opus 5.6 before it stops", form("replace", named, ""), "replace named"},
		{"example-api goes to opus 5.6 before claude runs out", form("replace", named, ""), "replace named"},
		{"remove opus 5.6 for example-api", form("replace", named, ""), "remove named, guessed op"},
		{"remove the old fallbacks and go to opus 5.6 for example-api", form("replace", named, ""), "replace named"},
		{"example-api goes to opus 5.6", form("shuffle", named, ""), "replace named, guessed op"},
		{"example-site goes to opus 5.6", form("replace", named, ""), "replace named, guessed coordinator"},
	} {
		f, problem := readSetupForm([]byte(tc.form), setupTalkOf(Conversation{}, tc.typed))
		got := f.Op + " " + f.Coordinators.Which
		if f.Before != nil {
			got += ", before " + f.Before.Model + f.Before.Provider
		}
		if f.Lanes != nil {
			got += ", lanes " + f.Lanes.Which
		}
		if f.Unclear {
			got += ", unclear"
		}
		if f.LeftOut {
			got += ", left out"
		}
		if f.AskOp {
			got += ", ask"
		}
		if len(f.Guessed) > 0 {
			got += ", guessed " + strings.Join(f.Guessed, " ")
		}
		if problem != "" || got != tc.want {
			t.Errorf("%q with %s\n got %q %s\nwant %q", tc.typed, tc.form, got, problem, tc.want)
		}
	}
}

func TestSetupCountsOnlyThisQuestionAndTheLastForm(t *testing.T) {
	c := Conversation{Exchanges: []Exchange{{Question: "how are my active coordinators doing, all on high?", Outcome: Answered, Answer: &Answer{}}}}
	f, problem := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), setupTalkOf(c, "example-api goes to opus 5.6"))
	if problem != "" || !f.Unclear || f.Steps[0].Effort != "" {
		t.Fatalf("an earlier question counts: %+v %s", f, problem)
	}
}

func TestSetupAddsToTheListOfTheLastAnswer(t *testing.T) {
	last := SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive}, Steps: []SetupStep{{Model: "opus 5.6"}, {Model: "codex"}}}
	c := Conversation{Exchanges: []Exchange{{Question: "active ones go to opus 5.6 then codex", Outcome: Answered, Answer: &Answer{Setup: &Setup{Form: last}}}}}
	for steps, want := range map[string]string{
		`{"model":"haiku 5.5"}`: "opus 5.6, codex, haiku 5.5",
		`{"model":"opus 5.6"},{"model":"codex"},{"model":"haiku 5.5"}`: "opus 5.6, codex, haiku 5.5",
	} {
		f, problem := readSetupForm([]byte(setupTestSteps(steps)), setupTalkOf(c, "add haiku 5.5 as the last step"))
		names := []string{}
		for _, s := range f.Steps {
			names = append(names, s.Model)
		}
		if got := strings.Join(names, ", "); problem != "" || f.Op != SetupReplace || got != want {
			t.Errorf("%s = %s %q %s", steps, f.Op, got, problem)
		}
	}
}

func TestSetupKeepsTheTicksAPersonChanged(t *testing.T) {
	last := SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive}, Steps: []SetupStep{{Model: "opus 5.6"}}}
	talk := setupTalkOf(Conversation{Exchanges: []Exchange{{Question: "active ones go to opus 5.6", Outcome: Answered, Answer: &Answer{Setup: &Setup{Form: last}}}}}, "make it high")
	talk.ticked = []string{"k2"}
	f, problem := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), talk)
	if problem != "" || !slices.Equal(f.Ticked, []string{"k2"}) {
		t.Fatalf("form = %+v %v", f, problem)
	}
	if raw, _ := json.Marshal(f); strings.Contains(string(raw), "k2") {
		t.Fatalf("the ticks are stored: %s", raw)
	}
	f, problem = readSetupForm([]byte(`{"setup":"fallbacks","coordinators":{"which":"all"},"steps":[{"model":"opus 5.6"}]}`), setupTalk{texts: []string{"everything"}, typed: [][]string{{"everything"}}, last: &last, ticked: []string{"k2"}})
	if problem != "" || f.Ticked != nil {
		t.Fatalf("other coordinators keep the old ticks: %+v %v", f, problem)
	}
}

func TestSetupKeepsAPersonsTicksWhenOneIsLeftOut(t *testing.T) {
	last := SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive, Except: []string{"example-docs"}}, Steps: []SetupStep{{Model: "opus 5.6"}}}
	talk := setupTalkOf(Conversation{Exchanges: []Exchange{{Question: "active ones except example-docs go to opus 5.6", Outcome: Answered, Answer: &Answer{Setup: &Setup{Form: last}}}}}, "leave example-site out, and put example-docs back")
	talk.ticked = []string{"k2"}
	f, problem := readSetupForm([]byte(`{"setup":"fallbacks","coordinators":{"which":"active","except":["example-site"]},"steps":[{"model":"opus 5.6"}]}`), talk)
	if problem != "" || !slices.Equal(f.Ticked, []string{"k2"}) || !slices.Equal(f.Untick, []string{"example-site"}) || !slices.Equal(f.Tick, []string{"example-docs"}) {
		t.Fatalf("form = %+v %s", f, problem)
	}
}
