package poolplan

import (
	"encoding/json"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func fixture() Input {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	bind := Binding{"selection", "revision", "context", "epoch"}
	yes, no := true, false
	duration := int64(300)
	reset := now.Add(time.Hour)
	return Input{
		Version: 1, Now: now, Scope: "pool", ScopeRevision: "scope-v1", MappingRevision: "map-v1", PolicyRevision: "policy-v1", Snapshot: "snapshot",
		Policy:     Policy{3, time.Minute, time.Minute, time.Minute, time.Second, true},
		Projects:   []Project{{"a", 2, 3}, {"b", 1, 3}},
		Accounts:   []Account{{"account", 3, bind, []string{"shared"}}},
		Allowances: []Allowance{{ID: "shared", Cap: 3, Evidence: Evidence{Receipt: "receipt", SourceAccount: "account", Binding: bind, Source: accounts.QuotaSource, StartedAt: now.Add(-12 * time.Second), RetrievedAt: now.Add(-10 * time.Second), ExpiresAt: now.Add(time.Minute), Details: &accounts.QuotaDetails{OrdinaryUsageAllowed: &yes, Buckets: []accounts.QuotaBucket{{Key: "standard", SpendControlReached: &no, Windows: []accounts.QuotaMeter{{Name: "primary", UsedPercent: 20, DurationMinutes: &duration, ResetsAt: &reset}}}}}}, Windows: []Window{{Bucket: "standard", Meter: "primary", Instance: "window", Reset: reset, DurationMinutes: 300, ReservePercent: 15, Boundary: "none_known", Fence: "clear"}}}},
		Routes:     []Route{{ID: "route", Account: "account", Binding: bind, Provider: "codex", Model: "configured-model", Effort: "configured-effort", BindingKind: "explicit", Billing: "subscription", State: "ready"}},
		Occupancy:  Occupancy{ScopeRevision: "scope-v1", MappingRevision: "map-v1", PolicyRevision: "policy-v1", StartedAt: now.Add(-time.Second), CapturedAt: now, AsOf: now, Complete: true, ExpectedMembers: []string{"member-a", "member-b"}, Members: []Member{{"member-a", "a"}, {"member-b", "b"}}},
		Demands: []Demand{
			{"a1", "work-a1", "v1", "member-a", []string{"route"}, "gate-a", "v1", now, "ready"},
			{"a2", "work-a2", "v1", "member-a", []string{"route"}, "gate-a", "v1", now, "ready"},
			{"a3", "work-a3", "v1", "member-a", []string{"route"}, "gate-a", "v1", now, "ready"},
			{"b1", "work-b1", "v1", "member-b", []string{"route"}, "gate-b", "v1", now, "ready"},
			{"b2", "work-b2", "v1", "member-b", []string{"route"}, "gate-b", "v1", now, "ready"},
			{"b3", "work-b3", "v1", "member-b", []string{"route"}, "gate-b", "v1", now, "ready"},
		},
	}
}
func ids(r Result) []string {
	var out []string
	for _, x := range r.Recommendations {
		out = append(out, x.Demand)
	}
	return out
}
func requirePreview(t *testing.T, in Input) Result {
	t.Helper()
	r := Preview(in)
	if r.State != "preview" {
		t.Fatalf("unexpected result: %+v", r)
	}
	return r
}
func charge(in *Input, work, member, epoch string, slots int, state string) {
	in.Occupancy.Charges = append(in.Occupancy.Charges, Charge{work, member, epoch, "account", []string{"shared"}, slots, state})
}

func TestWeightedOrderAndExplanation(t *testing.T) {
	in := fixture()
	r := requirePreview(t, in)
	if !reflect.DeepEqual(ids(r), []string{"a1", "b1", "a2"}) {
		t.Fatalf("weighted order: %v", ids(r))
	}
	if r.Authentication != "not_verified" || r.EvidenceBasis != "supplied" || r.OccupancyScope != "managed_only" || r.ExternalConsumption != "not_covered" {
		t.Fatal("authority caveat missing")
	}
	if r.Recommendations[2].Charged != 1 || r.Recommendations[2].Weight != 2 || r.Recommendations[2].Preference != 1 {
		t.Fatal("ratio/order explanation missing")
	}
	for _, rec := range r.Recommendations {
		for _, c := range rec.Counters {
			if c.After != c.Before+1 || c.After > c.Cap {
				t.Fatalf("bad counter: %+v", c)
			}
		}
	}
	if len(r.Outcomes) != len(in.Demands) || r.Outcomes[5].Reason != "global_cap" {
		t.Fatal("incomplete outcomes")
	}
	charge(&in, "old-work", "member-a", "old-epoch", 1, "active")
	r = requirePreview(t, in)
	if !reflect.DeepEqual(ids(r), []string{"b1", "a1"}) {
		t.Fatalf("existing charge ignored: %v", ids(r))
	}
}

func TestSharedAllowanceAndConfiguredPreference(t *testing.T) {
	in := fixture()
	other := in.Accounts[0]
	other.ID = "other"
	other.Binding = Binding{"other-selection", "revision", "other-context", "other-epoch"}
	in.Accounts = append(in.Accounts, other)
	r := in.Routes[0]
	r.ID = "other-route"
	r.Account = other.ID
	r.Binding = other.Binding
	in.Routes = append(in.Routes, r)
	in.Allowances[0].Cap = 1
	for i := range in.Demands {
		in.Demands[i].Routes = []string{"other-route", "route"}
	}
	result := requirePreview(t, in)
	if len(result.Recommendations) != 1 || result.Recommendations[0].Route != "other-route" {
		t.Fatalf("shared allowance or preference: %+v", result)
	}
	in.Accounts[1].Cap = 0
	result = requirePreview(t, in)
	if len(result.Recommendations) != 1 || result.Recommendations[0].Route != "route" || result.Recommendations[0].Preference != 2 {
		t.Fatal("first feasible configured route not used")
	}
}

func TestUnknownEvidenceCannotCreateCapacity(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Input)
	}{
		{"stale", func(i *Input) {
			i.Allowances[0].Evidence.RetrievedAt = i.Now.Add(-2 * time.Minute)
			i.Allowances[0].Evidence.StartedAt = i.Now.Add(-3 * time.Minute)
		}},
		{"stale-acquisition", func(i *Input) { i.Allowances[0].Evidence.StartedAt = i.Now.Add(-2 * time.Minute) }},
		{"empty-bucket", func(i *Input) {
			no := false
			i.Allowances[0].Evidence.Details.Buckets = append(i.Allowances[0].Evidence.Details.Buckets, accounts.QuotaBucket{Key: "unmeasured", SpendControlReached: &no})
		}},
		{"future", func(i *Input) { i.Allowances[0].Evidence.RetrievedAt = i.Now.Add(time.Second) }},
		{"expired", func(i *Input) { i.Allowances[0].Evidence.ExpiresAt = i.Now }},
		{"missing-time", func(i *Input) { i.Allowances[0].Evidence.StartedAt = time.Time{} }},
		{"provider-attestation", func(i *Input) { i.Allowances[0].Evidence.ProviderObservedAt = &i.Now }},
		{"requires-provider-time", func(i *Input) { i.Policy.AcceptLocalRecency = false }},
		{"partial", func(i *Input) { i.Allowances[0].Evidence.Details.Partial = true }},
		{"omitted", func(i *Input) { i.Allowances[0].Evidence.Details.Omitted = 1 }},
		{"unknown-billing", func(i *Input) { i.Routes[0].Billing = "unknown" }},
		{"credits", func(i *Input) {
			i.Allowances[0].Evidence.Details.Buckets[0].Credits = &accounts.QuotaCredit{Unlimited: true}
		}},
		{"unknown-spend", func(i *Input) { i.Allowances[0].Evidence.Details.Buckets[0].SpendControlReached = nil }},
		{"missing-ordinary", func(i *Input) { i.Allowances[0].Evidence.Details.OrdinaryUsageAllowed = nil }},
		{"source", func(i *Input) { i.Allowances[0].Evidence.Source = "fictional-source" }},
		{"binding", func(i *Input) { i.Allowances[0].Evidence.Binding.Epoch = "changed" }},
		{"route-binding", func(i *Input) { i.Routes[0].Binding.Revision = "changed" }},
		{"bb-thread", func(i *Input) { i.Routes[0].BindingKind = "bb_thread" }},
		{"provider", func(i *Input) { i.Routes[0].Provider = "cursor" }},
		{"partial-occupancy", func(i *Input) { i.Occupancy.Complete = false }},
		{"missing-member", func(i *Input) { i.Occupancy.Members = i.Occupancy.Members[:1] }},
		{"occupancy-age", func(i *Input) { i.Occupancy.AsOf = i.Now.Add(-2 * time.Minute) }},
		{"mapping", func(i *Input) { i.Occupancy.MappingRevision = "changed" }},
		{"gate", func(i *Input) { i.Demands[0].Gate = "unknown" }},
		{"gate-age", func(i *Input) { i.Demands[0].GateAt = i.Now.Add(-2 * time.Minute) }},
		{"window-missing", func(i *Input) { i.Allowances[0].Windows = nil }},
		{"unknown-boundary", func(i *Input) { i.Allowances[0].Windows[0].Boundary = "unknown" }},
		{"nan", func(i *Input) { i.Allowances[0].Evidence.Details.Buckets[0].Windows[0].UsedPercent = math.NaN() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := fixture()
			tc.edit(&in)
			r := Preview(in)
			if r.State != "unavailable" || len(r.Recommendations) != 0 || len(r.Outcomes) != 0 {
				t.Fatalf("unknown evidence produced preview: %+v", r)
			}
		})
	}
}

func TestHoldAndRefusalNeverFailOver(t *testing.T) {
	for _, gate := range []string{"hold", "refusal", "deferred"} {
		t.Run(gate, func(t *testing.T) {
			in := fixture()
			for j := range in.Demands {
				in.Demands[j].Gate = gate
			}
			r := requirePreview(t, in)
			if len(r.Recommendations) != 0 || r.Outcomes[0].Reason != gate {
				t.Fatalf("gate bypassed: %+v", r)
			}
		})
	}
	in := fixture()
	r := in.Routes[0]
	r.ID = "restricted-route"
	r.State = "restricted"
	in.Routes = append(in.Routes, r)
	for j := range in.Demands {
		in.Demands[j].Routes = []string{"restricted-route", "route"}
	}
	out := requirePreview(t, in)
	if len(out.Recommendations) != 0 || out.Outcomes[0].Reason != "restricted" {
		t.Fatal("restriction caused fallback")
	}
}

func TestUnreconciledOldChargesRemain(t *testing.T) {
	in := fixture()
	charge(&in, "old-work", "member-a", "retired-epoch", 3, "unreconciled")
	out := requirePreview(t, in)
	if len(out.Recommendations) != 0 {
		t.Fatal("retired/unreconciled charge refunded")
	}
	in.Occupancy.Charges[0].Slots = 5
	out = requirePreview(t, in)
	if len(out.Recommendations) != 0 {
		t.Fatal("over-cap occupancy refunded")
	}
	in.Occupancy.Charges[0].Allowances = []string{"unmapped"}
	if Preview(in).State != "unavailable" {
		t.Fatal("old charge remapped")
	}
	in = fixture()
	charge(&in, "work-a1", "member-a", "epoch", 1, "active")
	out = requirePreview(t, in)
	if out.Outcomes[0].State != "already_charged" {
		t.Fatalf("duplicate new demand: %+v", out)
	}
}

func TestResetAndReserveFences(t *testing.T) {
	in := fixture()
	w := &in.Allowances[0].Windows[0]
	w.Boundary = "known"
	w.PriorBoundary = in.Now.Add(-5 * time.Second)
	w.Fence = "reconciled"
	w.Reconciliation = "receipt-new"
	if Preview(in).State != "unavailable" {
		t.Fatal("pre-boundary observation reused")
	}
	in.Allowances[0].Evidence.StartedAt = in.Now.Add(-4 * time.Second)
	in.Allowances[0].Evidence.RetrievedAt = in.Now.Add(-3 * time.Second)
	if len(requirePreview(t, in).Recommendations) != 3 {
		t.Fatal("post-boundary evidence not assessed")
	}
	w.Fence = "blocked"
	w.Reconciliation = ""
	if len(requirePreview(t, in).Recommendations) != 0 {
		t.Fatal("exhaustion fence cleared by time")
	}
	w.Fence = "clear"
	w.ReservePercent = 80
	if len(requirePreview(t, in).Recommendations) != 3 {
		t.Fatal("reserve equality rejected")
	}
	w.ReservePercent = 80.01
	if len(requirePreview(t, in).Recommendations) != 0 {
		t.Fatal("reserve threshold ignored")
	}
	w.ReservePercent = 0
	in.Allowances[0].Evidence.Details.Buckets[0].Windows[0].UsedPercent = 100
	if len(requirePreview(t, in).Recommendations) != 0 {
		t.Fatal("exhausted zero-reserve window admitted")
	}
	in = fixture()
	reset := in.Now
	in.Allowances[0].Windows[0].Reset = reset
	in.Allowances[0].Evidence.Details.Buckets[0].Windows[0].ResetsAt = &reset
	if Preview(in).State != "unavailable" {
		t.Fatal("reset assumed refill")
	}
}

func TestAllWindowsAndAllowanceCaps(t *testing.T) {
	in := fixture()
	al := &in.Allowances[0]
	raw := al.Evidence.Details.Buckets[0].Windows[0]
	raw.Name = "secondary"
	raw.UsedPercent = 99
	al.Evidence.Details.Buckets[0].Windows = append(al.Evidence.Details.Buckets[0].Windows, raw)
	w := al.Windows[0]
	w.Meter = "secondary"
	w.Instance = "weekly"
	al.Windows = append(al.Windows, w)
	if len(requirePreview(t, in).Recommendations) != 0 {
		t.Fatal("unfavorable window omitted")
	}
	in = fixture()
	in.Projects[0].Cap = 0
	if got := ids(requirePreview(t, in)); !reflect.DeepEqual(got, []string{"b1", "b2", "b3"}) {
		t.Fatalf("zero project cap: %v", got)
	}
}

func TestBoundsConflictsAndPrivateErrors(t *testing.T) {
	for _, edit := range []func(*Input){
		func(i *Input) { i.Version = 2 },
		func(i *Input) { i.Routes[0].Account = strings.Repeat("a", 129) },
		func(i *Input) { i.Allowances[0].Windows = make([]Window, 17) },
		func(i *Input) { i.Allowances[0].Evidence.Details.Buckets[0].Windows = make([]accounts.QuotaMeter, 3) }, func(i *Input) { i.Scope = "/private/fictional" },
		func(i *Input) { i.Projects[0].Weight = 0 }, func(i *Input) { i.Projects[0].Weight = MaxWeight + 1 },
		func(i *Input) { i.Accounts = append(i.Accounts, i.Accounts[0]) },
		func(i *Input) { i.Demands = append(i.Demands, i.Demands[0]) },
		func(i *Input) { i.Demands = make([]Demand, MaxDemands+1) },
		func(i *Input) { i.Allowances[0].Windows[0].ReservePercent = math.Inf(1) },
		func(i *Input) { charge(i, "work", "member-a", "epoch", MaxSlots+1, "active") },
	} {
		in := fixture()
		edit(&in)
		r := Preview(in)
		if r.State != "invalid_input" || len(r.Recommendations) != 0 || r.Scope != "" {
			t.Fatalf("malformed input accepted/echoed: %+v", r)
		}
	}
}

func TestDeterminismPurityAndCapacity(t *testing.T) {
	in := fixture()
	before, _ := json.Marshal(in)
	want := requirePreview(t, in)
	rng := rand.New(rand.NewSource(19))
	for k := 0; k < 50; k++ {
		rng.Shuffle(len(in.Demands), func(a, b int) { in.Demands[a], in.Demands[b] = in.Demands[b], in.Demands[a] })
		slices.Reverse(in.Projects)
		slices.Reverse(in.Occupancy.ExpectedMembers)
		slices.Reverse(in.Occupancy.Members)
		snapshot, _ := json.Marshal(in)
		if got := Preview(in); !reflect.DeepEqual(got, want) {
			t.Fatal("input ordering changed deterministic result")
		}
		after, _ := json.Marshal(in)
		if string(snapshot) != string(after) {
			t.Fatal("input mutated")
		}
	}
	original := fixture()
	after, _ := json.Marshal(original)
	if string(before) != string(after) {
		t.Fatal("fixture changed")
	}
	for cap := 0; cap <= 6; cap++ {
		for used := 0; used <= 6; used++ {
			x := fixture()
			x.Policy.GlobalCap = cap
			x.Accounts[0].Cap = 6
			x.Allowances[0].Cap = 6
			x.Projects[0].Cap = 6
			x.Projects[1].Cap = 6
			if used > 0 {
				charge(&x, "existing", "member-a", "old", used, "unreconciled")
			}
			got := len(requirePreview(t, x).Recommendations)
			expected := max(0, cap-used)
			if got != expected {
				t.Fatalf("cap %d occupied %d gave %d want %d", cap, used, got, expected)
			}
		}
	}
}

func TestDistinctAndMultipleAllowances(t *testing.T) {
	in := fixture()
	second := in.Allowances[0]
	second.ID, second.Cap = "independent", 1
	in.Allowances = append(in.Allowances, second)
	in.Accounts[0].Allowances = append(in.Accounts[0].Allowances, second.ID)
	out := requirePreview(t, in)
	if len(out.Recommendations) != 1 || len(out.Recommendations[0].Counters) != 5 {
		t.Fatalf("second applicable allowance not charged: %+v", out)
	}
	// Identical quota readings on distinct canonical allowances are not aliases.
	other := in.Accounts[0]
	other.ID = "other"
	other.Binding = Binding{"other-selection", "revision", "other-context", "other-epoch"}
	other.Allowances = []string{"independent"}
	in.Accounts = append(in.Accounts, other)
	in.Accounts[0].Allowances = []string{"shared"}
	in.Allowances[0].Cap = 1
	in.Allowances[1].Evidence.SourceAccount = other.ID
	in.Allowances[1].Evidence.Binding = other.Binding
	r := in.Routes[0]
	r.ID, r.Account, r.Binding = "other-route", other.ID, other.Binding
	in.Routes = append(in.Routes, r)
	for i := range in.Demands {
		in.Demands[i].Routes = []string{"route", "other-route"}
	}
	out = requirePreview(t, in)
	if len(out.Recommendations) != 2 || out.Recommendations[0].Route != "route" || out.Recommendations[1].Route != "other-route" {
		t.Fatalf("independent allowance collapsed: %+v", out)
	}
	want := out
	slices.Reverse(in.Allowances)
	slices.Reverse(in.Accounts)
	slices.Reverse(in.Routes)
	if !reflect.DeepEqual(Preview(in), want) {
		t.Fatal("inventory order changed preview")
	}
}

func TestMaximumChargesPreserveTotalsAndWeightedComparison(t *testing.T) {
	in := fixture()
	in.Policy.GlobalCap, in.Accounts[0].Cap, in.Allowances[0].Cap = MaxSlots, MaxSlots, MaxSlots
	in.Projects[0].Weight, in.Projects[1].Weight = MaxWeight, MaxWeight-1
	for n := 0; n < MaxMembers; n++ {
		// Fixed-width fictional work IDs; no duplicate charges.
		work := string([]byte{'w', byte('a' + n/676), byte('a' + n/26%26), byte('a' + n%26)})
		charge(&in, work, "member-a", "retired-epoch", MaxSlots, "unreconciled")
	}
	if got := requirePreview(t, in); len(got.Recommendations) != 0 || got.Outcomes[0].Reason != "global_cap" {
		t.Fatalf("bounded maximum occupancy lost: %+v", got)
	}
	v, state, _ := validate(in)
	if state != "preview" {
		t.Fatal("maximum valid fixture refused")
	}
	u := usage{projects: map[string]int{"a": MaxMembers * MaxSlots, "b": MaxMembers*MaxSlots - 1}}
	if !lessProject(v, u, "a", "b") || lessProject(v, u, "b", "a") {
		t.Fatal("weighted comparison overflowed or rounded")
	}
}
