package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

const limitsTestCodexHeadless = "  adapter: codex\n  provider: codex\n  group: codex-main\n  codex:\n    cli: CLI\n    workdir: WORKDIR\n    model: gpt-5.3-codex\n    sandbox: workspace-write\n"

func (w *limitsTestWorld) key(name string) string {
	i := slices.IndexFunc(w.cfgNames(), func(n string) bool { return n == name })
	return dockKey(w.entries[i].ID)
}

func (w *limitsTestWorld) cfgNames() []string {
	out := []string{}
	for _, e := range w.entries {
		out = append(out, e.Loop)
	}
	return out
}

func (w *limitsTestWorld) setup(req limitsSetupRequest, onPath ...string) *limitsSetup {
	s := newLimitsSetup(w.registry, filepath.Join(w.root, "accounts"), "", req, w.now)
	s.threadPermission = func(string, string) string { return firstNonEmptyText(w.permission, limitsPermissionEdit) }
	s.lookPath = func(name string) (string, error) {
		if slices.Contains(onPath, name) {
			return w.cli, nil
		}
		return "", errors.New("not found")
	}
	return s
}

func (w *limitsTestWorld) reload(t *testing.T, name string) *config.Config {
	t.Helper()
	i := slices.Index(w.cfgNames(), name)
	cfg, err := config.Load(w.entries[i].ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func limitsTestSteps() []limitsSetupStep {
	return []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium", Permission: limitsPermissionEdit}}
}

func limitsMustReview(t *testing.T, s *limitsSetup) *limitsReview {
	t.Helper()
	r, err := s.review("test")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLimitsSetupSavesAWholeListForConversationsAndHeadless(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-delta", agent: limitsTestCodexHeadless, control: limitsOn()})
	steps := limitsTestSteps()
	steps[0].Permission = ""
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-atlas"), w.key("example-cedar")}, Steps: steps}, "claude", "codex"))
	p := r.preview()
	if want := "Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium"; p.Lead != want || p.Loops[0].Before != "No fallbacks" || !p.Can {
		t.Fatalf("preview = %+v, loop %+v", p, p.Loops[0])
	}
	if len(p.Allows) != 1 || p.Allows[0].Code != "new_conversation" || p.Allows[0].Title != "Starts new conversations on Codex." || p.Allows[0].Text != "At most 3 per coordinator, an hour apart. New lanes come on top: at most 5 for each move and 10 per coordinator in all, not spaced." {
		t.Fatalf("allows = %+v", p.Allows)
	}
	results, ok := r.save("test")
	if !ok || len(results) != 2 || results[0].Outcome != limitsSaved || results[1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", results)
	}
	list := w.reload(t, "example-atlas").FallbackSet.Candidates
	if len(list) != 2 || !list[0].SwitchesInPlace() || list[0].BB.ChildModel != "" || !list[1].BB.NewThread || list[1].BB.PermissionMode != "accept-edits" || list[0].Group == list[1].Group || list[0].Group == "claude-opus" {
		t.Fatalf("conversation list = %+v / %+v", list[0].BB, list[1].BB)
	}
	list = w.reload(t, "example-cedar").FallbackSet.Candidates
	if len(list) != 2 || list[0].Claude == nil || list[0].Claude.Effort != "medium" || list[0].Claude.PermissionMode != "acceptEdits" || list[1].Codex == nil || list[1].Codex.Sandbox != "workspace-write" || list[1].Agent.Effort() != "medium" {
		t.Fatalf("headless list = %+v", list)
	}
	if again, _ := limitsMustReview(t, r.setup).save("test"); again[0].Outcome != limitsUnchanged || again[1].Outcome != limitsUnchanged {
		t.Fatalf("the same list again = %+v", again)
	}
	plan := w.plan(t, false, "example-cedar").Loops[0]
	if len(plan.Steps) != 2 || plan.Steps[1].Kind != limitsKindHeadless {
		t.Fatalf("plan = %+v", plan.Steps)
	}
	delta := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-delta")}, Steps: []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex-mini", Effort: "low"}, {Provider: "claude-code", Model: "claude-sonnet-5-5", Permission: limitsPermissionFull}}}, "claude", "codex"))
	if p := delta.preview(); p.Loops[0].Change != limitsChanged || len(p.Allows) != 1 || p.Allows[0].Code != "full_permission" {
		t.Fatalf("codex loop = %+v allows %+v", p.Loops[0], p.Allows)
	}
}

func TestLimitsSetupWorksWithoutBB(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-watched", agent: limitsTestWatched, control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-cedar"), w.key("example-watched")}, Steps: limitsTestStepsHeadless()}, "claude", "codex"))
	p := r.preview()
	if p.Loops[0].Change != limitsChanged || p.Loops[1].Change != limitsRefused || p.Loops[1].Text != limitsWatchedText+" Change its model in the tool it runs in." {
		t.Fatalf("loops = %+v %+v", p.Loops[0], p.Loops[1])
	}
	if said := strings.Join(p.Notes, " ") + p.Loops[0].Text; strings.Contains(said, "BB") || strings.Contains(said, "same conversation") || !strings.Contains(said, "a session of its own, starting from a brief") {
		t.Fatalf("notes = %q", said)
	}
	results, ok := r.save("test")
	if !ok || results[0].Outcome != limitsSaved || results[1].Outcome != limitsRefused {
		t.Fatalf("results = %+v", results)
	}
}

func limitsTestStepsHeadless() []limitsSetupStep { return limitsTestSteps() }

func TestLimitsSetupKeepsAStepItAlreadyRuns(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-first", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwnSame, control: limitsOn(), state: state.File{ActiveTarget: "sonnet"}, health: w.passed("sonnet")})
	opus := []limitsSetupStep{{Provider: "claude-code", Model: "claude-opus-5-5", Effort: "medium"}, limitsTestSteps()[1]}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-first")}, Steps: opus}, "claude", "codex"))
	c := r.preview().Loops[0]
	if want := "Had no fallbacks. Already on Opus 5.5, so next is Codex. The permission chosen for step 2 also covers its lanes: at most editing files only."; c.Change != limitsChanged || c.Text != want || !strings.HasPrefix(c.After, "Opus 5.5 medium, then") {
		t.Fatalf("loop = %+v", c)
	}
	if _, ok := r.save("test"); !ok {
		t.Fatal("not saved")
	}
	if list := w.reload(t, "example-first").FallbackSet.Candidates; len(list) != 2 || list[0].Group != "claude-opus" {
		t.Fatalf("list = %+v", list)
	}
	r = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-moved")}, Steps: limitsTestSteps()}, "claude", "codex"))
	if c := r.preview().Loops[0]; c.Change != limitsChanged || !strings.Contains(c.Text, "Already on Sonnet 5.5, so next is Codex") {
		t.Fatalf("moved loop = %+v", c)
	}
	if _, ok := r.save("test"); !ok {
		t.Fatal("not saved")
	}
	list := w.reload(t, "example-moved").FallbackSet.Candidates
	if list[0].ID != "sonnet" || list[0].Group == "claude-opus" {
		t.Fatalf("the step it is on lost its place: %+v", list[0])
	}
}

const limitsTestOwnSame = `version: 1
candidates:
  - id: sonnet
    provider: claude-code
    adapter: bb
    group: claude-sonnet
    bb: {thread: thr_example_moved, model: claude-sonnet-5-5, reasoning: medium, cli: CLI}
  - id: haiku # kept by hand
    provider: claude-code
    adapter: bb
    group: claude-haiku
    bb: {thread: thr_example_moved, model: claude-haiku-5-5, reasoning: low, cli: CLI}
`

func TestLimitsSetupEditsRemovesReordersAndSwitchesOff(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwnSame, control: limitsOn(), health: w.passed("sonnet", "haiku")})
	key := w.key("example-moved")
	save := func(steps ...limitsSetupStep) []config.Candidate {
		t.Helper()
		r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{key}, Steps: steps}, "claude", "codex"))
		if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
			t.Fatalf("results = %+v, loop %+v", got, r.loops[0])
		}
		return w.reload(t, "example-moved").FallbackSet.Candidates
	}
	keep := &limitsSetupLanes{Keep: true}
	sonnet := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "high", Lanes: keep}
	haiku := limitsSetupStep{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low", Lanes: keep, Off: true}
	list := save(haiku, sonnet)
	if list[0].ID != "haiku" || !list[0].Disabled || list[1].ID != "sonnet" || list[1].BB.Reasoning != "high" || list[1].BB.ChildModel != "" {
		t.Fatalf("reordered = %+v", list)
	}
	list = save(sonnet)
	reg, err := health.Load(w.stateDir("example-moved"))
	if err != nil || len(list) != 1 || reg.Candidates["haiku"] != nil || reg.Candidates["sonnet"] == nil {
		t.Fatalf("removed = %+v, checks %+v, %v", list, reg.Candidates, err)
	}
	many := []limitsSetupStep{}
	for _, model := range []string{"example-a", "example-b", "example-c", "example-d", "example-e"} {
		many = append(many, limitsSetupStep{Provider: "claude-code", Model: model, Lanes: &limitsSetupLanes{Model: "example-small", Effort: "low"}})
	}
	if list = save(many...); len(list) != 5 || list[4].BB.ChildModel != "" {
		t.Fatalf("five models of one provider = %+v", list)
	}
}

func TestLimitsSetupRefusals(t *testing.T) {
	good := limitsTestSteps()
	for name, tt := range map[string]struct {
		req  limitsSetupRequest
		want string
	}{
		"nobody chosen":     {limitsSetupRequest{Steps: good}, "at least one coordinator"},
		"no steps":          {limitsSetupRequest{Loops: []string{"l0123456789ab"}}, "at least one step"},
		"too many":          {limitsSetupRequest{Default: true, Steps: make([]limitsSetupStep, limitsMaxSteps+1)}, "at most 16"},
		"same step twice":   {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{good[0], {Provider: good[0].Provider, Model: "Claude-Sonnet-5-5", Effort: "low"}}}, "same model as step 1"},
		"unknown provider":  {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "example", Model: "x"}}}, "Claude Code or Codex"},
		"bad effort":        {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "codex", Model: "x", Effort: "huge"}}}, "not an effort"},
		"bad model":         {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "codex", Model: "two words"}}}, "without spaces"},
		"bad permission":    {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "codex", Model: "x", Permission: "root"}}}, "permission"},
		"lanes both ways":   {limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "codex", Model: "x", Lanes: &limitsSetupLanes{Keep: true, Model: "y"}}}}, "lanes"},
		"twice the same":    {limitsSetupRequest{Loops: []string{"l0123456789ab", "l0123456789ab"}, Steps: good}, "twice"},
		"unknown loop here": {limitsSetupRequest{Loops: []string{"l0123456789ab"}, Steps: good}, "no longer known"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.add(t, limitsTestLoop{name: "example-any", control: limitsOn()})
			if _, err := w.setup(tt.req, "claude", "codex").review("test"); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
	for name, tt := range map[string]struct {
		loop   limitsTestLoop
		steps  []limitsSetupStep
		path   []string
		caller string
		want   string
	}{
		"headless without a permission": {limitsTestLoop{agent: strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "default", 1)}, []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex"}}, []string{"codex"}, "", "could not be read, so choose one for this step"},
		"headless asked for BB":         {limitsTestLoop{agent: limitsTestClaudeHeadless}, []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Kind: limitsKindSame}}, nil, "", "runs headless"},
		"program missing":               {limitsTestLoop{agent: limitsTestClaudeHeadless}, []limitsSetupStep{good[1]}, nil, "", "was not found on this device"},
		"another provider in place":     {limitsTestLoop{}, []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Kind: limitsKindSame}}, nil, "", "keeps its provider"},
		"unknown account":               {limitsTestLoop{}, []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Account: "example"}}, nil, "", "not known on this device"},
		"what it runs is left out":      {limitsTestLoop{own: limitsTestOwnSame, state: state.File{ActiveTarget: "haiku"}}, good, nil, "", "the new list leaves out"},
		"another conversation asks":     {limitsTestLoop{}, good, nil, "thr_example_other", "only a person"},
		"tool without a shared list":    {limitsTestLoop{agent: "  adapter: cursor\n  provider: cursor\n  cursor:\n    cli: CLI\n    workdir: WORKDIR\n    model: grok-example\n"}, good, nil, "", "from its own file"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			tt.loop.name, tt.loop.control = "example-moved", limitsOn()
			w.add(t, tt.loop)
			before, _ := os.ReadFile(w.entries[0].ConfigPath)
			s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-moved")}, Steps: tt.steps}, tt.path...)
			s.caller = tt.caller
			r := limitsMustReview(t, s)
			if c := r.preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, tt.want) {
				t.Fatalf("loop = %+v, want %q", c, tt.want)
			}
			if got, _ := r.save("test"); got[0].Outcome != limitsRefused {
				t.Fatalf("result = %+v", got)
			}
			if after, _ := os.ReadFile(w.entries[0].ConfigPath); !bytes.Equal(before, after) {
				t.Fatal("a refused loop was changed")
			}
		})
	}
}

func TestLimitsSetupSaysWhatStillStopsIt(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-held", control: control.File{Enabled: true, AwaitingUser: true}})
	w.add(t, limitsTestLoop{name: "example-off", control: limitsOn(), extra: "  errors:\n    failover_on: []\n"})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-held"), w.key("example-off")}, Steps: limitsTestSteps()}, "claude", "codex"))
	p := r.preview()
	if !strings.Contains(p.Loops[0].Text, "on hold") || !strings.Contains(p.Loops[1].Text, "turns on moving") {
		t.Fatalf("texts = %q / %q", p.Loops[0].Text, p.Loops[1].Text)
	}
	if !slices.ContainsFunc(p.Notes, func(n string) bool {
		return n == "Step 1: lanes stay where they are, each on its own model and permission."
	}) || !slices.ContainsFunc(p.Notes, func(n string) bool {
		return strings.Contains(n, "Whether Sonnet 5.5 has a usage limit of its own is not known")
	}) {
		t.Fatalf("notes = %q", p.Notes)
	}
	if _, ok := r.save("test"); !ok {
		t.Fatal("not saved")
	}
	if cfg := w.reload(t, "example-off"); !slices.Equal(cfg.Loop.Errors.FailoverOn, []string{"rate_limit"}) {
		t.Fatalf("moving = %v", cfg.Loop.Errors.FailoverOn)
	}
	if ctl, err := control.Load(w.stateDir("example-held")); err != nil || !ctl.AwaitingUser {
		t.Fatalf("the hold changed: %+v %v", ctl, err)
	}
}

func TestLimitsSetupNoticesChangesAndRunningChecks(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-two", control: limitsOn()})
	req := limitsSetupRequest{Loops: []string{w.key("example-one"), w.key("example-two")}, Steps: limitsTestSteps()}
	r := limitsMustReview(t, w.setup(req, "claude", "codex"))
	held, err := lock.Acquire(w.reload(t, "example-one").Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	results, ok := r.save("test")
	_ = held.Release()
	if !ok || results[0].Outcome != limitsRefused || !strings.Contains(results[0].Text, "check") || results[1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", results)
	}
	r = limitsMustReview(t, w.setup(req, "claude", "codex"))
	raw, _ := os.ReadFile(w.entries[0].ConfigPath)
	if err := os.WriteFile(w.entries[0].ConfigPath, append(raw, "# edited by hand\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if results, ok := r.save("test"); ok || results != nil {
		t.Fatalf("a list changed since the review was saved: %+v", results)
	}
}

func TestLimitsSetupDefaultList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	standard := "  routes: standard\n"
	w.add(t, limitsTestLoop{name: "example-follows", routes: standard, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-reach", routes: standard + "  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}, limitsTestSteps()[1]}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-follows")}, Steps: steps, Default: true}, "claude", "codex"))
	p := r.preview()
	if p.Default == nil || p.Default.Change != limitsChanged || !slices.Equal(p.Default.Followers, []string{"example-reach"}) || p.Default.Text != "Changes the default list, which example-reach also follows." {
		t.Fatalf("default = %+v", p.Default)
	}
	results, ok := r.save("test")
	if !ok || len(results) != 2 || results[0].Outcome != limitsSaved || results[1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", results)
	}
	for _, name := range w.cfgNames() {
		cfg := w.reload(t, name)
		if !cfg.Loop.FollowsStandard() || cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 2 {
			t.Fatalf("%s = %+v", name, cfg.FallbackSet)
		}
	}
	list, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
	if err != nil || len(list.Routes) != 2 || list.Routes[1].ID != "codex-new" {
		t.Fatalf("default list = %+v, %v", list, err)
	}
	s := w.setup(limitsSetupRequest{Steps: steps, Default: true}, "claude", "codex")
	s.caller = "thr_example_agent"
	if _, err := s.review("test"); err == nil || !strings.Contains(err.Error(), "Only a person") {
		t.Fatalf("an agent changed the default list: %v", err)
	}
}

func TestLimitsSetupGivesAFollowerItsOwnList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-follows")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5"}}}, "claude"))
	if c := r.preview().Loops[0]; !strings.Contains(c.Text, "a list of its own") {
		t.Fatalf("loop = %+v", c)
	}
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	if cfg := w.reload(t, "example-follows"); cfg.Loop.FollowsStandard() || len(cfg.FallbackSet.Candidates) != 1 {
		t.Fatalf("list = %+v", cfg.FallbackSet)
	}
}

func limitsTestPost(c *panelChanges, path string, body any, form string) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/"+studioLimitsPrefix+path, bytes.NewReader(raw))
	r.Header.Set(panelFormHeader, form)
	rec := httptest.NewRecorder()
	c.serveStudioLimits(rec, r, studioLimitsPrefix+path, "example-session")
	return rec
}

func TestLimitsSetupStudioEndpoints(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	c, err := newPanelChanges(context.Background(), w.registry, nil, w.now, limitsClock)
	if err != nil {
		t.Fatal(err)
	}
	w.standInPermission(t, limitsPermissionFull)
	c.caller, c.supervised, c.personSession = "", false, func(string) bool { return true }
	form := c.prepareValue("example-session")
	req := limitsSetupRequest{Loops: []string{w.key("example-atlas")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}}}
	if rec := limitsTestPost(c, "prepare", req, "wrong"); rec.Code != http.StatusForbidden {
		t.Fatalf("a wrong form value: %d", rec.Code)
	}
	if rec := limitsTestPost(c, "prepare", map[string]any{"loops": req.Loops, "steps": req.Steps, "extra": 1}, form); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field: %d", rec.Code)
	}
	rec := limitsTestPost(c, "prepare", req, form)
	var prepared limitsPrepared
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &prepared) != nil || prepared.Confirmation == "" || prepared.ExpiresAt == nil {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	for _, private := range []string{w.root, "thr_", w.entries[0].ID, "claude-sonnet-5-5\""} {
		if strings.Contains(rec.Body.String(), private) {
			t.Fatalf("the review shows %q: %s", private, rec.Body)
		}
	}
	rec = limitsTestPost(c, "confirm", limitsConfirmation{prepared.Confirmation}, "")
	var confirmed limitsConfirmed
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &confirmed) != nil || confirmed.Results[0].Outcome != limitsSaved || confirmed.Summary != "1 saved." || confirmed.Check == nil || confirmed.Check.Requests != 1 {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if rec = limitsTestPost(c, "confirm", limitsConfirmation{prepared.Confirmation}, ""); rec.Code != http.StatusConflict {
		t.Fatalf("a used review: %d %s", rec.Code, rec.Body)
	}
	rec = limitsTestPost(c, "check/prepare", map[string]any{"loops": req.Loops}, form)
	var check limitsCheck
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &check) != nil || check.Confirmation == "" || !strings.Contains(check.Text, "1 small real request") {
		t.Fatalf("check: %d %s", rec.Code, rec.Body)
	}
	if rec = limitsTestPost(c, "confirm", limitsConfirmation{check.Confirmation}, ""); rec.Code != http.StatusConflict {
		t.Fatalf("a check's review saved a list: %d", rec.Code)
	}
	for name, change := range map[string]func(){
		"a BB thread":          func() { c.caller = "thr_example_agent" },
		"a supervised session": func() { c.caller, c.supervised = "", true },
		"no person":            func() { c.supervised, c.personSession = false, func(string) bool { return false } },
	} {
		change()
		for _, path := range []string{"prepare", "confirm", "check/prepare", "check/confirm"} {
			if rec := limitsTestPost(c, path, req, form); rec.Code != http.StatusForbidden {
				t.Fatalf("%s: %s answers %d", name, path, rec.Code)
			}
		}
	}
}

func TestLimitsSetupReadIsForAPersonHere(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", agent: limitsTestClaudeHeadless, control: limitsOn()})
	c, err := newPanelChanges(context.Background(), w.registry, nil, w.now, limitsClock)
	if err != nil {
		t.Fatal(err)
	}
	c.caller, c.supervised, c.lookPath = "", false, func(string) (string, error) { return "", errors.New("not found") }
	get := func(changes *panelChanges, method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		changes.serveLimitsSetupRead(rec, httptest.NewRequest(method, "/"+studioLimitsSetupPath+"?identifiers=1", nil), "example-session")
		return rec
	}
	c.personSession = func(string) bool { return true }
	var doc limitsSetupDoc
	if rec := get(c, http.MethodGet); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil || !doc.Identifiers || len(doc.Loops) != 1 || !doc.Loops[0].Can {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	if rec := get(c, http.MethodPost); rec.Code != http.StatusNotFound {
		t.Fatalf("a write to the read: %d", rec.Code)
	}
	if rec := get(nil, http.MethodGet); rec.Code != http.StatusForbidden {
		t.Fatalf("a read-only Studio: %d", rec.Code)
	}
	c.caller = "thr_example_agent"
	if rec := get(c, http.MethodGet); rec.Code != http.StatusForbidden {
		t.Fatalf("a BB thread: %d", rec.Code)
	}
}

func TestRemoteStudioCannotSetFallbacks(t *testing.T) {
	h := newRemoteHarness(t)
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	h.rs.studio.reader.directory, h.rs.studio.reader.accountsDir = w.registry, filepath.Join(w.root, "accounts")
	h.pairAndSignIn()
	before, _ := os.ReadFile(w.entries[0].ConfigPath)
	if rec := h.do(http.MethodGet, "/"+studioLimitsSetupPath, nil, nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Fatalf("read = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"prepare", "confirm", "check/prepare", "check/confirm"} {
		if rec := h.do(http.MethodPost, "/"+studioLimitsPrefix+path, limitsSetupRequest{Loops: []string{w.key("example-atlas")}, Steps: limitsTestSteps()}, nil); rec.Code < 400 || rec.Code >= 500 {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	if after, _ := os.ReadFile(w.entries[0].ConfigPath); !bytes.Equal(before, after) {
		t.Fatal("a remote request changed a coordinator")
	}
}

func TestLimitsCheckNowReportsEachCoordinator(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	c, err := newPanelChanges(context.Background(), w.registry, nil, w.now, limitsClock)
	if err != nil {
		t.Fatal(err)
	}
	c.caller, c.supervised, c.personSession = "", false, func(string) bool { return true }
	rec := limitsTestPost(c, "check/prepare", map[string]any{"loops": []string{w.key("example-cedar")}}, c.prepareValue("example-session"))
	var check limitsCheck
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &check) != nil || check.Requests != 2 {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	rec = limitsTestPost(c, "check/confirm", limitsConfirmation{check.Confirmation}, "")
	var got struct{ Results []limitsResult }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Results) != 1 || got.Results[0].Outcome != "failed" || !strings.Contains(got.Results[0].Text, "Step 1, Sonnet 5.5 medium:") || !strings.Contains(got.Results[0].Text, "Step 2, Codex GPT-5.3-Codex:") {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	if rec = limitsTestPost(c, "check/confirm", limitsConfirmation{check.Confirmation}, ""); rec.Code != http.StatusConflict {
		t.Fatalf("the same check twice: %d", rec.Code)
	}
}

func TestLimitsReviewNamesProvidersAndSetsOtherLoopsApart(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-task", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-atlas", agent: limitsTestClaudeHeadless, control: limitsOn()})
	if err := state.SaveLoopRole(w.stateDir("example-task"), state.LoopRole{Role: state.RoleTask}, w.now); err != nil {
		t.Fatal(err)
	}
	loops := []string{w.key("example-task"), w.key("example-atlas")}
	for _, req := range []limitsSetupRequest{{Loops: loops, Steps: limitsTestSteps()}, {Loops: loops, UseDefault: true}} {
		p := limitsMustReview(t, w.setup(req, "claude", "codex")).preview()
		if len(p.Steps) != 2 || p.Steps[0].ProviderName != "Claude Code" || p.Steps[0].ModelName != "Sonnet 5.5" || p.Steps[1].ProviderName != "Codex" {
			t.Fatalf("steps = %+v", p.Steps)
		}
		if len(p.Loops) != 2 || p.Loops[0].Other || p.Loops[0].Title != "example-atlas" || !p.Loops[1].Other {
			t.Fatalf("loops = %+v %+v", p.Loops[0], p.Loops[1])
		}
		var out bytes.Buffer
		printLimitsPreview(&out, p, false)
		text := out.String()
		if !strings.Contains(text, "Step 1: Sonnet 5.5 medium on Claude Code\n  Step 2: GPT-5.3-Codex medium on Codex") || strings.Index(text, "Loops that are not coordinators") < strings.Index(text, "example-atlas") || strings.Index(text, "Loops that are not coordinators") > strings.Index(text, "example-task") {
			t.Fatalf("review = %s", text)
		}
	}
}

func TestLimitsSetCommand(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
	w.standInPermission(t, limitsPermissionAuto)
	run := func(input string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := limitsSetCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, append([]string{"--directory", w.registry, "--loop", "example-atlas"}, args...), strings.NewReader(input))
		return code, out.String(), errOut.String()
	}
	step := "claude-code:claude-sonnet-5-5:medium"
	if code, out, _ := run("", "--step", step, "--dry-run"); code != exitOK || !strings.Contains(out, "Before: No fallbacks") || !strings.Contains(out, "Nothing was saved") {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if code, out, _ := run("no\n", "--step", step); code != exitOK || !strings.Contains(out, "Nothing was saved") || w.reload(t, "example-atlas").FallbackSet != nil {
		t.Fatalf("answered no: %d %s", code, out)
	}
	if code, out, errOut := run("yes\n", "--step", step+",switch-at=0.8", "--step", "codex:gpt-5.3-codex:medium,lanes=gpt-5.3-codex-mini/low", "--step", "claude-code:claude-haiku-5-5,off"); code != exitOK || !strings.Contains(out, "Saved.") {
		t.Fatalf("answered yes: %d %s %s", code, out, errOut)
	}
	if list := w.reload(t, "example-atlas").FallbackSet.Candidates; len(list) != 3 || list[0].SwitchAt != 0.8 || list[1].BB.ChildModel != "gpt-5.3-codex-mini" || list[1].BB.PermissionMode != "auto" || !list[2].Disabled {
		t.Fatalf("list = %+v", list)
	}
	for _, args := range [][]string{{}, {"--step", "claude-code"}, {"--step", step, "--json"}, {"--step", step + ",color=red", "--yes"}, {"--loop", "example-missing", "--step", step, "--yes"}} {
		if code, _, errOut := run("", args...); code != exitUsage || errOut == "" {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
	}
}

func (w *limitsTestWorld) standInPermission(t *testing.T, word string) {
	t.Helper()
	prev := limitsReadPermission
	limitsReadPermission = func(string, string) string { return word }
	t.Cleanup(func() { limitsReadPermission = prev })
}

func TestLimitsSetupKeepsThePermissionACoordinatorHasNow(t *testing.T) {
	codex := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex"}
	asked := func(word string) limitsSetupStep { s := codex; s.Permission = word; return s }
	full := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1)
	auto := strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "auto", 1)
	for name, tt := range map[string]struct {
		agent, now string
		step       limitsSetupStep
		want       string
		allows     string
	}{
		"edit files":              {"", limitsPermissionEdit, codex, limitsPermissionEdit, ""},
		"auto":                    {"", limitsPermissionAuto, codex, limitsPermissionAuto, ""},
		"full":                    {"", limitsPermissionFull, codex, limitsPermissionFull, "Full permission for example-one:"},
		"less was asked":          {"", limitsPermissionFull, asked(limitsPermissionEdit), limitsPermissionEdit, ""},
		"full was asked":          {"", limitsPermissionEdit, asked(limitsPermissionFull), limitsPermissionFull, "Full permission, more than now, for example-one:"},
		"auto was asked":          {"", limitsPermissionEdit, asked(limitsPermissionAuto), limitsPermissionAuto, "Auto permission, more than now, for example-one:"},
		"headless edit files":     {limitsTestClaudeHeadless, "", codex, limitsPermissionEdit, ""},
		"headless full":           {full, "", codex, limitsPermissionFull, "Full permission for example-one:"},
		"headless auto into less": {auto, "", codex, limitsPermissionEdit, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLimitsTestWorld(t, limitsTestDefault)
			w.permission = tt.now
			w.add(t, limitsTestLoop{name: "example-one", agent: tt.agent, control: limitsOn()})
			r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{tt.step}}, "claude", "codex"))
			p := r.preview()
			if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
				t.Fatalf("results = %+v, loop %s", got, r.loops[0].Text)
			}
			if got := limitsPermissionWord(w.reload(t, "example-one").FallbackSet.Candidates[0].Agent); got != tt.want {
				t.Fatalf("permission = %q, want %q", got, tt.want)
			}
			said := ""
			for _, a := range p.Allows {
				if a.Code != "new_conversation" {
					said = a.Title
				}
			}
			if said != tt.allows {
				t.Fatalf("allows = %+v, want %q", p.Allows, tt.allows)
			}
		})
	}
	same := limitsSetupStep{Provider: "claude-code", Model: "claude-sonnet-5-5"}
	for name, tt := range map[string]struct {
		now, asked, want string
	}{
		"the one it has":          {limitsPermissionFull, limitsPermissionFull, ""},
		"another one":             {limitsPermissionEdit, limitsPermissionFull, "keeps the permission it has now"},
		"one that cannot be read": {"unreadable", limitsPermissionFull, "keeps the permission it has now"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.permission = tt.now
		w.add(t, limitsTestLoop{name: "example-one", control: limitsOn()})
		step := same
		step.Permission = tt.asked
		c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{step}})).preview().Loops[0]
		if tt.want == "" && c.Change != limitsChanged || tt.want != "" && !strings.Contains(c.Text, tt.want) {
			t.Fatalf("the same conversation with %s: %+v %s", name, c.Change, c.Text)
		}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", control: limitsOn()})
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{codex}})
	s.threadPermission = func(string, string) string { return "" }
	if c := limitsMustReview(t, s).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "could not be read, so choose one") {
		t.Fatalf("a permission that cannot be read: %+v", c.Text)
	}
}

func TestLimitsSetupLetsAnAgentChangeOnlyItsOwnLoopWithoutMorePermission(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-two", agent: limitsTestClaudeHeadless, control: limitsOn()})
	step := limitsSetupStep{Provider: "codex", Model: "gpt-5.3-codex"}
	texts := func(step limitsSetupStep) []string {
		s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-one"), w.key("example-two")}, Steps: []limitsSetupStep{step}}, "codex")
		s.within = w.stateDir("example-one")
		p := limitsMustReview(t, s).preview()
		return []string{p.Loops[0].Change, p.Loops[0].Text, p.Loops[1].Text}
	}
	if got := texts(step); got[0] != limitsChanged || !strings.Contains(got[2], "An agent can change only its own fallbacks") {
		t.Fatalf("its own and another = %q", got)
	}
	step.Permission = limitsPermissionFull
	if got := texts(step); got[0] != limitsRefused || !strings.Contains(got[1], "which only a person can allow") {
		t.Fatalf("more permission = %q", got)
	}
	s := w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{step}})
	s.within = w.stateDir("example-one")
	if _, err := s.review("test"); err == nil || !strings.Contains(err.Error(), "Only a person can change the default list") {
		t.Fatalf("the default list = %v", err)
	}
}

func TestLimitsSetupSaysWhenAStepGetsMorePermissionThanItHad(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwn, control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex", Effort: "medium", Permission: limitsPermissionFull}}
	p := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: steps})).preview()
	if want := "Step 1 gets another permission: full. It was editing files only."; !slices.Equal(p.Loops[0].Changes, []string{want, "Step 1 gives lanes another permission: at most full. It was editing files only.", "Step 1 puts lanes on the step's own model. It was Codex GPT-5.3-Codex-Mini low."}) || !strings.HasPrefix(p.Loops[0].Text, "Had Codex GPT-5.3-Codex medium.") {
		t.Fatalf("text = %q, changes %q", p.Loops[0].Text, p.Loops[0].Changes)
	}
	if len(p.Allows) != 2 || p.Allows[1].Title != "Full permission, more than now, for example-one:" {
		t.Fatalf("allows = %+v", p.Allows)
	}
	s := w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: steps})
	s.within = w.stateDir("example-one")
	if c := limitsMustReview(t, s).preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "more permission, network access or folders than it or the coordinator has now") {
		t.Fatalf("an agent raised a step: %+v %s", c.Change, c.Text)
	}
}

func TestLimitsSetupKeepsAHeadlessStepWithoutAPermissionAsItIs(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	key := w.key("example-cedar")
	doc, err := w.setup(limitsSetupRequest{}, "claude", "codex").read(context.Background(), limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), now: w.now}, false, &limitsModelLists{})
	if err != nil {
		t.Fatal(err)
	}
	steps := []limitsSetupStep{}
	for _, x := range doc.Loops[0].Steps {
		steps = append(steps, x.limitsSetupStep)
	}
	c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{key}, Steps: steps}, "claude", "codex")).preview().Loops[0]
	if c.Change != limitsSame || !strings.Contains(c.Text, "Step 2 keeps its own permission settings.") {
		t.Fatalf("sent back as read: %s %s", c.Change, c.Text)
	}
	steps[1].Permission = limitsPermissionEdit
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{key}, Steps: steps}, "claude", "codex"))
	if results, ok := r.save("test"); !ok || results[0].Outcome != limitsSaved || w.reload(t, "example-cedar").FallbackSet.Candidates[1].Codex.Sandbox != config.CodexWorkspaceWrite {
		t.Fatalf("a chosen permission: %+v", results)
	}
}

const limitsTestGroups = `version: 1
candidates:
  - id: sonnet
    provider: claude-code
    adapter: bb
    group: written-by-hand
    bb: {thread: thr_example_one, model: claude-sonnet-5-5, reasoning: medium, cli: CLI}
  - id: haiku
    provider: claude-code
    adapter: bb
    group: claude-fable-5-2
    bb: {thread: thr_example_one, model: claude-haiku-5-5, reasoning: low, cli: CLI}
`

func TestLimitsSetupKeepsALimitLabelAPersonWroteAndNeverSharesOne(t *testing.T) {
	step := func(model, effort string) limitsSetupStep {
		return limitsSetupStep{Provider: "claude-code", Model: model, Effort: effort, Lanes: &limitsSetupLanes{Keep: true}}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestGroups, control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: []limitsSetupStep{step("claude-fable-5-2", ""), step("claude-haiku-5-5", "high"), step("claude-sonnet-5-5", "low")}}))
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	groups := []string{}
	for _, x := range w.reload(t, "example-one").FallbackSet.Candidates {
		groups = append(groups, x.Group)
	}
	if want := []string{"claude-fable-5-2-2", "claude-fable-5-2", "written-by-hand"}; !slices.Equal(groups, want) {
		t.Fatalf("own list = %v, want %v", groups, want)
	}
	w = newLimitsTestWorld(t, strings.Replace(limitsTestDefault, "group: claude-sonnet", "group: claude-haiku-5-5", 1))
	w.add(t, limitsTestLoop{name: "example-two", routes: "  routes: standard\n", control: limitsOn()})
	r = limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{step("claude-haiku-5-5", "low"), step("claude-sonnet-5-5", "high")}}))
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	list, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
	if err != nil || len(list.Routes) != 2 || list.Routes[0].Group != "claude-haiku-5-5-2" || list.Routes[1].Group != "claude-haiku-5-5" {
		t.Fatalf("default list = %+v, %v", list, err)
	}
}

func TestLimitsSetupDefaultListAlone(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	allows := "  routes: standard\n  routes_allow:\n    - new_conversation\n"
	w.add(t, limitsTestLoop{name: "example-api", routes: allows, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-site", routes: allows, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-own", own: limitsTestOwnSame, control: limitsOn()})
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}}
	req := limitsSetupRequest{Default: true, Steps: steps}
	s := w.setup(req)
	s.threadPermission = func(string, string) string { return limitsPermissionFull }
	r := limitsMustReview(t, s)
	p := r.preview()
	if !p.Can || p.Default.Text != "example-api and example-site follow this list." || len(p.Default.Loops) != 2 || len(p.Loops) != 0 || p.Lead != "Haiku 5.5 low, then Codex GPT-5.3-Codex high" {
		t.Fatalf("preview = %+v, default %+v", p, p.Default)
	}
	if c := p.Default.Loops[0]; c.Change != limitsChanged || c.Before != "Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium" || c.Text != "Had Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium. Step 2 gets editing files only, as the default list had. The coordinator has full now." || len(c.Changes) != 0 {
		t.Fatalf("follower = %+v %q %q", c.Change, c.Before, c.Text)
	}
	if len(p.Allows) != 1 || strings.Contains(strings.Join(p.Notes, " "), "has full now") || !strings.Contains(p.Default.Loops[0].Text, "Step 2 gets editing files only, as the default list had. The coordinator has full now.") || !strings.Contains(p.Default.Loops[1].Text, "Step 2 gets editing files only, as the default list had. The coordinator has full now.") {
		t.Fatalf("allows = %+v, notes %q, text %q", p.Allows, p.Notes, p.Default.Text)
	}
	if got, ok := r.save("test"); !ok || len(got) != 1 || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	if x := w.reload(t, "example-api").FallbackSet.Candidates[1]; x.BB.NewThreadPermission() != limitsPermissionEdit {
		t.Fatalf("permission = %+v", x.BB)
	}
	limitsTestDefaultAllows(t, w, limitsPermissionFull)
	added := limitsSetupStep{Provider: "codex", Model: "gpt-6.3-astra", Effort: "medium"}
	s = w.setup(limitsSetupRequest{Default: true, Steps: append(slices.Clone(steps), added)})
	first := true
	s.threadPermission = func(_, thread string) string {
		return map[bool]string{true: limitsPermissionEdit, false: limitsPermissionFull}[strings.Contains(thread, "api") == first]
	}
	if _, err := s.review("test"); err == nil || !strings.Contains(err.Error(), "have different permissions now") {
		t.Fatalf("two permissions on one list: %v", err)
	}
	unasked := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-own")}, Steps: steps[:1]})).preview()
	if unasked.Default == nil || unasked.Default.Text != "Changes the default list, which example-api and example-site also follow." || len(unasked.Default.Loops) != 2 {
		t.Fatalf("the default list that was not asked for: %+v", unasked.Default)
	}
}

func TestLimitsSetupLeavesAFollowersStepInPlace(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-moved", routes: "  routes: standard\n", control: limitsOn(), state: state.File{ActiveTarget: "claude-medium"}, health: w.passed("claude-medium")})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5"}}}))
	p := r.preview()
	if p.Can || p.Default.Change != limitsRefused || p.Default.Loops[0].Change != limitsRefused || !strings.Contains(p.Default.Loops[0].Text, "It runs Sonnet 5.5 medium now, which the new list leaves out") {
		t.Fatalf("preview = %+v, default %+v", p, p.Default)
	}
	before, _ := os.ReadFile(filepath.Join(w.root, "routes.yaml"))
	r.save("test")
	if after, _ := os.ReadFile(filepath.Join(w.root, "routes.yaml")); !bytes.Equal(before, after) {
		t.Fatal("a refused default list was saved")
	}
}

func TestLimitsSetupGoesBackToTheDefaultList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-own", own: strings.ReplaceAll(limitsTestOwnSame, "example_moved", "example_own"), control: limitsOn(), health: w.passed("sonnet", "haiku")})
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwnSame, control: limitsOn(), state: state.File{ActiveTarget: "sonnet"}, health: w.passed("sonnet")})
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{UseDefault: true, Loops: []string{w.key("example-own"), w.key("example-moved"), w.key("example-follows")}}))
	p := r.preview()
	if p.Loops[0].Change != limitsChanged || p.Loops[0].After != "Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium" || !strings.Contains(p.Loops[0].Text, "It uses the default list from now on") {
		t.Fatalf("own = %+v %q", p.Loops[0].Change, p.Loops[0].Text)
	}
	if p.Loops[1].Change != limitsRefused || !strings.Contains(p.Loops[1].Text, "leaves out") || p.Loops[2].Change != limitsSame || len(p.Allows) != 1 {
		t.Fatalf("others = %+v %+v allows %+v", p.Loops[1].Text, p.Loops[2].Change, p.Allows)
	}
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved || got[1].Outcome != limitsRefused || got[2].Outcome != limitsUnchanged {
		t.Fatalf("results = %+v", got)
	}
	cfg := w.reload(t, "example-own")
	reg, _ := health.Load(w.stateDir("example-own"))
	if !cfg.Loop.FollowsStandard() || len(cfg.FallbackSet.Candidates) != 2 || !cfg.Loop.AllowsNewConversation() || len(reg.Candidates) != 0 {
		t.Fatalf("list = %+v, checks %+v", cfg.FallbackSet, reg.Candidates)
	}
	for _, req := range []limitsSetupRequest{{UseDefault: true, Loops: []string{w.key("example-own")}, Steps: limitsTestSteps()}, {UseDefault: true, Default: true, Loops: []string{w.key("example-own")}}} {
		if _, err := w.setup(req).review("test"); err == nil || !strings.Contains(err.Error(), "not both") {
			t.Fatalf("both ways at once: %v", err)
		}
	}
}

func TestLimitsSetupRead(t *testing.T) {
	prevBB, prevCodex := limitsBBModels, limitsCodexModels
	t.Cleanup(func() { limitsBBModels, limitsCodexModels = prevBB, prevCodex })
	limitsBBModels = func(context.Context, string) ([]bbModel, error) {
		t.Fatal("bb was asked without being installed")
		return nil, nil
	}
	limitsCodexModels = func(context.Context, string) ([]runner.CodexModel, error) {
		return []runner.CodexModel{{Model: "gpt-6.3-astra", Name: "GPT 6.3 Astra", Efforts: []string{"low", "medium", "not-a-level"}}}, nil
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.permission = limitsPermissionFull
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwn, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-watched", agent: limitsTestWatched, control: limitsOn()})
	read := func(identifiers bool) (limitsSetupDoc, map[string]limitsSetupLoop) {
		t.Helper()
		s := w.setup(limitsSetupRequest{}, "claude", "codex")
		doc, err := s.read(context.Background(), limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), now: w.now}, identifiers, &limitsModelLists{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]limitsSetupLoop{}
		for _, l := range doc.Loops {
			out[l.Title] = l
		}
		return doc, out
	}
	doc, loops := read(true)
	if doc.Default.State != "ok" || !doc.Default.Can || len(doc.Default.Steps) != 2 || doc.Default.Steps[1].ProviderName != "Codex" {
		t.Fatalf("default = %+v", doc.Default)
	}
	own := loops["example-moved"]
	if own.List != "own" || !own.Can || own.Permission != limitsPermissionFull || len(own.Steps) != 1 || own.Steps[0].Permission != limitsPermissionEdit || own.Steps[0].Lanes == nil || own.Steps[0].Lanes.Model != "gpt-5.3-codex-mini" || own.Steps[0].ModelName != "GPT-5.3-Codex" {
		t.Fatalf("own list = %+v", own)
	}
	if l := loops["example-follows"]; l.List != "default" || len(l.Steps) != 2 {
		t.Fatalf("follower = %+v", l)
	}
	if l := loops["example-cedar"]; l.List != "none" || !l.Can || l.Permission != limitsPermissionEdit {
		t.Fatalf("headless = %+v", l)
	}
	if l := loops["example-watched"]; l.Can || l.Text != limitsWatchedText+" Change its model in the tool it runs in." {
		t.Fatalf("watched = %+v", l)
	}
	for _, a := range doc.Accounts {
		has := func(id string) bool {
			return slices.ContainsFunc(a.Models, func(m limitsOfferedModel) bool { return m.ID == id })
		}
		if a.Provider == "codex" && (!has("gpt-6.3-astra") || !has("gpt-5.3-codex") || !slices.Equal(a.Models[0].Efforts, []string{"low", "medium"})) || a.Provider == "claude-code" && (!has("claude-opus-5-5") || !has("claude-fable-5-2")) {
			t.Fatalf("models of %s = %+v", a.Provider, a.Models)
		}
	}
	if len(doc.Accounts) != 2 {
		t.Fatalf("accounts = %+v", doc.Accounts)
	}
	doc, loops = read(false)
	if raw, _ := json.Marshal(doc); strings.Contains(string(raw), "thr_") || strings.Contains(string(raw), w.root) || strings.Contains(string(raw), `"account"`) || loops["example-moved"].Permission != "" {
		t.Fatalf("a read without identifiers = %s", raw)
	}
	steps := []limitsSetupStep{}
	for _, x := range own.Steps {
		steps = append(steps, x.limitsSetupStep)
	}
	if c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-moved")}, Steps: steps})).preview().Loops[0]; c.Change != limitsSame {
		t.Fatalf("sending back what was read changes it: %+v %s", c.Change, c.Text)
	}
}

func TestLimitsCheckSaysHowManyRequestsItSends(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-one", own: limitsTestOwn, control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-moved", own: limitsTestOwnSame, control: limitsOn()})
	if got := limitsCheckOf(w.registry, []string{w.key("example-one")}); got.Requests != 1 || got.Text != "Sends 1 small real request to Codex. It uses a little of that account's usage." {
		t.Fatalf("one = %+v", got)
	}
	if got := limitsCheckOf(w.registry, []string{w.key("example-one"), w.key("example-moved")}); got.Requests != 3 || got.Text != "Sends 3 small real requests, one for each step. It uses a little of those accounts' usage." {
		t.Fatalf("three = %+v", got)
	}
}
