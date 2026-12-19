package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioConnectAccountAndPausePollingEndToEnd(t *testing.T) {
	w, acctDir, _, hCodex, _, admitCalls, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	w.h.changes.connectRun = func(ctx context.Context, _ accounts.Entry, _ []string, progress func(string)) error {
		connectCalls.Add(1)
		progress("https://example.com/oauth/authorize?state=example_e2e")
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

	catalog, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	codexID := accountOrderResolve(catalog, hCodex)
	template := accounts.Find(&catalog, codexID)
	if template == nil {
		t.Fatalf("failed to resolve codex handle %q", hCodex)
	}
	now := w.h.changes.reader.clock()
	pollingDir := filepath.Join(filepath.Dir(template.Directory), "codex-polling")
	if err := os.MkdirAll(pollingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var pollingID string
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{
			Label:     "codex-polling",
			Provider:  "codex",
			Mode:      "explicit_directory",
			Directory: pollingDir,
			CLI:       template.CLI,
			Workdir:   template.Workdir,
		}, "person", now, os.Environ())
		f.Entries = append(f.Entries, e)
		pollingID = e.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	catalog, err = accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	hPolling := catalog.Handle(pollingID)
	if err := setAccountUsagePolling(acctDir, pollingID, true, nil, os.Environ(), func() time.Time { return now }); err != nil {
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

	wantProviders := panelConnectProvidersFor(runtime.GOOS, runtime.GOARCH)

	snapRec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", snapRec.Code, snapRec.Body)
	}
	studioValidateServed(t, "snapshot", snapRec.Body.Bytes())
	var snap studioSnapshot
	if err := json.Unmarshal(snapRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if !slices.Equal(snap.Accounts.ConnectProviders, wantProviders) {
		t.Fatalf("snapshot accounts.connectProviders = %v, want %v", snap.Accounts.ConnectProviders, wantProviders)
	}
	var pollingState string
	for _, item := range snap.Accounts.Items {
		if item.ID == hPolling {
			pollingState = item.Updates.State
		}
	}
	if pollingState != studioUpdatesRunning {
		t.Fatalf("polling account updates.state = %q, want %q", pollingState, studioUpdatesRunning)
	}

	pageRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if pageRec.Code != http.StatusOK || !strings.HasPrefix(pageRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("studio/accounts: %d %s %s", pageRec.Code, pageRec.Header().Get("Content-Type"), pageRec.Body)
	}
	html := pageRec.Body.String()
	if len(wantProviders) > 0 {
		for _, want := range []string{
			`data-account-connect`,
			`>Connect account…</button>`,
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("studio/accounts HTML missing %q", want)
			}
		}
	}
	for _, want := range []string{
		`data-account-action="pause_usage_updates"`,
		fmt.Sprintf(`data-account-id="%s"`, hPolling),
		`aria-label="Pause polling for codex-polling"`,
		`>Pause polling…</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("studio/accounts HTML missing %q", want)
		}
	}

	jsRec := w.request(http.MethodGet, studioPagePrefix+"assets/studio.js", "", nil)
	if jsRec.Code != http.StatusOK || !strings.Contains(jsRec.Body.String(), `connect_another_account`) || !strings.Contains(jsRec.Body.String(), `pause_usage_updates`) {
		t.Fatalf("studio/assets/studio.js: %d missing connect or pause wiring", jsRec.Code)
	}
	cssRec := w.request(http.MethodGet, studioPagePrefix+"assets/studio.css", "", nil)
	if cssRec.Code != http.StatusOK || !strings.Contains(cssRec.Body.String(), `.account-connect-btn`) {
		t.Fatalf("studio/assets/studio.css: %d missing .account-connect-btn", cssRec.Code)
	}

	emptyDir := filepath.Join(t.TempDir(), "empty-accounts")
	if err := os.MkdirAll(emptyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wEmpty, _ := newStudioWorld(t, "")
	wEmpty.h.changes.personSession = func(string) bool { return true }
	wEmpty.h.changes.reader.accountsDir = emptyDir
	wEmpty.h.changes.reader.forget()
	wEmpty.h.studio.forget()

	emptySnapRec := wEmpty.request(http.MethodGet, studioSnapshotPath, "", nil)
	if emptySnapRec.Code != http.StatusOK {
		t.Fatalf("empty snapshot: %d %s", emptySnapRec.Code, emptySnapRec.Body)
	}
	studioValidateServed(t, "snapshot", emptySnapRec.Body.Bytes())
	var emptySnap studioSnapshot
	if err := json.Unmarshal(emptySnapRec.Body.Bytes(), &emptySnap); err != nil {
		t.Fatalf("decode empty snapshot: %v", err)
	}
	if !slices.Equal(emptySnap.Accounts.ConnectProviders, wantProviders) {
		t.Fatalf("empty snapshot accounts.connectProviders = %v, want %v", emptySnap.Accounts.ConnectProviders, wantProviders)
	}
	emptyPageRec := wEmpty.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if emptyPageRec.Code != http.StatusOK || !strings.HasPrefix(emptyPageRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("empty studio/accounts: %d %s", emptyPageRec.Code, emptyPageRec.Body)
	}
	emptyHTML := emptyPageRec.Body.String()
	if !strings.Contains(emptyHTML, "No accounts yet.") {
		t.Fatalf("empty studio/accounts missing empty-state copy")
	}
	if len(wantProviders) > 0 && (!strings.Contains(emptyHTML, `data-account-connect`) || !strings.Contains(emptyHTML, `>Connect account…</button>`)) {
		t.Fatalf("empty studio/accounts missing Connect account button")
	}

	if !slices.Contains(wantProviders, "codex") {
		return
	}

	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person || info.Changes != "all" || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	prepBody := `{"action":"connect_another_account","provider":"codex","label":"Example second"}`
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare connect_another_account: %d %s", prepRec.Code, prepRec.Body)
	}
	if prep.Preview.Action != studioActionAccountConnect || prep.Preview.Key != "codex" || prep.Preview.AttemptID == "" {
		t.Fatalf("unexpected preview: %+v", prep.Preview)
	}
	if admitCalls.Load() != 1 || connectCalls.Load() != 0 {
		t.Fatalf("prepare calls: admit=%d connect=%d", admitCalls.Load(), connectCalls.Load())
	}

	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"connect_another_account"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Connect == nil {
		t.Fatalf("confirm connect_another_account: %d %s", confRec.Code, confRec.Body)
	}
	if conf.Result.Outcome != "done" || conf.Connect.ID != prep.Preview.AttemptID || conf.Connect.Provider != "codex" || conf.Connect.State != "waiting" {
		t.Fatalf("confirm reply = %+v %+v", conf.Result, conf.Connect)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("connectRun did not start")
	}

	attemptBody := fmt.Sprintf(`{"provider":"codex","attemptId":%q}`, conf.Connect.ID)
	studioValidateServed(t, "accountConnectAttemptRequest", []byte(attemptBody))
	statusRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/status", attemptBody, withForm(info.Form))
	var statusReply panelChangeReply
	if statusRec.Code != http.StatusOK || json.Unmarshal(statusRec.Body.Bytes(), &statusReply) != nil || statusReply.Connect == nil {
		t.Fatalf("connect/status: %d %s", statusRec.Code, statusRec.Body)
	}
	if statusReply.Connect.State != "waiting" || statusReply.Connect.SignInURL != "https://example.com/oauth/authorize?state=example_e2e" {
		t.Fatalf("connect/status reply = %+v", statusReply.Connect)
	}

	cancelRec := w.request(http.MethodPost, studioAccountsPrefix+"connect/cancel", attemptBody, withForm(info.Form))
	var cancelReply panelChangeReply
	if cancelRec.Code != http.StatusOK || json.Unmarshal(cancelRec.Body.Bytes(), &cancelReply) != nil || cancelReply.Connect == nil {
		t.Fatalf("connect/cancel: %d %s", cancelRec.Code, cancelRec.Body)
	}
	if cancelReply.Connect.State != "cancelled" {
		t.Fatalf("connect/cancel state = %q, want cancelled", cancelReply.Connect.State)
	}
}

func TestStudioConnectAccountEndToEndRefusals(t *testing.T) {
	attemptBody := `{"provider":"codex","attemptId":"0123456789abcdef0123456789abcdef"}`
	prepBody := `{"action":"connect_another_account","provider":"codex","label":"Example blocked"}`
	confBody := `{"action":"connect_another_account"}`

	checkAllRefused := func(t *testing.T, w studioWorld, form string) {
		t.Helper()
		withForm := func(r *http.Request) {
			if form != "" {
				r.Header.Set(panelFormHeader, form)
			}
		}
		for _, tc := range []struct {
			path string
			body string
		}{
			{studioAccountsPrefix + "prepare", prepBody},
			{studioAccountsPrefix + "confirm", confBody},
			{studioAccountsPrefix + "connect/status", attemptBody},
			{studioAccountsPrefix + "connect/cancel", attemptBody},
		} {
			if rec := w.request(http.MethodPost, tc.path, tc.body, withForm); rec.Code != http.StatusForbidden {
				t.Fatalf("POST %s = %d, want 403 (%s)", tc.path, rec.Code, rec.Body)
			}
		}
	}

	t.Run("non-person", func(t *testing.T) {
		w, _, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, false)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Person {
			t.Fatalf("non-person info: %d %s", rec.Code, rec.Body)
		}
		checkAllRefused(t, w, info.Form)
	})

	t.Run("controls-only", func(t *testing.T) {
		w, _, _, _, _, _, _ := setupStudioAccountCLIFixture(t, false, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Changes != "controls" {
			t.Fatalf("controls-only info: %d %s", rec.Code, rec.Body)
		}
		checkAllRefused(t, w, info.Form)
	})

	t.Run("read-only", func(t *testing.T) {
		w, _, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		origChanges := w.h.changes
		t.Cleanup(func() { w.h.changes = origChanges })
		w.h.changes = nil
		checkAllRefused(t, w, info.Form)
	})

	t.Run("remote", func(t *testing.T) {
		_, acctDir, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
		h := newRemoteHarness(t)
		h.rs.reader.accountsDir = acctDir
		h.rs.reader.forget()
		h.pairAndSignIn()

		pageRec := h.do(http.MethodGet, "/studio/accounts", nil, nil)
		if pageRec.Code != http.StatusOK || !strings.HasPrefix(pageRec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("remote /studio/accounts = %d %s", pageRec.Code, pageRec.Body)
		}
		for _, tc := range []struct {
			path string
			body map[string]string
		}{
			{"/api/v2/accounts/prepare", map[string]string{"action": "connect_another_account", "provider": "codex", "label": "Example remote"}},
			{"/api/v2/accounts/confirm", map[string]string{"action": "connect_another_account"}},
			{"/api/v2/accounts/connect/status", map[string]string{"provider": "codex", "attemptId": "0123456789abcdef0123456789abcdef"}},
			{"/api/v2/accounts/connect/cancel", map[string]string{"provider": "codex", "attemptId": "0123456789abcdef0123456789abcdef"}},
		} {
			if rec := h.do(http.MethodPost, tc.path, tc.body, nil); rec.Code != http.StatusForbidden {
				t.Fatalf("remote POST %s = %d, want 403 (%s)", tc.path, rec.Code, rec.Body)
			}
		}
	})
}
