package ask

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixtureReader struct{ failMemory bool }

func (fixtureReader) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"schemaVersion":2,"readAt":"2026-12-07T09:00:00Z","loops":[{"key":"k1","name":"example docs","state":"working","lanes":{"availability":"known","usage":"","items":[{"number":1,"state":"working","phrase":"working"}],"omitted":0}}],"work":[{"key":"k1","lanes":[{"id":"lane-a","state":"settled","outcome":"pr_opened"}]}]}`), nil
}
func (r fixtureReader) MemoryIndex(context.Context) (json.RawMessage, error) {
	if r.failMemory {
		return nil, errors.New("unavailable")
	}
	return json.RawMessage(`{"notes":[]}`), nil
}
func (fixtureReader) MemoryRecall(_ context.Context, q string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"query": q})
}
func (fixtureReader) LimitsPlan(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"schemaVersion":1,"summary":"2 coordinators","basis":"The check at the limit decides.","loops":[{"key":"k1","name":"example-docs","title":"Example docs","gaps":[]},{"key":"k2","name":"example-api","title":"Example API","gaps":[{"code":"no_fallback"}]}],"notShown":{"archived":0,"off":1,"completed":0,"loops":[{"key":"k3","name":"example-site","title":"Example site","state":"off"}]}}`), nil
}
func (fixtureReader) MemoryDue(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"due":[]}`), nil
}
func (fixtureReader) MemoryDecisions(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"items":[]}`), nil
}
func (fixtureReader) MemoryRecord(_ context.Context, id string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"id": id})
}

type stubTurn struct {
	calls  []string
	result EngineResult
	answer func(callIDs []string) string
}

type stubEngine struct {
	provider string
	mu       sync.Mutex
	script   []stubTurn
	seen     []EngineTurn
}

func (s *stubEngine) Provider() string { return s.provider }

func (s *stubEngine) Run(ctx context.Context, t EngineTurn) EngineResult {
	s.mu.Lock()
	s.seen = append(s.seen, t)
	step := s.script[0]
	if len(s.script) > 1 {
		s.script = s.script[1:]
	}
	s.mu.Unlock()
	ids, err := callTools(t.Tools, step.calls)
	if err != nil {
		return EngineResult{Outcome: Unknown, ErrorClass: err.Error()}
	}
	res := step.result
	if step.answer != nil {
		res.Text = step.answer(ids)
	}
	return res
}

func callTools(srv ToolServer, tools []string) ([]string, error) {
	if len(tools) == 0 {
		return nil, nil
	}
	socket := srv.Args[len(srv.Args)-1]
	c, err := net.Dial("unix", socket)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	fmt.Fprintf(c, "%s\n", srv.Env[TokenVar])
	r := bufio.NewReader(c)
	send := func(id int, method string, params any) (map[string]any, error) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := c.Write(append(b, '\n')); err != nil {
			return nil, err
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var resp map[string]any
		return resp, json.Unmarshal(line, &resp)
	}
	if _, err := send(1, "initialize", map[string]any{"protocolVersion": "2025-06-18"}); err != nil {
		return nil, err
	}
	var ids []string
	for i, name := range tools {
		args := map[string]any{}
		if name == "loop" || name == "lanes" {
			args["key"] = "k1"
		}
		resp, err := send(10+i, "tools/call", map[string]any{"name": name, "arguments": args})
		if err != nil {
			return nil, err
		}
		result, _ := resp["result"].(map[string]any)
		content, _ := result["content"].([]any)
		if len(content) == 0 {
			return nil, errors.New("no content")
		}
		text, _ := content[0].(map[string]any)["text"].(string)
		var body struct {
			CallID string `json:"callId"`
		}
		_ = json.Unmarshal([]byte(text), &body)
		ids = append(ids, body.CallID)
	}
	return ids, nil
}

type fixture struct {
	svc     *Service
	engine  *stubEngine
	dir     string
	now     time.Time
	missing map[string]bool
}

func newFixture(t *testing.T, routes []Route, script ...stubTurn) *fixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ask")
	f := &fixture{dir: dir, now: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC), engine: &stubEngine{provider: "claude-code", script: script}, missing: map[string]bool{}}
	cfg := DefaultConfig()
	cfg.Routes = routes
	if len(routes) > 0 {
		if err := SaveConfig(dir, cfg, f.now); err != nil {
			t.Fatal(err)
		}
	}
	accounts := func(id string) (Account, error) {
		if f.missing[id] {
			return Account{}, errors.New("no such account")
		}
		return Account{ID: id, Label: "Example " + id, Provider: "claude-code"}, nil
	}
	f.svc = NewService(dir, Engines{"claude-code": f.engine}, fixtureReader{}, accounts, "/example/looptender", func() time.Time { return f.now })
	return f
}

func (f *fixture) ask(t *testing.T, q, conv, rerun string) Exchange {
	t.Helper()
	id, ex, err := f.svc.Ask(q, conv, rerun)
	if err != nil {
		t.Fatalf("ask: %v", err)
	}
	f.svc.Wait(id)
	c, err := f.svc.Conversation(id)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := findExchange(c, ex)
	if !ok {
		t.Fatal("exchange missing")
	}
	return got
}

var haiku = Route{Account: "acct-a", Model: "claude-haiku-5-5", Effort: "low"}
var sonnet = Route{Account: "acct-b", Model: "claude-sonnet-5-5"}

func answered(text string) EngineResult {
	cost := 0.0012
	return EngineResult{Outcome: Answered, Text: text, Usage: TurnUsage{InputTokens: 100, OutputTokens: 20, ListPriceUSD: &cost}}
}

func citing(ids []string) string {
	b, _ := json.Marshal(map[string]any{
		"parts": []any{map[string]string{"t": "One loop is working: "}, map[string]string{"loop": "k1"}, map[string]string{"t": "<b>bold</b>"}},
		"cites": []any{map[string]string{"call": ids[0]}, map[string]string{"call": "call_99"}, map[string]string{"call": ids[0]}},
	})
	return string(b)
}

func TestAskIsOffUntilARouteIsChosen(t *testing.T) {
	f := newFixture(t, nil)
	if st := f.svc.Status(); st.State != "off" {
		t.Fatalf("state = %q, want off", st.State)
	}
	if _, _, err := f.svc.Ask("what needs me?", "", ""); !errors.Is(err, ErrOff) {
		t.Fatalf("err = %v, want ErrOff", err)
	}
}

func TestAnswerCitesOnlyCallsThatHappened(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{calls: []string{"snapshot", "lanes"}, answer: citing, result: answered("")})
	ex := f.ask(t, "what is working?", "", "")
	if ex.Outcome != Answered || ex.Answer == nil {
		t.Fatalf("outcome %q", ex.Outcome)
	}
	if len(ex.Answer.Sources) != 1 || ex.Answer.Sources[0].Label != "snapshot" || ex.Answer.Sources[0].Call != "call_1" {
		t.Fatalf("sources = %+v", ex.Answer.Sources)
	}
	if ex.Answer.Parts[1].Loop != "k1" || ex.Answer.Parts[2].T != "<b>bold</b>" {
		t.Fatalf("parts = %+v", ex.Answer.Parts)
	}
	if ex.ToolCalls != 2 || ex.Route.Label != "Example acct-a" || ex.Route.Model != "claude-haiku-5-5" {
		t.Fatalf("exchange = %+v", ex)
	}
	if st := f.svc.Status(); st.Route != "Haiku 5.5 · Example acct-a" || st.Today != 1 || st.ByAccount[0].Questions != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestAnswerWithoutValidCiteHasNoSource(t *testing.T) {
	a := CheckAnswer("plain words, not JSON", []Call{{ID: "call_1", Source: "snapshot"}})
	if a.Structured || len(a.Sources) != 0 || a.Parts[0].T != "plain words, not JSON" {
		t.Fatalf("answer = %+v", a)
	}
	failed := CheckAnswer(`{"parts":[{"t":"x"}],"cites":[{"call":"call_1"}]}`, []Call{{ID: "call_1", Source: "MEMORY.md", Failed: true}})
	if len(failed.Sources) != 0 {
		t.Fatalf("a failed read must not become a source: %+v", failed.Sources)
	}
	refs := CheckAnswer("```json\n{\"parts\":[{\"loop\":\"bad key!\"},{\"record\":\"example-route-order\"}],\"cites\":[]}\n```", nil)
	if len(refs.Parts) != 1 || refs.Parts[0].Record != "example-route-order" {
		t.Fatalf("parts = %+v", refs.Parts)
	}
}

func TestToolCallCapRefusesFurtherReads(t *testing.T) {
	tb := NewToolbox(fixtureReader{}, 2, nil)
	for i := 0; i < 3; i++ {
		r := tb.call(context.Background(), "snapshot", nil)
		if i < 2 && r.isErr {
			t.Fatalf("call %d refused", i)
		}
		if i == 2 && (!r.isErr || !strings.Contains(r.text, "tool_call_cap")) {
			t.Fatalf("third call = %+v", r)
		}
	}
	if len(tb.Calls()) != 2 || tb.Attempts() != 3 {
		t.Fatalf("calls %d attempts %d", len(tb.Calls()), tb.Attempts())
	}
}

func TestUnavailableSourceIsReportedNotZero(t *testing.T) {
	tb := NewToolbox(fixtureReader{failMemory: true}, 8, nil)
	r := tb.call(context.Background(), "memory_index", nil)
	if !r.isErr || !strings.Contains(r.text, `"unavailable"`) {
		t.Fatalf("result = %+v", r)
	}
	if c := tb.Calls(); len(c) != 1 || !c[0].Failed {
		t.Fatalf("calls = %+v", c)
	}
}

func TestToolListIsOnlyAsksReadOnlyTools(t *testing.T) {
	want := []string{"snapshot", "loop", "lanes", "limits_plan", "memory_index", "cortex_recall", "cortex_due", "decisions", "record"}
	if got := ToolNames(); !slices.Equal(got, want) {
		t.Fatalf("tools = %v", got)
	}
	for _, raw := range toolList() {
		ann := raw.(map[string]any)["annotations"].(map[string]any)
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false {
			t.Fatalf("tool not read-only: %v", raw)
		}
	}
}

func TestRefusalIsNotRetriedOnAnotherRoute(t *testing.T) {
	f := newFixture(t, []Route{haiku, sonnet}, stubTurn{result: EngineResult{Outcome: Refused}})
	ex := f.ask(t, "something refused", "", "")
	if ex.Outcome != Refused || len(f.engine.seen) != 1 {
		t.Fatalf("outcome %q after %d turns", ex.Outcome, len(f.engine.seen))
	}
}

func TestUnknownErrorIsNotRetried(t *testing.T) {
	f := newFixture(t, []Route{haiku, sonnet}, stubTurn{result: EngineResult{Outcome: Unknown, ErrorClass: "unknown"}})
	ex := f.ask(t, "q", "", "")
	if ex.Outcome != Unknown || len(f.engine.seen) != 1 {
		t.Fatalf("outcome %q after %d turns", ex.Outcome, len(f.engine.seen))
	}
}

func TestLimitMovesToNextRouteAndIsRemembered(t *testing.T) {
	reset := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	f := newFixture(t, []Route{haiku, sonnet},
		stubTurn{result: EngineResult{Outcome: AtLimit, LimitResetsAt: &reset}},
		stubTurn{calls: []string{"snapshot"}, answer: citing, result: answered("")},
	)
	ex := f.ask(t, "q", "", "")
	if ex.Outcome != Answered || ex.Route.Account != "acct-b" || len(f.engine.seen) != 2 {
		t.Fatalf("exchange %+v after %d turns", ex, len(f.engine.seen))
	}
	u, _ := LoadUsage(f.dir)
	if until, ok := u.LimitedUntil(haiku, f.now); !ok || !until.Equal(reset) {
		t.Fatalf("limit not remembered: %v %v", until, ok)
	}
	ex2 := f.ask(t, "again", "", "")
	if ex2.Route.Account != "acct-b" || len(f.engine.seen) != 3 {
		t.Fatalf("second question went to %q", ex2.Route.Account)
	}
	f.now = reset.Add(time.Minute)
	f.ask(t, "after reset", "", "")
	if f.engine.seen[3].Model != haiku.Model {
		t.Fatalf("did not return to the first route")
	}
}

func TestAllRoutesAtLimit(t *testing.T) {
	reset := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	f := newFixture(t, []Route{haiku}, stubTurn{result: EngineResult{Outcome: AtLimit, LimitResetsAt: &reset}})
	f.ask(t, "q", "", "")
	st := f.svc.Status()
	if st.State != "at_limit" || st.ResetsAt == nil || !st.ResetsAt.Equal(reset) {
		t.Fatalf("status = %+v", st)
	}
}

func TestLargerModelRerunsOnTheNextRoute(t *testing.T) {
	f := newFixture(t, []Route{haiku, sonnet}, stubTurn{answer: func([]string) string { return "short" }, result: answered("")})
	first := f.ask(t, "explain the route order", "", "")
	convs, _ := os.ReadDir(filepath.Join(f.dir, conversationsDir))
	conv := strings.TrimSuffix(convs[0].Name(), ".json")
	again := f.ask(t, "", conv, first.ID)
	if again.Route.Account != "acct-b" || again.Question != first.Question || again.RerunOf != first.ID {
		t.Fatalf("rerun = %+v", again)
	}
	if _, _, err := f.svc.Ask("", conv, again.ID); !errors.Is(err, ErrNoLarger) {
		t.Fatalf("err = %v, want ErrNoLarger", err)
	}
}

func TestFollowUpCarriesTextHistoryOnly(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{calls: []string{"snapshot"}, answer: citing, result: answered("")})
	ex := f.ask(t, "first", "", "")
	convs, _ := os.ReadDir(filepath.Join(f.dir, conversationsDir))
	conv := strings.TrimSuffix(convs[0].Name(), ".json")
	f.ask(t, "second", conv, "")
	p := f.engine.seen[1].Prompt
	if !strings.Contains(p, "Q: first") || !strings.Contains(p, "One loop is working") || strings.Contains(p, "schemaVersion") {
		t.Fatalf("prompt = %q", p)
	}
	_ = ex
}

func TestDailyCapAndOneAtATime(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{answer: func([]string) string { return "x" }, result: answered("")})
	cfg, _ := LoadConfig(f.dir)
	cfg.Caps.PerDay = 1
	if err := SaveConfig(f.dir, cfg, f.now); err != nil {
		t.Fatal(err)
	}
	f.ask(t, "one", "", "")
	if _, _, err := f.svc.Ask("two", "", ""); !errors.Is(err, ErrDailyCap) {
		t.Fatalf("err = %v, want ErrDailyCap", err)
	}
	f.svc.mu.Lock()
	f.svc.running = &runningTurn{conv: "x", done: make(chan struct{})}
	f.svc.mu.Unlock()
	if _, _, err := f.svc.Ask("three", "", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

func TestDontKeepWritesNoTranscript(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{answer: func([]string) string { return "x" }, result: answered("")})
	cfg, _ := LoadConfig(f.dir)
	cfg.Retention.DontKeep = true
	if err := f.svc.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	id, _, err := f.svc.Ask("q", "", "")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait(id)
	if _, err := os.Stat(filepath.Join(f.dir, conversationsDir, id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("transcript written: %v", err)
	}
	if _, err := f.svc.Conversation(id); err != nil {
		t.Fatalf("session copy missing: %v", err)
	}
}

func TestRetentionAndClear(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		c := Conversation{ID: fmt.Sprintf("%016x", i+1)}
		if err := s.Save(c); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-time.Duration(i*10) * 24 * time.Hour)
		_ = os.Chtimes(filepath.Join(dir, conversationsDir, c.ID+".json"), at, at)
	}
	removed, err := s.Prune(now, Retention{Days: 30, Conversations: 2})
	if err != nil || removed != 3 || s.Count() != 2 {
		t.Fatalf("removed %d left %d err %v", removed, s.Count(), err)
	}
	removed, _ = s.Prune(now, Retention{Days: 5, Conversations: 500})
	if removed != 1 || s.Count() != 1 {
		t.Fatalf("by age removed %d left %d", removed, s.Count())
	}
	if n, _ := s.Clear(); n != 1 || s.Count() != 0 {
		t.Fatalf("clear removed %d", n)
	}
	info, _ := os.Stat(filepath.Join(dir, conversationsDir))
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", info.Mode().Perm())
	}
}

func TestConfigBoundsAndVersion(t *testing.T) {
	dir := t.TempDir()
	c := DefaultConfig()
	if c.Caps != (Caps{ToolCalls: 8, Seconds: 120, PerDay: 60}) || c.Retention.Days != 30 || c.Retention.Conversations != 500 {
		t.Fatalf("defaults = %+v", c)
	}
	c.Routes = []Route{{Account: "a b", Model: "m"}}
	if c.Validate() == nil {
		t.Fatal("bad account accepted")
	}
	c.Routes = []Route{haiku}
	c.Caps.ToolCalls = 0
	if c.Validate() == nil {
		t.Fatal("zero cap accepted")
	}
	_ = os.WriteFile(filepath.Join(dir, configName), []byte(`{"version":99}`), 0o600)
	if _, err := LoadConfig(dir); !errors.Is(err, ErrConfigVersion) {
		t.Fatalf("err = %v", err)
	}
}

func TestBridgeRefusesWrongToken(t *testing.T) {
	b, err := OpenBridge(context.Background(), NewToolbox(fixtureReader{}, 8, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	srv := b.Server("/example/looptender")
	srv.Env = map[string]string{TokenVar: "wrong"}
	if _, err := callTools(srv, []string{"snapshot"}); err == nil {
		t.Fatal("wrong token was served")
	}
	if ids, err := callTools(b.Server("/example/looptender"), []string{"snapshot"}); err != nil || ids[0] != "call_1" {
		t.Fatalf("ids %v err %v", ids, err)
	}
}

func TestModelLabel(t *testing.T) {
	for in, want := range map[string]string{"claude-haiku-5-5": "Haiku 5.5", "haiku": "Haiku", "claude-sonnet-5-5": "Sonnet 5.5", "gpt-6-luna": "Gpt Luna 6"} {
		if got := ModelLabel(in); got != want {
			t.Errorf("ModelLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

type slowReader struct {
	fixtureReader
	gate chan struct{}
}

func (r slowReader) Snapshot(ctx context.Context) (json.RawMessage, error) {
	<-r.gate
	return r.fixtureReader.Snapshot(ctx)
}

func TestConcurrentCallsGetDistinctIDs(t *testing.T) {
	gate := make(chan struct{})
	tb := NewToolbox(slowReader{gate: gate}, 8, nil)
	var wg sync.WaitGroup
	results := make([]callResult, 2)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := "snapshot"
			if i == 1 {
				name = "decisions"
			}
			results[i] = tb.call(context.Background(), name, nil)
		}(i)
	}
	for tb.Attempts() < 2 {
		time.Sleep(time.Millisecond)
	}
	close(gate)
	wg.Wait()
	if results[0].callID == results[1].callID {
		t.Fatalf("both calls got %s", results[0].callID)
	}
	for _, c := range tb.Calls() {
		want := map[string]string{"snapshot": "snapshot", "decisions": "decisions"}[c.Tool]
		if c.Source != want || c.Failed {
			t.Fatalf("call %+v recorded the wrong source", c)
		}
	}
}

func TestStatusPrunesOldHistoryDaily(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{answer: func([]string) string { return "x" }, result: answered("")})
	f.ask(t, "old question", "", "")
	convs, _ := os.ReadDir(filepath.Join(f.dir, conversationsDir))
	path := filepath.Join(f.dir, conversationsDir, convs[0].Name())
	old := f.now.Add(-31 * 24 * time.Hour)
	_ = os.Chtimes(path, old, old)
	f.now = f.now.Add(2 * time.Hour)
	f.svc.Status()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a transcript older than 30 days survived a status read: %v", err)
	}
}

func TestLimitsPlanToolPutsWhatNeedsFixingFirst(t *testing.T) {
	tb := NewToolbox(fixtureReader{}, 8, nil)
	read := func(loop string) (names []string, text string) {
		r := tb.call(context.Background(), "limits_plan", map[string]string{"loop": loop})
		if r.isErr {
			t.Fatalf("limits_plan = %+v", r)
		}
		var got struct {
			Source string
			Data   struct {
				Loops []struct{ Name string }
			}
		}
		if err := json.Unmarshal([]byte(r.text), &got); err != nil || got.Source != "limits plan" {
			t.Fatalf("result = %s %v", r.text, err)
		}
		for _, l := range got.Data.Loops {
			names = append(names, l.Name)
		}
		return names, r.text
	}
	if got, _ := read(""); !slices.Equal(got, []string{"example-api", "example-docs"}) {
		t.Fatalf("order = %v", got)
	}
	got, text := read("Example docs")
	if !slices.Equal(got, []string{"example-docs"}) {
		t.Fatalf("one loop = %v", got)
	}
	if !strings.Contains(text, "The check at the limit decides.") || !strings.Contains(SystemPrompt(8), "from its basis field") {
		t.Fatalf("Ask is not told that the check decides: %s", text)
	}
	if _, text := read("example-absent"); !strings.Contains(text, `"found":false`) {
		t.Fatalf("absent loop = %s", text)
	}
}

func TestLimitsPlanToolSaysALoopIsOffInsteadOfMissing(t *testing.T) {
	tb := NewToolbox(fixtureReader{}, 8, nil)
	for _, c := range []struct{ loop, want string }{
		{"k3", `{"active":false,"found":true,"loop":{"key":"k3","name":"example-site","title":"Example site","state":"off"}}`},
		{"Example-Site", `{"active":false,"found":true,"loop":{"key":"k3","name":"example-site","title":"Example site","state":"off"}}`},
		{"example site", `{"active":false,"found":true,"loop":{"key":"k3","name":"example-site","title":"Example site","state":"off"}}`},
		{"example-none", `{"found":false,"loop":"example-none"}`},
	} {
		r := tb.call(context.Background(), "limits_plan", map[string]string{"loop": c.loop})
		var got struct{ Data json.RawMessage }
		if err := json.Unmarshal([]byte(r.text), &got); err != nil || r.isErr || string(got.Data) != c.want {
			t.Fatalf("%s = %s %v", c.loop, r.text, err)
		}
	}
}
