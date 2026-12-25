package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func setupStudioAccountCLIFixture(t *testing.T, allowChanges, person bool) (studioWorld, string, string, string, *atomic.Int64, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	w, acctDir, _, hA, hB, _ := setupStudioAccountsFixture(t, allowChanges, person)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		w.h.changes.closeAccountConnect()
		cancel()
	})
	w.h.changes.ctx = ctx
	f, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	w.h.changes.quotaEnv = []string{"HOME=/example"}
	var quotaCalls, admitCalls, connectCalls atomic.Int64
	w.h.changes.quotaRun = func(context.Context, string, string, []string, string) ([]byte, error) {
		quotaCalls.Add(1)
		return []byte(quotaResponse), nil
	}
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		return nil, nil
	}
	w.h.changes.connectAdmit = func(_ context.Context, entry accounts.Entry) (string, error) {
		admitCalls.Add(1)
		raw, err := os.ReadFile(entry.CLI)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:]), nil
	}
	w.h.changes.connectRun = func(_ context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		connectCalls.Add(1)
		progress("https://example.com/oauth/authorize?code=example")
		return nil
	}
	_ = f
	return w, acctDir, hA, hB, &quotaCalls, &admitCalls, &connectCalls
}

func TestStudioAccountsRefreshQuotaFlowAndGuards(t *testing.T) {
	w, _, _, hCodex, quotaCalls, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	for _, path := range []string{studioAccountsPrefix + "prepare", studioAccountsPrefix + "confirm"} {
		rec := w.request(http.MethodGet, path, "", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if quotaCalls.Load() != 0 || admitCalls.Load() != 0 || connectCalls.Load() != 0 {
		t.Fatalf("GET triggered side effects: quota=%d admit=%d connect=%d", quotaCalls.Load(), admitCalls.Load(), connectCalls.Load())
	}

	prepBody := fmt.Sprintf(`{"action":"refresh_quota","account":%q}`, hCodex)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"refresh_quota","account":"acct_unknown"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"refresh_quota","account":%q,"extra":"bad"}`, hCodex), withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
	if quotaCalls.Load() != 0 {
		t.Fatalf("guarded requests invoked quotaRun %d times", quotaCalls.Load())
	}

	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare refresh_quota: %d %s", prepRec.Code, prepRec.Body)
	}
	if prepReply.Preview.Action != studioActionAccountRefreshQuota || prepReply.Preview.Key != hCodex {
		t.Fatalf("preview action/key = %q/%q", prepReply.Preview.Action, prepReply.Preview.Key)
	}
	linesText := fmt.Sprintf("%+v", prepReply.Preview.Lines)
	if !strings.Contains(linesText, "Reviewed CLI context:") || !strings.Contains(linesText, "codex-cli") || !strings.Contains(linesText, "account/rateLimits/read") {
		t.Fatalf("preview missing reviewed CLI context/command: %s", linesText)
	}
	if quotaCalls.Load() != 0 {
		t.Fatalf("prepare invoked quotaRun")
	}

	wrongActionRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"reauth"}`, withForm(prepReply.Preview.Form))
	var wrongActionReply panelChangeReply
	if wrongActionRec.Code != http.StatusOK || json.Unmarshal(wrongActionRec.Body.Bytes(), &wrongActionReply) != nil || wrongActionReply.Result == nil || wrongActionReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-action confirm should review_again: %d %s", wrongActionRec.Code, wrongActionRec.Body)
	}
	if quotaCalls.Load() != 0 {
		t.Fatalf("cross-action confirm invoked quotaRun")
	}

	prepRec = w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	prepReply = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare 2: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"refresh_quota"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm refresh_quota: %d %s", confRec.Code, confRec.Body)
	}
	if quotaCalls.Load() != 1 {
		t.Fatalf("quotaCalls = %d, want 1", quotaCalls.Load())
	}

	replayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"refresh_quota"}`, withForm(prepReply.Preview.Form))
	var replayReply panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replayReply) != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replay confirm should review_again: %d %s", replayRec.Code, replayRec.Body)
	}
	if quotaCalls.Load() != 1 {
		t.Fatalf("replay invoked quotaRun")
	}
}

func TestStudioAccountsReviewSelectionFlow(t *testing.T) {
	w, acctDir, _, hCodex, quotaCalls, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	before, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	id := accountOrderResolve(before, hCodex)
	revision := accounts.Find(&before, id).Revision

	prepBody := fmt.Sprintf(`{"action":"review_selection","account":%q}`, hCodex)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare review_selection: %d %s", prepRec.Code, prepRec.Body)
	}
	wantCaveats(t, prep.Preview, "Account identity is not verified:")
	if prep.Preview.Action != studioActionAccountReview || prep.Preview.Key != hCodex || !strings.Contains(prep.Preview.Summary, "Review the selection") {
		t.Fatalf("preview = %+v", prep.Preview)
	}
	entry := accounts.Find(&before, id)
	for _, private := range []string{entry.CLI, entry.Workdir, entry.Directory, acctDir} {
		if private != "" && strings.Contains(prepRec.Body.String(), private) {
			t.Fatalf("review preview exposes a path %q: %s", private, prepRec.Body)
		}
	}
	if !strings.Contains(prepRec.Body.String(), filepath.Base(entry.CLI)) {
		t.Fatalf("review preview omits the program name: %s", prepRec.Body)
	}
	if after, _ := accounts.Load(acctDir); accounts.Find(&after, id).Revision != revision {
		t.Fatal("prepare changed the selection")
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"refresh_quota"}`, withForm(prep.Preview.Form)); !strings.Contains(rec.Body.String(), "review_again") {
		t.Fatalf("cross-action confirm: %s", rec.Body)
	}
	prepRec = w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	prep = panelChangeReply{}
	if json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare 2: %s", prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"review_selection"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm review_selection: %d %s", confRec.Code, confRec.Body)
	}
	after, err := accounts.Load(acctDir)
	if err != nil || accounts.Find(&after, id).Revision == revision {
		t.Fatalf("selection not revised: %v", err)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"review_selection"}`, withForm(prep.Preview.Form)); !strings.Contains(rec.Body.String(), "review_again") {
		t.Fatalf("replay confirm: %s", rec.Body)
	}
	if quotaCalls.Load() != 0 || admitCalls.Load() != 0 || connectCalls.Load() != 0 {
		t.Fatalf("review queried a provider: quota=%d admit=%d connect=%d", quotaCalls.Load(), admitCalls.Load(), connectCalls.Load())
	}
}

func TestStudioAccountsReauthFlowStatusCancelAndRace(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, _, _, hCodex, _, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		connectCalls.Add(1)
		progress("https://example.com/oauth/authorize?state=example")
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}

	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"reauth","account":"acct_missing"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account reauth = %d, want 404", rec.Code)
	}
	prepBody := fmt.Sprintf(`{"action":"reauth","account":%q}`, hCodex)
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare reauth: %d %s", prepRec.Code, prepRec.Body)
	}
	if prepReply.Preview.Action != studioActionAccountReauth || prepReply.Preview.Key != hCodex || prepReply.Preview.AttemptID == "" {
		t.Fatalf("reauth preview = %+v", prepReply.Preview)
	}
	if !strings.Contains(prepReply.Preview.Summary, "codex-b") || !strings.Contains(prepReply.Preview.Summary, "codex-cli login") {
		t.Fatalf("reauth preview summary = %q", prepReply.Preview.Summary)
	}
	if len(prepReply.Preview.Lines) != 1 || len(prepReply.Preview.Details) < 3 {
		t.Fatalf("reauth preview should keep lines concise and move caveats to details: lines=%d details=%d", len(prepReply.Preview.Lines), len(prepReply.Preview.Details))
	}
	linesText := fmt.Sprintf("%+v", prepReply.Preview.Lines)
	if !strings.Contains(linesText, "Reviewed CLI context:") || !strings.Contains(linesText, "codex-cli login") {
		t.Fatalf("reauth preview missing CLI context/command: %s", linesText)
	}
	if admitCalls.Load() != 1 || connectCalls.Load() != 0 {
		t.Fatalf("prepare calls: admit=%d connect=%d", admitCalls.Load(), connectCalls.Load())
	}

	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"reauth"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil || confReply.Result == nil {
		t.Fatalf("confirm reauth: %d %s", confRec.Code, confRec.Body)
	}
	if confReply.Result.Outcome != "done" || confReply.Connect.ID != prepReply.Preview.AttemptID || confReply.Connect.State != "waiting" {
		t.Fatalf("confirm reauth reply = %+v %+v", confReply.Result, confReply.Connect)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("connectRun did not start")
	}

	statusBody := fmt.Sprintf(`{"account":%q,"attemptId":%q}`, hCodex, confReply.Connect.ID)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/status", statusBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("reauth/status wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/status", fmt.Sprintf(`{"account":"acct_missing","attemptId":%q}`, confReply.Connect.ID), withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("reauth/status unknown account = %d, want 404", rec.Code)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/status", statusBody, withForm(info.Form))
			if rec.Code != http.StatusOK {
				t.Errorf("concurrent reauth/status = %d %s", rec.Code, rec.Body)
			}
		}()
	}
	wg.Wait()

	statusRec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/status", statusBody, withForm(info.Form))
	var statusReply panelChangeReply
	if statusRec.Code != http.StatusOK || json.Unmarshal(statusRec.Body.Bytes(), &statusReply) != nil || statusReply.Connect == nil {
		t.Fatalf("reauth/status = %d %s", statusRec.Code, statusRec.Body)
	}
	if statusReply.Connect.SignInURL != "https://example.com/oauth/authorize?state=example" {
		t.Fatalf("reauth/status signInURL = %q", statusReply.Connect.SignInURL)
	}

	cancelRec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/cancel", statusBody, withForm(info.Form))
	var cancelReply panelChangeReply
	if cancelRec.Code != http.StatusOK || json.Unmarshal(cancelRec.Body.Bytes(), &cancelReply) != nil || cancelReply.Connect == nil || cancelReply.Connect.State != "cancelled" {
		t.Fatalf("reauth/cancel: %d %s", cancelRec.Code, cancelRec.Body)
	}
	if cancelReply.Connect.SignInURL != "" {
		t.Fatalf("reauth/cancel should clear signInURL, got %q", cancelReply.Connect.SignInURL)
	}
	close(release)
	if connectCalls.Load() != 1 {
		t.Fatalf("connectCalls = %d, want 1", connectCalls.Load())
	}
}

func TestStudioAccountsCLIActionsNonPerson403(t *testing.T) {
	secretThread := "thr_example_secret_cli"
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
			w, _, _, hCodex, quotaCalls, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, tc.allowChanges, tc.person)
			w.h.changes.caller = tc.caller
			w.h.changes.supervised = tc.supervised
			w.h.changes.personSession = func(string) bool { return tc.person }
			infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
			var info studioInfo
			if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
				t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
			}
			for _, req := range []struct {
				path string
				body string
			}{
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"refresh_quota","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"refresh_quota"}`},
				{studioAccountsPrefix + "refresh", fmt.Sprintf(`{"account":%q}`, hCodex)},
				{studioAccountsPrefix + "check", fmt.Sprintf(`{"account":%q}`, hCodex)},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"reauth","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"reauth"}`},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"review_selection","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"review_selection"}`},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"use_current_program","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"use_current_program"}`},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"keep_usage_updated","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"keep_usage_updated"}`},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"check_sign_in","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"check_sign_in"}`},
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"remove"}`},
				{studioAccountsPrefix + "prepare", `{"action":"connect_another_account","provider":"codex","label":"Example non-person"}`},
				{studioAccountsPrefix + "confirm", `{"action":"connect_another_account"}`},
				{studioAccountsPrefix + "reauth/status", fmt.Sprintf(`{"account":%q,"attemptId":"0123456789abcdef0123456789abcdef"}`, hCodex)},
				{studioAccountsPrefix + "reauth/cancel", fmt.Sprintf(`{"account":%q,"attemptId":"0123456789abcdef0123456789abcdef"}`, hCodex)},
				{studioAccountsPrefix + "connect/status", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
				{studioAccountsPrefix + "connect/cancel", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
			} {
				rec := w.request(http.MethodPost, req.path, req.body, withForm(info.Form))
				body := rec.Body.String()
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s: status = %d, want 403 (%s)", req.path, rec.Code, body)
				}
				if !strings.HasPrefix(body, "refused:") || !strings.Contains(body, tc.wantSubstr) || strings.Contains(body, secretThread) {
					t.Fatalf("%s: unexpected 403 body: %q", req.path, body)
				}
			}
			if quotaCalls.Load() != 0 || admitCalls.Load() != 0 || connectCalls.Load() != 0 {
				t.Fatalf("non-person triggered side effects: quota=%d admit=%d connect=%d", quotaCalls.Load(), admitCalls.Load(), connectCalls.Load())
			}
		})
	}
}

func TestStudioAccountsRemoteServerReturns403(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for _, tc := range []struct {
		path string
		body map[string]string
	}{
		{"/api/v2/accounts/prepare", map[string]string{"action": "refresh_quota", "account": "codex-b"}},
		{"/api/v2/accounts/confirm", map[string]string{"action": "refresh_quota"}},
		{"/api/v2/accounts/refresh", map[string]string{"account": "codex-b"}},
		{"/api/v2/accounts/check", map[string]string{"account": "codex-b"}},
		{"/api/v2/accounts/prepare", map[string]string{"action": "reauth", "account": "codex-b"}},
		{"/api/v2/accounts/confirm", map[string]string{"action": "reauth"}},
		{"/api/v2/accounts/prepare", map[string]string{"action": "remove", "account": "codex-b"}},
		{"/api/v2/accounts/confirm", map[string]string{"action": "remove"}},
		{"/api/v2/accounts/prepare", map[string]string{"action": "connect_another_account", "provider": "codex", "label": "Example remote"}},
		{"/api/v2/accounts/confirm", map[string]string{"action": "connect_another_account"}},
		{"/api/v2/accounts/reauth/status", map[string]string{"account": "codex-b", "attemptId": "0123456789abcdef0123456789abcdef"}},
		{"/api/v2/accounts/reauth/cancel", map[string]string{"account": "codex-b", "attemptId": "0123456789abcdef0123456789abcdef"}},
		{"/api/v2/accounts/connect/status", map[string]string{"provider": "codex", "attemptId": "0123456789abcdef0123456789abcdef"}},
		{"/api/v2/accounts/connect/cancel", map[string]string{"provider": "codex", "attemptId": "0123456789abcdef0123456789abcdef"}},
	} {
		w := h.do(http.MethodPost, tc.path, tc.body, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s must return 403, got %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestStudioAccountsDirectRefreshFlowAndReadOnly403(t *testing.T) {
	w, _, _, hCodex, quotaCalls, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	if rec := w.request(http.MethodGet, studioAccountsPrefix+"refresh", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET refresh = %d, want 404", rec.Code)
	}
	body := fmt.Sprintf(`{"account":%q}`, hCodex)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", body, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", body, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", `{"account":"acct_unknown"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account = %d, want 404", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", fmt.Sprintf(`{"account":%q,"extra":"bad"}`, hCodex), withForm(info.Form)); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
	if quotaCalls.Load() != 0 {
		t.Fatalf("guarded requests invoked quotaRun %d times", quotaCalls.Load())
	}

	okRec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", body, withForm(info.Form))
	var reply panelChangeReply
	if okRec.Code != http.StatusOK || json.Unmarshal(okRec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("POST refresh: %d %s", okRec.Code, okRec.Body)
	}
	if quotaCalls.Load() != 1 || admitCalls.Load() != 0 || connectCalls.Load() != 0 {
		t.Fatalf("calls: quota=%d admit=%d connect=%d", quotaCalls.Load(), admitCalls.Load(), connectCalls.Load())
	}

	savedChanges := w.h.changes
	w.h.changes = nil
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"refresh", body, withForm(info.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only POST refresh = %d, want 403", rec.Code)
	}
	w.h.changes = savedChanges
}

func TestStudioSnapshotAccountCanReauth(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native executable admission unsupported on this platform")
	}
	w, acctDir, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	w.h.changes.reader.environ = []string{"HOME=/example"}
	root := filepath.Dir(acctDir)
	workDir := filepath.Join(root, "work")
	nativeCodex := filepath.Join(root, "codex-native")
	nativeMagic := []byte{0xcf, 0xfa, 0xed, 0xfe, 0, 0, 0, 0}
	if runtime.GOOS == "linux" {
		nativeMagic = []byte{0x7f, 'E', 'L', 'F', 0, 0, 0, 0}
	}
	if err := os.WriteFile(nativeCodex, nativeMagic, 0o700); err != nil {
		t.Fatal(err)
	}
	agyCLI := filepath.Join(root, "agy")
	if err := os.WriteFile(agyCLI, nativeMagic, 0o700); err != nil {
		t.Fatal(err)
	}
	codexDir := filepath.Join(root, "codex-native-dir")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	err := accounts.Update(acctDir, func(f *accounts.File) error {
		eCodexNative := accounts.NewEntry(*f, accounts.Entry{Label: "codex-native", Provider: "codex", Mode: "explicit_directory", Directory: codexDir, CLI: nativeCodex, Workdir: workDir}, "person", dockNow, []string{"HOME=/example"})
		eAgy := accounts.NewEntry(*f, accounts.Entry{Label: "agy-inherited", Provider: "antigravity", Mode: "inherited", CLI: agyCLI, Workdir: workDir}, "person", dockNow, []string{"HOME=/example"})
		eCursor := accounts.NewEntry(*f, accounts.Entry{Label: "cursor-ext", Provider: "cursor", Mode: "externally_managed"}, "person", dockNow, []string{"HOME=/example"})
		f.Entries = append(f.Entries, eCodexNative, eAgy, eCursor)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.h.changes.reader.forget()

	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	var snap studioSnapshot
	if err := json.Unmarshal(snapRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	byLabel := map[string]bool{}
	for _, item := range snap.Accounts.Items {
		byLabel[item.Label] = item.CanReauth
	}
	if !byLabel["codex-native"] {
		t.Fatalf("codex-native canReauth = false, want true (%+v)", byLabel)
	}
	if byLabel["agy-inherited"] {
		t.Fatalf("agy-inherited canReauth = true, want false (%+v)", byLabel)
	}
	if byLabel["cursor-ext"] {
		t.Fatalf("cursor-ext canReauth = true, want false (%+v)", byLabel)
	}
	if byLabel["codex-b"] {
		t.Fatalf("codex-b (shell script) canReauth = true, want false (%+v)", byLabel)
	}
}

func TestExtractSignInURLValidationAndNoDiskLog(t *testing.T) {
	good := []struct {
		in   string
		want string
	}{
		{"Open this link to sign in: https://claude.ai/oauth/authorize?code=example_123.", "https://claude.ai/oauth/authorize?code=example_123"},
		{"Visit (https://auth.example.com/login?state=abc) in your browser", "https://auth.example.com/login?state=abc"},
		{"https://accounts.example.com/device?user_code=ABCD-1234", "https://accounts.example.com/device?user_code=ABCD-1234"},
	}
	for _, tc := range good {
		got, ok := extractSignInURL(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("extractSignInURL(%q) = %q, %v; want %q, true", tc.in, got, ok, tc.want)
		}
	}
	bad := []string{
		"javascript:alert(1)",
		"http://example.com/oauth/authorize",
		"file:///etc/passwd",
		"data:text/html,<script>alert(1)</script>",
		"https://user:pass@example.com/oauth",
		"https:///missing-host",
		"not a url at all",
		"",
	}
	for _, in := range bad {
		if got, ok := extractSignInURL(in); ok {
			t.Fatalf("extractSignInURL(%q) unexpectedly accepted %q", in, got)
		}
		if validateSignInURL(in) {
			t.Fatalf("validateSignInURL(%q) unexpectedly accepted", in)
		}
	}

	var seen []string
	sc := &signInURLScanner{remaining: 4096, progress: func(u string) { seen = append(seen, u) }}
	_, _ = sc.Write([]byte("Starting browser sign-in...\n"))
	_, _ = sc.Write([]byte("javascript:alert(1) http://insecure.example.com\n"))
	_, _ = sc.Write([]byte("Open https://claude.ai/oauth/authorize?state=example_token to continue.\n"))
	_, _ = sc.Write([]byte("Second https://example.com/ignored\n"))
	sc.flush()
	if len(seen) != 1 || seen[0] != "https://claude.ai/oauth/authorize?state=example_token" {
		t.Fatalf("scanner saw %v", seen)
	}

	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return
	}
	w, acctDir, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	secretURL := "https://claude.ai/oauth/authorize?state=never_write_to_disk_example"
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		progress(secretURL)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	if infoRec.Code != http.StatusOK || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"reauth","account":%q}`, hCodex), withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"reauth"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil {
		t.Fatalf("confirm: %d %s", confRec.Code, confRec.Body)
	}
	<-started
	statusRec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/status", fmt.Sprintf(`{"account":%q,"attemptId":%q}`, hCodex, confReply.Connect.ID), withForm(info.Form))
	var statusReply panelChangeReply
	if statusRec.Code != http.StatusOK || json.Unmarshal(statusRec.Body.Bytes(), &statusReply) != nil || statusReply.Connect == nil || statusReply.Connect.SignInURL != secretURL {
		t.Fatalf("status: %d %s", statusRec.Code, statusRec.Body)
	}
	_ = w.request(http.MethodPost, studioAccountsPrefix+"reauth/cancel", fmt.Sprintf(`{"account":%q,"attemptId":%q}`, hCodex, confReply.Connect.ID), withForm(info.Form))
	close(release)

	err := filepath.Walk(acctDir, func(path string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr == nil && strings.Contains(string(raw), "never_write_to_disk_example") {
			t.Errorf("sign-in URL leaked to disk in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
