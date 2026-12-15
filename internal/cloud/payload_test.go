package cloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

var testLoopSecret = bytes.Repeat([]byte{7}, 32)

const testDeviceID = "0b5c7e1a-4f2d-4c3b-9a8e-1f2e3d4c5b6a"

func fullSnapshot(t *testing.T) Snapshot {
	t.Helper()
	raw, err := os.ReadFile("testdata/full-snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func buildBody(t *testing.T, m Masking) []byte {
	t.Helper()
	p, err := Build(fullSnapshot(t), Device{ID: testDeviceID, Name: "Fictional Laptop", OS: "darwin", LoopSecret: testLoopSecret}, m, time.Date(2026, 12, 13, 10, 0, 1, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	body, err := Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestPayloadNeverCarriesAFieldOutsideTheList(t *testing.T) {
	for _, m := range []Masking{MaskCounts, MaskOrdinal, MaskNames} {
		body := buildBody(t, m)
		for _, secret := range []string{"SECRET", "/Users/", "fictional-person", "example.com", "thr_", "loop-key-", "alpha-internal", "Fictional-Lark", "6402917358146", "[1m]", "/tmp", "acme-internal"} {
			if bytes.Contains(body, []byte(secret)) {
				t.Errorf("masking %s: payload carries %q:\n%s", m, secret, body)
			}
		}
		if err := PushFields().Check(body); err != nil {
			t.Errorf("masking %s: %v", m, err)
		}
	}
}

func TestMaskingLevels(t *testing.T) {
	var counts, masked, names Payload
	for m, dst := range map[Masking]*Payload{MaskCounts: &counts, MaskOrdinal: &masked, MaskNames: &names} {
		if err := json.Unmarshal(buildBody(t, m), dst); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []Masking{MaskCounts, MaskOrdinal} {
		if body := buildBody(t, m); bytes.Contains(bytes.ToLower(body), []byte("acme")) || bytes.Contains(body, []byte("Beta")) || bytes.Contains(body, []byte("Fictional Laptop")) {
			t.Fatalf("masking %s sends a name:\n%s", m, body)
		}
	}
	if counts.Loops != nil || counts.Device.DeviceName != "Device 1" || counts.Summary.Loops != 2 {
		t.Fatalf("counts only: %+v", counts)
	}
	if masked.Device.DeviceName != "Device 1" || masked.Loops[0].Name != "Loop 1" || masked.Loops[0].Lanes[0].Title != "Lane 1" {
		t.Fatalf("masked: %+v", masked)
	}
	if names.Loops[0].Model != "claude-opus-5-5" {
		t.Fatalf("the model is sent only at names: %+v", names.Loops[0])
	}
	if names.Device.DeviceName != "Fictional Laptop" || names.Loops[0].Name != "Acme Client Corp rollout" || names.Loops[1].Name != "Beta loop" {
		t.Fatalf("names: %+v", names.Loops)
	}
	if names.Loops[0].Lanes[0].Title != "Fix the acme login lane" || names.Loops[0].Lanes[1].Title != "Second lane" || names.Loops[1].Lanes[0].Title != "Lane 7" {
		t.Fatalf("names lanes: %+v", names.Loops)
	}
	a, b := masked.Loops[0], masked.Loops[1]
	if a.Hold == nil || a.Hold.Kind != "waiting" || a.Hold.Waiting != "asked" || a.Hold.By != "agent" || a.Hold.Since != "2026-12-13T09:30:00Z" {
		t.Fatalf("hold: %+v", a.Hold)
	}
	if a.Provider != "claude-code" || a.Model != "" || a.Sends == nil || a.Sends.Max != 40 {
		t.Fatalf("loop: %+v", a)
	}
	if b.State != "other" || b.Supervisor != "other" || b.Provider != "codex" || b.Model != "" || b.Hold != nil {
		t.Fatalf("unknown values must fall back, not pass through: %+v", b)
	}
	if a.Lanes[1].State != "other" {
		t.Fatalf("lane state: %+v", a.Lanes[1])
	}
	if masked.Device.Build != "other" {
		t.Fatalf("a build label with a path must not be sent: %q", masked.Device.Build)
	}
	if a.LoopRef != LoopRef(testLoopSecret, "loop-key-alpha") || len(a.LoopRef) != 64 {
		t.Fatalf("loopRef: %q", a.LoopRef)
	}
}

func TestLoopRefDependsOnTheDeviceSecret(t *testing.T) {
	other := bytes.Repeat([]byte{8}, 32)
	if LoopRef(testLoopSecret, "k") == LoopRef(other, "k") {
		t.Fatal("loopRef must differ between devices")
	}
	if _, err := Build(Snapshot{}, Device{ID: testDeviceID}, MaskOrdinal, time.Now()); !errors.Is(err, ErrNoLoopSecret) {
		t.Fatalf("no secret: %v", err)
	}
}

func TestFieldListRefusesAnythingElse(t *testing.T) {
	good := buildBody(t, MaskOrdinal)
	if err := PushFields().Check(good); err != nil {
		t.Fatalf("control: the built payload must pass: %v", err)
	}
	cases := map[string]string{
		"extra top-level field": `,"transcript":"x"}`,
	}
	for name, tail := range cases {
		bad := append(bytes.Clone(bytes.TrimSuffix(good, []byte("}"))), []byte(tail)...)
		if err := PushFields().Check(bad); !errors.Is(err, ErrOutsideFieldList) {
			t.Errorf("%s: %v", name, err)
		}
	}
	mutate := func(edit func(m map[string]any)) []byte {
		var m map[string]any
		_ = json.Unmarshal(good, &m)
		edit(m)
		b, _ := json.Marshal(m)
		return b
	}
	loop := func(m map[string]any) map[string]any { return m["loops"].([]any)[0].(map[string]any) }
	for name, b := range map[string][]byte{
		"extra loop field":   mutate(func(m map[string]any) { loop(m)["path"] = "/x" }),
		"extra lane field":   mutate(func(m map[string]any) { loop(m)["lanes"].([]any)[0].(map[string]any)["reason"] = "x" }),
		"extra device field": mutate(func(m map[string]any) { m["device"].(map[string]any)["hostname"] = "h" }),
		"enum outside list":  mutate(func(m map[string]any) { loop(m)["state"] = "rm -rf" }),
		"name with control":  mutate(func(m map[string]any) { loop(m)["name"] = "a\u0007b" }),
		"name too long":      mutate(func(m map[string]any) { loop(m)["name"] = strings.Repeat("x", 121) }),
		"wrong version":      mutate(func(m map[string]any) { m["schemaVersion"] = 2 }),
		"missing summary":    mutate(func(m map[string]any) { delete(m, "summary") }),
		"time with offset":   mutate(func(m map[string]any) { m["readAt"] = "2026-12-13T10:00:00+01:00" }),
		"count negative":     mutate(func(m map[string]any) { m["summary"].(map[string]any)["loops"] = -1 }),
	} {
		if err := PushFields().Check(b); !errors.Is(err, ErrOutsideFieldList) {
			t.Errorf("%s: want refusal, got %v", name, err)
		}
	}
}

func TestFieldListRefusesKeywordsItDoesNotEnforce(t *testing.T) {
	if _, err := ParseFieldList([]byte(`{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","maxLength":3}}}`)); err != nil {
		t.Fatalf("control: %v", err)
	}
	for name, s := range map[string]string{
		"format":            `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string","maxLength":3,"format":"uri"}}}`,
		"open object":       `{"type":"object","properties":{}}`,
		"additional true":   `{"type":"object","additionalProperties":true}`,
		"unbounded string":  `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"string"}}}`,
		"unbounded array":   `{"type":"object","additionalProperties":false,"properties":{"a":{"type":"array","items":{"type":"boolean"}}}}`,
		"remote ref":        `{"type":"object","additionalProperties":false,"properties":{"a":{"$ref":"https://example.com/x"}}}`,
		"patternProperties": `{"type":"object","additionalProperties":false,"patternProperties":{}}`,
	} {
		if _, err := ParseFieldList([]byte(s)); err == nil {
			t.Errorf("%s: want refusal", name)
		}
	}
}

func TestPayloadOverTheCapIsNotSent(t *testing.T) {
	s := fullSnapshot(t)
	base := s.Loops[0]
	s.Loops = nil
	for i := 0; i < 200; i++ {
		l := base
		l.Key = strings.Repeat("k", i+1)
		l.Name = strings.Repeat("n", 120)
		l.Lanes.Items = nil
		for j := 0; j < 20; j++ {
			l.Lanes.Items = append(l.Lanes.Items, SnapshotLane{Number: j, State: "working", Title: strings.Repeat("t", 120)})
		}
		s.Loops = append(s.Loops, l)
	}
	p, err := Build(s, Device{ID: testDeviceID, OS: "darwin", LoopSecret: testLoopSecret}, MaskNames, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Encode(p); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("want too large, got %v", err)
	}
}

func TestArchivedAndInactiveLoopsAreCountedNotListed(t *testing.T) {
	for _, m := range []Masking{MaskOrdinal, MaskNames} {
		var p Payload
		body := buildBody(t, m)
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal(err)
		}
		if len(p.Loops) != 3 {
			t.Fatalf("masking %s: want the two active loops and the inactive one that needs the person, got %d:\n%s", m, len(p.Loops), body)
		}
		if p.Summary.Inactive != 2 || p.Summary.Archived != 1 {
			t.Fatalf("masking %s: the counts still carry every loop: %+v", m, p.Summary)
		}
		for _, absent := range []string{"Gamma", "Delta", "2026-11-20", "2026-11-21", "failed"} {
			if bytes.Contains(body, []byte(absent)) {
				t.Errorf("masking %s: an archived or inactive loop was listed (%q):\n%s", m, absent, body)
			}
		}
		last := p.Loops[2]
		if !last.NeedsYou || last.Name != map[Masking]string{MaskOrdinal: "Loop 3", MaskNames: "Epsilon stopped loop"}[m] {
			t.Errorf("masking %s: an inactive loop that needs the person is still listed: %+v", m, last)
		}
	}
	keep := SnapshotLoop{State: "archived", NeedsYou: true}
	if Listed(keep) {
		t.Error("an archived loop is never listed, even when it is marked as needing the person")
	}
}

func TestMaskedLoopNumbersStayWithTheirLoop(t *testing.T) {
	names := func(s Snapshot, n *LoopNumbers) map[string]string {
		t.Helper()
		p, err := Build(s, Device{ID: testDeviceID, OS: "darwin", LoopSecret: testLoopSecret, Numbers: n}, MaskOrdinal, time.Date(2026, 12, 13, 10, 0, 1, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, l := range p.Loops {
			out[l.LoopRef] = l.Name
		}
		return out
	}
	ref := func(key string) string { return LoopRef(testLoopSecret, key) }
	var n LoopNumbers
	first := fullSnapshot(t)
	before := names(first, &n)
	if before[ref("loop-key-alpha")] != "Loop 1" || before[ref("loop-key-beta")] != "Loop 2" || before[ref("loop-key-epsilon")] != "Loop 3" {
		t.Fatalf("first numbering: %v", before)
	}
	second := fullSnapshot(t)
	second.Loops[0].Archived = true
	second.Loops = append(second.Loops, SnapshotLoop{Key: "loop-key-zeta", Name: "Zeta", State: "supervising", Supervisor: "answering"})
	after := names(second, &n)
	if _, listed := after[ref("loop-key-alpha")]; listed {
		t.Fatal("the archived loop is no longer listed")
	}
	if after[ref("loop-key-beta")] != "Loop 2" || after[ref("loop-key-epsilon")] != "Loop 3" {
		t.Fatalf("a loop keeps its number when an earlier loop stops being listed: %v", after)
	}
	if after[ref("loop-key-zeta")] != "Loop 4" {
		t.Fatalf("a new loop takes the next number and never an earlier loop's: %v", after)
	}
	third := fullSnapshot(t)
	third.Loops = third.Loops[1:]
	third.Loops = append(third.Loops, SnapshotLoop{Key: "loop-key-eta", Name: "Eta", State: "supervising", Supervisor: "answering"})
	again := names(third, &n)
	if again[ref("loop-key-eta")] != "Loop 5" {
		t.Fatalf("a removed loop's number is not reused: %v", again)
	}
	if _, kept := n.ByRef[ref("loop-key-alpha")]; kept {
		t.Error("a loop gone from the snapshot is forgotten locally")
	}
	var fresh LoopNumbers
	if got := names(fullSnapshot(t), &fresh); got[ref("loop-key-alpha")] != "Loop 1" {
		t.Fatalf("control: positions number a device with no saved numbers: %v", got)
	}
}
