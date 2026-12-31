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
	if want := "Claude Code Sonnet 5.5 medium, then Codex GPT-5.3-Codex medium"; p.Lead != want || p.Loops[0].Before != "No fallbacks" || !p.Can {
		t.Fatalf("preview = %+v, loop %+v", p, p.Loops[0])
	}
	if len(p.Allows) != 1 || p.Allows[0].Code != "new_conversation" || p.Allows[0].Title != p.Loops[0].Title {
		t.Fatalf("allows = %+v", p.Allows)
	}
	results, ok := r.save("test")
	if !ok || len(results) != 2 || results[0].Outcome != limitsSaved || results[1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", results)
	}
	list := w.reload(t, "example-atlas").FallbackSet.Candidates
	if len(list) != 2 || !list[0].SwitchesInPlace() || list[0].BB.ChildModel != "claude-sonnet-5-5" || list[0].BB.ChildReasoning != "medium" || !list[1].BB.NewThread || list[1].BB.PermissionMode != "accept-edits" || list[0].Group == list[1].Group || list[0].Group == "claude-opus" {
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
	if p.Loops[0].Change != limitsChanged || p.Loops[1].Change != limitsRefused || p.Loops[1].Text != limitsWatchedText {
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
	if want := "Already on Opus 5.5, so next is Codex GPT-5.3-Codex medium."; c.Change != limitsChanged || !strings.Contains(c.Text, want) || !strings.HasPrefix(c.After, "Claude Code Opus 5.5 medium, then") {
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
	if list = save(many...); len(list) != 5 || list[4].BB.ChildModel != "example-small" {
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
		"headless without a permission": {limitsTestLoop{agent: limitsTestClaudeHeadless}, []limitsSetupStep{{Provider: "codex", Model: "gpt-5.3-codex"}}, []string{"codex"}, "", "Choose one for it"},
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
	if !slices.ContainsFunc(p.Notes, func(n string) bool { return strings.Contains(n, "lanes stay on their own model") }) || !slices.ContainsFunc(p.Notes, func(n string) bool { return strings.Contains(n, "It is not known whether Sonnet 5.5") }) {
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
	if p.Default == nil || p.Default.Change != limitsChanged || len(p.Default.Followers) != 2 {
		t.Fatalf("default = %+v", p.Default)
	}
	results, ok := r.save("test")
	if !ok || len(results) != 2 || results[0].Outcome != limitsSaved || results[1].Outcome != limitsSaved {
		t.Fatalf("results = %+v", results)
	}
	for _, name := range w.cfgNames() {
		cfg := w.reload(t, name)
		if !cfg.Loop.FollowsStandard() || cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 2 || cfg.FallbackSet.Candidates[0].BB.ChildModel != "claude-haiku-5-5" {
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

func TestLimitsSetCommand(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-atlas", control: limitsOn()})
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
	if code, out, errOut := run("yes\n", "--step", step+",lanes=claude-haiku-5-5/low", "--step", "claude-code:claude-haiku-5-5,off"); code != exitOK || !strings.Contains(out, "Saved.") {
		t.Fatalf("answered yes: %d %s %s", code, out, errOut)
	}
	if list := w.reload(t, "example-atlas").FallbackSet.Candidates; len(list) != 2 || list[0].BB.ChildModel != "claude-haiku-5-5" || !list[1].Disabled {
		t.Fatalf("list = %+v", list)
	}
	for _, args := range [][]string{{}, {"--step", "claude-code"}, {"--step", step, "--json"}, {"--step", step + ",color=red", "--yes"}, {"--loop", "example-missing", "--step", step, "--yes"}} {
		if code, _, errOut := run("", args...); code != exitUsage || errOut == "" {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
	}
}
