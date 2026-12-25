package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestClassicSavedPRAndRunsDelivery(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	before := snapshotTree(t, fx.root)
	for _, tc := range []struct {
		state, attribution, key, path string
		age                           time.Duration
	}{
		{"cached", "local_binding_matches_remote_uncompared", fx.headlessStdKey, fx.headlessStdCfg, 5 * time.Minute},
		{"historical", "historical_only", fx.headlessStdKey, fx.headlessStdCfg, 5*time.Minute + time.Nanosecond},
		{"not_recorded", "not_captured", fx.headlessOwnKey, fx.headlessOwnCfg, 0},
	} {
		t.Run(tc.state, func(t *testing.T) {
			at := fx.now.Add(tc.age)
			fx.w.h.page.reader.now = func() time.Time { return at }
			runsClock(t, at)
			resp := fx.w.dockPage(http.MethodGet, dockPRDeliveryPath+"?loop="+tc.key+"&identifiers=1", "", nil)
			var panel dockPRDeliveryResponse
			if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &panel) != nil || panel.LoopKey != tc.key {
				t.Fatalf("classic selected loop read failed (HTTP %d)", resp.Code)
			}
			code, report, _ := runsExec(t, "-c", tc.path, "--delivery")
			if code != exitOK || len(report.Loops) != 1 || report.Loops[0].CurrentDelivery == nil {
				t.Fatalf("missing single-loop delivery (exit %d)", code)
			}
			v, d := panel.View, report.Loops[0].CurrentDelivery
			if v.State != tc.state || d.State != tc.state || v.Attribution != tc.attribution || d.Attribution != tc.attribution {
				t.Fatalf("classic %s (%s), runs %s (%s)", v.State, v.Attribution, d.State, d.Attribution)
			}
			if tc.state == "not_recorded" {
				if v.Binding != nil || d.Repo != "" || d.PR != 0 ||
					v.Latest != nil || d.Latest != nil || len(v.Historical)+len(d.Historical) != 0 {
					t.Fatal("loop without a capture inherited PR evidence")
				}
				return
			}
			if v.Binding == nil || v.Binding.Repo == nil || *v.Binding.Repo != "example-org/example-rehearsal" || d.Repo != *v.Binding.Repo ||
				v.Binding.Pr == nil || *v.Binding.Pr != "42" || d.PR != 42 {
				t.Fatal("wrong repository or PR")
			}
			if tc.state == "cached" {
				if v.Latest == nil || d.Latest == nil ||
					v.Latest.HeadChecks.Results.Failure != 1 || d.Latest.HeadChecks.Results["failure"] != 1 || v.Latest.FreshnessAtRead != "fresh" || d.Freshness != "fresh" {
					t.Fatal("missing fresh observation with one failed head check")
				}
				return
			}
			if v.Latest != nil || d.Latest != nil || len(v.Historical) != 1 || len(d.Historical) != 1 {
				t.Fatal("expired capture must appear only in history")
			}
			old, saved := v.Historical[0], d.Historical[0]
			if old.FreshnessAtRead != "stale" || saved.Freshness != "stale" ||
				old.HeadChecks.Results.Failure != 1 || saved.Observation.HeadChecks.Results["failure"] != 1 {
				t.Fatal("stale observation lost failure evidence")
			}
		})
	}
	code, _, raw := runsExec(t, "-c", fx.headlessStdCfg)
	if code != exitOK || strings.Contains(raw, "currentDelivery") {
		t.Fatal("ordinary runs must succeed without the delivery field")
	}
	if snapshotTree(t, fx.root) != before {
		t.Fatal("diagnostic reads changed the fixture")
	}
}
