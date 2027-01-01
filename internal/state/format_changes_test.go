package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormatChangesAreKeptOncePerAppVersion(t *testing.T) {
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	shape := []UnrecognizedShapeObservation{{Source: "bb_status", Kind: "field", Key: "missing.thread.status"}}
	f := &FormatChanges{Version: FormatChangesVersion}
	if !f.Due("bb", shape, at) {
		t.Fatal("a new change is not due")
	}
	f.Record("bb", "1.2.3", append(shape, shape...), at)
	if len(f.Changes) != 1 || f.Due("bb", shape, at.Add(23*time.Hour)) || !f.Due("bb", shape, at.Add(25*time.Hour)) || !f.Due("codex", shape, at) {
		t.Fatalf("%+v", f.Changes)
	}
	f.Record("bb", "1.2.3", shape, at.Add(25*time.Hour))
	f.Record("bb", "1.3.0", shape, at.Add(50*time.Hour))
	if len(f.Changes) != 2 || !f.Changes[0].FirstAt.Equal(at) || !f.Changes[0].LastAt.Equal(at.Add(25*time.Hour)) {
		t.Fatalf("%+v", f.Changes)
	}
	if got := f.Recent(at.Add(25*time.Hour + FormatChangeShown)); len(got) != 1 || got[0].Version != "1.3.0" {
		t.Fatalf("%+v", got)
	}
	dir := t.TempDir()
	if err := SaveFormatChanges(dir, f); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadFormatChanges(dir); err != nil || len(got.Changes) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestFormatChangesStayBoundedAndHoldNoValue(t *testing.T) {
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	f := &FormatChanges{}
	for i := range FormatChangesMax + 5 {
		f.Record("codex", "not a version /Users/example", []UnrecognizedShapeObservation{{Source: "codex_events", Kind: "event_type", Key: fmt.Sprintf("example.event%d", i)}, {Source: "codex_events", Kind: "event_type", Key: "a private sentence"}, {Source: "codex_events", Kind: "event_type", Key: "docs/example"}, {Source: "codex_events", Kind: "event_type", Key: "00000000-0000-4000-8000-000000000001"}}, at.Add(time.Duration(i)*time.Minute))
	}
	if len(f.Changes) != FormatChangesMax || !f.Changes[0].FirstAt.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("%d kept, first %+v", len(f.Changes), f.Changes[0])
	}
	for _, c := range f.Changes {
		if c.Version != "" || !strings.HasPrefix(c.Key, "example.event") {
			t.Fatalf("%+v", c)
		}
	}
	dir := t.TempDir()
	if err := SaveFormatChanges(dir, f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FormatChangesName), []byte(`{"version":1,"changes":[{"app":"codex"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFormatChanges(dir); err == nil {
		t.Fatal("a damaged record was read")
	}
}

func TestTheVersionIsAddedToAChangeSavedWithoutIt(t *testing.T) {
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	shape := []UnrecognizedShapeObservation{{Source: "bb_status", Kind: "field", Key: "missing.thread.status"}}
	f := &FormatChanges{}
	f.Record("bb", "", shape, at)
	if f.SetVersion("bb", "", shape, at) || !f.SetVersion("bb", "1.2.3", shape, at) || len(f.Changes) != 1 || f.Changes[0].Version != "1.2.3" {
		t.Fatalf("%+v", f.Changes)
	}
	later := at.Add(48 * time.Hour)
	f.Record("bb", "", shape, later)
	f.SetVersion("bb", "1.2.3", shape, later)
	if len(f.Changes) != 1 || !f.Changes[0].FirstAt.Equal(at) || !f.Changes[0].LastAt.Equal(later) {
		t.Fatalf("%+v", f.Changes)
	}
}

func TestOnlyTheLastJudgedTurnsAreKept(t *testing.T) {
	f := &FormatChanges{Version: FormatChangesVersion}
	for i := range formatTurnsKept + 1 {
		f.Judge(fmt.Sprintf("%016x", i))
	}
	if f.Judge(""); len(f.JudgedTurns) != formatTurnsKept || f.Judged(fmt.Sprintf("%016x", 0)) || !f.Judged(fmt.Sprintf("%016x", formatTurnsKept)) || !f.valid() {
		t.Fatalf("%q", f.JudgedTurns)
	}
}
