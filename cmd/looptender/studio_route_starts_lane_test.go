package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testpath"
)

var startsLaneRefusedFolder = testpath.Abs("/private/example/refused-folder")

var startsLaneStandardRoutes = testpath.InText(`version: 1
routes:
  - {id: std-claude, provider: claude-code, model: claude-sonnet-5-5, group: std-a, enter: headless}
  - {id: std-codex, provider: codex, model: example-model, group: std-b, enter: headless}
  - {id: std-thread, provider: claude-code, model: claude-sonnet-5-5, group: std-c, enter: new_conversation}
  - {id: std-off, provider: claude-code, model: claude-sonnet-5-5, group: std-d, enter: headless, disabled: true}
  - {id: std-metered, provider: claude-code, model: claude-sonnet-5-5, group: std-e, enter: headless, billing: metered, account_dir: /private/example/gateway}
  - {id: std-local, provider: claude-code, model: claude-sonnet-5-5, group: std-f, enter: headless, billing: local, account_dir: /private/example/local}
  - {id: shared-name, provider: claude-code, model: claude-sonnet-5-5, group: std-g, enter: headless}
`, "/private/example")

var startsLaneOwnRoutes = testpath.InText(`version: 1
candidates:
  - {id: own-claude, adapter: claude, provider: claude-code, group: own-a, claude: {workdir: %[1]q, model: claude-sonnet-5-5}}
  - {id: own-codex, adapter: codex, provider: codex, group: own-b, codex: {workdir: %[1]q, model: example-model, sandbox: workspace-write}}
  - {id: own-codex-read-only, adapter: codex, provider: codex, group: own-c, codex: {workdir: %[1]q, model: example-model}}
  - {id: own-codex-folder, adapter: codex, provider: codex, group: own-d, codex: {workdir: %[1]q, model: example-model, sandbox: workspace-write, extra_args: [--add-dir, /private/example/refused-folder]}}
  - {id: own-metered, adapter: claude, provider: claude-code, group: own-e, billing: metered, claude: {workdir: %[1]q, model: claude-sonnet-5-5, env: {CLAUDE_CONFIG_DIR: /private/example/gateway}}}
  - {id: own-off, adapter: claude, provider: claude-code, group: own-f, disabled: true, claude: {workdir: %[1]q, model: claude-sonnet-5-5}}
  - {id: shared-name, adapter: claude, provider: claude-code, group: own-g, disabled: true, claude: {workdir: %[1]q, model: claude-sonnet-5-5}}
`, "/private/example")

func newStartsLaneEnv(t *testing.T) (*studioWorkTestEnv, string) {
	t.Helper()
	env, base := newSuccessorAskEnv(t, "claude-opus-5-5", "high")
	env.makeRepository()
	if err := os.WriteFile(env.routesPath, []byte(startsLaneStandardRoutes), 0o600); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(filepath.Dir(env.entry.ConfigPath), "fallbacks.yaml")
	if err := os.WriteFile(own, []byte(fmt.Sprintf(startsLaneOwnRoutes, env.repo)), 0o600); err != nil {
		t.Fatal(err)
	}
	rewriteStudioWorkFile(t, env.entry.ConfigPath, "  progress:\n", fmt.Sprintf("  fallbacks: %q\n  metered: {daily_ceiling_usd: 10, allow: [{route: own-metered, daily_ceiling_usd: 5}]}\n  progress:\n", own))
	if _, err := config.Load(env.entry.ConfigPath); err != nil {
		t.Fatal(err)
	}
	return env, base
}

func (e *studioWorkTestEnv) prepareStartsLane(base, route string) bool {
	e.t.Helper()
	w := e.post(base+"prepare", map[string]any{"route": route, "spawnSuccessor": true}, e.formToken(), e.session)
	if w.Code != http.StatusOK && w.Code != http.StatusBadRequest {
		e.t.Fatalf("prepare %s did not judge the route: %d %s", route, w.Code, w.Body.String())
	}
	return w.Code == http.StatusOK
}

func (e *studioWorkTestEnv) routesDocument() studioRoutes {
	e.t.Helper()
	raw, err := e.handler.studio.routesBody(context.Background(), true)
	if err != nil {
		e.t.Fatal(err)
	}
	studioValidateServed(e.t, "routes", raw)
	var doc studioRoutes
	if err := json.Unmarshal(raw, &doc); err != nil {
		e.t.Fatal(err)
	}
	if len(doc.Loops) != 1 || doc.Loops[0].First == nil {
		e.t.Fatalf("loops: %+v", doc.Loops)
	}
	return doc
}

func startsLaneText(v *bool) string {
	if v == nil {
		return "absent"
	}
	return fmt.Sprint(*v)
}

func TestStudioRoutesStartsLaneAgreesWithCheckpointPrepare(t *testing.T) {
	env, base := newStartsLaneEnv(t)
	doc := env.routesDocument()
	served := map[string]*bool{"loop primary": doc.Loops[0].First.StartsLane}
	for _, row := range doc.Loops[0].Routes {
		served["loop "+row.ID] = row.StartsLane
	}
	for _, row := range doc.Standard.Routes {
		served["standard "+row.ID] = row.StartsLane
	}
	table := []struct{ row, want string }{
		{"loop primary", "true"},
		{"loop own-claude", "true"},
		{"loop own-codex", "false"},
		{"loop own-codex-read-only", "false"},
		{"loop own-codex-folder", "false"},
		{"loop own-metered", "false"},
		{"loop own-off", "false"},
		{"loop shared-name", "absent"},
		{"standard std-claude", "true"},
		{"standard std-codex", "false"},
		{"standard std-thread", "false"},
		{"standard std-off", "false"},
		{"standard std-metered", "false"},
		{"standard std-local", "true"},
		{"standard shared-name", "true"},
	}
	if len(served) != len(table) {
		t.Errorf("%d rows served, %d in the table", len(served), len(table))
	}
	for _, tc := range table {
		t.Run(tc.row, func(t *testing.T) {
			got, ok := served[tc.row]
			if !ok || startsLaneText(got) != tc.want {
				t.Errorf("startsLane %s (row served: %v), want %s", startsLaneText(got), ok, tc.want)
			}
			if tc.want == "absent" {
				return
			}
			_, route, _ := strings.Cut(tc.row, " ")
			if prepared := env.prepareStartsLane(base, route); fmt.Sprint(prepared) != startsLaneText(got) {
				t.Errorf("prepare accepts: %v, startsLane: %s", prepared, startsLaneText(got))
			}
		})
	}
}

func TestStudioRoutesStartsLaneForEachKindOfFirstRoute(t *testing.T) {
	for _, tc := range []struct {
		name, adapter, provider, section string
		want                             bool
	}{
		{"conversation", "bb", "claude-code", "  bb: {thread: thr_example_first, model: claude-sonnet-5-5}\n", false},
		{"codex", "codex", "codex", "  codex: {workdir: %q, model: example-model, sandbox: workspace-write}\n", true},
		{"codex with a refused argument", "codex", "codex", "  codex: {workdir: %q, model: example-model, sandbox: workspace-write, extra_args: [--add-dir, /private/example/refused-folder]}\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, base := newSuccessorAskEnv(t, "claude-opus-5-5", "high")
			section := tc.section
			if strings.Contains(section, "%q") {
				section = fmt.Sprintf(section, env.repo)
			}
			cfg := fmt.Sprintf("version: 1\nloop:\n  name: example-coord\n  state_dir: %q\n  adapter: %s\n  provider: %s\n  group: primary-limit\n%s  prompt: \"Fictional coordinator prompt.\"\n", env.entry.StateDir, tc.adapter, tc.provider, section)
			if err := os.WriteFile(env.entry.ConfigPath, []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(env.entry.ConfigPath); err != nil {
				t.Fatal(err)
			}
			if tc.provider == "codex" {
				env.enableLanes("codex", false)
			}
			first := env.routesDocument().Loops[0].First
			if first.Enter != "first" || startsLaneText(first.StartsLane) != fmt.Sprint(tc.want) {
				t.Errorf("enter %q, startsLane %s, want %v", first.Enter, startsLaneText(first.StartsLane), tc.want)
			}
			if prepared := env.prepareStartsLane(base, "primary"); prepared != tc.want {
				t.Errorf("prepare accepts: %v, want %v", prepared, tc.want)
			}
		})
	}
}

func TestStudioRoutesStartsLaneAbsentWhenTheLoopIsNotTheRegisteredOne(t *testing.T) {
	env, _ := newStartsLaneEnv(t)
	rewriteStudioWorkFile(t, env.entry.ConfigPath, "name: example-coord", "name: example-renamed")
	doc := env.routesDocument()
	for _, row := range append(doc.Loops[0].Routes, *doc.Loops[0].First) {
		if row.StartsLane != nil {
			t.Errorf("%s: startsLane %v for a loop the checkpoint cannot open", row.ID, *row.StartsLane)
		}
	}
	if startsLaneText(doc.Standard.Routes[0].StartsLane) != "true" {
		t.Errorf("standard route: %s", startsLaneText(doc.Standard.Routes[0].StartsLane))
	}
}

func TestRemoteStudioRoutesStartsLaneIsOnlyAnAnswer(t *testing.T) {
	env, _ := newStartsLaneEnv(t)
	local := env.routesDocument()
	h := newRemoteHarness(t)
	h.rs.studio.reader.directory = env.registryDir
	h.rs.studio.reader.accountsDir = env.accountsDir
	h.pairAndSignIn()
	w := h.do(http.MethodGet, "/api/v2/routes?identifiers=1", nil, nil)
	var doc studioRoutes
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil || w.Code != http.StatusOK || len(doc.Loops) != 1 || doc.Loops[0].First == nil {
		t.Fatalf("remote routes: %d %v %s", w.Code, err, w.Body.String())
	}
	if startsLaneText(doc.Loops[0].First.StartsLane) != "true" {
		t.Errorf("first: %s", startsLaneText(doc.Loops[0].First.StartsLane))
	}
	for i, row := range doc.Loops[0].Routes {
		if startsLaneText(row.StartsLane) != startsLaneText(local.Loops[0].Routes[i].StartsLane) {
			t.Errorf("rank %d differs from the local answer", row.Rank)
		}
	}
	for _, detail := range []string{startsLaneRefusedFolder, "add-dir", "extra_args", "workspace-write", testpath.Abs("/private/example"), env.root, "own-codex", "std-claude"} {
		if strings.Contains(w.Body.String(), detail) {
			t.Errorf("remote routes carry %q", detail)
		}
	}
}
