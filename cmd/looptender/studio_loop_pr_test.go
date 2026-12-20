package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/prready"
)

func selectedPRFixture(t *testing.T, v *deliveryView) studioLoopPR {
	t.Helper()
	projected, err := dockPRDeliveryProject(v)
	if err != nil {
		t.Fatal(err)
	}
	return studioLoopPROf(projected)
}

func TestStudioLoopPRBindings(t *testing.T) {
	isolateRoutePlanEnv(t)
	for state, v := range map[string]*deliveryView{
		"not_recorded": nil,
		"unavailable":  {State: "unavailable", Attribution: "unknown"},
		"cleared":      {State: "cleared", Attribution: "not_captured", Revision: 2},
	} {
		b, err := json.Marshal(selectedPRFixture(t, v))
		if err != nil || string(b) != `{"state":"`+state+`","repo":"","number":"","latest":null,"historical":[]}` {
			t.Fatalf("%s: %s %v", state, b, err)
		}
	}
	n := "42"
	if strconv.IntSize == 64 {
		n = "9007199254740993"
	}
	number, err := strconv.Atoi(n)
	if err != nil {
		t.Fatal(err)
	}
	v := &deliveryView{State: "tracked", Repo: "example-org/example-app", PR: number, Revision: 1, Attribution: "not_captured"}
	b, err := json.Marshal(selectedPRFixture(t, v))
	if err != nil || string(b) != `{"state":"tracked","repo":"example-org/example-app","number":"`+n+`","latest":null,"historical":[]}` {
		t.Fatalf("%s %v", b, err)
	}
}

func TestStudioLoopPRCaptures(t *testing.T) {
	isolateRoutePlanEnv(t)
	now := deliveryAt.Add(123456789 * time.Nanosecond)
	record := prready.DeliveryRecord{Repo: "example-org/example-app", PR: 42, Revision: 1}
	capture := func(query prready.Query) *prready.DeliveryCapture {
		return &prready.DeliveryCapture{
			Stamp:       prready.DeliveryStamp{CallerKind: "manual"},
			Observation: prready.CaptureObservation(t.Context(), query, record.Repo, record.PR, func() time.Time { return now }),
		}
	}
	query := deliveryQuery(t, new(int))
	record.Settled = capture(query)
	got := selectedPRFixture(t, deliveryViewOf(record, now, true))
	b, err := json.Marshal(got.Latest)
	if err != nil || got.State != "cached" || string(b) != `{"finishedAt":"2026-01-01T00:00:01.123456789Z","freshness":"fresh","head":"aaaaaaaaaaaa","checks":"Head checks · 1 observed, 1 failed","reviews":"Changes requested: 0 · Unresolved threads: 1"}` {
		t.Fatalf("%s %s %v", got.State, b, err)
	}
	record.Historical = record.Settled
	record.Settled = capture(func(context.Context, ...string) ([]byte, error) { return nil, errors.New("fictional failure") })
	got = selectedPRFixture(t, deliveryViewOf(record, now.Add(6*time.Minute), true))
	if got.State != "historical" || got.Latest != nil || len(got.Historical) != 2 || got.Historical[1].Checks != "Head checks · 1 observed, 1 failed" || got.Historical[1].Freshness != "stale" {
		t.Fatalf("%+v", got)
	}
	b, err = json.Marshal(got.Historical[0])
	if err != nil || string(b) != `{"finishedAt":"2026-01-01T00:00:01.123456789Z","freshness":"stale","head":"","checks":"Head checks unavailable","reviews":"Reviews unavailable · Threads unavailable"}` {
		t.Fatalf("%s %v", b, err)
	}
	got = selectedPRFixture(t, deliveryViewOf(record, now.Add(-time.Nanosecond), true))
	if got.Latest != nil || got.Historical[0].Freshness != "unknown" {
		t.Fatalf("%+v", got)
	}
}

func TestStudioLoopPRHeadChecks(t *testing.T) {
	isolateRoutePlanEnv(t)
	for _, tc := range []struct {
		result, want string
		partial      bool
	}{
		{"failure", "Head checks · 1 observed, 1 failed, incomplete", true},
		{"success", "Head checks · 1 observed, incomplete", true},
		{"success", "Head checks · 1 passed", false},
		{"cancelled", "Head checks · 1 observed, 1 cancelled", false},
		{"none", "No head checks observed", false},
	} {
		t.Run(tc.result, func(t *testing.T) {
			query := deliveryQuery(t, new(int))
			q := func(ctx context.Context, args ...string) ([]byte, error) {
				b, err := query(ctx, args...)
				if bytes.Contains(b, []byte(`"conclusion":"failure"`)) {
					if tc.result == "none" {
						return []byte(`{"total_count":0,"check_runs":[]}`), nil
					}
					b = bytes.ReplaceAll(b, []byte("failure"), []byte(tc.result))
					if tc.partial {
						b = bytes.ReplaceAll(b, []byte(`"total_count":1`), []byte(`"total_count":2`))
					}
				}
				if tc.partial {
					b = bytes.ReplaceAll(b, []byte(`"hasNextPage":false`), []byte(`"hasNextPage":true`))
					b = bytes.ReplaceAll(b, []byte("APPROVED"), []byte("CHANGES_REQUESTED"))
				}
				return b, err
			}
			o := prready.CaptureObservation(t.Context(), q, "example-org/example-app", 42, deliveryNow)
			v := &deliveryView{State: "cached", Repo: "example-org/example-app", PR: 42, Revision: 1, Attribution: "local_binding_matches_remote_uncompared", Freshness: "fresh", CallerKind: "manual", Latest: &o}
			got := selectedPRFixture(t, v).Latest
			if got.Checks != tc.want || tc.partial && got.Reviews != "Changes requested: 1 (incomplete) · Unresolved threads: 1 (incomplete)" {
				t.Fatalf("%+v", got)
			}
		})
	}
}
