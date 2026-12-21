package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

func TestStudioLoopDiagnosticsSelectedRead(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	w.h.changes = nil
	page := w.h.page
	ops := page.deliveryOps()
	read := ops.read
	reads := 0
	ops.read = func(c *config.Config, at time.Time) *deliveryView {
		reads++
		return read(c, at)
	}
	page.prDeliveryOps = &ops
	for _, route := range []string{studioSnapshotPath, studioSnapshotPath + "?identifiers=1"} {
		if w.request("GET", route, "", nil).Code != 200 || reads != 0 {
			t.Fatal("snapshot should succeed without a selected read")
		}
	}
	before := snapshotTree(t, fx.root)
	for i, key := range []string{fx.headlessStdKey, fx.headlessOwnKey} {
		r := w.request("GET", studioWorkPrefix+key+"/diagnostics?identifiers=1", "", nil)
		if r.Code != 200 || reads != i+1 || r.Header().Get("Content-Type") != "application/json" || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("expected one private JSON response, HTTP %d, reads %d", r.Code, reads)
		}
		studioValidateServed(t, "loopDiagnostics", r.Body.Bytes())
		var report struct {
			SchemaVersion int
			Loop          string
			ReadAt        time.Time
			Usage         studioLoopUsage
			PR            struct {
				State, Repo, Number string
				Latest              map[string]string
				Historical          []map[string]string
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &report); err != nil || report.SchemaVersion != 2 || report.Loop != key || !report.ReadAt.Equal(fx.now) || report.Usage.Period == "" || len(report.Usage.Days) != 0 || report.PR.Historical == nil {
			t.Fatalf("invalid diagnostic response for %s: %v", key, err)
		}
		if i == 0 && (report.PR.Repo != "example-org/example-rehearsal" || report.PR.Number != "42" || report.PR.State != "cached" || report.PR.Latest["freshness"] != "fresh") {
			t.Fatal("lost saved PR")
		}
		if i == 1 && (report.PR.State != "not_recorded" || report.PR.Latest != nil || report.PR.Repo != "" || len(report.PR.Historical) != 0) {
			t.Fatal("wrong loop's PR")
		}
		for _, private := range []string{fx.root, "example-headless", "ownerThread", "check-name", "addressDigest", "private-accounts", "grp-claude", "\"ready\""} {
			if strings.Contains(r.Body.String(), private) {
				t.Fatalf("unexpected diagnostic field or value %q", private)
			}
		}
	}
	if snapshotTree(t, fx.root) != before {
		t.Fatal("diagnostics changed loop files")
	}
}

func TestStudioLoopDiagnosticsGuards(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	s := w.h.page
	ops := s.deliveryOps()
	ops.load = func() (registry.File, error) { t.Fatal("unexpected registry read"); return registry.File{}, nil }
	s.prDeliveryOps = &ops
	route := studioWorkPrefix + fx.headlessStdKey + "/diagnostics"
	target := route + "?identifiers=1"
	for _, path := range []string{route, route + "?identifiers=0", target + "&identifiers=1", target + "&extra=x", target + "&bad=%zz", studioWorkPrefix + "bad/diagnostics?identifiers=1", route + "/more?identifiers=1"} {
		if r := w.request("GET", path, "", nil); r.Code < 400 {
			t.Errorf("accepted %q", path)
		}
	}
	for _, method := range []string{"HEAD", "POST"} {
		if r := w.request(method, target, "", nil); r.Code < 400 {
			t.Errorf("accepted %s", method)
		}
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Cookie") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		if r := w.request("GET", target, "", change); r.Code != 403 {
			t.Errorf("guard returned %d", r.Code)
		}
	}
	remote := newRemoteHarness(t)
	remote.pairAndSignIn()
	if r := remote.do(http.MethodGet, "/"+target, nil, nil); r.Code != http.StatusNotFound {
		t.Errorf("remote returned %d", r.Code)
	}
	s.prDeliveryGate.Lock()
	defer s.prDeliveryGate.Unlock()
	if r := w.request("GET", target, "", nil); r.Code != 409 {
		t.Errorf("busy read returned %d", r.Code)
	}
}

func TestStudioLoopDiagnosticsChangedSelection(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	page := fx.w.h.page
	ops := page.deliveryOps()
	load := ops.load
	loads := 0
	ops.load = func() (registry.File, error) {
		loads++
		entries, err := load()
		if loads == 2 {
			entries.Entries = nil
		}
		return entries, err
	}
	page.prDeliveryOps = &ops
	r := fx.w.request("GET", studioWorkPrefix+fx.headlessStdKey+"/diagnostics?identifiers=1", "", nil)
	if r.Code != http.StatusConflict || loads != 2 || strings.TrimSpace(r.Body.String()) != "saved_observation_binding_changed" {
		t.Fatalf("expected the entire read to be discarded after the binding changed, got %d, loads %d", r.Code, loads)
	}
}

func TestStudioLoopDiagnosticsWithoutRepositoryLink(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	cfg, err := config.Load(fx.headlessOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tick.lock", "control.lock"} {
		if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := func() time.Time { return fx.now }
	if _, err = deliveryMutate(deliveryEnv(), cfg, "track", "example-org/manual", 42, 0, nil, now, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if _, err = deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), now, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	w := fx.w
	w.h.changes = nil
	r := w.request(http.MethodGet, studioSnapshotPath+"?identifiers=1", "", nil)
	var doc studioSnapshot
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &doc) != nil {
		t.Fatal("snapshot unavailable")
	}
	count := 0
	for _, l := range doc.Loops {
		if l.Key == fx.headlessOwnKey {
			count++
			if l.Repository != nil && l.Repository.URL != "" {
				t.Fatal("unexpected repository link")
			}
		}
	}
	if count != 1 {
		t.Fatal("missing loop")
	}
	r = w.request(http.MethodGet, studioWorkPrefix+fx.headlessOwnKey+"/diagnostics?identifiers=1", "", nil)
	var docPR studioLoopDiagnostics
	if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &docPR) != nil || docPR.Loop != fx.headlessOwnKey || docPR.PR.Latest == nil || docPR.PR.Repo != "example-org/manual" {
		t.Fatal("lost independently tracked PR")
	}
	studioValidateServed(t, "loopDiagnostics", r.Body.Bytes())
}
