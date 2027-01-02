package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goalinbox"
)

func terminalLaunchRecord(t *testing.T) (string, []coordinatorLaunchEntry) {
	t.Helper()
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := readCoordinatorLaunches(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, rec.Entries
}

func fillTerminalLaunchDay(t *testing.T) {
	t.Helper()
	dir, earlier := terminalLaunchRecord(t)
	for i := range coordinatorLaunchesPerDay - len(earlier) {
		slot, _, err := openCoordinatorLaunchSlot(dir, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		entry := terminalCoordinatorLaunchEntry(fmt.Sprintf("example-earlier-%d", i), "/fictional/project", "primary", "", "")
		entry.ID = fmt.Sprintf("example-earlier-%d", i)
		if err := slot.begin(entry); err != nil {
			t.Fatal(err)
		}
		if err := slot.end(coordinatorLaunchDone, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func holdTerminalLaunch(t *testing.T) {
	t.Helper()
	dir, _ := terminalLaunchRecord(t)
	held, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(held.Release)
}

func (f goalsReviewFixture) stillWaiting(t *testing.T) {
	t.Helper()
	f.nothingWritten(t)
	entries := f.entries(t)
	if len(entries) != 1 || entries[0].State != goalinbox.Offered || entries[0].Reviews != 0 || entries[0].Goal == "" || len(f.src.told) != 0 {
		t.Fatalf("the goal does not simply wait: %+v, source told %v", entries, f.src.told)
	}
}

func TestGoalReviewIsRefusedAtTheLaunchCapAndTheGoalWaits(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	fillTerminalLaunchDay(t)
	code, out, errOut := f.review("yes")
	if code != exitFailed || !strings.Contains(errOut, terminalLaunchCap(coordinatorLaunchesPerDay)) || !strings.Contains(errOut, "the goal still waits for a review") {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	if strings.Contains(out, "Review: start loop") {
		t.Errorf("a review was shown\n%s", out)
	}
	f.stillWaiting(t)
	if _, entries := terminalLaunchRecord(t); len(entries) != coordinatorLaunchesPerDay {
		t.Errorf("the refusal was counted: %d entries", len(entries))
	}
}

func TestGoalReviewIsRefusedWhileALaunchRunsAndTheGoalWaits(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	holdTerminalLaunch(t)
	code, out, errOut := f.review("yes")
	if code != exitFailed || !strings.Contains(errOut, terminalLaunchBusy) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	f.stillWaiting(t)
	if _, entries := terminalLaunchRecord(t); len(entries) != 0 {
		t.Errorf("the refusal was counted: %+v", entries)
	}
}

func TestGoalReviewCountsAnUnknownStartAgainstTheLaunchCap(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitFailed }
	code, out, errOut := f.review("yes")
	if code == exitOK || !strings.Contains(errOut, "ended without a clear result") {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 1 || entries[0].Outcome != coordinatorLaunchUncertain || entries[0].Via != coordinatorLaunchViaTerminal || entries[0].Loop != f.name || entries[0].Detail != terminalLaunchNotConfirmed {
		t.Fatalf("launch record: %+v", entries)
	}
	if n, err := coordinatorLaunchesToday(dir, time.Now()); err != nil || n != 1 {
		t.Fatalf("launches counted today: %d %v", n, err)
	}
	if err := coordinatorLaunchProbe(dir); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

func TestStudioReadsALaunchTheTerminalReviewRecorded(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	if code, out, errOut := f.review("yes"); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 1 {
		t.Fatalf("launch record: %+v", entries)
	}
	got := entries[0]
	if got.Outcome != coordinatorLaunchDone || got.Via != coordinatorLaunchViaTerminal || got.ConfirmedBy != "person" || got.Loop != f.name || got.Project != f.project || got.Digest == "" || got.Steps == nil || got.At.IsZero() {
		t.Fatalf("entry: %+v", got)
	}
	c := &panelChanges{now: time.Now}
	if _, today, err := c.studioCoordinatorAdmission(); err != nil || today != 1 {
		t.Fatalf("Studio's count: %d %v", today, err)
	}
	if entry, _ := latestCoordinatorLaunch(dir, f.name, "/fictional/"+f.name+"/setup/state"); entry != nil {
		t.Errorf("Studio reads a terminal start as its own launch: %+v", entry)
	}
	fillTerminalLaunchDay(t)
	if _, _, err := c.studioCoordinatorAdmission(); err == nil || !strings.Contains(err.Error(), "the most a day") {
		t.Errorf("Studio admits a launch past the shared cap: %v", err)
	}
}

func TestStartGoalRecordsItsLaunchInTheSharedRecord(t *testing.T) {
	f := newGoalFixture(t, "example-goal-counted")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n"); code != exitOK || *f.starts != 1 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 1 || entries[0].Outcome != coordinatorLaunchDone || entries[0].Via != coordinatorLaunchViaTerminal || entries[0].Loop != f.name || entries[0].Project != f.project {
		t.Fatalf("launch record: %+v", entries)
	}
	if err := coordinatorLaunchProbe(dir); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

func TestStartGoalIsRefusedAtTheLaunchCapBeforeItsReview(t *testing.T) {
	f := newGoalFixture(t, "example-goal-capped")
	fillTerminalLaunchDay(t)
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n")
	if code == exitOK || !strings.Contains(errOut, terminalLaunchCap(coordinatorLaunchesPerDay)) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	f.wroteNothing(t)
	if _, entries := terminalLaunchRecord(t); len(entries) != coordinatorLaunchesPerDay {
		t.Errorf("the refusal was counted: %d entries", len(entries))
	}
}

func TestStartGoalIsRefusedWhileALaunchRuns(t *testing.T) {
	f := newGoalFixture(t, "example-goal-busy")
	holdTerminalLaunch(t)
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n")
	if code == exitOK || !strings.Contains(errOut, terminalLaunchBusy) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	f.wroteNothing(t)
}

func TestStartGoalCountsAStartWithoutAClearResult(t *testing.T) {
	f := newGoalFixture(t, "example-goal-unclear")
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitFailed }
	code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n")
	if code == exitOK {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 1 || entries[0].Outcome != coordinatorLaunchUncertain {
		t.Fatalf("launch record: %+v", entries)
	}
	if !strings.Contains(errOut, "ended without a clear result. The loop is held for you and the start is never retried") {
		t.Errorf("the person is not told of the hold\n%s", errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser || ctl.Note != terminalStartHold {
		t.Fatalf("the loop is not held: %+v %v", ctl, err)
	}
	if n, err := coordinatorLaunchesToday(dir, time.Now()); err != nil || n != 1 {
		t.Fatalf("launches counted today: %d %v", n, err)
	}
}

func TestGoalReviewRefusedAfterTheYesReturnsTheGoalToWaiting(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	dir, _ := terminalLaunchRecord(t)
	oldNow, asked := coordinatorLaunchNow, 0
	t.Cleanup(func() { coordinatorLaunchNow = oldNow })
	coordinatorLaunchNow = func() time.Time {
		if asked++; asked == 2 {
			held, err := acquireCoordinatorLaunch(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(held.Release)
		}
		return time.Now()
	}
	code, out, errOut := f.review("yes")
	if code == exitOK || !strings.Contains(out, "Review: start loop") || !strings.Contains(out, "Not started: "+terminalLaunchBusy) || !strings.Contains(out, "the goal still waits for a review") {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	f.nothingWritten(t)
	entries := f.entries(t)
	if len(entries) != 1 || entries[0].State != goalinbox.Offered || entries[0].Reviews != 1 || entries[0].Goal == "" || len(f.src.told) != 0 {
		t.Fatalf("the goal did not return to waiting with its review counted: %+v, source told %v", entries, f.src.told)
	}
	if _, launches := terminalLaunchRecord(t); len(launches) != 0 {
		t.Errorf("the refusal was counted as a launch: %+v", launches)
	}
}

func TestStudioShowsATerminalStartLeftUnclearAsStartedFromATerminal(t *testing.T) {
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitFailed }
	if code, out, errOut := f.review("yes"); code == exitOK {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := terminalLaunchRecord(t)
	entry, newest := latestCoordinatorLaunch(dir, f.name, cfg.Loop.StateDir)
	if entry == nil || !newest || entry.Via != coordinatorLaunchViaTerminal || entry.Outcome != coordinatorLaunchUncertain {
		t.Fatalf("the loop's latest launch: %+v %v", entry, newest)
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctl.AwaitingUser || ctl.Note != terminalStartHold {
		t.Fatalf("control: %+v %v", ctl, err)
	}
	got := coordinatorStartOf(f.name, cfg.Loop.StateDir, ctl, time.Now())
	if got == nil || got.Running || !strings.Contains(got.Text, "Its start from a terminal is unclear") || strings.Contains(got.Text, "Studio") {
		t.Fatalf("what Studio shows: %+v", got)
	}
}

func TestGoalReviewReportsAndRecordsAHoldThatCouldNotBeSet(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the fixture makes a folder read-only with a file mode")
	}
	f := newGoalsReviewFixture(t, fictionalOfferedGoal)
	starts := f.starts
	startDetached = func(_ env, _ string, path string, _ bool) int {
		*starts++
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(cfg.Loop.StateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(cfg.Loop.StateDir, 0o700) })
		return exitFailed
	}
	code, out, errOut := f.review("yes")
	if code == exitOK || !strings.Contains(errOut, "looptender could not hold the loop, so its agent may be running") || strings.Contains(errOut, "The loop is held for you") {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	if _, entries := terminalLaunchRecord(t); len(entries) != 1 || entries[0].Outcome != coordinatorLaunchUncertain || entries[0].Detail != terminalLaunchNotHeld {
		t.Fatalf("launch record: %+v", entries)
	}
	if got := f.entries(t); len(got) != 1 || got[0].State != goalinbox.Unknown {
		t.Fatalf("the offer: %+v", got)
	}
}
