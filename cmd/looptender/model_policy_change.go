package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/snapshot"
	"gopkg.in/yaml.v3"
)

func modelPolicyRefusal(p *config.ModelPolicy, outside []config.PolicyRoute) error {
	return modelPolicyRefusalOf("The loop's", p, outside)
}

func modelPolicyRefusalOf(whose string, p *config.ModelPolicy, outside []config.PolicyRoute) error {
	if p == nil || len(outside) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s model policy (%s) does not allow this change:", whose, p.Name())
	for _, r := range outside {
		fmt.Fprintf(&b, "\n  - %s would run %s, which loop.model_policy.%s does not allow; it allows %s.",
			policyRouteName(policyRouteView{ID: r.ID, Role: r.Role, Disabled: r.Disabled}), config.PolicyRunLabel(r.Provider, r.Model, r.Effort), r.Role, config.PolicyAllowedLabel(p.Entries(r.Role)))
	}
	b.WriteString("\n  Choose a model and effort the policy lists, or edit loop.model_policy first if this one is intended. Nothing was changed.")
	return errors.New(b.String())
}

func readModelPolicyFile(path string) (*config.ModelPolicy, error) {
	b, err := snapshot.ReadRegular(path, 64<<10)
	if errors.Is(err, snapshot.ErrTooLarge) {
		return nil, errors.New("--model-policy: the file is larger than 64 KiB")
	}
	if err != nil {
		return nil, fmt.Errorf("--model-policy: the file cannot be read: %w", err)
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	var p config.ModelPolicy
	if err := d.Decode(&p); err != nil {
		return nil, fmt.Errorf("--model-policy: the file must hold label, loop and lanes as in loop.model_policy: %w", err)
	}
	return &p, nil
}

func modelPolicyRefusalFor(p *config.ModelPolicy, id, role, provider, model, effort string) error {
	if p == nil {
		return nil
	}
	r := config.PolicyRoute{ID: id, Role: role, Provider: provider, Model: model, Effort: effort, Verdict: p.Check(role, provider, model, effort)}
	return modelPolicyRefusal(p, config.Outside([]config.PolicyRoute{r}))
}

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
