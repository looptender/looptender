package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/cortexrecords"
)

const cortexReviseUsage = "usage: looptender cortex records revise --file /absolute/feedback.md [--file /absolute/other.md ...] --memory-dir /absolute/memory [--private] [--json] [--apply --plan sha256:...]"

// Bounds on the notes revise reads: the top-level .md files of the memory
// directory plus the notes a superseded record's sourceRef names.
const (
	cortexReviseMaxNotes      = 512
	cortexReviseMaxTotalBytes = 32 << 20
)

// cortexRecordsReviseCommand proposes supersession notes for memory notes
// that still state a fact an accepted feedback proposal superseded. It is a
// dry run unless --apply is given with the --plan digest of a reviewed
// private dry run; then it adds exactly that plan's lines, note by note.
func cortexRecordsReviseCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex records revise", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	var files cortexRecordFiles
	fl.Var(&files, "file", "absolute Markdown records file; repeat for the complete relation set")
	memoryDir := fl.String("memory-dir", "", "absolute memory directory whose notes are checked")
	private := fl.Bool("private", false, "include the proposed diff, record IDs and note names")
	asJSON := fl.Bool("json", false, "JSON output with the same privacy boundary")
	apply := fl.Bool("apply", false, "add the reviewed plan's lines to the notes")
	planDigest := fl.String("plan", "", "digest of the reviewed plan; required with --apply")
	err := fl.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(e.stdout, cortexReviseUsage)
		return 0
	}
	root := *memoryDir
	if err != nil || fl.NArg() != 0 || len(files) == 0 || !filepath.IsAbs(root) || filepath.Clean(root) != root || *apply != (*planDigest != "") {
		e.errf("cortex records revise: invalid_arguments")
		return exitUsage
	}
	failRecord := func(code, recordID string) int {
		if !*private {
			recordID = ""
		}
		if *asJSON {
			b, _ := json.Marshal(struct {
				Code     string `json:"code"`
				RecordID string `json:"recordId,omitempty"`
			}{code, recordID})
			fmt.Fprintln(e.stdout, string(b))
		} else if recordID != "" {
			e.errf("cortex records revise: %s (record %s)", code, recordID)
		} else {
			e.errf("cortex records revise: %s", code)
		}
		return 1
	}
	fail := func(code string) int { return failRecord(code, "") }

	var inputs []cortexrecords.MarkdownFile
	total := 0
	recordFiles := map[string]bool{}
	for i, p := range files {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ToLower(filepath.Ext(p)) != ".md" || recordFiles[p] {
			return fail("invalid_file_selection")
		}
		recordFiles[p] = true
		data, err := readCortexRecordFile(p, cortexrecords.MaxFileBytes)
		if err != nil {
			return fail("file_read_refused")
		}
		total += len(data)
		if total > cortexrecords.MaxTotalBytes {
			return fail("input_bound_exceeded")
		}
		inputs = append(inputs, cortexrecords.MarkdownFile{RelativePath: fmt.Sprintf("file-%03d.md", i+1), Content: data})
	}
	result, err := cortexrecords.Evaluate(inputs)
	if err != nil {
		var refusal *cortexrecords.RefusalError
		if errors.As(err, &refusal) {
			return failRecord(string(refusal.Code), refusal.RecordID)
		}
		return fail("record_input_refused")
	}
	notes, code := readCortexReviseNotes(root, cortexrecords.RevisionSourceRefs(result, root), recordFiles)
	if code != "" {
		return fail(code)
	}
	plan := cortexrecords.PlanRevisions(result, notes, root)

	if *apply {
		if plan.Digest == "" || plan.Digest != *planDigest {
			return fail("plan_changed")
		}
		for i, n := range plan.Notes {
			if err := replaceCortexRecordFile(filepath.Join(root, filepath.FromSlash(n.Note)), n.Before, n.After); err != nil {
				// Notes before this one are already revised; say how many.
				e.errf("cortex records revise: %s after notes=%d", err.Error(), i)
				return 1
			}
		}
	}

	var text string
	c := plan.Counts
	mode := "dry_run"
	if *apply {
		mode = "applied"
	}
	switch {
	case *asJSON:
		var out any = struct {
			TrustBoundary    string                       `json:"trustBoundary"`
			RuntimeAuthority string                       `json:"runtimeAuthority"`
			Mode             string                       `json:"mode"`
			Counts           cortexrecords.RevisionCounts `json:"counts"`
		}{cortexrecords.TrustBoundary, cortexrecords.RuntimeAuthority, mode, c}
		if *private {
			out = struct {
				TrustBoundary    string                       `json:"trustBoundary"`
				RuntimeAuthority string                       `json:"runtimeAuthority"`
				Mode             string                       `json:"mode"`
				Counts           cortexrecords.RevisionCounts `json:"counts"`
				Plan             string                       `json:"plan,omitempty"`
				Revisions        []cortexrecords.Revision     `json:"revisions"`
				Unmatched        []string                     `json:"unmatched"`
				Skipped          []cortexrecords.RevisionSkip `json:"skipped"`
				Diff             string                       `json:"diff"`
			}{cortexrecords.TrustBoundary, cortexrecords.RuntimeAuthority, mode, c, plan.Digest, plan.Revisions, plan.Unmatched, plan.Skipped, plan.Diff}
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return 1
		}
		text = string(b) + "\n"
	default:
		text = fmt.Sprintf("%s; runtime_authority=none\nrevisions mode=%s proposed=%d notes=%d already_noted=%d unmatched=%d skipped=%d accepted_proposals=%d superseded_records=%d\n", cortexrecords.TrustBoundary, mode, c.Revisions, c.Notes, c.AlreadyNoted, c.Unmatched, c.Skipped, c.AcceptedProposals, c.SupersededRecords)
		if *private {
			var b strings.Builder
			b.WriteString(text)
			if plan.Digest != "" {
				fmt.Fprintf(&b, "plan %s\n", plan.Digest)
			}
			for _, id := range plan.Unmatched {
				fmt.Fprintf(&b, "unmatched %s\n", id)
			}
			for _, s := range plan.Skipped {
				fmt.Fprintf(&b, "skipped proposal=%s superseded=%s reason=%s\n", s.ProposalID, s.SupersededID, s.Reason)
			}
			for _, r := range plan.Revisions {
				if len(r.ReviewReasons) > 0 {
					fmt.Fprintf(&b, "review %s:%d %s\n", r.Note, r.Line, r.ReviewReasons[0])
				}
			}
			b.WriteString(plan.Diff)
			text = b.String()
		}
	}
	n, err := io.WriteString(e.stdout, text)
	if err != nil || n != len(text) {
		return 1
	}
	return 0
}

// readCortexReviseNotes reads the top-level .md notes of root and the notes
// refs name, skipping hidden entries, symbolic links, anything not a regular
// .md file and the records files themselves. Each note goes through the
// no-follow reader. A named note that does not exist is left out; any other
// refusal, or too many notes or bytes, refuses the whole run so a plan never
// silently covers part of the directory.
func readCortexReviseNotes(root string, refs []string, exclude map[string]bool) ([]cortexrecords.MarkdownFile, string) {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return nil, "memory_dir_unavailable"
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, "memory_dir_unavailable"
	}
	var names []string
	for _, d := range entries {
		name := d.Name()
		if strings.HasPrefix(name, ".") || !d.Type().IsRegular() || strings.ToLower(filepath.Ext(name)) != ".md" {
			continue
		}
		names = append(names, name)
	}
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, r := range refs {
		if !seen[r] {
			names = append(names, r)
			seen[r] = true
		}
	}
	sort.Strings(names)
	var notes []cortexrecords.MarkdownFile
	total := 0
	for _, rel := range names {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if exclude[abs] || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") {
			continue
		}
		if len(notes) == cortexReviseMaxNotes {
			return nil, "input_bound_exceeded"
		}
		data, err := readCortexRecordFile(abs, cortexrecords.MaxFileBytes)
		if err != nil {
			if _, statErr := os.Lstat(abs); errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return nil, "note_read_refused"
		}
		total += len(data)
		if total > cortexReviseMaxTotalBytes {
			return nil, "input_bound_exceeded"
		}
		notes = append(notes, cortexrecords.MarkdownFile{RelativePath: rel, Content: data})
	}
	return notes, ""
}
