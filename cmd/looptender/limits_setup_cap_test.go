package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const limitsTestFollowsNew = "  routes: standard\n  routes_allow:\n    - new_conversation\n"

func limitsTestDefaultAllows(t *testing.T, w *limitsTestWorld, word string) {
	t.Helper()
	path := filepath.Join(w.root, "routes.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(string(raw), "permission_mode: accept-edits", "permission_mode: "+word, 1)
	if next == string(raw) {
		t.Fatal("the default list has no such permission")
	}
	if err := os.WriteFile(path, []byte(next), 0o600); err != nil {
		t.Fatal(err)
	}
}

func limitsTestOwnWith(step, lanes string) string {
	return strings.Replace(limitsTestOwn, "      cli: CLI\n", "      permission_mode: "+step+"\n      child_permission_mode: "+lanes+"\n      cli: CLI\n", 1)
}

func limitsTestSaved(t *testing.T, r *limitsReview) {
	t.Helper()
	got, ok := r.save("test")
	if !ok || len(got) == 0 || slices.ContainsFunc(got, func(x limitsResult) bool { return x.Outcome != limitsSaved }) {
		t.Fatalf("results = %+v", got)
	}
}

func TestLimitsSetupNeverGivesAStepMoreThanTheListItReplaces(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-own", own: limitsTestOwn, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-none", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-follows", routes: limitsTestFollowsNew, control: limitsOn()})
	keys := []string{w.key("example-own"), w.key("example-none"), w.key("example-follows")}
	steps := []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium"}, {Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: keys, Steps: steps}, "codex"))
	p := r.preview()
	for i, lower := range []bool{true, false, true} {
		for n, want := range []string{"Step 1 gets editing files only, as in the list it had. The coordinator has full now.", "Step 2 gets editing files only, as in the list it had. The coordinator has full now."} {
			if strings.Contains(p.Loops[i].Text, want) != lower {
				t.Errorf("%s, step %d: %q", p.Loops[i].Title, n+1, p.Loops[i].Text)
			}
		}
	}
	for _, a := range p.Allows {
		if a.Code == "full_permission" && a.Title != "Full permission for example-none:" {
			t.Errorf("allows = %+v", a)
		}
	}
	limitsTestSaved(t, r)
	for name, want := range map[string]string{"example-own": limitsPermissionEdit, "example-none": limitsPermissionFull, "example-follows": limitsPermissionEdit} {
		for _, x := range w.reload(t, name).FallbackSet.Candidates {
			if x.BB.NewThreadPermission() != want || x.BB.SuccessorPermission() != want {
				t.Errorf("%s = %+v, want %s", name, x.BB, want)
			}
		}
	}
}

func TestLimitsSetupTakesTheLowestPermissionOfTheListItReplaces(t *testing.T) {
	mixed := limitsTestOwnWith("full", "full") + `  - id: other
    provider: codex
    adapter: bb
    group: codex-b
    bb: {new_thread: true, model: gpt-5.2-codex, permission_mode: auto, cli: CLI}
  - id: third
    provider: codex
    adapter: bb
    group: codex-c
    bb: {new_thread: true, model: gpt-5.1-codex, permission_mode: full, cli: CLI}
`
	known := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium"}
	added := limitsSetupStep{Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}
	chosen := added
	chosen.Permission = limitsPermissionFull
	for name, tt := range map[string]struct {
		now  string
		step limitsSetupStep
		want string
	}{
		"a step it had keeps its own":   {limitsPermissionFull, known, limitsPermissionFull},
		"a new one takes the lowest":    {limitsPermissionFull, added, limitsPermissionAuto},
		"also when there is less now":   {limitsPermissionEdit, known, limitsPermissionFull},
		"a new one never gets more":     {limitsPermissionEdit, added, limitsPermissionEdit},
		"more only when a person chose": {limitsPermissionFull, chosen, limitsPermissionFull},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = tt.now
		w.add(t, limitsTestLoop{name: "example-one", own: mixed, control: limitsOn()})
		limitsTestSaved(t, limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{tt.step}}, "codex")))
		if x := w.reload(t, "example-one").FallbackSet.Candidates[0]; x.BB.NewThreadPermission() != tt.want {
			t.Errorf("%s: %+v, want %s", name, x.BB, tt.want)
		}
	}
}

func TestLimitsSetupNeverGivesLanesMoreThanTheListItReplaces(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwnWith("full", "accept-edits"), control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}}}, "codex"))
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "Step 1 gives lanes at most editing files only, as in the list it had.") || strings.Contains(c.Text, "Step 1 gets") {
		t.Fatalf("text = %q", c.Text)
	}
	limitsTestSaved(t, r)
	if x := w.reload(t, "example-one").FallbackSet.Candidates[0].BB; x.NewThreadPermission() != limitsPermissionFull || x.SuccessorPermission() != limitsPermissionEdit {
		t.Fatalf("step = %+v", x)
	}
}

func TestLimitsChangeNeverGivesAnAddedStepMoreThanTheList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwn, control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-6.3-astra"}}}}, "codex"))
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "Step 2 gets editing files only, as in the list it had. The coordinator has full now.") {
		t.Fatalf("text = %q", c.Text)
	}
	limitsTestSaved(t, r)
	list := w.reload(t, "example-one").FallbackSet.Candidates
	if len(list) != 2 || slices.ContainsFunc(list, func(x config.Candidate) bool { return x.BB.NewThreadPermission() != limitsPermissionEdit }) {
		t.Fatalf("list = %+v", list)
	}
}

func TestLimitsSetupHeadlessStepsKeepTheLimitOfTheirList(t *testing.T) {
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	plan := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "plan", 1)
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}
	onlyPlan := limitsTestThree[:strings.Index(limitsTestThree, "  - id: codex\n")]
	for name, tt := range map[string]struct{ agent, own, want, refuse string }{
		"full now, a list that edits files": {full, limitsTestHeadlessSteps, "acceptEdits", ""},
		"a list that cannot be read":        {full, onlyPlan, "", "a step that leaves the list may only read, so choose a permission for this step"},
		"both the same setting":             {plan, onlyPlan, "plan", ""},
		"its own cannot be compared":        {plan, limitsTestHeadlessSteps, "", "could not be compared with the list it had"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-cedar", agent: tt.agent, own: tt.own, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{haiku}}, "claude", "codex"))
		if c := r.preview().Loops[0]; tt.refuse != "" {
			if c.Change != limitsRefused || !strings.Contains(c.Text, tt.refuse) {
				t.Errorf("%s: %s %q", name, c.Change, c.Text)
			}
			continue
		}
		limitsTestSaved(t, r)
		if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0].Claude; x.PermissionMode != tt.want {
			t.Errorf("%s: %+v", name, x)
		}
	}
}

func TestLimitsSetupDefaultListKeepsItsPermission(t *testing.T) {
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}}
	for name, tt := range map[string]struct {
		saved, now string
		followed   bool
		want       string
	}{
		"never more than it had":     {limitsPermissionEdit, limitsPermissionFull, true, limitsPermissionEdit},
		"a saved step keeps its own": {limitsPermissionFull, limitsPermissionAuto, true, limitsPermissionFull},
		"as it was without a reader": {limitsPermissionAuto, limitsPermissionFull, false, limitsPermissionAuto},
	} {
		w := newLimitsTestWorld(t, strings.Replace(limitsTestDefault, "permission_mode: accept-edits", "permission_mode: "+tt.saved, 1))
		w.permission = tt.now
		if tt.followed {
			w.add(t, limitsTestLoop{name: "example-follows", routes: limitsTestFollowsNew, control: limitsOn()})
		}
		limitsTestSaved(t, limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: steps}, "codex")))
		list, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
		if err != nil || len(list.Routes) != 2 || list.Routes[1].PermissionMode != tt.want {
			t.Errorf("%s: %+v, %v, want %s", name, list, err, tt.want)
		}
	}
}

func TestLimitsSetupGoingBackToTheDefaultNeverGivesMore(t *testing.T) {
	full := strings.Replace(limitsTestDefault, "permission_mode: accept-edits", "permission_mode: full", 1)
	for name, tt := range map[string]struct {
		list, own string
		refuse    string
	}{
		"more":        {full, limitsTestOwn, "Step 2 of the default list has more permission than its own list allowed: full."},
		"as much":     {limitsTestDefault, limitsTestOwn, ""},
		"it had more": {full, limitsTestOwnWith("full", "full"), ""},
	} {
		w := newLimitsTestWorld(t, tt.list)
		w.permission = limitsPermissionFull
		w.add(t, limitsTestLoop{name: "example-one", own: tt.own, control: limitsOn()})
		c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-one")}})).preview().Loops[0]
		if tt.refuse == "" && c.Change != limitsChanged || tt.refuse != "" && (c.Change != limitsRefused || !strings.Contains(c.Text, tt.refuse)) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "plan", 1), own: limitsTestHeadlessSteps, control: limitsOn()})
	raw := strings.Replace(limitsTestDefault, "enter: same_conversation", "enter: headless", 1)
	if err := os.WriteFile(filepath.Join(w.root, "routes.yaml"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-cedar")}}, "claude", "codex")).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "cannot be compared with its own list") {
		t.Errorf("a permission with no word: %s %q", c.Change, c.Text)
	}
}

func TestLimitsSetupAnAgentsStepIsCappedToo(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwn, control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}}}, "codex")
	s.within = w.stateDir("example-one")
	limitsTestSaved(t, limitsMustReview(t, s))
	if x := w.reload(t, "example-one").FallbackSet.Candidates[0].BB; x.NewThreadPermission() != limitsPermissionEdit || x.SuccessorPermission() != limitsPermissionEdit {
		t.Fatalf("step = %+v", x)
	}
}

func TestLimitsSetCommandNeverGivesAStepMoreThanTheList(t *testing.T) {
	for _, tt := range []struct{ option, want, say string }{
		{"", limitsPermissionEdit, "Step 1 gets editing files only, as in the list it had. The coordinator has full now."},
		{",permission=full", limitsPermissionFull, "Step 1 gets another permission: full. It was editing files only."},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-own", own: limitsTestOwn, control: limitsOn()})
		w.standInPermission(t, limitsPermissionFull)
		var out, errOut bytes.Buffer
		code := limitsSetCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, []string{"--directory", w.registry, "--loop", "example-own", "--step", "codex:gpt-5.3-codex:high" + tt.option}, strings.NewReader("yes\n"))
		if code != exitOK || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), tt.say) {
			t.Fatalf("%q: %d %s %s", tt.option, code, out.String(), errOut.String())
		}
		if x := w.reload(t, "example-own").FallbackSet.Candidates[0].BB; x.NewThreadPermission() != tt.want {
			t.Fatalf("%q: step = %+v", tt.option, x)
		}
	}
}

func TestLimitsReviewSaysTheDefaultsPermissionOnlyWhereItHolds(t *testing.T) {
	const less = "Step 2 gets editing files only, as the default list had. The coordinator has full now."
	for name, tt := range map[string]struct {
		effort    string
		followers []string
	}{
		"a step it had":      {"high", []string{"example-api", "example-site"}},
		"nobody follows":     {"high", nil},
		"the same as it had": {"medium", []string{"example-api"}},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = limitsPermissionFull
		w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
		for _, f := range tt.followers {
			w.add(t, limitsTestLoop{name: f, routes: limitsTestFollowsNew, control: limitsOn()})
		}
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-atlas")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: tt.effort}}}, "codex"))
		p := r.preview()
		notes := strings.Join(p.Notes, " ")
		if strings.Contains(notes, "as the default list had") || strings.Contains(p.Loops[0].Text, less) || strings.Contains(notes, "On the default list, step 2 gets editing files only, as it had.") != (len(tt.followers) == 0) {
			t.Errorf("%s: notes %q, row %q", name, p.Notes, p.Loops[0].Text)
		}
		for _, c := range p.Default.Loops {
			if tt.effort == "high" && !strings.Contains(c.Text, less) {
				t.Errorf("%s: %s = %q", name, c.Title, c.Text)
			}
		}
		limitsTestSaved(t, r)
		if x := w.reload(t, "example-atlas").FallbackSet.Candidates[1].BB; x.NewThreadPermission() != limitsPermissionFull {
			t.Errorf("%s: example-atlas = %+v", name, x)
		}
		for _, f := range tt.followers {
			if x := w.reload(t, f).FallbackSet.Candidates[1].BB; x.NewThreadPermission() != limitsPermissionEdit {
				t.Errorf("%s: %s = %+v", name, f, x)
			}
		}
	}
}
