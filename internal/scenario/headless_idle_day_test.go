package scenario

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const (
	idleDayInterval = 5 * time.Minute
	idleDayChecks   = int(24 * time.Hour / idleDayInterval)
)

type idleDay struct {
	name    string
	spacing map[string]any
	checks  int
	window  int
	day     int
	held    bool
}

var idleDays = []idleDay{
	{name: "no idle_spacing key", checks: 12, window: 12, day: idleDayChecks},
	{name: "setup's idle_spacing", spacing: map[string]any{"first": "10m", "max": "50m"}, checks: 48, window: 7, day: 31},
	{name: "idle_spacing with hold_after", spacing: map[string]any{"first": "10m", "max": "50m", "hold_after": 6}, checks: 46, window: 6, day: 6, held: true},
}

func idleDayReplay(first, max time.Duration, checks int) int {
	var r decide.IdleReplay
	sends := 0
	for i := 0; i < checks; i++ {
		var spaced bool
		r, spaced = decide.ReplayIdleSpacing(r, first, max, i > 0, scenarioStart.Add(time.Duration(i)*idleDayInterval))
		if !spaced {
			sends++
		}
	}
	return sends
}

func TestIdleDayReplay(t *testing.T) {
	if got := idleDayReplay(10*time.Minute, 50*time.Minute, idleDayChecks); got != 31 {
		t.Fatalf("setup's idle_spacing sends %d idle wakes in a day of %d checks", got, idleDayChecks)
	}
	if got := idleDayReplay(10*time.Minute, 50*time.Minute, 48); got != 7 {
		t.Fatalf("setup's idle_spacing sends %d idle wakes in the first 48 checks", got)
	}
	if got := idleDayReplay(0, 0, idleDayChecks); got != idleDayChecks {
		t.Fatalf("without the key, %d idle wakes in %d checks", got, idleDayChecks)
	}
}

func TestScenarioHeadlessIdleDay(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex"} {
		for _, day := range idleDays {
			t.Run(cli+"/"+day.name, func(t *testing.T) {
				t.Parallel()
				runHeadlessIdleDay(t, cli, day)
			})
		}
	}
}

func runHeadlessIdleDay(t *testing.T, cli string, day idleDay) {
	w := NewWorld(t, scenarioStart)
	w.InitHeadless(cli)
	w.EditConfig(func(loop map[string]any) {
		p, _ := loop["progress"].(map[string]any)
		delete(p, "idle_spacing")
		if day.spacing != nil {
			p["idle_spacing"] = day.spacing
		}
	})
	w.Control("enable")
	start := w.Now
	var sends []Send
	var s *Step
	heldAt := -1
	for i := 0; i < day.checks; i++ {
		w.Advance(idleDayInterval)
		s = w.Tick()
		sends = append(sends, s.Sent...)
		if heldAt < 0 && s.Status.Control.AwaitingUser {
			heldAt = i + 1
			w.Check(s, "the hold names the idle rule", reasonHas(s, "idle wake(s) in a row changed nothing"))
		}
	}
	w.Check(s, "sends in the checked window at the default 5m interval", check(len(sends) == day.window, "sent %d turns in %d checks, want %d", len(sends), day.checks, day.window))
	w.Check(s, "held for a person", check((heldAt >= 0) == day.held, "held at check %d, want held %v", heldAt, day.held))
	for i, m := range sends {
		w.Check(s, fmt.Sprintf("turn %d", i+1), all(
			check(m.Kind == "turn" && m.Thread == cli, "sent %s to %s", m.Kind, m.Thread),
			check(i == 0 && m.Mode == "" || i > 0 && m.Mode == headlessSession, "resumed %q, want the saved session", m.Mode),
			check(strings.Contains(m.Message, scenarioTask), "the wake does not carry the task"),
		))
	}
	t.Logf("%s, %s: %d sends in %d checks; held at check %d", cli, day.name, len(sends), day.checks, heldAt)
	if !day.held {
		return
	}
	w.At(start.Add(time.Duration(idleDayChecks) * idleDayInterval))
	s = w.Tick()
	w.Check(s, "still held at the end of the day, nothing more sent", all(action(s, "none"), nothingSent(s), holds(s, "awaitingUser")))
	sends = append(sends, s.Sent...)
	w.Check(s, "sends over the whole day", check(len(sends) == day.day, "sent %d turns in the day, want %d", len(sends), day.day))
	w.Advance(5 * time.Minute)
	w.Control("resume")
	w.Advance(time.Minute)
	s = w.Tick()
	w.Check(s, "a person's resume wakes the session at the next check", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli, Mode: headlessSession}), holds(s)))
}

func TestScenarioHeadlessIdleSpacingMustWake(t *testing.T) {
	t.Parallel()
	for _, cli := range []string{"claude", "codex"} {
		t.Run(cli, func(t *testing.T) {
			t.Parallel()
			runHeadlessMustWake(t, cli)
		})
	}
}

func runHeadlessMustWake(t *testing.T, cli string) {
	w := NewWorld(t, scenarioStart)
	w.InitHeadless(cli)
	w.EditConfig(func(loop map[string]any) {
		loop["prompt_goal"] = true
		loop["prompt_goal_on_change"] = true
	})
	spec := filepath.Join(w.Root, "goal.json")
	if err := os.WriteFile(spec, []byte(`{"title":"Example goal","objectiveRefs":["example/objective.md"],"acceptanceRefs":["example/acceptance.md"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Must("goal", "create", "-c", w.Config, "--file", spec)
	w.Control("enable")
	resumed := Send{Kind: "turn", Thread: cli, Mode: headlessSession}
	const shortGoal = "unchanged since the last full copy"
	tick := func(after time.Duration) *Step {
		w.Advance(after)
		return w.Tick()
	}

	s := tick(5 * time.Minute)
	w.Check(s, "first wake carries the full goal", all(action(s, "wake"), sentExactly(s, Send{Kind: "turn", Thread: cli}), check(!strings.Contains(s.Sent[0].Message, shortGoal), "short goal on the first send")))
	s = tick(5 * time.Minute)
	w.Check(s, "the first wake changed nothing: the next check is spaced", all(action(s, "none"), reasonIs(s, "idle; previous idle wakes changed nothing looptender can see; next idle wake spaced"), nothingSent(s)))
	s = tick(5 * time.Minute)
	w.Check(s, "after the wait: one wake into the exact saved session, with the one-line goal form", all(action(s, "wake"), sentExactly(s, resumed), sentContains(s, shortGoal)))
	s = tick(5 * time.Minute)
	w.Check(s, "spaced again", all(action(s, "none"), nothingSent(s)))

	anotherRecordedTurn(t, w)
	s = tick(time.Minute)
	w.Check(s, "a turn no idle wake started, as a lane-result wake leaves one, wakes at once", all(action(s, "wake"), sentExactly(s, resumed)))
	s = tick(5 * time.Minute)
	w.Check(s, "spaced after that wake", all(action(s, "none"), nothingSent(s)))

	w.Must("goal", "revise", "-c", w.Config, "--id", goalID(t, w), "--revision", "1", "--file", spec)
	s = tick(time.Minute)
	w.Check(s, "a goal revision wakes at once, with the full goal", all(action(s, "wake"), sentExactly(s, resumed), check(!strings.Contains(s.Sent[0].Message, shortGoal), "short goal after a revision")))
	s = tick(5 * time.Minute)
	w.Check(s, "spaced after the revision's wake", all(action(s, "none"), nothingSent(s)))

	w.Commit("feat: fictional work")
	s = tick(time.Minute)
	w.Check(s, "Git progress wakes at once", all(action(s, "wake"), sentExactly(s, resumed)))
	s = tick(5 * time.Minute)
	w.Check(s, "spaced after the progress wake", all(action(s, "none"), nothingSent(s)))

	w.Control("pause")
	s = tick(time.Hour)
	w.Check(s, "pause wins", all(action(s, "none"), reasonIs(s, "paused"), nothingSent(s)))
	w.Control("resume")
	s = tick(time.Minute)
	w.Check(s, "a person's resume wakes at once", all(action(s, "wake"), sentExactly(s, resumed)))
	s = tick(5 * time.Minute)
	w.Check(s, "spaced after the resume's wake", all(action(s, "none"), nothingSent(s)))

	w.Control("stop")
	s = tick(time.Hour)
	w.Check(s, "stop wins", all(action(s, "none"), nothingSent(s)))
}

func anotherRecordedTurn(t *testing.T, w *World) {
	t.Helper()
	path := filepath.Join(filepath.Dir(w.Config), "state", "targets", "primary", "run.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	rec["stopKey"] = "stop_example_other_turn"
	rec["startedAt"] = w.Now.Format(time.RFC3339Nano)
	if b, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func goalID(t *testing.T, w *World) string {
	t.Helper()
	r := w.Must("goal", "show", "-c", w.Config, "--json")
	i := strings.Index(r.Stdout, `"id":"`)
	if i < 0 {
		i = strings.Index(r.Stdout, `"id": "`)
		if i < 0 {
			t.Fatalf("no goal id in %s", r.Stdout)
		}
		i++
	}
	rest := r.Stdout[i+6:]
	return rest[:strings.Index(rest, `"`)]
}
