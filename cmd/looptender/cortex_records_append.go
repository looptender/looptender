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

const cortexAppendUsage = "usage: looptender cortex records append --file /absolute/feedback.md [--context /absolute/other.md ...] --record /absolute/record.json [--private] [--json]"

// cortexRecordsAppendCommand appends one feedback record to one explicitly
// named file. It is the only Cortex records writer: it validates the target
// and every --context file as one set, fills the evaluation or disposition
// binding from the current records, validates again with the new record and
// replaces the target atomically. Context files are only read.
func cortexRecordsAppendCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex records append", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	target := fl.String("file", "", "absolute Markdown feedback records file to append to")
	var context cortexRecordFiles
	fl.Var(&context, "context", "absolute Markdown file read for validation only; repeatable")
	recordPath := fl.String("record", "", "absolute .json file holding the record to append")
	private := fl.Bool("private", false, "include the appended record ID and binding")
	asJSON := fl.Bool("json", false, "JSON output with the same privacy boundary")
	err := fl.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(e.stdout, cortexAppendUsage)
		return 0
	}
	if err != nil || fl.NArg() != 0 || *target == "" || *recordPath == "" {
		e.errf("cortex records append: invalid_arguments")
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
			e.errf("cortex records append: %s (record %s)", code, recordID)
		} else {
			e.errf("cortex records append: %s", code)
		}
		return 1
	}
	fail := func(code string) int { return failRecord(code, "") }
	cleanAbs := func(p, ext string) bool {
		return filepath.IsAbs(p) && filepath.Clean(p) == p && strings.ToLower(filepath.Ext(p)) == ext
	}
	paths := append([]string{*target}, context...)
	if len(paths) > cortexrecords.MaxFiles {
		return fail("input_bound_exceeded")
	}
	seen := map[string]bool{}
	var inputs []cortexrecords.MarkdownFile
	total := 0
	for i, p := range paths {
		if !cleanAbs(p, ".md") || seen[p] {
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
	if !cleanAbs(*recordPath, ".json") {
		return fail("invalid_file_selection")
	}
	record, err := readCortexRecordFile(*recordPath, cortexrecords.MaxBlockBytes)
	if err != nil {
		return fail("file_read_refused")
	}
	result, err := cortexrecords.AppendFeedback(inputs, 0, record)
	if err != nil {
		var refusal *cortexrecords.RefusalError
		if errors.As(err, &refusal) {
			return failRecord(string(refusal.Code), refusal.RecordID)
		}
		return fail("record_input_refused")
	}
	if len(result.Content) > cortexrecords.MaxFileBytes {
		return fail("input_bound_exceeded")
	}
	if err := replaceCortexRecordFile(*target, inputs[0].Content, result.Content); err != nil {
		if err.Error() == "file_locked" && !*asJSON {
			// Nothing was written and nothing waits: the command reads the
			// file afresh, so running it again once the other writer is done
			// is safe.
			e.errf("cortex records append: file_locked (another append holds this file; nothing was written; run the command again)")
			return 1
		}
		return fail(err.Error())
	}
	out := struct {
		Appended string `json:"appended"`
		Stage    string `json:"stage"`
		ID       string `json:"id,omitempty"`
		Binding  string `json:"binding,omitempty"`
		Status   string `json:"status,omitempty"`
	}{Appended: "feedback_record", Stage: result.Item.Stage}
	if *private {
		out.ID, out.Binding, out.Status = result.Item.ID, result.Item.Binding, result.Item.Status
	}
	var text string
	if *asJSON {
		b, _ := json.Marshal(out)
		text = string(b) + "\n"
	} else {
		text = fmt.Sprintf("appended feedback record stage=%s\n", out.Stage)
		if *private {
			text = fmt.Sprintf("appended feedback record stage=%s id=%s status=%s binding=%s\n", out.Stage, out.ID, out.Status, out.Binding)
		}
	}
	// The file is already replaced; a failed write here only loses the report.
	n, err := io.WriteString(e.stdout, text)
	if err != nil || n != len(text) {
		return 1
	}
	return 0
}
