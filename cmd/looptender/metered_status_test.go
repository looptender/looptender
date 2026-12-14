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

func doctorLevel(t *testing.T, report, check string) string {
	t.Helper()
	var r struct {
		Checks []struct{ ID, Status string }
	}
	if err := json.Unmarshal([]byte(report), &r); err != nil {
		t.Fatalf("%v\n%s", err, report)
	}
	for _, c := range r.Checks {
		if c.ID == check {
			return c.Status
		}
	}
	return ""
}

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
	f, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle("primary", "a", now, now, &cost, false) })
	if err != nil {
		t.Fatal(err)
	}
	text, st, loop, doctor := statusViews(t, path)
	if !strings.Contains(text, "billing:   primary metered\n") || !strings.Contains(text, "an estimated $1.25 of $10.00 spent on this loop's metered routes\n  primary: an estimated $1.25 of $5.00\n") || strings.Contains(text, "no turn starts") {
		t.Fatalf("status:\n%s", text)
	}
	if st.Metered == nil || st.Metered.SpentUSD == nil || *st.Metered.SpentUSD != 1.25 || len(st.Metered.Routes) != 1 || st.Metered.Routes[0].Hold != "" || len(st.RouteBilling) != 1 || st.RouteBilling[0] != (routeBasis{ID: "primary", Position: 0, Billing: "metered"}) {
		t.Fatalf("status --json: %+v %+v", st.Metered, st.RouteBilling)
	}
	if !strings.Contains(loop, `"routeBilling":[{"id":"primary","position":0,"billing":"metered"}],"metered":{"utcDay":"`+f.Turns[0].At.Format("2006-01-02")+`","dailyCeilingUsd":10,"estimatedSpentUsd":1.25,"routes":[{"id":"primary","position":0,"dailyCeilingUsd":5,"estimatedSpentUsd":1.25}]}`) {
		t.Fatalf("Studio loop view: %s", loop)
	}
	if !strings.Contains(doctor, "an estimated $1.25 of $5.00; this loop's metered routes: an estimated $1.25 of $10.00") || !strings.Contains(doctor, "Set a spend cap with the provider too") {
		t.Fatalf("doctor:\n%s", doctor)
	}
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle("primary", "b", now, now, nil, false) }); err != nil {
		t.Fatal(err)
	}
	text, st, _, doctor = statusViews(t, path)
	if !strings.Contains(text, "no turn starts: spend_unknown") || len(st.Metered.Turns) != 1 || !st.Metered.Turns[0].Unknown || doctorLevel(t, doctor, "routes.primary.metered") != "warning" || !strings.Contains(doctor, "No turn starts on metered route primary: spend_unknown") || !strings.Contains(text, "metered:   UTC "+f.Turns[0].At.Format("2006-01-02")+", at least an estimated $1.25 of $10.00 spent on this loop's metered routes, 1 turn unknown\n  primary: at least an estimated $1.25 of $5.00, 1 turn unknown\n") || st.Metered.TurnsUnknown != 1 || st.Metered.Routes[0].TurnsUnknown != 1 {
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
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	text, st, loop, doctor := statusViews(t, path)
	_, show := runMetered(t, nil, "show", "-c", path)
	_, showJSON := runMetered(t, nil, "show", "-c", path, "--json")
	for name, s := range map[string]string{"status": text, "metered show": show, "doctor": doctor} {
		if strings.Contains(s, "$0.00") || !strings.Contains(s, "today's spend could not be read") || !strings.Contains(s, "spend_unknown") {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	for name, s := range map[string]string{"Studio": loop, "metered show --json": showJSON} {
		if strings.Contains(s, "estimatedSpentUsd") || !strings.Contains(strings.ReplaceAll(s, ": ", ":"), `"spendUnreadable":true`) {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	if st.Metered.SpentUSD != nil || st.Metered.Routes[0].SpentUSD != nil || st.Metered.Routes[0].HoldCode != decide.SpendUnknown || doctorLevel(t, doctor, "routes.primary.metered") != "warning" {
		t.Fatalf("%+v\n%s", st.Metered, doctor)
	}
	if strings.Contains(text, "$0.00") || !strings.Contains(text, "today's spend could not be read") || !st.Metered.SpendUnreadable || !strings.Contains(loop, `"spendUnreadable":true`) {
		t.Fatalf("%s\n%s", text, loop)
	}
	cfg.FallbackSet = &config.Fallbacks{Candidates: []config.Candidate{{ID: "example-gateway", Agent: cfg.Loop.Agent}}}
	cfg.Loop.Agent.Billing, cfg.Loop.Metered = "", nil
	out := meteredStatusOf(cfg, time.Now())
	if out == nil || !out.SpendUnreadable || len(out.Routes) != 1 || out.Routes[0].Hold != config.MeteredNotAllowed || out.SpentUSD != nil || out.Routes[0].SpentUSD != nil {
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
	now := time.Now()
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle("example-gateway", "a", now, now, nil, false) }); err != nil {
		t.Fatal(err)
	}
	if out := meteredStatusOf(cfg, now); out.TurnsUnknown != 1 || out.Routes[0].TurnsUnknown != 0 || out.Routes[1].TurnsUnknown != 1 {
		t.Fatalf("one route's unknown turn is counted on another: %+v", out)
	}
	if out == nil || len(out.Routes) != 2 || out.Routes[1].ID != "example-gateway" || out.Routes[1].Hold != config.MeteredNotAllowed || out.Routes[1].Position != 1 || out.Routes[1].HoldCode != decide.MeteredNotAllowed {
		t.Fatalf("%+v", out)
	}
}

func TestStudioWithoutIdentifiersNamesNoRouteAndNoHost(t *testing.T) {
	cost := 1.25
	st := statusOut{
		BillingLeftOut: []skippedRoute{{ID: "example-left-out", Reason: "billing_mismatch: billing via gateway.example.com: declared billing subscription"}},
		RouteBilling:   []routeBasis{{ID: "primary", Billing: "subscription"}, {ID: "example-gateway", Position: 1, Billing: "metered"}},
		Metered: &meteredStatus{Day: "2026-12-14", meteredAmount: meteredAmount{DailyCeilingUSD: 10, SpentUSD: &cost},
			Routes: []meteredRouteView{{ID: "example-gateway", Position: 1, meteredAmount: meteredAmount{DailyCeilingUSD: 5, SpentUSD: &cost}, HoldCode: "spend_unknown", Hold: "spend_unknown: a turn on metered route example-gateway has no spend reading"}},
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
		row, err := json.Marshal(studioLoop{Key: "0123456789abcdef", Name: "example-loop", State: "supervising", Supervisor: "daemon", Can: []string{}, Lanes: studioLanes{Availability: "none", Usage: "not_reported", Items: []studioLane{}}, RouteBilling: l.RouteBilling, Metered: l.Metered})
		if err != nil {
			t.Fatal(err)
		}
		studioValidateServed(t, "loop", row)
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

func TestDoctorWarnsOfEarlierTurnsAndAnUnreadableRecordOnALoopWithNoMeteredRoute(t *testing.T) {
	f := newDoctorFixture(t)
	cfg, err := config.Load(f.config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error {
		return f.Settle("example-gateway", "a", time.Now(), time.Now(), nil, false)
	}); err != nil {
		t.Fatal(err)
	}
	text, _, _, doctor := statusViews(t, f.config)
	if doctorLevel(t, doctor, "routes.metered") != "warning" || !strings.Contains(doctor, "1 earlier turn(s)") || !strings.Contains(text, "1 turn unknown") {
		t.Fatalf("%s\n%s", text, doctor)
	}
	if _, show := runMetered(t, nil, "show", "-c", f.config); !strings.Contains(show, "at least an estimated $0.00 spent on metered routes, 1 turn unknown") {
		t.Fatal(show)
	}
	if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, spendlog.FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, _, _, doctor = statusViews(t, f.config)
	_, show := runMetered(t, nil, "show", "-c", f.config)
	if doctorLevel(t, doctor, "routes.metered") != "warning" || !strings.Contains(doctor, "could not be read") || !strings.Contains(text, "today's spend could not be read") || !strings.Contains(show, "today's spend could not be read") {
		t.Fatalf("%s\n%s\n%s", text, show, doctor)
	}
}

func TestATurnClearedWithoutItsCostIsNotABareZero(t *testing.T) {
	cfg, path := meteredFixture(t)
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	now := time.Now()
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error {
		if err := f.Settle("primary", "a", now, now, nil, false); err != nil {
			return err
		}
		_, err := f.Clear(f.Turns[0].ID, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	text, _, _, doctor := statusViews(t, path)
	if want := "at least an estimated $0.00 of $5.00, 1 turn cleared without its cost"; !strings.Contains(text, want) || !strings.Contains(doctor, want) {
		t.Fatalf("%s\n%s", text, doctor)
	}
}

func TestTheStudioSnapshotServesBillingAndSpendAsTheSchemaSaysThem(t *testing.T) {
	w, stateDir, _, _, _ := studioMoveFixture(t)
	serve := func(identifiers bool) (studioLoop, string) {
		l, raw := studioMoveSnapshotLoop(t, w, identifiers)
		studioValidateServed(t, "loop", []byte(raw))
		return l, raw
	}
	if l, raw := serve(false); len(l.RouteBilling) < 2 || l.RouteBilling[0].ID != "" || l.RouteBilling[1].Position != 1 || l.RouteBilling[0].Billing != "subscription" || l.Metered != nil {
		t.Fatalf("no metered spend: %s", raw)
	}
	if l, raw := serve(true); l.RouteBilling[0].ID != "primary" {
		t.Fatalf("with identifiers: %s", raw)
	}
	if _, err := spendlog.Update(stateDir, func(f *spendlog.File) error {
		return f.Settle("example-gateway", "a", time.Now(), time.Now(), nil, false)
	}); err != nil {
		t.Fatal(err)
	}
	if l, raw := serve(false); l.Metered == nil || l.Metered.TurnsUnknown != 1 || len(l.Metered.Turns) != 1 || l.Metered.Turns[0].ID == "" || strings.Contains(raw, "example-gateway") {
		t.Fatalf("one unknown turn: %s", raw)
	}
	if err := os.WriteFile(filepath.Join(stateDir, spendlog.FileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, raw := serve(false); l.Metered == nil || !l.Metered.SpendUnreadable || strings.Contains(raw, "estimatedSpentUsd") {
		t.Fatalf("an unreadable record: %s", raw)
	}
}

func TestAGuessedPriceIsNeverAPlainEstimate(t *testing.T) {
	cfg, path := meteredFixture(t)
	if code, out := runMetered(t, nil, "approve", "-c", path); code != exitOK {
		t.Fatal(out)
	}
	now, cost := time.Now(), 0.42
	if _, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error {
		for _, r := range []struct {
			turn    string
			at      time.Time
			guessed bool
		}{{"a", now, true}, {"b", now, true}, {"c", now, false}, {"d", now.AddDate(0, 0, -3), true}} {
			if err := f.Settle("primary", r.turn, r.at, now, &cost, r.guessed); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	text, st, loop, doctor := statusViews(t, path)
	var o, e bytes.Buffer
	run(context.Background(), []string{"metered", "show", "-c", path}, &o, &e)
	for name, s := range map[string]string{"status": text, "metered show": o.String(), "doctor": doctor} {
		if strings.Count(s, "at least an estimated $1.26 of $") != 2 || strings.Count(s, ", 2 turns priced by guess (may be under the real bill)") != 2 {
			t.Errorf("%s:\n%s", name, s)
		}
	}
	if st.Metered.TurnsGuessed != 2 || st.Metered.Routes[0].TurnsGuessed != 2 || st.Metered.Routes[0].Hold != "" || !strings.Contains(loop, `"turnsPriceGuessed":2`) {
		t.Errorf("%+v\n%s", st.Metered, loop)
	}
	l, _ := projectDockLoop(dockInput{Status: &st}, dockNow, time.Hour, false)
	row, err := json.Marshal(studioLoop{Key: "0123456789abcdef", Name: "example-loop", State: "supervising", Supervisor: "daemon", Can: []string{}, Lanes: studioLanes{Availability: "none", Usage: "not_reported", Items: []studioLane{}}, RouteBilling: l.RouteBilling, Metered: l.Metered})
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "loop", row)
}
