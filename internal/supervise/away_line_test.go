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
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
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
	fixedAway(t, t0.Add(-time.Hour))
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
		for i, step := range []struct {
			name      string
			obs       decide.Observation
			awaySince time.Duration
			carries   bool
		}{
			{"an interrupted turn", decide.Observation{State: decide.Idle}, 5 * time.Hour, false},
			{"a turn that ended before the restriction", decide.Observation{State: decide.Idle, TurnCompletedAt: t0.Add(-time.Hour)}, 5 * time.Hour, false},
			{"a turn that ended normally", decide.Observation{State: decide.Idle, TurnCompletedAt: t0.Add(4 * time.Hour)}, -time.Hour, true},
		} {
			prompt.AwaySince = func(config.Loop) time.Time { return t0.Add(step.awaySince) }
			before := len(p.sent)
			resume(t, w)
			p.obs = step.obs
			for j := range 6 {
				runTick(t, w, t0.Add(time.Duration(5+2*i)*time.Hour+time.Duration(j)*10*time.Minute))
			}
			if len(p.sent) == before {
				t.Fatalf("%s: no wake followed", step.name)
			}
			for _, m := range p.sent[before:] {
				if strings.Contains(m, awayLineFixture) != step.carries {
					t.Fatalf("%s: the wake carries the line = %v: %q", step.name, !step.carries, m)
				}
			}
		}
	}
}

func personResumes(t *testing.T, w *world, at time.Time) {
	t.Helper()
	resume(t, w)
	if err := incident.Append(w.dir, incident.Record{Kind: "control", CheckStartedAt: at, ControlBefore: &incident.Controls{Enabled: true, AwaitingUser: true}, ControlAfter: &incident.Controls{Enabled: true}, ControlChange: &incident.ControlChange{Operation: "resume", SaveObservedAt: at, Caller: "terminal"}}); err != nil {
		t.Fatal(err)
	}
}

func TestWhereATurnsEndCannotBeToldTheLineWaitsForAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		class   decide.ErrorClass
		since   time.Duration
		resumed time.Duration
		again   time.Duration
		carries bool
	}{
		"refused, nobody stepped in":                       {class: decide.ErrRefused, since: -time.Hour},
		"refused, a new absence":                           {class: decide.ErrRefused, since: 4 * time.Hour, carries: true},
		"refused, a new absence, refused again":            {class: decide.ErrRefused, since: 4 * time.Hour, again: 4*time.Hour + 30*time.Minute},
		"refused, resumed":                                 {class: decide.ErrRefused, since: -time.Hour, resumed: 4 * time.Hour, carries: true},
		"refused, resumed, refused again after the prompt": {class: decide.ErrRefused, since: -time.Hour, resumed: 3 * time.Hour, again: 4 * time.Hour},
		"restricted, resumed":                              {class: decide.ErrRestricted, since: -time.Hour, resumed: 3 * time.Hour, carries: true},
		"restricted, resumed, restricted again":            {class: decide.ErrRestricted, since: -time.Hour, resumed: 2 * time.Hour, again: 4 * time.Hour},
	} {
		fixedAway(t, t0.Add(tc.since))
		w, p := declinedWorld(t, tc.class)
		p.cannotTell = true
		runTick(t, w, t0)
		if tc.resumed > 0 {
			personResumes(t, w, t0.Add(tc.resumed))
			runTick(t, w, t0.Add(tc.resumed+time.Minute))
		}
		if tc.again > 0 {
			runTick(t, w, t0.Add(tc.again))
			resume(t, w)
		}
		for _, m := range p.sent {
			if strings.Contains(m, awayLineFixture) {
				t.Fatalf("%s: a prompt after the refusal carries the line: %q", name, m)
			}
		}
		p.obs = decide.Observation{State: decide.Idle, TurnCompletedAt: t0.Add(5 * time.Hour)}
		before := len(p.sent)
		for i := range 6 {
			runTick(t, w, t0.Add(6*time.Hour+time.Duration(i)*10*time.Minute))
		}
		if len(p.sent) == before {
			t.Fatalf("%s: no wake followed", name)
		}
		for _, m := range p.sent[before:] {
			if strings.Contains(m, awayLineFixture) != tc.carries {
				t.Fatalf("%s: the wake carries the line = %v: %q", name, !tc.carries, m)
			}
		}
	}
}

func TestAGoneSessionNeverSettlesADecline(t *testing.T) {
	fixedAway(t, t0.Add(-time.Hour))
	w, p := declinedWorld(t, decide.ErrRestricted)
	runTick(t, w, t0)
	resume(t, w)
	p.obs = decide.Observation{State: decide.Idle, Gone: true, TurnCompletedAt: t0.Add(30 * time.Minute)}
	runTick(t, w, t0.Add(time.Hour))
	if st, err := state.Load(w.dir); err != nil || st.DeclineHeldAt.IsZero() {
		t.Fatalf("a session that is gone cleared the mark: %v %v", st.DeclineHeldAt, err)
	}
}

func TestASwitchBackBriefCarriesTheAwayLineOnlyWhenNoDeclineStands(t *testing.T) {
	for name, declined := range map[string]bool{"no decline": false, "after a decline": true} {
		fixedAway(t, t0.Add(-time.Hour))
		w, p, _ := switchBackWorld(t)
		if declined {
			st, err := state.Load(w.dir)
			if err != nil {
				t.Fatal(err)
			}
			st.DeclineHeldAt = t0
			if err := state.Save(w.dir, st); err != nil {
				t.Fatal(err)
			}
		}
		w.probeOK["primary"] = true
		p.obs = decide.Observation{State: decide.Idle}
		before := len(p.sent)
		if res := runTick(t, w, t0.Add(3*time.Hour)); res.Action != "switch_back" || len(p.sent) != before+1 {
			t.Fatalf("%s: no switch-back brief was sent: %+v", name, res)
		}
		if got := strings.Contains(p.sent[before], awayLineFixture); got == declined {
			t.Fatalf("%s: the brief carries the line = %v: %q", name, got, p.sent[before])
		}
	}
}

func fixedAway(t *testing.T, since time.Time) {
	t.Helper()
	line, at := prompt.AwayWakeLine, prompt.AwaySince
	t.Cleanup(func() { prompt.AwayWakeLine, prompt.AwaySince = line, at })
	prompt.AwayWakeLine = func(config.Loop) string { return awayLineFixture }
	prompt.AwaySince = func(config.Loop) time.Time { return since }
}
