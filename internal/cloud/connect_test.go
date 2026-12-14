package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type standIn struct {
	mu          sync.Mutex
	login       string
	startBody   map[string]any
	verifyURI   string
	pollStatus  string
	boundKey    string
	disconnects int
	keyCalls    int
}

func (s *standIn) server(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/device/start", func(w http.ResponseWriter, r *http.Request) {
		uri := s.verifyURI
		if uri == "" {
			uri = srv.URL + "/connect"
		}
		s.mu.Lock()
		_ = json.NewDecoder(r.Body).Decode(&s.startBody)
		s.mu.Unlock()
		reply(w, map[string]any{"deviceCode": strings.Repeat("d", 43), "userCode": "WXYZ-2345", "matchCode": "481-207", "verificationUri": uri, "expiresIn": 600, "interval": 5})
	})
	mux.HandleFunc("/v1/device/poll", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pollStatus != "approved" {
			reply(w, map[string]any{"status": s.pollStatus})
			return
		}
		login := s.login
		if login == "" {
			login = "fictional-owner"
		}
		reply(w, map[string]any{"status": "approved", "deviceId": testDeviceID, "token": testToken[:43], "login": login})
	})
	mux.HandleFunc("/v1/device/key", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.keyCalls++
		var in struct{ PublicKey, Proof string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		pub, _ := base64.RawURLEncoding.DecodeString(in.PublicKey)
		sig, _ := base64.RawURLEncoding.DecodeString(in.Proof)
		if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte("looptender-cloud-key-v1\n"+testDeviceID+"\n"+in.PublicKey), sig) {
			w.WriteHeader(400)
			reply(w, map[string]any{"accepted": false})
			return
		}
		s.boundKey = in.PublicKey
		reply(w, map[string]any{"accepted": true})
	})
	mux.HandleFunc("/v1/device/disconnect", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.disconnects++
		s.mu.Unlock()
		_, _ = io.Copy(io.Discard, r.Body)
		reply(w, map[string]any{"accepted": true})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connector(t *testing.T, base string, confirm Confirm) (Connector, Dir, FileStore, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	d := Dir{Path: filepath.Join(root, "cloud")}
	fs := FileStore{Path: filepath.Join(root, "cloud", "device-secret")}
	var out bytes.Buffer
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	return Connector{Dir: d, Secrets: fs, Client: Client{BaseURL: base, HTTP: NewHTTPClient()}, Snapshot: fixtureSnapshot,
		Now: func() time.Time { return now }, Sleep: func(context.Context, time.Duration) error { return nil },
		Out: &out, OS: "darwin", Build: "v0.6.0-dev", Confirm: confirm}, d, fs, &out
}

func TestConnectNeedsTheConfirmation(t *testing.T) {
	s := &standIn{pollStatus: "approved"}
	srv := s.server(t)
	var seenDigest string
	c, d, fs, out := connector(t, srv.URL, func(_ context.Context, digest string, preview []byte, _ string) error {
		seenDigest = digest
		return errors.New("the person did not confirm")
	})
	if err := c.Connect(context.Background(), "Fictional Laptop", MaskOrdinal, "fictional-owner"); err == nil {
		t.Fatal("connect without the presence check must fail")
	}
	if st, _ := d.LoadSettings(); st.Enabled {
		t.Fatal("sending must stay off")
	}
	if _, err := fs.Load(); !errors.Is(err, ErrNoSecrets) {
		t.Fatal("no secret may be stored")
	}
	if s.keyCalls != 0 || s.disconnects != 1 {
		t.Fatalf("key calls %d, disconnects %d", s.keyCalls, s.disconnects)
	}
	if len(seenDigest) != 64 || !strings.Contains(out.String(), "The next push would send (masking: masked") || strings.Contains(out.String(), `"schemaVersion"`) || !strings.Contains(out.String(), "WXYZ-2345") || !strings.Contains(out.String(), "481-207") || !strings.Contains(out.String(), "fictional-owner") {
		t.Fatalf("the preview and code must be shown before asking:\n%s", out)
	}

	shown := &standIn{pollStatus: "approved"}
	srv3 := shown.server(t)
	c3, _, _, out3 := connector(t, srv3.URL, func(context.Context, string, []byte, string) error { return nil })
	c3.ShowPayload = true
	if err := c3.Connect(context.Background(), "Fictional Laptop", MaskOrdinal, "fictional-owner"); err != nil || !strings.Contains(out3.String(), `"schemaVersion":1`) {
		t.Fatalf("--show-payload adds the full JSON: %v\n%s", err, out3)
	}

	ok := &standIn{pollStatus: "approved"}
	srv2 := ok.server(t)
	c2, d2, fs2, _ := connector(t, srv2.URL, func(context.Context, string, []byte, string) error { return nil })
	if err := c2.Connect(context.Background(), "Fictional Laptop", MaskOrdinal, "fictional-owner"); err != nil {
		t.Fatalf("control: a confirmed connect succeeds: %v", err)
	}
	st, _ := d2.LoadSettings()
	sec, err := fs2.Load()
	if !st.Enabled || st.DeviceID != testDeviceID || st.Masking != MaskOrdinal || err != nil || ok.boundKey != PublicKeyText(sec.SigningKey) {
		t.Fatalf("connected: %+v %v", st, err)
	}
	if err := c2.Connect(context.Background(), "again", MaskOrdinal, "fictional-owner"); !errors.Is(err, ErrAlreadyConnected) {
		t.Fatalf("second connect: %v", err)
	}
}

func TestConnectRefusesALinkToAnotherSite(t *testing.T) {
	s := &standIn{pollStatus: "approved", verifyURI: "https://evil.example.com/connect"}
	srv := s.server(t)
	asked := false
	c, d, _, _ := connector(t, srv.URL, func(context.Context, string, []byte, string) error { asked = true; return nil })
	if err := c.Connect(context.Background(), "x", MaskOrdinal, "fictional-owner"); !errors.Is(err, ErrFailedResponse) {
		t.Fatalf("want refusal, got %v", err)
	}
	if st, _ := d.LoadSettings(); st.Enabled || asked {
		t.Fatal("nothing may happen after a link to another site")
	}
}

func TestConnectStopsWhenNotApproved(t *testing.T) {
	for _, status := range []string{"denied", "expired", "launch-the-missiles"} {
		s := &standIn{pollStatus: status}
		srv := s.server(t)
		c, d, fs, _ := connector(t, srv.URL, func(context.Context, string, []byte, string) error { t.Fatal("must not ask"); return nil })
		if err := c.Connect(context.Background(), "x", MaskOrdinal, "fictional-owner"); err == nil {
			t.Fatalf("%s: want an error", status)
		}
		if st, _ := d.LoadSettings(); st.Enabled {
			t.Fatalf("%s: enabled", status)
		}
		if _, err := fs.Load(); !errors.Is(err, ErrNoSecrets) {
			t.Fatalf("%s: stored a secret", status)
		}
	}
}

func TestDisconnectWorksWithoutTheService(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1", true)
	note, err := Disconnect(context.Background(), r.dir, r.secrets, Client{BaseURL: "http://127.0.0.1:1", HTTP: NewHTTPClient()})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := r.dir.LoadSettings()
	if st.Enabled || !strings.Contains(note, "stays valid there until you revoke this device") || strings.Contains(note, "expires") {
		t.Fatalf("%+v %q", st, note)
	}
	if _, err := r.secrets.Load(); !errors.Is(err, ErrNoSecrets) {
		t.Fatal("the local token must be deleted even when the service is unreachable")
	}
}

func TestKeychainStoreKeepsSecretsOutOfArguments(t *testing.T) {
	var calls [][]string
	var stdins []string
	stored := ""
	run := func(_ context.Context, stdin string, args ...string) (string, error) {
		calls = append(calls, args)
		stdins = append(stdins, stdin)
		if args[0] == "-i" {
			stored = strings.Fields(stdin)[len(strings.Fields(stdin))-1]
		}
		if args[0] == "find-generic-password" {
			if stored == "" {
				return "", errors.New("not found")
			}
			return stored + "\n", nil
		}
		return "", nil
	}
	k := KeychainStore{Account: "device", Run: run}
	r := newRig(t, "http://127.0.0.1:1", true)
	if err := k.Save(r.keys); err != nil {
		t.Fatal(err)
	}
	got, err := k.Load()
	if err != nil || got.Token != r.keys.Token || !bytes.Equal(got.LoopSecret, r.keys.LoopSecret) || !got.SigningKey.Equal(r.keys.SigningKey) {
		t.Fatalf("round trip: %v", err)
	}
	for _, a := range calls {
		if strings.Contains(strings.Join(a, " "), r.keys.Token) {
			t.Fatalf("a secret reached the command line: %v", a)
		}
	}
	if !strings.Contains(stdins[0], r.keys.Token) {
		t.Fatal("control: the secret travels on standard input")
	}
}
