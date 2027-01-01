package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func formatShapes(source string, keys ...string) []state.UnrecognizedShapeObservation {
	var out []state.UnrecognizedShapeObservation
	for _, k := range keys {
		kind := "field"
		if !strings.HasPrefix(k, "missing.") && !strings.HasPrefix(k, "type.") {
			kind = "event_type"
		}
		out = append(out, state.UnrecognizedShapeObservation{Source: source, Kind: kind, Key: k})
	}
	return out
}

func TestStatusAndDoctorSayWhatAnAppChanged(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	var r doctorReport
	if doctorAppFormat(&r, dir, at); appFormatOf(dir, at) != nil || len(r.Checks) != 0 {
		t.Fatal("an empty record is shown")
	}
	f := &state.FormatChanges{}
	f.Record("bb", "0.52.0", formatShapes("bb_status", "missing.thread.status", "type.errorInfo.httpStatusCode:string"), at)
	f.Record("codex", "", formatShapes("codex_events", "example.new", "missing.a", "missing.b", "missing.c"), at)
	if err := state.SaveFormatChanges(dir, f); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printAppFormat(&out, appFormatOf(dir, at.Add(time.Hour)))
	doctorAppFormat(&r, dir, at.Add(time.Hour))
	if len(r.Checks) != 2 || r.Checks[0].Status != "warning" {
		t.Fatalf("%+v", r.Checks)
	}
	for _, want := range []string{
		"BB 0.52.0 changed what it sends: no longer sends thread.status; sends errorInfo.httpStatusCode as string.",
		"Codex changed what it sends: no longer sends a; no longer sends b; no longer sends c; 1 more.",
	} {
		if !strings.Contains(out.String(), want) || !strings.Contains(r.Checks[0].Message+r.Checks[1].Message, want) {
			t.Errorf("no %q in:\n%s\n%+v", want, out.String(), r.Checks)
		}
	}
	if appFormatOf(dir, at.Add(state.FormatChangeShown)) != nil {
		t.Error("a change not seen for a week is still shown")
	}
	if err := os.WriteFile(filepath.Join(dir, state.FormatChangesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	r = doctorReport{}
	printAppFormat(&out, appFormatOf(dir, at))
	if doctorAppFormat(&r, dir, at); !strings.Contains(out.String(), "could not be read") || len(r.Checks) != 1 || r.Checks[0].Status != "unavailable" {
		t.Fatalf("%s %+v", out.String(), r.Checks)
	}
}

func TestOneNoticePerAppAndChangedFields(t *testing.T) {
	loop := func(key, version string, first time.Time, keys ...string) dockLoop {
		l := noticeLoop(key, "example-"+key)
		f := &state.FormatChanges{}
		f.Record("codex", version, formatShapes("codex_events", keys...), first)
		l.FormatChanges = f.Changes
		return l
	}
	told := func(loops ...dockLoop) []panelNotice {
		var out []panelNotice
		for _, n := range reportNotices(loops, nil, noticeNow) {
			if n.Kind == noticeAppFormat {
				out = append(out, n)
			}
		}
		return out
	}
	const usage, end = "missing.turn.completed.usage", "missing.turn.completed"
	hour := func(n int) time.Time { return noticeNow.Add(-time.Duration(n) * time.Hour) }
	archived := loop("l4", "9.9.9", noticeNow, usage)
	archived.State = "archived"
	before := told(loop("l1", "1.2.3", hour(3), usage))
	got := told(loop("l1", "1.2.3", hour(3), usage), loop("l2", "1.3.0", hour(1), usage), loop("l3", "", hour(2), usage), archived)
	if len(before) != 1 || len(got) != 1 || got[0].ID != before[0].ID || !got[0].Since.Equal(hour(3)) || got[0].Loop != "" {
		t.Fatalf("%+v, then %+v", before, got)
	}
	if want := "Codex 1.3.0 changed what it sends: no longer sends turn.completed.usage. Looptender may misread it."; got[0].Text != want {
		t.Errorf("%q, want %q", got[0].Text, want)
	}
	more := told(loop("l1", "1.2.3", hour(3), usage), loop("l2", "1.3.0", hour(1), usage, end))
	if len(more) != 1 || more[0].ID == before[0].ID || !strings.Contains(more[0].Text, "Codex 1.3.0") {
		t.Fatalf("one more field: %+v", more)
	}
	if apart := told(loop("l1", "1.2.3", hour(3), usage), loop("l2", "1.3.0", hour(1), end)); len(apart) != 2 || apart[0].ID == apart[1].ID {
		t.Fatalf("other fields: %+v", apart)
	}
}
