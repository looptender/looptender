package supervise

import (
	"bytes"
	"context"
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
)

type shapeFake struct {
	*fakeAdapter
	lastID string
	shapes []adapter.UnrecognizedShape
}

func (f *shapeFake) LastTurn() (string, bool) {
	if f.lastID == "" {
		return "", true
	}
	return f.lastID, true
}

func (f *shapeFake) UnrecognizedShapes() []adapter.UnrecognizedShape {
	return append([]adapter.UnrecognizedShape(nil), f.shapes...)
}

func writeFinishedRunnerTurn(t *testing.T, dir, stdout, exit string, started time.Time) {
	t.Helper()
	rec := `{"pid":1,"stopKey":"k","startedAt":"` + started.UTC().Format(time.RFC3339) + `","argv0":"absent"}`
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(stdout), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "exit"), []byte(exit+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUnrecognizedShapesDryRunAndDedupe(t *testing.T) {
	w := newWorld(t, true, false)
	f := &shapeFake{
		fakeAdapter: w.primary(decide.Observation{State: decide.Idle}),
		lastID:      "turn-shape-1",
		shapes: []adapter.UnrecognizedShape{
			{Source: "claude_result", Kind: "enum_value", Key: "stop_reason:future_pause"},
			{Source: "claude_result", Kind: "error_code", Key: "api_error:sk-ant-api03-exampleSecret123456"},
			{Source: "codex_events", Kind: "event_type", Key: "raw prose with spaces and secret prompt"},
		},
	}

	dry := w.opts(t0)
	dry.DryRun = true
	dry.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	if _, err := Tick(context.Background(), w.cfg, dry); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.UnrecognizedShapesFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s: %v", state.UnrecognizedShapesFileName, err)
	}

	for i := range 2 {
		o := w.opts(t0.Add(time.Duration(i+1) * 40 * time.Minute))
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}

	got, ok := state.LoadUnrecognizedShapes(w.dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes returned ok=false")
	}
	if got.TotalCount != 3 || len(got.Shapes) != 3 {
		t.Fatalf("TotalCount=%d len(Shapes)=%d, want 3, 3", got.TotalCount, len(got.Shapes))
	}
	raw, err := os.ReadFile(filepath.Join(w.dir, state.UnrecognizedShapesFileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-ant-api03", "raw prose"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("sidecar leaked unsanitized string %q", secret)
		}
	}
}

func TestUnrecognizedShapesRunnerClassificationStaysUnknown(t *testing.T) {
	w := newWorld(t, true, true)
	turnDir := filepath.Join(w.dir, "claude-turn")
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFinishedRunnerTurn(t, turnDir,
		`{"type":"result","subtype":"future_subtype","is_error":true,"session_id":"00000000-0000-4000-8000-000000000010","stop_reason":"future_stop","api_error":"future_api_err"}`,
		"1", t0.Add(-time.Minute))
	claude := runner.NewClaude(config.Claude{CLI: "absent"}, turnDir)

	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return claude, nil }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.ErrorClass != string(decide.ErrUnknown) {
		t.Fatalf("ErrorClass = %q, want %q", res.ErrorClass, decide.ErrUnknown)
	}
	if res.Handoff != nil {
		t.Fatalf("unrecognized error triggered failover: %+v", res.Handoff)
	}

	codexDir := filepath.Join(w.dir, "codex-turn")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFinishedRunnerTurn(t, codexDir,
		`{"type":"thread.started","thread_id":"00000000-0000-4000-8000-000000000011"}`+"\n"+
			`{"type":"future.codex_event"}`+"\n"+
			`{"type":"turn.failed","error":{"code":"future_codex_code","type":"future_codex_type"}}`,
		"1", t0.Add(time.Minute))
	codex := runner.NewCodex(config.Codex{CLI: "absent"}, codexDir)

	o2 := w.opts(t0.Add(2 * time.Minute))
	o2.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return codex, nil }
	res2, err := Tick(context.Background(), w.cfg, o2)
	if err != nil {
		t.Fatal(err)
	}
	if res2.ErrorClass != string(decide.ErrUnknown) {
		t.Fatalf("codex ErrorClass = %q, want %q", res2.ErrorClass, decide.ErrUnknown)
	}
	if res2.Handoff != nil {
		t.Fatalf("codex unrecognized error triggered failover: %+v", res2.Handoff)
	}

	got, ok := state.LoadUnrecognizedShapes(w.dir)
	if !ok {
		t.Fatalf("LoadUnrecognizedShapes returned ok=false")
	}
	if got.TotalCount != 6 {
		t.Fatalf("TotalCount = %d, want 6 (shapes=%+v)", got.TotalCount, got.Shapes)
	}
}

func TestUnrecognizedShapesWriteErrorWarnsOnly(t *testing.T) {
	w := newWorld(t, true, false)
	if err := os.WriteFile(filepath.Join(w.dir, state.UnrecognizedShapesFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &shapeFake{
		fakeAdapter: w.primary(decide.Observation{State: decide.Idle}),
		lastID:      "turn-corrupt-1",
		shapes: []adapter.UnrecognizedShape{
			{Source: "claude_result", Kind: "enum_value", Key: "subtype:future_mode"},
		},
	}
	o := w.opts(t0)
	o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return f, nil }
	res, err := Tick(context.Background(), w.cfg, o)
	if err != nil {
		t.Fatalf("Tick failed on corrupt sidecar: %v", err)
	}
	var warned bool
	for _, msg := range res.Warnings {
		if strings.Contains(msg, "unrecognized shapes") {
			warned = true
			break
		}
	}
	if !warned {
		t.Fatalf("expected warning about unrecognized shapes, got warnings: %v", res.Warnings)
	}
}
