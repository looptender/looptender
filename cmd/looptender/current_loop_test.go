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
	if code, v := current("--project", t.TempDir()); code != exitFailed || v.Outcome != currentNone || !strings.Contains(v.Text, "a loop without one is found with --loop NAME") {
		t.Fatalf("unmatched project: %d %+v", code, v)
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
	// An archive record on a loop that supervises has lapsed (control's
	// rule): the loop is live, not archived.
	if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), []byte(`{"version":1,"at":"2026-01-01T00:00:00Z","hold":"awaiting user"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, v := current("--loop", "example-loop"); code != exitOK || v.Outcome != currentFound {
		t.Fatalf("lapsed archive on a supervising loop: %d %+v", code, v)
	}
	os.Remove(filepath.Join(dir, control.ArchiveFileName))
	// An unreadable successor-thread.json is never read past either.
	if err := os.WriteFile(filepath.Join(dir, control.SuccessorThreadFileName), []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, v := current("--loop", "example-loop"); code != exitFailed || v.Outcome != currentBroken || !strings.Contains(strings.Join(v.Problems, "; "), "successor-thread.json") {
		t.Fatalf("unreadable successor-thread.json: %d %+v", code, v)
	}
	os.Remove(filepath.Join(dir, control.SuccessorThreadFileName))
	// After a handoff to a route on another BB thread, the answer names
	// that thread, says it is the current target, and keeps the configured one.
	if code, out, errs := f.run("retarget", "codex-main"); code != exitOK {
		t.Fatalf("retarget: %d %s %s", code, out, errs)
	}
	code, v = current("--loop", "example-loop")
	if code != exitOK || len(v.Current) != 1 || v.Current[0].Thread != "thr_codex" || v.Current[0].Route != "codex-main" || v.Current[0].ConfiguredThread != "thr_primary" {
		t.Fatalf("after retarget: %d %+v", code, v)
	}
	if !strings.Contains(v.Text, "BB thread thr_codex, its current target on route codex-main; configured thread thr_primary") {
		t.Fatalf("text: %s", v.Text)
	}
	// R1: a recorded target route that can no longer be resolved is not read
	// past: the answer is broken, naming no thread.
	fallbacks := filepath.Join(filepath.Dir(f.cfg), "fallbacks.yaml")
	orig, err := os.ReadFile(fallbacks)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallbacks, bytes.Replace(orig, []byte("id: codex-main"), []byte("id: codex-renamed"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, v = current("--loop", "example-loop")
	if code != exitFailed || v.Outcome != currentBroken || len(v.Current) != 0 || !strings.Contains(strings.Join(v.Problems, "; "), "route codex-main, cannot be resolved") {
		t.Fatalf("unresolved route: %d %+v", code, v)
	}
	if err := os.WriteFile(fallbacks, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	// R2: a loop with no progress repositories is named on a --project answer.
	if _, v := current("--project", t.TempDir()); !strings.Contains(strings.Join(v.Unscoped, ","), "example-loop") {
		t.Fatalf("unscoped: %+v", v)
	}
}

// A --project answer that finds a loop names, in its text, the registered
// loops that list no progress repositories, since one may be supervising
// the same project unseen.
func TestRegistryCurrentProjectTextNamesUnscopedLoops(t *testing.T) {
	f := newFixture(t)
	base, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	scoped := strings.Replace(strings.Replace(string(base), "name: example-loop", "name: scoped-loop", 1), "state_dir: state", "state_dir: state-scoped", 1)
	scoped = strings.Replace(scoped, "  prompt: ", "  progress:\n    repositories: ["+project+"]\n  prompt: ", 1)
	scopedCfg := filepath.Join(filepath.Dir(f.cfg), "scoped.yaml")
	if err := os.WriteFile(scopedCfg, []byte(scoped), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []string{f.cfg, scopedCfg} {
		var errb bytes.Buffer
		if code := run(context.Background(), []string{"registry", "add", "-c", cfg}, &bytes.Buffer{}, &errb); code != exitOK {
			t.Fatal(errb.String())
		}
	}
	var out bytes.Buffer
	run(context.Background(), []string{"registry", "current", "--project", project}, &out, &bytes.Buffer{})
	text := out.String()
	if !strings.Contains(text, "loop scoped-loop") || !strings.Contains(text, "1 registered loop(s) list no progress repositories, so --project cannot see them, and one may be supervising this project too: example-loop. Check them with --loop NAME.") {
		t.Fatalf("text: %s", text)
	}
	out.Reset()
	run(context.Background(), []string{"registry", "current", "--loop", "scoped-loop"}, &out, &bytes.Buffer{})
	if strings.Contains(out.String(), "list no progress repositories") {
		t.Fatalf("a --loop answer does not carry the --project hint: %s", out.String())
	}
}
