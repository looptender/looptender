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

	"github.com/looptender/looptender/internal/config"
)

func useCeiling(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.EffortCeilingFileName)
	old := config.EffortCeilingPath
	config.EffortCeilingPath = func() (string, error) { return path, nil }
	oldChain := ceilingChainAgent
	ceilingChainAgent = func() bool { return false }
	t.Cleanup(func() { config.EffortCeilingPath, ceilingChainAgent = old, oldChain })
	return path
}

// A clean environment is not enough: when this process's parent chain
// carries an agent identity (an agent that ran env -u BB_THREAD_ID), a
// raise, clear or replacement of an unreadable file is refused and nothing
// is written, and a lowering is recorded as an unverified session. With a
// person's chain the same commands are allowed.
func TestCeilingCommandChecksTheProcessChain(t *testing.T) {
	path := useCeiling(t)
	ceilingChainAgent = func() bool { return true }
	if code, _, errs := ceilingAs(t, true, "set", "high"); code != exitOK {
		t.Fatalf("lowering from a chain agent: %d %s", code, errs)
	}
	before, _ := os.ReadFile(path)
	for _, args := range [][]string{{"set", "max"}, {"clear"}} {
		code, _, errs := ceilingAs(t, true, args...)
		if code != exitUsage || !strings.Contains(errs, ceilingPersonOnly) {
			t.Fatalf("chain agent %v: %d %s", args, code, errs)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
			t.Fatalf("chain agent %v wrote the file", args)
		}
	}
	c, err := config.LoadEffortCeiling(path)
	if err != nil || len(c.History) != 1 || c.History[0].Caller != "unverified_session" || c.By != "unverified session" {
		t.Fatalf("lowering recorded as: %+v %v", c, err)
	}
	write(t, path, "{", 0o600)
	if code, _, _ := ceilingAs(t, true, "set", "minimal"); code != exitUsage {
		t.Fatal("chain agent replaced an unreadable file")
	}
	ceilingChainAgent = func() bool { return false }
	if code, _, errs := ceilingAs(t, true, "clear"); code != exitOK {
		t.Fatalf("person chain clears: %d %s", code, errs)
	}
	if code, _, errs := ceilingAs(t, true, "set", "max"); code != exitOK {
		t.Fatalf("person chain sets: %d %s", code, errs)
	}
	if c, _ := config.LoadEffortCeiling(path); c.History[len(c.History)-1].Caller != "person" {
		t.Fatalf("person not recorded: %+v", c.History)
	}
}

// ceilingAs runs the command as a person (no BB thread, no supervision
// marker) or as a BB thread.
func ceilingAs(t *testing.T, person bool, args ...string) (int, string, string) {
	t.Helper()
	lookup := func(k string) (string, bool) {
		if !person && k == "BB_THREAD_ID" {
			return "thr_example_lane", true
		}
		return "", false
	}
	var out, errs bytes.Buffer
	code := ceilingRun(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args, lookup, time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC))
	return code, out.String(), errs.String()
}

// Lowering is open to any caller; raising, clearing and replacing an
// unreadable file are a person's. Each change is recorded with the kind of
// caller, and a refused change writes nothing.
func TestCeilingCommandLowerOpenRaisePersonOnly(t *testing.T) {
	path := useCeiling(t)
	if code, out, _ := ceilingAs(t, false, "show"); code != exitOK || !strings.Contains(out, "No effort ceiling") {
		t.Fatalf("show with none: %d %s", code, out)
	}
	// From none to high is lowering: a BB thread may.
	if code, out, errs := ceilingAs(t, false, "set", "high"); code != exitOK || !strings.Contains(out, "Done.") {
		t.Fatalf("agent sets high from none: %d %s %s", code, out, errs)
	}
	// high to medium lowers again.
	if code, _, errs := ceilingAs(t, false, "set", "medium"); code != exitOK {
		t.Fatalf("agent lowers to medium: %d %s", code, errs)
	}
	before, _ := os.ReadFile(path)
	// Raising and clearing are refused for the agent, and nothing is written.
	for _, args := range [][]string{{"set", "xhigh"}, {"set", "high"}, {"clear"}} {
		code, _, errs := ceilingAs(t, false, args...)
		if code != exitUsage || !strings.Contains(errs, ceilingPersonOnly) {
			t.Fatalf("agent %v: %d %s", args, code, errs)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
			t.Fatalf("agent %v wrote the file", args)
		}
	}
	// A dry run by a person writes nothing.
	if code, out, _ := ceilingAs(t, true, "set", "xhigh", "--dry-run"); code != exitOK || !strings.Contains(out, "Dry run") {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("dry run wrote the file")
	}
	// A person raises it.
	if code, _, errs := ceilingAs(t, true, "set", "xhigh"); code != exitOK {
		t.Fatalf("person raises: %d %s", code, errs)
	}
	if code, out, _ := ceilingAs(t, true, "set", "xhigh"); code != exitOK || !strings.Contains(out, "already xhigh") {
		t.Fatalf("unchanged: %d %s", code, out)
	}
	code, out, _ := ceilingAs(t, false, "show", "--json")
	var got ceilingOut
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != exitOK {
		t.Fatalf("show json: %d %s", code, out)
	}
	if got.Effort != "xhigh" || got.By != "person" || len(got.Changes) != 3 {
		t.Fatalf("show: %+v", got)
	}
	if c := got.Changes[0]; c.From != "medium" || c.To != "xhigh" || c.Caller != "person" || c.Via != "command" {
		t.Fatalf("newest change: %+v", c)
	}
	if c := got.Changes[2]; c.From != "none" || c.To != "high" || c.Caller != "bb_thread" {
		t.Fatalf("oldest change: %+v", c)
	}
	if strings.Contains(out, "thr_example_lane") {
		t.Fatal("show names a thread")
	}
	// An unreadable file: only a person replaces it, even with a lower level.
	write(t, path, "not json", 0o600)
	if code, _, errs := ceilingAs(t, false, "set", "minimal"); code != exitUsage || !strings.Contains(errs, ceilingPersonOnly) {
		t.Fatalf("agent replaces unreadable: %d %s", code, errs)
	}
	if code, _, errs := ceilingAs(t, true, "clear"); code != exitOK {
		t.Fatalf("person clears unreadable: %d %s", code, errs)
	}
	if code, _, _ := ceilingAs(t, true, "set", "extreme"); code != exitUsage {
		t.Fatal("unknown level accepted")
	}
}

// validate refuses the fixture loop once the ceiling is below a route's
// effort, naming the rule and the route, and accepts it at the route's
// effort; doctor reports the same and nothing changes on disk. The fixture's
// claude-other-account route runs at medium.
func TestValidateRefusesALoopAboveTheCeiling(t *testing.T) {
	path := useCeiling(t)
	f := newFixture(t)
	if code, _, errs := f.run("validate"); code != exitOK {
		t.Fatalf("no ceiling: %s", errs)
	}
	if _, out, _ := f.run("doctor", "--offline", "--json"); strings.Contains(out, "effort_ceiling") {
		t.Fatalf("doctor without a ceiling: %s", out)
	}
	who := config.TimingChanger{By: "person", Caller: "person", Via: "command"}
	at := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	if _, err := config.SetEffortCeiling(path, "medium", who, at); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.run("validate"); code != exitOK || !strings.Contains(out, "ok: ") {
		t.Fatalf("at the ceiling: %d %s %s", code, out, errs)
	}
	if _, err := config.SetEffortCeiling(path, "low", who, at); err != nil {
		t.Fatal(err)
	}
	before := snapshotDir(t, filepath.Dir(f.cfg))
	code, out, errs := f.run("validate")
	if code != exitFailed || strings.Contains(out, "ok: ") {
		t.Fatalf("above the ceiling: %d %s %s", code, out, errs)
	}
	if !strings.Contains(errs, ceilingRule) || !strings.Contains(errs, "route claude-other-account runs effort medium, above the ceiling low") {
		t.Fatalf("refusal does not name the rule and route: %s", errs)
	}
	_, out, _ = f.run("doctor", "--offline", "--json")
	if !strings.Contains(out, `"effort_ceiling.1"`) || !strings.Contains(out, "claude-other-account") {
		t.Fatalf("doctor: %s", out)
	}
	if after := snapshotDir(t, filepath.Dir(f.cfg)); after != before {
		t.Fatal("validate or doctor changed the loop's files")
	}
	// An unreadable ceiling refuses too, on the cautious side.
	write(t, path, "{", 0o600)
	if code, _, errs := f.run("validate"); code != exitFailed || !strings.Contains(errs, "cannot be read") {
		t.Fatalf("unreadable: %d %s", code, errs)
	}
}
