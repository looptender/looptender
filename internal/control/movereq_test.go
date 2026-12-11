package control

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMoveRequestIsTakenOnce(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	if m, err := LoadMove(dir); m != nil || err != nil {
		t.Fatalf("empty dir: %v %v", m, err)
	}
	if err := SaveMove(dir, MoveRequest{ID: "move-1", Route: "example-fallback", From: "primary", RequestedAt: at}); err != nil {
		t.Fatal(err)
	}
	m, err := LoadMove(dir)
	if err != nil || m == nil || m.Route != "example-fallback" || m.From != "primary" || !m.RequestedAt.Equal(at) {
		t.Fatalf("load = %+v, %v", m, err)
	}
	if err := SaveMove(dir, MoveRequest{ID: "move-2", Route: "example-other", From: "primary", RequestedAt: at}); err != nil {
		t.Fatal(err)
	}
	m, err = TakeMove(dir)
	if err != nil || m == nil || m.ID != "move-2" {
		t.Fatalf("take = %+v, %v", m, err)
	}
	if m, err := TakeMove(dir); m != nil || err != nil {
		t.Fatalf("second take = %+v, %v", m, err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Fatalf("a move request must not write control.json: %v", err)
	}
}

func TestMoveRequestRefusesBadRecords(t *testing.T) {
	at := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	if err := SaveMove(t.TempDir(), MoveRequest{ID: "move-1", RequestedAt: at}); err == nil {
		t.Fatal("a request without a route was saved")
	}
	for name, body := range map[string]string{
		"unknown field": `{"id":"m","route":"r","from":"primary","requestedAt":"2026-12-11T09:00:00Z","extra":1}`,
		"no route":      `{"id":"m","route":"","from":"primary","requestedAt":"2026-12-11T09:00:00Z"}`,
		"trailing data": `{"id":"m","route":"r","from":"primary","requestedAt":"2026-12-11T09:00:00Z"} {}`,
		"not json":      `move`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, MoveFileName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if m, err := LoadMove(dir); m != nil || err == nil {
				t.Fatalf("load = %+v, %v", m, err)
			}
			if m, err := TakeMove(dir); m != nil || err == nil {
				t.Fatalf("take = %+v, %v", m, err)
			}
			if _, err := os.Stat(filepath.Join(dir, MoveFileName)); !os.IsNotExist(err) {
				t.Fatalf("a bad request must be removed by take: %v", err)
			}
		})
	}
	t.Run("readable by others", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("no unix permission bits")
		}
		dir := t.TempDir()
		path := filepath.Join(dir, MoveFileName)
		if err := os.WriteFile(path, []byte(`{"id":"m","route":"r","from":"primary","requestedAt":"2026-12-11T09:00:00Z"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
		if m, err := TakeMove(dir); m != nil || err == nil || !strings.Contains(err.Error(), "by others") {
			t.Fatalf("take = %+v, %v", m, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("a rejected request must be removed by take: %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "elsewhere.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, MoveFileName)); err != nil {
			t.Skip(err)
		}
		if _, err := LoadMove(dir); err == nil {
			t.Fatal("a symlinked request was read")
		}
		if err := SaveMove(dir, MoveRequest{ID: "m", Route: "r", RequestedAt: at}); err == nil {
			t.Fatal("a request was written through a symlink")
		}
	})
}

func TestMoveOutcomeIsKeptPrivatelyAndChecked(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	if o, err := LoadMoveOutcome(dir); o != nil || err != nil {
		t.Fatalf("empty dir: %v %v", o, err)
	}
	if err := SaveMoveOutcome(dir, MoveOutcome{Outcome: "teleported", Text: "x", At: at}); err == nil {
		t.Fatal("an unknown outcome was saved")
	}
	long := strings.Repeat("é", moveOutcomeTextMax)
	if err := SaveMoveOutcome(dir, MoveOutcome{ID: "move-1", Route: "example-fallback", From: "primary", Outcome: "refused", Text: long, At: at}); err != nil {
		t.Fatal(err)
	}
	o, err := LoadMoveOutcome(dir)
	if err != nil || o == nil || o.Outcome != "refused" || o.Route != "example-fallback" || len(o.Text) > moveOutcomeTextMax || !utf8.ValidString(o.Text) || !o.At.Equal(at) {
		t.Fatalf("outcome = %+v, %v", o, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.Chmod(filepath.Join(dir, MoveOutcomeFileName), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, err := LoadMoveOutcome(dir); o != nil || err == nil {
		t.Fatalf("a world-readable outcome was read: %+v", o)
	}
}
