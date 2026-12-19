package runner

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func f64(v float64) *float64 { return &v }

func TestSanitizeCostUSD(t *testing.T) {
	cases := []struct {
		name string
		in   *float64
		want *float64
	}{
		{"nil", nil, nil},
		{"zero", f64(0), f64(0)},
		{"typical", f64(0.1234), f64(0.1234)},
		{"at cap", f64(MaxTurnCostUSD), f64(MaxTurnCostUSD)},
		{"over cap", f64(MaxTurnCostUSD + 0.01), nil},
		{"negative", f64(-0.01), nil},
		{"nan", f64(math.NaN()), nil},
		{"pos inf", f64(math.Inf(1)), nil},
		{"neg inf", f64(math.Inf(-1)), nil},
	}
	for _, tc := range cases {
		got := SanitizeCostUSD(tc.in)
		switch {
		case tc.want == nil && got != nil:
			t.Errorf("%s: got %v, want nil", tc.name, *got)
		case tc.want != nil && (got == nil || *got != *tc.want):
			t.Errorf("%s: got %v, want %v", tc.name, got, *tc.want)
		}
	}
}

func TestClaudeResultTurnUsageExtraction(t *testing.T) {
	cases := []struct {
		name      string
		stdout    string
		wantNil   bool
		wantIn    *int64
		wantCache *int64
		wantWrite *int64
		wantOut   *int64
		wantCost  *float64
	}{
		{
			name:      "tokens and cost",
			stdout:    `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","total_cost_usd":0.425,"usage":{"input_tokens":1200,"cache_read_input_tokens":800,"cache_creation_input_tokens":150,"output_tokens":340}}`,
			wantIn:    i64p(1200),
			wantCache: i64p(800),
			wantWrite: i64p(150),
			wantOut:   i64p(340),
			wantCost:  f64(0.425),
		},
		{
			name:     "cost only",
			stdout:   `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.05}`,
			wantCost: f64(0.05),
		},
		{
			name:    "tokens only without cost",
			stdout:  `{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":50,"output_tokens":12}}`,
			wantIn:  i64p(50),
			wantOut: i64p(12),
		},
		{
			name:   "negative and over-cap cost ignored",
			stdout: `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":-1.5,"usage":{"input_tokens":10}}`,
			wantIn: i64p(10),
		},
		{
			name:    "over-cap cost only returns nil",
			stdout:  `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":1000001}`,
			wantNil: true,
		},
		{
			name:    "string cost and malformed tokens ignored",
			stdout:  `{"type":"result","subtype":"success","is_error":false,"total_cost_usd":"0.5","usage":{"input_tokens":"10","output_tokens":-2,"cache_read_input_tokens":1.5}}`,
			wantNil: true,
		},
		{
			name:    "missing usage and cost returns nil",
			stdout:  `{"type":"result","subtype":"success","is_error":false}`,
			wantNil: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := ParseClaudeResult([]byte(tc.stdout))
			if !ok {
				t.Fatalf("ParseClaudeResult returned ok=false")
			}
			got := r.TurnUsage()
			if tc.wantNil {
				if got != nil {
					t.Fatalf("got %+v, want nil", *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("got nil, want non-nil")
			}
			checkInt64Ptr(t, "Input", got.Input, tc.wantIn)
			checkInt64Ptr(t, "CachedInput", got.CachedInput, tc.wantCache)
			checkInt64Ptr(t, "CacheWriteInput", got.CacheWriteInput, tc.wantWrite)
			checkInt64Ptr(t, "Output", got.Output, tc.wantOut)
			checkInt64Ptr(t, "ReasoningOutput", got.ReasoningOutput, nil)
			if tc.wantCost == nil {
				if got.CostUSD != nil {
					t.Errorf("CostUSD = %v, want nil", *got.CostUSD)
				}
			} else if got.CostUSD == nil || *got.CostUSD != *tc.wantCost {
				t.Errorf("CostUSD = %v, want %v", got.CostUSD, *tc.wantCost)
			}
		})
	}
}

func TestHeadlessLatestLedgerTurnUsageClaudeAndCodex(t *testing.T) {
	writeFinished := func(t *testing.T, dir, key, started, stdout string) {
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

	claudeDir := filepath.Join(t.TempDir(), "claude")
	writeFinished(t, claudeDir, "examplekey-claude-1", "2026-12-19T10:00:00Z",
		`{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","total_cost_usd":0.18,"usage":{"input_tokens":500,"cache_read_input_tokens":200,"cache_creation_input_tokens":40,"output_tokens":90}}`)
	c := NewClaude(config.Claude{CLI: "absent"}, claudeDir)
	u, ok := c.LatestLedgerTurnUsage()
	if !ok {
		t.Fatal("expected Claude LatestLedgerTurnUsage to return ok=true")
	}
	if u.ID == "" || strings.Contains(u.ID, "examplekey-claude-1") {
		t.Fatalf("unexpected opaque turn ID: %q", u.ID)
	}
	checkInt64Ptr(t, "Input", u.Input, i64p(500))
	checkInt64Ptr(t, "CachedInput", u.CachedInput, i64p(200))
	checkInt64Ptr(t, "CacheWriteInput", u.CacheWriteInput, i64p(40))
	checkInt64Ptr(t, "Output", u.Output, i64p(90))
	if u.CostUSD == nil || *u.CostUSD != 0.18 {
		t.Fatalf("CostUSD = %v, want 0.18", u.CostUSD)
	}

	codexDir := filepath.Join(t.TempDir(), "codex")
	writeFinished(t, codexDir, "examplekey-codex-1", "2026-12-19T10:00:00Z",
		`{"type":"thread.started","thread_id":"00000000-0000-7000-8000-0000000000a1"}`+"\n"+
			`{"type":"turn.started"}`+"\n"+
			`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":25,"output_tokens":15}}`+"\n")
	x := NewCodex(config.Codex{CLI: "absent"}, codexDir)
	xu, ok := x.LatestLedgerTurnUsage()
	if !ok {
		t.Fatal("expected Codex LatestLedgerTurnUsage to return ok=true")
	}
	if xu.CostUSD != nil {
		t.Fatalf("Codex CostUSD = %v, want nil", *xu.CostUSD)
	}
	checkInt64Ptr(t, "Codex Input", xu.Input, i64p(100))
	checkInt64Ptr(t, "Codex CachedInput", xu.CachedInput, i64p(25))
	checkInt64Ptr(t, "Codex Output", xu.Output, i64p(15))
}

func i64p(n int64) *int64 { return &n }

func checkInt64Ptr(t *testing.T, name string, got, want *int64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("%s = %d, want nil", name, *got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Errorf("%s = %v, want %d", name, got, *want)
	}
}
