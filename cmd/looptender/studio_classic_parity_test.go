package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type studioClassicParityFixture struct {
	w                studioWorld
	root             string
	home             string
	regDir           string
	acctDir          string
	routesPath       string
	claudeID         string
	codexID          string
	meteredID        string
	claudeHandle     string
	codexHandle      string
	meteredHandle    string
	bbOwnKey         string
	bbOwnCfg         string
	bbOwnFB          string
	headlessStdKey   string
	headlessStdCfg   string
	headlessOwnKey   string
	headlessOwnCfg   string
	headlessOwnFB    string
	headlessCodexKey string
	headlessCodexCfg string
	headlessCodexFB  string
	repoValidPath    string
	repoOwnPath      string
	repoCodexPath    string
	now              time.Time
}

func setupStudioClassicParityFixture(t *testing.T) studioClassicParityFixture {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	actualHome, err := os.UserHomeDir()
	if err != nil || actualHome == "" {
		actualHome = home
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	routesPath := filepath.Join(base, "routes.yaml")
	t.Setenv(envvar.RoutesFile.Name(), routesPath)
	t.Setenv(envvar.RoutesFile.Legacy(), "")

	timingPath := filepath.Join(base, config.TimingSwitchFileName)
	oldTimingPath := config.TimingSwitchPath
	config.TimingSwitchPath = func() (string, error) { return timingPath, nil }
	t.Cleanup(func() { config.TimingSwitchPath = oldTimingPath })

	repoValidPath := filepath.Join(actualHome, "work", "example-rehearsal")
	repoOwnPath := filepath.Join(actualHome, "work", "example-own")
	repoCodexPath := filepath.Join(actualHome, "work", "example-codex")
	for _, d := range []string{repoValidPath, repoOwnPath, repoCodexPath} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeCLI := filepath.Join(binDir, "claude")
	codexCLI := filepath.Join(binDir, "codex")
	for _, p := range []string{claudeCLI, codexCLI} {
		if err := os.WriteFile(p, []byte("fictional stand-in\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	acctDir := filepath.Join(base, "accounts")
	acctClaudeDir := filepath.Join(base, "acct-claude")
	acctCodexDir := filepath.Join(base, "acct-codex")
	acctMeteredDir := filepath.Join(base, "acct-metered")
	for _, d := range []string{acctDir, acctClaudeDir, acctCodexDir, acctMeteredDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	var claudeEntry, codexEntry, meteredEntry accounts.Entry
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		claudeEntry = accounts.NewEntry(*f, accounts.Entry{
			Label:     "Claude Alpha",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: acctClaudeDir,
			CLI:       claudeCLI,
			Workdir:   repoOwnPath,
		}, "", now, os.Environ())
		codexEntry = accounts.NewEntry(*f, accounts.Entry{
			Label:     "Codex Beta",
			Provider:  "codex",
			Mode:      "explicit_directory",
			Directory: acctCodexDir,
			CLI:       codexCLI,
			Workdir:   repoOwnPath,
		}, "", now, os.Environ())
		meteredEntry = accounts.NewEntry(*f, accounts.Entry{
			Label:     "Claude Metered",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: acctMeteredDir,
			CLI:       claudeCLI,
			Workdir:   repoOwnPath,
		}, "", now, os.Environ())
		meteredEntry.Billing = "metered"
		meteredEntry.KeySource = accounts.KeySourceToolStore
		f.Entries = append(f.Entries, claudeEntry, codexEntry, meteredEntry)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	catalog, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}

	routesYAML := fmt.Sprintf(`version: 1
redundancy:
  min_healthy: 1
  span: provider
routes:
  - id: std-claude-alpha
    provider: claude-code
    model: claude-sonnet-4-5
    effort: medium
    group: grp-claude-alpha
    account: %s
    enter: headless
    account_dir: %q
    switch_at: 0.85
  - id: std-codex-beta
    provider: codex
    model: gpt-5-codex
    group: grp-codex-beta
    account: %s
    enter: headless
    account_dir: %q
    switch_at: 0.90
`, claudeEntry.ID, acctClaudeDir, codexEntry.ID, acctCodexDir)
	if err := os.WriteFile(routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadRoutes(routesPath); err != nil {
		t.Fatalf("fixture routes.yaml invalid: %v", err)
	}

	regDir := filepath.Join(base, "registry")
	if err := os.MkdirAll(regDir, 0o700); err != nil {
		t.Fatal(err)
	}

	mkLoop := func(name, cfgYAML, fbYAML string, sends int64) (string, string, string, *config.Config) {
		dir := filepath.Join(base, "loop-"+name)
		stateDir := filepath.Join(dir, "state")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(dir, config.FileName)
		fbPath := ""
		if fbYAML != "" {
			fbPath = filepath.Join(dir, "fallbacks.yaml")
			if err := os.WriteFile(fbPath, []byte(fbYAML), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			t.Fatalf("fixture %s invalid: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, state.SendsName), []byte(fmt.Sprintf(`{"version":1,"used":%d}`, sends)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if err := state.Save(stateDir, state.File{LastCheck: &state.Check{At: now.Add(-2 * time.Minute), Target: "primary", ObservedState: "working", Action: "none", Outcome: "ok", Reason: "Running checks."}}); err != nil {
			t.Fatal(err)
		}
		canonState, err := canonicalFuturePath(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := registry.Add(regDir, name, cfgPath, canonState)
		if err != nil {
			t.Fatal(err)
		}
		return dockKey(entry.ID), cfgPath, fbPath, cfg
	}

	bbOwnKey, bbOwnCfg, bbOwnFB, _ := mkLoop("example-bb-own", fmt.Sprintf(`version: 1
loop:
  name: example-bb-own
  state_dir: state
  fallbacks: fallbacks.yaml
  provider: claude-code
  group: grp-bb-own
  adapter: bb
  bb:
    thread: thr_example_bb_own
    model: claude-sonnet-4-5
  limits:
    max_sends: 60
  prompt: "Continue the fictional BB loop."
`), `version: 1
candidates:
  - id: bb-standby
    adapter: bb
    provider: codex
    group: grp-bb-standby
    bb:
      thread: thr_example_bb_own
      model: gpt-5-codex
`, 15)

	headlessStdKey, headlessStdCfg, _, stdCfg := mkLoop("example-headless-std", fmt.Sprintf(`version: 1
loop:
  name: example-headless-std
  state_dir: state
  routes: standard
  provider: claude-code
  group: grp-claude-alpha
  adapter: claude
  claude:
    cli: %q
    workdir: %q
    model: claude-sonnet-4-5
  pr_backlog:
    repo: example-org/example-rehearsal
    max_open: 4
  limits:
    max_sends: 100
  prompt: "Continue the fictional standard loop."
`, claudeCLI, repoValidPath), "", 25)

	headlessOwnKey, headlessOwnCfg, headlessOwnFB, _ := mkLoop("example-headless-own", fmt.Sprintf(`version: 1
loop:
  name: example-headless-own
  state_dir: state
  fallbacks: fallbacks.yaml
  provider: claude-code
  group: grp-own-primary
  adapter: claude
  claude:
    cli: %q
    workdir: %q
    model: claude-sonnet-4-5
  limits:
    max_sends: 50
  prompt: "Continue the fictional own-list Claude loop."
`, claudeCLI, repoOwnPath), fmt.Sprintf(`version: 1
probe:
  scheduled_disabled: true
candidates:
  - id: own-claude-standby
    adapter: claude
    provider: claude-code
    group: grp-own-standby
    account: %s
    claude:
      cli: %q
      workdir: %q
      env:
        CLAUDE_CONFIG_DIR: %q
      model: claude-haiku-4-5
`, claudeEntry.ID, claudeCLI, repoOwnPath, acctClaudeDir), 10)

	headlessCodexKey, headlessCodexCfg, headlessCodexFB, _ := mkLoop("example-headless-codex-own", fmt.Sprintf(`version: 1
loop:
  name: example-headless-codex-own
  state_dir: state
  fallbacks: fallbacks.yaml
  provider: codex
  group: grp-codex-primary
  adapter: codex
  codex:
    cli: %q
    workdir: %q
    model: gpt-5-codex
  limits:
    max_sends: 40
  prompt: "Continue the fictional own-list Codex loop."
`, codexCLI, repoOwnPath), fmt.Sprintf(`version: 1
probe:
  scheduled_disabled: true
candidates:
  - id: own-codex-standby
    adapter: codex
    provider: codex
    group: grp-codex-standby
    account: %s
    codex:
      cli: %q
      workdir: %q
      env:
        CODEX_HOME: %q
      model: gpt-5-codex
`, codexEntry.ID, codexCLI, repoOwnPath, acctCodexDir), 5)

	for _, name := range []string{"tick.lock", "control.lock"} {
		if err := os.WriteFile(filepath.Join(stdCfg.Loop.StateDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := deliveryMutate(deliveryEnv(), stdCfg, "track", "example-org/example-rehearsal", 42, 0, nil, func() time.Time { return now }, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if _, err := deliveryMutate(deliveryEnv(), stdCfg, "capture", "", 0, 1, deliveryQuery(t, &calls), func() time.Time { return now }, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}

	w, d := newStudioWorld(t, "")
	personSession, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	w.session = personSession
	d.directory = regDir
	d.accountsDir = acctDir
	d.now = func() time.Time { return now }
	w.h.studio.reader = d
	w.h.changes.registry = regDir
	w.h.changes.routeCatalog = acctDir
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.now = func() time.Time { return now }
	w.h.changes.personSession = w.h.state.personSession

	return studioClassicParityFixture{
		w:                w,
		root:             base,
		home:             actualHome,
		regDir:           regDir,
		acctDir:          acctDir,
		routesPath:       routesPath,
		claudeID:         claudeEntry.ID,
		codexID:          codexEntry.ID,
		meteredID:        meteredEntry.ID,
		claudeHandle:     catalog.Handle(claudeEntry.ID),
		codexHandle:      catalog.Handle(codexEntry.ID),
		meteredHandle:    catalog.Handle(meteredEntry.ID),
		bbOwnKey:         bbOwnKey,
		bbOwnCfg:         bbOwnCfg,
		bbOwnFB:          bbOwnFB,
		headlessStdKey:   headlessStdKey,
		headlessStdCfg:   headlessStdCfg,
		headlessOwnKey:   headlessOwnKey,
		headlessOwnCfg:   headlessOwnCfg,
		headlessOwnFB:    headlessOwnFB,
		headlessCodexKey: headlessCodexKey,
		headlessCodexCfg: headlessCodexCfg,
		headlessCodexFB:  headlessCodexFB,
		repoValidPath:    repoValidPath,
		repoOwnPath:      repoOwnPath,
		repoCodexPath:    repoCodexPath,
		now:              now,
	}
}

func parityFormValue(t *testing.T, fx studioClassicParityFixture) string {
	t.Helper()
	rec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Form == "" {
		t.Fatalf("studio info: %d %s", rec.Code, rec.Body.String())
	}
	return info.Form
}

func parityClassicRoutesPost(fx studioClassicParityFixture, step, body, form string) (int, panelRouteReply, string) {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/", strings.NewReader(body))
	r.Header.Set(panelFormHeader, form)
	rec := httptest.NewRecorder()
	fx.w.h.changes.serveRoutes(rec, r, panelRoutesPrefix+step, fx.w.session)
	var reply panelRouteReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply, rec.Body.String()
}

func parityStudioRoutesPost(fx studioClassicParityFixture, step, body, form string) (int, panelChangeReply, string) {
	rec := fx.w.request(http.MethodPost, studioRoutesPrefix+step, body, func(r *http.Request) {
		r.Header.Set(panelFormHeader, form)
	})
	var reply panelChangeReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply, rec.Body.String()
}

func parityClassicRefused(code int, reply panelRouteReply) bool {
	if code == http.StatusBadRequest {
		return true
	}
	return code == http.StatusOK && reply.Outcome == "refused" && reply.Form == ""
}

func parityStudioRefused(code int, reply panelChangeReply) bool {
	if code == http.StatusBadRequest {
		return true
	}
	return code == http.StatusOK && reply.Preview == nil && reply.Result != nil && reply.Result.Outcome == "refused"
}

func TestStudioClassicParityS3StandardRouteAdd(t *testing.T) {
	t.Run("shared_invalid_inputs_refused_on_both_surfaces", func(t *testing.T) {
		fx := setupStudioClassicParityFixture(t)
		form := parityFormValue(t, fx)
		before := mustRead(t, fx.routesPath)

		cases := []struct {
			name          string
			classicBody   string
			studioBody    string
			wantStudio400 bool
		}{
			{
				name:        "leading_hyphen_model",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"-bad-model","limit":"grp-x","behavior":"headless"}`, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"-bad-model","limit":"grp-x","behavior":"headless"}`, fx.claudeHandle),
			},
			{
				name:          "model_over_128_bytes",
				classicBody:   fmt.Sprintf(`{"op":"add","account":%q,"model":%q,"limit":"grp-x","behavior":"headless"}`, fx.claudeID, strings.Repeat("m", 129)),
				studioBody:    fmt.Sprintf(`{"action":"add","account":%q,"model":%q,"limit":"grp-x","behavior":"headless"}`, fx.claudeHandle, strings.Repeat("m", 129)),
				wantStudio400: true,
			},
			{
				name:        "space_in_model",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"example model","limit":"grp-x","behavior":"headless"}`, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"example model","limit":"grp-x","behavior":"headless"}`, fx.claudeHandle),
			},
			{
				name:        "unknown_effort_on_codex",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"gpt-5-codex","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.codexID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"gpt-5-codex","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.codexHandle),
			},
			{
				name:        "new_conversation_on_headless",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","newConversation":true}`, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","newConversation":true}`, fx.claudeHandle),
			},
			{
				name:          "negative_at",
				classicBody:   fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","at":-1}`, fx.claudeID),
				studioBody:    fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","at":-1}`, fx.claudeHandle),
				wantStudio400: true,
			},
			{
				name:        "out_of_range_high_at",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","at":99}`, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless","at":99}`, fx.claudeHandle),
			},
			{
				name:        "metered_account",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless"}`, fx.meteredID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"headless"}`, fx.meteredHandle),
			},
			{
				name:        "non_headless_behavior",
				classicBody: fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"same_conversation"}`, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-sonnet-4-5","limit":"grp-x","behavior":"same_conversation"}`, fx.claudeHandle),
			},
		}

		for _, tc := range cases {
			cCode, cReply, cRaw := parityClassicRoutesPost(fx, "prepare", tc.classicBody, form)
			if !parityClassicRefused(cCode, cReply) {
				t.Errorf("%s: classic expected refusal, got %d %s", tc.name, cCode, cRaw)
			}
			sCode, sReply, sRaw := parityStudioRoutesPost(fx, "prepare", tc.studioBody, form)
			if !parityStudioRefused(sCode, sReply) {
				t.Errorf("%s: studio expected refusal, got %d %s", tc.name, sCode, sRaw)
			}
			if tc.wantStudio400 && sCode != http.StatusBadRequest {
				t.Errorf("%s: studio expected 400 decode refusal, got %d %s", tc.name, sCode, sRaw)
			}
		}

		if !bytes.Equal(before, mustRead(t, fx.routesPath)) {
			t.Fatal("refused standard route adds mutated routes.yaml")
		}
	})

	t.Run("slash_in_model_survives_review_and_confirmation", func(t *testing.T) {
		fxClassic := setupStudioClassicParityFixture(t)
		cForm := parityFormValue(t, fxClassic)
		cCode, cPrep, cRaw := parityClassicRoutesPost(fxClassic, "prepare",
			fmt.Sprintf(`{"op":"add","account":%q,"model":"example-org/example-model","limit":"grp-slash","behavior":"headless"}`, fxClassic.claudeID), cForm)
		if cCode != http.StatusOK || cPrep.Outcome != "preview" || cPrep.Form == "" {
			t.Fatalf("classic slash prepare = %d %s", cCode, cRaw)
		}
		cCode, cConf, cRaw := parityClassicRoutesPost(fxClassic, "confirm", `{"op":"add"}`, cPrep.Form)
		if cCode != http.StatusOK || cConf.Outcome != "changed" {
			t.Fatalf("classic slash confirm = %d %s", cCode, cRaw)
		}

		fxStudio := setupStudioClassicParityFixture(t)
		sForm := parityFormValue(t, fxStudio)
		sCode, sPrep, sRaw := parityStudioRoutesPost(fxStudio, "prepare",
			fmt.Sprintf(`{"action":"add","account":%q,"model":"example-org/example-model","limit":"grp-slash","behavior":"headless"}`, fxStudio.claudeHandle), sForm)
		if sCode != http.StatusOK || sPrep.Preview == nil || sPrep.Preview.Form == "" {
			t.Fatalf("studio slash prepare = %d %s", sCode, sRaw)
		}
		sCode, sConf, sRaw := parityStudioRoutesPost(fxStudio, "confirm", `{"action":"add"}`, sPrep.Preview.Form)
		if sCode != http.StatusOK || sConf.Result == nil || sConf.Result.Outcome != "done" {
			t.Fatalf("studio slash confirm = %d %s", sCode, sRaw)
		}

		cList, err := config.LoadRoutes(fxClassic.routesPath)
		if err != nil {
			t.Fatal(err)
		}
		sList, err := config.LoadRoutes(fxStudio.routesPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(cList.Routes) != 3 || len(sList.Routes) != 3 || cList.Routes[2].Model != "example-org/example-model" || sList.Routes[2].Model != "example-org/example-model" {
			t.Fatalf("slash model routes diverged: classic=%+v studio=%+v", cList.Routes, sList.Routes)
		}
	})

	t.Run("deliberate_surface_difference_standard_at_1", func(t *testing.T) {
		fxClassic := setupStudioClassicParityFixture(t)
		cForm := parityFormValue(t, fxClassic)
		beforeClassic := mustRead(t, fxClassic.routesPath)
		cCode, cPrep, cRaw := parityClassicRoutesPost(fxClassic, "prepare",
			fmt.Sprintf(`{"op":"add","account":%q,"model":"claude-haiku-4-5","limit":"grp-top","behavior":"headless","at":1}`, fxClassic.claudeID), cForm)
		if !parityClassicRefused(cCode, cPrep) || !strings.Contains(cPrep.Text, "selected-loop add") {
			t.Fatalf("classic standard at=1 expected refusal, got %d %s", cCode, cRaw)
		}
		if !bytes.Equal(beforeClassic, mustRead(t, fxClassic.routesPath)) {
			t.Fatal("classic standard at=1 changed routes.yaml")
		}

		fxStudio := setupStudioClassicParityFixture(t)
		sForm := parityFormValue(t, fxStudio)
		sCode, sPrep, sRaw := parityStudioRoutesPost(fxStudio, "prepare",
			fmt.Sprintf(`{"action":"add","account":%q,"model":"claude-haiku-4-5","limit":"grp-top","behavior":"headless","at":1}`, fxStudio.claudeHandle), sForm)
		if sCode != http.StatusOK || sPrep.Preview == nil || sPrep.Preview.Form == "" {
			t.Fatalf("studio standard at=1 prepare = %d %s", sCode, sRaw)
		}
		sCode, sConf, sRaw := parityStudioRoutesPost(fxStudio, "confirm", `{"action":"add"}`, sPrep.Preview.Form)
		if sCode != http.StatusOK || sConf.Result == nil || sConf.Result.Outcome != "done" {
			t.Fatalf("studio standard at=1 confirm = %d %s", sCode, sRaw)
		}
		sList, err := config.LoadRoutes(fxStudio.routesPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(sList.Routes) != 3 || sList.Routes[0].Model != "claude-haiku-4-5" || sList.Routes[0].Group != "grp-top" {
			t.Fatalf("studio standard at=1 did not insert first: %+v", sList.Routes)
		}
	})

	t.Run("valid_boundary_additions_match_across_surfaces", func(t *testing.T) {
		maxModel := strings.Repeat("m", 128)
		for _, tc := range []struct {
			name     string
			provider string
			model    string
			effort   string
			limit    string
		}{
			{"claude_128_byte_model_with_effort", "claude-code", maxModel, "high", "grp-claude-128"},
			{"codex_default_effort", "codex", "gpt-5-codex-mini", "", "grp-codex-mini"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				effortField := ""
				if tc.effort != "" {
					effortField = fmt.Sprintf(`,"effort":%q`, tc.effort)
				}

				fxClassic := setupStudioClassicParityFixture(t)
				cAcct := fxClassic.claudeID
				if tc.provider == "codex" {
					cAcct = fxClassic.codexID
				}
				cBody := fmt.Sprintf(`{"op":"add","account":%q,"model":%q%s,"limit":%q,"behavior":"headless"}`, cAcct, tc.model, effortField, tc.limit)
				cCode, cPrep, cRaw := parityClassicRoutesPost(fxClassic, "prepare", cBody, parityFormValue(t, fxClassic))
				if cCode != http.StatusOK || cPrep.Outcome != "preview" || cPrep.Form == "" {
					t.Fatalf("classic prepare = %d %s", cCode, cRaw)
				}
				cCode, cConf, cRaw := parityClassicRoutesPost(fxClassic, "confirm", `{"op":"add"}`, cPrep.Form)
				if cCode != http.StatusOK || cConf.Outcome != "changed" {
					t.Fatalf("classic confirm = %d %s", cCode, cRaw)
				}
				cList, err := config.LoadRoutes(fxClassic.routesPath)
				if err != nil {
					t.Fatal(err)
				}

				fxStudio := setupStudioClassicParityFixture(t)
				sAcct := fxStudio.claudeHandle
				if tc.provider == "codex" {
					sAcct = fxStudio.codexHandle
				}
				sBody := fmt.Sprintf(`{"action":"add","account":%q,"model":%q%s,"limit":%q,"behavior":"headless"}`, sAcct, tc.model, effortField, tc.limit)
				sCode, sPrep, sRaw := parityStudioRoutesPost(fxStudio, "prepare", sBody, parityFormValue(t, fxStudio))
				if sCode != http.StatusOK || sPrep.Preview == nil || sPrep.Preview.Form == "" {
					t.Fatalf("studio prepare = %d %s", sCode, sRaw)
				}
				sCode, sConf, sRaw := parityStudioRoutesPost(fxStudio, "confirm", `{"action":"add"}`, sPrep.Preview.Form)
				if sCode != http.StatusOK || sConf.Result == nil || sConf.Result.Outcome != "done" {
					t.Fatalf("studio confirm = %d %s", sCode, sRaw)
				}
				sList, err := config.LoadRoutes(fxStudio.routesPath)
				if err != nil {
					t.Fatal(err)
				}

				if len(cList.Routes) != 3 || len(sList.Routes) != 3 {
					t.Fatalf("route counts classic=%d studio=%d", len(cList.Routes), len(sList.Routes))
				}
				cr, sr := cList.Routes[2], sList.Routes[2]
				if cr.Provider != sr.Provider || cr.Model != sr.Model || cr.Effort != sr.Effort || cr.Group != sr.Group || cr.Enter != sr.Enter || (cr.AccountDir == "") != (sr.AccountDir == "") {
					t.Fatalf("added route mismatch: classic=%+v studio=%+v", cr, sr)
				}
			})
		}
	})

	t.Run("embedded_studio_routes_page_renders_fixture_loops", func(t *testing.T) {
		fx := setupStudioClassicParityFixture(t)
		rec := fx.w.request(http.MethodGet, "studio/routes", "", nil)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("studio/routes = %d %s", rec.Code, body)
		}
		for _, want := range []string{`data-routes-root`, `id="h-routes-standard"`, `id="h-routes-loops"`, `example-headless-std`, `example-headless-own`, `example-bb-own`} {
			if !strings.Contains(body, want) {
				t.Errorf("studio/routes missing %q", want)
			}
		}
	})
}

func TestStudioClassicParityS3LoopOwnListRouteAdd(t *testing.T) {
	t.Run("shared_invalid_inputs_refused_on_both_surfaces", func(t *testing.T) {
		fx := setupStudioClassicParityFixture(t)
		form := parityFormValue(t, fx)
		beforeOwnCfg := mustRead(t, fx.headlessOwnCfg)
		beforeOwnFB := mustRead(t, fx.headlessOwnFB)
		beforeBBCfg := mustRead(t, fx.bbOwnCfg)
		beforeBBFB := mustRead(t, fx.bbOwnFB)
		beforeStdCfg := mustRead(t, fx.headlessStdCfg)

		rec := fx.w.request(http.MethodGet, studioRoutesPath, "", nil)
		var doc studioRoutes
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
			t.Fatalf("GET studio routes: %d %s", rec.Code, rec.Body.String())
		}
		loopCan := map[string][]string{}
		loopReason := map[string]string{}
		for _, l := range doc.Loops {
			loopCan[l.Key] = l.Can
			loopReason[l.Key] = l.AddReason
		}
		if !slices.Contains(loopCan[fx.headlessOwnKey], "add") || loopReason[fx.headlessOwnKey] != "" {
			t.Errorf("headless own loop should allow add: can=%v reason=%q", loopCan[fx.headlessOwnKey], loopReason[fx.headlessOwnKey])
		}
		if slices.Contains(loopCan[fx.headlessStdKey], "add") || loopReason[fx.headlessStdKey] != studioAddReasonFollowsStandard {
			t.Errorf("following loop addReason=%q can=%v", loopReason[fx.headlessStdKey], loopCan[fx.headlessStdKey])
		}
		if slices.Contains(loopCan[fx.bbOwnKey], "add") || loopReason[fx.bbOwnKey] != studioAddReasonConversation {
			t.Errorf("BB loop addReason=%q can=%v", loopReason[fx.bbOwnKey], loopCan[fx.bbOwnKey])
		}

		cases := []struct {
			name        string
			classicBody string
			studioBody  string
		}{
			{
				name:        "leading_hyphen_model",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"-bad","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"-bad","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeHandle),
			},
			{
				name:        "model_over_128_bytes",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":%q,"limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeID, strings.Repeat("m", 129)),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":%q,"limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeHandle, strings.Repeat("m", 129)),
			},
			{
				name:        "unknown_effort_on_claude_own_list",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.claudeHandle),
			},
			{
				name:        "unknown_effort_on_codex_own_list",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"gpt-5-codex","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.headlessCodexKey, fx.codexID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"gpt-5-codex","effort":"extreme","limit":"grp-x","behavior":"headless"}`, fx.headlessCodexKey, fx.codexHandle),
			},
			{
				name:        "new_conversation_on_headless",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","newConversation":true}`, fx.headlessOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","newConversation":true}`, fx.headlessOwnKey, fx.claudeHandle),
			},
			{
				name:        "negative_at",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","at":-1}`, fx.headlessOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","at":-1}`, fx.headlessOwnKey, fx.claudeHandle),
			},
			{
				name:        "out_of_range_high_at",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","at":99}`, fx.headlessOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless","at":99}`, fx.headlessOwnKey, fx.claudeHandle),
			},
			{
				name:        "metered_account",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.meteredID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.headlessOwnKey, fx.meteredHandle),
			},
			{
				name:        "following_standard_loop",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.headlessStdKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.headlessStdKey, fx.claudeHandle),
			},
			{
				name:        "bb_conversation_loop",
				classicBody: fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.bbOwnKey, fx.claudeID),
				studioBody:  fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"claude-haiku-4-5","limit":"grp-x","behavior":"headless"}`, fx.bbOwnKey, fx.claudeHandle),
			},
		}

		for _, tc := range cases {
			cCode, cReply, cRaw := parityClassicRoutesPost(fx, "prepare", tc.classicBody, form)
			if !parityClassicRefused(cCode, cReply) {
				t.Errorf("%s: classic expected refusal, got %d %s", tc.name, cCode, cRaw)
			}
			sCode, sReply, sRaw := parityStudioRoutesPost(fx, "prepare", tc.studioBody, form)
			if !parityStudioRefused(sCode, sReply) {
				t.Errorf("%s: studio expected refusal, got %d %s", tc.name, sCode, sRaw)
			}
		}

		for name, pair := range map[string][2][]byte{
			"ownCfg": {beforeOwnCfg, mustRead(t, fx.headlessOwnCfg)},
			"ownFB":  {beforeOwnFB, mustRead(t, fx.headlessOwnFB)},
			"bbCfg":  {beforeBBCfg, mustRead(t, fx.bbOwnCfg)},
			"bbFB":   {beforeBBFB, mustRead(t, fx.bbOwnFB)},
			"stdCfg": {beforeStdCfg, mustRead(t, fx.headlessStdCfg)},
		} {
			if !bytes.Equal(pair[0], pair[1]) {
				t.Errorf("%s mutated after refused loop route adds", name)
			}
		}
	})

	t.Run("valid_boundary_additions_match_across_surfaces", func(t *testing.T) {
		maxModel := strings.Repeat("m", 128)
		for _, tc := range []struct {
			name      string
			at        int
			wantIndex int
			model     string
		}{
			{"insert_at_1_with_128_byte_model", 1, 0, maxModel},
			{"append_default_at_0", 0, 1, "gpt-5-codex-added"},
			{"append_model_with_slash", 0, 1, "example-org/example-model"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fxClassic := setupStudioClassicParityFixture(t)
				cBody := fmt.Sprintf(`{"op":"add","loop":%q,"account":%q,"model":%q,"limit":"grp-added","behavior":"headless","at":%d}`, fxClassic.headlessOwnKey, fxClassic.codexID, tc.model, tc.at)
				cCode, cPrep, cRaw := parityClassicRoutesPost(fxClassic, "prepare", cBody, parityFormValue(t, fxClassic))
				if cCode != http.StatusOK || cPrep.Outcome != "preview" || cPrep.Form == "" {
					t.Fatalf("classic prepare = %d %s", cCode, cRaw)
				}
				cCode, cConf, cRaw := parityClassicRoutesPost(fxClassic, "confirm", fmt.Sprintf(`{"op":"add","loop":%q}`, fxClassic.headlessOwnKey), cPrep.Form)
				if cCode != http.StatusOK || cConf.Outcome != "changed" {
					t.Fatalf("classic confirm = %d %s", cCode, cRaw)
				}
				cCfg, err := config.Load(fxClassic.headlessOwnCfg)
				if err != nil {
					t.Fatal(err)
				}

				fxStudio := setupStudioClassicParityFixture(t)
				sBody := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":%q,"limit":"grp-added","behavior":"headless","at":%d}`, fxStudio.headlessOwnKey, fxStudio.codexHandle, tc.model, tc.at)
				sCode, sPrep, sRaw := parityStudioRoutesPost(fxStudio, "prepare", sBody, parityFormValue(t, fxStudio))
				if sCode != http.StatusOK || sPrep.Preview == nil || sPrep.Preview.Form == "" {
					t.Fatalf("studio prepare = %d %s", sCode, sRaw)
				}
				sCode, sConf, sRaw := parityStudioRoutesPost(fxStudio, "confirm", fmt.Sprintf(`{"action":"add","loop":%q}`, fxStudio.headlessOwnKey), sPrep.Preview.Form)
				if sCode != http.StatusOK || sConf.Result == nil || sConf.Result.Outcome != "done" {
					t.Fatalf("studio confirm = %d %s", sCode, sRaw)
				}
				sCfg, err := config.Load(fxStudio.headlessOwnCfg)
				if err != nil {
					t.Fatal(err)
				}

				if cCfg.FallbackSet == nil || sCfg.FallbackSet == nil || len(cCfg.FallbackSet.Candidates) != 2 || len(sCfg.FallbackSet.Candidates) != 2 {
					t.Fatalf("fallback counts diverged: classic=%+v studio=%+v", cCfg.FallbackSet, sCfg.FallbackSet)
				}
				cc := cCfg.FallbackSet.Candidates[tc.wantIndex]
				sc := sCfg.FallbackSet.Candidates[tc.wantIndex]
				if cc.Provider != "codex" || sc.Provider != "codex" || cc.Model() != tc.model || sc.Model() != tc.model || cc.Group != "grp-added" || sc.Group != "grp-added" {
					t.Fatalf("loop route candidate mismatch at index %d: classic=%+v studio=%+v", tc.wantIndex, cc, sc)
				}
			})
		}
	})
}

type parityStudioBackend struct {
	info json.RawMessage
	snap json.RawMessage
}

func (b parityStudioBackend) Info(context.Context, string) (json.RawMessage, error) {
	return b.info, nil
}

func (b parityStudioBackend) Snapshot(context.Context) (json.RawMessage, error) {
	return b.snap, nil
}

func (b parityStudioBackend) Subscribe(context.Context) (<-chan json.RawMessage, error) {
	ch := make(chan json.RawMessage)
	close(ch)
	return ch, nil
}

func (b parityStudioBackend) Prepare(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func (b parityStudioBackend) Confirm(context.Context, string, string, json.RawMessage, string) (json.RawMessage, error) {
	return nil, errStudioChangesViaAPI
}

func TestStudioClassicParityS5LoopDetailAndRepositoryLink(t *testing.T) {
	t.Run("on_disk_end_to_end_classic_vs_studio_and_pr_delivery_contrast", func(t *testing.T) {
		fx := setupStudioClassicParityFixture(t)

		recClassic := fx.w.dockPage(http.MethodGet, dockAPIPath+"?identifiers=1", "", nil)
		var classicReport dockReport
		if recClassic.Code != http.StatusOK || json.Unmarshal(recClassic.Body.Bytes(), &classicReport) != nil {
			t.Fatalf("classic dock api: %d %s", recClassic.Code, recClassic.Body.String())
		}
		classicByKey := map[string]dockLoop{}
		for _, l := range classicReport.Loops {
			classicByKey[l.Key] = l
		}

		recPRNoID := fx.w.dockPage(http.MethodGet, dockPRDeliveryPath+"?loop="+fx.headlessStdKey, "", nil)
		if recPRNoID.Code != http.StatusBadRequest {
			t.Errorf("classic pr-delivery without identifiers=1 expected 400, got %d", recPRNoID.Code)
		}
		recPR := fx.w.dockPage(http.MethodGet, dockPRDeliveryPath+"?loop="+fx.headlessStdKey+"&identifiers=1", "", nil)
		var prResp dockPRDeliveryResponse
		if recPR.Code != http.StatusOK || json.Unmarshal(recPR.Body.Bytes(), &prResp) != nil {
			t.Fatalf("classic pr-delivery: %d %s", recPR.Code, recPR.Body.String())
		}
		if prResp.View.State != "cached" || prResp.View.Latest == nil || prResp.View.Latest.HeadChecks.Results.Failure != 1 {
			t.Errorf("classic pr-delivery lost saved PR observation: %+v", prResp.View)
		}

		recRedacted := fx.w.request(http.MethodGet, studioSnapshotPath, "", nil)
		var snapRedacted studioSnapshot
		if recRedacted.Code != http.StatusOK || json.Unmarshal(recRedacted.Body.Bytes(), &snapRedacted) != nil {
			t.Fatalf("studio snapshot redacted: %d %s", recRedacted.Code, recRedacted.Body.String())
		}
		redactedRaw := recRedacted.Body.String()
		for _, leak := range []string{"example-org/example-rehearsal", "https://github.com/", "example-rehearsal", "example-own"} {
			if strings.Contains(redactedRaw, leak) {
				t.Errorf("redacted studio snapshot leaked %q", leak)
			}
		}

		recIdentified := fx.w.request(http.MethodGet, studioSnapshotPath+"?identifiers=1", "", nil)
		var snapIdentified studioSnapshot
		if recIdentified.Code != http.StatusOK || json.Unmarshal(recIdentified.Body.Bytes(), &snapIdentified) != nil {
			t.Fatalf("studio snapshot identified: %d %s", recIdentified.Code, recIdentified.Body.String())
		}
		studioByKey := map[string]studioLoop{}
		for _, l := range snapIdentified.Loops {
			studioByKey[l.Key] = l
		}

		for _, key := range []string{fx.headlessStdKey, fx.headlessOwnKey} {
			cl, okC := classicByKey[key]
			sl, okS := studioByKey[key]
			if !okC || !okS {
				t.Fatalf("missing loop %s: classic=%v studio=%v", key, okC, okS)
			}
			if cl.State != sl.State || cl.Phrase != sl.Phrase || cl.Provider != sl.Provider || cl.Model != sl.Model {
				t.Errorf("loop %s core state/route mismatch: classic=(%s,%s,%s,%s) studio=(%s,%s,%s,%s)",
					key, cl.State, cl.Phrase, cl.Provider, cl.Model, sl.State, sl.Phrase, sl.Provider, sl.Model)
			}
			if sl.Sends == nil || len(cl.Limits) == 0 || len(sl.Limits) == 0 {
				t.Errorf("loop %s missing sends/limits parity: classic=%+v studio=%+v", key, cl.Limits, sl.Limits)
			}
		}

		stdLoop := studioByKey[fx.headlessStdKey]
		wantValidPath := studioHomePath(fx.repoValidPath, fx.home)
		if stdLoop.Repository == nil || stdLoop.Repository.URL != "https://github.com/example-org/example-rehearsal" || stdLoop.Repository.Path != wantValidPath {
			t.Fatalf("valid slug studio repository = %+v, want path=%q", stdLoop.Repository, wantValidPath)
		}
		ownLoop := studioByKey[fx.headlessOwnKey]
		wantOwnPath := studioHomePath(fx.repoOwnPath, fx.home)
		if ownLoop.Repository == nil || ownLoop.Repository.URL != "" || ownLoop.Repository.Path != wantOwnPath {
			t.Fatalf("no-slug studio repository = %+v, want path=%q with empty URL", ownLoop.Repository, wantOwnPath)
		}

		recValidHTML := fx.w.request(http.MethodGet, "studio/?loop="+fx.headlessStdKey, "", nil)
		validHTML := recValidHTML.Body.String()
		if recValidHTML.Code != http.StatusOK {
			t.Fatalf("embedded studio valid loop detail: %d", recValidHTML.Code)
		}
		wantAnchor := `<a class="open-link" href="https://github.com/example-org/example-rehearsal" target="_blank" rel="noopener noreferrer">example-org/example-rehearsal</a>`
		for _, want := range []string{`data-loop-repository`, wantAnchor, wantValidPath, `data-loop-limits`} {
			if !strings.Contains(validHTML, want) {
				t.Errorf("embedded studio valid loop detail missing %q", want)
			}
		}
		for _, prOnly := range []string{`local_binding_matches_remote_uncompared`, `headChecks`, `queueMembership`} {
			if strings.Contains(validHTML, prOnly) {
				t.Errorf("embedded studio loop detail unexpectedly rendered classic PR observation token %q", prOnly)
			}
		}

		recOwnHTML := fx.w.request(http.MethodGet, "studio/?loop="+fx.headlessOwnKey, "", nil)
		ownHTML := recOwnHTML.Body.String()
		if recOwnHTML.Code != http.StatusOK {
			t.Fatalf("embedded studio no-slug loop detail: %d", recOwnHTML.Code)
		}
		if !strings.Contains(ownHTML, `data-loop-repository`) || !strings.Contains(ownHTML, wantOwnPath) {
			t.Errorf("embedded studio no-slug loop detail missing repository path block")
		}
		if strings.Contains(ownHTML, `<a class="open-link"`) || strings.Contains(ownHTML, `https://github.com/`) {
			t.Errorf("embedded studio no-slug loop detail must withhold repository link")
		}
	})

	t.Run("shared_report_all_detail_fields_and_slug_redaction_cases", func(t *testing.T) {
		now := dockNow
		used, maxSends := int64(12), int64(50)
		handoffUsed, handoffMax := int64(1), int64(3)
		ctxUsed, ctxMax := int64(180000), int64(250000)
		switched := now.Add(-10 * time.Minute)
		home := filepath.Join(t.TempDir(), "home")
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		actualHome, _ := os.UserHomeDir()
		repoPrimary := filepath.Join(actualHome, "work", "example-api")
		repoSecondary := "/fictional/second-repo"
		repoGitlab := filepath.Join(actualHome, "work", "example-gitlab")
		repoBad := filepath.Join(actualHome, "work", "example-bad")
		repoPlain := filepath.Join(actualHome, "work", "example-plain")

		mkReport := func(identifiers bool) dockReport {
			return dockReport{
				ReadAt:      now,
				Complete:    true,
				Identifiers: identifiers,
				Loops: []dockLoop{
					{
						Key:        "l000000000001",
						Name:       "example-valid-repo",
						State:      "supervising",
						Phrase:     "Supervising",
						Detail:     "Running checks.",
						Supervisor: "answering",
						Provider:   "claude-code",
						Model:      "claude-opus-5-5",
						Can:        []string{"pause", "stop", "archive"},
						Limits: []dockLimit{
							{Label: "Messages sent", Phrase: "12 of 50", Used: &used, Max: &maxSends},
							{Label: "New conversations created", Phrase: "1 of 3", Used: &handoffUsed, Max: &handoffMax},
							{Label: "Time without Git progress", Phrase: "Unknown (limit 2h)", Unknown: true},
							{Label: "", Phrase: "None set"},
						},
						contextLimit: &studioLoopLimit{
							Label:  "Context handoff threshold",
							Phrase: "180k of 250k tokens",
							Used:   &ctxUsed,
							Max:    &ctxMax,
						},
						BuildFreshness: &buildFreshness{
							State:         "behind",
							Text:          "Running an older build",
							Detail:        "Restart the supervisor to pick up v0.5.0.",
							Command:       "launchctl kickstart -k gui/501/com.example.private",
							commandPublic: "looptender service restart",
							Running:       "v0.4.0",
							Installed:     "v0.5.0",
							SwitchedAt:    &switched,
						},
						Assignments: dockAssignments{
							AssignmentSummary: control.AssignmentSummary{
								Availability: "available",
								Coverage:     "observed_direct_children",
								Revision:     3,
								ObservedAt:   &now,
								RecordedAt:   &now,
								Counts:       &control.AssignmentCounts{Assignments: 2, Unknown: 1, Unfinished: 1},
							},
							Text: "1 assignment needs reconciliation",
						},
						Lanes: dockLanes{
							Availability: "available",
							Lanes: []dockLane{
								{Number: 1, State: "working", Phrase: "Working", Title: "fictional-lane-docs"},
								{Number: 2, State: "failed", Phrase: "Failed", Title: "fictional-lane-tests"},
							},
						},
						repositories: []string{repoPrimary, repoSecondary},
						repoSlug:     "example-org/example-api",
					},
					{
						Key:          "l000000000002",
						Name:         "example-non-github-repo",
						State:        "supervising",
						Phrase:       "Supervising",
						Detail:       "Running checks.",
						Provider:     "codex",
						Model:        "gpt-5-codex",
						repositories: []string{repoGitlab},
						repoSlug:     "https://git.example.com/example-org/example-gitlab",
					},
					{
						Key:          "l000000000003",
						Name:         "example-traversal-repo",
						State:        "paused",
						Phrase:       "Paused",
						Detail:       "Paused by person.",
						Provider:     "claude-code",
						Model:        "claude-sonnet-4-5",
						repositories: []string{repoBad},
						repoSlug:     "../bad/slug",
					},
					{
						Key:          "l000000000004",
						Name:         "example-no-slug-repo",
						State:        "supervising",
						Phrase:       "Supervising",
						Detail:       "Running checks.",
						Provider:     "codex",
						Model:        "gpt-5-codex",
						repositories: []string{repoPlain},
					},
				},
			}
		}

		renderDrawer := func(snap studioSnapshot, key string) string {
			infoRaw, err := json.Marshal(studioInfo{SchemaVersion: studioSchemaVersion, Build: "v0.5.0", Changes: "all", Person: true})
			if err != nil {
				t.Fatal(err)
			}
			snapRaw, err := json.Marshal(snap)
			if err != nil {
				t.Fatal(err)
			}
			h := studio.New(parityStudioBackend{info: infoRaw, snap: snapRaw})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?loop="+key, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("studio drawer %s: %d", key, rec.Code)
			}
			return rec.Body.String()
		}

		classicOff := mkReport(false)
		snapOff := buildStudioSnapshot(classicOff, "v0.5.0")
		snapOffRaw, _ := json.Marshal(snapOff)
		for _, l := range snapOff.Loops {
			if l.Repository != nil {
				t.Errorf("identifiers=false must withhold repository for %s: %+v", l.Name, l.Repository)
			}
		}
		for _, leak := range []string{"example-org/example-api", "https://github.com/", "git.example.com", "second-repo", "launchctl", "com.example.private"} {
			if strings.Contains(string(snapOffRaw), leak) {
				t.Errorf("identifiers=false snapshot leaked %q", leak)
			}
		}
		drawerOff := renderDrawer(snapOff, "l000000000001")
		for _, leak := range []string{`data-loop-repository`, `example-org/example-api`, `https://github.com/`, `second-repo`, `launchctl`} {
			if strings.Contains(drawerOff, leak) {
				t.Errorf("identifiers=false drawer leaked %q", leak)
			}
		}

		classicOn := mkReport(true)
		snapOn := buildStudioSnapshot(classicOn, "v0.5.0")
		c0, s0 := classicOn.Loops[0], snapOn.Loops[0]
		if c0.State != s0.State || c0.Phrase != s0.Phrase || c0.Detail != s0.Reason || c0.Provider != s0.Provider || c0.Model != s0.Model {
			t.Errorf("state/reason/route mismatch: classic=%+v studio=%+v", c0, s0)
		}
		if len(s0.Lanes.Items) != len(c0.Lanes.Lanes) || s0.Lanes.Items[0].Title != "fictional-lane-docs" {
			t.Errorf("lanes mismatch: %+v", s0.Lanes)
		}
		if len(s0.Limits) != 4 || !s0.Limits[2].Unknown || s0.Limits[2].Used != nil {
			t.Errorf("limits parity failed: %+v", s0.Limits)
		}
		if s0.BuildFreshness == nil || s0.BuildFreshness.State != c0.BuildFreshness.State || s0.BuildFreshness.Running != c0.BuildFreshness.Running || s0.BuildFreshness.Installed != c0.BuildFreshness.Installed {
			t.Errorf("build freshness mismatch: %+v", s0.BuildFreshness)
		}
		if s0.Assignments == nil || s0.Assignments.Revision != c0.Assignments.Revision || s0.Assignments.Text != c0.Assignments.Text || s0.Assignments.Counts.Assignments != 2 {
			t.Errorf("assignments mismatch: %+v", s0.Assignments)
		}
		if s0.Repository == nil || s0.Repository.URL != "https://github.com/example-org/example-api" || len(s0.Repository.Paths) != 2 {
			t.Fatalf("valid repo parity failed: %+v", s0.Repository)
		}

		drawerValid := renderDrawer(snapOn, "l000000000001")
		for _, want := range []string{
			`data-loop-limits`,
			`Messages sent`,
			`Time without Git progress`,
			`data-loop-freshness`,
			`Running an older build`,
			`data-loop-assignments`,
			`1 assignment needs reconciliation`,
			`data-loop-repository`,
			`<a class="open-link" href="https://github.com/example-org/example-api" target="_blank" rel="noopener noreferrer">example-org/example-api</a>`,
			studioHomePath(repoPrimary, actualHome),
			repoSecondary,
		} {
			if !strings.Contains(drawerValid, want) {
				t.Errorf("valid drawer missing %q", want)
			}
		}
		if strings.Contains(drawerValid, "launchctl") || strings.Contains(drawerValid, "com.example.private") {
			t.Errorf("valid drawer leaked private service command")
		}

		for _, tc := range []struct {
			idx      int
			key      string
			wantPath string
			forbid   []string
		}{
			{1, "l000000000002", studioHomePath(repoGitlab, actualHome), []string{`<a class="open-link"`, `https://github.com/`, `git.example.com`}},
			{2, "l000000000003", studioHomePath(repoBad, actualHome), []string{`<a class="open-link"`, `https://github.com/`, `../bad/slug`}},
			{3, "l000000000004", studioHomePath(repoPlain, actualHome), []string{`<a class="open-link"`, `https://github.com/`}},
		} {
			sl := snapOn.Loops[tc.idx]
			if sl.Repository == nil || sl.Repository.Path != tc.wantPath || sl.Repository.URL != "" {
				t.Errorf("%s repository = %+v, want path=%q url=\"\"", sl.Name, sl.Repository, tc.wantPath)
			}
			html := renderDrawer(snapOn, tc.key)
			if !strings.Contains(html, `data-loop-repository`) || !strings.Contains(html, tc.wantPath) {
				t.Errorf("%s drawer missing repository path %q", sl.Name, tc.wantPath)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(html, bad) {
					t.Errorf("%s drawer must withhold %q", sl.Name, bad)
				}
			}
		}
	})
}

func TestOnlyStudioAddsACodexRouteWithAnEffort(t *testing.T) {
	fx := setupStudioClassicParityFixture(t)
	form := parityFormValue(t, fx)
	before := mustRead(t, fx.routesPath)
	code, classic, raw := parityClassicRoutesPost(fx, "prepare", fmt.Sprintf(`{"op":"add","account":%q,"model":"example-codex","effort":"high","limit":"grp-x","behavior":"headless"}`, fx.codexID), form)
	if !parityClassicRefused(code, classic) {
		t.Fatalf("the panel's form took a Codex effort: %d %s", code, raw)
	}
	code, studio, raw := parityStudioRoutesPost(fx, "prepare", fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex","effort":"high","limit":"grp-x","behavior":"headless"}`, fx.codexHandle), form)
	if code != http.StatusOK || studio.Preview == nil {
		t.Fatalf("Studio refused a Codex effort: %d %s", code, raw)
	}
	if !bytes.Equal(before, mustRead(t, fx.routesPath)) {
		t.Fatal("a review changed routes.yaml")
	}
}
