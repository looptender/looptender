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

func TestStudioPauseUsageUpdatesPrepareConfirmAndReenable(t *testing.T) {
	w, acctDir, _, hCodex, quotaCalls, _, _ := setupStudioAccountCLIFixture(t, true, true)
	now := dockNow
	w.h.changes.now = func() time.Time { return now }
	env := os.Environ()
	w.h.changes.quotaEnv = env
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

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
	w.h.changes.reader.forget()

	refreshRec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", fmt.Sprintf(`{"account":%q}`, hCodex), withForm(info.Form))
	var refreshReply panelChangeReply
	if refreshRec.Code != http.StatusOK || json.Unmarshal(refreshRec.Body.Bytes(), &refreshReply) != nil || refreshReply.Result == nil || refreshReply.Result.Outcome != "done" {
		t.Fatalf("seed quota refresh: %d %s", refreshRec.Code, refreshRec.Body)
	}
	beforeQuota, err := accounts.LoadQuota(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	var beforeEntry *accounts.QuotaEntry
	for i := range beforeQuota.Entries {
		if beforeQuota.Entries[i].ID == codexID {
			beforeEntry = &beforeQuota.Entries[i]
			break
		}
	}
	if beforeEntry == nil || beforeEntry.Success == nil || beforeEntry.Success.At.IsZero() {
		t.Fatalf("missing seeded quota evidence for %s: %+v", codexID, beforeQuota.Entries)
	}
	callsAfterSeed := quotaCalls.Load()

	prepBody := fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex)
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare pause_usage_updates: %d %s", prepRec.Code, prepRec.Body)
	}
	if prep.Preview.Action != studioActionAccountPauseUpdates || prep.Preview.Key != hCodex {
		t.Fatalf("preview action/key = %q/%q, want %q/%q", prep.Preview.Action, prep.Preview.Key, studioActionAccountPauseUpdates, hCodex)
	}
	if prep.Preview.Title != "Pause automatic usage updates?" || prep.Preview.Confirm != "Pause usage updates" {
		t.Fatalf("preview title/confirm = %q / %q", prep.Preview.Title, prep.Preview.Confirm)
	}
	if !strings.Contains(prep.Preview.Summary, "codex-b") || !strings.Contains(prep.Preview.Summary, "Codex") {
		t.Fatalf("preview summary = %q", prep.Preview.Summary)
	}
	if prep.Preview.Form == "" || prep.Preview.ExpiresAt.IsZero() || prep.Preview.Lost == "" || prep.Preview.Refused == "" {
		t.Fatalf("preview missing metadata: %+v", prep.Preview)
	}
	rawPrep := prepRec.Body.String()
	for _, want := range []string{
		"Turns automatic usage updates off for this account, including the updates that are on by default.",
		"Saved evidence retains its original timestamps.",
	} {
		if !strings.Contains(rawPrep, want) {
			t.Fatalf("prepare preview missing %q: %s", want, rawPrep)
		}
	}
	if quotaCalls.Load() != callsAfterSeed {
		t.Fatalf("prepare queried provider: calls %d -> %d", callsAfterSeed, quotaCalls.Load())
	}
	if refBefore, err := accounts.LoadUsageRefresh(acctDir); err != nil || slices.Contains(refBefore.AccountsOff, codexID) {
		t.Fatalf("prepare mutated private refresh settings: err=%v off=%v", err, refBefore.AccountsOff)
	}

	now = now.Add(time.Minute)
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil {
		t.Fatalf("confirm pause_usage_updates: %d %s", confRec.Code, confRec.Body)
	}
	if conf.Result.Outcome != "done" || conf.Result.Text != "Automatic usage updates paused. Saved evidence retains its time." {
		t.Fatalf("confirm result = %+v", conf.Result)
	}
	if quotaCalls.Load() != callsAfterSeed {
		t.Fatalf("confirm queried provider: calls %d -> %d", callsAfterSeed, quotaCalls.Load())
	}

	pollingAfter, err := accounts.LoadUsagePolling(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pollingAfter.Entries {
		if p.ID == codexID {
			t.Fatalf("polling entry still present after pause: %+v", pollingAfter.Entries)
		}
	}
	refreshAfter, err := accounts.LoadUsageRefresh(acctDir)
	if err != nil || !slices.Contains(refreshAfter.AccountsOff, codexID) {
		t.Fatalf("private refresh settings not paused: err=%v off=%v", err, refreshAfter.AccountsOff)
	}

	afterQuota, err := accounts.LoadQuota(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	var afterEntry *accounts.QuotaEntry
	for i := range afterQuota.Entries {
		if afterQuota.Entries[i].ID == codexID {
			afterEntry = &afterQuota.Entries[i]
			break
		}
	}
	if afterEntry == nil || afterEntry.Success == nil {
		t.Fatalf("saved quota evidence missing after pause: %+v", afterQuota.Entries)
	}
	if !afterEntry.Success.At.Equal(beforeEntry.Success.At) || !afterEntry.Attempt.At.Equal(beforeEntry.Attempt.At) {
		t.Fatalf("saved quota timestamps changed: before=(%v,%v) after=(%v,%v)", beforeEntry.Success.At, beforeEntry.Attempt.At, afterEntry.Success.At, afterEntry.Attempt.At)
	}

	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if snapRec.Code != http.StatusOK || json.Unmarshal(snapRec.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot after pause: %d %s", snapRec.Code, snapRec.Body)
	}
	var pausedItem *studioAccount
	for i := range snap.Accounts.Items {
		if snap.Accounts.Items[i].ID == hCodex {
			pausedItem = &snap.Accounts.Items[i]
			break
		}
	}
	if pausedItem == nil {
		t.Fatalf("snapshot missing account %q", hCodex)
	}
	if pausedItem.Updates.State != studioUpdatesOff || pausedItem.Updates.Reason != usageDefaultAccountOff || pausedItem.Updates.Action != studioActionAccountKeepUpdated {
		t.Fatalf("snapshot updates after pause = %+v", pausedItem.Updates)
	}

	keepPrep := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"keep_usage_updated","account":%q}`, hCodex), info.Form)
	if keepPrep.Preview == nil || keepPrep.Preview.Action != studioActionAccountKeepUpdated {
		t.Fatalf("keep_usage_updated prepare after pause: %+v", keepPrep)
	}
	keepDone := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"keep_usage_updated"}`, keepPrep.Preview.Form)
	if keepDone.Result == nil || keepDone.Result.Outcome != "done" {
		t.Fatalf("keep_usage_updated confirm after pause: %+v", keepDone.Result)
	}
	pollingReenabled, err := accounts.LoadUsagePolling(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	foundEnabled := false
	for _, p := range pollingReenabled.Entries {
		if p.ID == codexID {
			foundEnabled = true
			break
		}
	}
	if !foundEnabled {
		t.Fatalf("keep_usage_updated did not re-enable polling: %+v", pollingReenabled.Entries)
	}
	refreshReenabled, err := accounts.LoadUsageRefresh(acctDir)
	if err != nil || slices.Contains(refreshReenabled.AccountsOff, codexID) {
		t.Fatalf("keep_usage_updated did not clear account_off: err=%v off=%v", err, refreshReenabled.AccountsOff)
	}

	pauseAgainPrep := studioPost(t, w, studioAccountsPrefix+"prepare", prepBody, info.Form)
	if pauseAgainPrep.Preview == nil {
		t.Fatalf("second pause prepare: %+v", pauseAgainPrep)
	}
	pauseAgainDone := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, pauseAgainPrep.Preview.Form)
	if pauseAgainDone.Result == nil || pauseAgainDone.Result.Outcome != "done" {
		t.Fatalf("second pause confirm: %+v", pauseAgainDone.Result)
	}
	pollingPausedAgain, err := accounts.LoadUsagePolling(acctDir)
	if err != nil || len(pollingPausedAgain.Entries) != 0 {
		t.Fatalf("second pause left polling entries: err=%v entries=%+v", err, pollingPausedAgain.Entries)
	}
}

func TestStudioPauseUsageUpdatesValidationAndTokenGuards(t *testing.T) {
	w, _, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	now := dockNow
	w.h.changes.now = func() time.Time { return now }
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	for _, step := range []string{"prepare", "confirm"} {
		if rec := w.request(http.MethodGet, studioAccountsPrefix+step, "", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", step, rec.Code)
		}
	}

	prepBody := fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"pause_usage_updates","account":"acct_unknown"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account = %d, want 404 (%s)", rec.Code, rec.Body)
	}

	for _, bad := range []struct {
		step string
		body string
	}{
		{"prepare", `{"action":"pause_usage_updates"}`},
		{"prepare", `{"action":"pause_usage_updates","account":"../escape"}`},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"enabled":false}`, hCodex)},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"ids":[%q]}`, hCodex, hCodex)},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"provider":"codex"}`, hCodex)},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"label":"Example"}`, hCodex)},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"reservePercent":10}`, hCodex)},
		{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q,"extra":true}`, hCodex)},
		{"confirm", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex)},
		{"confirm", `{"action":"pause_usage_updates","enabled":false}`},
		{"confirm", fmt.Sprintf(`{"action":"pause_usage_updates","ids":[%q]}`, hCodex)},
		{"confirm", `{"action":"pause_usage_updates","provider":"codex"}`},
		{"confirm", `{"action":"pause_usage_updates","label":"Example"}`},
		{"confirm", `{"action":"pause_usage_updates","reservePercent":10}`},
		{"confirm", `{"action":"pause_usage_updates","extra":true}`},
	} {
		if rec := w.request(http.MethodPost, studioAccountsPrefix+bad.step, bad.body, withForm(info.Form)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d, want 400", bad.step, bad.body, rec.Code)
		}
	}

	prep := func() *panelPreview {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
			t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
		}
		return reply.Preview
	}

	p := prep()
	wrongActionRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"keep_usage_updated"}`, withForm(p.Form))
	var wrongAction panelChangeReply
	if wrongActionRec.Code != http.StatusOK || json.Unmarshal(wrongActionRec.Body.Bytes(), &wrongAction) != nil || wrongAction.Result == nil || wrongAction.Result.Outcome != "review_again" {
		t.Fatalf("mismatched action confirm = %d %s", wrongActionRec.Code, wrongActionRec.Body)
	}

	p = prep()
	otherSession, err := w.h.state.newSession()
	if err != nil {
		t.Fatal(err)
	}
	crossSessionRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, func(r *http.Request) {
		r.Header.Set(panelFormHeader, p.Form)
		r.Header.Del("Cookie")
		r.AddCookie(&http.Cookie{Name: panelCookieName, Value: otherSession})
	})
	var crossSession panelChangeReply
	if crossSessionRec.Code != http.StatusOK || json.Unmarshal(crossSessionRec.Body.Bytes(), &crossSession) != nil || crossSession.Result == nil || crossSession.Result.Outcome != "review_again" {
		t.Fatalf("cross-session confirm = %d %s", crossSessionRec.Code, crossSessionRec.Body)
	}

	p = prep()
	now = now.Add(panelHoldFormTTL + time.Second)
	expRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(p.Form))
	var exp panelChangeReply
	if expRec.Code != http.StatusOK || json.Unmarshal(expRec.Body.Bytes(), &exp) != nil || exp.Result == nil || exp.Result.Outcome != "review_again" {
		t.Fatalf("expired confirm = %d %s", expRec.Code, expRec.Body)
	}

	p = prep()
	doneRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(p.Form))
	var done panelChangeReply
	if doneRec.Code != http.StatusOK || json.Unmarshal(doneRec.Body.Bytes(), &done) != nil || done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("confirm = %d %s", doneRec.Code, doneRec.Body)
	}
	replayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(p.Form))
	var replay panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("replayed confirm = %d %s", replayRec.Code, replayRec.Body)
	}
}

func TestStudioPauseUsageUpdatesPersonControlsReadOnlyAndRemote403(t *testing.T) {
	secretThread := "thr_example_secret_pause"
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	for _, tc := range []struct {
		name         string
		allowChanges bool
		caller       string
		supervised   bool
		person       bool
		wantSubstr   string
	}{
		{name: "bb_thread_allow_changes", allowChanges: true, caller: secretThread, person: false, wantSubstr: "BB thread"},
		{name: "supervised_allow_changes", allowChanges: true, supervised: true, person: true, wantSubstr: "supervised loop"},
		{name: "unverified_session_allow_changes", allowChanges: true, person: false, wantSubstr: "Finder"},
		{name: "controls_only_person", allowChanges: false, person: true, wantSubstr: "--allow-changes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, acctDir, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, tc.allowChanges, tc.person)
			w.h.changes.caller = tc.caller
			w.h.changes.supervised = tc.supervised
			w.h.changes.personSession = func(string) bool { return tc.person }
			var info studioInfo
			if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
				t.Fatalf("info: %d %s", rec.Code, rec.Body)
			}
			for _, req := range []struct {
				step string
				body string
			}{
				{"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex)},
				{"confirm", `{"action":"pause_usage_updates"}`},
			} {
				rec := w.request(http.MethodPost, studioAccountsPrefix+req.step, req.body, withForm(info.Form))
				body := rec.Body.String()
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s: status = %d, want 403 (%s)", req.step, rec.Code, body)
				}
				if !strings.HasPrefix(body, "refused:") || !strings.Contains(body, tc.wantSubstr) || strings.Contains(body, secretThread) {
					t.Fatalf("%s: unexpected 403 body: %q", req.step, body)
				}
			}
			if ref, err := accounts.LoadUsageRefresh(acctDir); err != nil || len(ref.AccountsOff) != 0 {
				t.Fatalf("non-person/controls-only mutated usage refresh: err=%v off=%v", err, ref.AccountsOff)
			}
		})
	}

	t.Run("read_only", func(t *testing.T) {
		w, _, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		prep := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex), info.Form)
		if prep.Preview == nil {
			t.Fatalf("prepare before read-only: %+v", prep)
		}
		savedChanges := w.h.changes
		w.h.changes = nil
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"pause_usage_updates","account":%q}`, hCodex), withForm(info.Form)); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only prepare = %d, want 403", rec.Code)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"pause_usage_updates"}`, withForm(prep.Preview.Form)); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only confirm = %d, want 403", rec.Code)
		}
		w.h.changes = savedChanges
	})

	t.Run("remote_listener", func(t *testing.T) {
		h := newRemoteHarness(t)
		h.pairAndSignIn()
		for _, tc := range []struct {
			path string
			body map[string]string
		}{
			{"/api/v2/accounts/prepare", map[string]string{"action": "pause_usage_updates", "account": "codex-b"}},
			{"/api/v2/accounts/confirm", map[string]string{"action": "pause_usage_updates"}},
		} {
			rec := h.do(http.MethodPost, tc.path, tc.body, nil)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("remote POST %s = %d, want 403 (%s)", tc.path, rec.Code, rec.Body.String())
			}
		}
	})
}
