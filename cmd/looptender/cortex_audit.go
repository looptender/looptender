package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/turnaudit"
	"github.com/looptender/looptender/internal/turncheck"
)

const (
	cortexAuditUsage      = "usage: looptender cortex audit turns --since DURATION|RFC3339 [-c looptender.yaml | --project DIR | --slug NAME] [--transcripts DIR ...] [--until RFC3339] [--max-cost-usd N] [--model MODEL] [--dry-run | --no-write] [--json]"
	turnAuditDefaultModel = "claude-haiku-5-5"
)

var newTurnAuditJudge = func(model string) turnaudit.Judge { return turnaudit.ClaudeCLI{Model: model} }

type transcriptDirsFlag []string

func (l *transcriptDirsFlag) String() string     { return strings.Join(*l, ",") }
func (l *transcriptDirsFlag) Set(v string) error { *l = append(*l, v); return nil }

type turnAuditReport struct {
	Summary  turnaudit.Summary   `json:"summary"`
	Findings []turnaudit.Finding `json:"findings"`
	DryRun   bool                `json:"dryRun,omitempty"`
}

func cortexAuditCommand(e env, args []string, nowFn func() time.Time) int {
	if len(args) >= 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(e.stdout, cortexAuditUsage)
		return exitOK
	}
	if len(args) < 1 || args[0] != "turns" {
		e.errf("%s", cortexAuditUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("cortex audit turns", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	sinceFlag := fl.String("since", "", "how far back to read turns: a duration such as 24h, or an RFC 3339 time")
	var where checkTurnWhere
	fl.StringVar(&where.cfgPath, "c", "", "loop configuration naming the memory directory")
	fl.StringVar(&where.project, "project", "", "project directory registered with cortex init")
	fl.StringVar(&where.slug, "slug", "", "registered project slug")
	var dirs transcriptDirsFlag
	fl.Var(&dirs, "transcripts", "a Claude Code projects directory to read (repeatable)")
	maxCost := fl.Float64("max-cost-usd", turnaudit.DefaultMaxCostUSD, "stop sending turns once the model cost reaches this")
	model := fl.String("model", turnAuditDefaultModel, "the model that reviews the selected turns")
	untilFlag := fl.String("until", "", "read turns that began before this RFC 3339 time (default: now)")
	dryRun := fl.Bool("dry-run", false, "select turns and report counts without calling a model or writing anything")
	noWrite := fl.Bool("no-write", false, "call the model and report, but write no proposals and no run log")
	asJSON := fl.Bool("json", false, "print JSON")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexAuditUsage)
			return exitOK
		}
		e.errf("cortex audit turns: %v\n%s", err, cortexAuditUsage)
		return exitUsage
	}
	fl.Visit(func(f *flag.Flag) {
		where.projectSet = where.projectSet || f.Name == "project"
		where.slugSet = where.slugSet || f.Name == "slug"
	})
	if fl.NArg() != 0 || *sinceFlag == "" || (*dryRun && *noWrite) || (where.cfgPath != "" && (where.projectSet || where.slugSet)) || strings.TrimSpace(*model) == "" {
		e.errf("%s", cortexAuditUsage)
		return exitUsage
	}
	if !(*maxCost > 0) || *maxCost > turnaudit.HardMaxCostUSD {
		e.errf("cortex audit turns: --max-cost-usd must be above 0 and at most %.2f", turnaudit.HardMaxCostUSD)
		return exitUsage
	}
	now := nowFn().UTC()
	since, err := parseAuditSince(*sinceFlag, now)
	if err != nil {
		e.errf("cortex audit turns: %v", err)
		return exitUsage
	}
	until := now
	if *untilFlag != "" {
		if until, err = time.Parse(time.RFC3339Nano, *untilFlag); err != nil || !until.After(since) || until.After(now) {
			e.errf("cortex audit turns: --until must be an RFC 3339 time after --since and not in the future")
			return exitUsage
		}
	}
	target, err := resolveCheckTurnTarget(where, "")
	if err != nil {
		e.errf("cortex audit turns: %v", err)
		return exitFailed
	}
	if len(dirs) == 0 {
		dirs = defaultClaudeProjectDirs()
	}
	turns := projectTurns(dirs, since, until, target.memoryDir)
	sel := turnaudit.Select(turns, since, target.paths, turnaudit.ScanMemoryTimes(target.paths))
	report := turnAuditReport{Findings: []turnaudit.Finding{}, DryRun: *dryRun}
	if *dryRun {
		report.Summary = turnaudit.Summarize(now, since, sel, turnaudit.Outcome{}, *maxCost)
		writeTurnAuditReport(e, report, *asJSON)
		return exitOK
	}
	judge := newTurnAuditJudge(*model)
	out := turnaudit.Run(context.Background(), judge, sel.Candidates, *maxCost)
	merr := errTurnAuditMemoryUnsupported
	if turnAuditReadsMemory {
		merr = markTurnAuditCovered(judge, &out, target.memoryDir, *maxCost)
	} else {
		e.errf("cortex audit turns: %v", merr)
	}
	if out.Findings != nil {
		report.Findings = out.Findings
	}
	report.Summary = turnaudit.Summarize(now, since, sel, out, *maxCost)
	report.Summary.MemoryCheckFailed = merr != nil
	var werr error
	if !*noWrite {
		var written, existing int
		written, existing, werr = turnaudit.WriteProposals(target.memoryDir, report.Findings)
		report.Summary.ProposalsNew, report.Summary.ProposalsExists = written, existing
		if werr == nil {
			werr = turnaudit.AppendRunLog(target.memoryDir, report.Summary)
		}
	}
	writeTurnAuditReport(e, report, *asJSON)
	if werr != nil {
		e.errf("cortex audit turns: %v", werr)
		return exitFailed
	}
	if out.StartRefused != "" {
		e.errf("cortex audit turns: Claude Code was not started: %s", out.StartRefused)
	}
	if out.FailedCalls > 0 && out.TurnsSent == 0 && len(sel.Candidates) > 0 {
		return exitFailed
	}
	return exitOK
}

var turnAuditReadsMemory = cortexRecordReads

var errTurnAuditMemoryUnsupported = errors.New("comparing findings with project memory is not supported on Windows, so a finding already in memory is proposed again and counts as unsaved")

func markTurnAuditCovered(judge turnaudit.Judge, out *turnaudit.Outcome, memoryDir string, maxCost float64) error {
	memory, _, err := acquireCortexRecall(memoryDir)
	if err != nil {
		return err
	}
	return turnaudit.MarkCovered(context.Background(), judge, out, memory, maxCost)
}

func parseAuditSince(v string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(v); err == nil {
		if d <= 0 || d > 31*24*time.Hour {
			return time.Time{}, errors.New("--since must be a positive duration of at most 744h")
		}
		return now.Add(-d), nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, errors.New("--since must be a duration such as 24h or an RFC 3339 time")
	}
	if t.After(now) {
		return time.Time{}, errors.New("--since is in the future")
	}
	return t, nil
}

func defaultClaudeProjectDirs() []string {
	var out []string
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		out = append(out, filepath.Join(dir, "projects"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".claude", "projects"))
	}
	return out
}

func projectTurns(dirs []string, since, until time.Time, memoryDir string) []turncheck.RecordedTurn {
	want := filepath.Clean(memoryDir)
	belongs := map[string]bool{}
	matches := func(cwd string) bool {
		if cwd == "" {
			return false
		}
		if v, ok := belongs[cwd]; ok {
			return v
		}
		t, err := checkTurnTargetFromRegistry(cwd)
		belongs[cwd] = err == nil && filepath.Clean(t.memoryDir) == want
		return belongs[cwd]
	}
	seenFile := map[string]bool{}
	var out []turncheck.RecordedTurn
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*", "*.jsonl"))
		for _, f := range files {
			real, err := filepath.EvalSymlinks(f)
			if err != nil || seenFile[real] {
				continue
			}
			seenFile[real] = true
			info, err := os.Stat(real)
			if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(since) {
				continue
			}
			fh, err := os.Open(real)
			if err != nil {
				continue
			}
			turns, _ := turncheck.ClaudeCodeTurns(fh)
			fh.Close()
			for _, t := range turns {
				if !t.Start.Before(since) && t.Start.Before(until) && matches(t.Cwd) {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

func writeTurnAuditReport(e env, r turnAuditReport, asJSON bool) {
	if asJSON {
		b, _ := json.Marshal(r)
		fmt.Fprintln(e.stdout, string(b))
		return
	}
	line := r.Summary.Line()
	if r.DryRun {
		line = fmt.Sprintf("turn audit dry run since %s: scanned %d turns, %d without a memory change, %d would be sent to the model (%d bytes of excerpts); no model call, nothing written",
			r.Summary.Since, r.Summary.TurnsScanned, r.Summary.TurnsUnchanged, r.Summary.TurnsSelected, r.Summary.BytesSelected)
	}
	fmt.Fprintln(e.stdout, line)
	for _, f := range r.Findings {
		status := "miss"
		switch {
		case !f.Standing:
			status = "one-off"
		case f.Covered:
			status = "in memory: " + f.CoveredBy
		case f.CaughtByCheckTurn:
			status = "caught by check-turn"
		}
		fmt.Fprintf(e.stdout, "  %s %s (%s): %s\n", f.Kind, f.Start, status, f.Proposal)
	}
}
