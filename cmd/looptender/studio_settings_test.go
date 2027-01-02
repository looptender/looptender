package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

func TestStudioHostNoticeFormattingAndSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	admission.PinForTests(admission.Settings{DeferAt: "overloaded", Source: "default"})

	okHost := &hostStatus{
		Session: hostcheck.Session{Available: true, Keychain: hostcheck.OK, DNS: hostcheck.OK, Console: hostcheck.OK},
		Load:    hostcheck.Load{Level: hostcheck.LoadOK, Load1: 1.2, Cores: 8, PerCore: 0.15, MemoryFreePercent: 55},
	}
	okDisk := &diskSpaceStatus{Level: diskspace.OK, AvailableBytes: 80 << 30, TotalBytes: 256 << 30}
	got := buildStudioHostNotice(okHost, nil, okDisk, now)
	if got.Level != "ok" || got.Message != "" || len(got.Notices) != 0 || got.Session != "available" {
		t.Fatalf("ok host notice: %+v", got)
	}
	if raw, err := json.Marshal(got); err != nil || !strings.Contains(string(raw), `"notices":[]`) {
		t.Fatalf("expected empty notices array in JSON, err=%v raw=%s", err, raw)
	}
	if got.Load.MemoryFreePercent == nil || *got.Load.MemoryFreePercent != 55 {
		t.Fatalf("expected memoryFreePercent 55, got %+v", got.Load.MemoryFreePercent)
	}
	if got.Disk.Level != diskspace.OK || got.Disk.AvailableBytes != 80<<30 {
		t.Fatalf("ok disk: %+v", got.Disk)
	}

	noMemHost := &hostStatus{
		Session: hostcheck.Session{Available: true},
		Load:    hostcheck.Load{Level: hostcheck.LoadOverloaded, Load1: 36.0, Cores: 8, PerCore: 4.5, MemoryFreePercent: -1},
	}
	warn := buildStudioHostNotice(noMemHost, nil, okDisk, now)
	if warn.Level != "warning" || !warn.Load.Deferred || warn.Load.MemoryFreePercent != nil || !strings.Contains(warn.Message, "overloaded") {
		t.Fatalf("overloaded host notice: %+v", warn)
	}

	loops := []dockLoop{
		{
			Key:       "k-live",
			Name:      "example-live",
			State:     "supervising",
			DiskSpace: &dockDiskSpace{Level: diskspace.Critical, AvailableBytes: 50 << 20, TotalBytes: 20 << 30, Message: "leaked /private/secret/state/path"},
		},
		{
			Key:       "k-arch",
			Name:      "example-archived",
			State:     "archived",
			DiskSpace: &dockDiskSpace{Level: diskspace.Critical, AvailableBytes: 10 << 20, TotalBytes: 20 << 30, Message: "archived /private/other/path"},
		},
	}
	crit := buildStudioHostNotice(okHost, loops, okDisk, now)
	if crit.Level != "critical" || crit.Disk.Level != diskspace.Critical || crit.Disk.CriticalVolumes != 1 {
		t.Fatalf("critical disk notice: %+v", crit)
	}
	rawCrit, _ := json.Marshal(crit)
	if strings.Contains(string(rawCrit), "/private/") {
		t.Fatalf("host notice leaked filesystem path: %s", rawCrit)
	}

	snapWithHost := buildStudioSnapshot(dockReport{ReadAt: now, Complete: true, Host: okHost, Loops: loops}, "v0.5.0")
	if snapWithHost.Host == nil || snapWithHost.Host.Level != "critical" {
		t.Fatalf("snapshot host notice missing or wrong: %+v", snapWithHost.Host)
	}
	snapEmpty := buildStudioSnapshot(dockReport{ReadAt: now, Complete: true}, "v0.5.0")
	if snapEmpty.Host != nil {
		t.Fatalf("empty snapshot should omit host notice, got %+v", snapEmpty.Host)
	}
}

func TestTheLoadSentenceGivesMemoryOnceInPlainWords(t *testing.T) {
	l := hostcheck.Load{Level: hostcheck.LoadHigh, Load1: 20, Cores: 8, PerCore: 2.5, MemoryFreePercent: 76}
	if got := hostLoadSentence(l); got != "load 20.0 on 8 cores (2.5 per core), memory 76% free" {
		t.Errorf("sentence = %q", got)
	}
	l.MemoryFreePercent = -1
	if got := hostLoadSentence(l); got != "load 20.0 on 8 cores (2.5 per core)" {
		t.Errorf("sentence without memory = %q", got)
	}
}

func TestStudioSettingsGetAndSecretRedaction(t *testing.T) {
	w, d := newStudioWorld(t, "")
	d.panelDir = t.TempDir()
	tgDir := t.TempDir()
	w.h.studio.telegramDir = tgDir

	secretWebhook := "https://hooks.example.com/services/T00000000/B00000000/SUPERSECRETTOKEN123"
	secretToken := "999999:AAFakeSecretTelegramBotTokenXYZ"
	t.Setenv("LOOPTENDER_SLACK_WEBHOOK_URL", secretWebhook)

	loopDir := t.TempDir()
	cfgPath := filepath.Join(loopDir, "looptender.yaml")
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgYAML := `version: 1
loop:
  name: example-notified
  adapter: bb
  state_dir: ` + stateDir + `
  bb:
    thread: thr_secretthread99
  prompt: "Continue the loop."
  report:
    format: slack
    scheme: slack-webhook
    url_env: LOOPTENDER_SLACK_WEBHOOK_URL
    events:
      - await_user
      - handoff
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(d.directory, "example-notified", cfgPath, stateDir); err != nil {
		t.Fatal(err)
	}

	if err := telegram.SaveToken(tgDir, secretToken); err != nil {
		t.Fatal(err)
	}
	pairedAt := time.Now().UTC()
	if err := telegram.SavePairing(tgDir, telegram.PairingRecord{
		SchemaVersion: telegram.PairingSchemaVersion,
		Mode:          telegram.ModeAlerts,
		BotID:         7766554433,
		BotUsername:   "secret_bot_handle",
		AllowedUserID: 8877665544,
		AllowedChatID: 9988776655,
		PairedAt:      pairedAt,
		UpdatedAt:     pairedAt,
	}); err != nil {
		t.Fatal(err)
	}

	rec := w.request(http.MethodGet, studioSettingsPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: %d %s", rec.Code, rec.Body)
	}
	raw := rec.Body.String()
	for _, forbidden := range []string{
		secretWebhook,
		"SUPERSECRETTOKEN123",
		secretToken,
		"LOOPTENDER_SLACK_WEBHOOK_URL",
		"8877665544",
		"9988776655",
		"secret_owner_handle",
		"secret_bot_handle",
		"thr_secretthread99",
		loopDir,
		tgDir,
		d.panelDir,
	} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("GET api/v2/settings leaked %q in %s", forbidden, raw)
		}
	}

	var doc studioSettingsDocument
	studioValidateServed(t, "settingsDoc", rec.Body.Bytes())
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != studioSchemaVersion || doc.Remote || doc.CanEdit {
		t.Fatalf("unexpected header fields for non-person session: %+v", doc)
	}
	if doc.Identifiers.Shown || doc.Identifiers.DefaultShown || !doc.Identifiers.CanRequest || doc.Identifiers.QueryParam != "identifiers=1" {
		t.Fatalf("unexpected identifiers metadata: %+v", doc.Identifiers)
	}
	for _, path := range []string{
		"api/v2/snapshot", "api/v2/events", "api/v2/skills", "api/v2/schedules", "api/v2/routes",
		"api/v2/routes/preview", "api/v2/approvals", "api/v2/away", "api/v2/work/<key>/diagnostics",
		"api/v2/work/<key>/lanes/<lane>",
	} {
		if !slices.Contains(doc.Identifiers.AppliesTo, path) {
			t.Errorf("missing identifier scope %q", path)
		}
	}
	for _, detail := range []string{"this device's name", "Checkpoint & handoff", "saved PR", "prompt file paths", "account IDs even with identifiers hidden", "handoff", "question text", "person who can start Away", "already shows", "recorded transcript", "code changes", "route and account details", "personal session"} {
		if !strings.Contains(doc.Identifiers.WithheldSummary, detail) {
			t.Errorf("local Settings must disclose %q before identifiers are enabled", detail)
		}
	}
	if len(doc.Notifications.Kinds) != len(noticeKinds) {
		t.Fatalf("expected %d notice kinds, got %d", len(noticeKinds), len(doc.Notifications.Kinds))
	}
	if len(doc.Notifications.Channels) != 2 {
		t.Fatalf("expected 2 notification channels (device telegram + loop slack), got %+v", doc.Notifications.Channels)
	}
	if doc.Notifications.Channels[0].Scope != "device" || doc.Notifications.Channels[0].Preset != "telegram" || !doc.Notifications.Channels[0].Enabled {
		t.Fatalf("unexpected device channel: %+v", doc.Notifications.Channels[0])
	}
	if doc.Notifications.Channels[1].Scope != "loop" || doc.Notifications.Channels[1].Preset != "slack" || doc.Notifications.Channels[1].Loop != "example-notified" || len(doc.Notifications.Channels[1].Events) != 2 {
		t.Fatalf("unexpected loop channel: %+v", doc.Notifications.Channels[1])
	}

	recIDs := w.request(http.MethodGet, studioSettingsPath+"?identifiers=1", "", nil)
	if recIDs.Code != http.StatusOK {
		t.Fatalf("GET settings?identifiers=1: %d %s", recIDs.Code, recIDs.Body)
	}
	var docIDs studioSettingsDocument
	studioValidateServed(t, "settingsDoc", recIDs.Body.Bytes())
	if err := json.Unmarshal(recIDs.Body.Bytes(), &docIDs); err != nil {
		t.Fatal(err)
	}
	if docIDs.Identifiers.WithheldSummary != doc.Identifiers.WithheldSummary {
		t.Error("showing identifiers lost the disclosure")
	}
	if !docIDs.Identifiers.Shown || !docIDs.Identifiers.CanRequest {
		t.Fatalf("expected identifiers shown=true on ?identifiers=1, got %+v", docIDs.Identifiers)
	}

	postDirect := w.request(http.MethodPost, studioSettingsPath, `{}`, func(r *http.Request) {
		r.Header.Set(panelFormHeader, w.h.changes.prepareValue(w.session))
	})
	if postDirect.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST api/v2/settings expected 405, got %d %s", postDirect.Code, postDirect.Body)
	}
}

func TestStudioSettingsPrepareConfirmGuardsAndFlow(t *testing.T) {
	w, d := newStudioWorld(t, "")
	d.panelDir = t.TempDir()
	w.h.studio.telegramDir = t.TempDir()

	personSession, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	otherPersonSession, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	reqFor := func(sess, method, rest, body, form string) *httptest.ResponseRecorder {
		return w.request(method, rest, body, func(r *http.Request) {
			r.Header.Del("Cookie")
			r.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
			if form != "" {
				r.Header.Set(panelFormHeader, form)
			}
		})
	}

	getCtrl := reqFor(personSession, http.MethodGet, studioSettingsPath, "", "")
	var docCtrl studioSettingsDocument
	if err := json.Unmarshal(getCtrl.Body.Bytes(), &docCtrl); err != nil {
		t.Fatal(err)
	}
	if docCtrl.CanEdit {
		t.Fatalf("expected canEdit=false on controls-only panel")
	}
	ctrlPrep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	if ctrlPrep.Code != http.StatusForbidden || !strings.Contains(ctrlPrep.Body.String(), "--allow-changes") {
		t.Fatalf("controls-only prepare expected 403 with --allow-changes, got %d %s", ctrlPrep.Code, ctrlPrep.Body)
	}
	if readNotifyState(d.panelDir, dockNow).Kinds[noticeDisk] {
		t.Fatalf("controls-only panel must not mutate notify-settings.json")
	}

	w.h.changes.controlsOnly = false

	getPerson := reqFor(personSession, http.MethodGet, studioSettingsPath, "", "")
	var doc studioSettingsDocument
	if err := json.Unmarshal(getPerson.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.CanEdit {
		t.Fatalf("expected canEdit=true for local person session with --allow-changes")
	}

	nonPersonPrep := reqFor(w.session, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(w.session))
	if nonPersonPrep.Code != http.StatusForbidden {
		t.Fatalf("non-person prepare expected 403, got %d %s", nonPersonPrep.Code, nonPersonPrep.Body)
	}

	badCSRF := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, "wrong-token")
	if badCSRF.Code != http.StatusForbidden {
		t.Fatalf("bad CSRF prepare expected 403, got %d %s", badCSRF.Code, badCSRF.Body)
	}

	badBody := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true,"extra":1}`, w.h.changes.prepareValue(personSession))
	if badBody.Code != http.StatusBadRequest {
		t.Fatalf("unknown field prepare expected 400, got %d %s", badBody.Code, badBody.Body)
	}

	w.h.changes.caller = "thr_example123"
	bbPrep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	if bbPrep.Code != http.StatusForbidden {
		t.Fatalf("BB caller prepare expected 403, got %d %s", bbPrep.Code, bbPrep.Body)
	}
	w.h.changes.caller = ""

	w.h.changes.supervised = true
	supPrep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	if supPrep.Code != http.StatusForbidden {
		t.Fatalf("supervised prepare expected 403, got %d %s", supPrep.Code, supPrep.Body)
	}
	w.h.changes.supervised = false

	w.h.state.filesServed = true
	dirPrep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	if dirPrep.Code != http.StatusForbidden {
		t.Fatalf("--studio-dir prepare expected 403, got %d %s", dirPrep.Code, dirPrep.Body)
	}
	w.h.state.filesServed = false

	savedChanges := w.h.changes
	w.h.changes = nil
	roPrep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, "any-token")
	if roPrep.Code != http.StatusForbidden {
		t.Fatalf("read-only prepare expected 403, got %d %s", roPrep.Code, roPrep.Body)
	}
	w.h.changes = savedChanges

	prep := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	if prep.Code != http.StatusOK {
		t.Fatalf("person prepare expected 200, got %d %s", prep.Code, prep.Body)
	}
	var prepReply panelChangeReply
	if err := json.Unmarshal(prep.Body.Bytes(), &prepReply); err != nil || prepReply.Preview == nil || prepReply.Preview.Form == "" {
		t.Fatalf("unexpected prepare reply: %s", prep.Body)
	}

	crossSess := reqFor(otherPersonSession, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"set_notification_kind"}`, prepReply.Preview.Form)
	var crossReply panelChangeReply
	if err := json.Unmarshal(crossSess.Body.Bytes(), &crossReply); err != nil || crossReply.Result == nil || crossReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-session confirm expected review_again, got %s", crossSess.Body)
	}

	prep2 := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`, w.h.changes.prepareValue(personSession))
	var prepReply2 panelChangeReply
	if err := json.Unmarshal(prep2.Body.Bytes(), &prepReply2); err != nil || prepReply2.Preview == nil {
		t.Fatalf("second prepare failed: %s", prep2.Body)
	}

	conf := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"set_notification_kind"}`, prepReply2.Preview.Form)
	if conf.Code != http.StatusOK {
		t.Fatalf("confirm expected 200, got %d %s", conf.Code, conf.Body)
	}
	var confReply panelChangeReply
	if err := json.Unmarshal(conf.Body.Bytes(), &confReply); err != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("unexpected confirm reply: %s", conf.Body)
	}
	if !readNotifyState(d.panelDir, dockNow).Kinds[noticeDisk] {
		t.Fatalf("expected disk notification kind to be enabled after confirm")
	}

	replay := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"set_notification_kind"}`, prepReply2.Preview.Form)
	var replayReply panelChangeReply
	if err := json.Unmarshal(replay.Body.Bytes(), &replayReply); err != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replay confirm expected review_again, got %s", replay.Body)
	}

	prepQuiet := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_quiet_notifications","enabled":true}`, w.h.changes.prepareValue(personSession))
	var quietReply panelChangeReply
	if err := json.Unmarshal(prepQuiet.Body.Bytes(), &quietReply); err != nil || quietReply.Preview == nil {
		t.Fatalf("quiet prepare failed: %s", prepQuiet.Body)
	}
	confQuiet := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"set_quiet_notifications"}`, quietReply.Preview.Form)
	var confQuietReply panelChangeReply
	if err := json.Unmarshal(confQuiet.Body.Bytes(), &confQuietReply); err != nil || confQuietReply.Result == nil || confQuietReply.Result.Outcome != "done" {
		t.Fatalf("quiet confirm failed: %s", confQuiet.Body)
	}
	stAfterQuiet := readNotifyState(d.panelDir, dockNow)
	if !studioNotifyIsQuiet(stAfterQuiet) || !stAfterQuiet.Kinds[noticeNeedsYou] || stAfterQuiet.Kinds[noticeLimit] || stAfterQuiet.Kinds[noticeDisk] {
		t.Fatalf("expected quiet state with only needs_you on, got %+v", stAfterQuiet.Kinds)
	}

	prepStale := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"prepare", `{"action":"set_browser_notifications","enabled":true}`, w.h.changes.prepareValue(personSession))
	var staleReply panelChangeReply
	if err := json.Unmarshal(prepStale.Body.Bytes(), &staleReply); err != nil || staleReply.Preview == nil {
		t.Fatalf("browser prepare failed: %s", prepStale.Body)
	}
	if err := setNotify(d.panelDir, noticeHold, nil, true, dockNow); err != nil {
		t.Fatal(err)
	}
	confStale := reqFor(personSession, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"set_browser_notifications"}`, staleReply.Preview.Form)
	var confStaleReply panelChangeReply
	if err := json.Unmarshal(confStale.Body.Bytes(), &confStaleReply); err != nil || confStaleReply.Result == nil || confStaleReply.Result.Outcome != "review_again" {
		t.Fatalf("stale confirm expected review_again, got %s", confStale.Body)
	}
}

func TestStudioSettingsRemoteReadOnlyAndRedacted(t *testing.T) {
	h := newRemoteHarness(t)
	h.rs.studio.telegramDir = t.TempDir()
	h.pairAndSignIn()

	wGet := h.do(http.MethodGet, "/api/v2/settings", nil, nil)
	if wGet.Code != http.StatusOK {
		t.Fatalf("remote GET /api/v2/settings: %d %s", wGet.Code, wGet.Body)
	}
	var doc studioSettingsDocument
	if err := json.Unmarshal(wGet.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.Remote || doc.CanEdit || doc.Identifiers.Shown || doc.Identifiers.CanRequest || len(doc.Identifiers.AppliesTo) != 0 {
		t.Fatalf("unexpected remote settings doc: %+v", doc)
	}

	wGetIDs := h.do(http.MethodGet, "/api/v2/settings?identifiers=1", nil, nil)
	if wGetIDs.Code != http.StatusOK {
		t.Fatalf("remote GET /api/v2/settings?identifiers=1: %d %s", wGetIDs.Code, wGetIDs.Body)
	}
	var docIDs studioSettingsDocument
	if err := json.Unmarshal(wGetIDs.Body.Bytes(), &docIDs); err != nil {
		t.Fatal(err)
	}
	summary := doc.Identifiers.WithheldSummary
	for _, detail := range []string{"recorded transcript", "code changes", "route and account details", "identifiers hidden"} {
		if !strings.Contains(summary, detail) {
			t.Errorf("remote Settings must disclose %q", detail)
		}
	}
	if strings.Contains(summary, "transcripts are never returned") || docIDs.Identifiers.WithheldSummary != summary {
		t.Errorf("remote Settings must disclose transcript access with either query: %q", summary)
	}
	if docIDs.Identifiers.Shown || docIDs.Identifiers.CanRequest {
		t.Fatalf("remote session must keep identifiers withheld and canRequest=false, got %+v", docIDs.Identifiers)
	}

	for _, path := range []string{"/api/v2/settings", "/api/v2/settings/prepare", "/api/v2/settings/confirm"} {
		wPost := h.do(http.MethodPost, path, map[string]any{"action": "set_quiet_notifications", "enabled": true}, nil)
		if wPost.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s expected 403, got %d %s", path, wPost.Code, wPost.Body)
		}
	}
}

func TestStudioSettingsActiveLoopDiskConsistency(t *testing.T) {
	w, d := newStudioWorld(t, "")
	d.panelDir = t.TempDir()
	w.h.studio.telegramDir = t.TempDir()

	loopDir := t.TempDir()
	stateDir := filepath.Join(loopDir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(loopDir, "looptender.yaml")
	if err := os.WriteFile(cfgPath, []byte("version: 1\nloop:\n  name: example-disk\n  adapter: bb\n  state_dir: "+stateDir+"\n  bb:\n    thread: thr_example99\n  prompt: Continue.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(d.directory, "example-disk", cfgPath, stateDir); err != nil {
		t.Fatal(err)
	}

	prevMeasure := diskspace.Measure
	diskspace.Measure = func(path string) (diskspace.Reading, error) {
		if path == stateDir {
			return diskspace.Reading{Available: 50 << 20, Total: 20 << 30}, nil
		}
		return diskspace.Reading{Available: 80 << 30, Total: 256 << 30}, nil
	}
	t.Cleanup(func() { diskspace.Measure = prevMeasure })

	rec := w.request(http.MethodGet, studioSettingsPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings: %d %s", rec.Code, rec.Body)
	}
	var doc studioSettingsDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Host.Level != "critical" || doc.Host.Disk.Level != diskspace.Critical || doc.Host.Disk.CriticalVolumes != 1 {
		t.Fatalf("expected active loop critical disk in settings host notice, got %+v", doc.Host)
	}
	if strings.Contains(rec.Body.String(), stateDir) {
		t.Fatalf("settings leaked stateDir path: %s", rec.Body.String())
	}
}
