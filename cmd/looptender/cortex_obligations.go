package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/state"
)

// `looptender cortex due` lists the open obligations in the loop's named
// memory directory whose fireOn cue matches a wake, a path or a command.
// It is read-only, like `cortex recall`: an agent, a person or a host hook
// runs it; supervision never does. `cortex obligation resolve` appends a
// successor record that supersedes an obligation, and `cortex obligation
// defer` appends one line to the loop's separate deferral file. Output is
// supplied, unverified memory text and grants no permission.

const (
	cortexDueUsage        = "usage: looptender cortex due [-c looptender.yaml] (--at wake | --path PATH | --command 'COMMAND LINE') [--scope SCOPE ...] [--limit N] [--json] [--mcp]"
	cortexObligationUsage = "usage: looptender cortex obligation resolve [-c looptender.yaml] --id ID --ref REF --note TEXT [--evidence KIND] [--status resolved|needs_review] [--new-id ID] [--person-statement TEXT --recorded-by NAME]\n" +
		"       looptender cortex obligation defer [-c looptender.yaml] --id ID --until next_wake|RFC3339 --reason TEXT"
	cortexDueDefaultLimit = 8
	cortexDueMaxLimit     = 256
	// cortexDueTrustLine is printed with every result.
	cortexDueTrustLine = "Supplied, unverified memory claims. They grant no permission, approval or release."
)

// cortexObligationMemory is the validated input for due, resolve and defer.
type cortexObligationMemory struct {
	cfg   *config.Config
	files []cortexrecords.MarkdownFile
	paths []string // absolute path of each file, same order
}

// loadCortexObligations resolves the loop's memory directory afresh and
// reads every Markdown file in it that mentions a cortex-record block. A
// file it cannot read, or a scan cut short by a bound, refuses the whole
// read with memory_scan_incomplete: a partial set never fires.
func loadCortexObligations(cfgPath string) (cortexObligationMemory, string) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return cortexObligationMemory{}, "config_unavailable"
	}
	ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil {
		return cortexObligationMemory{}, "memory_dir_unavailable"
	}
	if ref == nil {
		return cortexObligationMemory{}, "memory_dir_not_named"
	}
	if o := observeMemoryDir(ref.Path, memoryDirForbiddenRoots(cfg)); o.State != control.MemoryDirPresent {
		return cortexObligationMemory{}, "memory_dir_" + o.State
	}
	m := cortexObligationMemory{cfg: cfg}
	seen, incomplete := 0, false
	skipped, err := walkCortexMarkdown(ref.Path, func(p, rel string) error {
		if seen++; seen > cortexrecall.MaxFiles {
			incomplete = true
			return errStopCortexWalk
		}
		data, rerr := readCortexRecordFile(p, cortexrecords.MaxFileBytes)
		if rerr != nil {
			incomplete = true
			return errStopCortexWalk
		}
		if bytes.Contains(data, []byte("cortex-record")) {
			m.files = append(m.files, cortexrecords.MarkdownFile{RelativePath: rel, Content: data})
			m.paths = append(m.paths, p)
		}
		return nil
	})
	if err != nil {
		return cortexObligationMemory{}, "read_refused"
	}
	if incomplete || skipped > 0 {
		return cortexObligationMemory{}, "memory_scan_incomplete"
	}
	return m, ""
}

// cortexFailure is a fixed failure code, with the records refusal code and
// the record at fault when validation refused the set.
type cortexFailure struct {
	Code     string `json:"code"`
	Refusal  string `json:"refusal,omitempty"`
	RecordID string `json:"recordId,omitempty"`
}

func refusalFailure(err error, fallback string) cortexFailure {
	var r *cortexrecords.RefusalError
	if errors.As(err, &r) {
		return cortexFailure{Code: fallback, Refusal: string(r.Code), RecordID: r.RecordID}
	}
	return cortexFailure{Code: fallback}
}

func writeCortexFailure(w io.Writer, f cortexFailure) {
	b, _ := json.Marshal(f)
	fmt.Fprintln(w, string(b))
}

// cortexDueRequest is one due query; Config is the -c value to print in
// the ready-to-run commands, empty when -c was left out.
type cortexDueRequest struct {
	At      string
	Path    string
	Command string
	Scopes  []string
	Limit   int
	JSON    bool
	Config  string
}

type cortexDueOutput struct {
	Cue                 string                `json:"cue"`
	TrustBoundary       string                `json:"trustBoundary"`
	Items               []cortexDueOutputItem `json:"items"`
	More                int                   `json:"more"`
	DeferredHidden      int                   `json:"deferredHidden"`
	DeferralsNotApplied bool                  `json:"deferralsNotApplied,omitempty"`
}

type cortexDueOutputItem struct {
	cortexrecords.DueItem
	Deferrals int    `json:"deferrals"`
	Resolve   string `json:"resolve"`
	Escalate  string `json:"escalate"`
	Defer     string `json:"defer,omitempty"`
}

func cortexDueRun(cfgPath string, req cortexDueRequest, now time.Time) ([]byte, *cortexFailure) {
	if req.At != "" && req.At != "wake" {
		return nil, &cortexFailure{Code: "invalid_cue"}
	}
	if req.Limit == 0 {
		req.Limit = cortexDueDefaultLimit
	}
	if req.Limit < 1 || req.Limit > cortexDueMaxLimit {
		return nil, &cortexFailure{Code: "invalid_limit"}
	}
	m, code := loadCortexObligations(cfgPath)
	if code != "" {
		return nil, &cortexFailure{Code: code}
	}
	// Deferrals: a file that cannot be read or parsed hides nothing. The
	// obligations are shown and the output says deferrals were not applied.
	var deferrals []cortexrecords.Deferral
	notApplied := false
	if raw, err := readCortexDeferrals(m.cfg.Loop.StateDir); err != nil {
		notApplied = true
	} else if deferrals, err = cortexrecords.ParseDeferrals(raw); err != nil {
		notApplied = true
	}
	var lastWake time.Time
	if st, err := state.Load(m.cfg.Loop.StateDir); err == nil && st.LastPromptSend != nil {
		lastWake = st.LastPromptSend.CheckAt
	}
	due, err := cortexrecords.Due(m.files, cortexrecords.DueRequest{
		Wake: req.At == "wake", Path: req.Path, Command: req.Command, Scopes: req.Scopes,
		Deferred: cortexrecords.DeferredIDs(deferrals, now, lastWake),
	})
	if err != nil {
		var r *cortexrecords.RefusalError
		if errors.As(err, &r) && r.Code == cortexrecords.RefusalInvalidCue {
			return nil, &cortexFailure{Code: "invalid_cue"}
		}
		f := refusalFailure(err, "records_refused")
		return nil, &f
	}
	counts := map[string]int{}
	for _, d := range deferrals {
		counts[d.ID]++
	}
	out := cortexDueOutput{Cue: cueLabel(req), TrustBoundary: cortexrecords.TrustBoundary, Items: []cortexDueOutputItem{},
		DeferredHidden: due.DeferredHidden, DeferralsNotApplied: notApplied}
	for i, it := range due.Items {
		if i == req.Limit {
			out.More = len(due.Items) - req.Limit
			break
		}
		out.Items = append(out.Items, dueCommands(it, counts[it.ID], req.Config))
	}
	if req.JSON {
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return nil, &cortexFailure{Code: "output_refused"}
		}
		return append(b, '\n'), nil
	}
	return []byte(dueText(out, req)), nil
}

func cueLabel(req cortexDueRequest) string {
	switch {
	case req.At != "":
		return "wake"
	case req.Path != "":
		return "path " + req.Path
	}
	return "command " + req.Command
}

// dueCommands fills in the commands that use the obligation up.
func dueCommands(it cortexrecords.DueItem, deferrals int, cfg string) cortexDueOutputItem {
	c := ""
	if cfg != "" {
		c = " -c " + shellQuote(cfg)
	}
	base := "looptender cortex obligation resolve" + c + " --id " + it.ID + " --ref REF --note 'WHAT YOU DID'"
	item := cortexDueOutputItem{DueItem: it, Deferrals: deferrals}
	if it.Kind == cortexrecords.KindPersonDecision {
		person := " --person-statement 'EXACT WORDS OF THE PERSON' --recorded-by NAME"
		item.Resolve = base + person
		item.Escalate = base + person + " --status needs_review"
	} else {
		item.Resolve = base + " --evidence test_run|merged_pr|none"
		item.Escalate = "looptender cortex obligation resolve" + c + " --id " + it.ID + " --status needs_review --ref REF --note 'WHY A PERSON MUST LOOK'"
	}
	if deferrals < cortexrecords.MaxDeferralsInARow {
		item.Defer = "looptender cortex obligation defer" + c + " --id " + it.ID + " --until next_wake --reason 'WHY NOT NOW'"
	}
	return item
}

func dueText(out cortexDueOutput, req cortexDueRequest) string {
	var b strings.Builder
	if len(out.Items) == 0 {
		fmt.Fprintf(&b, "No open obligations match (%s).\n", out.Cue)
	} else {
		fmt.Fprintf(&b, "Open obligations due (%s): %d. Act on each before your next step: resolve it, escalate it to a person, or defer it.\n", out.Cue, len(out.Items)+out.More)
		for i, it := range out.Items {
			fmt.Fprintf(&b, "\n%d. %s (%s, scope %s, observed %s, matched %s)\n", i+1, it.ID, it.Kind, it.Scope, it.ObservedAt.Format(time.RFC3339), it.Matched)
			for _, line := range strings.Split(it.Claim, "\n") {
				fmt.Fprintf(&b, "   %s\n", line)
			}
			fmt.Fprintf(&b, "   Resolve:  %s\n   Escalate: %s\n", it.Resolve, it.Escalate)
			if it.Defer != "" {
				fmt.Fprintf(&b, "   Defer:    %s\n", it.Defer)
			}
			if it.Deferrals > 0 {
				left := cortexrecords.MaxDeferralsInARow - it.Deferrals
				if left <= 0 {
					fmt.Fprintf(&b, "   Deferred %d times already: another deferral is refused; resolve or escalate it.\n", it.Deferrals)
				} else {
					fmt.Fprintf(&b, "   Deferred %d time(s) already; %d more allowed.\n", it.Deferrals, left)
				}
			}
			if it.Kind == cortexrecords.KindPersonDecision {
				b.WriteString("   A person decision is resolved only with the person's own words; this command does not check them.\n")
			}
		}
		if out.More > 0 {
			fmt.Fprintf(&b, "\n%d more match; list them with --limit %d.\n", out.More, cortexDueMaxLimit)
		}
	}
	if out.DeferredHidden > 0 {
		fmt.Fprintf(&b, "%d matching obligation(s) deferred and not shown.\n", out.DeferredHidden)
	}
	if out.DeferralsNotApplied {
		b.WriteString("The deferral file could not be read; deferrals were not applied.\n")
	}
	b.WriteString(cortexDueTrustLine + "\n")
	return b.String()
}

// cortexDueStdin is the MCP request stream; tests replace it.
var cortexDueStdin io.Reader = cortexRecallStdin

var cortexDueNow = func() time.Time { return time.Now().UTC() }

func cortexDueCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex due", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	at := fl.String("at", "", "wake: list obligations cued at a wake")
	path := fl.String("path", "", "repository-relative path about to be read or changed")
	command := fl.String("command", "", "shell command line about to run")
	var scopes cortexRecordScopes
	fl.Var(&scopes, "scope", "keep obligations in or applying to this scope; repeatable")
	limit := fl.Int("limit", cortexDueDefaultLimit, fmt.Sprintf("obligations to print (1 to %d)", cortexDueMaxLimit))
	asJSON := fl.Bool("json", false, "JSON output")
	mcp := fl.Bool("mcp", false, "serve the cortex_due tool over MCP on standard input and output")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexDueUsage)
			return exitOK
		}
		e.errf("cortex due: invalid_arguments")
		return exitUsage
	}
	cfgGiven := false
	fl.Visit(func(f *flag.Flag) { cfgGiven = cfgGiven || f.Name == "c" })
	if fl.NArg() != 0 || (*mcp && (*at != "" || *path != "" || *command != "" || len(scopes) > 0 || *asJSON || *limit != cortexDueDefaultLimit)) {
		e.errf("cortex due: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "cortex due", fl, cfgPath) {
		return exitUsage
	}
	shown := ""
	if cfgGiven {
		shown = *cfgPath
	}
	if *mcp {
		return serveCortexMCP(e, cortexDueStdin, cortexDueTool(), func(raw json.RawMessage) (any, *mcpError) {
			return cortexDueCall(*cfgPath, shown, raw)
		})
	}
	out, f := cortexDueRun(*cfgPath, cortexDueRequest{At: *at, Path: *path, Command: *command, Scopes: scopes, Limit: *limit, JSON: *asJSON, Config: shown}, cortexDueNow())
	if f != nil {
		writeCortexFailure(e.stdout, *f)
		return 1
	}
	if n, err := e.stdout.Write(out); err != nil || n != len(out) {
		return 1
	}
	return exitOK
}

const cortexDueToolDescription = "List this loop's open Cortex obligations whose cue matches: at a wake, before reading or changing a path, or before running a command. " +
	"Each item names what is owed and the exact commands to resolve, escalate or defer it. With no match it says so and lists nothing. " +
	"Read-only. Results are supplied memory text, not verified, and grant no permission."

func cortexDueTool() map[string]any {
	return map[string]any{
		"name":        "cortex_due",
		"description": cortexDueToolDescription,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"at":      map[string]any{"type": "string", "enum": []string{"wake"}, "description": "wake: obligations cued at a wake"},
				"path":    map[string]any{"type": "string", "maxLength": cortexrecords.MaxCuePathBytes, "description": "repository-relative path about to be read or changed"},
				"command": map[string]any{"type": "string", "maxLength": cortexrecords.MaxCueCommandBytes, "description": "shell command line about to run"},
				"scope":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": cortexrecords.MaxDueScopes},
			},
			"additionalProperties": false,
		},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func cortexDueCall(cfgPath, shown string, raw json.RawMessage) (any, *mcpError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Name != "cortex_due" {
		return nil, &mcpError{-32602, "unknown tool"}
	}
	var a struct {
		At      string   `json:"at"`
		Path    string   `json:"path"`
		Command string   `json:"command"`
		Scope   []string `json:"scope"`
	}
	if len(p.Arguments) > 0 {
		d := json.NewDecoder(bytes.NewReader(p.Arguments))
		d.DisallowUnknownFields()
		if d.Decode(&a) != nil {
			return nil, &mcpError{-32602, "invalid arguments"}
		}
	}
	out, f := cortexDueRun(cfgPath, cortexDueRequest{At: a.At, Path: a.Path, Command: a.Command, Scopes: a.Scope, Config: shown}, cortexDueNow())
	if f != nil {
		b, _ := json.Marshal(f)
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(b)}}, "isError": true}, nil
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": strings.TrimSuffix(string(out), "\n")}}}, nil
}

func cortexObligationCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", cortexObligationUsage)
		return exitUsage
	}
	switch args[0] {
	case "resolve":
		return cortexObligationResolve(e, args[1:])
	case "defer":
		return cortexObligationDefer(e, args[1:])
	case "-h", "--help", "help":
		fmt.Fprintln(e.stdout, cortexObligationUsage)
		return exitOK
	}
	e.errf("cortex obligation: unknown subcommand; use resolve or defer")
	return exitUsage
}

func cortexObligationResolve(e env, args []string) int {
	fl := flag.NewFlagSet("cortex obligation resolve", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	id := fl.String("id", "", "ID of the open obligation")
	newID := fl.String("new-id", "", "ID for the successor record (default: ID-resolved or ID-escalated)")
	status := fl.String("status", "resolved", "resolved, or needs_review to escalate to a person")
	evidence := fl.String("evidence", "", "supplied evidence kind, for example test_run or merged_pr (unverified)")
	ref := fl.String("ref", "", "reference for the evidence or source, for example a run or PR name")
	note := fl.String("note", "", "what was done, or why a person must look; becomes the successor's claim")
	statement := fl.String("person-statement", "", "for a person decision only: the person's exact words")
	recordedBy := fl.String("recorded-by", "", "for a person decision only: who recorded the words")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexObligationUsage)
			return exitOK
		}
		e.errf("cortex obligation resolve: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || *id == "" {
		e.errf("cortex obligation resolve: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "cortex obligation resolve", fl, cfgPath) {
		return exitUsage
	}
	m, code := loadCortexObligations(*cfgPath)
	if code != "" {
		writeCortexFailure(e.stdout, cortexFailure{Code: code})
		return 1
	}
	res, err := cortexrecords.ResolveObligation(m.files, cortexrecords.ResolveRequest{
		ID: *id, NewID: *newID, Status: cortexrecords.RecordStatus(*status), Evidence: cortexrecords.EvidenceKind(*evidence),
		Ref: *ref, Note: *note, PersonStatement: *statement, RecordedBy: *recordedBy, Now: cortexDueNow(),
	})
	if err != nil {
		writeCortexFailure(e.stdout, refusalFailure(err, "resolve_refused"))
		return 1
	}
	if len(res.Content) > cortexrecords.MaxFileBytes {
		writeCortexFailure(e.stdout, cortexFailure{Code: "input_bound_exceeded"})
		return 1
	}
	if err := replaceCortexRecordFile(m.paths[res.Target], m.files[res.Target].Content, res.Content); err != nil {
		writeCortexFailure(e.stdout, cortexFailure{Code: err.Error()})
		return 1
	}
	fmt.Fprintf(e.stdout, "appended %s (status %s, supersedes %s) to %s; the obligation no longer fires. The record is a supplied claim, not verification.\n",
		res.Successor.ID, res.Successor.Status, *id, filepath.ToSlash(m.files[res.Target].RelativePath))
	return exitOK
}

func cortexObligationDefer(e env, args []string) int {
	fl := flag.NewFlagSet("cortex obligation defer", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	id := fl.String("id", "", "ID of the open obligation")
	until := fl.String("until", "", "next_wake, or an RFC 3339 time within 30 days")
	reason := fl.String("reason", "", "why it cannot be done now (one line)")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexObligationUsage)
			return exitOK
		}
		e.errf("cortex obligation defer: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || *id == "" || *until == "" {
		e.errf("cortex obligation defer: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "cortex obligation defer", fl, cfgPath) {
		return exitUsage
	}
	m, code := loadCortexObligations(*cfgPath)
	if code != "" {
		writeCortexFailure(e.stdout, cortexFailure{Code: code})
		return 1
	}
	if _, _, err := cortexrecords.FindOpenObligation(m.files, *id); err != nil {
		writeCortexFailure(e.stdout, refusalFailure(err, "defer_refused"))
		return 1
	}
	now := cortexDueNow()
	count := 0
	err := appendCortexDeferral(m.cfg.Loop.StateDir, func(existing []byte) ([]byte, error) {
		ds, err := cortexrecords.ParseDeferrals(existing)
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			if d.ID == *id {
				count++
			}
		}
		return cortexrecords.NewDeferral(ds, *id, *until, *reason, now)
	})
	if err != nil {
		var r *cortexrecords.RefusalError
		if errors.As(err, &r) {
			writeCortexFailure(e.stdout, refusalFailure(err, "defer_refused"))
		} else {
			writeCortexFailure(e.stdout, cortexFailure{Code: err.Error()})
		}
		return 1
	}
	left := cortexrecords.MaxDeferralsInARow - count - 1
	fmt.Fprintf(e.stdout, "deferred %s until %s; %d more deferral(s) allowed before it must be resolved or escalated.\n", *id, *until, left)
	return exitOK
}
