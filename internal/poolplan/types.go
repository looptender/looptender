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

type Binding struct {
	Selection, Revision, Context, Epoch string
}

type Policy struct {
	GlobalCap                                                int
	MaxQuotaAge, MaxOccupancyAge, MaxGateAge, MaxCaptureSpan time.Duration
	AcceptLocalRecency                                       bool
}

type Project struct {
	ID          string
	Weight, Cap int
}
type Account struct {
	ID         string
	Cap        int
	Binding    Binding
	Allowances []string
}

type Window struct {
	Bucket, Meter, Instance string
	Reset                   time.Time
	DurationMinutes         int64
	ReservePercent          float64
	Boundary                string
	PriorBoundary           time.Time
	Fence, Reconciliation   string
}

type Evidence struct {
	Receipt, SourceAccount            string
	Binding                           Binding
	Source                            string
	StartedAt, RetrievedAt, ExpiresAt time.Time
	ProviderObservedAt                *time.Time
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
	BindingKind             string
	Billing                 string
	State                   string
}

type Member struct{ ID, Project string }

type Charge struct {
	Work, Member, Epoch, Account string
	Allowances                   []string
	Slots                        int
	State                        string
}

type Occupancy struct {
	ScopeRevision, MappingRevision, PolicyRevision string
	StartedAt, CapturedAt, AsOf                    time.Time
	Complete                                       bool
	ExpectedMembers                                []string
	Members                                        []Member
	Charges                                        []Charge
}

type Demand struct {
	ID, Work, Revision, Member string
	Routes                     []string
	GateRef, GateRevision      string
	GateAt                     time.Time
	Gate                       string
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
	Preference                      int
	Charged, Weight                 int
	Counters                        []Counter
	Reserves                        []ReserveCheck
}
type Outcome struct{ Demand, State, Reason string }
type Result struct {
	State, Reason                                                      string
	EvidenceBasis, Authentication, OccupancyScope, ExternalConsumption string
	Scope, Snapshot, PolicyRevision                                    string
	At                                                                 time.Time
	Recommendations                                                    []Recommendation
	Outcomes                                                           []Outcome
}
