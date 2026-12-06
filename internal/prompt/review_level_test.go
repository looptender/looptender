package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func setReviewLevel(t *testing.T, stateDir string, l control.ReviewLevel) {
	t.Helper()
	if err := control.SaveReviewLevel(stateDir, control.ReviewLevelRecord{Level: l, By: "person", SetAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
}

// A loop with no review level record sends exactly the wake it sent before,
// with prompt_goal and without; a record adds its one fixed line once, and
// clearing it returns to the same bytes.
func TestReviewLevelWakeLine(t *testing.T) {
	withGoal, _, _ := sharedRulesFixture(t)
	plain := config.Loop{Name: "example-plain", StateDir: filepath.Join(t.TempDir(), "state")}
	for _, loop := range []config.Loop{withGoal, plain} {
		before, err := ComposeGoal(loop, "Continue work.")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(before.Text, "Review level") {
			t.Fatalf("%s: a loop with no record carries a review line:\n%s", loop.Name, before.Text)
		}
		if !loop.PromptGoal && before.Text != "Continue work." {
			t.Fatalf("%s: plain wake changed: %q", loop.Name, before.Text)
		}
		for _, l := range []control.ReviewLevel{control.ReviewLight, control.ReviewStandard, control.ReviewThorough} {
			setReviewLevel(t, loop.StateDir, l)
			m, err := ComposeGoal(loop, "Continue work.")
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(m.Text, ReviewLevelLine(l)); n != 1 {
				t.Fatalf("%s %s: line appears %d times:\n%s", loop.Name, l, n, m.Text)
			}
		}
		// An unreadable record reviews at standard and says so.
		os.WriteFile(filepath.Join(loop.StateDir, control.ReviewLevelFileName), []byte("{"), 0o600)
		if m, _ := ComposeGoal(loop, "Continue work."); !strings.Contains(m.Text, ReviewLevelUnreadableLine) {
			t.Fatalf("%s: unreadable record not said:\n%s", loop.Name, m.Text)
		}
		if err := control.ClearReviewLevel(loop.StateDir); err != nil {
			t.Fatal(err)
		}
		after, _ := ComposeGoal(loop, "Continue work.")
		if after.Text != before.Text {
			t.Fatalf("%s: clearing did not restore the wake:\n got %q\nwant %q", loop.Name, after.Text, before.Text)
		}
	}
}

// No level's line drops the invariants: the independent review, green
// checks, and security, privacy and higher findings always block. Only the
// treatment of Low and nit findings differs.
func TestReviewLevelLinesKeepInvariants(t *testing.T) {
	lines := []string{ReviewLevelUnreadableLine}
	for _, l := range []control.ReviewLevel{control.ReviewLight, control.ReviewStandard, control.ReviewThorough} {
		lines = append(lines, ReviewLevelLine(l))
	}
	for _, s := range lines {
		for _, want := range []string{"independent review", "green checks on the current head", "every security or privacy finding", "every finding above Low still block", "grants no permission"} {
			if !strings.Contains(s, want) {
				t.Errorf("line %q lacks %q", s, want)
			}
		}
		if !strings.HasSuffix(s, "\n") || strings.Count(s, "\n") != 1 {
			t.Errorf("not one line: %q", s)
		}
	}
	if !strings.Contains(ReviewLevelLine(control.ReviewLight), "for follow-up and do not block") {
		t.Errorf("light line: %q", ReviewLevelLine(control.ReviewLight))
	}
	if !strings.Contains(ReviewLevelLine(control.ReviewThorough), "block on every Low and nit finding") {
		t.Errorf("thorough line: %q", ReviewLevelLine(control.ReviewThorough))
	}
}
