package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prready"
	"github.com/looptender/looptender/internal/workdiff"
)

var errStudioWorkDiffContainment = errors.New("refused: lane worktree path failed containment verification")

type studioLaneHeader struct {
	Provider          string         `json:"provider"`
	ProviderName      string         `json:"providerName"`
	Route             string         `json:"route,omitempty"`
	Model             string         `json:"model,omitempty"`
	Effort            string         `json:"effort,omitempty"`
	AccountID         string         `json:"accountId,omitempty"`
	AccountLabel      string         `json:"accountLabel,omitempty"`
	QuotaState        string         `json:"quotaState"`
	QuotaText         string         `json:"quotaText,omitempty"`
	Freshness         string         `json:"freshness,omitempty"`
	ObservedAt        *time.Time     `json:"observedAt,omitempty"`
	ReservePercent    int            `json:"reservePercent,omitempty"`
	ReserveStatus     string         `json:"reserveStatus"`
	SuggestCheckpoint bool           `json:"suggestCheckpoint,omitempty"`
	SuggestReason     string         `json:"suggestReason,omitempty"`
	Windows           []studioWindow `json:"windows"`
}

type studioLanePRChecks struct {
	Summary      string `json:"summary"`
	Completeness string `json:"completeness,omitempty"`
	Passed       int    `json:"passed"`
	Failed       int    `json:"failed"`
	Running      int    `json:"running"`
	Unknown      int    `json:"unknown"`
	Total        int    `json:"total"`
}

type studioLanePR struct {
	Status         string              `json:"status"`
	Repo           string              `json:"repo,omitempty"`
	Number         int                 `json:"number,omitempty"`
	URL            string              `json:"url,omitempty"`
	PRState        string              `json:"prState,omitempty"`
	Draft          *bool               `json:"draft,omitempty"`
	Mergeable      string              `json:"mergeable,omitempty"`
	MergeState     string              `json:"mergeState,omitempty"`
	ReviewDecision string              `json:"reviewDecision,omitempty"`
	Freshness      string              `json:"freshness,omitempty"`
	ObservedAt     *time.Time          `json:"observedAt,omitempty"`
	Checks         *studioLanePRChecks `json:"checks,omitempty"`
}

type studioLaneDiffDoc struct {
	SchemaVersion  int                 `json:"schemaVersion"`
	ReadAt         time.Time           `json:"readAt"`
	Loop           string              `json:"loop"`
	Lane           string              `json:"lane"`
	Header         studioLaneHeader    `json:"header"`
	Branch         string              `json:"branch"`
	Detached       bool                `json:"detached,omitempty"`
	Base           string              `json:"base"`
	BaseResolved   bool                `json:"baseResolved"`
	Ahead          int                 `json:"ahead"`
	Behind         int                 `json:"behind"`
	Dirty          bool                `json:"dirty"`
	StagedFiles    int                 `json:"stagedFiles"`
	UnstagedFiles  int                 `json:"unstagedFiles"`
	UntrackedFiles int                 `json:"untrackedFiles"`
	Files          []workdiff.FileStat `json:"files"`
	OmittedFiles   int                 `json:"omittedFiles,omitempty"`
	FilesTruncated bool                `json:"filesTruncated,omitempty"`
	Diff           string              `json:"diff"`
	DiffBytes      int                 `json:"diffBytes"`
	DiffLines      int                 `json:"diffLines"`
	Truncated      bool                `json:"truncated"`
	DiffError      string              `json:"diffError,omitempty"`
	PR             studioLanePR        `json:"pr"`
}

func studioWorkPersonSession(h *panelHandler, session string) bool {
	return h != nil && h.changes != nil && h.changes.isPersonStudioSession(session)
}

func studioReserveStatus(reservePercent int, quotaState string, windows []studioWindow) string {
	if reservePercent <= 0 {
		return "not_set"
	}
	if quotaState != "reported" || len(windows) == 0 {
		return "unknown"
	}
	var (
		hasNonEnded bool
		minRem      float64
		hasAny      bool
	)
	for _, w := range windows {
		if w.RemainingPercent == nil {
			continue
		}
		if !w.Ended {
			if !hasNonEnded || *w.RemainingPercent < minRem {
				minRem = *w.RemainingPercent
				hasNonEnded = true
				hasAny = true
			}
		} else if !hasNonEnded {
			if !hasAny || *w.RemainingPercent < minRem {
				minRem = *w.RemainingPercent
				hasAny = true
			}
		}
	}
	if !hasAny {
		return "unknown"
	}
	if minRem <= float64(reservePercent) {
		return "at_reserve"
	}
	if minRem <= float64(reservePercent)+10 {
		return "near_reserve"
	}
	return "ok"
}

func studioLanePRFromDelivery(v *deliveryView) studioLanePR {
	if v == nil {
		return studioLanePR{Status: "not_tracked"}
	}
	out := studioLanePR{
		Status:    v.State,
		Repo:      v.Repo,
		Number:    v.PR,
		Freshness: v.Freshness,
	}
	if prready.Valid(v.Repo, v.PR) {
		out.URL = fmt.Sprintf("https://github.com/%s/pull/%d", v.Repo, v.PR)
	}
	var obs *prready.Observation
	if v.Latest != nil {
		obs = v.Latest
	} else if len(v.Historical) > 0 {
		obs = &v.Historical[0].Observation
		if out.Freshness == "" {
			out.Freshness = v.Historical[0].Freshness
		}
	}
	if obs == nil {
		return out
	}
	out.PRState = obs.PR.State
	out.Draft = obs.PR.Draft
	out.Mergeable = obs.PR.Mergeable
	out.MergeState = obs.PR.MergeState
	out.ReviewDecision = obs.PR.ReviewDecision
	if !obs.Finished.IsZero() {
		ts := obs.Finished.UTC()
		out.ObservedAt = &ts
	}
	checks := &studioLanePRChecks{
		Summary:      obs.HeadChecks.Summary,
		Completeness: obs.HeadChecks.Completeness,
	}
	for k, n := range obs.HeadChecks.Results {
		checks.Total += n
		switch k {
		case "success", "skipped", "neutral":
			checks.Passed += n
		case "failure", "cancelled", "timed_out", "action_required":
			checks.Failed += n
		case "running":
			checks.Running += n
		default:
			checks.Unknown += n
		}
	}
	out.Checks = checks
	return out
}

func studioLaneRouteInfo(cfg *config.Config, l nativelane.Lane, accountsDir string) (provider, model, effort, accountDir string) {
	if cfg != nil && l.Route != "" {
		if a, ok := nativelane.RouteResolver(cfg)(l.Route); ok {
			spec := studioWorkAgentSpec(a)
			provider = spec.Provider
			model = spec.Model
			effort = spec.Effort
			if a.Claude != nil {
				accountDir = a.Claude.Env["CLAUDE_CONFIG_DIR"]
			} else if a.Codex != nil {
				accountDir = a.Codex.Env["CODEX_HOME"]
			}
		}
	}
	if provider == "" && l.Route != "" {
		if std, err := studioWorkLoadStandardRoutes(accountsDir); err == nil && std != nil {
			if rt, ok := std.Find(l.Route); ok {
				provider = rt.Provider
				model = rt.Model
				effort = rt.Effort
				accountDir = rt.AccountDir
			}
		}
	}
	if provider == "" {
		provider = l.Adapter
	}
	provider = studioCanonicalProvider(provider)
	return provider, model, effort, accountDir
}

func studioMatchAccountHandleByDir(accountsDir, targetDir string) string {
	if strings.TrimSpace(targetDir) == "" {
		return ""
	}
	dir, err := accountsDirectory(accountsDir)
	if err != nil {
		return ""
	}
	f, err := accounts.Load(dir)
	if err != nil {
		return ""
	}
	cleanTarget := filepath.Clean(targetDir)
	for _, e := range f.Entries {
		if e.Directory != "" && filepath.Clean(e.Directory) == cleanTarget {
			return f.Handle(e.ID)
		}
	}
	return ""
}

func studioMatchLaneAccount(accts studioAccounts, provider, route, accountHandle, loopAccount string) (studioAccount, bool) {
	if accountHandle != "" {
		for _, a := range accts.Items {
			if a.ID == accountHandle {
				return a, true
			}
		}
	}
	if route != "" {
		for _, a := range accts.Items {
			if studioCanonicalProvider(a.Provider) == provider && (strings.EqualFold(a.Label, route) || a.ID == route) {
				return a, true
			}
		}
	}
	if loopAccount != "" {
		for _, a := range accts.Items {
			if studioCanonicalProvider(a.Provider) == provider && strings.EqualFold(a.Label, loopAccount) {
				return a, true
			}
		}
	}
	var matched studioAccount
	count := 0
	for _, a := range accts.Items {
		if studioCanonicalProvider(a.Provider) == provider {
			matched = a
			count++
		}
	}
	if count == 1 {
		return matched, true
	}
	return studioAccount{}, false
}

func (s *studioAPI) workDiff(ctx context.Context, loopKey, laneID string) (json.RawMessage, error) {
	cfg, l, err := s.work.findWithConfig(loopKey, laneID)
	if err != nil {
		return nil, err
	}
	now := s.work.now().UTC()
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

	provider, model, effort, accountDir := studioLaneRouteInfo(cfg, l, accountsDir)
	header := studioLaneHeader{
		Provider:      provider,
		ProviderName:  studioProviderName(provider),
		Route:         l.Route,
		Model:         model,
		Effort:        effort,
		QuotaState:    "not_reported",
		ReserveStatus: "not_set",
		Windows:       []studioWindow{},
	}
	accountHandle := studioMatchAccountHandleByDir(accountsDir, accountDir)
	if acc, ok := studioMatchLaneAccount(accts, provider, l.Route, accountHandle, loopAccount); ok {
		header.AccountID = acc.ID
		header.AccountLabel = acc.Label
		if acc.State != "" {
			header.QuotaState = acc.State
		}
		header.QuotaText = acc.Text
		header.Freshness = acc.Freshness
		header.ObservedAt = acc.ObservedAt
		header.ReservePercent = acc.ReservePercent
		if acc.Windows != nil {
			header.Windows = acc.Windows
		}
		header.ReserveStatus = studioReserveStatus(acc.ReservePercent, header.QuotaState, header.Windows)
		header.SuggestCheckpoint, header.SuggestReason = studioCheckpointSuggestion(acc.ReservePercent, header.ReserveStatus, l.ErrorClass)
	}

	pr := studioLanePRFromDelivery(readDeliveryStatus(cfg, now))

	opts := s.work.diffOpts
	opts.AllowedRoot = nativelane.LaneDir(cfg.Loop.StateDir, l.ID)
	opts.BaseRef = l.Base

	doc := studioLaneDiffDoc{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        now,
		Loop:          loopKey,
		Lane:          l.ID,
		Header:        header,
		Branch:        l.Branch,
		Base:          l.Base,
		Files:         []workdiff.FileStat{},
		PR:            pr,
	}

	diffRes, derr := workdiff.Read(ctx, l.Worktree, opts)
	switch {
	case derr == nil:
		doc.Branch = diffRes.Branch
		doc.Detached = diffRes.Detached
		doc.Base = diffRes.Base
		doc.BaseResolved = diffRes.BaseResolved
		doc.Ahead = diffRes.Ahead
		doc.Behind = diffRes.Behind
		doc.Dirty = diffRes.Dirty
		doc.StagedFiles = diffRes.StagedFiles
		doc.UnstagedFiles = diffRes.UnstagedFiles
		doc.UntrackedFiles = diffRes.UntrackedFiles
		doc.Files = diffRes.Files
		doc.OmittedFiles = diffRes.OmittedFiles
		doc.FilesTruncated = diffRes.FilesTruncated
		doc.Diff = diffRes.Diff
		doc.DiffBytes = diffRes.DiffBytes
		doc.DiffLines = diffRes.DiffLines
		doc.Truncated = diffRes.Truncated
	case errors.Is(derr, workdiff.ErrContainment):
		return nil, errStudioWorkDiffContainment
	default:
		doc.DiffError = "worktree unavailable"
	}

	return json.Marshal(doc)
}
