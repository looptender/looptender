package ask

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const setupTestForm = `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"med"}]}`

func setupTestAnswer(form string) stubTurn {
	return stubTurn{result: answered(`{"parts":[{"t":"Done."}],"cites":[],"prepare":{"kind":"loop","action":"pause","key":"k1"},"setup":` + form + `}`)}
}

func TestSetupWords(t *testing.T) {
	for text, want := range map[string][]string{
		"Claude Fable 5.2.":   {"claude", "fable", "5.2"},
		"gpt-6.3-astra":       {"gpt", "6.3", "astra"},
		"opus5.6 (med)":       {"opus", "5.6", "med"},
		"claude-opus-5-6[1m]": {"claude", "opus", "5", "6", "1", "m"},
		"…":                   {},
	} {
		if got := SetupWords(text); !slices.Equal(got, want) {
			t.Errorf("%q = %q, want %q", text, got, want)
		}
	}
	if SetupEffort("Extra high") != "xhigh" || SetupEffort("turbo") != "" || SetupProvider("Claude Code") != "claude-code" {
		t.Error("the fixed tables changed")
	}
}

func TestSetupFormShape(t *testing.T) {
	const typed = "active coordinators except example docs: opus 5.6 med then codex 6.3 astra med, haiku 5.5 low for lanes, and full permission"
	leaves := setupTalkOf(Conversation{}, typed)
	talk := setupTalkOf(Conversation{}, strings.Replace(typed, " except example docs", "", 1))
	step := `"steps":[{"model":"opus 5.6"}]`
	for name, tc := range map[string]struct {
		form string
		ok   bool
	}{
		"whole":                    {`{"setup":"fallbacks","coordinators":{"which":"active","except":["example docs"]},"steps":[{"model":"opus 5.6","effort":"medium"},{"model":"codex 6.3 astra","provider":"codex","effort":"med"}],"lanes":{"which":"own","model":"haiku 5.5","effort":"low"},"also":["permission"]}`, true},
		"another setup":            {`{"setup":"rules","coordinators":{"which":"active"},` + step + `}`, false},
		"another key":              {`{"setup":"fallbacks","coordinators":{"which":"active"},"permission":"full",` + step + `}`, false},
		"another group":            {`{"setup":"fallbacks","coordinators":{"which":"mine"},` + step + `}`, false},
		"named without names":      {`{"setup":"fallbacks","coordinators":{"which":"named"},` + step + `}`, false},
		"names without named":      {`{"setup":"fallbacks","coordinators":{"which":"active","names":["example docs"]},` + step + `}`, false},
		"new with exceptions":      {`{"setup":"fallbacks","coordinators":{"which":"new","except":["example docs"]},` + step + `}`, false},
		"no steps":                 {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[]}`, false},
		"seventeen steps":          {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[` + strings.TrimSuffix(strings.Repeat(`{"model":"opus 5.6"},`, 17), ",") + `]}`, false},
		"an empty model":           {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":" "}]}`, false},
		"a model nobody typed":     {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"sonnet 5.6"}]}`, false},
		"words put together":       {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 6.3"}]}`, false},
		"an effort nobody typed":   {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"max"}]}`, false},
		"a name nobody typed":      {`{"setup":"fallbacks","coordinators":{"which":"named","names":["example api"]},` + step + `}`, false},
		"now nobody typed":         {`{"setup":"fallbacks","coordinators":{"which":"active"},"now":"fable 5.2",` + step + `}`, false},
		"lanes nobody typed":       {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"lanes":{"which":"own","model":"sonnet 5.6"}}`, false},
		"lanes that contradict":    {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"lanes":{"which":"keep","model":"haiku 5.5"}}`, false},
		"own lanes without a word": {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"lanes":{"which":"own"}}`, false},
		"another thing elsewhere":  {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"also":["delete"]}`, false},
		"not an object":            {`"fallbacks"`, false},
	} {
		said := talk
		if strings.Contains(tc.form, "example docs") {
			said = leaves
		}
		if _, ok := readSetupForm([]byte(tc.form), said); ok != tc.ok {
			t.Errorf("%s: accepted %v", name, ok)
		}
	}
	f, ok := readSetupForm([]byte(`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","provider":"claude"}]}`), talk)
	if !ok || f.Steps[0].Provider != "" {
		t.Errorf("a provider nobody typed stays: %+v %v", f, ok)
	}
}

func TestSetupAllMeansEverythingOnlyWhenSaid(t *testing.T) {
	const form = `{"setup":"fallbacks","coordinators":{"which":"all"},"steps":[{"model":"opus 5.6"}]}`
	for text, want := range map[string]string{
		"all go to opus 5.6":                                       SetupAll,
		"all loops to opus 5.6":                                    SetupAll,
		"every active loop to opus 5.6":                            SetupAll,
		"move everything to opus 5.6":                              SetupAll,
		"opus 5.6 for all":                                         SetupAll,
		"all of them to opus 5.6":                                  SetupAll,
		"all coordinators go to opus 5.6":                          SetupActive,
		"all of our active coordinators go to opus 5.6":            SetupActive,
		"our coordinators go to opus 5.6":                          SetupActive,
		"every coordinator to opus 5.6":                            SetupActive,
		"if claude is all used up our coordinators go to opus 5.6": SetupActive,
	} {
		f, ok := readSetupForm([]byte(form), setupTalkOf(Conversation{}, text))
		if !ok || f.Coordinators.Which != want {
			t.Errorf("%q = %q %v, want %q", text, f.Coordinators.Which, ok, want)
		}
	}
	talk := setupTalkOf(Conversation{}, "opus 5.6 high for them")
	talk.last = &SetupForm{Coordinators: SetupWho{Which: SetupAll}}
	if f, ok := readSetupForm([]byte(form), talk); !ok || f.Coordinators.Which != SetupAll {
		t.Errorf("a follow-up lost everything: %+v %v", f, ok)
	}
}

func TestSetupAnswerIsWrittenByLooptender(t *testing.T) {
	f := newFixture(t, []Route{haiku}, setupTestAnswer(setupTestForm))
	planned := 0
	var fails error
	f.svc.WithSetup(func(_ context.Context, form SetupForm) (Setup, error) {
		planned++
		return Setup{Pick: []SetupPick{{Key: "k1", Title: "Example docs", Ticked: true, Can: true}}, Steps: []SetupShownStep{{Model: form.Steps[0].Model}}}, fails
	})
	ex := f.ask(t, "active ones to opus 5.6 med", "", "")
	if ex.Answer.Setup == nil || ex.Answer.Setup.Kind != SetupFallbacks || ex.Answer.Prepare != nil || len(ex.Answer.Parts) != 1 || ex.Answer.Parts[0].T != setupUnderstood {
		t.Fatalf("answer = %+v", ex.Answer)
	}
	says := func(question, want string) {
		t.Helper()
		if ex := f.ask(t, question, "", ""); ex.Answer.Setup != nil || ex.Answer.Parts[0].T != want {
			t.Fatalf("answer = %+v", ex.Answer)
		}
	}
	says("what are our fallbacks?", setupDropped)
	if planned != 1 {
		t.Fatalf("a dropped form was planned: %d", planned)
	}
	fails = errors.New("example failure")
	says("active ones to opus 5.6 med", setupUnavailable)
	fails = SetupRefusal("Example refusal.")
	says("active ones to opus 5.6 med", "Example refusal.")
	f.svc.WithoutProposals()
	says("active ones to opus 5.6 med", setupNotHere)
}

func TestSetupFollowUpStartsFromTheLastValidForm(t *testing.T) {
	f := newFixture(t, []Route{haiku}, setupTestAnswer(`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus"}]}`), setupTestAnswer(`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"sonnet 9"}]}`), setupTestAnswer(setupTestForm))
	f.svc.WithSetup(func(_ context.Context, form SetupForm) (Setup, error) {
		if form.Steps[0].Model == "opus" {
			return Setup{Question: &SetupQuestion{About: SetupAboutModel, Lead: "2 models fit “opus”.", Text: "Which model for step 1?", Choices: []SetupChoice{{Label: "Opus 5.5", Say: "Opus 5.5"}, {Label: "Opus 5.6", Say: "Opus 5.6"}}}}, nil
		}
		return Setup{Steps: []SetupShownStep{{Model: form.Steps[0].Model}}}, nil
	})
	first := f.ask(t, "active ones to opus med", "", "")
	if q := first.Answer.Setup.Question; q == nil || first.Answer.Parts[0].T != q.Lead || first.Answer.Setup.Pick == nil {
		t.Fatalf("question = %+v", first.Answer)
	}
	convs, err := os.ReadDir(filepath.Join(f.dir, conversationsDir))
	if err != nil || len(convs) != 1 {
		t.Fatalf("conversations = %v %v", convs, err)
	}
	conv := strings.TrimSuffix(convs[0].Name(), ".json")
	if dropped := f.ask(t, "hm", conv, ""); dropped.Answer.Setup != nil {
		t.Fatalf("dropped = %+v", dropped.Answer)
	}
	last := f.ask(t, "the second one", conv, "")
	if last.Answer.Setup == nil || last.Answer.Setup.Steps[0].Model != "opus 5.6" {
		t.Fatalf("an offered choice was not accepted: %+v", last.Answer)
	}
	if p := f.engine.seen[2].Prompt; !strings.Contains(p, `"steps":[{"model":"opus"}]`) || !strings.Contains(p, `Choices: "Opus 5.5", "Opus 5.6"`) {
		t.Fatalf("prompt = %q", p)
	}
	if strings.Contains(f.engine.seen[0].Prompt, "last valid") {
		t.Fatal("a first question carries a form")
	}
}

func TestSetupNeverStandsBesideAnotherProposal(t *testing.T) {
	f := newFixture(t, []Route{haiku})
	f.svc.WithSetup(func(context.Context, SetupForm) (Setup, error) {
		return Setup{Change: []byte(`{}`), ChangeText: "x"}, nil
	})
	a := Answer{Prepare: &Proposal{Kind: "loop", Action: "pause", Key: "k1"}}
	f.svc.answerSetup(context.Background(), &a, `{"setup":`+setupTestForm+`}`, setupTalkOf(Conversation{}, "active ones to opus 5.6 med"))
	if a.Prepare != nil || a.Setup == nil || a.Setup.Op != SetupReplace {
		t.Fatalf("answer = %+v", a)
	}
}
