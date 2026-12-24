package nativelane

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func exampleCompletionBinding(at time.Time) CompletionBinding {
	return CompletionBinding{Session: "00000000-0000-4000-8000-0000000000c2", ControlAt: at, Task: strings.Repeat("a", 64)}
}

func TestCompletionRequestIsBoundedAndNeverALaneRequest(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	b := exampleCompletionBinding(now)
	if _, err := RequestCompletion(dir, "example-loop", "", b, now); !errors.Is(err, ErrNoRequestFolder) {
		t.Fatal(err)
	}
	if err := EnsureRequestsDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestCompletion(dir, "example-loop", strings.Repeat("x", MaxAwaitNote+1), b, now); !errors.Is(err, ErrAwaitNote) {
		t.Fatal(err)
	}
	if _, err := RequestCompletion(dir, "example-loop", "", CompletionBinding{}, now); err == nil {
		t.Fatal("an unbound request was written")
	}
	b.GoalID, b.GoalRevision = "goal_"+strings.Repeat("b", 32), 128
	longest := strings.Repeat("\x01", MaxAwaitNote)
	if _, err := RequestCompletion(dir, "example-loop", longest, b, now); err != nil {
		t.Fatal(err)
	}
	if r, bad := PendingCompletion(dir, "example-loop"); bad != "" || r == nil || r.Note != longest || r.Binding != b {
		t.Fatal("the longest request was not read back", bad)
	}
	if _, err := RequestCompletion(dir, "example-loop", "", b, now); !errors.Is(err, ErrCompletionPending) {
		t.Fatal(err)
	}
	if err := CheckRequestFolder(dir); err != nil {
		t.Fatal("a completion request withheld the folder", err)
	}
	if good, bad, err := PendingRequests(dir, "example-loop"); err != nil || len(good)+len(bad) != 0 || checkedPendingCount(t, dir) != 0 {
		t.Fatal(good, bad, err)
	}
	if _, err := RefusePending(dir, "example-loop", now, "the loop was stopped"); err != nil {
		t.Fatal(err)
	}
	if r, _ := PendingCompletion(dir, "example-loop"); r == nil {
		t.Fatal("lane handling removed the request")
	}
}
