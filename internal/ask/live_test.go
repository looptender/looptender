package ask

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testhome"
)

type liveReader struct{ snapshot json.RawMessage }

func (r liveReader) Snapshot(context.Context) (json.RawMessage, error) { return r.snapshot, nil }
func (liveReader) MemoryIndex(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"name":"example memory","notes":[{"id":"example-route-order","title":"Route order for example loops","description":"decided: Opus first, Sonnet as fallback"}]}`), nil
}
func (liveReader) MemoryRecall(_ context.Context, q string) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"query": q, "matches": []any{map[string]string{"id": "example-route-order", "title": "Route order for example loops", "line": "Owner 2026-12-01: Opus first, Sonnet as fallback, never a smaller model for code."}}})
}
func (liveReader) LimitsPlan(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (liveReader) MemoryDue(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"due":[],"upcoming":[]}`), nil
}
func (liveReader) MemoryDecisions(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"items":[{"id":"example-route-order","title":"Route order for example loops","date":"2026-12-01"}]}`), nil
}
func (liveReader) MemoryRecord(_ context.Context, id string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"id": id, "claim": "Opus first, Sonnet as fallback, never a smaller model for code.", "decidedAt": "2026-12-01", "supersedes": "example-route-order-v1"})
}

type recordingEngine struct {
	Engine
	loaded [][]string
}

func (r *recordingEngine) Run(ctx context.Context, t EngineTurn) EngineResult {
	res := r.Engine.Run(ctx, t)
	r.loaded = append(r.loaded, res.LoadedTools)
	return res
}

func TestLiveClaudeTurn(t *testing.T) {
	binary := os.Getenv("LOOPTENDER_ASK_LIVE_BINARY")
	if binary == "" {
		t.Skip("set LOOPTENDER_ASK_LIVE_BINARY to a looptender build to run one real Claude Code turn")
	}
	testhome.UseDevice(t)
	snap, err := os.ReadFile(filepath.Join("testdata", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "ask")
	cfg := DefaultConfig()
	cfg.Routes = []Route{{Account: "live", Model: "claude-haiku-5-5", Effort: "low"}}
	if err := SaveConfig(dir, cfg, time.Now()); err != nil {
		t.Fatal(err)
	}
	accounts := func(string) (Account, error) {
		return Account{ID: "live", Label: "Live", Provider: "claude-code", Env: os.Environ()}, nil
	}
	eng := &recordingEngine{Engine: Claude{}}
	svc := NewService(dir, Engines{"claude-code": eng}, liveReader{snapshot: snap}, accounts, binary, nil)
	for _, q := range []string{"What needs me right now?", "What did we decide about the route order for example loops?"} {
		conv, exID, err := svc.Ask(q, "", "")
		if err != nil {
			t.Fatal(err)
		}
		svc.Wait(conv)
		c, _ := svc.Conversation(conv)
		ex, _ := findExchange(c, exID)
		out, _ := json.MarshalIndent(ex, "", "  ")
		t.Logf("%s\nloaded tools: %v", out, eng.loaded[len(eng.loaded)-1])
		if !OnlyAskTools(eng.loaded[len(eng.loaded)-1]) {
			t.Errorf("turn loaded tools other than Ask's")
		}
		if ex.Outcome != Answered || ex.Answer == nil || len(ex.Answer.Sources) == 0 {
			t.Errorf("question %q: outcome %q, sources %v", q, ex.Outcome, ex.Answer)
		}
	}
}
