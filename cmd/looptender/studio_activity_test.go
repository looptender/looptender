package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioDeviceActivity(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	s := w.h.page
	ops := s.deliveryOps()
	load := ops.load
	calls := 0
	ops.load = func() (registry.File, error) { calls++; return load() }
	ops.read = func(*config.Config, time.Time) *deliveryView { t.Fatal("unexpected PR read"); return nil }
	s.prDeliveryOps = &ops
	if w.request("GET", studioSnapshotPath, "", nil).Code != 200 {
		t.Fatal("snapshot")
	}
	path := studioActivityPath
	w.h.changes = nil
	if w.request("HEAD", path, "", nil).Code < 400 {
		t.Fatal("accepted HEAD")
	}
	if w.request("POST", path, "", nil).Code < 400 {
		t.Fatal("accepted a write")
	}
	w.h.studio.activityGate.Lock()
	busy := w.request("GET", path, "", nil)
	w.h.studio.activityGate.Unlock()
	if busy.Code != 409 {
		t.Fatalf("busy status %d", busy.Code)
	}
	for _, request := range []string{path + "?", path + "?identifiers=1", path + "?identifiers=0", path + "?extra=x", path + "?extra=x&extra=y"} {
		if w.request("GET", request, "", nil).Code < 400 {
			t.Error("accepted query parameters")
		}
	}
	for _, mut := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("Cookie") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			cancel()
			*r = *r.WithContext(ctx)
		},
	} {
		if w.request("GET", path, "", mut).Code < 400 {
			t.Error("bad guard")
		}
	}
	if calls != 0 {
		t.Fatalf("%d unexpected reads", calls)
	}
	get := func() studioDeviceActivity {
		t.Helper()
		before := snapshotTree(t, fx.root)
		r := w.request("GET", path, "", nil)
		if before != snapshotTree(t, fx.root) {
			t.Fatal("wrote to fixture")
		}
		var body studioDeviceActivity
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &body) != nil || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("status %d", r.Code)
		}
		studioValidateServed(t, "deviceActivity", r.Body.Bytes())
		raw, _ := json.Marshal(body)
		if string(raw) != strings.TrimSpace(r.Body.String()) || len(raw) > 512 || body.Registered != 4 || body.SchemaVersion != 2 || !body.ReadAt.Equal(fx.now) {
			t.Fatal("unexpected data")
		}
		if !body.From.Equal(time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("period start %v", body.From)
		}
		return body
	}
	if first := get(); first.Counts != nil || first.Counted != 0 {
		t.Fatal("missing history became zero")
	}
	cfg, err := config.Load(fx.headlessStdCfg)
	if err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, cfg.Loop.StateDir, savingsTick(fx.now.Add(-time.Hour), "wake", "idle"))
	s.prDeliveryGate.Lock()
	recorded := get()
	s.prDeliveryGate.Unlock()
	if recorded.Counted != 1 || recorded.Counts == nil || *recorded.Counts != (studioActivityCounts{Sent: 1}) || calls != 4 {
		t.Errorf("recorded read %v", recorded)
	}
	ops.load = func() (registry.File, error) {
		f, e := load()
		calls++
		if calls == 6 {
			f.Entries = f.Entries[:3]
		}
		return f, e
	}
	if w.request("GET", path, "", nil).Code != 409 {
		t.Fatal("did not withhold stale evidence")
	}
}

func TestStudioDeviceActivityPeriods(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	path := studioActivityPath
	prunedAt := fx.now.Add(-time.Hour * 24)
	tier := incident.TierPruned{Count: 1, NewestAt: &prunedAt}
	for idx, file := range []string{fx.headlessOwnCfg, fx.headlessStdCfg} {
		cfg, err := config.Load(file)
		if err != nil {
			t.Fatal(err)
		}
		dir := cfg.Loop.StateDir
		j := incident.Journal{SchemaVersion: incident.SchemaVersion, NextSequence: 2, Dropped: 1, Pruned: incident.Pruned{Key: tier}, Records: []incident.Record{}}
		if idx == 1 {
			j.Pruned = incident.Pruned{Condition: tier}
		}
		raw, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, incident.FileName), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if idx == 0 {
			rollup := state.ActivityRollup{Since: fx.now.Add(-8 * 24 * time.Hour), LastAt: fx.now.Add(-time.Hour), Days: []state.ActivityRollupDay{{Day: fx.now.Format(time.DateOnly), ChecksSentNothing: map[string]int{"idle": 5, "paused": 1}, WithheldWakes: map[string]int{"idle": 5}, Sends: map[string]int{"wake": 2}}}}
			if err = state.SaveActivityRollup(dir, &rollup); err != nil {
				t.Fatal(err)
			}
		}
		before := snapshotTree(t, fx.root)
		result := w.request("GET", path, "", nil)
		var response studioDeviceActivity
		expected := studioActivityCounts{Silent: 6, Withheld: 5, Sent: 2, ResetsPartial: true, ActivityPartial: idx == 1}
		if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &response) != nil || response.Registered != 4 || response.Counted != 1+idx || response.Counts == nil || *response.Counts != expected {
			t.Fatalf("wrong result at %d HTTP %d", idx, result.Code)
		}
		if snapshotTree(t, fx.root) != before {
			t.Fatal("writes")
		}
		studioValidateServed(t, "deviceActivity", result.Body.Bytes())
	}
	s := w.h.page
	ops := s.deliveryOps()
	load := ops.load
	calls := 0
	ops.load = func() (registry.File, error) {
		calls++
		f, err := load()
		if calls == 2 {
			if err := os.WriteFile(fx.headlessOwnCfg, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return f, err
	}
	s.prDeliveryOps = &ops
	if w.request("GET", path, "", nil).Code != 409 {
		t.Fatal("stale sources accepted")
	}
	ops.load = func() (registry.File, error) { return registry.File{}, os.ErrNotExist }
	if w.request("GET", path, "", nil).Code != 503 {
		t.Fatal("unavailable registry accepted")
	}
	ops.load = func() (registry.File, error) { return registry.File{}, nil }
	var empty studioDeviceActivity
	r := w.request("GET", path, "", nil)
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &empty) != nil || empty.Counts != nil || empty.Registered != 0 {
		t.Fatal("empty registry")
	}
}

func TestStudioDeviceActivityRemote(t *testing.T) {
	h, _, _, _, _ := setupRemoteWorkHarness(t)
	resp := h.do(http.MethodGet, "/"+studioActivityPath, nil, nil)
	if resp.Code != 404 {
		t.Fatalf("remote status %d", resp.Code)
	}
}

func TestStudioDeviceActivityCapacity(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	w := fx.w
	for i := 0; i < registry.MaxEntries-4; i++ {
		name := fmt.Sprintf("example-%d", i)
		cfgPath := registryConfig(t)
		b, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, []byte(strings.Replace(string(b), "example-loop", name, 1)), 0600); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(filepath.Dir(cfgPath), "state")
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = registry.Add(fx.regDir, name, cfgPath, dir); err != nil {
			t.Fatal(err)
		}
		appendTimelineRecord(t, dir, savingsTick(fx.now.Add(-time.Hour), "wake", "idle"))
	}
	start := time.Now()
	resp := w.request("GET", studioActivityPath, "", nil)
	elapsed := time.Since(start)
	var body studioDeviceActivity
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &body) != nil || body.Counts == nil || body.Registered != registry.MaxEntries || body.Counted != registry.MaxEntries-4 || body.Counts.Sent != registry.MaxEntries-4 {
		t.Fatalf("capacity read HTTP %d counted %d registered %d", resp.Code, body.Counted, body.Registered)
	}
	t.Logf("capacity read in %s, %d bytes", elapsed, resp.Body.Len())
}

func TestStudioDeviceActivityBounds(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	a := fx.now.Add(-24 * time.Hour)
	for _, file := range []string{fx.headlessOwnCfg, fx.headlessStdCfg} {
		cfg, err := config.Load(file)
		if err != nil {
			t.Fatal(err)
		}
		j := incident.Journal{SchemaVersion: incident.SchemaVersion, NextSequence: 2, Dropped: 1, Pruned: incident.Pruned{Condition: incident.TierPruned{Count: 1, NewestAt: &a}}, Records: []incident.Record{}}
		raw, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(cfg.Loop.StateDir, incident.FileName), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	maximum := int(^uint(0) >> 1)
	limit := int(min(int64(maximum), int64(1<<53-1)))
	for _, tc := range []struct {
		name                       string
		first, second, other, want int
	}{
		{"exact", limit - 1, 0, 1, 200},
		{"across loops", limit, 0, 1, 503},
		{"across keys", maximum, 1, 0, 503},
		{"wrap to small", maximum, maximum, 2, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for file, counts := range map[string]map[string]int{fx.headlessOwnCfg: {"wake": tc.first, "nudge": tc.second}, fx.headlessStdCfg: {"wake": tc.other}} {
				cfg, err := config.Load(file)
				if err != nil {
					t.Fatal(err)
				}
				rollup := state.ActivityRollup{Since: fx.now.Add(-8 * 24 * time.Hour), LastAt: fx.now.Add(-time.Hour), Days: []state.ActivityRollupDay{{Day: fx.now.Format(time.DateOnly), Sends: counts}}}
				if err = state.SaveActivityRollup(cfg.Loop.StateDir, &rollup); err != nil {
					t.Fatal(err)
				}
			}
			result := fx.w.request("GET", studioActivityPath, "", nil)
			var response studioDeviceActivity
			if result.Code != tc.want || tc.want == 200 && (json.Unmarshal(result.Body.Bytes(), &response) != nil || response.Counts == nil || response.Counts.Sent != limit) {
				t.Fatalf("wanted %d got %d %s", tc.want, result.Code, result.Body.String())
			}
		})
	}
}

func TestStudioDeviceActivityCollapsed(t *testing.T) {
	from := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	at := from.Add(time.Hour)
	j := incident.Journal{Records: []incident.Record{{Kind: "tick", CheckStartedAt: at, Collapsed: &incident.Collapsed{Count: ^uint64(0), FirstAt: from, LastAt: at}}}}
	if activityInputsFit(j, nil, from, at) {
		t.Fatal("oversized collapsed count accepted")
	}
	j.Records[0].Collapsed.Count = activityCountLimit() - 1
	if !activityInputsFit(j, nil, from, at) {
		t.Fatal("boundary rejected")
	}
	if activityInputsFit(j, &state.ActivityRollup{Days: []state.ActivityRollupDay{{Day: at.Format(time.DateOnly), ChecksSentNothing: map[string]int{"idle": 1}}}}, from, at) {
		t.Fatal("combined sources")
	}
	j.Records = append(j.Records, incident.Record{Kind: "tick", CheckStartedAt: at.Add(time.Minute), Collapsed: &incident.Collapsed{Count: 3, FirstAt: at, LastAt: at.Add(time.Second)}})
	if activityInputsFit(j, nil, from, at) {
		t.Fatal("missed in-range endpoint")
	}
}

func TestStudioDeviceActivityBinding(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	cfg, err := config.Load(fx.bbOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	recordEmptyUsageJournal(t, dir)
	check := func(ctl control.File, want int) {
		t.Helper()
		if err := control.Save(dir, ctl); err != nil {
			t.Fatal(err)
		}
		r := fx.w.request("GET", studioActivityPath, "", nil)
		var body studioDeviceActivity
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &body) != nil || body.Registered != 4 || body.Counted != want || (body.Counts == nil) != (want == 0) {
			t.Fatalf("want %d readable, HTTP %d body %s", want, r.Code, r.Body.String())
		}
		if want == 1 && *body.Counts != (studioActivityCounts{}) {
			t.Fatal("recorded empty history changed")
		}
	}
	check(control.File{Paused: true}, 1)
	check(control.File{Completed: true}, 1)
	check(control.File{BBTarget: "thr_other"}, 0)
	check(control.File{PendingTransfer: &control.PendingBBTransfer{}}, 0)
	check(control.File{BBTarget: cfg.Loop.BB.Thread}, 1)
}

func TestStudioDeviceActivityPeriodBounds(t *testing.T) {
	from := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	now := from.Add(145 * time.Hour)
	journal := incident.Journal{SchemaVersion: incident.SchemaVersion, Records: []incident.Record{
		savingsTick(from.Add(-time.Second), "wake", "idle"),
		savingsTick(from, "none", "idle"),
		savingsTick(now, "wake", "idle"),
		savingsTick(now.Add(time.Second), "wake", "idle"),
		savingsWith(savingsTick(now, "wake", "idle"), func(r *incident.Record) { r.DryRun = true }),
		{Kind: "control", CheckStartedAt: from.Add(-time.Second), ControlChange: &incident.ControlChange{Operation: sessionResetByTerminal, SaveObservedAt: from}},
	}}
	var got studioActivityCounts
	if !got.include(journal, nil, from, now) || got != (studioActivityCounts{Silent: 1, Withheld: 1, Sent: 1, Resets: 1}) {
		t.Fatalf("UTC boundaries: %+v", got)
	}
}

func TestStudioDeviceActivityRechecks(t *testing.T) {
	for _, change := range []string{"transfer", "replace directory", "cancel", "final registry unavailable"} {
		t.Run(change, func(t *testing.T) {
			isolateRoutePlanEnv(t)
			fx := setupStudioClassicParityFixture(t)
			cfg, err := config.Load(fx.headlessStdCfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := cfg.Loop.StateDir
			appendTimelineRecord(t, dir, savingsTick(fx.now, "wake", "idle"))
			ops := fx.w.h.page.deliveryOps()
			load := ops.load
			calls := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := 409
			ops.load = func() (registry.File, error) {
				calls++
				if calls == 2 {
					switch change {
					case "transfer":
						if err := control.Save(dir, control.File{PendingTransfer: &control.PendingBBTransfer{}}); err != nil {
							t.Fatal(err)
						}
					case "replace directory":
						if err := os.Rename(dir, dir+"-old"); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(dir, 0700); err != nil {
							t.Fatal(err)
						}
					case "cancel":
						cancel()
						want = 503
					case "final registry unavailable":
						return registry.File{}, os.ErrPermission
					}
				}
				return load()
			}
			fx.w.h.page.prDeliveryOps = &ops
			r := fx.w.request("GET", studioActivityPath, "", func(r *http.Request) { *r = *r.WithContext(ctx) })
			if calls != 2 || r.Code != want || strings.Contains(r.Body.String(), "counts") {
				t.Fatalf("calls %d status %d body %s", calls, r.Code, r.Body.String())
			}
			if r = fx.w.request("GET", studioActivityPath, "", nil); r.Code != 200 {
				t.Fatalf("retry status %d", r.Code)
			}
		})
	}
}

func TestStudioDeviceActivityIncludesArchived(t *testing.T) {
	isolateRoutePlanEnv(t)
	fx := setupStudioClassicParityFixture(t)
	cfg, err := config.Load(fx.headlessOwnCfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := cfg.Loop.StateDir
	if err = control.Save(dir, control.File{Paused: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = control.ArchiveLoop(dir, "example", fx.now, nil); err != nil {
		t.Fatal(err)
	}
	appendTimelineRecord(t, dir, savingsTick(fx.now.Add(-96*time.Hour), "none", "idle"))
	r := fx.w.request("GET", studioActivityPath, "", nil)
	var response studioDeviceActivity
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &response) != nil || response.Counted != 1 || response.Counts == nil || response.Counts.Silent != 1 || response.Counts.Withheld != 1 {
		t.Fatalf("archived history: %d %s", r.Code, r.Body.String())
	}
}
