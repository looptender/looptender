package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What status and the panel show is rebuilt from the code and positions:
// words stored in the record are never shown, and a record with an unknown
// code, positions out of range or another check's time shows nothing.
func TestProgressUnavailableIsRebuiltFromItsCode(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, gitProgressName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"at":"2030-01-02T03:04:05Z","code":"worktree_prunable_but_present","repository":1,"repositories":2,"worktree":3,"text":"INJECTED","fix":"INJECTED"}`)
	u := LoadProgressUnavailable(dir, at)
	if u == nil || strings.Contains(u.Text+u.Fix, "INJECTED") || u.Text != "worktree 3 of `git worktree list` in repository 1 of 2 in progress.repositories is marked prunable by Git but its directory still exists" ||
		!strings.Contains(u.Fix, "git worktree repair <the worktree's path>` in the repository") {
		t.Fatalf("%+v", u)
	}
	// Reading that did not finish is kept as its own code and read back
	// with its own words.
	write(`{"at":"2030-01-02T03:04:05Z","code":"reading_unfinished","repository":1,"repositories":1,"worktree":298,"text":"INJECTED","fix":"INJECTED"}`)
	if u := LoadProgressUnavailable(dir, at); u == nil || u.Text != "Git did not finish reading the repository's worktrees in time (it had reached worktree 298 of `git worktree list`)" {
		t.Fatalf("reading_unfinished: %+v", u)
	}
	for name, body := range map[string]string{
		"unknown code":     `{"at":"2030-01-02T03:04:05Z","code":"made_up","text":"x","fix":"y"}`,
		"repository range": `{"at":"2030-01-02T03:04:05Z","code":"timed_out","repository":3,"repositories":2}`,
		"negative":         `{"at":"2030-01-02T03:04:05Z","code":"timed_out","worktree":-1}`,
		"another check":    `{"at":"2030-01-02T03:04:06Z","code":"timed_out"}`,
		"not json":         `{`,
	} {
		write(body)
		if u := LoadProgressUnavailable(dir, at); u != nil {
			t.Fatalf("%s: shown %+v", name, u)
		}
	}
	// Saved and loaded round trip; nil removes the record.
	g := &GitProgressError{Code: GitTimedOut, Repository: 1, Repositories: 1}
	saved := ProgressUnavailableOf(g)
	saved.At = at
	if err := SaveProgressUnavailable(dir, saved); err != nil {
		t.Fatal(err)
	}
	if u := LoadProgressUnavailable(dir, at); u == nil || u.Text != g.Sentence() || u.Fix != g.Fix() {
		t.Fatalf("round trip: %+v", u)
	}
	if err := SaveProgressUnavailable(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, gitProgressName)); !os.IsNotExist(err) {
		t.Fatalf("not removed: %v", err)
	}
}
