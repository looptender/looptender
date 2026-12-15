package supervise

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestRouteProfileMissingIsReportedByName(t *testing.T) {
	w := newWorld(t, true, true)
	list := w.cfg.FallbackSet
	followStandard(w, true)
	w.cfg.RouteList.Problem, w.cfg.RouteList.Profile = config.RoutesProfileMissing, "example-profile"
	w.primary(decide.Observation{State: decide.Active})

	res := runTick(t, w, t0)
	if res.Routes == nil || !res.Routes.Unreadable || res.Routes.Problem != "profile_missing" || res.Routes.Profile != "example-profile" {
		t.Fatalf("routes = %+v", res.Routes)
	}
	warnings := strings.Join(res.Warnings, "\n")
	if !strings.Contains(warnings, "route_profile example-profile is not in the standard route list (profile_missing)") || strings.Contains(warnings, config.StandardRoutesUnreadable) {
		t.Fatalf("warnings = %q", warnings)
	}
	if len(w.reports) != 1 {
		t.Fatalf("reports = %s", w.reportTypes())
	}
	got := w.reports[0]
	if got.Type != "degraded" || got.Data["reason"] != "profile_missing" || got.Data["profile"] != "example-profile" || !strings.Contains(got.Text, "example-profile") || strings.Contains(got.Text, config.StandardRoutesUnreadable) {
		t.Fatalf("report = %+v", got)
	}

	followStandard(w, false)
	w.cfg.FallbackSet = list
	runTick(t, w, t0.Add(time.Hour))
	if routeReports(w) != "recovered" {
		t.Fatalf("reports = %s", w.reportTypes())
	}
}
