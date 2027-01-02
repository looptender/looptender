package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexplacement"
	"github.com/looptender/looptender/internal/cortexrecords"
)

const cortexIndexUsage = "usage: looptender cortex index check [-c looptender.yaml | --memory-dir DIR] [--propose] [--left-out] [--private] [--json]"

const cortexIndexMaxFileBytes = 256 << 10

type cortexIndexOutput struct {
	cortexindex.Report
	TrustBoundary   string `json:"trustBoundary"`
	SkippedFiles    int    `json:"skippedFiles"`
	Truncated       bool   `json:"truncated"`
	RecordsUnread   bool   `json:"recordsUnread"`
	Propose         bool   `json:"propose"`
	Written         int    `json:"written"`
	AlreadyProposed int    `json:"alreadyProposed"`
	Capped          int    `json:"capped"`
}

func cortexIndexCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "check" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprintln(e.stdout, cortexIndexUsage)
			fmt.Fprintln(e.stdout, cortexIndexProposeUsage)
			return exitOK
		}
		e.errf("%s\n%s", cortexIndexUsage, cortexIndexProposeUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("cortex index check", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	memDir := fl.String("memory-dir", "", "memory directory to check instead of the loop's named one")
	propose := fl.Bool("propose", false, "write one proposal per finding into .proposals/")
	private := fl.Bool("private", false, "name the notes, index lines and evidence in the report")
	leftOut := fl.Bool("left-out", false, "list the notes left out of the index on purpose, with their reasons")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexIndexUsage)
			return exitOK
		}
		e.errf("cortex index: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || (*memDir != "" && *cfgPath != "") {
		e.errf("cortex index: invalid_arguments")
		return exitUsage
	}
	dir := *memDir
	if dir == "" {
		if !configDefault(e, "cortex index", fl, cfgPath) {
			return exitUsage
		}
		var code string
		if dir, code = cortexDedupeLoopDir(*cfgPath); code != "" {
			e.errf("cortex index: %s", code)
			return 1
		}
	} else if !filepath.IsAbs(dir) || control.ObserveMemoryDir(dir).State != control.MemoryDirPresent {
		e.errf("cortex index: memory_dir_unavailable")
		return 1
	}
	out, code := cortexIndexRun(filepath.Clean(dir), *propose)
	if code != "" {
		e.errf("cortex index: %s", code)
		return 1
	}
	if !*leftOut {
		out.LeftOutNotes = nil
	}
	if !*private {
		redactIndexFindings(out.Findings)
		redactIndexSources(out.Indexes)
	}
	if *asJSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return 1
		}
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	writeIndexText(e.stdout, out, *private)
	return exitOK
}

func cortexIndexRun(dir string, propose bool) (cortexIndexOutput, string) {
	out := cortexIndexOutput{TrustBoundary: cortexrecords.TrustBoundary, Propose: propose}
	index, err := readCortexRecordFile(filepath.Join(dir, cortexindex.IndexName), cortexIndexMaxFileBytes)
	if err != nil {
		return out, "index_unavailable"
	}
	var files []cortexindex.File
	skipped, err := walkCortexMarkdown(dir, func(p, rel string) error {
		if len(files) >= cortexindex.MaxFiles {
			out.Truncated = true
			return errStopCortexWalk
		}
		data, rerr := readCortexRecordFile(p, cortexIndexMaxFileBytes)
		if rerr != nil {
			out.SkippedFiles++
			return nil
		}
		files = append(files, cortexindex.File{Path: rel, Content: data})
		return nil
	})
	out.SkippedFiles += skipped
	if err != nil {
		return out, "read_refused"
	}
	marks, sup, unread := cortexLeftOutMarks(files)
	out.RecordsUnread = unread
	out.Report = cortexindex.Check(cortexindex.Input{Index: index, Files: files, Supersession: sup, LeftOut: marks, Stat: cortexIndexStat(dir)})
	if !propose {
		return out, ""
	}
	n := len(out.Findings)
	if n > cortexindex.MaxProposals {
		out.Capped, n = n-cortexindex.MaxProposals, cortexindex.MaxProposals
	}
	names := make([]string, n)
	for i := range names {
		names[i] = out.Findings[i].File
	}
	written, existing, err := writeCortexProposalFiles(dir, cortexindex.ProposalDir, names, func(i int) []byte {
		return cortexindex.ProposalJSON(out.Findings[i])
	})
	if err != nil {
		return out, "proposal_write_refused"
	}
	out.Written, out.AlreadyProposed = written, existing
	return out, ""
}

func cortexLeftOutMarks(files []cortexindex.File) ([]cortexindex.LeftOut, []cortexindex.Supersession, bool) {
	var readable []cortexindex.File
	var recordFiles []cortexrecords.MarkdownFile
	for _, f := range files {
		if len(f.Content) > cortexIndexMaxFileBytes {
			continue
		}
		readable = append(readable, f)
		if bytes.Contains(f.Content, []byte("```cortex-record")) {
			recordFiles = append(recordFiles, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
		}
	}
	records, unread := evaluateIndexRecords(recordFiles)
	sup := recordFileSupersession(records)
	return cortexplacement.LeftOut(readable, records, unread, sup), sup, unread
}

func evaluateIndexRecords(files []cortexrecords.MarkdownFile) ([]cortexrecords.EvaluatedRecord, bool) {
	if len(files) == 0 {
		return nil, false
	}
	res, err := cortexrecords.Evaluate(files)
	if err != nil {
		return nil, true
	}
	return res.Records, false
}

func recordFileSupersession(records []cortexrecords.EvaluatedRecord) []cortexindex.Supersession {
	pathOf := map[string]string{}
	var order []string
	byPath := map[string][]cortexrecords.EvaluatedRecord{}
	for _, r := range records {
		pathOf[r.ID] = r.RelativePath
		if _, ok := byPath[r.RelativePath]; !ok {
			order = append(order, r.RelativePath)
		}
		byPath[r.RelativePath] = append(byPath[r.RelativePath], r)
	}
	var out []cortexindex.Supersession
	for _, p := range order {
		s := cortexindex.Supersession{Path: p}
		all := true
		var ids []string
		for _, r := range byPath[p] {
			if r.Status != cortexrecords.StatusSuperseded && len(r.AssertedSupersededBy) == 0 {
				all = false
				break
			}
			ids = append(ids, r.ID)
			for _, by := range r.AssertedSupersededBy {
				if bp := pathOf[by]; bp != "" && bp != p && !containsString(s.By, bp) {
					s.By = append(s.By, bp)
				}
			}
		}
		if !all {
			continue
		}
		s.Evidence = "every record in " + p + " is superseded (" + strings.Join(ids, ", ") + ")"
		if len(s.By) > 0 {
			s.Evidence += " by records in " + strings.Join(s.By, ", ")
		}
		out = append(out, s)
	}
	return out
}

func cortexIndexStat(dir string) func(string) string {
	return func(rel string) string {
		cur := dir
		parts := strings.Split(rel, "/")
		for i, part := range parts {
			if part == "" || part == "." || part == ".." {
				return cortexindex.TargetNotChecked
			}
			cur = filepath.Join(cur, part)
			info, err := os.Lstat(cur)
			if errors.Is(err, fs.ErrNotExist) {
				return cortexindex.TargetMissing
			}
			if err != nil || info.Mode()&fs.ModeSymlink != 0 {
				return cortexindex.TargetNotChecked
			}
			if i < len(parts)-1 && !info.IsDir() {
				return cortexindex.TargetMissing
			}
			if i == len(parts)-1 && !info.Mode().IsRegular() {
				return cortexindex.TargetNotChecked
			}
		}
		return cortexindex.TargetPresent
	}
}

func redactIndexFindings(findings []cortexindex.Finding) {
	for i, f := range findings {
		findings[i] = cortexindex.Finding{File: f.File, Kind: f.Kind, Action: f.Action, Pinned: f.Pinned, Origin: f.Origin}
	}
}

func redactIndexSources(sources []cortexindex.IndexSource) {
	for i := range sources {
		if i > 0 {
			sources[i].Path = fmt.Sprintf("index_note_%d", i)
		}
	}
}

func writeIndexSources(w io.Writer, sources []cortexindex.IndexSource) {
	parts := make([]string, 0, len(sources))
	for _, s := range sources {
		parts = append(parts, fmt.Sprintf("%s=%d", s.Path, s.Targets))
	}
	fmt.Fprintf(w, "files indexed from %s index_notes=%d\n", strings.Join(parts, " "), max(len(sources)-1, 0))
}

func writeIndexSize(w io.Writer, s cortexindex.Size) {
	fmt.Fprintf(w, "index size bytes=%d lines=%d limit_bytes=%d limit_lines=%d limit_source=%s state=%s lines_past=%d entries_past=%d first_line_past=%d\n",
		s.Bytes, s.Lines, s.LimitBytes, s.LimitLines, s.LimitSource, s.State, s.LinesPast, s.EntriesPast, s.FirstLinePast)
	if n := s.Notice(); n != "" {
		fmt.Fprintf(w, "notice: %s\n", n)
	}
}

func writeIndexText(w io.Writer, out cortexIndexOutput, private bool) {
	fmt.Fprintf(w, "%s; runtime_authority=none\n", out.TrustBoundary)
	var counts []string
	for _, k := range cortexindex.FindingKinds {
		counts = append(counts, fmt.Sprintf("%s=%d", k, out.Counts[k]))
	}
	fmt.Fprintf(w, "index lines=%d links=%d links_not_checked=%d notes=%d findings=%d %s skipped_pinned=%d skipped_superseded=%d skipped_files=%d truncated=%t records_unread=%t\n",
		out.IndexLines, out.Links, out.LinksNotChecked, out.Notes, len(out.Findings), strings.Join(counts, " "),
		out.SkippedPinned, out.SkippedSuperseded, out.SkippedFiles, out.Truncated, out.RecordsUnread)
	writeIndexSize(w, out.Size)
	writeIndexSources(w, out.Indexes)
	fmt.Fprintf(w, "notes left out on purpose=%d", out.LeftOut)
	if out.LeftOut > 0 && len(out.LeftOutNotes) == 0 {
		fmt.Fprint(w, "; add --left-out to list them with their reasons")
	}
	fmt.Fprintln(w)
	for _, n := range out.LeftOutNotes {
		fmt.Fprintf(w, "  %s: %s\n", n.Path, n.Reason)
	}
	if out.Propose {
		fmt.Fprintf(w, "proposals written=%d already_proposed=%d capped=%d dir=%s\n", out.Written, out.AlreadyProposed, out.Capped, cortexindex.ProposalDir)
	} else {
		fmt.Fprintln(w, "proposals not written; add --propose to write them")
	}
	for i, f := range out.Findings {
		line := fmt.Sprintf("finding %d %s action=%s proposal=%s/%s", i+1, f.Kind, f.Action, cortexindex.ProposalDir, f.File)
		if f.Pinned {
			line += " pinned"
		}
		if f.Origin == cortexindex.OriginIndexNote {
			line += " origin=" + f.Origin
		}
		fmt.Fprintln(w, line)
		if !private {
			continue
		}
		if len(f.Paths) > 0 {
			fmt.Fprintf(w, "  notes: %s\n", strings.Join(f.Paths, ", "))
		} else if f.Target != "" {
			fmt.Fprintf(w, "  target: %s\n", f.Target)
		}
		if f.Survivor != "" {
			fmt.Fprintf(w, "  suggested survivor: %s (%s)\n", f.Survivor, f.Reason)
		} else if f.Reason != "" {
			fmt.Fprintf(w, "  reason: %s\n", f.Reason)
		}
		for _, l := range f.Lines {
			fmt.Fprintf(w, "  index line %d: %s\n", l.Number, l.Text)
		}
		for _, ev := range f.Evidence {
			fmt.Fprintf(w, "  evidence: %s\n", ev)
		}
		if f.ProposedLine != "" {
			fmt.Fprintf(w, "  proposed line: %s\n", f.ProposedLine)
		}
	}
}
