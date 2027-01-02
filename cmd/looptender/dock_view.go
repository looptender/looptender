package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/routeplan"
	"github.com/looptender/looptender/internal/state"
)

const (
	dockSchemaVersion = 1
	dockMaxLoops      = registry.MaxEntries
	dockMaxNote       = 280
	dockMaxWindows    = 4
	dockMaxIssues     = 8
	dockMaxText       = 120
	dockMaxChain      = 8
	dockMaxRoutes     = 64
	dockMaxRouteLoops = 16
)

type dockReport struct {
	AccountsReference          string                   `json:"accountsReference,omitempty"`
	SelectedAccounts           int                      `json:"selectedAccounts,omitempty"`
	Accounts                   *accounts.View           `json:"accounts,omitempty"`
	AccountUses                []dockAccountUse         `json:"accountUses,omitempty"`
	AccountUsesOmitted         int                      `json:"accountUsesOmitted,omitempty"`
	AccountUse                 []accountuse.AccountUse  `json:"accountUse,omitempty"`
	SharedAccountNeeds         []dockSharedAccountNeed  `json:"sharedAccountNeeds,omitempty"`
	SchemaVersion              int                      `json:"schemaVersion"`
	ReadOnly                   bool                     `json:"readOnly"`
	ReadAt                     time.Time                `json:"readAt"`
	RefreshSeconds             int                      `json:"refreshSeconds"`
	StaleAfterSeconds          int                      `json:"staleAfterSeconds"`
	Identifiers                bool                     `json:"identifiers"`
	Registry                   dockRegistry             `json:"registry"`
	OldestUsageAgeSeconds      *int64                   `json:"oldestUsageAgeSeconds,omitempty"`
	Complete                   bool                     `json:"complete"`
	AllClear                   bool                     `json:"allClear"`
	Unread                     int                      `json:"unread"`
	NeedsYou                   []dockNeed               `json:"needsYou"`
	HandoffRequests            []dockHandoffRequest     `json:"handoffRequests,omitempty"`
	LaneDisk                   *dockLaneDisk            `json:"laneDisk,omitempty"`
	LocalEnrollRequests        []dockLocalEnrollRequest `json:"localEnrollRequests,omitempty"`
	NeedsLine                  string                   `json:"needsLine"`
	Lede                       string                   `json:"lede"`
	Worth                      []dockWorth              `json:"worth"`
	Volumes                    []dockVolume             `json:"volumes,omitempty"`
	Notices                    []panelNotice            `json:"notices"`
	Notify                     *notifyState             `json:"notify,omitempty"`
	MenuLogin                  *menuLoginState          `json:"menuLogin,omitempty"`
	Host                       *hostStatus              `json:"host,omitempty"`
	Loops                      []dockLoop               `json:"loops"`
	Archived                   int                      `json:"archived"`
	Inactive                   int                      `json:"inactive,omitempty"`
	Routes                     []dockRoute              `json:"routes"`
	RoutesOmitted              int                      `json:"routesOmitted"`
	RoutesSummary              dockRoutesLine           `json:"routesSummary"`
	RouteLadder                *routeplan.PlanResult    `json:"routeLadder,omitempty"`
	Versions                   *dockVersions            `json:"versions,omitempty"`
	BuildFreshness             *buildFreshnessSummary   `json:"buildFreshness,omitempty"`
	UsagePicker                string                   `json:"usagePicker"`
	Router                     *routerSummary           `json:"router,omitempty"`
	usage                      dockUsagePage
	accountOrder               []string
	accountUnknown             []accountuse.LoopUse
	accountLoopsRead           bool
	accountDefaultRouteOrder   bool
	accountDefaultRoutes       []studioDefaultRoute
	accountDefaultRoutesDiffer bool
	accountReserves            map[string]int
	accountCanReauth           map[string]bool
	accountLogins              map[string]*accounts.LoginView
	accountSignInChecks        map[string]*studioSignInCheck
	accountHolds               []studioAccountHold
	accountHoldsUnread         bool
	accountUpdating            map[string]dockAccountUpdating
	routerSwitching            *studioSwitching
	telegramNotices            []panelNotice
	accountLaunchers           map[string]dockLauncher
}

type dockRoutesLine struct {
	Count   int    `json:"count"`
	InUse   int    `json:"inUse"`
	Trouble int    `json:"trouble"`
	First   string `json:"first,omitempty"`
	Picker  string `json:"picker"`
	Total   string `json:"total"`
	InUseT  string `json:"inUseText"`
	Problem string `json:"problem"`
}

type dockWorth struct {
	Key   string   `json:"key"`
	Loop  string   `json:"loop"`
	State string   `json:"state"`
	Text  dockText `json:"text"`
}

type dockRegistry struct {
	Availability string `json:"availability"`
	Count        int    `json:"count"`
	Omitted      int    `json:"omitted"`
}

type dockNeed struct {
	Kind          string     `json:"kind"`
	Waiting       string     `json:"waiting"`
	By            string     `json:"by"`
	Key           string     `json:"key"`
	Loop          string     `json:"loop"`
	Reason        string     `json:"reason"`
	Note          string     `json:"note,omitempty"`
	NoteMasked    bool       `json:"noteMasked,omitempty"`
	MaskedNote    string     `json:"maskedNote,omitempty"`
	NoteWithheld  bool       `json:"noteWithheld,omitempty"`
	Since         *time.Time `json:"since,omitempty"`
	SinceEvidence string     `json:"sinceEvidence,omitempty"`
	WaitedSeconds *int64     `json:"waitedSeconds,omitempty"`
	Waited        string     `json:"waited"`
	Action        string     `json:"action"`
	Resume        string     `json:"resume,omitempty"`
}

type dockLoop struct {
	ActivityAt        *time.Time             `json:"activityAt,omitempty"`
	Key               string                 `json:"key"`
	Name              string                 `json:"name"`
	DiskSpace         *dockDiskSpace         `json:"diskSpace,omitempty"`
	LoopArg           string                 `json:"loopArg,omitempty"`
	State             string                 `json:"state"`
	Phrase            string                 `json:"phrase"`
	Detail            string                 `json:"detail"`
	PickerState       string                 `json:"pickerState"`
	Waiting           *dockWaiting           `json:"waiting,omitempty"`
	Supervisor        string                 `json:"supervisor"`
	Evidence          string                 `json:"evidence"`
	CurrentRoute      dockTarget             `json:"currentRoute"`
	Away              *dockAway              `json:"away,omitempty"`
	Decision          dockDecision           `json:"decision"`
	Hold              dockHoldState          `json:"hold"`
	Device            dockDevice             `json:"device"`
	Lanes             dockLanes              `json:"lanes"`
	Events            dockEvents             `json:"events"`
	Children          dockChildren           `json:"children"`
	LastCheck         dockCheck              `json:"lastCheck"`
	NextCheck         dockNext               `json:"nextCheck"`
	Fallbacks         dockFallbacks          `json:"fallbacks"`
	Chain             dockChain              `json:"chain"`
	Limits            []dockLimit            `json:"limits"`
	LimitWait         *dockLimitWait         `json:"limitWait,omitempty"`
	UsageLimit        *usageLimitStatus      `json:"-"`
	RouteAccount      *observedAccount       `json:"-"`
	Issues            []string               `json:"issues"`
	Identifiers       *dockIdentifiers       `json:"identifiers,omitempty"`
	NoProgress        *noProgressView        `json:"noProgress,omitempty"`
	ModelStep         *modelStepView         `json:"-"`
	FormatChanges     []state.FormatChange   `json:"-"`
	QuietLoop         *quietLoopOut          `json:"-"`
	ModelSwitch       *modelSwitchView       `json:"-"`
	UsageBurn         *usageBurnView         `json:"usageBurn,omitempty"`
	MigrationReview   dockMigrationReview    `json:"migrationReview"`
	Assignments       dockAssignments        `json:"assignments"`
	Refusals          *refusalStatus         `json:"refusals,omitempty"`
	Claims            []claimView            `json:"claims,omitempty"`
	Provider          string                 `json:"provider,omitempty"`
	Model             string                 `json:"model,omitempty"`
	ReviewLevel       string                 `json:"reviewLevel,omitempty"`
	Moved             *clientMoved           `json:"moved,omitempty"`
	Build             dockBuild              `json:"build"`
	WakePolicy        dockText               `json:"wakePolicy,omitempty"`
	AlsoWaiting       string                 `json:"alsoWaiting,omitempty"`
	SelfResumed       *selfResumeView        `json:"selfResumed,omitempty"`
	CheckedBy         dockCheckedBy          `json:"checkedBy"`
	Versions          dockLoopVersions       `json:"versions"`
	BuildFreshness    *buildFreshness        `json:"buildFreshness,omitempty"`
	BuildChange       *dockBuildChange       `json:"buildChange,omitempty"`
	Can               []string               `json:"can"`
	Observed          bool                   `json:"observed,omitempty"`
	ObservedWakes     bool                   `json:"observedWakes,omitempty"`
	ObservedNote      string                 `json:"observedNote,omitempty"`
	PermissionHistory string                 `json:"permissionHistory,omitempty"`
	SessionpipeWake   *sessionpipeWakeStatus `json:"sessionpipeWake,omitempty"`
	carryOn           *carryOnStep
	Archived          *archiveView       `json:"archived,omitempty"`
	ArchiveLapsed     *archiveView       `json:"archiveLapsed,omitempty"`
	Inactive          bool               `json:"inactive,omitempty"`
	Naming            *loopNaming        `json:"naming,omitempty"`
	Wait              *waitView          `json:"wait,omitempty"`
	Lineage           *listLineage       `json:"lineage,omitempty"`
	LanesFailed       string             `json:"lanesFailed,omitempty"`
	LanesRunning      int                `json:"lanesRunning,omitempty"`
	Cortex            *dockCortexView    `json:"cortex,omitempty"`
	Timing            *dockTimingView    `json:"timing,omitempty"`
	BillingLeftOut    []skippedRoute     `json:"billingLeftOut,omitempty"`
	FirstRouteBilling *firstRouteBilling `json:"firstRouteBilling,omitempty"`
	RouteBilling      []routeBasis       `json:"routeBilling,omitempty"`
	Metered           *meteredStatus     `json:"metered,omitempty"`
	repositories      []string
	nativeLanes       int
	nativeUnsure      bool
	atLimit           *atLimitFacts
	unknownError      *studioUnknownError
	move              *studioLoopMove
	repoSlug          string
	contextLimit      *studioLoopLimit
	heldProvider      string
	heldAccount       string
}

type dockCortexView struct {
	Slug         string    `json:"slug,omitempty"`
	State        string    `json:"state"`
	LinkedCount  int       `json:"linkedCount,omitempty"`
	DriftedCount int       `json:"driftedCount,omitempty"`
	TargetCount  int       `json:"targetCount,omitempty"`
	ChangedAt    time.Time `json:"changedAt,omitzero"`
}

type dockTarget struct {
	Availability string `json:"availability"`
	Role         string `json:"role,omitempty"`
	Name         string `json:"name,omitempty"`
	Tool         string `json:"tool,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
}

type dockChildren struct {
	Availability string     `json:"availability"`
	Holding      bool       `json:"holding"`
	Working      int        `json:"working"`
	Stuck        int        `json:"stuck"`
	Failed       int        `json:"failed"`
	CheckedAt    *time.Time `json:"checkedAt,omitempty"`
	AgeSeconds   *int64     `json:"ageSeconds,omitempty"`
	Phrase       string     `json:"phrase"`
}

type dockCheck struct {
	Availability string     `json:"availability"`
	At           *time.Time `json:"at,omitempty"`
	AgeSeconds   *int64     `json:"ageSeconds,omitempty"`
	Phrase       string     `json:"phrase"`
	FailedInRow  int        `json:"failedInRow,omitempty"`
	Text         string     `json:"text"`
	Failed       string     `json:"failed,omitempty"`
}

type dockNext struct {
	Availability string     `json:"availability"`
	At           *time.Time `json:"at,omitempty"`
	Phrase       string     `json:"phrase"`
	Detail       string     `json:"detail,omitempty"`
	Text         dockText   `json:"text,omitempty"`
}

type dockFallbacks struct {
	Availability string `json:"availability"`
	Ready        int    `json:"ready"`
	Eligible     int    `json:"eligible"`
	Needed       int    `json:"needed"`
	Enough       bool   `json:"enough"`
	Phrase       string `json:"phrase"`
}

type dockUsageTarget struct {
	Availability    string            `json:"availability"`
	ObservedAt      *time.Time        `json:"observedAt,omitempty"`
	AgeSeconds      *int64            `json:"ageSeconds,omitempty"`
	Windows         []dockUsageWindow `json:"windows"`
	Omitted         int               `json:"omitted,omitempty"`
	Old             bool              `json:"old,omitempty"`
	NeedsPerson     bool              `json:"needsPerson,omitempty"`
	AgeNote         string            `json:"ageNote,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	FromAnotherLoop bool              `json:"fromAnotherLoop,omitempty"`
	ReadLine        string            `json:"readLine"`
	UsedUp          dockText          `json:"usedUp,omitempty"`
	ReadingsNote    string            `json:"readingsNote,omitempty"`
}

type dockUsageWindow struct {
	Name        string     `json:"name"`
	UsedPercent int        `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
	Stale       bool       `json:"stale"`
	Reset       dockText   `json:"reset,omitempty"`
	Projection  dockText   `json:"projection,omitempty"`
}

type dockLimit struct {
	Label   string   `json:"label"`
	Phrase  string   `json:"phrase"`
	Text    dockText `json:"text"`
	Used    *int64   `json:"used,omitempty"`
	Max     *int64   `json:"max,omitempty"`
	Reached bool     `json:"reached"`
	Unknown bool     `json:"unknown,omitempty"`
	Effect  string   `json:"effect,omitempty"`
}

type dockLimitWait struct {
	ResetsAt      *time.Time `json:"resetsAt,omitempty"`
	Passed        bool       `json:"passed"`
	Text          dockText   `json:"text"`
	Reason        string     `json:"reason,omitempty"`
	Told          string     `json:"told"`
	AfterDeadline bool       `json:"afterDeadline,omitempty"`
	Note          dockText   `json:"note,omitempty"`
}

type dockIdentifiers struct {
	RegistrationID string `json:"registrationId"`
	Thread         string `json:"thread,omitempty"`
}

type dockChain struct {
	Availability string           `json:"availability"`
	HandoffOn    []string         `json:"handoffOn"`
	How          string           `json:"how"`
	Brief        string           `json:"brief"`
	Short        bool             `json:"short"`
	Entries      []dockChainEntry `json:"entries"`
	Omitted      int              `json:"omitted"`
	More         string           `json:"more,omitempty"`
	Standard     bool             `json:"standard,omitempty"`
}

type dockChainEntry struct {
	Position        int                    `json:"position"`
	ID              string                 `json:"id,omitempty"`
	Route           string                 `json:"route"`
	Account         string                 `json:"account,omitempty"`
	Tool            string                 `json:"tool,omitempty"`
	Provider        string                 `json:"provider,omitempty"`
	Model           string                 `json:"model,omitempty"`
	Effort          string                 `json:"effort,omitempty"`
	Enter           string                 `json:"enter"`
	Source          string                 `json:"source"`
	Current         bool                   `json:"current"`
	InUse           bool                   `json:"inUse"`
	Use             string                 `json:"use,omitempty"`
	Disabled        bool                   `json:"disabled,omitempty"`
	Readiness       string                 `json:"readiness"`
	Phrase          string                 `json:"phrase"`
	Title           string                 `json:"title"`
	TitleAccount    string                 `json:"titleAccount,omitempty"`
	Meta            []string               `json:"meta"`
	Named           string                 `json:"named,omitempty"`
	Notes           []dockNote             `json:"notes"`
	After           []string               `json:"after"`
	ProbedAt        *time.Time             `json:"probedAt,omitempty"`
	ProbeAge        *int64                 `json:"probeAgeSeconds,omitempty"`
	Usage           dockUsageTarget        `json:"usage"`
	CatalogAccount  *accounts.RouteAccount `json:"catalogAccount,omitempty"`
	ObservedAccount *observedAccount       `json:"observedAccount,omitempty"`
	acct            dockAccountFacts
	identity        string
	probeOK         bool
	probeClass      string
}

type dockRoute struct {
	Key             string          `json:"key"`
	Provider        string          `json:"provider,omitempty"`
	Account         string          `json:"account,omitempty"`
	Model           string          `json:"model,omitempty"`
	Effort          string          `json:"effort,omitempty"`
	Tool            string          `json:"tool,omitempty"`
	Title           string          `json:"title"`
	TitleAccount    string          `json:"titleAccount,omitempty"`
	Meta            []string        `json:"meta"`
	Readiness       string          `json:"readiness"`
	Phrase          string          `json:"phrase"`
	ProbeAge        *int64          `json:"probeAgeSeconds,omitempty"`
	Usage           dockUsageTarget `json:"usage"`
	Notes           []dockNote      `json:"notes"`
	UseText         string          `json:"useText,omitempty"`
	RunningNow      []dockRouteLoop `json:"runningNow"`
	RecordedFor     []dockRouteLoop `json:"recordedFor"`
	Standby         []dockStandby   `json:"standby"`
	Unknown         []dockStandby   `json:"unknown"`
	Omitted         int             `json:"omitted"`
	More            string          `json:"more,omitempty"`
	LeftBy          []dockDeparture `json:"leftBy"`
	Attention       string          `json:"attention,omitempty"`
	Lanes           string          `json:"lanes"`
	identity        string
	probeClass      string
	probeAt         *time.Time
	probeOK         bool
	probeFromActive bool
}

type dockRouteLoop struct {
	Key      string `json:"key"`
	Loop     string `json:"loop"`
	State    string `json:"state"`
	Phrase   string `json:"phrase"`
	Position int    `json:"position"`
	Working  int    `json:"lanesWorking"`
	Line     string `json:"line"`
}

type dockStandby struct {
	Label string          `json:"label"`
	Loops []dockRouteLoop `json:"loops"`
}

func dockRouteKey(provider, account, model, effort, tool, usageIdentity string) string {
	h := sha256.Sum256([]byte(strings.Join([]string{"keepgoing-dock-route", provider, account, model, effort, tool, usageIdentity}, "\x00")))
	return "r" + hex.EncodeToString(h[:6])
}

func dockRouteTitle(tool, model string) string {
	switch {
	case model != "":
		return model
	case tool == "BB thread":
		return "BB thread · model not configured"
	case tool != "":
		return tool + " · default model"
	}
	return "Model not configured"
}

func dockTitleAccount(title, account, provider string) string {
	if account == "" || account == provider {
		return ""
	}
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), dockNotAlnum) {
		words[w] = true
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(account), dockNotAlnum) {
		if words[w] {
			return ""
		}
	}
	return account
}

func dockNotAlnum(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }

var dockEnterWords = map[string]string{
	"same_conversation": "continues in the same conversation", "other_conversation": "moves to another conversation",
	"new_conversation": "starts a new conversation", "headless": "runs without a window", "command": "runs a command",
}

func dockRouteMeta(tool, model, account, provider, effort, enter string) []string {
	out := []string{}
	if model != "" && tool != "" {
		out = append(out, tool)
	}
	if account != "" {
		out = append(out, "account group "+account)
	}
	if provider != "" && provider != account {
		out = append(out, "provider "+provider)
	}
	if effort != "" {
		out = append(out, "effort "+effort)
	} else {
		out = append(out, "effort not configured")
	}
	if w := dockEnterWords[enter]; w != "" {
		out = append(out, w)
	}
	return out
}

const dockMaxUsageLimitAge = 7 * 24 * time.Hour

func dockLoopInactive(l dockLoop) bool {
	if l.Archived != nil {
		return true
	}
	switch l.State {
	case "stopped", "finished", "off":
		return true
	}
	return false
}

func dockLatestEndedReset(u dockUsageTarget) time.Time {
	if u.Availability != "stale" || len(u.Windows) == 0 {
		return time.Time{}
	}
	var latest time.Time
	for _, w := range u.Windows {
		if !w.Stale || w.ResetsAt == nil {
			return time.Time{}
		}
		if w.ResetsAt.After(latest) {
			latest = *w.ResetsAt
		}
	}
	return latest
}

func dockUsageWindowEndedBefore(u dockUsageTarget, eventAt *time.Time) bool {
	latest := dockLatestEndedReset(u)
	if latest.IsZero() {
		return false
	}
	return eventAt == nil || !eventAt.After(latest)
}

func dockRateLimitExpired(probeAt time.Time, u dockUsageTarget, now time.Time, fromActiveLoop bool, staleAfter time.Duration) (bool, string) {
	if dockUsageWindowEndedBefore(u, &probeAt) {
		return true, "that window has ended"
	}
	if u.Availability == "available" {
		return false, ""
	}
	if !probeAt.IsZero() && now.Sub(probeAt) > dockMaxUsageLimitAge {
		return true, "that limit window may have ended"
	}
	if !fromActiveLoop && staleAfter > 0 && !probeAt.IsZero() && now.Sub(probeAt) > staleAfter {
		return true, "that limit is from a loop that is no longer running"
	}
	return false, ""
}

func dockDepartureExpired(d dockDeparture, u dockUsageTarget, probeOK bool, probeAt *time.Time, now time.Time, staleAfter time.Duration) (bool, string) {
	if d.How != dockLeftLimit || d.ResetPassed {
		return false, ""
	}
	if probeOK && probeAt != nil && (d.At == nil || probeAt.After(*d.At)) {
		return true, "A later test passed."
	}
	if d.ResetsAt != nil || d.ResetFar {
		return false, ""
	}
	if dockUsageWindowEndedBefore(u, d.At) {
		return true, "That limit window has since ended."
	}
	if d.At != nil && now.Sub(*d.At) > dockMaxUsageLimitAge {
		return true, "That limit window may have ended."
	}
	if d.loopInactive && staleAfter > 0 && (d.At == nil || now.Sub(*d.At) > staleAfter) {
		return true, "The loop is no longer running."
	}
	return false, ""
}

func dockRoutes(loops []dockLoop, now time.Time) ([]dockRoute, int) {
	return dockRoutesWithStale(loops, now, defaultStaleAfter)
}

func dockRoutesWithStale(loops []dockLoop, now time.Time, staleAfter time.Duration) ([]dockRoute, int) {
	index := map[string]int{}
	routes := []dockRoute{}
	omitted := 0
	type standby struct{ by map[int][]dockRouteLoop }
	stand, unknown := map[int]*standby{}, map[int]*standby{}
	add := func(m map[int]*standby, i, pos int, ref dockRouteLoop) {
		if m[i] == nil {
			m[i] = &standby{by: map[int][]dockRouteLoop{}}
		}
		m[i].by[pos] = append(m[i].by[pos], ref)
	}
	for _, l := range loops {
		inactive := dockLoopInactive(l)
		for _, e := range l.Chain.Entries {
			i, ok := index[e.Route]
			if !ok {
				i = len(routes)
				index[e.Route] = i
				routes = append(routes, dockRoute{Key: e.Route, Provider: e.Provider, Account: e.Account, Model: e.Model, Effort: e.Effort, Tool: e.Tool,
					Title: e.Title, TitleAccount: e.TitleAccount, Meta: dockRouteMeta(e.Tool, e.Model, e.Account, e.Provider, e.Effort, ""),
					Readiness: "unknown", Phrase: "Unknown", Usage: dockUsageTarget{Availability: "unavailable", Windows: []dockUsageWindow{}, ReadLine: "No usage reading"},
					Notes: []dockNote{}, RunningNow: []dockRouteLoop{}, RecordedFor: []dockRouteLoop{}, Standby: []dockStandby{}, Unknown: []dockStandby{},
					LeftBy: []dockDeparture{}, Lanes: "unknown", identity: e.identity})
			}
			n := &routes[i]
			if n.identity == "" {
				n.identity = e.identity
			}
			switch {
			case e.ProbeAge != nil && (n.ProbeAge == nil || *e.ProbeAge < *n.ProbeAge) && e.Readiness != "current":
				n.Readiness, n.Phrase, n.ProbeAge = e.Readiness, e.Phrase, e.ProbeAge
				n.probeClass, n.probeAt, n.probeOK, n.probeFromActive = e.probeClass, e.ProbedAt, e.probeOK, !inactive
			case e.ProbeAge != nil && n.ProbeAge != nil && *e.ProbeAge == *n.ProbeAge && e.Readiness == n.Readiness && !inactive:
				n.probeFromActive = true
			case e.Position > 0 && n.ProbeAge == nil && n.Readiness == "unknown" && e.Readiness != "current":
				n.Readiness, n.Phrase = e.Readiness, e.Phrase
			}
			if u := e.Usage; u.AgeSeconds != nil && (n.Usage.AgeSeconds == nil || *u.AgeSeconds < *n.Usage.AgeSeconds) {
				n.Usage = u
				n.Usage.FromAnotherLoop = false
				n.Usage.ReadLine = "Usage read " + dockAgo(now, *u.ObservedAt)
			}
			if a := l.Away; a != nil {
				for _, d := range a.Departures {
					if d.Position == e.Position {
						d.Others, d.loop, d.key, d.loopInactive = a.departureText(d, l.Name, now), l.Name, l.Key, inactive
						n.LeftBy = append(n.LeftBy, d)
					}
				}
			}
			ref := dockRouteLoop{Key: l.Key, Loop: l.Name, State: l.State, Phrase: l.Phrase, Position: e.Position, Line: l.Phrase}
			var list *[]dockRouteLoop
			switch {
			case l.CurrentRoute.Availability != "known":
				add(unknown, i, e.Position, ref)
				continue
			case e.InUse:
				list = &n.RunningNow
				if l.Children.Availability == "current" && l.Children.Working > 0 {
					ref.Working = l.Children.Working
					ref.Line += " · " + dockPlural(ref.Working, "lane", "lanes") + " working"
				}
			case e.Current:
				list = &n.RecordedFor
			default:
				add(stand, i, e.Position, ref)
				continue
			}
			if len(*list) >= dockMaxRouteLoops {
				n.Omitted++
				continue
			}
			*list = append(*list, ref)
		}
	}
	group := func(m *standby, r *dockRoute) []dockStandby {
		out := []dockStandby{}
		if m == nil {
			return out
		}
		positions := make([]int, 0, len(m.by))
		for p := range m.by {
			positions = append(positions, p)
		}
		sort.Ints(positions)
		for _, p := range positions {
			loops := m.by[p]
			if len(loops) > dockMaxRouteLoops {
				r.Omitted += len(loops) - dockMaxRouteLoops
				loops = loops[:dockMaxRouteLoops]
			}
			out = append(out, dockStandby{Label: dockCapital(dockOrdinal(p+1)) + " choice for", Loops: loops})
		}
		return out
	}
	for i := range routes {
		r := &routes[i]
		if r.Readiness == "not_ready" && r.probeClass == "rate_limit" && r.probeAt != nil {
			if expired, note := dockRateLimitExpired(*r.probeAt, r.Usage, now, r.probeFromActive, staleAfter); expired {
				r.Readiness = "unknown"
				r.Phrase = dockProbePhrase(false, "rate_limit", dockAgo(now, *r.probeAt)) + "; " + note
			}
		}
		for k := range r.LeftBy {
			d := &r.LeftBy[k]
			if d.atLimit() {
				if expired, note := dockDepartureExpired(*d, r.Usage, r.probeOK, r.probeAt, now, staleAfter); expired {
					d.expired = true
					if note != "" && d.expiredNote == "" {
						d.expiredNote = note
						d.Others = txt(d.Others, " "+note)
					}
				}
			}
		}
		r.Standby, r.Unknown = group(stand[i], r), group(unknown[i], r)
		if n := len(r.RunningNow); n > 0 {
			r.UseText = dockPlural(n, "loop on it now", "loops on it now")
		}
		sort.SliceStable(r.LeftBy, func(a, b int) bool {
			x, y := r.LeftBy[a], r.LeftBy[b]
			if x.atLimit() != y.atLimit() {
				return x.atLimit()
			}
			return x.At != nil && (y.At == nil || x.At.After(*y.At))
		})
		if len(r.LeftBy) > dockMaxRouteLoops {
			r.Omitted += len(r.LeftBy) - dockMaxRouteLoops
			r.LeftBy = r.LeftBy[:dockMaxRouteLoops]
		}
		if r.Omitted > 0 {
			r.More = dockPlural(r.Omitted, "more loop is", "more loops are") + " not listed."
		}
		for _, d := range r.LeftBy {
			tone := "plain"
			if d.atLimit() {
				tone = "limit"
			}
			r.Notes = append(r.Notes, dockNote{Tone: tone, Text: d.Others})
		}
		if len(r.LeftBy) == 0 || !anyAtLimit(r.LeftBy) {
			if u := r.Usage.UsedUp; len(u) > 0 {
				r.Notes = append(r.Notes, dockNote{Tone: "limit", Text: u})
			}
		}
	}
	for i := range routes {
		var best *dockDeparture
		bestRoute := 0
		for j := range routes {
			if i == j || routes[i].identity == "" || routes[i].identity != routes[j].identity {
				continue
			}
			for k := range routes[j].LeftBy {
				d := &routes[j].LeftBy[k]
				if !d.atLimit() {
					continue
				}
				if best == nil || (d.ResetsAt != nil && (best.ResetsAt == nil || d.ResetsAt.After(*best.ResetsAt))) {
					best, bestRoute = d, j
				}
			}
		}
		if best != nil {
			s := txt("Shares its account with a route where " + best.loop + " hit a usage limit")
			if best.At != nil {
				s = txt(s, " on ", tm(*best.At, "date"))
			}
			usage := routes[i].Usage
			if usage.Availability == "unavailable" {
				usage = routes[bestRoute].Usage
			}
			s = dockLimitReset(s, *best, usage, "date")
			s = txt(s, " This route's own test result below is separate.")
			routes[i].Notes = append(routes[i].Notes, dockNote{Tone: "limit", Text: s})
		}
	}
	rank := func(r dockRoute) int {
		switch {
		case r.Attention == "limit":
			return 0
		case r.Attention == "not_ready":
			return 1
		case len(r.RunningNow) > 0:
			return 2
		}
		return 3
	}
	for i := range routes {
		r := &routes[i]
		if anyAtLimit(r.LeftBy) || len(r.Usage.UsedUp) > 0 {
			r.Attention = "limit"
		} else if r.Readiness == "not_ready" {
			r.Attention = "not_ready"
		}
	}
	sort.SliceStable(routes, func(i, j int) bool {
		if a, b := rank(routes[i]), rank(routes[j]); a != b {
			return a < b
		}
		return len(routes[i].RunningNow) > len(routes[j].RunningNow)
	})
	if len(routes) > dockMaxRoutes {
		omitted = len(routes) - dockMaxRoutes
		routes = routes[:dockMaxRoutes]
	}
	return routes, omitted
}

func dockLimitReset(s dockText, d dockDeparture, u dockUsageTarget, layout string) dockText {
	switch {
	case d.ResetsAt != nil:
		return txt(s, "; the provider reported a reset for ", tm(*d.ResetsAt, layout), ".")
	case d.ResetFar:
		return txt(s, "; the provider reported a reset more than a year away; it is not shown.")
	}
	if u.Availability == "unavailable" {
		return txt(s, "; no reset time was reported.")
	}
	shown := false
	for _, w := range u.Windows {
		if w.Stale || w.ResetsAt == nil {
			continue
		}
		if w.UsedPercent >= 100 {
			return txt(s, "; no reset was reported with the limit, and the usage reading shows the "+w.Name+" allowance resetting ", tm(*w.ResetsAt, layout), ".")
		}
		shown = true
	}
	if shown {
		return txt(s, "; no reset was reported with the limit; the usage reading shows when each window resets.")
	}
	return txt(s, "; no reset time was reported.")
}

func anyAtLimit(ds []dockDeparture) bool {
	for _, d := range ds {
		if d.atLimit() {
			return true
		}
	}
	return false
}

func dockShareAcrossLoops(loops []dockLoop, routes []dockRoute, now time.Time) {
	byKey := map[string]dockRoute{}
	for _, r := range routes {
		byKey[r.Key] = r
	}
	for i := range loops {
		for j := range loops[i].Chain.Entries {
			e := &loops[i].Chain.Entries[j]
			r, ok := byKey[e.Route]
			if !ok {
				continue
			}
			if u := r.Usage; u.AgeSeconds != nil && (e.Usage.AgeSeconds == nil || *u.AgeSeconds < *e.Usage.AgeSeconds) {
				e.Usage = u
				e.Usage.FromAnotherLoop = true
				e.Usage.ReadLine = "Usage read " + dockAgo(now, *u.ObservedAt) + ", by another loop on this route"
			}
			if e.Readiness == "not_ready" && e.probeClass == "rate_limit" && e.ProbedAt != nil {
				if expired, note := dockRateLimitExpired(*e.ProbedAt, e.Usage, now, true, 0); expired {
					e.Readiness = "unknown"
					e.Phrase = dockProbePhrase(false, "rate_limit", dockAgo(now, *e.ProbedAt)) + "; " + note
				}
			}
			newer := r.ProbeAge != nil && (e.ProbeAge == nil || *r.ProbeAge < *e.ProbeAge)
			if newer && r.Phrase != e.Phrase && r.Readiness != "current" && r.Readiness != "main" && r.Readiness != "unknown" {
				e.After = append(e.After, "Another loop tested it more recently ("+strings.ToLower(r.Phrase[:1])+r.Phrase[1:]+").")
			}
		}
	}
}

type dockChainInput struct {
	Primary         config.Candidate
	Standard        bool
	Candidates      []config.Candidate
	TimingOn        bool
	TimingSteps     []string
	FailoverOn      []string
	Summary         *fallbacksOut
	PrimaryUse      *usageView
	ProbeEvery      time.Duration
	SwitchBack      bool
	Due             map[string]string
	Catalog         *accounts.File
	Logins          map[string]accounts.LoginEntry
	RouteAccount    *state.RouteAccount
	RouteAccountErr error
	Health          *health.Registry
}

type dockInput struct {
	Entry             registry.Entry
	Client            clientStatusReport
	Status            *statusOut
	Runs              runsLoop
	RunsKnown         bool
	Chain             *dockChainInput
	Hold              *dockHold
	Timeline          *timelineReport
	Hostname          string
	Daemon            daemonStatus
	ServiceFile       string
	AdoptRecord       *adoptRecord
	FreshService      *freshService
	BuildChange       *dockBuildChange
	LaneTitles        *state.LaneTitles
	Cortex            *dockCortexView
	Timing            *dockTimingView
	Repositories      []string
	RepoSlug          string
	Move              *studioLoopMove
	NativeLanes       []nativelane.Lane
	NativeLanesUnread bool
	AtLimit           *atLimitFacts
	Start             *coordinatorStart
}

type dockHold struct {
	At        time.Time
	Cause     string
	Marked    bool
	Requested bool
	Caller    string
}

type dockWaiting struct {
	Kind          string     `json:"kind"`
	By            string     `json:"by"`
	Reason        string     `json:"reason"`
	Since         *time.Time `json:"since,omitempty"`
	SinceEvidence string     `json:"sinceEvidence,omitempty"`
}

func dockWaitingOf(l dockLoop, need *dockNeed, st *statusOut, tl *timelineReport) *dockWaiting {
	if need != nil {
		reason := need.Reason
		if need.Kind == "overdue" {
			reason = "Its checks have stopped: no check has run for longer than its schedule allows."
			if l.Phrase == "Not supervised" {
				reason = "Nothing is supervising it: nothing has checked it since it was enabled, resumed or moved."
			}
		}
		return &dockWaiting{Kind: need.Waiting, By: need.By, Reason: reason, Since: need.Since, SinceEvidence: need.SinceEvidence}
	}
	w := &dockWaiting{Kind: "held", Since: l.Hold.Since, SinceEvidence: l.Hold.SinceEvidence}
	switch l.State {
	case "paused":
		w.By = dockHeldBy(tl, func(c *incident.Controls) bool { return c.Paused })
		w.Reason = map[string]string{"owner_thread": "Its own thread paused it.", "terminal": "It was paused from a terminal.", "client": "It was paused from a local client, such as the menu.", "other_thread": "Another BB thread paused it."}[w.By]
		if w.Reason == "" {
			w.Reason = "It is paused."
		}
	case "stopped":
		w.By = dockHeldBy(tl, func(c *incident.Controls) bool { return c.Stop })
		w.Reason = map[string]string{"owner_thread": "Its own thread stopped it.", "terminal": "It was stopped from a terminal.", "client": "It was stopped from a local client, such as the menu.", "other_thread": "Another BB thread stopped it."}[w.By]
		if w.Reason == "" {
			w.Reason = "A stop is requested."
		}
	case "waiting_on_limit":
		w.Kind, w.By, w.Reason, w.Since, w.SinceEvidence = "limit", "check", "A provider usage limit, with no other route able to take over.", nil, ""
		if u := l.UsageLimit; u != nil {
			w.Reason = "The " + u.Words + ", until " + u.ResetsAt.UTC().Format(time.RFC3339) + "."
			at := u.ObservedAt
			w.Since, w.SinceEvidence = &at, "limit_observed"
		}
		if st != nil && st.LimitWait.DetectedAt != nil {
			w.Since, w.SinceEvidence = st.LimitWait.DetectedAt, "limit_detected"
		}
	default:
		return nil
	}
	return w
}

func dockBy(caller string) string {
	switch caller {
	case "owner_thread", "other_thread", "terminal", "client":
		return caller
	}
	return "unknown"
}

func dockSupervisor(state string) string {
	switch state {
	case "responsive":
		return "answering"
	case "not_recorded":
		return "none_recorded"
	case "skipped":
		return "not_asked"
	}
	return "not_answering"
}

func dockKey(id string) string {
	h := sha256.Sum256([]byte("keepgoing-dock\x00" + id))
	return "l" + hex.EncodeToString(h[:6])
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(s, "�")
	if utf8.RuneCountInString(s) <= n && len(s) <= 2*n {
		return s
	}
	out := []rune{}
	size := len("…")
	for _, r := range s {
		if len(out) >= n-1 || size+utf8.RuneLen(r) > 2*n {
			break
		}
		out = append(out, r)
		size += utf8.RuneLen(r)
	}
	return string(out) + "…"
}

func secondsSince(now, t time.Time) *int64 {
	s := int64(now.Sub(t) / time.Second)
	return &s
}

var dockStatePriority = map[string]int{
	"waiting_for_you": 0, "unknown": 1, "checks_failing": 2, "not_checked_recently": 3, "waiting_on_limit": 4, "waiting_on_network": 4, "waiting_on_condition": 4,
	"supervising": 5, "outside_hours": 6, "paused": 7, "off": 8, "stopped": 9, "finished": 10, "archived": 11,
}

func buildDockReport(inputs []dockInput, now time.Time, refresh, staleAfter time.Duration, identifiers, registryOK bool, omitted int, complete bool) dockReport {
	r := dockReport{SchemaVersion: dockSchemaVersion, ReadOnly: true, ReadAt: now, RefreshSeconds: int(refresh / time.Second),
		StaleAfterSeconds: int(staleAfter / time.Second), Identifiers: identifiers, NeedsYou: []dockNeed{}, Worth: []dockWorth{}, Loops: []dockLoop{},
		Routes: []dockRoute{}, Notices: []panelNotice{}, Registry: dockRegistry{Availability: "unavailable"}, Complete: complete,
		NeedsLine: "Needs you: unknown"}
	r.RoutesSummary = dockRoutesLine{Picker: "No routes", Total: "No routes", InUseT: "0 running now", Problem: "none at a limit or failing its test"}
	if !registryOK {
		r.UsagePicker = "Unavailable"
		r.usage = buildDockUsagePage(nil, now, complete)
		r.usage.Total = []string{"The list of loops could not be read, so nothing can be counted."}
		return r
	}
	r.Registry = dockRegistry{Availability: "available", Count: len(inputs) + omitted, Omitted: omitted}
	statuses := make(map[string]*statusOut, len(inputs))
	for _, in := range inputs {
		loop, need := projectDockLoop(in, now, staleAfter, identifiers)
		if in.Status != nil && in.Status.DiskSpace.lowDisk() {
			d := in.Status.DiskSpace
			loop.DiskSpace = &dockDiskSpace{Level: d.Level, Message: d.Message, AvailableBytes: d.AvailableBytes, TotalBytes: d.TotalBytes}
			r.Volumes = dockAddVolume(r.Volumes, d, loop.Key)
		}
		r.Loops = append(r.Loops, loop)
		statuses[loop.Key] = in.Status
		if need != nil {
			r.NeedsYou = append(r.NeedsYou, *need)
			if need.Kind == "unreadable" {
				r.Unread++
			}
		}
	}
	for _, l := range r.Loops {
		if l.Archived != nil {
			r.Archived++
		} else if l.Inactive {
			r.Inactive++
		}
	}
	r.AllClear = complete && omitted == 0 && len(r.NeedsYou) == 0
	fresh := make([]*buildFreshness, 0, len(r.Loops))
	for _, l := range r.Loops {
		fresh = append(fresh, l.BuildFreshness)
	}
	r.BuildFreshness = summarizeBuildFreshness(fresh, version, now)
	sort.SliceStable(r.Loops, func(i, j int) bool {
		a, b := dockLoopPriority(r.Loops[i]), dockLoopPriority(r.Loops[j])
		if a != b {
			return a < b
		}
		return strings.ToLower(r.Loops[i].Name) < strings.ToLower(r.Loops[j].Name)
	})
	r.Routes, r.RoutesOmitted = dockRoutesWithStale(r.Loops, now, staleAfter)
	dockShareAcrossLoops(r.Loops, r.Routes, now)
	dockMarkOldUsage(&r, staleAfter)
	sort.SliceStable(r.NeedsYou, func(i, j int) bool {
		a, b := r.NeedsYou[i].WaitedSeconds, r.NeedsYou[j].WaitedSeconds
		if a == nil || b == nil {
			return a != nil
		}
		return *a > *b
	})
	r.NeedsLine = dockNeedsLine(r)
	r.Lede = dockLede(r)
	r.RoutesSummary = dockRoutesSummary(r)
	usage := make([]dockUsageInput, 0, len(r.Loops))
	for _, l := range r.Loops {
		usage = append(usage, dockUsageInput{Key: l.Key, Name: l.Name, Status: statuses[l.Key]})
	}
	r.UsagePicker = dockUsagePicker(usage)
	r.usage = buildDockUsagePage(usage, now, complete)
	quiet := map[string]bool{"supervising": true, "paused": true, "off": true, "stopped": true, "finished": true, "waiting_for_you": true, "unknown": true}
	for _, l := range r.Loops {
		if l.Archived != nil || l.Inactive {
			continue
		}
		flagged := l.NoProgress != nil && l.NoProgress.Availability == "flagged"
		daemonBuild := l.Versions.Daemon != "" && dockBuildOf(l.Versions.Daemon, version).Availability == "different"
		otherFile := l.Versions.Service == "different_file"
		otherBuild := l.Build.Availability == "different" || daemonBuild || otherFile
		lanesFailed := l.LanesFailed != "" && l.State != "waiting_for_you" && l.AlsoWaiting == ""
		if quiet[l.State] && l.Away == nil && !flagged && !otherBuild && !lanesFailed && l.UsageBurn == nil {
			continue
		}
		t := txt()
		if !quiet[l.State] {
			t = txt(l.Detail)
		}
		if lanesFailed && (quiet[l.State] || !strings.Contains(l.Detail, l.LanesFailed)) {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, dockLanesFailedText(l.LanesFailed))
		}
		if l.Away != nil {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, l.Away.Short, ": ", strings.ToLower(l.Away.Why[0].T[:1]), l.Away.Why[0].T[1:], dockText(l.Away.Why[1:]), ".")
		}
		if flagged {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, l.NoProgress.Text)
		}
		if l.UsageBurn != nil {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, l.UsageBurn.Words)
		}
		if l.Build.Availability == "different" {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, l.Build.Text)
		}
		if daemonBuild {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, "Its daemon runs "+productName+" "+l.Versions.Daemon+"; this panel is "+productName+" "+dockBuildLabel(version)+".")
		}
		if otherFile {
			if len(t) > 0 {
				t = txt(t, " ")
			}
			t = txt(t, "Its service runs a different file from this panel's binary.")
		}
		r.Worth = append(r.Worth, dockWorth{Key: l.Key, Loop: l.Name, State: l.State, Text: t})
	}
	r.Notices = reportNotices(r.Loops, r.NeedsYou, now)
	return r
}

func dockLanesFailedText(lanesFailed string) string {
	return lanesFailed + ", as of its last check; the loop is not held for a failed lane, so look at the lane if it should be working."
}

func dockLede(r dockReport) string {
	sup := 0
	for _, l := range r.Loops {
		if l.State == "supervising" {
			sup++
		}
	}
	s := dockPlural(len(r.Loops)-r.Archived, "loop", "loops")
	if sup > 0 {
		s += fmt.Sprintf(", %d supervising", sup)
	}
	if r.Inactive > 0 {
		s += fmt.Sprintf(", %d inactive (3d+)", r.Inactive)
	}
	if r.Archived > 0 {
		s += fmt.Sprintf(", and %d archived", r.Archived)
	}
	if r.Unread > 0 {
		s += fmt.Sprintf(", %d could not be read", r.Unread)
	}
	s += ". Not live: each loop is as its last check recorded it, and its last check's age is on its row"
	answering := 0
	for _, l := range r.Loops {
		if l.Supervisor == "answering" {
			answering++
		}
	}
	if answering > 0 {
		s += fmt.Sprintf("; %s answered just now", dockPlural(answering, "loop's supervisor", "loops' supervisors"))
	}
	return s + "."
}

func dockNeedsLine(r dockReport) string {
	if r.Registry.Availability != "available" {
		return "Needs you: unknown"
	}
	needs, held := len(r.NeedsYou), len(r.NeedsYou)-r.Unread
	switch {
	case needs == 0 && r.AllClear:
		return "Nothing needs you"
	case needs == 0:
		return "Needs you: not fully read"
	}
	words := []string{}
	if held > 0 {
		words = append(words, dockPlural(held, "loop needs you", "loops need you"))
	}
	if r.Unread > 0 {
		words = append(words, fmt.Sprintf("%d could not be read", r.Unread))
	}
	return strings.Join(words, ", ")
}

func dockRoutesSummary(r dockReport) dockRoutesLine {
	s := dockRoutesLine{Count: len(r.Routes) + r.RoutesOmitted}
	for _, x := range r.Routes {
		if len(x.RunningNow) > 0 {
			s.InUse++
		}
		if x.Attention != "" {
			if s.Trouble == 0 {
				s.First = x.Key
			}
			s.Trouble++
		}
	}
	s.Total = dockPlural(s.Count, "route", "routes")
	s.Picker = s.Total
	s.InUseT = fmt.Sprintf("%d running now", s.InUse)
	if s.Trouble > 0 {
		s.Picker += fmt.Sprintf(", %d at a limit or not ready", s.Trouble)
		s.Problem = fmt.Sprintf("%d at a limit or not ready, listed first", s.Trouble)
	} else {
		s.Problem = "none at a limit or failing its test"
	}
	if r.RoutesOmitted > 0 {
		s.Problem += fmt.Sprintf("; %d more routes are not shown", r.RoutesOmitted)
	}
	return s
}

func dockUnreadable(issues []string) *dockNeed {
	n := &dockNeed{Kind: "unreadable", Reason: "It could not be read, so whether it needs you is unknown.",
		Action: "Look at it: run looptender status with its configuration.", Waited: "Could not be read"}
	switch code := firstIssue(issues); code {
	case "transfer_pending":
		n.Reason, n.Action = "A move to another conversation is in progress, which holds it.", "Finish the move with looptender transfer recover."
	case "binding_unavailable", "binding_changed", "registration_changed", "registration_unavailable", "target_binding_mismatch", "control_unavailable", "state_unavailable", "cancelled":
		n.Reason = dockIssue(code) + " Whether it needs you is unknown."
	}
	return n
}

func holdsOnly(issues []string) bool {
	return slices.Contains(issues, "binding_unavailable") || slices.Contains(issues, clientTargetMismatch)
}

type dockTesting struct {
	notWhile string
	off      bool
	eligible map[string]bool
}

func dockTestingOf(state string, st *statusOut, chain *dockChainInput) dockTesting {
	t := dockTesting{}
	switch state {
	case "paused":
		t.notWhile = "while the loop is paused"
	case "paused_and_waiting":
		t.notWhile = "while the loop is paused and held for a person"
	case "waiting_for_you":
		t.notWhile = "while the loop is held for a person"
	case "finished":
		t.notWhile = "while the loop is marked finished"
	case "off":
		t.notWhile = "while supervision is off"
	case "stopped":
		t.notWhile = "while a stop is requested"
	case "outside_hours":
		t.notWhile = "outside the loop's operating hours"
	case "not_checked_recently":
		t.notWhile = "while no check runs"
	}
	if t.notWhile == "" && st != nil && !st.State.NetworkDownSince.IsZero() && !st.State.NetworkDistrusted {
		t.notWhile = "while the network is down"
	}
	t.off = chain == nil || chain.ProbeEvery <= 0
	if st != nil && st.Redundancy != nil {
		t.eligible = map[string]bool{}
		for _, id := range st.Redundancy.Eligible {
			t.eligible[id] = true
		}
	}
	return t
}

const dockMaxLoopArg = 160

func dockLoopArg(name string) string {
	if name == "" || utf8.RuneCountInString(name) > dockMaxText {
		return ""
	}
	if arg := "--loop " + shellQuote(name); len(arg) <= dockMaxLoopArg {
		return arg
	}
	return ""
}

func dockObserved(in dockInput) bool {
	return in.Status != nil && in.Status.TargetConfigured && in.Status.TargetAgent.Observed
}

func projectDockLoop(in dockInput, now time.Time, staleAfter time.Duration, identifiers bool) (dockLoop, *dockNeed) {
	l := dockLoop{Key: dockKey(in.Entry.ID), Name: clip(in.Entry.Loop, dockMaxText), Evidence: in.Client.Outcome,
		Limits: []dockLimit{}, Issues: []string{}, Can: []string{}, LoopArg: dockLoopArg(in.Entry.Loop)}
	if snap := in.Client.Snapshot; snap != nil && snap.Controls != nil {
		c := snap.Controls
		if !c.Paused {
			l.Can = append(l.Can, "pause")
		}
		if !c.Stop && !dockObserved(in) {
			l.Can = append(l.Can, "stop")
		}
		if snap.ControlState != "superseded" && (c.Paused || c.Stop || c.AwaitingUser || c.Completed) {
			l.Can = append(l.Can, "resume")
		}
		if snap.Archived == nil {
			l.Can = append(l.Can, "archive")
		}
		if holdsOnly(in.Client.Issues) {
			l.Can = slices.DeleteFunc(l.Can, func(a string) bool { return a != "pause" && a != "stop" })
		}
	}
	if in.Client.holdsAnyway() {
		if !in.Client.pauseOutside {
			l.Can = append(l.Can, "pause")
		}
		if !in.Client.stopOutside {
			l.Can = append(l.Can, "stop")
		}
	}
	if in.Client.unread.text != "" {
		l.Can = slices.DeleteFunc(l.Can, func(a string) bool { return a == "resume" })
	}
	if identifiers {
		l.Identifiers = &dockIdentifiers{RegistrationID: in.Entry.ID}
	}
	snap := in.Client.Snapshot
	if snap != nil {
		l.SelfResumed = snap.SelfResumed
	}
	for _, code := range in.Client.Issues {
		if len(l.Issues) < dockMaxIssues {
			l.Issues = append(l.Issues, dockIssue(code))
		}
	}
	st := in.Status
	l.MigrationReview = dockMigrationReviewOf(st)
	l.Assignments = dockAssignmentsOf(st)
	l.Cortex = in.Cortex
	l.Timing = in.Timing
	l.repositories = in.Repositories
	l.move = in.Move
	l.repoSlug = in.RepoSlug
	if st != nil {
		l.BillingLeftOut, l.FirstRouteBilling = st.BillingLeftOut, st.FirstRouteBilling
		l.RouteBilling, l.Metered = st.RouteBilling, st.Metered
		if !identifiers {
			l.RouteBilling, l.BillingLeftOut, l.Metered = withoutRouteNames(st.RouteBilling, st.BillingLeftOut, st.Metered)
			if b := st.FirstRouteBilling; b != nil {
				l.FirstRouteBilling = &firstRouteBilling{Reason: reasonCode(b.Reason), Probed: b.Probed}
			}
		}
		l.contextLimit = studioContextLimitOf(st)
		if p := st.ProviderRestriction; p != nil && p.Active {
			l.heldProvider = p.Provider
		}
		if h := st.AccountHold; h != nil && h.Active {
			l.heldAccount = h.Account
		}
	}
	if snap != nil && st == nil && len(l.Issues) < dockMaxIssues {
		l.Issues = append(l.Issues, "Its full status could not be read; some details are unknown.")
	}

	l.CurrentRoute = dockTarget{Availability: "unknown"}
	if st != nil && st.TargetConfigured {
		a := st.TargetAgent
		l.CurrentRoute = dockTarget{Availability: "known", Role: dockRole(st.Target), Tool: dockTool(a.Adapter),
			Provider: clip(a.Provider, dockMaxText), Model: clip(a.Model, dockMaxText)}
		if a.Observed {
			l.Observed, l.ObservedWakes, l.ObservedNote = true, a.Wakes, observedNotice(a.Wakes)
		}
		if s := st.TargetSession; s != nil && permissionHistoryText(s.PermissionHistory) != "" {
			l.PermissionHistory = s.PermissionHistory
		}
		l.carryOn = st.CarryOn
		if st.SessionpipeWake != nil {
			l.SessionpipeWake = st.SessionpipeWake
		}
		if identifiers {
			l.CurrentRoute.Name = clip(st.Target, dockMaxText)
			if a.BBThread != "" && transferThreadID.MatchString(a.BBThread) {
				l.Identifiers.Thread = a.BBThread
			}
		}
	}

	l.Children = dockChildWork(in.Runs, in.RunsKnown)
	failed := dockNativeLanesFailed(in.NativeLanes, now)
	if l.Children.Availability == "current" {
		failed += l.Children.Failed
		l.LanesRunning = l.Children.Working
	}
	if failed > 0 {
		l.LanesFailed = dockPlural(failed, "lane failed", "lanes failed")
	}
	l.nativeUnsure = in.NativeLanesUnread
	for _, ln := range in.NativeLanes {
		if ln.State == nativelane.Unknown {
			l.nativeUnsure = true
		}
		if ln.State == nativelane.Running {
			l.nativeLanes++
			l.LanesRunning++
		}
	}
	l.Decision = dockLastDecision(st, in.Timeline, now)
	l.Device = dockDeviceOf(st, in.Hostname, identifiers, now)
	l.Events = dockRecentEvents(in.Timeline, dockRouteNamesOf(in.Chain), now)
	l.Hold = dockHoldState{State: "unknown", Phrase: "Unknown"}
	if snap != nil {
		var updated time.Time
		if st != nil {
			updated = st.Control.UpdatedAt
		}
		l.Hold = dockCurrentHold(snap.Controls, updated, in.Timeline, now)
	}
	if snap != nil {
		if snap.Target != nil {
			l.Provider, l.Model = snap.Target.Provider, snap.Target.Model
		}
		l.Moved = snap.Moved
		l.ActivityAt = snap.ActivityAt
	}
	if snap != nil {
		l.UsageLimit = snap.UsageLimit.compact()
	}
	if st != nil && st.ReviewLevel != nil && (st.ReviewLevel.Set || st.ReviewLevel.Unreadable) {
		l.ReviewLevel = st.ReviewLevel.Level
	}
	l.LastCheck = dockLastCheck(st, now, staleAfter)
	l.NextCheck = dockNextCheck(snap, st, now)
	l.Fallbacks = dockFallbackReadiness(st, in.Chain)
	if st != nil {
		l.Limits = dockLimits(st, now)
		if w := st.LimitWait; w.State != "none" {
			lw := &dockLimitWait{Passed: w.ResetPassed, Reason: w.Reason, Told: w.State}
			if w.State == "not_subscribed" && w.ReportConfigured != nil && !*w.ReportConfigured {
				lw.Told = "no_report_section"
			}
			switch {
			case dockSaneReset(now, w.ResetsAt) && w.ResetPassed:
				lw.ResetsAt, lw.Text = w.ResetsAt, txt("Provider limit reset ", dockUntil(now, *w.ResetsAt))
			case dockSaneReset(now, w.ResetsAt):
				lw.ResetsAt, lw.Text = w.ResetsAt, txt("Provider limit resets ", dockUntil(now, *w.ResetsAt))
			case w.ResetsAt != nil && !w.ResetsAt.IsZero():
				lw.Text = txt("Provider limit: the reported reset is more than a year away; it is not shown")
			default:
				lw.Text = txt("Provider limit: no reset time was reported")
			}
			lw.AfterDeadline = w.ResetAfterDeadline
			var note []string
			if w.ResetAfterDeadline {
				note = append(note, "The reset falls after this loop's deadline: the loop will be held by the deadline on its first check after it, before this wait can end.")
			}
			if w.Held != "" {
				note = append(note, "The loop is held ("+w.Held+"), so it observes and sends nothing; this wait is from the last check before the hold and may be out of date.")
			}
			if len(note) > 0 {
				lw.Note = txt(strings.Join(note, " "))
			}
			l.LimitWait = lw
		}
	}

	var need *dockNeed
	switch {
	case snap == nil:
		l.State, l.Phrase, l.Detail = "unknown", "Can't be read", "looptender could not read this loop, so nothing about it is shown."
		l.Detail += heldDetail(in.Client, identifiers)
		need = dockUnreadable(in.Client.Issues)
		need.Reason += heldDetail(in.Client, identifiers)
	case snap.Controls == nil:
		l.State, l.Phrase, l.Detail = "unknown", "Unknown", "Its control record could not be read, so whether it is on, held or stopped is unknown."
		l.Detail += heldDetail(in.Client, identifiers)
		need = dockUnreadable([]string{"control_unavailable"})
		need.Reason += heldDetail(in.Client, identifiers)
	default:
		word := dockControlWord(snap)
		if word == "awaiting user" && snap.Controls.Completed {
			word = "completed"
		}
		if in.Start != nil && (word == "disabled" || word == "awaiting user") {
			word = "start"
		}
		switch word {
		case "start":
			l.State, l.Phrase, l.Detail = "not_checked_recently", coordinatorStarting, in.Start.Text
			if in.Start.unclear() {
				l.State, l.Phrase = "waiting_for_you", coordinatorStartUnclear
				need = in.Start.need(st, identifiers)
				if !in.Start.TurnedOn {
					l.Can = slices.DeleteFunc(l.Can, func(a string) bool { return a == "resume" })
				}
			}
		case "superseded":
			l.State, l.Phrase, l.Detail = "off", "Superseded", "Another loop continues this work; this loop is retired and sends nothing."
		case "disabled":
			l.State, l.Phrase, l.Detail = "off", "Off", "Supervision is off for this loop."
		case "stop requested":
			l.State, l.Phrase, l.Detail = "stopped", "Stopped", "A stop is requested. Nothing is sent until it is resumed."
		case "paused":
			l.State, l.Phrase, l.Detail = "paused", "Paused", "Paused. Nothing is sent until it is resumed."
			if c := snap.Controls; c.AwaitingUser && !c.Completed {
				need = dockHoldNeed(st, in.Hold, identifiers)
				if snap.Moved != nil && snap.Moved.Held {
					need.Reason, need.Action = snap.Moved.Text, "Resume the loop; that is the one action needed."
				}
				if in.Start.unclear() {
					need = in.Start.need(st, identifiers)
				}
				l.Phrase = "Paused \u00B7 also waiting for you"
				l.AlsoWaiting = need.Reason
				l.Detail += " Also waiting for you: " + need.Reason
			}
		case "completed":
			l.State, l.Phrase, l.Detail = "finished", "Finished", "Marked finished, which is a declaration and is not verified. Nothing is sent until it is resumed."
		case "awaiting user":
			l.State, l.Phrase = "waiting_for_you", "Waiting for you"
			need = dockHoldNeed(st, in.Hold, identifiers)
			if snap.Moved != nil && snap.Moved.Held {
				l.Phrase = movedHeldPhrase
				need.Reason, need.Action = snap.Moved.Text, "Resume the loop; that is the one action needed."
			}
			l.Detail = need.Reason
		default:
		}
		switch {
		case l.State != "":
		case st == nil:
			l.State, l.Phrase, l.Detail = "unknown", "Unknown", "It is on, but its check history could not be read."
			need = dockUnreadable([]string{"state_unavailable"})
		case !st.InWindow:
			l.State, l.Phrase, l.Detail = "outside_hours", "Outside its hours", "It is on, and the time is outside its configured operating hours."
		case l.LastCheck.Availability == "never":
			l.State, l.Phrase, l.Detail = "not_checked_recently", "Not checked yet", "It is on, and no check is recorded."
		case l.LastCheck.Availability == "stale":
			l.State, l.Phrase, l.Detail = "not_checked_recently", "Not checked recently", "It is on, and its last recorded check is older than "+dockDuration(staleAfter)+"."
		case !st.State.NetworkDownSince.IsZero() && !st.State.NetworkDistrusted:
			l.State, l.Phrase = "waiting_on_network", "Waiting for the network"
			l.Detail = "A connectivity check found the network down " + dockAgo(now, st.State.NetworkDownSince) + ", and no connectivity check since has found it back. Work that needs the network waits until one does."
		case l.LimitWait != nil && !l.LimitWait.Passed:
			l.State, l.Phrase, l.Detail = "waiting_on_limit", "Waiting for a limit to reset", "A check recorded a provider usage limit with no other route able to take over. The loop is not held and keeps checking."
			l.Detail += l.LimitWait.untold()
		case l.UsageLimit != nil && !l.UsageLimit.ResetPassed:
			u := l.UsageLimit
			l.State, l.Phrase = "waiting_on_limit", "Waiting for a limit to reset"
			l.Detail = "Its " + u.Words + " was reached; it resets in " + dockSpan(u.ResetsAt.Sub(now)) + ". The loop is not held."
			if l.Children.Failed > 0 {
				l.Detail += " " + dockPlural(l.Children.Failed, "of its lanes is", "of its lanes are") + " in error as well; lanes on the same account wait for the same reset."
			}
		case l.LastCheck.FailedInRow > 0:
			l.State, l.Phrase, l.Detail = "checks_failing", "Checks are failing", "Checks are running but could not observe or act."
			if st != nil && st.GitProgress != nil {
				u := st.GitProgress
				l.Detail = "Checks cannot verify Git progress, so they do no automatic work: " + u.Text + ". " + u.Fix + "."
			}
		case in.Daemon.State == "unavailable" && l.LastCheck.At != nil:
			l.State, l.Phrase = "unknown", "Supervisor did not answer just now"
			l.Detail = "Its last check ran " + dockAgo(now, *l.LastCheck.At) + ", but the daemon recorded for it did not answer when asked twice just now, so its checks may have stopped."
		case st.Admission != nil:
			l.State, l.Phrase = "supervising", "Deferring new work"
			l.Detail = capitalize(admissionLine(st.Admission)) + "."
		default:
			l.State, l.Phrase, l.Detail = "supervising", "Supervising", "On, with a recent check."
			if l.Children.Holding {
				l.Detail = "On. Its last check sent nothing because lanes are working or waiting."
			}
			if c := st.State.LastCheck; c != nil && c.At.Equal(st.State.CheckedAt) && (c.DryRun || c.Outcome == "dry_run") {
				l.Detail = "On, in dry-run mode: its last check decided and sent nothing."
			}
		}
	}
	if in.Daemon.State == "responsive" && in.Daemon.ConfigUnavailableSince != nil {
		if snap == nil || snap.Controls == nil || (snap.Controls.Enabled && !snap.Controls.Paused && !snap.Controls.Stop && !snap.Controls.Completed && !snap.Controls.AwaitingUser) {
			l.State, l.Phrase, l.Detail = "unknown", "Checks stopped", "Its daemon cannot load the configuration file; ordinary checks have stopped."
		} else {
			l.Detail += " Its daemon cannot load the configuration file."
		}
		need = &dockNeed{Kind: "unreadable", Waiting: "checks", By: "check", Reason: "Its checks have stopped: the configuration file cannot be loaded.", Action: "Restore a readable, valid configuration file at the daemon's configured path. A saved stop may use the last configuration read.", Since: in.Daemon.ConfigUnavailableSince, SinceEvidence: "daemon_reported"}
	}
	if st != nil && st.NewThreads.Pending && need == nil {
		need = &dockNeed{Kind: "held", Reason: "A new conversation it tried to create for a move to another route could not be confirmed.",
			Action: "Find that conversation in BB, then settle it with looptender retarget."}
	}
	if snap != nil && snap.Runtime != nil && snap.Runtime.Overdue && need == nil {
		need = &dockNeed{Kind: "overdue", Reason: "Its checks have stopped: " + snap.Runtime.OverdueMessage + ".",
			Action: "Find out why no check has run, and start its scheduler again if it stopped; the next check ends this.", Since: snap.Runtime.CheckedAt, SinceEvidence: "last_check"}
		if snap.Runtime.CheckedAt == nil && snap.Runtime.OverdueSince != nil {
			need.Reason = "Nothing is supervising it: " + snap.Runtime.OverdueMessage + "."
			need.Action = "Start supervision for this loop; the first check ends this."
			need.Since, need.SinceEvidence = snap.Runtime.OverdueSince, "control_change"
			l.State, l.Phrase, l.Detail = "not_checked_recently", "Not supervised", "It is on and not held, and nothing has checked it since it was enabled, resumed or moved."
		}
	}
	if bc := in.BuildChange; bc != nil && !bc.updatedAt.IsZero() {
		when := bc.updatedAt
		switch {
		case need != nil && need.Kind == "overdue":
			need.Reason += " The file that runs its checks was replaced with another build before they stopped."
			need.Action = "Start its scheduler again if it stopped. To put the earlier build back, run looptender build undo from your own terminal."
		case need == nil && st != nil && st.State.LastCheck != nil && st.State.LastCheck.At.After(when) && st.State.LastCheck.Outcome == "failed":
			need = &dockNeed{Kind: "build_replaced", Reason: "Its last check, since the file that runs its checks was replaced with another build, failed.",
				Action: "Look at that check. If the new build is the cause, run looptender build undo from your own terminal.", Since: &when, SinceEvidence: "last_check"}
		}
	}
	if snap != nil && snap.Controls != nil && snap.Archived == nil && (l.State == "stopped" || l.State == "paused") {
		l.Detail += in.Client.why.in(identifiers)
	}
	if why := in.Client.unread; why.text != "" && l.State != "off" && (snap == nil || snap.Archived == nil) {
		text := map[bool]string{true: why.text, false: why.short}[identifiers]
		if snap != nil && snap.Controls != nil && snap.Controls.Enabled && !snap.Controls.Paused && !snap.Controls.Stop && !snap.Controls.Completed && !snap.Controls.AwaitingUser {
			l.State, l.Phrase, l.Detail = "waiting_for_you", "Held", text
			need = nil
		} else {
			l.Detail += " " + text
		}
		if need == nil {
			need = &dockNeed{Kind: "unreadable", Reason: text, Action: "Look at that file, then run the command looptender status prints for it."}
		} else {
			need.Reason += " " + text
		}
	}
	if snap != nil && snap.ControlState == "superseded" {
		l.State, l.Phrase = "off", "Superseded"
		l.Detail = "This loop was replaced. Resume and takeover are refused. Review the successor loop's task and holds before continuing there."
		l.Hold = dockHoldState{State: "superseded", Phrase: "Superseded"}
		need = nil
	}
	if need != nil {
		need.Key, need.Loop = l.Key, l.Name
		switch {
		case need.Waiting != "":
		case need.Kind == "unreadable":
			need.Waiting, need.By = "unreadable", "unknown"
		case need.Kind == "overdue" || need.Kind == "build_replaced":
			need.Waiting, need.By = "checks", "check"
		default:
			need.Waiting, need.By = "unknown", "unknown"
		}
		if need.Since != nil {
			need.WaitedSeconds = secondsSince(now, *need.Since)
			if need.SinceEvidence == "hold_recorded" {
				need.Waited = "Waiting " + dockSpan(now.Sub(*need.Since))
			} else {
				need.Waited = "Waiting at least " + dockSpan(now.Sub(*need.Since))
			}
		} else if need.Waited == "" {
			need.Waited = "Waiting time unknown"
		}
	}
	l.Supervisor = dockSupervisor(in.Daemon.State)
	l.Waiting = dockWaitingOf(l, need, st, in.Timeline)
	use := dockUse(l, st)
	l.Lanes = dockLaneList(in.Runs, in.RunsKnown, identifiers, use.Target != "", in.LaneTitles, now)
	l.atLimit = in.AtLimit
	l.unknownError = studioUnknownErrorOf(st, dockRouteNamesOf(in.Chain))
	l.Chain = dockHandoffChain(in.Chain, use, dockTestingOf(dockNoteState(l), st, in.Chain), l.Fallbacks, now, identifiers)
	l.RouteAccount = dockCurrentRouteAccount(l.Chain.Entries)
	l.Away = dockAwayOf(st, in.Chain, l.Chain.Entries, in.Timeline, now)
	l.CheckedBy = dockCheckedByOf(snap, st, in.ServiceFile)
	l.Build = dockBuildOf(dockLastBuild(st, in.Timeline), version)
	if st != nil {
		l.WakePolicy = dockWakePolicyText(st.WakePolicy)
	}
	if in.Daemon.State == "responsive" {
		l.Versions.Daemon = in.Daemon.version
	}
	l.BuildFreshness = deriveBuildFreshness(in.Daemon, in.AdoptRecord, version, now, freshContextOfSnapshot(snap, in.FreshService))
	l.Versions.Service = in.ServiceFile
	l.BuildChange = in.BuildChange
	if l.LanesFailed != "" && need == nil {
		l.Detail += " " + dockLanesFailedText(l.LanesFailed)
	}
	l.PickerState = l.Phrase
	if l.LanesFailed != "" {
		l.PickerState += " \u00B7 " + l.LanesFailed
	}
	if st != nil {
		np := st.NoProgress
		np.Text = noProgressText(np, loopHeld(st.Control, st.controlUnreadable))
		l.NoProgress = &np
		l.ModelStep = st.ModelStep
		if st.AppFormat != nil {
			l.FormatChanges = st.AppFormat.Changes
		}
		l.QuietLoop = st.QuietLoop
		l.ModelSwitch = st.ModelSwitch
		l.UsageBurn = st.UsageBurn
		if r := st.Refusals; r.Total > 0 || r.Question != "" {
			l.Refusals = &r
		}
		l.Claims = st.Claims
		if np.Availability == "flagged" {
			l.PickerState += " \u00B7 no progress"
		}
	}
	if l.Away != nil {
		l.PickerState += " · " + l.Away.Picker
		for _, d := range l.Away.Departures {
			for i := range l.Chain.Entries {
				if e := &l.Chain.Entries[i]; e.Position == d.Position {
					tone := "plain"
					if d.atLimit() {
						tone = "limit"
					}
					e.Notes = append([]dockNote{{Tone: tone, Text: d.Text}}, e.Notes...)
					if d.atLimit() {
						e.Notes = dockDropUsedUp(e.Notes, e.Usage.UsedUp)
					}
				}
			}
		}
	}
	if snap != nil {
		l.ArchiveLapsed = snap.ArchiveLapsed
		l.Naming = listNaming(l.Name, snap.Naming, false)
		l.Lineage = snap.Lineage
		mask := func(s string) string {
			if masked, _ := dockMaskNote(s); !identifiers {
				return clip(masked, dockMaxNote)
			}
			return clip(s, dockMaxNote)
		}
		if st != nil && identifiers && st.Naming.DisplayName != "" {
			l.Naming = listNaming(l.Name, &st.Naming, true)
		}
		if st != nil && st.Archived != nil && snap.Archived != nil {
			a := *snap.Archived
			a.Note = mask(st.Archived.Note)
			snap.Archived = &a
		}
		if a := snap.Archived; a != nil && a.ContinuedIn != nil && !identifiers {
			c, r := *a, *a.ContinuedIn
			r.Thread = ""
			c.ContinuedIn = &r
			snap.Archived = &c
		}
		if wt := snap.Wait; wt != nil && snap.Archived == nil && snap.Controls != nil && !snap.Controls.Paused && !snap.Controls.Stop && !snap.Controls.Completed && snap.Controls.Enabled {
			l.State, l.Phrase, l.PickerState = "waiting_on_condition", "Waiting for "+waitPhrase[wt.Until], "Waiting for "+waitPhrase[wt.Until]
			l.Detail = "It " + wt.Text + "."
			since := wt.Since
			by := "unknown"
			if in.Hold != nil {
				by = dockBy(in.Hold.Caller)
			}
			l.Waiting = &dockWaiting{Kind: "condition", By: by, Reason: "It waits for " + waitPhrase[wt.Until] + " and carries on by itself.", Since: &since}
			l.Wait, l.AlsoWaiting = wt, ""
			need = nil
		}
		if a := snap.Archived; a != nil {
			l.Archived = a
			l.State, l.Phrase, l.PickerState = "archived", "Archived", "Archived"
			l.Detail = "Archived " + archiveSince(a) + ". It needs nobody and no daemon checks it; looptender unarchive lists it normally again and resumes nothing."
			l.Can, l.AlsoWaiting, l.Waiting = []string{"unarchive"}, "", nil
			if holdsOnly(in.Client.Issues) {
				l.Can = []string{}
			}
			need = nil
		}
	}
	if !(need != nil && in.Start.unclear()) && dockLoopCheckInactive(l, snap, need, now) {
		l.Inactive = true
		need = nil
	}
	return l, need
}

const dockInactiveAfter = 72 * time.Hour

func dockLoopCheckInactive(l dockLoop, snap *clientSnapshot, need *dockNeed, now time.Time) bool {
	if snap != nil && snap.Archived != nil {
		return false
	}
	if l.Supervisor == "answering" {
		return false
	}
	if need != nil && need.Kind == "unreadable" {
		return false
	}
	if l.Moved != nil && snap != nil && snap.Runtime != nil && snap.Runtime.OverdueSince != nil && now.Sub(*snap.Runtime.OverdueSince) < dockInactiveAfter {
		return false
	}
	if l.LastCheck.At != nil && !l.LastCheck.At.IsZero() {
		return now.Sub(*l.LastCheck.At) >= dockInactiveAfter
	}
	if snap != nil && snap.Runtime != nil && snap.Runtime.OverdueSince != nil && !snap.Runtime.OverdueSince.IsZero() {
		return now.Sub(*snap.Runtime.OverdueSince) >= dockInactiveAfter
	}
	return false
}

func dockDropUsedUp(notes []dockNote, usedUp dockText) []dockNote {
	if len(usedUp) == 0 {
		return notes
	}
	out := notes[:0]
	for _, n := range notes {
		if len(n.Text) == len(usedUp) && len(n.Text) > 0 && n.Text[0].T == usedUp[0].T {
			continue
		}
		out = append(out, n)
	}
	return out
}

type dockRouteUse struct {
	Target string
	InUse  bool
	Phrase string
}

func dockUse(l dockLoop, st *statusOut) dockRouteUse {
	if st == nil || !st.TargetConfigured {
		return dockRouteUse{}
	}
	u := dockRouteUse{Target: st.Target}
	switch l.State {
	case "supervising", "waiting_on_limit", "waiting_on_network", "checks_failing":
		c := st.State.LastCheck
		if c != nil && c.At.Equal(st.State.CheckedAt) && c.Target == st.Target {
			u.InUse, u.Phrase = true, "In use now"
		} else {
			u.Phrase = "Current route, not confirmed by the last check"
		}
	case "waiting_for_you":
		u.Phrase = "Current route, loop held"
	case "paused":
		u.Phrase = "Current route, loop paused"
		if l.AlsoWaiting != "" {
			u.Phrase = "Current route, loop paused and waiting for you"
		}
	case "stopped":
		u.Phrase = "Current route, loop stopped"
	case "finished":
		u.Phrase = "Current route, loop finished"
	case "off":
		u.Phrase = "Current route, loop off"
	case "outside_hours":
		u.Phrase = "Current route, outside its hours"
	case "not_checked_recently":
		u.Phrase = "Current route, no recent check"
	default:
		u.Phrase = "Current route"
	}
	return u
}

func firstIssue(issues []string) string {
	if len(issues) == 0 {
		return ""
	}
	return issues[0]
}

func dockRole(alias string) string {
	if alias == state.Primary {
		return "main"
	}
	return "fallback"
}

func dockTool(adapter string) string {
	switch adapter {
	case "bb":
		return "BB thread"
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex CLI"
	case "cursor":
		return grokBuildName
	case "antigravity":
		return "Antigravity"
	case "sessionpipe":
		return "Sessionpipe (observed)"
	case "process":
		return "Custom command"
	case "":
		return ""
	}
	return clip(adapter, dockMaxText)
}

var dockIssues = map[string]string{
	"registry_unavailable":     "The registry could not be read.",
	"registration_unavailable": "This registration is no longer in the registry.",
	resumeUnnotedIssue:         "The resume could not be written in the loop's state folder, so the loop stays held. Run looptender resume -c CONFIG on the computer: it says what is in the way.",
	"binding_unavailable":      "Its configuration file is missing, invalid, or no longer names this loop.",
	"binding_changed":          "Its configuration changed while it was being read.",
	"registration_changed":     "Its registration changed while it was being read.",
	"transfer_pending":         "A move to another conversation is in progress.",
	"target_binding_mismatch":  "Its configured conversation does not match the one it was moved to.",
	"control_unavailable":      "Its control record could not be read.",
	"state_unavailable":        "Its check history could not be read.",
	"target_unavailable":       "Its current route is not in its configuration.",
	"window_unavailable":       "Its operating hours could not be evaluated.",
	"goal_unavailable":         "Its goal record could not be read.",
	savedHoldUnreadIssue:       "A saved stop or pause that may be for this loop could not be read, so nothing starts.",
	"cancelled":                "The read was cut off before this loop was read.",
}

func dockIssue(code string) string {
	if s, ok := dockIssues[code]; ok {
		return s
	}
	return "Some evidence is unavailable."
}

const (
	dockHoldAdvice     = "Look at the conversation, then resume the loop when it is ready to continue."
	dockHoldAdviceNote = "See the note left with the hold, and the conversation, and do what it asks: resume the loop when it can go on, or stop it if the note says its work is over."
)

const dockResumeCommand = "looptender resume -c CONFIG"

func dockHoldNeed(st *statusOut, hold *dockHold, identifiers bool) *dockNeed {
	n := &dockNeed{Kind: "held", Waiting: "unknown", By: "unknown", Reason: "It is held for a person.", Action: dockHoldAdvice, Resume: dockResumeCommand}
	cause := ""
	switch {
	case hold != nil && hold.Requested:
		n.Waiting, n.Reason = "asked", "A request file in the loop's own folder asked for a person; its note says what for. "+awaitStaysText
	case hold != nil && hold.Marked:
		switch n.By = dockBy(hold.Caller); n.By {
		case "owner_thread":
			n.Waiting, n.Reason = "asked", "Its own thread asked for a person; its note says what for. "+awaitStaysText
		case "terminal":
			n.Waiting, n.Reason = "held", "It was marked as waiting from a terminal."
		case "client":
			n.Waiting, n.Reason = "held", "It was marked as waiting from a local client, such as the menu."
		case "other_thread":
			n.Waiting, n.Reason = "held", "Another BB thread marked it as waiting for a person."
		default:
			n.Waiting, n.Reason = "held", "It was marked as waiting for a person."
		}
	case hold != nil:
		cause = hold.Cause
	case st != nil && st.State.LastCheck != nil && st.State.LastCheck.Action == "await_user":
		cause = incident.Cause(st.State.LastCheck.Reason)
	}
	const hungAction = "Retry the turn in BB, or stop the loop and resume it."
	switch cause {
	case "child_input":
		n.Waiting, n.By = "asked", "check"
		n.Reason, n.Action = "A lane is waiting for an answer. "+awaitStaysText, "Answer it in that conversation, then resume the loop."
	case "input":
		n.Waiting, n.By = "asked", "check"
		n.Reason, n.Action = "The agent is waiting on a question or a permission request. "+awaitStaysText, "Answer it in the conversation, then resume the loop."
	case "deadline":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "It reached its deadline.", "Mark it finished, or extend the deadline in its configuration and resume."
	case "send_limit":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "It reached its limit on messages sent.", "Review the work, then resume, which renews the allowance, or mark it finished."
	case "git_limit":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "No Git progress within its time limit.", progressRenewal(runtime.GOOS, "").need
		if st != nil && st.ProgressAllowance != nil && st.ProgressAllowance.Timeout != "" {
			n.Action = progressRenewal(runtime.GOOS, dockLimitDuration(st.ProgressAllowance.Timeout)).need
		}
		if st != nil && st.ProgressAllowance != nil && st.ProgressAllowance.Lanes {
			n.Reason = "No Git or lane progress within its time limit."
			if x := st.ProgressAllowance.LaneExtensions; x != nil && x.Used >= x.Max {
				n.Reason = "No Git progress within its time limit, and its lane extensions are spent."
			}
		}
	case "stall_limit":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "No progress after repeated nudges.", "See why, then resume or mark it finished."
	case incident.IdleHoldCause:
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "No commit or tracked-file change seen after idle wakes in a row; untracked files are not counted.", "See why, then resume, which wakes it again and starts the count over, or mark it finished."
	case "refusal_ask":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "The model or provider declined turn after turn, and a continue did not clear it.", "Look at the conversation, then decide how the loop goes on: looptender resume continues, looptender pause or stop ends it. Starting a fresh session from here is coming, not yet available."
		if st != nil && st.Refusals.Streak > 0 {
			n.Reason = fmt.Sprintf("The model or provider declined %d turns in a row, and a continue did not clear it.", st.Refusals.Streak)
		}
	case "restricted":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "The provider denied permission for this request or account.", "Fix the account's access, then resume for one more try, or pause or stop it."
	case incident.QueueStallCause:
		n.Waiting, n.By = "limit", "check"
		n.Reason = "No progress. Looptender skipped nudges while input was queued."
		n.Action = "Check the conversation and its queue, then resume or mark the loop finished."
		if st != nil && (strings.HasSuffix(st.Control.Note, decide.HungTurnHoldReason) || strings.HasSuffix(st.Control.Note, decide.HungTurnStoppedHoldReason)) {
			n.Action = hungAction
		}
		if st != nil && st.State.QueueDeferrals > 0 {
			n.Reason = fmt.Sprintf("No progress after %d nudge intervals. Skipped %d because input was queued.", st.State.Nudges, st.State.QueueDeferrals)
			if st.State.HeldNudges > 0 {
				n.Reason += fmt.Sprintf(" Held back %d because the turn looked hung.", st.State.HeldNudges)
			}
		}
	case "stall_limit_held":
		n.Waiting, n.By = "limit", "check"
		n.Reason, n.Action = "No progress after nudges that were held back because the turn looked hung.", hungAction
		if st != nil && st.State.Nudges > 0 {
			held := "all held back"
			if st.State.HeldNudges < st.State.Nudges {
				held = fmt.Sprintf("%d of them held back", st.State.HeldNudges)
			}
			n.Reason = fmt.Sprintf("No progress after %d nudges, %s because the turn looked hung.", st.State.Nudges, held)
		}
	}
	if (cause == "" || cause == "other") && (hold == nil || !hold.Marked) && st != nil && st.State.LastCheck != nil && st.State.LastCheck.Action == "await_user" {
		if reason, action := spendHoldNeed(st.State.LastCheck.Reason); reason != "" {
			n.Waiting, n.By, n.Reason, n.Action = "limit", "check", reason, action
		}
	}
	if st != nil && st.UnknownError != nil && (hold == nil || !hold.Marked) {
		n.Waiting, n.By = "asked", "check"
		n.Reason = unknownErrorReason + " " + st.UnknownError.usage()
		n.Action = "Run looptender status to see what the error said. Resume tries again."
		if slices.Contains(st.UnknownError.Answers, control.AnswerAsLimit) {
			if peerChainReadable {
				n.Action += " The resume --as-limit command that status prints, run from an ordinary terminal, treats it as a usage limit once."
			}
		}
	}
	if hold != nil && !hold.At.IsZero() {
		at := hold.At
		n.Since, n.SinceEvidence = &at, "hold_recorded"
	}
	if st == nil {
		return n
	}
	if note := strings.TrimSpace(st.Control.Note); note != "" {
		if n.Action == dockHoldAdvice {
			n.Action = dockHoldAdviceNote
		}
		masked, hid := dockMaskNote(note)
		n.Note, n.NoteMasked = clip(masked, dockMaxNote), hid
		if identifiers {
			n.Note = clip(note, dockMaxNote)
			if hid {
				n.MaskedNote = clip(masked, dockMaxNote)
			}
		}
	}
	if t := st.Control.UpdatedAt; n.Since == nil && !t.IsZero() {
		since := t
		n.Since, n.SinceEvidence = &since, "control_changed"
	}
	if st.TargetConfigured && st.TargetAgent.Observed {
		dockObservedHoldAdvice(n, st, cause)
	}
	return n
}

func dockObservedHoldAdvice(n *dockNeed, st *statusOut, cause string) {
	if n == nil || st == nil {
		return
	}
	gone := (cause == "" || cause == "other") && observedSessionEnded(st)
	if gone {
		n.Reason = "The observed session ended or was forgotten."
	}
	wakes := st.TargetAgent.Wakes
	hasNote := strings.TrimSpace(st.Control.Note) != ""
	if !wakes {
		switch {
		case gone:
			n.Action = "Open the session again in its own program, then resume checking; if its work is finished, stop the loop. Nothing is sent."
		case cause == "input":
			n.Action = "Answer it in the session, then resume checking; nothing is sent."
		case cause == "child_input":
			n.Action = "Answer it in that conversation, then resume checking; nothing is sent."
		case hasNote && n.Action == dockHoldAdviceNote:
			n.Action = "See the note left with the hold and the session. Resume continues checking; nothing is sent."
		case n.Action == dockHoldAdvice:
			n.Action = "Look at the session, then resume checking when it is ready; nothing is sent."
		}
		return
	}
	switch {
	case gone:
		n.Action = "Open the session again in its own program, then resume checking and idle wakes; if its work is finished, stop the loop. Nothing is sent by resuming."
	case cause == "input":
		n.Action = "Answer it in the session, then resume checking; nothing is sent by resuming."
	case cause == "child_input":
		n.Action = "Answer it in that conversation, then resume checking; nothing is sent by resuming."
	case hasNote && n.Action == dockHoldAdviceNote:
		n.Action = "See the note left with the hold and the session. Resume continues checking and idle wakes; nothing is sent by resuming."
	case n.Action == dockHoldAdvice:
		n.Action = "Look at the session, then resume checking when it is ready; resume continues checking and idle wakes, and nothing is sent by resuming."
	}
}

const dockNativeFailedFor = 72 * time.Hour

func dockNativeLanesFailed(lanes []nativelane.Lane, now time.Time) int {
	n := 0
	for _, l := range lanes {
		if l.State == nativelane.Errored && l.SettledAt != nil && !l.SettledAt.After(now) && now.Sub(*l.SettledAt) < dockNativeFailedFor {
			n++
		}
	}
	return n
}

func dockChildWork(r runsLoop, known bool) dockChildren {
	c := dockChildren{Availability: "unknown", Phrase: "Unknown"}
	if !known {
		return c
	}
	b := r.Blocker
	c.CheckedAt, c.AgeSeconds = b.CheckedAt, b.AgeSeconds
	switch b.Availability {
	case blockerBlocked, blockerHeld, blockerListed, blockerNone, blockerBeforeHold:
		c.Availability, c.Holding = "current", b.Availability == blockerBlocked
		switch b.Availability {
		case blockerHeld:
			c.Availability = "held"
		case blockerBeforeHold:
			c.Availability = "before_hold"
		}
		for _, child := range b.Children {
			switch child.Status {
			case "active":
				c.Working++
			case "awaiting_input":
				c.Stuck++
			case "error":
				c.Failed++
			}
		}
		parts := []string{}
		if c.Working > 0 {
			parts = append(parts, fmt.Sprintf("%d working", c.Working))
		}
		if c.Stuck > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting for an answer", c.Stuck))
		}
		if c.Failed > 0 {
			parts = append(parts, fmt.Sprintf("%d failed", c.Failed))
		}
		if b.OmittedChildren > 0 {
			parts = append(parts, fmt.Sprintf("%d more not itemized", b.OmittedChildren))
		}
		c.Phrase = strings.Join(parts, ", ")
		if len(parts) == 0 {
			c.Phrase = "None at the last check"
			if b.Availability == blockerBeforeHold {
				c.Phrase = "None"
			}
		}
		switch b.Availability {
		case blockerHeld:
			c.Phrase += " (as of the check that held it)"
		case blockerBeforeHold:
			c.Phrase += " (" + dockBeforeHold(b) + "; not current)"
		}
	case blockerUnknown:
		c.Phrase = "Unknown: " + dockUnknownLanes(b)
		switch b.Reason {
		case "no_open_run", "no_child_evidence_recorded":
			c.Availability, c.Phrase = "none_recorded", "None recorded"
		case "last_check_older_than_stale_after":
			c.Availability, c.Phrase = "stale", "Stale: the last listing is too old to show as current"
		}
	}
	return c
}

func dockBeforeHold(b runsBlocker) string {
	s := "as of the check before it was held"
	if b.LastCheckCause == "paused" {
		s = "as of the check before it was paused"
	}
	if b.AgeSeconds == nil {
		return s + ", at an unknown time"
	}
	if *b.AgeSeconds < 45 {
		return s + ", just now"
	}
	return s + ", " + dockSpan(time.Duration(*b.AgeSeconds)*time.Second) + " ago"
}

func dockUnknownLanes(b runsBlocker) string {
	switch b.Reason {
	case "not_refreshed_by_the_last_check":
		switch b.LastCheckCause {
		case "paused":
			return "the loop is paused, so its checks do not look at its lanes, and no complete listing was recorded before the pause"
		case "awaiting_user":
			return "the loop is held for a person, so its checks do not look at its lanes, and no complete listing was recorded before the hold"
		case "disabled":
			return "the loop is turned off, so its checks do not look at its lanes"
		case "completed":
			return "the loop is marked finished, so its checks do not look at its lanes"
		}
		return "the last check did not list the lanes, so the listing on record is from an earlier check and is not shown"
	case "child_listing_incomplete":
		return "the last check could not see every lane, and a partial list would read as the whole answer"
	case "last_check_not_recorded":
		return "no check is on record for this loop"
	case "graph_unavailable":
		return "the loop's run record cannot be read"
	case "binding_unavailable":
		return "the loop's configuration cannot be read or did not validate"
	}
	return "the records do not say why"
}

func dockLastCheck(st *statusOut, now time.Time, staleAfter time.Duration) dockCheck {
	c := dockCheck{Availability: "unknown", Phrase: "Unknown", Text: "Unknown"}
	if st == nil {
		return c
	}
	c.FailedInRow = st.State.FailedChecks
	if c.FailedInRow > 1 {
		c.Failed = fmt.Sprintf("%d checks in a row could not observe or act", c.FailedInRow)
	}
	if st.State.CheckedAt.IsZero() {
		c.Availability, c.Phrase, c.Text = "never", "No check recorded", "No check recorded yet"
		return c
	}
	at := st.State.CheckedAt
	c.At, c.AgeSeconds = &at, secondsSince(now, at)
	c.Availability = "recent"
	if now.Sub(at) > staleAfter {
		c.Availability = "stale"
	}
	c.Phrase = "Checked"
	if lc := st.State.LastCheck; lc != nil && lc.At.Equal(at) {
		c.Phrase = dockAction(lc)
	}
	c.Text = c.Phrase + " · " + dockAgo(now, at)
	return c
}

func dockAction(c *state.Check) string {
	verb := map[string]string{
		"none": "Checked; sent nothing", "wake": "Sent a wake", "nudge": "Sent a nudge", "reprompt": "Sent a re-prompt or retried the turn",
		"await_user": "Held the loop for a person", "stop": "Stopped the session", "handoff": "Moved to another route", "switch_back": "Returned to the first route",
	}[c.Action]
	if verb == "" {
		verb = "Checked"
	}
	switch {
	case c.DryRun || c.Outcome == "dry_run":
		return verb + " (dry run: nothing was sent)"
	case c.Outcome == "failed" && c.Action == "none":
		return "The check failed"
	case c.Outcome == "failed":
		return verb + ", which failed"
	}
	if incident.Cause(c.Reason) == incident.StartRefusedCause {
		return "Checked; sent nothing"
	}
	return verb
}

func dockNextCheck(snap *clientSnapshot, st *statusOut, now time.Time) dockNext {
	n := dockNext{Availability: "unknown", Phrase: "Unknown"}
	if snap == nil {
		return n
	}
	d := snap.Daemon
	switch {
	case d.State == "skipped":
		n.Detail = "the loop's looptender scheduler was not asked"
	case d.State == "not_recorded":
		n.Detail = dockUnscheduledDetail(st, now)
	case d.State != "responsive":
		n.Detail = "a looptender scheduler is on record for this loop but did not answer"
	case d.Phase == "waiting" && d.NextCheckAt != nil:
		n.Availability, n.At, n.Phrase = "known", d.NextCheckAt, "Due"
		u := dockUntil(now, *d.NextCheckAt)
		if len(u) > 0 && u[0].T != "" {
			u[0].T = dockCapital(u[0].T)
		}
		n.Text = u
	default:
		n.Availability, n.Phrase = "in_progress", "A check is running now"
	}
	return n
}

func dockUnscheduledDetail(st *statusOut, now time.Time) string {
	const next = "no looptender scheduler is on record to say when the next is due"
	if st == nil || st.Schedule.LastCheckAt == nil || st.Schedule.LastCheckAt.After(now.Add(time.Minute)) {
		return "no looptender scheduler is on record for this loop, and one outside looptender is not visible"
	}
	last := "the last check ran " + dockAgo(now, *st.Schedule.LastCheckAt)
	if r := st.Schedule.StartedBy; r != nil && r.Source == state.RoutineBBAutomation {
		last += ", started by a BB automation"
	}
	ticks := st.Schedule.CheckedBy == "ticks"
	if g := st.Schedule.sch.Recent; g > 0 {
		out := last + ", and recent checks ran about " + dockSpan(g) + " apart (past checks, not a forecast). " + dockCapital(next) + "."
		if ticks {
			out += " Checks come from a scheduler that is not recorded (ticks): each tick runs the build at the path that scheduler calls."
		}
		return out
	}
	out := last + ". " + dockCapital(next) + "."
	if ticks {
		out += " Its checks are ticks from a scheduler not on record."
	}
	return out
}

func dockFallbackReadiness(st *statusOut, chain *dockChainInput) dockFallbacks {
	switch {
	case chain != nil && len(chain.Candidates) == 0:
		return dockFallbacks{Availability: "none_configured", Phrase: "None set up"}
	case st != nil && st.Redundancy != nil:
		s := st.Redundancy
		f := dockFallbacks{Availability: "known", Ready: len(s.Healthy), Eligible: len(s.Eligible), Needed: s.Min, Enough: s.Meets}
		f.Phrase = fmt.Sprintf("%d of %d ready", f.Ready, f.Eligible)
		if f.Eligible == 0 {
			f.Phrase = "None eligible to take over"
		}
		return f
	}
	return dockFallbacks{Availability: "unknown", Phrase: "Unknown"}
}

func dockWindowName(key string) string {
	if name := accounts.ClaudeWindowModel(key); name != "" {
		return name + " week"
	}
	switch key {
	case "five_hour":
		return "5-hour"
	case "seven_day":
		return "7-day"
	}
	return clip(strings.ReplaceAll(key, "_", " "), 24)
}

func dockLimits(st *statusOut, now time.Time) []dockLimit {
	out := []dockLimit{}
	if a := st.SendAllowance; a != nil {
		l := dockLimit{Label: "Messages sent", Max: &a.Max, Reached: a.Reached}
		if a.Used != nil {
			l.Used = a.Used
			l.Phrase = fmt.Sprintf("%d of %d", *a.Used, a.Max)
		} else {
			l.Unknown, l.Phrase = true, fmt.Sprintf("Unknown of %d", a.Max)
		}
		out = append(out, l)
	}
	if st.Deadline != "" {
		l := dockLimit{Label: "Deadline", Phrase: clip(st.Deadline, 40), Reached: st.DeadlineReached}
		if t, err := time.Parse(time.RFC3339, st.Deadline); err == nil {
			l.Phrase = t.UTC().Format(time.RFC3339)
			l.Text = txt(tm(t, "datetime"))
		}
		out = append(out, l)
	}
	if p := st.ProgressAllowance; p != nil {
		l := dockLimit{Label: "Time without Git progress", Reached: p.Due}
		if p.Lanes {
			l.Label = "Time without Git or lane progress"
		}
		switch {
		case p.Error != "":
			l.Unknown, l.Phrase = true, "Unknown (limit "+dockLimitDuration(p.Timeout)+")"
		case p.BaselinePending:
			l.Phrase = "Not measured yet (limit " + dockLimitDuration(p.Timeout) + ")"
		case p.ChangedAt != nil:
			l.Phrase = dockDuration(now.Sub(*p.ChangedAt)-p.Held) + " of " + dockLimitDuration(p.Timeout)
			if p.Lanes {
				l.Phrase += " · last: " + progressEvidenceWords(p.ChangedBy)
				if p.ExtendedUntil != nil && p.GitChangedAt != nil {
					l.Phrase += " · extended by lane activity; Git progress " + dockDuration(now.Sub(*p.GitChangedAt)) + " ago"
				}
				if x := p.LaneExtensions; x != nil {
					l.Phrase += fmt.Sprintf(" · lane extensions %d of %d", x.Used, x.Max)
				}
			}
		}
		if p.Due {
			l.Effect = progressRenewal(runtime.GOOS, dockLimitDuration(p.Timeout)).effect
			if p.Lanes {
				l.Effect += dockLaneProgressLimitEffect
			}
		}
		out = append(out, l)
	}
	if n := st.NewThreads; n.Created > 0 || n.Pending {
		used, limit := int64(n.Created), int64(n.Max)
		out = append(out, dockLimit{Label: "New conversations created", Used: &used, Max: &limit, Reached: n.Created >= n.Max, Phrase: fmt.Sprintf("%d of %d", n.Created, n.Max)})
	}
	if len(out) == 0 && st.WorkBounds.Unbounded {
		out = append(out, dockLimit{Label: "", Phrase: "None set"})
	} else if len(out) == 0 && len(st.WorkBounds.Limits) == 0 && st.PrimaryAgent.Observed && !st.PrimaryAgent.Wakes {
		out = append(out, dockLimit{Label: "", Phrase: "None set; nothing is sent"})
	}
	for i := range out {
		if len(out[i].Text) == 0 {
			out[i].Text = txt(out[i].Phrase)
		}
	}
	return out
}

const dockLaneProgressLimitEffect = " Lane extensions already used stay used until Git progresses."

func dockDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	m := int(d.Round(time.Minute) / time.Minute)
	part := func(n int, unit string) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf(" %d %s", n, unit)
	}
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m < 48*60:
		return fmt.Sprintf("%d h", m/60) + part(m%60, "min")
	}
	return fmt.Sprintf("%d days", m/(24*60)) + part(m%(24*60)/60, "h")
}

func dockLimitDuration(s string) string {
	d, err := time.ParseDuration(s)
	if err != nil {
		return clip(s, 40)
	}
	return dockDuration(d)
}

func dockUsageOf(v usageView, now time.Time) dockUsageTarget {
	t := dockUsageTarget{Availability: v.State, ObservedAt: v.ObservedAt, AgeSeconds: v.AgeSeconds, Windows: []dockUsageWindow{}, ReadLine: "No usage reading"}
	if t.Availability != "available" && t.Availability != "stale" {
		t.Availability = "unavailable"
		return t
	}
	if v.ObservedAt != nil {
		t.ReadLine = "Usage read " + dockAgo(now, *v.ObservedAt)
	}
	for _, w := range v.Windows {
		win := dockUsageWindow{Name: dockWindowName(w.Key), UsedPercent: min(100, max(0, usagePercent(w.Used))), Stale: w.Stale}
		if !w.Stale {
			win.Projection = dockProjection(w.Projection, w.ResetsAt)
			if w.Projection.needsReadings() && v.ProbesOnly {
				t.ReadingsNote = readingsNote
			}
		}
		far := w.ResetsAt != nil && !w.ResetsAt.IsZero() && !dockSaneReset(now, w.ResetsAt)
		if dockSaneReset(now, w.ResetsAt) {
			win.ResetsAt = w.ResetsAt
			if w.Stale {
				win.Reset = txt("That window ended ", tm(*w.ResetsAt, "clock"))
			} else {
				win.Reset = txt("Resets ", dockUntil(now, *w.ResetsAt))
			}
		}
		if far {
			win.Reset = txt("Reported to reset more than a year away; not shown")
		}
		if len(t.UsedUp) == 0 && !win.Stale && win.UsedPercent >= 100 && v.ObservedAt != nil {
			s := txt(dockCapital(win.Name) + " allowance used up when read " + dockAgo(now, *v.ObservedAt))
			switch {
			case win.ResetsAt != nil:
				s = txt(s, "; resets ", dockUntil(now, *win.ResetsAt), ".")
			case far:
				s = txt(s, "; the reported reset is more than a year away and is not shown.")
			default:
				s = txt(s, "; no reset time was reported.")
			}
			t.UsedUp = s
		}
		if len(t.Windows) >= dockMaxWindows {
			t.Omitted++
			continue
		}
		t.Windows = append(t.Windows, win)
	}
	return t
}

func dockProjection(p projectionView, resetsAt *time.Time) dockText {
	if p.State == "" {
		return nil
	}
	parts := p.words(resetsAt, func(t time.Time) any { return tm(t, "datetime") }, dockSpan)
	if first, ok := parts[0].(string); ok {
		parts[0] = dockCapital(first)
	}
	return txt(parts...)
}

func dockHandoffChain(in *dockChainInput, use dockRouteUse, test dockTesting, f dockFallbacks, now time.Time, identifiers bool) dockChain {
	c := dockChain{Availability: "unknown", HandoffOn: []string{}, Entries: []dockChainEntry{}}
	if in == nil {
		c.How = "Unknown: its configuration could not be read."
		return c
	}
	c.Standard = in.Standard
	for _, class := range in.FailoverOn {
		c.HandoffOn = append(c.HandoffOn, clip(class, 40))
	}
	entry := func(pos int, cand config.Candidate) dockChainEntry {
		ref := refOf(cand.Agent)
		tool, model, group, provider, effort := dockTool(ref.Adapter), clip(ref.Model, dockMaxText), clip(ref.Group, dockMaxText), clip(ref.Provider, dockMaxText), dockEffort(cand.Agent)
		identity := probe.UsageIdentity(cand)
		e := dockChainEntry{Position: pos, Tool: tool, Provider: provider,
			Route: dockRouteKey(ref.Provider, ref.Group, ref.Model, effort, ref.Adapter, identity), Account: group, Effort: effort, Model: model,
			Disabled: cand.Disabled, Readiness: "unknown", Phrase: "Unknown", Notes: []dockNote{}, After: []string{},
			Usage: dockUsageTarget{Availability: "unavailable", Windows: []dockUsageWindow{}, ReadLine: "No usage reading"}}
		if identifiers {
			e.ID = clip(cand.ID, dockMaxText)
		}
		if use.Target != "" && cand.ID == use.Target {
			e.Current, e.InUse, e.Use = true, use.InUse, use.Phrase
		}
		e.Enter, e.Source = dockEnter(pos, cand.Agent, in.Primary.Agent), "own"
		if pos == 0 {
			e.Source = "loop"
		}
		e.Title = dockRouteTitle(tool, model)
		e.TitleAccount = dockTitleAccount(e.Title, group, provider)
		e.Meta = dockRouteMeta(tool, model, group, provider, effort, e.Enter)
		if e.ID != "" {
			e.Named = "named " + e.ID + " in its configuration"
		}
		return e
	}
	main := entry(0, in.Primary)
	main.Readiness, main.Phrase = "main", "First route"
	if in.PrimaryUse != nil {
		main.Usage = dockUsageOf(*in.PrimaryUse, now)
	}
	if main.Usage.Availability == "unavailable" && main.Current {
		main.Usage.Reason = "a loop's current route is not tested"
	}
	if len(main.Usage.UsedUp) > 0 {
		main.Notes = append(main.Notes, dockNote{Tone: "limit", Text: main.Usage.UsedUp})
	}
	main.identity = dockAccountIdentity(in.Primary, main.Usage)
	main.CatalogAccount, main.acct = dockCatalogAccount(in, in.Primary.Agent), dockAccountFactsOf(in.Primary.Agent)
	main.ObservedAccount = dockObservedAccount(in, in.Primary.Agent, main.CatalogAccount, now)
	c.Entries = append(c.Entries, main)
	if len(in.Candidates) == 0 {
		c.Availability = "none_configured"
		c.How, c.Brief = "Nothing takes over if the first route cannot continue.", "No other routes set up"
		return c
	}
	c.Availability = "known"
	rows := map[string]candidateRow{}
	if in.Summary != nil {
		for _, r := range in.Summary.Candidates {
			rows[r.ID] = r
		}
	}
	for i, cand := range in.Candidates {
		if len(c.Entries) > dockMaxChain {
			c.Omitted++
			continue
		}
		e := entry(i+1, cand)
		row, ok := rows[cand.ID]
		age := ""
		if ok && row.Last != nil && !row.Last.At.IsZero() {
			at := row.Last.At
			e.ProbedAt, e.ProbeAge = &at, secondsSince(now, at)
			age = dockAgo(now, at)
			e.probeOK = row.Last.OK
		}
		notTested := ""
		switch {
		case test.notWhile != "":
			notTested = "not tested again " + test.notWhile
		case test.off:
			notTested = "scheduled tests are off for this loop"
		case test.eligible != nil && !test.eligible[cand.ID]:
			notTested = "not tested while the loop runs on a route in the same account group"
		case in.Due[cand.ID] == "scheduled probes are off":
			notTested = "scheduled tests are off for this loop"
		case in.Due[cand.ID] == "daily cap reached":
			notTested = "the day's tests are used up"
		}
		if ok && row.Last != nil {
			e.probeClass = row.Last.ErrorClass
		}
		if ok {
			e.Usage = dockUsageOf(row.Usage, now)
		}
		switch {
		case cand.Disabled:
			e.Readiness, e.Phrase = "disabled", "Turned off in its configuration"
		case in.Summary == nil || !ok:
			c.Availability = "unknown"
			e.Phrase = "Readiness unknown: its test history could not be read"
		case e.Current && (row.Last == nil || row.Last.OK):
			e.Readiness, e.Phrase = "current", e.Use
			if age != "" {
				e.After = append(e.After, "Not tested while it is the loop's route; last tested "+age+".")
			}
		case row.Last == nil:
			e.Readiness, e.Phrase = "not_probed", "Not tested yet"
			if notTested != "" {
				e.Phrase += "; " + notTested
			}
		case row.Healthy:
			e.Readiness, e.Phrase = "ready", "Ready: passed its test "+age
			if in.ProbeEvery > 0 && now.Sub(row.Last.At) > in.ProbeEvery {
				if notTested != "" {
					e.Readiness, e.Phrase = "ready_overdue", "Ready: passed its test "+age+"; "+notTested
				} else {
					e.Readiness, e.Phrase = "ready_overdue", "Passed its test "+age+"; a new test is overdue (it is tested every "+dockDuration(in.ProbeEvery)+")"
				}
			}
		default:
			if row.Last.ErrorClass == "rate_limit" {
				if expired, note := dockRateLimitExpired(row.Last.At, e.Usage, now, true, 0); expired {
					e.Readiness, e.Phrase = "unknown", dockProbePhrase(row.Last.OK, row.Last.ErrorClass, age)+"; "+note
				} else {
					e.Readiness, e.Phrase = "not_ready", dockProbePhrase(row.Last.OK, row.Last.ErrorClass, age)
				}
			} else {
				e.Readiness, e.Phrase = "not_ready", dockProbePhrase(row.Last.OK, row.Last.ErrorClass, age)
			}
			if row.Last.OK && notTested != "" {
				e.Phrase += "; " + notTested
			}
		}
		if e.Usage.Availability == "unavailable" {
			e.Usage.Reason = dockUsageReason(cand, row, ok, e.Current)
		}
		if len(e.Usage.UsedUp) > 0 {
			e.Notes = append(e.Notes, dockNote{Tone: "limit", Text: e.Usage.UsedUp})
		}
		e.identity = dockAccountIdentity(cand, e.Usage)
		e.CatalogAccount, e.acct = dockCatalogAccount(in, cand.Agent), dockAccountFactsOf(cand.Agent)
		e.ObservedAccount = dockObservedAccount(in, cand.Agent, e.CatalogAccount, now)
		c.Entries = append(c.Entries, e)
	}
	if c.Omitted > 0 {
		c.More = dockPlural(c.Omitted, "more route is", "more routes are") + " not shown."
	}
	count := len(in.Candidates)
	if words := dockHandoffClasses(c.HandoffOn); words != "" {
		c.How = "This loop's own list, in order of preference. It moves automatically on " + words + ", to the first ready route below."
	} else {
		c.How = "This loop's own list, in order of preference. Automatic moves are off; " + dockPlural(count, "other route is", "other routes are") + " set up for a manual move."
	}
	switch {
	case f.Availability != "known":
		c.Brief = "Readiness of other routes unknown"
	case f.Ready == 0 && f.Eligible > 0:
		c.Brief, c.Short = "No standby route is ready", true
		for _, e := range c.Entries {
			if e.Current && e.Readiness == "current" {
				c.Brief += "; " + dockCurrentUnaffected
				break
			}
		}
	case f.Ready == 0:
		c.Brief, c.Short = "No other route is eligible to take over", true
	default:
		c.Brief, c.Short = fmt.Sprintf("%d of %d other routes ready", f.Ready, f.Eligible), !f.Enough
	}
	return c
}

const dockCurrentUnaffected = "its current route is unaffected"

func dockAccountIdentity(c config.Candidate, u dockUsageTarget) string {
	if len(c.ProbeEnv()) == 0 && c.ProbeCLI() == "" && u.Availability == "unavailable" {
		return ""
	}
	return probe.UsageIdentity(c)
}

func dockEnter(pos int, a, first config.Agent) string {
	switch {
	case pos == 0:
		return "first"
	case a.BB != nil && a.BB.NewThread:
		return "new_conversation"
	case a.BB != nil && first.BB != nil && a.BB.Thread != "" && a.BB.Thread == first.BB.Thread:
		return "same_conversation"
	case a.BB != nil:
		return "other_conversation"
	case a.Adapter == "process":
		return "command"
	}
	return "headless"
}

func dockUsageReason(cand config.Candidate, row candidateRow, known, current bool) string {
	switch {
	case cand.Disabled:
		return "it is turned off, so it is not tested"
	case !known:
		return ""
	case row.Last == nil && current:
		return "a loop's current route is not tested"
	case row.Last == nil:
		return "it has not been tested yet"
	case row.Last.Kind == "command":
		return "this kind of test does not report usage"
	case row.Last.Kind == "codex" && row.Last.OK:
		return "a passing Codex test does not report usage"
	}
	return ""
}

func dockProbePhrase(ok bool, class, age string) string {
	if ok {
		return "Passed its test " + age + ", too long ago to count as ready"
	}
	what := "Failed its test"
	switch class {
	case "rate_limit":
		what = "Hit a usage limit when tested"
	case "auth":
		what = "Sign-in failed when tested"
	case "network":
		what = "Could not be reached when tested"
	case "overloaded":
		what = "Provider overloaded when tested"
	}
	return what + " " + age
}

func dockWakePolicyText(w *wakePolicyStatus) dockText {
	if w == nil {
		return nil
	}
	var parts []string
	switch {
	case w.Source == prompt.PolicyUnavailable:
		parts = append(parts, "Its prompt file is unavailable; no prompt text was accepted. Check the file and its access.")
	case w.RecordState == "unavailable":
		parts = append(parts, "Its policy record cannot be checked. The accepted prompt file is used without policy updates.")
	case w.Source == prompt.PolicyCustom:
		parts = append(parts, "Its prompt file is hand-edited, so it is sent exactly as written and does not receive updates to the standing wake policy.")
	case w.Source == prompt.PolicyGenerated && w.Recorded:
		parts = append(parts, "Its prompt file was edited after it was recorded as following updates, so it no longer follows them.")
	case w.Source == prompt.PolicyGenerated:
		parts = append(parts, fmt.Sprintf("Its prompt file matches generated wording version %d but is not recorded as following updates, so it is sent exactly as written.", w.FileVersion))
	}
	if w.CommandPrefix == prefixOtherBuild || w.CommandPrefix == prefixMissing || len(w.CommandPrograms) > 0 {
		parts = append(parts, "The commands in its prompt run a program that is not the one installed, or that does not exist, so the agent's complete and await-user commands may fail.")
	}
	if w.CommandProgramsNotLooked > 0 || w.CommandProgramsUnchecked {
		parts = append(parts, "Not every program its prompt names was checked.")
	}
	if len(parts) == 0 {
		return nil
	}
	return txt(strings.Join(parts, " ") + " `looptender prompt-policy show` says more.")
}

func dockControlWord(snap *clientSnapshot) string {
	if snap.ControlState != "" {
		return snap.ControlState
	}
	c := snap.Controls
	return control.File{Enabled: c.Enabled, Paused: c.Paused, Stop: c.Stop, AwaitingUser: c.AwaitingUser, Completed: c.Completed}.Summary()
}

func dockLoopPriority(l dockLoop) int {
	if l.State == "archived" {
		return dockStatePriority["archived"] + 1
	}
	if l.Inactive {
		return dockStatePriority["archived"]
	}
	if l.State == "paused" && l.AlsoWaiting != "" {
		return dockStatePriority["waiting_for_you"]
	}
	return dockStatePriority[l.State]
}

type dockCheckedBy struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func dockCheckedByOf(snap *clientSnapshot, st *statusOut, serviceFile string) dockCheckedBy {
	if snap == nil {
		return dockCheckedBy{"unknown", "How it is checked is unknown."}
	}
	switch d := snap.Daemon; {
	case d.State == "skipped":
		return dockCheckedBy{"unknown", "Its scheduler was not asked."}
	case d.State == "responsive":
		if serviceFile != "" {
			return dockCheckedBy{"service", "Checked by its daemon, as a service."}
		}
		return dockCheckedBy{"daemon", "Checked by its daemon."}
	case d.State != "not_recorded":
		return dockCheckedBy{"unknown", "Its scheduler did not answer."}
	}
	if r := stSupervisorRefusal(st); r != nil && r.ServiceStopped {
		return dockCheckedBy{"service_stopped", "Its service was refused and stopped: " + r.serviceWhy() + ". " + r.serviceFix()}
	}
	if st != nil && st.SupervisorStartRefused.ownershipStop() {
		return dockCheckedBy{"stopped", "Its daemon stopped when the loop's owner changed. Start one from the owning thread."}
	}
	if st != nil && st.Schedule.CheckedBy == "ticks" {
		return dockCheckedBy{"ticks", "Checked by ticks from a scheduler not on record."}
	}
	if st != nil && st.Schedule.LastCheckAt == nil && !st.Schedule.Overdue {
		return dockCheckedBy{"none", "Not checked yet."}
	}
	return dockCheckedBy{"none", "Nothing on record checks it."}
}

func stSupervisorRefusal(st *statusOut) *startRefusal {
	if st == nil {
		return nil
	}
	return st.SupervisorStartRefused
}

type dockDiskSpace struct {
	Level          string `json:"level"`
	Message        string `json:"message"`
	AvailableBytes uint64 `json:"availableBytes"`
	TotalBytes     uint64 `json:"totalBytes"`
}

type dockVolume struct {
	dockDiskSpace
	Loops []string `json:"loops"`
	id    string
}

func dockAddVolume(vs []dockVolume, d diskSpaceStatus, key string) []dockVolume {
	if d.volume != "" {
		for i := range vs {
			if vs[i].id == d.volume {
				vs[i].Loops = append(vs[i].Loops, key)
				if d.AvailableBytes < vs[i].AvailableBytes {
					vs[i].dockDiskSpace = dockDiskSpace{Level: d.Level, Message: d.Message, AvailableBytes: d.AvailableBytes, TotalBytes: d.TotalBytes}
				}
				return vs
			}
		}
	}
	return append(vs, dockVolume{dockDiskSpace: dockDiskSpace{Level: d.Level, Message: d.Message, AvailableBytes: d.AvailableBytes, TotalBytes: d.TotalBytes}, Loops: []string{key}, id: d.volume})
}

func dockNoteState(l dockLoop) string {
	if l.State == "paused" && l.AlsoWaiting != "" {
		return "paused_and_waiting"
	}
	return l.State
}

type dockSharedAccountNeed struct {
	Key          string                          `json:"key"`
	Handle       string                          `json:"handle"`
	Label        string                          `json:"label"`
	Provider     string                          `json:"provider"`
	Code         string                          `json:"code"`
	Trigger      string                          `json:"trigger"`
	Window       string                          `json:"window"`
	Loops        []string                        `json:"loops"`
	Aliases      []string                        `json:"aliases,omitempty"`
	Text         string                          `json:"text"`
	Note         string                          `json:"note,omitempty"`
	Alternatives []accountuse.AlternativeAccount `json:"alternatives,omitempty"`
}

func dockSharedAccountWarnings(uses []accountuse.AccountUse) []dockSharedAccountNeed {
	if len(uses) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []dockSharedAccountNeed
	for _, u := range uses {
		w := u.Warning
		if w == nil || w.Code != "shared_near_limit" {
			continue
		}
		key := u.Handle
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(u.Provider)) + ":" + strings.ToLower(strings.TrimSpace(u.Label))
		}
		if key == ":" || seen[key] {
			continue
		}
		seen[key] = true
		loops := make([]string, 0, len(u.Loops))
		for _, lu := range u.Loops {
			if lu.Loop != "" {
				loops = append(loops, lu.Loop)
			}
		}
		var aliases []string
		if len(u.Entries) > 1 {
			for _, e := range u.Entries[1:] {
				if e.Label != "" {
					aliases = append(aliases, e.Label)
				}
			}
		}
		out = append(out, dockSharedAccountNeed{
			Key:          key,
			Handle:       u.Handle,
			Label:        u.Label,
			Provider:     u.Provider,
			Code:         w.Code,
			Trigger:      w.Trigger,
			Window:       w.Window,
			Loops:        loops,
			Aliases:      aliases,
			Text:         w.Text,
			Note:         w.Note,
			Alternatives: w.Alternatives,
		})
	}
	return out
}

var waitPhrase = map[string]string{"host-session": "the login session", "network": "the network", "time": "a time", "limit-reset": "a usage-limit reset"}

func dockCurrentRouteAccount(entries []dockChainEntry) *observedAccount {
	for _, e := range entries {
		if e.Current {
			return e.ObservedAccount
		}
	}
	if len(entries) > 0 {
		return entries[0].ObservedAccount
	}
	return nil
}

func (w *dockLimitWait) untold() string {
	if w == nil || w.Passed {
		return ""
	}
	switch w.Told {
	case "no_report_section":
		return " Nobody was told: the loop had no report section when the wait was recorded. Adding a route that can take over would let it continue before the reset."
	case "not_subscribed":
		return " Nobody was told: limit_wait was not among the reported events."
	case "report_failed":
		return " Its limit_wait report failed; delivery is not confirmed."
	}
	return ""
}
