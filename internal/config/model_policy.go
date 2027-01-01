package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type ModelPolicy struct {
	Label string       `yaml:"label,omitempty"`
	Loop  []ModelAllow `yaml:"loop,omitempty"`
	Lanes []ModelAllow `yaml:"lanes,omitempty"`
}

type ModelAllow struct {
	Provider string   `yaml:"provider"`
	Model    string   `yaml:"model"`
	Effort   []string `yaml:"effort,omitempty"`
}

const (
	PolicyRoleLoop  = "loop"
	PolicyRoleLanes = "lanes"
)

type PolicyVerdict string

const (
	PolicyInside        PolicyVerdict = "inside"
	PolicyOutside       PolicyVerdict = "outside"
	PolicyNotStated     PolicyVerdict = "not_stated"
	PolicyUnconstrained PolicyVerdict = "unconstrained"
)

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

func (p *ModelPolicy) Entries(role string) []ModelAllow {
	if role == PolicyRoleLanes {
		return p.Lanes
	}
	return p.Loop
}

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

func (a Agent) Effort() string {
	switch {
	case a.BB != nil:
		return a.BB.Reasoning
	case a.Claude != nil:
		return a.Claude.Effort
	case a.Codex != nil:
		if a.Codex.RouteEffort != "" {
			return a.Codex.RouteEffort
		}
		effort, _ := codexDeclaredEffort(a.Codex.ExtraArgs)
		return effort
	case a.Custom != nil:
		return a.Custom.Values["effort"]
	case a.Antigravity != nil:
		return a.Antigravity.Effort
	case a.ACP != nil:
		return a.ACP.Effort
	}
	return ""
}

var codexConfigKeyRE = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*(\.[a-zA-Z0-9_-]+)*$`)

var (
	claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	codexEfforts  = []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
)

func RouteEfforts(provider string) []string {
	switch provider {
	case "claude-code":
		return slices.Clone(claudeEfforts)
	case "codex":
		return slices.Clone(codexEfforts)
	}
	return nil
}

func (a Agent) WithEffort(effort string) (Agent, bool) {
	switch {
	case a.Claude != nil:
		claude := *a.Claude
		claude.Effort = effort
		a.Claude = &claude
	case a.Codex != nil:
		codex := *a.Codex
		codex.RouteEffort = effort
		a.Codex = codex.withDeclaredEffort()
	}
	return a, a.Effort() == effort
}

func CodexEffortArgs(effort string) []string {
	return []string{"-c", "model_reasoning_effort=" + strconv.Quote(effort)}
}

func (a Agent) EffortReadable() bool {
	if a.Codex == nil {
		return true
	}
	_, ok := codexDeclaredEffort(a.Codex.ExtraArgs)
	return ok
}

func (c *Codex) useRouteEffort(effort string) {
	c.RouteEffort = effort
	c.ExtraArgs = withoutCodexEffort(c.ExtraArgs)
}

func (c Codex) withDeclaredEffort() *Codex {
	if c.RouteEffort != "" {
		c.ExtraArgs = append(CodexEffortArgs(c.RouteEffort), withoutCodexEffort(c.ExtraArgs)...)
		c.RouteEffort = ""
	}
	return &c
}

func (f *Fallbacks) OwnCopy() (*Fallbacks, error) {
	out := *f
	out.Candidates = slices.Clone(f.Candidates)
	for i, c := range out.Candidates {
		if c.Codex == nil {
			continue
		}
		out.Candidates[i].Codex = c.Codex.withDeclaredEffort()
		if out.Candidates[i].Effort() != c.Effort() {
			return nil, fmt.Errorf("route %s sets effort %s, which Looptender could not read back beside the loop's codex.extra_args", c.ID, c.Effort())
		}
	}
	return &out, nil
}

func withoutCodexEffort(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		arg, taken, setting := args[i], 1, ""
		switch {
		case arg == "--":
			return append(out, args[i:]...)
		case (arg == "-c" || arg == "--config") && i+1 < len(args):
			setting, taken = args[i+1], 2
		case strings.HasPrefix(arg, "--config="):
			setting = strings.TrimPrefix(arg, "--config=")
		case strings.HasPrefix(arg, "-c"):
			setting = strings.TrimPrefix(arg[2:], "=")
		}
		key, _, _ := strings.Cut(setting, "=")
		root, _, _ := strings.Cut(key, ".")
		if strings.Trim(root, " \t\"'") != "model_reasoning_effort" {
			out = append(out, args[i:i+taken]...)
		}
		i += taken - 1
	}
	return out
}

func codexDeclaredEffort(args []string) (string, bool) {
	var effort string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		var setting string
		switch {
		case arg == "-c" || arg == "--config":
			if len(args) == 0 {
				return "", false
			}
			setting, args = args[0], args[1:]
		case strings.HasPrefix(arg, "--config="):
			setting = strings.TrimPrefix(arg, "--config=")
		case strings.HasPrefix(arg, "-c"):
			setting = strings.TrimPrefix(arg, "-c")
		default:
			return "", false
		}
		key, value, ok := strings.Cut(setting, "=")
		key, value = strings.Trim(key, " \t"), strings.Trim(value, " \t")
		if !ok || !codexConfigKeyRE.MatchString(key) || value == "" || strings.ContainsAny(value, "\r\n\x00") {
			return "", false
		}
		root, _, nested := strings.Cut(key, ".")
		switch root {
		case "profile", "profiles":
			return "", false
		case "model_reasoning_effort":
			if nested || effort != "" {
				return "", false
			}
			effort = codexEffortLevel(value)
			if effort == "" {
				return "", false
			}
		}
	}
	return effort, true
}

func codexEffortLevel(value string) string {
	for _, level := range codexEfforts {
		switch value {
		case level, `"` + level + `"`, "'" + level + "'":
			return level
		}
	}
	return ""
}

type PolicyRoute struct {
	ID       string
	Role     string
	Provider string
	Model    string
	Effort   string
	Disabled bool
	Verdict  PolicyVerdict
}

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

func Outside(routes []PolicyRoute) []PolicyRoute {
	var out []PolicyRoute
	for _, r := range routes {
		if r.Verdict == PolicyOutside {
			out = append(out, r)
		}
	}
	return out
}
