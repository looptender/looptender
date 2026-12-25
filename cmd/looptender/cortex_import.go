package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/winbatch"
)

const cortexImportUsage = "usage: looptender cortex import [-c looptender.yaml] [--yes] [--json]\n       looptender cortex import guide|check|done [-c looptender.yaml] [--compacted] [--json]\n       looptender cortex import review [-c looptender.yaml] [--run ID] [--accept NAME --digest D | --edit NAME | --reject NAME | --accept-remaining --digest D] [--json]"

var (
	cortexImportStdin  io.Reader = os.Stdin
	cortexImportNow              = time.Now
	cortexImportPerson           = reviewLevelByPerson
	cortexImportEditor           = runCortexImportEditor
	cortexImportTTY              = func() bool { return isTerminal(os.Stdin) }
)

const cortexImportQuestionIntro = `Bring this conversation's context into project memory?

  The agent in this conversation writes what a new session would need:
  decisions you made (with your words and the date), standing rules,
  pointers to files, and open work with what should trigger it. No
  excerpts, secrets or personal details. You review each item before
  any of it is saved.

`

const cortexImportQuestionChoices = `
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
	digest := fl.String("digest", "", "review: the digest shown with what you accept, so only what you were shown is written")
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
		return cortexImportReview(e, *cfgPath, *run, *accept, *edit, *reject, *digest, *acceptRemaining, *asJSON)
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
	pending     bool
	recent      int
	runs        []importRunView
	unrequested []string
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
	for _, id := range importRequestedRuns(l) {
		ids[id] = true
	}
	entries, _ := os.ReadDir(importStagingRoot(l.memDir))
	for _, de := range entries {
		if contextimport.ValidRunID(de.Name()) && !ids[de.Name()] {
			facts.unrequested = append(facts.unrequested, de.Name())
		}
	}
	sort.Strings(facts.unrequested)
	sorted := make([]string, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(sorted)))
	for _, id := range sorted {
		v := importRunState(l, id, byRun[id])
		v.Loop = loopOf[id]
		facts.runs = append(facts.runs, v)
		if contextimport.Pending(v.State) {
			facts.pending = true
		}
	}
	return facts
}

func importRunState(l importLoop, runID string, r *control.ContextImportRecord) importRunView {
	dir := importRunDir(l.memDir, runID)
	var rf contextimport.RunFacts
	if r != nil {
		rf.RequestOpen = true
		rf.NotSent = r.State == control.ContextImportNotSent
		rf.Delivered = r.State == control.ContextImportDelivered || r.State == control.ContextImportDone
		rf.WokenSince = r.WokenAt != nil || r.State == control.ContextImportDone
	}
	m, merr := readImportManifest(dir)
	rf.Manifest = merr == nil
	if rf.Manifest {
		if c, _, err := computeImportCheck(l, runID, nil); err == nil {
			rf.Check = &c
		}
	}
	rf.Review, _ = readImportReview(l, runID)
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
	cost := importCostEstimate(l, now)
	if !yes {
		fmt.Fprint(e.stdout, cortexImportQuestion(cost)+"\nChoose 1-2 ["+cortexImportDefaultChoice+"]: ")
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
	return saveImportRequest(e, l, now, cost, asJSON)
}

var errImportBusy = errors.New("the loop's control record is being changed; try again")

var importSupported = cortexRecordReads

var errImportUnsupported = errors.New("importing a conversation's context is not supported on Windows, where Looptender does not read project memory records")

func decideImportRequest(l importLoop, memoryDir, person bool, now time.Time) error {
	if !importSupported {
		return errImportUnsupported
	}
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
	rec.Target, rec.Conversation = importConversation(l)
	if prev != nil {
		rec.Requests = contextimport.TrimRequests(prev.Requests, now)
		if ref := importDeliveredSource(prev); ref != "" {
			if rv, ok := importRequested(l, prev.RunID); ok && rv.SourceRef == "" {
				rv.SourceRef = ref
				if err := writeImportReview(l, prev.RunID, rv); err != nil {
					return "", err
				}
			}
		}
	}
	rec.Requests = append(rec.Requests, now)
	at := now
	if err := writeImportReview(l, rec.RunID, contextimport.ReviewFile{Version: contextimport.Version, RequestedAt: &at, Dispositions: []contextimport.Disposition{}}); err != nil {
		return "", err
	}
	if err := control.SaveContextImport(l.cfg.Loop.StateDir, rec); err != nil {
		return "", err
	}
	return rec.RunID, nil
}

func importDeliveredSource(r *control.ContextImportRecord) string {
	if r == nil || r.ConversationDigest == "" || (r.State != control.ContextImportDelivered && r.State != control.ContextImportDone) {
		return ""
	}
	return importSourceRef(r)
}

func importRequested(l importLoop, run string) (contextimport.ReviewFile, bool) {
	dir, err := importReviewDir(l)
	if err != nil {
		return contextimport.ReviewFile{}, false
	}
	if info, err := os.Lstat(filepath.Join(dir, run+".json")); err != nil || !info.Mode().IsRegular() {
		return contextimport.ReviewFile{}, false
	}
	rv, err := readImportReview(l, run)
	if err != nil || rv.RequestedAt == nil {
		return contextimport.ReviewFile{}, false
	}
	return rv, true
}

func importRequestedRuns(l importLoop) []string {
	dir, err := importReviewDir(l)
	if err != nil {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, de := range entries {
		run, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok || !contextimport.ValidRunID(run) {
			continue
		}
		if _, ok := importRequested(l, run); ok {
			out = append(out, run)
		}
	}
	return out
}

func importExpectedSource(l importLoop, run string, rv contextimport.ReviewFile) string {
	if rv.SourceRef != "" {
		return rv.SourceRef
	}
	for _, r := range importProjectLoops(l) {
		if r != nil && r.RunID == run {
			return importDeliveredSource(r)
		}
	}
	return ""
}

func importConversation(l importLoop) (string, string) {
	st, err := state.Load(l.cfg.Loop.StateDir)
	if err != nil {
		return state.Primary, ""
	}
	target := st.Target()
	if st.GoalCopy != nil && st.GoalCopy.Target == target && st.GoalCopy.Conversation != "" {
		return target, st.GoalCopy.Conversation
	}
	if target == state.Primary && l.cfg.Loop.BB != nil && l.cfg.Loop.BB.Thread != "" {
		return target, prompt.ConversationHash(l.cfg.Loop.BB.Thread)
	}
	return target, ""
}

func saveImportRequest(e env, l importLoop, now time.Time, cost contextimport.CostEstimate, asJSON bool) int {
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
			Outcome      string                     `json:"outcome"`
			RunID        string                     `json:"runId"`
			CostEstimate contextimport.CostEstimate `json:"costEstimate"`
		}{"requested", runID, cost})
	}
	fmt.Fprintf(e.stdout, "Requested: the next full wake of loop %s asks its conversation to write proposals (import %s). Review them with looptender cortex import review.\n", l.cfg.Loop.Name, runID)
	return exitOK
}

func importSourceRef(r *control.ContextImportRecord) string {
	return contextimport.SourceRef(r.Harness, r.ConversationDigest, r.RequestedAt)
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
	if r.State != control.ContextImportDelivered || r.ConversationDigest == "" {
		e.errf("cortex import guide: the request was not carried to this conversation; write nothing")
		return exitFailed
	}
	dir := importRunDir(l.memDir, r.RunID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.errf("cortex import guide: the staging folder could not be created")
		return exitFailed
	}
	fmt.Fprint(e.stdout, contextimport.Guide(dir, importSourceRef(r), l.scope))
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

type importMemory struct {
	searched []cortexrecall.File
	records  []cortexrecords.MarkdownFile
	ids      map[string]bool
	read     contextimport.MemoryRead
}

func readImportMemory(memDir string) importMemory {
	m := importMemory{ids: map[string]bool{}}
	searchedBytes, recordBytes := 0, 0
	skipped, err := walkCortexMarkdown(memDir, func(p, rel string) error {
		data, err := readCortexRecordFile(p, cortexrecords.MaxFileBytes)
		if err != nil {
			if info, serr := os.Lstat(p); serr == nil && info.Mode().IsRegular() && info.Size() > cortexrecords.MaxFileBytes {
				m.read.TooLarge++
			} else {
				m.read.Unread++
			}
			return nil
		}
		if cortexrecords.HasRecordFence(data) {
			f := cortexrecords.MarkdownFile{RelativePath: rel, Content: data}
			if len(m.records) <= cortexrecords.MaxFiles && recordBytes <= cortexrecords.MaxTotalBytes {
				recordBytes += len(data)
				m.records = append(m.records, f)
			}
			if r, err := cortexrecords.Evaluate([]cortexrecords.MarkdownFile{f}); err == nil {
				for _, rec := range r.Records {
					m.ids[rec.ID] = true
				}
			}
		}
		switch {
		case len(data) > cortexrecall.MaxFileBytes || searchedBytes+len(data) > cortexrecall.MaxTotalBytes:
			m.read.OverBytes++
		case len(m.searched) == cortexrecall.MaxFiles:
			m.read.OverFiles++
		default:
			searchedBytes += len(data)
			m.searched = append(m.searched, cortexrecall.File{Path: rel, Content: data})
		}
		return nil
	})
	m.read.Unread += skipped
	m.read.Failed = err != nil
	return m
}

func importReviewDir(l importLoop) (string, error) {
	reg, err := registryDirectory(l.registry)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(filepath.Clean(l.memDir)))
	return filepath.Join(reg, "context-import", hex.EncodeToString(sum[:])[:16]), nil
}

func readImportReview(l importLoop, run string) (contextimport.ReviewFile, error) {
	empty := contextimport.ReviewFile{Version: contextimport.Version, RunID: run}
	dir, err := importReviewDir(l)
	if err != nil {
		return empty, err
	}
	p := filepath.Join(dir, run+".json")
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	var r contextimport.ReviewFile
	if err := readImportJSON(p, &r, 1<<20); err != nil || r.Version != contextimport.Version || r.RunID != run {
		return empty, errors.New("unreadable review record")
	}
	return r, nil
}

func writeImportReview(l importLoop, run string, rv contextimport.ReviewFile) error {
	dir, err := importReviewDir(l)
	if err != nil {
		return err
	}
	rv.RunID = run
	return writeImportJSON(dir, run+".json", rv)
}

func importRejectedBefore(l importLoop, except string) map[string]bool {
	out := map[string]bool{}
	dir, err := importReviewDir(l)
	if err != nil {
		return out
	}
	entries, _ := os.ReadDir(dir)
	for _, de := range entries {
		run, ok := strings.CutSuffix(de.Name(), ".json")
		if !ok || run == except || !contextimport.ValidRunID(run) || !de.Type().IsRegular() {
			continue
		}
		rv, err := readImportReview(l, run)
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

func computeImportCheck(l importLoop, runID string, override map[string][]byte) (contextimport.CheckResult, int, error) {
	if !importSupported {
		return contextimport.CheckResult{}, 0, errImportUnsupported
	}
	rv, ok := importRequested(l, runID)
	if !ok {
		return contextimport.CheckResult{}, 0, errImportUnrequested
	}
	dir := importRunDir(l.memDir, runID)
	for _, p := range []string{filepath.Join(l.memDir, ".proposals"), importStagingRoot(l.memDir), dir} {
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			return contextimport.CheckResult{}, 0, errors.New("staging folder is not a plain directory")
		}
	}
	props, err := readImportProposals(dir)
	if err != nil {
		return contextimport.CheckResult{}, 0, err
	}
	for i := range props {
		if b, ok := override[props[i].Name]; ok {
			props[i].Content = b
		}
	}
	mem := readImportMemory(l.memDir)
	return contextimport.Check(contextimport.CheckInput{Proposals: props, Memory: mem.searched, Records: mem.records, MemoryIDs: mem.ids, Read: mem.read, Rejected: importRejectedBefore(l, runID), SourceRef: importExpectedSource(l, runID, rv)}), len(props), nil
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
	res, n, err := computeImportCheck(l, run, nil)
	if errors.Is(err, errImportUnrequested) {
		e.errf("cortex import %s: %v", name, err)
		return exitFailed
	}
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
		printImportUnread(e, res)
		if done {
			fmt.Fprintln(e.stdout, "Manifest written. Fix or remove rejected proposals and run done again if you can; the person reviews the rest. Then continue the task.")
		}
	}
	if res.Rejected > 0 {
		return exitFailed
	}
	return exitOK
}

func cortexImportReview(e env, cfgPath, run, accept, edit, reject, digest string, acceptRemaining, asJSON bool) int {
	l, code := loadImportLoop(cfgPath)
	if code != "" {
		e.errf("cortex import review: %s", code)
		return exitFailed
	}
	now := cortexImportNow().UTC()
	if run == "" {
		facts := importFacts(l, now)
		for _, u := range facts.unrequested {
			e.errf("cortex import review: ignored %s: no person requested it", u)
		}
		for _, v := range facts.runs {
			if v.State == contextimport.RunToReview {
				run = v.RunID
				break
			}
		}
		if run == "" && (accept != "" || edit != "" || acceptRemaining) {
			e.errf("cortex import review refused, nothing written: no import has a proposal left to review; name one with --run")
			return exitFailed
		}
		if run == "" {
			if asJSON {
				return encodeImportJSON(e, struct {
					Runs        []importRunView `json:"runs"`
					Unrequested []string        `json:"unrequested,omitempty"`
				}{facts.runs, facts.unrequested})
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
		check, _, err := computeImportCheck(l, run, nil)
		if errors.Is(err, errImportUnrequested) {
			e.errf("cortex import review: %v", err)
			return exitFailed
		}
		if err != nil {
			e.errf("cortex import review: the staging folder could not be read")
			return exitFailed
		}
		rv, _ := readImportReview(l, run)
		existing := importExisting(l.memDir, &check)
		if asJSON {
			return encodeImportJSON(e, importReviewView(run, check, rv, existing, now))
		}
		m, _ := readImportManifest(dir)
		printImportReview(e, run, m, check, rv, existing, now)
		return exitOK
	}
	if edit != "" {
		out, err := editImportProposal(l, run, edit, now)
		return reportImportReview(e, out, err, asJSON)
	}
	out, err := reviewImportRun(l, run, action, target, cortexImportPerson(), digest, nil, now)
	return reportImportReview(e, out, err, asJSON)
}

func editImportProposal(l importLoop, run, name string, now time.Time) (importReviewOutcome, error) {
	if !cortexImportPerson() {
		return importReviewOutcome{}, importReviewRefusal{contextimport.ErrReviewNotPerson}
	}
	check, _, err := computeImportCheck(l, run, nil)
	if errors.Is(err, errImportUnrequested) {
		return importReviewOutcome{}, err
	}
	if err != nil {
		return importReviewOutcome{}, errImportStagingUnread
	}
	if check.AcceptRefused() {
		return importReviewOutcome{}, importReviewRefusal{contextimport.ErrMemoryUnread}
	}
	f, ok := importFinding(check, name)
	if !ok || f.Rendered == nil {
		return importReviewOutcome{}, importReviewRefusal{contextimport.ErrNotAcceptable}
	}
	if len(f.Group) > 0 {
		return importReviewOutcome{}, importReviewRefusal{errImportEditGroup}
	}
	dir, err := importReviewDir(l)
	if err != nil {
		return importReviewOutcome{}, errImportReviewWrite
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return importReviewOutcome{}, errImportReviewWrite
	}
	tmp, err := os.CreateTemp(dir, "edit-*.md")
	if err != nil {
		return importReviewOutcome{}, errImportReviewWrite
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(f.Rendered)
	if cerr := tmp.Close(); werr != nil || cerr != nil {
		return importReviewOutcome{}, errImportReviewWrite
	}
	if err := cortexImportEditor(tmp.Name()); err != nil {
		return importReviewOutcome{}, errImportEditor
	}
	edited, err := readCortexRecordFile(tmp.Name(), contextimport.MaxProposalBytes+1)
	if err != nil {
		return importReviewOutcome{}, errImportEditor
	}
	override := map[string][]byte{name: edited}
	shown, _, err := computeImportCheck(l, run, override)
	if errors.Is(err, errImportUnrequested) {
		return importReviewOutcome{}, err
	}
	if err != nil {
		return importReviewOutcome{}, errImportStagingUnread
	}
	rv, _ := readImportReview(l, run)
	existing := importExisting(l.memDir, &shown)
	plan, err := contextimport.PlanFor(shown, rv, contextimport.ReviewRequest{Person: true, Action: contextimport.ActionAccept, Name: name, Edited: true, Existing: existing, Now: now})
	if err != nil {
		return importReviewOutcome{}, importReviewRefusal{err}
	}
	return reviewImportRun(l, run, contextimport.ActionAccept, name, true, contextimport.PlanDigest(plan), override, now)
}

func reportImportReview(e env, out importReviewOutcome, err error, asJSON bool) int {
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
	if asJSON {
		if encodeImportJSON(e, struct {
			Applied    []contextimport.Disposition `json:"applied"`
			IndexLines []string                    `json:"indexLines,omitempty"`
		}{out.applied, out.lines}) != exitOK {
			return exitFailed
		}
	} else {
		for _, d := range out.applied {
			fmt.Fprintf(e.stdout, "%s %s\n", d.State, d.Name)
		}
		if len(out.lines) > 0 {
			fmt.Fprintln(e.stdout, "Proposed index lines for MEMORY.md (not written):")
			for _, s := range out.lines {
				fmt.Fprintln(e.stdout, "  "+s)
			}
		}
	}
	if len(out.applied) < out.decided {
		return exitFailed
	}
	return exitOK
}

var (
	errImportStagingUnread = errors.New("the staging folder could not be read")
	errImportUnrequested   = errors.New("no person requested this import; its folder is ignored")
	errImportReviewUnread  = errors.New("the review record could not be read; nothing written")
	errImportReviewWrite   = errors.New("the review record could not be written")
	errImportEditor        = errors.New("the editor did not finish; nothing accepted")
	errImportEditGroup     = errors.New("this proposal is linked to others by supersedes or conflictsWith; accept or reject them together instead of editing one")
	errImportBreaksMemory  = errors.New("accepting this would leave project memory that cortex records refuses; nothing written")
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

func importExisting(memDir string, check *contextimport.CheckResult) map[string]bool {
	existing := map[string]bool{}
	entries, err := os.ReadDir(memDir)
	if err != nil && !check.AcceptRefused() {
		check.Unread = append(contextimport.MemoryRead{Failed: true}.Describe(), check.Unread...)
	}
	for _, de := range entries {
		existing[de.Name()] = true
	}
	return existing
}

func importFinding(check contextimport.CheckResult, name string) (contextimport.Finding, bool) {
	for _, f := range check.Findings {
		if f.Name == name {
			return f, true
		}
	}
	return contextimport.Finding{}, false
}

func reviewImportRun(l importLoop, run, action, target string, person bool, want string, override map[string][]byte, now time.Time) (importReviewOutcome, error) {
	check, _, err := computeImportCheck(l, run, override)
	if errors.Is(err, errImportUnrequested) {
		return importReviewOutcome{}, err
	}
	if err != nil {
		return importReviewOutcome{}, errImportStagingUnread
	}
	rv, err := readImportReview(l, run)
	if err != nil {
		return importReviewOutcome{}, errImportReviewUnread
	}
	if rv.SourceRef == "" {
		rv.SourceRef = importExpectedSource(l, run, rv)
	}
	existing := importExisting(l.memDir, &check)
	ds, err := contextimport.DecideReview(check, rv, contextimport.ReviewRequest{Person: person, Action: action, Name: target, Edited: override != nil, Want: want, Existing: existing, Now: now})
	if err != nil {
		return importReviewOutcome{}, importReviewRefusal{err}
	}
	var notes []cortexrecords.MarkdownFile
	for _, d := range ds {
		if d.State != contextimport.DispositionAccepted {
			continue
		}
		f, _ := importFinding(check, d.Name)
		if f.Rendered == nil || f.Content != d.Content {
			return importReviewOutcome{}, importReviewRefusal{contextimport.ErrReviewChanged}
		}
		notes = append(notes, cortexrecords.MarkdownFile{RelativePath: d.Name, Content: f.Rendered})
	}
	if len(notes) > 0 {
		if err := importMemoryRefusal(l.memDir, notes); err != nil {
			return importReviewOutcome{}, importReviewRefusal{err}
		}
	}
	out := importReviewOutcome{decided: len(ds)}
	for _, d := range ds {
		if d.State == contextimport.DispositionAccepted {
			f, _ := importFinding(check, d.Name)
			if err := acceptImportProposal(l.memDir, d.Name, f.Rendered); err != nil {
				out.failed = importNoteFailure{d.Name, err}
				break
			}
			out.lines = append(out.lines, importIndexLine(check, d.Name))
		}
		out.applied = append(out.applied, d)
	}
	if len(out.applied) > 0 {
		if err := writeImportReview(l, run, contextimport.Apply(rv, out.applied)); err != nil {
			return out, errImportReviewWrite
		}
	}
	return out, nil
}

func importMemoryRefusal(memDir string, notes []cortexrecords.MarkdownFile) error {
	mem := readImportMemory(memDir)
	if !mem.read.Complete() {
		return contextimport.ErrMemoryUnread
	}
	files := make([]cortexrecords.MarkdownFile, 0, len(mem.searched))
	for _, m := range mem.searched {
		files = append(files, cortexrecords.MarkdownFile{RelativePath: m.Path, Content: m.Content})
	}
	if _, err := cortexrecords.Evaluate(files); err != nil && !importOverRecordBound(err) {
		return errImportBreaksMemory
	}
	if _, err := cortexrecords.Evaluate(mem.records); err != nil {
		return nil
	}
	if _, err := cortexrecords.Evaluate(append(mem.records, notes...)); err != nil && !importOverRecordBound(err) {
		return errImportBreaksMemory
	}
	return nil
}

func importOverRecordBound(err error) bool {
	var r *cortexrecords.RefusalError
	return errors.As(err, &r) && (r.Code == cortexrecords.RefusalInputBound || r.Code == cortexrecords.RefusalRecordBound)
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

func acceptImportProposal(memDir, name string, rendered []byte) error {
	if !contextimport.ProposalName.MatchString(name) || rendered == nil {
		return contextimport.ErrUnknownProposal
	}
	f, err := os.OpenFile(filepath.Join(memDir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return contextimport.ErrNoteNameCollision
		}
		return errors.New("note not created")
	}
	_, werr := f.Write(rendered)
	if cerr := f.Close(); werr != nil || cerr != nil {
		os.Remove(filepath.Join(memDir, name))
		return errors.New("note not written")
	}
	return nil
}

func importPlanDigest(check contextimport.CheckResult, rv contextimport.ReviewFile, action, name string, existing map[string]bool, now time.Time) string {
	plan, err := contextimport.PlanFor(check, rv, contextimport.ReviewRequest{Person: true, Action: action, Name: name, Existing: existing, Now: now})
	if err != nil {
		return ""
	}
	return contextimport.PlanDigest(plan)
}

func cortexImportInteractive(e env, l importLoop, run string) int {
	in := bufio.NewReader(cortexImportStdin)
	m, _ := readImportManifest(importRunDir(l.memDir, run))
	if m.Compacted {
		fmt.Fprintln(e.stdout, "This conversation was compacted; older context may be missing.")
	}
	told := ""
	for {
		check, _, err := computeImportCheck(l, run, nil)
		if errors.Is(err, errImportUnrequested) {
			e.errf("cortex import review: %v", err)
			return exitFailed
		}
		if err != nil {
			e.errf("cortex import review: the staging folder could not be read")
			return exitFailed
		}
		rv, _ := readImportReview(l, run)
		rest := contextimport.Remaining(check, rv)
		now := cortexImportNow().UTC()
		existing := importExisting(l.memDir, &check)
		if text := check.UnreadText(); text != told {
			printImportUnread(e, check)
			told = text
		}
		if len(rest) == 0 {
			fmt.Fprintln(e.stdout, "Nothing left to review in import "+run+".")
			return exitOK
		}
		f := rest[0]
		fmt.Fprintf(e.stdout, "\n%d left. ", len(rest))
		printImportFinding(e, f)
		acceptWant := importPlanDigest(check, rv, contextimport.ActionAccept, f.Name, existing, now)
		allWant := ""
		opts := "[a]ccept, [e]dit then accept, [r]eject, [q]uit"
		if len(rv.Dispositions) > 0 {
			allWant = importPlanDigest(check, rv, contextimport.ActionAcceptRemaining, "", existing, now)
			opts = "[a]ccept, [e]dit then accept, [r]eject, accept [A]ll remaining, [q]uit"
		}
		if check.AcceptRefused() {
			opts = "[r]eject, [q]uit"
		}
		fmt.Fprintf(e.stdout, "%s: ", opts)
		line, err := in.ReadString('\n')
		choice := strings.TrimSpace(line)
		if err != nil && choice == "" {
			return exitOK
		}
		var out importReviewOutcome
		switch choice {
		case "a":
			out, err = reviewImportRun(l, run, contextimport.ActionAccept, f.Name, true, acceptWant, nil, now)
		case "e":
			out, err = editImportProposal(l, run, f.Name, now)
		case "r":
			out, err = reviewImportRun(l, run, contextimport.ActionReject, f.Name, true, "", nil, now)
		case "A":
			out, err = reviewImportRun(l, run, contextimport.ActionAcceptRemaining, "", true, allWant, nil, now)
		case "q":
			return exitOK
		default:
			continue
		}
		if code := reportImportReview(e, out, err, false); code != exitOK && choice != "e" {
			return code
		}
	}
}

func printImportUnread(e env, check contextimport.CheckResult) {
	if text := check.UnreadText(); text != "" {
		fmt.Fprintln(e.stdout, text)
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
	if len(f.Group) > 0 {
		fmt.Fprintf(e.stdout, "  Decided together with: %s\n", strings.Join(f.Group, ", "))
	}
	for _, o := range f.Overlaps {
		fmt.Fprintf(e.stdout, "  Overlaps memory: %s (%.0f%%)\n", o.Path, o.Share*100)
	}
	if f.Rendered != nil {
		fmt.Fprintf(e.stdout, "  Written to memory exactly as (content %s):\n", f.Content)
		for _, line := range strings.Split(strings.TrimRight(string(f.Rendered), "\n"), "\n") {
			fmt.Fprintln(e.stdout, "    "+line)
		}
	}
}

type importReviewDoc struct {
	RunID                 string                      `json:"runId"`
	Check                 contextimport.CheckResult   `json:"check"`
	Decisions             []contextimport.Disposition `json:"dispositions"`
	Remaining             int                         `json:"remaining"`
	Records               map[string]string           `json:"records,omitempty"`
	AcceptDigests         map[string]string           `json:"acceptDigests,omitempty"`
	AcceptRemainingDigest string                      `json:"acceptRemainingDigest,omitempty"`
}

func importReviewView(run string, check contextimport.CheckResult, rv contextimport.ReviewFile, existing map[string]bool, now time.Time) importReviewDoc {
	doc := importReviewDoc{RunID: run, Check: check, Decisions: rv.Dispositions, Remaining: len(contextimport.Remaining(check, rv)), Records: map[string]string{}, AcceptDigests: map[string]string{}}
	for _, f := range contextimport.Remaining(check, rv) {
		doc.Records[f.Name] = string(f.Rendered)
		if d := importPlanDigest(check, rv, contextimport.ActionAccept, f.Name, existing, now); d != "" {
			doc.AcceptDigests[f.Name] = d
		}
	}
	if len(rv.Dispositions) > 0 {
		doc.AcceptRemainingDigest = importPlanDigest(check, rv, contextimport.ActionAcceptRemaining, "", existing, now)
	}
	return doc
}

func printImportReview(e env, run string, m contextimport.Manifest, check contextimport.CheckResult, rv contextimport.ReviewFile, existing map[string]bool, now time.Time) {
	rest := contextimport.Remaining(check, rv)
	fmt.Fprintf(e.stdout, "import %s: %d passed check, %d rejected, %d left to review\n", run, check.OK, check.Rejected, len(rest))
	if m.Compacted {
		fmt.Fprintln(e.stdout, "This conversation was compacted; older context may be missing.")
	}
	printImportUnread(e, check)
	for _, f := range check.Findings {
		state := f.Status
		if d, ok := rv.Of(f.Name); ok {
			state = d.State
		}
		fmt.Fprintf(e.stdout, "\n[%s] ", state)
		if f.Status == contextimport.StatusRejected {
			fmt.Fprintf(e.stdout, "%s\n  Rejected by check: %s\n", f.Name, strings.Join(f.Reasons, ", "))
			continue
		}
		printImportFinding(e, f)
		if _, decided := rv.Of(f.Name); !decided {
			if d := importPlanDigest(check, rv, contextimport.ActionAccept, f.Name, existing, now); d != "" {
				fmt.Fprintf(e.stdout, "  Accept: looptender cortex import review --run %s --accept %s --digest %s\n", run, f.Name, d)
			}
		}
	}
	if len(rest) > 0 && len(rv.Dispositions) > 0 {
		if d := importPlanDigest(check, rv, contextimport.ActionAcceptRemaining, "", existing, now); d != "" {
			fmt.Fprintf(e.stdout, "\nAccept all remaining: looptender cortex import review --run %s --accept-remaining --digest %s\n", run, d)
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
		case contextimport.RunWriting:
			fmt.Fprintf(e.stdout, "%s writing: the request was carried; the conversation has until its next wake to finish\n", v.RunID)
		case contextimport.RunNotSent:
			fmt.Fprintf(e.stdout, "%s not sent: the loop was no longer on the conversation it was asked for; ask again from the conversation you want\n", v.RunID)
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
	winbatch.Quote(cmd)
	return cmd.Run()
}
