package daemoninfo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestShutdownInvocationAndLegacy(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, "fixture-build", true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old, err := Query(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if Shutdown(context.Background(), dir, old, "binding", "thr_owner", nil) == nil {
		t.Fatal("legacy must refuse")
	}
	var calls atomic.Int32
	s.EnableShutdown(func(r ShutdownRequest) error {
		calls.Add(1)
		if r.Binding != "binding" || r.Caller != "thr_owner" {
			return errors.New("binding")
		}
		return nil
	})
	snap, err := Query(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"start", "build", "state", "invocation"} {
		wrong := snap
		switch change {
		case "invocation":
			wrong.ShutdownID = strings.Repeat("b", 64)
		case "start":
			wrong.StartedAt = wrong.StartedAt.Add(-time.Second)
		case "build":
			wrong.Version = "older"
		case "state":
			wrong.StateID = "other"
		}
		if Shutdown(context.Background(), dir, wrong, "binding", "thr_owner", nil) == nil {
			t.Fatal(change)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("mismatch reached canceller")
	}
	copied := t.TempDir()
	b, _ := os.ReadFile(filepath.Join(dir, FileName))
	os.WriteFile(filepath.Join(copied, FileName), b, 0600)
	if _, err := Query(context.Background(), copied); err == nil {
		t.Fatal("copied endpoint accepted")
	}
	if Shutdown(context.Background(), copied, snap, "binding", "thr_owner", nil) == nil {
		t.Fatal("copied shutdown accepted")
	}
	if err := Shutdown(context.Background(), dir, snap, "binding", "thr_owner", nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestShutdownOldInvocationCannotCancelReplacement(t *testing.T) {
	dir := t.TempDir()
	first, err := Start(dir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	first.EnableShutdown(func(ShutdownRequest) error { return nil })
	old, err := Query(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	second, err := Start(dir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	var called atomic.Bool
	second.EnableShutdown(func(ShutdownRequest) error { called.Store(true); return nil })
	if Shutdown(context.Background(), dir, old, "binding", "", nil) == nil || called.Load() {
		t.Fatal("old request cancelled replacement")
	}
}

func TestShutdownLostReplyIsUnknown(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var accepted atomic.Bool
	s.EnableShutdown(func(ShutdownRequest) error { accepted.Store(true); time.Sleep(1200 * time.Millisecond); return nil })
	snap, err := Query(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	err = Shutdown(context.Background(), dir, snap, "binding", "", nil)
	if err == nil || !strings.Contains(err.Error(), "unknown") || !accepted.Load() {
		t.Fatalf("want unknown accepted outcome, got %v", err)
	}
}

func TestShutdownUnsignedRequestNeverReachesValidator(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var called atomic.Bool
	s.EnableShutdown(func(ShutdownRequest) error { called.Store(true); return nil })
	c, err := net.Dial("tcp4", s.endpoint.Address)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(time.Second))
	io.WriteString(c, `{"request":{"nonce":"`+strings.Repeat("a", 64)+`"},"mac":"forged"}`+"\n")
	io.ReadAll(c)
	c.Close()
	if called.Load() {
		t.Fatal("unsigned request reached validator")
	}
}

func TestShutdownRefusalNamesItsReason(t *testing.T) {
	dir := t.TempDir()
	s, err := Start(dir, "fixture", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var answer error
	s.EnableShutdown(func(ShutdownRequest) error { return answer })
	snap, err := Query(context.Background(), dir)
	if err != nil || !snap.ExplainsShutdown() {
		t.Fatal(snap, err)
	}
	for reason, text := range shutdownReasonText {
		answer = &ShutdownRefusal{Reason: reason, Detail: errors.New("/fictional/private/path")}
		err := Shutdown(context.Background(), dir, snap, "", "", &ShutdownProof{})
		var refusal *ShutdownRefusal
		if !errors.As(err, &refusal) || refusal.Reason != reason || !strings.Contains(err.Error(), text) || strings.Contains(err.Error(), "/fictional") {
			t.Fatalf("%s: %v", reason, err)
		}
	}
	answer = errors.New("/fictional/private/path")
	if err := Shutdown(context.Background(), dir, snap, "", "", &ShutdownProof{}); err == nil || strings.Contains(err.Error(), "/fictional") || !strings.Contains(err.Error(), "gives no reason") {
		t.Fatal(err)
	}
	wrong := snap
	wrong.Version = "fictional-other-build"
	if err := Shutdown(context.Background(), dir, wrong, "", "", &ShutdownProof{}); err == nil || !strings.Contains(err.Error(), string(ShutdownInvocationChanged)) {
		t.Fatal(err)
	}
}

func TestShutdownUnknownReasonIsStillARefusal(t *testing.T) {
	err := &ShutdownRefusal{Reason: "fictional_future_reason"}
	if !strings.Contains(err.Error(), "refused") || strings.Contains(err.Error(), "fictional_future_reason") {
		t.Fatal(err)
	}
}

type earlierShutdownRequest struct {
	RunID     string    `json:"runID"`
	Nonce     string    `json:"nonce"`
	StateID   string    `json:"stateID"`
	StartedAt time.Time `json:"startedAt"`
	Version   string    `json:"version"`
	Binding   string    `json:"binding"`
	Caller    string    `json:"caller"`
}

func TestShutdownRequestWithoutProofKeepsTheEarlierBytes(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	now, _ := json.Marshal(ShutdownRequest{"run", "nonce", "state", at, "build", "binding", "thr_owner", nil})
	before, _ := json.Marshal(earlierShutdownRequest{"run", "nonce", "state", at, "build", "binding", "thr_owner"})
	if string(now) != string(before) {
		t.Fatalf("an earlier build cannot verify this request:\n%s\n%s", now, before)
	}
}
