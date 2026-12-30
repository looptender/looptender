package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

type studioHoldsWorld struct {
	studioWorld
	t       *testing.T
	dir     string
	account string
	handle  string
	form    string
}

func newStudioHoldsWorld(t *testing.T, person bool) studioHoldsWorld {
	t.Helper()
	w, dir, _, handle, _, _ := setupStudioAccountsFixture(t, true, person)
	prev := providerRestrictionsAccountsDir
	providerRestrictionsAccountsDir = dir
	t.Cleanup(func() { providerRestrictionsAccountsDir = prev })
	reg, err := registry.Load(w.h.changes.registry)
	if err != nil || len(reg.Entries) != 1 {
		t.Fatalf("registry: %+v %v", reg, err)
	}
	if err := state.Save(reg.Entries[0].StateDir, state.File{ActiveTarget: "primary", CheckedAt: dockNow.Add(-time.Minute), CheckFinishedAt: dockNow.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	return studioHoldsWorld{studioWorld: w, t: t, dir: dir, account: accountOrderResolve(f, handle), handle: handle, form: info.Form}
}

func (w studioHoldsWorld) restrict(account, code string) {
	w.t.Helper()
	ev := evidence.Detail{Source: "claude_result", Code: code, HTTPStatus: evidence.Number(403)}
	if err := accounts.RecordProviderRestriction(w.dir, accounts.ProviderRestriction{Provider: "claude-code", RecordedAt: dockNow.Add(-time.Hour), Loop: "example-follower", Evidence: &ev, Account: account}); err != nil {
		w.t.Fatal(err)
	}
	w.h.changes.reader.forget()
}

func (w studioHoldsWorld) hold(account string, at time.Time) {
	w.t.Helper()
	ev := evidence.Detail{Source: "claude_result", Code: "billing_error"}
	if err := accounts.RecordAccountHold(w.dir, accounts.AccountHold{Provider: "claude-code", Account: account, RecordedAt: at, Loop: "example-follower", Evidence: &ev, SetBy: accounts.HoldSetBySignal}); err != nil {
		w.t.Fatal(err)
	}
	w.h.changes.reader.forget()
}

func (w studioHoldsWorld) served() studioAccounts {
	w.t.Helper()
	w.h.changes.reader.forget()
	report := w.h.changes.reader.read(w.t.Context(), false)
	return buildStudioSnapshot(report, "").Accounts
}

func (w studioHoldsWorld) post(step, form, body string, wantStatus int) panelChangeReply {
	w.t.Helper()
	rec := w.request(http.MethodPost, studioAccountsPrefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	if rec.Code != wantStatus {
		w.t.Fatalf("%s %s = %d, want %d: %s", step, body, rec.Code, wantStatus, rec.Body)
	}
	if strings.Contains(rec.Body.String(), w.dir) {
		w.t.Fatalf("%s %s names the accounts folder: %s", step, body, rec.Body)
	}
	var reply panelChangeReply
	if wantStatus == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			w.t.Fatal(err)
		}
	}
	return reply
}

func (w studioHoldsWorld) review(body string) *panelPreview {
	w.t.Helper()
	reply := w.post("prepare", w.form, body, http.StatusOK)
	if reply.Preview == nil {
		w.t.Fatalf("prepare %s: %+v", body, reply.Result)
	}
	return reply.Preview
}

func (w studioHoldsWorld) outcome(step, form, body, want string) string {
	w.t.Helper()
	reply := w.post(step, form, body, http.StatusOK)
	if reply.Result == nil || reply.Result.Outcome != want {
		w.t.Fatalf("%s %s: %+v, want %s", step, body, reply, want)
	}
	return reply.Result.Text
}

func (w studioHoldsWorld) records() string {
	w.t.Helper()
	text := ""
	for _, name := range []string{"provider-restrictions.json", "account-holds.json"} {
		raw, err := os.ReadFile(filepath.Join(w.dir, name))
		if err != nil && !os.IsNotExist(err) {
			w.t.Fatal(err)
		}
		text += string(raw) + "\n"
	}
	return text
}

func wantHoldShape(t *testing.T, h studioAccountHold) {
	t.Helper()
	doc, err := os.ReadFile("../../docs/studio-api.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	def := studioSchemaDefinitions(t, doc)["accountHold"].(map[string]any)
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for name := range got {
		if _, ok := def["properties"].(map[string]any)[name]; !ok {
			t.Errorf("the schema has no accountHold.%s", name)
		}
	}
	for _, name := range def["required"].([]any) {
		if got[name.(string)] == nil {
			t.Errorf("accountHold.%s is required and missing: %s", name, raw)
		}
	}
}

func TestStudioServesHolds(t *testing.T) {
	w := newStudioHoldsWorld(t, true)
	if a := w.served(); a.Holds != nil || a.HoldsUnread {
		t.Fatalf("nothing is held, served %+v unread %v", a.Holds, a.HoldsUnread)
	}
	const gone = "fedcba9876543210fedcba9876543210"
	w.restrict(w.account, "permission_error")
	w.hold(gone, dockNow.Add(-2*time.Hour))
	a := w.served()
	if len(a.Holds) != 2 || a.HoldsUnread {
		t.Fatalf("holds = %+v unread %v", a.Holds, a.HoldsUnread)
	}
	p, h := a.Holds[0], a.Holds[1]
	wantHoldShape(t, p)
	wantHoldShape(t, h)
	if p.Scope != "provider" || p.Provider != "claude-code" || p.Account != w.handle || p.AccountLabel != "claude-a" || p.Signal != "permission_error, HTTP 403" ||
		!slices.Equal(p.Can, []string{"clear", "narrow"}) || p.NarrowBlocked != "" || !slices.Equal(p.Loops, []string{"example-follower"}) {
		t.Errorf("provider hold = %+v", p)
	}
	if h.Scope != "account" || h.Account == "" || h.AccountLabel != "an account no longer listed" || h.Signal != "billing_error" || h.SetBy != accounts.HoldSetBySignal ||
		!slices.Equal(h.Can, []string{"clear"}) || len(h.Loops) != 0 {
		t.Errorf("account hold = %+v", h)
	}
	if raw, err := json.Marshal(a); err != nil || strings.Contains(string(raw), gone) || strings.Contains(string(raw), w.account) {
		t.Errorf("the snapshot carries a catalog id (%v): %s", err, raw)
	}
	if loose, _ := studioReadHolds(w.dir, nil, nil); len(loose) != 2 || loose[0].Account == w.account || loose[1].Account == gone || loose[1].Account == "" {
		t.Errorf("without a catalog = %+v", loose)
	}
	for _, it := range a.Items {
		if it.held != (it.ID == w.handle) {
			t.Errorf("%s held = %v", it.Label, it.held)
		}
	}

	w.restrict(gone, "permission_error")
	if p := w.served().Holds[0]; !p.SeveralRefused || slices.Contains(p.Can, "narrow") || !strings.Contains(p.NarrowBlocked, "ore than one account") {
		t.Errorf("two refused accounts = %+v", p)
	}

	if err := os.WriteFile(filepath.Join(w.dir, "account-holds.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := w.served(); !a.HoldsUnread || len(a.Holds) != 1 || slices.Contains(a.Holds[0].Can, "narrow") {
		t.Errorf("unreadable record: unread %v holds %+v", a.HoldsUnread, a.Holds)
	}
	w.outcome("prepare", w.form, `{"action":"clear_provider_restriction","provider":"claude-code"}`, "refused")
}

func TestStudioNarrowsThenClearsAHold(t *testing.T) {
	w := newStudioHoldsWorld(t, true)
	w.restrict(w.account, "permission_error")
	narrow := fmt.Sprintf(`{"action":"narrow_provider_restriction","provider":"claude-code","account":%q}`, w.handle)
	before := w.records()
	pv := w.review(narrow)
	if pv.Confirm != "Hold only this account" || !strings.Contains(pv.Title, "claude-a") || !strings.Contains(fmt.Sprint(pv.Lines), "example-follower") {
		t.Errorf("review = %+v", pv)
	}
	if w.records() != before {
		t.Fatal("prepare changed a record")
	}
	w.outcome("confirm", pv.Form, `{"action":"clear_provider_restriction"}`, "review_again")
	if w.records() != before {
		t.Fatal("a confirm for another action changed a record")
	}
	pv = w.review(narrow)
	w.outcome("confirm", pv.Form, `{"action":"narrow_provider_restriction"}`, "done")
	w.outcome("confirm", pv.Form, `{"action":"narrow_provider_restriction"}`, "review_again")
	a := w.served()
	if len(a.Holds) != 1 || a.Holds[0].Scope != "account" || a.Holds[0].Account != w.handle || a.Holds[0].SetBy != accounts.HoldSetByPerson {
		t.Fatalf("after narrowing = %+v", a.Holds)
	}
	w.outcome("prepare", w.form, narrow, "review_again")

	pv = w.review(fmt.Sprintf(`{"action":"clear_account_hold","account":%q}`, w.handle))
	w.outcome("confirm", pv.Form, `{"action":"clear_account_hold"}`, "done")
	if a := w.served(); a.Holds != nil {
		t.Fatalf("after clearing = %+v", a.Holds)
	}

	w.restrict("", "account_on_hold")
	pv = w.review(`{"action":"clear_provider_restriction","provider":"claude-code"}`)
	w.outcome("confirm", pv.Form, `{"action":"clear_provider_restriction"}`, "done")
	if a := w.served(); a.Holds != nil {
		t.Fatalf("after clearing the provider = %+v", a.Holds)
	}
}

func TestStudioHoldChangedAfterItsReview(t *testing.T) {
	const gone = "fedcba9876543210fedcba9876543210"
	for _, action := range []string{"clear_provider_restriction", "narrow_provider_restriction"} {
		w := newStudioHoldsWorld(t, true)
		w.restrict(w.account, "permission_error")
		body := `{"action":"clear_provider_restriction","provider":"claude-code"}`
		if action == "narrow_provider_restriction" {
			body = fmt.Sprintf(`{"action":%q,"provider":"claude-code","account":%q}`, action, w.handle)
		}
		pv := w.review(body)
		w.restrict(gone, "permission_error")
		before := w.records()
		w.outcome("confirm", pv.Form, fmt.Sprintf(`{"action":%q}`, action), "review_again")
		if w.records() != before {
			t.Errorf("%s applied to a hold nobody reviewed", action)
		}
	}
	again := newStudioHoldsWorld(t, true)
	again.restrict(again.account, "permission_error")
	narrowed := again.review(fmt.Sprintf(`{"action":"narrow_provider_restriction","provider":"claude-code","account":%q}`, again.handle))
	if _, _, err := accounts.ClearProviderRestriction(again.dir, "claude-code"); err != nil {
		t.Fatal(err)
	}
	again.restrict(again.account, "oauth_org_not_allowed")
	unchanged := again.records()
	again.outcome("confirm", narrowed.Form, `{"action":"narrow_provider_restriction"}`, "review_again")
	if again.records() != unchanged {
		t.Error("narrowed a newer refusal than the one reviewed")
	}
	w := newStudioHoldsWorld(t, true)
	w.hold(gone, dockNow.Add(-2*time.Hour))
	pv := w.review(fmt.Sprintf(`{"action":"clear_account_hold","account":%q}`, w.served().Holds[0].Account))
	if _, _, err := accounts.ClearAccountHold(w.dir, gone); err != nil {
		t.Fatal(err)
	}
	w.hold(gone, dockNow.Add(-time.Hour))
	before := w.records()
	w.outcome("confirm", pv.Form, `{"action":"clear_account_hold"}`, "review_again")
	if w.records() != before {
		t.Error("cleared a newer hold than the one reviewed")
	}
	pv = w.review(fmt.Sprintf(`{"action":"clear_account_hold","account":%q}`, w.served().Holds[0].Account))
	w.outcome("confirm", pv.Form, `{"action":"clear_account_hold"}`, "done")
}

func TestStudioHoldRefusals(t *testing.T) {
	w := newStudioHoldsWorld(t, true)
	w.restrict(w.account, "account_on_hold")
	before := w.records()
	narrow := fmt.Sprintf(`{"action":"narrow_provider_restriction","provider":"claude-code","account":%q}`, w.handle)
	if text := w.outcome("prepare", w.form, narrow, "refused"); !strings.Contains(text, "policy block") {
		t.Errorf("a real restriction: %q", text)
	}
	for _, bad := range []struct{ step, body string }{
		{"prepare", `{"action":"clear_account_hold"}`},
		{"prepare", `{"action":"clear_account_hold","account":"../escape"}`},
		{"prepare", fmt.Sprintf(`{"action":"clear_account_hold","account":%q,"provider":"claude-code"}`, w.handle)},
		{"prepare", `{"action":"clear_provider_restriction"}`},
		{"prepare", `{"action":"clear_provider_restriction","provider":"../escape"}`},
		{"prepare", `{"action":"narrow_provider_restriction","provider":"claude-code"}`},
		{"prepare", `{"action":"clear_provider_restriction","provider":"claude-code","enabled":true}`},
		{"confirm", `{"action":"clear_provider_restriction","provider":"claude-code"}`},
	} {
		w.post(bad.step, w.form, bad.body, http.StatusBadRequest)
	}
	clearAll := `{"action":"clear_provider_restriction","provider":"claude-code"}`
	w.post("prepare", "wrong-form", clearAll, http.StatusForbidden)
	pv := w.review(clearAll)
	w.h.changes.personSession = func(string) bool { return false }
	w.h.changes.caller = "thr_example_agent"
	w.post("prepare", w.form, clearAll, http.StatusForbidden)
	w.post("confirm", pv.Form, `{"action":"clear_provider_restriction"}`, http.StatusForbidden)
	if w.records() != before {
		t.Fatal("a refused request changed a record")
	}
}
