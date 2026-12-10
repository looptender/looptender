package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSendWindowRenewsTheAllowanceAndKeepsTheLifetimeCount(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC)
	send := func() error {
		_, err := Reserve(dir, 2, 0, SendIntent{At: at, Action: "wake", Target: "primary"})
		return err
	}
	window := func() (int64, *SendWindow) {
		t.Helper()
		used, err := LoadSends(dir)
		if err != nil {
			t.Fatal(err)
		}
		w, err := LoadSendWindow(dir)
		if err != nil || w == nil {
			t.Fatalf("%+v %v", w, err)
		}
		return used, w
	}
	if err := RebaseSendWindow(dir, 2); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := send(); err != nil {
			t.Fatal(err)
		}
	}
	if err := send(); !errors.Is(err, ErrSendLimit) {
		t.Fatalf("an unattended loop was not held at the cap: %v", err)
	}
	if used, w := window(); used != 2 || w.Number != 0 || w.Lifetime(used) != 2 {
		t.Fatalf("%d %+v", used, w)
	}
	if err := RenewSendWindow(dir, "transfer", at, 3); err != nil {
		t.Fatal(err)
	}
	used, w := window()
	if used != 0 || w.Lifetime(used) != 2 || w.Number != 1 || w.Cause != "transfer" || !w.OpenedAt.Equal(at) || w.Generation != 3 {
		t.Fatalf("%d %+v", used, w)
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if err := RenewSendWindow(dir, "resume", at.Add(time.Hour), 3); err != nil {
		t.Fatal(err)
	}
	if err := RebaseSendWindow(dir, 5); err != nil {
		t.Fatal(err)
	}
	used, w = window()
	if used != 0 || w.Lifetime(used) != 3 || w.Number != 2 || w.Cause != "resume" || w.Generation != 5 {
		t.Fatalf("a rebase lost the window or a renewal lost the count: %d %+v", used, w)
	}
}

func TestNoWindowRecordChangesNothingAboutSends(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, SendsName), []byte(`{"version":1,"used":5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake", Target: "primary"}); err != nil {
		t.Fatal(err)
	}
	w, err := LoadSendWindow(dir)
	if err != nil || w != nil || w.Lifetime(6) != 6 {
		t.Fatalf("a send opened a window: %+v %v", w, err)
	}
}

func TestSendWindowRejectsAnImpossibleWindowAndLeavesIt(t *testing.T) {
	for _, data := range []string{
		`{}`,
		`{"version":2,"number":0}`,
		`{"version":1,"number":-1}`,
		`{"version":1,"number":1}`,
		`{"version":1,"number":0,"cause":"resume"}`,
		`{"version":1,"number":1,"cause":"resume","earlier":-2}`,
		`not json`,
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, SendWindowName)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSendWindow(dir); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("accepted %s", data)
		}
		if err := RenewSendWindow(dir, "resume", time.Now(), 1); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("renewed %s: %v", data, err)
		}
		if err := RebaseSendWindow(dir, 1); !errors.Is(err, ErrSendWindow) {
			t.Fatalf("rebased %s: %v", data, err)
		}
		if _, err := Reserve(dir, 9, 0, SendIntent{Action: "wake"}); err != nil {
			t.Fatalf("an unreadable window stopped a send: %v", err)
		}
		if after, _ := os.ReadFile(path); string(after) != data {
			t.Fatalf("rewrote %s", data)
		}
	}
}
