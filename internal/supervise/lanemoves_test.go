package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

type fakeLane struct {
	facts      decide.LaneFacts
	own        adapter.OwnRetry
	options    decide.ThreadOptions
	sent       []string
	set        []string
	setErr     error
	sendErr    error
	onSet      func()
	onSend     func()
	afterSet   func(*decide.ThreadOptions)
	unreadable bool
}

func (l *fakeLane) SetModel(_ context.Context, model, effort string) error {
	l.set = append(l.set, model+" "+effort)
	if l.setErr != nil {
		return l.setErr
	}
	l.options.Model = model
	if effort != "" {
		l.options.Reasoning = effort
	}
	if l.afterSet != nil {
		l.afterSet(&l.options)
	}
	if l.onSet != nil {
		l.onSet()
	}
	return nil
}

func (l *fakeLane) ThreadOptions(context.Context) decide.ThreadOptions {
	if l.unreadable {
		return decide.ThreadOptions{}
	}
	return l.options
}

func (l *fakeLane) Send(_ context.Context, p string, _ adapter.Mode) error {
	l.sent = append(l.sent, p)
	if l.onSend != nil {
		l.onSend()
	}
	return l.sendErr
}

type moverAdapter struct {
	*fakeAdapter
	lanes  map[string]*fakeLane
	looked []string
}

func (m *moverAdapter) InspectParkedLane(_ context.Context, id string, _ bool) (decide.LaneFacts, adapter.OwnRetry, error) {
	m.looked = append(m.looked, id)
	return m.lanes[id].facts, m.lanes[id].own, nil
}

func (m *moverAdapter) LaneSession(id string) (adapter.LaneSession, bool) {
	l, ok := m.lanes[id]
	return l, ok
}

type moveWorld struct {
	*world
	a *moverAdapter
}

const (
	laneLarge = "example-large"
	laneSmall = "example-small"
	laneTiny  = "example-tiny"
)

func parkedAtLimit(model string, resets time.Time) *fakeLane {
	return &fakeLane{
		facts: decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrRateLimit, ResetsAt: resets, TurnModel: model},
		options: decide.ThreadOptions{Read: true, State: decide.Error, Provider: "claude-code", OptionsKnown: true, Model: model,
			Reasoning: "medium", Permission: "accept-edits"},
	}
}

func newMoveWorld(t *testing.T, ids ...string) *moveWorld {
	t.Helper()
	w := newWorld(t, true, true)
	w.cfg.Loop.Agent.BB.Model, w.cfg.Loop.Agent.BB.Reasoning = laneLarge, "high"
	w.cfg.Loop.Limits.MaxSends = 1000
	w.cfg.Loop.SwitchBack.RetryEvery.Duration, w.cfg.Loop.SwitchBack.RetryMax.Duration = config.DefaultSwitchBackRetry, 4*time.Hour
	w.cfg.FallbackSet.Redundancy = config.Redundancy{MinHealthy: 1, Span: "candidate"}
	mk := func(id, model, effort string) config.Candidate {
		c := config.Candidate{ID: id, Probe: config.Probe{Kind: "command", Command: []string{"x"}}}
		c.Agent = config.Agent{Adapter: "bb", Provider: "claude-code", Group: id, BB: &config.BB{Thread: "thr_primary", SwitchInPlace: true, Model: model, Reasoning: effort, Lanes: config.LanesSame}}
		return c
	}
	w.cfg.FallbackSet.Candidates = []config.Candidate{mk("small", laneSmall, "high"), mk("tiny", laneTiny, "low")}
	w.probeOK = map[string]bool{"small": true, "tiny": true}
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for id := range w.probeOK {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	m := &moveWorld{world: w, a: &moverAdapter{fakeAdapter: w.primary(decide.Observation{State: decide.Active}), lanes: map[string]*fakeLane{}}}
	for _, id := range ids {
		m.a.lanes[id] = parkedAtLimit(laneLarge, t0.Add(48*time.Hour))
	}
	m.a.obs.ActiveChildren, m.a.obs.ActiveChildIDs = len(ids), ids
	m.tick(t, t0.Add(-30*time.Minute))
	m.failed(ids...)
	return m
}

func (m *moveWorld) failed(ids ...string) {
	m.a.obs.ActiveChildren, m.a.obs.ActiveChildIDs, m.a.obs.ErroredChildren = 0, nil, ids
}

func (m *moveWorld) tick(t *testing.T, at time.Time) Result {
	t.Helper()
	opts := m.opts(at)
	opts.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return m.a, nil }
	res, err := Tick(context.Background(), m.cfg, opts)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

func (m *moveWorld) record(t *testing.T, id string) state.LaneMove {
	t.Helper()
	key, err := state.LaneKey(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := state.LoadLaneMoves(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil {
		return state.LaneMove{}
	}
	return rec.Lanes[state.LaneHash(key, id)]
}

func (m *moveWorld) untouched(t *testing.T, name, id string) {
	t.Helper()
	if l := m.a.lanes[id]; len(l.set) != 0 || len(l.sent) != 0 {
		t.Errorf("%s: changed %q, sent %q", name, l.set, l.sent)
	}
}

func TestALaneAtALimitMovesToTheNextModelAndGoesOn(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	sends, _ := state.LoadSends(m.dir)
	res := m.tick(t, t0)
	l := m.a.lanes["thr_lane"]
	if len(l.sent) != 1 || l.sent[0] != "Please continue." || l.options.Model != laneSmall || l.options.Reasoning != "medium" || l.options.Permission != "accept-edits" {
		t.Fatalf("%+v %+v", l, res)
	}
	if res.LaneMoves == nil || res.LaneMoves.Moved != 1 || res.ChildErrorNote {
		t.Fatalf("%+v", res)
	}
	if used, _ := state.LoadSends(m.dir); used != sends+1 {
		t.Fatalf("%d sends counted, want one", used-sends)
	}
	if r := m.record(t, "thr_lane"); r.Phase != state.LaneMoveMoved || r.From != laneLarge || r.To != laneSmall {
		t.Fatalf("%+v", r)
	}
	m.a.obs.ActiveChildren, m.a.obs.ActiveChildIDs, m.a.obs.ErroredChildren = 1, []string{"thr_lane"}, nil
	for i := 1; i <= 3; i++ {
		m.tick(t, t0.Add(time.Duration(i)*20*time.Minute))
	}
	if len(l.sent) != 1 || l.options.Model != laneSmall {
		t.Fatalf("a working lane was touched: %+v", l)
	}
	l.facts.TurnModel, l.facts.ResetsAt = laneSmall, t0.Add(72*time.Hour)
	m.failed("thr_lane")
	m.tick(t, t0.Add(2*time.Hour))
	if len(l.sent) != 2 || l.options.Model != laneTiny || l.options.Reasoning != "low" {
		t.Fatalf("the second step: %+v", l)
	}
	l.facts.TurnModel = laneTiny
	m.tick(t, t0.Add(4*time.Hour))
	if len(l.sent) != 2 || m.record(t, "thr_lane").Stays != decide.LaneStayLastStep || m.record(t, "thr_lane").On != laneTiny {
		t.Fatalf("past the last step: %+v %+v", l, m.record(t, "thr_lane"))
	}
}

func TestALaneIsLeftAlone(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*moveWorld, *fakeLane)
		want decide.LaneStay
	}{
		"BB has its own retry queued": {func(_ *moveWorld, l *fakeLane) {
			l.facts.Queued, l.own = 1, adapter.OwnRetry{Owner: decide.RetryOwn, ID: "example", Queued: 1}
		}, decide.LaneStayOwnRetry},
		"a message is queued":             {func(_ *moveWorld, l *fakeLane) { l.facts.Queued = 1 }, decide.LaneStayQueued},
		"a refusal":                       {func(_ *moveWorld, l *fakeLane) { l.facts.Class = decide.ErrRefused }, decide.LaneStayNotAtLimit},
		"a restriction":                   {func(_ *moveWorld, l *fakeLane) { l.facts.Class = decide.ErrRestricted }, decide.LaneStayNotAtLimit},
		"an unknown error":                {func(_ *moveWorld, l *fakeLane) { l.facts.Class = decide.ErrUnknown }, decide.LaneStayNotAtLimit},
		"the whole login":                 {func(_ *moveWorld, l *fakeLane) { l.facts.Window = decide.LimitWindow{Key: "seven_day"} }, decide.LaneStayAccountLimit},
		"a person changed the model":      {func(_ *moveWorld, l *fakeLane) { l.options.Model = laneTiny }, decide.LaneStayModelChanged},
		"another provider":                {func(_ *moveWorld, l *fakeLane) { l.options.Provider = "codex" }, decide.LaneStayOtherProvider},
		"a background agent still runs":   {func(_ *moveWorld, l *fakeLane) { l.options.Background = 1 }, decide.LaneStayBusy},
		"a model that is not on the list": {func(_ *moveWorld, l *fakeLane) { l.options.Model, l.facts.TurnModel = "example-other", "example-other" }, decide.LaneStayNotListed},
		"no step passed its check":        {func(m *moveWorld, _ *fakeLane) { m.probeOK = nil; (&health.Registry{}).Save(m.dir) }, decide.LaneStayStepsNotReady},
		"few messages left": {func(m *moveWorld, _ *fakeLane) {
			used, _ := state.LoadSends(m.dir)
			m.cfg.Loop.Limits.MaxSends = used + 2
		}, decide.LaneStaySendAllowance},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMoveWorld(t, "thr_lane")
			c.edit(m, m.a.lanes["thr_lane"])
			m.tick(t, t0)
			m.untouched(t, name, "thr_lane")
			if got := m.record(t, "thr_lane").Stays; got != c.want {
				t.Fatalf("%q, want %q", got, c.want)
			}
		})
	}
}

func TestLanesStayWhenNobodyTurnedItOnOrTheLoopIsHeld(t *testing.T) {
	for name, edit := range map[string]func(*moveWorld){
		"not turned on": func(m *moveWorld) {
			for _, c := range m.cfg.FallbackSet.Candidates {
				c.BB.Lanes = ""
			}
		},
		"moving on at a limit is off": func(m *moveWorld) { m.cfg.Loop.Errors.FailoverOn = nil },
		"paused": func(m *moveWorld) {
			control.Update(m.dir, func(f *control.File) { f.Paused = true })
		},
		"stopped": func(m *moveWorld) {
			control.Update(m.dir, func(f *control.File) { f.Stop = true })
		},
		"held for a person": func(m *moveWorld) {
			control.Update(m.dir, func(f *control.File) { f.AwaitingUser = true })
		},
	} {
		m := newMoveWorld(t, "thr_lane")
		edit(m)
		m.tick(t, t0)
		m.untouched(t, name, "thr_lane")
	}
	m := newMoveWorld(t)
	m.a.lanes["thr_old"] = parkedAtLimit(laneLarge, t0.Add(48*time.Hour))
	m.failed("thr_old")
	m.tick(t, t0)
	m.untouched(t, "a lane never seen working", "thr_old")
}

func TestAStopDuringTheMoveSetsTheLaneBack(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	l := m.a.lanes["thr_lane"]
	before, _ := state.LoadSends(m.dir)
	l.onSet = func() { control.Update(m.dir, func(f *control.File) { f.Stop = true }) }
	res := m.tick(t, t0)
	if len(l.sent) != 0 || l.options.Model != laneLarge || l.options.Reasoning != "medium" {
		t.Fatalf("%+v %+v", l, res.LaneMoves)
	}
	if used, _ := state.LoadSends(m.dir); used != before {
		t.Fatalf("%d counted for a message that was not sent", used-before)
	}
	l.onSet = nil
	control.Update(m.dir, func(f *control.File) { f.Stop = false })
	m.tick(t, t0.Add(time.Hour))
	if len(l.sent) != 1 || l.options.Model != laneSmall {
		t.Fatalf("after the stop was lifted: %+v", l)
	}
}

func TestACrashBetweenTheChangeAndTheMessageSendsOnce(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	l := m.a.lanes["thr_lane"]
	path := filepath.Join(m.dir, state.LaneMovesName)
	var atCrash []byte
	l.onSet = func() { atCrash, _ = os.ReadFile(path) }
	l.sendErr = errors.New("example")
	m.tick(t, t0)
	if !strings.Contains(string(atCrash), `"changing"`) {
		t.Fatalf("the change was not on record before it was made: %s", atCrash)
	}
	if err := os.WriteFile(path, atCrash, 0o600); err != nil {
		t.Fatal(err)
	}
	l.onSet, l.sendErr, l.sent, l.set = nil, nil, nil, nil
	for i := 1; i <= 3; i++ {
		m.tick(t, t0.Add(time.Duration(i)*20*time.Minute))
	}
	if len(l.sent) != 1 || len(l.set) != 0 || l.options.Model != laneSmall || m.record(t, "thr_lane").Phase != state.LaneMoveMoved {
		t.Fatalf("%+v %+v", l, m.record(t, "thr_lane"))
	}
}

func TestACrashBeforeTheChangeStartsOver(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	l := m.a.lanes["thr_lane"]
	path := filepath.Join(m.dir, state.LaneMovesName)
	var atCrash []byte
	l.onSet = func() { atCrash, _ = os.ReadFile(path) }
	m.tick(t, t0)
	if err := os.WriteFile(path, atCrash, 0o600); err != nil {
		t.Fatal(err)
	}
	l.options.Model, l.sent, l.set, l.onSet = laneLarge, nil, nil, nil
	m.tick(t, t0.Add(20*time.Minute))
	if len(l.sent) != 1 || len(l.set) != 1 || l.options.Model != laneSmall {
		t.Fatalf("%+v", l)
	}
}

func TestAMessageThatMayHaveBeenSentIsNeverRepeated(t *testing.T) {
	for name, crash := range map[string]bool{"the outcome is unknown": false, "a crash while sending": true} {
		m := newMoveWorld(t, "thr_lane")
		l := m.a.lanes["thr_lane"]
		path := filepath.Join(m.dir, state.LaneMovesName)
		var atCrash []byte
		l.onSend = func() { atCrash, _ = os.ReadFile(path) }
		if !crash {
			l.sendErr = errors.New("example")
		}
		m.tick(t, t0)
		if !strings.Contains(string(atCrash), `"sending"`) {
			t.Fatalf("%s: the message was not on record before it was sent: %s", name, atCrash)
		}
		if crash {
			if err := os.WriteFile(path, atCrash, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for i := 1; i <= 4; i++ {
			m.tick(t, t0.Add(time.Duration(i)*time.Hour))
		}
		if len(l.sent) != 1 || len(l.set) != 1 {
			t.Fatalf("%s: %+v", name, l)
		}
		if r := m.record(t, "thr_lane"); r.Phase != state.LaneMoveUnknown || r.Stays != decide.LaneStayUnknown {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

func TestALaneThatChangesInAnotherWayIsNotToldToContinue(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	l := m.a.lanes["thr_lane"]
	l.afterSet = func(o *decide.ThreadOptions) {
		if o.Permission = "full"; o.Model == laneLarge {
			o.Permission = "accept-edits"
		}
	}
	m.tick(t, t0)
	if m.record(t, "thr_lane").On != "" {
		t.Fatal("a lane that was set back is on record as moved")
	}
	if len(l.sent) != 0 || l.options.Model != laneLarge || m.record(t, "thr_lane").Phase != state.LaneMoveFailed {
		t.Fatalf("%+v %+v", l, m.record(t, "thr_lane"))
	}
}

func TestAStepThatRefusesALaneIsNotTriedAgainAtOnce(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	l := m.a.lanes["thr_lane"]
	l.setErr = errors.New("example")
	for i := 0; i < 6; i++ {
		m.tick(t, t0.Add(time.Duration(i)*20*time.Minute))
	}
	small, tiny := 0, 0
	for _, s := range l.set {
		switch {
		case strings.HasPrefix(s, laneSmall):
			small++
		case strings.HasPrefix(s, laneTiny):
			tiny++
		}
	}
	if len(l.sent) != 0 || small == 0 || small > effortTries || tiny == 0 || tiny > effortTries || m.record(t, "thr_lane").Stays != decide.LaneStayTried {
		t.Fatalf("%d small, %d tiny, %q", small, tiny, m.record(t, "thr_lane").Stays)
	}
}

func TestLaneMovesAreCappedPerCheckAndPerDay(t *testing.T) {
	ids := laneIDs(8)
	m := newMoveWorld(t, ids...)
	m.cfg.Loop.Agent.BB.Children = &config.BBChildren{MaxPerCheck: 3, MaxPerEpisode: 5}
	sent := func() (n int) {
		for _, l := range m.a.lanes {
			n += len(l.sent)
		}
		return n
	}
	left := func() (out []string) {
		for _, id := range ids {
			if len(m.a.lanes[id].sent) == 0 {
				out = append(out, id)
			}
		}
		return out
	}
	m.tick(t, t0)
	if sent() != 3 {
		t.Fatalf("%d on the first check, want 3", sent())
	}
	for i := 1; i <= 6; i++ {
		m.failed(left()...)
		m.tick(t, t0.Add(time.Duration(i)*20*time.Minute))
	}
	if sent() != 5 {
		t.Fatalf("%d in a day, want 5", sent())
	}
}

func TestADamagedRecordMovesNoLaneAndIsKept(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	path := filepath.Join(m.dir, state.LaneMovesName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := m.tick(t, t0)
	m.untouched(t, "a damaged record", "thr_lane")
	if b, _ := os.ReadFile(path); string(b) != "{" || !strings.Contains(strings.Join(res.Warnings, "\n"), state.LaneMovesName) {
		t.Fatalf("%s %q", b, res.Warnings)
	}
}

func TestTheCoordinatorIsToldOnceWithItsNextOrdinaryWake(t *testing.T) {
	m := newMoveWorld(t, "thr_lane")
	m.tick(t, t0)
	if len(m.a.sent) != 0 {
		t.Fatalf("a move woke the coordinator: %q", m.a.sent)
	}
	m.a.obs.State = decide.Idle
	m.a.obs.ActiveChildren, m.a.obs.ActiveChildIDs, m.a.obs.ErroredChildren = 0, nil, nil
	m.a.obs.HealthyChildren = []string{"thr_lane"}
	for i := 1; i <= 3; i++ {
		m.tick(t, t0.Add(time.Duration(i)*2*time.Hour))
	}
	said := strings.Join(m.a.sent, "\n")
	if want := "[looptender:lanes-moved count=1 from=example-large to=example-small resets=2026-11-11T12:00:00Z]"; strings.Count(said, want) != 1 || len(m.a.sent) < 2 {
		t.Fatalf("%d messages: %s", len(m.a.sent), said)
	}
}
