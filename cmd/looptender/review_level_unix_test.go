//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

// review-level set/clear/show through the command: the loop's own thread
// may raise the level but not lower it; a person may do both; another
// thread may do neither; status shows the level once one is set.
func TestReviewLevelCommand(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	file := filepath.Join(dir, control.ReviewLevelFileName)

	// Default: standard, no status line, JSON says standard and unset.
	if _, text, _ := f.run("status"); strings.Contains(text, "review level") {
		t.Fatalf("status shows a level no one set: %s", text)
	}
	if code, out, errs := f.run("review-level", "show", "--json"); code != exitOK || !strings.Contains(out, `"level":"standard","set":false`) {
		t.Fatalf("show default: %d %s %s", code, out, errs)
	}

	// The loop's own thread raises it.
	t.Setenv("BB_THREAD_ID", "thr_primary")
	if code, out, errs := f.run("review-level", "set", "thorough"); code != exitOK || !strings.Contains(out, "reviews at thorough") {
		t.Fatalf("owner raise: %d %s %s", code, out, errs)
	}
	saved, _ := os.ReadFile(file)
	// ...and cannot lower it, by set or by clear; nothing is written.
	for _, args := range [][]string{{"review-level", "set", "light"}, {"review-level", "set", "standard"}, {"review-level", "clear"}} {
		if code, _, errs := f.run(args...); code != exitFailed || !strings.Contains(errs, "person's action") {
			t.Fatalf("owner %v: %d %s", args, code, errs)
		}
		if now, _ := os.ReadFile(file); string(now) != string(saved) {
			t.Fatalf("owner %v changed the record", args)
		}
	}
	// Another thread cannot even raise it.
	t.Setenv("BB_THREAD_ID", "thr_unrelated")
	if code, _, errs := f.run("review-level", "set", "thorough"); code != exitFailed || !strings.Contains(errs, "only the thread that owns the loop") {
		t.Fatalf("other thread: %d %s", code, errs)
	}

	// A person lowers it to light; status and its JSON show it.
	asPerson(t)
	if code, _, errs := f.run("review-level", "set", "light"); code != exitOK {
		t.Fatalf("person lower: %d %s", code, errs)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "review level: light (set ") || !strings.Contains(text, " by person)") {
		t.Fatalf("status line: %s", text)
	}
	_, out, _ := f.run("status", "--json")
	var st struct {
		ReviewLevel reviewLevelView `json:"reviewLevel"`
	}
	if json.Unmarshal([]byte(out), &st) != nil || st.ReviewLevel.Level != "light" || !st.ReviewLevel.Set {
		t.Fatalf("status --json: %+v", st.ReviewLevel)
	}

	// Raising from light is open to the owner again; clearing from standard
	// is not lowering.
	t.Setenv("BB_THREAD_ID", "thr_primary")
	if code, _, errs := f.run("review-level", "set", "standard"); code != exitOK {
		t.Fatalf("owner raise to standard: %d %s", code, errs)
	}
	if code, out, errs := f.run("review-level", "clear"); code != exitOK || !strings.Contains(out, "standard again") {
		t.Fatalf("owner clear at standard: %d %s %s", code, out, errs)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("clear left the record: %v", err)
	}

	// An unreadable record counts as thorough: only a person replaces it.
	os.WriteFile(file, []byte("{"), 0o600)
	if code, _, errs := f.run("review-level", "set", "light"); code != exitFailed || !strings.Contains(errs, "person's action") {
		t.Fatalf("owner over unreadable: %d %s", code, errs)
	}
	if code, out, _ := f.run("review-level", "show"); code != exitOK || !strings.Contains(out, "could not be read") {
		t.Fatalf("show unreadable: %d %s", code, out)
	}

	// Unknown levels are usage errors.
	if code, _, _ := f.run("review-level", "set", "off"); code != exitUsage {
		t.Fatalf("unknown level: %d", code)
	}
}
