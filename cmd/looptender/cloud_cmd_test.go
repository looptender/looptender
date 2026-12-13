package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/cloud"
)

type cloudFakePresence struct {
	available, ok bool
	asked         *atomic.Int64
}

func (f cloudFakePresence) Available() error {
	if f.available {
		return nil
	}
	return errNoPresence
}

func (f cloudFakePresence) Ask(_ context.Context, req presenceRequest) (presenceReply, error) {
	f.asked.Add(1)
	outcome := "cancelled"
	if f.ok {
		outcome = presenceConfirmed
	}
	return signedPresenceReply(req, req.Digest, outcome), nil
}

type cloudRig struct {
	dir      string
	hits     *atomic.Int64
	asked    *atomic.Int64
	url      string
	env      map[string]string
	presence cloudFakePresence
}

func newCloudRig(t *testing.T) *cloudRig {
	t.Helper()
	r := &cloudRig{dir: filepath.Join(t.TempDir(), "cloud"), hits: &atomic.Int64{}, asked: &atomic.Int64{}, env: map[string]string{}}
	r.presence = cloudFakePresence{available: true, ok: true, asked: r.asked}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		_, _ = io.Copy(io.Discard, req.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"accepted":true}`)
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	oldDir, oldSecrets, oldPresence, oldSnap, oldEnv := cloudDirFor, cloudSecretsFor, cloudPresence, cloudSnapshotOf, cloudLookupEnv
	cloudDirFor = func() (string, error) { return r.dir, nil }
	cloudSecretsFor = func(dir string) cloud.SecretStore { return cloud.FileStore{Path: filepath.Join(dir, "device-secret")} }
	cloudPresence = func() presenceChecker { return r.presence }
	cloudSnapshotOf = func(context.Context) ([]byte, error) {
		return []byte(`{"readAt":"2026-12-13T10:00:00Z","complete":true,"summary":{"loops":1},"loops":[{"key":"k1","name":"Fictional loop","state":"supervising","supervisor":"answering","lanes":{"items":[]}}]}`), nil
	}
	cloudLookupEnv = func(k string) (string, bool) { v, ok := r.env[k]; return v, ok }
	t.Cleanup(func() {
		cloudDirFor, cloudSecretsFor, cloudPresence, cloudSnapshotOf, cloudLookupEnv = oldDir, oldSecrets, oldPresence, oldSnap, oldEnv
	})
	return r
}

func (r *cloudRig) run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	code := cloudCommand(env{ctx: ctx, stdout: &out, stderr: &errb}, args)
	return code, out.String(), errb.String()
}

func (r *cloudRig) connected(t *testing.T, enabled bool, m cloud.Masking) {
	t.Helper()
	key, loop, err := cloud.NewDeviceKeys()
	if err != nil {
		t.Fatal(err)
	}
	if err := (cloud.FileStore{Path: filepath.Join(r.dir, "device-secret")}).Save(cloud.DeviceSecrets{Token: strings.Repeat("t", 43), SigningKey: key, LoopSecret: loop}); err != nil {
		t.Fatal(err)
	}
	if err := (cloud.Dir{Path: r.dir}).SaveSettings(cloud.Settings{Enabled: enabled, BaseURL: r.url, Masking: m, DeviceID: "0b5c7e1a-4f2d-4c3b-9a8e-1f2e3d4c5b6a"}); err != nil {
		t.Fatal(err)
	}
}

func (r *cloudRig) settings(t *testing.T) cloud.Settings {
	t.Helper()
	s, err := (cloud.Dir{Path: r.dir}).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCloudIsOffByDefaultAndSendsNothing(t *testing.T) {
	r := newCloudRig(t)
	if code, out, _ := r.run(t, "status"); code != exitOK || !strings.Contains(out, "sending: off") {
		t.Fatalf("%d %q", code, out)
	}
	for _, cmd := range []string{"push", "run"} {
		if code, out, errs := r.run(t, cmd); code != exitOK || !strings.HasPrefix(out, "off:") {
			t.Fatalf("%s: %d %q %q", cmd, code, out, errs)
		}
	}
	if code, _, _ := r.run(t, "preview"); code != exitOK {
		t.Fatal("preview")
	}
	if r.hits.Load() != 0 {
		t.Fatalf("%d requests left the machine while off", r.hits.Load())
	}
	if _, err := os.Stat(filepath.Join(r.dir, "cloud.json")); !os.IsNotExist(err) {
		t.Fatal("reading status or previewing must not create settings")
	}
	r.connected(t, true, cloud.MaskOrdinal)
	if code, out, _ := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") || r.hits.Load() != 1 {
		t.Fatalf("control: a connected device pushes: %d %q %d", code, out, r.hits.Load())
	}
}

func TestCloudPersonStepsRefuseAgents(t *testing.T) {
	for _, marker := range completionMarkers {
		r := newCloudRig(t)
		r.env[marker] = "fictional-value"
		if code, _, errs := r.run(t, "connect", "--url", r.url); code != exitFailed || !strings.Contains(errs, marker) {
			t.Fatalf("%s connect: %d %q", marker, code, errs)
		}
		r.connected(t, false, cloud.MaskOrdinal)
		if code, _, _ := r.run(t, "on"); code != exitFailed || r.settings(t).Enabled {
			t.Fatalf("%s on", marker)
		}
		if code, _, _ := r.run(t, "masking", "names"); code != exitFailed || r.settings(t).Masking != cloud.MaskOrdinal {
			t.Fatalf("%s masking names", marker)
		}
		if code, _, _ := r.run(t, "delete-account", "--yes"); code != exitFailed {
			t.Fatalf("%s delete-account", marker)
		}
		if r.hits.Load() != 0 || r.asked.Load() != 0 {
			t.Fatalf("%s: %d requests, %d presence prompts", marker, r.hits.Load(), r.asked.Load())
		}
		if code, _, _ := r.run(t, "masking", "counts"); code != exitOK || r.settings(t).Masking != cloud.MaskCounts {
			t.Fatalf("%s: narrowing the masking is never refused", marker)
		}
	}
}

func TestCloudTurningOnNeedsPresenceAndOffNeverAsks(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, false, cloud.MaskOrdinal)
	r.presence = cloudFakePresence{available: false, asked: r.asked}
	if code, _, errs := r.run(t, "on"); code != exitFailed || r.settings(t).Enabled || !strings.Contains(errs, "Touch ID") {
		t.Fatalf("no helper: %d %q", code, errs)
	}
	r.presence = cloudFakePresence{available: true, ok: false, asked: r.asked}
	if code, _, _ := r.run(t, "on"); code != exitFailed || r.settings(t).Enabled || r.asked.Load() != 1 {
		t.Fatal("a declined check must leave sending off")
	}
	r.presence = cloudFakePresence{available: true, ok: true, asked: r.asked}
	if code, out, _ := r.run(t, "on"); code != exitOK || !r.settings(t).Enabled || !strings.Contains(out, `"schemaVersion":1`) {
		t.Fatalf("control: a confirmed check turns sending on and shows the payload first: %q", out)
	}
	r.env["BB_THREAD_ID"] = "thr_fictional0001"
	r.presence = cloudFakePresence{available: false, asked: r.asked}
	before := r.asked.Load()
	if code, _, _ := r.run(t, "off"); code != exitOK || r.settings(t).Enabled || r.asked.Load() != before {
		t.Fatal("off must work from anywhere and never ask")
	}
	if code, _, _ := r.run(t, "disconnect"); code != exitOK || r.asked.Load() != before {
		t.Fatal("disconnect must never ask")
	}
	if _, err := (cloud.FileStore{Path: filepath.Join(r.dir, "device-secret")}).Load(); err == nil {
		t.Fatal("disconnect must delete the local secrets")
	}
	if r.hits.Load() != 1 {
		t.Fatalf("disconnect tells the service once: %d", r.hits.Load())
	}
}

func TestCloudConnectRefusesWithoutPresenceBeforeAnyRequest(t *testing.T) {
	r := newCloudRig(t)
	r.presence = cloudFakePresence{available: false, asked: r.asked}
	if code, _, errs := r.run(t, "connect", "--url", r.url); code != exitFailed || !strings.Contains(errs, "nothing was changed") {
		t.Fatalf("%d %q", code, errs)
	}
	if r.hits.Load() != 0 {
		t.Fatal("no request may leave before the check is known to be available")
	}
	if code, _, _ := r.run(t, "connect", "--url", "http://service.example.com"); code != exitUsage {
		t.Fatal("plain http to another machine must be refused")
	}
}

func TestCloudStatusJSONCarriesNoSecret(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, true, cloud.MaskOrdinal)
	_, out, _ := r.run(t, "status", "--json")
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil || strings.Contains(out, strings.Repeat("t", 43)) {
		t.Fatalf("%v %q", err, out)
	}
}
