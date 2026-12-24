package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func nameDevice(t *testing.T, name string) {
	t.Helper()
	old := deviceName
	deviceName = func() string { return name }
	t.Cleanup(func() { deviceName = old })
}

func TestLoopViewsNameTheDevice(t *testing.T) {
	dir, entry := clientFixture(t)
	if err := control.Save(entry.StateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) string {
		var out, errs bytes.Buffer
		run(context.Background(), args, &out, &errs)
		return out.String()
	}
	for _, v := range []struct {
		name, text string
		args       []string
	}{
		{"status", "\ndevice:    laptop\n", []string{"status", "-c", entry.ConfigPath}},
		{"timeline", "\ndevice: laptop\n", []string{"timeline", "-c", entry.ConfigPath}},
		{"runs", "\ndevice: laptop\n", []string{"runs", "-c", entry.ConfigPath}},
		{"runs of every loop", "\ndevice: laptop\n", []string{"runs", "--all", "--directory", dir}},
		{"doctor", "\ndevice: laptop\n", []string{"doctor", "--offline", "-c", entry.ConfigPath}},
		{"client status", "\ndevice: laptop\n", []string{"client", "status", "--offline", "--directory", dir, "--id", entry.ID}},
		{"panel list", "Loops on laptop:\n", []string{"panel", "list", "--offline", "--directory", dir}},
	} {
		t.Run(v.name, func(t *testing.T) {
			nameDevice(t, "laptop")
			if out := call(v.args...); !strings.Contains("\n"+out, v.text) || strings.Contains(out, "this device") {
				t.Fatalf("want %q in:\n%s", v.text, out)
			}
			var doc struct {
				Device *string `json:"device"`
			}
			if out := call(append(v.args, "--json")...); json.Unmarshal([]byte(out), &doc) != nil || doc.Device == nil || *doc.Device != "laptop" {
				t.Fatalf("no device in the JSON:\n%s", out)
			}
			nameDevice(t, "")
			doc.Device = nil
			if out := call(append(v.args, "--json")...); json.Unmarshal([]byte(out), &doc) != nil || doc.Device != nil {
				t.Fatalf("an unknown device is not left out:\n%s", out)
			}
			if out := call(v.args...); out == "" || strings.Contains("\n"+out, "\ndevice:") || strings.Contains(out, "Loops on") {
				t.Fatalf("an unknown device is given a line:\n%s", out)
			}
		})
	}
	nameDevice(t, "laptop")
	for _, view := range []string{"timeline", "runs"} {
		for _, extra := range [][]string{nil, {"--json"}} {
			if out := call(append([]string{view, "--state-dir", entry.StateDir}, extra...)...); out == "" || strings.Contains(out, "laptop") {
				t.Fatalf("%s names this machine for records that may be a copy:\n%s", view, out)
			}
		}
	}
}

func TestDeviceNameStaysOutOfDefaultAndCloudSnapshots(t *testing.T) {
	nameDevice(t, "example-laptop")
	d, _ := dockFixtureReader(t)
	report := d.read(context.Background(), false)
	page, err := d.json(false)
	if err != nil {
		t.Fatal(err)
	}
	cloud, err := cloudSnapshotJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"page": page, "cloud": cloud} {
		if bytes.Contains(body, []byte("example-laptop")) {
			t.Errorf("the %s data names the device by default", name)
		}
	}
	docs := dockLoopNamed(t, d.read(context.Background(), true), "docs-site-refresh")
	if docs.Device.Hostname != "example-laptop" || !strings.HasPrefix(docs.Device.HostText, "example-laptop (this computer)") {
		t.Errorf("%+v", docs.Device)
	}
}

func TestNoRemoteResponseNamesTheDevice(t *testing.T) {
	const name = "example-laptop"
	nameDevice(t, name)
	check := func(h *remoteHarness, method, path string, body any, status int) string {
		t.Helper()
		rec := h.do(method, path, body, nil)
		if status != 0 && rec.Code != status {
			t.Errorf("%s %s = %d, want %d: %s", method, path, rec.Code, status, rec.Body)
		}
		for k, v := range rec.Header() {
			if strings.Contains(strings.Join(v, " "), name) {
				t.Errorf("%s %s names the device in the %s header", method, path, k)
			}
		}
		if strings.Contains(rec.Body.String(), name) {
			t.Errorf("%s %s names the device: %s", method, path, clip(rec.Body.String(), 400))
		}
		return rec.Body.String()
	}
	h := newRemoteHarness(t)
	reader, root := dockFixtureReader(t)
	reader.ctx = t.Context()
	cfg, err := config.Load(filepath.Join(root, "loops", "docs-site-refresh", "keepgoing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claim.Update(claim.Dir(cfg.Loop.StateDir), claim.KindSession, func(*claim.Record, bool) (claim.Change, error) {
		return claim.Change{Next: &claim.Record{Loop: cfg.Loop.Name, Since: dockNow, At: dockNow, Until: dockNow.Add(time.Hour), By: claim.By{Kind: claim.ByPerson, Device: claimDevice()}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if h.rs, err = newRemoteServer(t.Context(), h.svc, h.tr, reader.directory, reader, dockDefaultRefresh, time.Now); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/pair", "/sign-in", "/studio/", "/api/v2/settings"} {
		check(h, http.MethodGet, path, nil, 0)
	}
	h.pairAndSignIn()

	for _, path := range []string{studioScheduleAddOptions, "api/v2/approvals", "api/v2/approvals/example", studioAwayPath, studioAwayPrefix + "example"} {
		if got := check(h, http.MethodGet, "/"+path, nil, http.StatusForbidden); !strings.Contains(got, openStudioLocally) {
			t.Errorf("GET %s does not say where to go: %s", path, got)
		}
	}
	for _, path := range []string{
		"api/v2/work/prepare", "api/work/prepare", studioWorkNewOptionsPath, "api/v2/accounts/prepare", "api/v2/settings", "api/v2/settings/prepare",
		"api/v2/schedules", "api/v2/schedules/prepare", studioMemoryImportsPrefix + "prepare", "api/v2/routes", "api/v2/routes/prepare",
		"api/v2/approvals", "api/v2/approvals/prepare", studioAwayPath, studioAwayPrefix + "prepare",
	} {
		if got := check(h, http.MethodPost, "/"+path, map[string]string{}, http.StatusForbidden); !strings.Contains(got, openStudioLocally) {
			t.Errorf("POST %s does not say where to go: %s", path, got)
		}
	}
	for _, path := range []string{studioWorkNewOptionsPath, studioCoordinatorOptions, studioCoordinatorNames, "api/v2/unknown"} {
		check(h, http.MethodGet, "/"+path+"?identifiers=1", nil, 0)
	}
	check(h, http.MethodPost, "/api/v2/unknown", map[string]string{}, http.StatusNotFound)

	local, err := h.rs.studio.snapshotFor(t.Context(), true)
	if err != nil || !bytes.Contains(local, []byte(`"device":"`+name+`"`)) {
		t.Fatalf("the local snapshot with identifiers does not name the device, so this test shows nothing: %v", err)
	}
	for _, path := range []string{"/api/v2/", "/api/v2/snapshot", "/api/v2/settings", "/api/v2/schedules", "/api/v2/routes", "/devices", "/studio/", "/studio/work", "/studio/accounts", "/studio/routes", "/studio/memory", "/studio/skills", "/studio/schedules", "/studio/settings", "/studio/board", "/studio/loops"} {
		check(h, http.MethodGet, path+"?identifiers=1", nil, http.StatusOK)
	}
	check(h, http.MethodGet, "/api/v2/routes/preview?identifiers=1", nil, 0)
	var snap struct {
		Loops []struct{ Key string }
	}
	body, err := h.rs.studio.snapshot(t.Context())
	if err != nil || json.Unmarshal(body, &snap) != nil || len(snap.Loops) == 0 || bytes.Contains(body, []byte(name)) {
		t.Fatalf("remote snapshot: %v %d loops: %s", err, len(snap.Loops), clip(string(body), 400))
	}
	for _, l := range snap.Loops {
		check(h, http.MethodGet, "/loops/"+l.Key, nil, http.StatusOK)
		for _, api := range []string{"/api/loops/", "/api/v2/loops/"} {
			check(h, http.MethodPost, api+l.Key+"/prepare", map[string]string{"action": "pause"}, http.StatusOK)
		}
	}
	check(h, http.MethodPost, "/api/v2/loops/"+panelGroupKey+"/prepare", map[string]string{"action": "pause"}, http.StatusOK)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events, err := remoteStudioBackend{api: h.rs.studio}.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first := <-events; len(first) == 0 || bytes.Contains(first, []byte(name)) {
		t.Errorf("the event stream is empty or names the device: %s", clip(string(first), 400))
	}

	w, key, lane, _, _ := setupRemoteWorkHarness(t)
	base := "/api/v2/work/" + key + "/lanes/" + lane
	for _, path := range []string{base, base + "/events"} {
		check(w, http.MethodGet, path+"?identifiers=1", nil, http.StatusOK)
	}
	for _, leaf := range []string{"/report", "/diff"} {
		check(w, http.MethodGet, base+leaf+"?identifiers=1", nil, 0)
	}
	for _, leaf := range []string{"/prepare", "/confirm", "/checkpoint/prepare", "/checkpoint/confirm"} {
		check(w, http.MethodPost, base+leaf, map[string]string{}, 0)
	}
}
