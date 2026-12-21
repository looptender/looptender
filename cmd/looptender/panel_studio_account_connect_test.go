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
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioAccountConnectPrepareConfirmStatusComplete(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, acctDir, _, hCodex, _, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		connectCalls.Add(1)
		progress("https://example.com/oauth/authorize?state=example_new")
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
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{studioAccountsPrefix + "connect/status", studioAccountsPrefix + "connect/cancel"} {
		if rec := w.request(http.MethodGet, path, "", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	before, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	templateID := accountOrderResolve(before, hCodex)
	templateEntry := *accounts.Find(&before, templateID)

	prepBody := `{"action":"connect_another_account","provider":"codex","label":"Example second"}`
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare connect_another_account: %d %s", prepRec.Code, prepRec.Body)
	}
	if prepReply.Preview.Action != studioActionAccountConnect || prepReply.Preview.Key != "codex" || prepReply.Preview.AttemptID == "" {
		t.Fatalf("preview = %+v", prepReply.Preview)
	}
	if !strings.Contains(prepReply.Preview.Summary, "Example second") || !strings.Contains(prepReply.Preview.Summary, "codex-cli login") {
		t.Fatalf("preview summary = %q", prepReply.Preview.Summary)
	}
	wantCaveats(t, prepReply.Preview, "Not checked: whether this is a different account")
	for _, private := range []string{templateEntry.CLI, templateEntry.Workdir, templateEntry.Directory, acctDir} {
		if private != "" && strings.Contains(prepRec.Body.String(), private) {
			t.Fatalf("preview leaked private path %q: %s", private, prepRec.Body)
		}
	}
	if admitCalls.Load() != 1 || connectCalls.Load() != 0 {
		t.Fatalf("prepare calls: admit=%d connect=%d", admitCalls.Load(), connectCalls.Load())
	}

	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil || confReply.Result == nil {
		t.Fatalf("confirm connect_another_account: %d %s", confRec.Code, confRec.Body)
	}
	if confReply.Result.Outcome != "done" || confReply.Connect.ID != prepReply.Preview.AttemptID || confReply.Connect.Provider != "codex" || confReply.Connect.State != "waiting" {
		t.Fatalf("confirm reply = %+v %+v", confReply.Result, confReply.Connect)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("connectRun did not start")
	}

	statusBody := fmt.Sprintf(`{"provider":"codex","attemptId":%q}`, confReply.Connect.ID)
	statusRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", statusBody, withForm(info.Form))
	var statusReply panelChangeReply
	if statusRec.Code != http.StatusOK || json.Unmarshal(statusRec.Body.Bytes(), &statusReply) != nil || statusReply.Connect == nil {
		t.Fatalf("connect/status = %d %s", statusRec.Code, statusRec.Body)
	}
	if statusReply.Connect.State != "waiting" || statusReply.Connect.SignInURL != "https://example.com/oauth/authorize?state=example_new" {
		t.Fatalf("waiting status = %+v", statusReply.Connect)
	}

	wrongProviderRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", fmt.Sprintf(`{"provider":"claude-code","attemptId":%q}`, confReply.Connect.ID), withForm(info.Form))
	var wrongProviderReply panelChangeReply
	if wrongProviderRec.Code != http.StatusOK || json.Unmarshal(wrongProviderRec.Body.Bytes(), &wrongProviderReply) != nil || wrongProviderReply.Connect != nil || wrongProviderReply.Result == nil || wrongProviderReply.Result.Outcome != "refused" {
		t.Fatalf("wrong provider status should refuse: %d %s", wrongProviderRec.Code, wrongProviderRec.Body)
	}
	wrongAttemptRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`, withForm(info.Form))
	var wrongAttemptReply panelChangeReply
	if wrongAttemptRec.Code != http.StatusOK || json.Unmarshal(wrongAttemptRec.Body.Bytes(), &wrongAttemptReply) != nil || wrongAttemptReply.Connect != nil || wrongAttemptReply.Result == nil || wrongAttemptReply.Result.Outcome != "refused" {
		t.Fatalf("wrong attemptId status should refuse: %d %s", wrongAttemptRec.Code, wrongAttemptRec.Body)
	}
	if crossSession := w.h.changes.readAccountConnectProvider("other-session", "codex", confReply.Connect.ID, false); crossSession.Connect != nil || crossSession.Result == nil || crossSession.Result.Outcome != "refused" {
		t.Fatalf("cross-session status should refuse: %+v", crossSession)
	}

	w.h.changes.mu.Lock()
	attempt := w.h.changes.connectAttempts[confReply.Connect.ID]
	w.h.changes.mu.Unlock()
	close(release)
	connectWait(t, attempt)

	doneRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", statusBody, withForm(info.Form))
	var doneReply panelChangeReply
	if doneRec.Code != http.StatusOK || json.Unmarshal(doneRec.Body.Bytes(), &doneReply) != nil || doneReply.Connect == nil {
		t.Fatalf("done status = %d %s", doneRec.Code, doneRec.Body)
	}
	if doneReply.Connect.State != "connected" || !panelAccountID.MatchString(doneReply.Connect.ConnectedAccountID) || doneReply.Connect.SignInURL != "" {
		t.Fatalf("done connect = %+v", doneReply.Connect)
	}
	after, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	added := accounts.Find(&after, doneReply.Connect.ConnectedAccountID)
	if added == nil || added.Label != "Example second" || added.Provider != "codex" || added.Mode != "explicit_directory" {
		t.Fatalf("added account = %+v", added)
	}
	if kept := accounts.Find(&after, templateID); kept == nil || kept.Revision != templateEntry.Revision || kept.Directory != templateEntry.Directory {
		t.Fatalf("template account changed: got %+v, want %+v", kept, templateEntry)
	}

	replayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepReply.Preview.Form))
	var replayReply panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replayReply) != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replay confirm = %d %s", replayRec.Code, replayRec.Body)
	}
}

func TestStudioAccountConnectStandaloneWithoutTemplate(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, acctDir, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	if err := os.Remove(filepath.Join(acctDir, accounts.FileName)); err != nil {
		t.Fatal(err)
	}
	w.h.changes.reader.forget()

	binDir := t.TempDir()
	codexBin := filepath.Join(binDir, "codex")
	if err := os.WriteFile(codexBin, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	w.h.changes.quotaEnv = []string{"HOME=" + t.TempDir(), "PATH=" + binDir}
	w.h.changes.connectAdmit = func(_ context.Context, entry accounts.Entry) (string, error) {
		raw, err := os.ReadFile(entry.CLI)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:]), nil
	}
	w.h.changes.connectRun = func(_ context.Context, _ accounts.Entry, _ []string, _ func(string)) error {
		return nil
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example first"}`, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("standalone prepare: %d %s", prepRec.Code, prepRec.Body)
	}
	if prepReply.Preview.Title != "Connect Codex account: Example first?" {
		t.Fatalf("standalone title = %q", prepReply.Preview.Title)
	}
	if len(caveatPositions(prepReply.Preview.Lines)) != 0 {
		t.Fatalf("unexpected duplicate-account caveat when no existing provider account: %+v", prepReply.Preview.Lines)
	}

	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil {
		t.Fatalf("standalone confirm: %d %s", confRec.Code, confRec.Body)
	}
	if confReply.Connect.AccountID != "" || confReply.Connect.Provider != "codex" {
		t.Fatalf("standalone connect = %+v", confReply.Connect)
	}
	w.h.changes.mu.Lock()
	attempt := w.h.changes.connectAttempts[confReply.Connect.ID]
	w.h.changes.mu.Unlock()
	connectWait(t, attempt)

	statusRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", fmt.Sprintf(`{"provider":"codex","attemptId":%q}`, confReply.Connect.ID), withForm(info.Form))
	var statusReply panelChangeReply
	if statusRec.Code != http.StatusOK || json.Unmarshal(statusRec.Body.Bytes(), &statusReply) != nil || statusReply.Connect == nil || statusReply.Connect.State != "connected" {
		t.Fatalf("standalone status = %d %s", statusRec.Code, statusRec.Body)
	}
	after, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != 1 || after.Entries[0].ID != statusReply.Connect.ConnectedAccountID || after.Entries[0].Label != "Example first" {
		t.Fatalf("standalone catalog = %+v", after.Entries)
	}
}

func TestStudioAccountConnectCancelFlow(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, acctDir, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	started := make(chan struct{}, 1)
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		progress("https://example.com/oauth/authorize?state=example_cancel")
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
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

	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example cancel"}`, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil {
		t.Fatalf("confirm: %d %s", confRec.Code, confRec.Body)
	}
	<-started

	cancelRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/cancel", fmt.Sprintf(`{"provider":"codex","attemptId":%q}`, confReply.Connect.ID), withForm(info.Form))
	var cancelReply panelChangeReply
	if cancelRec.Code != http.StatusOK || json.Unmarshal(cancelRec.Body.Bytes(), &cancelReply) != nil || cancelReply.Connect == nil {
		t.Fatalf("cancel: %d %s", cancelRec.Code, cancelRec.Body)
	}
	if cancelReply.Connect.State != "cancelled" || cancelReply.Connect.Reason != "cancelled" || cancelReply.Connect.SignInURL != "" {
		t.Fatalf("cancel connect = %+v", cancelReply.Connect)
	}
	w.h.changes.mu.Lock()
	attempt := w.h.changes.connectAttempts[confReply.Connect.ID]
	w.h.changes.mu.Unlock()
	connectWait(t, attempt)

	after, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != len(before.Entries) {
		t.Fatalf("cancelled connect modified catalog: before=%d after=%d", len(before.Entries), len(after.Entries))
	}
}

func TestStudioAccountConnectRejectionsAndGuards(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, acctDir, _, hCodex, _, _, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	for _, tc := range []struct {
		name string
		step string
		body string
	}{
		{"missing_provider", "prepare", `{"action":"connect_another_account","label":"Example"}`},
		{"missing_label", "prepare", `{"action":"connect_another_account","provider":"codex"}`},
		{"empty_label", "prepare", `{"action":"connect_another_account","provider":"codex","label":""}`},
		{"oversized_label", "prepare", fmt.Sprintf(`{"action":"connect_another_account","provider":"codex","label":%q}`, strings.Repeat("a", 481))},
		{"unknown_field_prepare", "prepare", `{"action":"connect_another_account","provider":"codex","label":"Example","extra":"bad"}`},
		{"account_field_prepare", "prepare", fmt.Sprintf(`{"action":"connect_another_account","provider":"codex","label":"Example","account":%q}`, hCodex)},
		{"provider_on_reauth", "prepare", fmt.Sprintf(`{"action":"reauth","account":%q,"provider":"codex"}`, hCodex)},
		{"provider_on_confirm", "confirm", `{"action":"connect_another_account","provider":"codex"}`},
		{"label_on_confirm", "confirm", `{"action":"connect_another_account","label":"Example"}`},
		{"unknown_field_status", "connect/status", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef","extra":"bad"}`},
		{"bad_attempt_status", "connect/status", `{"provider":"codex","attemptId":"bad"}`},
		{"missing_provider_cancel", "connect/cancel", `{"attemptId":"0123456789abcdef0123456789abcdef"}`},
	} {
		t.Run("bad_request_"+tc.name, func(t *testing.T) {
			if rec := w.request(http.MethodPost, studioAccountsPrefix+tc.step, tc.body, withForm(info.Form)); rec.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400 (%s)", tc.name, rec.Code, rec.Body)
			}
		})
	}

	for _, tc := range []struct {
		name string
		step string
		body string
	}{
		{"prepare", "prepare", `{"action":"connect_another_account","provider":"codex","label":"Example"}`},
		{"status", "connect/status", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
		{"cancel", "connect/cancel", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
	} {
		t.Run("csrf_"+tc.name, func(t *testing.T) {
			if rec := w.request(http.MethodPost, studioAccountsPrefix+tc.step, tc.body, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
				t.Fatalf("wrong csrf %s = %d, want 403", tc.name, rec.Code)
			}
			if rec := w.request(http.MethodPost, studioAccountsPrefix+tc.step, tc.body, nil); rec.Code != http.StatusForbidden {
				t.Fatalf("missing csrf %s = %d, want 403", tc.name, rec.Code)
			}
		})
	}

	for _, tc := range []struct {
		name     string
		provider string
		label    string
	}{
		{"antigravity", "antigravity", "Example agy"},
		{"cursor", "cursor", "Example cursor"},
		{"unknown_provider", "other-provider", "Example other"},
		{"leading_space", "codex", " Example"},
		{"trailing_space", "codex", "Example "},
		{"newline_label", "codex", "Example\nline"},
		{"too_long_label", "codex", strings.Repeat("a", 121)},
		{"duplicate_label", "codex", "codex-b"},
		{"duplicate_label_case", "codex", "CODEX-B"},
	} {
		t.Run("refused_"+tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"action":"connect_another_account","provider":%q,"label":%q}`, tc.provider, tc.label)
			rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", body, withForm(info.Form))
			var reply panelChangeReply
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
				t.Fatalf("%s: got %d %s, want refused", tc.name, rec.Code, rec.Body)
			}
		})
	}

	savedEnv := w.h.changes.quotaEnv
	w.h.changes.quotaEnv = append(append([]string{}, savedEnv...), "OPENAI_API_KEY=example_key")
	envRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example env"}`, withForm(info.Form))
	w.h.changes.quotaEnv = savedEnv
	var envReply panelChangeReply
	if envRec.Code != http.StatusOK || json.Unmarshal(envRec.Body.Bytes(), &envReply) != nil || envReply.Result == nil || envReply.Result.Outcome != "refused" {
		t.Fatalf("disallowed env = %d %s, want refused", envRec.Code, envRec.Body)
	}

	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example cross"}`, withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare cross: %d %s", prepRec.Code, prepRec.Body)
	}
	crossRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"reauth"}`, withForm(prepReply.Preview.Form))
	var crossReply panelChangeReply
	if crossRec.Code != http.StatusOK || json.Unmarshal(crossRec.Body.Bytes(), &crossReply) != nil || crossReply.Result == nil || crossReply.Result.Outcome != "review_again" {
		t.Fatalf("cross-action confirm = %d %s", crossRec.Code, crossRec.Body)
	}

	now := time.Now().UTC()
	w.h.changes.now = func() time.Time { return now }
	prepExpRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example exp"}`, withForm(info.Form))
	var prepExp panelChangeReply
	if prepExpRec.Code != http.StatusOK || json.Unmarshal(prepExpRec.Body.Bytes(), &prepExp) != nil || prepExp.Preview == nil {
		t.Fatalf("prepare exp: %d %s", prepExpRec.Code, prepExpRec.Body)
	}
	now = now.Add(panelHoldFormTTL + time.Second)
	expRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepExp.Preview.Form))
	var expReply panelChangeReply
	if expRec.Code != http.StatusOK || json.Unmarshal(expRec.Body.Bytes(), &expReply) != nil || expReply.Result == nil || expReply.Result.Outcome != "review_again" {
		t.Fatalf("expired confirm = %d %s", expRec.Code, expRec.Body)
	}

	cat, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	templateID := accountOrderResolve(cat, hCodex)
	prepGuardRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example guard"}`, withForm(info.Form))
	var prepGuard panelChangeReply
	if prepGuardRec.Code != http.StatusOK || json.Unmarshal(prepGuardRec.Body.Bytes(), &prepGuard) != nil || prepGuard.Preview == nil {
		t.Fatalf("prepare guard: %d %s", prepGuardRec.Code, prepGuardRec.Body)
	}
	guard, err := accounts.CheckGuard(acctDir, templateID)
	if err != nil {
		t.Fatal(err)
	}
	heldRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepGuard.Preview.Form))
	guard.Release()
	var heldReply panelChangeReply
	if heldRec.Code != http.StatusOK || json.Unmarshal(heldRec.Body.Bytes(), &heldReply) != nil || heldReply.Connect != nil || heldReply.Result == nil || heldReply.Result.Outcome != "refused" {
		t.Fatalf("active check confirm = %d %s", heldRec.Code, heldRec.Body)
	}

	prepMaxRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example max"}`, withForm(info.Form))
	var prepMax panelChangeReply
	if prepMaxRec.Code != http.StatusOK || json.Unmarshal(prepMaxRec.Body.Bytes(), &prepMax) != nil || prepMax.Preview == nil {
		t.Fatalf("prepare max: %d %s", prepMaxRec.Code, prepMaxRec.Body)
	}
	w.h.changes.mu.Lock()
	if w.h.changes.connectAttempts == nil {
		w.h.changes.connectAttempts = map[string]*panelAccountConnectAttempt{}
	}
	for i := 0; i < accountConnectMaxAttempts; i++ {
		done := make(chan struct{})
		close(done)
		id := fmt.Sprintf("%032x", i+1)
		w.h.changes.connectAttempts[id] = &panelAccountConnectAttempt{
			view:   panelAccountConnectState{ID: id, Provider: "codex", State: "cancelled"},
			cancel: func() {},
			done:   done,
		}
	}
	w.h.changes.mu.Unlock()
	maxRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prepMax.Preview.Form))
	var maxReply panelChangeReply
	if maxRec.Code != http.StatusOK || json.Unmarshal(maxRec.Body.Bytes(), &maxReply) != nil || maxReply.Connect != nil || maxReply.Result == nil || maxReply.Result.Outcome != "refused" {
		t.Fatalf("max attempts confirm = %d %s", maxRec.Code, maxRec.Body)
	}

	savedChanges := w.h.changes
	w.h.changes = nil
	for _, tc := range []struct {
		step string
		body string
	}{
		{"prepare", `{"action":"connect_another_account","provider":"codex","label":"Example ro"}`},
		{"confirm", `{"action":"connect_another_account"}`},
		{"connect/status", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
		{"connect/cancel", `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`},
	} {
		if rec := w.request(http.MethodPost, studioAccountsPrefix+tc.step, tc.body, withForm(info.Form)); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only %s = %d, want 403", tc.step, rec.Code)
		}
	}
	w.h.changes = savedChanges
	if connectCalls.Load() != 0 {
		t.Fatalf("rejected requests invoked connectRun %d times", connectCalls.Load())
	}
}

func TestStudioAccountConnectIsolatesFromReauthAttempts(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("immutable executable admission unsupported on this platform")
	}
	w, _, _, hCodex, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, _ func(string)) error {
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
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"reauth","account":%q}`, hCodex), withForm(info.Form))
	var prepReply panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prepReply) != nil || prepReply.Preview == nil {
		t.Fatalf("prepare reauth: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"reauth"}`, withForm(prepReply.Preview.Form))
	var confReply panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &confReply) != nil || confReply.Connect == nil {
		t.Fatalf("confirm reauth: %d %s", confRec.Code, confRec.Body)
	}
	<-started

	for _, step := range []string{"connect/status", "connect/cancel"} {
		rec := w.request(http.MethodPost, studioAccountsPrefix+step, fmt.Sprintf(`{"provider":"codex","attemptId":%q}`, confReply.Connect.ID), withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Connect != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
			t.Fatalf("%s on reauth attempt should refuse: %d %s", step, rec.Code, rec.Body)
		}
	}
	close(release)
}

func TestAccountLabelByteLimit(t *testing.T) {
	label := strings.Repeat("ก", 40)
	mode := "explicit_directory"
	if msg := accountSelectionProblem("codex", label, &mode, true); msg != "" {
		t.Errorf("120-byte label rejected: %s", msg)
	}
	if msg := accountSelectionProblem("codex", label+"a", &mode, true); !strings.Contains(msg, "120 UTF-8 bytes") {
		t.Errorf("121-byte label explanation: %s", msg)
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return
	}
	w, _, _, _, _, admits, runs := setupStudioAccountCLIFixture(t, true, true)
	var info studioInfo
	rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person || info.Form == "" {
		t.Fatal("missing Studio session form")
	}
	prepare := func(value string) panelChangeReply {
		t.Helper()
		body := fmt.Sprintf(`{"action":"connect_another_account","provider":"codex","label":%q}`, value)
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", body, func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) })
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.SchemaVersion != 1 {
			t.Fatalf("unexpected prepare reply, status %d", rec.Code)
		}
		return reply
	}
	bad := prepare(label + "a")
	if bad.Preview != nil || bad.Result == nil || bad.Result.Outcome != "refused" || !strings.Contains(bad.Result.Text, "120 UTF-8 bytes") || admits.Load() != 0 || runs.Load() != 0 {
		t.Errorf("121-byte prepare: %+v", bad.Result)
	}
	ok := prepare(label)
	if ok.Result != nil || ok.Preview == nil || !strings.Contains(ok.Preview.Summary, label) || admits.Load() != 1 || runs.Load() != 0 {
		t.Fatal("expected a review without a sign-in for 120 bytes")
	}
}
