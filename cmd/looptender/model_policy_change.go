package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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
	return modelPolicyRefusalOf("The loop's", p, outside)
}

// modelPolicyRefusalOf is modelPolicyRefusal with the policy's owner named,
// such as "Loop example-release's" for a change to the standard list.
func modelPolicyRefusalOf(whose string, p *config.ModelPolicy, outside []config.PolicyRoute) error {
	if p == nil || len(outside) == 0 {
		return nil
	}
	name := "revision " + p.Digest()
	if p.Label != "" {
		name = p.Label + ", " + name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s model policy (%s) does not allow this change:", whose, name)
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

// policyNewlyOutside keeps the routes a change to a route list switches on
// or brings in that the policy does not allow: outside it and switched on
// in after, and not both in before. A route already on and outside the
// policy is left as it is, and a route switched off is not run, so neither
// blocks the change; status and doctor report them.
func policyNewlyOutside(p *config.ModelPolicy, before, after *config.Fallbacks) []config.PolicyRoute {
	if p == nil {
		return nil
	}
	on := func(fb *config.Fallbacks) []config.PolicyRoute {
		var out []config.PolicyRoute
		if fb == nil {
			return out
		}
		for _, c := range fb.Candidates {
			for _, r := range config.Outside(p.CandidateRoutes(c)) {
				if !r.Disabled {
					out = append(out, r)
				}
			}
		}
		return out
	}
	was := map[[2]string]bool{}
	for _, r := range on(before) {
		was[[2]string{r.ID, r.Role}] = true
	}
	var out []config.PolicyRoute
	for _, r := range on(after) {
		if !was[[2]string{r.ID, r.Role}] {
			out = append(out, r)
		}
	}
	return out
}

// printInitModelPolicy says which policy a setup writes, and where a
// carried one came from.
func printInitModelPolicy(w io.Writer, cfg *config.Config, o initOptions) {
	if cfg == nil || cfg.Loop.ModelPolicy == nil {
		return
	}
	p := cfg.Loop.ModelPolicy
	name := "revision " + p.Digest()
	if p.Label != "" {
		name = p.Label + ", " + name
	}
	if o.modelPolicyFrom != "" {
		fmt.Fprintf(w, "Model policy: %s, carried over from loop %s. Replace it with --model-policy FILE, or decline it with --no-model-policy.\n", name, o.modelPolicyFrom)
		return
	}
	fmt.Fprintf(w, "Model policy: %s.\n", name)
}
