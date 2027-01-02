package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

const (
	studioAPIPrefix         = "api/v2/"
	studioSnapshotPath      = "api/v2/snapshot"
	studioActivityPath      = "api/v2/activity"
	studioEventsPath        = "api/v2/events"
	studioLoopsPrefix       = "api/v2/loops/"
	studioAccountsPrefix    = "api/v2/accounts/"
	studioLoopRoutesPrefix  = "api/v2/loop-routes/"
	studioLoopArchivePrefix = "api/v2/loop-archive/"
	studioPagePrefix        = "studio/"
	studioOpenKey           = "studio"
	studioAccountsPage      = "accounts"
	studioWorkPage          = "work"
	studioSchemaVersion     = 2
	studioMaxStreams        = 8
	studioKeepAlive         = 25 * time.Second
	studioCacheFor          = 2 * time.Second
	studioMaxLanes          = 20
	studioMaxAccounts       = 32
	studioMaxWindows        = 8
)

var studioAction = map[string]bool{"pause": true, "stop": true, "resume": true}
var studioArchiveAction = map[string]bool{"archive": true, "unarchive": true}
var studioLoopRouteAction = map[string]bool{"follow_standard": true, "own": true}
var studioActionAlias = map[string]string{"ignore": "archive", "unignore": "unarchive"}

type studioSummary struct {
	Loops    int `json:"loops"`
	Working  int `json:"working"`
	NeedsYou int `json:"needsYou"`
	AtLimit  int `json:"atLimit"`
	Lanes    int `json:"lanes"`
	Inactive int `json:"inactive"`
	Archived int `json:"archived"`
}

type studioNeed struct {
	Key              string     `json:"key"`
	Loop             string     `json:"loop"`
	Kind             string     `json:"kind"`
	Waiting          string     `json:"waiting,omitempty"`
	By               string     `json:"by,omitempty"`
	Reason           string     `json:"reason"`
	Since            *time.Time `json:"since,omitempty"`
	Actions          []string   `json:"actions"`
	ApprovalKind     string     `json:"approvalKind,omitempty"`
	ApprovalID       string     `json:"approvalId,omitempty"`
	ApprovalAction   string     `json:"approvalAction,omitempty"`
	Digest           string     `json:"digest,omitempty"`
	Principal        string     `json:"principal,omitempty"`
	Generation       uint64     `json:"generation,omitempty"`
	Grants           bool       `json:"grants,omitempty"`
	RequiresPresence bool       `json:"requiresPresence,omitempty"`
	ExpiresAt        *time.Time `json:"expiresAt,omitempty"`
	ActionNote       string     `json:"actionNote,omitempty"`
	Note             string     `json:"note,omitempty"`
	NoteMasked       bool       `json:"noteMasked,omitempty"`
	MaskedNote       string     `json:"maskedNote,omitempty"`
	NoteWithheld     bool       `json:"noteWithheld,omitempty"`
}

type studioLane struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Phrase string `json:"phrase"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type studioLanes struct {
	Availability string       `json:"availability"`
	Usage        string       `json:"usage"`
	Items        []studioLane `json:"items"`
	Omitted      int          `json:"omitted"`
}

type studioSends struct {
	Used int64 `json:"used"`
	Max  int64 `json:"max"`
}

type studioLoopLimit struct {
	Label   string `json:"label"`
	Phrase  string `json:"phrase"`
	Used    *int64 `json:"used,omitempty"`
	Max     *int64 `json:"max,omitempty"`
	Reached bool   `json:"reached,omitempty"`
	Unknown bool   `json:"unknown,omitempty"`
	Effect  string `json:"effect,omitempty"`
}

type studioBuildFreshness struct {
	State      string     `json:"state"`
	Text       string     `json:"text"`
	Detail     string     `json:"detail,omitempty"`
	Running    string     `json:"running,omitempty"`
	Installed  string     `json:"installed,omitempty"`
	SwitchedAt *time.Time `json:"switchedAt,omitempty"`
}

type studioAssignments struct {
	Availability string                    `json:"availability"`
	Coverage     string                    `json:"coverage,omitempty"`
	Revision     uint64                    `json:"revision,omitempty"`
	ObservedAt   *time.Time                `json:"observedAt,omitempty"`
	RecordedAt   *time.Time                `json:"recordedAt,omitempty"`
	Counts       *control.AssignmentCounts `json:"counts,omitempty"`
	Text         string                    `json:"text,omitempty"`
}

type studioRepository struct {
	Path  string   `json:"path,omitempty"`
	Paths []string `json:"paths,omitempty"`
	URL   string   `json:"url,omitempty"`
}

type studioLoop struct {
	Key            string                `json:"key"`
	Name           string                `json:"name"`
	InternalName   string                `json:"internalName,omitempty"`
	Project        string                `json:"project,omitempty"`
	NameSource     string                `json:"nameSource,omitempty"`
	State          string                `json:"state"`
	Phrase         string                `json:"phrase"`
	Reason         string                `json:"reason"`
	NeedsYou       bool                  `json:"needsYou"`
	Provider       string                `json:"provider,omitempty"`
	ProviderName   string                `json:"providerName,omitempty"`
	Model          string                `json:"model,omitempty"`
	Account        string                `json:"account,omitempty"`
	AccountBasis   string                `json:"accountBasis,omitempty"`
	AccountNote    string                `json:"accountNote,omitempty"`
	CheckedAt      *time.Time            `json:"checkedAt,omitempty"`
	Supervisor     string                `json:"supervisor"`
	Can            []string              `json:"can"`
	RouteMode      string                `json:"routeMode,omitempty"`
	RouteCan       []string              `json:"routeCan,omitempty"`
	AtLimit        *studioAtLimit        `json:"atLimit,omitempty"`
	UnknownError   *studioUnknownError   `json:"unknownError,omitempty"`
	MoveTo         []studioMoveTarget    `json:"moveTo,omitempty"`
	MoveToProvider bool                  `json:"moveToProvider,omitempty"`
	PersonMoves    *studioPersonMoves    `json:"personMoves,omitempty"`
	MoveWaiting    *studioMoveWaiting    `json:"moveWaiting,omitempty"`
	MoveOutcome    *studioMoveOutcome    `json:"moveOutcome,omitempty"`
	Sends          *studioSends          `json:"sends,omitempty"`
	Limits         []studioLoopLimit     `json:"limits,omitempty"`
	BuildFreshness *studioBuildFreshness `json:"buildFreshness,omitempty"`
	Assignments    *studioAssignments    `json:"assignments,omitempty"`
	Repository     *studioRepository     `json:"repository,omitempty"`
	UsageBurn      string                `json:"usageBurn,omitempty"`
	Lanes          studioLanes           `json:"lanes"`
	Inactive       bool                  `json:"inactive"`
	Archived       bool                  `json:"archived"`
	Ignored        bool                  `json:"ignored,omitempty"`
	SelfResumed    *selfResumeView       `json:"selfResumed,omitempty"`
	RouteBilling   []routeBasis          `json:"routeBilling,omitempty"`
	Metered        *meteredStatus        `json:"metered,omitempty"`

	Lineage           *listLineage           `json:"lineage,omitempty"`
	ContinuedIn       *studioContinuedIn     `json:"continuedIn,omitempty"`
	MigrationReview   *dockMigrationReview   `json:"migrationReview,omitempty"`
	PermissionHistory string                 `json:"permissionHistory,omitempty"`
	SessionpipeWake   *studioSessionpipeWake `json:"sessionpipeWake,omitempty"`
	CarryOn           *studioCarryOn         `json:"carryOn,omitempty"`
}

type studioBurn struct {
	State          string     `json:"state"`
	Text           string     `json:"text,omitempty"`
	PercentPerHour *float64   `json:"percentPerHour,omitempty"`
	ExhaustsAt     *time.Time `json:"exhaustsAt,omitempty"`
	BeforeReset    bool       `json:"beforeReset,omitempty"`
}

type studioWindow struct {
	Name             string     `json:"name"`
	Kind             string     `json:"kind,omitempty"`
	UsedPercent      *float64   `json:"usedPercent,omitempty"`
	RemainingPercent *float64   `json:"remainingPercent,omitempty"`
	ResetsAt         *time.Time `json:"resetsAt,omitempty"`
	Ended            bool       `json:"ended,omitempty"`
	Burn             studioBurn `json:"burn"`
}

type studioAccount struct {
	ID                  string               `json:"id,omitempty"`
	Label               string               `json:"label"`
	Provider            string               `json:"provider"`
	ProviderName        string               `json:"providerName"`
	State               string               `json:"state"`
	Text                string               `json:"text,omitempty"`
	Freshness           string               `json:"freshness,omitempty"`
	ObservedAt          *time.Time           `json:"observedAt,omitempty"`
	FailedRefreshAt     *time.Time           `json:"failedRefreshAt,omitempty"`
	FailedRefreshText   string               `json:"failedRefreshText,omitempty"`
	Loops               []string             `json:"loops"`
	Use                 string               `json:"use,omitempty"`
	Warning             string               `json:"warning,omitempty"`
	ReservePercent      int                  `json:"reservePercent,omitempty"`
	CanReauth           bool                 `json:"canReauth"`
	DefaultLogin        bool                 `json:"defaultLogin,omitempty"`
	Updates             studioAccountUpdates `json:"updates"`
	Stale               bool                 `json:"stale,omitempty"`
	RestrictedAt        *time.Time           `json:"restrictedAt,omitempty"`
	RestrictionUnsaved  bool                 `json:"restrictionUnsaved,omitempty"`
	DefaultLoginHeldAt  *time.Time           `json:"defaultLoginHeldAt,omitempty"`
	DefaultLoginUnsaved bool                 `json:"defaultLoginHeldUnsaved,omitempty"`
	ReadingsDisagree    bool                 `json:"defaultLoginReadingsDisagree,omitempty"`
	Windows             []studioWindow       `json:"windows"`
	Login               *accounts.LoginView  `json:"login,omitempty"`
	SignInCheck         *studioSignInCheck   `json:"signInCheck,omitempty"`
	held                bool
}

type studioSwitching struct {
	On           bool   `json:"on"`
	Available    bool   `json:"available"`
	Provider     string `json:"provider,omitempty"`
	ProviderName string `json:"providerName,omitempty"`
	Accounts     *int   `json:"accounts,omitempty"`
	pointed      []string
	Text         string   `json:"text,omitempty"`
	Problems     []string `json:"problems,omitempty"`
	serving      string
	servingAt    time.Time
	router       *studioRouterView
}

type studioRouterView struct {
	order      []string
	rooms      map[string]string
	model      map[string]bool
	held       map[string]bool
	restricted map[string]time.Time
	unsaved    map[string]bool
	stateHeld  map[string]time.Time
	stateSafe  map[string]bool
	disagrees  map[string]bool
	next       string
	nextState  string
}

type studioAccounts struct {
	State               string               `json:"state"`
	Complete            bool                 `json:"complete"`
	ConnectProviders    []string             `json:"connectProviders,omitempty"`
	DefaultRouteOrder   bool                 `json:"defaultRouteOrder,omitempty"`
	RouteOrderLoops     *int                 `json:"routeOrderLoops,omitempty"`
	DefaultRoutes       []studioDefaultRoute `json:"defaultRoutes,omitempty"`
	DefaultRoutesDiffer bool                 `json:"defaultRoutesDiffer,omitempty"`
	Switching           *studioSwitching     `json:"switching,omitempty"`
	Providers           []studioProviderUse  `json:"providers,omitempty"`
	Holds               []studioAccountHold  `json:"holds,omitempty"`
	HoldsUnread         bool                 `json:"holdsUnread,omitempty"`
	Items               []studioAccount      `json:"items"`
	Omitted             int                  `json:"omitted,omitempty"`
}

type studioSnapshot struct {
	SchemaVersion int               `json:"schemaVersion"`
	ReadAt        time.Time         `json:"readAt"`
	Complete      bool              `json:"complete"`
	Build         string            `json:"build,omitempty"`
	Device        string            `json:"device,omitempty"`
	Host          *studioHostNotice `json:"host,omitempty"`
	Summary       studioSummary     `json:"summary"`
	NeedsYou      []studioNeed      `json:"needsYou"`
	ToReview      []studioReview    `json:"toReview,omitempty"`
	Loops         []studioLoop      `json:"loops"`
	Accounts      studioAccounts    `json:"accounts"`
	Work          studioWork        `json:"work"`
	Away          *studioAwayState  `json:"away,omitempty"`
	Notices       []studioNotice    `json:"notices"`
	LaneDisk      *dockLaneDisk     `json:"laneDisk,omitempty"`
}

type studioInfo struct {
	SchemaVersion        int            `json:"schemaVersion"`
	Build                string         `json:"build,omitempty"`
	Changes              string         `json:"changes"`
	Person               bool           `json:"person"`
	Presence             bool           `json:"presence"`
	Form                 string         `json:"form,omitempty"`
	NonPersonReason      string         `json:"nonPersonReason,omitempty"`
	Ask                  *studioAskInfo `json:"ask,omitempty"`
	AskUnavailableReason string         `json:"askUnavailableReason,omitempty"`
}

func studioLoopName(l dockLoop) string {
	if l.Naming != nil && strings.TrimSpace(l.Naming.DisplayName) != "" {
		return l.Naming.DisplayName
	}
	return l.Name
}

func studioLoopProject(l dockLoop, identifiers bool) string {
	if !identifiers || l.Naming == nil {
		return ""
	}
	return l.Naming.Project
}

func studioLoopNameSource(l dockLoop) string {
	if l.Naming == nil || strings.TrimSpace(l.Naming.DisplayName) == "" {
		return "slug"
	}
	return l.Naming.NameSource
}

func studioSendsOf(l dockLoop) *studioSends {
	for _, lim := range l.Limits {
		if lim.Label == "Messages sent" && lim.Used != nil && lim.Max != nil && !lim.Unknown {
			return &studioSends{Used: *lim.Used, Max: *lim.Max}
		}
	}
	return nil
}

func studioLoopLimitsOf(l dockLoop) []studioLoopLimit {
	var out []studioLoopLimit
	for _, lim := range l.Limits {
		if lim.Label == "" {
			continue
		}
		out = append(out, studioLoopLimit{
			Label:   lim.Label,
			Phrase:  lim.Phrase,
			Used:    lim.Used,
			Max:     lim.Max,
			Reached: lim.Reached,
			Unknown: lim.Unknown,
			Effect:  lim.Effect,
		})
	}
	if l.contextLimit != nil {
		out = append(out, *l.contextLimit)
	}
	return out
}

func studioContextLimitOf(st *statusOut) *studioLoopLimit {
	if st == nil || st.ContextHandoff == nil || !st.ContextHandoff.Configured || st.ContextHandoff.ThresholdTokens <= 0 {
		return nil
	}
	h := st.ContextHandoff
	max := h.ThresholdTokens
	lim := &studioLoopLimit{
		Label:   "Context handoff threshold",
		Phrase:  h.Text,
		Max:     &max,
		Reached: h.Propose,
	}
	if st.ContextWindow.UsedTokens != nil {
		used := *st.ContextWindow.UsedTokens
		lim.Used = &used
	} else if h.UsedTokens > 0 {
		used := h.UsedTokens
		lim.Used = &used
	} else {
		lim.Unknown = true
	}
	return lim
}

func studioBuildFreshnessOf(f *buildFreshness) *studioBuildFreshness {
	if f == nil {
		return nil
	}
	p := f.public()
	if p == nil || p.State == "" {
		return nil
	}
	return &studioBuildFreshness{
		State:      p.State,
		Text:       p.Text,
		Detail:     p.Detail,
		Running:    p.Running,
		Installed:  p.Installed,
		SwitchedAt: p.SwitchedAt,
	}
}

func studioAssignmentsOf(a dockAssignments) *studioAssignments {
	if a.Availability == "" {
		return nil
	}
	return &studioAssignments{
		Availability: a.Availability,
		Coverage:     a.Coverage,
		Revision:     a.Revision,
		ObservedAt:   a.ObservedAt,
		RecordedAt:   a.RecordedAt,
		Counts:       a.Counts,
		Text:         a.Text,
	}
}

func studioLoopReposOf(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !filepath.IsAbs(p) {
			return
		}
		clean := filepath.Clean(p)
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	for _, r := range cfg.Loop.Progress.Repositories {
		add(r)
	}
	if len(out) > 0 {
		return out
	}
	if cfg.Loop.Claude != nil {
		add(cfg.Loop.Claude.Workdir)
	}
	if cfg.Loop.Codex != nil {
		add(cfg.Loop.Codex.Workdir)
	}
	if cfg.Loop.Cursor != nil {
		add(cfg.Loop.Cursor.Workdir)
	}
	if cfg.Loop.Antigravity != nil {
		add(cfg.Loop.Antigravity.Workdir)
	}
	return out
}

func studioValidRepoSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 200 {
		return false
	}
	owner, name, ok := strings.Cut(slug, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return false
	}
	validPart := func(s string) bool {
		if s == "." || s == ".." {
			return false
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
		return true
	}
	return validPart(owner) && validPart(name)
}

func studioLoopRepositoryOf(l dockLoop, identifiers bool) *studioRepository {
	if !identifiers {
		return nil
	}
	home, _ := os.UserHomeDir()
	var paths []string
	for _, p := range l.repositories {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			paths = append(paths, studioHomePath(trimmed, home))
		}
	}
	var repoURL string
	if slug := strings.TrimSpace(l.repoSlug); studioValidRepoSlug(slug) {
		repoURL = "https://github.com/" + slug
	}
	if len(paths) == 0 && repoURL == "" {
		return nil
	}
	repo := &studioRepository{URL: repoURL}
	if len(paths) > 0 {
		repo.Path = paths[0]
		if len(paths) > 1 {
			repo.Paths = paths
		}
	}
	return repo
}

func studioAccountNote(l dockLoop, basis string) string {
	if o := l.RouteAccount; o != nil && o.Differs {
		text := "Its " + observedProviderName(o.Provider) + " thread is " + o.Text
		if o.Seen != "" {
			text += " (" + o.Seen + ")"
		}
		return strings.TrimSuffix(text, ".") + "."
	}
	if basis == "assumed" {
		return "Assumed: the only saved account for this provider. Which login its conversations use has not been stated or observed."
	}
	return ""
}

func studioCan(can []string) []string {
	out := []string{}
	for _, a := range can {
		if studioAction[a] {
			out = append(out, a)
		}
	}
	return out
}

func studioNeedNote(need *studioNeed, n dockNeed, identifiers bool) {
	if n.Note == "" {
		return
	}
	if !identifiers {
		need.NoteWithheld = true
		return
	}
	need.Note, need.NoteMasked, need.MaskedNote = n.Note, n.NoteMasked, n.MaskedNote
}

func buildStudioSnapshot(r dockReport, build string) studioSnapshot {
	out := studioSnapshot{SchemaVersion: studioSchemaVersion, ReadAt: r.ReadAt, Complete: r.Complete, Build: build,
		NeedsYou: []studioNeed{}, Loops: []studioLoop{}, LaneDisk: r.LaneDisk}
	out.Accounts = studioAccountsOf(r.AccountUse, r.accountOrder, r.accountDefaultRouteOrder, r.accountReserves, r.accountCanReauth, r.accountUpdating, r.accountLaunchers, r.ReadAt, r.accountLogins, r.accountSignInChecks)
	out.Accounts.ConnectProviders = panelConnectProvidersFor(runtime.GOOS, runtime.GOARCH)
	out.Accounts.Switching = r.routerSwitching
	out.Accounts.Holds, out.Accounts.HoldsUnread = r.accountHolds, r.accountHoldsUnread
	studioMarkHeld(&out.Accounts)
	studioPlaceAccounts(&out.Accounts, r.AccountUse, studioLoopsRead{unknown: r.accountUnknown, all: r.accountLoopsRead}, r.routerSwitching, r.ReadAt)
	accountOf := map[string]string{}
	basisOf := map[string]string{}
	for _, a := range r.AccountUse {
		for _, lu := range a.Loops {
			if lu.Basis != "unknown" && accountOf[lu.Loop] == "" {
				accountOf[lu.Loop] = studioAccountLabel(a.Label, a.Provider)
				basisOf[lu.Loop] = lu.Basis
			}
		}
	}
	out.Accounts.RouteOrderLoops = studioRouteOrderLoops(r.Loops)
	out.Accounts.DefaultRoutes = r.accountDefaultRoutes
	out.Accounts.DefaultRoutesDiffer = r.accountDefaultRoutesDiffer
	byProvider := map[string][]int{}
	for i, a := range out.Accounts.Items {
		if p := studioCanonicalProvider(a.Provider); p != "" {
			byProvider[p] = append(byProvider[p], i)
		}
	}
	modifiedAccounts := map[int]bool{}
	for _, l := range r.Loops {
		if accountOf[l.Name] != "" || l.Archived != nil || l.Inactive {
			continue
		}
		p := studioCanonicalProvider(l.Provider)
		if p == "" || len(byProvider[p]) != 1 {
			continue
		}
		idx := byProvider[p][0]
		accountOf[l.Name] = out.Accounts.Items[idx].Label
		basisOf[l.Name] = "assumed"
		if !slices.Contains(out.Accounts.Items[idx].Loops, l.Name) {
			out.Accounts.Items[idx].Loops = append(out.Accounts.Items[idx].Loops, l.Name)
			modifiedAccounts[idx] = true
		}
	}
	for idx := range modifiedAccounts {
		sort.Strings(out.Accounts.Items[idx].Loops)
	}
	can := map[string][]string{}
	needs := map[string]bool{}
	for _, n := range r.NeedsYou {
		needs[n.Key] = true
	}
	for _, l := range r.Loops {
		row := studioLoop{Key: l.Key, Name: studioLoopName(l), InternalName: l.Name, Project: studioLoopProject(l, r.Identifiers), NameSource: studioLoopNameSource(l), State: l.State, Phrase: l.Phrase, Reason: l.Detail, NeedsYou: needs[l.Key],
			Provider: l.Provider, ProviderName: studioProviderName(l.Provider), Model: l.Model, Account: accountOf[l.Name], AccountBasis: basisOf[l.Name], AccountNote: studioAccountNote(l, basisOf[l.Name]), CheckedAt: l.LastCheck.At, Supervisor: l.Supervisor,
			Can: studioCan(l.Can), RouteMode: studioLoopRouteMode(l), RouteCan: studioLoopRouteCan(l), Sends: studioSendsOf(l),
			Limits: studioLoopLimitsOf(l), BuildFreshness: studioBuildFreshnessOf(l.BuildFreshness), Assignments: studioAssignmentsOf(l.Assignments),
			Repository: studioLoopRepositoryOf(l, r.Identifiers),
			Inactive:   l.Inactive, Archived: l.Archived != nil, Ignored: l.Archived != nil, SelfResumed: studioSelfResumeOf(l.SelfResumed, r.Identifiers), RouteBilling: l.RouteBilling, Metered: l.Metered,
			Lineage: studioLineageOf(l.Lineage), ContinuedIn: studioContinuedInOf(l.Archived), MigrationReview: studioMigrationReviewOf(l.MigrationReview),
			PermissionHistory: l.PermissionHistory, SessionpipeWake: studioSessionpipeWakeOf(l.SessionpipeWake), CarryOn: studioCarryOnOf(l.carryOn, r.Identifiers)}
		if w := l.Waiting; w != nil && w.Reason != "" {
			row.Reason = w.Reason + l.LimitWait.untold()
		}
		if !row.Archived && !row.Inactive {
			row.AtLimit = studioAtLimitOf(l.atLimit, r.routerSwitching, r.Identifiers)
		}
		if row.NeedsYou {
			row.UnknownError = l.unknownError.shown(r.Identifiers)
			if w := l.Waiting; row.UnknownError != nil && w != nil && strings.HasPrefix(w.Reason, unknownErrorReason) {
				row.Reason = unknownErrorReason
			}
		}
		row.setMove(l.move, r.Identifiers)
		if u := l.UsageBurn; u != nil {
			row.UsageBurn = u.Words
		}
		row.Lanes = studioLanes{Availability: studioLaneAvailability(l.Lanes.Availability), Usage: "not_reported", Items: []studioLane{}, Omitted: l.Lanes.Omitted}
		for i, ln := range l.Lanes.Lanes {
			if i >= studioMaxLanes {
				row.Lanes.Omitted += len(l.Lanes.Lanes) - i
				break
			}
			title := ln.Title
			if title == "" && r.Identifiers {
				title = ln.Loop
			}
			row.Lanes.Items = append(row.Lanes.Items, studioLane{Number: ln.Number, State: ln.State, Phrase: ln.Phrase, Title: title, Reason: studioLaneReason(ln.State, row.Lanes.Availability)})
		}
		can[l.Key] = row.Can
		switch {
		case row.Archived:
			out.Summary.Archived++
		case row.Inactive:
			out.Summary.Inactive++
		default:
			out.Summary.Loops++
			out.Summary.Lanes += len(row.Lanes.Items)
			switch l.State {
			case "supervising":
				out.Summary.Working++
			case "waiting_on_limit":
				out.Summary.AtLimit++
			}
		}
		out.Loops = append(out.Loops, row)
	}
	for _, n := range r.NeedsYou {
		actions := can[n.Key]
		if actions == nil {
			actions = []string{}
		}
		need := studioNeed{Key: n.Key, Loop: n.Loop, Kind: n.Kind, Waiting: n.Waiting, By: n.By, Reason: n.Reason, Since: n.Since, Actions: actions}
		studioNeedNote(&need, n, r.Identifiers)
		out.NeedsYou = append(out.NeedsYou, need)
	}
	out.NeedsYou = append(out.NeedsYou, studioApprovalNeedsFromReport(r)...)
	out.Summary.NeedsYou = len(out.NeedsYou)
	out.ToReview = studioToReviewOf(out.Loops)
	out.Work = buildStudioWork(r, studioNativeLanes{})
	out.Notices = studioNoticesOf(r.Notices, r.Identifiers)
	hasDiskNotice := false
	for _, l := range r.Loops {
		if !archivedLoop(l) && l.DiskSpace != nil {
			hasDiskNotice = true
			break
		}
	}
	if r.Host != nil || hasDiskNotice || len(r.telegramNotices) > 0 {
		hn := buildStudioHostNotice(r.Host, r.Loops, nil, r.ReadAt, r.telegramNotices...)
		out.Host = &hn
	}
	return out
}

func studioLoopRouteMode(l dockLoop) string {
	switch {
	case l.Chain.Standard:
		return "standard"
	case len(l.Chain.Entries) > 1:
		return "own"
	case l.Chain.Availability == "available":
		return "none"
	default:
		return ""
	}
}

func studioLoopRouteCan(l dockLoop) []string {
	if l.Archived != nil || l.State == "archived" {
		return nil
	}
	switch studioLoopRouteMode(l) {
	case "standard":
		return []string{"own"}
	case "own", "none":
		if l.Provider == "claude-code" || l.Provider == "codex" || l.Provider == "bb" {
			return []string{"follow_standard"}
		}
	}
	return nil
}

func studioAccountsOf(uses []accountuse.AccountUse, order []string, defaultRouteOrder bool, reserves map[string]int, canReauth map[string]bool, updating map[string]dockAccountUpdating, launchers map[string]dockLauncher, now time.Time, logins map[string]*accounts.LoginView, checks map[string]*studioSignInCheck) studioAccounts {
	out := studioAccounts{State: "unavailable", DefaultRouteOrder: defaultRouteOrder, Items: []studioAccount{}}
	if uses == nil {
		return out
	}
	ordered := uses
	if len(order) > 0 && len(uses) > 1 {
		rank := make(map[string]int, len(order))
		for i, id := range order {
			rank[id] = i
		}
		accountRank := func(a accountuse.AccountUse) int {
			best := len(order)
			if r, ok := rank[a.Handle]; ok && r < best {
				best = r
			}
			for _, e := range a.Entries {
				if r, ok := rank[e.Handle]; ok && r < best {
					best = r
				}
			}
			return best
		}
		ordered = append([]accountuse.AccountUse(nil), uses...)
		sort.SliceStable(ordered, func(i, j int) bool {
			return accountRank(ordered[i]) < accountRank(ordered[j])
		})
	}
	out.State, out.Complete = "available", true
	for i, a := range ordered {
		if i >= studioMaxAccounts {
			out.Omitted = len(ordered) - i
			out.Complete = false
			break
		}
		reserve := reserves[a.Handle]
		for _, e := range a.Entries {
			if r := reserves[e.Handle]; r > reserve {
				reserve = r
			}
		}
		row := studioAccount{ID: a.Handle, Label: studioAccountLabel(a.Label, a.Provider), Provider: a.Provider, ProviderName: studioProviderName(a.Provider), State: a.QuotaState, Text: a.QuotaText, Freshness: a.Freshness, ObservedAt: a.ReadAt, FailedRefreshAt: a.FailedRefreshAt, FailedRefreshText: a.FailedRefreshText, Loops: []string{}, ReservePercent: reserve, CanReauth: canReauth[a.Handle], DefaultLogin: a.DefaultLogin, Windows: []studioWindow{}}
		for _, lu := range a.Loops {
			if lu.Basis != "unknown" {
				row.Loops = append(row.Loops, lu.Loop)
			}
		}
		if a.Warning != nil {
			row.Warning = a.Warning.Text
		}
		row.Windows = studioWindowsOf(a.Windows, a.QuotaState == "reported")
		row.Updates = studioAccountUpdatesFor(a, updating, canReauth, launchers)
		row.Stale = studioReadingStale(a.ReadAt, row.Updates, now)
		row.Login = logins[a.Handle]
		row.SignInCheck = checks[a.Handle]
		out.Items = append(out.Items, row)
	}
	return out
}

func studioWindowFrom(w accountuse.WindowUse, name string, reported bool) studioWindow {
	sw := studioWindow{Name: name, Kind: w.Kind, ResetsAt: w.ResetsAt, Ended: w.Ended,
		Burn: studioBurn{State: w.Projection.State, Text: w.Projection.Text, PercentPerHour: w.Projection.PercentPerHour, ExhaustsAt: w.Projection.ExhaustsAt, BeforeReset: w.Projection.BeforeReset}}
	if reported {
		used, remaining := w.UsedPercent, w.RemainingPercent
		sw.UsedPercent, sw.RemainingPercent = &used, &remaining
	}
	if sw.Burn.State == "" {
		sw.Burn.State = "unavailable"
	}
	return sw
}

func studioWindowMoreConstrained(a, b accountuse.WindowUse) bool {
	if a.Ended != b.Ended {
		return !a.Ended
	}
	if a.UsedPercent != b.UsedPercent {
		return a.UsedPercent > b.UsedPercent
	}
	if (a.ResetsAt != nil) != (b.ResetsAt != nil) {
		return a.ResetsAt != nil
	}
	if a.ResetsAt != nil && b.ResetsAt != nil && !a.ResetsAt.Equal(*b.ResetsAt) {
		return a.ResetsAt.Before(*b.ResetsAt)
	}
	return false
}

var studioBucketWindows = map[string]string{
	"five_hour":            "5h",
	"seven_day":            "Week",
	"seven_day_oauth_apps": "Apps week",
	"gemini-5h":            "Gemini 5h",
	"gemini-weekly":        "Gemini week",
	"3p-5h":                "Other 5h",
	"3p-weekly":            "Other week",
}

func studioWindowLabel(w accountuse.WindowUse) string {
	if name := accounts.ClaudeWindowModel(w.Bucket); name != "" {
		return name + " week"
	}
	if l, ok := studioBucketWindows[w.Bucket]; ok {
		return l
	}
	switch w.Kind {
	case "five_hour":
		return "5h"
	case "weekly":
		return "Week"
	}
	if w.DurationMinutes != nil && *w.DurationMinutes >= 28*24*60 && *w.DurationMinutes <= 31*24*60 {
		return "Month"
	}
	name := strings.TrimSpace(strings.ReplaceAll(w.Name, "_", " "))
	if name == "" {
		return "Window"
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func studioWindowsOf(windows []accountuse.WindowUse, reported bool) []studioWindow {
	byLabel := map[string]accountuse.WindowUse{}
	var labels []string
	for _, w := range windows {
		label := studioWindowLabel(w)
		prev, ok := byLabel[label]
		if !ok {
			byLabel[label] = w
			labels = append(labels, label)
			continue
		}
		if studioWindowMoreConstrained(w, prev) {
			byLabel[label] = w
		}
	}
	chosen := make([]accountuse.WindowUse, 0, len(labels))
	for _, label := range labels {
		chosen = append(chosen, byLabel[label])
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		return studioWindowMoreConstrained(chosen[i], chosen[j])
	})
	out := []studioWindow{}
	for i, w := range chosen {
		if i >= studioMaxWindows {
			break
		}
		out = append(out, studioWindowFrom(w, studioWindowLabel(w), reported))
	}
	return out
}

type studioSnapshotKind struct{ identifiers, remote bool }

type studioSnapshotCached struct {
	at   time.Time
	body []byte
}

type studioAPI struct {
	activityGate sync.Mutex
	reader       *dockReader
	refresh      time.Duration
	dir          string
	root         *os.Root

	memory          *studioMemory
	ask             *studioAsk
	work            *studioWorkReader
	workForms       studioWorkFormStore
	checkpointForms studioWorkCheckpointFormStore
	skills          *studioSkillSource
	telegramDir     string
	schedules       *studioScheduleSource
	addModels       studioRouteAddModelLists
	pages           http.Handler
	touch           func()

	mu      sync.Mutex
	cache   map[studioSnapshotKind]studioSnapshotCached
	streams int
}

func newStudioAPI(reader *dockReader, refresh time.Duration, dir string) (*studioAPI, error) {
	s := &studioAPI{reader: reader, refresh: refresh, dir: dir, skills: newStudioSkillSource(reader), schedules: newStudioScheduleSource(), cache: map[studioSnapshotKind]studioSnapshotCached{}}
	if dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		s.root = root
	}
	return s, nil
}

func (s *studioAPI) close() {
	if s != nil && s.root != nil {
		_ = s.root.Close()
	}
}

func (s *studioAPI) forget() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cache = map[studioSnapshotKind]studioSnapshotCached{}
	s.mu.Unlock()
}

func (s *studioAPI) snapshot(ctx context.Context) ([]byte, error) {
	return s.snapshotOf(ctx, studioSnapshotKind{remote: true})
}

func (s *studioAPI) snapshotFor(ctx context.Context, identifiers bool) ([]byte, error) {
	return s.snapshotOf(ctx, studioSnapshotKind{identifiers: identifiers})
}

func (s *studioAPI) snapshotOf(ctx context.Context, kind studioSnapshotKind) ([]byte, error) {
	identifiers := kind.identifiers
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.cache = map[studioSnapshotKind]studioSnapshotCached{}
	}
	if c, ok := s.cache[kind]; ok && c.body != nil && time.Since(c.at) < studioCacheFor {
		return c.body, nil
	}
	rctx, cancel := context.WithTimeout(ctx, dockReadTimeout)
	defer cancel()
	report := s.reader.read(rctx, identifiers)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var buf bytes.Buffer
	snap := buildStudioSnapshot(report, dockBuildLabel(version))
	if kind.remote {
		snap = withoutAsLimit(snap)
	}
	snap.Work = buildStudioWork(report, readStudioNativeLanes(s.reader.directory))
	snap.Away = studioAwaySnapshot(identifiers)
	if identifiers {
		snap.Device = deviceName()
	}
	if err := json.NewEncoder(&buf).Encode(snap); err != nil {
		return nil, err
	}
	if buf.Len() > dockMaxResponse {
		return nil, errors.New("studio snapshot exceeds its bound")
	}
	body := buf.Bytes()
	s.cache[kind] = studioSnapshotCached{at: time.Now(), body: body}
	return body, nil
}

func studioSameApartFromReadAt(a, b []byte) bool {
	strip := func(body []byte) []byte {
		var m map[string]json.RawMessage
		if json.Unmarshal(body, &m) != nil {
			return body
		}
		delete(m, "readAt")
		out, _ := json.Marshal(m)
		return out
	}
	return a != nil && b != nil && bytes.Equal(strip(a), strip(b))
}

func studioNonPersonReason(h *panelHandler, session string) string {
	if h == nil || h.changes == nil {
		return ""
	}
	if h.changes.caller != "" || h.changes.supervised || h.changes.menuOrigin {
		return h.changes.nonPersonSessionReason(session)
	}
	if h.state != nil && h.state.filesServed {
		return "this Studio session serves files from a directory, which does not carry person authority; open the built-in Studio from a plain terminal or relaunch LooptenderMenu from Finder"
	}
	return h.changes.nonPersonSessionReason(session)
}

func studioInfoFor(h *panelHandler, session string) studioInfo {
	info := studioInfo{SchemaVersion: studioSchemaVersion, Build: dockBuildLabel(version), Changes: "off"}
	if c := h.changes; c != nil {
		info.Changes = "all"
		if c.controlsOnly {
			info.Changes = "controls"
		}
		info.Person = c.isPersonStudioSession(session)
		info.Presence = info.Person && c.presenceVerifier().Available() == nil
		info.Form = c.prepareValue(session)
		if !info.Person {
			info.NonPersonReason = studioNonPersonReason(h, session)
		}
	}
	if h.terminal != nil {
		if studioAskPerson(h, session) {
			info.Form = h.terminal.formValue(session)
			info.Ask = h.studio.ask.info(true)
		} else {
			info.AskUnavailableReason = "Ask is not available because " + h.terminal.askRefusal()
		}
	} else if h.studio != nil {
		info.Ask = h.studio.ask.info(studioAskPerson(h, session))
		if info.Ask == nil && h.studio.ask != nil {
			if reason := studioNonPersonReason(h, session); reason != "" {
				info.AskUnavailableReason = "Ask is not available because " + reason
			} else if h.changes == nil {
				info.AskUnavailableReason = "Ask is not available in a read-only panel; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
			}
		}
	}
	return info
}

func (s *studioAPI) serveGet(w http.ResponseWriter, r *http.Request, h *panelHandler, rest, session string) bool {
	switch {
	case rest == studioAPIPrefix:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(studioInfoFor(h, session))
	case rest == studioSnapshotPath:
		body, err := s.snapshotFor(r.Context(), r.URL.Query().Get("identifiers") == "1")
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	case rest == studioActivityPath:
		s.serveDeviceActivity(w, r, h.page.deliveryOps().load)
	case rest == studioEventsPath:
		s.serveEvents(w, r, h.state.touch)
	case rest == studioSettingsPath:
		s.serveSettingsGet(w, r, h, session)
	case rest == studioApprovalsPath:
		s.serveApprovalsGet(w, r, h, session)
	case rest == studioAwayPath:
		s.serveAway(w, r, h, session)
	case rest == "studio":
		http.Redirect(w, r, "studio/", http.StatusFound)
	case strings.HasPrefix(rest, studioPagePrefix) && s.root == nil && s.pages != nil:
		s.serveEmbedded(w, r, rest)
	case strings.HasPrefix(rest, studioPagePrefix):
		s.servePage(w, r, strings.TrimPrefix(rest, studioPagePrefix))
	case isStudioAskPath(rest):
		s.ask.serveGet(w, r, h, rest, session)
	case s.serveMemory(w, r, rest):
	case h.page.serveStudioLoopDiagnostics(w, r, rest):
	case s.serveWork(w, r, h, session, rest, false):
	case s.serveSkills(w, r, rest, h, session):
	case rest == studioSchedulesPath:
		s.serveSchedules(w, r, true)
	case rest == studioScheduleAddOptions:
		var changes *panelChanges
		if h != nil {
			changes = h.changes
		}
		changes.serveStudioScheduleAddOptions(w, r, session)
	case rest == studioLimitsSetupPath:
		var changes *panelChanges
		if h != nil {
			changes = h.changes
		}
		changes.serveLimitsSetupRead(w, r, session)
	case rest == studioLimitsPlanPath:
		s.serveLimitsPlan(w, r, true)
	case rest == studioRoutesPath:
		s.serveRoutes(w, r, true)
	case rest == studioRoutesPreviewPath:
		s.serveRoutesPreview(w, r, true)
	default:
		return false
	}
	return true
}

func (s *studioAPI) serveEvents(w http.ResponseWriter, r *http.Request, touch func()) {
	if r.Method != http.MethodGet {
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.streams >= studioMaxStreams {
		s.mu.Unlock()
		http.Error(w, "too many open streams", http.StatusServiceUnavailable)
		return
	}
	s.streams++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.streams--
		s.mu.Unlock()
	}()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(2 * studioKeepAlive))
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, "retry: 5000\n\n"); err != nil {
		return
	}
	ctx := r.Context()
	identifiers := r.URL.Query().Get("identifiers") == "1"
	deadline := func() { _ = rc.SetWriteDeadline(time.Now().Add(2 * studioKeepAlive)) }
	var last []byte
	send := func() bool {
		body, err := s.snapshotFor(ctx, identifiers)
		if err != nil {
			return ctx.Err() == nil
		}
		if studioSameApartFromReadAt(last, body) {
			return true
		}
		last = body
		deadline()
		if _, err := fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", bytes.TrimRight(body, "\n")); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send() {
		return
	}
	read := time.NewTicker(s.refresh)
	defer read.Stop()
	alive := time.NewTicker(studioKeepAlive)
	defer alive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-read.C:
			touch()
			if !send() {
				return
			}
		case <-alive.C:
			deadline()
			if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

func (s *studioAPI) servePage(w http.ResponseWriter, r *http.Request, name string) {
	if s.root == nil {
		http.Error(w, "Looptender Studio is not installed in this panel. Start the panel with --studio-dir.", http.StatusNotFound)
		return
	}
	clean := path.Clean("/" + name)[1:]
	if clean == "" {
		clean = "index.html"
	}
	for _, part := range strings.Split(clean, "/") {
		if strings.HasPrefix(part, ".") {
			http.NotFound(w, r)
			return
		}
	}
	f, err := s.root.Open(clean)
	if err == nil {
		if st, serr := f.Stat(); serr == nil && st.IsDir() {
			_ = f.Close()
			clean = path.Join(clean, "index.html")
			f, err = s.root.Open(clean)
		}
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "unavailable", http.StatusForbidden)
		}
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(clean))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func studioChangePath(r *http.Request, rest string) (string, bool) {
	tail := strings.TrimPrefix(rest, studioLoopsPrefix)
	key, step, ok := strings.Cut(tail, "/")
	if !ok || !(panelKeyPattern.MatchString(key) || key == panelGroupKey) || (step != "prepare" && step != "confirm") {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, panelMaxBody+1))
	if err != nil || len(body) > panelMaxBody {
		return "", false
	}
	var req struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(body, &req) != nil {
		return "", false
	}
	if key == panelGroupKey {
		if !panelGroupActions[req.Action] {
			return "", false
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		return panelChangesPrefix + panelGroupKey + "/" + step, true
	}
	if mapped, ok := studioActionAlias[req.Action]; ok || studioArchiveAction[req.Action] {
		var strict struct {
			Action string `json:"action"`
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if dec.Decode(&strict) != nil || dec.Decode(&struct{}{}) != io.EOF {
			return "", false
		}
		target := req.Action
		if ok {
			target = mapped
		}
		rewritten, err := json.Marshal(struct {
			Action string `json:"action"`
		}{Action: target})
		if err != nil {
			return "", false
		}
		r.Body = io.NopCloser(bytes.NewReader(rewritten))
		return studioLoopArchivePrefix + key + "/" + step, true
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if studioAction[req.Action] {
		return panelChangesPrefix + key + "/" + step, true
	}
	if studioLoopRouteAction[req.Action] {
		return studioLoopRoutesPrefix + key + "/" + step, true
	}
	if req.Action == studioMoveAction || req.Action == studioMoveToAction || req.Action == studioMoveToOptionsAction || req.Action == studioRenewPersonMovesAction {
		return studioLoopMovePrefix + key + "/" + step, true
	}
	if studioOpenActions[req.Action] {
		return studioLoopOpenPrefix + key + "/" + step, true
	}
	return "", false
}
