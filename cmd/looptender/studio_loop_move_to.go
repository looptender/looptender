package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	studioMoveToAction        = "move_to"
	studioMoveToOptionsAction = "move_to_options"
	studioMoveToPersonOnly    = "Only a person's local Studio session can move a loop to another provider. Nothing was asked."
	studioMoveToListTime      = 10 * time.Second
)

var studioMoveToProviders = []string{"claude-code", "codex"}

var studioMoveToLookPath = exec.LookPath

var studioMoveToBB bbLookup = runBBLookup

type studioMoveToRequest struct {
	Action         string `json:"action"`
	Provider       string `json:"provider,omitempty"`
	Model          string `json:"model,omitempty"`
	Reasoning      string `json:"reasoning,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
}

type studioMoveToChoice struct {
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
}

type studioMoveToModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Default bool     `json:"default,omitempty"`
	Efforts []string `json:"efforts"`
}

type studioMoveToProvider struct {
	ID        string              `json:"id"`
	Available bool                `json:"available"`
	Models    []studioMoveToModel `json:"models"`
}

type studioMoveToOptions struct {
	Current   studioMoveToChoice     `json:"current"`
	Providers []studioMoveToProvider `json:"providers"`
}

type panelStudioLoopMoveToReview struct {
	entry    registry.Entry
	req      studioMoveToRequest
	route    string
	from     string
	replaces string
	add      *fallbackAddReview
}

func decodeStudioMoveTo(raw []byte) (studioMoveToRequest, bool) {
	var req studioMoveToRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return req, false
	}
	switch req.Action {
	case studioMoveToOptionsAction:
		return req, req.Provider == "" && req.Model == "" && req.Reasoning == "" && req.PermissionMode == ""
	case studioMoveToAction:
	default:
		return req, false
	}
	if req.PermissionMode == "" {
		req.PermissionMode = "accept-edits"
	}
	if !slices.Contains(studioMoveToProviders, req.Provider) || req.Model == "" || len(req.Model) > 128 || fallbackAddModelName("model", req.Model) != nil ||
		(req.Reasoning != "" && bbReasoningLevel(req.Reasoning) != nil) || bbPermissionMode(req.PermissionMode) != nil {
		return req, false
	}
	return req, true
}

func studioMoveToBodyAction(raw []byte) string {
	var peek struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(raw, &peek) != nil {
		return ""
	}
	return peek.Action
}

func (c *panelChanges) serveStudioLoopMoveTo(w http.ResponseWriter, r *http.Request, key, step, session string, raw []byte) {
	req, ok := decodeStudioMoveTo(raw)
	if !ok || (req.Action == studioMoveToOptionsAction && step != "prepare") {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		value, want := r.Header.Get(panelFormHeader), c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		if req.Action == studioMoveToOptionsAction {
			reply = c.studioMoveToOptions(session, key)
		} else {
			reply = c.prepareStudioMoveTo(session, key, req)
		}
	} else {
		reply = c.confirmStudioMoveTo(session, key, req, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

type studioMoveToLoop struct {
	entry registry.Entry
	cfg   *config.Config
	st    state.File
	gate  decide.Control
	fb    *config.Fallbacks
}

func (c *panelChanges) studioMoveToLoad(key string) (studioMoveToLoop, string) {
	var l studioMoveToLoop
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return l, "This loop is no longer registered. Nothing was asked."
	}
	l.entry = entry
	cfg, ok := clientConfig(entry)
	if !ok {
		return l, "This loop's configuration cannot be read. Nothing was asked."
	}
	l.cfg = cfg
	if record, changed := configChanged(cfg); changed {
		return l, record.note() + " Nothing was asked."
	}
	if cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil {
		return l, "Moving to another provider in BB needs a loop whose first route is a BB thread. Nothing was asked."
	}
	if cfg.Loop.FollowsStandard() {
		return l, "This loop follows the standard route list. Add the route there, then use Move to…. Nothing was asked."
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return l, "This loop's state cannot be read. Nothing was asked."
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return l, "This loop's controls cannot be read. Nothing was asked."
	}
	l.st, l.gate = st, ctl.Gate()
	l.fb, _ = supervise.EffectiveRoutes(cfg, st)
	if !studioMoveToFromBB(l.fb, st) {
		return l, "The loop is now on " + st.Target() + ", which is not a BB thread, so a new BB thread has nothing to continue. Move it back to a BB thread first. Nothing was asked."
	}
	return l, ""
}

func (l studioMoveToLoop) current() studioMoveToChoice {
	target := l.st.Target()
	if target != state.Primary && l.fb != nil {
		if cand, ok := l.fb.Find(target); ok {
			out := studioMoveToChoice{Provider: cand.Provider}
			if cand.BB != nil {
				out.Model, out.Reasoning = cand.BB.Model, cand.BB.Reasoning
			}
			return out
		}
	}
	return studioMoveToChoice{Provider: l.cfg.Loop.Provider, Model: l.cfg.Loop.BB.Model, Reasoning: l.cfg.Loop.BB.Reasoning}
}

func (c *panelChanges) studioMoveToModels(l studioMoveToLoop, provider string) ([]bbModel, bool) {
	cli, err := bbCLI(l.cfg, studioMoveToLookPath)
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(c.readerContext(), studioMoveToListTime)
	defer cancel()
	models, err := bbModels(ctx, studioMoveToBB, cli, provider)
	return models, err == nil
}

func (c *panelChanges) studioMoveToOptions(session, key string) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioMoveToPersonOnly)
	}
	l, refused := c.studioMoveToLoad(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	out := &studioMoveToOptions{Current: l.current(), Providers: []studioMoveToProvider{}}
	for _, p := range studioMoveToProviders {
		models, ok := c.studioMoveToModels(l, p)
		entry := studioMoveToProvider{ID: p, Available: ok, Models: []studioMoveToModel{}}
		for _, m := range models {
			name := ""
			if m.DisplayName != "" {
				name = bbLabel(m.DisplayName, 64)
			}
			entry.Models = append(entry.Models, studioMoveToModel{ID: m.Model, Name: name, Default: m.Default, Efforts: append([]string{}, m.levels()...)})
		}
		out.Providers = append(out.Providers, entry)
	}
	return panelChangeReply{MoveChoices: out}
}

func (c *panelChanges) studioMoveToCheckModel(l studioMoveToLoop, req studioMoveToRequest) string {
	models, ok := c.studioMoveToModels(l, req.Provider)
	if !ok {
		return "BB's list of " + req.Provider + " models cannot be read now. Nothing was asked."
	}
	for _, m := range models {
		if m.Model != req.Model {
			continue
		}
		levels := m.levels()
		if req.Reasoning == "" && len(levels) > 0 {
			return "Pick an effort for " + req.Model + ". Nothing was asked."
		}
		if req.Reasoning != "" && !slices.Contains(levels, req.Reasoning) {
			return req.Model + " does not offer effort " + req.Reasoning + ". Nothing was asked."
		}
		return ""
	}
	return "BB does not list " + req.Model + " for " + req.Provider + ". Nothing was asked."
}

func studioMoveToExisting(fb *config.Fallbacks, req studioMoveToRequest) string {
	if fb == nil {
		return ""
	}
	for _, cand := range fb.Candidates {
		if cand.Disabled || cand.Adapter != "bb" || cand.BB == nil || !cand.BB.NewThread {
			continue
		}
		if cand.Provider == req.Provider && cand.BB.Model == req.Model && cand.BB.Reasoning == req.Reasoning && cand.BB.NewThreadPermission() == req.PermissionMode {
			return cand.ID
		}
	}
	return ""
}

func (c *panelChanges) studioMoveToPlan(l studioMoveToLoop, req studioMoveToRequest) (string, *fallbackAddReview, *fallbackAddPlan, string) {
	if route := studioMoveToExisting(l.fb, req); route != "" {
		return route, nil, nil, ""
	}
	suffix, err := panelRandom(6)
	if err != nil {
		return "", nil, nil, "A review could not be created. Nothing was asked."
	}
	position := 1
	if l.fb != nil {
		position = len(l.fb.Candidates) + 1
	}
	id := "move-" + req.Provider + "-" + strings.ToLower(suffix)
	o := fallbackAddOptions{cfgPath: l.cfg.Path(), agent: "bb", newThread: true, provider: req.Provider, model: req.Model, reasoning: req.Reasoning,
		permission: req.PermissionMode, id: id, position: position, probeCap: 2, set: map[string]bool{}, nonInteractive: true,
		panelReviewed: true, panelScheduledDisabled: true}
	p, digest, err := planReviewedFallbackAdd(l.cfg, o, studioMoveToLookPath)
	if err != nil {
		return "", nil, nil, "The route to " + req.Provider + " cannot be added: " + strings.TrimSuffix(strings.ReplaceAll(err.Error(), "\n  ", " "), ".") + ". Nothing was asked."
	}
	stateDir, err := canonicalFuturePath(l.cfg.Loop.StateDir)
	if err != nil {
		return "", nil, nil, "This loop's state directory cannot be resolved. Nothing was asked."
	}
	return id, &fallbackAddReview{options: o, configPath: l.cfg.Path(), stateDir: stateDir, name: l.cfg.Loop.Name, expect: digest}, p, ""
}

func (c *panelChanges) prepareStudioMoveTo(session, key string, req studioMoveToRequest) panelChangeReply {
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioMoveToPersonOnly)
	}
	l, refused := c.studioMoveToLoad(key)
	if refused != "" {
		return studioAccountRefused(refused)
	}
	if cur := l.current(); cur.Provider == req.Provider {
		return studioAccountRefused("The loop is already on " + req.Provider + ". Pick another provider, or use Move to… for a route on this one. Nothing was asked.")
	}
	if why := c.studioMoveToCheckModel(l, req); why != "" {
		return studioAccountRefused(why)
	}
	route, add, plan, why := c.studioMoveToPlan(l, req)
	if why != "" {
		return studioAccountRefused(why)
	}
	fb := l.fb
	if plan != nil {
		next := config.Fallbacks{}
		if fb != nil {
			next = *fb
		}
		next.Candidates = append(append([]config.Candidate{}, next.Candidates...), plan.candidate)
		fb = &next
	}
	p := supervise.PreviewPersonMoveWith(l.cfg, fb, l.st, l.gate, route, c.now().UTC())
	if p.Verdict != decide.MoveAllowed {
		return studioAccountRefused(studioMoveRefusalText(p.Verdict, route))
	}
	if !p.NewThread {
		return studioAccountRefused("The route found for " + req.Provider + " does not start a new BB thread. Nothing was asked.")
	}
	replaces, ok := studioMoveAlreadyWaiting(l.cfg.Loop.StateDir)
	if !ok {
		return studioAccountRefused("A move already waiting for this loop cannot be read. Nothing was asked.")
	}
	effort := req.Reasoning
	if effort == "" {
		effort = "the model's default"
	}
	var lines []dockText
	if plan != nil {
		lines = append(lines,
			txt("Adds the route "+route+": a new BB thread on "+req.Provider+", model "+req.Model+", effort "+effort+", permission mode "+req.PermissionMode+", quota group "+plan.candidate.Group+"."),
			txt("Automatic handoff settings are unchanged. If this loop already hands off on its own, it may later hand off to this route too, within its limit on threads it starts by itself."))
	} else {
		lines = append(lines, txt("Uses the route "+route+" this loop already has: a new BB thread on "+req.Provider+", model "+req.Model+", effort "+effort+"."))
	}
	lines = append(lines,
		txt("Moves from "+p.Current+" to "+route+" on the loop's next check, at most once."),
		txt("Starts the new thread in the same BB project and environment as the thread it continues. Its first message is the loop's handoff brief, written by Looptender; nobody types anything."),
		txt(personThreadsLine(l.cfg, p)+" It still waits at least an hour after the last new thread, and an unknown outcome holds the loop for you and is never retried."),
		txt("The thread it leaves is not stopped, archived or messaged. Its lanes move to the new thread, and the new thread owns the loop."),
	)
	if replaces != "" {
		lines = append(lines, txt("Replaces the move to "+replaces+" already waiting."))
	}
	lines = append(lines,
		txt("Dropped if stop, pause or a hold comes first, or if it waits more than 30 minutes."),
		txt("Switch-back rules are unchanged; the loop may return to a more preferred route."),
	)
	value, err := panelRandom(32)
	if err != nil {
		return studioAccountRefused("A review could not be created. Nothing was asked.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	review := &panelStudioLoopMoveToReview{entry: l.entry, req: req, route: route, from: p.Current, replaces: replaces, add: add}
	c.keep(value, panelForm{session: session, key: key, action: studioMoveToAction, expires: expires, studioLoopMoveTo: review})
	return panelChangeReply{Preview: &panelPreview{Action: studioMoveToAction, Key: key, Title: "Move " + l.entry.Loop + " to " + req.Provider + "?", Lines: lines, Confirm: "Move", Form: value, ExpiresAt: expires}}
}

func (c *panelChanges) confirmStudioMoveTo(session, key string, req studioMoveToRequest, value string) panelChangeReply {
	again := panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired, was already used, or belongs to another page. Review again; nothing was asked.", Retry: true}}
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != studioMoveToAction || f.studioLoopMoveTo == nil || f.studioLoopMoveTo.req != req || !c.now().Before(f.expires) {
		return again
	}
	if c.studioAccountWho(session).Caller != "person" {
		return c.studioNonPersonRefused(session, studioMoveToPersonOnly)
	}
	review := f.studioLoopMoveTo
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok || entry.Loop != review.entry.Loop || entry.ConfigPath != review.entry.ConfigPath || entry.StateDir != review.entry.StateDir {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This loop's registration changed since this review. Review again; nothing was asked.", Retry: true}}
	}
	var issued, stateDir, refused string
	var retry bool
	issue := func(extra *config.Candidate) bool {
		var cfg *config.Config
		cfg, refused, retry = c.studioMoveToRecheck(key, review, extra)
		if refused != "" {
			return false
		}
		id, err := panelRandom(16)
		if err == nil {
			err = control.IssueMove(cfg.Loop.StateDir, control.MoveRequest{ID: id, Route: review.route, From: review.from, RequestedAt: c.now().UTC()}, decide.PersonMoveTTL)
		}
		if err != nil {
			refused = "The move could not be recorded. Nothing was asked."
			return false
		}
		issued, stateDir = id, cfg.Loop.StateDir
		return true
	}
	if review.add == nil {
		if !issue(nil) {
			return studioMoveToNotAsked(refused, retry)
		}
	} else {
		_, result := writeReviewedFallbackAdd(*review.add, c.caller, studioMoveToLookPath, func(p *fallbackAddPlan) bool {
			candidate := p.candidate
			return issue(&candidate)
		})
		c.reader.forget()
		if issued == "" && refused != "" {
			return studioMoveToNotAsked(refused, retry)
		}
		if result.Outcome != "changed" && issued != "" {
			if err := control.WithdrawMove(stateDir, issued); err != nil {
				return studioAccountRefused("The route could not be added, and the move recorded with it could not be withdrawn; the next check drops it because its route is missing. Nothing moved.")
			}
		}
		switch result.Outcome {
		case "changed":
		case "partial":
			return studioAccountRefused("A fallback file may remain without the configuration update; no rollback is claimed. Nothing moved. Inspect the loop's routes before reviewing again.")
		case "review_again":
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop's routes changed since this review. Review again; nothing was asked.", Retry: true}}
		default:
			return studioAccountRefused("The route could not be added. Nothing moved.")
		}
	}
	c.reader.forget()
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: entry.Loop + " moves to a new BB thread on " + req.Provider + " on its next check."}}
}

func studioMoveToNotAsked(text string, retry bool) panelChangeReply {
	if retry {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: text, Retry: true}}
	}
	return studioAccountRefused(text)
}

func (c *panelChanges) studioMoveToRecheck(key string, review *panelStudioLoopMoveToReview, extra *config.Candidate) (*config.Config, string, bool) {
	l, refused := c.studioMoveToLoad(key)
	if refused != "" {
		return nil, refused, false
	}
	fb := l.fb
	if extra != nil {
		next := config.Fallbacks{}
		if fb != nil {
			next = *fb
		}
		next.Candidates = append(append([]config.Candidate{}, next.Candidates...), *extra)
		fb = &next
	}
	p := supervise.PreviewPersonMoveWith(l.cfg, fb, l.st, l.gate, review.route, c.now().UTC())
	if p.Verdict != decide.MoveAllowed {
		return nil, studioMoveRefusalText(p.Verdict, review.route), false
	}
	replaces, ok := studioMoveAlreadyWaiting(l.cfg.Loop.StateDir)
	if p.Current != review.from || !p.NewThread || !ok || replaces != review.replaces {
		return nil, "The loop's route or the move already waiting changed since this review. Review again; nothing was asked.", true
	}
	return l.cfg, "", false
}

func studioMoveToFromBB(fb *config.Fallbacks, st state.File) bool {
	target := st.Target()
	if target == state.Primary {
		return true
	}
	if fb == nil {
		return false
	}
	c, ok := fb.Find(target)
	return ok && c.Adapter == "bb" && c.BB != nil
}
