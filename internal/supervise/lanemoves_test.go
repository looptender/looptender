package supervise

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

const (
	laneLarge = "example-large"
	laneSmall = "example-small"
	laneTiny  = "example-tiny"

	rateLimitError = `"category":"rate-limit","httpStatusCode":429,"providerCode":"rate_limit_event"`
	networkError   = `"category":"network","httpStatusCode":null,"providerCode":"network"`
	unknownError   = `"category":"example-unlisted","httpStatusCode":null,"providerCode":"example_unlisted"`
	refusalError   = `"category":"refusal","httpStatusCode":null,"providerCode":"refusal"`
)

type bbLane struct {
	id, parent, status, provider string
	model, effort, permission    string
	queued, background           int
	pending, unreadable, silent  bool
	unlogged, nolog              bool
	failed                       int
	ownRetry, unaccepted         bool
	cancels                      int
	keepRetry                    bool
	onCancel                     func(l *bbLane)
	events                       []string
	requests                     int
	sent, set                    []string
	refuse                       bool
	tellErr                      error
}

func (l *bbLane) log(at time.Time, kind, data string) {
	l.events = append(l.events, fmt.Sprintf(`{"seq":%d,"type":%q,"createdAt":%d,"data":%s}`, len(l.events)+1, kind, at.UnixMilli(), data))
}

func (l *bbLane) request(at time.Time, model, effort string) {
	l.requests++
	level := ""
	if effort != "" {
		level = fmt.Sprintf(`,"reasoningLevel":%q`, effort)
	}
	l.log(at, "client/turn/requested", fmt.Sprintf(`{"requestId":"creq_example%d","execution":{"model":%q%s,"permissionMode":"accept-edits"}}`, l.requests, model, level))
}

func (l *bbLane) start(at time.Time, model, effort string) {
	l.request(at, model, effort)
	l.log(at, "turn/started", `{"providerThreadId":"p1"}`)
	l.status = "active"
}

func (l *bbLane) fail(at time.Time, kind string) {
	l.log(at, "provider/error", `{"providerThreadId":"p1","willRetry":false,"errorInfo":{`+kind+`}}`)
	l.log(at, "turn/completed", `{"providerThreadId":"p1","status":"failed"}`)
	l.status, l.failed = "error", l.requests
}

type blockedWindow struct {
	key    string
	resets time.Time
}

func (l *bbLane) blocked(at time.Time, windows ...blockedWindow) {
	var rows []string
	for _, w := range windows {
		rows = append(rows, fmt.Sprintf(`{"providerKey":%q,"status":"blocked","resetsAtMs":%d}`, w.key, w.resets.UnixMilli()))
	}
	l.log(at, "provider/rateLimits/updated", `{"rateLimits":{"status":"blocked","windows":[`+strings.Join(rows, ",")+`]}}`)
}

func (l *bbLane) limited(at time.Time, windows ...blockedWindow) {
	l.start(at, l.model, l.effort)
	l.blocked(at, windows...)
	l.fail(at, rateLimitError)
}

func (l bbLane) copied() *bbLane {
	l.events, l.sent, l.set = slices.Clone(l.events), slices.Clone(l.sent), slices.Clone(l.set)
	return &l
}

type fakeBB struct {
	mu       sync.Mutex
	now      time.Time
	threads  map[string]*bbLane
	before   func(args []string)
	after    func(args []string)
	onUpdate func(l *bbLane)
}

func (b *fakeBB) run(_ context.Context, stdin string, args ...string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.before != nil {
		b.before(args)
	}
	out, err := b.answer(stdin, args)
	if b.after != nil {
		b.after(args)
	}
	return out, err
}

func (b *fakeBB) answer(stdin string, args []string) ([]byte, error) {
	flag := func(name string) string {
		if at := slices.Index(args, name); at >= 0 && at+1 < len(args) {
			return args[at+1]
		}
		return ""
	}
	switch args[0] + " " + args[1] {
	case "thread list":
		rows := []string{}
		for _, id := range slices.Sorted(maps.Keys(b.threads)) {
			if l := b.threads[id]; l.parent == flag("--parent-thread") && l.parent != "" {
				rows = append(rows, fmt.Sprintf(`{"id":%q,"activity":{"activeBackgroundAgentCount":%d}}`, id, l.background))
			}
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	case "thread interactions":
		if b.threads[args[3]].pending {
			return fmt.Appendf(nil, `[{"threadId":%q,"status":"pending"}]`, args[3]), nil
		}
		return []byte("[]"), nil
	case "thread queue":
		if args[2] == "delete" {
			l := b.threads[args[3]]
			l.cancels++
			if l.keepRetry {
				return []byte(`{"ok":false,"error":{"code":"example"}}`), nil
			}
			l.queued, l.ownRetry = 0, false
			if l.onCancel != nil {
				l.onCancel(l)
			}
			return []byte(`{"ok":true}`), nil
		}
		if b.threads[args[3]].queued == 0 {
			return []byte("[]"), nil
		}
		if b.threads[args[3]].ownRetry {
			return fmt.Appendf(nil, `[{"id":"qm_example1","threadId":%q,"state":"scheduled","sendAt":1795000000000,"waitingOn":{"kind":"time"},"payload":{"kind":"retry","reason":"Rate limited"}}]`, args[3]), nil
		}
		return fmt.Appendf(nil, `[{"id":"qm_example2","threadId":%q,"state":"queued","payload":{"kind":"inline"}}]`, args[3]), nil
	case "provider-retry explain":
		return fmt.Appendf(nil, `{"threadId":%q,"diagnostic":{"requestId":"creq_example%d","observedAt":1794990000000,"decision":{"kind":"retry","reason":"Rate limited","sendAt":1795000000000}}}`, args[2], b.threads[args[2]].failed), nil
	case "concurrency-limit status", "provider-retry status", "thread context":
		return []byte("{}"), nil
	}
	l := b.threads[args[2]]
	if l == nil {
		return nil, fmt.Errorf("unexpected BB command %q", args)
	}
	switch args[1] {
	case "show":
		return l.show()
	case "log":
		if l.nolog {
			return nil, errors.New("example")
		}
		after, _ := strconv.Atoi(flag("--after-seq"))
		return []byte("[" + strings.Join(l.events[min(after, len(l.events)):], ",") + "]"), nil
	case "update":
		l.set = append(l.set, flag("--model")+" "+flag("--reasoning-level"))
		if !l.refuse {
			l.model = flag("--model")
			if effort := flag("--reasoning-level"); effort != "" {
				l.effort = effort
			}
		}
		if b.onUpdate != nil {
			b.onUpdate(l)
		}
		if l.refuse {
			return []byte(`{"ok":false,"error":{"code":"example"}}`), nil
		}
		return []byte(`{"ok":true}`), nil
	case "retry":
		return fmt.Appendf(nil, `{"ok":true,"threadId":%q,"delivery":"sent","turnRequestId":"creq_example9","attempt":2}`, l.id), nil
	case "stop":
		l.status = "idle"
		return []byte(`{"ok":true}`), nil
	case "tell":
		l.sent = append(l.sent, stdin)
		if l.tellErr != nil {
			return nil, l.tellErr
		}
		if l.parent == "" && l.status == "idle" {
			l.start(b.now, l.model, l.effort)
			l.log(b.now, "turn/completed", `{"providerThreadId":"p1","status":"completed"}`)
			l.status = "idle"
			return []byte(`{"ok":true}`), nil
		}
		if l.unlogged {
			return []byte(`{"ok":true}`), nil
		}
		if l.silent || l.parent == "" {
			l.request(b.now, l.model, l.effort)
		} else {
			l.start(b.now, l.model, l.effort)
		}
		return []byte(`{"ok":true}`), nil
	}
	return nil, fmt.Errorf("unexpected BB command %q", args)
}

func (l *bbLane) show() ([]byte, error) {
	if l.unreadable {
		return nil, errors.New("example")
	}
	options := map[string]string{"model": l.model, "permissionMode": l.permission}
	if l.effort != "" {
		options["reasoningLevel"] = l.effort
	}
	thread := map[string]any{"id": l.id, "status": l.status, "queuedMessageCount": l.queued, "activeBackgroundAgentCount": l.background}
	if l.parent != "" {
		thread["parentThreadId"] = l.parent
	}
	if l.provider != "" {
		thread["providerId"] = l.provider
	}
	if l.failed > 0 && l.status == "error" {
		thread["failedTurn"] = map[string]any{"turnRequestId": fmt.Sprintf("creq_example%d", l.failed), "inputAccepted": !l.unaccepted, "retryQueued": l.ownRetry}
	}
	return json.Marshal(map[string]any{"thread": thread, "executionOptions": options})
}

type bbWorld struct {
	savedHold func(*control.File) error
	*world
	bb *fakeBB
}

func laneStepAt(id, model, effort string) config.Candidate {
	c := config.Candidate{ID: id, Probe: config.Probe{Kind: "command", Command: []string{"x"}}}
	c.Agent = config.Agent{Adapter: "bb", Provider: "claude-code", Group: id, BB: &config.BB{Thread: "thr_primary", SwitchInPlace: true, Model: model, Reasoning: effort, Lanes: config.LanesSame}}
	return c
}

func (w *bbWorld) steps(t *testing.T, model string, steps ...config.Candidate) {
	t.Helper()
	w.cfg.Loop.Agent.BB.Model, w.cfg.Loop.Agent.BB.Reasoning = model, "high"
	w.cfg.FallbackSet.Candidates = steps
	w.probeOK = map[string]bool{}
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, c := range steps {
		w.probeOK[c.ID] = true
		reg.Record(c.ID, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	if err := reg.Save(w.dir); err != nil {
		t.Fatal(err)
	}
	w.bb.threads["thr_primary"].model = model
}

func workingBBWorld(t *testing.T, ids ...string) *bbWorld {
	t.Helper()
	w := &bbWorld{world: newWorld(t, true, true), bb: &fakeBB{now: t0, threads: map[string]*bbLane{}}}
	w.cfg.Loop.Limits.MaxSends = 1000
	w.cfg.Loop.SwitchBack.RetryEvery.Duration, w.cfg.Loop.SwitchBack.RetryMax.Duration = config.DefaultSwitchBackRetry, 4*time.Hour
	w.cfg.FallbackSet.Redundancy = config.Redundancy{MinHealthy: 1, Span: "candidate"}
	w.bb.threads["thr_primary"] = &bbLane{id: "thr_primary", status: "active", provider: "claude-code", effort: "high", permission: "accept-edits"}
	w.steps(t, laneLarge, laneStepAt("small", laneSmall, "high"), laneStepAt("tiny", laneTiny, "low"))
	for _, id := range ids {
		w.bb.threads[id] = &bbLane{id: id, parent: "thr_primary", status: "active", provider: "claude-code", model: laneLarge, effort: "medium", permission: "accept-edits"}
	}
	w.tick(t, t0.Add(-30*time.Minute))
	return w
}

func newBBWorld(t *testing.T, ids ...string) *bbWorld {
	t.Helper()
	w := workingBBWorld(t, ids...)
	for _, id := range ids {
		w.lane(id).limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
	}
	return w
}

func (w *bbWorld) lane(id string) *bbLane { return w.bb.threads[id] }

func (w *bbWorld) tick(t *testing.T, at time.Time) Result {
	t.Helper()
	w.bb.now = at
	opts := w.opts(at)
	opts.SavedHold = func(f *control.File) error {
		if w.savedHold == nil {
			return nil
		}
		return w.savedHold(f)
	}
	opts.NewAdapter = func(agent config.Agent, dir, _ string) (adapter.Adapter, error) {
		a := bb.NewWithRunner(*agent.BB, w.bb.run).WithStateDir(dir)
		a.CheckAt(at)
		return a, nil
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	return res
}

func (w *bbWorld) ticks(t *testing.T, from time.Time, every time.Duration, n int) {
	t.Helper()
	for i := range n {
		w.tick(t, from.Add(time.Duration(i)*every))
	}
}

func (w *bbWorld) saved(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.dir, state.LaneMovesName))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}
	}
	out := map[string]any{}
	if err != nil || json.Unmarshal(b, &out) != nil {
		t.Fatalf("%s %v", b, err)
	}
	return out
}

func (w *bbWorld) record(t *testing.T, id, field string) string {
	t.Helper()
	key, err := state.LaneKey(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	lanes, _ := w.saved(t)["lanes"].(map[string]any)
	l, _ := lanes[state.LaneHash(key, id)].(map[string]any)
	v, _ := l[field].(string)
	return v
}

func (w *bbWorld) dayMoves(t *testing.T) int {
	t.Helper()
	n, _ := w.saved(t)["dayMoves"].(float64)
	return int(n)
}

func (w *bbWorld) sends(t *testing.T) int64 {
	t.Helper()
	n, err := state.LoadSends(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (w *bbWorld) untouched(t *testing.T, name, id string) {
	t.Helper()
	if l := w.lane(id); len(l.set) != 0 || len(l.sent) != 0 {
		t.Errorf("%s: changed %q, sent %q", name, l.set, l.sent)
	}
}

func TestALaneAtALimitMovesToTheNextModelAndGoesOn(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	before := w.sends(t)
	res := w.tick(t, t0)
	l := w.lane("thr_lane")
	if len(l.sent) != 1 || l.sent[0] != "Please continue." || l.model != laneSmall || l.effort != "medium" || l.permission != "accept-edits" {
		t.Fatalf("%+v %+v", l, res)
	}
	if res.LaneMoves == nil || res.LaneMoves.Moved != 1 || res.ChildErrorNote {
		t.Fatalf("%+v", res)
	}
	if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
		t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
	}
	if w.record(t, "thr_lane", "phase") != "moved" || w.record(t, "thr_lane", "from") != laneLarge || w.record(t, "thr_lane", "to") != laneSmall {
		t.Fatalf("%v", w.saved(t))
	}
	w.ticks(t, t0.Add(20*time.Minute), 20*time.Minute, 3)
	if len(l.sent) != 1 || l.model != laneSmall {
		t.Fatalf("a working lane was touched: %+v", l)
	}
	l.blocked(t0.Add(110*time.Minute), blockedWindow{"seven_day_example", t0.Add(72 * time.Hour)})
	l.fail(t0.Add(110*time.Minute), rateLimitError)
	w.tick(t, t0.Add(2*time.Hour))
	if len(l.sent) != 2 || l.model != laneTiny || l.effort != "low" {
		t.Fatalf("the second step: %+v", l)
	}
	l.blocked(t0.Add(3*time.Hour), blockedWindow{"seven_day_example", t0.Add(72 * time.Hour)})
	l.fail(t0.Add(3*time.Hour), rateLimitError)
	w.tick(t, t0.Add(4*time.Hour))
	if len(l.sent) != 2 || w.record(t, "thr_lane", "stays") != "last_step" || w.record(t, "thr_lane", "on") != laneTiny {
		t.Fatalf("past the last step: %+v %v", l, w.saved(t))
	}
}

func TestALaneIsLeftAlone(t *testing.T) {
	reset := blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)}
	again := func(l *bbLane, kind string) {
		l.start(t0.Add(-10*time.Minute), l.model, l.effort)
		l.fail(t0.Add(-9*time.Minute), kind)
	}
	for name, c := range map[string]struct {
		edit func(*bbWorld, *bbLane)
		want string
	}{
		"BB has its own retry queued and the limit resets soon": {func(_ *bbWorld, l *bbLane) {
			l.blocked(t0.Add(-9*time.Minute), blockedWindow{"seven_day_example", t0.Add(20 * time.Minute)})
			l.queued, l.ownRetry = 1, true
		}, "own_retry_queued"},
		"a turn that was never delivered is queued":   {func(_ *bbWorld, l *bbLane) { l.queued, l.ownRetry, l.unaccepted = 1, true, true }, "queued"},
		"BB keeps its own retry":                      {func(_ *bbWorld, l *bbLane) { l.queued, l.ownRetry, l.keepRetry = 1, true, true }, "own_retry_queued"},
		"a message is queued":                         {func(_ *bbWorld, l *bbLane) { l.queued = 1 }, "queued"},
		"a refusal":                                   {func(_ *bbWorld, l *bbLane) { again(l, refusalError) }, "not_at_limit"},
		"a network error with the window still shut":  {func(_ *bbWorld, l *bbLane) { again(l, networkError) }, "not_at_limit"},
		"an unknown error with the window still shut": {func(_ *bbWorld, l *bbLane) { again(l, unknownError) }, "not_at_limit"},
		"the whole login": {func(_ *bbWorld, l *bbLane) {
			l.limited(t0.Add(-9*time.Minute), blockedWindow{"seven_day", t0.Add(48 * time.Hour)})
		}, "account_limit"},
		"the whole login, for less long than one model": {func(_ *bbWorld, l *bbLane) {
			l.limited(t0.Add(-9*time.Minute), blockedWindow{"five_hour", t0.Add(2 * time.Hour)}, blockedWindow{"seven_day_opus", t0.Add(48 * time.Hour)})
		}, "account_limit"},
		"one model, then the whole login": {func(_ *bbWorld, l *bbLane) {
			l.limited(t0.Add(-9*time.Minute), blockedWindow{"seven_day_opus", t0.Add(48 * time.Hour)}, blockedWindow{"five_hour", t0.Add(2 * time.Hour)})
		}, "account_limit"},
		"a person changed the model":                 {func(_ *bbWorld, l *bbLane) { l.model = laneTiny }, "model_changed"},
		"a person changed the effort only":           {func(_ *bbWorld, l *bbLane) { l.effort = "high" }, "model_changed"},
		"a person took another variant of the model": {func(_ *bbWorld, l *bbLane) { l.model = laneLarge + "[1m]" }, "model_changed"},
		"a request came after the failure":           {func(_ *bbWorld, l *bbLane) { l.request(t0.Add(-5*time.Minute), l.model, l.effort) }, "turn_unread"},
		"no effort is shown":                         {func(_ *bbWorld, l *bbLane) { l.effort = ""; l.limited(t0.Add(-9*time.Minute), reset) }, "effort_unread"},
		"another provider":                           {func(_ *bbWorld, l *bbLane) { l.provider = "codex" }, "other_provider"},
		"no provider is shown":                       {func(_ *bbWorld, l *bbLane) { l.provider = "" }, "provider_unknown"},
		"a background agent still runs":              {func(_ *bbWorld, l *bbLane) { l.background = 1 }, "busy"},
		"a model that is not on the list": {func(_ *bbWorld, l *bbLane) {
			l.model = "example-other"
			l.limited(t0.Add(-9*time.Minute), reset)
		}, "model_not_listed"},
		"no step passed its check": {func(w *bbWorld, _ *bbLane) { w.probeOK = nil; (&health.Registry{}).Save(w.dir) }, "steps_not_ready"},
		"few messages left": {func(w *bbWorld, _ *bbLane) {
			used, _ := state.LoadSends(w.dir)
			w.cfg.Loop.Limits.MaxSends = used + 2
		}, "send_allowance"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBBWorld(t, "thr_lane")
			c.edit(w, w.lane("thr_lane"))
			w.tick(t, t0)
			w.untouched(t, name, "thr_lane")
			if got := w.record(t, "thr_lane", "stays"); got != c.want {
				t.Fatalf("%q, want %q", got, c.want)
			}
		})
	}
}

func TestOneFailedTurnGetsOneMessage(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.silent = true
	w.ticks(t, t0, 15*time.Minute, 5)
	if len(l.sent) != 1 || len(l.set) != 1 || l.model != laneSmall {
		t.Fatalf("a request that started no turn: %+v", l)
	}
	w = newBBWorld(t, "thr_lane")
	l = w.lane("thr_lane")
	l.unlogged = true
	w.ticks(t, t0, 15*time.Minute, 5)
	if len(l.sent) != 1 || len(l.set) != 1 || w.record(t, "thr_lane", "stays") != "already_moved" {
		t.Fatalf("a message BB has not logged yet: %+v %v", l, w.saved(t))
	}
	w = newBBWorld(t, "thr_lane")
	l = w.lane("thr_lane")
	l.tellErr = errors.New("example")
	w.tick(t, t0)
	l.request(t0, l.model, l.effort)
	l.status = "active"
	w.tick(t, t0.Add(15*time.Minute))
	l.status, l.tellErr = "error", nil
	w.ticks(t, t0.Add(30*time.Minute), 15*time.Minute, 4)
	if len(l.sent) != 1 || len(l.set) != 1 {
		t.Fatalf("an unknown outcome, then a lane seen working: %+v", l)
	}
	l.limited(t0.Add(2*time.Hour), blockedWindow{"seven_day_example", t0.Add(72 * time.Hour)})
	w.tick(t, t0.Add(130*time.Minute))
	if len(l.sent) != 2 || l.model != laneTiny {
		t.Fatalf("another failed turn: %+v", l)
	}
}

func TestALaneSkipsStepsInTheFamilyThatIsBlocked(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	w.steps(t, "claude-opus-example", laneStepAt("older", "claude-opus-example-older", "high"), laneStepAt("other", "claude-sonnet-example", "high"))
	l := w.lane("thr_lane")
	l.model = "claude-opus-example"
	l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_opus", t0.Add(48 * time.Hour)})
	w.tick(t, t0)
	if len(l.sent) != 1 || !slices.Equal(l.set, []string{"claude-sonnet-example medium"}) {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneOnAVariantOfAListedModelMoves(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.model = laneLarge + "[1m]"
	l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
	w.tick(t, t0)
	if len(l.sent) != 1 || l.model != laneSmall || w.record(t, "thr_lane", "was") != laneLarge+"[1m]" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestLanesStayWhenNobodyTurnedItOnOrTheLoopIsHeld(t *testing.T) {
	for name, edit := range map[string]func(*bbWorld){
		"not turned on": func(w *bbWorld) {
			for _, c := range w.cfg.FallbackSet.Candidates {
				c.BB.Lanes = ""
			}
		},
		"the loop names no provider":                       func(w *bbWorld) { w.cfg.Loop.Agent.Provider = "" },
		"the loop names none and the lane runs on another": func(w *bbWorld) { w.cfg.Loop.Agent.Provider, w.lane("thr_lane").provider = "", "codex" },
		"moving on at a limit is off":                      func(w *bbWorld) { w.cfg.Loop.Errors.FailoverOn = nil },
		"paused":                                           func(w *bbWorld) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) },
		"stopped":                                          func(w *bbWorld) { control.Update(w.dir, func(f *control.File) { f.Stop = true }) },
		"held for a person":                                func(w *bbWorld) { control.Update(w.dir, func(f *control.File) { f.AwaitingUser = true }) },
		"disabled":                                         func(w *bbWorld) { control.Update(w.dir, func(f *control.File) { f.Enabled = false }) },
		"completed":                                        func(w *bbWorld) { control.Update(w.dir, func(f *control.File) { f.Completed = true }) },
	} {
		w := newBBWorld(t, "thr_lane")
		edit(w)
		w.tick(t, t0)
		w.untouched(t, name, "thr_lane")
	}
	w := workingBBWorld(t)
	l := &bbLane{id: "thr_old", parent: "thr_primary", provider: "claude-code", model: laneLarge, effort: "medium", permission: "accept-edits"}
	l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
	w.bb.threads["thr_old"] = l
	w.tick(t, t0)
	w.untouched(t, "a lane never seen working", "thr_old")
}

func TestAHoldSavedOutsideTheControlsStopsALaneMove(t *testing.T) {
	for name, hold := range map[string]func(*control.File) error{
		"stopped":        func(f *control.File) error { f.Stop = true; return nil },
		"paused":         func(f *control.File) error { f.Paused = true; return nil },
		"cannot be read": func(*control.File) error { return errors.New("example: the saved hold cannot be read") },
	} {
		w := newBBWorld(t, "thr_lane")
		l := w.lane("thr_lane")
		w.bb.onUpdate = func(*bbLane) { w.savedHold = hold }
		w.tick(t, t0)
		if len(l.set) != 1 || len(l.sent) != 0 {
			t.Errorf("%s during the move: changed %q, sent %q", name, l.set, l.sent)
		}
		if name == "cannot be read" {
			continue
		}
		w = newBBWorld(t, "thr_lane")
		w.savedHold = hold
		w.tick(t, t0)
		w.untouched(t, name+" before the move", "thr_lane")
		w.savedHold = nil
		w.tick(t, t0.Add(time.Minute))
		if l := w.lane("thr_lane"); len(l.sent) != 1 || l.model != laneSmall {
			t.Errorf("%s, then resumed: %+v", name, l)
		}
	}
}

func TestNothingMoreHappensOnceSomethingElseChangedOnTheLane(t *testing.T) {
	drift := map[string]func(*testing.T, *bbWorld, *bbLane){
		"a message was queued":    func(_ *testing.T, _ *bbWorld, l *bbLane) { l.queued = 1 },
		"BB queued its own retry": func(_ *testing.T, _ *bbWorld, l *bbLane) { l.queued, l.ownRetry = 1, true },
		"it asks a person":        func(_ *testing.T, _ *bbWorld, l *bbLane) { l.pending = true },
		"a turn runs":             func(_ *testing.T, w *bbWorld, l *bbLane) { l.start(w.bb.now, l.model, l.effort) },
		"another turn failed": func(_ *testing.T, w *bbWorld, l *bbLane) {
			l.start(w.bb.now, l.model, l.effort)
			l.fail(w.bb.now, unknownError)
		},
		"a person chose another model": func(_ *testing.T, _ *bbWorld, l *bbLane) { l.model = "example-chosen" },
		"its permission changed":       func(_ *testing.T, _ *bbWorld, l *bbLane) { l.permission = "full" },
		"it went to another parent":    func(_ *testing.T, _ *bbWorld, l *bbLane) { l.parent = "thr_other" },
		"another loop took it":         func(t *testing.T, w *bbWorld, l *bbLane) { otherLoopSupervises(t, w.world, l.id) },
		"the loop was stopped": func(_ *testing.T, w *bbWorld, _ *bbLane) {
			control.Update(w.dir, func(f *control.File) { f.Stop = true })
		},
		"the loop was paused": func(_ *testing.T, w *bbWorld, _ *bbLane) {
			control.Update(w.dir, func(f *control.File) { f.Paused = true })
		},
		"it cannot be read": func(_ *testing.T, _ *bbWorld, l *bbLane) { l.unreadable = true },
	}
	for name, change := range drift {
		for _, refused := range []bool{true, false} {
			if refused && name == "BB queued its own retry" {
				continue
			}
			t.Run(fmt.Sprintf("%s, refused %v", name, refused), func(t *testing.T) {
				w := newBBWorld(t, "thr_lane")
				l := w.lane("thr_lane")
				l.refuse = refused
				var after bbLane
				w.bb.onUpdate = func(l *bbLane) {
					if len(l.set) == 1 {
						change(t, w, l)
						after = *l
					}
				}
				w.ticks(t, t0, 11*time.Minute, 3)
				if len(l.set) != 1 || len(l.sent) != 0 {
					t.Fatalf("changed %q, sent %q", l.set, l.sent)
				}
				if l.model != after.model || l.effort != after.effort || l.permission != after.permission {
					t.Fatalf("%+v, was %+v", l, after)
				}
			})
		}
	}
}

func TestAMoveHeldByAStopIsFinishedOrUndoneWhenThePersonLiftsIt(t *testing.T) {
	for name, c := range map[string]struct {
		edit  func(*bbWorld)
		model string
		sent  int
	}{
		"nothing changed":         {func(*bbWorld) {}, laneSmall, 1},
		"the step was turned off": {func(w *bbWorld) { w.cfg.FallbackSet.Candidates[0].BB.Lanes = "" }, laneLarge, 0},
		"every step was turned off": {func(w *bbWorld) {
			for _, c := range w.cfg.FallbackSet.Candidates {
				c.BB.Lanes = ""
			}
		}, laneLarge, 0},
		"the step is not ready": {func(w *bbWorld) {
			w.probeOK["small"] = false
			reg := &health.Registry{Candidates: map[string]*health.Entry{}}
			reg.Record("tiny", probe.Result{At: t0, Tier: probe.Scheduled, OK: true})
			reg.Save(w.dir)
		}, laneLarge, 0},
		"a person chose another model meanwhile": {func(w *bbWorld) { w.lane("thr_lane").model = "example-chosen" }, "example-chosen", 0},
		"another turn failed at a limit meanwhile": {func(w *bbWorld) {
			w.lane("thr_lane").limited(t0.Add(90*time.Second), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
		}, laneSmall, 0},
		"the loop's provider is not known any more": {func(w *bbWorld) { w.cfg.Loop.Agent.Provider = "" }, laneSmall, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBBWorld(t, "thr_lane")
			l, before := w.lane("thr_lane"), w.sends(t)
			w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
			w.tick(t, t0)
			w.tick(t, t0.Add(time.Minute))
			if len(l.sent) != 0 || len(l.set) != 1 || l.model != laneSmall {
				t.Fatalf("while paused: %+v", l)
			}
			if w.record(t, "thr_lane", "left") != laneSmall {
				t.Fatalf("the model it was left on is not on record: %v", w.saved(t))
			}
			w.bb.onUpdate = nil
			c.edit(w)
			control.Update(w.dir, func(f *control.File) { f.Paused = false })
			w.tick(t, t0.Add(2*time.Minute))
			if len(l.sent) != c.sent || l.model != c.model || l.effort != "medium" {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
			if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
				t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
			}
		})
	}
}

func TestAChangeByAPersonDuringAPauseHoldsTheLaneForThisFailedTurn(t *testing.T) {
	for name, edit := range map[string]func(*bbLane){
		"the model and effort it had before": func(l *bbLane) { l.model, l.effort = laneLarge, "medium" },
		"the model before, another effort":   func(l *bbLane) { l.model, l.effort = laneLarge, "low" },
		"the new model, another effort":      func(l *bbLane) { l.effort = "low" },
		"another model":                      func(l *bbLane) { l.model = laneTiny },
	} {
		t.Run(name, func(t *testing.T) {
			w := newBBWorld(t, "thr_lane")
			l := w.lane("thr_lane")
			w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
			w.tick(t, t0)
			w.bb.onUpdate = nil
			edit(l)
			chosen := *l
			control.Update(w.dir, func(f *control.File) { f.Paused = false })
			w.ticks(t, t0.Add(2*time.Minute), 11*time.Minute, 6)
			if len(l.set) != 1 || len(l.sent) != 0 || l.model != chosen.model || l.effort != chosen.effort {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
			if w.record(t, "thr_lane", "phase") != "not_set_back" || w.record(t, "thr_lane", "left") != chosen.model {
				t.Fatalf("%v", w.saved(t))
			}
		})
	}
}

func TestAChangeWhileTheLogIsReadStopsTheNextStep(t *testing.T) {
	changes := map[string]func(*testing.T, *bbWorld, *bbLane){
		"another model":       func(_ *testing.T, _ *bbWorld, l *bbLane) { l.model = "example-chosen" },
		"another effort":      func(_ *testing.T, _ *bbWorld, l *bbLane) { l.effort = "xhigh" },
		"another permission":  func(_ *testing.T, _ *bbWorld, l *bbLane) { l.permission = "full" },
		"BB queued its retry": func(_ *testing.T, _ *bbWorld, l *bbLane) { l.queued, l.ownRetry = 1, true },
		"a queued message":    func(_ *testing.T, _ *bbWorld, l *bbLane) { l.queued = 1 },
		"a background agent":  func(_ *testing.T, _ *bbWorld, l *bbLane) { l.background = 1 },
		"it asks a person":    func(_ *testing.T, _ *bbWorld, l *bbLane) { l.pending = true },
		"a turn runs":         func(_ *testing.T, w *bbWorld, l *bbLane) { l.start(w.bb.now, l.model, l.effort) },
		"another turn failed": func(_ *testing.T, w *bbWorld, l *bbLane) {
			l.start(w.bb.now, l.model, l.effort)
			l.fail(w.bb.now, unknownError)
		},
		"another parent": func(_ *testing.T, _ *bbWorld, l *bbLane) { l.parent = "thr_other" },
		"another loop":   func(t *testing.T, w *bbWorld, l *bbLane) { otherLoopSupervises(t, w.world, l.id) },
		"a pause": func(_ *testing.T, w *bbWorld, _ *bbLane) {
			control.Update(w.dir, func(f *control.File) { f.Paused = true })
		},
	}
	for name, change := range changes {
		for _, point := range []string{"before the first change", "before the message", "before the step back"} {
			t.Run(name+" "+point, func(t *testing.T) {
				w := newBBWorld(t, "thr_lane")
				l, at := w.lane("thr_lane"), t0
				if point == "before the step back" {
					w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
					w.tick(t, t0)
					w.bb.onUpdate = nil
					w.cfg.FallbackSet.Candidates[0].BB.Lanes = ""
					control.Update(w.dir, func(f *control.File) { f.Paused = false })
					at = t0.Add(time.Minute)
				}
				changed, sets, want := false, 0, bbLane{}
				w.bb.after = func(args []string) {
					if changed || args[1] != "log" || args[2] != l.id || point == "before the message" && len(l.set) == 0 {
						return
					}
					changed, sets = true, len(l.set)
					change(t, w, l)
					want = *l
				}
				w.tick(t, at)
				if !changed {
					t.Fatal("the log was not read")
				}
				for i := range 4 {
					if i > 0 && point == "before the first change" && name == "BB queued its retry" {
						if len(l.sent) != 1 || l.cancels != 1 || l.model != laneSmall {
							t.Fatalf("a later check did not cancel it and move the lane: %+v %v", l, w.saved(t))
						}
						return
					}
					if len(l.set) != sets || len(l.sent) != 0 || l.model != want.model || l.effort != want.effort || l.permission != want.permission {
						t.Fatalf("check %d: %+v, was %+v; %v", i, l, want, w.saved(t))
					}
					w.tick(t, at.Add(time.Duration(i+1)*11*time.Minute))
				}
			})
		}
	}
}

func TestALimitOnTheWholeLoginStopsEveryLaneOfTheCheck(t *testing.T) {
	ids := laneIDs(5)
	weekly, shared := blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)}, blockedWindow{"five_hour", t0.Add(2 * time.Hour)}
	for _, reports := range ids {
		w := workingBBWorld(t, ids...)
		for _, id := range ids {
			if id == reports {
				w.lane(id).limited(t0.Add(-20*time.Minute), weekly, shared)
			} else {
				w.lane(id).limited(t0.Add(-20*time.Minute), weekly)
			}
		}
		w.tick(t, t0)
		for _, id := range ids {
			w.untouched(t, reports+" reports it", id)
		}
	}
	w := newBBWorld(t, ids...)
	w.bb.onUpdate = func(l *bbLane) {
		if len(l.set) == 1 {
			l.blocked(w.bb.now, shared)
		}
	}
	w.tick(t, t0)
	sets := 0
	for _, id := range ids {
		l := w.lane(id)
		sets += len(l.set)
		if len(l.sent) != 0 || l.model != laneLarge || l.effort != "medium" {
			t.Errorf("%+v", l)
		}
	}
	if sets != 2 {
		t.Fatalf("%d changes, want one and its step back: %v", sets, w.saved(t))
	}
	unknown := blockedWindow{key: "five_hour"}
	finished := func(l *bbLane, from, to time.Time) {
		l.start(from, l.model, l.effort)
		l.log(to, "turn/completed", `{"providerThreadId":"p1","status":"completed"}`)
	}
	for name, c := range map[string]struct {
		window blockedWindow
		change func(own, reports *bbLane)
		at     time.Duration
		moves  bool
	}{
		"while its lane rests":                        {window: shared, at: 2 * time.Minute},
		"until its reset":                             {window: shared, at: 118 * time.Minute},
		"no longer than its reset":                    {window: shared, at: 121 * time.Minute, moves: true},
		"with no reset, until the retry time":         {window: unknown, at: 8 * time.Minute},
		"with no reset, no longer than that":          {window: unknown, at: 12 * time.Minute, moves: true},
		"until the coordinator finished a newer turn": {window: shared, at: 12 * time.Minute, moves: true, change: func(own, _ *bbLane) { finished(own, t0.Add(5*time.Minute), t0.Add(6*time.Minute)) }},
		"until its lane finished a newer turn": {window: shared, at: 12 * time.Minute, moves: true, change: func(_, reports *bbLane) {
			finished(reports, t0.Add(5*time.Minute), t0.Add(6*time.Minute))
			reports.status = "idle"
		}},
		"although an older turn finished later": {window: shared, at: 12 * time.Minute, change: func(own, _ *bbLane) { finished(own, t0.Add(-25*time.Minute), t0.Add(2*time.Minute)) }},
		"although a newer turn failed": {window: shared, at: 12 * time.Minute, change: func(own, _ *bbLane) {
			own.start(t0.Add(5*time.Minute), own.model, own.effort)
			own.fail(t0.Add(6*time.Minute), networkError)
			own.status = "active"
		}},
	} {
		t.Run("kept "+name, func(t *testing.T) {
			w := workingBBWorld(t, "thr_first", "thr_second", "thr_third", "thr_fourth")
			reports, later := w.lane("thr_first"), w.lane("thr_fourth")
			reports.limited(t0.Add(-20*time.Minute), weekly, c.window)
			w.tick(t, t0)
			for _, id := range []string{"thr_second", "thr_third"} {
				w.lane(id).limited(t0.Add(30*time.Second), weekly)
			}
			w.tick(t, t0.Add(time.Minute))
			for _, id := range []string{"thr_first", "thr_second", "thr_third"} {
				w.untouched(t, "a minute later", id)
			}
			if w.record(t, "thr_second", "stays") != "account_limit" {
				t.Fatalf("%v", w.saved(t))
			}
			if c.change != nil {
				c.change(w.lane("thr_primary"), reports)
			}
			w.tick(t, t0.Add(c.at))
			later.limited(t0.Add(c.at+30*time.Second), weekly)
			w.ticks(t, t0.Add(c.at+time.Minute), 11*time.Minute, 1)
			for _, id := range []string{"thr_second", "thr_third", "thr_fourth"} {
				l := w.lane(id)
				if c.moves && (len(l.sent) != 1 || l.model != laneSmall) {
					t.Errorf("%s did not move: %+v %v", id, l, w.saved(t))
				}
				if !c.moves {
					w.untouched(t, name, id)
				}
			}
		})
	}
}

func TestALimitOnTheNewModelSeenAfterTheChangeSetsTheLaneBack(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	w.steps(t, "claude-opus-example", laneStepAt("other", "claude-sonnet-example", "high"))
	l := w.lane("thr_lane")
	l.model = "claude-opus-example"
	l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_opus", t0.Add(48 * time.Hour)})
	w.bb.onUpdate = func(l *bbLane) {
		if len(l.set) == 1 {
			l.blocked(w.bb.now, blockedWindow{"seven_day_opus", t0.Add(48 * time.Hour)}, blockedWindow{"seven_day_sonnet", t0.Add(48 * time.Hour)})
		}
	}
	w.ticks(t, t0, 11*time.Minute, 3)
	if len(l.sent) != 0 || len(l.set) != 2 || l.model != "claude-opus-example" || l.effort != "medium" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestASavedStepMustStillComeNextInTheListAsItIsNow(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*bbWorld)
		sent int
	}{
		"the list is the same": {func(*bbWorld) {}, 1},
		"the step now comes before the lane's own": {func(w *bbWorld) {
			slices.Reverse(w.cfg.FallbackSet.Candidates)
		}, 0},
		"the lane's own step was taken off": {func(w *bbWorld) {
			w.cfg.FallbackSet.Candidates = w.cfg.FallbackSet.Candidates[1:]
		}, 0},
		"both are in one group now": {func(w *bbWorld) {
			w.cfg.FallbackSet.Candidates[0].Group, w.cfg.FallbackSet.Candidates[1].Group = "example-shared", "example-shared"
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := workingBBWorld(t, "thr_lane")
			l := w.lane("thr_lane")
			l.model = laneSmall
			l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
			w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
			w.tick(t, t0)
			if l.model != laneTiny || len(l.sent) != 0 {
				t.Fatalf("while paused: %+v %v", l, w.saved(t))
			}
			w.bb.onUpdate = nil
			c.edit(w)
			control.Update(w.dir, func(f *control.File) { f.Paused = false })
			w.tick(t, t0.Add(2*time.Minute))
			model, effort := laneSmall, "medium"
			if c.sent == 1 {
				model, effort = laneTiny, "low"
			}
			if len(l.sent) != c.sent || l.model != model || l.effort != effort {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
		})
	}
}

func TestAnUncertainMessageStaysOnRecordWhileTheLaneIsMissing(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.tellErr = errors.New("example")
	w.tick(t, t0)
	l.parent = "thr_other"
	w.tick(t, t0.Add(11*time.Minute))
	l.parent, l.tellErr = "thr_primary", nil
	w.ticks(t, t0.Add(22*time.Minute), 11*time.Minute, 3)
	if len(l.sent) != 1 || len(l.set) != 1 || w.record(t, "thr_lane", "phase") != "unknown" || w.record(t, "thr_lane", "stays") != "unknown_outcome" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
	l.parent = "thr_other"
	missing := t0.Add(48 * time.Hour)
	w.ticks(t, missing, 23*time.Hour, 2)
	if w.record(t, "thr_lane", "phase") != "unknown" {
		t.Fatalf("less than a day without it ended the record: %v", w.saved(t))
	}
	w.tick(t, missing.Add(24*time.Hour))
	if w.record(t, "thr_lane", "phase") != "" {
		t.Fatalf("a day without it did not: %v", w.saved(t))
	}
}

func TestAnUncertainMessageIsNotRepeatedAfterTheLaneWorkedAgain(t *testing.T) {
	for _, status := range []string{"active", "idle"} {
		w := newBBWorld(t, "thr_lane")
		l := w.lane("thr_lane")
		l.tellErr = errors.New("example")
		w.tick(t, t0)
		if w.record(t, "thr_lane", "workedAt") != "" {
			t.Fatalf("%s: already said to work: %v", status, w.saved(t))
		}
		l.status, l.tellErr = status, nil
		first := t0.Add(15 * time.Minute)
		w.tick(t, first)
		w.tick(t, first.Add(26*time.Hour))
		if at := w.record(t, "thr_lane", "workedAt"); at != first.Format(time.RFC3339) || w.record(t, "thr_lane", "phase") != "unknown" {
			t.Fatalf("%s: %q %v", status, at, w.saved(t))
		}
		l.status = "error"
		w.ticks(t, first.Add(27*time.Hour), 11*time.Minute, 3)
		if len(l.sent) != 1 || len(l.set) != 1 {
			t.Fatalf("%s: %+v %v", status, l, w.saved(t))
		}
	}
}

func TestAMoveThatCannotBeReadLeavesTurnsForOtherLanes(t *testing.T) {
	for _, c := range []struct {
		every         time.Duration
		checks, reads int
	}{{time.Minute, 9, 1}, {11 * time.Minute, 2, 1}, {11 * time.Minute, 3, 2}} {
		t.Run(fmt.Sprintf("%d checks, one each %s", c.checks, c.every), func(t *testing.T) {
			ids := []string{"thr_first", "thr_second"}
			w := newBBWorld(t, ids...)
			w.cfg.Loop.Agent.BB.Children = &config.BBChildren{MaxPerCheck: 1}
			w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
			w.tick(t, t0)
			w.bb.onUpdate = nil
			control.Update(w.dir, func(f *control.File) { f.Paused = false })
			stuck, other := w.lane(ids[0]), w.lane(ids[1])
			if len(stuck.set) == 0 {
				stuck, other = other, stuck
			}
			stuck.nolog = true
			reads := 0
			w.bb.before = func(args []string) {
				if args[1] == "log" && args[2] == stuck.id {
					reads++
				}
			}
			w.ticks(t, t0.Add(time.Minute), c.every, c.checks)
			if len(other.sent) != 1 || len(stuck.set) != 1 || len(stuck.sent) != 0 {
				t.Fatalf("stuck %+v, other %+v, %v", stuck, other, w.saved(t))
			}
			if reads != c.reads || w.record(t, stuck.id, "stays") != "unread" || w.record(t, stuck.id, "phase") != "changing" {
				t.Fatalf("read %d times, want %d; %v", reads, c.reads, w.saved(t))
			}
			stuck.nolog = false
			w.ticks(t, t0.Add(time.Minute+time.Duration(c.checks)*c.every+11*time.Minute), time.Minute, 2)
			if len(stuck.sent) != 1 || len(stuck.set) != 1 || stuck.model != laneSmall {
				t.Fatalf("read again: %+v %v", stuck, w.saved(t))
			}
		})
	}
}

type laneCrash struct {
	name  string
	files map[string][]byte
	lane  *bbLane
}

func stateFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err == nil {
			files[name], err = os.ReadFile(path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func (w *bbWorld) restore(t *testing.T, c laneCrash) *bbLane {
	t.Helper()
	for name := range stateFiles(t, w.dir) {
		if _, kept := c.files[name]; !kept && !strings.HasSuffix(name, ".lock") {
			if err := os.Remove(filepath.Join(w.dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, b := range c.files {
		if strings.HasSuffix(name, ".lock") {
			continue
		}
		if err := os.WriteFile(filepath.Join(w.dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l := c.lane.copied()
	w.bb.threads[l.id] = l
	return l
}

func (w *bbWorld) stops(t *testing.T, at time.Time, id string) ([]laneCrash, map[string][]byte) {
	t.Helper()
	first := stateFiles(t, w.dir)
	var out []laneCrash
	keep := func(when string) func([]string) {
		return func(args []string) {
			if slices.Contains(args, id) {
				out = append(out, laneCrash{fmt.Sprintf("%02d %s %s", len(out), when, args[1]), stateFiles(t, w.dir), w.lane(id).copied()})
			}
		}
	}
	w.bb.before, w.bb.after = keep("before"), keep("after")
	w.tick(t, at)
	w.bb.before, w.bb.after = nil, nil
	return out, first
}

func (w *bbWorld) crashes(t *testing.T, at time.Time, id string) []laneCrash {
	t.Helper()
	out, first := w.stops(t, at, id)
	for _, c := range out {
		if c.files[state.LaneMovesName] != nil && strings.HasSuffix(c.name, "before update") {
			files := maps.Clone(c.files)
			files[state.LaneMovesName] = first[state.LaneMovesName]
			return append(out, laneCrash{"charged and not on record", files, c.lane})
		}
	}
	t.Fatal("no update was made")
	return nil
}

func TestACrashAtAnyPointOfAMoveSendsAndChargesOnce(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	before := w.sends(t)
	for _, c := range w.crashes(t, t0, "thr_lane") {
		t.Run(c.name, func(t *testing.T) {
			l := w.restore(t, c)
			sending := w.record(t, "thr_lane", "phase") == "sending"
			w.ticks(t, t0.Add(time.Minute), time.Minute, 4)
			want := 1
			if sending {
				want = len(c.lane.sent)
			}
			if len(l.sent) != want || len(l.set) != 1 || l.model != laneSmall {
				t.Fatalf("want %d messages: %+v %v", want, l, w.saved(t))
			}
			if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
				t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
			}
		})
	}
}

func TestACrashWhileALaneIsSetBackLeavesItOnItsOwnModel(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	before := w.sends(t)
	w.bb.onUpdate = func(*bbLane) { control.Update(w.dir, func(f *control.File) { f.Paused = true }) }
	w.tick(t, t0)
	w.bb.onUpdate = nil
	w.cfg.FallbackSet.Candidates[0].BB.Lanes = ""
	control.Update(w.dir, func(f *control.File) { f.Paused = false })
	for _, c := range w.crashes(t, t0.Add(time.Minute), "thr_lane") {
		if c.name == "charged and not on record" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			l := w.restore(t, c)
			w.ticks(t, t0.Add(2*time.Minute), time.Minute, 3)
			if len(l.sent) != 0 || l.model != laneLarge || l.effort != "medium" {
				t.Fatalf("%+v %v", l, w.saved(t))
			}
			if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
				t.Fatalf("%d sends and %d moves counted, want one of each", used, w.dayMoves(t))
			}
		})
	}
}

func TestAMoveWhoseChargeIsMissingSendsNothing(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	ledger, err := os.ReadFile(filepath.Join(w.dir, state.SendsName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	crashes := w.crashes(t, t0, "thr_lane")
	for when, updates := range map[string]int{"before update": 0, "after update": 2} {
		at := slices.IndexFunc(crashes, func(c laneCrash) bool { return strings.HasSuffix(c.name, when) })
		l := w.restore(t, crashes[at])
		path := filepath.Join(w.dir, state.SendsName)
		if ledger == nil {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, ledger, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		w.tick(t, t0.Add(time.Minute))
		if len(l.sent) != 0 || len(l.set) != updates || l.model != laneLarge || l.effort != "medium" {
			t.Fatalf("%s: %+v %v", when, l, w.saved(t))
		}
	}
}

func TestAMessageThatMayHaveBeenSentIsNeverRepeated(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.tellErr = errors.New("example")
	w.ticks(t, t0, time.Hour, 4)
	if len(l.sent) != 1 || len(l.set) != 1 || w.record(t, "thr_lane", "phase") != "unknown" || w.record(t, "thr_lane", "stays") != "unknown_outcome" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestALaneIsNeverToldToContinueAtAHigherEffort(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	w.bb.onUpdate = func(l *bbLane) {
		if len(l.set) == 1 {
			l.effort = "high"
		}
	}
	w.tick(t, t0)
	if len(l.sent) != 1 || l.effort != "low" || !slices.Equal(l.set, []string{laneSmall + " medium", laneSmall + " low"}) {
		t.Fatalf("a lower effort was kept: %+v", l)
	}
	w = newBBWorld(t, "thr_lane")
	l = w.lane("thr_lane")
	w.bb.onUpdate = func(l *bbLane) {
		if l.model == laneSmall {
			l.effort = "high"
		}
	}
	w.tick(t, t0)
	if len(l.sent) != 0 || l.model != laneLarge || l.effort != "medium" {
		t.Fatalf("no lower effort was kept: %+v", l)
	}
}

func TestALowerEffortShownAfterTheChangeIsKept(t *testing.T) {
	for _, refused := range []bool{false, true} {
		w := newBBWorld(t, "thr_lane")
		l := w.lane("thr_lane")
		l.refuse = refused
		w.bb.onUpdate = func(l *bbLane) { l.effort = "low" }
		w.ticks(t, t0, 11*time.Minute, 3)
		want := 1
		if refused {
			want = 0
		}
		if len(l.set) != 1 || len(l.sent) != want || l.effort != "low" {
			t.Fatalf("refused %v: %+v", refused, l)
		}
	}
}

func TestAStepThatRefusesALaneIsNotTriedAgainAtOnce(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l, before := w.lane("thr_lane"), w.sends(t)
	l.refuse = true
	w.ticks(t, t0, 20*time.Minute, 6)
	small, tiny := 0, 0
	for _, s := range l.set {
		switch {
		case strings.HasPrefix(s, laneSmall):
			small++
		case strings.HasPrefix(s, laneTiny):
			tiny++
		}
	}
	if len(l.sent) != 0 || small == 0 || small > effortTries || tiny == 0 || tiny > effortTries || w.record(t, "thr_lane", "stays") != "steps_tried" {
		t.Fatalf("%d small, %d tiny, %v", small, tiny, w.saved(t))
	}
	if used := w.sends(t) - before; used != 1 || w.dayMoves(t) != 1 {
		t.Fatalf("%d sends and %d moves counted for one failed turn", used, w.dayMoves(t))
	}
}

func TestStepsTriedStayOnRecordWhileALaneIsMissing(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	l := w.lane("thr_lane")
	l.refuse = true
	w.ticks(t, t0, 11*time.Minute, 2)
	tried := len(l.set)
	l.parent = "thr_other"
	w.tick(t, t0.Add(25*time.Minute))
	l.parent, l.refuse = "thr_primary", false
	l.start(t0.Add(30*time.Minute), l.model, l.effort)
	w.tick(t, t0.Add(30*time.Minute))
	l.blocked(t0.Add(35*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
	l.fail(t0.Add(35*time.Minute), rateLimitError)
	w.tick(t, t0.Add(45*time.Minute))
	if len(l.set) != tried || len(l.sent) != 0 || w.record(t, "thr_lane", "stays") != "steps_tried" {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestLaneMovesAreCappedPerCheckAndPerDay(t *testing.T) {
	ids := laneIDs(8)
	w := newBBWorld(t, ids...)
	w.cfg.Loop.Agent.BB.Children = &config.BBChildren{MaxPerCheck: 3, MaxPerEpisode: 5}
	sent := func() (n int) {
		for _, id := range ids {
			n += len(w.lane(id).sent)
		}
		return n
	}
	w.tick(t, t0)
	if sent() != 3 {
		t.Fatalf("%d on the first check, want 3", sent())
	}
	w.ticks(t, t0.Add(20*time.Minute), 20*time.Minute, 6)
	if sent() != 5 {
		t.Fatalf("%d in a day, want 5", sent())
	}
}

func TestADamagedRecordMovesNoLaneAndIsKept(t *testing.T) {
	for name, damage := range map[string]func(map[string]any) any{
		"cut short":                    nil,
		"the start of the day is lost": func(f map[string]any) any { delete(f, "dayStart"); return f },
		"fewer moves than lanes moved": func(f map[string]any) any { f["dayMoves"] = 0; return f },
		"a step tried at no time": func(f map[string]any) any {
			firstLane(f)["tried"] = map[string]any{"small": "0001-01-01T00:00:00Z"}
			return f
		},
		"a move with no charge":          func(f map[string]any) any { delete(firstLane(f), "seq"); return f },
		"a move with no failed turn":     func(f map[string]any) any { delete(firstLane(f), "turn"); return f },
		"a moved lane on no known model": func(f map[string]any) any { delete(firstLane(f), "on"); delete(firstLane(f), "was"); return f },
	} {
		t.Run(name, func(t *testing.T) {
			w := workingBBWorld(t, "thr_first", "thr_second")
			w.lane("thr_first").limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
			w.tick(t, t0)
			if len(w.lane("thr_first").sent) != 1 {
				t.Fatal("the first lane did not move")
			}
			raw := []byte("{")
			if damage != nil {
				raw, _ = json.Marshal(damage(w.saved(t)))
			}
			path := filepath.Join(w.dir, state.LaneMovesName)
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			w.lane("thr_second").limited(t0.Add(10*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
			res := w.tick(t, t0.Add(20*time.Minute))
			w.untouched(t, name, "thr_second")
			if b, _ := os.ReadFile(path); string(b) != string(raw) || !strings.Contains(strings.Join(res.Warnings, "\n"), state.LaneMovesName) {
				t.Fatalf("%s %q", b, res.Warnings)
			}
		})
	}
}

func firstLane(f map[string]any) map[string]any {
	for _, l := range f["lanes"].(map[string]any) {
		return l.(map[string]any)
	}
	return map[string]any{}
}

func TestTheCoordinatorIsToldOnceWithItsNextOrdinaryWake(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	w.tick(t, t0)
	own := w.lane("thr_primary")
	if len(own.sent) != 0 {
		t.Fatalf("a move woke the coordinator: %q", own.sent)
	}
	own.status, w.lane("thr_lane").status = "idle", "idle"
	w.ticks(t, t0.Add(2*time.Hour), 2*time.Hour, 3)
	said := strings.Join(own.sent, "\n")
	if want := "[looptender:lanes-moved count=1 from=example-large to=example-small resets=2026-11-11T12:00:00Z]"; strings.Count(said, want) != 1 || len(own.sent) < 2 {
		t.Fatalf("%d messages: %s", len(own.sent), said)
	}
}

const lanesList = `version: 1
redundancy: {min_healthy: 1, span: none}
probe: {every: 4h, ttl: 6h, timeout: 1s}
routes:
  - {id: middle, provider: claude-code, model: example-middle, effort: high, group: claude-middle, enter: same_conversation}
  - {id: small, provider: claude-code, model: example-small, effort: high, group: claude-small, enter: same_conversation, lanes: same}
`

func (w *bbWorld) follow(t *testing.T, without string) {
	t.Helper()
	r, err := config.ParseRoutes([]byte(lanesList))
	if err != nil {
		t.Fatal(err)
	}
	r.Routes = slices.DeleteFunc(r.Routes, func(rt config.Route) bool { return rt.ID == without })
	fb, skipped := r.Resolve(w.cfg.Loop)
	w.cfg.Loop.Routes = config.RoutesStandard
	w.cfg.FallbackSet = fb
	w.cfg.RouteList = config.RouteStatus{Source: config.RoutesStandard, Skipped: skipped}
	healthy(t, w.world)
}

func TestALaneAdvancesFromAStandardRouteThatDoesNotMoveLanes(t *testing.T) {
	w := workingBBWorld(t, "thr_lane")
	w.follow(t, "")
	l := w.lane("thr_lane")
	l.model = "example-middle"
	l.limited(t0.Add(-20*time.Minute), blockedWindow{"seven_day_example", t0.Add(48 * time.Hour)})
	w.tick(t, t0)
	if len(l.sent) != 1 || l.model != laneSmall {
		t.Fatalf("%+v %v", l, w.saved(t))
	}
}

func TestARemovedStandardRouteMovesNoLaneWhileTheLoopIsStillOnIt(t *testing.T) {
	w := newBBWorld(t, "thr_lane")
	w.follow(t, "")
	l := w.lane("thr_lane")
	l.status = "active"
	own := w.lane("thr_primary")
	own.model = laneSmall
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.ActiveTarget, st.LastSendAttemptAt = "small", t0
	if err := state.Save(w.dir, st); err != nil {
		t.Fatal(err)
	}
	if res := w.tick(t, t0.Add(-10*time.Minute)); res.Target != "small" {
		t.Fatalf("%+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(w.dir, CurrentRouteName))
	if err != nil || strings.Contains(string(raw), "lanes") {
		t.Errorf("an earlier build cannot read the saved route: %s %v", raw, err)
	}
	w.follow(t, "small")
	var opted []string
	for line := range strings.Lines(string(raw)) {
		opted = append(opted, line)
		if field := strings.TrimLeft(line, " "); strings.HasPrefix(field, "enter:") {
			opted = append(opted, line[:len(line)-len(field)]+"lanes: same\n")
		}
	}
	if err := os.WriteFile(filepath.Join(w.dir, CurrentRouteName), []byte(strings.Join(opted, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	if rt, ok := LoadCurrentRoute(w.dir); !ok || rt.Lanes != config.LanesSame {
		t.Fatalf("the saved route was not opted in: %+v %v", rt, ok)
	}
	l.status = "error"
	w.ticks(t, t0, 11*time.Minute, 2)
	w.untouched(t, "a removed route", "thr_lane")
}

func TestTheFirstLaneInspectedNamesALimitThatEndsAtTheSameTime(t *testing.T) {
	for range 20 {
		tk := &tick{now: t0}
		for i, id := range laneIDs(12) {
			tk.noteLimitedLane(id, decide.LaneFacts{Verified: true, Errored: true, InputKnown: true, ClassKnown: true, Class: decide.ErrRateLimit,
				ResetsAt: t0.Add(time.Hour), Window: decide.LimitWindow{Label: fmt.Sprintf("Example %d", i)}})
		}
		if tk.lanesAtLimit != 12 || tk.lanesLimitWindow.Label != "Example 0" {
			t.Fatalf("%d %+v", tk.lanesAtLimit, tk.lanesLimitWindow)
		}
	}
}
