package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveAndLoadBBConcurrencySanitizesTokensAndBounds(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ovr := 4
	glob := 8
	rec := &BBConcurrency{
		CheckedAt:            now,
		HostID:               "host_example123",
		HostStatus:           "connected",
		EffectiveLimit:       4,
		AutomaticLimit:       16,
		AvailableParallelism: 16,
		Override:             &ovr,
		GlobalLimit:          &glob,
	}
	if err := SaveBBConcurrency(dir, rec); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadBBConcurrency(dir)
	if err != nil || got == nil {
		t.Fatalf("load: got=%+v err=%v", got, err)
	}
	if got.HostID != "host_example123" || got.EffectiveLimit != 4 || got.Override == nil || *got.Override != 4 {
		t.Fatalf("unexpected record: %+v", got)
	}

	// Tampered hostId / hostStatus with shell metacharacters are stripped on read.
	raw := []byte(`{"checkedAt":"2026-12-01T10:00:00Z","hostId":"host_a; rm -rf ~","hostStatus":"$(whoami)","effectiveLimit":8}`)
	if err := os.WriteFile(filepath.Join(dir, BBConcurrencyFileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = LoadBBConcurrency(dir)
	if err != nil || got == nil {
		t.Fatalf("load tampered: got=%+v err=%v", got, err)
	}
	if got.HostID != "" || got.HostStatus != "" || got.EffectiveLimit != 8 {
		t.Fatalf("unsafe tokens not stripped: %+v", got)
	}

	// Invalid limit fails closed on load.
	if err := os.WriteFile(filepath.Join(dir, BBConcurrencyFileName), []byte(`{"checkedAt":"2026-12-01T10:00:00Z","effectiveLimit":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadBBConcurrency(dir); err == nil || got != nil {
		t.Fatalf("expected error on zero limit, got %+v %v", got, err)
	}
}
