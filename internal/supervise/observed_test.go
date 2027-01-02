package supervise

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/state"
)

func TestObservedTargetNeverSendsOrStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		obs  decide.Observation
		stop bool
		want string
	}{
		{"idle", decide.Observation{State: decide.Idle}, false, "between turns"},
		{"errored", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, false, "ended in error"},
		{"rate limited", decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}, false, "at a usage limit with no reported reset time"},
		{"waiting on a person", decide.Observation{State: decide.Active, AwaitingInput: true}, false, "waiting on a person"},
		{"stop asked while active", decide.Observation{State: decide.Active}, true, "never stopped by looptender"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.cfg.Loop.Prompt = ""
			w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
				Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl"}}
			if tc.stop {
				if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
					t.Fatal(err)
				}
			}
			p := w.primary(tc.obs)
			for i := range 4 {
				res, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*3*time.Hour)))
				if err != nil {
					t.Fatalf("check %d: %v", i, err)
				}
				if res.Action != string(decide.None) || !strings.Contains(res.Reason, tc.want) {
					t.Fatalf("check %d: %s (%q), want none saying %q", i, res.Action, res.Reason, tc.want)
				}
			}
			if len(p.sent) != 0 || p.stopped != 0 || p.observed == 0 {
				t.Fatalf("sent %d, stopped %d, observed %d", len(p.sent), p.stopped, p.observed)
			}
		})
	}
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt = ""
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: "codex:example", EventsFile: "/example/events.jsonl"}}
	p := w.primary(decide.Observation{State: decide.Idle, Gone: true})
	if res := runTick(t, w, t0); res.Action != string(decide.None) || res.Reason != decide.ChatClosedReason || len(p.sent) != 0 {
		t.Fatalf("gone: %+v", res)
	}
}

func TestEveryDecisionKnowsAnObservedTarget(t *testing.T) {
	allowed := map[string]bool{
		"incident.go:decide":        true,
		"wake.go:PollWake":          true,
		"hungturn.go:hungTurn":      true,
		"hungturn.go:stallRuleActs": true,
		"supervise.go:run":          true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Decide" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "decide" && !allowed[name+":"+fn.Name.Name] {
						t.Errorf("%s: %s calls decide.Decide; take the decision through t.decide or from the check's input", fset.Position(call.Pos()), fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	f, err := parser.ParseFile(fset, "supervise.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	built, wakeBuilt := false, false
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if sel, ok := lit.Type.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Input" {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			call, _ := kv.Value.(*ast.CallExpr)
			if key != nil && key.Name == "ObservedOnly" && call != nil {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "observedOnly" {
					built = true
				}
			}
			if key != nil && key.Name == "ObservedWake" && call != nil {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "observedWake" {
					wakeBuilt = true
				}
			}
		}
		return true
	})
	if !built || !wakeBuilt {
		t.Error("supervise.go builds the check's decide.Input without ObservedOnly: t.observedOnly() and ObservedWake: t.observedWake()")
	}
	in := decide.Input{Obs: decide.Observation{State: decide.Active}, Control: decide.Control{Enabled: true}, InWindow: true,
		ProgressTracked: true, UnchangedFor: 24 * time.Hour, StallAfter: time.Hour, MaxNudges: 3}
	if !stallRuleActs(in) {
		t.Fatal("control: a stalled ordinary target should act")
	}
	in.ObservedOnly = true
	if stallRuleActs(in) {
		t.Fatal("the stall rule acts on an observed target")
	}
}

func TestObservedTargetWakeOnly(t *testing.T) {
	setup := func(t *testing.T, obs decide.Observation) (*world, *fakeAdapter) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Prompt = "Fictional wake text."
		w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
			Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly}}
		return w, w.primary(obs)
	}
	w, p := setup(t, decide.Observation{State: decide.Idle})
	if res := runTick(t, w, t0); res.Action != string(decide.Wake) || len(p.sent) != 1 || !strings.Contains(p.sent[0], "Fictional wake text.") || p.modes[0] != adapter.ModeAuto {
		t.Fatalf("an idle session: %+v sent %v", res, p.sent)
	}
	for name, obs := range map[string]decide.Observation{
		"errored":             {State: decide.Error, ErrorClass: decide.ErrUnknown},
		"waiting on a person": {State: decide.Active, AwaitingInput: true},
		"working":             {State: decide.Active},
	} {
		w, p := setup(t, obs)
		for i := range 4 {
			runTick(t, w, t0.Add(time.Duration(i)*3*time.Hour))
		}
		if len(p.sent) != 0 || p.stopped != 0 {
			t.Errorf("%s: sent %v, stopped %d", name, p.sent, p.stopped)
		}
	}
	w, p = setup(t, decide.Observation{State: decide.Idle})
	o := w.opts(t0)
	o.HostSession = func(context.Context) bool { return false }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil || res.Action == string(decide.Wake) || len(p.sent) != 0 || res.Reason != HostSessionReason {
		t.Fatalf("login session unavailable: %+v %v sent %v", res, err, p.sent)
	}
}

func TestRefusedWakeIsTriedOncePerInterval(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt = "Fictional wake text."
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly}}
	target := filepath.Join(w.dir, "targets", "primary")
	p := w.primary(decide.Observation{State: decide.Idle})
	var now time.Time
	p.sendErr = adapter.ErrNotStarted{Reason: "sessionpipe refused the wake (ask_off)"}
	p.onSend = func() {
		_ = os.MkdirAll(target, 0o700)
		b, _ := json.Marshal(map[string]any{"startedAt": now, "outcome": "refused", "code": "ask_off"})
		_ = os.WriteFile(filepath.Join(target, "sessionpipe-ask.json"), b, 0o600)
	}
	interval := w.cfg.Loop.Progress.MinWakeInterval.Duration
	for i, at := range []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute, interval + time.Minute, interval + 6*time.Minute} {
		now = t0.Add(at)
		res := runTick(t, w, now)
		want := 1
		if at > interval {
			want = 2
		}
		if len(p.sent) != want {
			t.Fatalf("check %d at +%s: %d attempts, want %d (%s: %q)", i, at, len(p.sent), want, res.Action, res.Reason)
		}
		if at > 0 && at < interval && !strings.Contains(res.Reason, "last wake refused: ask_off, next attempt after ") {
			t.Fatalf("check %d: reason %q", i, res.Reason)
		}
	}
	if used, err := state.LoadSends(w.dir); err != nil || used != 0 {
		t.Fatalf("two refused wakes used %d of the allowance (%v)", used, err)
	}
	counts, ok := state.LoadActivityRollup(w.dir)
	if !ok {
		t.Fatal("the checks were not counted")
	}
	sent, refused := 0, 0
	for _, d := range counts.Days {
		refused += d.ChecksSentNothing["start_refused"]
		for _, n := range d.Sends {
			sent += n
		}
	}
	if sent != 0 || refused != 2 {
		t.Fatalf("two refused wakes are counted as %d sends and %d refused starts: %+v", sent, refused, counts.Days)
	}
	events := filepath.Join(t.TempDir(), "events.jsonl")
	b, _ := json.Marshal(map[string]any{"protocol": 1, "tier": 0, "type": "turn.ended", "time": now.Add(time.Minute).Format(time.RFC3339Nano), "harness": map[string]any{"name": "claude-code"}, "session": map[string]any{"id": "example", "seq": 1}, "data": map[string]any{"reason": "stop"}})
	if err := os.WriteFile(events, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	configured := *w.cfg.Loop.Agent.Sessionpipe
	configured.EventsFile = events
	reader := sessionpipe.New(configured, target)
	reader.CheckAt(now.Add(time.Minute))
	if o, err := reader.Observe(t.Context()); err != nil || o.State != decide.Idle {
		t.Fatalf("bound idle evidence: %+v %v", o, err)
	}
	runTick(t, w, now.Add(2*time.Minute))
	if len(p.sent) != 3 {
		t.Fatalf("after the session's next turn: %d attempts, want 3", len(p.sent))
	}
}

func TestObservedWakeGateUsesSuppliedResolvedIdentity(t *testing.T) {
	w := newWorld(t, true, false)
	primary := config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: "claude-code:primary-example", Send: config.SessionpipeSendWakeOnly}}
	resolved := config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: "claude-code:resolved-example", Send: config.SessionpipeSendWakeOnly}}
	w.cfg.Loop.Agent = primary
	w.cfg.Loop.Adapter = config.SessionpipeAdapter
	dir := filepath.Join(w.dir, "targets", "resolved")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"startedAt": t0, "outcome": "refused", "code": "ask_off"})
	if err := os.WriteFile(filepath.Join(dir, "sessionpipe-ask.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(t.TempDir(), "events.jsonl")
	b, _ = json.Marshal(map[string]any{"protocol": 1, "tier": 0, "type": "turn.ended", "time": t0.Add(time.Minute).Format(time.RFC3339Nano), "harness": map[string]any{"name": "claude-code"}, "session": map[string]any{"id": "resolved-example", "seq": 1}, "data": map[string]any{"reason": "stop"}})
	if err := os.WriteFile(events, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	configured := *resolved.Sessionpipe
	configured.EventsFile = events
	reader := sessionpipe.New(configured, dir)
	reader.CheckAt(t0.Add(time.Minute))
	if _, err := reader.Observe(t.Context()); err != nil {
		t.Fatal(err)
	}
	tk := &tick{ctx: t.Context(), loop: w.cfg.Loop, now: t0.Add(2 * time.Minute), res: &Result{Target: "resolved"}, opts: Options{HostSession: func(context.Context) bool { return true }}}
	for _, tc := range []struct {
		name  string
		agent config.Agent
		want  decide.Action
	}{{"resolved", resolved, decide.Wake}, {"primary", primary, decide.None}, {"missing", config.Agent{}, decide.None}, {"wrong-adapter", config.Agent{Adapter: "process", Sessionpipe: resolved.Sessionpipe}, decide.None}} {
		t.Run(tc.name, func(t *testing.T) {
			if d := tk.gateObservedWake(&fakeAdapter{}, decide.Decision{Action: decide.Wake}, tc.agent); d.Action != tc.want {
				t.Fatalf("got %s want %s", d.Action, tc.want)
			}
		})
	}
}

func TestObservedLimitWaitsAndDeclinedTurnsHold(t *testing.T) {
	setup := func(t *testing.T, wakes bool, obs decide.Observation) (*world, *fakeAdapter) {
		w := newWorld(t, true, false)
		target := &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", LimitsFile: "/example/limits.jsonl"}
		w.cfg.Loop.Prompt = ""
		if wakes {
			w.cfg.Loop.Prompt, target.Send = "Fictional wake text.", config.SessionpipeSendWakeOnly
		}
		w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter, Sessionpipe: target}
		return w, w.primary(obs)
	}
	reset := t0.Add(3 * time.Hour)
	for _, wakes := range []bool{false, true} {
		for name, obs := range map[string]decide.Observation{
			"an errored turn at a limit":         {State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: reset},
			"an idle session at a spent window":  {State: decide.Error, ErrorClass: decide.ErrRateLimit, IdleUsageLimit: true, ResetsAt: reset},
			"a limit with no reported reset":     {State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true},
			"a limit after its reset has passed": {State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(-time.Hour)},
		} {
			w, p := setup(t, wakes, obs)
			for i := range 3 {
				res := runTick(t, w, t0.Add(time.Duration(i)*30*time.Minute))
				if res.Action != string(decide.None) || !strings.Contains(res.Reason, "usage limit") {
					t.Fatalf("%s (wake_only %v), check %d: %s (%q), want none naming the usage limit", name, wakes, i, res.Action, res.Reason)
				}
				if obs.ResetsAt.Equal(reset) && !strings.Contains(res.Reason, "resets in") {
					t.Errorf("%s (wake_only %v), check %d: the reason %q does not give the reset", name, wakes, i, res.Reason)
				}
			}
			if len(p.sent) != 0 || p.stopped != 0 {
				t.Errorf("%s (wake_only %v): sent %v, stopped %d", name, wakes, p.sent, p.stopped)
			}
		}
		for name, class := range map[string]decide.ErrorClass{"restricted": decide.ErrRestricted, "refused": decide.ErrRefused} {
			w, p := setup(t, wakes, decide.Observation{State: decide.Error, ErrorClass: class, ResetsAt: reset})
			res := runTick(t, w, t0)
			if res.Action != string(decide.AwaitUser) || strings.Contains(res.Reason, "resets in") {
				t.Fatalf("%s (wake_only %v): %s (%q), want a hold for a person that names no reset", name, wakes, res.Action, res.Reason)
			}
			ctl, err := control.Load(w.dir)
			if err != nil || !ctl.AwaitingUser {
				t.Fatalf("%s (wake_only %v): the loop is not held for a person: %+v %v", name, wakes, ctl, err)
			}
			for i := range 3 {
				runTick(t, w, t0.Add(time.Duration(i+1)*3*time.Hour))
			}
			if len(p.sent) != 0 || p.stopped != 0 {
				t.Errorf("%s (wake_only %v): sent %v, stopped %d", name, wakes, p.sent, p.stopped)
			}
		}
	}
	w, p := setup(t, true, decide.Observation{State: decide.Idle})
	if res := runTick(t, w, t0); res.Action != string(decide.Wake) || len(p.sent) != 1 {
		t.Fatalf("control: an idle wake_only session with no limit is not woken: %+v sent %v", res, p.sent)
	}

	store := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	w, _ = setup(t, true, decide.Observation{State: decide.Error, ErrorClass: decide.ErrRestricted,
		Evidence: evidence.Detail{Source: sessionpipe.EvidenceSource, Category: "restricted", Code: "restricted"}})
	o := w.opts(t0)
	o.ProviderRestrictionsDir = store
	if res, err := Tick(context.Background(), w.cfg, o); err != nil || res.Action != string(decide.AwaitUser) {
		t.Fatalf("a restricted observed turn with a restrictions store: %+v %v", res, err)
	}
	recorded, err := accounts.LoadProviderRestrictions(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := accounts.ProviderRestrictionFor(recorded, config.SessionpipeAdapter); !ok {
		t.Fatalf("a restricted observed turn recorded no restriction for the sessionpipe provider: %+v", recorded)
	}
	for _, provider := range []string{"claude-code", "codex"} {
		if _, ok := accounts.ProviderRestrictionFor(recorded, provider); ok {
			t.Errorf("a restricted observed turn holds every %s route", provider)
		}
	}
}

func TestAWakeAnsweredByACopySendsNoFurtherWakeUntilReleased(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt = "Fictional wake text."
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly}}
	target := filepath.Join(w.dir, "targets", "primary")
	p := w.primary(decide.Observation{State: decide.Idle})
	var now time.Time
	p.onSend = func() {
		_ = os.MkdirAll(target, 0o700)
		b, _ := json.Marshal(map[string]any{"startedAt": now, "endedAt": now.Add(time.Minute), "outcome": sessionpipe.WakeAnsweredByCopy})
		_ = os.WriteFile(filepath.Join(target, "sessionpipe-ask.json"), b, 0o600)
	}
	interval := w.cfg.Loop.Progress.MinWakeInterval.Duration
	for i, at := range []time.Duration{0, 5 * time.Minute, interval + time.Minute, 5 * interval, 72 * time.Hour} {
		now = t0.Add(at)
		res := runTick(t, w, now)
		if len(p.sent) != 1 {
			t.Fatalf("check %d at +%s: %d wakes, want the one a copy answered and no more (%s: %q)", i, at, len(p.sent), res.Action, res.Reason)
		}
		if at > 0 && (res.Action != string(decide.None) || res.Reason != WakeCopyReason) {
			t.Fatalf("check %d at +%s: %s %q, want nothing sent because a copy answered", i, at, res.Action, res.Reason)
		}
	}
	if err := sessionpipe.ReleaseCopyHold(target); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(73 * time.Hour)
	if res := runTick(t, w, now); len(p.sent) != 2 {
		t.Fatalf("after a release: %d wakes, want a second (%s: %q)", len(p.sent), res.Action, res.Reason)
	}
}

func TestAStopPauseHoldOrLimitWinsOverAWakeAnsweredByACopy(t *testing.T) {
	idle := decide.Observation{State: decide.Idle}
	limited := decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetsAt: t0.Add(3 * time.Hour)}
	for name, tc := range map[string]struct {
		obs   decide.Observation
		set   func(*control.File)
		saved func(*control.File) error
		copy  bool
	}{
		"nothing else":      {obs: idle, copy: true},
		"stopped":           {obs: idle, set: func(f *control.File) { f.Stop = true }},
		"paused":            {obs: idle, set: func(f *control.File) { f.Paused = true }},
		"held for a person": {obs: idle, set: func(f *control.File) { f.AwaitingUser = true }},
		"a saved stop":      {obs: idle, saved: func(f *control.File) error { f.Stop = true; return nil }},
		"a saved hold":      {obs: idle, saved: func(f *control.File) error { f.AwaitingUser = true; return nil }},
		"a usage limit":     {obs: limited},
	} {
		t.Run(name, func(t *testing.T) {
			reasons := map[bool]string{}
			for _, copied := range []bool{false, true} {
				w := newWorld(t, true, false)
				w.cfg.Loop.Prompt = "Fictional wake text."
				w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
					Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", LimitsFile: "/example/limits.jsonl", Send: config.SessionpipeSendWakeOnly}}
				p := w.primary(tc.obs)
				target := filepath.Join(w.dir, "targets", "primary")
				record := filepath.Join(target, "sessionpipe-ask.json")
				var before []byte
				if copied {
					before, _ = json.Marshal(map[string]any{"startedAt": t0.Add(-3 * time.Hour), "endedAt": t0.Add(-2 * time.Hour), "outcome": sessionpipe.WakeAnsweredByCopy})
					if err := errors.Join(os.MkdirAll(target, 0o700), os.WriteFile(record, before, 0o600)); err != nil {
						t.Fatal(err)
					}
				}
				if tc.set != nil {
					if _, err := control.Update(w.dir, tc.set); err != nil {
						t.Fatal(err)
					}
				}
				o := w.opts(t0)
				o.SavedHold = tc.saved
				res, err := Tick(context.Background(), w.cfg, o)
				if err != nil {
					t.Fatal(err)
				}
				if sent := tc.copy && !copied; (len(p.sent) == 1) != sent {
					t.Fatalf("copy %t: sent %v (%s: %q)", copied, p.sent, res.Action, res.Reason)
				}
				if got := res.Reason == WakeCopyReason; got != (tc.copy && copied) {
					t.Fatalf("copy %t: %s %q", copied, res.Action, res.Reason)
				}
				if copied {
					if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
						t.Fatalf("the check changed the copy record: %s %v", after, err)
					}
				}
				reasons[copied] = res.Action + ": " + res.Reason
			}
			if !tc.copy && reasons[false] != reasons[true] {
				t.Fatalf("a copy record changed the decision: %q, want %q", reasons[true], reasons[false])
			}
		})
	}
}

type listeningAdapter struct {
	*fakeAdapter
	why   string
	looks int
}

func (l *listeningAdapter) WakeHeldBack(context.Context) (string, bool) {
	l.looks++
	return l.why, l.why != ""
}

func TestAWakeToAChatThatIsNotListeningCountsNothingAndHoldsNothing(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt = "Fictional wake text."
	w.cfg.Loop.Limits.MaxSends = 1
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: config.SessionpipeSendWakeOnly}}
	p := w.primary(decide.Observation{State: decide.Idle})
	chat := &listeningAdapter{fakeAdapter: p, why: sessionpipe.NotListeningText(sessionpipe.CodeNotListening)}
	check := func(at time.Duration) Result {
		t.Helper()
		o := w.opts(t0.Add(at))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return chat, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for i := range 5 {
		if res := check(time.Duration(i) * 5 * time.Minute); res.Action != string(decide.None) || res.Reason != chat.why || len(p.sent) != 0 {
			t.Fatalf("check %d: %s %q, sent %v; want nothing sent and the reason", i, res.Action, res.Reason, p.sent)
		}
	}
	if ctl, err := control.Load(w.dir); err != nil || ctl.AwaitingUser {
		t.Fatalf("the loop is held: %+v %v", ctl, err)
	}
	chat.why = ""
	if res := check(25 * time.Minute); res.Action != string(decide.Wake) || len(p.sent) != 1 {
		t.Fatalf("once the chat listens: %s %q, sent %v; want the one allowed wake at the next check", res.Action, res.Reason, p.sent)
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	looks := chat.looks
	if res := check(5 * time.Hour); len(p.sent) != 1 || chat.looks != looks {
		t.Fatalf("paused: %s %q, sent %v, looked %d more times; want no look and no wake", res.Action, res.Reason, p.sent, chat.looks-looks)
	}
}
