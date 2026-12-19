package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func setupStudioPauseUsageFixture(t *testing.T, allowChanges, person bool) (studioWorld, string, string, string, time.Time) {
	t.Helper()
	w, acctDir, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, allowChanges, person)
	now := w.h.changes.reader.clock()
	w.h.changes.now = func() time.Time { return now }
	env := os.Environ()
	w.h.changes.quotaEnv = env

	cat, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	codexID := accountOrderResolve(cat, hCodex)
	if codexID == "" {
		t.Fatalf("resolve %q failed", hCodex)
	}
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		for i := range f.Entries {
			if f.Entries[i].ID == codexID {
				f.Entries[i] = accounts.Revise(*f, f.Entries[i], f.Entries[i], "person", now, env)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := setAccountUsagePolling(acctDir, codexID, true, nil, env, func() time.Time { return now }); err != nil {
		t.Fatal(err)
	}
	if err := accounts.UpdateUsagePolling(acctDir, func(f *accounts.UsagePolling) error {
		at := now
		f.SchedulerAt = &at
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.h.changes.reader.forget()
	w.h.studio.forget()
	return w, acctDir, codexID, hCodex, now
}

func findStudioAccount(t *testing.T, snap studioSnapshot, handle string) studioAccount {
	t.Helper()
	for _, item := range snap.Accounts.Items {
		if item.ID == handle {
			return item
		}
	}
	t.Fatalf("snapshot missing account %q: %+v", handle, snap.Accounts.Items)
	return studioAccount{}
}

func TestStudioPauseUsageEndToEnd(t *testing.T) {
	w, acctDir, codexID, hCodex, now := setupStudioPauseUsageFixture(t, true, true)
	w.h.changes.now = func() time.Time { return now }
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person || info.Changes != "all" || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	refreshRec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", fmt.Sprintf(`{"account":%q}`, hCodex), withForm(info.Form))
	var refreshReply panelChangeReply
	if refreshRec.Code != http.StatusOK || json.Unmarshal(refreshRec.Body.Bytes(), &refreshReply) != nil || refreshReply.Result == nil || refreshReply.Result.Outcome != "done" {
		t.Fatalf("seed quota refresh: %d %s", refreshRec.Code, refreshRec.Body)
	}
	w.h.changes.reader.forget()
	w.h.studio.forget()

	snapBeforeRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapBeforeRec.Code != http.StatusOK {
		t.Fatalf("snapshot before pause: %d %s", snapBeforeRec.Code, snapBeforeRec.Body)
	}
	studioValidateServed(t, "snapshot", snapBeforeRec.Body.Bytes())
	var snapBefore studioSnapshot
	if err := json.Unmarshal(snapBeforeRec.Body.Bytes(), &snapBefore); err != nil {
		t.Fatalf("decode snapshot before pause: %v", err)
	}
	beforeItem := findStudioAccount(t, snapBefore, hCodex)
	if beforeItem.Updates.State != studioUpdatesRunning {
		t.Fatalf("updates.state before pause = %q, want %q", beforeItem.Updates.State, studioUpdatesRunning)
	}
	if beforeItem.ObservedAt == nil || beforeItem.ObservedAt.IsZero() {
		t.Fatalf("missing observedAt before pause: %+v", beforeItem)
	}
	wantObservedAt := *beforeItem.ObservedAt

	pageBeforeRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if pageBeforeRec.Code != http.StatusOK || !strings.HasPrefix(pageBeforeRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("studio/accounts before pause: %d %s %s", pageBeforeRec.Code, pageBeforeRec.Header().Get("Content-Type"), pageBeforeRec.Body)
	}
	htmlBefore := pageBeforeRec.Body.String()
	for _, want := range []string{
		`data-account-action="pause_usage_updates"`,
		fmt.Sprintf(`data-account-id="%s"`, hCodex),
		`aria-label="Pause polling for codex-b"`,
		`>Pause polling…</button>`,
	} {
		if !strings.Contains(htmlBefore, want) {
			t.Fatalf("studio/accounts before pause missing %q", want)
		}
	}
	if strings.Contains(htmlBefore, `aria-label="Poll usage for codex-b"`) {
		t.Fatalf("studio/accounts before pause unexpectedly rendered Poll usage for active account")
	}

	jsRec := w.request(http.MethodGet, studioPagePrefix+"assets/studio.js", "", nil)
	if jsRec.Code != http.StatusOK || !strings.Contains(jsRec.Body.String(), `pause_usage_updates`) {
		t.Fatalf("studio/assets/studio.js: %d missing pause_usage_updates wiring", jsRec.Code)
	}

	prepBody := fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex)
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare pause_usage_updates: %d %s", prepRec.Code, prepRec.Body)
	}
	if prep.Preview.Action != studioActionAccountPauseUpdates || prep.Preview.Key != hCodex || prep.Preview.Confirm != "Pause usage updates" || prep.Preview.Form == "" {
		t.Fatalf("unexpected pause preview: %+v", prep.Preview)
	}
	if pollingBefore, err := accounts.LoadUsagePolling(acctDir); err != nil || !slices.ContainsFunc(pollingBefore.Entries, func(e accounts.UsagePoll) bool { return e.ID == codexID }) {
		t.Fatalf("prepare mutated polling entries: err=%v entries=%+v", err, pollingBefore.Entries)
	}
	if refreshBefore, err := accounts.LoadUsageRefresh(acctDir); err != nil || slices.Contains(refreshBefore.AccountsOff, codexID) {
		t.Fatalf("prepare mutated private refresh settings: err=%v off=%v", err, refreshBefore.AccountsOff)
	}

	now = now.Add(time.Minute)
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm pause_usage_updates: %d %s", confRec.Code, confRec.Body)
	}

	replayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(prep.Preview.Form))
	var replay panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("replayed pause confirm: %d %s", replayRec.Code, replayRec.Body)
	}

	if pollingAfter, err := accounts.LoadUsagePolling(acctDir); err != nil || slices.ContainsFunc(pollingAfter.Entries, func(e accounts.UsagePoll) bool { return e.ID == codexID }) {
		t.Fatalf("polling still enabled after pause: err=%v entries=%+v", err, pollingAfter.Entries)
	}
	if refreshAfter, err := accounts.LoadUsageRefresh(acctDir); err != nil || !slices.Contains(refreshAfter.AccountsOff, codexID) {
		t.Fatalf("account_off not recorded after pause: err=%v off=%v", err, refreshAfter.AccountsOff)
	}

	w.h.changes.reader.forget()
	w.h.studio.forget()
	snapPausedRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapPausedRec.Code != http.StatusOK {
		t.Fatalf("snapshot after pause: %d %s", snapPausedRec.Code, snapPausedRec.Body)
	}
	studioValidateServed(t, "snapshot", snapPausedRec.Body.Bytes())
	var snapPaused studioSnapshot
	if err := json.Unmarshal(snapPausedRec.Body.Bytes(), &snapPaused); err != nil {
		t.Fatalf("decode snapshot after pause: %v", err)
	}
	pausedItem := findStudioAccount(t, snapPaused, hCodex)
	if pausedItem.Updates.State != studioUpdatesOff || pausedItem.Updates.Reason != usageDefaultAccountOff || pausedItem.Updates.Action != studioActionAccountKeepUpdated {
		t.Fatalf("updates after pause = %+v", pausedItem.Updates)
	}
	if pausedItem.ObservedAt == nil || !pausedItem.ObservedAt.Equal(wantObservedAt) {
		t.Fatalf("observedAt after pause = %v, want %v", pausedItem.ObservedAt, wantObservedAt)
	}
	if len(pausedItem.Windows) == 0 {
		t.Fatalf("saved quota windows missing after pause: %+v", pausedItem)
	}

	pagePausedRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if pagePausedRec.Code != http.StatusOK || !strings.HasPrefix(pagePausedRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("studio/accounts after pause: %d %s", pagePausedRec.Code, pagePausedRec.Body)
	}
	htmlPaused := pagePausedRec.Body.String()
	if strings.Contains(htmlPaused, `aria-label="Pause polling for codex-b"`) {
		t.Fatalf("studio/accounts after pause still renders Pause polling for codex-b")
	}
	for _, want := range []string{
		`data-account-action="keep_usage_updated"`,
		fmt.Sprintf(`data-account-id="%s"`, hCodex),
		`aria-label="Poll usage for codex-b"`,
		`>Poll usage…</button>`,
	} {
		if !strings.Contains(htmlPaused, want) {
			t.Fatalf("studio/accounts after pause missing %q", want)
		}
	}

	keepPrepBody := fmt.Sprintf(`{"action":"keep_usage_updated","account":%q}`, hCodex)
	keepPrepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", keepPrepBody, withForm(info.Form))
	var keepPrep panelChangeReply
	if keepPrepRec.Code != http.StatusOK || json.Unmarshal(keepPrepRec.Body.Bytes(), &keepPrep) != nil || keepPrep.Preview == nil {
		t.Fatalf("prepare keep_usage_updated: %d %s", keepPrepRec.Code, keepPrepRec.Body)
	}
	if keepPrep.Preview.Action != studioActionAccountKeepUpdated || keepPrep.Preview.Key != hCodex || keepPrep.Preview.Form == "" {
		t.Fatalf("unexpected keep_usage_updated preview: %+v", keepPrep.Preview)
	}

	now = now.Add(time.Minute)
	keepConfRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"keep_usage_updated"}`, withForm(keepPrep.Preview.Form))
	var keepConf panelChangeReply
	if keepConfRec.Code != http.StatusOK || json.Unmarshal(keepConfRec.Body.Bytes(), &keepConf) != nil || keepConf.Result == nil || keepConf.Result.Outcome != "done" {
		t.Fatalf("confirm keep_usage_updated: %d %s", keepConfRec.Code, keepConfRec.Body)
	}

	keepReplayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"keep_usage_updated"}`, withForm(keepPrep.Preview.Form))
	var keepReplay panelChangeReply
	if keepReplayRec.Code != http.StatusOK || json.Unmarshal(keepReplayRec.Body.Bytes(), &keepReplay) != nil || keepReplay.Result == nil || keepReplay.Result.Outcome != "review_again" {
		t.Fatalf("replayed keep_usage_updated confirm: %d %s", keepReplayRec.Code, keepReplayRec.Body)
	}

	if pollingRestored, err := accounts.LoadUsagePolling(acctDir); err != nil || !slices.ContainsFunc(pollingRestored.Entries, func(e accounts.UsagePoll) bool { return e.ID == codexID }) {
		t.Fatalf("polling not restored after keep_usage_updated: err=%v entries=%+v", err, pollingRestored.Entries)
	}
	if refreshRestored, err := accounts.LoadUsageRefresh(acctDir); err != nil || slices.Contains(refreshRestored.AccountsOff, codexID) {
		t.Fatalf("account_off not cleared after keep_usage_updated: err=%v off=%v", err, refreshRestored.AccountsOff)
	}

	w.h.changes.reader.forget()
	w.h.studio.forget()
	snapRestoredRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapRestoredRec.Code != http.StatusOK {
		t.Fatalf("snapshot after keep_usage_updated: %d %s", snapRestoredRec.Code, snapRestoredRec.Body)
	}
	studioValidateServed(t, "snapshot", snapRestoredRec.Body.Bytes())
	var snapRestored studioSnapshot
	if err := json.Unmarshal(snapRestoredRec.Body.Bytes(), &snapRestored); err != nil {
		t.Fatalf("decode snapshot after keep_usage_updated: %v", err)
	}
	restoredItem := findStudioAccount(t, snapRestored, hCodex)
	if restoredItem.Updates.State != studioUpdatesRunning {
		t.Fatalf("updates.state after keep_usage_updated = %q, want %q", restoredItem.Updates.State, studioUpdatesRunning)
	}

	pageRestoredRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if pageRestoredRec.Code != http.StatusOK || !strings.HasPrefix(pageRestoredRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("studio/accounts after keep_usage_updated: %d %s", pageRestoredRec.Code, pageRestoredRec.Body)
	}
	htmlRestored := pageRestoredRec.Body.String()
	for _, want := range []string{
		`data-account-action="pause_usage_updates"`,
		fmt.Sprintf(`data-account-id="%s"`, hCodex),
		`aria-label="Pause polling for codex-b"`,
		`>Pause polling…</button>`,
	} {
		if !strings.Contains(htmlRestored, want) {
			t.Fatalf("studio/accounts after keep_usage_updated missing %q", want)
		}
	}
	if strings.Contains(htmlRestored, `aria-label="Poll usage for codex-b"`) {
		t.Fatalf("studio/accounts after keep_usage_updated still renders Poll usage for codex-b")
	}
}

func TestStudioPauseUsageEndToEndRefusals(t *testing.T) {
	assertPollingIntact := func(t *testing.T, acctDir, codexID string) {
		t.Helper()
		polling, err := accounts.LoadUsagePolling(acctDir)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(polling.Entries, func(e accounts.UsagePoll) bool { return e.ID == codexID }) {
			t.Fatalf("polling entry removed unexpectedly: %+v", polling.Entries)
		}
		refresh, err := accounts.LoadUsageRefresh(acctDir)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(refresh.AccountsOff, codexID) {
			t.Fatalf("account_off added unexpectedly: %v", refresh.AccountsOff)
		}
	}

	t.Run("non-person", func(t *testing.T) {
		w, acctDir, codexID, hCodex, _ := setupStudioPauseUsageFixture(t, true, false)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Person {
			t.Fatalf("non-person info: %d %s", rec.Code, rec.Body)
		}
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("non-person prepare pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("non-person confirm pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertPollingIntact(t, acctDir, codexID)
	})

	t.Run("controls-only", func(t *testing.T) {
		w, acctDir, codexID, hCodex, _ := setupStudioPauseUsageFixture(t, false, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Changes != "controls" {
			t.Fatalf("controls-only info: %d %s", rec.Code, rec.Body)
		}
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("controls-only prepare pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("controls-only confirm pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertPollingIntact(t, acctDir, codexID)
	})

	t.Run("read-only", func(t *testing.T) {
		w, acctDir, codexID, hCodex, _ := setupStudioPauseUsageFixture(t, true, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		origChanges := w.h.changes
		t.Cleanup(func() { w.h.changes = origChanges })
		w.h.changes = nil
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only prepare pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only confirm pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertPollingIntact(t, acctDir, codexID)
	})

	t.Run("remote", func(t *testing.T) {
		_, acctDir, codexID, hCodex, _ := setupStudioPauseUsageFixture(t, true, true)
		h := newRemoteHarness(t)
		h.rs.reader.accountsDir = acctDir
		h.rs.reader.forget()
		h.pairAndSignIn()

		pageRec := h.do(http.MethodGet, "/studio/accounts", nil, nil)
		if pageRec.Code != http.StatusOK || !strings.HasPrefix(pageRec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("remote /studio/accounts = %d %s", pageRec.Code, pageRec.Body)
		}
		if rec := h.do(http.MethodPost, "/api/v2/accounts/prepare", map[string]string{"action": "pause_usage_updates", "account": hCodex}, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("remote prepare pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := h.do(http.MethodPost, "/api/v2/accounts/confirm", map[string]string{"action": "pause_usage_updates"}, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("remote confirm pause_usage_updates = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertPollingIntact(t, acctDir, codexID)
	})
}
