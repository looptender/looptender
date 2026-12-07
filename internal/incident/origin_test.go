package incident

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPanelOriginIsAnOperationValueOlderReadersNormalise(t *testing.T) {
	dir := t.TempDir()
	on, paused := &Controls{Enabled: true}, &Controls{Enabled: true, Paused: true}
	for _, op := range []string{"panel_pause", "panel_stop", "panel_resume", "pause"} {
		if err := Append(dir, Record{Kind: "control", CheckStartedAt: time.Now().UTC(), ControlBefore: on, ControlAfter: paused, ControlChange: &ControlChange{Operation: op, SaveObservedAt: time.Now().UTC()}}); err != nil {
			t.Fatal(err)
		}
	}
	j, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"panel_pause", "panel_stop", "panel_resume", "pause"} {
		if got := j.Records[i].ControlChange.Operation; got != want {
			t.Errorf("record %d: %q", i, got)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	var old Journal
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&old); err != nil {
		t.Fatalf("an older strict decoder refused the journal: %v", err)
	}
	before := []string{"enable", "disable", "pause", "resume", "stop", "complete", "await-user", "start", "daemon_takeover", "transfer_begin", "transfer_finish"}
	for i, want := range []string{"unavailable", "unavailable", "unavailable", "pause"} {
		r := old.Records[i]
		if got := oneOf(r.ControlChange.Operation, "unavailable", before...); got != want || r.ControlAfter == nil || !r.ControlAfter.Paused {
			t.Errorf("record %d read by an older binary: %q %+v", i, got, r.ControlAfter)
		}
	}
	if err := Append(dir, Record{Kind: "control", CheckStartedAt: time.Now().UTC(), ControlBefore: on, ControlAfter: on, ControlChange: &ControlChange{Operation: "panel_enable", SaveObservedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	if j, err = Load(dir); err != nil || j.Records[len(j.Records)-1].ControlChange.Operation != "unavailable" {
		t.Errorf("%v %q", err, j.Records[len(j.Records)-1].ControlChange.Operation)
	}
}

func TestTelegramOriginIsAnOperationValueOlderReadersNormalise(t *testing.T) {
	dir := t.TempDir()
	on, paused := &Controls{Enabled: true}, &Controls{Enabled: true, Paused: true}
	for _, op := range []string{"telegram_pause", "telegram_stop", "telegram_resume"} {
		if err := Append(dir, Record{Kind: "control", CheckStartedAt: time.Now().UTC(), ControlBefore: on, ControlAfter: paused, ControlChange: &ControlChange{Operation: op, SaveObservedAt: time.Now().UTC()}}); err != nil {
			t.Fatal(err)
		}
	}
	j, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"telegram_pause", "telegram_stop", "telegram_resume"} {
		if got := j.Records[i].ControlChange.Operation; got != want {
			t.Errorf("record %d: got %q, want %q", i, got, want)
		}
	}
	if err := Append(dir, Record{Kind: "control", CheckStartedAt: time.Now().UTC(), ControlBefore: on, ControlAfter: on, ControlChange: &ControlChange{Operation: "telegram_enable", SaveObservedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	if j, err = Load(dir); err != nil || j.Records[len(j.Records)-1].ControlChange.Operation != "unavailable" {
		t.Errorf("telegram_enable: err=%v got=%q", err, j.Records[len(j.Records)-1].ControlChange.Operation)
	}
}
