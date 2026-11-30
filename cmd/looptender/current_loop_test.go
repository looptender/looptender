//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

// registry current reads the registered loops' own records and changes none.
func TestRegistryCurrentFollowsRecords(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	var addErr bytes.Buffer
	if code := run(context.Background(), []string{"registry", "add", "-c", f.cfg}, &bytes.Buffer{}, &addErr); code != exitOK {
		t.Fatal(addErr.String())
	}
	current := func(args ...string) (int, currentOutput) {
		var out, errb bytes.Buffer
		code := run(context.Background(), append([]string{"registry", "current", "--json"}, args...), &out, &errb)
		var v currentOutput
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatalf("%v: %s %s", err, out.String(), errb.String())
		}
		return code, v
	}
	code, v := current("--loop", "example-loop")
	if code != exitOK || v.Outcome != currentFound || len(v.Current) != 1 || v.Current[0].Thread != "thr_primary" {
		t.Fatalf("live loop: %d %+v", code, v)
	}
	if code, v := current("--loop", "no-such-loop"); code != exitFailed || v.Outcome != currentNone {
		t.Fatalf("unknown loop: %d %+v", code, v)
	}
	if err := control.SaveSuccessorThread(dir, control.SuccessorThread{Thread: "thr_successor", By: "person", DeclaredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	code, v = current("--loop", "example-loop")
	if code != exitFailed || v.Outcome != currentPending || len(v.Pending) != 1 || v.Pending[0].ToThread != "thr_successor" || v.Pending[0].Loop != "example-loop" {
		t.Fatalf("declared, no successor loop: %d %+v", code, v)
	}
	var text bytes.Buffer
	run(context.Background(), []string{"registry", "current", "--loop", "example-loop"}, &text, &bytes.Buffer{})
	if !bytes.Contains(text.Bytes(), []byte("names BB thread thr_successor as its successor, and no registered loop is on that thread yet")) {
		t.Fatalf("text: %s", text.String())
	}
	var errb bytes.Buffer
	if code := run(context.Background(), []string{"registry", "current"}, &bytes.Buffer{}, &errb); code != exitUsage {
		t.Fatalf("no query: %d", code)
	}
	// A record that exists and cannot be read is never read past.
	if err := control.ClearSuccessorThread(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{control.SuccessionFileName, control.ArchiveFileName} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, v := current("--loop", "example-loop"); code != exitFailed || v.Outcome != currentBroken || !strings.Contains(strings.Join(v.Problems, "; "), "could not be read") {
			t.Fatalf("unreadable %s: %d %+v", name, code, v)
		}
		os.Remove(filepath.Join(dir, name))
	}
	if code, v := current("--loop", "example-loop"); code != exitOK || v.Outcome != currentFound {
		t.Fatalf("readable again: %d %+v", code, v)
	}
}
