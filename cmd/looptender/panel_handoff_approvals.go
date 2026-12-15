package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	panelHandoffRequestPrefix = "api/v1/handoff-requests/"
	panelHandoffApprove       = "approve"
	panelHandoffReject        = "reject"
)

type dockHandoffRequest struct {
	ID              string    `json:"id"`
	Kind            string    `json:"kind"`
	Predecessor     string    `json:"predecessor"`
	PredecessorSlug string    `json:"predecessorSlug"`
	PredecessorKey  string    `json:"predecessorKey,omitempty"`
	HoldCode        string    `json:"holdCode,omitempty"`
	HoldReason      string    `json:"holdReason,omitempty"`
	TargetLoop      string    `json:"targetLoop,omitempty"`
	TargetProvider  string    `json:"targetProvider,omitempty"`
	TargetThread    string    `json:"targetThread,omitempty"`
	ArchiveNote     string    `json:"archiveNote,omitempty"`
	RequestedBy     string    `json:"requestedBy,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	ExpiresAt       time.Time `json:"expiresAt"`
	Digest          string    `json:"digest"`
	Summary         string    `json:"summary"`
	ActionNote      string    `json:"actionNote"`
}

type panelHandoffReview struct {
	ID             string
	Kind           string
	RequestDigest  string
	ControlDigest  string
	SuccessionHold string
	RouteProfile   string
	RoutesDigest   string
}

func findRegisteredHandoffEntry(entries []registry.Entry, pred handoffPredecessor) (registry.Entry, bool) {
	for _, e := range entries {
		if e.Loop == pred.Loop && samePath(e.ConfigPath, pred.ConfigPath) && samePath(e.StateDir, pred.StateDir) {
			return e, true
		}
	}
	return registry.Entry{}, false
}

func livePredecessorLabel(entry registry.Entry) string {
	if cfg, err := config.Load(entry.ConfigPath); err == nil && cfg.Loop.Name == entry.Loop && samePath(cfg.Loop.StateDir, entry.StateDir) {
		if label, _ := inheritedName(cfg); label != "" {
			return label
		}
	}
	if dn, err := state.LoadDisplayName(entry.StateDir); err == nil && dn != nil && dn.Name != "" {
		return dn.Name
	}
	return entry.Loop
}

func projectDockHandoffRequests(dir string, entries []registry.Entry, identifiers bool, now time.Time) []dockHandoffRequest {
	reqs := loadPendingHandoffRequests(dir, now)
	if len(reqs) == 0 {
		return nil
	}
	out := make([]dockHandoffRequest, 0, len(reqs))
	for _, r := range reqs {
		predLabel := "Unregistered loop"
		predSlug := "unregistered"
		predKey := ""
		if entry, ok := findRegisteredHandoffEntry(entries, r.Predecessor); ok {
			predLabel = livePredecessorLabel(entry)
			predSlug = entry.Loop
			predKey = dockKey(entry.ID)
		}
		item := dockHandoffRequest{
			ID:              r.ID,
			Kind:            r.Kind,
			Predecessor:     predLabel,
			PredecessorSlug: predSlug,
			PredecessorKey:  predKey,
			HoldCode:        r.Predecessor.SuccessionHold,
			HoldReason:      r.Predecessor.HoldReason,
			CreatedAt:       r.CreatedAt,
			ExpiresAt:       r.ExpiresAt,
			Digest:          r.Digest,
		}
		if r.Kind == handoffKindContinue && r.Continue != nil {
			item.TargetLoop = r.Continue.Name
			item.TargetProvider = r.Continue.Provider
			if identifiers {
				item.TargetThread = r.Continue.ThreadID
				item.RequestedBy = r.RequestedBy
			}
			holdDesc := r.Predecessor.HoldReason
			if holdDesc == "" {
				holdDesc = control.SuccessionHoldText(r.Predecessor.SuccessionHold)
			}
			item.Summary = fmt.Sprintf("Continue %s in new loop %s (%s) despite predecessor hold: %s.", predLabel, r.Continue.Name, r.Continue.Provider, holdDesc)
			item.ActionNote = "Approving creates the new loop switched off with your person authority. Nothing starts or resumes automatically."
		} else if r.Kind == handoffKindArchive {
			if identifiers && r.Archive != nil {
				item.ArchiveNote = r.Archive.Note
				item.RequestedBy = r.RequestedBy
			}
			item.Summary = fmt.Sprintf("Archive predecessor loop %s whose owning thread can no longer archive it.", predLabel)
			item.ActionNote = "Approving archives the loop with your person authority (pausing first if supervising). No files are deleted."
		} else if r.Kind == handoffKindLaneCleanup && r.LaneCleanup != nil {
			item.Summary = fmt.Sprintf("Free %s from %s's finished lanes: %d worktrees, %d caches.", diskspace.Size(uint64(r.LaneCleanup.ReclaimableBytes)), predLabel, len(r.LaneCleanup.Worktrees), len(r.LaneCleanup.Caches))
			item.ActionNote = "Approving re-checks each item and frees only those still reclaimable. Thread history, transcripts, notes and memory are not touched."
			if identifiers {
				item.RequestedBy = r.RequestedBy
			}
		}
		out = append(out, item)
	}
	return out
}

func panelReadHandoffAction(body io.Reader) (string, bool) {
	d := json.NewDecoder(body)
	if v, err := d.Token(); err != nil || v != json.Delim('{') {
		return "", false
	}
	seen := map[string]bool{}
	var action string
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || seen[key] {
			return "", false
		}
		seen[key] = true
		val, err := d.Token()
		if err != nil {
			return "", false
		}
		if key != "action" {
			return "", false
		}
		s, ok := val.(string)
		if !ok || (s != panelHandoffApprove && s != panelHandoffReject) {
			return "", false
		}
		action = s
	}
	if v, err := d.Token(); err != nil || v != json.Delim('}') {
		return "", false
	}
	if _, err := d.Token(); err != io.EOF {
		return "", false
	}
	return action, seen["action"]
}

func (c *panelChanges) isPersonCaller() bool {
	return c != nil && c.caller == "" && !c.supervised
}

func (c *panelChanges) handoffRequestsDir() string {
	if c != nil && c.reader != nil {
		return panelClientsDir(c.reader.panelDir)
	}
	return panelClientsDir("")
}

func (c *panelChanges) handoffLookPath() func(string) (string, error) {
	if c != nil && c.lookPath != nil {
		return c.lookPath
	}
	return exec.LookPath
}

func (c *panelChanges) serveHandoffRequests(w http.ResponseWriter, r *http.Request, rest, session string) {
	id, step, ok := strings.Cut(strings.TrimPrefix(rest, panelHandoffRequestPrefix), "/")
	if !ok || !handoffRequestIDPattern.MatchString(id) || (step != "prepare" && step != "confirm") {
		http.NotFound(w, r)
		return
	}
	action, ok := panelReadHandoffAction(http.MaxBytesReader(w, r.Body, panelMaxBody))
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	if action != panelHandoffReject && !c.personOpened(session) {
		http.Error(w, panelPersonOnlyRefusal, http.StatusForbidden)
		return
	}
	value := r.Header.Get(panelFormHeader)
	var reply panelChangeReply
	if step == "prepare" {
		want := c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareHandoffRequest(session, id, action)
	} else {
		reply = c.confirmHandoffRequest(session, id, action, value)
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func sanitizeHandoffPreviewText(raw string, maxRunes int) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\\' || r == '/' {
			return ' '
		}
		return r
	}, raw)
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		runes := []rune(s)
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

func summarizeHandoffTask(raw string) (string, int) {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
	s = strings.Join(strings.Fields(s), " ")
	const maxRunes = 160
	if utf8.RuneCountInString(s) > maxRunes {
		runes := []rune(s)
		s = string(runes[:maxRunes]) + "…"
	}
	return s, len(raw)
}

func (c *panelChanges) prepareHandoffRequest(session, id, action string) panelChangeReply {
	if !c.isPersonCaller() || overrideByPerson() != nil {
		return panelChangeReply{Result: &panelResult{
			Outcome: "refused",
			Text:    "Handoff approvals require a panel started by a person outside BB (no BB thread identity or loop supervisor marker). Nothing was changed.",
		}}
	}
	now := c.now().UTC()
	dir := c.handoffRequestsDir()
	req, st, err := findHandoffRequest(dir, id, now)
	if err != nil {
		return panelChangeReply{Result: &panelResult{
			Outcome: "refused",
			Text:    "This handoff request could not be verified (store unreadable or digest mismatch). Nothing was changed.",
		}}
	}
	if st != handoffStatusPending {
		return panelChangeReply{Result: &panelResult{
			Outcome: "refused",
			Text:    "This handoff request is no longer pending (status: " + st + "). Nothing was changed.",
		}}
	}
	if req.Kind == handoffKindLaneCleanup {
		return c.prepareLaneCleanup(session, id, action, req, now)
	}

	var predCfg, planned *config.Config
	routesDigest := ""
	predLabel := "unregistered loop"
	predSlug := "unregistered"
	if action == panelHandoffApprove {
		var entry registry.Entry
		var refused *panelResult
		predCfg, entry, refused = c.verifyHandoffPredecessor(req, now)
		if refused != nil {
			return panelChangeReply{Result: refused}
		}
		predLabel = livePredecessorLabel(entry)
		predSlug = entry.Loop
		if req.Continue != nil && req.Continue.FollowStandard {
			ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
			defer cancel()
			o := initOptionsFromHandoffContinue(req)
			if _, planned, err = planInit(ctx, &o, c.handoffLookPath()); err != nil {
				return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: panelHandoffPlanInitRefusal(err)}}
			}
			if routesDigest, err = plannedRoutesDigest(planned); err != nil {
				return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The new loop's routes could not be read for this review. Nothing was changed."}}
			}
		}
	} else {
		if regDir, rerr := registryDirectory(c.registry); rerr == nil {
			if regFile, rerr := registry.Load(regDir); rerr == nil {
				if entry, ok := findRegisteredHandoffEntry(regFile.Entries, req.Predecessor); ok {
					predLabel = livePredecessorLabel(entry)
					predSlug = entry.Loop
				}
			}
		}
	}

	expires := now.Add(panelHoldFormTTL)
	p := panelPreview{
		Action:    action,
		Key:       id,
		ExpiresAt: expires,
		Lines:     []dockText{},
		Lost:      "looptender could not confirm whether this handoff request was processed. Refresh the panel before doing anything else.",
		Refused:   "The panel refused this request before doing anything. Nothing was changed.",
	}
	add := func(s string) { p.Lines = append(p.Lines, txt(s)) }
	if action == panelHandoffReject {
		p.Title = "Reject handoff request for " + predLabel + "?"
		p.Confirm = "Reject request"
		add("Rejects this pending " + req.Kind + " request. Nothing is created or changed on " + predLabel + ".")
	} else if req.Kind == handoffKindContinue && req.Continue != nil {
		p.Title = "Approve continuing " + predLabel + " in " + req.Continue.Name + "?"
		p.Confirm = "Approve and create " + req.Continue.Name
		holdText := req.Predecessor.HoldReason
		if holdText == "" {
			holdText = control.SuccessionHoldText(req.Predecessor.SuccessionHold)
		}
		add("Earlier loop: " + predLabel + " (" + predSlug + ") — hold: " + holdText + ".")
		add("New loop: " + req.Continue.Name + " on provider " + req.Continue.Provider + " (starts switched off; nothing starts or resumes automatically).")
		add("Target BB thread: " + req.Continue.ThreadID + ".")
		if req.Continue.DisplayName != "" {
			add("Display name: " + req.Continue.DisplayName + ".")
		}
		if req.Continue.FollowStandard {
			add(handoffRoutesLine(planned))
			add(handoffRouteListLine(planned))
		} else {
			add("Routes: own route configuration (not following standard routes).")
		}
		if req.Continue.TakeoverProvider != "" && req.Continue.TakeoverProvider != "none" {
			modelSuffix := ""
			if req.Continue.TakeoverModel != "" {
				modelSuffix = ", model " + req.Continue.TakeoverModel
			}
			add("Conversation takeover (bb.new_thread opt-in): provider " + req.Continue.TakeoverProvider + modelSuffix + ". Opts in to creating a new BB conversation on handoff (capped per loop, spaced at least one hour apart).")
		} else {
			add("Conversation takeover (bb.new_thread): off (no automatic new BB conversations).")
		}
		if req.Continue.NoIdleSpacing {
			add("Idle wake spacing: off (checks do not back off after unchanged idle wakes).")
		} else {
			add("Idle wake spacing: enabled (default).")
		}
		if req.Continue.WithGoal {
			add("Goal recording: enabled.")
		} else {
			add("Goal recording: none.")
		}
		switch {
		case req.Continue.NoDecisionsRecord:
			add("Decisions record: none (declined; earlier loop's record is not carried over).")
		case req.Continue.DecisionsRecord != "" && req.Continue.CreateDecisionsRecord:
			add("Decisions record: creates a new empty private file (" + sanitizeHandoffPreviewText(filepath.Base(req.Continue.DecisionsRecord), 64) + ", mode 0600).")
		case req.Continue.DecisionsRecord != "":
			add("Decisions record: uses named file (" + sanitizeHandoffPreviewText(filepath.Base(req.Continue.DecisionsRecord), 64) + ").")
		default:
			if predCfg != nil {
				if base, ok := inheritedDecisionsRecordBase(predCfg.Loop.StateDir); ok {
					add("Decisions record: carries over the earlier loop's named record (" + sanitizeHandoffPreviewText(base, 64) + ").")
				} else {
					add("Decisions record: none.")
				}
			} else {
				add("Decisions record: carries over the earlier loop's named record if present.")
			}
		}
		if predCfg != nil {
			if p := reviewLevelCarryFrom(predCfg.Loop.Name, predCfg.Loop.StateDir); p != nil {
				add(p.Text)
			}
		}
		if len(req.Continue.Repositories) > 0 {
			add(fmt.Sprintf("Repositories: primary project plus %d extra repository path(s).", len(req.Continue.Repositories)))
		} else {
			add("Repositories: primary project only (or eligible inherited repositories).")
		}
		if defDir, derr := userdir.Config("loops", req.Continue.Name); req.Continue.Directory != "" && (derr != nil || !samePath(req.Continue.Directory, defDir)) {
			add("Setup directory: non-default custom directory outside standard per-user loops location.")
		} else {
			add("Setup directory: default per-user loops location.")
		}
		taskPreview, taskBytes := summarizeHandoffTask(req.Continue.Task)
		add(fmt.Sprintf("Task (%d bytes): %s", taskBytes, taskPreview))
		add("Approving re-verifies the request digest and the earlier loop's controls under lock, then creates the switched-off successor setup with your person authority.")
		add(successionFreshText)
	} else {
		p.Title = "Approve archiving " + predLabel + "?"
		p.Confirm = "Approve and archive " + predLabel
		add("Loop: " + predLabel + " (" + predSlug + ").")
		if req.Archive != nil && req.Archive.Note != "" {
			add("Archive note: " + req.Archive.Note)
		}
		add("Approving re-verifies the request digest and controls under lock, then archives the loop with your person authority (pausing first if supervising). No files are deleted.")
	}

	value, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "A review could not be prepared. Nothing was changed."}}
	}
	c.keep(value, panelForm{
		session: session,
		key:     id,
		action:  action,
		expires: expires,
		handoff: &panelHandoffReview{
			ID:             id,
			Kind:           req.Kind,
			RequestDigest:  req.Digest,
			ControlDigest:  req.Predecessor.ControlDigest,
			SuccessionHold: req.Predecessor.SuccessionHold,
			RouteProfile:   plannedHandoffProfile(planned),
			RoutesDigest:   routesDigest,
		},
	})
	p.Form = value
	return panelChangeReply{Preview: &p}
}

func (c *panelChanges) loadVerifiedHandoffPredecessor(req handoffRequest) (*config.Config, registry.Entry, *panelResult) {
	regDir, rerr := registryDirectory(c.registry)
	if rerr != nil {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "Could not access the loop registry to verify the earlier loop. Nothing was changed."}
	}
	regFile, rerr := registry.Load(regDir)
	if rerr != nil {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "Could not read the loop registry to verify the earlier loop. Nothing was changed."}
	}
	entry, ok := findRegisteredHandoffEntry(regFile.Entries, req.Predecessor)
	if !ok {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop is not registered with matching configuration and state directory. Nothing was changed."}
	}
	predCfg, err := config.Load(entry.ConfigPath)
	if err != nil || predCfg.Loop.Name != entry.Loop || !samePath(predCfg.Loop.StateDir, entry.StateDir) {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop's configuration or state directory could not be verified. Nothing was changed."}
	}
	return predCfg, entry, nil
}

func (c *panelChanges) verifyHandoffPredecessor(req handoffRequest, now time.Time) (*config.Config, registry.Entry, *panelResult) {
	predCfg, entry, refused := c.loadVerifiedHandoffPredecessor(req)
	if refused != nil {
		return nil, registry.Entry{}, refused
	}
	if req.Kind == handoffKindContinue {
		release, lerr := lockPredecessor(predCfg, false)
		if lerr != nil {
			if errors.Is(lerr, lock.ErrHeld) {
				return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop is busy right now. Nothing was changed. Try again.", Retry: true}
			}
			return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "Could not lock the earlier loop to verify its controls. Nothing was changed."}
		}
		defer release()
		ctl, cerr := control.Load(predCfg.Loop.StateDir)
		if cerr != nil {
			return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop's control record could not be read. Nothing was changed."}
		}
		if controlDigest(ctl) != req.Predecessor.ControlDigest {
			return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop's controls changed after this request was filed. File a new request or review the loop first. Nothing was changed."}
		}
		holdCode := control.SuccessionHold(successionGuardInput(predCfg, now))
		if holdCode != req.Predecessor.SuccessionHold {
			return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The earlier loop's hold state changed after this request was filed. Nothing was changed."}
		}
		return predCfg, entry, nil
	}
	lk, lerr := lock.AcquireNamed(predCfg.Loop.StateDir, lock.Control)
	if lerr != nil {
		if errors.Is(lerr, lock.ErrHeld) {
			return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The loop's control record is busy right now. Nothing was changed. Try again.", Retry: true}
		}
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "Could not lock the loop's control record. Nothing was changed."}
	}
	defer lk.Release()
	ctl, cerr := control.Load(predCfg.Loop.StateDir)
	if cerr != nil {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The loop's control record could not be read. Nothing was changed."}
	}
	if controlDigest(ctl) != req.Predecessor.ControlDigest {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The loop's controls changed after this request was filed. Nothing was changed."}
	}
	if arch, aerr := control.LoadArchive(predCfg.Loop.StateDir); aerr != nil {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "The loop's archive record could not be read. Nothing was changed."}
	} else if arch != nil {
		return nil, registry.Entry{}, &panelResult{Outcome: "refused", Text: "This loop is already archived. Nothing was changed."}
	}
	return predCfg, entry, nil
}

func (c *panelChanges) confirmHandoffRequest(session, id, action, value string) panelChangeReply {
	f, ok := c.take(value)
	now := c.now().UTC()
	switch {
	case !ok, f.session != session, f.key != id, f.action != action, f.handoff == nil:
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review was already used, or is not this page's. Nothing was changed. Review it again.", Retry: true}}
	case !now.Before(f.expires):
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired. Nothing was changed. Review it again.", Retry: true}}
	}
	if !c.isPersonCaller() || overrideByPerson() != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "Handoff approvals require a panel started by a person outside BB. Nothing was changed."}}
	}

	dir := c.handoffRequestsDir()
	if action == panelHandoffReject {
		if err := resolveHandoffRequestWithRetry(dir, id, f.handoff.RequestDigest, handoffStatusRejected, "", "", "", now); err != nil {
			if errors.Is(err, lock.ErrHeld) {
				return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "The handoff request queue is busy right now. Nothing was changed. Try again.", Retry: true}}
			}
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "This request could not be rejected (it may have changed, expired, or the queue is unreadable). Nothing was changed."}}
		}
		c.reader.forget()
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Handoff request rejected. Nothing was created or changed on the loop."}}
	}

	req, st, err := findHandoffRequest(dir, id, now)
	if err != nil || st != handoffStatusPending || req.Digest != f.handoff.RequestDigest {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This handoff request changed or is no longer pending. Nothing was changed.", Retry: true}}
	}

	if req.Kind == handoffKindLaneCleanup {
		res := c.executeLaneCleanup(dir, req, now)
		c.reader.forget()
		return panelChangeReply{Result: &res}
	}

	ctx, cancel := context.WithTimeout(c.ctx, panelChangeTimeout)
	defer cancel()

	if req.Kind == handoffKindContinue {
		res := c.executeHandoffContinue(ctx, dir, req, f.handoff, now)
		c.reader.forget()
		return panelChangeReply{Result: &res}
	}
	res := c.executeHandoffArchive(ctx, dir, req, f.handoff, now)
	c.reader.forget()
	return panelChangeReply{Result: &res}
}

func panelHandoffPlanInitRefusal(err error) string {
	var missing *routeProfileMissingError
	if errors.As(err, &missing) {
		return "Could not prepare the successor setup: the earlier loop keeps to route profile " + missing.profile + ", which is not in the standard route list. Put the profile back in the list, or remove it from the earlier loop, then review again. Nothing was created."
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "setup directory must be new"):
		return "Could not prepare the successor setup: the target setup directory already exists. Nothing was created."
	case strings.Contains(msg, "setup directory must be outside"):
		return "Could not prepare the successor setup: the target setup directory must be outside every project and Git checkout. Nothing was created."
	case strings.Contains(msg, "--routes standard"):
		return "Could not prepare the successor setup: the standard route list is missing or unusable. Nothing was created."
	case strings.Contains(msg, "--new-thread-provider"):
		return "Could not prepare the successor setup: the takeover provider settings are invalid. Nothing was created."
	case strings.Contains(msg, "readable Git worktree"):
		return "Could not prepare the successor setup: a selected repository lacks readable Git worktree metadata or an initial commit. Nothing was created."
	default:
		return "Could not prepare the successor setup (check that the project, repositories, setup directory, and target configuration are valid). Nothing was created."
	}
}

func panelHandoffDecisionsRefusal(err error) string {
	if strings.Contains(err.Error(), "something is already there") {
		return "Could not prepare the decisions record: a file already exists at the target path requested with --create-decisions-record. Nothing was created."
	}
	return "Could not prepare the decisions record (check that the chosen record setting is valid and permitted). Nothing was created."
}

func (c *panelChanges) executeHandoffContinue(ctx context.Context, dir string, req handoffRequest, review *panelHandoffReview, now time.Time) panelResult {
	predCfg, _, refused := c.loadVerifiedHandoffPredecessor(req)
	if refused != nil {
		return *refused
	}
	o := initOptionsFromHandoffContinue(req)
	silent := env{ctx: ctx, stdout: io.Discard, stderr: io.Discard}
	files, cfg, err := planInit(ctx, &o, c.handoffLookPath())
	if handoffProfileChanged(review.RouteProfile, cfg, err) {
		return panelResult{Outcome: "review_again", Text: "The earlier loop's route profile changed after you reviewed this request. Nothing was created. Review it again.", Retry: true}
	}
	if err != nil {
		return panelResult{Outcome: "refused", Text: panelHandoffPlanInitRefusal(err)}
	}
	if req.Continue.FollowStandard {
		if digest, err := plannedRoutesDigest(cfg); err != nil || digest != review.RoutesDigest {
			return panelResult{Outcome: "review_again", Text: "The routes the new loop would get changed after you reviewed this request. Nothing was created. Review it again.", Retry: true}
		}
	}
	if err := planInitDecisions(silent, &o, cfg); err != nil {
		return panelResult{Outcome: "refused", Text: panelHandoffDecisionsRefusal(err)}
	}
	if conflict := secondLoopConflict(cfg, findOtherLoops(cfg)); conflict != nil {
		return panelResult{Outcome: "refused", Text: fmt.Sprintf("Loop %s is already registered for this session. Inspect or disable it before continuing. Nothing was created.", conflict.Loop)}
	}

	release, lerr := lockPredecessor(predCfg, false)
	if lerr != nil {
		if errors.Is(lerr, lock.ErrHeld) {
			return panelResult{Outcome: "refused", Text: "The earlier loop is busy right now. Nothing was created. Try again.", Retry: true}
		}
		return panelResult{Outcome: "refused", Text: "Could not lock the earlier loop. Nothing was created."}
	}
	defer release()

	ctl, cerr := control.Load(predCfg.Loop.StateDir)
	if cerr != nil {
		return panelResult{Outcome: "refused", Text: "The earlier loop's controls could not be read. Nothing was created."}
	}
	if controlDigest(ctl) != review.ControlDigest {
		return panelResult{Outcome: "refused", Text: "The earlier loop's controls changed after you reviewed this request. Nothing was created."}
	}
	if holdCode := control.SuccessionHold(successionGuardInput(predCfg, now)); holdCode != review.SuccessionHold {
		return panelResult{Outcome: "refused", Text: "The earlier loop's hold changed after you reviewed this request. Nothing was created."}
	}
	if arch, aerr := control.LoadArchive(predCfg.Loop.StateDir); aerr != nil {
		return panelResult{Outcome: "refused", Text: "The earlier loop's archive record could not be read. Nothing was created."}
	} else if arch != nil && arch.ContinuedIn != nil && !samePath(arch.ContinuedIn.StateDir, cfg.Loop.StateDir) {
		return panelResult{Outcome: "refused", Text: "The earlier loop is already continued in another loop. Nothing was created."}
	}
	for _, dir := range lineageDirs(predCfg.Loop.StateDir) {
		if samePath(dir, cfg.Loop.StateDir) {
			return panelResult{Outcome: "refused", Text: "The successor setup would form a cycle in the earlier loop's line of work. Nothing was created."}
		}
	}
	if overrideByPerson() != nil {
		return panelResult{Outcome: "refused", Text: "Handoff approvals require a panel started by a person outside BB. Nothing was created."}
	}

	o.predecessorLocked = true
	if _, err := writeSelectedInit(o, files, setupGoalSpec(o)); err != nil {
		return panelResult{Outcome: "refused", Text: "Could not write the successor setup files (the setup directory may already exist or not be writable). Nothing was created."}
	}
	cfgPath := filepath.Join(o.directory, config.FileName)
	var warnings []string
	if o.displayName != "" {
		if derr := state.SaveDisplayName(cfg.Loop.StateDir, o.displayName, state.DisplayNameSet, now); derr != nil {
			warnings = append(warnings, "display name was not saved")
		}
	}
	if _, serr := declareSuccession(predCfg, cfg, "declared", now, successionOpts{accept: true, locked: true}); serr != nil {
		warnings = append(warnings, "succession could not be recorded")
	}
	if derr := recordInitDecisions(o, cfg.Loop.StateDir); derr != nil {
		warnings = append(warnings, "decisions record could not be created or named")
	}
	if predCfg != nil {
		if rerr := recordReviewLevelCarry(reviewLevelCarryFrom(predCfg.Loop.Name, predCfg.Loop.StateDir), cfg.Loop.StateDir); rerr != nil {
			warnings = append(warnings, "review level could not be carried over")
		}
	}

	createdRegID := ""
	if regDir, rerr := registryDirectory(c.registry); rerr != nil {
		warnings = append(warnings, "loop registry unavailable")
	} else if entry, aerr := registry.Add(regDir, o.name, cfgPath, cfg.Loop.StateDir); aerr != nil {
		warnings = append(warnings, "new loop could not be registered")
	} else {
		createdRegID = entry.ID
	}
	if rerr := resolveHandoffRequestWithRetry(dir, req.ID, review.RequestDigest, handoffStatusApproved, o.name, cfgPath, createdRegID, now); rerr != nil {
		warnings = append(warnings, "approval request record could not be updated")
	}
	if len(warnings) > 0 {
		return panelResult{
			Outcome: "uncertain",
			Text:    fmt.Sprintf("Created switched-off successor loop %s, with warnings: %s. Inspect the loop before starting.", o.name, strings.Join(warnings, "; ")),
		}
	}
	return panelResult{
		Outcome: "done",
		Text:    fmt.Sprintf("Approved: created switched-off successor loop %s continuing %s. Nothing was started or resumed.", o.name, req.Predecessor.Loop),
	}
}

func (c *panelChanges) executeHandoffArchive(ctx context.Context, dir string, req handoffRequest, review *panelHandoffReview, now time.Time) panelResult {
	predCfg, _, refused := c.loadVerifiedHandoffPredecessor(req)
	if refused != nil {
		return *refused
	}
	if overrideByPerson() != nil {
		return panelResult{Outcome: "refused", Text: "Handoff approvals require a panel started by a person outside BB. Nothing was changed."}
	}
	expect := review.ControlDigest
	reject := errors.New("handoff archive rejected")
	var rejectReason string
	fail := func(msg string) error {
		rejectReason = msg
		return reject
	}
	checkLocked := func(f control.File) error {
		if ctx.Err() != nil {
			return fail("The request timed out before archiving. Check the loop's state.")
		}
		if !expectDigestMatches(controlDigest(f), expect) {
			return fail("The loop's controls changed after you reviewed this request. Nothing was changed.")
		}
		if err := control.CheckOwner(f, "", false); err != nil {
			return fail("The panel's caller cannot archive this loop. Nothing was changed.")
		}
		return nil
	}

	var initial control.File
	if readTransferRecord(predCfg.Loop.StateDir, control.FileName, &initial) != nil {
		return panelResult{Outcome: "refused", Text: "The loop's control record could not be read. Nothing was changed."}
	}
	if arch, aerr := control.LoadArchive(predCfg.Loop.StateDir); aerr != nil {
		return panelResult{Outcome: "refused", Text: "The loop's archive record could not be read. Nothing was changed."}
	} else if arch != nil {
		return panelResult{Outcome: "refused", Text: "This loop is already archived. Nothing was changed."}
	}
	didPauseWrite := false
	if initial.Supervising() {
		f, uerr := updateControlFrom(predCfg.Loop.StateDir, "pause", panelChangeOrigin, func(f *control.File) error {
			if err := checkLocked(*f); err != nil {
				return err
			}
			f.Paused = true
			didPauseWrite = true
			return nil
		})
		if uerr != nil && (errors.Is(uerr, reject) || errors.Is(uerr, lock.ErrHeld)) {
			didPauseWrite = false
		}
		if uerr != nil && !errors.Is(uerr, errControlHistory) {
			if errors.Is(uerr, reject) {
				return panelResult{Outcome: "refused", Text: rejectReason}
			}
			if errors.Is(uerr, lock.ErrHeld) {
				return panelResult{Outcome: "refused", Text: "The loop's control record is busy right now. Try again.", Retry: true}
			}
			if didPauseWrite {
				return panelResult{Outcome: "uncertain", Text: "The loop was paused, but updating history failed before archiving. Check its state."}
			}
			return panelResult{Outcome: "refused", Text: "Could not pause the loop before archiving. Check its state."}
		}
		expect = controlDigest(f)
	}
	note := ""
	if req.Archive != nil {
		note = req.Archive.Note
	}
	_, f, aerr := control.ArchiveLoop(predCfg.Loop.StateDir, note, now, checkLocked)
	if aerr != nil {
		if didPauseWrite {
			return panelResult{
				Outcome: "uncertain",
				Text:    "The loop was paused, but archiving could not complete after controls or lock state changed. Check its state before retrying.",
				Retry:   errors.Is(aerr, lock.ErrHeld),
			}
		}
		if errors.Is(aerr, reject) {
			return panelResult{Outcome: "refused", Text: rejectReason}
		}
		if errors.Is(aerr, lock.ErrHeld) {
			return panelResult{Outcome: "refused", Text: "The loop's control record is busy right now. Try again.", Retry: true}
		}
		if errors.Is(aerr, control.ErrArchiveSupervising) {
			return panelResult{Outcome: "refused", Text: "The loop resumed before archiving could complete. Nothing was archived."}
		}
		return panelResult{Outcome: "refused", Text: "Could not archive the loop. Check its state before retrying."}
	}
	var warnings []string
	if state.Append(predCfg.Loop.StateDir, state.Event{Loop: predCfg.Loop.Name, Event: "control", Action: "archive", Reason: f.Summary()}) != nil {
		warnings = append(warnings, "run history event could not be recorded")
	}
	if closeArchivedReplies(predCfg.Loop.StateDir, now) != nil {
		warnings = append(warnings, "waiting replies could not be marked not sent")
	}
	if releaseArchivedClaims(predCfg.Loop.StateDir, now) != nil {
		warnings = append(warnings, "a person's claim on the session could not be released")
	}
	if rerr := resolveHandoffRequestWithRetry(dir, req.ID, review.RequestDigest, handoffStatusApproved, "", "", "", now); rerr != nil {
		warnings = append(warnings, "approval request record could not be updated")
	}
	if len(warnings) > 0 {
		return panelResult{
			Outcome: "uncertain",
			Text:    fmt.Sprintf("Archived loop %s, with warnings: %s. No files were deleted.", req.Predecessor.Loop, strings.Join(warnings, "; ")),
		}
	}
	return panelResult{
		Outcome: "done",
		Text:    fmt.Sprintf("Approved: archived loop %s. No files were deleted.", req.Predecessor.Loop),
	}
}

func handoffRoutesLine(planned *config.Config) string {
	if profile := plannedHandoffProfile(planned); profile != "" {
		return "Routes: follows route profile " + profile + " of the standard route list, as the earlier loop does; its routes can change later in routes.yaml."
	}
	return "Routes: follows the standard route list; its routes can change later in routes.yaml."
}

func handoffRouteListLine(planned *config.Config) string {
	var routes []string
	for _, r := range plannedRoutes(planned) {
		detail := r.Provider
		for _, part := range []string{r.Model(), r.Effort()} {
			if part != "" {
				detail += ", " + part
			}
		}
		routes = append(routes, fmt.Sprintf("%d. %s (%s)", len(routes)+1, r.ID, detail))
	}
	if len(routes) == 0 {
		return "Routes after its first: none apply to the new loop now."
	}
	return "Routes after its first, in order: " + strings.Join(routes, "; ") + "."
}

func plannedHandoffProfile(planned *config.Config) string {
	if planned == nil {
		return ""
	}
	return planned.Loop.RouteProfile
}

func plannedRoutes(planned *config.Config) []config.Candidate {
	if planned == nil || !planned.Loop.FollowsStandard() || planned.FallbackSet == nil {
		return nil
	}
	return planned.FallbackSet.Candidates
}

func plannedRoutesDigest(planned *config.Config) (string, error) {
	raw, err := json.Marshal(plannedRoutes(planned))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

func handoffProfileChanged(reviewed string, planned *config.Config, err error) bool {
	var missing *routeProfileMissingError
	if errors.As(err, &missing) {
		return missing.profile != reviewed
	}
	return err == nil && plannedHandoffProfile(planned) != reviewed
}
