// Package routeplan computes the ordered Route Ladder view, single worst-state
// badge per rung, Armed summary, and What-if failover simulation from saved
// structured route, account, probe, limit, and loop-budget inputs.
//
// It is pure and side-effect-free: it reads no files, spawns no commands,
// makes no network calls, and never mutates configuration or loop controls.
package routeplan

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// SchemaVersion is the JSON contract version emitted by Plan.
const SchemaVersion = 1

// Scope values for PlanInput and PlanResult.
const (
	ScopeStandard = "standard"
	ScopeLoop     = "loop"
)

// TriggersOnlyUsageLimits states the invariant that failover happens only on
// provider usage limits, never on refusals, policy blocks, or unknown errors.
const TriggersOnlyUsageLimits = "usage_limits_only"

// Takeover modes describing how a rung receives a loop.
const (
	TakeoverSameThread = "same_thread"
	TakeoverNewThread  = "new_thread"
	TakeoverHeadless   = "headless"
)

// Probe statuses for a rung.
const (
	ProbeOK      = "ok"
	ProbeFailed  = "failed"
	ProbeNone    = "none"
	ProbeRunning = "running"
)

// Health statuses for a rung.
const (
	HealthOK               = "ok"
	HealthSignedOut        = "signed_out"
	HealthRestricted       = "restricted"
	HealthModelUnavailable = "model_unavailable"
)

// Limit evidence sources.
const (
	LimitSourceHeader   = "header"
	LimitSourceEstimate = "estimate"
	LimitSourceRecorded = "recorded"
)

// Resolved single worst-state badges, in strict precedence order (worst wins).
const (
	BadgeSignedOut        = "signed_out"
	BadgeRestricted       = "restricted"
	BadgeModelUnavailable = "model_unavailable"
	BadgeTestFailed       = "test_failed"
	BadgeNeedsTest        = "needs_test"
	BadgeThreadsOff       = "threads_off"
	BadgeThreadsSpent     = "threads_spent"
	BadgeSameLogin        = "same_login"
	BadgeTesting          = "testing"
	BadgeLimit            = "limit"
	BadgeLimitUnknown     = "limit_unknown"
	BadgeSpacing          = "spacing"
	BadgeRunning          = "running"
	BadgeReady            = "ready"
)

// Badge tones for calm UI rendering (Ready is neutral, never green).
const (
	ToneRed     = "red"
	ToneAmber   = "amber"
	ToneBrand   = "brand"
	ToneNeutral = "neutral"
)

// Armed summary states computed solely by the planner.
const (
	ArmedReady    = "armed"
	ArmedPartial  = "partial"
	ArmedNotArmed = "not_armed"
	ArmedPaused   = "paused"
)

// Simulation outcomes.
const (
	OutcomeTakesOver    = "takes_over"
	OutcomePauses       = "pauses"
	OutcomeStopsRefusal = "stops_refusal"
)

// Simulation step actions.
const (
	ActionSameThread = "same_thread"
	ActionNewThread  = "new_thread"
	ActionHeadless   = "headless"
	ActionSkipped    = "skipped"
	ActionStops      = "stops"
	ActionPauses     = "pauses"
)

// Simulation step reasons.
const (
	ReasonLimited                 = "limited"
	ReasonSwitchAt                = "switch_at"
	ReasonSkippedDisabled         = "skipped_disabled"
	ReasonSkippedSignedOut        = "skipped_signed_out"
	ReasonSkippedRestricted       = "skipped_restricted"
	ReasonSkippedModelUnavailable = "skipped_model_unavailable"
	ReasonSkippedTestFailed       = "skipped_test_failed"
	ReasonSkippedNeedsTest        = "skipped_needs_test"
	ReasonSkippedThreadsOff       = "skipped_threads_off"
	ReasonSkippedThreadsSpent     = "skipped_threads_spent"
	ReasonSkippedSameLogin        = "skipped_same_login"
	ReasonSkippedSpacing          = "skipped_spacing"
	ReasonStopsRefusal            = "stops_refusal"
	ReasonEndOfLadder             = "end_of_ladder"
	ReasonEligible                = "eligible"
)

// BadgePrecedence defines the exact worst-state-wins ordering across all 14
// rung badge states. Lower index wins.
var BadgePrecedence = []string{
	BadgeSignedOut,
	BadgeRestricted,
	BadgeModelUnavailable,
	BadgeTestFailed,
	BadgeNeedsTest,
	BadgeThreadsOff,
	BadgeThreadsSpent,
	BadgeSameLogin,
	BadgeTesting,
	BadgeLimit,
	BadgeLimitUnknown,
	BadgeSpacing,
	BadgeRunning,
	BadgeReady,
}

// ProbeState summarizes the latest saved probe for a rung.
type ProbeState struct {
	Status string     `json:"status"` // ok, failed, none, running
	At     *time.Time `json:"at,omitempty"`
	Reason string     `json:"reason,omitempty"`
}

// LimitState summarizes whether a rung is currently at a usage limit.
type LimitState struct {
	Active   bool       `json:"active"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Source   string     `json:"source,omitempty"` // header, estimate, recorded
}

// NewThreadsBudget summarizes a loop's opt-in new-thread allowance and spacing.
type NewThreadsBudget struct {
	Enabled       bool       `json:"enabled"`
	Max           int        `json:"max"`
	Used          int        `json:"used"`
	NextAllowedAt *time.Time `json:"nextAllowedAt,omitempty"`
}

// UsageSummary counts loops following standard routes vs custom orders.
type UsageSummary struct {
	Loops  int `json:"loops"`
	Custom int `json:"custom"`
}

// RungInput is one configured route fed into the pure planner. Sensitive
// comparison keys (LoginFingerprint, ConfigDirKey) are used internally to
// compute SameLoginAs and are never emitted in PlanResult.
type RungInput struct {
	ID               string
	Provider         string
	AccountHandle    string
	AccountLabel     string
	LoginFingerprint string `json:"-"`
	ConfigDirKey     string `json:"-"`
	Group            string
	Host             string
	Model            string
	Effort           string
	Takeover         string
	Probe            ProbeState
	Limit            LimitState
	Health           string
	RunningLoops     int
	Disabled         bool
	SwitchAt         float64
	UsedPercent      *float64
}

// Draft describes an unsaved Edit-mode preview mutation applied in memory only.
type Draft struct {
	Order             []string           `json:"order,omitempty"`
	Disabled          []string           `json:"disabled,omitempty"`
	NewThreadsEnabled *bool              `json:"newThreadsEnabled,omitempty"`
	SwitchAt          map[string]float64 `json:"switchAt,omitempty"`
}

// PlanInput is the complete pure input to Plan.
type PlanInput struct {
	Scope        string
	LoopKey      string
	LoopName     string
	UsesStandard bool
	Revision     string
	Draft        bool
	HostIsChat   bool
	NewThreads   NewThreadsBudget
	Usage        UsageSummary
	Rungs        []RungInput
	LimitedRanks []int
	LimitedIDs   []string
	Now          time.Time
}

// Rung is one resolved rung in the ordered route ladder.
type Rung struct {
	ID            string     `json:"id"`
	Rank          int        `json:"rank"`
	Primary       bool       `json:"primary"`
	Provider      string     `json:"provider"`
	AccountHandle string     `json:"accountHandle,omitempty"`
	AccountLabel  string     `json:"accountLabel,omitempty"`
	Group         string     `json:"group,omitempty"`
	Host          string     `json:"host,omitempty"`
	Model         string     `json:"model,omitempty"`
	Effort        string     `json:"effort,omitempty"`
	Takeover      string     `json:"takeover"`
	Probe         ProbeState `json:"probe"`
	Limit         LimitState `json:"limit"`
	Health        string     `json:"health"`
	SameLoginAs   string     `json:"sameLoginAs,omitempty"`
	SameLoginRank int        `json:"sameLoginRank,omitempty"`
	RunningLoops  int        `json:"runningLoops"`
	Disabled      bool       `json:"disabled,omitempty"`
	SwitchAt      float64    `json:"switchAt,omitempty"`
	UsedPercent   *float64   `json:"usedPercent,omitempty"`
	Badge         string     `json:"badge"`
	BadgeTone     string     `json:"badgeTone"`
	BadgeLabel    string     `json:"badgeLabel"`
	BadgeTooltip  string     `json:"badgeTooltip"`
	Capability    string     `json:"capability"`
	Reachable     bool       `json:"reachable"`
	SkipReason    string     `json:"skipReason,omitempty"`
}

// ArmedSummary is the single planner-computed answer to whether failover is
// ready right now.
type ArmedSummary struct {
	State       string     `json:"state"` // armed, partial, not_armed, paused
	Label       string     `json:"label"`
	ReadyCount  int        `json:"readyCount"`
	TotalCount  int        `json:"totalCount"`
	BackupCount int        `json:"backupCount"`
	NeedsAction int        `json:"needsAction"`
	Reason      string     `json:"reason"`
	ResumesAt   *time.Time `json:"resumesAt,omitempty"`
}

// SimStep is one hop or stop along a simulated failover path.
type SimStep struct {
	From     string `json:"from"`
	To       string `json:"to"`
	FromRank int    `json:"fromRank"`
	ToRank   int    `json:"toRank"`
	Action   string `json:"action"`
	Reason   string `json:"reason"`
	Label    string `json:"label"`
}

// Simulation is the step-by-step trace of a What-if usage-limit query.
type Simulation struct {
	LimitedRanks []int      `json:"limitedRanks"`
	LimitedIDs   []string   `json:"limitedIds"`
	Steps        []SimStep  `json:"steps"`
	Outcome      string     `json:"outcome"` // takes_over, pauses, stops_refusal
	WinnerID     string     `json:"winnerId,omitempty"`
	WinnerRank   int        `json:"winnerRank,omitempty"`
	ReturnsAt    *time.Time `json:"returnsAt,omitempty"`
	Verdict      string     `json:"verdict"`
	FixHint      string     `json:"fixHint,omitempty"`
}

// PlanResult is the complete JSON payload returned by Plan and /api/routes/plan.
type PlanResult struct {
	SchemaVersion int              `json:"schemaVersion"`
	Scope         string           `json:"scope"`
	LoopKey       string           `json:"loopKey,omitempty"`
	LoopName      string           `json:"loopName,omitempty"`
	UsesStandard  bool             `json:"usesStandard,omitempty"`
	Revision      string           `json:"revision,omitempty"`
	Draft         bool             `json:"draft,omitempty"`
	Triggers      string           `json:"triggers"`
	Ladder        []Rung           `json:"ladder"`
	NewThreads    NewThreadsBudget `json:"newThreads"`
	Armed         ArmedSummary     `json:"armed"`
	Usage         UsageSummary     `json:"usage"`
	Simulation    *Simulation      `json:"simulation,omitempty"`
}

// ApplyDraft validates and applies an unsaved Edit-mode draft to a copy of the
// saved rungs and new-thread budget. When draft.Order is provided it must be an
// exact permutation of saved rung IDs (no omissions, duplicates, or unknown
// IDs). In loop scope, "primary" is pinned to rank 1 and cannot be disabled.
func ApplyDraft(scope string, saved []RungInput, budget NewThreadsBudget, draft Draft) ([]RungInput, NewThreadsBudget, error) {
	byID := make(map[string]RungInput, len(saved))
	hasPrimary := false
	for _, r := range saved {
		byID[r.ID] = r
		if r.ID == "primary" {
			hasPrimary = true
		}
	}
	var out []RungInput
	if len(draft.Order) > 0 {
		if len(draft.Order) != len(saved) {
			return nil, budget, errors.New("draft order must include every saved route exactly once")
		}
		seen := make(map[string]bool, len(draft.Order))
		out = make([]RungInput, 0, len(draft.Order))
		for _, id := range draft.Order {
			if id == "" || seen[id] {
				return nil, budget, errors.New("draft order contains duplicate or empty route id")
			}
			r, ok := byID[id]
			if !ok {
				return nil, budget, fmt.Errorf("draft order references unknown route %q", id)
			}
			seen[id] = true
			out = append(out, r)
		}
	} else {
		out = make([]RungInput, len(saved))
		copy(out, saved)
	}
	if scope == ScopeLoop && hasPrimary && (len(out) == 0 || out[0].ID != "primary") {
		return nil, budget, errors.New("draft cannot move primary out of rank 1 in loop scope")
	}
	if draft.Disabled != nil {
		dis := make(map[string]bool, len(draft.Disabled))
		for _, id := range draft.Disabled {
			if id == "" || dis[id] {
				return nil, budget, errors.New("draft disabled list contains duplicate or empty route id")
			}
			if _, ok := byID[id]; !ok {
				return nil, budget, fmt.Errorf("draft disabled list references unknown route %q", id)
			}
			if scope == ScopeLoop && id == "primary" {
				return nil, budget, errors.New("draft cannot disable primary in loop scope")
			}
			dis[id] = true
		}
		for i := range out {
			out[i].Disabled = dis[out[i].ID]
		}
	}
	if draft.SwitchAt != nil {
		for id, v := range draft.SwitchAt {
			if id == "" {
				return nil, budget, errors.New("draft switchAt contains empty route id")
			}
			orig, ok := byID[id]
			if !ok {
				return nil, budget, fmt.Errorf("draft switchAt references unknown route %q", id)
			}
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return nil, budget, fmt.Errorf("draft switchAt for %q must be 0 or in (0, 1]", id)
			}
			nv := v
			if nv == 1 {
				nv = 0
			}
			if scope == ScopeLoop && id == "primary" {
				cur := orig.SwitchAt
				if cur == 1 {
					cur = 0
				}
				if nv != cur {
					return nil, budget, errors.New("draft cannot change primary switchAt in loop scope")
				}
			}
		}
		for i := range out {
			if v, ok := draft.SwitchAt[out[i].ID]; ok {
				if v == 1 {
					v = 0
				}
				out[i].SwitchAt = v
			}
		}
	}
	nextBudget := budget
	if draft.NewThreadsEnabled != nil {
		nextBudget.Enabled = *draft.NewThreadsEnabled
	}
	return out, nextBudget, nil
}

// Plan computes the ordered Route Ladder, resolved worst-state badges, Armed
// summary, and optional What-if simulation from input.
func Plan(in PlanInput) PlanResult {
	scope := in.Scope
	if scope != ScopeLoop {
		scope = ScopeStandard
	}
	now := in.Now.UTC()
	budget := normalizeBudget(in.NewThreads)
	ladder := make([]Rung, 0, len(in.Rungs))

	for i, raw := range in.Rungs {
		rank := i + 1
		sameID, sameRank := detectSameLogin(in.Rungs, i)
		rung := resolveRung(raw, rank, sameID, sameRank, in.HostIsChat, budget, now)
		ladder = append(ladder, rung)
	}

	armed := computeArmed(ladder, in.HostIsChat, budget, now)

	res := PlanResult{
		SchemaVersion: SchemaVersion,
		Scope:         scope,
		LoopKey:       in.LoopKey,
		LoopName:      in.LoopName,
		UsesStandard:  in.UsesStandard,
		Revision:      in.Revision,
		Draft:         in.Draft,
		Triggers:      TriggersOnlyUsageLimits,
		Ladder:        ladder,
		NewThreads:    budget,
		Armed:         armed,
		Usage:         in.Usage,
	}

	if len(in.LimitedRanks) > 0 || len(in.LimitedIDs) > 0 {
		sim := simulate(ladder, in.HostIsChat, budget, in.LimitedRanks, in.LimitedIDs, now)
		res.Simulation = &sim
	}
	return res
}

func normalizeBudget(b NewThreadsBudget) NewThreadsBudget {
	if b.Max < 0 {
		b.Max = 0
	}
	if b.Used < 0 {
		b.Used = 0
	}
	return b
}

func normalizeTakeover(t string) string {
	switch t {
	case TakeoverNewThread, TakeoverHeadless, TakeoverSameThread:
		return t
	default:
		return TakeoverSameThread
	}
}

func normalizeProbe(p ProbeState) ProbeState {
	switch p.Status {
	case ProbeOK, ProbeFailed, ProbeNone, ProbeRunning:
		return p
	default:
		p.Status = ProbeNone
		return p
	}
}

func normalizeHealth(h string) string {
	switch h {
	case HealthOK, HealthSignedOut, HealthRestricted, HealthModelUnavailable:
		return h
	default:
		return HealthOK
	}
}

// detectSameLogin checks whether rung idx shares a provider and verified login
// fingerprint (or account handle, or shared config directory key) with an
// earlier enabled rung in the ladder. Disabled earlier rungs are ignored so
// disabling #1 in a draft does not falsely mark enabled #2 as same_login.
func detectSameLogin(rungs []RungInput, idx int) (string, int) {
	cur := rungs[idx]
	if cur.Provider == "" {
		return "", 0
	}
	for j := 0; j < idx; j++ {
		prev := rungs[j]
		if prev.Disabled || prev.Provider != cur.Provider {
			continue
		}
		if cur.LoginFingerprint != "" && prev.LoginFingerprint != "" && cur.LoginFingerprint == prev.LoginFingerprint {
			return prev.ID, j + 1
		}
		if cur.AccountHandle != "" && prev.AccountHandle != "" && cur.AccountHandle == prev.AccountHandle {
			return prev.ID, j + 1
		}
		if cur.ConfigDirKey != "" && prev.ConfigDirKey != "" && cur.ConfigDirKey == prev.ConfigDirKey {
			return prev.ID, j + 1
		}
	}
	return "", 0
}

func spacingActive(b NewThreadsBudget, now time.Time) bool {
	if !b.Enabled || b.NextAllowedAt == nil || now.IsZero() {
		return false
	}
	return b.NextAllowedAt.After(now)
}

func sameLoginBlocks(sameLoginAs string, hostIsChat bool, takeover string) bool {
	return sameLoginAs != "" && hostIsChat && takeover != TakeoverHeadless
}

func resolveRung(raw RungInput, rank int, sameLoginAs string, sameLoginRank int, hostIsChat bool, budget NewThreadsBudget, now time.Time) Rung {
	takeover := normalizeTakeover(raw.Takeover)
	probe := normalizeProbe(raw.Probe)
	health := normalizeHealth(raw.Health)
	limit := raw.Limit

	r := Rung{
		ID:            raw.ID,
		Rank:          rank,
		Primary:       rank == 1,
		Provider:      raw.Provider,
		AccountHandle: raw.AccountHandle,
		AccountLabel:  raw.AccountLabel,
		Group:         raw.Group,
		Host:          raw.Host,
		Model:         raw.Model,
		Effort:        raw.Effort,
		Takeover:      takeover,
		Probe:         probe,
		Limit:         limit,
		Health:        health,
		SameLoginAs:   sameLoginAs,
		SameLoginRank: sameLoginRank,
		RunningLoops:  max(0, raw.RunningLoops),
		Disabled:      raw.Disabled,
	}
	if !math.IsNaN(raw.SwitchAt) && !math.IsInf(raw.SwitchAt, 0) && raw.SwitchAt > 0 && raw.SwitchAt <= 1 {
		r.SwitchAt = raw.SwitchAt
	}
	if raw.UsedPercent != nil {
		u := *raw.UsedPercent
		if !math.IsNaN(u) && !math.IsInf(u, 0) && u >= 0 && u <= 100 {
			cp := u
			r.UsedPercent = &cp
		}
	}

	r.Badge = resolveBadge(r, hostIsChat, budget, now)
	r.BadgeTone, r.BadgeLabel, r.BadgeTooltip = describeBadge(r, budget)
	r.Capability = describeCapability(r, budget)

	if !r.Primary {
		r.SkipReason = backupSkipReason(r, hostIsChat, budget, now, false)
		r.Reachable = r.SkipReason == ""
	}
	return r
}

func resolveBadge(r Rung, hostIsChat bool, budget NewThreadsBudget, now time.Time) string {
	candidates := make([]string, 0, 6)
	switch r.Health {
	case HealthSignedOut:
		candidates = append(candidates, BadgeSignedOut)
	case HealthRestricted:
		candidates = append(candidates, BadgeRestricted)
	case HealthModelUnavailable:
		candidates = append(candidates, BadgeModelUnavailable)
	}
	switch r.Probe.Status {
	case ProbeFailed:
		candidates = append(candidates, BadgeTestFailed)
	case ProbeNone:
		candidates = append(candidates, BadgeNeedsTest)
	case ProbeRunning:
		candidates = append(candidates, BadgeTesting)
	}
	if r.Takeover == TakeoverNewThread {
		if !budget.Enabled {
			candidates = append(candidates, BadgeThreadsOff)
		} else if budget.Max > 0 && budget.Used >= budget.Max {
			candidates = append(candidates, BadgeThreadsSpent)
		} else if spacingActive(budget, now) {
			candidates = append(candidates, BadgeSpacing)
		}
	}
	if sameLoginBlocks(r.SameLoginAs, hostIsChat, r.Takeover) {
		candidates = append(candidates, BadgeSameLogin)
	}
	if r.Limit.Active {
		if r.Limit.ResetsAt != nil {
			candidates = append(candidates, BadgeLimit)
		} else {
			candidates = append(candidates, BadgeLimitUnknown)
		}
	}
	if r.RunningLoops > 0 {
		candidates = append(candidates, BadgeRunning)
	}
	candidates = append(candidates, BadgeReady)

	best := BadgeReady
	bestIdx := len(BadgePrecedence)
	for _, b := range candidates {
		if idx := slices.Index(BadgePrecedence, b); idx >= 0 && idx < bestIdx {
			best, bestIdx = b, idx
		}
	}
	return best
}

func describeBadge(r Rung, budget NewThreadsBudget) (tone, label, tooltip string) {
	switch r.Badge {
	case BadgeSignedOut:
		return ToneRed, "Signed out", "This account is not signed in on this device."
	case BadgeRestricted:
		return ToneRed, "Restricted", "Not a usage limit. Looptender will not fail over on this."
	case BadgeModelUnavailable:
		return ToneRed, "Model unavailable", "This account cannot use this model or effort."
	case BadgeTestFailed:
		tip := "Last test failed."
		if r.Probe.Reason != "" {
			tip = "Last test failed: " + r.Probe.Reason + "."
		}
		return ToneRed, "Test failed", tip
	case BadgeNeedsTest:
		return ToneAmber, "Needs test", "Run a one-time test before this route can take over."
	case BadgeThreadsOff:
		return ToneAmber, "New thread · Off", "Taking over requires a new thread, which is turned off."
	case BadgeThreadsSpent:
		return ToneAmber, fmt.Sprintf("0 of %d threads left", budget.Max), fmt.Sprintf("Max %d new threads per loop. Resets with a new loop.", budget.Max)
	case BadgeSameLogin:
		lbl := "Same login"
		if r.SameLoginRank > 0 {
			lbl = fmt.Sprintf("Same login as #%d", r.SameLoginRank)
		}
		return ToneNeutral, lbl, "Shares a login with an earlier route in this chat host, so it cannot take over here."
	case BadgeTesting:
		return ToneNeutral, "Testing…", "Sending a small test request."
	case BadgeLimit:
		if r.Limit.ResetsAt != nil {
			return ToneNeutral, "At limit · resets " + r.Limit.ResetsAt.UTC().Format("15:04"), "Usage limit reached. Looptender returns when it resets."
		}
		return ToneNeutral, "At limit", "Usage limit reached. Looptender returns when it resets."
	case BadgeLimitUnknown:
		return ToneNeutral, "At limit", "Reset time not reported. Rechecks periodically."
	case BadgeSpacing:
		if budget.NextAllowedAt != nil {
			return ToneNeutral, "Next thread after " + budget.NextAllowedAt.UTC().Format("15:04"), "New threads are spaced at least 1 hour apart."
		}
		return ToneNeutral, "Spacing wait", "New threads are spaced at least 1 hour apart."
	case BadgeRunning:
		if r.RunningLoops == 1 {
			return ToneBrand, "Running · 1 loop", "1 loop is on this route now."
		}
		return ToneBrand, fmt.Sprintf("Running · %d loops", r.RunningLoops), fmt.Sprintf("%d loops are on this route now.", r.RunningLoops)
	default:
		return ToneNeutral, "Ready", "Confirmed and ready to take over on a usage limit."
	}
}

func describeCapability(r Rung, budget NewThreadsBudget) string {
	switch r.Takeover {
	case TakeoverNewThread:
		if !budget.Enabled {
			return "New thread · Off"
		}
		if budget.Max > 0 {
			left := max(0, budget.Max-budget.Used)
			return fmt.Sprintf("New thread · %d left", left)
		}
		return "New thread"
	case TakeoverHeadless:
		return "Headless"
	default:
		return "Same thread"
	}
}

// backupSkipReason returns the structured skip reason if lower rung r cannot
// take over right now, or "" if it is eligible. When ignoreLimit is true,
// live Limit.Active is ignored (used to tell "all reachable routes at limit"
// apart from structurally unreachable routes).
func backupSkipReason(r Rung, hostIsChat bool, budget NewThreadsBudget, now time.Time, ignoreLimit bool) string {
	if r.Disabled {
		return ReasonSkippedDisabled
	}
	switch r.Health {
	case HealthSignedOut:
		return ReasonSkippedSignedOut
	case HealthRestricted:
		return ReasonSkippedRestricted
	case HealthModelUnavailable:
		return ReasonSkippedModelUnavailable
	}
	switch r.Probe.Status {
	case ProbeFailed:
		return ReasonSkippedTestFailed
	case ProbeNone, ProbeRunning:
		return ReasonSkippedNeedsTest
	}
	if r.Takeover == TakeoverNewThread {
		if !budget.Enabled {
			return ReasonSkippedThreadsOff
		}
		if budget.Max > 0 && budget.Used >= budget.Max {
			return ReasonSkippedThreadsSpent
		}
	}
	if sameLoginBlocks(r.SameLoginAs, hostIsChat, r.Takeover) {
		return ReasonSkippedSameLogin
	}
	if !ignoreLimit && r.Limit.Active {
		return ReasonLimited
	}
	if r.Takeover == TakeoverNewThread && spacingActive(budget, now) {
		return ReasonSkippedSpacing
	}
	return ""
}

func rungNeedsAction(r Rung) bool {
	if r.Disabled {
		return true
	}
	switch r.Badge {
	case BadgeSignedOut, BadgeRestricted, BadgeModelUnavailable, BadgeTestFailed, BadgeNeedsTest, BadgeThreadsOff, BadgeThreadsSpent:
		return true
	default:
		return false
	}
}

// earliestReset returns the earliest known limit reset among reachable rungs
// (#1 when enabled and healthy, plus lower rungs that have no non-limit
// blocking condition). Disabled and structurally unreachable rungs are excluded
// so they cannot corrupt ResumesAt or ReturnsAt.
func earliestReset(ladder []Rung, hostIsChat bool, budget NewThreadsBudget, now time.Time) *time.Time {
	var earliest *time.Time
	for i, r := range ladder {
		if !r.Limit.Active || r.Limit.ResetsAt == nil {
			continue
		}
		if i == 0 {
			if r.Disabled || r.Health != HealthOK {
				continue
			}
		} else if backupSkipReason(r, hostIsChat, budget, now, true) != "" {
			continue
		}
		t := r.Limit.ResetsAt.UTC()
		if earliest == nil || t.Before(*earliest) {
			cp := t
			earliest = &cp
		}
	}
	return earliest
}

func computeArmed(ladder []Rung, hostIsChat bool, budget NewThreadsBudget, now time.Time) ArmedSummary {
	total := len(ladder)
	if total == 0 {
		return ArmedSummary{
			State:  ArmedNotArmed,
			Label:  "Not armed",
			Reason: "No routes configured.",
		}
	}

	readyCount := 0
	needsAction := 0
	needsTest := 0
	backupReachable := 0
	backupIgnoringLimit := 0
	var firstSkipReason string

	for i, r := range ladder {
		if !r.Disabled && (r.Badge == BadgeReady || r.Badge == BadgeRunning) {
			readyCount++
		}
		if rungNeedsAction(r) {
			needsAction++
			if r.Badge == BadgeNeedsTest {
				needsTest++
			}
		}
		if i == 0 {
			continue
		}
		if r.Reachable {
			backupReachable++
		} else if firstSkipReason == "" {
			firstSkipReason = r.SkipReason
		}
		if backupSkipReason(r, hostIsChat, budget, now, true) == "" {
			backupIgnoringLimit++
		}
	}

	primary := ladder[0]

	if total == 1 {
		if primary.Disabled {
			return ArmedSummary{
				State:       ArmedNotArmed,
				Label:       "Not armed",
				ReadyCount:  readyCount,
				TotalCount:  total,
				NeedsAction: needsAction,
				Reason:      "Primary route is disabled.",
			}
		}
		if primary.Health == HealthRestricted {
			return ArmedSummary{
				State:       ArmedNotArmed,
				Label:       "Not armed",
				ReadyCount:  readyCount,
				TotalCount:  total,
				NeedsAction: needsAction,
				Reason:      "Primary route is restricted; Looptender does not fail over on refusals.",
			}
		}
		if primary.Limit.Active {
			return ArmedSummary{
				State:       ArmedPaused,
				Label:       pausedLabel(primary.Limit.ResetsAt),
				ReadyCount:  readyCount,
				TotalCount:  total,
				NeedsAction: needsAction,
				Reason:      "Primary route is at a usage limit and no backup route is configured.",
				ResumesAt:   primary.Limit.ResetsAt,
			}
		}
		return ArmedSummary{
			State:       ArmedNotArmed,
			Label:       "Not armed",
			ReadyCount:  readyCount,
			TotalCount:  total,
			NeedsAction: needsAction,
			Reason:      "Only 1 route configured; without a backup, loops pause on a usage limit.",
		}
	}

	// Primary restricted: refusal/restriction never fails over.
	if !primary.Disabled && primary.Health == HealthRestricted {
		return ArmedSummary{
			State:       ArmedNotArmed,
			Label:       "Not armed",
			ReadyCount:  readyCount,
			TotalCount:  total,
			BackupCount: 0,
			NeedsAction: needsAction,
			Reason:      "Primary route is restricted; Looptender does not fail over on refusals.",
		}
	}

	// All reachable routes (primary + every otherwise-eligible backup) are currently at limit.
	if !primary.Disabled && primary.Limit.Active && backupReachable == 0 && backupIgnoringLimit > 0 {
		resumes := earliestReset(ladder, hostIsChat, budget, now)
		return ArmedSummary{
			State:       ArmedPaused,
			Label:       pausedLabel(resumes),
			ReadyCount:  readyCount,
			TotalCount:  total,
			BackupCount: 0,
			NeedsAction: needsAction,
			Reason:      "All reachable routes are currently at a usage limit.",
			ResumesAt:   resumes,
		}
	}

	if backupReachable == 0 {
		return ArmedSummary{
			State:       ArmedNotArmed,
			Label:       "Not armed",
			ReadyCount:  readyCount,
			TotalCount:  total,
			BackupCount: 0,
			NeedsAction: needsAction,
			Reason:      notArmedReason(firstSkipReason),
		}
	}

	if needsAction > 0 {
		lbl := fmt.Sprintf("Partly armed · %d need action", needsAction)
		if needsAction == 1 {
			if needsTest == 1 {
				lbl = "Partly armed · 1 needs test"
			} else {
				lbl = "Partly armed · 1 needs action"
			}
		} else if needsTest == needsAction {
			lbl = fmt.Sprintf("Partly armed · %d need test", needsTest)
		}
		return ArmedSummary{
			State:       ArmedPartial,
			Label:       lbl,
			ReadyCount:  readyCount,
			TotalCount:  total,
			BackupCount: backupReachable,
			NeedsAction: needsAction,
			Reason:      fmt.Sprintf("%d backup route ready, but %d route(s) need attention.", backupReachable, needsAction),
		}
	}

	return ArmedSummary{
		State:       ArmedReady,
		Label:       fmt.Sprintf("Armed · %d of %d ready", readyCount, total),
		ReadyCount:  readyCount,
		TotalCount:  total,
		BackupCount: backupReachable,
		NeedsAction: 0,
		Reason:      fmt.Sprintf("%d backup route(s) ready to take over on a usage limit.", backupReachable),
	}
}

func pausedLabel(resetsAt *time.Time) string {
	if resetsAt != nil {
		return "Paused until " + resetsAt.UTC().Format("15:04")
	}
	return "Paused"
}

func notArmedReason(firstSkip string) string {
	switch firstSkip {
	case ReasonSkippedNeedsTest:
		return "No backup route has passed a test yet."
	case ReasonSkippedTestFailed:
		return "Every backup route failed its last test."
	case ReasonSkippedSignedOut:
		return "Backup route accounts are signed out."
	case ReasonSkippedThreadsOff:
		return "Backup routes need new threads, which are turned off."
	case ReasonSkippedThreadsSpent:
		return "This loop has used all of its new-thread handoffs."
	case ReasonSkippedSameLogin:
		return "Backup routes share the same login in this chat host."
	case ReasonSkippedSpacing:
		return "Backup routes are waiting on the 1-hour new-thread spacing window."
	case ReasonSkippedDisabled:
		return "All backup routes are disabled."
	case ReasonSkippedRestricted:
		return "Backup routes are restricted."
	case ReasonSkippedModelUnavailable:
		return "Backup route models are unavailable."
	default:
		return "No lower route can take over on a usage limit."
	}
}

func simulate(ladder []Rung, hostIsChat bool, budget NewThreadsBudget, limitedRanks []int, limitedIDs []string, now time.Time) Simulation {
	sim := Simulation{
		LimitedRanks: []int{},
		LimitedIDs:   []string{},
		Steps:        []SimStep{},
	}
	if len(ladder) == 0 {
		sim.Outcome = OutcomePauses
		sim.Verdict = "No routes are configured. The loop pauses and notifies."
		return sim
	}

	isLimited := make(map[string]bool, len(limitedRanks)+len(limitedIDs))
	for _, rank := range limitedRanks {
		if rank >= 1 && rank <= len(ladder) {
			id := ladder[rank-1].ID
			if !isLimited[id] {
				isLimited[id] = true
				sim.LimitedRanks = append(sim.LimitedRanks, rank)
				sim.LimitedIDs = append(sim.LimitedIDs, id)
			}
		}
	}
	for _, id := range limitedIDs {
		for _, r := range ladder {
			if r.ID == id && !isLimited[id] {
				isLimited[id] = true
				sim.LimitedRanks = append(sim.LimitedRanks, r.Rank)
				sim.LimitedIDs = append(sim.LimitedIDs, r.ID)
			}
		}
	}

	primary := ladder[0]

	// Invariant: refusal/restriction on an active primary rung NEVER fails over.
	if !primary.Disabled && primary.Health == HealthRestricted {
		sim.Outcome = OutcomeStopsRefusal
		sim.Steps = append(sim.Steps, SimStep{
			From:     primary.ID,
			To:       primary.ID,
			FromRank: primary.Rank,
			ToRank:   primary.Rank,
			Action:   ActionStops,
			Reason:   ReasonStopsRefusal,
			Label:    "stops · restricted (refusals never fail over)",
		})
		sim.Verdict = fmt.Sprintf("Loop stops on #%d (%s): restricted or refused turns never fail over to another route.", primary.Rank, rungShortName(primary))
		return sim
	}

	// If #1 is disabled (e.g. in a Standard draft preview), it cannot remain
	// active: record the disabled skip and evaluate lower rungs.
	primaryAtThreshold := !primary.Disabled && rungThresholdReached(primary)
	if primary.Disabled {
		sim.Steps = append(sim.Steps, SimStep{
			From:     primary.ID,
			To:       primary.ID,
			FromRank: primary.Rank,
			ToRank:   primary.Rank,
			Action:   ActionSkipped,
			Reason:   ReasonSkippedDisabled,
			Label:    "skipped · disabled",
		})
	} else if !isLimited[primary.ID] && !primary.Limit.Active && !primaryAtThreshold {
		// #1 is enabled and neither simulated-limited, at limit, nor at switch_at.
		sim.Outcome = OutcomeTakesOver
		sim.WinnerID = primary.ID
		sim.WinnerRank = primary.Rank
		if primary.SwitchAt > 0 {
			sim.Verdict = fmt.Sprintf("#1 (%s) remains active (switches at %.0f%% usage); no failover needed.", rungShortName(primary), primary.SwitchAt*100)
		} else {
			sim.Verdict = fmt.Sprintf("#1 (%s) remains active; no failover needed.", rungShortName(primary))
		}
		return sim
	}

	prevID := primary.ID
	prevRank := primary.Rank
	var firstFixHint string

	for i := 1; i < len(ladder); i++ {
		r := ladder[i]

		// If a restricted rung is explicitly simulated as active/failing, stop
		// rather than stepping down past a refusal.
		if !r.Disabled && r.Health == HealthRestricted && isLimited[r.ID] {
			sim.Outcome = OutcomeStopsRefusal
			sim.Steps = append(sim.Steps, SimStep{
				From:     prevID,
				To:       r.ID,
				FromRank: prevRank,
				ToRank:   r.Rank,
				Action:   ActionStops,
				Reason:   ReasonStopsRefusal,
				Label:    "stops · restricted (refusals never fail over)",
			})
			sim.Verdict = fmt.Sprintf("Loop stops on #%d (%s): restricted or refused turns never fail over to another route.", r.Rank, rungShortName(r))
			return sim
		}

		// Evaluate eligibility strictly in engine order.
		reason := backupSkipReason(r, hostIsChat, budget, now, true)
		if reason == "" {
			if r.Limit.Active || isLimited[r.ID] {
				reason = ReasonLimited
			} else if rungThresholdReached(r) {
				reason = ReasonSwitchAt
			}
		}
		if reason != "" {
			sim.Steps = append(sim.Steps, SimStep{
				From:     prevID,
				To:       r.ID,
				FromRank: prevRank,
				ToRank:   r.Rank,
				Action:   ActionSkipped,
				Reason:   reason,
				Label:    stepSkipLabel(r, reason, budget),
			})
			if firstFixHint == "" {
				firstFixHint = fixHintFor(r, reason)
			}
			prevID, prevRank = r.ID, r.Rank
			continue
		}

		// Eligible backup takes over!
		action := r.Takeover
		sim.Steps = append(sim.Steps, SimStep{
			From:     prevID,
			To:       r.ID,
			FromRank: prevRank,
			ToRank:   r.Rank,
			Action:   action,
			Reason:   ReasonEligible,
			Label:    takeoverStepLabel(r, budget),
		})
		sim.Outcome = OutcomeTakesOver
		sim.WinnerID = r.ID
		sim.WinnerRank = r.Rank
		if !primary.Disabled && primary.Limit.ResetsAt != nil {
			t := primary.Limit.ResetsAt.UTC()
			sim.ReturnsAt = &t
		}
		switch {
		case primary.Disabled:
			sim.Verdict = fmt.Sprintf("#1 (%s) is disabled: #%d (%s) handles the loop instead.", rungShortName(primary), r.Rank, rungShortName(r))
		case !primary.Limit.Active && primaryAtThreshold:
			sim.Verdict = thresholdTakeoverVerdict(primary, r, sim.ReturnsAt)
		case primary.SwitchAt > 0:
			sim.Verdict = takeoverVerdictWithSwitchAt(primary.SwitchAt, r, sim.ReturnsAt)
		default:
			sim.Verdict = takeoverVerdict(r, sim.ReturnsAt)
		}
		return sim
	}

	// Exhaustive ladder: no hidden fallback tail.
	sim.Steps = append(sim.Steps, SimStep{
		From:     prevID,
		To:       "end_of_ladder",
		FromRank: prevRank,
		ToRank:   0,
		Action:   ActionPauses,
		Reason:   ReasonEndOfLadder,
		Label:    "End of ladder · pause and notify",
	})
	sim.Outcome = OutcomePauses
	sim.ReturnsAt = earliestReset(ladder, hostIsChat, budget, now)
	switch {
	case primary.Disabled:
		sim.Verdict = "Primary route is disabled and no backup route can take over. The loop pauses and notifies."
	case !primary.Limit.Active && primaryAtThreshold:
		sim.Verdict = fmt.Sprintf("#1 (%s) is at %.0f%% usage (switch_at %.0f%%): no backup route can take over. The loop pauses and notifies.", rungShortName(primary), *primary.UsedPercent, primary.SwitchAt*100)
	case primary.SwitchAt > 0:
		sim.Verdict = fmt.Sprintf("If #1 hits a usage limit or reaches %.0f%% (switch_at): no backup route can take over. The loop pauses and notifies.", primary.SwitchAt*100)
	default:
		sim.Verdict = "If #1 hits a usage limit: no backup route can take over. The loop pauses and notifies."
	}
	sim.FixHint = firstFixHint
	return sim
}

func rungThresholdReached(r Rung) bool {
	if r.SwitchAt <= 0 || r.SwitchAt > 1 || r.UsedPercent == nil {
		return false
	}
	u := *r.UsedPercent
	if math.IsNaN(u) || math.IsInf(u, 0) || u < 0 || u > 100 {
		return false
	}
	return u/100 >= r.SwitchAt
}

func rungShortName(r Rung) string {
	parts := make([]string, 0, 2)
	if r.Model != "" {
		parts = append(parts, r.Model)
	} else if r.Provider != "" {
		parts = append(parts, r.Provider)
	} else {
		parts = append(parts, r.ID)
	}
	if r.AccountLabel != "" {
		parts = append(parts, r.AccountLabel)
	}
	return strings.Join(parts, " · ")
}

func stepSkipLabel(r Rung, reason string, budget NewThreadsBudget) string {
	switch reason {
	case ReasonLimited:
		return "skipped · at usage limit"
	case ReasonSwitchAt:
		if r.UsedPercent != nil && r.SwitchAt > 0 {
			return fmt.Sprintf("skipped · %.0f%% ≥ %.0f%% switch_at", *r.UsedPercent, r.SwitchAt*100)
		}
		return "skipped · at switch_at threshold"
	case ReasonSkippedDisabled:
		return "skipped · disabled"
	case ReasonSkippedSignedOut:
		return "skipped · signed out"
	case ReasonSkippedRestricted:
		return "skipped · restricted"
	case ReasonSkippedModelUnavailable:
		return "skipped · model unavailable"
	case ReasonSkippedTestFailed:
		return "skipped · test failed"
	case ReasonSkippedNeedsTest:
		return "skipped · needs test"
	case ReasonSkippedThreadsOff:
		return "skipped · new threads off"
	case ReasonSkippedThreadsSpent:
		return fmt.Sprintf("skipped · 0 of %d threads left", budget.Max)
	case ReasonSkippedSameLogin:
		if r.SameLoginRank > 0 {
			return fmt.Sprintf("skipped · same login as #%d", r.SameLoginRank)
		}
		return "skipped · same login"
	case ReasonSkippedSpacing:
		if budget.NextAllowedAt != nil {
			return "skipped · next thread after " + budget.NextAllowedAt.UTC().Format("15:04")
		}
		return "skipped · 1h thread spacing"
	default:
		return "skipped"
	}
}

func takeoverStepLabel(r Rung, budget NewThreadsBudget) string {
	switch r.Takeover {
	case TakeoverNewThread:
		if budget.Max > 0 {
			return fmt.Sprintf("opens new thread (%d of %d)", budget.Used+1, budget.Max)
		}
		return "opens new thread"
	case TakeoverHeadless:
		return "hand off · headless"
	default:
		return "hand off · same thread"
	}
}

func takeoverVerdict(r Rung, returnsAt *time.Time) string {
	how, back := takeoverHowAndBack(r, returnsAt)
	return fmt.Sprintf("If #1 hits a usage limit: #%d (%s) takes over %s, then the loop returns to #1 %s.", r.Rank, rungShortName(r), how, back)
}

func takeoverVerdictWithSwitchAt(switchAt float64, r Rung, returnsAt *time.Time) string {
	how, back := takeoverHowAndBack(r, returnsAt)
	return fmt.Sprintf("If #1 hits a usage limit or reaches %.0f%% (switch_at): #%d (%s) takes over %s, then the loop returns to #1 %s.", switchAt*100, r.Rank, rungShortName(r), how, back)
}

func thresholdTakeoverVerdict(primary, r Rung, returnsAt *time.Time) string {
	how, back := takeoverHowAndBack(r, returnsAt)
	return fmt.Sprintf("#1 (%s) is at %.0f%% usage (switch_at %.0f%%): #%d (%s) takes over %s at turn end, then the loop returns to #1 %s.", rungShortName(primary), *primary.UsedPercent, primary.SwitchAt*100, r.Rank, rungShortName(r), how, back)
}

func takeoverHowAndBack(r Rung, returnsAt *time.Time) (string, string) {
	how := "on the same thread"
	switch r.Takeover {
	case TakeoverNewThread:
		how = "in a new thread"
	case TakeoverHeadless:
		how = "headless"
	}
	back := "when #1 resets"
	if returnsAt != nil {
		back = "at " + returnsAt.UTC().Format("15:04")
	}
	return how, back
}

func fixHintFor(r Rung, reason string) string {
	name := rungShortName(r)
	switch reason {
	case ReasonSkippedNeedsTest:
		return "Test " + name
	case ReasonSkippedTestFailed:
		return "Retry test for " + name
	case ReasonSkippedSignedOut:
		return "Sign in to " + name
	case ReasonSkippedThreadsOff:
		return "Allow new threads for " + name
	case ReasonSkippedSameLogin:
		return "Use a separate account or headless route for " + name
	default:
		return ""
	}
}
