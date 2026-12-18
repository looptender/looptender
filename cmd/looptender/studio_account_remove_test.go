package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioAccountRemovePrepareConfirmAndCredentialSafety(t *testing.T) {
	w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, true)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}

	before, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	codexID := accountOrderResolve(before, hCodex)
	codexEntry := accounts.Find(&before, codexID)
	if codexEntry == nil {
		t.Fatalf("codex account %q not found", hCodex)
	}
	credFile := filepath.Join(codexEntry.Directory, "auth.json")
	if err := os.WriteFile(credFile, []byte(`{"token":"example-stay-on-disk"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(acctDir, "accounts.json")
	beforeBytes, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}

	prepBody := fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex)
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm("wrong-csrf")); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"remove","account":"acct_unknown"}`, withForm(info.Form)); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	for _, bad := range []struct {
		step string
		body string
	}{
		{"prepare", `{"action":"remove"}`},
		{"prepare", `{"action":"remove","account":"../escape"}`},
		{"prepare", fmt.Sprintf(`{"action":"remove","account":%q,"extra":true}`, hCodex)},
		{"confirm", fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex)},
		{"confirm", `{"action":"remove","extra":true}`},
	} {
		if rec := w.request(http.MethodPost, studioAccountsPrefix+bad.step, bad.body, withForm(info.Form)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d, want 400", bad.step, bad.body, rec.Code)
		}
	}

	prepRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	var prep panelChangeReply
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare remove: %d %s", prepRec.Code, prepRec.Body)
	}
	if prep.Preview.Action != studioActionAccountRemove || prep.Preview.Key != hCodex {
		t.Fatalf("preview action/key = %q/%q, want %q/%q", prep.Preview.Action, prep.Preview.Key, studioActionAccountRemove, hCodex)
	}
	if !strings.Contains(prep.Preview.Summary, "codex-b") || prep.Preview.Confirm != "Remove from catalog" {
		t.Fatalf("preview summary/confirm = %q / %q", prep.Preview.Summary, prep.Preview.Confirm)
	}
	wantCaveats(t, prep.Preview, "Warning: registered loop routes still reference this account")
	rawPrep := prepRec.Body.String()
	for _, want := range []string{"accounts.json", "untouched", "loop example-follower, route codex-headless"} {
		if !strings.Contains(rawPrep, want) {
			t.Fatalf("prepare preview missing %q: %s", want, rawPrep)
		}
	}
	for _, secretPath := range []string{codexEntry.Directory, codexEntry.CLI, codexEntry.Workdir, acctDir} {
		if secretPath != "" && strings.Contains(rawPrep, secretPath) {
			t.Fatalf("prepare preview leaked path %q: %s", secretPath, rawPrep)
		}
	}
	afterPrepBytes, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterPrepBytes) {
		t.Fatal("prepare modified accounts.json")
	}

	crossRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"refresh_quota"}`, withForm(prep.Preview.Form))
	var cross panelChangeReply
	if crossRec.Code != http.StatusOK || json.Unmarshal(crossRec.Body.Bytes(), &cross) != nil || cross.Result == nil || cross.Result.Outcome != "review_again" {
		t.Fatalf("cross-action confirm = %d %s", crossRec.Code, crossRec.Body)
	}

	prepRec = w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
	prep = panelChangeReply{}
	if prepRec.Code != http.StatusOK || json.Unmarshal(prepRec.Body.Bytes(), &prep) != nil || prep.Preview == nil {
		t.Fatalf("prepare 2: %d %s", prepRec.Code, prepRec.Body)
	}
	confRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(prep.Preview.Form))
	var conf panelChangeReply
	if confRec.Code != http.StatusOK || json.Unmarshal(confRec.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm remove: %d %s", confRec.Code, confRec.Body)
	}
	for _, want := range []string{"codex-b", "untouched", "Existing loop routes referencing this account were not edited."} {
		if !strings.Contains(conf.Result.Text, want) {
			t.Fatalf("confirm text missing %q: %q", want, conf.Result.Text)
		}
	}

	after, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != 1 || after.Handle(after.Entries[0].ID) != hClaude {
		t.Fatalf("catalog after remove = %+v, want only %q", after.Entries, hClaude)
	}
	if b, err := os.ReadFile(credFile); err != nil || string(b) != `{"token":"example-stay-on-disk"}` {
		t.Fatalf("credential file on disk touched: err=%v body=%q", err, b)
	}

	replayRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(prep.Preview.Form))
	var replay panelChangeReply
	if replayRec.Code != http.StatusOK || json.Unmarshal(replayRec.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("replay confirm = %d %s", replayRec.Code, replayRec.Body)
	}

	w.h.changes.registry = filepath.Join(t.TempDir(), "empty-registry")
	prepUnrefRec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hClaude), withForm(info.Form))
	var prepUnref panelChangeReply
	if prepUnrefRec.Code != http.StatusOK || json.Unmarshal(prepUnrefRec.Body.Bytes(), &prepUnref) != nil || prepUnref.Preview == nil {
		t.Fatalf("prepare unreferenced remove: %d %s", prepUnrefRec.Code, prepUnrefRec.Body)
	}
	wantCaveats(t, prepUnref.Preview)
	if !strings.Contains(prepUnrefRec.Body.String(), "No registered loop on this device references this account.") {
		t.Fatalf("unreferenced preview missing no-reference line: %s", prepUnrefRec.Body)
	}
	confUnrefRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(prepUnref.Preview.Form))
	var confUnref panelChangeReply
	if confUnrefRec.Code != http.StatusOK || json.Unmarshal(confUnrefRec.Body.Bytes(), &confUnref) != nil || confUnref.Result == nil || confUnref.Result.Outcome != "done" {
		t.Fatalf("confirm unreferenced remove: %d %s", confUnrefRec.Code, confUnrefRec.Body)
	}
	if strings.Contains(confUnref.Result.Text, "Existing loop routes") {
		t.Fatalf("unreferenced confirm unexpectedly mentioned loop routes: %q", confUnref.Result.Text)
	}
}

func TestStudioAccountRemoveGuardDriftExpiryAndReadOnly(t *testing.T) {
	w, acctDir, _, hClaude, hCodex, _ := setupStudioAccountsFixture(t, true, true)
	now := dockNow
	w.h.changes.now = func() time.Time { return now }
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	f, err := accounts.Load(acctDir)
	if err != nil {
		t.Fatal(err)
	}
	codexID := accountOrderResolve(f, hCodex)
	prepBody := fmt.Sprintf(`{"action":"remove","account":%q}`, hCodex)

	prep := func() *panelPreview {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", prepBody, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
			t.Fatalf("prepare remove: %d %s", rec.Code, rec.Body)
		}
		return reply.Preview
	}

	p := prep()
	guard, err := accounts.CheckGuard(acctDir, codexID)
	if err != nil {
		t.Fatal(err)
	}
	heldRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(p.Form))
	guard.Release()
	var held panelChangeReply
	if heldRec.Code != http.StatusOK || json.Unmarshal(heldRec.Body.Bytes(), &held) != nil || held.Result == nil || held.Result.Outcome != "refused" || !held.Result.Retry || !strings.Contains(held.Result.Text, "running") {
		t.Fatalf("confirm while check guard held = %d %s", heldRec.Code, heldRec.Body)
	}

	p = prep()
	now = now.Add(panelHoldFormTTL + time.Second)
	expRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(p.Form))
	var exp panelChangeReply
	if expRec.Code != http.StatusOK || json.Unmarshal(expRec.Body.Bytes(), &exp) != nil || exp.Result == nil || exp.Result.Outcome != "review_again" || !exp.Result.Retry {
		t.Fatalf("expired confirm = %d %s", expRec.Code, expRec.Body)
	}

	p = prep()
	if err := accounts.Update(acctDir, func(cat *accounts.File) error {
		for i := range cat.Entries {
			if cat.Entries[i].ID == codexID {
				cat.Entries[i] = accounts.Revise(*cat, cat.Entries[i], cat.Entries[i], "person", now, []string{"HOME=/example"})
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	driftRec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(p.Form))
	var drift panelChangeReply
	if driftRec.Code != http.StatusOK || json.Unmarshal(driftRec.Body.Bytes(), &drift) != nil || drift.Result == nil || drift.Result.Outcome != "refused" || !drift.Result.Retry || !strings.Contains(drift.Result.Text, "changed since this review") {
		t.Fatalf("drifted confirm = %d %s", driftRec.Code, driftRec.Body)
	}
	after, err := accounts.Load(acctDir)
	if err != nil || accounts.Find(&after, codexID) == nil {
		t.Fatalf("drifted confirm removed account: err=%v entries=%+v", err, after.Entries)
	}

	w.h.changes.registry = filepath.Join(t.TempDir(), "broken-registry")
	if err := os.MkdirAll(w.h.changes.registry, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.h.changes.registry, "registry.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	pUnreadable := prep()
	wantCaveats(t, pUnreadable, "Warning: not every registered loop could be read to verify route references.")

	savedChanges := w.h.changes
	w.h.changes = nil
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"remove","account":%q}`, hClaude), withForm(info.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only prepare remove = %d, want 403", rec.Code)
	}
	if rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"remove"}`, withForm(pUnreadable.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only confirm remove = %d, want 403", rec.Code)
	}
	w.h.changes = savedChanges
}
