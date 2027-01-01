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

func TestSetupFormIsFittedToWhatWasTyped(t *testing.T) {
	const typed = "active coordinators: opus 5.6 med then codex 6.3 astra med, haiku 5.5 low for lanes, and full permission"
	talk := setupTalkOf(Conversation{}, typed)
	step := `"steps":[{"model":"opus 5.6"}]`
	for name, tc := range map[string]struct {
		form, problem string
		is            func(SetupForm) bool
	}{
		"whole": {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"medium"},{"model":"codex 6.3 astra","provider":"codex","effort":"med"}],"lanes":{"which":"own","model":"haiku 5.5","effort":"low"},"also":["permission"]}`, "", func(f SetupForm) bool {
			return len(f.Guessed) == 0 && f.Steps[0].Effort == "medium" && f.Lanes.Model == "haiku 5.5" && f.Lanes.Effort == "low"
		}},
		"another setup":           {`{"setup":"rules","coordinators":{"which":"active"},` + step + `}`, "what to change", nil},
		"not an object":           {`"fallbacks"`, "what to change", nil},
		"no steps":                {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[]}`, "which model to go to", nil},
		"an empty model":          {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":" "}]}`, "which model to go to", nil},
		"seventeen steps":         {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[` + strings.TrimSuffix(strings.Repeat(`{"model":"opus 5.6"},`, 17), ",") + `]}`, "at most 16 steps", nil},
		"a permission":            {`{"setup":"fallbacks","coordinators":{"which":"active"},"permission":"full",` + step + `}`, "", func(f SetupForm) bool { return slices.Equal(f.Also, []string{"permission"}) }},
		"another thing elsewhere": {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"also":["delete"]}`, "", func(f SetupForm) bool { return slices.Equal(f.Also, []string{"permission"}) }},
		"another group": {`{"setup":"fallbacks","coordinators":{"which":"mine"},` + step + `}`, "", func(f SetupForm) bool {
			return f.Coordinators.Which == SetupActive && slices.Contains(f.Guessed, SetupAboutCoordinator)
		}},
		"names without named": {`{"setup":"fallbacks","coordinators":{"which":"active","names":["example docs"]},` + step + `}`, "", func(f SetupForm) bool {
			return f.Coordinators.Which == SetupNamed && slices.Contains(f.Guessed, SetupAboutCoordinator)
		}},
		"a model nobody typed":   {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6"},{"model":"sonnet 5.6"}]}`, "", func(f SetupForm) bool { return !f.Steps[0].Unsaid && f.Steps[1].Unsaid }},
		"words put together":     {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 6.3"}]}`, "", func(f SetupForm) bool { return f.Steps[0].Unsaid }},
		"an effort nobody typed": {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"max"}]}`, "", func(f SetupForm) bool { return f.Steps[0].Effort == "" }},
		"now nobody typed":       {`{"setup":"fallbacks","coordinators":{"which":"active"},"now":"fable 5.2",` + step + `}`, "", func(f SetupForm) bool { return f.Now == "" }},
		"lanes nobody typed":     {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"lanes":{"which":"own","model":"sonnet 5.6"}}`, "", func(f SetupForm) bool { return f.Lanes.Unsaid }},
		"lanes that contradict": {`{"setup":"fallbacks","coordinators":{"which":"active"},` + step + `,"lanes":{"which":"keep","model":"haiku 5.5"}}`, "", func(f SetupForm) bool {
			return f.Lanes.Which == SetupLanesOwn && slices.Contains(f.Guessed, SetupAboutLanes)
		}},
		"a provider nobody typed": {`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","provider":"claude"}]}`, "", func(f SetupForm) bool { return f.Steps[0].Provider == "" }},
	} {
		f, problem := readSetupForm([]byte(tc.form), talk)
		if tc.problem != "" && !strings.Contains(problem, tc.problem) || tc.problem == "" && (problem != "" || !tc.is(f)) {
			t.Errorf("%s: %+v %q", name, f, problem)
		}
		if tc.problem != "" && !strings.Contains(problem, "“active coordinators: Opus medium, then Codex medium”") {
			t.Errorf("%s names no wording that works: %q", name, problem)
		}
	}
	if _, problem := readSetupForm([]byte(`{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"haiku 5.5"}]}`), setupTalkOf(Conversation{}, "active ones go to something cheap")); !strings.Contains(problem, "which model to go to") {
		t.Errorf("no model was typed: %q", problem)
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
		f, problem := readSetupForm([]byte(form), setupTalkOf(Conversation{}, text))
		if problem != "" || f.Coordinators.Which != want {
			t.Errorf("%q = %q %v, want %q", text, f.Coordinators.Which, problem, want)
		}
	}
	talk := setupTalkOf(Conversation{}, "opus 5.6 high for them")
	talk.last = &SetupForm{Coordinators: SetupWho{Which: SetupAll}}
	if f, problem := readSetupForm([]byte(form), talk); problem != "" || f.Coordinators.Which != SetupAll {
		t.Errorf("a follow-up lost everything: %+v %v", f, problem)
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
	says("what are our fallbacks?", setupUnread("which model to go to"))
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
