package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestDockBuildComparesWholeLabels(t *testing.T) {
	for _, c := range []struct {
		recorded, panel     string
		availability, order string
		text                string
	}{
		{"", "v0.1.5", "not_recorded", "", "Which looptender build ran its last check is not recorded."},
		{"dev", "dev", "unknown", "", "Its last check and this panel both ran a looptender build with no version recorded (dev), so whether they are the same build is unknown."},
		{"dev", "v0.1.5", "unknown", "", "Its last check ran a looptender build with no version recorded (dev); this panel is looptender v0.1.5. Whether they are the same build is unknown."},
		{"v0.1.5", "dev", "unknown", "", "Its last check ran looptender v0.1.5; this panel is a build with no version recorded (dev). Whether they are the same build is unknown."},
		{"v0.1.5", "v0.1.5", "same", "", "Its last check ran this panel's build, looptender v0.1.5."},
		{"26f91db-dirty", "26f91db-dirty", "unknown", "", "Its last check and this panel both ran looptender 26f91db-dirty, built with uncommitted changes, so whether they are the same build is unknown."},
		{"v0.1.5-dev.26f91db", "v0.1.5-dev.26f91db", "same", "", "Its last check ran this panel's build, looptender v0.1.5-dev.26f91db."},
		{"v0.1.5-dev.26f91db", "v0.1.5-dev.ab565b1", "different", "", "Its last check ran looptender v0.1.5-dev.26f91db; this panel is looptender v0.1.5-dev.ab565b1. They are different builds."},
		{"v0.1.4", "v0.1.5", "different", "older", "Its last check ran looptender v0.1.4, an older release than this panel's v0.1.5."},
		{"v0.1.10", "v0.1.9", "different", "newer", "Its last check ran looptender v0.1.10, a newer release than this panel's v0.1.9."},
		{"v1.0.0", "v0.9.9", "different", "newer", "Its last check ran looptender v1.0.0, a newer release than this panel's v0.9.9."},
		{"v0.1.5", "v0.1.5-dev.26f91db", "different", "", "Its last check ran looptender v0.1.5; this panel is looptender v0.1.5-dev.26f91db. They are different builds."},
		{"v0.1.4-dev.26f91db", "v0.1.5", "different", "", "Its last check ran looptender v0.1.4-dev.26f91db; this panel is looptender v0.1.5. They are different builds."},
		{"dev-26f91db", "26f91db", "different", "", "Its last check ran looptender dev-26f91db; this panel is looptender 26f91db. They are different builds."},
		{"v0.1.5\nInjected", "v0.1.5", "different", "", "Its last check ran looptender unreadable; this panel is looptender v0.1.5. They are different builds."},
	} {
		b := dockBuildOf(c.recorded, c.panel)
		if b.Availability != c.availability || b.Order != c.order || b.Text != c.text {
			t.Errorf("%q vs %q:\n got  %s %q %q\n want %s %q %q", c.recorded, c.panel, b.Availability, b.Order, b.Text, c.availability, c.order, c.text)
		}
	}
	if b := dockBuildOf(strings.Repeat("v", 200), "v0.1.5"); len([]rune(b.Recorded)) != dockMaxBuild {
		t.Errorf("a long label is %d runes", len([]rune(b.Recorded)))
	}
	for label, want := range map[string]string{"v0.1.5": "This page is served by looptender v0.1.5.", "dev": "This page is served by a looptender build with no version recorded (dev)."} {
		if got := dockPanelVersionText(label); got != want {
			t.Errorf("%q: %q", label, got)
		}
	}
}

func TestDockLastBuildIsTheLastChecksLabel(t *testing.T) {
	tl := &timelineReport{Events: []timelineEntry{
		{Incident: &incident.Record{Kind: "tick", Build: "v0.1.3"}},
		{Incident: &incident.Record{Kind: "tick", Build: "v0.1.4"}},
		{Incident: &incident.Record{Kind: "control", Build: "v0.1.9"}},
	}}
	withVersion := &statusOut{State: state.File{LastCheck: &state.Check{Version: "v0.1.5"}}}
	withoutVersion := &statusOut{State: state.File{LastCheck: &state.Check{}}}
	for name, c := range map[string]struct {
		st   *statusOut
		tl   *timelineReport
		want string
	}{
		"state's label":                        {withVersion, tl, "v0.1.5"},
		"the newest check record, not control": {withoutVersion, tl, "v0.1.4"},
		"no status":                            {nil, tl, "v0.1.4"},
		"nothing recorded":                     {withoutVersion, &timelineReport{}, ""},
		"the history's word for no label":      {withoutVersion, &timelineReport{Events: []timelineEntry{{Incident: &incident.Record{Kind: "tick", Build: "unavailable"}}}}, ""},
		"no history":                           {nil, nil, ""},
	} {
		if got := dockLastBuild(c.st, c.tl); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestDockBuildInTheReportAndTheServerInfo(t *testing.T) {
	previous := version
	version = "v0.1.5"
	t.Cleanup(func() { version = previous })
	loop := func(build string) dockInput {
		return dockEvidence{controls: &clientControls{Enabled: true}, status: func(s *statusOut) { s.State.LastCheck.Version = build }}.input()
	}
	other, same := loop("v0.1.4"), loop("v0.1.5")
	other.Entry.ID, other.Entry.Loop = "loop_00000000000000000000000000000001", "example-other"
	same.Entry.ID, same.Entry.Loop = "loop_00000000000000000000000000000002", "example-same"
	r := buildDockReport([]dockInput{other, same}, dockNow, time.Minute, defaultStaleAfter, false, true, 0, true)
	if !r.AllClear || len(r.NeedsYou) != 0 || len(r.Worth) != 1 || r.Worth[0].Loop != "example-other" ||
		r.Worth[0].Text.render(dockNow) != "Its last check ran looptender v0.1.4, an older release than this panel's v0.1.5." {
		t.Fatalf("allClear %t needs %d worth %+v", r.AllClear, len(r.NeedsYou), r.Worth)
	}
	if b := dockLoopNamed(t, r, "example-same").Build; b.Availability != "same" {
		t.Errorf("%+v", b)
	}
	base, _, _ := dockServe(t)
	resp, body := dockRequest(t, http.MethodGet, base+dockServerPath, nil)
	var served dockServed
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &served) != nil || served.Version != "v0.1.5" || served.VersionText != "This page is served by looptender v0.1.5." {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

func TestDockBuildLineAndShortLabels(t *testing.T) {
	for _, c := range []struct{ recorded, panel, want string }{
		{"", "v0.2.0", "version unknown"},
		{"dev", "v0.2.0", "version unknown"},
		{"v0.2.0\nx", "v0.2.0", "version unknown"},
		{"v0.2.0", "v0.2.0", "last check ran v0.2.0"},
		{"v0.2.0-dev.ccd23105e0aa", "v0.2.0-dev.ccd23105e0aa", "last check ran v0.2.0-dev.ccd2310"},
		{"v0.2.0-dev.ccd2310", "v0.2.0", "last check ran v0.2.0-dev.ccd2310 · panel v0.2.0"},
		{"v0.1.0", "v0.2.0", "last check ran v0.1.0 · panel v0.2.0"},
		{"v0.2.0", "dev", "last check ran v0.2.0"},
		{"v0.2.0-dev.ccd2310a1111", "v0.2.0-dev.ccd2310b2222", "last check ran v0.2.0-dev.ccd2310a · panel v0.2.0-dev.ccd2310b"},
		{"ccd23105e0aa-dirty", "ccd23105e0aa-dirty", "last check ran ccd2310-dirty (built with uncommitted changes)"},
	} {
		if got := dockBuildOf(c.recorded, c.panel).Line; got != c.want {
			t.Errorf("%q vs %q: %q, want %q", c.recorded, c.panel, got, c.want)
		}
	}
	if a, b := shortBuildPair("v0.2.0-dev.ccd2310a1111", "v0.2.0-dev.ccd2310b2222"); a != "v0.2.0-dev.ccd2310a" || b != "v0.2.0-dev.ccd2310b" {
		t.Errorf("collision: %q %q", a, b)
	}
	if a, b := shortBuildPair("v0.2.0-dev.ccd2310a1111", "v0.2.0-dev.ccd2310a1111"); a != b || a != "v0.2.0-dev.ccd2310" {
		t.Errorf("same build: %q %q", a, b)
	}
	for in, want := range map[string]string{"": "", "dev": "", "unavailable": "", "/p/x": "", "a b": "", "v0.2.0": "v0.2.0", "v0.2.0-dev.ccd2310": "v0.2.0-dev.ccd2310",
		"v0.2.0-dev.ccd23105e0aa": "v0.2.0-dev.ccd2310", "ccd23105e0aa": "ccd2310", "26f91db": "26f91db"} {
		if got := shortBuildLabel(in); got != want {
			t.Errorf("shortBuildLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDockPageShowsBuilds(t *testing.T) {
	js := dockUIText(t, "dock.js")
	for _, want := range []string{
		`if (l.build && l.build.line) pane.appendChild(el("p", "sub build-line", l.build.line));`,
		`m.textContent = v ? v + " " + base : base;`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dock.js lacks %q", want)
		}
	}
}

func TestDescribeRuntimeCarriesBuilds(t *testing.T) {
	chk := &state.Check{Version: "v0.2.0-dev.ccd23105e0aa"}
	r := describeRuntime(control.File{}, state.File{LastCheck: chk}, true, true, time.Now(), time.Hour, "v0.2.0")
	if r.RecordedBuild != "v0.2.0-dev.ccd2310" || r.InstalledBuild != "v0.2.0" || r.BinaryComparison != "different" {
		t.Errorf("%+v", r)
	}
	raw, _ := json.Marshal(describeRuntime(control.File{}, state.File{}, true, true, time.Now(), time.Hour, "dev"))
	if strings.Contains(string(raw), "uild\":\"") {
		t.Errorf("unknown builds must be absent: %s", raw)
	}
}
