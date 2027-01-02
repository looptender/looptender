package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestMenuQuotaListsGrokBuildApartFromTheAccountsAnOlderMenuReads(t *testing.T) {
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	week := int64(10080)
	reset := at.Add(48 * time.Hour)
	view := accounts.View{State: "available", Complete: true, Cards: []accounts.Card{
		{Label: "Example Codex", Provider: "codex"},
		{Label: "Example Builder", Provider: "cursor", Quota: &accounts.QuotaView{State: "reported", Source: accounts.GrokQuotaSource, Freshness: "provider_unknown", RetrievedAt: &at,
			Details: &accounts.QuotaDetails{Buckets: []accounts.QuotaBucket{{Key: accounts.GrokWeeklyBucket, Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 85, DurationMinutes: &week, ResetsAt: &reset}}}}}}},
		{Label: "Example Silent", Provider: "cursor"},
	}}
	got := panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at})
	if len(got.Accounts) != 1 || got.Accounts[0].Provider != "codex" || len(got.GrokAccounts) != 2 {
		t.Fatalf("%+v", got)
	}
	if s := got.GrokAccounts[0].Summary; s.State != "reported" || len(s.Rows) == 0 || s.Rows[0].UsedPercent == nil || *s.Rows[0].UsedPercent != 85 {
		t.Fatalf("reported %+v", s)
	}
	if s := got.GrokAccounts[1].Summary; s.State != "unavailable" || len(s.Rows) != 0 {
		t.Fatalf("no reading %+v", s)
	}
	view.Cards = view.Cards[:1]
	raw, err := json.Marshal(panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at}))
	if err != nil || strings.Contains(string(raw), "grokAccounts") {
		t.Fatalf("%v %s", err, raw)
	}
}
