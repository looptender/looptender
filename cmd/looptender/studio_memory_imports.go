package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

const (
	studioMemoryImportsPrefix = "api/v2/memory-imports/"
	studioImportActionAccept  = "accept"
	studioImportActionReject  = "reject"
	studioImportActionAll     = "accept-remaining"
	studioImportActionRequest = "request"
	studioImportMaxLoopName   = 128
)

var errStudioImportNoLoop = errors.New("no loop uses this project's memory")

type panelStudioMemoryImportReview struct {
	req  studio.MemoryImportActionRequest
	want string
}

func studioImportLoops(registryDir, memDir string) []importLoop {
	dir, err := registryDirectory(registryDir)
	if err != nil {
		return nil
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	scope := "project/" + studioMemorySlug(studioMemoryName(memDir))
	var out []importLoop
	for _, e := range f.Entries {
		cfg, ok := clientConfig(e)
		if !ok {
			continue
		}
		ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
		if err != nil || ref == nil || filepath.Clean(ref.Path) != filepath.Clean(memDir) {
			continue
		}
		out = append(out, importLoop{cfg: cfg, memDir: memDir, scope: scope, registry: registryDir})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].cfg.Loop.Name < out[j].cfg.Loop.Name })
	return out
}

func studioImportProject(registryDir, slug string) (studioMemoryProject, error) {
	links, err := readStudioMemoryLinks(registryDir)
	if err != nil {
		return studioMemoryProject{}, err
	}
	return links.pick(slug)
}

type studioMemoryImportsRead struct {
	studio.MemoryImports
	Unread []studioMemoryUnread `json:"unread,omitempty"`
}

func studioImportItems(l importLoop, runID string) ([]studio.MemoryImportItem, []contextimport.MemoryUnread) {
	check, _, err := computeImportCheck(l, runID, nil)
	if err != nil {
		return nil, nil
	}
	rv, _ := readImportReview(l, runID)
	var out []studio.MemoryImportItem
	for _, f := range check.Findings {
		it := studio.MemoryImportItem{Run: runID, Name: f.Name, State: "to_review"}
		if f.Status != contextimport.StatusOK {
			it.State = "check_rejected"
			it.Reasons = f.Reasons
		} else if d, done := rv.Of(f.Name); done {
			it.State = d.State
		}
		if r := f.Record; r != nil && it.State != "check_rejected" {
			it.Kind, it.Date, it.Claim, it.Words = r.Kind, r.Date, r.Claim, r.Words
			it.Supersedes, it.ConflictsWith = r.Supersedes, r.Conflicts
		}
		for _, o := range f.Overlaps {
			it.Overlaps = append(it.Overlaps, o.Path)
		}
		out = append(out, it)
	}
	return out, check.Unread
}

func studioMemoryImportsDoc(loops []importLoop, p studioMemoryProject, now time.Time) studioMemoryImportsRead {
	doc := studioMemoryImportsRead{MemoryImports: studio.MemoryImports{SchemaVersion: studioSchemaVersion, ReadAt: now, Project: p.slug, Runs: []studio.MemoryImportRun{}, Items: []studio.MemoryImportItem{}, Loops: []studio.MemoryImportLoop{}}}
	facts := importFacts(loops[0], now)
	for _, r := range facts.runs {
		doc.Runs = append(doc.Runs, studio.MemoryImportRun{RunID: r.RunID, State: string(r.State), Compacted: r.Compacted, Proposals: r.Proposals, OK: r.OK, Rejected: r.Rejected, Remaining: r.Remaining})
		if r.State == contextimport.RunToReview {
			items, unread := studioImportItems(loops[0], r.RunID)
			doc.Items = append(doc.Items, items...)
			doc.Unread = studioImportUnread(p.name, unread)
		}
	}
	for _, l := range loops {
		entry := studio.MemoryImportLoop{Name: l.cfg.Loop.Name, CanRequest: true}
		if err := decideImportRequest(l, true, true, now); err != nil {
			entry.CanRequest, entry.Refusal = false, err.Error()
		}
		doc.Loops = append(doc.Loops, entry)
	}
	return doc
}

func studioImportUnread(project string, unread []contextimport.MemoryUnread) []studioMemoryUnread {
	var out []studioMemoryUnread
	for _, u := range unread {
		out = append(out, studioMemoryUnread{Code: u.Code, Project: project, Files: u.Files, Text: u.Text})
	}
	return out
}

func (m *studioMemory) MemoryImports(_ context.Context, project string) (json.RawMessage, error) {
	if project != "" && !studioMemoryRecordID.MatchString(project) {
		return nil, errStudioMemoryNoStore
	}
	links, err := m.links()
	if err != nil {
		return nil, err
	}
	p, err := links.pick(project)
	if err != nil {
		return nil, err
	}
	loops := studioImportLoops(m.directory, p.dir)
	if len(loops) == 0 {
		return nil, errStudioMemoryUnread
	}
	return json.Marshal(studioMemoryImportsDoc(loops, p, m.now().UTC()))
}

func decodeStudioMemoryImportRequest(body io.Reader) (studio.MemoryImportActionRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studio.MemoryImportActionRequest{}, false
	}
	var req studio.MemoryImportActionRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studio.MemoryImportActionRequest{}, false
	}
	if req.Project != "" && !studioMemoryRecordID.MatchString(req.Project) {
		return studio.MemoryImportActionRequest{}, false
	}
	switch req.Action {
	case studioImportActionAccept, studioImportActionReject:
		ok := contextimport.ValidRunID(req.Run) && contextimport.ProposalName.MatchString(req.Name) && req.Loop == ""
		return req, ok
	case studioImportActionAll:
		return req, contextimport.ValidRunID(req.Run) && req.Name == "" && req.Loop == ""
	case studioImportActionRequest:
		ok := req.Run == "" && req.Name == "" && req.Loop != "" && len(req.Loop) <= studioImportMaxLoopName
		return req, ok
	}
	return studio.MemoryImportActionRequest{}, false
}

func (c *panelChanges) serveStudioMemoryImports(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioMemoryImportsPrefix)
	if (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !c.isPersonStudioSession(session) {
		http.Error(w, c.studioStrictPersonRefusal(session, "Only a person's local Studio session can review imported memory or ask for an import."), http.StatusForbidden)
		return
	}
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
	}
	req, ok := decodeStudioMemoryImportRequest(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		reply = c.prepareStudioMemoryImport(session, req)
	} else {
		reply = c.confirmStudioMemoryImport(session, req, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(reply)
}

func studioImportRefused(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: text}}
}

func studioImportNoMemory(err error) string {
	if errors.Is(err, errStudioMemoryUnread) {
		return err.Error() + " Nothing was changed."
	}
	return "That project or loop has no memory to import into. Nothing was changed."
}

func (c *panelChanges) studioImportLoopFor(req studio.MemoryImportActionRequest) (importLoop, error) {
	p, err := studioImportProject(c.registry, req.Project)
	if err != nil {
		return importLoop{}, err
	}
	loops := studioImportLoops(c.registry, p.dir)
	if len(loops) == 0 {
		return importLoop{}, errStudioMemoryUnread
	}
	if req.Action != studioImportActionRequest {
		return loops[0], nil
	}
	i := slices.IndexFunc(loops, func(l importLoop) bool { return l.cfg.Loop.Name == req.Loop })
	if i < 0 {
		return importLoop{}, errStudioImportNoLoop
	}
	return loops[i], nil
}

func studioImportPlan(l importLoop, req studio.MemoryImportActionRequest, now time.Time) ([]contextimport.Disposition, contextimport.CheckResult, error) {
	check, _, err := computeImportCheck(l, req.Run, nil)
	if errors.Is(err, errImportUnsupported) {
		return nil, check, err
	}
	if err != nil {
		return nil, check, errImportStagingUnread
	}
	rv, err := readImportReview(l, req.Run)
	if err != nil {
		return nil, check, errImportReviewUnread
	}
	existing := importExisting(l.memDir, &check)
	ds, err := contextimport.PlanFor(check, rv, contextimport.ReviewRequest{Person: true, Action: req.Action, Name: req.Name, Existing: existing, Now: now})
	return ds, check, err
}

func (c *panelChanges) prepareStudioMemoryImport(session string, req studio.MemoryImportActionRequest) panelChangeReply {
	l, err := c.studioImportLoopFor(req)
	if err != nil {
		return studioImportRefused(studioImportNoMemory(err))
	}
	now := c.now().UTC()
	var title, confirm string
	var lines []dockText
	unread := ""
	review := &panelStudioMemoryImportReview{req: req}
	if req.Action == studioImportActionRequest {
		if err := decideImportRequest(l, true, true, now); err != nil {
			return studioImportRefused("No import was requested: " + err.Error() + ".")
		}
		title, confirm = fmt.Sprintf("Ask %s for a context import?", l.cfg.Loop.Name), "Ask for import"
		lines = append(lines,
			txt(fmt.Sprintf("The next full wake of %s asks its conversation to write proposed project memory into the import folder. It does not open transcript files.", l.cfg.Loop.Name)),
			txt("Cost: "+importCostEstimate(l, now).Describe("that conversation", now)),
			txt("You review every proposal here before any is saved."),
		)
	} else {
		ds, check, err := studioImportPlan(l, req, now)
		if err != nil {
			return studioImportRefused("Nothing was changed: " + err.Error() + ".")
		}
		review.want = contextimport.PlanDigest(ds)
		unread = check.UnreadText()
		switch req.Action {
		case studioImportActionAccept:
			title, confirm = "Accept into project memory?", "Accept"
			if len(ds) > 1 {
				title = fmt.Sprintf("Accept %d linked proposals into project memory?", len(ds))
			}
			for _, d := range ds {
				lines = append(lines, studioImportRecordLines(check, d.Name)...)
			}
			lines = append(lines, txt("Writes exactly these records into project memory. If any changes before you confirm, nothing is written. The index line is proposed, not written."))
		case studioImportActionReject:
			title, confirm = "Reject this proposal?", "Reject"
			names := make([]string, 0, len(ds))
			for _, d := range ds {
				names = append(names, d.Name)
			}
			lines = append(lines, txt(fmt.Sprintf("Keeps %s in the import folder as rejected, so a later import does not propose it again unchanged.", strings.Join(names, ", "))))
		case studioImportActionAll:
			title, confirm = fmt.Sprintf("Accept %d remaining proposals?", len(ds)), "Accept all"
			for _, d := range ds {
				lines = append(lines, studioImportRecordLines(check, d.Name)...)
			}
			lines = append(lines, txt("Writes exactly these records into project memory. If any changes before you confirm, nothing is written."))
		}
	}
	if unread != "" {
		lines = append(lines, txt(unread))
	}
	value, err := panelRandom(32)
	if err != nil {
		return studioImportRefused("A review could not be created. Nothing was changed.")
	}
	expires := now.Add(panelHoldFormTTL)
	key := req.Project + "/" + req.Run + "/" + req.Name + req.Loop
	c.keep(value, panelForm{session: session, key: key, action: req.Action, expires: expires, studioMemoryImport: review})
	return panelChangeReply{Preview: &panelPreview{Action: req.Action, Key: key, Title: title, Lines: lines, Confirm: confirm, Form: value, ExpiresAt: expires}}
}

func studioImportRecordLines(check contextimport.CheckResult, name string) []dockText {
	f, ok := importFinding(check, name)
	if !ok || f.Status != contextimport.StatusOK {
		return []dockText{txt(name)}
	}
	return []dockText{txt(name + " (" + f.Content + "):"), txt(string(f.Rendered))}
}

func studioImportReviewAgain(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: text, Retry: true}}
}

func (c *panelChanges) confirmStudioMemoryImport(session string, req studio.MemoryImportActionRequest, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.action != req.Action || f.studioMemoryImport == nil || f.studioMemoryImport.req != req || !c.now().Before(f.expires) {
		return studioImportReviewAgain("This review expired, was already used, or does not match this import action. Review again; nothing was changed.")
	}
	l, err := c.studioImportLoopFor(req)
	if err != nil {
		return studioImportRefused(studioImportNoMemory(err))
	}
	now := c.now().UTC()
	if req.Action == studioImportActionRequest {
		if err := decideImportRequest(l, true, true, now); err != nil {
			return studioImportRefused("No import was requested: " + err.Error() + ".")
		}
		runID, err := recordImportRequest(l, now)
		if errors.Is(err, errImportBusy) {
			return studioImportReviewAgain("The loop's control record is being changed. Review again; nothing was requested.")
		}
		if err != nil {
			return studioImportRefused("The request could not be saved. Nothing was requested.")
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: fmt.Sprintf("Requested import %s: the next full wake of %s asks its conversation to write proposals.", runID, l.cfg.Loop.Name)}}
	}
	ds, _, err := studioImportPlan(l, req, now)
	if errors.Is(err, contextimport.ErrMemoryUnread) {
		return studioImportRefused("Nothing was changed: " + err.Error() + ".")
	}
	if err != nil || contextimport.PlanDigest(ds) != f.studioMemoryImport.want {
		return studioImportReviewAgain("The proposals changed since this review. Review again; nothing was changed.")
	}
	out, err := reviewImportRun(l, req.Run, req.Action, req.Name, true, f.studioMemoryImport.want, nil, now)
	if errors.Is(err, contextimport.ErrReviewChanged) {
		return studioImportReviewAgain("The proposals changed since this review. Review again; nothing was changed.")
	}
	if err != nil {
		return studioImportRefused("Nothing was changed: " + err.Error() + ".")
	}
	var parts []string
	for _, d := range out.applied {
		parts = append(parts, d.State+" "+d.Name)
	}
	text := "Nothing was changed."
	if len(parts) > 0 {
		text = strings.ToUpper(parts[0][:1]) + strings.Join(parts, ", ")[1:] + "."
	}
	if len(out.lines) > 0 {
		text += " Proposed index lines for MEMORY.md (not written): " + strings.Join(out.lines, " ")
	}
	if out.failed != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "failed", Text: text + " Stopped: " + out.failed.Error() + "."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
}
