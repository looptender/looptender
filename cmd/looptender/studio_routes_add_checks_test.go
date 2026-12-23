//go:build unix

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func studioAddLines(reply panelChangeReply) []string {
	var out []string
	if reply.Preview != nil {
		for _, l := range reply.Preview.Lines {
			var b strings.Builder
			for _, part := range l {
				b.WriteString(part.T)
			}
			out = append(out, b.String())
		}
	}
	return out
}

func studioAddCatalogEntry(t *testing.T, fx studioRoutesFixture, e accounts.Entry) string {
	t.Helper()
	var added accounts.Entry
	if err := accounts.Update(fx.acctDir, func(f *accounts.File) error {
		added = accounts.NewEntry(*f, e, "", fx.now, os.Environ())
		added.Billing, added.KeySource = e.Billing, e.KeySource
		f.Entries = append(f.Entries, added)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := accounts.Load(fx.acctDir)
	if err != nil {
		t.Fatal(err)
	}
	return f.Handle(added.ID)
}

func studioAddSiblingEntry(t *testing.T, fx studioRoutesFixture, provider string) accounts.Entry {
	t.Helper()
	f, err := accounts.Load(fx.acctDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Entries {
		if e.Provider == provider {
			return e
		}
	}
	t.Fatalf("no %s entry", provider)
	return accounts.Entry{}
}

func TestStudioRoutesAddReviewNamesTheRouteAndBothOrders(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	form := studioRoutesInfoForm(t, fx)
	body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless"}`, studioRoutesHandle(t, fx, "codex"))
	code, prep, raw := studioRoutesPost(fx, "prepare", body, form)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare = %d %s", code, raw)
	}
	lines := studioAddLines(prep)
	want := []string{
		"Adds Codex · example-codex-model on Codex Beta at #3 of 3.",
		"Order before: 1. Claude Code · claude-sonnet-4-5 (medium) on Claude Alpha, 2. Codex · gpt-5-codex on Codex Beta.",
		"Order after: 1. Claude Code · claude-sonnet-4-5 (medium) on Claude Alpha, 2. Codex · gpt-5-codex on Codex Beta, 3. Codex · example-codex-model on Codex Beta.",
	}
	if got, want := prep.Preview.Summary, "Warning: routes already on Codex Beta use the limit label grp-codex-beta, not grp-codex-added. Different labels record separate limits; use the same label if these routes share one."; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
	for i, w := range want {
		if i >= len(lines) || lines[i] != w {
			t.Fatalf("review line %d = %q, want %q (all: %q)", i, at(lines, i), w, lines)
		}
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Effort: the provider's default.") || strings.Contains(joined, "  ") {
		t.Fatalf("effort text: %q", lines)
	}
	if !strings.Contains(joined, studioAddBillingLine) {
		t.Fatalf("review does not state billing: %q", lines)
	}
	if strings.Contains(raw, "std-claude-secret") || strings.Contains(raw, "route-") {
		t.Fatalf("review carries route ids: %s", raw)
	}
}

func TestStudioRoutesAddReviewWarnsOnlyWhenTheLimitLabelDiffers(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	form := studioRoutesInfoForm(t, fx)
	for limit, warn := range map[string]bool{"grp-codex-beta": false, "grp-codex-added": true} {
		body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":%q,"behavior":"headless"}`, studioRoutesHandle(t, fx, "codex"), limit)
		code, prep, raw := studioRoutesPost(fx, "prepare", body, form)
		if code != http.StatusOK || prep.Preview == nil {
			t.Fatalf("prepare %s = %d %s", limit, code, raw)
		}
		if got := strings.HasPrefix(prep.Preview.Summary, "Warning: "); got != warn {
			t.Fatalf("limit %s: warning %v, want %v: %q", limit, got, warn, prep.Preview.Summary)
		}
		if strings.Contains(strings.Join(studioAddLines(prep), "\n"), "limit label grp") {
			t.Fatalf("warning repeated in the lines: %q", studioAddLines(prep))
		}
	}
}

func TestStudioRoutesAddReviewDoesNotRepeatAProviderNamedAccount(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	codex := studioAddSiblingEntry(t, fx, "codex")
	handle := studioAddCatalogEntry(t, fx, accounts.Entry{Label: "Codex", Provider: "codex", Mode: "explicit_directory", Directory: t.TempDir(), CLI: codex.CLI, Workdir: codex.Workdir})
	form := studioRoutesInfoForm(t, fx)
	body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-named","behavior":"headless"}`, handle)
	code, prep, raw := studioRoutesPost(fx, "prepare", body, form)
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare = %d %s", code, raw)
	}
	if lines := studioAddLines(prep); len(lines) == 0 || lines[0] != "Adds Codex · example-codex-model at #3 of 3." {
		t.Fatalf("review names the account twice: %q", lines)
	}
}

func at(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return ""
}

func TestStudioRoutesAddLeavesOutMeteredAndLocalAccounts(t *testing.T) {
	for _, settings := range []string{"key", "missing"} {
		t.Run(settings, func(t *testing.T) {
			fx := setupStudioRoutesFixture(t, true, false, true)
			dir := t.TempDir()
			if settings == "key" {
				writeAccountSettings(t, dir, keyedGatewaySettings)
			}
			claude := studioAddSiblingEntry(t, fx, "claude-code")
			handle := studioAddCatalogEntry(t, fx, accounts.Entry{Label: "Example metered", Provider: "claude-code", Mode: "explicit_directory", Directory: dir, CLI: claude.CLI, Workdir: claude.Workdir, Billing: "metered", KeySource: accounts.KeySourceToolStore})
			doc := studioRoutesDoc(t, fx)
			for _, a := range doc.AddAccounts {
				if a.Account == handle {
					t.Fatalf("metered account offered: %+v", a)
				}
			}
			if doc.AddAccountsOmitted != 1 {
				t.Fatalf("addAccountsOmitted = %d", doc.AddAccountsOmitted)
			}
			before, err := os.ReadFile(fx.routesPath)
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"grp-metered","behavior":"headless"}`, handle)
			code, reply, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
			if code != http.StatusOK || reply.Result == nil || reply.Result.Text != studioAddRefusalBilling {
				t.Fatalf("metered prepare = %d %s", code, raw)
			}
			after, _ := os.ReadFile(fx.routesPath)
			if string(after) != string(before) {
				t.Fatal("routes.yaml changed")
			}
		})
	}
}

func TestStudioRoutesAddSubscriptionAccountWithAKeyIsRefusedInWords(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	claude := studioAddSiblingEntry(t, fx, "claude-code")
	writeAccountSettings(t, claude.Directory, keyedGatewaySettings)
	body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"grp-keyed","behavior":"headless"}`, studioRoutesHandle(t, fx, "claude-code"))
	code, reply, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
	if code != http.StatusOK || reply.Result == nil || reply.Result.Text != studioAddRefusalBillingMismatch {
		t.Fatalf("keyed subscription prepare = %d %s", code, raw)
	}
}

func TestStudioRoutesAddRefusalsAreEachChecked(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	codex := studioRoutesHandle(t, fx, "codex")
	form := studioRoutesInfoForm(t, fx)
	for name, tc := range map[string]struct{ body, want string }{
		"codex headless effort": {fmt.Sprintf(`{"action":"add","account":%q,"model":"m","effort":"high","limit":"grp-x","behavior":"headless"}`, codex), "This form does not set an effort for a Codex CLI route. Leave effort empty, or add the route with looptender routes add --effort. Nothing was changed."},
		"effort with conflict":  {fmt.Sprintf(`{"action":"add","account":%q,"model":"m","effort":"high","limit":"grp-x","behavior":"headless","newConversation":true}`, codex), "This form does not set an effort for a Codex CLI route. Leave effort empty, or add the route with looptender routes add --effort. Nothing was changed."},
		"same conversation":     {fmt.Sprintf(`{"action":"add","account":%q,"model":"m","limit":"grp-x","behavior":"same_conversation"}`, codex), studioAddRefusalConversation},
		"new conversation":      {fmt.Sprintf(`{"action":"add","account":%q,"model":"m","limit":"grp-x","behavior":"new_conversation","newConversation":true}`, codex), studioAddRefusalConversation},
	} {
		code, reply, raw := studioRoutesPost(fx, "prepare", tc.body, form)
		if code != http.StatusOK || reply.Result == nil || reply.Result.Text != tc.want {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}
	if err := accounts.Update(t.TempDir(), func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example external", Provider: "claude-code", Mode: "externally_managed"}, "", fx.now, nil))
		return nil
	}); err == nil {
		t.Fatal("the catalog accepted an externally managed Claude Code entry; Studio's add would then need a refusal for it")
	}
}

func TestStudioRoutesAddProviderFilterAndCallerGuard(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	claude := studioAddSiblingEntry(t, fx, "claude-code")
	studioAddCatalogEntry(t, fx, accounts.Entry{Label: "Example other tool", Provider: "antigravity", Mode: "inherited", CLI: claude.CLI, Workdir: claude.Workdir})
	got, _ := studioRouteAddAccounts(fx.acctDir, false)
	if len(got) != 2 {
		t.Fatalf("add accounts = %+v", got)
	}
	for _, a := range got {
		if a.Provider != "claude-code" && a.Provider != "codex" {
			t.Fatalf("other provider offered: %+v", a)
		}
	}
	c := fx.w.h.changes
	c.caller = "thr_example_agent"
	_, _, _, failure := c.standardRouteAdd(routeAddFields{Account: studioRoutesHandle(t, fx, "codex"), Model: "m", Limit: "grp-x", Behavior: "headless"}, routeChangeRequest{}, true)
	if failure != agentIdentityRefusal().Text {
		t.Fatalf("standardRouteAdd for an agent caller = %q", failure)
	}
}

func TestStudioRoutesAddConfirmChecksAccountAndList(t *testing.T) {
	for _, change := range []string{"account", "list"} {
		t.Run(change, func(t *testing.T) {
			fx := setupStudioRoutesFixture(t, true, false, true)
			body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless"}`, studioRoutesHandle(t, fx, "codex"))
			_, prep, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
			if prep.Preview == nil {
				t.Fatalf("prepare: %s", raw)
			}
			switch change {
			case "account":
				if err := accounts.Update(fx.acctDir, func(f *accounts.File) error {
					for i, e := range f.Entries {
						if e.Provider == "codex" {
							revised := e
							revised.Label = "Codex Beta renamed"
							f.Entries[i] = accounts.Revise(*f, e, revised, "", fx.now, os.Environ())
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "list":
				raw, err := os.ReadFile(fx.routesPath)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fx.routesPath, []byte(strings.Replace(string(raw), "switch_at: 0.90", "switch_at: 0.80", 1)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(fx.routesPath)
			code, conf, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, prep.Preview.Form)
			if code != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "review_again" {
				t.Fatalf("confirm after the %s changed = %d %s", change, code, raw)
			}
			after, _ := os.ReadFile(fx.routesPath)
			if string(after) != string(before) {
				t.Fatal("routes.yaml changed")
			}
		})
	}
}

func TestStudioRoutesAddToAFollowingLoopIsRefusedInWords(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"m","limit":"grp-x","behavior":"headless"}`, fx.stdLoopKey, studioRoutesHandle(t, fx, "codex"))
	code, reply, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
	if code != http.StatusOK || reply.Result == nil || reply.Result.Text != studioAddRefusalFollows {
		t.Fatalf("following loop: %d %s", code, raw)
	}
}

func TestStudioRoutesAddAccountsCarryTheLimitAlreadyUsed(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	claude := studioAddSiblingEntry(t, fx, "claude-code")
	fresh := studioAddCatalogEntry(t, fx, accounts.Entry{Label: "Example unused", Provider: "claude-code", Mode: "explicit_directory", Directory: t.TempDir(), CLI: claude.CLI, Workdir: claude.Workdir})
	for _, a := range studioRoutesDoc(t, fx).AddAccounts {
		if a.Limit != "" {
			t.Fatalf("a limit label without identifiers: %+v", a)
		}
	}
	list, _ := studioRouteAddAccounts(fx.acctDir, true)
	got := map[string]string{}
	for _, a := range list {
		got[a.Account] = a.Limit
	}
	if got[studioRoutesHandle(t, fx, "claude-code")] != "grp-claude-alpha" || got[studioRoutesHandle(t, fx, "codex")] != "grp-codex-beta" {
		t.Fatalf("limits = %v", got)
	}
	if l, ok := got[fresh]; !ok || l != "" {
		t.Fatalf("an account with no route has limit %q (listed %v)", l, ok)
	}
}
