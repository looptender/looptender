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
	"os"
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
	req   studio.MemoryImportActionRequest
	names []string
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
	projects, err := studioMemoryProjects(registryDir)
	if err != nil {
		return studioMemoryProject{}, err
	}
	if slug == "" {
		return projects[0], nil
	}
	for _, p := range projects {
		if p.slug == slug {
			return p, nil
		}
	}
	return studioMemoryProject{}, errStudioMemoryNoStore
}

func studioImportCheckOf(memDir, runID string) (contextimport.CheckResult, bool) {
	if c, err := readImportCheck(importRunDir(memDir, runID)); err == nil {
		return c, true
	}
	c, _, err := computeImportCheck(memDir, runID)
	return c, err == nil
}

func studioImportItems(memDir, runID string) []studio.MemoryImportItem {
	check, ok := studioImportCheckOf(memDir, runID)
	if !ok {
		return nil
	}
	rv, _ := readImportReview(importRunDir(memDir, runID))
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
	return out
}

func studioMemoryImportsDoc(registryDir string, p studioMemoryProject, now time.Time) studio.MemoryImports {
	doc := studio.MemoryImports{SchemaVersion: studioSchemaVersion, ReadAt: now, Project: p.slug, Runs: []studio.MemoryImportRun{}, Items: []studio.MemoryImportItem{}, Loops: []studio.MemoryImportLoop{}}
	loops := studioImportLoops(registryDir, p.dir)
	if len(loops) == 0 {
		return doc
	}
	facts := importFacts(loops[0], now)
	for _, r := range facts.runs {
		doc.Runs = append(doc.Runs, studio.MemoryImportRun{RunID: r.RunID, State: string(r.State), Compacted: r.Compacted, Proposals: r.Proposals, OK: r.OK, Rejected: r.Rejected, Remaining: r.Remaining})
		if r.State == contextimport.RunToReview {
			doc.Items = append(doc.Items, studioImportItems(p.dir, r.RunID)...)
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

func (m *studioMemory) MemoryImports(_ context.Context, project string) (json.RawMessage, error) {
	if project != "" && !studioMemoryRecordID.MatchString(project) {
		return nil, errStudioMemoryNoStore
	}
	p, err := studioImportProject(m.directory, project)
	if err != nil {
		return nil, err
	}
	return json.Marshal(studioMemoryImportsDoc(m.directory, p, m.now().UTC()))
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

func (c *panelChanges) studioImportLoopFor(req studio.MemoryImportActionRequest) (importLoop, error) {
	p, err := studioImportProject(c.registry, req.Project)
	if err != nil {
		return importLoop{}, err
	}
	loops := studioImportLoops(c.registry, p.dir)
	if len(loops) == 0 {
		return importLoop{}, errStudioImportNoLoop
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
	check, _, err := computeImportCheck(l.memDir, req.Run)
	if err != nil {
		return nil, check, errImportStagingUnread
	}
	rv, err := readImportReview(importRunDir(l.memDir, req.Run))
	if err != nil {
		return nil, check, errImportReviewUnread
	}
	existing := map[string]bool{}
	if entries, err := os.ReadDir(l.memDir); err == nil {
		for _, de := range entries {
			existing[de.Name()] = true
		}
	}
	ds, err := contextimport.DecideReview(check, rv, contextimport.ReviewRequest{Person: true, Action: req.Action, Name: req.Name, Existing: existing, Now: now})
	return ds, check, err
}

func studioImportNames(ds []contextimport.Disposition) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Name+"\x00"+d.State)
	}
	return out
}

func (c *panelChanges) prepareStudioMemoryImport(session string, req studio.MemoryImportActionRequest) panelChangeReply {
	l, err := c.studioImportLoopFor(req)
	if err != nil {
		return studioImportRefused("That project or loop has no memory to import into. Nothing was changed.")
	}
	now := c.now().UTC()
	var title, confirm string
	var lines []dockText
	review := &panelStudioMemoryImportReview{req: req}
	if req.Action == studioImportActionRequest {
		if err := decideImportRequest(l, true, true, now); err != nil {
			return studioImportRefused("No import was requested: " + err.Error() + ".")
		}
		title, confirm = fmt.Sprintf("Ask %s for a context import?", l.cfg.Loop.Name), "Ask for import"
		lines = append(lines,
			txt(fmt.Sprintf("The next full wake of %s asks its conversation to write proposed project memory into the import folder. It does not open transcript files.", l.cfg.Loop.Name)),
			txt("Cost: about one ordinary turn of that conversation. You review every proposal here before any is saved."),
		)
	} else {
		ds, check, err := studioImportPlan(l, req, now)
		if err != nil {
			return studioImportRefused("Nothing was changed: " + err.Error() + ".")
		}
		review.names = studioImportNames(ds)
		switch req.Action {
		case studioImportActionAccept:
			title, confirm = "Accept into project memory?", "Accept"
			lines = append(lines, txt(studioImportClaim(check, req.Name)))
			lines = append(lines, txt(fmt.Sprintf("Writes %s into project memory. The index line is proposed, not written.", req.Name)))
		case studioImportActionReject:
			title, confirm = "Reject this proposal?", "Reject"
			lines = append(lines, txt(fmt.Sprintf("Keeps %s in the import folder as rejected, so a later import does not propose it again unchanged.", req.Name)))
		case studioImportActionAll:
			title, confirm = fmt.Sprintf("Accept %d remaining proposals?", len(ds)), "Accept all"
			for _, d := range ds {
				lines = append(lines, txt(d.Name+": "+studioImportClaim(check, d.Name)))
			}
		}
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

func studioImportClaim(check contextimport.CheckResult, name string) string {
	for _, f := range check.Findings {
		if f.Name == name && f.Record != nil {
			return studioClip(f.Record.Claim, 240)
		}
	}
	return name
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
		return studioImportRefused("That project or loop has no memory to import into. Nothing was changed.")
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
	if err != nil || !slices.Equal(studioImportNames(ds), f.studioMemoryImport.names) {
		return studioImportReviewAgain("The proposals changed since this review. Review again; nothing was changed.")
	}
	out, err := reviewImportRun(l, req.Run, req.Action, req.Name, true, false, now)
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
