package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
)

func phI64(v int64) *int64     { return &v }
func phF64(v float64) *float64 { return &v }

func TestProbeHistoryRecordsScheduledAndExactAndSkipsDryRun(t *testing.T) {
	w := newWorld(t, true, true)
	w.primary(decide.Observation{State: decide.Active})

	makeProbe := func(_ context.Context, c config.Candidate, tier probe.Tier, _ time.Duration) probe.Result {
		return probe.Result{
			At:        t0,
			Tier:      tier,
			Kind:      "claude",
			Model:     "claude-sonnet-4-6",
			OK:        true,
			LatencyMs: 120,
			Tokens: &adapter.TurnUsage{
				Input:  phI64(40),
				Output: phI64(5),
			},
			CostUSD: phF64(0.0012),
		}
	}

	dry := w.opts(t0)
	dry.DryRun = true
	dry.Probe = makeProbe
	if _, err := Tick(context.Background(), w.cfg, dry); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, state.ProbeHistoryFileName)); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write %s: %v", state.ProbeHistoryFileName, err)
	}

	opts := w.opts(t0)
	opts.Probe = makeProbe
	if _, err := Tick(context.Background(), w.cfg, opts); err != nil {
		t.Fatal(err)
	}
	got, ok := state.LoadProbeHistory(w.dir)
	if !ok {
		t.Fatalf("expected %s to be written on live scheduled probe", state.ProbeHistoryFileName)
	}
	if got.TotalProbes == 0 || got.ByTier["scheduled"] != got.TotalProbes || got.OKProbes != got.TotalProbes {
		t.Fatalf("unexpected scheduled probe history: %+v", got)
	}
	if got.Tokens.Total != 45*got.TotalProbes || got.ProbesWithUsage != got.TotalProbes || got.ProbesWithCost != got.TotalProbes {
		t.Fatalf("unexpected token/cost totals: %+v", got)
	}
	prevTotal := got.TotalProbes

	reg, err := health.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range w.cfg.FallbackSet.Candidates {
		reg.Record(c.ID, probe.Result{At: t0, Tier: probe.Scheduled, OK: true})
	}
	if err := reg.Save(w.dir); err != nil {
		t.Fatal(err)
	}
	w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit})
	opts2 := w.opts(t0.Add(time.Minute))
	opts2.Probe = func(_ context.Context, c config.Candidate, tier probe.Tier, _ time.Duration) probe.Result {
		return probe.Result{
			At:        t0.Add(time.Minute),
			Tier:      tier,
			Kind:      "codex",
			Model:     "gpt-5.4",
			OK:        true,
			LatencyMs: 95,
			Tokens: &adapter.TurnUsage{
				Input:  phI64(60),
				Output: phI64(6),
			},
		}
	}
	res, err := Tick(context.Background(), w.cfg, opts2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Handoff == nil || res.Handoff.To == "" {
		t.Fatalf("expected handoff after exact probe, got %+v", res)
	}
	got2, ok := state.LoadProbeHistory(w.dir)
	if !ok {
		t.Fatalf("LoadProbeHistory failed after exact probe")
	}
	if got2.TotalProbes != prevTotal+1 || got2.ByTier["exact"] != 1 || got2.ByKind["codex"] != 1 {
		t.Fatalf("expected exact probe recorded, got %+v", got2)
	}
}

func TestProbeHistoryWriteFailureWarnsWithoutBlockingSupervision(t *testing.T) {
	w := newWorld(t, true, true)
	w.primary(decide.Observation{State: decide.Active})
	if err := os.WriteFile(filepath.Join(w.dir, state.ProbeHistoryFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := w.opts(t0)
	opts.Probe = func(_ context.Context, c config.Candidate, tier probe.Tier, _ time.Duration) probe.Result {
		return probe.Result{At: t0, Tier: tier, Kind: "acp", OK: true, LatencyMs: 30}
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatalf("corrupt probe history must not fail tick: %v", err)
	}
	if len(res.Probes) == 0 || !res.Probes[0].OK {
		t.Fatalf("probe decision must be preserved: %+v", res.Probes)
	}
	warned := false
	for _, msg := range res.Warnings {
		if strings.Contains(msg, "probe history could not be recorded") {
			warned = true
			break
		}
	}
	if !warned {
		t.Fatalf("expected warning about probe history write failure, got warnings=%v", res.Warnings)
	}
}
