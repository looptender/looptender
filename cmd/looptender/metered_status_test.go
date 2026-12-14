package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/spendlog"
	"github.com/looptender/looptender/internal/state"
)

func statusViews(t *testing.T, path string) (text string, st statusOut, loop string, doctor string) {
	t.Helper()
	var o, e, j, d bytes.Buffer
	run(context.Background(), []string{"status", "-c", path}, &o, &e)
	run(context.Background(), []string{"status", "-c", path, "--json"}, &j, &e)
	if err := json.Unmarshal(j.Bytes(), &st); err != nil {
		t.Fatalf("%v\n%s", err, j.String())
	}
	l, _ := projectDockLoop(dockInput{Status: &st}, dockNow, time.Hour, true)
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	run(context.Background(), []string{"doctor", "-c", path, "--offline", "--json"}, &d, &e)
	for _, s := range []string{o.String(), j.String(), string(b), d.String(), e.String()} {
		if strings.Contains(s, plantedAPIKey) {
			t.Fatal("an output contains the planted key")
		}
	}
	return o.String(), st, string(b), d.String()
}

func TestMeteredSpendIsShownInStatusDoctorAndStudio(t *testing.T) {
	cfg, path := meteredFixture(t)
	text, _, loop, doctor := statusViews(t, path)
	for name, s := range map[string]string{"status": text, "Studio": loop, "doctor": doctor} {
		if !strings.Contains(s, config.MeteredNotApproved) {
			t.Fatalf("%s does not show the missing approval:\n%s", name, s)
		}
	}
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	now := time.Now().UTC()
	cost := 1.25
	f, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle("primary", "a", now, now, &cost) })
	if err != nil {
		t.Fatal(err)
	}
	text, st, loop, doctor := statusViews(t, path)
	if !strings.Contains(text, "billing:   primary metered\n") || !strings.Contains(text, "an estimated $1.25 of $10.00 spent on this loop's metered routes\n  primary: an estimated $1.25 of $5.00\n") || strings.Contains(text, "no turn starts") {
		t.Fatalf("status:\n%s", text)
	}
	if st.Metered == nil || st.Metered.SpentUSD != 1.25 || len(st.Metered.Routes) != 1 || st.Metered.Routes[0].Hold != "" || len(st.RouteBilling) != 1 || st.RouteBilling[0] != (routeBasis{ID: "primary", Position: 0, Billing: "metered"}) {
		t.Fatalf("status --json: %+v %+v", st.Metered, st.RouteBilling)
	}
	if !strings.Contains(loop, `"routeBilling":[{"id":"primary","position":0,"billing":"metered"}],"metered":{"utcDay":"`+f.Turns[0].At.Format("2006-01-02")+`","dailyCeilingUsd":10,"estimatedSpentUsd":1.25,"routes":[{"id":"primary","position":0,"dailyCeilingUsd":5,"estimatedSpentUsd":1.25}]}`) {
		t.Fatalf("Studio loop view: %s", loop)
	}
	if !strings.Contains(doctor, "has spent an estimated $1.25 of its $5.00") || !strings.Contains(doctor, "Set a spend cap with the provider too") {
		t.Fatalf("doctor:\n%s", doctor)
	}
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle("primary", "b", now, now, nil) }); err != nil {
		t.Fatal(err)
	}
	text, st, _, doctor = statusViews(t, path)
	if !strings.Contains(text, "no turn starts: spend_unknown") || len(st.Metered.Turns) != 1 || !st.Metered.Turns[0].Unknown || !strings.Contains(doctor, "No turn starts on metered route primary: spend_unknown") {
		t.Fatalf("unknown spend:\n%s\n%s", text, doctor)
	}
}

func TestAnUnreadableSpendRecordIsNeverShownAsNothingSpent(t *testing.T) {
	cfg, path := meteredFixture(t)
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, spendlog.FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, st, loop, _ := statusViews(t, path)
	if strings.Contains(text, "$0.00") || !strings.Contains(text, "today's spend could not be read") || !st.Metered.SpendUnreadable || !strings.Contains(loop, `"spendUnreadable":true`) {
		t.Fatalf("%s\n%s", text, loop)
	}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{{ID: "example-gateway", Agent: cfg.Loop.Agent}}}
	cfg.Loop.Agent.Billing, cfg.Loop.Metered = "", nil
	out := meteredStatusOf(cfg, time.Now())
	if out == nil || !out.SpendUnreadable || len(out.Routes) != 1 || out.Routes[0].Hold != config.MeteredNotAllowed {
		t.Fatalf("a route no longer allowed, with an unreadable record: %+v", out)
	}
}

func TestASubscriptionLoopShowsItsBasisInJSONAndNoMeteredLines(t *testing.T) {
	f := newDoctorFixture(t)
	text, st, loop, doctor := statusViews(t, f.config)
	if strings.Contains(text, "billing:  ") || strings.Contains(text, "metered") || st.Metered != nil || strings.Contains(loop, `"metered":`) || strings.Contains(doctor, "metered route") {
		t.Fatalf("%s\n%s\n%s", text, loop, doctor)
	}
	if len(st.RouteBilling) == 0 || st.RouteBilling[0].Billing != "subscription" {
		t.Fatalf("%+v", st.RouteBilling)
	}
}

func TestACurrentMeteredRouteTheLoopNoLongerAllowsIsShownHeld(t *testing.T) {
	cfg, _ := meteredFixture(t)
	gateway := config.Candidate{ID: "example-gateway", Agent: cfg.Loop.Agent}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{gateway}}
	out := meteredStatusOf(cfg, time.Now())
	if out == nil || len(out.Routes) != 2 || out.Routes[1].ID != "example-gateway" || out.Routes[1].Hold != config.MeteredNotAllowed || out.Routes[1].Position != 1 || out.Routes[1].HoldCode != decide.MeteredNotAllowed {
		t.Fatalf("%+v", out)
	}
}

func TestStudioWithoutIdentifiersNamesNoRouteAndNoHost(t *testing.T) {
	cost := 1.25
	st := statusOut{
		BillingLeftOut: []skippedRoute{{ID: "example-left-out", Reason: "billing_mismatch: billing via gateway.example.com: declared billing subscription"}},
		RouteBilling:   []routeBasis{{ID: "primary", Billing: "subscription"}, {ID: "example-gateway", Position: 1, Billing: "metered"}},
		Metered: &meteredStatus{Day: "2026-12-14", DailyCeilingUSD: 10, SpentUSD: cost,
			Routes: []meteredRouteView{{ID: "example-gateway", Position: 1, DailyCeilingUSD: 5, SpentUSD: cost, HoldCode: "spend_unknown", Hold: "spend_unknown: a turn on metered route example-gateway has no spend reading"}},
			Turns:  []meteredTurnRow{{ID: "turn-000000000001", Route: "example-gateway", Unknown: true}}},
	}
	for _, named := range []bool{true, false} {
		l, _ := projectDockLoop(dockInput{Status: &st}, dockNow, time.Hour, named)
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"example-gateway", "example-left-out", "gateway.example.com"} {
			if strings.Contains(string(b), s) != named {
				t.Errorf("identifiers %v, %q: %s", named, s, b)
			}
		}
		for _, s := range []string{`"position":1,"dailyCeilingUsd":5,"estimatedSpentUsd":1.25,"holdCode":"spend_unknown"`, `"reason":"billing_mismatch`, "turn-000000000001"} {
			if !strings.Contains(string(b), s) {
				t.Errorf("identifiers %v lacks %q: %s", named, s, b)
			}
		}
	}
	if st.Metered.Routes[0].ID == "" || st.RouteBilling[1].ID == "" || st.BillingLeftOut[0].ID == "" {
		t.Fatal("masking changed the status it was made from")
	}
}

func TestStudioSaysWhyASpendHoldWaits(t *testing.T) {
	for code, want := range map[string]string{
		decide.SpendCeiling:       "no money left",
		decide.SpendUnknown:       "is unknown",
		decide.SpendClockBehind:   "clock reads earlier",
		config.MeteredNotApproved: "nobody has approved",
		decide.MeteredNotAllowed:  "nobody has approved",
		decide.MeteredNoCeiling:   "nobody has approved",
	} {
		st := statusOut{State: state.File{LastCheck: &state.Check{Action: "await_user", Reason: code + ": metered route example-gateway"}}}
		n := dockHoldNeed(&st, &dockHold{Cause: "other"}, false)
		if !strings.Contains(n.Reason, want) || n.Action == dockHoldAdvice || strings.Contains(n.Reason+n.Action, "example-gateway") {
			t.Errorf("%s: %+v", code, n)
		}
		if n = dockHoldNeed(&st, &dockHold{Marked: true, Caller: "terminal"}, false); !strings.Contains(n.Reason, "from a terminal") {
			t.Errorf("%s: a hold a person marked is explained as a spend hold: %+v", code, n)
		}
	}
}
