//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/front"
)

func TestPinnedStudioHintsWhenTheDefaultLoginsReadingsDisagree(t *testing.T) {
	const (
		field = `"defaultLoginReadingsDisagree"`
		hint  = "data-default-login-disagree"
	)
	info, err := json.Marshal(studioInfo{SchemaVersion: studioSchemaVersion, Build: "v0.5.0", Changes: "all", Person: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name        string
		defaultUsed string
		markedNow   bool
		want        bool
	}{
		{name: "disagree", defaultUsed: "0.80", markedNow: true, want: true},
		{name: "agree", defaultUsed: "0.12", markedNow: true},
		{name: "the mark was cleared after the router read it", defaultUsed: "0.80"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cat := restrictionCatalog(t)
			cat.Entries[0].DefaultLogin = true
			h := &routerHandler{entries: cat.Entries, Router: core.New(core.Config{
				Order:  []string{"acct-main", "acct-spare"},
				Home:   map[string]string{"client-main": "acct-main", "client-default": "acct-main"},
				Stated: func(client string) bool { return client == "client-default" },
			})}
			reset := strconv.FormatInt(time.Now().Add(48*time.Hour).Unix(), 10)
			for client, used := range map[string]string{"client-default": c.defaultUsed, "client-main": "0.10"} {
				h.Report(front.Outcome{Client: client, Conversation: "c1", Status: 200, Limits: map[string]string{
					"anthropic-ratelimit-unified-7d-utilization": used,
					"anthropic-ratelimit-unified-7d-reset":       reset,
				}})
			}
			view := studioRouterViewOf(cat, routerStatusOut{Subscriptions: routerSubscriptionsOut(h.Status().Subscriptions)})
			main, spare := cat.Handle("acct-main"), cat.Handle("acct-spare")
			served := buildStudioSnapshot(dockReport{ReadAt: dockNow, Complete: true, Identifiers: true}, "v0.5.0")
			served.Accounts.Items = []studioAccount{
				{ID: main, Label: "Example main", Provider: "claude-code", ProviderName: "Claude Code", State: "reported", Loops: []string{}, Windows: []studioWindow{}, Updates: studioAccountUpdates{State: "none"}, DefaultLogin: c.markedNow},
				{ID: spare, Label: "Example spare", Provider: "claude-code", ProviderName: "Claude Code", State: "reported", Loops: []string{}, Windows: []studioWindow{}, Updates: studioAccountUpdates{State: "none"}},
			}
			studioPlaceAccounts(&served.Accounts, nil, studioLoopsRead{}, &studioSwitching{On: true, router: view}, dockNow)
			body, err := json.Marshal(served)
			if err != nil {
				t.Fatal(err)
			}
			studioValidateServed(t, "snapshot", body)
			if got := strings.Count(string(body), field+":true"); got != map[bool]int{true: 1}[c.want] || served.Accounts.Items[0].ReadingsDisagree != c.want {
				t.Fatalf("the served hint is wrong, wanted %v: %s", c.want, body)
			}
			if !c.want && strings.Contains(string(body), field) {
				t.Fatal("the field is served when there is nothing to hint")
			}
			rec := httptest.NewRecorder()
			studio.New(parityStudioBackend{info: info, snap: body}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/accounts", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("accounts page: %d", rec.Code)
			}
			_, row, found := strings.Cut(rec.Body.String(), `data-account-id="`+main+`"`)
			row, _, _ = strings.Cut(row, "</tr>")
			if !found || strings.Contains(row, hint) != c.want || strings.Contains(rec.Body.String(), hint) != c.want {
				t.Fatalf("hint wanted %v on the marked account's row only: %s", c.want, row)
			}
		})
	}
}
