package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	mu       sync.Mutex
	paths    []string
	bodies   []string
	answer   string
}

func (r *cloudRig) calls(path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.paths {
		if p == path {
			n++
		}
	}
	return n
}

func newCloudRig(t *testing.T) *cloudRig {
	t.Helper()
	r := &cloudRig{dir: filepath.Join(t.TempDir(), "cloud"), hits: &atomic.Int64{}, asked: &atomic.Int64{}, env: map[string]string{}}
	r.presence = cloudFakePresence{available: true, ok: true, asked: r.asked}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		r.mu.Lock()
		body, _ := io.ReadAll(req.Body)
		r.paths = append(r.paths, req.URL.Path)
		r.bodies = append(r.bodies, string(body))
		answer := r.answer
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if answer == "" {
			answer = `{"accepted":true}`
		}
		_, _ = io.WriteString(w, answer)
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
	if err := (cloud.Dir{Path: r.dir}).SaveSealed(cloud.Settings{Enabled: enabled, BaseURL: r.url, Masking: m, DeviceID: "0b5c7e1a-4f2d-4c3b-9a8e-1f2e3d4c5b6a", Login: "fictional-owner"}, loop); err != nil {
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
		if code, out, errs := r.run(t, cmd); code != exitOK || !strings.HasPrefix(out, "Sending is off, so nothing was sent.") {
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
		if code, _, errs := r.run(t, "connect", "--url", r.url, "--github", "fictional-owner"); code != exitFailed || !strings.Contains(errs, marker) {
			t.Fatalf("%s connect: %d %q", marker, code, errs)
		}
		r.connected(t, false, cloud.MaskOrdinal)
		if code, _, _ := r.run(t, "on"); code != exitFailed || r.settings(t).Enabled {
			t.Fatalf("%s on", marker)
		}
		if code, _, _ := r.run(t, "masking", "names"); code != exitFailed || r.settings(t).Masking != cloud.MaskOrdinal {
			t.Fatalf("%s masking names", marker)
		}
		if code, _, _ := r.run(t, "masking", "names"); code != exitFailed {
			t.Fatalf("%s masking names again", marker)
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
	if code, _, errs := r.run(t, "on"); code != exitFailed || r.settings(t).Enabled || r.asked.Load() != 1 || !strings.Contains(errs, "you cancelled the Touch ID or password window") {
		t.Fatalf("a declined check must leave sending off and say it was cancelled: %q", errs)
	}
	r.presence = cloudFakePresence{available: true, ok: true, asked: r.asked}
	code, out, _ := r.run(t, "on")
	if code != exitOK || !r.settings(t).Enabled || !strings.Contains(out, "The next push would send (masking: masked") || strings.Contains(out, `"schemaVersion"`) {
		t.Fatalf("control: a confirmed check turns sending on and shows a summary, not the JSON: %q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[len(lines)-2], "Confirm with Touch ID or your password in the window that opens now, within 2 minutes.") {
		t.Fatalf("the request to confirm is the last line before the result: %q", out)
	}
	if code, _, _ := r.run(t, "off"); code != exitOK {
		t.Fatal("off")
	}
	if code, out, _ := r.run(t, "on", "--show-payload"); code != exitOK || !strings.Contains(out, `"schemaVersion":1`) {
		t.Fatalf("--show-payload prints the full JSON as well: %q", out)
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
	if r.calls("/v1/device/disconnect") != 1 || r.calls("/v1/device/off") != 2 || r.hits.Load() != 3 {
		t.Fatalf("each off tells the service once and disconnect once: %v", r.paths)
	}
}

func TestCloudConnectRefusesWithoutPresenceBeforeAnyRequest(t *testing.T) {
	r := newCloudRig(t)
	r.presence = cloudFakePresence{available: false, asked: r.asked}
	if code, _, errs := r.run(t, "connect", "--url", r.url, "--github", "fictional-owner"); code != exitFailed || !strings.Contains(errs, "nothing was changed") {
		t.Fatalf("%d %q", code, errs)
	}
	if r.hits.Load() != 0 {
		t.Fatal("no request may leave before the check is known to be available")
	}
	if code, _, _ := r.run(t, "connect", "--url", r.url); code != exitUsage {
		t.Fatal("connect names the GitHub account it expects")
	}
	if code, _, _ := r.run(t, "connect", "--url", "http://service.example.com", "--github", "fictional-owner"); code != exitUsage {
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

func TestCloudPushAndRunRefuseAgents(t *testing.T) {
	for _, marker := range completionMarkers {
		r := newCloudRig(t)
		r.connected(t, true, cloud.MaskOrdinal)
		r.env[marker] = "fictional-value"
		for _, cmd := range []string{"push", "run"} {
			if code, _, errs := r.run(t, cmd); code != exitFailed || !strings.Contains(errs, marker) {
				t.Fatalf("%s %s: %d %q", marker, cmd, code, errs)
			}
		}
		if r.hits.Load() != 0 {
			t.Fatalf("%s: %d requests", marker, r.hits.Load())
		}
		delete(r.env, marker)
		if code, out, _ := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") || r.hits.Load() != 1 {
			t.Fatalf("control: a person's push sends: %d %q", code, out)
		}
	}
}

func TestCloudSendingMoreAlwaysAsksAndSendingLessNever(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		r := newCloudRig(t)
		r.connected(t, enabled, cloud.MaskCounts)
		r.presence = cloudFakePresence{available: true, ok: false, asked: r.asked}
		for _, level := range []string{"masked", "names"} {
			before := r.asked.Load()
			if code, _, _ := r.run(t, "masking", level); code != exitFailed || r.settings(t).Masking != cloud.MaskCounts || r.asked.Load() != before+1 {
				t.Fatalf("enabled=%v %s: a declined check leaves the masking: asked %d", enabled, level, r.asked.Load()-before)
			}
		}
		r.presence = cloudFakePresence{available: true, ok: true, asked: r.asked}
		before := r.asked.Load()
		if code, out, _ := r.run(t, "masking", "names"); code != exitOK || r.settings(t).Masking != cloud.MaskNames || r.asked.Load() != before+1 || !strings.Contains(out, "The next push would send (masking: names") || strings.Contains(out, `"schemaVersion"`) {
			t.Fatalf("enabled=%v: masking names asks for Touch ID over a preview: %q", enabled, out)
		}
		before = r.asked.Load()
		if code, _, _ := r.run(t, "masking", "counts"); code != exitOK || r.asked.Load() != before {
			t.Fatalf("enabled=%v: narrowing never asks", enabled)
		}
		if s := r.settings(t); s.Enabled != enabled {
			t.Fatalf("masking never changes whether sending is on: %+v", s)
		}
	}
}

func TestCloudEditedSettingsTurnSendingOffInsteadOfSending(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, false, cloud.MaskOrdinal)
	p := filepath.Join(r.dir, "cloud.json")
	b, _ := os.ReadFile(p)
	edited := strings.Replace(strings.Replace(string(b), `"enabled": false`, `"enabled": true`, 1), `"masking": "masked"`, `"masking": "names"`, 1)
	if edited == string(b) {
		t.Fatal("the edit must change the file")
	}
	if err := os.WriteFile(p, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := r.run(t, "status"); !strings.Contains(out, "changed outside") {
		t.Fatalf("status names the change: %q", out)
	}
	if code, _, errs := r.run(t, "push"); code != exitFailed || !strings.Contains(errs, "changed outside") {
		t.Fatalf("%d %q", code, errs)
	}
	if r.hits.Load() != 0 || r.settings(t).Enabled || r.asked.Load() != 0 {
		t.Fatalf("nothing sent and sending off: hits %d %+v", r.hits.Load(), r.settings(t))
	}
	if code, _, _ := r.run(t, "on", "--url", r.url); code != exitOK || !r.settings(t).Enabled || r.asked.Load() != 1 {
		t.Fatal("control: a person turns it back on with the check")
	}
	if code, out, _ := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") {
		t.Fatalf("control: after the person's step it sends: %q", out)
	}
}

func TestCloudDisconnectPointsToTheWebForDeletion(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, true, cloud.MaskOrdinal)
	if code, out, _ := r.run(t, "disconnect"); code != exitOK || !strings.Contains(out, r.url+"/account/delete") {
		t.Fatalf("%d %q", code, out)
	}
	if code, _, _ := r.run(t, "delete-account", "--yes"); code != exitUsage {
		t.Fatal("there is no device-side account deletion")
	}
}

func (r *cloudRig) edit(t *testing.T, change func(map[string]any)) {
	t.Helper()
	p := filepath.Join(r.dir, "cloud.json")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	out, _ := json.Marshal(m)
	if err := os.WriteFile(p, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *cloudRig) sealed(t *testing.T) bool {
	t.Helper()
	secrets, err := (cloud.FileStore{Path: filepath.Join(r.dir, "device-secret")}).Load()
	if err != nil {
		t.Fatal(err)
	}
	return r.settings(t).SealedBy(secrets.LoopSecret)
}

func TestCloudEditedSettingsAreNeverSealedAgainByMaskingOrOff(t *testing.T) {
	for _, marker := range completionMarkers {
		r := newCloudRig(t)
		r.connected(t, false, cloud.MaskCounts)
		r.edit(t, func(m map[string]any) { m["enabled"] = true; m["masking"] = "names" })
		r.env[marker] = "fictional-value"
		if code, _, errs := r.run(t, "masking", "names"); code != exitFailed || !strings.Contains(errs, marker) {
			t.Fatalf("%s: masking names over an edited file must be refused: %d %q", marker, code, errs)
		}
		delete(r.env, marker)
		if code, _, _ := r.run(t, "push"); code != exitFailed || r.hits.Load() != 0 || r.asked.Load() != 0 {
			t.Fatalf("%s: the reviewer's sequence sent %d pushes", marker, r.hits.Load())
		}
		if _, err := os.Stat(filepath.Join(r.dir, "last-payload.json")); !os.IsNotExist(err) {
			t.Fatalf("%s: nothing was sent, so there is no last payload: %v", marker, err)
		}
	}

	for _, level := range []string{"masked", "counts"} {
		r := newCloudRig(t)
		r.connected(t, false, cloud.MaskCounts)
		r.edit(t, func(m map[string]any) { m["enabled"] = true; m["masking"] = "masked" })
		r.env["BB_THREAD_ID"] = "fictional-value"
		code, _, _ := r.run(t, "masking", level)
		s := r.settings(t)
		if level == "masked" && (code != exitFailed || r.asked.Load() != 0) {
			t.Fatalf("masking masked over an edited file widens from counts and is refused: %d", code)
		}
		if level == "counts" && (code != exitOK || s.Enabled || s.Seal != "" || r.sealed(t)) {
			t.Fatalf("masking counts over an edited file writes it off and unsealed: %d %+v", code, s)
		}
		delete(r.env, "BB_THREAD_ID")
		if _, _, _ = r.run(t, "push"); r.hits.Load() != 0 || r.settings(t).Enabled {
			t.Fatalf("masking %s: an edited file sent %d pushes", level, r.hits.Load())
		}
	}

	r := newCloudRig(t)
	r.connected(t, true, cloud.MaskCounts)
	r.edit(t, func(m map[string]any) { m["baseURL"] = "https://other.example.com"; m["masking"] = "names" })
	r.env["BB_THREAD_ID"] = "fictional-value"
	if code, out, _ := r.run(t, "off"); code != exitOK || !strings.Contains(out, "changed outside") {
		t.Fatalf("off always works and names the change: %d %q", code, out)
	}
	if s := r.settings(t); s.Enabled || s.Masking != cloud.MaskCounts || s.Seal != "" || r.sealed(t) {
		t.Fatalf("off over an edited file must not seal it again: %+v", s)
	}
	delete(r.env, "BB_THREAD_ID")
	if code, _, _ := r.run(t, "on", "--url", r.url); code != exitOK || r.asked.Load() != 1 || !r.sealed(t) {
		t.Fatalf("control: only a person's on seals the file again, with the check")
	}

	r = newCloudRig(t)
	r.connected(t, true, cloud.MaskNames)
	r.env["BB_THREAD_ID"] = "fictional-value"
	if code, _, _ := r.run(t, "masking", "masked"); code != exitOK || !r.sealed(t) || !r.settings(t).Enabled {
		t.Fatalf("control: narrowing a sealed file keeps it sealed and on: %+v", r.settings(t))
	}
	if code, _, _ := r.run(t, "off"); code != exitOK || !r.sealed(t) || r.settings(t).Enabled {
		t.Fatalf("control: off on a sealed file seals it off: %+v", r.settings(t))
	}
}

func TestCloudOnDoesNotTrustAnEditedEnabledFlag(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, false, cloud.MaskCounts)
	r.edit(t, func(m map[string]any) { m["enabled"] = true })
	if code, out, _ := r.run(t, "on", "--url", r.url); code != exitOK || strings.Contains(out, "already on") || r.asked.Load() != 1 || !r.sealed(t) {
		t.Fatalf("on over an edited enabled flag asks and seals: %d %q asked %d", code, out, r.asked.Load())
	}
	if code, out, _ := r.run(t, "on"); code != exitOK || !strings.Contains(out, "already on") || r.asked.Load() != 1 {
		t.Fatalf("control: a sealed enabled file is already on: %q", out)
	}
}

func TestCloudOnAfterAnEditStartsFromCountsAndTheTypedAddress(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, false, cloud.MaskCounts)
	r.edit(t, func(m map[string]any) { m["masking"] = "names"; m["baseURL"] = "https://other.example.com" })
	if code, _, errs := r.run(t, "on"); code != exitUsage || r.asked.Load() != 0 || !strings.Contains(errs, "--url") {
		t.Fatalf("on over an edited file needs the address typed again: %d %q", code, errs)
	}
	if code, _, _ := r.run(t, "on", "--url", r.url); code != exitOK || r.asked.Load() != 1 {
		t.Fatalf("on with the typed address asks once: %d", code)
	}
	s := r.settings(t)
	if !s.Enabled || s.Masking != cloud.MaskCounts || s.BaseURL != r.url || !r.sealed(t) {
		t.Fatalf("on after an edit starts from counts and the typed address, never the edited ones: %+v", s)
	}
	if code, out, _ := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") || r.hits.Load() != 1 {
		t.Fatalf("the push goes to the typed address: %q", out)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "last-payload.json"))
	if err != nil || strings.Contains(string(b), "Fictional loop") {
		t.Fatalf("the payload is at counts: %v %s", err, b)
	}

	r = newCloudRig(t)
	r.connected(t, false, cloud.MaskNames)
	if code, _, _ := r.run(t, "on", "--url", "https://other.example.com"); code != exitUsage || r.asked.Load() != 0 {
		t.Fatalf("on cannot move a sealed device to another address: %d", code)
	}
	if code, _, _ := r.run(t, "on"); code != exitOK || r.asked.Load() != 1 || r.settings(t).Masking != cloud.MaskNames {
		t.Fatalf("control: on over a sealed file keeps its masking and needs no address: %+v", r.settings(t))
	}
}

func TestCloudOnAfterAnEditRefusesAnUnsafeTypedAddress(t *testing.T) {
	for _, typed := range []string{"http://other.example.com", "https://user@other.example.com", "ftp://other.example.com", "not a url"} {
		r := newCloudRig(t)
		r.connected(t, false, cloud.MaskCounts)
		r.edit(t, func(m map[string]any) { m["baseURL"] = "https://other.example.com" })
		if code, _, _ := r.run(t, "on", "--url", typed); code != exitUsage || r.asked.Load() != 0 || r.settings(t).Enabled {
			t.Fatalf("%q: on must refuse an address that is not plain https before asking: %d", typed, code)
		}
	}
	r := newCloudRig(t)
	r.connected(t, false, cloud.MaskCounts)
	r.edit(t, func(m map[string]any) { m["masking"] = "names" })
	if code, _, _ := r.run(t, "on", "--url", r.url); code != exitOK || r.asked.Load() != 1 {
		t.Fatalf("control: a loopback http address for a local service is accepted: %d", code)
	}
}

func TestCloudPresenceErrorsSayWhatHappened(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{presenceDeclined{outcome: "cancelled"}, "you cancelled the Touch ID or password window"},
		{presenceDeclined{outcome: "unavailable"}, "not available on this Mac right now"},
		{presenceDeclined{outcome: "failed"}, "did not succeed"},
		{context.DeadlineExceeded, "was not answered within 2 minutes"},
		{errPresenceExpired, "was not answered within 2 minutes"},
	}
	for _, c := range cases {
		if got := cloudPresenceError(c.err); got == nil || !strings.Contains(got.Error(), c.want) || !strings.Contains(got.Error(), "nothing was changed") {
			t.Errorf("%v: got %v, want %q", c.err, got, c.want)
		}
	}
	if !errors.Is(presenceDeclined{outcome: "cancelled"}, errPresenceDeclined) {
		t.Error("a declined outcome is still errPresenceDeclined for other callers")
	}
	if cloudPresenceError(nil) != nil {
		t.Error("a confirmed check is not an error")
	}
	other := errors.New("could not reach the service: fictional")
	if cloudPresenceError(other) != other {
		t.Error("an error from elsewhere passes through unchanged")
	}
}

func TestCloudPushResultsAreSentences(t *testing.T) {
	cases := []struct {
		out  cloud.Outcome
		want string
	}{
		{cloud.Outcome{Due: cloud.DueOff, Result: "off"}, "Sending is off, so nothing was sent."},
		{cloud.Outcome{Due: cloud.DueChanged, Result: "accepted"}, "Sent this device's loop state; the service accepted it."},
		{cloud.Outcome{Due: cloud.DueHeartbeat, Result: "accepted"}, "Sent the hourly heartbeat; the service accepted it."},
		{cloud.Outcome{Due: cloud.DueUnchanged, Result: "accepted"}, "Nothing sent: nothing changed since the last push"},
		{cloud.Outcome{Due: cloud.DueTooSoon, Result: "accepted"}, "Nothing sent: the last attempt was under 5 minutes ago."},
		{cloud.Outcome{Due: cloud.DueChanged, Result: "revoked", Note: "The service no longer accepts this device."}, "Not sent: The service no longer accepts this device."},
		{cloud.Outcome{Due: cloud.DueChanged, Result: "failed", Note: "could not reach the service", RetryAt: time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)}, "Not sent: could not reach the service Next try after"},
	}
	for _, c := range cases {
		got := cloudOutcomeSentence(c.out)
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%+v: got %q, want it to start %q", c.out, got, c.want)
		}
		for _, code := range []string{"changed:", "off:", "heartbeat:", "too_soon", "unchanged:"} {
			if strings.Contains(got, code) {
				t.Errorf("%+v: %q still carries the code %q", c.out, got, code)
			}
		}
	}
}

func TestCloudOffTurnsOffFirstAndTellsTheServiceOnce(t *testing.T) {
	r := newCloudRig(t)
	r.connected(t, true, cloud.MaskOrdinal)
	r.mu.Lock()
	r.answer = `{"accepted":false}`
	r.mu.Unlock()
	code, out, _ := r.run(t, "off")
	if code != exitOK || r.settings(t).Enabled || r.calls("/v1/device/off") != 1 {
		t.Fatalf("off succeeds and is off even when the service refuses the note: %d %q %v", code, out, r.paths)
	}
	if !strings.Contains(out, "could not be told") || !strings.Contains(out, "run `looptender cloud off` again") {
		t.Fatalf("a note that did not land says so: %q", out)
	}
	r.mu.Lock()
	r.answer = ""
	r.mu.Unlock()
	if code, out, _ := r.run(t, "off"); code != exitOK || !strings.Contains(out, "the online Studio was told") || r.calls("/v1/device/off") != 2 {
		t.Fatalf("control: running off again tells the service: %q", out)
	}
}

func TestCloudOffSentences(t *testing.T) {
	cases := []struct {
		told cloud.OffTold
		err  error
		want string
	}{
		{cloud.OffAccepted, nil, "the online Studio was told"},
		{cloud.OffRevoked, nil, "secrets were deleted here"},
		{cloud.OffUnreachable, errors.New("could not reach the service: fictional"), "could not be told (could not reach the service: fictional)"},
		{cloud.OffNotConnected, nil, "Sending is off. Nothing more leaves this device."},
		{cloud.OffUnsealed, nil, "so the online Studio was not told and shows the last state it received"},
		{cloud.OffNotSent, errors.New("reading cloud-status.json: fictional"), "could not be told (reading cloud-status.json: fictional)"},
	}
	for _, c := range cases {
		if got := cloudOffSentence(c.told, c.err); !strings.Contains(got, c.want) || !strings.HasPrefix(got, "Sending is off.") {
			t.Errorf("%s: %q", c.told, got)
		}
	}
}
