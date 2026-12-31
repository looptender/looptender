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
		{"active ones go to opus, 5.6", "opus", "opus", []string{"to"}},
	} {
		f, ok := readSetupForm([]byte(setupTestSteps(`{"model":"`+tc.model+`"}`)), setupTalkOf(Conversation{}, tc.typed))
		if !ok || f.Steps[0].Model != tc.want || tc.beside != nil && !slices.Equal(f.Steps[0].Beside, tc.beside) {
			t.Errorf("%q, %q = %q beside %q, %v", tc.typed, tc.model, f.Steps[0].Model, f.Steps[0].Beside, ok)
		}
	}
}

func TestSetupTakesAnEffortOnlyNearItsModel(t *testing.T) {
	for typed, want := range map[string]bool{
		"active ones go to opus 5.6 high":                       true,
		"active ones go to opus 5.6 (high)":                     true,
		"active ones go to high opus 5.6":                       true,
		"active ones go to opus 5.6 on high":                    true,
		"active ones go to opus 5.6 then haiku, all on high":    true,
		"this is high priority: active ones go to opus 5.6":     false,
		"high priority: opus 5.6 for active ones":               false,
		"active ones go to opus 5.6, since the stakes are high": false,
	} {
		if _, ok := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), setupTalkOf(Conversation{}, typed)); ok != want {
			t.Errorf("%q = %v", typed, ok)
		}
	}
	talk := setupTalkOf(Conversation{}, "make it high")
	talk.last = &SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive}, Steps: []SetupStep{{Model: "opus 5.6"}}}
	if _, ok := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), talk); !ok {
		t.Error("a short follow-up lost its effort")
	}
}

func TestSetupWhoAndWhatMustBeTyped(t *testing.T) {
	form := func(op, who, rest string) string {
		return `{"setup":"fallbacks","op":"` + op + `","coordinators":` + who + `,"steps":[{"model":"opus 5.6"}]` + rest + `}`
	}
	const (
		active = `{"which":"active"}`
		named  = `{"which":"named","names":["example-api"]}`
		codex  = `,"before":{"provider":"codex"}`
	)
	for _, tc := range []struct {
		typed, form string
		ok          bool
	}{
		{"example-api goes to opus 5.6", form("replace", `{"which":"all"}`, ""), false},
		{"example-api goes to opus 5.6", form("replace", active, ""), false},
		{"example-api goes to opus 5.6", form("replace", `{"which":"new"}`, ""), false},
		{"example-api goes to opus 5.6", form("replace", named, ""), true},
		{"new coordinators go to opus 5.6", form("replace", `{"which":"new"}`, ""), true},
		{"active ones except example-api go to opus 5.6", form("replace", active, ""), false},
		{"active ones go to opus 5.6 but not example-api", form("replace", active, ""), false},
		{"active ones go to opus 5.6, leave example-api out", form("replace", active, ""), false},
		{"active ones go to opus 5.6, leave example-api out", form("replace", `{"which":"active","except":["example-api"]}`, ""), true},
		{"add opus 5.6 as the last step for example-api", form("replace", named, ""), false},
		{"add opus 5.6 as the last step for example-api", form("add_last", named, ""), true},
		{"use opus 5.6 before codex for example-api", form("replace", named, ""), false},
		{"use opus 5.6 before codex for example-api", form("add_before", named, codex), true},
		{"use opus 5.6 before codex for example-api", form("add_before", named, ""), false},
		{"use opus 5.6 before codex for example-api", form("add_before", named, `,"before":{"provider":"claude"}`), false},
		{"take opus 5.6 out for example-api", form("remove", named, ""), true},
		{"example-api goes to opus 5.6", form("remove", named, ""), false},
		{"example-api goes to opus 5.6", form("add_last", named, ""), false},
		{"example-api goes to opus 5.6 before it stops", form("replace", named, ""), true},
		{"remove opus 5.6 for example-api", form("replace", named, ""), false},
		{"example-api goes to opus 5.6", form("shuffle", named, ""), false},
	} {
		if f, ok := readSetupForm([]byte(tc.form), setupTalkOf(Conversation{}, tc.typed)); ok != tc.ok || ok && f.Op == "" {
			t.Errorf("%q with %s = %v", tc.typed, tc.form, ok)
		}
	}
}

func TestSetupKeepsTheTicksAPersonChanged(t *testing.T) {
	last := SetupForm{Op: SetupReplace, Coordinators: SetupWho{Which: SetupActive}, Steps: []SetupStep{{Model: "opus 5.6"}}}
	talk := setupTalkOf(Conversation{Exchanges: []Exchange{{Question: "active ones go to opus 5.6", Outcome: Answered, Answer: &Answer{Setup: &Setup{Form: last}}}}}, "make it high")
	talk.ticked = []string{"k2"}
	f, ok := readSetupForm([]byte(setupTestSteps(`{"model":"opus 5.6","effort":"high"}`)), talk)
	if !ok || !slices.Equal(f.Ticked, []string{"k2"}) {
		t.Fatalf("form = %+v %v", f, ok)
	}
	if raw, _ := json.Marshal(f); strings.Contains(string(raw), "k2") {
		t.Fatalf("the ticks are stored: %s", raw)
	}
	f, ok = readSetupForm([]byte(`{"setup":"fallbacks","coordinators":{"which":"all"},"steps":[{"model":"opus 5.6"}]}`), setupTalk{texts: []string{"everything"}, typed: [][]string{{"everything"}}, last: &last, ticked: []string{"k2"}})
	if !ok || f.Ticked != nil {
		t.Fatalf("other coordinators keep the old ticks: %+v %v", f, ok)
	}
}
