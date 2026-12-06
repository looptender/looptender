package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ModelPolicy is the person's model and effort policy for one loop: which
// provider, model and effort levels the loop's own conversation may run on,
// and which the conversations started under it may. It is configuration a
// person writes. looptender reports against it and never acts on it: no
// route, thread, lane or wake changes because of it, and nothing ranks
// models. See docs/design/model-effort-policy.md.
type ModelPolicy struct {
	// Label is the person's own name for this revision of the policy.
	Label string `yaml:"label,omitempty"`
	// Loop covers the loop's own conversation, on whichever route it is.
	Loop []ModelAllow `yaml:"loop,omitempty"`
	// Lanes covers conversations started under the loop.
	Lanes []ModelAllow `yaml:"lanes,omitempty"`
}

// ModelAllow is one allowed provider and model. An empty Effort allows
// every effort level.
type ModelAllow struct {
	Provider string   `yaml:"provider"`
	Model    string   `yaml:"model"`
	Effort   []string `yaml:"effort,omitempty"`
}

// Policy roles.
const (
	PolicyRoleLoop  = "loop"
	PolicyRoleLanes = "lanes"
)

// PolicyVerdict is how a provider, model and effort stand against a role.
type PolicyVerdict string

const (
	// PolicyInside: an entry allows the provider, model and effort.
	PolicyInside PolicyVerdict = "inside"
	// PolicyOutside: no entry allows them.
	PolicyOutside PolicyVerdict = "outside"
	// PolicyNotStated: the model, or an effort an entry restricts, is not
	// configured or not reported, so it cannot be compared.
	PolicyNotStated PolicyVerdict = "not_stated"
	// PolicyUnconstrained: the policy lists nothing for this role.
	PolicyUnconstrained PolicyVerdict = "unconstrained"
)

// MaxModelPolicyEntries bounds the entries of one role.
const MaxModelPolicyEntries = 32

var (
	policyLabelRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	policyProviderRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	policyModelRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)
	policyEffortRE   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)
)

func (p *ModelPolicy) validate(add func(string, ...any)) {
	if p.Label != "" && !policyLabelRE.MatchString(p.Label) {
		add("loop.model_policy.label must be letters, digits, '.', '_', ':' or '-', at most 64")
	}
	if len(p.Loop) == 0 && len(p.Lanes) == 0 {
		add("loop.model_policy must list loop or lanes entries; remove the section to have no policy")
	}
	for _, role := range []struct {
		name    string
		entries []ModelAllow
	}{{PolicyRoleLoop, p.Loop}, {PolicyRoleLanes, p.Lanes}} {
		if len(role.entries) > MaxModelPolicyEntries {
			add("loop.model_policy.%s may list at most %d entries", role.name, MaxModelPolicyEntries)
		}
		seen := map[[2]string]bool{}
		for i, e := range role.entries {
			where := fmt.Sprintf("loop.model_policy.%s[%d]", role.name, i)
			if !policyProviderRE.MatchString(e.Provider) {
				add("%s.provider must be a provider name such as claude-code", where)
			}
			if !policyModelRE.MatchString(e.Model) {
				add("%s.model must be a model name", where)
			}
			key := [2]string{e.Provider, e.Model}
			if seen[key] {
				add("%s repeats a provider and model listed before it", where)
			}
			seen[key] = true
			for j, eff := range e.Effort {
				if !policyEffortRE.MatchString(eff) {
					add("%s.effort[%d] must be an effort level such as medium", where, j)
				}
				if slices.Contains(e.Effort[:j], eff) {
					add("%s.effort[%d] repeats an effort level", where, j)
				}
			}
		}
	}
}

// Digest is the policy's revision: a short hash of its normalized content,
// computed when read and stored nowhere. Entries are sorted by provider and
// model and efforts sorted, and an empty effort list counts as none, so two
// sections that allow the same things have the same revision. The label
// counts.
func (p *ModelPolicy) Digest() string {
	norm := func(in []ModelAllow) []ModelAllow {
		out := make([]ModelAllow, 0, len(in))
		for _, e := range in {
			var eff []string
			if len(e.Effort) > 0 {
				eff = slices.Clone(e.Effort)
				slices.Sort(eff)
			}
			out = append(out, ModelAllow{Provider: e.Provider, Model: e.Model, Effort: eff})
		}
		slices.SortFunc(out, func(a, b ModelAllow) int {
			if c := strings.Compare(a.Provider, b.Provider); c != 0 {
				return c
			}
			return strings.Compare(a.Model, b.Model)
		})
		return out
	}
	b, _ := json.Marshal(ModelPolicy{Label: p.Label, Loop: norm(p.Loop), Lanes: norm(p.Lanes)})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:6])
}

// Entries returns the role's entries.
func (p *ModelPolicy) Entries(role string) []ModelAllow {
	if role == PolicyRoleLanes {
		return p.Lanes
	}
	return p.Loop
}

// Check says how a provider, model and effort stand against a role. An
// empty model cannot be compared. An empty effort cannot be compared with
// an entry that restricts effort.
func (p *ModelPolicy) Check(role, provider, model, effort string) PolicyVerdict {
	entries := p.Entries(role)
	if len(entries) == 0 {
		return PolicyUnconstrained
	}
	if model == "" {
		return PolicyNotStated
	}
	for _, e := range entries {
		if e.Provider != provider || e.Model != model {
			continue
		}
		switch {
		case len(e.Effort) == 0 || slices.Contains(e.Effort, effort):
			return PolicyInside
		case effort == "":
			return PolicyNotStated
		}
	}
	return PolicyOutside
}

// Effort returns the effort level this agent targets, if configured.
func (a Agent) Effort() string {
	switch {
	case a.BB != nil:
		return a.BB.Reasoning
	case a.Claude != nil:
		return a.Claude.Effort
	case a.Custom != nil:
		return a.Custom.Values["effort"]
	}
	return ""
}

// PolicyRoute is one configured route, or the lanes one starts, checked
// against the policy.
type PolicyRoute struct {
	// ID is the route's ID: primary or a fallback's.
	ID string
	// Role is loop for the conversation a route runs, or lanes for the
	// successor lanes a new-conversation route starts for blocked lanes.
	Role     string
	Provider string
	Model    string
	Effort   string
	Disabled bool
	Verdict  PolicyVerdict
}

// ModelPolicyRoutes checks the first route, every route in the loop's list
// (its own fallbacks or the standard list it follows, switched off or not)
// and the successor lanes a new-conversation route starts. It is nil when
// the loop has no policy. It reads configuration only.
func (c *Config) ModelPolicyRoutes() []PolicyRoute {
	p := c.Loop.ModelPolicy
	if p == nil {
		return nil
	}
	check := func(id, role string, disabled bool, provider, model, effort string) PolicyRoute {
		return PolicyRoute{ID: id, Role: role, Provider: provider, Model: model, Effort: effort, Disabled: disabled, Verdict: p.Check(role, provider, model, effort)}
	}
	a := c.Loop.Agent
	out := []PolicyRoute{check("primary", PolicyRoleLoop, false, a.Provider, a.Model(), a.Effort())}
	if c.FallbackSet == nil {
		return out
	}
	for _, f := range c.FallbackSet.Candidates {
		out = append(out, p.CandidateRoutes(f)...)
	}
	return out
}

// CandidateRoutes checks one route: the conversation it runs and, for a
// new-conversation route that replaces blocked lanes, the successor lanes
// it starts.
func (p *ModelPolicy) CandidateRoutes(f Candidate) []PolicyRoute {
	check := func(role, model, effort string) PolicyRoute {
		return PolicyRoute{ID: f.ID, Role: role, Provider: f.Provider, Model: model, Effort: effort, Disabled: f.Disabled, Verdict: p.Check(role, f.Provider, model, effort)}
	}
	out := []PolicyRoute{check(PolicyRoleLoop, f.Model(), f.Effort())}
	if f.BB != nil && f.BB.ReplacesChildren() {
		m, r := f.BB.SuccessorModel()
		out = append(out, check(PolicyRoleLanes, m, r))
	}
	return out
}

// Outside keeps the routes the policy does not allow. A route whose model
// or effort is not stated cannot be compared and is not kept: status and
// doctor report it.
func Outside(routes []PolicyRoute) []PolicyRoute {
	var out []PolicyRoute
	for _, r := range routes {
		if r.Verdict == PolicyOutside {
			out = append(out, r)
		}
	}
	return out
}
