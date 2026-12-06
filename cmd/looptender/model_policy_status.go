package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
)

// modelPolicyStatus is the loop's configured model and effort policy and
// how its configured routes, and the lanes on record, stand against it. It
// is read from configuration and lane-models.json only. Nothing acts on it:
// no route, thread, lane or wake changes because of it.
type modelPolicyStatus struct {
	Label string `json:"label,omitempty"`
	// Revision is a short hash of the policy's content, stored nowhere.
	Revision string            `json:"revision"`
	Routes   []policyRouteView `json:"routes"`
	// CurrentNotInList names the route the loop is on when it is not in the
	// loop's list any more (status marks such a route), so not compared.
	CurrentNotInList string `json:"currentNotInList,omitempty"`
	// LanesOnRecord is absent when the policy lists no lanes entries or
	// there is no readable lane record.
	LanesOnRecord *policyLanesView `json:"lanesOnRecord,omitempty"`
}

// policyRouteView is one configured route, or the successor lanes a
// new-conversation route starts (role lanes).
type policyRouteView struct {
	ID       string `json:"id"`
	Role     string `json:"role"`
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	// Current marks the route the loop is on.
	Current bool   `json:"current,omitempty"`
	Verdict string `json:"verdict"`
}

// policyLanesView counts the direct lanes on record by verdict, with the
// outside ones by provider, model and effort.
type policyLanesView struct {
	CheckedAt time.Time        `json:"checkedAt"`
	Inside    int              `json:"inside"`
	Outside   int              `json:"outside"`
	NotStated int              `json:"notStated"`
	ByOutside []laneModelCount `json:"byOutside,omitempty"`
}

func describeModelPolicy(cfg *config.Config, target string, lanes *laneModelsStatus) *modelPolicyStatus {
	p := cfg.Loop.ModelPolicy
	if p == nil {
		return nil
	}
	out := &modelPolicyStatus{Label: p.Label, Revision: p.Digest(), Routes: []policyRouteView{}}
	for _, r := range cfg.ModelPolicyRoutes() {
		out.Routes = append(out.Routes, policyRouteView{ID: r.ID, Role: r.Role, Provider: r.Provider, Model: r.Model, Effort: r.Effort, Disabled: r.Disabled, Current: r.Role == config.PolicyRoleLoop && r.ID == target, Verdict: string(r.Verdict)})
	}
	if target != "" && !slices.ContainsFunc(out.Routes, func(r policyRouteView) bool { return r.Current }) {
		out.CurrentNotInList = target
	}
	if len(p.Lanes) > 0 && lanes != nil && lanes.Availability == "recorded" {
		v := &policyLanesView{CheckedAt: *lanes.CheckedAt}
		for _, c := range lanes.ByModel {
			switch p.Check(config.PolicyRoleLanes, c.Provider, c.Model, c.Effort) {
			case config.PolicyInside:
				v.Inside += c.Lanes
			case config.PolicyOutside:
				v.Outside += c.Lanes
				v.ByOutside = append(v.ByOutside, c)
			default:
				v.NotStated += c.Lanes
			}
		}
		out.LanesOnRecord = v
	}
	return out
}

// policyRouteName words a route for the status line.
func policyRouteName(r policyRouteView) string {
	s := r.ID
	if r.Role == config.PolicyRoleLanes {
		s = "successor lanes of " + r.ID
	}
	if r.Disabled {
		s += " (switched off)"
	}
	return s
}

func printModelPolicy(w io.Writer, s *modelPolicyStatus) {
	if s == nil {
		return
	}
	name := "revision " + s.Revision
	if s.Label != "" {
		name = s.Label + ", " + name
	}
	byVerdict := map[string][]string{}
	current := ""
	for _, r := range s.Routes {
		if r.Current {
			current = fmt.Sprintf("; the loop is on %s, %s", r.ID, verdictWords(r.Verdict))
		}
		byVerdict[r.Verdict] = append(byVerdict[r.Verdict], policyRouteName(r))
	}
	if s.CurrentNotInList != "" {
		current = fmt.Sprintf("; the loop is on %s, a route no longer in its list, so not compared", s.CurrentNotInList)
	}
	parts := []string{}
	for _, v := range []string{"outside", "not_stated"} {
		if n := byVerdict[v]; len(n) > 0 {
			parts = append(parts, verdictWords(v)+": "+strings.Join(n, ", "))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "every configured route is inside it or unconstrained")
	}
	fmt.Fprintf(w, "model policy: %s%s; %s\n", name, current, strings.Join(parts, "; "))
	if l := s.LanesOnRecord; l != nil {
		line := fmt.Sprintf("lanes vs policy: at the check of %s, %d inside, %d outside, %d not compared", when(l.CheckedAt), l.Inside, l.Outside, l.NotStated)
		if len(l.ByOutside) > 0 {
			rows := make([]string, 0, len(l.ByOutside))
			for _, c := range l.ByOutside {
				rows = append(rows, fmt.Sprintf("%d on %s", c.Lanes, laneModelLabel(c)))
			}
			line += " (outside: " + strings.Join(rows, "; ") + ")"
		}
		fmt.Fprintln(w, line)
	}
}

func verdictWords(v string) string {
	switch v {
	case string(config.PolicyInside):
		return "inside the policy"
	case string(config.PolicyOutside):
		return "outside the policy"
	case string(config.PolicyNotStated):
		return "model or effort not stated, so not compared"
	}
	return "not constrained by the policy"
}

// doctorModelPolicy reports the policy and warns for each configured route,
// or successor lanes, outside it. It reads configuration only.
func doctorModelPolicy(r *doctorReport, cfg *config.Config) {
	p := cfg.Loop.ModelPolicy
	if p == nil {
		return
	}
	name := "revision " + p.Digest()
	if p.Label != "" {
		name = p.Label + ", " + name
	}
	routes := cfg.ModelPolicyRoutes()
	r.add("model_policy", "ok", fmt.Sprintf("Model policy %s: %d configured route(s) checked against it. looptender changes no route, thread or lane because of it.", name, len(routes)), "")
	for _, rt := range routes {
		v := policyRouteView{ID: rt.ID, Role: rt.Role, Disabled: rt.Disabled}
		id := rt.ID
		if rt.Role == config.PolicyRoleLanes {
			id += ".lanes"
		}
		switch rt.Verdict {
		case config.PolicyOutside:
			r.add("model_policy.outside."+id, "warning",
				fmt.Sprintf("Route %s runs %s, which loop.model_policy.%s does not allow.", policyRouteName(v), laneModelLabel(laneModelCount{Provider: rt.Provider, Model: rt.Model, Effort: rt.Effort}), rt.Role),
				"Change the route, or add it to loop.model_policy if it is intended. The loop is not moved because of the policy.")
		case config.PolicyNotStated:
			r.add("model_policy.unstated."+id, "unavailable",
				fmt.Sprintf("Route %s does not state its model or effort, so it cannot be compared with loop.model_policy.%s.", policyRouteName(v), rt.Role),
				"Nothing to change if the route is meant to inherit its model; this says the comparison is missing.")
		}
	}
}
