package supervise

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
)

const awayLineFixture = "[looptender:away id=aw-7f3c level=routine until=2030-03-04T12:40Z extras=- record=away/state.json]\n"

type renamedAdapter struct {
	*fakeAdapter
	name string
}

func (a renamedAdapter) Name() string { return a.name }

func runAwayChecks(t *testing.T, name, line string) (actions, sent []string) {
	t.Helper()
	old := prompt.AwayWakeLine
	prompt.AwayWakeLine = func(config.Loop) string { return line }
	defer func() { prompt.AwayWakeLine = old }()
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	for i := range 12 {
		o := w.opts(t0.Add(time.Duration(i) * 5 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return renamedAdapter{p, name}, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		actions = append(actions, fmt.Sprintf("%s: %s", res.Action, res.Reason))
	}
	return actions, p.sent
}

func TestAwayLineReachesEveryAdapterAndChangesNoDecision(t *testing.T) {
	for _, name := range []string{"bb", "claude", "codex", "cursor", "antigravity", "process", "example-defined"} {
		t.Run(name, func(t *testing.T) {
			plainActions, plain := runAwayChecks(t, name, "")
			awayActions, sent := runAwayChecks(t, name, awayLineFixture)
			if strings.Join(awayActions, "\n") != strings.Join(plainActions, "\n") {
				t.Fatalf("the away line changed what the checks did:\n%s\nwithout it:\n%s", strings.Join(awayActions, "\n"), strings.Join(plainActions, "\n"))
			}
			if len(sent) == 0 || len(sent) != len(plain) {
				t.Fatalf("%d sends with the line, %d without", len(sent), len(plain))
			}
			for i, m := range sent {
				if strings.Count(m, "\n"+awayLineFixture) != 1 || strings.Contains(plain[i], "looptender:away") {
					t.Fatalf("send %d: %q; without: %q", i, m, plain[i])
				}
			}
		})
	}
}

func TestAwayLineNeverRidesARepromptAfterARefusal(t *testing.T) {
	old := prompt.AwayWakeLine
	prompt.AwayWakeLine = func(config.Loop) string { return awayLineFixture }
	defer func() { prompt.AwayWakeLine = old }()
	for class, want := range map[string]int{"refused": 0, "error": 1} {
		errClass := decide.ErrRefused
		if class == "error" {
			errClass = decide.ErrUnknown
		}
		w, p := declinedWorld(t, errClass)
		for i := range 12 {
			runTick(t, w, t0.Add(time.Duration(i)*5*time.Minute))
		}
		if len(p.sent) == 0 {
			t.Fatalf("%s: nothing was sent, so the case was not exercised", class)
		}
		for _, m := range p.sent {
			if got := strings.Count(m, "[looptender:away"); got != want {
				t.Fatalf("%s: %d away lines, want %d: %q", class, got, want, m)
			}
		}
	}
}

func TestAwayLineNeverRidesAPromptThatFollowsARestriction(t *testing.T) {
	old := prompt.AwayWakeLine
	prompt.AwayWakeLine = func(config.Loop) string { return awayLineFixture }
	defer func() { prompt.AwayWakeLine = old }()
	for class, handsOff := range map[decide.ErrorClass]bool{decide.ErrUnknown: false, decide.ErrOverloaded: true} {
		w, p := declinedWorld(t, decide.ErrRestricted)
		runTick(t, w, t0)
		resume(t, w)
		res := runTick(t, w, t0.Add(time.Hour))
		if res.Reason != decide.DeclineAcknowledgedReason || len(p.sent) != 1 {
			t.Fatalf("%s: the re-prompt was not sent: %s %q", class, res.Reason, p.sent)
		}
		p.obs = decide.Observation{State: decide.Error, ErrorClass: class}
		for i := range 12 {
			res = runTick(t, w, t0.Add(time.Hour+time.Duration(i+1)*10*time.Minute))
			if res.Handoff != nil {
				break
			}
		}
		var sent []string
		for _, a := range w.adapters {
			sent = append(sent, a.sent...)
		}
		if len(sent) < 2 || (res.Handoff != nil) != handsOff {
			t.Fatalf("%s: the prompt after the restricted turn was not exercised: %q", class, sent)
		}
		for _, m := range sent {
			if strings.Contains(m, "looptender:away") {
				t.Fatalf("%s: a prompt after a restriction carries the line: %q", class, m)
			}
		}
		if handsOff {
			continue
		}
		before := len(p.sent)
		resume(t, w)
		p.obs = decide.Observation{State: decide.Idle}
		for i := range 6 {
			runTick(t, w, t0.Add(5*time.Hour+time.Duration(i)*10*time.Minute))
		}
		if len(p.sent) == before || strings.Count(p.sent[before], awayLineFixture) != 1 {
			t.Fatalf("the wake after a turn that ended normally lacks the line: %q", p.sent[before:])
		}
	}
}
