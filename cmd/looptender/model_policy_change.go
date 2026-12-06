package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"gopkg.in/yaml.v3"
)

// The checks at the points that choose a model: init, transfer apply,
// transfer replace-children and fallbacks add (which fallbacks arm and
// routes add --loop use). A change that would put the loop's own
// conversation, or lanes looptender starts, outside the loop's model policy
// is refused before anything is written; the person edits the policy first.
// Routes already outside the policy, which the change does not touch, are
// left as they are: status and doctor report them, and nothing moves the
// loop because of the policy. See docs/design/model-effort-policy.md.

// modelPolicyRefusal is the refusal for the routes a change would put
// outside the policy, or nil when there are none.
func modelPolicyRefusal(p *config.ModelPolicy, outside []config.PolicyRoute) error {
	if p == nil || len(outside) == 0 {
		return nil
	}
	name := "revision " + p.Digest()
	if p.Label != "" {
		name = p.Label + ", " + name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The loop's model policy (%s) does not allow this change:", name)
	for _, r := range outside {
		fmt.Fprintf(&b, "\n  - %s would run %s, which loop.model_policy.%s does not allow; it allows %s.",
			policyRouteName(policyRouteView{ID: r.ID, Role: r.Role, Disabled: r.Disabled}), policyRunLabel(r.Provider, r.Model, r.Effort), r.Role, policyAllowedLabel(p.Entries(r.Role)))
	}
	b.WriteString("\n  Choose a model and effort the policy lists, or edit loop.model_policy first if this one is intended. Nothing was changed.")
	return errors.New(b.String())
}

// policyRunLabel words a provider, model and effort as configured.
func policyRunLabel(provider, model, effort string) string {
	or := func(s string) string {
		if s == "" {
			return "not stated"
		}
		return s
	}
	return fmt.Sprintf("%s, model %s, effort %s", provider, or(model), or(effort))
}

// policyAllowedLabel lists a role's entries.
func policyAllowedLabel(entries []config.ModelAllow) string {
	rows := make([]string, 0, len(entries))
	for _, e := range entries {
		eff := "any effort"
		if len(e.Effort) > 0 {
			eff = "effort " + strings.Join(e.Effort, " or ")
		}
		rows = append(rows, fmt.Sprintf("%s model %s (%s)", e.Provider, e.Model, eff))
	}
	return strings.Join(rows, "; ")
}

// readModelPolicyFile reads the section init writes as loop.model_policy:
// label, loop and lanes, as in the configuration. Unknown keys are refused.
func readModelPolicyFile(path string) (*config.ModelPolicy, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--model-policy: the file cannot be read: %w", err)
	}
	if len(b) > 64<<10 {
		return nil, errors.New("--model-policy: the file is larger than 64 KiB")
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	var p config.ModelPolicy
	if err := d.Decode(&p); err != nil {
		return nil, fmt.Errorf("--model-policy: the file must hold label, loop and lanes as in loop.model_policy: %w", err)
	}
	return &p, nil
}

// modelPolicyRefusalFor checks one conversation or set of lanes a change
// would start: id names it in the refusal.
func modelPolicyRefusalFor(p *config.ModelPolicy, id, role, provider, model, effort string) error {
	if p == nil {
		return nil
	}
	r := config.PolicyRoute{ID: id, Role: role, Provider: provider, Model: model, Effort: effort, Verdict: p.Check(role, provider, model, effort)}
	return modelPolicyRefusal(p, config.Outside([]config.PolicyRoute{r}))
}
