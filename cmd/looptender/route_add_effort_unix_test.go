//go:build unix

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

func useEffortCeiling(t *testing.T) func(level string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.EffortCeilingFileName)
	old := config.EffortCeilingPath
	config.EffortCeilingPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { config.EffortCeilingPath = old })
	return func(level string) {
		t.Helper()
		write(t, path, level, 0o600)
	}
}

const (
	mediumCeiling    = `{"version":1,"effort":"medium"}`
	aboveCeilingText = "owner effort ceiling (effort-ceiling.json): the new route runs effort high, above the ceiling medium; lower its effort, or a person raises the ceiling."
	unknownCodexText = `"extreme" is not an effort Looptender knows for a Codex route; choose one of minimal, low, medium, high, xhigh, max, ultra, persistent.`
	unknownClaude    = `"minimal" is not an effort Looptender knows for a Claude Code route; choose one of low, medium, high, xhigh, max.`
	offScaleText     = `owner effort ceiling (effort-ceiling.json): the new route runs effort "ultra", which is not on the scale minimal < low < medium < high < xhigh < max, so it cannot be shown to be at or below the ceiling medium.`
)

func TestRoutesAddLikeCopiesACodexEffortOrRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		flags      []string
		effort     string
		refused    bool
	}{
		{"readable", `[-c, 'model_reasoning_effort="high"']`, nil, "high", false},
		{"no arguments", `[]`, nil, "", false},
		{"beside another flag", `[--search, -c, 'model_reasoning_effort="high"']`, nil, "", true},
		{"a profile", `[--profile, example-private]`, nil, "", true},
		{"an unknown level", `[-c, model_reasoning_effort=example-private]`, nil, "", true},
		{"unreadable but stated", `[--profile, example-private]`, []string{"--effort", "low"}, "low", false},
		{"unreadable but stated as none", `[--profile, example-private]`, []string{"--effort", ""}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoutesFixture(t)
			fallbacks := filepath.Join(r.own.dir, "fallbacks.yaml")
			write(t, fallbacks, fmt.Sprintf("version: 1\ncandidates:\n  - id: example-codex-route\n    adapter: codex\n    provider: codex\n    group: example-codex-pool\n    codex: {workdir: %q, model: example-codex, extra_args: %s}\n", r.own.dir, tc.args), 0o600)
			code, v, errs := r.change(append([]string{"add", "--like", "example-loop:example-codex-route", "--yes"}, tc.flags...)...)
			if tc.refused {
				if code == exitOK || v.Refusal == nil || v.Refusal.Code != "effort_unreadable" || !strings.Contains(v.Refusal.Text, "Looptender cannot read an effort from") || !strings.Contains(v.Refusal.Text, "--effort") || strings.Contains(v.Refusal.Text, "example-private") {
					t.Fatalf("%d %+v %s", code, v, errs)
				}
				if _, err := os.Stat(r.list); !os.IsNotExist(err) {
					t.Fatalf("a refused copy wrote the list: %v", err)
				}
				return
			}
			if code != exitOK || v.Outcome != "changed" || len(v.Routes) != 1 || v.Routes[0].Effort != tc.effort {
				t.Fatalf("%d %+v %+v %s", code, v, v.Refusal, errs)
			}
		})
	}
}

func TestRoutesAddLikeAStandardCodexRouteWithoutAnEffort(t *testing.T) {
	r := newRoutesFixture(t)
	write(t, r.list, "version: 1\nroutes:\n  - {id: example-route, provider: codex, model: example-model, group: example-second, enter: headless}\n", 0o600)
	dir := filepath.Join(r.own.dir, "codex-loop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.FileName)
	write(t, path, fmt.Sprintf("version: 1\nloop:\n  name: codex-loop\n  state_dir: state\n  prompt: Continue the fictional task.\n  adapter: codex\n  provider: codex\n  group: example-first\n  codex: {workdir: %q, model: example-small, extra_args: [--profile, example-private]}\n  routes: standard\n", dir), 0o600)
	if _, err := registry.Add(r.registry, "codex-loop", path, loadFixture(t, path).Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	code, v, errs := r.change("add", "--like", "codex-loop:example-route", "--id", "example-copy", "--group", "example-third", "--yes")
	if code != exitOK || v.Outcome != "changed" || v.Routes[1].Effort != "" {
		t.Fatalf("%d %+v %+v %s", code, v, v.Refusal, errs)
	}
}

func TestRoutesAddChecksTheEffort(t *testing.T) {
	r := newRoutesFixture(t)
	ceiling := useEffortCeiling(t)
	add := func(provider, effort string) routeChangeOut {
		t.Helper()
		_, v, _ := r.change("add", "--id", "example-route", "--provider", provider, "--model", "example-model", "--group", "example-pool", "--enter", "headless", "--effort", effort, "--dry-run")
		return v
	}
	if v := add("codex", "extreme"); v.Refusal == nil || v.Refusal.Code != "effort_refused" || v.Refusal.Text != unknownCodexText {
		t.Fatalf("unknown Codex effort: %+v", v.Refusal)
	}
	if v := add("claude-code", "minimal"); v.Refusal == nil || v.Refusal.Text != unknownClaude {
		t.Fatalf("unknown Claude Code effort: %+v", v.Refusal)
	}
	if v := add("codex", "ultra"); v.Outcome != "preview" {
		t.Fatalf("without a ceiling: %+v", v.Refusal)
	}
	ceiling(mediumCeiling)
	for effort, want := range map[string]string{"high": aboveCeilingText, "ultra": offScaleText} {
		if v := add("codex", effort); v.Refusal == nil || v.Refusal.Text != want {
			t.Fatalf("%s: %+v", effort, v.Refusal)
		}
	}
	for _, effort := range []string{"medium", ""} {
		if v := add("codex", effort); v.Outcome != "preview" {
			t.Fatalf("effort %q: %+v", effort, v.Refusal)
		}
	}
	ceiling("not json")
	if v := add("codex", "low"); v.Refusal == nil || !strings.Contains(v.Refusal.Text, "the file cannot be read, so the new route cannot be shown to be within it") {
		t.Fatalf("unreadable ceiling: %+v", v.Refusal)
	}
	if v := add("codex", ""); v.Outcome != "preview" {
		t.Fatalf("unreadable ceiling, no effort: %+v", v.Refusal)
	}
}

func TestStudioAddsARouteWithAnEffortToALoopsOwnList(t *testing.T) {
	for _, provider := range []string{"codex", "claude-code"} {
		t.Run(provider, func(t *testing.T) {
			ceiling := useEffortCeiling(t)
			w := newPanelAddWorld(t, provider, "explicit_directory", true)
			catalog, err := accounts.Load(w.c.routeCatalog)
			if err != nil {
				t.Fatal(err)
			}
			prepare := func(effort string) panelChangeReply {
				t.Helper()
				body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","effort":%q,"limit":"pool-added","behavior":"headless"}`, w.key, catalog.Handle(w.a.ID), effort)
				reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
				return reply
			}
			confirm := func(form string) *panelResult {
				t.Helper()
				out, _ := w.c.confirmStudioRoute("page", studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false), form)
				if out.Result == nil {
					t.Fatal("confirm gave no result")
				}
				return out.Result
			}
			refused := map[string]string{"extreme": unknownCodexText}
			if provider == "claude-code" {
				refused = map[string]string{"minimal": unknownClaude}
			}
			for effort, want := range refused {
				if reply := prepare(effort); reply.Preview != nil || reply.Result == nil || reply.Result.Text != want+" Nothing was changed." {
					t.Fatalf("%s: %+v", effort, reply.Result)
				}
			}

			before := w.f.files(t)
			reviewed := prepare("high")
			if reviewed.Preview == nil {
				t.Fatalf("prepare: %+v", reviewed.Result)
			}
			lines := strings.Join(studioAddLines(reviewed), "\n")
			if !strings.Contains(lines, "example-added-model (high) on ") || !strings.Contains(lines, "Effort: high.") || strings.Contains(lines, "CLI default") {
				t.Fatalf("the review does not show the effort:\n%s", lines)
			}
			ceiling(mediumCeiling)
			if got := confirm(reviewed.Preview.Form); got.Outcome != "review_again" || w.f.files(t) != before {
				t.Fatalf("confirm after the ceiling was lowered: %+v", got)
			}
			if reply := prepare("high"); reply.Preview != nil || reply.Result == nil || reply.Result.Text != aboveCeilingText+" Nothing was changed." {
				t.Fatalf("above the ceiling: %+v", reply.Result)
			}
			ceiling(`{"version":1}`)

			reviewed = prepare("high")
			if got := confirm(reviewed.Preview.Form); got.Outcome != "done" {
				t.Fatalf("confirm: %+v", got)
			}
			set := loadFixture(t, w.f.cfg).FallbackSet
			added := set.Candidates[len(set.Candidates)-1]
			if added.Effort() != "high" || !added.EffortReadable() {
				t.Fatalf("saved %+v", added)
			}
			if added.Codex != nil && !slices.Equal(added.Codex.ExtraArgs, config.CodexEffortArgs("high")) {
				t.Fatalf("extra_args %q", added.Codex.ExtraArgs)
			}
		})
	}
}

func TestStudioLoopAddConfirmBindsTheReviewedEffort(t *testing.T) {
	w := newPanelAddWorld(t, "codex", "explicit_directory", true)
	catalog, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","effort":"high","limit":"pool-added","behavior":"headless"}`, w.key, catalog.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	before := w.f.files(t)
	w.c.forms[reply.Preview.Form].studioRoutes.route.add.options.effort = "low"
	out, _ := w.c.confirmStudioRoute("page", studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false), reply.Preview.Form)
	if out.Result == nil || out.Result.Outcome != "review_again" || w.f.files(t) != before {
		t.Fatalf("saved another effort than the one reviewed: %+v", out.Result)
	}
}

func TestStudioLoopAddNamesTheModelPolicyThatRefusesAnEffort(t *testing.T) {
	w := newPanelAddWorld(t, "codex", "explicit_directory", true)
	insertPolicy(t, w.f.cfg, "  model_policy:\n    loop:\n      - {provider: codex, model: example-added-model, effort: [low]}\n")
	catalog, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","effort":"high","limit":"pool-added","behavior":"headless"}`, w.key, catalog.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview != nil || reply.Result == nil || !strings.Contains(reply.Result.Text, "the new route would run codex, model example-added-model, effort high, which loop.model_policy.loop does not allow") {
		t.Fatalf("%+v", reply.Result)
	}
}

func TestStudioAddsACodexRouteWithAnEffortToTheStandardList(t *testing.T) {
	ceiling := useEffortCeiling(t)
	fx := setupStudioRoutesFixture(t, true, false, true)
	form := studioRoutesInfoForm(t, fx)
	prepare := func(effort string) panelChangeReply {
		t.Helper()
		_, reply, _ := studioRoutesPost(fx, "prepare", fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","effort":%q,"limit":"grp-codex-added","behavior":"headless"}`, studioRoutesHandle(t, fx, "codex"), effort), form)
		return reply
	}
	if reply := prepare("extreme"); reply.Result == nil || reply.Result.Text != unknownCodexText+" Nothing was changed." {
		t.Fatalf("unknown effort: %+v", reply.Result)
	}
	reviewed := prepare("high")
	if reviewed.Preview == nil || !strings.Contains(strings.Join(studioAddLines(reviewed), "\n"), "Effort: high.") {
		t.Fatalf("review: %+v", reviewed)
	}
	ceiling(mediumCeiling)
	if code, out, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, reviewed.Preview.Form); code != http.StatusOK || out.Result == nil || out.Result.Outcome != "review_again" {
		t.Fatalf("confirm after the ceiling was lowered: %s", raw)
	}
	if reply := prepare("high"); reply.Result == nil || reply.Result.Text != aboveCeilingText+" Nothing was changed." {
		t.Fatalf("above the ceiling: %+v", reply.Result)
	}
	reviewed = prepare("medium")
	if _, out, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, reviewed.Preview.Form); out.Result == nil || out.Result.Outcome != "done" {
		t.Fatalf("confirm: %s", raw)
	}
	list, err := config.LoadRoutes(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if added := list.Routes[len(list.Routes)-1]; added.Provider != "codex" || added.Effort != "medium" {
		t.Fatalf("saved %+v", added)
	}
}

func TestStudioRoutesOfferEffortsByProviderAndModel(t *testing.T) {
	ceiling := useEffortCeiling(t)
	fx := setupStudioRoutesFixture(t, true, false, true)
	asked := make(chan string, 8)
	old := studioRouteAddListModels
	t.Cleanup(func() { studioRouteAddListModels = old })
	studioRouteAddListModels = func(_ context.Context, provider string) ([]bbModel, error) {
		defer func() { asked <- provider }()
		if provider != "codex" {
			return nil, os.ErrNotExist
		}
		var models []bbModel
		err := json.Unmarshal([]byte(`[{"model":"example-codex","displayName":"Example Codex","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"low"},{"reasoningEffort":"example-new"}]},{"model":"example-silent"}]`), &models)
		return models, err
	}
	offered := func(identifiers bool) map[string]studioRouteAddEfforts {
		t.Helper()
		doc, err := fx.w.h.studio.buildRoutes(identifiers)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]studioRouteAddEfforts{}
		for _, e := range doc.AddEfforts {
			out[e.Provider] = e
		}
		return out
	}
	got := offered(false)
	if len(got) != 2 || strings.Join(got["codex"].Efforts, ",") != "minimal,low,medium,high,xhigh,max,ultra,persistent" || strings.Join(got["claude-code"].Efforts, ",") != "low,medium,high,xhigh,max" {
		t.Fatalf("offered %+v", got)
	}
	if len(asked) != 0 {
		t.Fatal("a read without identifiers listed models")
	}
	offered(true)
	waitUntil(t, "the model lists", func() bool { return len(offered(true)["codex"].Models) == 1 })
	model := offered(true)["codex"].Models[0]
	if model.ID != "example-codex" || !model.Default || strings.Join(model.Efforts, ",") != "low,high" {
		t.Fatalf("model %+v", model)
	}
	ceiling(mediumCeiling)
	got = offered(true)
	if strings.Join(got["codex"].Efforts, ",") != "minimal,low,medium" || strings.Join(got["codex"].Models[0].Efforts, ",") != "low" {
		t.Fatalf("under a ceiling %+v", got["codex"])
	}
	ceiling("not json")
	if got = offered(true); len(got["codex"].Efforts) != 0 {
		t.Fatalf("under an unreadable ceiling %+v", got["codex"])
	}
	<-asked
	<-asked
	if len(asked) != 0 {
		t.Fatal("a list was read again within ten minutes")
	}
}
