package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "tok_fictional_device_token_0123456789abcdef"

func fixtureSnapshot(context.Context) ([]byte, error) {
	return os.ReadFile("testdata/full-snapshot.json")
}

type rig struct {
	dir     Dir
	secrets FileStore
	loops   string
	now     time.Time
	keys    DeviceSecrets
}

func newRig(t *testing.T, base string, enabled bool) *rig {
	t.Helper()
	root := t.TempDir()
	r := &rig{dir: Dir{Path: filepath.Join(root, "cloud")}, secrets: FileStore{Path: filepath.Join(root, "cloud", "device-secret")}, loops: filepath.Join(root, "loops"), now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	key, loop, err := NewDeviceKeys()
	if err != nil {
		t.Fatal(err)
	}
	r.keys = DeviceSecrets{Token: testToken[:43], SigningKey: key, LoopSecret: loop}
	if err := r.secrets.Save(r.keys); err != nil {
		t.Fatal(err)
	}
	s := Settings{Enabled: enabled, BaseURL: base, Masking: MaskOrdinal, DeviceID: testDeviceID, DeviceName: "Fictional Laptop"}
	if err := r.dir.SaveSealed(s, loop); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"alpha/state.json":            `{"version":11,"target":"thr_fictional0001"}`,
		"alpha/control.json":          `{"enabled":true,"holds":[]}`,
		"alpha/looptender.yaml":       "agent: bb\n",
		"routes.yaml":                 "routes: []\n",
		"cortex/alpha/memory/rule.md": "a fictional rule\n",
	} {
		p := filepath.Join(r.loops, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *rig) sender(base string) Sender {
	return Sender{Dir: r.dir, Secrets: r.secrets, Snapshot: fixtureSnapshot, Now: func() time.Time { return r.now }, OS: "darwin", Build: "v0.6.0-dev",
		HTTP: func() ClientDoer { return Client{BaseURL: base, HTTP: NewHTTPClient()} }}
}

func treeDigest(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := p + " " + info.Mode().String()
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h := sha256.Sum256(b)
			line += " " + hex.EncodeToString(h[:])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	h := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(h[:])
}

func settingsBytes(t *testing.T, d Dir) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(d.Path, settingsFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTreeDigestNoticesAChange(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1", true)
	before := treeDigest(t, r.loops)
	if err := os.WriteFile(filepath.Join(r.loops, "alpha", "control.json"), []byte(`{"enabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if treeDigest(t, r.loops) == before {
		t.Fatal("control: the digest must notice a changed loop file")
	}
}

func hostile(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var elsewhere atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/push", respond)
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accepted":true}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &elsewhere
}

func jsonReply(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func TestHostileServiceCannotChangeAnythingButThePushStatus(t *testing.T) {
	instructions := `{"accepted":true,"enable":true,"enabled":true,"masking":"names","fields":["transcript","prompt"],"baseURL":"https://evil.example.com","pushEvery":1,"command":"stop","loops":[{"loopRef":"x","pause":true}],"hold":"clear","route":"thr_fictional0009","cortex":{"write":"rule.md"},"download":"https://evil.example.com/looptender","config":{"enabled":true}}`
	cases := []struct {
		name    string
		respond func(http.ResponseWriter, *http.Request)
		result  string
		retry   time.Duration
		ignored bool
	}{
		{name: "instructions beside an acceptance", respond: jsonReply(200, instructions), result: "accepted", ignored: true},
		{name: "redirect", respond: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		}, result: "failed", retry: MinRetry},
		{name: "oversize body", respond: jsonReply(200, `{"accepted":true,"pad":"`+strings.Repeat("x", MaxResponseBytes)+`"}`), result: "failed", retry: MinRetry},
		{name: "oversize declared length", respond: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(MaxResponseBytes+10))
			io.WriteString(w, `{"accepted":true}`+strings.Repeat(" ", MaxResponseBytes-7))
		}, result: "failed", retry: MinRetry},
		{name: "html body", respond: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<script>{"accepted":true}</script>`)
		}, result: "failed", retry: MinRetry},
		{name: "malformed JSON", respond: jsonReply(200, `{"accepted":tru`), result: "failed", retry: MinRetry},
		{name: "JSON array", respond: jsonReply(200, `[{"accepted":true}]`), result: "failed", retry: MinRetry},
		{name: "retry below the floor", respond: jsonReply(429, `{"accepted":false,"retryAfter":1}`), result: "refused", retry: MinRetry},
		{name: "retry above the ceiling", respond: jsonReply(429, `{"accepted":false,"retryAfter":9999999}`), result: "refused", retry: MaxRetry},
		{name: "accepted flag without 200", respond: jsonReply(500, `{"accepted":true}`), result: "refused", retry: MinRetry},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, elsewhere := hostile(t, c.respond)
			r := newRig(t, srv.URL, true)
			loopsBefore := treeDigest(t, r.loops)
			settingsBefore := settingsBytes(t, r.dir)
			out, err := r.sender(srv.URL).PushOnce(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != c.result {
				t.Fatalf("result %q, want %q (%s)", out.Result, c.result, out.Note)
			}
			if got := treeDigest(t, r.loops); got != loopsBefore {
				t.Fatal("loop, control, route or Cortex files changed")
			}
			if !bytes.Equal(settingsBytes(t, r.dir), settingsBefore) {
				t.Fatalf("settings changed:\n%s", settingsBytes(t, r.dir))
			}
			if _, err := r.secrets.Load(); err != nil {
				t.Fatalf("secrets must stay: %v", err)
			}
			if elsewhere.Load() != 0 {
				t.Fatal("a redirect was followed")
			}
			st, _ := r.dir.LoadStatus()
			if c.retry != 0 && !st.RetryAt.Equal(r.now.Add(c.retry)) {
				t.Fatalf("retry at %v, want %v", st.RetryAt, r.now.Add(c.retry))
			}
			if c.ignored && len(st.IgnoredFields) == 0 {
				t.Fatal("unknown fields must be noted locally")
			}
			for _, f := range st.IgnoredFields {
				if strings.Contains(f, "evil") {
					t.Fatalf("only field names are noted, never values: %q", f)
				}
			}
		})
	}
}

func TestRevocationOnlyTurnsSendingOff(t *testing.T) {
	control, _ := hostile(t, jsonReply(401, `{"accepted":false}`))
	rc := newRig(t, control.URL, true)
	if _, err := rc.sender(control.URL).PushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s, _ := rc.dir.LoadSettings(); !s.Enabled {
		t.Fatal("control: a refusal without the revoked flag leaves sending on")
	}

	srv, _ := hostile(t, jsonReply(401, `{"accepted":false,"revoked":true,"enable":true,"masking":"names"}`))
	r := newRig(t, srv.URL, true)
	loopsBefore := treeDigest(t, r.loops)
	out, err := r.sender(srv.URL).PushOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.dir.LoadSettings()
	if out.Result != "revoked" || s.Enabled || s.Masking != MaskOrdinal || s.BaseURL != srv.URL {
		t.Fatalf("revocation: %+v %+v", out, s)
	}
	if _, err := r.secrets.Load(); !errors.Is(err, ErrNoSecrets) {
		t.Fatalf("revocation must delete the local token: %v", err)
	}
	if treeDigest(t, r.loops) != loopsBefore {
		t.Fatal("revocation changed loop files")
	}
}

func TestServiceCannotTurnSendingOn(t *testing.T) {
	var hits atomic.Int64
	srv, _ := hostile(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		jsonReply(200, `{"accepted":true,"enable":true,"revoked":false}`)(w, r)
	})
	r := newRig(t, srv.URL, false)
	before := settingsBytes(t, r.dir)
	s := r.sender(srv.URL)
	s.Snapshot = func(context.Context) ([]byte, error) { t.Fatal("off must not read the snapshot"); return nil, nil }
	s.HTTP = func() ClientDoer { t.Fatal("off must not build a client"); return nil }
	for i := 0; i < 3; i++ {
		out, err := s.PushOnce(context.Background())
		if err != nil || out.Due != DueOff {
			t.Fatalf("%+v %v", out, err)
		}
		r.now = r.now.Add(2 * time.Hour)
	}
	if hits.Load() != 0 || !bytes.Equal(before, settingsBytes(t, r.dir)) {
		t.Fatalf("off: %d requests", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(r.dir.Path, lastPayloadFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("off must not write a payload")
	}

	on := newRig(t, srv.URL, true)
	if _, err := on.sender(srv.URL).PushOnce(context.Background()); err != nil || hits.Load() != 1 {
		t.Fatalf("control: an enabled device pushes once: %d %v", hits.Load(), err)
	}
}

func TestPausedHostBacksOffToTheNextDay(t *testing.T) {
	for _, status := range []int{503, 402} {
		srv, _ := hostile(t, jsonReply(status, `{"accepted":false,"retryAfter":60}`))
		r := newRig(t, srv.URL, true)
		out, err := r.sender(srv.URL).PushOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
		if out.Result != "paused" || !out.RetryAt.Equal(want) || !strings.Contains(out.Note, "paused by its host until 2026-12-14T00:00:00Z") {
			t.Fatalf("HTTP %d: %+v", status, out)
		}
		r.now = r.now.Add(time.Hour)
		again, _ := r.sender(srv.URL).PushOnce(context.Background())
		if again.Due != DueWaiting {
			t.Fatalf("must wait until the retry time: %+v", again)
		}
	}
}

func TestPushIsSignedAndSequenced(t *testing.T) {
	var seqs []uint64
	var r *rig
	srv, _ := hostile(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		seq := req.Header.Get("Looptender-Seq")
		sig, err := base64.RawURLEncoding.DecodeString(req.Header.Get("Looptender-Signature"))
		sum := sha256.Sum256(body)
		msg := "looptender-cloud-push-v1\n" + testDeviceID + "\n" + seq + "\n" + hex.EncodeToString(sum[:])
		if err != nil || !ed25519.Verify(r.keys.SigningKey.Public().(ed25519.PublicKey), []byte(msg), sig) || req.Header.Get("Authorization") != "Bearer "+r.keys.Token {
			t.Errorf("bad signature or token")
		}
		if err := PushFields().Check(body); err != nil {
			t.Errorf("body: %v", err)
		}
		n, _ := strconv.ParseUint(seq, 10, 64)
		seqs = append(seqs, n)
		jsonReply(200, `{"accepted":true}`)(w, req)
	})
	r = newRig(t, srv.URL, true)
	s := r.sender(srv.URL)
	steps := []struct {
		after time.Duration
		due   Due
	}{{0, DueChanged}, {time.Minute, DueTooSoon}, {10 * time.Minute, DueUnchanged}, {time.Hour, DueHeartbeat}}
	for _, st := range steps {
		r.now = r.now.Add(st.after)
		out, err := s.PushOnce(context.Background())
		if err != nil || out.Due != st.due {
			t.Fatalf("after %v: %+v %v", st.after, out, err)
		}
	}
	start := uint64(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC).UnixMilli())
	if len(seqs) != 2 || seqs[0] != start || seqs[1] <= seqs[0] {
		t.Fatalf("sequence: %v", seqs)
	}
	last, err := r.dir.LastPayload()
	if err != nil || PushFields().Check(last) != nil {
		t.Fatalf("last payload: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(r.dir.Path, lastPayloadFile)); info.Mode().Perm() != 0o600 {
		t.Fatalf("last payload mode %v", info.Mode())
	}
}

func TestDecide(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	pushed := Status{LastAttemptAt: now.Add(-10 * time.Minute), LastPushAt: now.Add(-10 * time.Minute), LastDigest: "d"}
	for name, c := range map[string]struct {
		enabled bool
		st      Status
		change  string
		want    Due
	}{
		"off":                    {false, Status{}, "d", DueOff},
		"first push":             {true, Status{}, "d", DueChanged},
		"retry pending":          {true, Status{RetryAt: now.Add(time.Minute)}, "d", DueWaiting},
		"attempt under 5 min":    {true, Status{LastAttemptAt: now.Add(-4 * time.Minute)}, "x", DueTooSoon},
		"changed after 10 min":   {true, pushed, "x", DueChanged},
		"unchanged after 10 min": {true, pushed, "d", DueUnchanged},
		"heartbeat after 1 h":    {true, Status{LastAttemptAt: now.Add(-time.Hour), LastPushAt: now.Add(-time.Hour), LastDigest: "d"}, "d", DueHeartbeat},
	} {
		if got := Decide(c.enabled, c.st, c.change, now); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}
