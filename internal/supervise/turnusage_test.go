package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakecache"
)

type usageFake struct {
	*fakeAdapter
	usage adapter.TurnUsage
	ok    bool
	calls int
}

func (f *usageFake) LatestTurnUsage() (adapter.TurnUsage, bool) {
	f.calls++
	return f.usage, f.ok
}

func i64(n int64) *int64 { return &n }

var sampleUsage = adapter.TurnUsage{ID: "turn-example-1", Input: i64(21_000), CachedInput: i64(13_000), Output: i64(5)}

func TestTurnUsageReadDue(t *testing.T) {
	act := func(a decide.Action) decide.Decision { return decide.Decision{Action: a} }
	obs := func(s decide.State) decide.Observation { return decide.Observation{State: s} }
	cases := []struct {
		name      string
		d         decide.Decision
		obs       decide.Observation
		same, dry bool
		want      bool
	}{
		{"wake after a finished turn", act(decide.Wake), obs(decide.Idle), true, false, true},
		{"idle, nothing sent", act(decide.None), obs(decide.Idle), true, false, true},
		{"re-prompt after an error", act(decide.Reprompt), obs(decide.Error), true, false, true},
		{"hold raised on a finished turn", act(decide.AwaitUser), obs(decide.Idle), true, false, true},
		{"turn still running", act(decide.Nudge), obs(decide.Active), true, false, false},
		{"state unknown", act(decide.None), obs(decide.Unknown), true, false, false},
		{"stop", act(decide.Stop), obs(decide.Idle), true, false, false},
		{"handoff moved the loop", act(decide.Handoff), obs(decide.Error), false, false, false},
		{"dry run", act(decide.Wake), obs(decide.Idle), true, true, false},
	}
	for _, c := range cases {
		if got := turnUsageReadDue(c.d, c.obs, c.same, c.dry); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTurnUsageIsRecordedOncePerTurn(t *testing.T) {
	w := newWorld(t, true, false)
	f := &usageFake{fakeAdapter: w.primary(decide.Observation{State: decide.Idle}), usage: sampleUsage, ok: true}
	for i := range 2 {
		o := w.opts(t0.Add(time.Duration(i) * 40 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}
	got := loadState(t, w).TurnUsage
	if f.calls != 2 || got == nil || got.Latest.Turn != "turn-example-1" || !got.Latest.At.Equal(t0) || len(got.Days) != 1 ||
		got.Days[0].Turns != 1 || got.Days[0].Input != (state.TurnUsageSum{Tokens: 21_000, Turns: 1}) {
		t.Fatalf("%d reads, recorded %+v", f.calls, got)
	}
}

func TestTurnUsageChangesNoDecision(t *testing.T) {
	steps := []decide.Observation{
		{State: decide.Idle},
		{State: decide.Active},
		{State: decide.Idle},
		{State: decide.Error, ErrorClass: decide.ErrUnknown},
		{State: decide.Error, ErrorClass: decide.ErrUnknown},
		{State: decide.Error, ErrorClass: decide.ErrRateLimit},
		{State: decide.Idle},
	}
	type outcome struct {
		res   []Result
		sent  []string
		state state.File
		usage *state.TurnUsageRecord
	}
	run := func(reader func(*fakeAdapter, int) adapter.Adapter) outcome {
		w := newWorld(t, true, false)
		w.cfg.Loop.Progress.Repositories = []string{"/fictional/repo"}
		p := w.primary(decide.Observation{})
		var out outcome
		for i, obs := range steps {
			p.obs = obs
			a := reader(p, i)
			o := w.opts(t0.Add(time.Duration(i) * 40 * time.Minute))
			o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return a, nil }
			o.Fingerprint = func([]string) (string, error) { return "unchanged", nil }
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
			res.At = time.Time{}
			out.res = append(out.res, res)
		}
		out.sent = p.sent
		out.state = loadState(t, w)
		out.usage = out.state.TurnUsage
		out.state.TurnUsage, out.state.CheckFinishedAt = nil, time.Time{}
		return out
	}
	turn := func(i int, u adapter.TurnUsage) adapter.TurnUsage {
		u.ID = "turn-example-" + string(rune('a'+i))
		return u
	}
	without := run(func(p *fakeAdapter, _ int) adapter.Adapter { return p })
	with := run(func(p *fakeAdapter, i int) adapter.Adapter {
		return &usageFake{fakeAdapter: p, usage: turn(i, sampleUsage), ok: true}
	})
	huge := run(func(p *fakeAdapter, i int) adapter.Adapter {
		big := i64(10_000_000_000)
		return &usageFake{fakeAdapter: p, usage: turn(i, adapter.TurnUsage{Input: big, CachedInput: big, CacheWriteInput: big, Output: big, ReasoningOutput: big}), ok: true}
	})
	none := run(func(p *fakeAdapter, _ int) adapter.Adapter { return &usageFake{fakeAdapter: p} })
	enc := func(o outcome) string {
		b, _ := json.Marshal(o.res)
		s, _ := json.Marshal(o.state)
		return string(b) + "\n" + string(s) + "\n" + jsonString(o.sent)
	}
	base := enc(without)
	for name, o := range map[string]outcome{"with usage": with, "with huge usage": huge, "with no usage reported": none} {
		if got := enc(o); got != base {
			t.Errorf("%s: the checks differ from those without usage\nwithout: %s\n   with: %s", name, base, got)
		}
	}
	if with.usage == nil || with.usage.Days[0].Turns < 2 || without.usage != nil || none.usage != nil {
		t.Fatalf("the runs did not record what they should: with %+v, without %+v, none %+v", with.usage, without.usage, none.usage)
	}
	if without.res[0].Action != "wake" {
		t.Fatalf("the sequence no longer starts with a wake: %+v", without.res[0])
	}
}

func TestDecisionPackagesDoNotReadTurnUsage(t *testing.T) {
	for _, dir := range []string{"../decide", "../timing"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "TurnUsage") {
				t.Errorf("%s refers to turn usage", file)
			}
		}
	}
}

type codexNoSend struct {
	*runner.Headless
	t       *testing.T
	dir     string
	nextKey string
	nextAt  time.Time
}

func (c *codexNoSend) Send(context.Context, string, adapter.Mode) error {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		c.t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(c.dir, "exit"))
	_ = os.Remove(filepath.Join(c.dir, "stdout"))
	runJSON := `{"stopKey":"` + c.nextKey + `","pid":1,"startedAt":"` + c.nextAt.UTC().Format(time.RFC3339) + `","argv0":"absent","liveness":"lock"}`
	if err := os.WriteFile(filepath.Join(c.dir, "run.json"), []byte(runJSON), 0o600); err != nil {
		c.t.Fatal(err)
	}
	return nil
}

func finishCodexTurn(t *testing.T, dir, sessionID, usageJSON string) {
	t.Helper()
	stdout := `{"type":"thread.started","thread_id":"` + sessionID + `"}` + "\n" +
		`{"type":"turn.started"}` + "\n" +
		`{"type":"turn.completed","usage":` + usageJSON + `}` + "\n"
	for name, content := range map[string]string{"exit": "0\n", "stdout": stdout} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSuperviseCodexCumulativeTurnUsageAndWakeCache(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{
		First: config.Duration{Duration: 15 * time.Minute},
		Max:   config.Duration{Duration: 15 * time.Minute},
	}
	dir := filepath.Join(t.TempDir(), "codex-target")
	const sess = "00000000-0000-7000-8000-0000000000e5"
	c := &codexNoSend{
		Headless: runner.NewCodex(config.Codex{CLI: "absent"}, dir),
		t:        t,
		dir:      dir,
	}

	tickAt := func(at time.Time, dryRun bool) Result {
		o := w.opts(at)
		o.DryRun = dryRun
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return c, nil }
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatalf("tick at %s: %v", at, err)
		}
		return res
	}

	c.nextKey, c.nextAt = "exampleturn1", t0
	if res := tickAt(t0, false); res.Action != string(decide.Wake) {
		t.Fatalf("tick 1 action = %q, want wake", res.Action)
	}
	finishCodexTurn(t, dir, sess, `{"input_tokens":100000,"cached_input_tokens":90000,"output_tokens":100,"reasoning_output_tokens":46052}`)
	if res := tickAt(t0.Add(time.Minute), true); res.Action != string(decide.None) {
		t.Fatalf("dry-run tick action = %q, want none", res.Action)
	}
	if _, err := os.Stat(filepath.Join(dir, "codex-turn-usage.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not write watermark, stat err=%v", err)
	}
	if res := tickAt(t0.Add(time.Minute), false); res.Action != string(decide.None) {
		t.Fatalf("tick 2 action = %q, want none", res.Action)
	}
	wc := readWakeCache(t, w)
	if wc == nil || wc.Last == nil || wc.Last.Label != wakecache.Warm || wc.Last.Source != wakecache.FromTokens {
		t.Fatalf("wake 1 should relabel warm from turn 1 tokens, got %+v", wc)
	}

	c.nextKey, c.nextAt = "exampleturn2", t0.Add(40*time.Minute)
	if res := tickAt(t0.Add(40*time.Minute), false); res.Action != string(decide.Wake) {
		t.Fatalf("tick 3 action = %q, want wake", res.Action)
	}
	finishCodexTurn(t, dir, sess, `{"input_tokens":150000,"cached_input_tokens":90000,"output_tokens":200,"reasoning_output_tokens":46052}`)
	if res := tickAt(t0.Add(41*time.Minute), false); res.Action != string(decide.None) {
		t.Fatalf("tick 4 action = %q, want none", res.Action)
	}
	if res := tickAt(t0.Add(42*time.Minute), false); res.Action != string(decide.None) {
		t.Fatalf("tick 5 action = %q, want none", res.Action)
	}

	got := loadState(t, w).TurnUsage
	if got == nil || len(got.Days) != 1 {
		t.Fatalf("unexpected turnUsage: %+v", got)
	}
	day := got.Days[0]
	if day.Turns != 2 ||
		day.Input != (state.TurnUsageSum{Tokens: 150_000, Turns: 2}) ||
		day.CachedInput != (state.TurnUsageSum{Tokens: 90_000, Turns: 2}) ||
		day.Output != (state.TurnUsageSum{Tokens: 200, Turns: 2}) ||
		day.ReasoningOutput != (state.TurnUsageSum{Tokens: 46_052, Turns: 2}) {
		t.Fatalf("daily sums double-counted cumulative totals: %+v", day)
	}

	wc = readWakeCache(t, w)
	if wc == nil || wc.Last == nil || wc.Last.Label != wakecache.Cold || wc.Last.Source != wakecache.FromTokens {
		t.Fatalf("wake 2 should relabel cold from turn 2 delta (50k input, 0 cached), got %+v", wc)
	}
	if len(wc.Days) != 1 || wc.Days[0].Warm != 1 || wc.Days[0].Cold != 1 {
		t.Fatalf("expected 1 warm and 1 cold wake, got %+v", wc.Days)
	}
}
