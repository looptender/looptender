package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/wakehint"
)

var hintNow = time.Now

type hintOutput struct {
	Loop           string           `json:"loop"`
	Verdict        wakehint.Verdict `json:"verdict"`
	Source         wakehint.Source  `json:"source"`
	EventID        string           `json:"eventId,omitempty"`
	Pending        bool             `json:"pending"`
	CoalescedCount int              `json:"coalescedCount"`
	RetryAfter     string           `json:"retryAfter,omitempty"`
	Recorded       bool             `json:"recorded"`
	Checked        bool             `json:"checked"`
	CheckExitCode  *int             `json:"checkExitCode,omitempty"`
	CheckResult    json.RawMessage  `json:"checkResult,omitempty"`
}

type hintStatsOutput struct {
	Loop            string                  `json:"loop"`
	Present         bool                    `json:"present"`
	Pending         bool                    `json:"pending"`
	CoalescedCount  int                     `json:"coalescedCount"`
	LastSource      wakehint.Source         `json:"lastSource,omitempty"`
	LastHintAt      *time.Time              `json:"lastHintAt,omitempty"`
	LastTriggeredAt *time.Time              `json:"lastTriggeredAt,omitempty"`
	Summary         wakehint.MetricsSummary `json:"summary"`
	RecentDelays    []wakehint.DelaySample  `json:"recentDelays,omitempty"`
}

func hintCommand(e env, args []string) int {
	fs := flag.NewFlagSet("hint", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("path to the config file"))
	sourceRaw := fs.String("source", "", "allowlisted wake hint source: headless_exit, bb_plugin, hook, cli, scheduler")
	eventID := fs.String("event-id", "", "optional deduplication key (max 64 chars, [A-Za-z0-9._:-]+)")
	expiresRaw := fs.String("expires", "", "optional RFC 3339 expiry timestamp")
	doCheck := fs.Bool("check", false, "run one normal check when the hint verdict is run")
	showStats := fs.Bool("stats", false, "show read-only wake hint counts and hint-to-check delay metrics")
	minInterval := fs.Duration("min-interval", wakehint.DefaultMinInterval, "minimum spacing between triggered checks (at least 1s)")
	asJSON := fs.Bool("json", false, "print machine-readable JSON")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if len(fs.Args()) != 0 {
		e.errf("hint: unexpected positional arguments (wake hints are payload-free)")
		return exitUsage
	}
	if *showStats {
		if strings.TrimSpace(*sourceRaw) != "" || *eventID != "" || *expiresRaw != "" || *doCheck {
			e.errf("hint: --stats is read-only and cannot be combined with --source, --event-id, --expires, or --check")
			return exitUsage
		}
		if !configDefault(e, "hint", fs, cfgPath) {
			return exitUsage
		}
		cfg, err := config.Load(*cfgPath)
		if err != nil {
			e.errf("config: %v", err)
			return exitUsage
		}
		return hintStats(e, cfg, *asJSON)
	}
	if strings.TrimSpace(*sourceRaw) == "" {
		e.errf("hint: --source is required (allowed: headless_exit, bb_plugin, hook, cli, scheduler)")
		return exitUsage
	}
	source, err := wakehint.ParseSource(*sourceRaw)
	if err != nil {
		e.errf("hint: %v", err)
		return exitUsage
	}
	if err := wakehint.ValidateEventID(*eventID); err != nil {
		e.errf("hint: %v", err)
		return exitUsage
	}
	var expiresAt time.Time
	if *expiresRaw != "" {
		parsed, err := time.Parse(time.RFC3339, *expiresRaw)
		if err != nil {
			e.errf("hint: --expires: %v", err)
			return exitUsage
		}
		expiresAt = parsed.UTC()
	}
	if *minInterval < wakehint.MinIntervalFloor {
		e.errf("hint: --min-interval must be at least %s", wakehint.MinIntervalFloor)
		return exitUsage
	}
	if !configDefault(e, "hint", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("config: %v", err)
		return exitUsage
	}

	now := hintNow().UTC()
	h := wakehint.Hint{
		Source:     source,
		EventID:    *eventID,
		ReceivedAt: now,
		ExpiresAt:  expiresAt,
	}
	pol := wakehint.Policy{MinInterval: *minInterval}

	var res wakehint.Result
	if *doCheck {
		res, err = wakehint.RecordAndConsume(cfg.Loop.StateDir, h, pol, now)
	} else {
		res, err = wakehint.Record(cfg.Loop.StateDir, h, pol, now)
	}
	if err != nil {
		e.errf("hint: %v", err)
		return exitFailed
	}

	out := hintOutput{
		Loop:           cfg.Loop.Name,
		Verdict:        res.Verdict,
		Source:         res.Source,
		EventID:        res.EventID,
		Pending:        res.Pending,
		CoalescedCount: res.CoalescedCount,
		Recorded:       res.Recorded,
	}
	if res.RetryAfter > 0 {
		out.RetryAfter = res.RetryAfter.Round(time.Millisecond).String()
	}

	exitCode := exitOK
	if *doCheck && res.Verdict == wakehint.VerdictRun {
		var checkBuf bytes.Buffer
		checkEnv := env{ctx: e.ctx, stdout: &checkBuf, stderr: e.stderr}
		code := tickOnce(checkEnv, cfg, now, false, false)
		out.Checked = true
		out.CheckExitCode = &code
		raw := bytes.TrimSpace(checkBuf.Bytes())
		if len(raw) > 0 && json.Valid(raw) {
			out.CheckResult = json.RawMessage(raw)
		}
		exitCode = code
	}

	if *asJSON {
		b, err := json.Marshal(out)
		if err != nil {
			e.errf("hint: %v", err)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, string(b))
		return exitCode
	}

	var parts []string
	parts = append(parts,
		"loop="+out.Loop,
		"verdict="+string(out.Verdict),
		"source="+string(out.Source),
	)
	if out.EventID != "" {
		parts = append(parts, "event_id="+out.EventID)
	}
	parts = append(parts,
		fmt.Sprintf("pending=%t", out.Pending),
		fmt.Sprintf("coalesced=%d", out.CoalescedCount),
		fmt.Sprintf("checked=%t", out.Checked),
	)
	if out.RetryAfter != "" {
		parts = append(parts, "retry_after="+out.RetryAfter)
	}
	if out.CheckExitCode != nil && *out.CheckExitCode != exitOK {
		parts = append(parts, fmt.Sprintf("check_exit=%d", *out.CheckExitCode))
	}
	fmt.Fprintf(e.stdout, "hint: %s\n", strings.Join(parts, " "))
	return exitCode
}

func hintStats(e env, cfg *config.Config, asJSON bool) int {
	path := filepath.Join(cfg.Loop.StateDir, wakehint.FileName)
	_, statErr := os.Lstat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		out := hintStatsOutput{
			Loop:    cfg.Loop.Name,
			Present: false,
		}
		if asJSON {
			b, err := json.Marshal(out)
			if err != nil {
				e.errf("hint: %v", err)
				return exitFailed
			}
			fmt.Fprintln(e.stdout, string(b))
			return exitOK
		}
		fmt.Fprintf(e.stdout, "hint stats: loop=%s present=false (no %s)\n", cfg.Loop.Name, wakehint.FileName)
		return exitOK
	}
	if statErr != nil {
		e.errf("hint: %v", statErr)
		return exitFailed
	}

	f, err := wakehint.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("hint: %v", err)
		return exitFailed
	}
	sum := f.Summary()
	out := hintStatsOutput{
		Loop:           cfg.Loop.Name,
		Present:        true,
		Pending:        f.Pending,
		CoalescedCount: f.CoalescedCount,
		LastSource:     f.LastSource,
		Summary:        sum,
	}
	if !f.LastHintAt.IsZero() {
		t := f.LastHintAt.UTC()
		out.LastHintAt = &t
	}
	if !f.LastTriggeredAt.IsZero() {
		t := f.LastTriggeredAt.UTC()
		out.LastTriggeredAt = &t
	}
	if f.Metrics != nil && len(f.Metrics.RecentDelays) > 0 {
		out.RecentDelays = append([]wakehint.DelaySample(nil), f.Metrics.RecentDelays...)
	}

	if asJSON {
		b, err := json.Marshal(out)
		if err != nil {
			e.errf("hint: %v", err)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}

	parts := []string{
		"loop=" + out.Loop,
		"present=true",
		fmt.Sprintf("pending=%t", out.Pending),
		fmt.Sprintf("coalesced=%d", out.CoalescedCount),
		fmt.Sprintf("recorded=%d", sum.TotalRecorded),
		fmt.Sprintf("triggered=%d", sum.TotalTriggered),
		fmt.Sprintf("coalesced_total=%d", sum.TotalCoalesced),
		fmt.Sprintf("duplicated=%d", sum.TotalDuplicated),
		fmt.Sprintf("rate_limited=%d", sum.TotalRateLimited),
		fmt.Sprintf("expired=%d", sum.TotalExpired),
		fmt.Sprintf("samples=%d", sum.SampleCount),
	}
	if sum.MinDelayMs != nil && sum.MedianDelayMs != nil && sum.MaxDelayMs != nil {
		parts = append(parts, fmt.Sprintf("delay_ms=%d/%d/%d", *sum.MinDelayMs, *sum.MedianDelayMs, *sum.MaxDelayMs))
	}
	fmt.Fprintf(e.stdout, "hint stats: %s\n", strings.Join(parts, " "))
	for _, src := range wakehint.AllowedSources() {
		sm, ok := sum.BySource[src]
		if !ok {
			continue
		}
		fmt.Fprintf(e.stdout, "  source=%s recorded=%d triggered=%d coalesced=%d duplicated=%d rate_limited=%d expired=%d\n",
			src, sm.Recorded, sm.Triggered, sm.Coalesced, sm.Duplicated, sm.RateLimited, sm.Expired)
	}
	return exitOK
}
