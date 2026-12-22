//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestTheDefaultPanelPausesStopsAndResumesOnly(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	w := newPanelControlsWorld(t)
	if !w.rec.Controls || w.rec.Changes {
		t.Fatalf("%+v", w.rec)
	}
	_, body := dockRequest(t, http.MethodGet, w.page+dockServerPath, withCookie(w.cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if served.Changes != "on" || served.Form == "" || served.RouteChanges != "" || served.AccountQuota || served.AccountSelectionReview || served.AccountCheck || served.AccountRemove || served.SendAllowanceEdit || len(served.AccountConnectProviders) != 0 ||
		!strings.HasPrefix(served.ChangesText.render(dockNow), "Pause, stop and resume allowed for") || !strings.Contains(served.ChangesText.render(dockNow), "need looptender panel --allow-changes") {
		t.Fatalf("served: %s", body)
	}
	e := w.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	for _, action := range []string{"pause", "resume"} {
		_, p := w.post(t, key, "prepare", w.form, `{"action":"`+action+`"}`, nil)
		if p.Preview == nil {
			t.Fatalf("%s: no review: %+v", action, p)
		}
		_, r := w.post(t, key, "confirm", p.Preview.Form, `{"action":"`+action+`"}`, nil)
		if r.Result == nil || r.Result.Outcome != "done" {
			t.Fatalf("%s: %+v", action, r.Result)
		}
	}
	if c := controlOf(t, e); c.Paused {
		t.Fatalf("not resumed: %+v", c)
	}
	if resp, p := w.post(t, key, "prepare", w.form, `{"action":"replace_build"}`, nil); resp.StatusCode == http.StatusOK || p.Preview != nil {
		t.Fatalf("build replacement offered: %d %+v", resp.StatusCode, p)
	}
	for _, prefix := range []string{panelRoutesPrefix, panelAccountConnectPrefix, panelAccountSelectionPrefix, panelAccountQuotaPrefix, panelAccountCheckPrefix, panelAccountRemovePrefix, panelSendAllowancePrefix} {
		req, _ := http.NewRequest(http.MethodPost, w.page+prefix+"x/prepare", strings.NewReader(`{}`))
		req.Header.Set("Origin", w.origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(panelFormHeader, w.form)
		req.AddCookie(w.cookie)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d", prefix, resp.StatusCode)
		}
	}
	_, page := dockRequest(t, http.MethodGet, w.page+dockAPIPath, withCookie(w.cookie))
	if strings.Contains(page, `"action":"replace_build"`) {
		t.Fatal("the default panel offered a build replacement")
	}
}

func TestTheDefaultPanelRefusesTheSupervisedSessionsOwnResume(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	w := newPanelControlsWorld(t)
	e := w.entry(t, "docs-site-refresh")
	if _, err := control.Update(e.StateDir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	t.Setenv(control.SupervisedLoopVar, e.StateDir)
	_, p := w.post(t, dockKey(e.ID), "prepare", w.form, `{"action":"resume"}`, nil)
	if p.Preview != nil || p.Result == nil || p.Result.Text != panelSupervisedSession+" Nothing was changed." {
		t.Fatalf("%+v", p)
	}
	if !controlOf(t, e).Paused {
		t.Fatal("the hold was lifted")
	}
	if panelCallerKind() != "agent" || panelCallerHash() == "" {
		t.Fatalf("%s %q", panelCallerKind(), panelCallerHash())
	}
	if address, err := panelRequestOpening(context.Background(), w.dir, w.rec, "", false); err == nil || address != "" {
		t.Fatalf("a supervised process opened a person's panel: %s %v", address, err)
	}
	found := false
	for _, kv := range panelServerEnvironment() {
		found = found || kv == control.SupervisedLoopVar+"="+e.StateDir
	}
	if !found {
		t.Fatal("the panel's environment drops the supervised-loop marker")
	}
}

func TestOpeningThePanelAgainStrengthensItsMode(t *testing.T) {
	w := newPanelProcessWorld(t)
	w.env = append(w.env, "BB_THREAD_ID=")
	if code, out, errs := w.open("--read-only", "--no-open"); code != exitOK || strings.Contains(out, "can pause") {
		t.Fatalf("read-only: %d %s %s", code, out, errs)
	}
	ro := w.record()
	if ro.mode() != panelReadOnly {
		t.Fatalf("%+v", ro)
	}
	code, out, errs := w.open("--no-open")
	if code != exitOK || !strings.Contains(out, "Restarted the running panel") || !strings.Contains(out, "The page can pause, stop and resume loops") {
		t.Fatalf("default: %d %s %s", code, out, errs)
	}
	ctl := w.record()
	if ctl.mode() != panelControlsMode || ctl.Instance == ro.Instance {
		t.Fatalf("%+v", ctl)
	}
	if code, out, errs := w.open("--allow-changes", "--no-open"); code != exitOK || !strings.Contains(out, "Restarted the running panel") {
		t.Fatalf("all changes: %d %s %s", code, out, errs)
	}
	full := w.record()
	if full.mode() != panelFullMode || full.Instance == ctl.Instance {
		t.Fatalf("%+v", full)
	}
	if code, out, errs := w.open("--no-open"); code != exitOK || strings.Contains(out, "Restarted") {
		t.Fatalf("default on a full panel: %d %s %s", code, out, errs)
	}
	if w.record() != full {
		t.Fatal("the default replaced a panel that allows every change")
	}
	if code, _, errs := w.open("--read-only", "--no-open"); code != exitFailed || !strings.Contains(errs, "stop first to open a read-only one") {
		t.Fatalf("read-only on a full panel: %d %s", code, errs)
	}
	if code, _, errs := w.open("--read-only", "--allow-changes", "--no-open"); code != exitUsage {
		t.Fatalf("both flags: %d %s", code, errs)
	}
	if code, out, _ := w.run("panel", "status", "--json", "--panel-directory", w.dir); code != exitOK || !strings.Contains(out, `"mode":"all"`) {
		t.Fatalf("status: %d %s", code, out)
	}
}

func TestOpeningStudioWithAllowChangesUpgradesRunningControlsPanel(t *testing.T) {
	w := newPanelProcessWorld(t)
	w.env = append(w.env, "BB_THREAD_ID=")
	if code, out, errs := w.open("--studio", "--no-open"); code != exitOK || !strings.Contains(out, "The page can pause, stop and resume loops") {
		t.Fatalf("controls studio: %d %s %s", code, out, errs)
	}
	ctl := w.record()
	if ctl.mode() != panelControlsMode {
		t.Fatalf("expected controls mode, got %+v", ctl)
	}
	if code, out, errs := w.open("--allow-changes", "--studio", "--no-open"); code != exitOK || !strings.Contains(out, "Restarted the running panel") || !strings.Contains(out, "Changes are allowed from the page") {
		t.Fatalf("upgrade studio: %d %s %s", code, out, errs)
	}
	full := w.record()
	if full.mode() != panelFullMode || full.Instance == ctl.Instance {
		t.Fatalf("expected upgraded full mode, got %+v", full)
	}
	if code, out, errs := w.open("--allow-changes", "--studio", "--no-open"); code != exitOK || strings.Contains(out, "Restarted") {
		t.Fatalf("reuse full studio: %d %s %s", code, out, errs)
	}
	if w.record() != full {
		t.Fatalf("expected full-mode studio panel to be reused")
	}
	if code, out, _ := w.run("panel", "status", "--json", "--panel-directory", w.dir); code != exitOK || !strings.Contains(out, `"mode":"all"`) {
		t.Fatalf("status: %d %s", code, out)
	}
}

func TestMenuLoopOpeningsUpgradeAControlsPanelAndReuseAFullOne(t *testing.T) {
	w := newPanelProcessWorld(t)
	w.env = append(w.env, "BB_THREAD_ID=", "LOOPTENDER_SUPERVISED_LOOP=", "KEEPGOING_SUPERVISED_LOOP=")
	const loop = "docs-site-refresh"
	if code, out, errs := w.open("--loop", loop, "--no-open"); code != exitOK || w.record().mode() != panelControlsMode {
		t.Fatalf("a notice opening: %d %s %s", code, out, errs)
	}
	code, out, errs := w.open("--allow-changes", "--studio", "--loop", loop, "--work", "--no-open")
	if code != exitOK || !strings.Contains(out, "Restarted the running panel") {
		t.Fatalf("a clicked lanes row: %d %s %s", code, out, errs)
	}
	full := w.record()
	if full.mode() != panelFullMode {
		t.Fatalf("a clicked lanes row opened mode %d", full.mode())
	}
	for _, args := range [][]string{{"--allow-changes", "--studio", "--loop", loop, "--no-open"}, {"--loop", loop, "--no-open"}} {
		if code, out, errs := w.open(args...); code != exitOK || strings.Contains(out, "Restarted") || w.record() != full {
			t.Fatalf("%v did not reuse the running panel: %d %s %s", args, code, out, errs)
		}
	}
}

func TestDefaultPanelAndClientArchiveAndUnarchiveAfterReview(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	w := newPanelControlsWorld(t)
	e := w.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)

	_, archPrep := w.post(t, key, "prepare", w.form, `{"action":"archive"}`, nil)
	if archPrep.Preview == nil || archPrep.Preview.Action != "archive" || archPrep.Preview.Confirm != "Archive docs-site-refresh" {
		t.Fatalf("archive prepare: %+v", archPrep)
	}
	var previewText strings.Builder
	for _, line := range archPrep.Preview.Lines {
		previewText.WriteString(line.render(dockNow))
		previewText.WriteByte('\n')
	}
	if !strings.Contains(previewText.String(), "No files or records are deleted") || !strings.Contains(previewText.String(), "Unarchive") {
		t.Fatalf("archive preview text missing explanation: %s", previewText.String())
	}
	if resp, gp := w.post(t, panelGroupKey, "prepare", w.form, `{"action":"archive"}`, nil); resp.StatusCode == http.StatusOK && (gp.Preview != nil || gp.Result == nil || gp.Result.Outcome != "refused") {
		t.Fatalf("group archive not refused: %d %+v", resp.StatusCode, gp)
	}
	seedPersonClaim(t, e.StateDir)
	_, archDone := w.post(t, key, "confirm", archPrep.Preview.Form, `{"action":"archive"}`, nil)
	if archDone.Result == nil || archDone.Result.Outcome != "done" || !strings.Contains(archDone.Result.Text, "Archived") {
		t.Fatalf("archive confirm: %+v", archDone.Result)
	}
	claimReleasedByArchive(t, e.StateDir)
	if arch, err := control.LoadArchive(e.StateDir); err != nil || arch == nil {
		t.Fatalf("expected archive record on disk: arch=%+v err=%v", arch, err)
	}
	if !controlOf(t, e).Paused {
		t.Fatalf("expected supervising loop to be paused when archived: %+v", controlOf(t, e))
	}

	regDir := filepath.Join(w.root, "registry")
	var listJSON panelList
	code, listOut, listErr := runWith("panel", "list", "--json", "--directory", regDir, "--offline")
	if code != exitOK || json.Unmarshal([]byte(listOut), &listJSON) != nil {
		t.Fatalf("panel list: code=%d err=%s out=%s", code, listErr, listOut)
	}
	var found *panelListLoop
	for i := range listJSON.Loops {
		if listJSON.Loops[i].Key == key {
			found = &listJSON.Loops[i]
		}
	}
	if found == nil || found.State != "archived" || strings.Join(found.Can, ",") != "unarchive" {
		t.Fatalf("archived loop row: %+v", found)
	}

	var rev clientReviewReply
	code, revOut, revErr := runWith("client", "review", "unarchive", "--loop", key, "--directory", regDir, "--json")
	if code != exitOK || json.Unmarshal([]byte(revOut), &rev) != nil || rev.Preview == nil || rev.Preview.Action != "unarchive" {
		t.Fatalf("client review unarchive: code=%d err=%s out=%s", code, revErr, revOut)
	}
	var app clientReviewReply
	code, appOut, appErr := runWith("client", "apply", "unarchive", "--loop", key, "--expect", rev.Preview.Expect, "--directory", regDir, "--json")
	if code != exitOK || json.Unmarshal([]byte(appOut), &app) != nil || app.Result == nil || app.Result.Outcome != "done" {
		t.Fatalf("client apply unarchive: code=%d err=%s out=%s", code, appErr, appOut)
	}
	if arch, err := control.LoadArchive(e.StateDir); err != nil || arch != nil {
		t.Fatalf("expected archive record removed: arch=%+v err=%v", arch, err)
	}
	if !controlOf(t, e).Paused {
		t.Fatalf("unarchive should leave holds intact without resuming: %+v", controlOf(t, e))
	}
}
