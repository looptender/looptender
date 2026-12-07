package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/cortexrecords"
)

type cortexRecordFiles []string

func (f *cortexRecordFiles) String() string { return "" }
func (f *cortexRecordFiles) Set(s string) error {
	if len(*f) >= cortexrecords.MaxFiles || len(s) > 4096 {
		return errors.New("input_bound_exceeded")
	}
	*f = append(*f, s)
	return nil
}

type cortexRecordScopes []string

func (s *cortexRecordScopes) String() string { return "" }
func (s *cortexRecordScopes) Set(v string) error {
	if len(*s) >= cortexrecords.MaxPacketScopes || len(v) > cortexrecords.MaxScopeBytes {
		return errors.New("invalid_packet_scope")
	}
	*s = append(*s, v)
	return nil
}

func cortexRecordsCommand(e env, args []string) int {
	if len(args) > 0 && args[0] == "append" {
		return cortexRecordsAppendCommand(e, args[1:])
	}
	if len(args) > 0 && args[0] == "revise" {
		return cortexRecordsReviseCommand(e, args[1:])
	}
	fl := flag.NewFlagSet("cortex records", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	var files cortexRecordFiles
	fl.Var(&files, "file", "absolute Markdown file; repeat for the complete relation set")
	private := fl.Bool("private", false, "include supplied record text and sources")
	asJSON := fl.Bool("json", false, "JSON output with the same privacy boundary")
	format := fl.String("format", "summary", "summary, handoff, packet, packet-compact, feedback or queue (handoff, packet, packet-compact and feedback require --private; queue without it prints counts)")
	var scopes cortexRecordScopes
	fl.Var(&scopes, "scope", "exact supplied scope for packet; repeatable")
	maxBytes := fl.Int("max-bytes", cortexrecords.DefaultPacketBytes, "packet final UTF-8 byte limit (maximum 4194304)")
	err := fl.Parse(args)
	packetFlags := false
	fl.Visit(func(f *flag.Flag) {
		if f.Name == "scope" || f.Name == "max-bytes" {
			packetFlags = true
		}
	})
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(e.stdout, "usage: looptender cortex records --file /absolute/memory.md [--file /absolute/other.md] [--private] [--json] [--format summary|handoff|packet|packet-compact|feedback|queue] [--scope SCOPE ...] [--max-bytes N]\n       "+cortexAppendUsage+"\n       "+cortexReviseUsage)
		return 0
	}
	if err != nil || fl.NArg() != 0 || len(files) == 0 || (*format != "summary" && *format != "handoff" && *format != "packet" && *format != "packet-compact" && *format != "feedback" && *format != "queue") ||
		(packetFlags && *format != "packet" && *format != "packet-compact") || (*format == "packet-compact" && *asJSON) {
		e.errf("cortex records: invalid_arguments")
		return exitUsage
	}
	if (*format == "handoff" || *format == "packet" || *format == "packet-compact" || *format == "feedback") && !*private {
		e.errf("cortex records: private_required")
		return exitUsage
	}
	failRecord := func(f cortexRecordsFailure) int {
		return writeCortexRecordsFailure(e, "cortex records", *asJSON, *private, f)
	}
	fail := func(code string) int { return failRecord(cortexRecordsFailure{Code: code}) }
	var inputs []cortexrecords.MarkdownFile
	total := 0
	seen := map[string]bool{}
	for i, p := range files {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ToLower(filepath.Ext(p)) != ".md" || seen[p] {
			return fail("invalid_file_selection")
		}
		seen[p] = true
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
	if *format == "packet" || *format == "packet-compact" {
		render := cortexrecords.ScopePacket
		if *format == "packet-compact" {
			render = cortexrecords.CompactPacket
		}
		packet, err := render(inputs, cortexrecords.PacketRequest{Scopes: scopes, MaxBytes: *maxBytes, JSON: *asJSON})
		if err != nil {
			var refusal *cortexrecords.RefusalError
			if errors.As(err, &refusal) {
				return failRecord(cortexRecordsRefusal(refusal))
			}
			return fail("record_input_refused")
		}
		n, err := e.stdout.Write(packet)
		if err != nil || n != len(packet) {
			return 1
		}
		return 0
	}
	result, err := cortexrecords.Evaluate(inputs)
	if err != nil {
		var refusal *cortexrecords.RefusalError
		if errors.As(err, &refusal) {
			return failRecord(cortexRecordsRefusal(refusal))
		}
		return fail("record_input_refused")
	}
	if *format == "queue" {
		return cortexRecordsQueueOutput(e, result, *private, *asJSON)
	}
	var output any = result.Summary
	if *private {
		result.Summary.Redacted = false
		output = result
	}
	if *format == "handoff" {
		preview := cortexrecords.PrivateHandoff(result)
		if *asJSON {
			output = struct {
				Preview string `json:"preview"`
			}{preview}
		} else {
			n, err := io.WriteString(e.stdout, preview)
			if err != nil || n != len(preview) {
				return 1
			}
			return 0
		}
	}
	if *asJSON || *private {
		b, err := json.MarshalIndent(output, "", "  ")
		if err != nil {
			return fail("output_refused")
		}
		b = append(b, '\n')
		n, err := e.stdout.Write(b)
		if err != nil || n != len(b) {
			return 1
		}
		return 0
	}
	s := result.Summary
	summary := fmt.Sprintf("%s; runtime_authority=none\nfiles=%d plain_markdown_files=%d records=%d asserted_superseded=%d conflict_pairs=%d unknown=%d review_needed=%d\n", s.TrustBoundary, s.ScannedFiles, s.PlainMarkdownFiles, s.RecordCount, s.AssertedSupersededCount, s.UnresolvedConflictPairs, s.UnknownCount, s.ReviewNeededCount)
	if n := s.WarningCounts[cortexrecords.WarnObligationWithoutCue]; n > 0 {
		summary += fmt.Sprintf("warning: %s=%d (an active lane obligation with neither fireOn nor appliesTo reaches an agent only if it happens to read it; add a cue, and name the work that triggers it in the claim)\n", cortexrecords.WarnObligationWithoutCue, n)
	}
	n, err := io.WriteString(e.stdout, summary)
	if err != nil || n != len(summary) {
		return 1
	}
	return 0
}

type cortexRecordsFailure struct {
	Code     string `json:"code"`
	RecordID string `json:"recordId,omitempty"`
	Field    string `json:"field,omitempty"`
}

func cortexRecordsRefusal(r *cortexrecords.RefusalError) cortexRecordsFailure {
	return cortexRecordsFailure{Code: string(r.Code), RecordID: r.RecordID, Field: r.Field}
}

func writeCortexRecordsFailure(e env, command string, asJSON, private bool, f cortexRecordsFailure) int {
	if !private {
		f.RecordID = ""
	}
	if asJSON {
		b, _ := json.Marshal(f)
		fmt.Fprintln(e.stdout, string(b))
		return 1
	}
	var detail []string
	if f.Field != "" {
		detail = append(detail, "field "+f.Field)
	}
	if f.RecordID != "" {
		detail = append(detail, "record "+f.RecordID)
	}
	if len(detail) > 0 {
		e.errf("%s: %s (%s)", command, f.Code, strings.Join(detail, ", "))
	} else {
		e.errf("%s: %s", command, f.Code)
	}
	return 1
}

func cortexRecordsQueueOutput(e env, result cortexrecords.Result, private, asJSON bool) int {
	items, counts := cortexrecords.FeedbackQueue(result)
	var text string
	switch {
	case private:
		if items == nil {
			items = []cortexrecords.QueueItem{}
		}
		b, err := json.MarshalIndent(struct {
			TrustBoundary    string                    `json:"trustBoundary"`
			RuntimeAuthority string                    `json:"runtimeAuthority"`
			Counts           cortexrecords.QueueCounts `json:"counts"`
			Queue            []cortexrecords.QueueItem `json:"queue"`
		}{cortexrecords.TrustBoundary, cortexrecords.RuntimeAuthority, counts, items}, "", "  ")
		if err != nil {
			return 1
		}
		text = string(b) + "\n"
	case asJSON:
		b, err := json.Marshal(counts)
		if err != nil {
			return 1
		}
		text = string(b) + "\n"
	default:
		text = fmt.Sprintf("%s; runtime_authority=none\nfeedback_queue open=%d needs_proposal=%d needs_evaluation=%d needs_disposition=%d needs_reconcile=%d\n", cortexrecords.TrustBoundary, counts.Open, counts.NeedsProposal, counts.NeedsEvaluation, counts.NeedsDisposition, counts.NeedsReconcile)
	}
	n, err := io.WriteString(e.stdout, text)
	if err != nil || n != len(text) {
		return 1
	}
	return 0
}
