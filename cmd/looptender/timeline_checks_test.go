package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

var checkFixtureStart = time.Date(2030, 1, 2, 9, 0, 4, 0, time.UTC)

func checkFixture(minute int, change func(*incident.Record)) incident.Record {
	on := &incident.Controls{Enabled: true}
	primary := incident.TargetKey(state.Primary)
	r := incident.Record{Kind: "tick", Build: "v0.6.0", Adapter: "bb", TargetKey: primary, TargetKeyAfter: primary, CheckStartedAt: checkFixtureStart.Add(time.Duration(minute) * time.Minute),
		Action: "none", Outcome: "succeeded", Cause: "active", ControlBefore: on, ControlAfter: on, CountersAvailable: true,
		Observation: incident.Observation{Availability: "observed", State: "active", ErrorClass: "none", Retry: "not_retrying", Source: "bb_status"},
		Decisions:   evaluated("normal", "none", "active", incident.DecisionInput{State: "active", ErrorClass: "none"})}
	if change != nil {
		change(&r)
	}
	return r
}

func evaluated(stage, action, cause string, in incident.DecisionInput) incident.Decisions {
	in.Control = incident.Controls{Enabled: true}
	return incident.Decisions{Availability: "captured", Evaluations: []incident.Evaluation{{Stage: stage, Action: action, Cause: cause, Input: in}}}
}

func networkError(r *incident.Record) {
	r.Observation.State, r.Observation.ErrorClass, r.Observation.Source = "error", "network", "bb_provider_error"
	r.Observation.ProviderCode, r.Observation.HTTPStatus = "connection_error", evidence.Number(503)
}

func networkWait(minute int) incident.Record {
	return checkFixture(minute, func(r *incident.Record) {
		networkError(r)
		r.Cause = "network_down"
		r.Decisions = evaluated("network_down", "none", "network_down", incident.DecisionInput{State: "error", ErrorClass: "network", Reprompts: 1, MaxReprompts: 3, Backoff: 5 * time.Minute, SinceLastReprompt: 12 * time.Minute})
	})
}

func onlyCheckLine(t *testing.T, r incident.Record) (checkLine, string) {
	t.Helper()
	dir := t.TempDir()
	appendTimelineRecord(t, dir, r)
	got := timelineJSON(t, dir, "--checks", "--inputs")
	if len(got.CheckLines) != 1 {
		t.Fatalf("%d check lines, want 1", len(got.CheckLines))
	}
	code, text, errs := timelineCLI(t, dir, "--checks", "--inputs")
	if code != exitOK || errs != "" {
		t.Fatalf("%d %s", code, errs)
	}
	return got.CheckLines[0], text
}

func columnsOf(l checkLine) [4]string {
	return [4]string{l.sawText(), l.didText(), l.sentText(), l.ruleText()}
}

func TestCheckLineColumns(t *testing.T) {
	fallback := incident.TargetKey("example-fallback")
	short := "fallback " + fallback[:8]
	retry := func(outcome string) func(*incident.Record) {
		return func(r *incident.Record) {
			networkError(r)
			r.Action, r.Cause, r.TurnRetry, r.Reprompts = "reprompt", "other", outcome, 1
			r.Decisions = evaluated("normal", "reprompt", "other", incident.DecisionInput{State: "error", ErrorClass: "network"})
		}
	}
	for _, tc := range []struct {
		name    string
		change  func(*incident.Record)
		want    [4]string
		details []string
	}{
		{"active and nothing done", nil, [4]string{"active", "none", "nothing", "normal / active"}, []string{"record: incidents.json #1, build v0.6.0, adapter bb, check cause active", "controls enabled; route primary; after the check: nudges 0, reprompts 0"}},
		{"idle and woken", func(r *incident.Record) {
			r.Observation.State, r.Action, r.Cause, r.ContextBytes = "idle", "wake", "idle", 412
			r.Decisions = evaluated("normal", "wake", "idle", incident.DecisionInput{State: "idle", ErrorClass: "none", InWindow: true, SinceWake: 90 * time.Minute})
		}, [4]string{"idle", "wake", "wake, 412 bytes of context", "normal / idle"}, []string{"inputs, normal / idle -> wake: state idle, since wake 1h30m, in window"}},
		{"network wait", func(r *incident.Record) { *r = networkWait(0) },
			[4]string{"error network, no retry", "none", "nothing", "network_down / network_down"},
			[]string{"reprompts 1/3, backoff 5m, since last 12m", "seen in: bb_provider_error, category unavailable, code connection_error, HTTP 503"}},
		{"turn retried", retry("retried"), [4]string{"error network, no retry", "reprompt", "turn retry: retried", "normal / other"}, []string{"check cause other"}},
		{"turn retry queued", retry("queued"), [4]string{"error network, no retry", "reprompt", "turn retry: queued", "normal / other"}, nil},
		{"turn retry refused", retry("refused"), [4]string{"error network, no retry", "reprompt", "turn retry: refused, nothing sent", "normal / other"}, nil},
		{"turn retry replaced by the prompt", retry("unsupported"), [4]string{"error network, no retry", "reprompt", "turn retry: unsupported, then reprompt", "normal / other"}, nil},
		{"prompt without a turn retry", retry("none"), [4]string{"error network, no retry", "reprompt", "reprompt", "normal / other"}, nil},
		{"provider retrying", func(r *incident.Record) {
			r.Observation.ErrorClass, r.Observation.Retry = "network", "retrying"
		}, [4]string{"active, error network, retrying", "none", "nothing", "normal / active"}, nil},
		{"lane counts", func(r *incident.Record) {
			r.Observation.ActiveChildren, r.Observation.AwaitingChildren, r.Observation.ErroredChildren, r.Observation.ChildrenUnverified = 2, 1, 3, true
			r.Lanes = incident.LaneWork{Retried: 2, GivenUp: 1, Deferred: 1}
		}, [4]string{"active, 2 lanes active, 1 lane waiting on a person, 3 lanes in error, lane list incomplete", "none", "2 lanes retried; 1 lane given up; 1 lane put off", "normal / active"}, nil},
		{"lanes only given up", func(r *incident.Record) { r.Lanes.GivenUp = 1 }, [4]string{"active", "none", "nothing; 1 lane given up", "normal / active"}, nil},
		{"awaiting-user hold", func(r *incident.Record) {
			networkError(r)
			r.Action, r.Cause, r.ControlAfter = "await_user", "other", &incident.Controls{Enabled: true, AwaitingUser: true}
			r.Decisions = evaluated("normal", "await_user", "other", incident.DecisionInput{State: "error", ErrorClass: "network", Reprompts: 3, MaxReprompts: 3, DeadlineReached: true})
		}, [4]string{"error network, no retry", "await_user", "nothing", "normal / other"}, []string{"reprompts 3/3, deadline reached", "controls enabled -> awaiting_user"}},
		{"handoff", func(r *incident.Record) {
			networkError(r)
			r.Action, r.Cause, r.TargetKeyAfter, r.NewThread = "handoff", "other", fallback, true
			r.Decisions = evaluated("normal", "handoff", "other", incident.DecisionInput{State: "error"})
			r.Probes.Add("example-fallback", "exact", true, "")
		}, [4]string{"error network, no retry", "handoff primary -> " + short, "handoff, in a new thread", "normal / other"}, []string{"probes: " + short + " exact passed"}},
		{"failed switch-back", func(r *incident.Record) {
			r.TargetKey, r.TargetKeyAfter, r.Observation.State, r.Action, r.Cause = fallback, fallback, "idle", "wake", "idle"
			r.Decisions = evaluated("normal", "switch_back", "other", incident.DecisionInput{State: "idle", SwitchBackReady: true})
			r.Decisions.Evaluations = append(r.Decisions.Evaluations, evaluated("switch_back_failed", "wake", "idle", incident.DecisionInput{State: "idle"}).Evaluations...)
		}, [4]string{"idle", "wake", "wake", "normal / other, then switch_back_failed / idle"}, []string{"route " + short, "inputs, normal / other -> switch_back: state idle, error unavailable, switch-back ready", "inputs, switch_back_failed / idle -> wake"}},
		{"held", func(r *incident.Record) {
			r.Observation, r.Cause, r.Decisions = incident.Observation{Availability: "not_observed"}, "paused", incident.Decisions{Availability: "captured"}
			r.ControlBefore = &incident.Controls{Enabled: true, Paused: true}
			r.ControlAfter = r.ControlBefore
		}, [4]string{"not observed (paused)", "none", "nothing", "held before the engine"}, []string{"controls paused"}},
		{"unavailable observation", func(r *incident.Record) {
			r.Observation, r.Cause, r.Outcome, r.Decisions = incident.Observation{Availability: "unavailable"}, "other", "failed", incident.Decisions{Availability: "captured"}
		}, [4]string{"unavailable", "none (failed)", "nothing", "engine not called: no observation"}, nil},
		{"dry run", func(r *incident.Record) {
			r.Observation.State, r.Action, r.Cause, r.DryRun, r.Outcome = "idle", "wake", "idle", true, "dry_run"
			r.Decisions = evaluated("normal", "wake", "idle", incident.DecisionInput{State: "idle"})
		}, [4]string{"idle", "wake (dry run)", "nothing", "normal / idle"}, nil},
		{"failed outcome", func(r *incident.Record) {
			retry("none")(r)
			r.Outcome = "failed"
		}, [4]string{"error network, no retry", "reprompt (failed)", "reprompt", "normal / other"}, nil},
		{"decisions from before schema 3", func(r *incident.Record) { r.Decisions = incident.Decisions{} }, [4]string{"active", "none", "nothing", "not recorded"}, nil},
		{"limit wait", func(r *incident.Record) {
			r.Observation.State, r.Observation.ErrorClass, r.Observation.Source, r.Cause, r.LimitWaitReport = "error", "rate_limit", "bb_rate_limits", "limit_no_fallback", "requested"
			r.Decisions = evaluated("normal", "none", "limit_no_fallback", incident.DecisionInput{State: "error", ErrorClass: "rate_limit", ResetIn: 3 * time.Hour, FailoverEligible: true})
		}, [4]string{"error rate_limit, no retry", "none", "limit_wait report: requested", "normal / limit_no_fallback"}, []string{"reset in 3h, failover eligible"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, text := onlyCheckLine(t, checkFixture(0, tc.change))
			if got := columnsOf(l); got != tc.want {
				t.Fatalf("columns\n got %q\nwant %q", got, tc.want)
			}
			for _, want := range append(tc.details, append([]string{"2030-01-02T09:00:04Z"}, tc.want[:]...)...) {
				if !strings.Contains(text, want) {
					t.Fatalf("no %q in:\n%s", want, text)
				}
			}
		})
	}
}

func TestCheckLineOtherKinds(t *testing.T) {
	on, paused := &incident.Controls{Enabled: true}, &incident.Controls{Enabled: true, Paused: true}
	primary, fallback := incident.TargetKey(state.Primary), incident.TargetKey("example-fallback")
	short := "fallback " + fallback[:8]
	at := checkFixtureStart
	saved := func(operation, caller string) incident.Record {
		return incident.Record{Kind: "control", Build: "v0.6.0", CheckStartedAt: at, ControlBefore: on, ControlAfter: paused,
			ControlChange: &incident.ControlChange{Operation: operation, SaveObservedAt: at, Caller: caller}}
	}
	owner := saved("daemon_takeover", "terminal")
	owner.ControlAfter, owner.ControlChange.OwnershipChanged = on, true
	resumed := saved("resume", "terminal")
	resumed.ControlBefore, resumed.ControlAfter, resumed.ControlChange.NewEpisode = paused, on, true
	probe := incident.Record{Kind: "probe", CheckStartedAt: at}
	probe.Probes.Add("example-fallback", "manual", false, "auth")
	for _, tc := range []struct {
		name   string
		record incident.Record
		want   [4]string
	}{
		{"owning thread", saved("pause", "owner_thread"), [4]string{"controls enabled -> paused", "pause, by owner_thread", "-", "-"}},
		{"other thread", saved("pause", "other_thread"), [4]string{"controls enabled -> paused", "pause, by other_thread", "-", "-"}},
		{"terminal", saved("pause", "terminal"), [4]string{"controls enabled -> paused", "pause, by terminal", "-", "-"}},
		{"client", saved("panel_pause", "client"), [4]string{"controls enabled -> paused", "panel_pause, by client", "-", "-"}},
		{"caller not recorded", saved("pause", ""), [4]string{"controls enabled -> paused", "pause, caller unavailable", "-", "-"}},
		{"owner changed", owner, [4]string{"controls enabled", "daemon_takeover, by terminal, owner changed", "-", "-"}},
		{"new episode", resumed, [4]string{"controls paused -> enabled", "resume, by terminal, new error episode", "-", "-"}},
		{"retarget", incident.Record{Kind: "retarget", CheckStartedAt: at, TargetKey: primary, TargetKeyAfter: fallback}, [4]string{"-", "retarget primary -> " + short, "-", "-"}},
		{"route moved", incident.Record{Kind: "route_change", CheckStartedAt: at, RouteChange: &incident.RouteChange{Operation: "move", TargetKey: fallback, Caller: "terminal"}}, [4]string{"-", "route list move " + short + ", by terminal", "-", "-"}},
		{"route list followed", incident.Record{Kind: "route_change", CheckStartedAt: at, RouteChange: &incident.RouteChange{Operation: "follow_standard", TargetKey: "unavailable", Caller: "owner_thread"}}, [4]string{"-", "route list follow_standard, by owner_thread", "-", "-"}},
		{"manual probe", probe, [4]string{"-", "manual probe: " + short + " manual failed (auth)", "-", "-"}},
		{"daemon start", incident.Record{Kind: "daemon_start", CheckStartedAt: at, Runtime: &incident.RuntimeEvent{Reason: "started"}}, [4]string{"-", "daemon_start: started", "-", "-"}},
		{"daemon stop", incident.Record{Kind: "daemon_stop", CheckStartedAt: at, Runtime: &incident.RuntimeEvent{Reason: "signal", Signal: "SIGTERM"}}, [4]string{"-", "daemon_stop: signal SIGTERM", "-", "-"}},
		{"refused check", incident.Record{Kind: "check_refused", CheckStartedAt: at, Runtime: &incident.RuntimeEvent{Reason: "lock_held"}}, [4]string{"-", "check_refused: lock_held", "-", "-"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, text := onlyCheckLine(t, tc.record)
			if got := columnsOf(l); got != tc.want {
				t.Fatalf("columns\n got %q\nwant %q", got, tc.want)
			}
			if !strings.Contains(text, tc.want[1]) {
				t.Fatalf("no %q in:\n%s", tc.want[1], text)
			}
		})
	}
	t.Run("delivery", func(t *testing.T) {
		dir := t.TempDir()
		writeDeliveries(t, dir, at)
		got := timelineJSON(t, dir, "--checks")
		if len(got.CheckLines) != 1 {
			t.Fatalf("%d check lines, want 1", len(got.CheckLines))
		}
		if columns := columnsOf(got.CheckLines[0]); columns != [4]string{"-", "notification", "await_user report: http_rejected, 1 attempt, HTTP 503", "-"} {
			t.Fatalf("%q", columns)
		}
	})
}

func TestCheckLineWithoutItsChangeDetails(t *testing.T) {
	for kind, want := range map[string][4]string{
		"route_change": {"-", "route list change, details unavailable", "-", "-"},
		"control":      {"controls unavailable", "control save, details unavailable", "-", "-"},
	} {
		t.Run(kind, func(t *testing.T) {
			r := incident.Record{Kind: kind, CheckStartedAt: checkFixtureStart, Build: "v0.6.0"}
			lines := checkLinesOf([]timelineEntry{{At: checkFixtureStart, Source: incident.FileName, Sequence: 1, Incident: &r}}, true)
			if got := columnsOf(lines[0]); got != want {
				t.Fatalf("columns\n got %q\nwant %q", got, want)
			}
			var out bytes.Buffer
			printCheckTable(&out, lines, true)
			if !strings.Contains(out.String(), want[1]) {
				t.Fatalf("no %q in:\n%s", want[1], out.String())
			}
		})
	}
}

func TestCheckLinesReadAsATable(t *testing.T) {
	dir := t.TempDir()
	appendTimelineRecord(t, dir, checkFixture(0, nil))
	for _, minute := range []int{10, 20, 30} {
		appendTimelineRecord(t, dir, networkWait(minute))
	}
	appendTimelineRecord(t, dir, checkFixture(40, func(r *incident.Record) {
		networkError(r)
		r.Action, r.Cause, r.TurnRetry, r.Lanes.Retried = "reprompt", "other", "retried", 2
		r.Decisions = evaluated("normal", "reprompt", "other", incident.DecisionInput{State: "error"})
	}))
	appendTimelineRecord(t, dir, checkFixture(50, nil))
	appendTimelineRecord(t, dir, checkFixture(60, func(r *incident.Record) {
		r.Observation.State, r.Action, r.Cause, r.ContextBytes = "idle", "wake", "idle", 412
		r.Decisions = evaluated("normal", "wake", "idle", incident.DecisionInput{State: "idle"})
	}))
	_, got, _ := timelineCLI(t, dir, "--checks", "--since", "2030-01-02T09:00:00Z", "--until", "2030-01-02T10:10:00Z")
	want := `checks 2030-01-02T09:00:00Z to 2030-01-02T10:10:00Z; 6 lines, 1 folded check; history complete for this range

time                  saw                      did       sent                                  rule
2030-01-02T09:00:04Z  active                   none      nothing                               normal / active
2030-01-02T09:10:04Z  error network, no retry  none      nothing                               network_down / network_down
2030-01-02T09:30:04Z  error network, no retry  none      nothing                               network_down / network_down
                      + 1 identical check at 09:20:04Z, folded in the record
2030-01-02T09:40:04Z  error network, no retry  reprompt  turn retry: retried; 2 lanes retried  normal / other
2030-01-02T09:50:04Z  active                   none      nothing                               normal / active
2030-01-02T10:00:04Z  idle                     wake      wake, 412 bytes of context            normal / idle

not shown: what the connectivity check found, how many messages each check sent, replies delivered (not in this record)
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func writeDeliveries(t *testing.T, dir string, at time.Time) {
	t.Helper()
	b, err := json.Marshal(report.DeliveryHistory{SchemaVersion: 1, NextSequence: 2, Records: []report.Delivery{{Sequence: 1, Event: "await_user", StartedAt: at, UpdatedAt: at, Outcome: "http_rejected", Receipt: "unverified",
		Attempts: []report.Attempt{{StartedAt: at, FinishedAt: at, Outcome: "http_rejected", HTTPStatus: 503}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, report.DeliveryFile), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLinesFolded(t *testing.T) {
	read := func(t *testing.T, dir string) (timelineReport, string) {
		t.Helper()
		_, text, _ := timelineCLI(t, dir, "--checks")
		return timelineJSON(t, dir, "--checks"), text
	}
	run := func(t *testing.T, minutes ...int) string {
		t.Helper()
		dir := t.TempDir()
		for _, m := range minutes {
			appendTimelineRecord(t, dir, networkWait(m))
		}
		return dir
	}
	t.Run("first and latest with one between", func(t *testing.T) {
		got, text := read(t, run(t, 10, 20, 30))
		if len(got.CheckLines) != 2 || got.CheckLines[0].Folded != nil || got.CheckLines[1].Folded == nil || got.CheckLines[1].Folded.Count != 1 {
			t.Fatalf("%+v", got.CheckLines)
		}
		for _, want := range []string{"2 lines, 1 folded check;", "+ 1 identical check at 09:20:04Z, folded in the record"} {
			if !strings.Contains(text, want) {
				t.Fatalf("no %q in:\n%s", want, text)
			}
		}
	})
	t.Run("a span over midnight", func(t *testing.T) {
		_, text := read(t, run(t, 10, 20, 30, 24*60))
		if want := "+ 2 identical checks from 2030-01-02T09:20:04Z to 2030-01-02T09:30:04Z, folded in the record"; !strings.Contains(text, want) || !strings.Contains(text, "2 lines, 2 folded checks;") {
			t.Fatalf("no %q in:\n%s", want, text)
		}
	})
	t.Run("the first record was pruned", func(t *testing.T) {
		dir := run(t, 10, 20, 30, 40)
		path := filepath.Join(dir, incident.FileName)
		j, err := incident.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		at := j.Records[0].CheckStartedAt
		j.Records, j.Dropped = j.Records[1:], 1
		j.Pruned.Routine = incident.TierPruned{Count: 1, NewestAt: &at}
		b, _ := json.Marshal(j)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		got, text := read(t, dir)
		if len(got.CheckLines) != 1 || got.CheckLines[0].Folded == nil || got.CheckLines[0].Folded.Count != 2 {
			t.Fatalf("%+v", got.CheckLines)
		}
		for _, want := range []string{"1 line, 2 folded checks; this range reaches history that was not kept", "+ 2 identical checks from 09:20:04Z to 09:30:04Z"} {
			if !strings.Contains(text, want) {
				t.Fatalf("no %q in:\n%s", want, text)
			}
		}
	})
	t.Run("the clock went backwards", func(t *testing.T) {
		got, text := read(t, run(t, 30, 40, 20, 10))
		if len(got.CheckLines) != 2 || got.CheckLines[0].Folded == nil || got.CheckLines[0].Sequence != 4 || got.CheckLines[1].Sequence != 1 {
			t.Fatalf("%+v", got.CheckLines)
		}
		if want := "+ 2 identical checks from 09:20:04Z to 09:40:04Z"; !strings.Contains(text, want) {
			t.Fatalf("no %q in:\n%s", want, text)
		}
	})
}

func TestCheckLinesFiltersAndGaps(t *testing.T) {
	dir := t.TempDir()
	fallback := incident.TargetKey("example-fallback")
	appendTimelineRecord(t, dir, checkFixture(0, nil))
	appendTimelineRecord(t, dir, networkWait(10))
	appendTimelineRecord(t, dir, checkFixture(20, func(r *incident.Record) {
		networkError(r)
		r.Action, r.TargetKeyAfter = "handoff", fallback
	}))
	appendTimelineRecord(t, dir, checkFixture(30, func(r *incident.Record) { r.TargetKey, r.TargetKeyAfter = fallback, fallback }))
	stamp := func(minute int) string {
		return checkFixtureStart.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339)
	}
	for _, tc := range []struct {
		name string
		args []string
		want []uint64
		text string
	}{
		{"everything", nil, []uint64{1, 2, 3, 4}, "checks the oldest record kept to "},
		{"since", []string{"--since", stamp(10)}, []uint64{2, 3, 4}, "checks 2030-01-02T09:10:04Z to "},
		{"until", []string{"--until", stamp(10)}, []uint64{1, 2}, " to 2030-01-02T09:10:04Z; 2 lines; history complete for this range"},
		{"route", []string{"--target", "example-fallback"}, []uint64{3, 4}, "only route fallback " + fallback[:8]},
		{"kind", []string{"--kind", "handoff"}, []uint64{3}, "only kinds handoff"},
		{"limit", []string{"--limit", "1"}, []uint64{4}, "3 older lines hidden by --limit"},
		{"empty", []string{"--until", stamp(-10)}, []uint64{}, "0 lines; history complete for this range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := timelineJSON(t, dir, append([]string{"--checks"}, tc.args...)...)
			seqs := []uint64{}
			for _, l := range got.CheckLines {
				seqs = append(seqs, l.Sequence)
			}
			if got.CheckLines == nil || !reflect.DeepEqual(seqs, tc.want) {
				t.Fatalf("%v, want %v (nil %t)", seqs, tc.want, got.CheckLines == nil)
			}
			code, text, _ := timelineCLI(t, dir, append([]string{"--checks"}, tc.args...)...)
			if code != exitOK || !strings.Contains(text, tc.text) || !strings.Contains(text, "not shown: what the connectivity check found") {
				t.Fatalf("exit %d, no %q in:\n%s", code, tc.text, text)
			}
			if !strings.HasPrefix(text, "checks ") {
				t.Fatalf("a copied directory was given a name:\n%s", text)
			}
		})
	}
	t.Run("pruned history", func(t *testing.T) {
		pruned := t.TempDir()
		at := checkFixtureStart
		for i := range incident.MaxRecords + 1 {
			appendTimelineRecord(t, pruned, checkFixture(i, func(r *incident.Record) {
				networkError(r)
				r.Action, r.Reprompts = "reprompt", i
			}))
		}
		_, text, _ := timelineCLI(t, pruned, "--checks")
		if !strings.Contains(text, "this range reaches history that was not kept, so a missing line does not mean nothing happened") {
			t.Fatal(text)
		}
		_, text, _ = timelineCLI(t, pruned, "--checks", "--since", at.Add(2*time.Hour).Format(time.RFC3339))
		if !strings.Contains(text, "history complete for this range") {
			t.Fatal(text)
		}
	})
	t.Run("no journal", func(t *testing.T) {
		code, text, _ := timelineCLI(t, t.TempDir(), "--checks")
		if code != exitOK || !strings.Contains(text, "no check history recorded") {
			t.Fatalf("%d\n%s", code, text)
		}
	})
	t.Run("unreadable journal", func(t *testing.T) {
		broken := t.TempDir()
		writeDeliveries(t, broken, checkFixtureStart)
		if err := os.WriteFile(filepath.Join(broken, incident.FileName), []byte("PRIVATE_BROKEN_CONTENT"), 0600); err != nil {
			t.Fatal(err)
		}
		code, text, errs := timelineCLI(t, broken, "--checks")
		if code != exitFailed || !strings.Contains(text, "check history unavailable") || !strings.Contains(text, "incidents.json could not be read; its lines are missing") || !strings.Contains(text, "await_user report") || strings.Contains(text+errs, "PRIVATE_BROKEN_CONTENT") {
			t.Fatalf("%d\n%s\n%s", code, text, errs)
		}
	})
	t.Run("inputs without checks", func(t *testing.T) {
		if code, out, errs := timelineCLI(t, dir, "--inputs"); code != exitUsage || out != "" || !strings.Contains(errs, "--inputs needs --checks") {
			t.Fatalf("%d %q %q", code, out, errs)
		}
	})
	t.Run("only with the flag", func(t *testing.T) {
		if got := timelineJSON(t, dir); got.CheckLines != nil {
			t.Fatalf("%+v", got.CheckLines)
		}
		got := timelineJSON(t, dir, "--checks")
		if len(got.CheckLines) == 0 {
			t.Fatal("no check lines")
		}
		for _, l := range got.CheckLines {
			for _, ev := range l.Rule.Evaluations {
				if ev.Input != nil {
					t.Fatal("inputs without --inputs")
				}
			}
		}
	})
}

func TestCheckLinesNameTheLoopOnlyWithAConfiguration(t *testing.T) {
	nameDevice(t, "laptop")
	_, entry := clientFixture(t)
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, entry.StateDir, checkFixture(0, nil))
	var out, errs bytes.Buffer
	if code := run(context.Background(), []string{"timeline", "-c", entry.ConfigPath, "--checks"}, &out, &errs); code != exitOK || !strings.HasPrefix(out.String(), cfg.Loop.Name+" on laptop\nchecks ") {
		t.Fatalf("%d %s\n%s", code, errs.String(), out.String())
	}
	if _, text, _ := timelineCLI(t, entry.StateDir, "--checks"); !strings.HasPrefix(text, "checks ") || strings.Contains(text, cfg.Loop.Name) || strings.Contains(text, "laptop") {
		t.Fatal(text)
	}
}

func TestCheckLinesReadOnlyAndPrivate(t *testing.T) {
	const marker = "PRIVATE_CHECK_MARKER"
	dir := t.TempDir()
	appendTimelineRecord(t, dir, checkFixture(0, nil))
	appendTimelineRecord(t, dir, incident.Record{Kind: "control", Build: marker, CheckStartedAt: checkFixtureStart, ControlBefore: &incident.Controls{Enabled: true}, ControlAfter: &incident.Controls{Enabled: true},
		ControlChange: &incident.ControlChange{Operation: "question_raised", SaveObservedAt: checkFixtureStart, Caller: marker, QuestionID: "q_0123456789abcdef0123456789abcdef"}})
	writeDeliveries(t, dir, checkFixtureStart)
	if err := control.Save(dir, control.File{Enabled: true, Note: marker, Ownership: &control.Ownership{ThreadID: marker, Generation: 1}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"runs.jsonl", "state.json", "health.json", "goal.json", "prompt.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"incident.lock", "tick.lock", "control.lock", "delivery.lock"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	type fileState struct {
		body     string
		modified time.Time
	}
	snapshot := func() map[string]fileState {
		files := map[string]fileState{}
		for path, body := range timelineFiles(t, dir) {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			files[path] = fileState{body, info.ModTime()}
		}
		return files
	}
	read := func() string {
		t.Helper()
		var all string
		for _, args := range [][]string{{"--checks"}, {"--checks", "--inputs"}, {"--checks", "--inputs", "--json"}} {
			code, out, errs := timelineCLI(t, dir, args...)
			if code != exitOK || errs != "" {
				t.Fatalf("%v: %d %s", args, code, errs)
			}
			if args[len(args)-1] == "--json" {
				var got timelineReport
				if err := json.Unmarshal([]byte(out), &got); err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(got.CheckLines)
				if strings.Contains(string(b), "q_0123456789abcdef") {
					t.Fatal("a question id reached the check lines")
				}
			} else if strings.Contains(out, "q_0123456789abcdef") {
				t.Fatal("a question id reached the check lines")
			}
			all += out
		}
		return all
	}
	before := snapshot()
	out := read()
	if !strings.Contains(out, "question_raised, caller unavailable") || !strings.Contains(out, `"checkLines"`) {
		t.Fatalf("no check lines:\n%s", out)
	}
	if strings.Contains(out, marker) || strings.Contains(out, dir) {
		t.Fatal("private text was printed")
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("the view changed or created a file")
	}
	for _, name := range []string{lock.Tick, "incident"} {
		held, err := lock.AcquireNamed(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
	}
	started := time.Now()
	read()
	if took := time.Since(started); took > time.Second {
		t.Fatalf("waited %s for a held lock", took)
	}
}

func fillStrings(v reflect.Value, text string) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(text)
	case reflect.Pointer:
		if !v.IsNil() {
			fillStrings(v.Elem(), text)
		}
	case reflect.Slice:
		for i := range v.Len() {
			fillStrings(v.Index(i), text)
		}
	case reflect.Struct:
		if _, ok := v.Interface().(time.Time); ok {
			return
		}
		for i := range v.NumField() {
			fillStrings(v.Field(i), text)
		}
	}
}

func TestCheckLinesJSONStringsAreListed(t *testing.T) {
	const marker = "PRIVATE_ENUM_MARKER"
	words := strings.Fields(`incidents.json deliveries.json unavailable none
tick control retarget probe route_change daemon_start daemon_stop check_refused notification
observed not_observed disabled paused awaiting_user completed stop_requested
bb active idle error stopping pending unknown rate_limit auth restricted refused overloaded network
bb_status bb_provider_error connection_error retrying not_retrying unverified expired declined
wake nudge reprompt await_user stop handoff switch_back succeeded failed dry_run control_saved
pause terminal move started removed other network_down normal exact scheduled manual
evaluated held_before_engine observation_unavailable engine_not_called not_recorded not_a_check
retried queued requested http_rejected`)
	allowed := []*regexp.Regexp{
		regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$`),
		regexp.MustCompile(`^v\d+\.\d+\.\d+$`),
		regexp.MustCompile(`^(primary|fallback [0-9a-f]{8})$`),
	}
	on := &incident.Controls{Enabled: true}
	fallback := incident.TargetKey("example-fallback")
	full := func(minute int) incident.Record {
		return checkFixture(minute, func(r *incident.Record) {
			networkError(r)
			r.Action, r.Cause, r.TurnRetry, r.Refusal, r.LimitWaitReport = "reprompt", "other", "retried", "refused", "requested"
			r.Returned = &incident.Return{FromKey: fallback, Reason: "removed"}
			r.Decisions = evaluated("normal", "reprompt", "other", incident.DecisionInput{State: "error", ErrorClass: "network"})
			r.Probes.Add("example-fallback", "exact", false, "auth")
		})
	}
	records := []incident.Record{full(0), full(1),
		{Kind: "control", CheckStartedAt: checkFixtureStart, ControlBefore: on, ControlAfter: on, ControlChange: &incident.ControlChange{Operation: "pause", SaveObservedAt: checkFixtureStart, Caller: "terminal"}},
		{Kind: "control", CheckStartedAt: checkFixtureStart, ControlBefore: on, ControlAfter: on, ControlChange: &incident.ControlChange{SaveObservedAt: checkFixtureStart}},
		{Kind: "route_change", CheckStartedAt: checkFixtureStart, RouteChange: &incident.RouteChange{Operation: "move", TargetKey: fallback, Caller: "terminal"}},
		{Kind: "route_change", CheckStartedAt: checkFixtureStart, RouteChange: &incident.RouteChange{}},
		{Kind: "probe", CheckStartedAt: checkFixtureStart, Probes: full(0).Probes},
		{Kind: "daemon_start", CheckStartedAt: checkFixtureStart, Runtime: &incident.RuntimeEvent{Reason: "started"}},
		{Kind: "check_refused", CheckStartedAt: checkFixtureStart, Runtime: &incident.RuntimeEvent{}},
		{Kind: marker, CheckStartedAt: checkFixtureStart},
	}
	for _, i := range []int{1, 3, 5, 8} {
		kind := records[i].Kind
		fillStrings(reflect.ValueOf(&records[i]).Elem(), marker)
		records[i].Kind = kind
		if records[i].RouteChange != nil {
			records[i].RouteChange.TargetKey = "unavailable"
		}
	}
	for i := range records {
		records[i].Sequence = uint64(i + 1)
	}
	dir := t.TempDir()
	b, err := json.Marshal(incident.Journal{SchemaVersion: incident.SchemaVersion, NextSequence: uint64(len(records) + 1), Records: records})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, incident.FileName), b, 0600); err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), marker) < 30 {
		t.Fatal("the journal holds too few unknown values")
	}
	writeDeliveries(t, dir, checkFixtureStart)
	code, out, errs := timelineCLI(t, dir, "--checks", "--inputs", "--json")
	var doc struct {
		CheckLines []any `json:"checkLines"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &doc) != nil || len(doc.CheckLines) != len(records)+1 {
		t.Fatalf("%d %s: %d lines", code, errs, len(doc.CheckLines))
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for name, item := range v {
				walk(path+"."+name, item)
			}
		case []any:
			for _, item := range v {
				walk(path, item)
			}
		case string:
			if slices.Contains(words, v) || slices.ContainsFunc(allowed, func(re *regexp.Regexp) bool { return re.MatchString(v) }) {
				return
			}
			t.Errorf("%s holds %q, which is not a time, a build label, a route label or a listed word", path, v)
		}
	}
	walk("checkLines", doc.CheckLines)
	if _, text, _ := timelineCLI(t, dir, "--checks", "--inputs"); strings.Contains(text, marker) {
		t.Fatal("an unknown value was printed")
	}
}
