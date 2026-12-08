package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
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

	cancelRec := w.request(http.MethodPost, studioAccountsPrefix+"reauth/cancel", statusBody, withForm(info.Form))
	var cancelReply panelChangeReply
	if cancelRec.Code != http.StatusOK || json.Unmarshal(cancelRec.Body.Bytes(), &cancelReply) != nil || cancelReply.Connect == nil || cancelReply.Connect.State != "cancelled" {
		t.Fatalf("reauth/cancel: %d %s", cancelRec.Code, cancelRec.Body)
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
				{studioAccountsPrefix + "prepare", fmt.Sprintf(`{"action":"reauth","account":%q}`, hCodex)},
				{studioAccountsPrefix + "confirm", `{"action":"reauth"}`},
				{studioAccountsPrefix + "reauth/status", fmt.Sprintf(`{"account":%q,"attemptId":"0123456789abcdef0123456789abcdef"}`, hCodex)},
				{studioAccountsPrefix + "reauth/cancel", fmt.Sprintf(`{"account":%q,"attemptId":"0123456789abcdef0123456789abcdef"}`, hCodex)},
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
		{"/api/v2/accounts/prepare", map[string]string{"action": "reauth", "account": "codex-b"}},
		{"/api/v2/accounts/confirm", map[string]string{"action": "reauth"}},
		{"/api/v2/accounts/reauth/status", map[string]string{"account": "codex-b", "attemptId": "0123456789abcdef0123456789abcdef"}},
		{"/api/v2/accounts/reauth/cancel", map[string]string{"account": "codex-b", "attemptId": "0123456789abcdef0123456789abcdef"}},
	} {
		w := h.do(http.MethodPost, tc.path, tc.body, nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("remote POST %s must return 403, got %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}
