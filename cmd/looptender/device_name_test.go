package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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

func TestRemoteStudioNamesTheDeviceToOpen(t *testing.T) {
	nameDevice(t, "laptop")
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/" + studioScheduleAddOptions},
		{http.MethodGet, "/api/v2/approvals"},
		{http.MethodGet, "/" + studioAwayPath},
		{http.MethodPost, "/api/v2/work/prepare"},
		{http.MethodPost, "/api/v2/accounts/prepare"},
		{http.MethodPost, "/api/v2/settings"},
		{http.MethodPost, "/api/v2/schedules"},
		{http.MethodPost, "/" + studioMemoryImportsPrefix + "prepare"},
		{http.MethodPost, "/api/v2/routes"},
		{http.MethodPost, "/api/v2/approvals"},
		{http.MethodPost, "/" + studioAwayPath},
	} {
		var body any
		if c.method == http.MethodPost {
			body = map[string]string{}
		}
		rec := h.do(c.method, c.path, body, nil)
		if got := rec.Body.String(); rec.Code != http.StatusForbidden || !strings.Contains(got, "Open Studio on laptop.") || strings.Contains(got, "this device") {
			t.Errorf("%s %s = %d %s", c.method, c.path, rec.Code, got)
		}
	}
	if got := openStudioLocally(""); got != "Open Studio on the computer that runs it." {
		t.Error(got)
	}
}
