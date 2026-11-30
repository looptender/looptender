//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestDecideSuccessor(t *testing.T) {
	notOwner := errors.New("owned by another thread")
	cases := []struct {
		name string
		r    successorRequest
		want string
		err  error
	}{
		{"person declares", successorRequest{LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"owner declares", successorRequest{Caller: "thr_owner", Owner: "thr_owner", LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"loop's own thread declares with no recorded owner", successorRequest{Caller: "thr_old", LoopThread: "thr_old", Thread: "thr_new"}, successorDeclared, nil},
		{"another thread with no recorded owner is refused", successorRequest{Caller: "thr_other", LoopThread: "thr_old", Thread: "thr_new"}, "", errSuccessorNotOwner},
		{"a thread that does not own the loop is refused", successorRequest{Caller: "thr_other", Owner: "thr_owner", OwnerErr: notOwner, LoopThread: "thr_old", Thread: "thr_new"}, "", errSuccessorNotOwner},
		{"the successor named by the declaration cannot clear it", successorRequest{Caller: "thr_new", Owner: "thr_owner", OwnerErr: notOwner, LoopThread: "thr_old", Clear: true, Current: "thr_new"}, "", errSuccessorNotOwner},
		{"own thread is not a successor", successorRequest{LoopThread: "thr_old", Thread: "thr_old"}, "", errSuccessorSelf},
		{"not a thread ID", successorRequest{LoopThread: "thr_old", Thread: "Continue from @thread:thr_new"}, "", errSuccessorThread},
		{"person replaces", successorRequest{LoopThread: "thr_old", Thread: "thr_newer", Current: "thr_new"}, successorReplaced, nil},
		{"same again", successorRequest{LoopThread: "thr_old", Thread: "thr_new", Current: "thr_new"}, successorUnchanged, nil},
		{"person clears", successorRequest{LoopThread: "thr_old", Clear: true, Current: "thr_new"}, successorCleared, nil},
		{"nothing to clear", successorRequest{LoopThread: "thr_old", Clear: true}, successorNone, nil},
	}
	for _, c := range cases {
		got, err := decideSuccessor(c.r)
		if got != c.want || (c.err == nil) != (err == nil) || (c.err != nil && !errors.Is(err, c.err)) {
			t.Errorf("%s: got %q, %v; want %q, %v", c.name, got, err, c.want, c.err)
		}
	}
}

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
	if _, text, _ := f.run("status"); !strings.Contains(text, "handed to: BB thread thr_successor") {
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
	if _, out, _ := f.run("status", "--json"); strings.Contains(out, "successorThread") {
		t.Fatalf("unreadable declaration shown: %s", out)
	}
	if code, _, errs := f.run("successor", "--thread", "thr_successor"); code != exitFailed || !strings.Contains(errs, "could not be read") {
		t.Fatalf("declare over unreadable: %d %s", code, errs)
	}
	if code, _, errs := f.run("successor", "--clear"); code != exitOK {
		t.Fatalf("clear unreadable: %d %s", code, errs)
	}
}
