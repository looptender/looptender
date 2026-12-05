//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func (f *fixture) tickAt(at string) map[string]any {
	f.t.Helper()
	code, out, errs := f.run("tick", "--now", at)
	if code != exitOK {
		f.t.Fatalf("tick exit %d: %s %s", code, out, errs)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		f.t.Fatalf("tick output: %v\n%s", err, out)
	}
	return v
}

// A loop that never sets loop.progress.idle_spacing is woken at every check,
// exactly as before, and keeps no spacing record.
func TestIdleSpacingOffWakesEveryCheck(t *testing.T) {
	f := newFixture(t)
	f.run("enable")
	for _, at := range []string{"2026-11-16T12:00:00Z", "2026-11-16T12:05:00Z", "2026-11-16T12:10:00Z"} {
		if r := f.tickAt(at); r["action"] != "wake" || r["reason"] != "idle" {
			t.Fatalf("%s: %v", at, r)
		}
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 3 {
		t.Fatalf("told %d times", n)
	}
	cfg, _ := config.Load(f.cfg)
	st, _ := state.Load(cfg.Loop.StateDir)
	if st.IdleSpacing != nil || len(st.IdleSpacedDays) != 0 {
		t.Fatalf("record kept while off: %+v %+v", st.IdleSpacing, st.IdleSpacedDays)
	}
}

// The case from a live trial: a coordinator idle and waiting on CI, with no
// lanes running. Its previous wake's turn ended with nothing to do and no
// structured fact changed, so the next idle wake is spaced, the wait grows,
// status says when the next is due and why, a control change or a person's
// message wakes it at once, and the counts survive in state.json between
// checks. The fake thread's log records each wake's request and turn, as BB
// does; only typed events are read.
func TestIdleSpacingSpacesUnchangedIdleWakes(t *testing.T) {
	f := newFixture(t)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(raw)+"  progress: {idle_spacing: {first: 10m, max: 2h}}\n", 0o600)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	var events []string
	turn := func(initiator string) {
		n := len(events)
		events = append(events,
			fmt.Sprintf(`{"seq":%d,"type":"client/turn/requested","data":{"initiator":%q}}`, n+1, initiator),
			fmt.Sprintf(`{"seq":%d,"type":"turn/started","data":{}}`, n+2),
			fmt.Sprintf(`{"seq":%d,"type":"turn/completed","data":{"status":"completed"}}`, n+3))
		write(t, filepath.Join(f.bbDir, "thr_primary.log"), "["+strings.Join(events, ",")+"]", 0o600)
	}
	steps := []struct{ at, action string }{
		{"2026-11-16T12:00:00Z", "wake"}, // nothing on record: not spaced
		{"2026-11-16T12:05:00Z", "none"}, // one unchanged wake: waits 10m
		{"2026-11-16T12:10:00Z", "wake"},
		{"2026-11-16T12:20:00Z", "none"}, // two in a row: waits 20m
		{"2026-11-16T12:29:00Z", "none"},
	}
	for _, s := range steps {
		r := f.tickAt(s.at)
		if r["action"] != s.action {
			t.Fatalf("%s: %v", s.at, r)
		}
		if s.action == "wake" {
			turn("user") // the wake's own request and its turn, which ends
		}
		if s.action == "none" && !strings.HasPrefix(r["reason"].(string), "idle; previous idle wakes changed nothing") {
			t.Fatalf("%s: %v", s.at, r)
		}
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 2 {
		t.Fatalf("told %d times", n)
	}
	code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:29:30Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
		t.Fatalf("status: %d %s %s", code, out, errs)
	}
	s := status.IdleSpacing
	want := time.Date(2026, 11, 16, 12, 30, 0, 0, time.UTC)
	if !s.Enabled || s.Wait != "idle_unchanged" || s.NextIdleWakeAt == nil || !s.NextIdleWakeAt.Equal(want) || s.SpacedTotal != 3 || s.Unchanged != 1 ||
		len(s.Days) != 1 || s.Days[0].Day != "2026-11-16" || s.Days[0].Counts["idle_unchanged"] != 3 {
		t.Fatalf("status: %+v", s)
	}
	// The line is judged at the status read time, not the wall clock.
	if code, out, _ := f.run("status", "--now", "2026-11-16T12:29:30Z"); code != exitOK || !strings.Contains(out, "next idle wake due 2026-11-16T12:30:00Z (idle_unchanged") || strings.Contains(out, "now passed") {
		t.Fatalf("status text: %s", out)
	}
	if code, out, _ := f.run("status", "--now", "2026-11-16T12:30:30Z"); code != exitOK || !strings.Contains(out, "now passed, the next check decides") {
		t.Fatalf("status text after the due time: %s", out)
	}
	// Pause and resume are control changes: the next check wakes at once.
	f.run("pause")
	f.run("resume")
	if r := f.tickAt("2026-11-16T12:31:00Z"); r["action"] != "wake" {
		t.Fatalf("after resume: %v", r)
	}
	turn("user")
	cfg, _ := config.Load(f.cfg)
	st, _ := state.Load(cfg.Loop.StateDir)
	if st.IdleSpacing == nil || st.IdleSpacing.Unchanged != 0 || st.IdleSpacing.Wait != "" || st.IdleSpacedTotal() != 3 {
		t.Fatalf("after resume: %+v %+v", st.IdleSpacing, st.IdleSpacedDays)
	}
	// A spaced check sends nothing, so it never spends max_sends.
	if st.SendsRecorded != 3 {
		t.Fatalf("sends recorded %d", st.SendsRecorded)
	}
	if r := f.tickAt("2026-11-16T12:36:00Z"); r["action"] != "none" {
		t.Fatalf("after the resumed wake's turn: %v", r)
	}
	// A person's message, which looptender did not send, starts the spacing
	// over: the next check wakes at once.
	turn("user")
	if r := f.tickAt("2026-11-16T12:37:00Z"); r["action"] != "wake" {
		t.Fatalf("after a person's message: %v", r)
	}
}

// A loop that never sets the key is woken at every check and status says,
// from the record of those wakes, how many followed one that changed nothing
// and how many the rule at its defaults would have made wait. The fake
// thread's log records each wake's request and turn; only typed events are
// read. Nothing is withheld, and a dry-run check adds nothing to the record.
func TestIdleSpacingOffStatusCountsUnchangedWakes(t *testing.T) {
	f := newFixture(t)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	var events []string
	turn := func() {
		n := len(events)
		events = append(events,
			fmt.Sprintf(`{"seq":%d,"type":"client/turn/requested","data":{"initiator":"user"}}`, n+1),
			fmt.Sprintf(`{"seq":%d,"type":"turn/started","data":{}}`, n+2),
			fmt.Sprintf(`{"seq":%d,"type":"turn/completed","data":{"status":"completed"}}`, n+3))
		write(t, filepath.Join(f.bbDir, "thr_primary.log"), "["+strings.Join(events, ",")+"]", 0o600)
	}
	if code, out, _ := f.run("status", "--now", "2026-11-16T11:59:00Z"); code != exitOK || strings.Contains(out, "idle spacing:") {
		t.Fatalf("status before any wake: %s", out)
	}
	for i, at := range []string{"2026-11-16T12:00:00Z", "2026-11-16T12:05:00Z", "2026-11-16T12:10:00Z", "2026-11-16T12:15:00Z", "2026-11-16T12:20:00Z"} {
		if i == 3 {
			turn() // a person's message, which looptender did not send
		}
		if r := f.tickAt(at); r["action"] != "wake" || r["reason"] != "idle" {
			t.Fatalf("%s: %v", at, r)
		}
		turn() // the wake's own request and its turn, which ends
	}
	if code, out, errs := f.run("tick", "--dry-run", "--now", "2026-11-16T12:25:00Z"); code != exitOK {
		t.Fatalf("dry run: %s %s", out, errs)
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 5 {
		t.Fatalf("told %d times", n)
	}
	code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:26:00Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
		t.Fatalf("status: %d %s %s", code, out, errs)
	}
	s := status.IdleSpacing
	// 12:05 waits, 12:10 is let through, 12:15 follows the message, 12:20 waits.
	off := s.WhileOff
	if s.Enabled || s.SpacedTotal != 0 || off == nil || off.Availability != "recorded" || off.Reason != "" || off.Since != "2026-11-16" ||
		*off.Wakes != 5 || *off.Unchanged != 3 || *off.WouldWait != 2 || off.ReplayFirst != "10m0s" || off.ReplayMax != "2h0m0s" ||
		len(off.Days) != 1 || off.Days[0] != (state.IdleRepeatDay{Day: "2026-11-16", Wakes: 5, Unchanged: 3, WouldWait: 2}) {
		t.Fatalf("status: %+v %+v", s, off)
	}
	line := "idle spacing: off; of 5 idle wake(s) counted while idle spacing was off, on UTC days since 2026-11-16, 3 followed one that changed nothing looptender watches; " +
		"progress.idle_spacing at its defaults (first 10m0s, max 2h0m0s) would have made 2 of them wait (an estimate; none was withheld)\n"
	if code, out, _ := f.run("status", "--now", "2026-11-16T12:26:00Z"); code != exitOK || !strings.Contains(out, line) {
		t.Fatalf("status text: %s", out)
	}
}

// A record that cannot be read, or is another version's, is said to be
// unavailable in text and JSON, not shown as no wakes; the check counts
// nothing and leaves the file as it is, and the loop is woken as before.
func TestIdleSpacingOffStatusSaysAnUnreadableRecord(t *testing.T) {
	for name, raw := range map[string]string{
		"malformed":       "{",
		"a later version": `{"version":2,"days":[{"day":"2026-11-16","wakes":9,"unchanged":9,"wouldWait":9}]}`,
		"inconsistent":    `{"version":1,"days":[{"day":"2026-11-16","wakes":1,"unchanged":5}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			if code, _, errs := f.run("enable"); code != exitOK {
				t.Fatal(errs)
			}
			cfg, _ := config.Load(f.cfg)
			path := filepath.Join(cfg.Loop.StateDir, state.IdleRepeatFileName)
			write(t, path, raw, 0o600)
			for _, at := range []string{"2026-11-16T12:00:00Z", "2026-11-16T12:05:00Z"} {
				if r := f.tickAt(at); r["action"] != "wake" {
					t.Fatalf("%s: %v", at, r)
				}
			}
			if b, _ := os.ReadFile(path); string(b) != raw {
				t.Fatalf("file rewritten: %s", b)
			}
			code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:06:00Z")
			var status statusOut
			if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK {
				t.Fatalf("status: %d %s %s", code, out, errs)
			}
			off := status.IdleSpacing.WhileOff
			if off == nil || off.Availability != "unavailable" || off.Reason != "record_unreadable" || off.Wakes != nil || off.Unchanged != nil || off.WouldWait != nil || off.Since != "" || len(off.Days) != 0 {
				t.Fatalf("whileOff: %+v", off)
			}
			line := "idle spacing: off; the record of idle wakes (idle-repeat.json) cannot be read or is not this build's; nothing is counted until it is removed\n"
			if code, out, _ := f.run("status", "--now", "2026-11-16T12:06:00Z"); code != exitOK || !strings.Contains(out, line) || strings.Count(out, "idle spacing:") != 1 {
				t.Fatalf("status text: %s", out)
			}
		})
	}
}

// With the rule on, status shows the rule's own counts and leaves out what
// was counted while it was off.
func TestIdleSpacingOnLeavesOutWhatWasCountedWhileOff(t *testing.T) {
	on := config.Progress{IdleSpacing: &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}}}
	read := idleRepeatRead{Days: []state.IdleRepeatDay{{Day: "2026-11-16", Wakes: 4, Unchanged: 3, WouldWait: 2}}}
	if s := describeIdleSpacing(state.File{}, on, read); !s.Enabled || s.WhileOff != nil {
		t.Fatalf("on: %+v", s)
	}
	if s := describeIdleSpacing(state.File{}, on, idleRepeatRead{Unreadable: true}); s.WhileOff != nil {
		t.Fatalf("on, unreadable: %+v", s.WhileOff)
	}
	if s := describeIdleSpacing(state.File{}, config.Progress{}, read); s.Enabled || s.WhileOff == nil {
		t.Fatalf("off: %+v", s)
	}
}

// status prints one idle spacing line while the rule is off, whatever is on
// record, and none when nothing is.
func TestIdleSpacingOffPrintsOneLine(t *testing.T) {
	spaced := state.File{IdleSpacedDays: []state.IdleSpacedDay{{Day: "2026-11-10", Counts: map[string]int{"idle_unchanged": 3}}}}
	counted := idleRepeatRead{Days: []state.IdleRepeatDay{{Day: "2026-11-16", Wakes: 4}}}
	const wakes = "of 4 idle wake(s) counted while idle spacing was off, on UTC days since 2026-11-16, 0 followed one that changed nothing looptender watches"
	const history = "3 idle wake(s) were spaced while it was on (history)"
	for _, c := range []struct {
		name string
		st   state.File
		read idleRepeatRead
		want string
	}{
		{"nothing on record", state.File{}, idleRepeatRead{}, ""},
		{"spaced history only", spaced, idleRepeatRead{}, "idle spacing: off; " + history + "\n"},
		{"counted while off only", state.File{}, counted, "idle spacing: off; " + wakes + "\n"},
		{"both: one line", spaced, counted, "idle spacing: off; " + wakes + "; " + history + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var b strings.Builder
			printIdleSpacing(&b, describeIdleSpacing(c.st, config.Progress{}, c.read), time.Time{})
			if b.String() != c.want {
				t.Fatalf("got %q", b.String())
			}
		})
	}
}

func TestIdleRepeatText(t *testing.T) {
	for _, c := range []struct {
		name string
		in   idleRepeatRead
		want string
	}{
		{"no wake on record: nothing shown", idleRepeatRead{}, ""},
		{"a day with no wake: nothing shown", idleRepeatRead{Days: []state.IdleRepeatDay{{Day: "2026-11-16"}}}, ""},
		{"a record that cannot be read: said, with no count", idleRepeatRead{Unreadable: true},
			"the record of idle wakes (idle-repeat.json) cannot be read or is not this build's; nothing is counted until it is removed"},
		{"wakes, none unchanged: no estimate", idleRepeatRead{Days: []state.IdleRepeatDay{{Day: "2026-11-16", Wakes: 4}}},
			"of 4 idle wake(s) counted while idle spacing was off, on UTC days since 2026-11-16, 0 followed one that changed nothing looptender watches"},
		{"days are added", idleRepeatRead{Days: []state.IdleRepeatDay{{Day: "2026-11-15", Wakes: 4, Unchanged: 3, WouldWait: 2}, {Day: "2026-11-16", Wakes: 6, Unchanged: 2}}},
			"of 10 idle wake(s) counted while idle spacing was off, on UTC days since 2026-11-15, 5 followed one that changed nothing looptender watches; " +
				"progress.idle_spacing at its defaults (first 10m0s, max 2h0m0s) would have made 2 of them wait (an estimate; none was withheld)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := describeIdleRepeat(c.in)
			if (r == nil) != (c.want == "") {
				t.Fatalf("status %+v", r)
			}
			if r != nil && idleRepeatText(r) != c.want {
				t.Fatalf("text %q", idleRepeatText(r))
			}
		})
	}
}

// idle_spacing.hold_after through the built command: after one idle wake
// that changed nothing, the wake that would follow is replaced by a hold for
// a person. status says why and what resume does, the history gives the
// check its own cause, and resume wakes the session at the next check.
func TestIdleSpacingHoldAfterHoldsAndResumeWakes(t *testing.T) {
	f := newFixture(t)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	// hold_after needs a tracked repository: without one validate refuses it.
	write(t, f.cfg, string(raw)+"  progress: {idle_spacing: {first: 10m, max: 2h, hold_after: 1}}\n", 0o600)
	if code, _, errs := f.run("validate"); code == exitOK || !strings.Contains(errs, "loop.progress.idle_spacing.hold_after needs loop.progress.repositories") {
		t.Fatalf("validate without repositories: %d %s", code, errs)
	}
	repo := filepath.Join(f.dir, "example-repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "commit.gpgsign=false", "commit", "--allow-empty", "-q", "-m", "test: init fictional repo"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	write(t, f.cfg, string(raw)+"  progress: {repositories: ["+repo+"], idle_spacing: {first: 10m, max: 2h, hold_after: 1}}\n", 0o600)
	if code, _, errs := f.run("validate"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	var events []string
	turn := func() {
		n := len(events)
		events = append(events,
			fmt.Sprintf(`{"seq":%d,"type":"client/turn/requested","data":{"initiator":"user"}}`, n+1),
			fmt.Sprintf(`{"seq":%d,"type":"turn/started","data":{}}`, n+2),
			fmt.Sprintf(`{"seq":%d,"type":"turn/completed","data":{"status":"completed"}}`, n+3))
		write(t, filepath.Join(f.bbDir, "thr_primary.log"), "["+strings.Join(events, ",")+"]", 0o600)
	}
	if r := f.tickAt("2026-11-16T12:00:00Z"); r["action"] != "wake" {
		t.Fatalf("first: %v", r)
	}
	turn()
	if r := f.tickAt("2026-11-16T12:05:00Z"); r["action"] != "none" {
		t.Fatalf("inside the wait: %v", r)
	}
	why := "1 idle wake(s) in a row changed nothing looptender watches (loop.progress.idle_spacing.hold_after); " +
		"inspect the work, then resume: the session is woken again and the count starts over"
	if r := f.tickAt("2026-11-16T12:10:00Z"); r["action"] != "await_user" || r["reason"] != why {
		t.Fatalf("hold: %v", r)
	}
	if r := f.tickAt("2026-11-16T12:15:00Z"); r["action"] != "none" || r["reason"] != "awaiting user" {
		t.Fatalf("while held: %v", r)
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 1 {
		t.Fatalf("told %d times", n)
	}
	code, out, _ := f.run("status", "--now", "2026-11-16T12:16:00Z")
	if code != exitOK || !strings.Contains(out, why) || !strings.Contains(out, "idle spacing: on (first 10m0s, max 2h0m0s, holds for a person after 1 unchanged idle wake(s) in a row)") {
		t.Fatalf("status: %s", out)
	}
	code, out, errs := f.run("status", "--json", "--now", "2026-11-16T12:16:00Z")
	var status statusOut
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != exitOK || status.IdleSpacing.HoldAfter != 1 {
		t.Fatalf("status json: %d %+v %s", code, status.IdleSpacing, errs)
	}
	if code, out, _ := f.run("timeline", "--json"); code != exitOK || !strings.Contains(out, `"idle_unchanged_hold"`) {
		t.Fatalf("timeline: %s", out)
	}
	// The panel says why from the cause the history recorded for the hold
	// (asserted in the timeline above), and what resume does.
	need := dockHoldNeed(&status, &dockHold{Cause: "idle_unchanged_hold"}, false)
	if need.Waiting != "limit" || need.By != "check" || need.Reason != "Idle wakes in a row changed nothing looptender watches." ||
		need.Action != "See why, then resume, which wakes it again and starts the count over, or mark it finished." {
		t.Fatalf("panel hold: %+v", need)
	}
	if got := dockReason("idle_unchanged_hold"); got != "idle wakes in a row changed nothing looptender watches" {
		t.Fatalf("panel cause wording: %q", got)
	}
	// The hold is a person's to clear: the supervised session, by its BB
	// thread or as a process the supervisor started, is refused resume and
	// complete, and the control record does not change.
	cfg, _ := config.Load(f.cfg)
	ctlPath := filepath.Join(cfg.Loop.StateDir, control.FileName)
	held, _ := os.ReadFile(ctlPath)
	for _, who := range []func(){
		func() { t.Setenv("BB_THREAD_ID", "thr_primary") },
		func() { t.Setenv("BB_THREAD_ID", ""); t.Setenv(control.SupervisedLoopVar, cfg.Loop.StateDir) },
	} {
		who()
		for _, cmd := range []string{"resume", "complete"} {
			code, _, errs := f.run(cmd)
			after, _ := os.ReadFile(ctlPath)
			if code == exitOK || string(after) != string(held) {
				t.Fatalf("%s from the supervised session: %d %s", cmd, code, errs)
			}
			if c, err := control.Load(cfg.Loop.StateDir); err != nil || !c.AwaitingUser || c.Completed {
				t.Fatalf("%s from the supervised session changed the hold: %+v %v", cmd, c, err)
			}
		}
	}
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	if code, _, errs := f.run("resume"); code != exitOK {
		t.Fatal(errs)
	}
	if r := f.tickAt("2026-11-16T12:20:00Z"); r["action"] != "wake" {
		t.Fatalf("after resume: %v", r)
	}
}

// A lane's completion that BB has already delivered, with a turn of its own,
// is not news: the session was told by that turn. Before this rule the
// notice and its turn started the spacing over and the next check woke the
// session at once, only to repeat what it had just been told. Now that check
// is spaced, and the session is still woken when the spacing is due. Each
// case that must not be lost still wakes at once: a lane that failed or was
// interrupted, a completion queued into another turn rather than delivered
// with its own, a person's message, and another agent's message. A pending
// interaction still holds for a person. Only typed events are read; the
// notices' fictional text never is.
func TestIdleSpacingAbsorbsADeliveredLaneCompletion(t *testing.T) {
	f := newFixture(t)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, string(raw)+"  progress: {idle_spacing: {first: 10m, max: 2h}}\n", 0o600)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	var events []string
	add := func(data ...string) {
		for _, d := range data {
			typ := "client/turn/requested"
			switch d {
			case "start":
				typ, d = "turn/started", `{}`
			case "end":
				typ, d = "turn/completed", `{"status":"completed"}`
			}
			events = append(events, fmt.Sprintf(`{"seq":%d,"type":%q,"data":%s}`, len(events)+1, typ, d))
		}
		write(t, filepath.Join(f.bbDir, "thr_primary.log"), "["+strings.Join(events, ",")+"]", 0o600)
	}
	const (
		wake      = `{"initiator":"user"}`
		person    = `{"initiator":"user","input":[{"type":"text","text":"fictional private words"}]}`
		agent     = `{"initiator":"agent","senderThreadId":"thr_lane_one","input":[{"type":"text","text":"fictional lane receipt"}]}`
		completed = `{"initiator":"system","systemMessageKind":"child-completed","systemMessageSubject":{"kind":"thread","threadId":"thr_lane_one","outcomes":[{"threadId":"thr_lane_one","status":"completed"}]},"input":[{"text":"fictional private output"}]}`
		failed    = `{"initiator":"system","systemMessageKind":"child-failed","systemMessageSubject":{"kind":"thread","threadId":"thr_lane_one","outcomes":[{"threadId":"thr_lane_one","status":"failed"}]}}`
		batchDone = `{"initiator":"system","systemMessageKind":"child-outcome-batch","systemMessageSubject":{"kind":"thread-batch","count":2,"outcomes":[{"threadId":"thr_lane_one","status":"completed"},{"threadId":"thr_lane_two","status":"completed"}]}}`
		batchMix  = `{"initiator":"system","systemMessageKind":"child-outcome-batch","systemMessageSubject":{"kind":"thread-batch","count":2,"outcomes":[{"threadId":"thr_lane_one","status":"completed"},{"threadId":"thr_lane_two","status":"interrupted"}]}}`
		retried   = `{"initiator":"system","retryOfRequestId":"req_fictional"}`
	)
	tick := func(at, want string) map[string]any {
		t.Helper()
		r := f.tickAt(at)
		if r["action"] != want {
			t.Fatalf("%s: want %s, got %v", at, want, r)
		}
		if want == "none" && !strings.HasPrefix(r["reason"].(string), "idle; previous idle wakes changed nothing") {
			t.Fatalf("%s: not spaced: %v", at, r)
		}
		return r
	}
	tick("2026-11-16T12:00:00Z", "wake")
	add(wake, "start", "end")
	tick("2026-11-16T12:02:00Z", "none")

	// The avoided send: one completion, then a batch in which every lane
	// completed, each delivered with its own turn. Neither wakes the session.
	add(completed, "start", "end")
	tick("2026-11-16T12:03:00Z", "none")
	add(batchDone, "start", "end")
	tick("2026-11-16T12:05:00Z", "none")
	// The spacing still wakes the session when it is due.
	tick("2026-11-16T12:10:00Z", "wake")
	add(wake, "start", "end")
	tick("2026-11-16T12:11:00Z", "none")

	// Each must-not-lose case wakes at once, and the spacing starts over.
	minute := 12
	mustWake := func(name string, data ...string) {
		t.Helper()
		add(data...)
		tick(fmt.Sprintf("2026-11-16T12:%02d:00Z", minute), "wake")
		add(wake, "start", "end")
		tick(fmt.Sprintf("2026-11-16T12:%02d:30Z", minute), "none")
		minute++
	}
	mustWake("a lane failed", failed, "start", "end")
	mustWake("a batch with an interrupted lane", batchMix, "start", "end")
	mustWake("a person's message", person, "start", "end")
	mustWake("another agent's message", agent, "start", "end")
	// A retried request counts as a start but not a request. Its start is
	// not the completion's own turn, so it must not stand in for one.
	mustWake("a completion followed by a retried request", completed, retried, "start", "end")
	mustWake("a batch followed by a retried request", batchDone, retried, "start", "end")
	// A completion queued into the wake's own turn had no turn of its own.
	tick(fmt.Sprintf("2026-11-16T12:%02d:00Z", minute+10), "wake")
	add(wake, completed, "start", "end")
	tick(fmt.Sprintf("2026-11-16T12:%02d:30Z", minute+10), "wake")
	add(wake, "start", "end")

	// A pending interaction holds for a person whatever the spacing says.
	add(completed, "start", "end")
	write(t, filepath.Join(f.bbDir, "thr_primary.interactions"), `[{"threadId":"thr_primary","status":"pending"}]`, 0o600)
	if r := f.tickAt("2026-11-16T12:59:00Z"); r["action"] != "none" || r["reason"] != "waiting on a person (pending interaction)" {
		t.Fatalf("pending interaction: %v", r)
	}
	if n := strings.Count(f.read("thr_primary.told"), "Continue the fictional loop."); n != 10 {
		t.Fatalf("told %d times", n)
	}
}
