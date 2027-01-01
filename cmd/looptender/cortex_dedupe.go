package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexdedupe"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const cortexDedupeUsage = "usage: looptender cortex dedupe propose [-c looptender.yaml | --memory-dir DIR] [--threshold 0.5] [--top 10] [--private] [--json]"

const cortexDedupeMaxFileBytes = 256 << 10

type cortexDedupeOutput struct {
	Version           int                   `json:"version"`
	TrustBoundary     string                `json:"trustBoundary"`
	RuntimeAuthority  string                `json:"runtimeAuthority"`
	Threshold         float64               `json:"threshold"`
	Items             int                   `json:"items"`
	PairCount         int                   `json:"pairs"`
	SkippedPinned     int                   `json:"skippedPinned"`
	SkippedSuperseded int                   `json:"skippedSuperseded"`
	SkippedSameChain  int                   `json:"skippedSameChain"`
	SkippedNearMiss   int                   `json:"skippedNearMiss"`
	SkippedScope      int                   `json:"skippedScope"`
	SkippedFiles      int                   `json:"skippedFiles"`
	FilesNotCompared  int                   `json:"filesNotCompared"`
	Truncated         bool                  `json:"truncated"`
	Written           int                   `json:"written"`
	AlreadyProposed   int                   `json:"alreadyProposed"`
	Capped            int                   `json:"capped"`
	Top               []cortexdedupe.Pair   `json:"top"`
	ByKind            []cortexDedupeKindRow `json:"byKind"`
	Pairs             []cortexdedupe.Pair   `json:"-"`
}

type cortexDedupeKindRow struct {
	Kind  string `json:"kind"`
	Items int    `json:"items"`
	Pairs int    `json:"pairs"`
}

func cortexDedupeCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "propose" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprintln(e.stdout, cortexDedupeUsage)
			return exitOK
		}
		e.errf("%s", cortexDedupeUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("cortex dedupe propose", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	memDir := fl.String("memory-dir", "", "memory directory to scan instead of the loop's named one")
	threshold := fl.Float64("threshold", cortexdedupe.DefaultThreshold, "minimum similarity, above 0 and at most 1")
	top := fl.Int("top", cortexdedupe.DefaultTop, "pairs to list in the report (0 to 100)")
	private := fl.Bool("private", false, "name the records in the listed pairs")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexDedupeUsage)
			return exitOK
		}
		e.errf("cortex dedupe: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || *threshold <= 0 || *threshold > 1 || *top < 0 || *top > 100 || (*memDir != "" && *cfgPath != "") {
		e.errf("cortex dedupe: invalid_arguments")
		return exitUsage
	}
	dir := *memDir
	if dir == "" {
		if !configDefault(e, "cortex dedupe", fl, cfgPath) {
			return exitUsage
		}
		var code string
		if dir, code = cortexDedupeLoopDir(*cfgPath); code != "" {
			e.errf("cortex dedupe: %s", code)
			return 1
		}
	} else if !filepath.IsAbs(dir) || control.ObserveMemoryDir(dir).State != control.MemoryDirPresent {
		e.errf("cortex dedupe: memory_dir_unavailable")
		return 1
	}
	out, code := cortexDedupeRun(filepath.Clean(dir), *threshold, *top)
	if code != "" {
		e.errf("cortex dedupe: %s", code)
		return 1
	}
	if !*private {
		redactDedupePairs(out.Top)
	}
	if *asJSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return 1
		}
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	writeDedupeText(e.stdout, out, *private)
	return exitOK
}

func cortexDedupeLoopDir(cfgPath string) (string, string) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "", "config_unavailable"
	}
	return cortexConfiguredMemory(cfg)
}

func cortexConfiguredMemory(cfg *config.Config) (string, string) {
	ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil {
		return "", "memory_dir_unavailable"
	}
	if ref == nil {
		return "", "memory_dir_not_named"
	}
	if o := observeMemoryDir(ref.Path, memoryDirForbiddenRoots(cfg)); o.State != control.MemoryDirPresent {
		return "", "memory_dir_" + o.State
	}
	return ref.Path, ""
}

func cortexDedupeRun(dir string, threshold float64, top int) (cortexDedupeOutput, string) {
	var out cortexDedupeOutput
	var items []cortexdedupe.Item
	var recordFiles []cortexrecords.MarkdownFile
	skipped, err := walkCortexMarkdown(dir, func(p, rel string) error {
		if len(items) >= cortexdedupe.MaxItems {
			out.Truncated = true
			return errStopCortexWalk
		}
		data, rerr := readCortexRecordFile(p, cortexDedupeMaxFileBytes)
		if rerr != nil {
			out.SkippedFiles++
			return nil
		}
		it, isNote := cortexdedupe.NoteItem(rel, data)
		if isNote {
			items = append(items, it)
		}
		hasRecords := bytes.Contains(data, []byte("```cortex-record"))
		if hasRecords {
			recordFiles = append(recordFiles, cortexrecords.MarkdownFile{RelativePath: rel, Content: data})
		}
		if !isNote && !hasRecords {
			out.FilesNotCompared++
		}
		return nil
	})
	out.SkippedFiles += skipped
	if err != nil {
		return out, "read_refused"
	}
	if len(recordFiles) > 0 {
		res, err := cortexrecords.Evaluate(recordFiles)
		if err != nil {
			return out, "records_refused"
		}
		items = append(items, cortexdedupe.RecordItems(res.Records)...)
	}
	r := cortexdedupe.Find(items, threshold)
	out.Version, out.TrustBoundary, out.RuntimeAuthority, out.Threshold, out.Items = r.Version, cortexrecords.TrustBoundary, r.RuntimeAuthority, r.Threshold, r.Items
	out.SkippedPinned, out.SkippedSuperseded, out.SkippedSameChain, out.SkippedNearMiss, out.SkippedScope = r.SkippedPinned, r.SkippedSuperseded, r.SkippedSameChain, r.SkippedNearMiss, r.SkippedScope
	out.Pairs, out.PairCount = r.Pairs, len(r.Pairs)
	if len(out.Pairs) > cortexdedupe.MaxProposals {
		out.Capped = len(out.Pairs) - cortexdedupe.MaxProposals
	}
	written, existing, err := writeCortexDedupeProposals(dir, out.Pairs[:len(out.Pairs)-out.Capped], threshold)
	if err != nil {
		return out, "proposal_write_refused"
	}
	out.Written, out.AlreadyProposed = written, existing
	out.Top = append([]cortexdedupe.Pair(nil), out.Pairs[:min(top, len(out.Pairs))]...)
	out.ByKind = dedupeKindRows(r.ByKind)
	return out, ""
}

func dedupeKindRows(m map[string]cortexdedupe.KindCount) []cortexDedupeKindRow {
	rows := make([]cortexDedupeKindRow, 0, len(m))
	for k, c := range m {
		rows = append(rows, cortexDedupeKindRow{Kind: k, Items: c.Items, Pairs: c.Pairs})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Kind < rows[j].Kind })
	return rows
}

func redactDedupePairs(pairs []cortexdedupe.Pair) {
	for i := range pairs {
		pairs[i].First = cortexdedupe.Side{Source: pairs[i].First.Source, Kind: pairs[i].First.Kind}
		pairs[i].Second = cortexdedupe.Side{Source: pairs[i].Second.Source, Kind: pairs[i].Second.Kind}
		pairs[i].SuggestedSurvivor = ""
		pairs[i].Suggested = cortexdedupe.Supersedes{}
	}
}

func writeDedupeText(w io.Writer, out cortexDedupeOutput, private bool) {
	fmt.Fprintf(w, "%s; runtime_authority=none\n", out.TrustBoundary)
	fmt.Fprintf(w, "dedupe items=%d pairs=%d written=%d already_proposed=%d capped=%d threshold=%.2f skipped_pinned=%d skipped_superseded=%d skipped_same_chain=%d skipped_near_miss=%d skipped_scope=%d skipped_files=%d files_not_compared=%d truncated=%t\n",
		out.Items, len(out.Pairs), out.Written, out.AlreadyProposed, out.Capped, out.Threshold,
		out.SkippedPinned, out.SkippedSuperseded, out.SkippedSameChain, out.SkippedNearMiss, out.SkippedScope, out.SkippedFiles, out.FilesNotCompared, out.Truncated)
	for _, r := range out.ByKind {
		fmt.Fprintf(w, "kind %s items=%d pairs=%d\n", r.Kind, r.Items, r.Pairs)
	}
	for i, p := range out.Top {
		line := fmt.Sprintf("top %d score=%.3f kind=%s proposal=%s/%s reason=%s", i+1, p.Score, p.Kind, cortexdedupe.ProposalDir, p.File, p.Reason)
		if private {
			line += fmt.Sprintf(" first=%s second=%s survivor=%s", p.First.ID, p.Second.ID, p.SuggestedSurvivor)
		}
		fmt.Fprintln(w, strings.TrimSpace(line))
	}
}
