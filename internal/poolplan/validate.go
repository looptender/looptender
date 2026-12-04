package poolplan

import (
	"math"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func id(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
func binding(b Binding) bool {
	return id(b.Selection) && id(b.Revision) && id(b.Context) && id(b.Epoch)
}
func stamp(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 2000 && t.Year() <= 9999 && t.Location() == time.UTC
}
func fresh(t, now time.Time, age time.Duration) bool {
	// Sub saturates beyond the duration range. Compare instants instead, with
	// equality eligible. Positive durations are at most about 292 years, so
	// subtracting one from a validated year 2000..9999 cannot overflow Time.
	// The computed lower bound may precede 2000; only input stamps need to be
	// within the supported range. Check positivity before negating the duration.
	return age > 0 && stamp(t) && stamp(now) && !t.After(now) && !t.Before(now.Add(-age))
}
func capOK(n int) bool       { return n >= 0 && n <= MaxSlots }
func percent(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n <= 100 }
func unique(xs []string, max int) bool {
	if len(xs) > max {
		return false
	}
	seen := map[string]bool{}
	for _, s := range xs {
		if !id(s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, s := range a {
		if !slices.Contains(b, s) {
			return false
		}
	}
	return true
}

type inventory struct {
	projects   map[string]Project
	accounts   map[string]Account
	allowances map[string]Allowance
	routes     map[string]Route
	members    map[string]Member
	blocked    map[string]bool
	work       map[string]bool
}

// validate collects fixed diagnostics in a set: input order never chooses which
// invalid/unavailable reason is returned. No unvalidated reference is echoed.
func validate(in Input) (inventory, string, string) {
	v := inventory{map[string]Project{}, map[string]Account{}, map[string]Allowance{}, map[string]Route{}, map[string]Member{}, map[string]bool{}, map[string]bool{}}
	bad, unknown := map[string]bool{}, map[string]bool{}
	invalid := func(s string) { bad[s] = true }
	unavailable := func(s string) { unknown[s] = true }
	if in.Version != 1 || !stamp(in.Now) || !id(in.Scope) || !id(in.ScopeRevision) || !id(in.MappingRevision) || !id(in.PolicyRevision) || !id(in.Snapshot) {
		invalid("envelope")
	}
	p := in.Policy
	if !capOK(p.GlobalCap) || p.MaxQuotaAge <= 0 || p.MaxOccupancyAge <= 0 || p.MaxGateAge <= 0 || p.MaxCaptureSpan <= 0 {
		invalid("policy")
	}
	if !p.AcceptLocalRecency {
		unavailable("provider_freshness_unavailable")
	}
	// Bound every top-level collection before traversing it.
	if !boundedInput(in) {
		return v, "invalid_input", "bounds"
	}
	for _, x := range in.Projects {
		if !id(x.ID) || !capOK(x.Cap) || x.Weight < 1 || x.Weight > MaxWeight {
			invalid("project")
		}
		if _, ok := v.projects[x.ID]; ok {
			invalid("duplicate_project")
		}
		v.projects[x.ID] = x
	}
	contexts := map[string]string{}
	for _, x := range in.Accounts {
		if !id(x.ID) || !capOK(x.Cap) || !binding(x.Binding) || !unique(x.Allowances, MaxResources) || len(x.Allowances) == 0 {
			invalid("account")
		}
		if _, ok := v.accounts[x.ID]; ok {
			invalid("duplicate_account")
		}
		v.accounts[x.ID] = x
		// A selected context cannot manufacture two independent accounts.
		if prior, ok := contexts[x.Binding.Context]; ok && prior != x.ID {
			invalid("context_conflict")
		}
		contexts[x.Binding.Context] = x.ID
	}
	for _, a := range in.Allowances {
		if !id(a.ID) || !capOK(a.Cap) {
			invalid("allowance")
		}
		if _, ok := v.allowances[a.ID]; ok {
			invalid("duplicate_allowance")
		}
		v.allowances[a.ID] = a
		e := a.Evidence
		ac, ok := v.accounts[e.SourceAccount]
		if !ok || !slices.Contains(ac.Allowances, a.ID) || e.Binding != ac.Binding || !binding(e.Binding) {
			unavailable("identity_unavailable")
		}
		if !id(e.Receipt) || e.Source != accounts.QuotaSource || e.ProviderObservedAt != nil {
			unavailable("provenance_unavailable")
		}
		if !fresh(e.RetrievedAt, in.Now, p.MaxQuotaAge) || !fresh(e.StartedAt, in.Now, p.MaxQuotaAge) || e.StartedAt.After(e.RetrievedAt) || !stamp(e.ExpiresAt) || !in.Now.Before(e.ExpiresAt) || e.RetrievedAt.After(in.Occupancy.CapturedAt) {
			unavailable("quota_time_unavailable")
		}
		d := e.Details
		// Bound nested data before calling the existing pure structural validator.
		if d == nil || len(d.Buckets) > accounts.MaxQuotaBuckets || len(a.Windows) > 16 {
			unavailable("quota_incomplete")
			continue
		}
		bounded := true
		for _, b := range d.Buckets {
			if len(b.Windows) > 2 {
				bounded = false
			}
			if len(b.Key) > 64 {
				bounded = false
			}
		}
		if !bounded {
			invalid("bounds")
			continue
		}
		if !accounts.ValidQuotaDetails(d) || d.Partial || d.Omitted != 0 || d.OrdinaryUsageAllowed == nil {
			unavailable("quota_incomplete")
			continue
		}
		if !*d.OrdinaryUsageAllowed {
			v.blocked[a.ID] = true
		}
		meters := map[string]accounts.QuotaMeter{}
		for _, b := range d.Buckets {
			if b.Partial || len(b.Windows) == 0 || b.Credits != nil || b.Individual != nil || b.SpendControlReached == nil {
				unavailable("billing_or_quota_unknown")
			}
			if b.SpendControlReached != nil && *b.SpendControlReached {
				v.blocked[a.ID] = true
			}
			for _, w := range b.Windows {
				meters[b.Key+"/"+w.Name] = w
			}
		}
		if len(meters) == 0 || len(meters) != len(a.Windows) {
			unavailable("window_mapping_incomplete")
		}
		seen, instances := map[string]bool{}, map[string]bool{}
		for _, w := range a.Windows {
			key := w.Bucket + "/" + w.Meter
			raw, ok := meters[key]
			if !id(w.Instance) || !id(w.Bucket) || !id(w.Meter) || seen[key] || instances[w.Instance] || !percent(w.ReservePercent) {
				invalid("window")
			}
			seen[key], instances[w.Instance] = true, true
			if !ok || raw.ResetsAt == nil || raw.DurationMinutes == nil || !stamp(w.Reset) || !w.Reset.Equal(*raw.ResetsAt) || w.DurationMinutes != *raw.DurationMinutes || !w.Reset.After(in.Now) {
				unavailable("window_identity_unavailable")
			}
			switch w.Boundary {
			case "none_known":
				if !w.PriorBoundary.IsZero() {
					invalid("window_boundary")
				}
			case "known":
				if !stamp(w.PriorBoundary) || !w.PriorBoundary.Before(w.Reset) || e.StartedAt.Before(w.PriorBoundary) {
					unavailable("window_boundary_unavailable")
				}
			default:
				unavailable("window_boundary_unavailable")
			}
			switch w.Fence {
			case "clear":
				if w.Reconciliation != "" {
					invalid("window_fence")
				}
			case "blocked":
				v.blocked[a.ID] = true
			case "reconciled":
				if w.Boundary != "known" || !id(w.Reconciliation) {
					unavailable("window_fence_unavailable")
				}
			default:
				unavailable("window_fence_unavailable")
			}
			if raw.UsedPercent >= 100 || 100-raw.UsedPercent < w.ReservePercent {
				v.blocked[a.ID] = true
			}
		}
	}
	for _, a := range in.Accounts {
		for _, ref := range a.Allowances {
			if _, ok := v.allowances[ref]; !ok {
				unavailable("allowance_missing")
			}
		}
	}
	for _, r := range in.Routes {
		if !id(r.ID) || !id(r.Model) || !id(r.Effort) {
			invalid("route")
		}
		if _, ok := v.routes[r.ID]; ok {
			invalid("duplicate_route")
		}
		v.routes[r.ID] = r
		ac, ok := v.accounts[r.Account]
		if !ok || r.Binding != ac.Binding {
			unavailable("identity_unavailable")
		}
		if r.Provider != "codex" || r.BindingKind != "explicit" {
			unavailable("unsupported_binding")
		}
		if r.Billing != "subscription" {
			unavailable("billing_unavailable")
		}
		if r.State != "ready" && r.State != "disabled" && r.State != "restricted" {
			unavailable("route_state_unknown")
		}
	}
	o := in.Occupancy
	if !o.Complete || !unique(o.ExpectedMembers, MaxMembers) || o.ScopeRevision != in.ScopeRevision || o.MappingRevision != in.MappingRevision || o.PolicyRevision != in.PolicyRevision {
		unavailable("occupancy_incomplete")
	}
	if !fresh(o.AsOf, in.Now, p.MaxOccupancyAge) || !fresh(o.CapturedAt, in.Now, p.MaxOccupancyAge) || !fresh(o.StartedAt, o.CapturedAt, p.MaxCaptureSpan) || o.AsOf.After(o.CapturedAt) {
		unavailable("occupancy_time_unavailable")
	}
	for _, m := range o.Members {
		if !id(m.ID) || !slices.Contains(o.ExpectedMembers, m.ID) {
			unavailable("occupancy_incomplete")
		}
		if _, ok := v.members[m.ID]; ok {
			invalid("duplicate_member")
		}
		v.members[m.ID] = m
		if _, ok := v.projects[m.Project]; !ok {
			unavailable("project_missing")
		}
	}
	if len(v.members) != len(o.ExpectedMembers) {
		unavailable("occupancy_incomplete")
	}
	for _, c := range o.Charges {
		ac, exists := v.accounts[c.Account]
		_, member := v.members[c.Member]
		if !id(c.Work) || !id(c.Epoch) || c.Slots < 1 || c.Slots > MaxSlots || !unique(c.Allowances, MaxResources) {
			invalid("charge")
		}
		if !exists || !member {
			unavailable("charge_identity_unavailable")
		}
		// Retired epochs are accepted, but never remapped. If the original allowance
		// set differs from current mapping, include a retained resource entry instead.
		if !sameSet(c.Allowances, ac.Allowances) {
			unavailable("charge_mapping_unavailable")
		}
		if c.State != "active" && c.State != "unreconciled" {
			unavailable("charge_state_unknown")
		}
		if v.work[c.Work] {
			invalid("duplicate_charge")
		}
		v.work[c.Work] = true
	}
	seen, work := map[string]bool{}, map[string]bool{}
	for _, d := range in.Demands {
		if !id(d.ID) || !id(d.Work) || !id(d.Revision) || !id(d.GateRef) || !id(d.GateRevision) || !unique(d.Routes, MaxRoutes) || len(d.Routes) == 0 {
			invalid("demand")
		}
		if seen[d.ID] || work[d.Work] {
			invalid("duplicate_demand")
		}
		seen[d.ID], work[d.Work] = true, true
		if _, ok := v.members[d.Member]; !ok {
			unavailable("member_missing")
		}
		for _, r := range d.Routes {
			if _, ok := v.routes[r]; !ok {
				unavailable("route_missing")
			}
		}
		if !fresh(d.GateAt, in.Now, p.MaxGateAge) || d.GateAt.After(o.CapturedAt) {
			unavailable("gate_time_unavailable")
		}
		if d.Gate != "ready" && d.Gate != "hold" && d.Gate != "refusal" && d.Gate != "deferred" {
			unavailable("gate_unknown")
		}
	}
	first := func(m map[string]bool) string {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		return keys[0]
	}
	if len(bad) > 0 {
		return v, "invalid_input", first(bad)
	}
	if len(unknown) > 0 {
		return v, "unavailable", first(unknown)
	}
	return v, "preview", ""
}

// Reject oversized strings before map hashing, composite keys or imported
// validators. This checks lengths only; semantic validation follows. Top-level
// and nested collection bounds are checked before iterating each collection.
func boundedInput(in Input) bool {
	text := func(xs ...string) bool {
		for _, s := range xs {
			if len(s) > 128 {
				return false
			}
		}
		return true
	}
	refs := func(xs []string, n int) bool {
		if len(xs) > n {
			return false
		}
		for _, s := range xs {
			if !text(s) {
				return false
			}
		}
		return true
	}
	bind := func(b Binding) bool { return text(b.Selection, b.Revision, b.Context, b.Epoch) }
	if len(in.Projects) > MaxResources || len(in.Accounts) > MaxResources || len(in.Allowances) > MaxResources || len(in.Routes) > MaxRoutes || len(in.Demands) > MaxDemands || len(in.Occupancy.Members) > MaxMembers || len(in.Occupancy.Charges) > MaxMembers {
		return false
	}
	if !text(in.Scope, in.ScopeRevision, in.MappingRevision, in.PolicyRevision, in.Snapshot) {
		return false
	}
	for _, p := range in.Projects {
		if !text(p.ID) {
			return false
		}
	}
	for _, a := range in.Accounts {
		if !text(a.ID) || !bind(a.Binding) || !refs(a.Allowances, MaxResources) {
			return false
		}
	}
	for _, a := range in.Allowances {
		e := a.Evidence
		if !text(a.ID, e.Receipt, e.SourceAccount, e.Source) || !bind(e.Binding) || len(a.Windows) > 16 {
			return false
		}
		for _, w := range a.Windows {
			if !text(w.Bucket, w.Meter, w.Instance, w.Boundary, w.Fence, w.Reconciliation) {
				return false
			}
		}
		if e.Details != nil {
			if len(e.Details.Buckets) > accounts.MaxQuotaBuckets {
				return false
			}
			for _, b := range e.Details.Buckets {
				if !text(b.Key) || len(b.Windows) > 2 {
					return false
				}
				for _, w := range b.Windows {
					if !text(w.Name) {
						return false
					}
				}
				if b.Credits != nil && b.Credits.Balance != nil && !text(*b.Credits.Balance) {
					return false
				}
				if b.Individual != nil && !text(b.Individual.Limit, b.Individual.Used) {
					return false
				}
			}
		}
	}
	for _, r := range in.Routes {
		if !text(r.ID, r.Account, r.Provider, r.Model, r.Effort, r.BindingKind, r.Billing, r.State) || !bind(r.Binding) {
			return false
		}
	}
	o := in.Occupancy
	if !text(o.ScopeRevision, o.MappingRevision, o.PolicyRevision) || !refs(o.ExpectedMembers, MaxMembers) {
		return false
	}
	for _, m := range o.Members {
		if !text(m.ID, m.Project) {
			return false
		}
	}
	for _, c := range o.Charges {
		if !text(c.Work, c.Member, c.Epoch, c.Account, c.State) || !refs(c.Allowances, MaxResources) {
			return false
		}
	}
	for _, d := range in.Demands {
		if !text(d.ID, d.Work, d.Revision, d.Member, d.GateRef, d.GateRevision, d.Gate) || !refs(d.Routes, MaxRoutes) {
			return false
		}
	}
	return true
}
