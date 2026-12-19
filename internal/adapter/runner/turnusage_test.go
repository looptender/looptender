//go:build unix

package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func n64(n int64) *int64 { return &n }

func countsOf(u *adapter.TurnUsage) []*int64 {
	return []*int64{u.Input, u.CachedInput, u.CacheWriteInput, u.Output, u.ReasoningOutput}
}

func sameCounts(got, want []*int64) bool {
	for i := range want {
		if (got[i] == nil) != (want[i] == nil) || got[i] != nil && *got[i] != *want[i] {
			return false
		}
	}
	return true
}

func TestCodexTurnUsageReadsOnlyTypedCounts(t *testing.T) {
	head := `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.started"}` + "\n"
	done := func(usage string) string { return head + `{"type":"turn.completed","usage":` + usage + `}` }
	cases := []struct {
		name   string
		events string
		want   []*int64
	}{
		{"every count", codexWithHookWarning, []*int64{n64(21000), n64(13000), n64(0), n64(5), n64(0)}},
		{"input and output only", codexOK, []*int64{n64(10), nil, nil, n64(2), nil}},
		{"no usage object", head + `{"type":"turn.completed"}`, nil},
		{"usage is not an object", done(`"many"`), nil},
		{"usage is null", done(`null`), nil},
		{"empty object", done(`{}`), nil},
		{"unknown keys only", done(`{"total_tokens":12}`), nil},
		{"negative", done(`{"input_tokens":-1,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"fraction", done(`{"input_tokens":1.5,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"exponent", done(`{"input_tokens":1e3,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"string", done(`{"input_tokens":"10","output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"null count", done(`{"input_tokens":null,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"leading zero", done(`{"input_tokens":012,"output_tokens":3}`), nil},
		{"at the bound", done(`{"input_tokens":10000000000}`), []*int64{n64(MaxTurnTokens), nil, nil, nil, nil}},
		{"over the bound", done(`{"input_tokens":10000000001,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"far over int64", done(`{"input_tokens":99999999999999999999999,"output_tokens":3}`), []*int64{nil, nil, nil, n64(3), nil}},
		{"failed turn", codexFailedCoded, nil},
		{"the last turn.completed wins", done(`{"input_tokens":7}`) + "\n" + `{"type":"turn.completed"}`, nil},
	}
	for _, c := range cases {
		o := ParseCodexEvents([]byte(c.events))
		switch {
		case c.want == nil && o.Usage != nil:
			t.Errorf("%s: read %+v, want no reading", c.name, *o.Usage)
		case c.want != nil && (o.Usage == nil || !sameCounts(countsOf(o.Usage), c.want)):
			t.Errorf("%s: read %+v, want %v", c.name, o.Usage, c.want)
		}
		if c.want != nil && !o.Completed {
			t.Errorf("%s: the turn no longer reads as completed", c.name)
		}
	}
	plain, odd := ParseCodexEvents([]byte(head+`{"type":"turn.completed"}`)), ParseCodexEvents([]byte(done(`["x"]`)))
	if plain.Completed != odd.Completed || plain.Failed != odd.Failed || plain.Class != odd.Class || plain.ThreadID != odd.ThreadID || plain.Evidence != odd.Evidence {
		t.Errorf("a malformed usage value changed the turn: %+v against %+v", odd, plain)
	}
}

func writeTurn(t *testing.T, dir, key, started, stdout string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"run.json": `{"stopKey":"` + key + `","pid":1,"startedAt":"` + started + `","argv0":"absent","liveness":"lock"}`,
		"exit":     "0\n",
		"stdout":   stdout,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLatestTurnUsageNamesTheTurn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "target")
	c := NewCodex(config.Codex{CLI: "absent"}, dir)
	if _, ok := c.LatestTurnUsage(); ok {
		t.Fatal("a target that never ran reported usage")
	}
	writeTurn(t, dir, "examplestopkey1", "2026-11-09T10:00:00Z", codexWithHookWarning)
	first, ok := c.LatestTurnUsage()
	again, ok2 := c.LatestTurnUsage()
	if !ok || !ok2 || first.ID == "" || first.ID != again.ID || *first.Input != 21000 {
		t.Fatalf("%+v %v / %+v %v", first, ok, again, ok2)
	}
	if strings.Contains(first.ID, "examplestopkey1") {
		t.Fatalf("the identity %q carries the stop key", first.ID)
	}
	writeTurn(t, dir, "examplestopkey2", "2026-11-09T11:00:00Z", codexWithHookWarning)
	if next, ok := c.LatestTurnUsage(); !ok || next.ID == first.ID {
		t.Fatalf("a later turn with the same output was named as the first: %q", next.ID)
	}
	writeTurn(t, dir, "examplestopkey3", "2026-11-09T12:00:00Z", codexFailedProse)
	if u, ok := c.LatestTurnUsage(); ok {
		t.Fatalf("a turn that reported no usage gave %+v", u)
	}
}

func TestClaudeReportsNoTurnUsage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "target")
	writeTurn(t, dir, "examplestopkey1", "2026-11-09T10:00:00Z",
		`{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","usage":{"input_tokens":10,"output_tokens":2}}`)
	c := NewClaude(config.Claude{CLI: "absent"}, dir)
	if u, ok := c.LatestTurnUsage(); ok {
		t.Fatalf("read %+v", u)
	}
	if claudeSpec.Read(Status{Phase: Finished, Stdout: []byte(`{"type":"result","usage":{"input_tokens":10}}`)}).Usage != nil {
		t.Fatal("the Claude Code reader set a usage reading")
	}
}

func codexTurnEvents(sessionID, usageJSON string) string {
	return fmt.Sprintf("{\"type\":\"thread.started\",\"thread_id\":%q}\n{\"type\":\"turn.started\"}\n{\"type\":\"turn.completed\",\"usage\":%s}\n", sessionID, usageJSON)
}

func TestCodexCumulativeTurnUsageDeltas(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "target")
	c := NewCodex(config.Codex{CLI: "absent"}, dir)
	const sessA = "00000000-0000-7000-8000-0000000000a1"
	const sessB = "00000000-0000-7000-8000-0000000000b2"

	steps := []struct {
		name      string
		key       string
		started   string
		sessionID string
		usageJSON string
		wantOK    bool
		want      []*int64
	}{
		{
			name:      "first turn of session A",
			key:       "examplekey1",
			started:   "2026-12-19T10:00:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":100,"cached_input_tokens":20,"output_tokens":10,"reasoning_output_tokens":46052}`,
			wantOK:    true,
			want:      []*int64{n64(100), n64(20), nil, n64(10), n64(46052)},
		},
		{
			name:      "second turn of session A grows cumulatively",
			key:       "examplekey2",
			started:   "2026-12-19T10:10:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":250,"cached_input_tokens":120,"output_tokens":30,"reasoning_output_tokens":46052}`,
			wantOK:    true,
			want:      []*int64{n64(150), n64(100), nil, n64(20), n64(0)},
		},
		{
			name:      "third turn of session A repeats identical cumulative totals",
			key:       "examplekey3",
			started:   "2026-12-19T10:20:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":250,"cached_input_tokens":120,"output_tokens":30,"reasoning_output_tokens":46052}`,
			wantOK:    true,
			want:      []*int64{n64(0), n64(0), nil, n64(0), n64(0)},
		},
		{
			name:      "omitted field preserves prior watermark",
			key:       "examplekey4",
			started:   "2026-12-19T10:30:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":300,"output_tokens":40}`,
			wantOK:    true,
			want:      []*int64{n64(50), nil, nil, n64(10), nil},
		},
		{
			name:      "reappearing field diffs against preserved watermark",
			key:       "examplekey5",
			started:   "2026-12-19T10:40:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":350,"cached_input_tokens":160,"cache_write_input_tokens":15,"output_tokens":50,"reasoning_output_tokens":46100}`,
			wantOK:    true,
			want:      []*int64{n64(50), n64(40), n64(15), n64(10), n64(48)},
		},
		{
			name:      "partial counter drop excludes dropped field without negative count",
			key:       "examplekey6",
			started:   "2026-12-19T10:50:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":400,"cached_input_tokens":50,"output_tokens":60}`,
			wantOK:    true,
			want:      []*int64{n64(50), nil, nil, n64(10), nil},
		},
		{
			name:      "after partial drop next turn diffs from reset watermark",
			key:       "examplekey7",
			started:   "2026-12-19T11:00:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":420,"cached_input_tokens":75,"output_tokens":65}`,
			wantOK:    true,
			want:      []*int64{n64(20), n64(25), nil, n64(5), nil},
		},
		{
			name:      "full counter drop excludes the whole turn and resets watermark",
			key:       "examplekey8",
			started:   "2026-12-19T11:10:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":10,"cached_input_tokens":5,"output_tokens":2}`,
			wantOK:    false,
		},
		{
			name:      "turn after full drop diffs from the reset baseline",
			key:       "examplekey9",
			started:   "2026-12-19T11:20:00Z",
			sessionID: sessA,
			usageJSON: `{"input_tokens":35,"cached_input_tokens":20,"output_tokens":7}`,
			wantOK:    true,
			want:      []*int64{n64(25), n64(15), nil, n64(5), nil},
		},
		{
			name:      "new session resets watermark and emits first turn raw counts",
			key:       "examplekey10",
			started:   "2026-12-19T11:30:00Z",
			sessionID: sessB,
			usageJSON: `{"input_tokens":80,"cached_input_tokens":10,"output_tokens":4}`,
			wantOK:    true,
			want:      []*int64{n64(80), n64(10), nil, n64(4), nil},
		},
	}

	var daily state.File
	for i, step := range steps {
		writeTurn(t, dir, step.key, step.started, codexTurnEvents(step.sessionID, step.usageJSON))
		got, ok := c.LatestTurnUsage()
		if ok != step.wantOK {
			t.Fatalf("%s: got ok=%v (%+v), want %v", step.name, ok, got, step.wantOK)
		}
		if step.wantOK && !sameCounts(countsOf(&got), step.want) {
			t.Fatalf("%s: got %+v, want %v", step.name, got, step.want)
		}
		again, ok2 := c.LatestTurnUsage()
		if ok2 != ok || (ok && (again.ID != got.ID || !sameCounts(countsOf(&again), countsOf(&got)))) {
			t.Fatalf("%s: repeat read not idempotent: first=(%+v, %v), second=(%+v, %v)", step.name, got, ok, again, ok2)
		}
		if i < 3 && ok {
			daily.NoteTurnUsage("primary", state.TurnUsageReading{
				Turn:            got.ID,
				Input:           got.Input,
				CachedInput:     got.CachedInput,
				CacheWriteInput: got.CacheWriteInput,
				Output:          got.Output,
				ReasoningOutput: got.ReasoningOutput,
			})
		}
	}

	if daily.TurnUsage == nil || len(daily.TurnUsage.Days) != 1 {
		t.Fatalf("expected one daily bucket, got %+v", daily.TurnUsage)
	}
	day := daily.TurnUsage.Days[0]
	if day.Turns != 3 || day.Input.Tokens != 250 || day.CachedInput.Tokens != 120 || day.Output.Tokens != 30 || day.ReasoningOutput.Tokens != 46052 {
		t.Fatalf("first three turns should sum to 250/120/30/46052, got %+v", day)
	}

	fi, err := os.Stat(filepath.Join(dir, turnUsageWatermarkFile))
	if err != nil {
		t.Fatalf("watermark file missing: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("watermark file mode = %#o, want 0600", perm)
	}
}

func TestCodexCorruptWatermarkFallsBackCleanly(t *testing.T) {
	const sess = "00000000-0000-7000-8000-0000000000c9"
	cases := []struct {
		name    string
		content string
	}{
		{"invalid json", "{not-json"},
		{"wrong version", `{"version":99,"sessionId":"` + sess + `","lastTurnId":"old","lastRaw":{"input":999999}}`},
		{"negative raw count", `{"version":1,"sessionId":"` + sess + `","lastTurnId":"old","lastRaw":{"input":-5}}`},
		{"overbound raw count", `{"version":1,"sessionId":"` + sess + `","lastTurnId":"old","lastRaw":{"input":10000000001}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "target")
			c := NewCodex(config.Codex{CLI: "absent"}, dir)
			writeTurn(t, dir, "examplekey1", "2026-12-19T12:00:00Z", codexTurnEvents(sess, `{"input_tokens":120,"output_tokens":8}`))
			if err := os.WriteFile(filepath.Join(dir, turnUsageWatermarkFile), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, ok := c.LatestTurnUsage()
			if !ok || !sameCounts(countsOf(&got), []*int64{n64(120), nil, nil, n64(8), nil}) {
				t.Fatalf("got (%+v, %v), want (120/8, true)", got, ok)
			}
			b, err := os.ReadFile(filepath.Join(dir, turnUsageWatermarkFile))
			if err != nil {
				t.Fatal(err)
			}
			var wm turnUsageWatermark
			if err := json.Unmarshal(b, &wm); err != nil || wm.Version != turnUsageWatermarkVersion || wm.SessionID != sess {
				t.Fatalf("watermark not repaired: %q err=%v", string(b), err)
			}
		})
	}
}

func TestCodexMidSessionUpgradeSeedsWatermark(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "target")
	const sess = "00000000-0000-7000-8000-0000000000d4"
	out := filepath.Join(root, "events")
	c := NewCodex(config.Codex{CLI: fakeCLI(t, "cat > /dev/null; cat "+out), Workdir: root}, dir)
	if err := c.dir.SaveSession(sess); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(out, []byte(codexTurnEvents(sess, `{"input_tokens":482700000,"cached_input_tokens":450000000,"output_tokens":90000,"reasoning_output_tokens":46052}`)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background(), "continue", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	if u, ok := c.LatestTurnUsage(); ok {
		t.Fatalf("first resumed turn after upgrade should seed watermark without emitting historical blob, got %+v", u)
	}
	if u, ok := c.LatestTurnUsage(); ok {
		t.Fatalf("repeat read of seeded turn should remain empty, got %+v", u)
	}

	if err := os.WriteFile(out, []byte(codexTurnEvents(sess, `{"input_tokens":485800000,"cached_input_tokens":452900000,"output_tokens":91200,"reasoning_output_tokens":46052}`)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background(), "continue again", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	got, ok := c.LatestTurnUsage()
	want := []*int64{n64(3_100_000), n64(2_900_000), nil, n64(1_200), n64(0)}
	if !ok || !sameCounts(countsOf(&got), want) {
		t.Fatalf("next resumed turn after seeding got (%+v, %v), want %v", got, ok, want)
	}
}

func TestCodexObserveDoesNotWriteTurnUsageWatermark(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "target")
	c := NewCodex(config.Codex{CLI: "absent"}, dir)
	writeTurn(t, dir, "examplekey1", "2026-12-19T10:00:00Z", codexWithHookWarning)
	if _, err := c.Observe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, turnUsageWatermarkFile)); !os.IsNotExist(err) {
		t.Fatalf("Observe should not write watermark file, stat err=%v", err)
	}
}
