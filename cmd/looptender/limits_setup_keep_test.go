package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func limitsTestCareful(account, dir string) string {
	return `version: 1
candidates:
  # chosen by hand
  - id: sonnet
    provider: claude-code
    adapter: claude
    group: shared-by-hand
    account: ` + account + `
    switch_at: 0.8
    probe: {kind: claude, model: claude-haiku-5-5, env: {CLAUDE_CONFIG_DIR: ` + dir + `, EXAMPLE_PROBE: keep}}
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, effort: medium, permission_mode: acceptEdits, max_budget_usd: 3, extra_args: [--verbose], env: {CLAUDE_CONFIG_DIR: ` + dir + `, EXAMPLE_FLAG: keep}}
`
}

func TestLimitsSetupAnotherAccountKeepsTheRestOfAStep(t *testing.T) {
	for name, tt := range map[string]struct {
		account int
		effort  string
		change  string
		folder  int
	}{
		"another account":    {1, "medium", "Step 1 now uses Example two. It used Example one.", 1},
		"the usual one":      {-1, "medium", "Step 1 now uses its usual account. It used Example one.", -1},
		"the same by name":   {0, "high", "", 0},
		"another and effort": {1, "high", "Step 1 now uses Example two. It used Example one.", 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			catalog, entries := limitsTestCatalog(w)
			w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestCareful(entries[0].ID, entries[0].Directory), control: limitsOn()})
			account := limitsUsualAccount
			if tt.account >= 0 {
				account = catalog.Handle(entries[tt.account].ID)
			}
			s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: tt.effort, Account: account}}}, "claude")
			s.catalog = catalog
			r := limitsMustReview(t, s)
			if c := r.preview().Loops[0]; strings.Join(c.Changes, "|") != tt.change {
				t.Fatalf("changes = %q %s", c.Changes, c.Text)
			}
			limitsTestSaved(t, r)
			x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]
			env, probe := map[string]string{"EXAMPLE_FLAG": "keep"}, map[string]string{"EXAMPLE_PROBE": "keep"}
			if tt.folder >= 0 {
				env["CLAUDE_CONFIG_DIR"] = entries[tt.folder].Directory
			}
			if tt.account == 0 {
				probe["CLAUDE_CONFIG_DIR"] = entries[0].Directory
			}
			if x.Claude.MaxBudgetUSD != 3 || !slices.Equal(x.Claude.ExtraArgs, []string{"--verbose"}) || !maps.Equal(x.Claude.Env, env) || x.Claude.Effort != tt.effort || x.SwitchAt != 0.8 || x.Group != "shared-by-hand" || x.Probe.Model != "claude-haiku-5-5" || !maps.Equal(x.Probe.Env, probe) {
				t.Fatalf("step = %+v %+v", x, x.Claude)
			}
			if raw, _ := os.ReadFile(filepath.Join(w.root, "example-cedar-fallbacks.yaml")); !strings.Contains(string(raw), "# chosen by hand") {
				t.Fatalf("the comment is gone:\n%s", raw)
			}
		})
	}
}

func TestLimitsSetupAnotherAccountTakesTheRightStep(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestCareful(entries[0].ID, entries[0].Directory), control: limitsOn()})
	step := func(at int) limitsSetupStep {
		return limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Account: catalog.Handle(entries[at].ID)}
	}
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{step(1), step(0)}}, "claude")
	s.catalog = catalog
	r := limitsMustReview(t, s)
	if c := r.preview().Loops[0]; !slices.Equal(c.Changes, []string{"Step 1 uses Example two."}) {
		t.Fatalf("changes = %q %s", c.Changes, c.Text)
	}
	limitsTestSaved(t, r)
	if list := w.reload(t, "example-cedar").FallbackSet.Candidates; list[0].Claude.MaxBudgetUSD != 0 || list[1].ID != "sonnet" || list[1].Claude.MaxBudgetUSD != 3 {
		t.Fatalf("list = %+v", list)
	}

	two := limitsTestCareful(entries[0].ID, entries[0].Directory) + `  - id: sonnet-two
    provider: claude-code
    adapter: claude
    group: another-by-hand
    account: ` + entries[1].ID + `
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, permission_mode: acceptEdits, env: {CLAUDE_CONFIG_DIR: ` + entries[1].Directory + `}}
`
	w = newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries = limitsTestCatalog(w)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: two, control: limitsOn()})
	s = w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Account: limitsUsualAccount}}}, "claude")
	s.catalog = catalog
	if c := limitsMustReview(t, s).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "on more than one account") {
		t.Fatalf("two that fit = %s %s", c.Change, c.Text)
	}
}

func TestLimitsSetupAnotherAccountNeverKeepsTheCoordinatorsLimit(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	own := strings.Replace(limitsTestCareful(entries[0].ID, entries[0].Directory), "shared-by-hand", "claude-opus", 1)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Account: catalog.Handle(entries[1].ID)}}}, "claude")
	s.catalog = catalog
	r := limitsMustReview(t, s)
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "Step 1 gets a usage-limit label of its own, because claude-opus is the one the coordinator runs on.") {
		t.Fatalf("text = %q", c.Text)
	}
	limitsTestSaved(t, r)
	if x := w.reload(t, "example-cedar").FallbackSet.Candidates[0]; x.Group == "claude-opus" {
		t.Fatalf("step = %+v", x)
	}
}

func TestLimitsReviewNamesTheAccountOfANewStep(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestThree, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-delta", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar"), w.key("example-delta")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low", Account: catalog.Handle(entries[1].ID)}}}}, "claude", "codex")
	s.catalog = catalog
	for _, c := range limitsMustReview(t, s).preview().Loops {
		if !slices.Equal(c.Changes, []string{"Step 3 uses Example two."}) {
			t.Errorf("%s = %s %q %s", c.Title, c.Change, c.Changes, c.Text)
		}
	}
}

func TestLimitsDefaultListKeepsTheRestOfAStepOnAnotherAccount(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	list := strings.Replace(limitsTestDefault, "    group: codex-a\n    enter: new_conversation\n    permission_mode: accept-edits\n", "    group: shared-by-hand\n    enter: new_conversation\n    permission_mode: auto\n    switch_at: 0.8\n    probe: {model: gpt-5.3-codex-mini}\n", 1)
	if err := os.WriteFile(filepath.Join(w.root, "routes.yaml"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	s := w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium", Account: catalog.Handle(entries[3].ID)}}}, "codex")
	s.catalog = catalog
	r := limitsMustReview(t, s)
	if d := r.preview().Default; !slices.Equal(d.Changes, []string{"Step 2 now uses Example codex. It used its usual account."}) {
		t.Fatalf("default = %+v", d)
	}
	limitsTestSaved(t, r)
	saved, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if x := saved.Routes[1]; x.Account != entries[3].ID || x.SwitchAt != 0.8 || x.Probe.Model != "gpt-5.3-codex-mini" || x.PermissionMode != limitsPermissionAuto || x.Group != "shared-by-hand" {
		t.Fatalf("route = %+v", x)
	}
}

const limitsTestInPlace = `version: 1
candidates:
  - id: sonnet
    provider: claude-code
    adapter: bb
    group: claude-sonnet
    bb: {thread: thr_example_one, model: claude-sonnet-5-5, reasoning: medium, switch_in_place: true, cli: CLI}
  - id: haiku
    provider: claude-code
    adapter: bb
    group: claude-haiku
    bb: {thread: thr_example_one, model: claude-haiku-5-5, reasoning: low, cli: CLI}
`

func TestLimitsChangeLeavesHowOtherStepsChangeTheModel(t *testing.T) {
	for name, tt := range map[string]struct {
		effort string
		want   []bool
		say    []string
	}{
		"left as they are": {"low", []bool{true, false, true}, []string{}},
		"forced":           {"", []bool{false, false, false}, []string{"Step 1 no longer waits for the turn to end to change the model, because step 3 has no effort."}},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-one", own: limitsTestInPlace, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-fable-5-2", Effort: tt.effort}}}}))
		if c := r.preview().Loops[0]; !slices.Equal(c.Changes, tt.say) {
			t.Errorf("%s: changes = %q, %s", name, c.Changes, c.Text)
		}
		limitsTestSaved(t, r)
		got := []bool{}
		for _, x := range w.reload(t, "example-one").FallbackSet.Candidates {
			got = append(got, x.BB.SwitchInPlace)
		}
		if name == "forced" {
			got[2] = false
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

func TestLimitsSetupKeepsWhetherLanesMoveWithAStep(t *testing.T) {
	own := strings.Replace(limitsTestInPlace, "switch_in_place: true", "switch_in_place: true, lanes: same", 1)
	for effort, want := range map[string]string{"low": config.LanesSame, "": ""} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-one", own: own, control: limitsOn()})
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-fable-5-2", Effort: effort}}}}))
		if said := slices.Contains(r.preview().Loops[0].Changes, "Step 1 no longer moves lanes that stop at a limit."); said != (want == "") {
			t.Errorf("effort %q: %q", effort, r.preview().Loops[0].Changes)
		}
		limitsTestSaved(t, r)
		if got := w.reload(t, "example-one").FallbackSet.Candidates[0].BB.Lanes; got != want {
			t.Errorf("effort %q: lanes %q, want %q", effort, got, want)
		}
	}
}

func TestLimitsSetupSaysLanesStayWhenAStepStartsANewConversation(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", own: strings.Replace(limitsTestInPlace, "switch_in_place: true", "switch_in_place: true, lanes: same", 1), control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium", Kind: limitsKindNew}, {Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: steps}, "claude"))
	if c := r.preview().Loops[0]; !slices.Contains(c.Changes, "Step 1 no longer moves lanes that stop at a limit.") {
		t.Fatalf("%q %s", c.Changes, c.Text)
	}
	limitsTestSaved(t, r)
	if b := w.reload(t, "example-one").FallbackSet.Candidates[0].BB; !b.NewThread || b.Lanes != "" {
		t.Fatalf("%+v", b)
	}
}

func TestLimitsDefaultListKeepsLanesOnlyInTheSameConversation(t *testing.T) {
	for kind, want := range map[string]string{limitsKindSame: config.LanesSame, limitsKindNew: ""} {
		w := newLimitsTestWorld(t, strings.Replace(limitsTestDefault, "enter: same_conversation\n", "enter: same_conversation\n    lanes: same\n", 1))
		steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low", Kind: kind}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium"}}
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: steps}, "claude", "codex"))
		if said := slices.Contains(r.preview().Default.Changes, "Step 1 no longer moves lanes that stop at a limit."); said != (want == "") {
			t.Errorf("%s: %q", kind, r.preview().Default.Changes)
		}
		limitsTestSaved(t, r)
		saved, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := saved.Routes[0]; got.Enter != kind || got.Lanes != want {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}

func TestLimitsReviewNamesWhoElseUsesASharedList(t *testing.T) {
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}}
	w := newLimitsTestWorld(t, limitsTestDefault)
	limitsTestSharing(t, w, limitsTestClaudeHeadless)
	limitsWriteJSON(t, filepath.Join(w.stateDir("example-two"), control.FileName), control.File{SupersededBy: "thr_example_successor", UpdatedAt: w.now})
	if c := limitsTestOne(t, w, "example-one", steps...); c.Change != limitsChanged || !strings.Contains(c.Text, "example-two is archived or carried on elsewhere and uses the same list, so it changes too.") {
		t.Fatalf("beside an archived one: %s %s", c.Change, c.Text)
	}
	w = newLimitsTestWorld(t, limitsTestDefault)
	limitsTestSharing(t, w, limitsTestClaudeHeadless)
	config := w.entries[1].ConfigPath
	if err := os.WriteFile(config, []byte("not: [valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := limitsTestOne(t, w, "example-one", steps...); c.Change != limitsChanged || !strings.Contains(c.Text, "example-two could not be read and may use the same list, so this may change it too.") {
		t.Fatalf("beside one that cannot be read: %s %s", c.Change, c.Text)
	}
	if p := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: steps}, "claude")).preview(); !slices.Contains(p.Notes, "example-two could not be read and may follow the default list, so this may change it too.") {
		t.Fatalf("notes = %q", p.Notes)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if c := limitsTestOne(t, w, "example-one", steps...); strings.Contains(c.Text, "could not be read") {
		t.Fatalf("one that is gone: %s", c.Text)
	}
}

func TestLimitsReviewSaysWhatANewStepMayDo(t *testing.T) {
	for word, want := range map[string]string{limitsPermissionEdit: "Step 1 may only edit files.", limitsPermissionAuto: "Step 1 gets auto permission.", limitsPermissionFull: ""} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = word
		w.add(t, limitsTestLoop{name: "example-one", control: limitsOn()})
		p := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex"}}})).preview()
		said := strings.Join(p.Notes, "|")
		if want != "" && !slices.Contains(p.Notes, want) || want == "" && (strings.Contains(said, "may only edit") || strings.Contains(said, "auto permission")) {
			t.Errorf("%s: notes = %q", word, p.Notes)
		}
	}
}

func TestLimitsSetupGivesEachCoordinatorAFileOfItsOwn(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-two", agent: limitsTestClaudeHeadless, control: limitsOn()})
	beside := filepath.Join(filepath.Dir(w.entries[0].ConfigPath), "second.yaml")
	if err := os.Rename(w.entries[1].ConfigPath, beside); err != nil {
		t.Fatal(err)
	}
	w.entries[1].ConfigPath = beside
	w.register(t)
	limitsTestSaved(t, limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one"), w.key("example-two")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5"}}}, "claude")))
	one, two := w.reload(t, "example-one"), w.reload(t, "example-two")
	if one.Loop.Fallbacks == two.Loop.Fallbacks || len(one.FallbackSet.Candidates) != 1 || len(two.FallbackSet.Candidates) != 1 {
		t.Fatalf("lists = %s and %s", one.Loop.Fallbacks, two.Loop.Fallbacks)
	}
}

func TestLimitsReviewSaysWhenTheDefaultListIsBlocked(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-rules", routes: "  routes: standard\n", extra: "  model_policy: {label: example, loop: [{provider: claude-code, model: claude-opus-5-5}, {provider: claude-code, model: claude-sonnet-5-5}]}\n", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-moving", routes: limitsTestFollowsNew, control: control.File{Enabled: true, PendingTransfer: &control.PendingBBTransfer{}}})
	w.add(t, limitsTestLoop{name: "example-none", control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-moving"), w.key("example-none")}, Steps: steps}))
	p := r.preview()
	if p.Default.Change != limitsRefused || !strings.Contains(p.Default.Text, "It would not be saved, because example-moving would get these steps too and cannot get a list of its own now.") {
		t.Fatalf("default = %s %s", p.Default.Change, p.Default.Text)
	}
	before, _ := os.ReadFile(filepath.Join(w.root, "routes.yaml"))
	if got, ok := r.save("test"); !ok || got[len(got)-1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	if after, _ := os.ReadFile(filepath.Join(w.root, "routes.yaml")); string(after) != string(before) {
		t.Fatal("a blocked default list was saved")
	}
}

func TestLimitsReviewShowsHowTheSameModelStarts(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	step := func(kind string) limitsSetupStep {
		return limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low", Kind: kind}
	}
	p := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{step(limitsKindSame), step(limitsKindHeadless)}}, "claude")).preview()
	if p.Default.After != "Haiku 5.5 low in the same conversation, then Haiku 5.5 low in a session of its own" || len(p.Steps) != 2 || p.Steps[0].Starts != "in the same conversation" || p.Steps[1].Starts != "in a session of its own" {
		t.Fatalf("after %q, steps %+v", p.Default.After, p.Steps)
	}
	if p = limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{step(limitsKindSame)}}, "claude")).preview(); p.Default.After != "Haiku 5.5 low" || p.Steps[0].Starts != "" {
		t.Fatalf("after %q, steps %+v", p.Default.After, p.Steps)
	}
}

func TestLimitsChangeRefusesAModelOnMoreThanOneAccount(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	catalog, entries := limitsTestCatalog(w)
	own := limitsTestCareful(entries[0].ID, entries[0].Directory) + `  - id: sonnet-two
    provider: claude-code
    adapter: claude
    group: another-by-hand
    account: ` + entries[1].ID + `
    claude: {cli: CLI, workdir: WORKDIR, model: claude-sonnet-5-5, permission_mode: acceptEdits, env: {CLAUDE_CONFIG_DIR: ` + entries[1].Directory + `}}
`
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: own, control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Change: &limitsSetupChange{Op: limitsAddLast, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5"}}}}, "claude")
	s.catalog = catalog
	if c := limitsMustReview(t, s).preview().Loops[0]; c.Change != limitsRefused || c.Text != "Its list has Sonnet 5.5 on more than one account. Change it in the list itself." {
		t.Fatalf("loop = %s %s", c.Change, c.Text)
	}
}
