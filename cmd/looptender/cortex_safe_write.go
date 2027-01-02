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
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexgaps"
	"github.com/looptender/looptender/internal/cortexindex"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/cortexrecall"
)

const (
	cortexNoteUsage      = "usage: looptender cortex note append (--memory DIR | -c looptender.yaml) --file RELATIVE.md [--stamp=true|false] [--text TEXT] [--loop NAME] [--lane NAME | --automation] [--json] < text"
	cortexIndexLineUsage = "usage: looptender cortex index line add|replace|digest (--memory DIR | -c looptender.yaml) [--line TEXT] [--expect DIGEST --old TEXT --new TEXT] [--loop NAME] [--lane NAME | --automation] [--json]"
	cortexDecisionUsage  = "usage: looptender cortex decision add (--memory DIR | -c looptender.yaml) (--note NAME [--description TEXT] | --one-off) [--away ID] [--record RELATIVE.md] [--text TEXT] [--loop NAME] [--lane NAME | --automation] [--json] < text"
	cortexCheckUsage     = "usage: looptender cortex check (--memory DIR | -c looptender.yaml) [--record RELATIVE.md ...] [--startup] [--private] [--json]"

	cortexDefaultDecisionRecord = "coordinator/DECISIONS.md"
	cortexMaxTextBytes          = 64 << 10
	cortexMaxDescription        = 150
	cortexMaxIndexLine          = 300
	exitCortexGaps              = 3
)

var (
	cortexJournalRotateBytes           = 4 << 20
	cortexSafeStdin          io.Reader = os.Stdin
	cortexRelSegment                   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	cortexAgentMarker                  = []string{"BB_THREAD_ID", control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"}
)

type cortexWriteOp struct {
	rel     string
	max     int64
	archive string
	create  bool
	perm    uint32
	journal string
	away    string
	update  func(op *cortexWriteOp) ([]byte, error)
	before  []byte
	existed bool
	after   []byte
}

func cortexWriteOpsValid(ops []*cortexWriteOp) error {
	seen := map[string]bool{}
	for _, op := range ops {
		key := strings.ToLower(op.rel)
		if op.rel == "" || path.Clean(op.rel) != op.rel || path.IsAbs(op.rel) || strings.HasPrefix(op.rel, "../") || op.rel == ".." || seen[key] {
			return errors.New("file_write_refused")
		}
		seen[key] = true
	}
	return nil
}

func cortexComputeOps(ops []*cortexWriteOp) error {
	for _, op := range ops {
		after, err := op.update(op)
		if err != nil {
			return err
		}
		op.after = after
	}
	return nil
}

func cortexJournalOp(ops []*cortexWriteOp, by cortexjournal.By, now time.Time, written *[]cortexjournal.Entry) *cortexWriteOp {
	return &cortexWriteOp{rel: cortexjournal.Path, max: cortexJournalMaxBytes, create: true, update: func(op *cortexWriteOp) ([]byte, error) {
		var add []cortexjournal.Entry
		for _, o := range ops {
			if o.journal == "" {
				continue
			}
			e := cortexjournal.Entry{Op: o.journal, File: o.rel, After: cortexjournal.Digest(o.after), Size: int64(len(o.after)), Time: now, By: by, Away: o.away}
			if o.existed {
				e.Before = cortexjournal.Digest(o.before)
			}
			add = append(add, e)
		}
		before := op.before
		if size := len(before) + 512*len(add); size > cortexJournalRotateBytes {
			entries, _ := cortexjournal.Parse(before)
			before = cortexjournal.Compact(entries)
			op.archive = fmt.Sprintf("writes-%d.jsonl", cortexjournal.LastSeq(entries))
		}
		out, done, err := cortexjournal.Append(before, add...)
		if err != nil {
			return nil, err
		}
		*written = done
		return out, nil
	}}
}

func cortexCommit(root string, by cortexjournal.By, now time.Time, ops ...*cortexWriteOp) ([]cortexjournal.Entry, error) {
	var written []cortexjournal.Entry
	all := append(append([]*cortexWriteOp{}, ops...), cortexJournalOp(ops, by, now, &written))
	if err := cortexLockedWrite(root, all); err != nil {
		return nil, err
	}
	return written, nil
}

func cortexUserRel(rel string) (string, bool) {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	if rel == "" || len(rel) > 200 || path.IsAbs(rel) || path.Clean(rel) != rel || strings.ToLower(path.Ext(rel)) != ".md" {
		return "", false
	}
	parts := strings.Split(rel, "/")
	if len(parts) > 8 {
		return "", false
	}
	for _, p := range parts {
		if !cortexRelSegment.MatchString(p) {
			return "", false
		}
	}
	return rel, true
}

type cortexSafeFlags struct {
	memDir, cfgPath, loop, lane *string
	automation, asJSON          *bool
}

func newCortexSafeFlags(name string) (*flag.FlagSet, cortexSafeFlags) {
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	return fl, cortexSafeFlags{
		memDir:     fl.String("memory", "", "project memory directory (a symbolic link to it is resolved once)"),
		cfgPath:    fl.String("c", "", configFlagHelp("loop configuration path; its memory directory and loop name are used")),
		loop:       fl.String("loop", "", "loop name recorded in the stamp and journal"),
		lane:       fl.String("lane", "", "write as this lane"),
		automation: fl.Bool("automation", false, "write as a scheduled run (such as a sweep) of the loop named by -c or --loop"),
		asJSON:     fl.Bool("json", false, "print the result as JSON"),
	}
}

func (f cortexSafeFlags) resolve(e env, name string, fl *flag.FlagSet) (root, loop, code string) {
	if !cortexSafeSupported() {
		return "", "", "safe_write_unsupported"
	}
	if *f.memDir != "" && *f.cfgPath != "" {
		return "", "", "invalid_arguments"
	}
	if *f.memDir != "" {
		root, code = cortexResolveMemoryDir(*f.memDir)
		return root, "", code
	}
	if !configDefault(e, name, fl, f.cfgPath) {
		return "", "", "invalid_arguments"
	}
	dir, code := cortexDedupeLoopDir(*f.cfgPath)
	if code != "" {
		return "", "", code
	}
	if cfg, err := config.Load(*f.cfgPath); err == nil {
		loop = cfg.Loop.Name
	}
	root, code = cortexResolveMemoryDir(dir)
	return root, loop, code
}

func cortexResolveMemoryDir(raw string) (string, string) {
	if !filepath.IsAbs(raw) {
		return "", "memory_dir_unavailable"
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(raw))
	if err != nil {
		return "", "memory_dir_unavailable"
	}
	if o := control.ObserveMemoryDir(resolved); o.State != control.MemoryDirPresent {
		return "", "memory_dir_" + o.State
	}
	return resolved, ""
}

func cortexAgentSession() bool {
	for _, n := range cortexAgentMarker {
		if _, ok := os.LookupEnv(n); ok {
			return true
		}
	}
	return false
}

func (f cortexSafeFlags) by(cfgLoop string) (cortexjournal.By, string) {
	loop := cfgLoop
	if *f.loop != "" {
		if cfgLoop != "" && *f.loop != cfgLoop {
			return cortexjournal.By{}, "loop_mismatch"
		}
		loop = *f.loop
	}
	var b cortexjournal.By
	switch {
	case *f.automation && *f.lane != "":
		return b, "invalid_arguments"
	case *f.automation:
		b = cortexjournal.By{Kind: cortexjournal.ByAutomation, Loop: loop}
	case *f.lane != "":
		b = cortexjournal.By{Kind: cortexjournal.ByLane, Lane: *f.lane, Loop: loop}
	case cortexAgentSession():
		b = cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: loop}
	default:
		b = cortexjournal.By{Kind: cortexjournal.ByPerson, Loop: loop}
	}
	if b.Kind != cortexjournal.ByPerson && loop == "" {
		return b, "by_loop_required"
	}
	if err := b.Validate(); err != nil {
		return b, err.Error()
	}
	return b, ""
}

func cortexReadText(flagText string, visited bool) (string, string) {
	var raw []byte
	if visited {
		raw = []byte(flagText)
	} else {
		b, err := io.ReadAll(io.LimitReader(cortexSafeStdin, cortexMaxTextBytes+1))
		if err != nil {
			return "", "text_unreadable"
		}
		raw = b
	}
	if len(raw) > cortexMaxTextBytes {
		return "", "text_too_large"
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return "", "text_invalid"
	}
	text := strings.TrimRight(strings.ReplaceAll(string(raw), "\r\n", "\n"), " \t\n")
	text = strings.TrimLeft(text, "\n")
	if strings.TrimSpace(text) == "" {
		return "", "text_empty"
	}
	return text, ""
}

func cortexEOL(before []byte) string {
	if bytes.Contains(before, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func cortexWithEOL(text, eol string) string {
	if eol == "\n" {
		return text
	}
	return strings.ReplaceAll(text, "\n", eol)
}

func cortexAppendBlock(before []byte, stamp, text string) []byte {
	eol := cortexEOL(before)
	out := append([]byte{}, before...)
	if len(out) > 0 {
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, eol...)
		}
		if !bytes.HasSuffix(out, []byte("\n"+eol)) && !bytes.HasSuffix(out, []byte(eol+eol)) {
			out = append(out, eol...)
		}
	}
	if stamp != "" {
		out = append(append(out, stamp...), eol...)
	}
	return append(append(out, cortexWithEOL(text, eol)...), eol...)
}

func cortexSafeFail(e env, name string, asJSON bool, code string) int {
	msg := cortexSafeMessage(code)
	if asJSON {
		b, _ := json.Marshal(map[string]string{"operation": name, "error": code, "message": msg})
		fmt.Fprintln(e.stdout, string(b))
	}
	e.errf("%s: %s: %s", name, code, msg)
	if code == "invalid_arguments" {
		return exitUsage
	}
	return exitFailed
}

func cortexSafeMessage(code string) string {
	switch code {
	case "file_locked":
		return "another writer holds this file; try again"
	case "file_changed", "index_changed":
		return "the file changed since it was read; read it again and retry"
	case "file_missing":
		return "the file does not exist in the project memory"
	case "safe_write_unsupported":
		return "this platform has no no-follow exclusive file lock in looptender yet; edit the file directly (it shows as an unattributed write)"
	case "by_loop_required":
		return "an agent session writes as its loop: pass -c looptender.yaml or --loop NAME"
	case "duplicate_target":
		return "an index line already links that note"
	case "target_missing":
		return "the line links a note that does not exist"
	case "description_required":
		return "a new or unindexed note needs --description for its index line"
	case "note_exists":
		return "a note at that path already exists"
	case "away_unknown":
		return "no absence with that id is recorded; the wake and `looptender away status` name the current one"
	case "away_unchecked":
		return "what that absence covers could not be checked, because the away records, the loop registry or a configuration could not be read; record the decision without --away, or try again"
	case "away_out_of_scope":
		return "that absence does not cover this loop and this project memory; record the decision without --away"
	case "invalid_arguments":
		return "see --help"
	}
	return "refused"
}

func cortexPrintResult(e env, asJSON bool, v any, text string) int {
	if asJSON {
		b, err := json.Marshal(v)
		if err != nil {
			return exitFailed
		}
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	fmt.Fprintln(e.stdout, text)
	return exitOK
}

type cortexWriteResult struct {
	Operation string                `json:"operation"`
	Files     []string              `json:"files"`
	By        cortexjournal.By      `json:"by"`
	Journal   []cortexjournal.Entry `json:"journal"`
	Digest    string                `json:"indexDigest,omitempty"`
	IndexSize *cortexindex.Size     `json:"indexSize,omitempty"`

	AwayEndedAt time.Time `json:"awayEndedAt,omitzero"`
	AwayEndedBy string    `json:"awayEndedBy,omitempty"`
	AwayOn      string    `json:"awayOn,omitempty"`
	AwayUnknown bool      `json:"awayUnknown,omitempty"`
}

func cortexWriteText(r cortexWriteResult) string {
	seqs := make([]string, 0, len(r.Journal))
	for _, j := range r.Journal {
		seqs = append(seqs, fmt.Sprintf("%s #%d", j.File, j.Seq))
	}
	return fmt.Sprintf("%s by %s: %s", r.Operation, r.By.Label(), strings.Join(seqs, ", "))
}

func cortexNoteIndexSize(r *cortexWriteResult, index []byte) string {
	size := cortexindex.MeasureSize(index)
	r.IndexSize = &size
	if n := size.Notice(); n != "" {
		return "\nnotice: " + n
	}
	return ""
}

func cortexNoteCommand(e env, args []string, nowFn func() time.Time) int {
	if len(args) == 0 || args[0] != "append" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprintln(e.stdout, cortexNoteUsage)
			return exitOK
		}
		e.errf("%s", cortexNoteUsage)
		return exitUsage
	}
	const name = "cortex note append"
	fl, f := newCortexSafeFlags(name)
	file := fl.String("file", "", "Markdown file inside the project memory, relative to it")
	stamp := fl.Bool("stamp", false, "put a stamp line (time and writer) first; default on for coordinator/ files")
	text := fl.String("text", "", "text to append instead of standard input")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexNoteUsage)
			return exitOK
		}
		return cortexSafeFail(e, name, false, "invalid_arguments")
	}
	visited := map[string]bool{}
	fl.Visit(func(fl *flag.Flag) { visited[fl.Name] = true })
	rel, ok := cortexUserRel(*file)
	if fl.NArg() != 0 || !ok || strings.EqualFold(rel, cortexindex.IndexName) || strings.EqualFold(rel, cortexjournal.Path) {
		return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
	}
	root, cfgLoop, code := f.resolve(e, name, fl)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	by, code := f.by(cfgLoop)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	body, code := cortexReadText(*text, visited["text"])
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	now := nowFn().UTC()
	useStamp := strings.HasPrefix(rel, "coordinator/")
	if visited["stamp"] {
		useStamp = *stamp
	}
	line := ""
	if useStamp {
		line = cortexjournal.Stamp(now, by)
	}
	op := &cortexWriteOp{rel: rel, journal: cortexjournal.OpAppend, update: func(op *cortexWriteOp) ([]byte, error) {
		return cortexAppendBlock(op.before, line, body), nil
	}}
	entries, err := cortexCommit(root, by, now, op)
	if err != nil {
		return cortexSafeFail(e, name, *f.asJSON, err.Error())
	}
	r := cortexWriteResult{Operation: "note_append", Files: []string{rel}, By: by, Journal: entries}
	return cortexPrintResult(e, *f.asJSON, r, cortexWriteText(r))
}

func cortexMemoryNames(root string) []cortexindex.File {
	var files []cortexindex.File
	walkCortexMarkdown(root, func(_, rel string) error {
		if len(files) >= cortexindex.MaxFiles {
			return errStopCortexWalk
		}
		files = append(files, cortexindex.File{Path: rel})
		return nil
	})
	return files
}

func cortexListedInIndexNotes(root string, index []byte, files []cortexindex.File) map[string]string {
	withContent := append([]cortexindex.File(nil), files...)
	linked := map[string]bool{}
	for _, t := range cortexindex.IndexTargets(index, files) {
		linked[t.Path] = true
	}
	for i, f := range withContent {
		if !linked[f.Path] || strings.Contains(f.Path, "/") || f.Path == cortexindex.IndexName {
			continue
		}
		if data, err := readCortexRecordFile(filepath.Join(root, filepath.FromSlash(f.Path)), cortexIndexMaxFileBytes); err == nil {
			withContent[i].Content = data
		}
	}
	return cortexindex.ListedInIndexNotes(index, withContent)
}

func cortexCheckIndexLine(root, line string, index []byte, skipLine int, files []cortexindex.File, stat func(string) string) string {
	if line == "" || strings.ContainsAny(line, "\r\n") || len(line) > cortexMaxIndexLine || !utf8.ValidString(line) {
		return "line_invalid"
	}
	targets := cortexindex.IndexTargets([]byte(line), files)
	if len(targets) == 0 {
		return "line_needs_link"
	}
	for _, t := range targets {
		if stat(t.Path) != cortexindex.TargetPresent {
			return "target_missing"
		}
	}
	for _, have := range cortexindex.IndexTargets(index, files) {
		if have.Line == skipLine {
			continue
		}
		for _, t := range targets {
			if have.Path == t.Path {
				return "duplicate_target"
			}
		}
	}
	listed := cortexListedInIndexNotes(root, index, files)
	for _, t := range targets {
		if listed[t.Path] != "" {
			return "listed_in_an_index_note"
		}
	}
	return ""
}

func cortexAppendRow(before []byte, row string) []byte {
	lines := strings.Split(strings.TrimRight(string(before), "\r\n"), "\n")
	if strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "- ") {
		return cortexAppendLine(before, row)
	}
	return cortexAppendBlock(before, "", row)
}

func cortexAppendLine(before []byte, line string) []byte {
	eol := cortexEOL(before)
	out := append([]byte{}, before...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, eol...)
	}
	return append(append(out, line...), eol...)
}

func cortexNamesANote(s string) bool {
	return strings.Contains(s, "Memory:") || strings.Contains(s, "[[") || strings.Contains(s, "](")
}

func cortexEndsWithBlock(before []byte, body string) bool {
	text := strings.ReplaceAll(string(before), "\r\n", "\n")
	text = strings.TrimRight(text, " \t\n")
	return strings.HasSuffix(text, "\n"+body)
}

type cortexCodeErr string

func (c cortexCodeErr) Error() string { return string(c) }

func cortexIndexLineCommand(e env, args []string, nowFn func() time.Time) int {
	if len(args) == 0 || (args[0] != "add" && args[0] != "replace" && args[0] != "digest") {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprintln(e.stdout, cortexIndexLineUsage)
			return exitOK
		}
		e.errf("%s", cortexIndexLineUsage)
		return exitUsage
	}
	verb := args[0]
	name := "cortex index line " + verb
	fl, f := newCortexSafeFlags(name)
	lineFlag := fl.String("line", "", "the index line to add")
	expect := fl.String("expect", "", "the index digest you read (from cortex index line digest)")
	oldLine := fl.String("old", "", "the exact index line to replace")
	newLine := fl.String("new", "", "the replacement line")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexIndexLineUsage)
			return exitOK
		}
		return cortexSafeFail(e, name, false, "invalid_arguments")
	}
	if fl.NArg() != 0 {
		return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
	}
	root, cfgLoop, code := f.resolve(e, name, fl)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	if verb == "digest" {
		data, err := readCortexRecordFile(filepath.Join(root, cortexindex.IndexName), cortexSafeMaxReadBytes)
		if err != nil {
			return cortexSafeFail(e, name, *f.asJSON, "index_unavailable")
		}
		d := cortexjournal.Digest(data)
		return cortexPrintResult(e, *f.asJSON, map[string]any{"operation": "index_line_digest", "indexDigest": d, "bytes": len(data)}, d)
	}
	by, code := f.by(cfgLoop)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	files := cortexMemoryNames(root)
	stat := cortexIndexStat(root)
	now := nowFn().UTC()
	var op *cortexWriteOp
	switch verb {
	case "add":
		line := strings.TrimSpace(*lineFlag)
		if line == "" || *expect != "" || *oldLine != "" || *newLine != "" {
			return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
		}
		op = &cortexWriteOp{rel: cortexindex.IndexName, journal: cortexjournal.OpIndexAdd, update: func(op *cortexWriteOp) ([]byte, error) {
			if c := cortexCheckIndexLine(root, line, op.before, 0, files, stat); c != "" {
				return nil, cortexCodeErr(c)
			}
			return cortexAppendLine(op.before, line), nil
		}}
	case "replace":
		oldText, newText := strings.TrimSpace(*oldLine), strings.TrimSpace(*newLine)
		if *expect == "" || oldText == "" || newText == "" || *lineFlag != "" {
			return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
		}
		op = &cortexWriteOp{rel: cortexindex.IndexName, journal: cortexjournal.OpIndexReplace, update: func(op *cortexWriteOp) ([]byte, error) {
			if cortexjournal.Digest(op.before) != *expect {
				return nil, cortexCodeErr("index_changed")
			}
			lines := strings.Split(string(op.before), "\n")
			at := -1
			for i, l := range lines {
				if strings.TrimSpace(strings.TrimSuffix(l, "\r")) == oldText {
					if at >= 0 {
						return nil, cortexCodeErr("old_line_ambiguous")
					}
					at = i
				}
			}
			if at < 0 {
				return nil, cortexCodeErr("old_line_not_found")
			}
			if c := cortexCheckIndexLine(root, newText, op.before, at+1, files, stat); c != "" {
				return nil, cortexCodeErr(c)
			}
			old := lines[at]
			indent := old[:len(old)-len(strings.TrimLeft(old, " \t"))]
			cr := ""
			if strings.HasSuffix(old, "\r") {
				cr = "\r"
			}
			lines[at] = indent + newText + cr
			return []byte(strings.Join(lines, "\n")), nil
		}}
	}
	entries, err := cortexCommit(root, by, now, op)
	if err != nil {
		return cortexSafeFail(e, name, *f.asJSON, err.Error())
	}
	r := cortexWriteResult{Operation: "index_line_" + verb, Files: []string{cortexindex.IndexName}, By: by, Journal: entries, Digest: cortexjournal.Digest(op.after)}
	text := cortexWriteText(r) + "\nindex digest " + r.Digest + cortexNoteIndexSize(&r, op.after)
	return cortexPrintResult(e, *f.asJSON, r, text)
}

const (
	cortexSafeMaxReadBytes = 2 << 20
	cortexJournalMaxBytes  = 64 << 20
)

func cortexDecisionCommand(e env, args []string, nowFn func() time.Time) int {
	if len(args) == 0 || args[0] != "add" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprintln(e.stdout, cortexDecisionUsage)
			return exitOK
		}
		e.errf("%s", cortexDecisionUsage)
		return exitUsage
	}
	const name = "cortex decision add"
	fl, f := newCortexSafeFlags(name)
	noteFlag := fl.String("note", "", "note that carries the decision, relative to the memory (created when missing)")
	description := fl.String("description", "", "one-line description for a new note's frontmatter and index line")
	oneOff := fl.Bool("one-off", false, "the decision covered a single action and needs no note")
	record := fl.String("record", cortexDefaultDecisionRecord, "decision record inside the project memory")
	text := fl.String("text", "", "decision text instead of standard input")
	awayID := fl.String("away", "", "the away state this decision was taken under, as the wake names it (aw-…)")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexDecisionUsage)
			return exitOK
		}
		return cortexSafeFail(e, name, false, "invalid_arguments")
	}
	visited := map[string]bool{}
	fl.Visit(func(fl *flag.Flag) { visited[fl.Name] = true })
	recRel, ok := cortexUserRel(*record)
	desc := strings.TrimSpace(*description)
	if fl.NArg() != 0 || !ok || strings.EqualFold(recRel, cortexindex.IndexName) || (*oneOff == (*noteFlag != "")) || (*oneOff && desc != "") ||
		len(desc) > cortexMaxDescription || strings.ContainsAny(desc, "\r\n") || !utf8.ValidString(desc) {
		return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
	}
	noteRel := ""
	if !*oneOff {
		n := strings.TrimSpace(*noteFlag)
		if !strings.HasSuffix(strings.ToLower(n), ".md") {
			n += ".md"
		}
		if noteRel, ok = cortexUserRel(n); !ok || strings.EqualFold(noteRel, cortexindex.IndexName) || strings.EqualFold(noteRel, recRel) {
			return cortexSafeFail(e, name, *f.asJSON, "invalid_arguments")
		}
	}
	root, cfgLoop, code := f.resolve(e, name, fl)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	by, code := f.by(cfgLoop)
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	if visited["away"] {
		if code := awayDecisionProblem(*awayID, root, by.Loop); code != "" {
			return cortexSafeFail(e, name, *f.asJSON, code)
		}
	}
	body, code := cortexReadText(*text, visited["text"])
	if code != "" {
		return cortexSafeFail(e, name, *f.asJSON, code)
	}
	flat := strings.Join(strings.Fields(body), " ")
	if cortexNamesANote(flat) {
		return cortexSafeFail(e, name, *f.asJSON, "text_names_a_note")
	}
	now := nowFn().UTC()
	stamp := cortexjournal.Stamp(now, by)
	row := "- " + stamp + " · " + flat
	var ops []*cortexWriteOp
	if *oneOff {
		row += " Memory: one-off"
	} else {
		link, _ := filepath.Rel(filepath.FromSlash(path.Dir(recRel)), filepath.FromSlash(noteRel))
		row += " Memory: [" + strings.TrimSuffix(path.Base(noteRel), ".md") + "](" + filepath.ToSlash(link) + ")"
		files := cortexMemoryNames(root)
		indexed := func(index []byte) bool {
			for _, t := range cortexindex.IndexTargets(index, files) {
				if t.Path == noteRel {
					return true
				}
			}
			return cortexListedInIndexNotes(root, index, files)[noteRel] != ""
		}
		noteName := strings.TrimSuffix(path.Base(noteRel), ".md")
		noteOp := &cortexWriteOp{rel: noteRel, create: true, journal: cortexjournal.OpAppend, update: func(op *cortexWriteOp) ([]byte, error) {
			if len(bytes.TrimSpace(op.before)) == 0 {
				op.journal = cortexjournal.OpCreate
				if desc == "" {
					return nil, cortexCodeErr("description_required")
				}
				head := "---\nname: " + noteName + "\ndescription: " + desc + "\nmetadata:\n  type: project\n---\n"
				return cortexAppendBlock([]byte(head), stamp, body), nil
			}
			if cortexEndsWithBlock(op.before, body) {
				return op.before, nil
			}
			return cortexAppendBlock(op.before, stamp, body), nil
		}}
		indexOp := &cortexWriteOp{rel: cortexindex.IndexName, update: func(op *cortexWriteOp) ([]byte, error) {
			if indexed(op.before) {
				return op.before, nil
			}
			if desc == "" {
				return nil, cortexCodeErr("description_required")
			}
			op.journal = cortexjournal.OpIndexAdd
			return cortexAppendLine(op.before, "- ["+noteName+"]("+noteRel+") — "+desc), nil
		}}
		ops = append(ops, noteOp, indexOp)
	}
	recOp := &cortexWriteOp{rel: recRel, create: true, journal: cortexjournal.OpDecision, away: *awayID, update: func(op *cortexWriteOp) ([]byte, error) {
		before := op.before
		if !op.existed {
			before = []byte("# Decisions\n")
		}
		tail := row[len("- "+stamp):]
		day := "- " + now.Format("2006-01-02") + " "
		for _, l := range strings.Split(string(before), "\n") {
			if l = strings.TrimRight(l, "\r"); strings.HasPrefix(l, day) && strings.HasSuffix(l, tail) {
				return nil, cortexCodeErr("decision_exists")
			}
		}
		return cortexAppendRow(before, row), nil
	}}
	ops = append(ops, recOp)
	entries, err := cortexCommit(root, by, now, ops...)
	if err != nil {
		return cortexSafeFail(e, name, *f.asJSON, err.Error())
	}
	files := []string{}
	for _, j := range entries {
		files = append(files, j.File)
	}
	r := cortexWriteResult{Operation: "decision_add", Files: files, By: by, Journal: entries}
	if visited["away"] {
		if endedBy, endedAt, ok := awayEndedOf(*awayID, now); ok {
			r.AwayEndedAt, r.AwayEndedBy = endedAt, endedBy
		}
	} else if by.Kind != cortexjournal.ByPerson {
		r.AwayOn, r.AwayUnknown = awayUnnamedOn(root, by.Loop, now)
	}
	out := cortexWriteText(r)
	for _, op := range ops {
		if op.rel == cortexindex.IndexName && op.journal != "" {
			out += cortexNoteIndexSize(&r, op.after)
		}
	}
	if !r.AwayEndedAt.IsZero() {
		out += "\n" + awayEndedDecisionText(*awayID, r.AwayEndedBy, r.AwayEndedAt)
	}
	if text := awayUnnamedText(r.AwayOn, r.AwayUnknown); text != "" {
		out += "\n" + text
	}
	return cortexPrintResult(e, *f.asJSON, r, out)
}

type cortexRecordList []string

func (l *cortexRecordList) String() string     { return strings.Join(*l, ",") }
func (l *cortexRecordList) Set(v string) error { *l = append(*l, v); return nil }

type cortexCheckOutput struct {
	cortexgaps.Report
	Startup       *cortexStartupReport `json:"startup,omitempty"`
	TrustBoundary string               `json:"trustBoundary"`
	SkippedFiles  int                  `json:"skippedFiles"`
	Truncated     bool                 `json:"truncated"`
}

func cortexCheckCommand(e env, args []string) int {
	const name = "cortex check"
	fl := flag.NewFlagSet(name, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	memDir := fl.String("memory", "", "project memory directory (a symbolic link to it is resolved once)")
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	startup := fl.Bool("startup", false, "show only actionable findings for a configured loop")
	var records cortexRecordList
	fl.Var(&records, "record", "decision record inside the memory; repeatable (default: coordinator/DECISIONS.md, coordinator/LEDGER.md, DECISIONS.md where present)")
	private := fl.Bool("private", false, "name the notes and link targets")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexCheckUsage)
			return exitOK
		}
		e.errf("%s", cortexCheckUsage)
		return exitUsage
	}
	if fl.NArg() != 0 || (*memDir != "" && (*cfgPath != "" || *startup)) {
		e.errf("%s", cortexCheckUsage)
		return exitUsage
	}
	for i, r := range records {
		rel, ok := cortexUserRel(r)
		if !ok {
			e.errf("%s", cortexCheckUsage)
			return exitUsage
		}
		records[i] = rel
	}
	var cfg *config.Config
	var root, code string
	if *memDir != "" {
		root, code = cortexResolveMemoryDir(*memDir)
	} else if !configDefault(e, name, fl, cfgPath) {
		return exitUsage
	} else {
		var err error
		cfg, err = config.Load(*cfgPath)
		if err != nil {
			e.errf("%s: config_unavailable", name)
			return exitFailed
		}
		if root, code = cortexConfiguredMemory(cfg); code == "" {
			root, code = cortexResolveMemoryDir(root)
		}
	}
	if code != "" {
		e.errf("%s: %s", name, code)
		return exitFailed
	}
	out, code := cortexCheckRun(filepath.Clean(root), records, len(records) > 0, cfg, *private)
	if code != "" {
		e.errf("%s: %s", name, code)
		return exitFailed
	}
	if !*private {
		for i, g := range out.Gaps {
			out.Gaps[i].Target = ""
			if g.Kind == cortexgaps.NoteNotIndexed || g.Kind == cortexgaps.NoteEmpty {
				out.Gaps[i].File = ""
			}
		}
	}
	if *asJSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return exitFailed
		}
		fmt.Fprintln(e.stdout, string(b))
	} else {
		if out.Startup != nil {
			out.Startup.print(e.stdout)
		}
		if !*startup {
			writeCortexCheckText(e.stdout, out)
		}
	}
	if out.Total() > 0 {
		return exitCortexGaps
	}
	return exitOK
}

func cortexCheckRun(root string, records []string, named bool, cfg *config.Config, private bool) (cortexCheckOutput, string) {
	out := cortexCheckOutput{TrustBoundary: "paths, links and left-out marks only; note text is read only to judge a mark"}
	index, err := readCortexRecordFile(filepath.Join(root, cortexindex.IndexName), cortexSafeMaxReadBytes)
	if err != nil {
		return out, "index_unavailable"
	}
	var files []cortexindex.File
	var scan cortexrecall.Acquisition
	skipped, err := walkCortexMarkdown(root, func(p, rel string) error {
		if len(files) >= cortexindex.MaxFiles {
			out.Truncated = true
			return errStopCortexWalk
		}
		data, rerr := readCortexRecordFile(p, cortexSafeMaxReadBytes)
		if cfg != nil && (len(data) > cortexrecall.MaxFileBytes || errors.Is(rerr, errCortexRecordTooLarge)) {
			scan.SkipOversized(rel)
		}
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
	if !named {
		records = cortexgaps.DefaultRecords
	}
	for _, r := range records {
		found := false
		for _, f := range files {
			found = found || f.Path == r
		}
		if found {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(r))); err == nil {
			return out, "record_unreadable"
		}
		if named {
			return out, "record_unavailable"
		}
	}
	marks, _, _ := cortexLeftOutMarks(files)
	out.Report = cortexgaps.Check(cortexgaps.Input{Index: index, Files: files, LeftOut: marks, Records: records, Stat: cortexIndexStat(root)})
	if cfg != nil {
		out.TrustBoundary = "structural gaps: " + out.TrustBoundary + ". Startup also checks index size, file sizes, journal changes and unverified wake obligations"
		out.Startup = cortexStartupCheck(root, cfg, index, files, scan, out, private)
	}
	return out, ""
}

func writeCortexCheckText(w io.Writer, out cortexCheckOutput) {
	fmt.Fprintf(w, "%s; runtime_authority=none\n", out.TrustBoundary)
	var counts []string
	for _, k := range cortexgaps.Kinds {
		counts = append(counts, fmt.Sprintf("%s=%d", k, out.Counts[k]))
	}
	fmt.Fprintf(w, "records=%s decision_refs=%d gaps=%d %s skipped_files=%d truncated=%t\n",
		strings.Join(out.Records, ","), out.DecisionRefs, out.Total(), strings.Join(counts, " "), out.SkippedFiles, out.Truncated)
	for _, g := range out.Gaps {
		line := g.Kind
		if g.File != "" {
			line += " " + g.File
		}
		if g.Line > 0 {
			line += fmt.Sprintf(":%d", g.Line)
		}
		if g.Target != "" {
			line += " -> " + g.Target
		}
		fmt.Fprintln(w, line)
	}
}

type cortexWritesView struct {
	Journal      string                `json:"journal"`
	Entries      int                   `json:"entries"`
	Invalid      int                   `json:"invalid,omitempty"`
	LastSeq      int64                 `json:"lastSeq,omitempty"`
	LastWrite    *cortexjournal.Entry  `json:"lastWrite,omitempty"`
	Unattributed []cortexjournal.Drift `json:"unattributed"`
	NoticedAt    time.Time             `json:"noticedAt"`
}

func observeCortexWrites(memoryDir string, now time.Time) cortexWritesView {
	v := cortexWritesView{Unattributed: []cortexjournal.Drift{}, NoticedAt: now.UTC().Truncate(time.Second)}
	root, err := filepath.EvalSymlinks(memoryDir)
	if err != nil {
		v.Journal = "absent"
		return v
	}
	jp := filepath.Join(root, filepath.FromSlash(cortexjournal.Path))
	if _, err := os.Lstat(jp); errors.Is(err, fs.ErrNotExist) {
		v.Journal = "absent"
		return v
	}
	data, err := readCortexJournalFile(root)
	if err != nil {
		v.Journal = "unreadable"
		if !cortexSafeSupported() {
			v.Journal = "unsupported"
		}
		return v
	}
	entries, bad := cortexjournal.Parse(data)
	v.Journal, v.Entries, v.Invalid, v.LastSeq = "present", len(entries), bad, cortexjournal.LastSeq(entries)
	for i := range entries {
		if entries[i].Seq == v.LastSeq {
			e := entries[i]
			v.LastWrite = &e
		}
	}
	v.Unattributed = append(v.Unattributed, cortexjournal.Unattributed(entries, func(rel string) cortexjournal.Observed {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return cortexjournal.Observed{Missing: true}
		}
		b, err := readCortexRecordFile(p, cortexSafeMaxReadBytes)
		if err != nil {
			return cortexjournal.Observed{Size: -1}
		}
		return cortexjournal.Observed{Size: int64(len(b)), Digest: cortexjournal.Digest(b)}
	})...)
	return v
}

func writeCortexWritesText(w io.Writer, v cortexWritesView) {
	switch v.Journal {
	case "absent":
		fmt.Fprintln(w, "  safe writes: no journal yet (no write through looptender)")
		return
	case "unreadable", "unsupported":
		fmt.Fprintf(w, "  safe writes: journal %s\n", v.Journal)
		return
	}
	last := ""
	if v.LastWrite != nil {
		last = fmt.Sprintf("; last #%d %s by %s at %s", v.LastWrite.Seq, v.LastWrite.File, v.LastWrite.By.Label(), v.LastWrite.Time.Format("2006-01-02 15:04 UTC"))
	}
	fmt.Fprintf(w, "  safe writes: %d journaled%s\n", v.Entries, last)
	if v.Invalid > 0 {
		fmt.Fprintf(w, "    %d journal lines unreadable\n", v.Invalid)
	}
	fmt.Fprintf(w, "  unattributed writes (%d), noticed %s:\n", len(v.Unattributed), v.NoticedAt.Format("2006-01-02 15:04 UTC"))
	for _, d := range v.Unattributed {
		fmt.Fprintf(w, "    - %s %s since #%d (%s)\n", d.File, d.State, d.LastSeq, d.Journaled.Format("2006-01-02 15:04 UTC"))
	}
}
