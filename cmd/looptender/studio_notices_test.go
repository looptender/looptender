package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

func everyNotice(t *testing.T) []panelNotice {
	t.Helper()
	loops := allKindsLoops(noticeNow.Add(-20 * time.Minute))
	add := func(key string, change func(*dockLoop)) {
		l := noticeLoop(key, "example-"+key)
		change(&l)
		loops = append(loops, l)
	}
	step := func(s state.ModelStep) func(*dockLoop) {
		s.At, s.ResetsAt = noticeNow.Add(-time.Hour), noticeNow.Add(time.Hour)
		return func(l *dockLoop) { l.ModelStep = &modelStepView{InForce: &s} }
	}
	add("l20", step(state.ModelStep{}))
	add("l21", step(state.ModelStep{Failed: true}))
	add("l22", step(state.ModelStep{StoodDown: true, StoodDownAt: noticeNow}))
	add("l23", step(state.ModelStep{StoodDown: true, StoodDownAt: noticeNow, StoodDownWhy: "looptender could not confirm the conversation's model"}))
	add("l32", func(l *dockLoop) {
		l.QuietLoop = &quietLoopOut{Since: noticeNow.Add(-3 * time.Hour), words: "a message is queued on the conversation and has not been taken up", action: "Open the conversation and send or delete the queued message."}
	})
	add("l33", step(state.ModelStep{NoReset: true}))
	add("l34", step(state.ModelStep{NoReset: true, Failed: true}))
	add("l35", step(state.ModelStep{SetBackError: "the loop was paused, stopped or held while this check ran"}))
	add("l36", step(state.ModelStep{SetBackError: "the change to claude-sonnet-example failed", SetBack: &state.ModelSetBack{Model: "claude-opus-example", Effort: "low", On: "claude-sonnet-example", OnEffort: "high"}}))
	add("l37", func(l *dockLoop) {
		l.FormatChanges = []state.FormatChange{{App: "codex", Version: "1.2.3", Source: "codex_events", Kind: "field", Key: "missing.turn.completed.usage", FirstAt: noticeNow, LastAt: noticeNow}}
	})
	add("l24", func(l *dockLoop) { l.Waiting = &dockWaiting{Kind: "checks"} })
	add("l25", func(l *dockLoop) { l.Waiting = &dockWaiting{Kind: "held", Reason: "private hold note"} })
	add("l26", func(l *dockLoop) { l.State, l.Away = "waiting_on_limit", &dockAway{} })
	add("l27", func(l *dockLoop) { l.CheckedBy.Kind = "stopped" })
	add("l28", func(l *dockLoop) { l.CheckedBy.Kind = "service_stopped" })
	add("l29", func(l *dockLoop) {
		l.DiskSpace = &dockDiskSpace{Level: "critical", Message: "/private/example/state"}
	})
	add("l30", func(l *dockLoop) { l.Limits = []dockLimit{{Label: "Deadline", Reached: true}} })
	add("l31", func(l *dockLoop) {
		l.State = "waiting_on_limit"
		l.UsageLimit = &usageLimitStatus{Window: "weekly", WindowKey: "seven_day", Words: "weekly limit (all models)", ResetsAt: noticeNow.Add(time.Hour), OtherAccounts: 1, Actions: []usageAction{{Kind: "login_bb_directory"}}}
	})
	ns := reportNotices(loops, []dockNeed{{Key: "l1"}, {Key: "l24"}, {Key: "l25"}}, noticeNow)
	ns = append(ns, hostNotices(&hostStatus{Load: hostcheck.Load{Level: hostcheck.LoadOverloaded, Load1: 40, Cores: 8, PerCore: 5, MemoryFreePercent: -1}}, noticeNow)...)
	ns = append(ns, routerNotices(&routerSummary{DirectCount: 1, directAt: noticeNow.Add(-time.Minute)})...)
	ns = append(ns, telegramHostNotices(telegram.NoticeState{State: telegram.NoticesPairingMissing}, noticeNow)...)
	dir := t.TempDir()
	history, err := json.Marshal(report.DeliveryHistory{SchemaVersion: 1, NextSequence: 2, Records: []report.Delivery{{Sequence: 1, Event: "await_user", StartedAt: noticeNow, UpdatedAt: noticeNow, Outcome: "setup_failed", Receipt: "unverified", Attempts: []report.Attempt{}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report.DeliveryFile), history, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Loop.StateDir, cfg.Loop.Report = dir, &config.Report{Format: "telegram"}
	tg := telegramLoopNotices([]dockLoop{noticeLoop("l40", "example-l40")}, map[string]*config.Config{"l40": cfg}, noticeNow)
	if len(tg) != 1 {
		t.Fatalf("no loop notice about Telegram: %+v", tg)
	}
	return append(ns, tg...)
}

func studioNoticesServed(t *testing.T, r dockReport) []studioNotice {
	t.Helper()
	body, err := json.Marshal(buildStudioSnapshot(r, "v0.5.0"))
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "snapshot", body)
	return noticesIn(t, body)
}

func noticesIn(t *testing.T, body []byte) []studioNotice {
	t.Helper()
	var doc struct {
		Notices *[]studioNotice `json:"notices"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Notices == nil {
		t.Fatalf("the snapshot carries no notices list: %s", clip(string(body), 400))
	}
	return *doc.Notices
}

func requireOnlyNamesDiffer(t *testing.T, named, unnamed []studioNotice) {
	t.Helper()
	if len(named) != len(unnamed) {
		t.Fatalf("%d notices with identifiers, %d without", len(named), len(unnamed))
	}
	for i, n := range named {
		u := unnamed[i]
		if n.Loop == "" {
			if !reflect.DeepEqual(n, u) || n.Name != "" {
				t.Errorf("a device notice changes with identifiers: %+v %+v", n, u)
			}
			continue
		}
		if n.Name == "" || !strings.Contains(n.Text, n.Name) {
			t.Errorf("not named with identifiers: %+v", n)
		}
		for what, got := range map[string][2]string{"text": {u.Text, n.Text}, "end text": {u.EndText, n.EndText}} {
			if want := strings.ReplaceAll(got[1], n.Name, "a loop"); !strings.EqualFold(got[0], want) {
				t.Errorf("%s %s: %q, want %q", n.ID, what, got[0], want)
			}
		}
		if u.Text != "" && !strings.Contains(u.Text, "A loop") && !strings.Contains(u.Text, " a loop") {
			t.Errorf("%s: %q", n.ID, u.Text)
		}
		raw, _ := json.Marshal(u)
		if strings.Contains(string(raw), n.Name) || strings.Contains(string(raw), `"name"`) {
			t.Errorf("named without identifiers: %s", raw)
		}
		n.Name, n.Text, n.EndText = u.Name, u.Text, u.EndText
		if !reflect.DeepEqual(n, u) {
			t.Errorf("more than the wording changes with identifiers: %+v %+v", named[i], u)
		}
	}
}

func TestStudioNoticesNameLoopsOnlyWithIdentifiers(t *testing.T) {
	all := everyNotice(t)
	named := studioNoticesServed(t, dockReport{ReadAt: noticeNow, Complete: true, Identifiers: true, Notices: all})
	unnamed := studioNoticesServed(t, dockReport{ReadAt: noticeNow, Complete: true, Notices: all})
	if len(named) != len(all) {
		t.Fatalf("%d of %d notices served", len(named), len(all))
	}
	requireOnlyNamesDiffer(t, named, unnamed)
	raw, _ := json.Marshal(named)
	for _, bad := range []string{"/private", "hold note"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("a notice carries %q: %s", bad, raw)
		}
	}

	slug := noticeLoop("l1", "bb-thr-ab12cd34ef")
	slug.LanesFailed = "1 lane failed"
	got := studioNoticesServed(t, dockReport{ReadAt: noticeNow, Identifiers: true, Notices: reportNotices([]dockLoop{slug}, nil, noticeNow)})
	if len(got) != 1 || got[0].Name != "" || got[0].Text != "A loop has a failed lane." {
		t.Errorf("a loop named after its thread: %+v", got)
	}
}

func TestStudioNoticesMostSevereFirstAndAtMost64(t *testing.T) {
	if got := studioNoticesServed(t, dockReport{ReadAt: noticeNow, Complete: true}); len(got) != 0 {
		t.Errorf("no notices: %+v", got)
	}
	var many []panelNotice
	for i := range 70 {
		many = append(many, panelNotice{ID: fmt.Sprintf("host.computer.%d", i), Kind: noticeHost, Severity: sevInfo, Text: "Example.", Group: "host", GroupText: "Example.", Since: noticeNow.Add(time.Duration(i) * time.Minute)})
	}
	many[3].Severity, many[5].Severity, many[4].Severity = sevUrgent, sevHigh, sevHigh
	before := slices.Clone(many)
	got := studioNoticesServed(t, dockReport{ReadAt: noticeNow, Complete: true, Notices: many})
	var ids []string
	for _, n := range got[:min(4, len(got))] {
		ids = append(ids, n.ID)
	}
	if want := []string{"host.computer.3", "host.computer.5", "host.computer.4", "host.computer.69"}; len(got) != 64 || !slices.Equal(ids, want) {
		t.Errorf("%d notices starting %v, want 64 starting %v", len(got), ids, want)
	}
	if !reflect.DeepEqual(many, before) {
		t.Error("the shared list was reordered")
	}
}

func TestStudioNoticeKindsAreAllInSettings(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	var settings studioSettingsDocument
	if err := json.Unmarshal(w.mustGet(t, studioSettingsPath), &settings); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(settings.Identifiers.WithheldSummary, "Recent notices and this browser’s notifications then name their loops.") {
		t.Errorf("Settings does not say that notices name loops: %s", settings.Identifiers.WithheldSummary)
	}
	listed := map[string]bool{}
	for _, k := range settings.Notifications.Kinds {
		listed[k.Kind] = false
	}
	for _, n := range studioNoticesServed(t, dockReport{ReadAt: noticeNow, Notices: everyNotice(t)}) {
		if _, ok := listed[n.Kind]; !ok {
			t.Errorf("%s is not a kind in Settings", n.Kind)
		}
		listed[n.Kind] = true
	}
	for kind, made := range listed {
		if !made {
			t.Errorf("no notice of kind %s was made, so it was not checked", kind)
		}
	}
}

func TestStudioServesTheSameNoticesAcrossReadsAndToARemoteSession(t *testing.T) {
	w, d := newStudioWorld(t, "")
	read := func(query string) []studioNotice {
		t.Helper()
		w.h.studio.forget()
		body := w.mustGet(t, studioSnapshotPath+query)
		studioValidateServed(t, "snapshot", body)
		return noticesIn(t, body)
	}
	named, unnamed := read("?identifiers=1"), read("")
	if len(named) < 5 {
		t.Fatalf("too few notices to show anything: %+v", named)
	}
	requireOnlyNamesDiffer(t, named, unnamed)
	classic := d.read(t.Context(), false).Notices
	ids := func(ns []studioNotice) (out []string) {
		for _, n := range ns {
			out = append(out, n.ID)
		}
		return out
	}
	var want []string
	for _, n := range classic {
		want = append(want, n.ID)
	}
	slices.Sort(want)
	if got := ids(unnamed); !slices.Equal(slices.Sorted(slices.Values(got)), want) {
		t.Errorf("Studio's notices %v are not the classic page's %v", got, want)
	}

	h := newRemoteHarness(t)
	var err error
	if h.rs, err = newRemoteServer(t.Context(), h.svc, h.tr, d.directory, d, dockDefaultRefresh, time.Now); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodGet, "/"+studioSnapshotPath, nil, nil); rec.Code == http.StatusOK {
		t.Errorf("the snapshot is served before sign-in: %d", rec.Code)
	}
	h.pairAndSignIn()
	for _, query := range []string{"", "?identifiers=1"} {
		rec := h.do(http.MethodGet, "/"+studioSnapshotPath+query, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("remote snapshot%s = %d %s", query, rec.Code, clip(rec.Body.String(), 200))
		}
		studioValidateServed(t, "snapshot", rec.Body.Bytes())
		if got := noticesIn(t, rec.Body.Bytes()); !reflect.DeepEqual(got, unnamed) {
			t.Errorf("remote notices%s: %+v, want %+v", query, got, unnamed)
		}
	}

	later := dockNow.Add(3 * time.Minute)
	d.now = func() time.Time { return later }
	if got := ids(read("")); !slices.Equal(got, ids(unnamed)) {
		t.Errorf("ids moved between reads: %v then %v", ids(unnamed), got)
	}
}
