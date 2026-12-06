//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

// ownTimingSwitch points the switch at a file of the test's own.
func ownTimingSwitch(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.TimingSwitchFileName)
	old := config.TimingSwitchPath
	config.TimingSwitchPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { config.TimingSwitchPath = old })
	return path
}

// U13: off from anywhere, recorded with who and when; on only from a
// person's ordinary terminal; a dry run writes nothing.
func TestTimingSwitchCommand(t *testing.T) {
	path := ownTimingSwitch(t)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
	code, out, errs := runMain("timing", "off", "--dry-run")
	if code != exitOK || !strings.Contains(out, "Turn timing off for every loop on this device, as person.") || !strings.Contains(out, "Dry run: nothing written.") {
		t.Fatalf("dry run: %d %s %s", code, out, errs)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a dry run wrote the switch: %v", err)
	}
	// An agent may turn it off, as it may pause.
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if code, out, errs = runMain("timing", "off"); code != exitOK || !strings.Contains(out, "Done.") {
		t.Fatalf("off: %d %s %s", code, out, errs)
	}
	s, err := config.LoadTimingSwitch(path)
	if err != nil || !s.Off || s.By != "thread thr_example_agent" || s.At.IsZero() || len(s.History) != 1 {
		t.Fatalf("recorded: %+v %v", s, err)
	}
	if h := s.History[0]; h.From != "on" || h.Caller != "bb_thread" || h.Via != "command" {
		t.Fatalf("change record: %+v", h)
	}
	if code, out, _ = runMain("timing", "off"); code != exitOK || !strings.Contains(out, "already off") {
		t.Fatalf("again: %d %s", code, out)
	}
	// It may not turn it back on; neither may a supervised process.
	if code, _, errs = runMain("timing", "on"); code != exitUsage || !strings.Contains(errs, timingPersonOnly) {
		t.Fatalf("on from a thread: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "/private/example/state")
	if code, _, errs = runMain("timing", "on"); code != exitUsage || !strings.Contains(errs, timingPersonOnly) {
		t.Fatalf("on from a supervised process: %d %s", code, errs)
	}
	if s, _ := config.LoadTimingSwitch(path); !s.Off {
		t.Fatal("a refused on changed the switch")
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	if code, out, errs = runMain("timing", "on", "--json"); code != exitOK {
		t.Fatalf("on: %d %s %s", code, out, errs)
	}
	var v timingSwitchOut
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Switch != "on" || v.By != "person" || v.Outcome != "changed" {
		t.Fatalf("on json: %v %s", err, out)
	}
	if s, _ := config.LoadTimingSwitch(path); s.Off || len(s.History) != 2 || s.History[1].From != "off" || s.History[1].Caller != "person" {
		t.Fatalf("after on: %+v", s)
	}
	// show lists the changes newest first, by kind of caller, never the thread.
	code, out, _ = runMain("timing", "show")
	if code != exitOK || !strings.Contains(out, "timing switch off → on by a person\n") || !strings.Contains(out, "timing switch on → off by a BB thread\n") || strings.Contains(out, "thr_example_agent") ||
		strings.Index(out, "off → on") > strings.Index(out, "on → off") {
		t.Fatalf("show: %d %s", code, out)
	}
	if code, _, _ = runMain("timing", "sideways"); code != exitUsage {
		t.Fatalf("unknown subcommand: %d", code)
	}
}

// With the switch off, a loop whose own timing is on still validates, and
// status, validate and timing show say timing is off by the switch and that
// the loop's own setting is kept.
func TestTimingSwitchOffIsSaid(t *testing.T) {
	path := ownTimingSwitch(t)
	f := newFixture(t)
	cfg, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(cfg)+timingYAML, 0o600)
	if _, err := config.SetTimingSwitch(path, true, config.TimingChanger{By: "person", Caller: "person", Via: "command"}, time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	want := "timing: off on this device by the owner's timing switch (looptender timing on turns it back on); this loop's own setting stays on and applies again then"
	for _, cmd := range []string{"validate", "status"} {
		if code, out, errs := f.run(cmd); code != exitOK || !strings.Contains(out, want) || strings.Contains(out, "small paid probes") {
			t.Fatalf("%s: %d %s %s", cmd, code, out, errs)
		}
	}
	// status previews no timing decision while the switch is off.
	var st statusOut
	if _, out, _ := f.run("status", "--json"); json.Unmarshal([]byte(out), &st) != nil || st.TimingWould != nil {
		t.Fatalf("status previews timing with the switch off: %s", out)
	}
	code, out, errs := runMain("timing", "show", "-c", f.cfg)
	if code != exitOK || !strings.Contains(out, "Timing on this device: off, turned off by person") || !strings.Contains(out, "own setting on, so timing does not act for it; reserve 0%") {
		t.Fatalf("show: %d %s %s", code, out, errs)
	}
}

// U10: set --reserve changes loop.timing.reserve alone, keeping comments;
// previews with --dry-run; 0% removes the key; refuses a bad value and a
// loop with no timing section.
func TestTimingSetReserve(t *testing.T) {
	f := newFixture(t)
	base, _ := os.ReadFile(f.cfg)
	with := string(base) + timingYAML + "    # fictional: kept for the person\n    min_on_step: 3h\n"
	write(t, f.cfg, with, 0o600)

	code, out, errs := runMain("timing", "set", "-c", f.cfg, "--reserve", "15%", "--dry-run")
	if code != exitOK || !strings.Contains(out, "timing reserve 0% → 15%") || !strings.Contains(out, "Dry run: nothing written.") {
		t.Fatalf("dry run: %d %s %s", code, out, errs)
	}
	if got, _ := os.ReadFile(f.cfg); string(got) != with {
		t.Fatal("a dry run changed the configuration")
	}
	if code, out, errs = runMain("timing", "set", "-c", f.cfg, "--reserve", "15%"); code != exitOK || !strings.Contains(out, "Done.") {
		t.Fatalf("set: %d %s %s", code, out, errs)
	}
	got, _ := os.ReadFile(f.cfg)
	if !strings.Contains(string(got), "reserve: 0.15") || !strings.Contains(string(got), "# fictional: kept for the person") {
		t.Fatalf("written:\n%s", got)
	}
	if cfg := loadFixture(t, f.cfg); cfg.Loop.Timing.Reserve != 0.15 || cfg.Loop.Timing.MinOnStep.Duration.Hours() != 3 {
		t.Fatalf("loaded: %+v", cfg.Loop.Timing)
	}
	if code, out, _ = runMain("timing", "set", "-c", f.cfg, "--reserve", "0.15"); code != exitOK || !strings.Contains(out, "already 15%") {
		t.Fatalf("unchanged: %d %s", code, out)
	}
	stateDir := loadFixture(t, f.cfg).Loop.StateDir
	changes := func() []config.TimingReserveChange {
		t.Helper()
		r, err := config.LoadTimingReserveChanges(stateDir)
		if err != nil {
			t.Fatal(err)
		}
		return r.Changes
	}
	if c := changes(); len(c) != 1 || c[0].From != 0 || c[0].To != 0.15 || c[0].Caller != "person" || c[0].Via != "command" || c[0].At.IsZero() {
		t.Fatalf("recorded: %+v", c)
	}
	// Lowering it is a person's: refused from a BB thread, which may raise it.
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if code, _, errs = runMain("timing", "set", "-c", f.cfg, "--reserve", "5%"); code != exitUsage || !strings.Contains(errs, "only a person") {
		t.Fatalf("lowered from a thread: %d %s", code, errs)
	}
	if loadFixture(t, f.cfg).Loop.Timing.Reserve != 0.15 || len(changes()) != 1 {
		t.Fatal("a refused lowering changed the reserve or its record")
	}
	t.Setenv("BB_THREAD_ID", "")
	if code, _, _ = runMain("timing", "set", "-c", f.cfg, "--reserve", "0%"); code != exitOK {
		t.Fatalf("to 0%%: %d", code)
	}
	if got, _ := os.ReadFile(f.cfg); strings.Contains(string(got), "reserve") || loadFixture(t, f.cfg).Loop.Timing.Reserve != 0 {
		t.Fatalf("0%% kept the key:\n%s", got)
	}
	if c := changes(); len(c) != 2 || c[1].From != 0.15 || c[1].To != 0 {
		t.Fatalf("second change: %+v", c)
	}
	if code, out, _ = runMain("timing", "show", "-c", f.cfg); code != exitOK || !strings.Contains(out, "reserve 15% → 0% by a person\n") || !strings.Contains(out, "reserve 0% → 15% by a person\n") {
		t.Fatalf("show: %d %s", code, out)
	}
	for _, bad := range []string{"15", "100%", "-5%", "lots", ""} {
		if code, _, _ = runMain("timing", "set", "-c", f.cfg, "--reserve", bad); code != exitUsage {
			t.Errorf("%q: %d", bad, code)
		}
	}
	write(t, f.cfg, string(base), 0o600)
	if code, _, errs = runMain("timing", "set", "-c", f.cfg, "--reserve", "15%"); code != exitUsage || !strings.Contains(errs, "no loop.timing section") {
		t.Fatalf("no timing section: %d %s", code, errs)
	}
	if got, _ := os.ReadFile(f.cfg); string(got) != string(base) {
		t.Fatal("a refused set changed the configuration")
	}
}

func TestParseReserve(t *testing.T) {
	for in, want := range map[string]float64{"15%": 0.15, "0%": 0, "0.15": 0.15, " 12.5% ": 0.125, "0": 0, "99%": 0.99, "14.3%": 0.143} {
		if got, err := parseReserve(in); err != nil || got != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"15", "1", "100%", "-1%", "NaN%", "x"} {
		if _, err := parseReserve(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

// The direction of a reserve change, and so who may make it, is judged
// against the bytes apply writes over. A reserve saved by someone else after
// the configuration was loaded makes the review refuse, so a non-person
// "raise" from 10% to 20% cannot write 20% over a person's 30%. A raise on
// the bytes as loaded still passes.
func TestTimingReserveReviewRefusesAChangedFile(t *testing.T) {
	f := newFixture(t)
	base, _ := os.ReadFile(f.cfg)
	write(t, f.cfg, string(base)+timingYAML+"    reserve: 0.1\n", 0o600)
	cfg := loadFixture(t, f.cfg)
	if r, ref := reviewTimingReserve(cfg, 0.2, false); ref != nil || r.out.Outcome != "preview" {
		t.Fatalf("a permitted raise was refused: %+v %+v", r, ref)
	}
	write(t, f.cfg, string(base)+timingYAML+"    reserve: 0.3\n", 0o600)
	for _, person := range []bool{false, true} {
		if r, ref := reviewTimingReserve(cfg, 0.2, person); ref == nil || ref.code != exitSkipped || !strings.Contains(ref.text, "changed since it was read") {
			t.Fatalf("person %v: a stale review was offered: %+v %+v", person, r, ref)
		}
	}
	if got := loadFixture(t, f.cfg).Loop.Timing.Reserve; got != 0.3 {
		t.Fatalf("reserve %v", got)
	}
	// Read again, the same request is a lowering and a person's.
	if _, ref := reviewTimingReserve(loadFixture(t, f.cfg), 0.2, false); ref == nil || !strings.Contains(ref.text, "only a person") {
		t.Fatalf("a non-person lowering: %+v", ref)
	}
}
