package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/ask"
)

func TestAskGoesBackOrStays(t *testing.T) {
	const (
		opus   = `{"setup":"fallbacks","op":"replace","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6","effort":"med"}]`
		only   = `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[]`
		auto   = `,"goBack":"automatic"}`
		person = `,"goBack":"person"}`
	)
	for _, tc := range []struct{ typed, form, want, change string }{
		{"active coordinators go to opus 5.6 med and go back when it resets", opus + auto, limitsBackAutomatic, ""},
		{"active coordinators go to opus 5.6 med and go back to claude when it resets", opus + `}`, limitsBackAutomatic, ""},
		{"active coordinators go to opus 5.6 med and stay there", opus + person, limitsBackPerson, ""},
		{"active coordinators go to opus 5.6 med and don't go back", opus + auto, limitsBackPerson, ""},
		{"active coordinators go to opus 5.6 med and never go back", opus + auto, limitsBackPerson, ""},
		{"active coordinators go to opus 5.6 med and go back to sonnet 5.5 later", opus + auto, limitsBackAutomatic, ""},
		{"active coordinators go to opus 5.6 med", opus + auto, "", ""},
		{"active coordinators go to opus 5.6 med, lanes stay there", opus + person, "", ""},
		{"our coordinators should go back by themselves", only + auto, limitsBackAutomatic, limitsAskBackSaid[ask.SetupBackAutomatic]},
		{"our coordinators stay there until I move them back", only + person, limitsBackPerson, limitsAskBackSaid[ask.SetupBackPerson]},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, control: limitsOn()})
		a := w.says(t, tc.typed, tc.form)
		if a.Setup == nil || a.Setup.Question != nil {
			t.Errorf("%q: %+v", tc.typed, a.Parts)
			continue
		}
		if a.Setup.GoBack != tc.want || tc.change != "" && a.Setup.ChangeText != tc.change || strings.Contains(a.Setup.Note, "You also said") {
			t.Errorf("%q: goBack %q, change %q, note %q", tc.typed, a.Setup.GoBack, a.Setup.ChangeText, a.Setup.Note)
		}
		if tc.want == "" {
			continue
		}
		p := limitsMustReview(t, w.setup(limitsAskRequest(t, a.Setup), "claude", "codex")).preview()
		if c := p.Loops[0]; !p.Can || c.GoBack.After != tc.want || !strings.Contains(a.Setup.Pick[0].Text, c.GoBack.Text) {
			t.Errorf("%q: review %+v, pick %q", tc.typed, c.GoBack, a.Setup.Pick[0].Text)
		}
	}
}

func TestAskGoingBackFollowsUpAndSaysWhenNothingChanges(t *testing.T) {
	const form = `{"setup":"fallbacks","op":"replace","coordinators":{"which":"active"},"steps":[{"model":"sonnet 5.5","effort":"med"},{"model":"codex 5.3"}]`
	w := newLimitsAskWorld(t, "claude", "codex")
	w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, extra: limitsTestBackOn, control: limitsOn()})
	a := w.says(t, "active coordinators: sonnet 5.5 med, then codex 5.3, and go back when it resets", form+`,"goBack":"automatic"}`)
	if a.Setup != nil || !strings.HasPrefix(a.Parts[0].T, limitsAskAlready) {
		t.Fatalf("nothing changes: %+v %+v", a.Parts, a.Setup)
	}
	a = w.says(t, "active coordinators: sonnet 5.5 med, then codex 5.3, and stay there", form+`,"goBack":"person"}`)
	if a.Setup == nil || a.Setup.GoBack != limitsBackPerson {
		t.Fatalf("the same steps, staying: %+v %+v", a.Parts, a.Setup)
	}
	a = w.says(t, "make sonnet 5.5 high", strings.Replace(form, `"med"`, `"high"`, 1)+`}`)
	if a.Setup == nil || a.Setup.GoBack != limitsBackPerson {
		t.Fatalf("a follow-up forgets it: %+v %+v", a.Parts, a.Setup)
	}
	a = w.says(t, "coordinators I start later go to sonnet 5.5 high and go back when it resets", `{"setup":"fallbacks","op":"replace","coordinators":{"which":"new"},"steps":[{"model":"sonnet 5.5","effort":"high"}],"goBack":"automatic"}`)
	if a.Setup == nil || !a.Setup.Default || a.Setup.GoBack != "" || !strings.Contains(a.Setup.Note, "not on the default list") {
		t.Fatalf("the default list: %+v %+v", a.Parts, a.Setup)
	}
	only := newLimitsAskWorld(t, "claude", "codex")
	only.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, extra: limitsTestBackOn, control: limitsOn()})
	a = only.says(t, "our coordinators should go back when it resets", `{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[],"goBack":"automatic"}`)
	if a.Setup != nil || !strings.HasPrefix(a.Parts[0].T, limitsAskAlreadyBack) {
		t.Fatalf("already set: %+v %+v", a.Parts, a.Setup)
	}
}

func TestAskTellsQuestionsFromRequests(t *testing.T) {
	const opus = `{"setup":"fallbacks","op":"replace","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6"}]}`
	for _, tc := range []struct{ typed, want string }{
		{"does example-api go to opus 5.6 at a limit?", "question"},
		{"do our coordinators go to opus 5.6?", "question"},
		{"what happens at a limit for our coordinators should be opus 5.6", "setup"},
		{"will you move our coordinators to opus 5.6?", "setup"},
		{"our coordinators go to opus 5.6 high", "guess"},
		{"our coordinators go to high opus 5.6", "guess"},
		{"our coordinators go to opus 5.6 when usage is high", "setup"},
	} {
		w := newLimitsAskWorld(t, "claude", "codex")
		w.add(t, limitsTestLoop{name: "example-api", agent: limitsAskAgent("claude", "claude-fable-5-2"), own: limitsTestHeadlessSteps, control: limitsOn()})
		a := w.says(t, tc.typed, opus)
		got := "setup"
		switch {
		case a.Setup == nil && strings.Contains(a.Parts[0].T, "Nothing was set up. To set fallbacks"):
			got = "question"
		case a.Setup == nil:
			got = a.Parts[0].T
		case strings.Contains(a.Setup.Note, "You said an effort for opus 5.6, and this leaves it out"):
			got = "guess"
		}
		if got != tc.want {
			t.Errorf("%q: %s, want %s", tc.typed, got, tc.want)
		}
	}
}
