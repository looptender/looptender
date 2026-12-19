package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioRemoveAccountEndToEnd(t *testing.T) {
	w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}

	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person || info.Changes != "all" || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	pageRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if pageRec.Code != http.StatusOK || !strings.HasPrefix(pageRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("studio/accounts: %d %s %s", pageRec.Code, pageRec.Header().Get("Content-Type"), pageRec.Body)
	}
	html := pageRec.Body.String()
	for _, want := range []string{
		`data-account-action="remove"`,
		fmt.Sprintf(`data-account-id="%s"`, hClaude),
		fmt.Sprintf(`data-account-id="%s"`, hCodex),
		`aria-label="Remove claude-a from catalog"`,
		`aria-label="Remove codex-b from catalog"`,
		`>Remove…</button>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("studio/accounts HTML missing %q", want)
		}
	}

	jsRec := w.request(http.MethodGet, studioPagePrefix+"assets/studio.js", "", nil)
	if jsRec.Code != http.StatusOK || !strings.Contains(jsRec.Body.String(), `action === "remove"`) {
		t.Fatalf("studio/assets/studio.js: %d missing remove wiring", jsRec.Code)
	}
	cssRec := w.request(http.MethodGet, studioPagePrefix+"assets/studio.css", "", nil)
	if cssRec.Code != http.StatusOK || !strings.Contains(cssRec.Body.String(), `.account-remove-btn`) {
		t.Fatalf("studio/assets/studio.css: %d missing .account-remove-btn", cssRec.Code)
	}

	var snapBefore studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snapBefore) != nil {
		t.Fatalf("snapshot before remove: %d %s", rec.Code, rec.Body)
	}
	if len(snapBefore.Accounts.Items) != 2 {
		t.Fatalf("snapshot before remove has %d accounts, want 2: %+v", len(snapBefore.Accounts.Items), snapBefore.Accounts.Items)
	}

	prepBody := fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex)
	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare remove: %d %s", prepRec.Code, prepRec.Body)
	}
	if prep.Preview.Action != studioActionAccountRemove || prep.Preview.Key != hCodex || prep.Preview.Confirm != "Remove from catalog" {
		t.Fatalf("unexpected preview: %+v", prep.Preview)
	}
	wantCaveats(t, prep.Preview, "Warning: registered loop routes still reference this account")
	if !strings.Contains(prepRec.Body.String(), "loop example-follower, route codex-headless") {
		t.Fatalf("prepare preview missing loop route reference: %s", prepRec.Body)
	}

	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm remove: %d %s", confRec.Code, confRec.Body)
	}

	afterCatalog, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCatalog.Entries) != 1 || afterCatalog.Handle(afterCatalog.Entries[0].ID) != hClaude {
		t.Fatalf("catalog after remove = %+v, want only %q", afterCatalog.Entries, hClaude)
	}

	var snapAfter studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snapAfter) != nil {
		t.Fatalf("snapshot after remove: %d %s", rec.Code, rec.Body)
	}
	if len(snapAfter.Accounts.Items) != 1 || snapAfter.Accounts.Items[0].ID != hClaude {
		t.Fatalf("snapshot after remove = %+v, want only %q", snapAfter.Accounts.Items, hClaude)
	}

	afterPageRec := w.request(http.MethodGet, studioPagePrefix+"accounts", "", nil)
	if afterPageRec.Code != http.StatusOK {
		t.Fatalf("studio/accounts after remove: %d %s", afterPageRec.Code, afterPageRec.Body)
	}
	afterHTML := afterPageRec.Body.String()
	if strings.Contains(afterHTML, fmt.Sprintf(`data-account-id="%s"`, hCodex)) || strings.Contains(afterHTML, `aria-label="Remove codex-b from catalog"`) {
		t.Fatalf("studio/accounts after remove still shows removed account %q", hCodex)
	}
	if !strings.Contains(afterHTML, fmt.Sprintf(`data-account-id="%s"`, hClaude)) || !strings.Contains(afterHTML, `aria-label="Remove claude-a from catalog"`) {
		t.Fatalf("studio/accounts after remove missing remaining account %q", hClaude)
	}
}

func TestStudioRemoveAccountEndToEndRefusals(t *testing.T) {
	assertCatalogIntact := func(t *testing.T, acctDir, hClaude, hCodex string) {
		t.Helper()
		f, err := accounts.Load(acctDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Entries) != 2 || f.Handle(f.Entries[0].ID) != hClaude || f.Handle(f.Entries[1].ID) != hCodex {
			t.Fatalf("catalog changed unexpectedly: %+v", f.Entries)
		}
	}

	t.Run("non-person", func(t *testing.T) {
		w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, false)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Person {
			t.Fatalf("non-person info: %d %s", rec.Code, rec.Body)
		}
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("non-person prepare remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("non-person confirm remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertCatalogIntact(t, acctDir, hClaude, hCodex)
	})

	t.Run("controls-only", func(t *testing.T) {
		w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, false, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Changes != "controls" {
			t.Fatalf("controls-only info: %d %s", rec.Code, rec.Body)
		}
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("controls-only prepare remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("controls-only confirm remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertCatalogIntact(t, acctDir, hClaude, hCodex)
	})

	t.Run("read-only", func(t *testing.T) {
		w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, true)
		var info studioInfo
		if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		w.h.changes = nil
		withForm := func(r *http.Request) { r.Header.Set(panelFormHeader, info.Form) }
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex), withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only prepare remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm); rec.Code != http.StatusForbidden {
			t.Fatalf("read-only confirm remove = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		assertCatalogIntact(t, acctDir, hClaude, hCodex)
	})

	t.Run("remote", func(t *testing.T) {
		_, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, true)
		h := newRemoteHarness(t)
		h.rs.reader.accountsDir = acctDir
		h.rs.reader.forget()
		h.pairAndSignIn()

		pageRec := h.do(http.MethodGet, "/studio/accounts", nil, nil)
		if pageRec.Code != http.StatusOK || !strings.HasPrefix(pageRec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("remote /studio/accounts = %d %s", pageRec.Code, pageRec.Body)
		}
		prepRec := h.do(http.MethodPost, "/api/v2/accounts/prepare", map[string]string{"action": "remove", "account": hCodex}, nil)
		if prepRec.Code != http.StatusForbidden {
			t.Fatalf("remote prepare remove = %d, want 403 (%s)", prepRec.Code, prepRec.Body)
		}
		confRec := h.do(http.MethodPost, "/api/v2/accounts/confirm", map[string]string{"action": "remove"}, nil)
		if confRec.Code != http.StatusForbidden {
			t.Fatalf("remote confirm remove = %d, want 403 (%s)", confRec.Code, confRec.Body)
		}
		assertCatalogIntact(t, acctDir, hClaude, hCodex)
	})
}
