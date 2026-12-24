package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexlesson"
	"github.com/looptender/looptender/internal/cortexplacement"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/cortexusage"
)

const cortexIndexProposeUsage = "usage: looptender cortex index propose [--project DIR | --slug NAME] [--budget 60] [--private] [--json]"

const cortexIndexMaxBudget = 10000

type cortexIndexProposeOutput struct {
	cortexplacement.Report
	Slug          string `json:"slug"`
	TrustBoundary string `json:"trustBoundary"`
	Private       bool   `json:"private"`
}

func cortexIndexProposeCommand(e env, args []string, nowFn func() time.Time) int {
	fl := flag.NewFlagSet("cortex index propose", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	project, slug := cortexUsageProjectFlags(fl)
	budget := fl.Int("budget", cortexplacement.DefaultBudget, "most lines the index may have before an addition needs a removal")
	private := fl.Bool("private", false, "name the notes and show the index lines")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexIndexProposeUsage)
			return exitOK
		}
		e.errf("cortex index propose: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || *budget < 1 || *budget > cortexIndexMaxBudget || (*project != "" && *slug != "") {
		e.errf("cortex index propose: invalid_arguments")
		return exitUsage
	}
	p, err := resolveCortexUsageProject(fl, *project, *slug)
	if err != nil {
		e.errf("cortex index propose: %s", formatCortexErr(err, false, "project could not be resolved"))
		return 1
	}
	report, code := cortexIndexProposeRun(p, *budget, nowFn().UTC())
	if code != "" {
		e.errf("cortex index propose: %s", code)
		return 1
	}
	if !*private {
		for _, pr := range report.Proposals {
			redactPlacementChange(pr.Add)
			redactPlacementChange(pr.Remove)
		}
	}
	out := cortexIndexProposeOutput{Report: report, Slug: p.Slug, TrustBoundary: cortexrecords.TrustBoundary, Private: *private}
	if *asJSON {
		return writeCortexUsageJSON(e, out)
	}
	writeIndexProposeText(e.stdout, out)
	return exitOK
}

func cortexIndexProposeRun(p cortexUsageProject, budget int, now time.Time) (cortexplacement.Report, string) {
	in := cortexplacement.Input{Now: now, Budget: budget, Modified: map[string]time.Time{}, Probes: map[string][]byte{}}
	settings, err := cortexusage.ReadSettings(p.UsageDir)
	if err != nil {
		return cortexplacement.Report{}, "usage_settings_unreadable"
	}
	in.Recording, in.RecordingFrom = settings.Enabled, settings.ChangedAt
	events, stats, err := cortexusage.Read(p.UsageDir)
	if err != nil {
		return cortexplacement.Report{}, "usage_log_unreadable"
	}
	in.Events, in.UnreadLines = events, stats.Malformed+stats.Newer
	dir := p.MemoryDir
	if in.Files, in.Acquisition, err = acquireCortexRecall(dir); err != nil {
		return cortexplacement.Report{}, "read_refused"
	}
	var recordFiles []cortexrecords.MarkdownFile
	hasIndex := false
	for _, f := range in.Files {
		if f.Path == cortexindex.IndexName {
			in.Index, hasIndex = f.Content, true
			continue
		}
		if info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(f.Path))); err == nil {
			in.Modified[f.Path] = info.ModTime()
		}
		if raw, ok := savedLessonProbes(dir, f.Path); ok {
			in.Probes[f.Path] = raw
		}
		if bytes.Contains(f.Content, []byte("```cortex-record")) {
			recordFiles = append(recordFiles, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
		}
	}
	if !hasIndex {
		return cortexplacement.Report{}, "index_unavailable"
	}
	in.Records, in.RecordsUnread = evaluateIndexRecords(recordFiles)
	in.Supersession = recordFileSupersession(in.Records)
	return cortexplacement.Propose(in), ""
}

func savedLessonProbes(dir, note string) ([]byte, bool) {
	stem := strings.TrimSuffix(note, ".md")
	if !cortexLessonName.MatchString(stem) {
		return nil, false
	}
	path := filepath.Join(dir, cortexLessonProposalsDir, stem+".probes.json")
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	raw, err := readCortexRecordFile(path, cortexlesson.MaxProbesBytes)
	if err != nil {
		return nil, true
	}
	return raw, true
}

func redactPlacementChange(c *cortexplacement.Change) {
	if c != nil {
		c.Path, c.Line, c.Text = "", 0, ""
	}
}

func writeIndexProposeText(w io.Writer, out cortexIndexProposeOutput) {
	fmt.Fprintf(w, "%s; runtime_authority=%s\n", out.TrustBoundary, out.RuntimeAuthority)
	first := "none"
	if out.FirstEvent != nil {
		first = out.FirstEvent.Format("2006-01-02")
	}
	fmt.Fprintf(w, "usage log recording=%t first_event=%s sessions=%d unread_lines=%d\n", out.Recording, first, out.Sessions, out.UnreadLines)
	writeIndexSize(w, out.Size)
	fmt.Fprintf(w, "index budget=%d proposals=%d\n", out.Budget, len(out.Proposals))
	if len(out.NoPromotions) > 0 {
		fmt.Fprintf(w, "no additions proposed: %s\n", strings.Join(out.NoPromotions, ", "))
	}
	if len(out.NoDemotions) > 0 {
		fmt.Fprintf(w, "no removals proposed: %s\n", strings.Join(out.NoDemotions, ", "))
	}
	writeReasonCounts(w, "lines kept", out.Kept)
	writeReasonCounts(w, "notes used enough but not proposed", out.NotPromoted)
	for i, p := range out.Proposals {
		fmt.Fprintf(w, "proposal %d %s\n", i+1, p.Kind)
		writePlacementChange(w, "add", "+ ", p.Add, out.Private)
		writePlacementChange(w, "remove", "- ", p.Remove, out.Private)
		if p.Add != nil && p.SizeAfter.State == cortexindex.SizeOver {
			fmt.Fprintf(w, "  notice: after this change, %s\n", p.SizeAfter.Notice())
		}
	}
	if all := out.SizeAfterAdditions; all != nil && all.State == cortexindex.SizeOver {
		fmt.Fprintf(w, "notice: after every addition above, with no separate removal, %s\n", all.Notice())
	}
	if len(out.Proposals) > 0 && !out.Private {
		fmt.Fprintln(w, "note names and index lines hidden; add --private to show them")
	}
	fmt.Fprintln(w, "limits of this evidence:")
	for _, l := range out.Limits {
		fmt.Fprintf(w, "  %s\n", l)
	}
	fmt.Fprintln(w, "nothing was written; a person decides and edits the index")
}

func writeReasonCounts(w io.Writer, label string, counts map[string]int) {
	if len(counts) == 0 {
		return
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%s=%d", k, counts[k])
	}
	fmt.Fprintf(w, "%s: %s\n", label, strings.Join(keys, " "))
}

func writePlacementChange(w io.Writer, label, mark string, c *cortexplacement.Change, private bool) {
	if c == nil {
		return
	}
	if private {
		at := ""
		if c.Line > 0 {
			at = fmt.Sprintf(" (index line %d)", c.Line)
		}
		fmt.Fprintf(w, "  %s %s%s\n  %s%s\n", label, c.Path, at, mark, c.Text)
	} else {
		fmt.Fprintf(w, "  %s one line\n", label)
	}
	for _, ev := range c.Evidence {
		fmt.Fprintf(w, "    evidence: %s\n", ev)
	}
	if c.MarkKey != "" {
		fmt.Fprintf(w, "    to record that it is left out on purpose, add to the note's front matter: %s: <short reason>\n", c.MarkKey)
	}
}
