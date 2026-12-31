package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

func limitsTestSharing(t *testing.T, w *limitsTestWorld, second string) string {
	t.Helper()
	list := filepath.Join(w.root, "shared.yaml")
	if err := os.WriteFile(list, []byte(strings.NewReplacer("CLI", w.cli, "WORKDIR", w.project).Replace(limitsTestHeadlessSteps)), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w.root, "also-shared.yaml")
	if err := os.Symlink(list, link); err != nil {
		t.Fatal(err)
	}
	w.add(t, limitsTestLoop{name: "example-one", agent: limitsTestClaudeHeadless, routes: "  fallbacks: " + list + "\n", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-two", agent: second, routes: "  fallbacks: " + list + "\n", control: limitsOn()})
	return list
}

func TestLimitsSetupSavesASharedListOnlyForAllOfThem(t *testing.T) {
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5", Effort: "low"}}
	w := newLimitsTestWorld(t, limitsTestDefault)
	list := limitsTestSharing(t, w, limitsTestClaudeHeadless)
	before, _ := os.ReadFile(list)
	one, both := []string{w.key("example-one")}, []string{w.key("example-one"), w.key("example-two")}
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: one, Steps: steps}, "claude"))
	if c := r.preview().Loops[0]; c.Change != limitsRefused || !strings.Contains(c.Text, "It shares its list with example-two. Choose all of them together") {
		t.Fatalf("one of two = %s %s", c.Change, c.Text)
	}
	r = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: both, Steps: steps}, "claude"))
	held, err := lock.Acquire(w.reload(t, "example-two").Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.save("test")
	_ = held.Release()
	if after, _ := os.ReadFile(list); !ok || got[0].Outcome != limitsRefused || got[1].Outcome != limitsRefused || !bytes.Equal(before, after) {
		t.Fatalf("while one is checked = %+v", got)
	}
	r = limitsMustReview(t, w.setup(limitsSetupRequest{Loops: both, Steps: steps}, "claude"))
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved || got[1].Outcome != limitsSaved {
		t.Fatalf("both = %+v", got)
	}
	for _, name := range w.cfgNames() {
		if got := limitsTestList(w.reload(t, name).FallbackSet.Candidates); got != "Haiku 5.5 low" {
			t.Fatalf("%s = %s", name, got)
		}
	}
	w = newLimitsTestWorld(t, limitsTestDefault)
	limitsTestSharing(t, w, strings.Replace(limitsTestClaudeHeadless, "acceptEdits", "bypassPermissions", 1))
	for _, c := range limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one"), w.key("example-two")}, Steps: steps}, "claude")).loops {
		if c.Change != limitsRefused || !strings.Contains(c.Text, "would not come out the same") {
			t.Fatalf("%s = %s %s", c.Title, c.Change, c.Text)
		}
	}
	limitsWriteJSON(t, filepath.Join(w.stateDir("example-two"), control.FileName), control.File{SupersededBy: "thr_example_successor", UpdatedAt: w.now})
	if c := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: steps}, "claude")).loops[0]; c.Change != limitsChanged {
		t.Fatalf("beside one that is over = %s", c.Text)
	}
}

const limitsTestProfile = limitsTestDefault + `profiles:
  example-order: [claude-medium]
`

func TestLimitsSetupWritesOwnListsBeforeTheDefault(t *testing.T) {
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "high", Permission: limitsPermissionEdit}}
	world := func() (*limitsTestWorld, *limitsReview) {
		w := newLimitsTestWorld(t, limitsTestProfile)
		w.add(t, limitsTestLoop{name: "example-order", routes: "  routes: standard\n  route_profile: example-order\n", control: limitsOn()})
		w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
		return w, limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-order"), w.key("example-follows")}, Steps: steps}, "claude", "codex"))
	}
	routes := func(w *limitsTestWorld) string {
		raw, _ := os.ReadFile(filepath.Join(w.root, "routes.yaml"))
		return string(raw)
	}
	w, r := world()
	if p := r.preview(); p.Loops[1].Change != limitsChanged || p.Loops[1].After != "Sonnet 5.5 low, then Codex GPT-5.3-Codex high" {
		t.Fatalf("preview = %+v", p.Loops[1])
	}
	if got, ok := r.save("test"); !ok || len(got) != 3 || got[0].Title != "Default list" || slices.ContainsFunc(got, func(x limitsResult) bool { return x.Outcome != limitsSaved }) {
		t.Fatalf("results = %+v", got)
	}
	if cfg := w.reload(t, "example-order"); cfg.Loop.FollowsStandard() || limitsTestList(cfg.FallbackSet.Candidates) != "Sonnet 5.5 low, Codex GPT-5.3-Codex high" {
		t.Fatalf("own list = %+v", cfg.FallbackSet)
	}

	w, r = world()
	before := routes(w)
	held, err := lock.Acquire(w.reload(t, "example-order").Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.save("test")
	_ = held.Release()
	if !ok || got[0].Outcome != limitsRefused || !strings.Contains(got[0].Text, "example-order would get these steps too") || got[1].Outcome != limitsRefused || got[2].Outcome != limitsRefused || got[2].Text != "Not saved, because the default list could not be saved." || routes(w) != before {
		t.Fatalf("a follower without its own list = %+v", got)
	}

	w, r = world()
	if err := os.WriteFile(filepath.Join(w.root, "routes.yaml"), []byte(routes(w)+"# edited by hand\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := r.saveDefault(nil); res.Outcome != limitsRefused || !strings.Contains(res.Text, "changed since the review") || !strings.HasSuffix(routes(w), "# edited by hand\n") {
		t.Fatalf("a default list changed since = %+v", res)
	}
}

func TestLimitsSetupStopsWhenTheDefaultCannotBeSaved(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("a folder cannot be closed to root")
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-none", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n", control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-none"), w.key("example-follows")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5"}}}, "claude", "codex"))
	if err := os.Chmod(w.root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(w.root, 0o700) })
	got, ok := r.save("test")
	_ = os.Chmod(w.root, 0o700)
	if !ok || got[0].Outcome != limitsRefused || got[1].Outcome != limitsSaved || got[2].Outcome != limitsRefused {
		t.Fatalf("results = %+v", got)
	}
	if limitsTestList(w.reload(t, "example-none").FallbackSet.Candidates) != "Haiku 5.5" || w.reload(t, "example-follows").Loop.AllowsNewConversation() {
		t.Fatal("the own list was not kept, or the follower was changed")
	}
}

func TestLimitsSetupLooksAgainUnderTheLock(t *testing.T) {
	world := func() (*limitsTestWorld, *limitsReview) {
		w := newLimitsTestWorld(t, limitsTestDefault)
		w.add(t, limitsTestLoop{name: "example-one", control: limitsOn()})
		return w, limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-one")}, Steps: limitsTestSteps()[:1]}, "claude", "codex"))
	}
	w, r := world()
	raw, _ := os.ReadFile(w.entries[0].ConfigPath)
	if err := os.WriteFile(w.entries[0].ConfigPath, append(raw, "# edited by hand\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := r.setup.saveTogether(r.loops, false); got[0].Outcome != limitsRefused || !strings.Contains(got[0].Text, "changed since the review") || w.reload(t, "example-one").FallbackSet != nil {
		t.Fatalf("a changed file = %+v", got)
	}
	w, r = world()
	w.entries[0].Loop = "example-renamed"
	limitsWriteJSON(t, filepath.Join(w.registry, registry.FileName), registry.File{SchemaVersion: 1, Entries: w.entries})
	if got := r.setup.saveTogether(r.loops, false); got[0].Outcome != limitsRefused || !strings.Contains(got[0].Text, "registration changed") {
		t.Fatalf("a changed registration = %+v", got)
	}
}

func TestLimitsSetupDefaultListKeepsHowAStepStarts(t *testing.T) {
	const both = limitsTestDefault + `  - id: codex-headless
    provider: codex
    model: gpt-5.3-codex
    effort: medium
    group: codex-a
    enter: headless
`
	w := newLimitsTestWorld(t, both)
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, routes: "  routes: standard\n", control: limitsOn()})
	s := w.setup(limitsSetupRequest{})
	doc, err := s.read(context.Background(), limitsPlanOptions{directory: w.registry, accountsDir: filepath.Join(w.root, "accounts"), now: w.now}, true, &limitsModelLists{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := func(steps []limitsShownStep) []string {
		out := []string{}
		for _, x := range steps {
			out = append(out, x.Kind)
		}
		return out
	}
	if got := kinds(doc.Default.Steps); !slices.Equal(got, []string{limitsKindSame, limitsKindNew, limitsKindHeadless}) {
		t.Fatalf("default = %q", got)
	}
	for _, l := range doc.Loops {
		if want := map[string][]string{"example-follows": {limitsKindSame, limitsKindNew}, "example-cedar": {limitsKindHeadless}}[l.Title]; !slices.Equal(kinds(l.Steps), want) {
			t.Fatalf("%s = %q", l.Title, kinds(l.Steps))
		}
	}
	steps := []limitsSetupStep{}
	for _, x := range doc.Default.Steps {
		steps = append(steps, x.limitsSetupStep)
	}
	steps[2].Effort = "high"
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Loops: []string{w.key("example-follows"), w.key("example-cedar")}, Steps: steps}, "claude", "codex"))
	if p := r.preview(); p.Loops[0].Change != limitsSame || p.Loops[1].Change != limitsChanged || len(p.Default.Changes) != 0 {
		t.Fatalf("preview = %s %q / %s %q, default %+v", p.Loops[0].Change, p.Loops[0].Text, p.Loops[1].Change, p.Loops[1].Text, p.Default)
	}
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	list, err := config.LoadRoutes(filepath.Join(w.root, "routes.yaml"))
	if err != nil || len(list.Routes) != 3 || list.Routes[2].Enter != config.EnterHeadless || list.Routes[2].Effort != "high" || list.Routes[1].Effort != "medium" || list.Routes[1].PermissionMode != "accept-edits" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if !w.reload(t, "example-cedar").Loop.FollowsStandard() {
		t.Fatal("a follower got its own list")
	}
	steps[2].Kind = ""
	if _, err := w.setup(limitsSetupRequest{Default: true, Steps: steps[2:]}).review("test"); err == nil || !strings.Contains(err.Error(), "in the default list more than once") {
		t.Fatalf("which one is meant: %v", err)
	}
	w = newLimitsTestWorld(t, strings.Replace(limitsTestDefault, "    enter: new_conversation\n    permission_mode: accept-edits\n", "    enter: headless\n", 1))
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	w.permission = limitsPermissionFull
	r = limitsMustReview(t, w.setup(limitsSetupRequest{Default: true, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "medium"}, {Provider: "codex", Model: "gpt-5.3-codex", Effort: "high"}}}, "claude", "codex"))
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved {
		t.Fatalf("results = %+v", got)
	}
	if list, err = config.LoadRoutes(filepath.Join(w.root, "routes.yaml")); err != nil || len(list.Routes) != 2 || list.Routes[1].Enter != config.EnterHeadless || list.Routes[1].Effort != "high" {
		t.Fatalf("an effort alone = %+v, %v", list, err)
	}
}

func TestLimitsSetupFollowerThatSavesTheSameStepsGetsItsOwnList(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-follows", routes: "  routes: standard\n  routes_allow:\n    - new_conversation\n", control: limitsOn()})
	r := limitsMustReview(t, w.setup(limitsSetupRequest{Loops: []string{w.key("example-follows")}, Steps: limitsTestSteps()}, "claude", "codex"))
	if c := r.preview().Loops[0]; c.Change != limitsChanged || !strings.Contains(c.Text, "It gets a list of its own, so changes to the default list no longer reach it.") {
		t.Fatalf("loop = %s %s", c.Change, c.Text)
	}
	if got, ok := r.save("test"); !ok || got[0].Outcome != limitsSaved || w.reload(t, "example-follows").Loop.FollowsStandard() {
		t.Fatalf("results = %+v", got)
	}
}

func TestLimitsSetupLeavesAloneWhatItCannotChange(t *testing.T) {
	steps := []limitsSetupStep{{Provider: "claude-code", Model: "claude-haiku-5-5"}}
	other := strings.Replace(limitsTestOwnSame, "thr_example_moved, model: claude-haiku", "thr_example_elsewhere, model: claude-haiku", 1)
	paid := strings.Replace(limitsTestHeadlessSteps, "    group: claude-sonnet\n    claude: {", "    group: claude-sonnet\n    billing: metered\n    claude: {env: {CLAUDE_CONFIG_DIR: ACCOUNT_DIR}, ", 1)
	allowed := "  metered: {daily_ceiling_usd: 10, allow: [{route: claude-medium, daily_ceiling_usd: 5}]}\n"
	for name, tt := range map[string]struct {
		loop limitsTestLoop
		want string
	}{
		"carried on elsewhere": {limitsTestLoop{control: control.File{Enabled: true, SupersededBy: "thr_example_successor"}}, "another coordinator carries on its work"},
		"being moved":          {limitsTestLoop{control: control.File{Enabled: true, PendingTransfer: &control.PendingBBTransfer{}}}, "is being moved"},
		"another conversation": {limitsTestLoop{own: other, control: limitsOn()}, "a step in another conversation"},
		"paid by use":          {limitsTestLoop{agent: limitsTestClaudeHeadless, own: paid, extra: allowed, control: limitsOn()}, "a step that is paid by use"},
		"model rules":          {limitsTestLoop{extra: "  model_policy: {label: example, loop: [{provider: claude-code, model: claude-opus-5-5}]}\n", control: limitsOn()}, "allow only certain models"},
	} {
		w := newLimitsTestWorld(t, limitsTestDefault)
		tt.loop.name = "example-moved"
		w.add(t, tt.loop)
		if c := limitsTestOne(t, w, "example-moved", steps...); c.Change != limitsRefused || !strings.Contains(c.Text, tt.want) {
			t.Errorf("%s: %s %q", name, c.Change, c.Text)
		}
	}
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-paid", agent: limitsTestClaudeHeadless, own: paid, extra: allowed, control: limitsOn()})
	if got := limitsCheckOf(w.registry, []string{w.key("example-paid")}); got.Requests != 1 {
		t.Fatalf("a check of a paid step = %+v", got)
	}
	w = newLimitsTestWorld(t, limitsTestDefault+"  - id: claude-paid\n    provider: claude-code\n    model: claude-haiku-5-5\n    group: paid\n    enter: headless\n    billing: metered\n    account_dir: ACCOUNT_DIR\n")
	if _, err := w.setup(limitsSetupRequest{Default: true, Steps: steps}).review("test"); err == nil || !strings.Contains(err.Error(), "a step that is paid by use") {
		t.Fatalf("the default list with a paid step: %v", err)
	}
}

func TestLimitsStudioRefusesAnotherSessionALateOneAndAChangedCheck(t *testing.T) {
	w := newLimitsTestWorld(t, limitsTestDefault)
	w.add(t, limitsTestLoop{name: "example-cedar", agent: limitsTestClaudeHeadless, own: limitsTestHeadlessSteps, control: limitsOn()})
	now := w.now
	c, err := newPanelChanges(context.Background(), w.registry, nil, w.now, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	c.caller, c.supervised, c.personSession = "", false, func(string) bool { return true }
	form := c.prepareValue("example-session")
	req := limitsSetupRequest{Loops: []string{w.key("example-cedar")}, Steps: []limitsSetupStep{{Provider: "claude-code", Model: "claude-sonnet-5-5", Effort: "low"}}}
	prepare := func(path string, body any) string {
		t.Helper()
		var out struct{ Confirmation string }
		rec := limitsTestPost(c, path, body, form)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Confirmation == "" {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return out.Confirmation
	}
	refused := func(name, path, confirmation, code string) {
		t.Helper()
		rec := limitsTestPost(c, path, limitsConfirmation{confirmation}, "")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	mine := prepare("prepare", req)
	f := c.forms[mine]
	f.session = "example-other-session"
	c.forms[mine] = f
	refused("another session", "confirm", mine, "expired")
	late := prepare("prepare", req)
	now = now.Add(panelHoldFormTTL + time.Second)
	refused("too late", "confirm", late, "expired")
	check := prepare("check/prepare", map[string]any{"loops": req.Loops})
	list := filepath.Join(w.root, "example-cedar-fallbacks.yaml")
	raw, _ := os.ReadFile(list)
	if err := os.WriteFile(list, bytes.Replace(raw, []byte("effort: medium"), []byte("effort: high"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("changed steps", "check/confirm", check, "changed")
	if rec := limitsTestPost(c, "prepare", map[string]any{"loops": req.Loops, "steps": []any{map[string]any{"provider": "codex", "model": "gpt-5.3-codex", "lanes": map[string]any{"permission": "full"}}}}, form); rec.Code != http.StatusBadRequest {
		t.Fatalf("a permission for lanes: %d", rec.Code)
	}
}
