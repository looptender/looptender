package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/cortexgaps"
	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
)

type cortexStartupReport struct {
	IndexSize      cortexindex.Size `json:"indexSize"`
	OversizedPaths []string         `json:"oversizedPaths,omitempty"`
	OversizedMore  int              `json:"oversizedMore,omitempty"`
	WakeDue        *int             `json:"wakeDue"`
	Checks         []string         `json:"attention"`
}

func (r *cortexStartupReport) add(format string, args ...any) {
	r.Checks = append(r.Checks, fmt.Sprintf(format, args...))
}

func (r *cortexStartupReport) print(w io.Writer) {
	if len(r.Checks) == 0 {
		fmt.Fprintln(w, "memory ok")
		return
	}
	fmt.Fprintf(w, "memory needs attention: %d\n", len(r.Checks))
	for _, line := range r.Checks {
		fmt.Fprintln(w, line)
	}
}

func cortexStartupCheck(root string, cfg *config.Config, index []byte, files []cortexindex.File, scan cortexrecall.Acquisition, out cortexCheckOutput, private bool) *cortexStartupReport {
	r := &cortexStartupReport{IndexSize: cortexindex.MeasureSize(index), Checks: []string{}}
	for _, gap := range []struct{ kind, fix string }{
		{cortexgaps.DecisionNoteMissing, "Restore the referenced note or correct the decision link."},
		{cortexgaps.NoteNotIndexed, "Link the note from MEMORY.md or check its left-out mark."},
		{cortexgaps.IndexTargetMissing, "Repair the broken link in MEMORY.md."},
		{cortexgaps.NoteEmpty, "Recover the missing text from a verified copy."},
	} {
		if n := out.Counts[gap.kind]; n > 0 {
			r.add("%s (%d). %s See cortex check --private for locations.", gap.kind, n, gap.fix)
		}
	}
	if s := r.IndexSize; s.State != cortexindex.SizeOK {
		r.add("MEMORY.md load limit for Claude Code (%s, %d/%d bytes, %d/%d lines). Shorten or combine entries.", s.State, s.Bytes, s.LimitBytes, s.Lines, s.LimitLines)
	}
	r.OversizedPaths, r.OversizedMore = scan.Oversized()
	if !private {
		r.OversizedMore += len(r.OversizedPaths)
		r.OversizedPaths = nil
	}
	for _, path := range r.OversizedPaths {
		r.add("%q exceeds 256 KiB. Recall skips it. Search it directly.", path)
	}
	if r.OversizedMore > 0 {
		r.add("Oversized files not listed (%d). Search Markdown files over 256 KiB directly.", r.OversizedMore)
	}
	now := cortexDueNow()
	writes := observeCortexWrites(root, now)
	if writes.Invalid != 0 || (writes.Journal != "present" && writes.Journal != "absent") {
		r.add("Write journal incomplete or unreadable. Verify recent decisions against the notes and index.")
	}
	if n := len(writes.Unattributed); n > 0 {
		r.add("Files differ from the write journal (%d). Check cortex status for direct edits or an interrupted write before retrying.", n)
	}
	if out.Truncated || out.SkippedFiles > 0 || len(files) > cortexrecall.MaxFiles {
		r.add("Wake obligations could not be checked on a complete scan. Run cortex due --at wake and inspect the scan limits or unreadable files.")
		return r
	}
	m := cortexObligationMemory{cfg: cfg}
	for _, f := range files {
		if bytes.Contains(f.Content, []byte("cortex-record")) {
			m.files = append(m.files, cortexrecords.MarkdownFile{RelativePath: f.Path, Content: f.Content})
		}
	}
	due, failure := cortexDueFromMemory(m, cortexDueRequest{At: "wake", Limit: cortexDueDefaultLimit}, now)
	if failure != nil {
		r.add("Wake obligations could not be checked (%s). Run cortex due --at wake and review the records.", failure.Code)
		return r
	}
	if due.DeferralsNotApplied {
		r.add("Deferrals could not be applied. Verify them before acting on wake obligations.")
	}
	count := len(due.Items) + due.More
	r.WakeDue = &count
	if count > 0 {
		var ids []string
		if private {
			for _, item := range due.Items {
				ids = append(ids, item.ID)
			}
		}
		label := fmt.Sprintf("Obligations due at wake (%d)", count)
		if len(ids) > 0 {
			label += " " + strings.Join(ids, ", ")
		}
		r.add("%s. Review cortex due --at wake. These grant no permission.", label)
	}
	return r
}
