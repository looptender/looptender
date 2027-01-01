package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/codexreach"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/workcheckpoint"
	"github.com/looptender/looptender/internal/workdiff"
	"github.com/looptender/looptender/internal/worklog"
)

const (
	studioWorkCheckpointAction  = "checkpoint"
	studioWorkCheckpointMaxBody = 8 << 10
)

var (
	errStudioCheckpointRouteRequired = errors.New("A destination route is required.")
	errStudioCheckpointBadRoute      = errors.New("Destination route is not an enabled route on this loop or in the standard route list.")
	errStudioCheckpointHeld          = errors.New("The parent loop is held or archived.")
)

type studioLaneCheckpointMeta struct {
	AtTurnBoundary    bool       `json:"atTurnBoundary"`
	BoundaryReason    string     `json:"boundaryReason,omitempty"`
	SuggestCheckpoint bool       `json:"suggestCheckpoint,omitempty"`
	SuggestReason     string     `json:"suggestReason,omitempty"`
	ReserveStatus     string     `json:"reserveStatus,omitempty"`
	ReservePercent    int        `json:"reservePercent,omitempty"`
	LastCheckpointID  string     `json:"lastCheckpointId,omitempty"`
	LastCheckpointAt  *time.Time `json:"lastCheckpointAt,omitempty"`
}

type studioWorkCheckpointPrepareRequest struct {
	Route           string `json:"route"`
	Note            string `json:"note,omitempty"`
	SpawnSuccessor  bool   `json:"spawnSuccessor,omitempty"`
	SuccessorID     string `json:"successorId,omitempty"`
	SuccessorBranch string `json:"successorBranch,omitempty"`
}

type studioWorkCheckpointConfirmRequest struct {
	Form                 string          `json:"form"`
	ConfirmStrongerRoute bool            `json:"confirmStrongerRoute,omitempty"`
	Challenge            string          `json:"challenge,omitempty"`
	Credential           json.RawMessage `json:"credential,omitempty"`
}

type studioWorkCheckpointPreview struct {
	Action               string                `json:"action"`
	Loop                 string                `json:"loop"`
	Lane                 string                `json:"lane"`
	Elevated             bool                  `json:"elevated"`
	Summary              string                `json:"summary"`
	Digest               string                `json:"digest"`
	Form                 string                `json:"form"`
	ExpiresAt            time.Time             `json:"expiresAt"`
	SpawnSuccessor       bool                  `json:"spawnSuccessor,omitempty"`
	SuccessorID          string                `json:"successorId,omitempty"`
	SuccessorBranch      string                `json:"successorBranch,omitempty"`
	StrongerRoute        bool                  `json:"strongerRoute,omitempty"`
	StrongerRouteWarning string                `json:"strongerRouteWarning,omitempty"`
	Packet               workcheckpoint.Packet `json:"packet"`
}

type studioWorkCheckpointResult struct {
	Outcome       string          `json:"outcome"`
	Text          string          `json:"text"`
	Retry         bool            `json:"retry,omitempty"`
	CheckpointID  string          `json:"checkpointId,omitempty"`
	Digest        string          `json:"digest,omitempty"`
	Seq           int64           `json:"seq,omitempty"`
	Status        string          `json:"status,omitempty"`
	SuccessorLane *studioWorkLane `json:"successorLane,omitempty"`
}

type studioWorkCheckpointReply struct {
	SchemaVersion int                          `json:"schemaVersion"`
	Preview       *studioWorkCheckpointPreview `json:"preview,omitempty"`
	Result        *studioWorkCheckpointResult  `json:"result,omitempty"`
	Form          string                       `json:"form,omitempty"`
	Passkey       bool                         `json:"passkey,omitempty"`
	Challenge     string                       `json:"challenge,omitempty"`
	Options       any                          `json:"options,omitempty"`
}

type studioWorkCheckpointPrepared struct {
	stateDir        string
	lane            nativelane.Lane
	packet          workcheckpoint.Packet
	routeSource     string
	routeDigest     string
	controlDigest   string
	spawnSuccessor  bool
	successorID     string
	successorBranch string
	successorAgent  config.Agent
	maxActive       int
	maxPerDay       int
	strongerRoute   bool
	strongerWarning string
	summary         string
	digest          string
	expires         time.Time
}

type studioWorkCheckpointForm struct {
	session         string
	loop            string
	lane            string
	packet          workcheckpoint.Packet
	routeSource     string
	routeDigest     string
	controlDigest   string
	spawnSuccessor  bool
	successorID     string
	successorBranch string
	successorAgent  config.Agent
	maxActive       int
	maxPerDay       int
	strongerRoute   bool
	digest          string
	challenge       string
	expires         time.Time
}

type studioWorkCheckpointFormStore struct {
	mu    sync.Mutex
	forms map[string]studioWorkCheckpointForm
}

func (f *studioWorkCheckpointFormStore) keep(value string, item studioWorkCheckpointForm, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forms == nil {
		f.forms = map[string]studioWorkCheckpointForm{}
	}
	for k, existing := range f.forms {
		if !now.Before(existing.expires) {
			delete(f.forms, k)
		}
	}
	if len(f.forms) >= studioWorkMaxForms {
		for k := range f.forms {
			delete(f.forms, k)
			break
		}
	}
	f.forms[value] = item
}

func (f *studioWorkCheckpointFormStore) take(value string) (studioWorkCheckpointForm, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, item := range f.forms {
		if len(k) == len(value) && subtle.ConstantTimeCompare([]byte(k), []byte(value)) == 1 {
			delete(f.forms, k)
			return item, true
		}
	}
	return studioWorkCheckpointForm{}, false
}

func studioCheckpointSuggestion(reservePercent int, reserveStatus, errorClass string) (bool, string) {
	if reservePercent <= 0 || reserveStatus != "at_reserve" || workcheckpoint.IsDeclinedErrorClass(errorClass) {
		return false, ""
	}
	return true, fmt.Sprintf("Account usage has reached its %d%% personal reserve. You may checkpoint at a turn boundary to continue on another route.", reservePercent)
}

func studioCheckpointCortexPointer(stateDir string) workcheckpoint.CortexPointer {
	project, ok := studioLoopMemoryProjectName(stateDir)
	if !ok {
		return workcheckpoint.CortexPointer{Configured: false}
	}
	return workcheckpoint.CortexPointer{
		Configured: true,
		Project:    project,
		IndexFile:  "MEMORY.md",
		RecallHint: "Run `looptender cortex recall` before searching conversation history.",
	}
}

func studioCheckpointRouteDigest(source, routeID, provider, model, effort, accountDir string) string {
	b, _ := json.Marshal(struct {
		Source     string `json:"source"`
		Route      string `json:"route"`
		Provider   string `json:"provider"`
		Model      string `json:"model"`
		Effort     string `json:"effort"`
		AccountDir string `json:"accountDir"`
	}{source, routeID, provider, model, effort, accountDir})
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func studioResolveCheckpointRoute(cfg *config.Config, accountsDir, requested, repo string) (summary workcheckpoint.RouteSummary, routeSource, accountDir, digest string, agent *config.Agent, err error) {
	req := strings.TrimSpace(requested)
	if req == "" {
		return workcheckpoint.RouteSummary{}, "", "", "", nil, errStudioCheckpointRouteRequired
	}
	if a, ok := nativelane.RouteResolver(cfg)(req); ok {
		spec := studioWorkAgentSpec(a)
		provider := studioCanonicalProvider(spec.Provider)
		if provider == "" {
			provider = studioCanonicalProvider(a.Adapter)
		}
		if a.Claude != nil {
			accountDir = a.Claude.Env["CLAUDE_CONFIG_DIR"]
		} else if a.Codex != nil {
			accountDir = a.Codex.Env["CODEX_HOME"]
		}
		sum := workcheckpoint.RouteSummary{
			Route:        req,
			Source:       "loop",
			Provider:     provider,
			ProviderName: studioProviderName(provider),
			Model:        spec.Model,
			Effort:       spec.Effort,
		}
		cp := a
		return sum, "loop", accountDir, studioCheckpointRouteDigest("loop", req, provider, spec.Model, spec.Effort, accountDir), &cp, nil
	}
	std, serr := studioWorkLoadStandardRoutes(accountsDir)
	if serr != nil {
		return workcheckpoint.RouteSummary{}, "", "", "", nil, errStudioCheckpointBadRoute
	}
	return studioResolveStandardCheckpointRoute(cfg, std, req, repo)
}

func studioResolveStandardCheckpointRoute(cfg *config.Config, std *config.Routes, req, repo string) (summary workcheckpoint.RouteSummary, routeSource, accountDir, digest string, agent *config.Agent, err error) {
	if std != nil {
		if rt, ok := std.Find(req); ok && !rt.Disabled {
			provider := studioCanonicalProvider(rt.Provider)
			sum := workcheckpoint.RouteSummary{
				Route:        rt.ID,
				Source:       "standard",
				Provider:     provider,
				ProviderName: studioProviderName(provider),
				Model:        rt.Model,
				Effort:       rt.Effort,
			}
			var resolved *config.Agent
			if repo != "" {
				if a, aerr := studioWorkAgentFromStandardRoute(cfg, rt, repo); aerr == nil {
					resolved = &a
				}
			}
			return sum, "standard", rt.AccountDir, studioCheckpointRouteDigest("standard", rt.ID, provider, rt.Model, rt.Effort, rt.AccountDir), resolved, nil
		}
	}
	return workcheckpoint.RouteSummary{}, "", "", "", nil, errStudioCheckpointBadRoute
}

func studioLaneRouteRefusal(agent *config.Agent, route string) error {
	if agent == nil {
		return fmt.Errorf("route %q cannot spawn a headless successor lane in this build", route)
	}
	if agent.BillingBasis() == billing.Metered {
		return nativelane.ErrMetered
	}
	_, err := nativelane.LaneAgent(*agent, "", "handoff.json", "check")
	return err
}

func studioRouteLimitRefusal(stateDir, route string, now time.Time) error {
	until, err := nativelane.SpentUntil(stateDir, route, now)
	if err != nil {
		return studioPlainRefusal("The loop's " + state.UsageLimitFileName + " could not be read, so whether this route is at a usage limit is unknown. Move " + snapshot.FileWords("the file", state.UsageLimitFileName) + " out of the loop's state directory, then review again. Nothing was started.")
	}
	if until.After(now) {
		return studioPlainRefusal(fmt.Sprintf("Route %s is at a usage limit until %s. Choose another route, or review again after the reset. Nothing was started.", route, until.UTC().Format(time.RFC3339)))
	}
	return nil
}

func studioLaneSettingsRefusal(cfg *config.Config, lanes nativelane.File, agent config.Agent, route string) error {
	if err := studioLaneRouteRefusal(&agent, route); err != nil {
		return err
	}
	return lanes.CheckLaneRoute(cfg.Loop.StateDir, agent)
}

func studioLoopRouteStartsLane(cfg *config.Config, accountsDir, route string) *bool {
	_, source, _, _, agent, err := studioResolveCheckpointRoute(cfg, accountsDir, route, cfg.Loop.StateDir)
	if err == nil && source != "loop" {
		return nil
	}
	starts := err == nil && studioLaneRouteRefusal(agent, route) == nil
	if !starts {
		return &starts
	}
	lanes, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil {
		return nil
	}
	starts = !lanes.Enabled || lanes.CheckLaneRoute(cfg.Loop.StateDir, *agent) == nil
	return &starts
}

func studioStandardRouteStartsLane(std *config.Routes, route string) *bool {
	_, _, _, _, agent, err := studioResolveStandardCheckpointRoute(nil, std, route, "check")
	starts := err == nil && studioLaneRouteRefusal(agent, route) == nil
	return &starts
}

func studioLoadAllWorklogEvents(stateDir, id string, now func() time.Time) ([]worklog.Event, []worklog.PendingItem, error) {
	if studioLaneTranscriptError(stateDir, id) == errStudioWorkEvents {
		return nil, nil, errStudioWorkEvents
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, id), now)
	var all []worklog.Event
	var pending []worklog.PendingItem
	var after int64
	for {
		page, err := store.Read(after, worklog.MaxPageLimit)
		if err != nil {
			return nil, nil, err
		}
		pending = page.Pending
		all = append(all, page.Events...)
		if !page.HasMore || len(page.Events) == 0 {
			break
		}
		after = page.Events[len(page.Events)-1].Seq
	}
	return all, pending, nil
}

func studioCheckpointSuccessorDefaults(lane nativelane.Lane, packetID, reqID, reqBranch string) (string, string, error) {
	short := strings.TrimPrefix(packetID, "chk-")
	if len(short) > 6 {
		short = short[:6]
	}
	id := strings.TrimSpace(reqID)
	if id == "" {
		base := lane.ID
		maxBase := 40 - len("-c-") - len(short)
		if len(base) > maxBase {
			base = strings.TrimRight(base[:maxBase], "-")
		}
		if base == "" {
			base = "lane"
		}
		id = base + "-c-" + short
	}
	if !nativelane.ValidID(id) {
		return "", "", errors.New("Successor lane ID must be 1-40 lowercase letters, digits or dashes.")
	}
	branch := strings.TrimSpace(reqBranch)
	if branch == "" {
		branch = "lt/" + id
	}
	if !studioLaneBranchOK(branch) {
		return "", "", errors.New("Successor branch name is invalid.")
	}
	return id, branch, nil
}

func (s *studioAPI) workLane(ctx context.Context, loopKey, laneID string, identifiers bool) (json.RawMessage, error) {
	cfg, l, err := s.work.findWithConfig(loopKey, laneID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(studioLaneDoc{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        s.work.now().UTC(),
		Loop:          loopKey,
		Lane:          studioLaneDetail(l, identifiers),
		Brief:         studioLaneFileOf(cfg.Loop.StateDir, l.ID, nativelane.PromptName, nativelane.MaxPrompt, true),
		Report:        studioLaneFileOf(cfg.Loop.StateDir, l.ID, nativelane.ReportName, studioReportMax, false),
		Transcript:    studioLaneTranscriptOf(cfg.Loop.StateDir, l.ID),
		Checkpoint:    s.laneCheckpointMeta(ctx, cfg, loopKey, l),
	})
}

func (s *studioAPI) laneCheckpointMeta(ctx context.Context, cfg *config.Config, loopKey string, l nativelane.Lane) *studioLaneCheckpointMeta {
	events, pending, err := studioLoadAllWorklogEvents(cfg.Loop.StateDir, l.ID, s.work.now)
	meta := &studioLaneCheckpointMeta{}
	if err == nil {
		tb := workcheckpoint.CheckTurnBoundary(l.State, events, pending)
		meta.AtTurnBoundary = tb.Clean && !workcheckpoint.IsDeclinedErrorClass(l.ErrorClass)
		if workcheckpoint.IsDeclinedErrorClass(l.ErrorClass) {
			meta.BoundaryReason = "declined_lane"
		} else if !tb.Clean {
			meta.BoundaryReason = tb.Reason
		}
	} else {
		meta.BoundaryReason = "event_log_unreadable"
	}

	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(cfg.Loop.StateDir, l.ID), s.work.now)
	if latest, ok, cerr := chkStore.Latest(); cerr == nil && ok {
		meta.LastCheckpointID = latest.ID
		at := latest.At.UTC()
		meta.LastCheckpointAt = &at
	}

	if s.reader != nil {
		report := s.reader.read(ctx, true)
		snap := buildStudioSnapshot(report, "")
		var loopAccount string
		for _, lp := range snap.Loops {
			if lp.Key == loopKey {
				loopAccount = lp.Account
				break
			}
		}
		provider, _, _, accountDir := studioLaneRouteInfo(cfg, l, s.reader.accountsDir)
		handle := studioMatchAccountHandleByDir(s.reader.accountsDir, accountDir)
		if acc, ok := studioMatchLaneAccount(snap.Accounts, provider, l.Route, handle, loopAccount); ok {
			status := studioReserveStatus(acc.ReservePercent, acc.State, acc.Windows)
			meta.ReservePercent = acc.ReservePercent
			meta.ReserveStatus = status
			meta.SuggestCheckpoint, meta.SuggestReason = studioCheckpointSuggestion(acc.ReservePercent, status, l.ErrorClass)
		}
	}
	return meta
}

func (s *studioAPI) prepareWorkCheckpoint(ctx context.Context, loopKey, laneID string, req studioWorkCheckpointPrepareRequest) (studioWorkCheckpointPrepared, int, error) {
	cfg, l, err := s.work.findWithConfig(loopKey, laneID)
	if err != nil {
		return studioWorkCheckpointPrepared{}, studioLaneErrorStatus(err, http.StatusNotFound), err
	}
	now := s.work.now().UTC()
	if workcheckpoint.IsDeclinedErrorClass(l.ErrorClass) {
		return studioWorkCheckpointPrepared{}, http.StatusConflict, errors.New("This lane ended with a provider refusal or account restriction and cannot be handed off to another route.")
	}
	accountsDir := ""
	var accts studioAccounts
	var loopAccount string
	if s.reader != nil {
		accountsDir = s.reader.accountsDir
		report := s.reader.read(ctx, true)
		snap := buildStudioSnapshot(report, "")
		accts = snap.Accounts
		for _, lp := range snap.Loops {
			if lp.Key == loopKey {
				loopAccount = lp.Account
				break
			}
		}
	}
	destSummary, routeSource, destAcctDir, routeDigest, destAgent, err := studioResolveCheckpointRoute(cfg, accountsDir, req.Route, l.Repo)
	if err != nil {
		return studioWorkCheckpointPrepared{}, http.StatusBadRequest, err
	}
	if handle := studioMatchAccountHandleByDir(accountsDir, destAcctDir); handle != "" || len(accts.Items) > 0 {
		if acc, ok := studioMatchLaneAccount(accts, destSummary.Provider, destSummary.Route, handle, ""); ok {
			destSummary.AccountID = acc.ID
			destSummary.AccountLabel = acc.Label
		}
	}

	srcProvider, srcModel, srcEffort, srcAcctDir := studioLaneRouteInfo(cfg, l, accountsDir)
	srcSummary := workcheckpoint.RouteSummary{
		Route:        l.Route,
		Provider:     srcProvider,
		ProviderName: studioProviderName(srcProvider),
		Model:        srcModel,
		Effort:       srcEffort,
	}
	if handle := studioMatchAccountHandleByDir(accountsDir, srcAcctDir); handle != "" || len(accts.Items) > 0 {
		if acc, ok := studioMatchLaneAccount(accts, srcProvider, l.Route, handle, loopAccount); ok {
			srcSummary.AccountID = acc.ID
			srcSummary.AccountLabel = acc.Label
		}
	}

	events, pending, err := studioLoadAllWorklogEvents(cfg.Loop.StateDir, l.ID, s.work.now)
	if err != nil {
		return studioWorkCheckpointPrepared{}, studioLaneErrorStatus(errStudioWorkEvents, http.StatusInternalServerError), errStudioWorkEvents
	}
	if tb := workcheckpoint.CheckTurnBoundary(l.State, events, pending); !tb.Clean {
		return studioWorkCheckpointPrepared{}, http.StatusConflict, fmt.Errorf("%w: %s", workcheckpoint.ErrMidTurn, tb.Message)
	}

	opts := s.work.diffOpts
	opts.AllowedRoot = nativelane.LaneDir(cfg.Loop.StateDir, l.ID)
	opts.BaseRef = l.Base
	var diffRes *workdiff.Result
	diffErr := ""
	if dr, derr := workdiff.Read(ctx, l.Worktree, opts); derr == nil {
		diffRes = &dr
	} else {
		diffErr = "worktree unavailable"
	}

	pkt, err := workcheckpoint.Build(workcheckpoint.BuildInput{
		Now:         now,
		Loop:        loopKey,
		Lane:        l.ID,
		LaneState:   l.State,
		ErrorClass:  l.ErrorClass,
		Source:      srcSummary,
		Destination: destSummary,
		Note:        req.Note,
		Events:      events,
		Pending:     pending,
		Diff:        diffRes,
		DiffError:   diffErr,
		Branch:      l.Branch,
		Base:        l.Base,
		Cortex:      studioCheckpointCortexPointer(cfg.Loop.StateDir),
	})
	if err != nil {
		if errors.Is(err, workcheckpoint.ErrMidTurn) || errors.Is(err, workcheckpoint.ErrDeclinedLane) {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, err
		}
		return studioWorkCheckpointPrepared{}, http.StatusBadRequest, err
	}

	out := studioWorkCheckpointPrepared{
		stateDir:       cfg.Loop.StateDir,
		lane:           l,
		packet:         pkt,
		routeSource:    routeSource,
		routeDigest:    routeDigest,
		spawnSuccessor: req.SpawnSuccessor,
		summary:        fmt.Sprintf("Checkpoint %s and hand off to %s", l.ID, destSummary.Route),
		digest:         pkt.Digest,
		expires:        now.Add(studioWorkFormTTL),
	}

	if req.SpawnSuccessor {
		ctrl, holdReason := studioWorkParentHoldReason(cfg, now)
		if holdReason != "" {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, errors.New(holdReason)
		}
		if err := studioLaneRouteRefusal(destAgent, destSummary.Route); err != nil {
			return studioWorkCheckpointPrepared{}, http.StatusBadRequest, studioPlainLaneRefusal(err, "This route")
		}
		lf, _, err := nativelane.Load(cfg.Loop.StateDir)
		if err != nil {
			return studioWorkCheckpointPrepared{}, http.StatusInternalServerError, errors.New("The parent loop's lanes record could not be read.")
		}
		if !lf.Enabled {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, errors.New("Looptender lanes are not enabled for this loop; a person must run `looptender lanes enable` first.")
		}
		if err := lf.CheckLaneRoute(cfg.Loop.StateDir, *destAgent); err != nil {
			return studioWorkCheckpointPrepared{}, http.StatusBadRequest, studioPlainLaneRefusal(err, "This route")
		}
		if err := studioRouteLimitRefusal(cfg.Loop.StateDir, destSummary.Route, now); err != nil {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, err
		}
		running := nativelane.ActiveOrUnknown(lf)
		today := nativelane.SpawnedSince(lf, now.Add(-24*time.Hour))
		switch {
		case len(lf.Lanes) >= nativelane.MaxLanes:
			return studioWorkCheckpointPrepared{}, http.StatusConflict, fmt.Errorf("The lanes record holds %d lanes, its limit.", nativelane.MaxLanes)
		case running >= lf.MaxActive:
			return studioWorkCheckpointPrepared{}, http.StatusConflict, fmt.Errorf("Cap reached: %d of %d lanes running or unknown.", running, lf.MaxActive)
		case today >= lf.MaxPerDay:
			return studioWorkCheckpointPrepared{}, http.StatusConflict, fmt.Errorf("Daily cap reached: %d of %d lanes started in the last 24 hours.", today, lf.MaxPerDay)
		}
		if admitted, reason := lanesAdmitted(); !admitted {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, errors.New("Deferred by machine load admission: " + strings.TrimPrefix(reason, "deferred: "))
		}
		succID, succBranch, err := studioCheckpointSuccessorDefaults(l, pkt.ID, req.SuccessorID, req.SuccessorBranch)
		if err != nil {
			return studioWorkCheckpointPrepared{}, http.StatusBadRequest, err
		}
		if _, dup := lf.Find(succID); dup {
			return studioWorkCheckpointPrepared{}, http.StatusConflict, fmt.Errorf("Successor lane %q already exists on this loop.", succID)
		}
		out.controlDigest = studioWorkControlDigest(ctrl)
		out.successorID = succID
		out.successorBranch = succBranch
		out.successorAgent = *destAgent
		out.maxActive = lf.MaxActive
		out.maxPerDay = lf.MaxPerDay
		out.strongerRoute, out.strongerWarning = studioRouteStrongerThan(studioWorkAgentSpec(*destAgent), studioWorkAgentSpec(cfg.Loop.Agent))
	}

	return out, http.StatusOK, nil
}

func (s *studioAPI) confirmWorkCheckpoint(ctx context.Context, loopKey, laneID string, f studioWorkCheckpointForm, confirmStronger bool, origin, device string) (studioWorkCheckpointResult, error) {
	if f.strongerRoute && !confirmStronger {
		return studioWorkCheckpointResult{
			Outcome: "refused",
			Text:    studioWorkStrongerUnconfirmed + " If this review shows no such confirmation, use New lane in Studio on the loop's own device instead.",
			Retry:   true,
		}, nil
	}
	cfg, l, err := s.work.findWithConfig(loopKey, laneID)
	if err != nil {
		return studioWorkCheckpointResult{}, err
	}
	now := s.work.now().UTC()
	if workcheckpoint.IsDeclinedErrorClass(l.ErrorClass) {
		return studioWorkCheckpointResult{
			Outcome: "refused",
			Text:    "This lane ended with a provider refusal or account restriction and cannot be handed off.",
		}, nil
	}
	events, pending, err := studioLoadAllWorklogEvents(cfg.Loop.StateDir, l.ID, s.work.now)
	if err != nil {
		return studioWorkCheckpointResult{}, errStudioWorkEvents
	}
	tb := workcheckpoint.CheckTurnBoundary(l.State, events, pending)
	if !tb.Clean {
		return studioWorkCheckpointResult{
			Outcome: "review_again",
			Text:    "Lane is no longer at a clean turn boundary: " + tb.Message,
			Retry:   true,
		}, nil
	}
	if tb.LastEventSeq != f.packet.TurnBoundary.LastEventSeq {
		return studioWorkCheckpointResult{
			Outcome: "review_again",
			Text:    "New lane activity arrived since this checkpoint was prepared. Review it again.",
			Retry:   true,
		}, nil
	}
	accountsDir := ""
	if s.reader != nil {
		accountsDir = s.reader.accountsDir
	}
	_, routeSource, _, routeDigest, destAgent, rerr := studioResolveCheckpointRoute(cfg, accountsDir, f.packet.Destination.Route, l.Repo)
	if rerr != nil || routeSource != f.routeSource || routeDigest != f.routeDigest {
		return studioWorkCheckpointResult{
			Outcome: "review_again",
			Text:    "The destination route changed since this checkpoint was prepared. Review it again.",
			Retry:   true,
		}, nil
	}

	if f.spawnSuccessor {
		ctrl, holdReason := studioWorkParentHoldReason(cfg, now)
		if holdReason != "" {
			return studioWorkCheckpointResult{Outcome: "refused", Text: holdReason}, nil
		}
		if studioWorkControlDigest(ctrl) != f.controlDigest {
			return studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    "The parent loop's control record changed since this checkpoint was prepared. Review it again.",
				Retry:   true,
			}, nil
		}
		lf, _, lerr := nativelane.Load(cfg.Loop.StateDir)
		if lerr != nil || !lf.Enabled || lf.MaxActive != f.maxActive || lf.MaxPerDay != f.maxPerDay {
			return studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    "Native lane settings changed since this checkpoint was prepared. Review it again.",
				Retry:   true,
			}, nil
		}
		if studioLaneRouteRefusal(destAgent, f.packet.Destination.Route) != nil {
			return studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    "The destination route can no longer spawn a headless successor lane. Review it again.",
				Retry:   true,
			}, nil
		}
		if err := lf.CheckLaneRoute(cfg.Loop.StateDir, f.successorAgent); err != nil {
			return studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    "The loop's lane settings no longer allow the destination route. Review it again.",
				Retry:   true,
			}, nil
		}
		if strongerNow, _ := studioRouteStrongerThan(studioWorkAgentSpec(*destAgent), studioWorkAgentSpec(cfg.Loop.Agent)); strongerNow && !f.strongerRoute {
			return studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    studioWorkStrongerSinceReview,
				Retry:   true,
			}, nil
		}
		if admitted, reason := lanesAdmitted(); !admitted {
			return studioWorkCheckpointResult{
				Outcome: "refused",
				Text:    "Deferred by machine load admission: " + strings.TrimPrefix(reason, "deferred: "),
			}, nil
		}
		if err := studioRouteLimitRefusal(cfg.Loop.StateDir, f.packet.Destination.Route, now); err != nil {
			return studioWorkCheckpointResult{Outcome: "refused", Text: err.Error()}, nil
		}
	}

	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(cfg.Loop.StateDir, l.ID), s.work.now)
	rec, err := chkStore.Append(workcheckpoint.Record{
		ID:     f.packet.ID,
		Loop:   loopKey,
		Lane:   l.ID,
		Digest: f.digest,
		Origin: origin,
		Device: device,
		Status: workcheckpoint.StatusRecorded,
		Packet: f.packet,
	})
	if err != nil {
		return studioWorkCheckpointResult{}, err
	}
	evStore := worklog.NewStore(nativelane.LaneDir(cfg.Loop.StateDir, l.ID), s.work.now)
	if _, _, err := evStore.RecordAction(worklog.ActionRecord{
		Action: worklog.ActionCheckpoint,
		Digest: f.digest,
		Origin: origin,
		Device: device,
	}, nil); err != nil {
		return studioWorkCheckpointResult{}, err
	}

	if !f.spawnSuccessor {
		return studioWorkCheckpointResult{
			Outcome:      "done",
			Text:         fmt.Sprintf("Recorded checkpoint %s for handoff to %s.", rec.ID, f.packet.Destination.Route),
			CheckpointID: rec.ID,
			Digest:       rec.Digest,
			Seq:          rec.Seq,
			Status:       rec.Status,
		}, nil
	}

	spawnCtx, cancel := context.WithTimeout(ctx, panelChangeTimeout)
	defer cancel()
	deps := lanesNativeDeps
	deps.Now = s.work.now
	base := l.Base
	if base == "" {
		base = "origin/main"
	}
	lane, serr := nativelane.Spawn(spawnCtx, nativelane.Request{
		MoveRoutes: cfg.FallbackSet,
		StateDir:   cfg.Loop.StateDir,
		Loop:       cfg.Loop.Name,
		ID:         f.successorID,
		Route:      f.packet.Destination.Route,
		Agent:      f.successorAgent,
		Repo:       l.Repo,
		Base:       base,
		Branch:     f.successorBranch,
		PromptText: f.packet.SummaryText,
		OwnFolders: cfg.Loop.LanesOwnFoldersOnly,
		LoopAgents: codexreach.Routes(cfg),
		Agreement:  prompt.WorkingAgreementObserver(cfg.Loop.StateDir),
	}, deps)
	if serr != nil {
		if lane.ID != "" && lane.State == nativelane.Unknown {
			_, _ = chkStore.UpdateOutcome(rec.Seq, workcheckpoint.StatusUncertain, lane.ID)
			if s.reader != nil {
				s.reader.forget()
			}
			view := studioNativeLane(lane, true)
			return studioWorkCheckpointResult{
				Outcome:       "uncertain",
				Text:          fmt.Sprintf("Checkpoint %s was recorded, but successor lane %s was not confirmed started and is held as unknown (never retried).", rec.ID, lane.ID),
				CheckpointID:  rec.ID,
				Digest:        rec.Digest,
				Seq:           rec.Seq,
				Status:        workcheckpoint.StatusUncertain,
				SuccessorLane: &view,
			}, nil
		}
		if errors.Is(serr, nativelane.ErrCap) || errors.Is(serr, nativelane.ErrDisabled) {
			return studioWorkCheckpointResult{
				Outcome:      "refused",
				Text:         serr.Error(),
				CheckpointID: rec.ID,
				Digest:       rec.Digest,
				Seq:          rec.Seq,
				Status:       rec.Status,
			}, nil
		}
		return studioWorkCheckpointResult{
			Outcome:      "failed",
			Text:         studioLaneStartFailure("Checkpoint was recorded, but successor lane could not be started", serr),
			CheckpointID: rec.ID,
			Digest:       rec.Digest,
			Seq:          rec.Seq,
			Status:       rec.Status,
		}, nil
	}

	_, _ = chkStore.UpdateOutcome(rec.Seq, workcheckpoint.StatusHandedOff, lane.ID)
	if s.reader != nil {
		s.reader.forget()
	}
	view := studioNativeLane(lane, true)
	return studioWorkCheckpointResult{
		Outcome:       "done",
		Text:          fmt.Sprintf("Recorded checkpoint %s and started successor lane %s on route %s.", rec.ID, lane.ID, lane.Route),
		CheckpointID:  rec.ID,
		Digest:        rec.Digest,
		Seq:           rec.Seq,
		Status:        workcheckpoint.StatusHandedOff,
		SuccessorLane: &view,
	}, nil
}

func (s *studioAPI) serveWorkCheckpointPost(w http.ResponseWriter, r *http.Request, h *panelHandler, loopKey, laneID, step, session string) {
	if h.changes == nil {
		http.Error(w, studioReadOnlyRefusal(), http.StatusForbidden)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get(panelFormHeader)), []byte(h.changes.prepareValue(session))) != 1 {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	if !h.changes.isPersonStudioSession(session) {
		reason := studioNonPersonReason(h, session)
		if reason == "" {
			reason = "checkpoint and handoff requires a person's Studio session"
		}
		http.Error(w, "refused: "+reason, http.StatusForbidden)
		return
	}
	switch step {
	case "prepare":
		var req studioWorkCheckpointPrepareRequest
		if studioReadJSONBody(r, studioWorkCheckpointMaxBody, &req) != nil {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		prep, code, err := s.prepareWorkCheckpoint(r.Context(), loopKey, laneID, req)
		if err != nil {
			if code == http.StatusConflict {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(studioWorkCheckpointReply{
					SchemaVersion: studioSchemaVersion,
					Result: &studioWorkCheckpointResult{
						Outcome: "refused",
						Text:    err.Error(),
						Retry:   true,
					},
				})
				return
			}
			http.Error(w, err.Error(), code)
			return
		}
		token, err := panelRandom(32)
		if err != nil {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		s.checkpointForms.keep(token, studioWorkCheckpointForm{
			session:         session,
			loop:            loopKey,
			lane:            laneID,
			packet:          prep.packet,
			routeSource:     prep.routeSource,
			routeDigest:     prep.routeDigest,
			controlDigest:   prep.controlDigest,
			spawnSuccessor:  prep.spawnSuccessor,
			successorID:     prep.successorID,
			successorBranch: prep.successorBranch,
			successorAgent:  prep.successorAgent,
			maxActive:       prep.maxActive,
			maxPerDay:       prep.maxPerDay,
			strongerRoute:   prep.strongerRoute,
			digest:          prep.digest,
			expires:         prep.expires,
		}, s.work.now().UTC())
		preview := &studioWorkCheckpointPreview{
			Action:               studioWorkCheckpointAction,
			Loop:                 loopKey,
			Lane:                 laneID,
			Elevated:             true,
			Summary:              prep.summary,
			Digest:               prep.digest,
			Form:                 token,
			ExpiresAt:            prep.expires,
			SpawnSuccessor:       prep.spawnSuccessor,
			SuccessorID:          prep.successorID,
			SuccessorBranch:      prep.successorBranch,
			StrongerRoute:        prep.strongerRoute,
			StrongerRouteWarning: prep.strongerWarning,
			Packet:               prep.packet,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioWorkCheckpointReply{
			SchemaVersion: studioSchemaVersion,
			Preview:       preview,
			Form:          token,
		})
	case "confirm":
		var req studioWorkCheckpointConfirmRequest
		if studioReadJSONBody(r, studioWorkCheckpointMaxBody, &req) != nil {
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		f, found := s.checkpointForms.take(req.Form)
		now := s.work.now().UTC()
		if !found || f.session != session || f.loop != loopKey || f.lane != laneID || !now.Before(f.expires) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(studioWorkCheckpointReply{
				SchemaVersion: studioSchemaVersion,
				Result: &studioWorkCheckpointResult{
					Outcome: "review_again",
					Text:    errStudioWorkReviewAgain.Error(),
					Retry:   true,
				},
			})
			return
		}
		res, err := s.confirmWorkCheckpoint(r.Context(), loopKey, laneID, f, req.ConfirmStrongerRoute, panelChangeOrigin, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioWorkCheckpointReply{
			SchemaVersion: studioSchemaVersion,
			Result:        &res,
		})
	}
}
