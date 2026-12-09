package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type studioRoutesFixture struct {
	w            studioWorld
	regDir       string
	acctDir      string
	acctClaudeID string
	routesPath   string
	timingPath   string
	stdLoopKey   string
	ownLoopKey   string
	stdCfgPath   string
	ownCfgPath   string
	stdStateDir  string
	ownStateDir  string
	now          time.Time
}

func setupStudioRoutesFixture(t *testing.T, allowChanges, readOnly, person bool) studioRoutesFixture {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	routesPath := filepath.Join(base, "routes.yaml")
	t.Setenv(envvar.RoutesFile.Name(), routesPath)
	t.Setenv(envvar.RoutesFile.Legacy(), "")

	timingPath := filepath.Join(base, config.TimingSwitchFileName)
	oldTimingPath := config.TimingSwitchPath
	config.TimingSwitchPath = func() (string, error) { return timingPath, nil }
	t.Cleanup(func() { config.TimingSwitchPath = oldTimingPath })

	acctDir := filepath.Join(base, "accounts")
	if err := os.MkdirAll(acctDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtureCLI := filepath.Join(base, "fixture-cli")
	if err := os.WriteFile(fixtureCLI, []byte("fictional stand-in\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	acct1Dir := filepath.Join(base, "acct-1")
	acct2Dir := filepath.Join(base, "acct-2")
	for _, d := range []string{acct1Dir, acct2Dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var acct1, acct2 accounts.Entry
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		e1 := accounts.NewEntry(*f, accounts.Entry{
			Label:     "Claude Alpha",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: acct1Dir,
			CLI:       fixtureCLI,
			Workdir:   base,
		}, "", now, os.Environ())
		f.Entries = append(f.Entries, e1)
		e2 := accounts.NewEntry(*f, accounts.Entry{
			Label:     "Codex Beta",
			Provider:  "codex",
			Mode:      "explicit_directory",
			Directory: acct2Dir,
			CLI:       fixtureCLI,
			Workdir:   base,
		}, "", now, os.Environ())
		f.Entries = append(f.Entries, e2)
		acct1, acct2 = e1, e2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	acctClaudeID := acct1.ID
	acctCodexID := acct2.ID

	routesYAML := fmt.Sprintf(`version: 1
redundancy:
  min_healthy: 1
  span: provider
routes:
  - id: std-claude-secret
    provider: claude-code
    model: claude-sonnet-4-5
    effort: medium
    group: grp-claude-alpha
    account: %s
    enter: same_conversation
    switch_at: 0.85
  - id: std-codex-secret
    provider: codex
    model: gpt-5-codex
    group: grp-codex-beta
    account: %s
    enter: same_conversation
    switch_at: 0.90
`, acctClaudeID, acctCodexID)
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

	stdDir := filepath.Join(base, "loop-std")
	stdStateDir := filepath.Join(stdDir, "state")
	if err := os.MkdirAll(stdStateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stdCfgPath := filepath.Join(stdDir, "looptender.yaml")
	stdCfg := fmt.Sprintf(`version: 1
loop:
  name: example-standard
  state_dir: %q
  routes: standard
  provider: claude-code
  group: grp-claude-alpha
  adapter: bb
  bb:
    thread: thr_example_std_secret
    model: claude-sonnet-4-5
  limits:
    max_sends: 100
  prompt: "Continue the fictional task."
`, stdStateDir)
	if err := os.WriteFile(stdCfgPath, []byte(stdCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(stdCfgPath); err != nil {
		t.Fatalf("fixture stdCfg invalid: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stdStateDir, state.SendsName), []byte(`{"version":1,"used":25}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stdStateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}

	ownDir := filepath.Join(base, "loop-own")
	ownStateDir := filepath.Join(ownDir, "state")
	if err := os.MkdirAll(ownStateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ownCfgPath := filepath.Join(ownDir, "looptender.yaml")
	ownFBPath := filepath.Join(ownDir, "fallbacks.yaml")
	ownCfg := fmt.Sprintf(`version: 1
loop:
  name: example-pinned
  state_dir: %q
  fallbacks: %q
  provider: claude-code
  group: grp-own-secret
  switch_at: 0.80
  adapter: bb
  bb:
    thread: thr_example_own_secret
    model: claude-sonnet-4-5
  limits:
    max_sends: 50
  prompt: "Continue the fictional task."
  timing:
    enabled: true
    reserve: 0.2
    windows: [seven_day]
`, ownStateDir, ownFBPath)
	ownFB := `version: 1
redundancy:
  min_healthy: 1
  span: provider
candidates:
  - id: own-backup-secret
    adapter: bb
    provider: codex
    group: grp-own-backup
    switch_at: 0.75
    bb:
      thread: thr_example_own_secret
      model: gpt-5-codex
`
	if err := os.WriteFile(ownCfgPath, []byte(ownCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownFBPath, []byte(ownFB), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(ownCfgPath); err != nil {
		t.Fatalf("fixture ownCfg invalid: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ownStateDir, state.SendsName), []byte(`{"version":1,"used":10}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(ownStateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}

	stdEntry, err := registry.Add(regDir, "example-standard", stdCfgPath, stdStateDir)
	if err != nil {
		t.Fatalf("register standard loop: %v", err)
	}
	ownEntry, err := registry.Add(regDir, "example-pinned", ownCfgPath, ownStateDir)
	if err != nil {
		t.Fatalf("register pinned loop: %v", err)
	}
	if _, err := registry.Load(regDir); err != nil {
		t.Fatalf("fixture registry invalid: %v", err)
	}

	w, _ := newStudioWorld(t, "")
	w.h.studio.reader.directory = regDir
	w.h.studio.reader.accountsDir = acctDir
	w.h.studio.reader.now = func() time.Time { return now }
	if readOnly {
		w.h.changes = nil
	} else {
		w.h.changes.registry = regDir
		w.h.changes.routeCatalog = acctDir
		w.h.changes.controlsOnly = !allowChanges
		w.h.changes.caller = ""
		w.h.changes.supervised = false
		w.h.changes.now = func() time.Time { return now }
		w.h.changes.personSession = func(string) bool { return person }
	}

	return studioRoutesFixture{
		w:            w,
		regDir:       regDir,
		acctDir:      acctDir,
		acctClaudeID: acctClaudeID,
		routesPath:   routesPath,
		timingPath:   timingPath,
		stdLoopKey:   dockKey(stdEntry.ID),
		ownLoopKey:   dockKey(ownEntry.ID),
		stdCfgPath:   stdCfgPath,
		ownCfgPath:   ownCfgPath,
		stdStateDir:  stdStateDir,
		ownStateDir:  ownStateDir,
		now:          now,
	}
}

func TestStudioRoutesGetAndRedaction(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)

	rec := fx.w.request(http.MethodGet, studioRoutesPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", studioRoutesPath, rec.Code, rec.Body.String())
	}
	var doc studioRoutes
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode routes: %v", err)
	}
	if doc.SchemaVersion != studioSchemaVersion || doc.Identifiers {
		t.Fatalf("unexpected header: schema=%d identifiers=%v", doc.SchemaVersion, doc.Identifiers)
	}
	if doc.Standard.State != "ok" || len(doc.Standard.Routes) != 2 || doc.Standard.Revision == "" {
		t.Fatalf("unexpected standard routes: %+v", doc.Standard)
	}
	if doc.Standard.Routes[0].SwitchAt == nil || *doc.Standard.Routes[0].SwitchAt != 0.85 {
		t.Fatalf("expected switchAt 0.85, got %+v", doc.Standard.Routes[0].SwitchAt)
	}
	if doc.Standard.Routes[0].AccountLabel != "Claude Alpha" {
		t.Fatalf("expected accountLabel Claude Alpha, got %q", doc.Standard.Routes[0].AccountLabel)
	}
	if doc.TimingSwitch.State != "on" || doc.TimingSwitch.Off {
		t.Fatalf("unexpected timing switch: %+v", doc.TimingSwitch)
	}
	if len(doc.Loops) != 2 {
		t.Fatalf("expected 2 loops, got %d", len(doc.Loops))
	}
	var stdLoop, ownLoop *studioLoopRoutes
	for i := range doc.Loops {
		switch doc.Loops[i].Key {
		case fx.stdLoopKey:
			stdLoop = &doc.Loops[i]
		case fx.ownLoopKey:
			ownLoop = &doc.Loops[i]
		}
	}
	if stdLoop == nil || ownLoop == nil {
		t.Fatalf("missing loops in response: %+v", doc.Loops)
	}
	if stdLoop.Mode != "standard" || ownLoop.Mode != "own" {
		t.Fatalf("modes: std=%q own=%q", stdLoop.Mode, ownLoop.Mode)
	}
	if stdLoop.SendAllowance == nil || !stdLoop.SendAllowance.Configured || stdLoop.SendAllowance.Used != 25 || stdLoop.SendAllowance.Max != 100 || stdLoop.SendAllowance.Remaining != 75 {
		t.Fatalf("unexpected sendAllowance: %+v", stdLoop.SendAllowance)
	}
	if ownLoop.Timing == nil || ownLoop.Timing.Switch != "on" || ownLoop.Timing.Own != "on" || ownLoop.Timing.ReservePercent != 20 {
		t.Fatalf("unexpected timing: %+v", ownLoop.Timing)
	}
	if ownLoop.First == nil || ownLoop.First.SwitchAt == nil || *ownLoop.First.SwitchAt != 0.80 {
		t.Fatalf("expected ownLoop primary switchAt 0.80, got %+v", ownLoop.First)
	}

	raw := rec.Body.String()
	for _, secret := range []string{"std-claude-secret", "std-codex-secret", "own-backup-secret", fx.acctClaudeID, "grp-claude-alpha", "grp-own-secret", "thr_example_std_secret", fx.regDir, fx.routesPath} {
		if strings.Contains(raw, secret) {
			t.Errorf("default GET api/v2/routes leaked %q", secret)
		}
	}

	recIDs := fx.w.request(http.MethodGet, studioRoutesPath+"?identifiers=1", "", nil)
	if recIDs.Code != http.StatusOK {
		t.Fatalf("GET %s?identifiers=1 = %d %s", studioRoutesPath, recIDs.Code, recIDs.Body.String())
	}
	var docIDs studioRoutes
	if err := json.Unmarshal(recIDs.Body.Bytes(), &docIDs); err != nil {
		t.Fatalf("decode routes with identifiers: %v", err)
	}
	if !docIDs.Identifiers || docIDs.Standard.Routes[0].ID != "std-claude-secret" || docIDs.Standard.Routes[0].Account != fx.acctClaudeID || docIDs.Standard.Routes[0].Group != "grp-claude-alpha" {
		t.Fatalf("identifiers=1 missing expected fields: %+v", docIDs.Standard.Routes[0])
	}
	rawIDs := recIDs.Body.String()
	for _, never := range []string{"thr_example_std_secret", "thr_example_own_secret", fx.regDir, fx.routesPath} {
		if strings.Contains(rawIDs, never) {
			t.Errorf("GET api/v2/routes?identifiers=1 leaked %q", never)
		}
	}

	withAnyForm := func(r *http.Request) { r.Header.Set(panelFormHeader, "any") }
	if postRec := fx.w.request(http.MethodPost, studioRoutesPath, `{}`, withAnyForm); postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST %s = %d, want 405", studioRoutesPath, postRec.Code)
	}
	if postPrev := fx.w.request(http.MethodPost, studioRoutesPreviewPath, `{}`, withAnyForm); postPrev.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST %s = %d, want 405", studioRoutesPreviewPath, postPrev.Code)
	}
}

func TestStudioRoutesPreviewReadOnlyAndRedaction(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	beforeRoutes, err := os.ReadFile(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}

	rec := fx.w.request(http.MethodGet, studioRoutesPreviewPath+"?scope=standard&limited=1", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET preview = %d %s", rec.Code, rec.Body.String())
	}
	var prev studioRoutesPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if prev.SchemaVersion != studioSchemaVersion || prev.Identifiers || prev.Plan.Scope != "standard" || len(prev.Plan.Ladder) != 2 || prev.Plan.Simulation == nil {
		t.Fatalf("unexpected preview: %+v", prev)
	}
	if prev.Plan.Ladder[0].ID != "" || prev.Plan.Ladder[0].AccountHandle != "" || prev.Plan.Ladder[0].Group != "" {
		t.Fatalf("default preview leaked identifiers: %+v", prev.Plan.Ladder[0])
	}

	recIDs := fx.w.request(http.MethodGet, studioRoutesPreviewPath+"?scope=loop&loop="+fx.ownLoopKey+"&limited=1&identifiers=1", "", nil)
	if recIDs.Code != http.StatusOK {
		t.Fatalf("GET loop preview = %d %s", recIDs.Code, recIDs.Body.String())
	}
	var prevIDs studioRoutesPreview
	if err := json.Unmarshal(recIDs.Body.Bytes(), &prevIDs); err != nil {
		t.Fatalf("decode loop preview: %v", err)
	}
	if !prevIDs.Identifiers || prevIDs.Plan.Scope != "loop" || prevIDs.Plan.LoopKey != fx.ownLoopKey || len(prevIDs.Plan.Ladder) < 2 || prevIDs.Plan.Ladder[1].ID != "own-backup-secret" {
		t.Fatalf("unexpected loop preview: %+v", prevIDs)
	}

	if bad := fx.w.request(http.MethodGet, studioRoutesPreviewPath+"?bogus=1", "", nil); bad.Code != http.StatusBadRequest {
		t.Fatalf("bad preview query = %d, want 400", bad.Code)
	}
	if nf := fx.w.request(http.MethodGet, studioRoutesPreviewPath+"?scope=loop&loop=l000000000000", "", nil); nf.Code != http.StatusNotFound {
		t.Fatalf("missing loop preview = %d, want 404", nf.Code)
	}

	afterRoutes, err := os.ReadFile(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(beforeRoutes) != string(afterRoutes) {
		t.Fatalf("preview mutated routes.yaml")
	}
}

func TestStudioRoutesPrepareConfirmAndTokenBinding(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || info.Form == "" {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body.String())
	}

	if rec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", `{"action":"timing_off"}`, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("bad CSRF = %d, want 403", rec.Code)
	}
	if rec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", `{"action":"timing_off","unknown":1}`, withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
	if rec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", `{"action":"set_send_allowance","loop":"l000000000000","allowance":200}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown loop = %d, want 404", rec.Code)
	}

	getRec := fx.w.request(http.MethodGet, studioRoutesPath+"?identifiers=1", "", nil)
	var before studioRoutes
	if err := json.Unmarshal(getRec.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}

	conflictBody := `{"action":"ladder","order":["std-codex-secret","std-claude-secret"],"expectedRevision":"stale-rev"}`
	if rec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", conflictBody, withForm(info.Form)); rec.Code != http.StatusConflict {
		t.Fatalf("stale expectedRevision = %d, want 409 (%s)", rec.Code, rec.Body.String())
	}

	ladderBody := fmt.Sprintf(`{"action":"ladder","order":["std-codex-secret","std-claude-secret"],"disabled":["std-claude-secret"],"switchAt":{"std-codex-secret":0.8,"std-claude-secret":0.7},"expectedRevision":%q}`, before.Standard.Revision)
	prepRec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", ladderBody, withForm(info.Form))
	if prepRec.Code != http.StatusOK {
		t.Fatalf("prepare ladder = %d %s", prepRec.Code, prepRec.Body.String())
	}
	var prepReply panelChangeReply
	if err := json.Unmarshal(prepRec.Body.Bytes(), &prepReply); err != nil || prepReply.Preview == nil || prepReply.Preview.Form == "" {
		t.Fatalf("unexpected ladder preview: %s", prepRec.Body.String())
	}

	wrongActionRec := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", `{"action":"timing_off"}`, withForm(prepReply.Preview.Form))
	var wrongActionReply panelChangeReply
	if wrongActionRec.Code != http.StatusOK || json.Unmarshal(wrongActionRec.Body.Bytes(), &wrongActionReply) != nil || wrongActionReply.Result == nil || wrongActionReply.Result.Outcome != "review_again" {
		t.Fatalf("wrong action confirm should review_again: %d %s", wrongActionRec.Code, wrongActionRec.Body.String())
	}

	prepRec = fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", ladderBody, withForm(info.Form))
	if err := json.Unmarshal(prepRec.Body.Bytes(), &prepReply); err != nil || prepReply.Preview == nil {
		t.Fatalf("re-prepare ladder: %s", prepRec.Body.String())
	}
	confRec := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", `{"action":"ladder"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm ladder = %d %s", confRec.Code, confRec.Body.String())
	}

	replayRec := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", `{"action":"ladder"}`, withForm(prepReply.Preview.Form))
	var replayReply panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replayReply) != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replayed confirm should review_again: %d %s", replayRec.Code, replayRec.Body.String())
	}

	loadedRoutes, err := config.LoadRoutes(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedRoutes.Routes) != 2 || loadedRoutes.Routes[0].ID != "std-codex-secret" || loadedRoutes.Routes[0].SwitchAt != 0.8 || !loadedRoutes.Routes[1].Disabled || loadedRoutes.Routes[1].SwitchAt != 0.7 {
		t.Fatalf("routes.yaml not updated as expected: %+v", loadedRoutes.Routes)
	}

	saPrep := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q,"allowance":150}`, fx.stdLoopKey), withForm(info.Form))
	var saReply panelChangeReply
	if saPrep.Code != http.StatusOK || json.Unmarshal(saPrep.Body.Bytes(), &saReply) != nil || saReply.Preview == nil {
		t.Fatalf("prepare send_allowance = %d %s", saPrep.Code, saPrep.Body.String())
	}
	saConf := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q}`, fx.stdLoopKey), withForm(saReply.Preview.Form))
	if saConf.Code != http.StatusOK || json.Unmarshal(saConf.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm send_allowance = %d %s", saConf.Code, saConf.Body.String())
	}
	cfgAfterSA, err := config.Load(fx.stdCfgPath)
	if err != nil || cfgAfterSA.Loop.Limits.MaxSends != 150 {
		t.Fatalf("max_sends after confirm: err=%v max=%d", err, cfgAfterSA.Loop.Limits.MaxSends)
	}

	tOffPrep := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", `{"action":"timing_off"}`, withForm(info.Form))
	var tReply panelChangeReply
	if tOffPrep.Code != http.StatusOK || json.Unmarshal(tOffPrep.Body.Bytes(), &tReply) != nil || tReply.Preview == nil {
		t.Fatalf("prepare timing_off = %d %s", tOffPrep.Code, tOffPrep.Body.String())
	}
	tOffConf := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", `{"action":"timing_off"}`, withForm(tReply.Preview.Form))
	if tOffConf.Code != http.StatusOK || json.Unmarshal(tOffConf.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm timing_off = %d %s", tOffConf.Code, tOffConf.Body.String())
	}
	sw, err := config.LoadTimingSwitch(fx.timingPath)
	if err != nil || !sw.Off {
		t.Fatalf("timing switch after timing_off: err=%v off=%v", err, sw.Off)
	}

	resPrep := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", fmt.Sprintf(`{"action":"set_timing_reserve","loop":%q,"reserve":35}`, fx.ownLoopKey), withForm(info.Form))
	if resPrep.Code != http.StatusOK || json.Unmarshal(resPrep.Body.Bytes(), &tReply) != nil || tReply.Preview == nil {
		t.Fatalf("prepare set_timing_reserve = %d %s", resPrep.Code, resPrep.Body.String())
	}
	resConf := fx.w.request(http.MethodPost, studioRoutesPrefix+"confirm", fmt.Sprintf(`{"action":"set_timing_reserve","loop":%q}`, fx.ownLoopKey), withForm(tReply.Preview.Form))
	if resConf.Code != http.StatusOK || json.Unmarshal(resConf.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm set_timing_reserve = %d %s", resConf.Code, resConf.Body.String())
	}
	cfgAfterRes, err := config.Load(fx.ownCfgPath)
	if err != nil || cfgAfterRes.Loop.Timing == nil || cfgAfterRes.Loop.Timing.Reserve != 0.35 {
		t.Fatalf("timing reserve after confirm: err=%v cfg=%+v", err, cfgAfterRes.Loop.Timing)
	}
}

func TestStudioRoutesLocalPersonOnlyGuards(t *testing.T) {
	secretThread := "thr_example_secret_routes"
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	for _, tc := range []struct {
		name         string
		allowChanges bool
		readOnly     bool
		caller       string
		supervised   bool
		person       bool
		filesServed  bool
		wantSubstr   string
	}{
		{name: "read_only", readOnly: true, wantSubstr: "read-only"},
		{name: "controls_only_person", allowChanges: false, person: true, wantSubstr: "--allow-changes"},
		{name: "bb_thread", allowChanges: true, caller: secretThread, person: false, wantSubstr: "BB thread"},
		{name: "supervised_loop", allowChanges: true, supervised: true, person: true, wantSubstr: "supervised loop"},
		{name: "studio_dir", allowChanges: true, person: false, filesServed: true, wantSubstr: "Finder"},
		{name: "non_person_session", allowChanges: true, person: false, wantSubstr: "Finder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := setupStudioRoutesFixture(t, tc.allowChanges, tc.readOnly, tc.person)
			if tc.filesServed {
				fx.w.h.state.filesServed = true
			}
			if !tc.readOnly {
				fx.w.h.changes.caller = tc.caller
				fx.w.h.changes.supervised = tc.supervised
				fx.w.h.changes.personSession = func(string) bool {
					if fx.w.h.state.filesServed {
						return false
					}
					return tc.person
				}
			}
			formVal := "placeholder-form"
			if !tc.readOnly {
				infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
				var info studioInfo
				if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
					t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body.String())
				}
				formVal = info.Form
			}
			for _, req := range []struct {
				path string
				body string
			}{
				{studioRoutesPrefix + "prepare", `{"action":"timing_off"}`},
				{studioRoutesPrefix + "confirm", `{"action":"timing_off"}`},
				{studioRoutesPrefix + "prepare", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q,"allowance":120}`, fx.stdLoopKey)},
				{studioRoutesPrefix + "confirm", fmt.Sprintf(`{"action":"set_send_allowance","loop":%q}`, fx.stdLoopKey)},
				{studioRoutesPrefix + "prepare", `{"action":"ladder","order":["std-codex-secret","std-claude-secret"]}`},
				{studioRoutesPrefix + "confirm", `{"action":"ladder"}`},
			} {
				rec := fx.w.request(http.MethodPost, req.path, req.body, withForm(formVal))
				body := rec.Body.String()
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s: status = %d, want 403 (%s)", req.path, rec.Code, body)
				}
				if !strings.HasPrefix(body, "refused:") || !strings.Contains(body, tc.wantSubstr) || strings.Contains(body, secretThread) {
					t.Fatalf("%s: unexpected 403 body: %q", req.path, body)
				}
			}
		})
	}
}

func TestStudioRoutesRemoteRedactsGetAndRefusesPost(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	h := newRemoteHarness(t)
	h.rs.studio.reader.directory = fx.regDir
	h.rs.studio.reader.accountsDir = fx.acctDir
	h.rs.studio.reader.now = func() time.Time { return fx.now }
	h.pairAndSignIn()

	getRec := h.do(http.MethodGet, "/api/v2/routes?identifiers=1", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("remote GET /api/v2/routes = %d %s", getRec.Code, getRec.Body.String())
	}
	var doc studioRoutes
	if err := json.Unmarshal(getRec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode remote routes: %v", err)
	}
	if doc.Identifiers || len(doc.Standard.Routes) != 2 || len(doc.Loops) != 2 {
		t.Fatalf("unexpected remote routes doc: identifiers=%v std=%d loops=%d", doc.Identifiers, len(doc.Standard.Routes), len(doc.Loops))
	}
	raw := getRec.Body.String()
	for _, secret := range []string{"std-claude-secret", "std-codex-secret", "own-backup-secret", fx.acctClaudeID, "grp-claude-alpha", "thr_example_std_secret", fx.regDir} {
		if strings.Contains(raw, secret) {
			t.Errorf("remote GET /api/v2/routes leaked %q", secret)
		}
	}

	prevRec := h.do(http.MethodGet, "/api/v2/routes/preview?scope=standard&limited=1&identifiers=1", nil, nil)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("remote GET /api/v2/routes/preview = %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prev studioRoutesPreview
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode remote preview: %v", err)
	}
	if prev.Identifiers || prev.Plan.Ladder[0].ID != "" || prev.Plan.Ladder[0].AccountHandle != "" {
		t.Fatalf("remote preview leaked identifiers: %+v", prev.Plan.Ladder[0])
	}

	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v2/routes", map[string]any{"action": "timing_off"}},
		{"/api/v2/routes/preview", map[string]any{"scope": "standard"}},
		{"/api/v2/routes/prepare", map[string]any{"action": "timing_off"}},
		{"/api/v2/routes/confirm", map[string]any{"action": "timing_off"}},
	} {
		rec := h.do(http.MethodPost, tc.path, tc.body, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s = %d, want 403 (%s)", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestStudioRoutesConcurrentRaceSafety(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	infoRec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body.String())
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			switch i % 3 {
			case 0:
				rec := fx.w.request(http.MethodGet, studioRoutesPath, "", nil)
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent GET routes = %d", rec.Code)
				}
			case 1:
				rec := fx.w.request(http.MethodGet, studioRoutesPreviewPath+"?scope=standard&limited=1", "", nil)
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent GET preview = %d", rec.Code)
				}
			case 2:
				rec := fx.w.request(http.MethodPost, studioRoutesPrefix+"prepare", `{"action":"timing_off"}`, func(r *http.Request) {
					r.Header.Set(panelFormHeader, info.Form)
				})
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent prepare = %d", rec.Code)
				}
			}
		}(i)
	}
	wg.Wait()
}
