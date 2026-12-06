package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// No test reads the person's real switch.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "timing-switch-")
	if err != nil {
		panic(err)
	}
	TimingSwitchPath = func() (string, error) { return filepath.Join(dir, "absent", TimingSwitchFileName), nil }
	EffortCeilingPath = func() (string, error) { return filepath.Join(dir, "absent", EffortCeilingFileName), nil }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func useTimingSwitch(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), TimingSwitchFileName)
	old := TimingSwitchPath
	TimingSwitchPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { TimingSwitchPath = old })
	return path
}

var (
	personCommand = TimingChanger{By: "person", Caller: "person", Via: "command"}
	personPanel   = TimingChanger{By: "person", Caller: "person", Via: "panel"}
)

func TestTimingSwitchFile(t *testing.T) {
	for _, bad := range []TimingChanger{{By: "person", Caller: "someone", Via: "command"}, {By: "person", Caller: "person", Via: "phone"}} {
		if _, err := SetTimingSwitch(filepath.Join(t.TempDir(), "s.json"), true, bad, time.Now()); err == nil {
			t.Fatalf("a change by %+v was saved", bad)
		}
	}
	path := useTimingSwitch(t)
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	if s, err := LoadTimingSwitch(path); err != nil || s.Off {
		t.Fatalf("no file is on: %+v %v", s, err)
	}
	if _, err := SetTimingSwitch(path, true, TimingChanger{Caller: "person", Via: "command"}, at); err == nil {
		t.Fatal("a change with no one making it was saved")
	}
	s, err := SetTimingSwitch(path, true, TimingChanger{By: "thread thr_example", Caller: "bb_thread", Via: "command"}, at)
	if err != nil || !s.Off || s.By != "thread thr_example" || !s.At.Equal(at) || len(s.History) != 1 || s.History[0] != (TimingSwitchChange{Off: true, From: "on", By: "thread thr_example", At: at, Caller: "bb_thread", Via: "command"}) {
		t.Fatalf("off: %+v %v", s, err)
	}
	s, err = SetTimingSwitch(path, false, personPanel, at.Add(time.Hour))
	if err != nil || s.Off || s.By != "person" || len(s.History) != 2 || !s.History[0].Off || s.History[1].Off || s.History[1].From != "off" || s.History[1].Via != "panel" {
		t.Fatalf("on: %+v %v", s, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", info, err)
	}
	for i := range TimingSwitchHistoryLimit + 5 {
		if s, err = SetTimingSwitch(path, i%2 == 0, personCommand, at.Add(time.Duration(i+2)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.History) != TimingSwitchHistoryLimit || !s.History[len(s.History)-1].At.Equal(s.At) {
		t.Fatalf("history kept %d, newest %v", len(s.History), s.History[len(s.History)-1])
	}
	// An unreadable file: on leaves it, off replaces it.
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTimingSwitch(path); err != ErrTimingSwitchUnreadable {
		t.Fatalf("unreadable: %v", err)
	}
	if _, err := SetTimingSwitch(path, false, personCommand, at); err == nil {
		t.Fatal("on replaced an unreadable switch")
	}
	if s, err := SetTimingSwitch(path, true, personCommand, at); err != nil || !s.Off || len(s.History) != 1 || s.History[0].From != "unreadable" {
		t.Fatalf("off over an unreadable switch: %+v %v", s, err)
	}
}

// Load reads the switch: off or unreadable keeps timing from acting, and the
// loop's own setting, and its validation, stay as written.
func TestLoadAppliesTheOwnerTimingSwitch(t *testing.T) {
	path := useTimingSwitch(t)
	cfgPath := writeTimingConfig(t, "    reserve: 0.15\n")
	load := func() *Config {
		t.Helper()
		c, err := Load(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := load(); !c.Loop.TimingActive() || c.Loop.TimingOwnerOff() || c.Loop.Timing.Reserve != 0.15 {
		t.Fatalf("no switch: %+v", c.Loop.OwnerTiming)
	}
	if _, err := SetTimingSwitch(path, true, personCommand, time.Now()); err != nil {
		t.Fatal(err)
	}
	c := load()
	if c.Loop.TimingActive() || !c.Loop.TimingOn() || !c.Loop.Timing.Enabled || !c.Loop.TimingOwnerOff() {
		t.Fatalf("switch off: active %v, own %v", c.Loop.TimingActive(), c.Loop.TimingOn())
	}
	ts := c.TimingSummary()
	if ts == nil || !ts.OwnerOff || ts.ProbesPerWeek != 0 || !strings.Contains(ts.Collecting, "off on this device by the owner's timing switch") {
		t.Fatalf("summary: %+v", ts)
	}
	if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := load(); c.Loop.TimingActive() || !c.Loop.OwnerTiming.Unreadable || !strings.Contains(c.TimingSummary().Collecting, "cannot be read") {
		t.Fatalf("unreadable switch: %+v", c.Loop.OwnerTiming)
	}
	// Parse, used to compare edits, never reads the switch.
	raw, _ := os.ReadFile(cfgPath)
	if p, err := Parse(raw); err != nil || p.Loop.OwnerTiming != (OwnerTiming{}) {
		t.Fatalf("parse: %+v %v", p, err)
	}
}

func TestTimingReserveValidation(t *testing.T) {
	for _, c := range []struct {
		line string
		ok   bool
	}{
		{"", true}, {"    reserve: 0\n", true}, {"    reserve: 0.15\n", true}, {"    reserve: 0.99\n", true},
		{"    reserve: 1\n", false}, {"    reserve: -0.1\n", false}, {"    reserve: .nan\n", false}, {"    reserve: 15\n", false},
	} {
		_, err := Load(writeTimingConfig(t, c.line))
		if (err == nil) != c.ok || err != nil && !strings.Contains(err.Error(), "loop.timing.reserve") {
			t.Errorf("%q: %v", c.line, err)
		}
	}
	if got := ReservePercent(0.15); got != "15%" {
		t.Errorf("percent %q", got)
	}
	if got := ReservePercent(0.125); got != "12.5%" {
		t.Errorf("percent %q", got)
	}
}

// writeTimingConfig writes a fictional loop with timing on and a fallbacks
// file, with extra lines added to loop.timing.
func writeTimingConfig(t *testing.T, extra string) string {
	t.Helper()
	dir := t.TempDir()
	fb := "version: 1\ncandidates:\n  - id: example-other\n    adapter: bb\n    provider: claude-code\n    group: claude-account-b\n    bb: {thread: thr_example456}\n"
	if err := os.WriteFile(filepath.Join(dir, "fallbacks.yaml"), []byte(fb), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "looptender.yaml")
	if err := os.WriteFile(path, []byte(timingValid+extra), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Each reserve change is kept with from, to, who and how; the newest
// TimingReserveHistoryLimit stay, and an unreadable record is replaced
// rather than stopping the next change from being recorded.
func TestTimingReserveChanges(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	if r, err := LoadTimingReserveChanges(dir); err != nil || len(r.Changes) != 0 {
		t.Fatalf("no file: %+v %v", r, err)
	}
	for _, bad := range []struct {
		from, to float64
		who      TimingChanger
	}{{0, 1, personCommand}, {-0.1, 0.1, personCommand}, {0, 0.1, TimingChanger{By: "x", Caller: "robot", Via: "command"}}} {
		if RecordTimingReserveChange(dir, bad.from, bad.to, bad.who, at) == nil {
			t.Fatalf("recorded %+v", bad)
		}
	}
	agent := TimingChanger{By: "thread thr_example", Caller: "bb_thread", Via: "panel"}
	if err := RecordTimingReserveChange(dir, 0, 0.15, agent, at); err != nil {
		t.Fatal(err)
	}
	r, err := LoadTimingReserveChanges(dir)
	if err != nil || len(r.Changes) != 1 || r.Changes[0] != (TimingReserveChange{From: 0, To: 0.15, By: "thread thr_example", Caller: "bb_thread", Via: "panel", At: at}) {
		t.Fatalf("recorded: %+v %v", r, err)
	}
	if info, err := os.Stat(filepath.Join(dir, TimingReserveChangesName)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", info, err)
	}
	for i := range TimingReserveHistoryLimit + 3 {
		if err := RecordTimingReserveChange(dir, 0.15, float64(i%9)/10, personCommand, at.Add(time.Duration(i+1)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if r, _ = LoadTimingReserveChanges(dir); len(r.Changes) != TimingReserveHistoryLimit || r.Changes[0].Caller != "person" {
		t.Fatalf("kept %d: %+v", len(r.Changes), r.Changes[0])
	}
	if err := os.WriteFile(filepath.Join(dir, TimingReserveChangesName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTimingReserveChanges(dir); err != ErrTimingReserveChangesUnreadable {
		t.Fatalf("unreadable: %v", err)
	}
	if err := RecordTimingReserveChange(dir, 0.2, 0.1, personCommand, at); err != nil {
		t.Fatal(err)
	}
	if r, err = LoadTimingReserveChanges(dir); err != nil || len(r.Changes) != 1 {
		t.Fatalf("after unreadable: %+v %v", r, err)
	}
}
