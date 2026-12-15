package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioOneClickSignInCheckRecordsTheLoginAndSaysWhatItFound(t *testing.T) {
	w, acctDir, _, hCodex, quotaCalls, _, connectCalls := setupStudioAccountCLIFixture(t, true, true)
	f, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	var hClaude string
	for _, e := range f.Entries {
		if e.Provider == "claude-code" {
			hClaude = f.Handle(e.ID)
		}
	}
	if hClaude == "" {
		t.Fatal("no Claude Code entry in the fixture")
	}
	clock := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	w.h.changes.now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	status := `{"loggedIn":true,"authMethod":"claude.ai","email":"private-one@example.com","orgId":"example-org"}`
	var runs atomic.Int64
	w.h.changes.checkRun = func(_ context.Context, _ string, args, _ []string, _ string) ([]byte, error) {
		runs.Add(1)
		if args[0] == "--version" {
			return []byte("2.1.318 (Claude Code)"), nil
		}
		if args[0] == "auth" {
			return []byte(status), nil
		}
		return nil, fmt.Errorf("unexpected %v", args)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	loginOf := func() *accounts.LoginView {
		rec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
		var snap struct {
			Accounts struct {
				Items []struct {
					ID    string              `json:"id"`
					Login *accounts.LoginView `json:"login"`
				} `json:"items"`
			} `json:"accounts"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
			t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
		}
		for _, a := range snap.Accounts.Items {
			if a.ID == hClaude {
				return a.Login
			}
		}
		t.Fatal("the Claude Code entry is not in the snapshot")
		return nil
	}
	if l := loginOf(); l != nil {
		t.Fatalf("an unchecked entry claimed a login: %+v", l)
	}
	check := func(handle string) panelChangeReply {
		return studioPost(t, w, studioAccountsPrefix+"check", fmt.Sprintf(`{"account":%q}`, handle), info.Form)
	}

	got := check(hClaude)
	if got.Result == nil || got.Result.Outcome != "done" || got.Preview != nil {
		t.Fatalf("present: %+v", got)
	}
	if l := loginOf(); l == nil || l.State != "checked" {
		t.Fatalf("the check was not recorded: %+v", l)
	}

	status = `{"loggedIn":false}`
	before := loginOf().CheckedAt
	got = check(hClaude)
	if got.Result == nil || got.Result.Outcome != "failed" || !strings.Contains(got.Result.Text, "reports no login for this entry. Nothing was recorded.") {
		t.Fatalf("absent: %+v", got.Result)
	}
	if l := loginOf(); l == nil || !l.CheckedAt.Equal(before) {
		t.Fatalf("a check that found no login changed the record: %+v", l)
	}

	status = `{"loggedIn":true,"authMethod":"claude.ai"}`
	got = check(hClaude)
	if got.Result == nil || got.Result.Outcome != "uncertain" || !strings.Contains(got.Result.Text, "did not say which account. Nothing was recorded.") {
		t.Fatalf("no identity: %+v", got.Result)
	}

	got = check(hCodex)
	if got.Result == nil || got.Result.Outcome == "done" {
		t.Fatalf("a Codex check whose status command failed reported done: %+v", got.Result)
	}

	raw, _ := json.Marshal(loginOf())
	if strings.Contains(string(raw), "private-one") || strings.Contains(string(raw), "example-org") {
		t.Fatalf("identity shown: %s", raw)
	}
	if quotaCalls.Load() != 0 || connectCalls.Load() != 0 {
		t.Fatalf("a sign-in check read quota %d times or signed in %d times", quotaCalls.Load(), connectCalls.Load())
	}
	if rec := w.request(http.MethodGet, studioAccountsPrefix+"check", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET check = %d, want 404", rec.Code)
	}
	n := runs.Load()
	for _, tc := range []struct {
		body, form string
		want       int
	}{
		{fmt.Sprintf(`{"account":%q}`, hClaude), "wrong-form", http.StatusForbidden},
		{fmt.Sprintf(`{"account":%q}`, hClaude), "", http.StatusForbidden},
		{`{"account":"acct_unknown"}`, info.Form, http.StatusNotFound},
		{fmt.Sprintf(`{"account":%q,"extra":"bad"}`, hClaude), info.Form, http.StatusBadRequest},
	} {
		rec := w.request(http.MethodPost, studioAccountsPrefix+"check", tc.body, func(r *http.Request) {
			if tc.form != "" {
				r.Header.Set(panelFormHeader, tc.form)
			}
		})
		if rec.Code != tc.want {
			t.Errorf("%s with %q = %d, want %d", tc.body, tc.form, rec.Code, tc.want)
		}
	}
	if runs.Load() != n {
		t.Fatalf("a refused check ran the provider's command")
	}
}
