package state

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func i64p(v int64) *int64     { return &v }
func f64p(v float64) *float64 { return &v }

func TestProbeHistoryRecordSaveLoadAndRingCap(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)

	if err := RecordProbeHistory(dir, ProbeHistoryRecord{
		At:         base,
		Candidate:  "claude-main",
		Tier:       "scheduled",
		Kind:       "claude",
		Model:      "claude-sonnet-4-6",
		OK:         true,
		LatencyMs:  240,
		Input:      i64p(100),
		Output:     i64p(10),
		CacheRead:  i64p(30),
		CacheWrite: i64p(5),
		Reasoning:  i64p(2),
		CostUSD:    f64p(0.0025),
	}); err != nil {
		t.Fatalf("record 1: %v", err)
	}
	if err := RecordProbeHistory(dir, ProbeHistoryRecord{
		At:         base.Add(time.Minute),
		Candidate:  "acp-backup",
		Tier:       "exact",
		Kind:       "acp",
		OK:         false,
		LatencyMs:  85,
		ErrorClass: "rate_limit",
	}); err != nil {
		t.Fatalf("record 2: %v", err)
	}
	if err := RecordProbeHistory(dir, ProbeHistoryRecord{
		At:        base.Add(2 * time.Minute),
		Candidate: "codex-backup",
		Tier:      "manual",
		Kind:      "codex",
		Model:     "gpt-5.4",
		OK:        true,
		LatencyMs: 310,
		Input:     i64p(50),
		Output:    i64p(8),
	}); err != nil {
		t.Fatalf("record 3: %v", err)
	}

	got, ok := LoadProbeHistory(dir)
	if !ok {
		t.Fatalf("LoadProbeHistory returned ok=false")
	}
	if got.Version != ProbeHistoryVersion || got.TotalProbes != 3 || got.OKProbes != 2 || got.FailedProbes != 1 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if got.ByTier["scheduled"] != 1 || got.ByTier["exact"] != 1 || got.ByTier["manual"] != 1 {
		t.Fatalf("unexpected ByTier: %+v", got.ByTier)
	}
	if got.ByKind["claude"] != 1 || got.ByKind["acp"] != 1 || got.ByKind["codex"] != 1 {
		t.Fatalf("unexpected ByKind: %+v", got.ByKind)
	}
	if got.ProbesWithUsage != 2 || got.ProbesWithoutUsage != 1 || got.ProbesWithCost != 1 {
		t.Fatalf("unexpected coverage counters: %+v", got)
	}
	if got.Tokens.Input != 150 || got.Tokens.Output != 18 || got.Tokens.CacheRead != 30 || got.Tokens.CacheWrite != 5 || got.Tokens.Reasoning != 2 || got.Tokens.Total != 205 {
		t.Fatalf("unexpected token totals: %+v", got.Tokens)
	}
	if math.Abs(got.TotalCostUSD-0.0025) > 1e-9 {
		t.Fatalf("unexpected TotalCostUSD: %v", got.TotalCostUSD)
	}
	if len(got.Recent) != 3 {
		t.Fatalf("expected 3 recent entries, got %d", len(got.Recent))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, ProbeHistoryFileName))
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
		}
	}

	var h ProbeHistory
	for i := 0; i < ProbeHistoryMaxRecent+10; i++ {
		h.Record(ProbeHistoryRecord{
			At:        base.Add(time.Duration(i) * time.Second),
			Candidate: "cand-example",
			Tier:      "scheduled",
			Kind:      "claude",
			OK:        true,
			LatencyMs: int64(i),
		})
	}
	if h.TotalProbes != ProbeHistoryMaxRecent+10 {
		t.Fatalf("expected TotalProbes=%d, got %d", ProbeHistoryMaxRecent+10, h.TotalProbes)
	}
	if len(h.Recent) != ProbeHistoryMaxRecent {
		t.Fatalf("expected Recent capped at %d, got %d", ProbeHistoryMaxRecent, len(h.Recent))
	}
	if h.Recent[0].LatencyMs != 10 {
		t.Fatalf("expected oldest retained entry LatencyMs=10, got %d", h.Recent[0].LatencyMs)
	}
}

func TestProbeHistorySanitizesSecretsAndPaths(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)

	if err := RecordProbeHistory(dir, ProbeHistoryRecord{
		At:         at,
		Candidate:  "/Users/alice/private/secret-loop",
		Tier:       "manual",
		Kind:       "/usr/local/bin/my-probe",
		Model:      "sk-ant-api03-1234567890abcdef1234567890",
		OK:         false,
		LatencyMs:  -5,
		ErrorClass: "https://example.com/secret?token=abc",
		Input:      i64p(-10),
		CostUSD:    f64p(math.NaN()),
	}); err != nil {
		t.Fatalf("record: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ProbeHistoryFileName))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(raw)
	for _, forbidden := range []string{"/Users/alice", "/usr/local/bin", "sk-ant-api03", "example.com"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("probe-history.json leaked %q: %s", forbidden, text)
		}
	}
	got, ok := LoadProbeHistory(dir)
	if !ok || len(got.Recent) != 1 {
		t.Fatalf("expected valid sanitized probe history, ok=%v got=%+v", ok, got)
	}
	e := got.Recent[0]
	if !strings.HasPrefix(e.Candidate, "redacted:") || !strings.HasPrefix(e.Model, "redacted:") {
		t.Fatalf("expected redacted candidate/model, got candidate=%q model=%q", e.Candidate, e.Model)
	}
	if e.Kind != "other" || e.ErrorClass != "unknown" || e.LatencyMs != 0 {
		t.Fatalf("unexpected sanitized fields: %+v", e)
	}
	if got.ProbesWithoutUsage != 1 || got.ProbesWithCost != 0 || got.TotalCostUSD != 0 {
		t.Fatalf("negative tokens / NaN cost must be ignored: %+v", got)
	}
}

func TestProbeHistoryStrictDecodeRejectsCorruptUnknownAndOversize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ProbeHistoryFileName)

	if err := os.WriteFile(path, []byte(`{"version":1,"since":"2026-04-10T00:00:00Z","totalProbes":0,"tokens":{},"recent":[],"extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadProbeHistory(dir); ok {
		t.Fatalf("expected unknown field to be rejected")
	}
	if err := RecordProbeHistory(dir, ProbeHistoryRecord{At: time.Now().UTC(), Candidate: "c", Tier: "manual", Kind: "acp", OK: true}); err == nil {
		t.Fatalf("expected strict load error on unknown field")
	}

	if err := os.WriteFile(path, []byte(strings.Repeat(" ", maxProbeHistoryBytes+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadProbeHistory(dir); ok {
		t.Fatalf("expected oversize file to be rejected")
	}
}
