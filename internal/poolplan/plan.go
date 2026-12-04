package poolplan

import "slices"

type usage struct {
	global                         int
	projects, accounts, allowances map[string]int
}

// Preview evaluates one immutable supplied snapshot. Repeating this call can
// suggest the same slots: there is no cross-call reservation or execution grant.
func Preview(in Input) Result {
	out := Result{EvidenceBasis: "supplied", Authentication: "not_verified", OccupancyScope: "managed_only", ExternalConsumption: "not_covered"}
	v, state, reason := validate(in)
	out.State, out.Reason = state, reason
	if state != "preview" {
		return out
	}
	out.Scope, out.Snapshot, out.PolicyRevision, out.At = in.Scope, in.Snapshot, in.PolicyRevision, in.Now
	u := usage{projects: map[string]int{}, accounts: map[string]int{}, allowances: map[string]int{}}
	// 1024 rows of at most 1024 slots; bounded totals and weighted products fit
	// even a 32-bit int. Existing over-cap charges are kept, never clamped away.
	for _, c := range in.Occupancy.Charges {
		u.global += c.Slots
		u.projects[v.members[c.Member].Project] += c.Slots
		u.accounts[c.Account] += c.Slots
		for _, a := range c.Allowances {
			u.allowances[a] += c.Slots
		}
	}
	demands := slices.Clone(in.Demands)
	slices.SortFunc(demands, func(a, b Demand) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	results := map[string]Outcome{}
	for {
		chosen := -1
		var chosenRoute Route
		rank := 0
		for i, d := range demands {
			if _, done := results[d.ID]; done {
				continue
			}
			r, n, why := candidate(in, v, u, d)
			if why != "" {
				continue
			}
			p := v.members[d.Member].Project
			if chosen < 0 || lessProject(v, u, p, v.members[demands[chosen].Member].Project) {
				chosen, chosenRoute, rank = i, r, n
			}
		}
		if chosen < 0 {
			break
		}
		d := demands[chosen]
		project := v.members[d.Member].Project
		a := v.accounts[chosenRoute.Account]
		rec := Recommendation{Demand: d.ID, Route: chosenRoute.ID, Account: a.ID, Project: project, Preference: rank, Charged: u.projects[project], Weight: v.projects[project].Weight}
		rec.Counters = append(rec.Counters, Counter{"global", in.Scope, u.global, u.global + 1, in.Policy.GlobalCap}, Counter{"project", project, u.projects[project], u.projects[project] + 1, v.projects[project].Cap}, Counter{"account", a.ID, u.accounts[a.ID], u.accounts[a.ID] + 1, a.Cap})
		refs := slices.Clone(a.Allowances)
		slices.Sort(refs)
		for _, ref := range refs {
			al := v.allowances[ref]
			rec.Counters = append(rec.Counters, Counter{"allowance", ref, u.allowances[ref], u.allowances[ref] + 1, al.Cap})
			windows := slices.Clone(al.Windows)
			slices.SortFunc(windows, func(a, b Window) int {
				if a.Instance < b.Instance {
					return -1
				}
				if a.Instance > b.Instance {
					return 1
				}
				return 0
			})
			for _, w := range windows {
				for _, bucket := range al.Evidence.Details.Buckets {
					if bucket.Key == w.Bucket {
						for _, m := range bucket.Windows {
							if m.Name == w.Meter {
								rec.Reserves = append(rec.Reserves, ReserveCheck{ref, w.Instance, 100 - m.UsedPercent, w.ReservePercent})
							}
						}
					}
				}
			}
			u.allowances[ref]++
		}
		u.global++
		u.projects[project]++
		u.accounts[a.ID]++
		out.Recommendations = append(out.Recommendations, rec)
		results[d.ID] = Outcome{d.ID, "recommended", "configured_route_within_caps"}
	}
	for _, d := range demands {
		r, ok := results[d.ID]
		if !ok {
			_, _, why := candidate(in, v, u, d)
			r = Outcome{d.ID, "not_recommended", why}
			if why == "already_charged" {
				r.State = "already_charged"
			}
		}
		out.Outcomes = append(out.Outcomes, r)
	}
	return out
}

func lessProject(v inventory, u usage, a, b string) bool {
	left := u.projects[a] * v.projects[b].Weight
	right := u.projects[b] * v.projects[a].Weight
	return left < right || left == right && a < b
}

func candidate(in Input, v inventory, u usage, d Demand) (Route, int, string) {
	none := func(s string) (Route, int, string) { return Route{}, 0, s }
	// A request-level hold/refusal cannot be turned into account failover.
	if d.Gate != "ready" {
		return none(d.Gate)
	}
	for _, r := range d.Routes {
		if v.routes[r].State == "restricted" {
			return none("restricted")
		}
	}
	if v.work[d.Work] {
		return none("already_charged")
	}
	if u.global >= in.Policy.GlobalCap {
		return none("global_cap")
	}
	p := v.members[d.Member].Project
	if u.projects[p] >= v.projects[p].Cap {
		return none("project_cap")
	}
	// Explain every unavailable preferred route with fixed precedence. Return a
	// stable aggregate reason when no route fits, never an untrusted label.
	reason := "no_eligible_route"
	for i, ref := range d.Routes {
		r := v.routes[ref]
		a := v.accounts[r.Account]
		if r.State != "ready" {
			continue
		}
		if u.accounts[a.ID] >= a.Cap {
			reason = "resource_cap"
			continue
		}
		blocked, full := false, false
		for _, ref := range a.Allowances {
			if v.blocked[ref] {
				blocked = true
			}
			if u.allowances[ref] >= v.allowances[ref].Cap {
				full = true
			}
		}
		if full {
			reason = "resource_cap"
			continue
		}
		if blocked {
			if reason != "resource_cap" {
				reason = "reserve_or_quota_blocked"
			}
			continue
		}
		return r, i + 1, ""
	}
	return none(reason)
}
