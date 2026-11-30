//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

// The declaration is a file of its own: it changes no control, state or
// history record, shows in status --json, and a person clears it.
func TestSuccessorCommandDeclaresOnlyAndShowsInStatus(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("await-user", "--note", "handed to another thread"); code != exitOK {
		t.Fatal(errs)
	}
	records := []string{control.FileName, state.FileName}
	before := map[string][]byte{}
	for _, name := range records {
		before[name], _ = os.ReadFile(filepath.Join(dir, name))
	}
	entries := func() int { e, _ := os.ReadDir(dir); return len(e) }
	n := entries()

	code, out, errs := f.run("successor", "--thread", "thr_successor", "--json")
	if code != exitOK || !strings.Contains(out, `"outcome":"declared"`) {
		t.Fatalf("declare: %d %s %s", code, out, errs)
	}
	for _, name := range records {
		if after, _ := os.ReadFile(filepath.Join(dir, name)); !bytes.Equal(before[name], after) {
			t.Fatalf("%s changed", name)
		}
	}
	if entries() != n+1 {
		t.Fatalf("expected exactly one new file, %s", control.SuccessorThreadFileName)
	}
	_, out, _ = f.run("status", "--json")
	var st struct {
		SuccessorThread *struct {
			Thread string `json:"thread"`
			By     string `json:"by"`
		} `json:"successorThread"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.SuccessorThread == nil || st.SuccessorThread.Thread != "thr_successor" || st.SuccessorThread.By != "person" {
		t.Fatalf("status: %v %s", err, out)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "successor thread: BB thread thr_successor (declared ") {
		t.Fatalf("status text: %s", text)
	}

	// Another BB thread cannot declare or clear it; the loop's own thread can.
	t.Setenv("BB_THREAD_ID", "thr_successor")
	if code, _, errs := f.run("successor", "--clear"); code != exitFailed || !strings.Contains(errs, "only the thread that owns the loop") {
		t.Fatalf("clear from another thread: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "thr_primary")
	if code, out, errs := f.run("successor", "--thread", "thr_other_successor"); code != exitOK || !strings.Contains(out, "declaration only") {
		t.Fatalf("replace from the loop's thread: %d %s %s", code, out, errs)
	}
	if code, _, errs := f.run("successor", "--thread", "thr_primary"); code != exitFailed || !strings.Contains(errs, "own thread") {
		t.Fatalf("self: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "")
	if code, out, _ := f.run("successor", "--clear", "--json"); code != exitOK || !strings.Contains(out, `"outcome":"cleared"`) {
		t.Fatalf("clear: %d %s", code, out)
	}
	if _, out, _ := f.run("status", "--json"); strings.Contains(out, "successorThread") {
		t.Fatalf("cleared declaration still shown: %s", out)
	}
	if code, _, _ := f.run("successor"); code != exitUsage {
		t.Fatalf("no flag: %d", code)
	}
}

// An unreadable declaration declares nothing in status, and can be cleared.
func TestUnreadableSuccessorDeclaresNothing(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, control.SuccessorThreadFileName), []byte(`{"version":2,"thread":"thr_successor"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := f.run("status", "--json")
	var st struct {
		SuccessorThread *struct {
			Thread      string `json:"thread"`
			Unavailable string `json:"unavailable"`
		} `json:"successorThread"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.SuccessorThread == nil || st.SuccessorThread.Thread != "" || !strings.Contains(st.SuccessorThread.Unavailable, "could not be read") {
		t.Fatalf("an unreadable declaration is shown as unavailable, declaring no thread: %v %s", err, out)
	}
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitFailed || !strings.Contains(errs, "could not be read") {
		t.Fatalf("declare over unreadable: %d %s", code, errs)
	}
	if code, _, errs := f.run("successor", "--clear"); code != exitOK {
		t.Fatalf("clear unreadable: %d %s", code, errs)
	}
}

// Ownership is judged under the control lock: while another command holds
// it, nothing is written.
func TestSuccessorWaitsForNoOneUnderTheControlLock(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	code, _, errs := f.run("successor", "--thread", "thr_successor")
	held.Release()
	if code != exitSkipped || !strings.Contains(errs, "being changed; nothing written") {
		t.Fatalf("under a held control lock: %d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, control.SuccessorThreadFileName)); !os.IsNotExist(err) {
		t.Fatalf("a declaration was written under another holder's lock: %v", err)
	}
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitOK {
		t.Fatalf("after release: %d %s", code, errs)
	}
}

// A supervised session of another loop is not a person; the loop's own
// headless session may declare, and is recorded as such.
func TestSuccessorFromSupervisedSessions(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	t.Setenv(control.SupervisedLoopVar, filepath.Join(t.TempDir(), "another-loop-state"))
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitFailed || !strings.Contains(errs, "only the thread that owns the loop") {
		t.Fatalf("another loop's session: %d %s", code, errs)
	}
	t.Setenv(control.SupervisedLoopVar, dir)
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitOK {
		t.Fatalf("own session: %d %s", code, errs)
	}
	if s, _ := control.LoadSuccessorThread(dir); s == nil || s.By != "supervised session" {
		t.Fatalf("recorded as %+v", s)
	}
}

// A later, real move overtakes a declaration: status says so rather than
// presenting it as where the work is.
func TestSupersededSuccessorDeclaration(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitOK {
		t.Fatal(errs)
	}
	read := func() (string, string) {
		_, out, _ := f.run("status", "--json")
		var st struct {
			SuccessorThread *struct {
				Thread     string `json:"thread"`
				Superseded string `json:"superseded"`
			} `json:"successorThread"`
		}
		if err := json.Unmarshal([]byte(out), &st); err != nil || st.SuccessorThread == nil {
			t.Fatalf("status: %v %s", err, out)
		}
		return st.SuccessorThread.Thread, st.SuccessorThread.Superseded
	}
	if thread, why := read(); thread != "thr_successor" || why != "" {
		t.Fatalf("current declaration: %q %q", thread, why)
	}
	if err := control.SaveSucceededBy(dir, control.SucceededBy{StateDir: filepath.Join(t.TempDir(), "successor-loop"), Loop: "successor-loop", DeclaredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, why := read(); why != "a successor loop has been declared for this loop" {
		t.Fatalf("after a declared succession: %q", why)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "superseded: a successor loop has been declared") {
		t.Fatalf("status text: %s", text)
	}
	os.Remove(filepath.Join(dir, control.SucceededByFileName))
	// The loop moved onto the declared thread itself.
	if code, _, errs := f.run("successor", "--thread", "thr_primary2"); code != exitOK {
		t.Fatal(errs)
	}
	if why := successorOvertaken(dir, "thr_primary2", control.File{}, nil, []string{"thr_primary2"}); why != "the loop now supervises that thread" {
		t.Fatalf("bound to the declared thread: %q", why)
	}
	if why := successorOvertaken(dir, "thr_x", control.File{SupersededBy: "thr_y"}, nil, nil); why != "the loop was superseded" {
		t.Fatalf("superseded: %q", why)
	}
	if why := successorOvertaken(dir, "thr_x", control.File{}, &archiveView{ContinuedIn: &continuedRef{Loop: "next-loop"}}, nil); why != "the loop is continued in loop next-loop" {
		t.Fatalf("continued: %q", why)
	}
}
