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

func TestOneNoticePerAppVersionAcrossLoops(t *testing.T) {
	loop := func(key, version string, first time.Time) dockLoop {
		l := noticeLoop(key, "example-"+key)
		f := &state.FormatChanges{}
		f.Record("codex", version, formatShapes("codex_events", "missing.turn.completed.usage"), first)
		l.FormatChanges = f.Changes
		return l
	}
	archived := loop("l4", "9.9.9", noticeNow)
	archived.State = "archived"
	loops := []dockLoop{loop("l1", "1.2.3", noticeNow), loop("l2", "1.2.3", noticeNow.Add(-time.Hour)), loop("l3", "1.3.0", noticeNow), archived}
	got := map[string]panelNotice{}
	for _, n := range reportNotices(loops, nil, noticeNow) {
		if n.Kind == noticeAppFormat {
			got[n.ID] = n
		}
	}
	n := got["app_format.codex.1.2.3"]
	if len(got) != 2 || got["app_format.codex.1.3.0"].ID == "" || !n.Since.Equal(noticeNow.Add(-time.Hour)) || n.Loop != "" || strings.Contains(n.Text, "example-") {
		t.Fatalf("%+v", got)
	}
	if want := "Codex 1.2.3 changed what it sends: no longer sends turn.completed.usage. Looptender may misread it."; n.Text != want {
		t.Errorf("%q, want %q", n.Text, want)
	}
}
