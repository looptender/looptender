package cortexusage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppendAfterTornLineKeepsTheNewEvent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "usage")
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if err := Append(dir, Event{At: now, Kind: KindOpen}, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, LogFileName), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"v":1,"at":"2026-12-`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Event{At: now, Kind: KindDue}, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	events, st, err := Read(dir)
	if err != nil || len(events) != 2 || events[1].Kind != KindDue || st.Malformed != 1 {
		t.Fatalf("events %+v, stats %+v, err %v", events, st, err)
	}
}

func TestTheAddedLineBreakCountsTowardsTheSizeLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "usage")
	if err := ensurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, LogFileName)
	if err := os.WriteFile(path, []byte(`{"v":1`), 0o600); err != nil {
		t.Fatal(err)
	}
	size, err := appendLine(dir, []byte(`{"v":1}`))
	info, serr := os.Stat(path)
	if err != nil || serr != nil || size != info.Size() || size != 15 {
		t.Fatalf("counted %d, file %v, %v, %v", size, info, err, serr)
	}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	line, err := json.Marshal(Event{Version: 1, At: now, Kind: KindDue})
	if err != nil {
		t.Fatal(err)
	}
	for extra, malformed := range map[int64]int{0: 0, 1: 1} {
		if err := os.WriteFile(path, []byte(`{"v":1`), 0o600); err != nil {
			t.Fatal(err)
		}
		limit := int64(len(`{"v":1`)) + 1 + int64(len(line)) + extra
		if err := Append(dir, Event{At: now, Kind: KindDue}, Limits{MaxBytes: limit}); err != nil {
			t.Fatal(err)
		}
		if _, st, err := Read(dir); err != nil || st.Malformed != malformed {
			t.Fatalf("limit %d: %+v, %v", limit, st, err)
		}
	}
}
