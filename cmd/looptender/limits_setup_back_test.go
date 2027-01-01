package main

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const (
	limitsTestBackOn  = "  switch_back: {enabled: true, retry_every: 45m}\n"
	limitsTestBackOff = "  switch_back: {enabled: false}\n"
)

func TestLimitsSetupProposesGoingBackForAFirstList(t *testing.T) {
	sonnet := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}}
	codex := []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Permission: limitsPermissionEdit}}
	for _, tc := range []struct {
		name          string
		loop          limitsTestLoop
		steps         []limitsSetupStep
		goBack        string
		before, after string
		text          string
		saved, chosen bool
	}{
		{"another model", limitsTestLoop{}, sonnet, "", "", limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"another provider", limitsTestLoop{}, codex, "", "", limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"headless", limitsTestLoop{agent: limitsTestClaudeHeadless}, codex, "", "", limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"first list, asked to stay", limitsTestLoop{}, sonnet, limitsBackPerson, "", limitsBackPerson, limitsBackStays, false, true},
		{"first list, off by choice", limitsTestLoop{extra: limitsTestBackOff}, sonnet, "", "", limitsBackPerson, limitsBackStays, false, true},
		{"a list, never chosen", limitsTestLoop{own: limitsTestOwn}, sonnet, "", limitsBackPerson, limitsBackPerson, limitsBackStays + " Nobody has chosen that yet.", false, false},
		{"a list, on", limitsTestLoop{own: limitsTestOwn, extra: limitsTestBackOn}, sonnet, "", limitsBackAutomatic, limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"a list, turned on", limitsTestLoop{own: limitsTestOwn, extra: limitsTestBackOff}, sonnet, limitsBackAutomatic, limitsBackPerson, limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"a list, turned off", limitsTestLoop{own: limitsTestOwn, extra: limitsTestBackOn}, sonnet, limitsBackPerson, limitsBackAutomatic, limitsBackPerson, limitsBackStays, false, true},
		{"only going back", limitsTestLoop{own: limitsTestOwn}, nil, limitsBackAutomatic, limitsBackPerson, limitsBackAutomatic, "Goes back to Opus 5.5 by itself once its limit has reset.", true, true},
		{"only staying", limitsTestLoop{own: limitsTestOwn}, nil, limitsBackPerson, limitsBackPerson, limitsBackPerson, limitsBackStays, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			tc.loop.name, tc.loop.control = "example-atlas", limitsOn()
			w.add(t, tc.loop)
			listed := ""
			if f := w.cfgs["example-atlas"].Loop.Fallbacks; f != "" {
				raw, _ := os.ReadFile(f)
				listed = string(raw)
			}
			r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-atlas")}, Steps: tc.steps, GoBack: tc.goBack}, "bb", "claude", "codex"))
			c := r.preview().Loops[0]
			if c.Change != limitsChanged || c.GoBack == nil || *c.GoBack != (limitsGoBack{tc.before, tc.after, tc.text}) {
				t.Fatalf("loop %+v, goBack %+v", c, c.GoBack)
			}
			if set := c.setBack != ""; slices.Contains(c.Changes, tc.text) != set {
				t.Fatalf("changes %q, set %t", c.Changes, set)
			}
			if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
				t.Fatalf("results = %+v", got)
			}
			cfg := w.reload(t, "example-atlas")
			raw, err := os.ReadFile(cfg.Path())
			if err != nil || cfg.Loop.SwitchBack.Enabled != tc.saved || limitsBackChosen(cfg.Loop, raw) != tc.chosen {
				t.Fatalf("switch_back = %+v, chosen %t, %v", cfg.Loop.SwitchBack, limitsBackChosen(cfg.Loop, raw), err)
			}
			if tc.loop.extra == limitsTestBackOn && cfg.Loop.SwitchBack.RetryEvery.Duration != 45*time.Minute {
				t.Fatalf("its own times were lost: %+v", cfg.Loop.SwitchBack)
			}
			if tc.steps == nil {
				if now, _ := os.ReadFile(cfg.Loop.Fallbacks); string(now) != listed {
					t.Fatalf("its list changed: %s", now)
				}
			}
			again := limitsMustReview(t, r.setup).preview().Loops[0]
			if again.Change != limitsSame {
				t.Fatalf("the same again = %+v", again)
			}
			if gap := slices.Contains(limitsCodes(w.plan(t, false, "example-atlas").Loops[0]), limitsGapStaysAway); gap == tc.chosen {
				t.Fatalf("gap %t, chosen %t", gap, tc.chosen)
			}
		})
	}
}

func TestLimitsSetupGoingBackAloneChangesNothingElse(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-off", own: limitsTestOwn, control: limitsOn(), extra: "  errors:\n    failover_on: [auth]\n"})
	w.add(t, limitsTestLoop{name: "example-none", control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-off"), w.key("example-none")}, GoBack: limitsBackAutomatic}))
	p := r.preview()
	if p.Loops[1].Change != limitsRefused || !strings.Contains(p.Loops[1].Text, "Set its steps first.") || p.Loops[1].GoBack != nil {
		t.Fatalf("no list = %+v", p.Loops[1])
	}
	if _, ok := r.save("test"); !ok {
		t.Fatal("not saved")
	}
	if l := w.reload(t, "example-off").Loop; !l.SwitchBack.Enabled || !slices.Equal(l.Errors.FailoverOn, []string{"auth"}) {
		t.Fatalf("loop = %+v %+v", l.SwitchBack, l.Errors)
	}
}

func TestLimitsSetupSaysWhyItCannotGoBack(t *testing.T) {
	commandProbe := "  probe: {kind: antigravity}\n"
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-first", extra: commandProbe, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-watched", agent: limitsTestWatched, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-listed", own: limitsTestOwn, extra: commandProbe, control: limitsOn()})
	steps := limitsTestSteps()[:1]
	c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-first")}, Steps: steps}, "bb")).preview().Loops[0]
	if c.Change != limitsChanged || c.GoBack.After != limitsBackPerson || !strings.Contains(c.GoBack.Text, "cannot go back by itself") || !strings.Contains(c.GoBack.Text, "Correct loop.probe in its configuration") {
		t.Fatalf("first = %+v %+v", c, c.GoBack)
	}
	c = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-first")}, Steps: steps, GoBack: limitsBackAutomatic}, "bb")).preview().Loops[0]
	if c.Change != limitsRefused || !strings.Contains(c.Text, "Correct loop.probe in its configuration") {
		t.Fatalf("asked = %+v", c)
	}
	c = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-watched")}, GoBack: limitsBackAutomatic})).preview().Loops[0]
	if c.Change != limitsRefused || !strings.Contains(c.Text, limitsWatchedText) {
		t.Fatalf("watched = %+v", c)
	}
	l := w.plan(t, false, "example-listed").Loops[0]
	at := slices.IndexFunc(l.Gaps, func(g limitPlanGap) bool { return g.Code == limitsGapStaysAway })
	if at < 0 || l.Gaps[at].Action.Code != "edit_config" || !strings.Contains(l.Gaps[at].Action.Label, "loop.probe") {
		t.Fatalf("gaps = %+v", l.Gaps)
	}
	for _, tc := range []struct {
		loop config.Loop
		want string
	}{
		{config.Loop{Agent: config.Agent{Adapter: "bb"}}, "Add loop.provider"},
		{config.Loop{Agent: config.Agent{Adapter: "claude", Billing: "metered"}, Probe: config.Probe{Kind: "claude"}}, "paid by use"},
		{config.Loop{Agent: config.Agent{Adapter: "claude"}, Probe: config.Probe{Kind: "claude"}}, ""},
	} {
		why, fix := limitsBackStop(tc.loop)
		if got := why + fix; tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.loop.Agent, got, tc.want)
		}
	}
}

func TestLimitsSetupGoingBackOnTheDefaultList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow: [new_conversation]\n", control: limitsOn()})
	key := w.key("example-atlas")
	for _, req := range []limitsSetupRequest{{Default: true, Steps: limitsTestSteps(), GoBack: limitsBackAutomatic}, {Default: true, GoBack: limitsBackPerson}, {Loops: []string{key}, GoBack: "later"}, {Loops: []string{key}}, {Loops: []string{key}, Default: true, GoBack: limitsBackPerson}} {
		if _, err := w.setup(req, "bb").review("test"); err == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{key}, UseDefault: true}, "bb"))
	if c := r.preview().Loops[0]; c.GoBack.After != limitsBackAutomatic {
		t.Fatalf("default list = %+v %+v", c, c.GoBack)
	}
	if _, ok := r.save("test"); !ok || !w.reload(t, "example-atlas").Loop.SwitchBack.Enabled {
		t.Fatal("going back was not saved with the default list")
	}
	p := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: limitsTestSteps()[:1]}, "bb")).preview()
	for _, c := range p.Default.Loops {
		if c.GoBack == nil || c.setBack != "" {
			t.Fatalf("a follower = %+v %+v", c, c.GoBack)
		}
	}
	doc, err := w.setup(limitsSetupRequest{}, "bb").read(context.Background(), limitsPlanOptions{directory: w.registry, now: w.now, staleAfter: defaultStaleAfter}, false, &limitsModelLists{})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range doc.Loops {
		want := limitsGoBackNow{By: limitsBackAutomatic, Chosen: true, Can: true}
		if l.Title == "example-follows" {
			want = limitsGoBackNow{By: limitsBackPerson, Can: true}
		}
		if l.GoBack == nil || *l.GoBack != want {
			t.Errorf("%s goBack = %+v", l.Title, l.GoBack)
		}
	}
}

func TestLimitsSetupUseDefaultNamesStepsItDoesNotGet(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestCodexHeadless, control: limitsOn()})
	w.setDefault(t, strings.Replace(limitsTestDefault, "routes:\n", "routes:\n  - id: haiku-alone\n    provider: claude-code\n    model: claude-haiku-5-5\n    group: claude-small\n    enter: headless\n", 1))
	c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, UseDefault: true}, "codex", "claude")).preview().Loops[0]
	for _, want := range []string{"Step 2, Sonnet 5.5 medium, is not used here, because it needs a BB conversation", "Step 3, Codex GPT-5.3-Codex medium, is not used here"} {
		if !strings.Contains(c.Text, want) {
			t.Errorf("text %q lacks %q", c.Text, want)
		}
	}
}

func TestLimitsSetupSaysLanesOnlyForAChosenPermission(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", own: limitsTestOwn, control: limitsOn()})
	says := func(permission string) string {
		change := &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Effort: "high", Permission: permission}}}
		return limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-atlas")}, Change: change}, "bb")).preview().Loops[0].Text
	}
	const lanes = "The permission chosen for step 1 also covers its lanes"
	if text := says(""); strings.Contains(text, lanes) {
		t.Errorf("only the effort changed: %q", text)
	}
	if text := says(limitsPermissionFull); !strings.Contains(text, lanes) {
		t.Errorf("a permission was chosen: %q", text)
	}
}

func limitsTestSet(args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	code := limitsSetCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args, strings.NewReader(""))
	return code, out.String(), errs.String()
}

func TestLimitsSetCommandGoesBack(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", own: limitsTestOwn, control: limitsOn()})
	code, out, errs := limitsTestSet("--directory", w.registry, "--loop", "example-atlas", "--go-back", "automatic", "--yes")
	if code != exitOK || !strings.Contains(out, "After the reset: Goes back to Opus 5.5 by itself once its limit has reset. Before: only by a person.") || strings.Count(out, "Goes back to") != 1 || strings.Contains(out, "Check the steps now") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	if !w.reload(t, "example-atlas").Loop.SwitchBack.Enabled {
		t.Fatal("not saved")
	}
	if code, _, _ := limitsTestSet("--directory", w.registry, "--default", "--go-back", "automatic", "--yes"); code != exitUsage {
		t.Fatalf("default alone = %d", code)
	}
}
