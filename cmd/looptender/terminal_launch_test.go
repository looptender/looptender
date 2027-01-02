package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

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
