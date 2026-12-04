// Package poolplan produces a supplied-evidence, read-only concurrency preview.
// It authenticates nothing, reserves nothing and has no runtime caller. An
// observed account or a recommendation cannot switch a provider's account.
package poolplan

import (
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const (
	MaxResources = 64
	MaxRoutes    = 128
	MaxMembers   = 1024
	MaxDemands   = 256
	MaxSlots     = 1024
	MaxWeight    = 1000
)

// Binding is a caller-asserted supported selection, not an authentication token.
// References must be opaque identifiers, never paths, credentials or labels.
type Binding struct {
	Selection, Revision, Context, Epoch string
}

type Policy struct {
	GlobalCap                                                int
	MaxQuotaAge, MaxOccupancyAge, MaxGateAge, MaxCaptureSpan time.Duration
	// AcceptLocalRecency explicitly accepts recent local retrieval while provider
	// measurement time remains unknown. There is no implicit freshness policy.
	AcceptLocalRecency bool
}

type Project struct {
	ID          string
	Weight, Cap int
}
type Account struct {
	ID      string
	Cap     int
	Binding Binding
	// All allowances applicable to this account in this preview. V1 deliberately
	// does not implement per-model allowance exemptions.
	Allowances []string
}

type Window struct {
	Bucket, Meter, Instance string
	Reset                   time.Time
	DurationMinutes         int64
	ReservePercent          float64
	// Boundary is none_known, known, or unknown. Known requires PriorBoundary.
	Boundary      string
	PriorBoundary time.Time
	// Fence is clear, blocked, or reconciled. Reconciled additionally requires a
	// supplied reconciliation reference and a known boundary preceding acquisition.
	Fence, Reconciliation string
}

type Evidence struct {
	Receipt, SourceAccount            string
	Binding                           Binding
	Source                            string // accounts.QuotaSource only
	StartedAt, RetrievedAt, ExpiresAt time.Time
	ProviderObservedAt                *time.Time // must be nil under current Codex provenance v1
	Details                           *accounts.QuotaDetails
}

type Allowance struct {
	ID       string
	Cap      int
	Evidence Evidence
	Windows  []Window
}

type Route struct {
	ID, Account             string
	Binding                 Binding
	Provider, Model, Effort string
	// BindingKind must be explicit; bb_thread and inferred bindings are excluded.
	BindingKind string
	// Billing must be subscription; metered, unknown and credits are excluded.
	Billing string
	// State is ready, disabled, restricted, or unknown. A restricted route on a
	// demand blocks that demand rather than causing a different-account fallback.
	State string
}

type Member struct{ ID, Project string }

// Charge represents occupied or unresolved managed work, not a new reservation.
// Original identities survive route changes and window resets. Even retired
// bindings must retain resource inventory and charges until explicit reconciliation.
type Charge struct {
	Work, Member, Epoch, Account string
	Allowances                   []string
	Slots                        int
	State                        string // active or unreconciled; neither ages out here
}

type Occupancy struct {
	ScopeRevision, MappingRevision, PolicyRevision string
	StartedAt, CapturedAt, AsOf                    time.Time // assembly capture, not acquisition time
	Complete                                       bool
	ExpectedMembers                                []string
	Members                                        []Member // includes members with zero charges
	Charges                                        []Charge
}

type Demand struct {
	ID, Work, Revision, Member string
	Routes                     []string // explicit preferred order
	GateRef, GateRevision      string
	GateAt                     time.Time
	// Gate summarizes supplied authority, dependency, hold, idle-boundary,
	// spend/effort and load checks: ready, hold, refusal, deferred, or unknown.
	// Unknown load is unavailable here; runtime load admission is unchanged.
	Gate string
}

type Input struct {
	Version                                                         int
	Now                                                             time.Time
	Scope, ScopeRevision, MappingRevision, PolicyRevision, Snapshot string
	Policy                                                          Policy
	Projects                                                        []Project
	Accounts                                                        []Account
	Allowances                                                      []Allowance
	Routes                                                          []Route
	Occupancy                                                       Occupancy
	Demands                                                         []Demand
}

// Counter explains hypothetical use; it is never persisted or reserved.
type Counter struct {
	Kind, Ref          string
	Before, After, Cap int
}
type ReserveCheck struct {
	Allowance, Instance string
	Remaining, Required float64
}
type Recommendation struct {
	Demand, Route, Account, Project string
	Preference                      int // one-based index in configured order
	Charged, Weight                 int // project ratio immediately before this recommendation
	Counters                        []Counter
	Reserves                        []ReserveCheck
}
type Outcome struct{ Demand, State, Reason string }
type Result struct {
	State, Reason                                                      string // invalid_input, unavailable, preview; fixed reason codes
	EvidenceBasis, Authentication, OccupancyScope, ExternalConsumption string
	Scope, Snapshot, PolicyRevision                                    string
	At                                                                 time.Time
	Recommendations                                                    []Recommendation
	Outcomes                                                           []Outcome
}
