package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
	"github.com/looptender/looptender/internal/cortexrecords"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const cortexImportUsage = "usage: looptender cortex import [-c looptender.yaml] [--yes] [--json]\n       looptender cortex import guide|check|done [-c looptender.yaml] [--compacted] [--json]\n       looptender cortex import review [-c looptender.yaml] [--run ID] [--accept NAME | --edit NAME | --reject NAME | --accept-remaining] [--json]"

var (
	cortexImportStdin  io.Reader = os.Stdin
	cortexImportNow              = time.Now
	cortexImportPerson           = reviewLevelByPerson
	cortexImportEditor           = runCortexImportEditor
	cortexImportTTY              = func() bool { return isTerminal(os.Stdin) }
)

const cortexImportQuestion = `Bring this conversation's context into project memory?

  The agent in this conversation writes what a new session would need:
  decisions you made (with your words and the date), standing rules,
  pointers to files, and open work with what should trigger it. No
  excerpts, secrets or personal details. You review each item before
  any of it is saved.

  Cost: about one ordinary turn of this conversation on your current
  route. Nothing else reads this conversation.

  1. Yes, this conversation
  2. Not now (you can run it later: looptender cortex import)
`

const cortexImportDefaultChoice = "2"

func cortexImportCommand(e env, args []string) int {
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fl := flag.NewFlagSet("cortex import "+sub, flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fl.Bool("json", false, "machine-readable result")
	yes := fl.Bool("yes", false, "answer the question with yes, this conversation")
	compacted := fl.Bool("compacted", false, "done: this conversation's context was compacted, so older context may be missing")
	run := fl.String("run", "", "review: the import run (default: the newest)")
	accept := fl.String("accept", "", "review: accept this proposal into memory")
	edit := fl.String("edit", "", "review: edit this proposal in $EDITOR, then accept it")
	reject := fl.String("reject", "", "review: reject this proposal")
	acceptRemaining := fl.Bool("accept-remaining", false, "review: accept every remaining proposal that passed check, after at least one was decided")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexImportUsage)
			return exitOK
		}
		e.errf("cortex import: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 {
		e.errf("%s", cortexImportUsage)
		return exitUsage
	}
	if !configDefault(e, "cortex import", fl, cfgPath) {
		return exitUsage
	}
	switch sub {
	case "":
		return cortexImportRequest(e, *cfgPath, *yes, *asJSON)
	case "guide":
		return cortexImportGuide(e, *cfgPath)
	case "check":
		return cortexImportCheck(e, *cfgPath, *run, false, false, *asJSON)
	case "done":
		return cortexImportCheck(e, *cfgPath, "", true, *compacted, *asJSON)
	case "review":
		actions := 0
		for _, s := range []string{*accept, *edit, *reject} {
			if s != "" {
				actions++
			}
		}
		if *acceptRemaining {
			actions++
		}
		if actions > 1 {
			e.errf("cortex import review: choose one of --accept, --edit, --reject or --accept-remaining")
			return exitUsage
		}
		return cortexImportReview(e, *cfgPath, *run, *accept, *edit, *reject, *acceptRemaining, *asJSON)
	}
	e.errf("cortex import: unknown subcommand %q; use guide, check, done or review", sub)
	return exitUsage
}

type importLoop struct {
	cfg      *config.Config
	memDir   string
	scope    string
	registry string
}

func loadImportLoop(cfgPath string) (importLoop, string) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return importLoop{}, "config_unavailable"
	}
	dir, code := resolveCortexMemoryDir(cfgPath)
	if code != "" {
		return importLoop{cfg: cfg}, code
	}
	return importLoop{cfg: cfg, memDir: dir, scope: "project/" + studioMemorySlug(studioMemoryName(dir))}, ""
}

func importStagingRoot(memDir string) string {
	return filepath.Join(memDir, filepath.FromSlash(contextimport.StagingDir))
}

func importRunDir(memDir, runID string) string {
	return filepath.Join(importStagingRoot(memDir), runID)
}

type importProjectFacts struct {
	pending bool
	recent  int
	runs    []importRunView
}

type importRunView struct {
	RunID     string                 `json:"runId"`
	State     contextimport.RunState `json:"state"`
	Loop      string                 `json:"loop,omitempty"`
	Compacted bool                   `json:"compacted,omitempty"`
	Proposals int                    `json:"proposals"`
	OK        int                    `json:"ok"`
	Rejected  int                    `json:"rejected"`
	Remaining int                    `json:"remaining"`
}

func importProjectLoops(l importLoop) map[string]*control.ContextImportRecord {
	out := map[string]*control.ContextImportRecord{}
	own, _ := control.LoadContextImport(l.cfg.Loop.StateDir)
	out[l.cfg.Loop.Name] = own
	dir, err := registryDirectory(l.registry)
	if err != nil {
		return out
	}
	f, err := registry.Load(dir)
	if err != nil {
		return out
	}
	for _, entry := range f.Entries {
		cfg, ok := clientConfig(entry)
		if !ok || cfg.Loop.Name == l.cfg.Loop.Name {
			continue
		}
		ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
		if err != nil || ref == nil || filepath.Clean(ref.Path) != filepath.Clean(l.memDir) {
			continue
		}
		r, _ := control.LoadContextImport(cfg.Loop.StateDir)
		out[cfg.Loop.Name] = r
	}
	return out
}

func importFacts(l importLoop, now time.Time) importProjectFacts {
	loops := importProjectLoops(l)
	var facts importProjectFacts
	byRun := map[string]*control.ContextImportRecord{}
	loopOf := map[string]string{}
	for name, r := range loops {
		if r == nil {
			continue
		}
		facts.recent += contextimport.RecentRequests(r.Requests, now)
		byRun[r.RunID], loopOf[r.RunID] = r, name
	}
	ids := map[string]bool{}
	for id := range byRun {
		ids[id] = true
	}
	entries, _ := os.ReadDir(importStagingRoot(l.memDir))
	for _, de := range entries {
		if de.IsDir() && de.Type()&fs.ModeSymlink == 0 && contextimport.ValidRunID(de.Name()) {
			ids[de.Name()] = true
		}
	}
	sorted := make([]string, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(sorted)))
	for _, id := range sorted {
		v := importRunState(l.memDir, id, byRun[id])
		v.Loop = loopOf[id]
		facts.runs = append(facts.runs, v)
		if contextimport.Pending(v.State) {
			facts.pending = true
		}
	}
	return facts
}

func importRunState(memDir, runID string, r *control.ContextImportRecord) importRunView {
	dir := importRunDir(memDir, runID)
	var rf contextimport.RunFacts
	if r != nil {
		rf.RequestOpen = true
		rf.Delivered = r.State != control.ContextImportRequested
	}
	m, merr := readImportManifest(dir)
	rf.Manifest = merr == nil
	if c, err := readImportCheck(dir); err == nil {
		rf.Check = &c
	}
	rf.Review, _ = readImportReview(dir)
	v := importRunView{RunID: runID, State: contextimport.StateOf(rf)}
	if rf.Manifest {
		v.Compacted, v.Proposals = m.Compacted, m.Proposals
	}
	if rf.Check != nil {
		v.OK, v.Rejected = rf.Check.OK, rf.Check.Rejected
		v.Remaining = len(contextimport.Remaining(*rf.Check, rf.Review))
	}
	return v
}

func cortexImportRequest(e env, cfgPath string, yes, asJSON bool) int {
	l, code := loadImportLoop(cfgPath)
	if l.cfg == nil {
		e.errf("cortex import: configuration unavailable; inspect it privately")
		return exitUsage
	}
	now := cortexImportNow().UTC()
	if err := decideImportRequest(l, code == "", cortexImportPerson(), now); err != nil {
		e.errf("cortex import refused, nothing requested: %v", err)
		return exitFailed
	}
	if !yes {
		fmt.Fprint(e.stdout, cortexImportQuestion+"\nChoose 1-2 ["+cortexImportDefaultChoice+"]: ")
		line, _ := bufio.NewReader(cortexImportStdin).ReadString('\n')
		choice := strings.TrimSpace(line)
		if choice == "" {
			choice = cortexImportDefaultChoice
		}
		switch choice {
		case "1":
		case "2":
			fmt.Fprintln(e.stdout, "Not now: nothing requested.")
			return exitOK
		default:
			e.errf("cortex import: choose 1 or 2; nothing requested")
			return exitUsage
		}
	}
	return saveImportRequest(e, l, now, asJSON)
}

var errImportBusy = errors.New("the loop's control record is being changed; try again")

func decideImportRequest(l importLoop, memoryDir, person bool, now time.Time) error {
	var facts importProjectFacts
	if memoryDir {
		facts = importFacts(l, now)
	}
	return contextimport.DecideRequest(contextimport.RequestFacts{
		Person:       person,
		Conversation: l.cfg.Loop.Adapter != "sessionpipe",
		MemoryDir:    memoryDir,
		Pending:      facts.pending,
		Recent:       facts.recent,
	})
}

func recordImportRequest(l importLoop, now time.Time) (string, error) {
	held, err := lock.AcquireNamed(l.cfg.Loop.StateDir, lock.Control)
	if err != nil {
		return "", errImportBusy
	}
	defer held.Release()
	prev, err := control.LoadContextImport(l.cfg.Loop.StateDir)
	if err != nil {
		prev = nil
	}
	rec := control.ContextImportRecord{RunID: contextimport.RunID(now), State: control.ContextImportRequested, RequestedAt: now, RequestedBy: "person"}
	if prev != nil {
		rec.Requests = contextimport.TrimRequests(prev.Requests, now)
	}
	rec.Requests = append(rec.Requests, now)
	if err := control.SaveContextImport(l.cfg.Loop.StateDir, rec); err != nil {
		return "", err
	}
	return rec.RunID, nil
}

func saveImportRequest(e env, l importLoop, now time.Time, asJSON bool) int {
	runID, err := recordImportRequest(l, now)
	if errors.Is(err, errImportBusy) {
		e.errf("cortex import: the loop's control record is being changed; nothing requested, try again")
		return exitSkipped
	}
	if err != nil {
		e.errf("cortex import: the request could not be saved: %v", err)
		return exitFailed
	}
	if asJSON {
		return encodeImportJSON(e, struct {
			Outcome string `json:"outcome"`
			RunID   string `json:"runId"`
		}{"requested", runID})
	}
	fmt.Fprintf(e.stdout, "Requested: the next full wake of loop %s asks its conversation to write proposals (import %s). Review them with looptender cortex import review.\n", l.cfg.Loop.Name, runID)
	return exitOK
}

func importSourceRef(l importLoop, r *control.ContextImportRecord) string {
	harness, digest := r.Harness, r.ConversationDigest
	if harness == "" {
		harness = control.ContextImportHarness(l.cfg.Loop.Adapter)
	}
	if digest == "" && l.cfg.Loop.BB != nil {
		digest = control.ContextImportDigest(l.cfg.Loop.BB.Thread)
	}
	return contextimport.SourceRef(harness, digest, r.RequestedAt)
}

func cortexImportGuide(e env, cfgPath string) int {
	l, code := loadImportLoop(cfgPath)
	if code != "" {
		e.errf("cortex import guide: %s", code)
		return exitFailed
	}
	r, err := control.LoadContextImport(l.cfg.Loop.StateDir)
	if err != nil || r == nil {
		e.errf("cortex import guide: no context import was requested for this loop; write nothing")
		return exitFailed
	}
	dir := importRunDir(l.memDir, r.RunID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.errf("cortex import guide: the staging folder could not be created")
		return exitFailed
	}
	fmt.Fprint(e.stdout, contextimport.Guide(dir, importSourceRef(l, r), l.scope))
	return exitOK
}

func readImportProposals(dir string) ([]contextimport.Proposal, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []contextimport.Proposal
	for _, de := range entries {
		name := de.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		if !de.Type().IsRegular() {
			out = append(out, contextimport.Proposal{Name: name + ".not-regular"})
			continue
		}
		b, err := readCortexRecordFile(filepath.Join(dir, name), contextimport.MaxTotalBytes+1)
		if err != nil {
			out = append(out, contextimport.Proposal{Name: name, Content: make([]byte, contextimport.MaxTotalBytes+1)})
			continue
		}
		out = append(out, contextimport.Proposal{Name: name, Content: b})
	}
	return out, nil
}

func importMemory(memDir string) ([]cortexrecall.File, map[string]bool) {
	files, _, err := acquireCortexRecall(memDir)
	if err != nil {
		return nil, nil
	}
	ids := map[string]bool{}
	for _, f := range files {
		if !cortexrecords.HasRecordFence(f.Content) {
			continue
		}
		if r, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{{RelativePath: f.Path, Content: f.Content}}); err == nil {
			for _, rec := range r.Records {
				ids[rec.ID] = true
			}
		}
	}
	return files, ids
}

func importRejectedBefore(memDir, except string) map[string]bool {
	out := map[string]bool{}
	entries, _ := os.ReadDir(importStagingRoot(memDir))
	for _, de := range entries {
		if !de.IsDir() || de.Name() == except || !contextimport.ValidRunID(de.Name()) {
			continue
		}
		rv, err := readImportReview(filepath.Join(importStagingRoot(memDir), de.Name()))
		if err != nil {
			continue
		}
		for _, d := range rv.Dispositions {
			if d.State == contextimport.DispositionRejected && d.Digest != "" {
				out[d.Digest] = true
			}
		}
	}
	return out
}

func computeImportCheck(memDir, runID string) (contextimport.CheckResult, int, error) {
	dir := importRunDir(memDir, runID)
	for _, p := range []string{filepath.Join(memDir, ".proposals"), importStagingRoot(memDir), dir} {
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			return contextimport.CheckResult{}, 0, errors.New("staging folder is not a plain directory")
		}
	}
	props, err := readImportProposals(dir)
	if err != nil {
		return contextimport.CheckResult{}, 0, err
	}
	mem, ids := importMemory(memDir)
	return contextimport.Check(contextimport.CheckInput{Proposals: props, Memory: mem, MemoryIDs: ids, Rejected: importRejectedBefore(memDir, runID)}), len(props), nil
}

func runImportCheck(memDir, runID string) (contextimport.CheckResult, int, error) {
	res, n, err := computeImportCheck(memDir, runID)
	if err != nil {
		return res, n, err
	}
	dir := importRunDir(memDir, runID)
	if err := writeImportJSON(dir, "check.json", res); err != nil {
		return res, 0, err
	}
	return res, n, nil
}

func cortexImportCheck(e env, cfgPath, run string, done, compacted, asJSON bool) int {
	name := "check"
	if done {
		name = "done"
	}
	l, code := loadImportLoop(cfgPath)
	if code != "" {
		e.errf("cortex import %s: %s", name, code)
		return exitFailed
	}
	r, rerr := control.LoadContextImport(l.cfg.Loop.StateDir)
	if run == "" {
		if rerr != nil || r == nil {
			e.errf("cortex import %s: no context import was requested for this loop", name)
			return exitFailed
		}
		run = r.RunID
	}
	if !contextimport.ValidRunID(run) {
		e.errf("cortex import %s: invalid_run", name)
		return exitUsage
	}
	res, n, err := runImportCheck(l.memDir, run)
	if err != nil {
		e.errf("cortex import %s: the staging folder could not be read; write proposals to the folder import guide names first", name)
		return exitFailed
	}
	if done {
		m := contextimport.Manifest{Version: contextimport.Version, RunID: run, WrittenAt: cortexImportNow().UTC(), RequestRevision: run,
			Proposals: n, Bytes: res.Bytes, Compacted: compacted}
		if r != nil && r.RunID == run {
			m.Harness, m.ConversationDigest = r.Harness, r.ConversationDigest
		}
		if err := writeImportJSON(importRunDir(l.memDir, run), contextimport.ManifestName, m); err != nil {
			e.errf("cortex import done: the manifest could not be written")
			return exitFailed
		}
		if r != nil && r.RunID == run && r.State != control.ContextImportDone {
			if held, err := lock.AcquireNamed(l.cfg.Loop.StateDir, lock.Control); err == nil {
				if cur, err := control.LoadContextImport(l.cfg.Loop.StateDir); err == nil && cur != nil && cur.RunID == run {
					t := m.WrittenAt
					cur.State, cur.DoneAt = control.ContextImportDone, &t
					_ = control.SaveContextImport(l.cfg.Loop.StateDir, *cur)
				}
				held.Release()
			}
		}
	}
	if asJSON {
		if encodeImportJSON(e, res) != exitOK {
			return exitFailed
		}
	} else {
		fmt.Fprintf(e.stdout, "import %s: %d proposals passed, %d rejected (%d bytes)\n", run, res.OK, res.Rejected, res.Bytes)
		for _, f := range res.Findings {
			if f.Status == contextimport.StatusRejected {
				fmt.Fprintf(e.stdout, "  rejected %s: %s\n", f.Name, strings.Join(f.Reasons, ", "))
			}
		}
		if done {
			fmt.Fprintln(e.stdout, "Manifest written. Fix or remove rejected proposals and run done again if you can; the person reviews the rest. Then continue the task.")
		}
	}
	if res.Rejected > 0 {
		return exitFailed
	}
	return exitOK
}

func cortexImportReview(e env, cfgPath, run, accept, edit, reject string, acceptRemaining, asJSON bool) int {
	l, code := loadImportLoop(cfgPath)
	if code != "" {
		e.errf("cortex import review: %s", code)
		return exitFailed
	}
	now := cortexImportNow().UTC()
	if run == "" {
		facts := importFacts(l, now)
		for _, v := range facts.runs {
			if v.State == contextimport.RunToReview {
				run = v.RunID
				break
			}
		}
		if run == "" {
			if asJSON {
				return encodeImportJSON(e, struct {
					Runs []importRunView `json:"runs"`
				}{facts.runs})
			}
			printImportRuns(e, facts.runs)
			return exitOK
		}
	}
	if !contextimport.ValidRunID(run) {
		e.errf("cortex import review: invalid_run")
		return exitUsage
	}
	dir := importRunDir(l.memDir, run)
	if _, err := readImportManifest(dir); err != nil {
		e.errf("cortex import review: import %s has no manifest yet; nothing to review", run)
		return exitFailed
	}
	action, target := "", ""
	switch {
	case accept != "":
		action, target = contextimport.ActionAccept, accept
	case edit != "":
		action, target = contextimport.ActionAccept, edit
	case reject != "":
		action, target = contextimport.ActionReject, reject
	case acceptRemaining:
		action = contextimport.ActionAcceptRemaining
	}
	if action == "" && !asJSON && cortexImportTTY() && cortexImportPerson() {
		return cortexImportInteractive(e, l, run)
	}
	if action == "" {
		check, _, err := runImportCheck(l.memDir, run)
		if err != nil {
			e.errf("cortex import review: the staging folder could not be read")
			return exitFailed
		}
		rv, _ := readImportReview(dir)
		if asJSON {
			return encodeImportJSON(e, importReviewView(run, check, rv))
		}
		m, _ := readImportManifest(dir)
		printImportReview(e, run, m, check, rv)
		return exitOK
	}
	if edit != "" {
		if !cortexImportPerson() {
			e.errf("cortex import review refused, nothing written: %v", contextimport.ErrReviewNotPerson)
			return exitFailed
		}
		if !contextimport.ProposalName.MatchString(edit) {
			e.errf("cortex import review: %v", contextimport.ErrUnknownProposal)
			return exitFailed
		}
		if err := cortexImportEditor(filepath.Join(dir, edit)); err != nil {
			e.errf("cortex import review: the editor did not finish; nothing accepted")
			return exitFailed
		}
	}
	return applyImportReview(e, l, run, action, target, edit != "", asJSON)
}

var (
	errImportStagingUnread = errors.New("the staging folder could not be read")
	errImportReviewUnread  = errors.New("review.json could not be read; nothing written")
	errImportReviewWrite   = errors.New("review.json could not be written")
)

type importReviewRefusal struct{ err error }

func (r importReviewRefusal) Error() string { return r.err.Error() }
func (r importReviewRefusal) Unwrap() error { return r.err }

type importNoteFailure struct {
	name string
	err  error
}

func (f importNoteFailure) Error() string {
	return f.name + " could not be written into memory: " + f.err.Error()
}

type importReviewOutcome struct {
	applied []contextimport.Disposition
	lines   []string
	decided int
	failed  error
}

func reviewImportRun(l importLoop, run, action, target string, person, edited bool, now time.Time) (importReviewOutcome, error) {
	dir := importRunDir(l.memDir, run)
	check, _, err := runImportCheck(l.memDir, run)
	if err != nil {
		return importReviewOutcome{}, errImportStagingUnread
	}
	rv, err := readImportReview(dir)
	if err != nil {
		return importReviewOutcome{}, errImportReviewUnread
	}
	existing := map[string]bool{}
	if entries, err := os.ReadDir(l.memDir); err == nil {
		for _, de := range entries {
			existing[de.Name()] = true
		}
	}
	ds, err := contextimport.DecideReview(check, rv, contextimport.ReviewRequest{Person: person, Action: action, Name: target, Edited: edited, Existing: existing, Now: now})
	if err != nil {
		return importReviewOutcome{}, importReviewRefusal{err}
	}
	out := importReviewOutcome{decided: len(ds)}
	for _, d := range ds {
		if d.State == contextimport.DispositionAccepted {
			if err := acceptImportProposal(dir, l.memDir, d.Name); err != nil {
				out.failed = importNoteFailure{d.Name, err}
				break
			}
			out.lines = append(out.lines, importIndexLine(check, d.Name))
		}
		out.applied = append(out.applied, d)
	}
	if len(out.applied) > 0 {
		if err := writeImportJSON(dir, contextimport.ReviewName, contextimport.Apply(rv, out.applied)); err != nil {
			return out, errImportReviewWrite
		}
	}
	return out, nil
}

func applyImportReview(e env, l importLoop, run, action, target string, edited, asJSON bool) int {
	out, err := reviewImportRun(l, run, action, target, cortexImportPerson(), edited, cortexImportNow())
	var refusal importReviewRefusal
	switch {
	case errors.As(err, &refusal):
		e.errf("cortex import review refused, nothing written: %v", refusal.err)
		return exitFailed
	case err != nil:
		e.errf("cortex import review: %v", err)
		return exitFailed
	}
	if out.failed != nil {
		e.errf("cortex import review: %v", out.failed)
	}
	applied, lines := out.applied, out.lines
	if asJSON {
		return encodeImportJSON(e, struct {
			Applied    []contextimport.Disposition `json:"applied"`
			IndexLines []string                    `json:"indexLines,omitempty"`
		}{applied, lines})
	}
	for _, d := range applied {
		fmt.Fprintf(e.stdout, "%s %s\n", d.State, d.Name)
	}
	if len(lines) > 0 {
		fmt.Fprintln(e.stdout, "Proposed index lines for MEMORY.md (not written):")
		for _, s := range lines {
			fmt.Fprintln(e.stdout, "  "+s)
		}
	}
	if len(applied) < out.decided {
		return exitFailed
	}
	return exitOK
}

func importIndexLine(check contextimport.CheckResult, name string) string {
	for _, f := range check.Findings {
		if f.Name == name && f.Record != nil {
			claim := f.Record.Claim
			if len(claim) > 120 {
				claim = strings.TrimSpace(claim[:120]) + "…"
			}
			return fmt.Sprintf("- [%s](%s) — imported %s, %s", strings.TrimSuffix(name, ".md"), name, f.Record.Date, claim)
		}
	}
	return "- [" + strings.TrimSuffix(name, ".md") + "](" + name + ")"
}

func acceptImportProposal(runDir, memDir, name string) error {
	if !contextimport.ProposalName.MatchString(name) {
		return contextimport.ErrUnknownProposal
	}
	b, err := readCortexRecordFile(filepath.Join(runDir, name), contextimport.MaxProposalBytes)
	if err != nil {
		return errors.New("proposal unreadable")
	}
	f, err := os.OpenFile(filepath.Join(memDir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return contextimport.ErrNoteNameCollision
		}
		return errors.New("note not created")
	}
	_, werr := f.Write(b)
	if cerr := f.Close(); werr != nil || cerr != nil {
		os.Remove(filepath.Join(memDir, name))
		return errors.New("note not written")
	}
	return nil
}

func cortexImportInteractive(e env, l importLoop, run string) int {
	dir := importRunDir(l.memDir, run)
	in := bufio.NewReader(cortexImportStdin)
	m, _ := readImportManifest(dir)
	if m.Compacted {
		fmt.Fprintln(e.stdout, "This conversation was compacted; older context may be missing.")
	}
	for {
		check, _, err := runImportCheck(l.memDir, run)
		if err != nil {
			e.errf("cortex import review: the staging folder could not be read")
			return exitFailed
		}
		rv, _ := readImportReview(dir)
		rest := contextimport.Remaining(check, rv)
		if len(rest) == 0 {
			fmt.Fprintln(e.stdout, "Nothing left to review in import "+run+".")
			return exitOK
		}
		f := rest[0]
		fmt.Fprintf(e.stdout, "\n%d left. ", len(rest))
		printImportFinding(e, f)
		opts := "[a]ccept, [e]dit then accept, [r]eject, [q]uit"
		if len(rv.Dispositions) > 0 {
			opts = "[a]ccept, [e]dit then accept, [r]eject, accept [A]ll remaining, [q]uit"
		}
		fmt.Fprintf(e.stdout, "%s: ", opts)
		line, err := in.ReadString('\n')
		choice := strings.TrimSpace(line)
		if err != nil && choice == "" {
			return exitOK
		}
		var code int
		switch choice {
		case "a":
			code = applyImportReview(e, l, run, contextimport.ActionAccept, f.Name, false, false)
		case "e":
			if cortexImportEditor(filepath.Join(dir, f.Name)) != nil {
				e.errf("cortex import review: the editor did not finish; nothing accepted")
				continue
			}
			code = applyImportReview(e, l, run, contextimport.ActionAccept, f.Name, true, false)
		case "r":
			code = applyImportReview(e, l, run, contextimport.ActionReject, f.Name, false, false)
		case "A":
			code = applyImportReview(e, l, run, contextimport.ActionAcceptRemaining, "", false, false)
		case "q":
			return exitOK
		default:
			continue
		}
		if code != exitOK && choice != "e" {
			return code
		}
	}
}

func printImportFinding(e env, f contextimport.Finding) {
	if f.Record == nil {
		fmt.Fprintf(e.stdout, "%s (%s)\n", f.Name, f.Status)
		return
	}
	r := f.Record
	fmt.Fprintf(e.stdout, "%s · %s · %s\n  %s\n", f.Name, r.Kind, r.Date, r.Claim)
	if r.Words != "" {
		fmt.Fprintf(e.stdout, "  Your words: %q\n", r.Words)
	}
	if len(r.Supersedes) > 0 {
		fmt.Fprintf(e.stdout, "  Supersedes: %s\n", strings.Join(r.Supersedes, ", "))
	}
	if len(r.Conflicts) > 0 {
		fmt.Fprintf(e.stdout, "  Conflicts with: %s\n", strings.Join(r.Conflicts, ", "))
	}
	for _, o := range f.Overlaps {
		fmt.Fprintf(e.stdout, "  Overlaps memory: %s (%.0f%%)\n", o.Path, o.Share*100)
	}
}

type importReviewDoc struct {
	RunID     string                      `json:"runId"`
	Check     contextimport.CheckResult   `json:"check"`
	Decisions []contextimport.Disposition `json:"dispositions"`
	Remaining int                         `json:"remaining"`
}

func importReviewView(run string, check contextimport.CheckResult, rv contextimport.ReviewFile) importReviewDoc {
	return importReviewDoc{RunID: run, Check: check, Decisions: rv.Dispositions, Remaining: len(contextimport.Remaining(check, rv))}
}

func printImportReview(e env, run string, m contextimport.Manifest, check contextimport.CheckResult, rv contextimport.ReviewFile) {
	fmt.Fprintf(e.stdout, "import %s: %d passed check, %d rejected, %d left to review\n", run, check.OK, check.Rejected, len(contextimport.Remaining(check, rv)))
	if m.Compacted {
		fmt.Fprintln(e.stdout, "This conversation was compacted; older context may be missing.")
	}
	for _, f := range check.Findings {
		state := f.Status
		if d, ok := rv.Of(f.Name); ok {
			state = d.State
		}
		fmt.Fprintf(e.stdout, "\n[%s] ", state)
		printImportFinding(e, f)
		if f.Status == contextimport.StatusRejected {
			fmt.Fprintf(e.stdout, "  Rejected by check: %s\n", strings.Join(f.Reasons, ", "))
		}
	}
}

func printImportRuns(e env, runs []importRunView) {
	if len(runs) == 0 {
		fmt.Fprintln(e.stdout, "No context imports for this project.")
		return
	}
	for _, v := range runs {
		switch v.State {
		case contextimport.RunRequested:
			fmt.Fprintf(e.stdout, "%s requested: waiting for the loop's next full wake\n", v.RunID)
		case contextimport.RunNotWritten:
			fmt.Fprintf(e.stdout, "%s import not written: the request was carried but no proposals were finished; request it again with looptender cortex import\n", v.RunID)
		case contextimport.RunReviewed:
			fmt.Fprintf(e.stdout, "%s reviewed: %d passed check, %d rejected\n", v.RunID, v.OK, v.Rejected)
		default:
			fmt.Fprintf(e.stdout, "%s to review: %d left\n", v.RunID, v.Remaining)
		}
	}
}

func readImportJSON(path string, v any, limit int64) error {
	b, err := readCortexRecordFile(path, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func readImportManifest(dir string) (contextimport.Manifest, error) {
	var m contextimport.Manifest
	if err := readImportJSON(filepath.Join(dir, contextimport.ManifestName), &m, 16<<10); err != nil {
		return m, err
	}
	if m.Version != contextimport.Version {
		return m, errors.New("unsupported manifest")
	}
	return m, nil
}

func readImportCheck(dir string) (contextimport.CheckResult, error) {
	var c contextimport.CheckResult
	if err := readImportJSON(filepath.Join(dir, "check.json"), &c, 1<<20); err != nil {
		return c, err
	}
	if c.Version != contextimport.Version {
		return c, errors.New("unsupported check result")
	}
	return c, nil
}

func readImportReview(dir string) (contextimport.ReviewFile, error) {
	var r contextimport.ReviewFile
	p := filepath.Join(dir, contextimport.ReviewName)
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return contextimport.ReviewFile{Version: contextimport.Version, RunID: filepath.Base(dir)}, nil
	}
	if err := readImportJSON(p, &r, 1<<20); err != nil || r.Version != contextimport.Version {
		return r, errors.New("unreadable review")
	}
	return r, nil
}

func writeImportJSON(dir, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(b, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return errors.New("write failed")
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func encodeImportJSON(e env, v any) int {
	if json.NewEncoder(e.stdout).Encode(v) != nil {
		return exitFailed
	}
	return exitOK
}

func runCortexImportEditor(path string) error {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	parts := strings.Fields(editor)
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
