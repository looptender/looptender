package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// State format 10 is one step for the state.json fields of #788 (the
// context's handoffProposed), #807 (per-route returns and returnProbes),
// #799 (queuedError) and #805 (childHashesKeyed). A format-9 state.json,
// which has none of them, loads with each absent and its other fields kept;
// once a format-10 build sets them, they survive a save and a load together.
func TestFormat9StateGainsTheFormat10Fields(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
	format9 := `{"activeTarget":"fallback-example","reprompts":2,"lastWakeAt":"2030-01-01T08:00:00Z","context":{}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(format9), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f.QueuedError != nil || f.ChildHashesKeyed || f.Returns != nil || f.ReturnProbes != nil || (f.Context != nil && f.Context.HandoffProposed != nil) {
		t.Fatalf("a format-9 file loaded format-10 fields: %+v", f)
	}
	if f.ActiveTarget != "fallback-example" || f.Reprompts != 2 || !f.LastSendAttemptAt.Equal(at.Add(-time.Hour)) {
		t.Fatalf("format-9 fields lost: %+v", f)
	}
	if f.Context == nil {
		f.Context = &ContextRecord{}
	}
	f.Context.HandoffProposed = &ContextHandoff{Threshold: 150000, UsedTokens: 151000, At: at}
	f.Returns = map[string]ReturnRecord{"primary": {LeftAt: at, ResetsAt: at.Add(time.Hour)}}
	f.ReturnProbes = []time.Time{at}
	f.QueuedError = &QueuedError{Target: "fallback-example", Since: at}
	f.ChildHashesKeyed = true
	if err := Save(dir, f); err != nil {
		t.Fatal(err)
	}
	g, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if g.Context == nil || g.Context.HandoffProposed == nil || g.Context.HandoffProposed.Threshold != 150000 ||
		!g.Returns["primary"].LeftAt.Equal(at) || len(g.ReturnProbes) != 1 ||
		g.QueuedError == nil || !g.ChildHashesKeyed || g.QueuedError.Target != "fallback-example" || !g.QueuedError.Since.Equal(at) ||
		g.ActiveTarget != "fallback-example" || g.Reprompts != 2 {
		t.Fatalf("format-10 fields did not survive a save and load: %+v", g)
	}
}
