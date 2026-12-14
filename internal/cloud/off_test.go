package cloud

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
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

func offClient(base string) OffDoer { return Client{BaseURL: base, HTTP: NewHTTPClient()} }

func TestAnOffNoteIsSignedAndCarriesOnlyTheOffState(t *testing.T) {
	var seen atomic.Int64
	var body []byte
	var seq, sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/device/off" {
			t.Errorf("an off note went to %s", req.URL.Path)
		}
		seen.Add(1)
		body, _ = io.ReadAll(req.Body)
		seq, sig = req.Header.Get("Looptender-Seq"), req.Header.Get("Looptender-Signature")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accepted":true}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	if err := r.dir.SaveStatus(Status{Seq: 1797200195696}); err != nil {
		t.Fatal(err)
	}
	told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now)
	if err != nil || told != OffAccepted || seen.Load() != 1 {
		t.Fatalf("%s %v %d", told, err, seen.Load())
	}
	var note map[string]any
	if err := json.Unmarshal(body, &note); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(note))
	for k := range note {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "offAt,schemaVersion" || note["offAt"] != "2026-12-13T10:00:00Z" {
		t.Fatalf("the note carries only the off state: %s", body)
	}
	n, _ := strconv.ParseUint(seq, 10, 64)
	if n <= 1797200195696 {
		t.Fatalf("the note's sequence is above the last one: %s", seq)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(sig)
	pub := r.keys.SigningKey.Public().(ed25519.PublicKey)
	if !ed25519.Verify(pub, []byte(strings.Join([]string{"looptender-cloud-off-v1", testDeviceID, seq, digest(body)}, "\n")), raw) {
		t.Fatal("the note is signed by the device key under its own context")
	}
	if ed25519.Verify(pub, []byte(strings.Join([]string{"looptender-cloud-push-v1", testDeviceID, seq, digest(body)}, "\n")), raw) {
		t.Fatal("an off signature is not a push signature")
	}
	if st, _ := r.dir.LoadStatus(); st.Seq != n {
		t.Fatalf("the sequence used is kept: %d", st.Seq)
	}
}

func TestAnOffNoteThatFailsIsNotRetried(t *testing.T) {
	var seen atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seen.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"accepted":false}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now)
	if told != OffNotAccepted || err == nil || seen.Load() != 1 {
		t.Fatalf("a refused note is reported once and not retried: %s %v %d", told, err, seen.Load())
	}
	srv.Close()
	told, err = TellOff(context.Background(), r.dir, r.secrets, offClient, r.now)
	if told != OffUnreachable || err == nil {
		t.Fatalf("an unreachable service is reported: %s %v", told, err)
	}
	if _, err := r.secrets.Load(); err != nil {
		t.Fatal("a failed note keeps the device's secrets")
	}
}

func TestAnOffNoteToAServiceThatForgotTheDeviceDeletesTheSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"accepted":false,"revoked":true}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	if told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now); told != OffRevoked || err != nil {
		t.Fatalf("%s %v", told, err)
	}
	if _, err := r.secrets.Load(); err == nil {
		t.Fatal("the secrets of a device the service no longer knows are deleted")
	}
}

func TestNoOffNoteWithoutSealedSettings(t *testing.T) {
	var seen atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seen.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accepted":true}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	editSettings(t, r.dir, func(m map[string]any) { m["baseURL"] = "https://elsewhere.example.com" })
	if told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now); told != OffUnsealed || err != nil {
		t.Fatalf("an edited cloud.json is reported, and nothing is sent: %s %v", told, err)
	}
	r2 := newRig(t, srv.URL, false)
	if err := r2.secrets.Delete(); err != nil {
		t.Fatal(err)
	}
	if told, _ := TellOff(context.Background(), r2.dir, r2.secrets, offClient, r2.now); told != OffNotConnected {
		t.Fatalf("a device without secrets sends nothing: %s", told)
	}
	if seen.Load() != 0 {
		t.Fatalf("no note leaves without sealed settings and secrets: %d", seen.Load())
	}
	r3 := newRig(t, srv.URL, false)
	if told, _ := TellOff(context.Background(), r3.dir, r3.secrets, offClient, r3.now); told != OffAccepted || seen.Load() != 1 {
		t.Fatalf("control: a sealed, connected device sends one note: %s %d", told, seen.Load())
	}
}

func TestAnOffNoteWaitsAtMostItsBound(t *testing.T) {
	if OffNoteWait != 5*time.Second {
		t.Fatalf("the off note waits 5 seconds: %v", OffNoteWait)
	}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-release:
		case <-req.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	old := OffNoteWait
	OffNoteWait = 200 * time.Millisecond
	t.Cleanup(func() { OffNoteWait = old })
	r := newRig(t, srv.URL, false)
	began := time.Now()
	told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now)
	if took := time.Since(began); told != OffUnreachable || err == nil || took > 3*time.Second {
		t.Fatalf("a service that never answers is given up on at the bound: %s %v after %v", told, err, took)
	}
}

func TestAnOffNoteIsAcceptedOnlyWithHTTP200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"accepted":true}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	if told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now); told != OffNotAccepted || err == nil || !strings.Contains(err.Error(), "HTTP 202") {
		t.Fatalf("accepted:true under another status is not an acceptance: %s %v", told, err)
	}
}

func TestAnOffNoteReportsAStatusFileItCannotRead(t *testing.T) {
	var seen atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seen.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"accepted":true}`)
	}))
	t.Cleanup(srv.Close)
	r := newRig(t, srv.URL, false)
	if err := os.WriteFile(filepath.Join(r.dir.Path, statusFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	told, err := TellOff(context.Background(), r.dir, r.secrets, offClient, r.now)
	if told != OffNotSent || err == nil || !strings.Contains(err.Error(), statusFile) || seen.Load() != 0 {
		t.Fatalf("an unreadable status file is reported and nothing is sent: %s %v %d", told, err, seen.Load())
	}
}
