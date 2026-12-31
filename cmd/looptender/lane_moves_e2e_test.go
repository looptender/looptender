//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func laneMovesFixture(t *testing.T, lanes string) *fixture {
	t.Helper()
	f := newFixture(t)
	bin := filepath.Join(f.dir, "bin")
	write(t, filepath.Join(f.dir, "fallbacks.yaml"), fmt.Sprintf(`version: 1
redundancy: {min_healthy: 1, span: none}
probe: {every: 4h, ttl: 6h, timeout: 10s}
candidates:
  - id: small
    adapter: bb
    provider: claude-code
    group: small-model-limit
    bb: {thread: thr_primary, cli: %[1]s/bb, switch_in_place: true, model: example-small, reasoning: low%[2]s}
    probe: {model: example-small, cli: %[1]s/claude}
`, bin, lanes), 0o600)
	b, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := strings.Replace(string(b), "bb: {thread: thr_primary, cli:", "bb: {thread: thr_primary, model: example-large, reasoning: high, cli:", 1)
	if cfg == string(b) {
		t.Fatal("fixture config changed")
	}
	write(t, f.cfg, cfg, 0o600)
	f.run("enable")
	write(t, filepath.Join(f.bbDir, "thr_primary.children"), `[{"id":"thr_child_a"}]`, 0o600)
	for _, status := range []string{"active", "error"} {
		write(t, filepath.Join(f.bbDir, "thr_child_a.show"), fmt.Sprintf(`{"thread":{"id":"thr_child_a","parentThreadId":"thr_primary","status":%q,"queuedMessageCount":0}}`, status), 0o600)
		f.tick()
	}
	return f
}

func TestEndToEndStatusAllowsForLanesMovedAtALimit(t *testing.T) {
	said := func(f *fixture, command string) string {
		code, out, errs := f.run(command)
		if code != exitOK {
			t.Fatalf("%s: %d %s %s", command, code, out, errs)
		}
		return out
	}
	f := laneMovesFixture(t, ", lanes: same")
	out := said(f, "status")
	for _, want := range []string{
		"lanes at a limit: a lane that stops at a usage limit moves down this loop's list to example-small",
		"as last recorded, not read from BB now",
		"1 direct child thread(s) in error at that check (historical); keepgoing does not otherwise retry or message them, and stops them only for stop --lanes; a lane at a usage limit may be moved and told to continue",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "does not retry or message them") {
		t.Errorf("status contradicts itself:\n%s", out)
	}
	if out := said(f, "context"); !strings.Contains(out, `may change the model of a lane that stopped at a usage limit and tell it "Please continue."`) || strings.Contains(out, "does not message or create them") {
		t.Errorf("context:\n%s", out)
	}
	if out := said(f, "timeline"); !strings.Contains(out, "keepgoing messages one only when it moves it at a usage limit under lanes: same") {
		t.Errorf("timeline:\n%s", out)
	}
	f = laneMovesFixture(t, "")
	if out := said(f, "status"); strings.Contains(out, "lanes at a limit:") || !strings.Contains(out, "keepgoing does not retry or message them, and stops them only for stop --lanes\n") {
		t.Errorf("status without the setting:\n%s", out)
	}
	if out := said(f, "context"); !strings.Contains(out, "does not message or create them") {
		t.Errorf("context without the setting:\n%s", out)
	}
	if out := said(f, "timeline"); !strings.Contains(out, "(keepgoing does not message children; it retries one only under bb.children.retry_errored, and stops one only for stop --lanes)") {
		t.Errorf("timeline without the setting:\n%s", out)
	}
}

func TestEndToEndStatusKeepsNamingLanesThatNeedAPerson(t *testing.T) {
	for phase, want := range map[state.LaneMovePhase]string{
		state.LaneMoveUnknown:    "look at it in BB: 1 left on example-small; it is not known whether it was told to continue",
		state.LaneMoveNotSetBack: "look at it in BB: 1 left on example-small; something else changed on it",
		state.LaneMoveChanging:   "left on example-small: 1, not told to continue; the last check could not read it",
	} {
		f := laneMovesFixture(t, ", lanes: same")
		dir := filepath.Join(f.dir, "state")
		key, err := state.LaneKey(dir)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC().Add(-time.Hour)
		m := state.LaneMove{Phase: phase, Turn: decide.FailedTurn{Request: "example", Start: 2, Error: 4}, Seq: 1, Step: "small", From: "example-large", To: "example-small",
			Provider: "claude-code", Effort: "medium", Ceiling: "low", Asked: "low", Shown: state.LaneOptions{Model: "example-small", Effort: "low"}, Left: "example-small", At: at, Tried: map[string]time.Time{"small": at}}
		if phase == state.LaneMoveUnknown {
			m.On, m.Was = m.To, m.From
		}
		if err := state.SaveLaneMoves(dir, &state.LaneMoves{DayStart: at, DayMoves: 1, Lanes: map[string]state.LaneMove{state.LaneHash(key, "thr_child_a"): m}}); err != nil {
			t.Fatal(err)
		}
		check := func(on bool) {
			t.Helper()
			f.tick()
			f.tick()
			code, out, errs := f.run("status")
			if code != exitOK || !strings.Contains(out, want) || strings.Contains(out, "moving lanes is off") == on {
				t.Errorf("%s, on %v: %d %s\n%s", phase, on, code, errs, out)
			}
			code, out, errs = f.run("status", "--json")
			var v struct {
				LaneMoves laneMovesStatus `json:"laneMoves"`
			}
			if err := json.Unmarshal([]byte(out), &v); code != exitOK || err != nil {
				t.Fatalf("%d %v %s", code, err, errs)
			}
			s := v.LaneMoves
			waits := len(s.ForPerson) == 1 && s.ForPerson[0].On == "example-small" && len(s.LeftOn) == 0
			if phase == state.LaneMoveChanging {
				waits = len(s.LeftOn) == 1 && s.LeftOn[0].Unread && s.LeftOn[0].On == "example-small" && len(s.ForPerson) == 0
			}
			if s.On != on || !waits {
				t.Errorf("%s, on %v: %+v", phase, on, s)
			}
		}
		check(true)
		list := filepath.Join(f.dir, "fallbacks.yaml")
		b, err := os.ReadFile(list)
		if err != nil {
			t.Fatal(err)
		}
		write(t, list, strings.Replace(string(b), ", lanes: same", "", 1), 0o600)
		check(false)
	}
}
