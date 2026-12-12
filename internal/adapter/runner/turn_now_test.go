package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func TestTurnNowReadsTheLiveTurnLock(t *testing.T) {
	d := Dir(t.TempDir())
	if got, err := d.TurnNow(); err != nil || got != TurnNeverRun {
		t.Fatalf("empty target: %q %v", got, err)
	}
	rec, _ := json.Marshal(Record{StartedAt: time.Now().UTC(), Argv0: "claude", Liveness: livenessLock})
	if err := os.WriteFile(filepath.Join(string(d), "run.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err != nil || got != TurnRunning {
		t.Fatalf("a turn starting before its wrapper holds the lock: %q %v", got, err)
	}
	rec, _ = json.Marshal(Record{StartedAt: time.Now().Add(-time.Minute).UTC(), Argv0: "claude", Liveness: livenessLock})
	if err := os.WriteFile(filepath.Join(string(d), "run.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	send, err := lock.AcquireNamed(string(d), antigravitySendLock)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err != nil || got != TurnRunning {
		t.Fatalf("an ACP send in progress: %q %v", got, err)
	}
	send.Release()
	held, err := lock.AcquireNamed(string(d), turnLock)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err != nil || got != TurnRunning {
		t.Fatalf("held turn lock: %q %v", got, err)
	}
	held.Release()
	if got, err := d.TurnNow(); err != nil || got != TurnNotRunning {
		t.Fatalf("released turn lock: %q %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(string(d), "exit"), []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err != nil || got != TurnNotRunning {
		t.Fatalf("finished turn: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(string(d), "stdout")); !os.IsNotExist(err) {
		t.Fatalf("reading the turn created output: %v", err)
	}
}

func TestTurnNowCreatesNoLockFile(t *testing.T) {
	d := Dir(t.TempDir())
	rec, _ := json.Marshal(Record{StartedAt: time.Now().Add(-time.Minute).UTC(), Argv0: "claude", Liveness: livenessLock})
	if err := os.WriteFile(filepath.Join(string(d), "run.json"), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err != nil || got != TurnNotRunning {
		t.Fatalf("%q %v", got, err)
	}
	entries, _ := os.ReadDir(string(d))
	if len(entries) != 1 {
		t.Fatalf("reading the turn changed the target: %v", entries)
	}
}

func TestTurnNowRefusesAnUnreadableRecord(t *testing.T) {
	d := Dir(t.TempDir())
	if err := os.WriteFile(filepath.Join(string(d), "run.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := d.TurnNow(); err == nil {
		t.Fatalf("unreadable record read as %q", got)
	}
}
