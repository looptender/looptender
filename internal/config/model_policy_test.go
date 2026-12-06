package config

import (
	"strings"
	"testing"
)

const policyYAML = `  model_policy:
    label: example-policy-2030-01
    loop:
      - {provider: example-provider, model: example-model-large, effort: [high, xhigh]}
    lanes:
      - {provider: example-provider, model: example-model-large, effort: [medium, high]}
      - {provider: example-provider, model: example-model-small}
`

// A loop without the section has no policy; one with it is read as written.
func TestModelPolicyParse(t *testing.T) {
	cfg, err := Parse([]byte(valid))
	if err != nil || cfg.Loop.ModelPolicy != nil || cfg.ModelPolicyRoutes() != nil {
		t.Fatalf("a policy exists without being configured: %+v %v", cfg.Loop.ModelPolicy, err)
	}
	cfg, err = Parse([]byte(valid + policyYAML))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Loop.ModelPolicy
	if p.Label != "example-policy-2030-01" || len(p.Loop) != 1 || len(p.Lanes) != 2 || p.Lanes[1].Effort != nil {
		t.Fatalf("policy = %+v", p)
	}
	if d := p.Digest(); len(d) != 12 || d != p.Digest() {
		t.Fatalf("digest %q is not a stable short hash", d)
	}
}

// The revision moves with any change of content, the label included.
func TestModelPolicyDigestFollowsContent(t *testing.T) {
	base := ModelPolicy{Label: "a", Loop: []ModelAllow{{Provider: "example-provider", Model: "example-model-large", Effort: []string{"high"}}}}
	changed := []ModelPolicy{
		{Label: "b", Loop: base.Loop},
		{Label: "a", Loop: []ModelAllow{{Provider: "example-provider", Model: "example-model-large", Effort: []string{"medium"}}}},
		{Label: "a", Loop: base.Loop, Lanes: []ModelAllow{{Provider: "example-provider", Model: "example-model-small"}}},
	}
	for i, c := range changed {
		if c.Digest() == base.Digest() {
			t.Errorf("change %d kept the revision", i)
		}
	}
}

func TestModelPolicyRejects(t *testing.T) {
	for name, c := range map[string]struct{ policy, want string }{
		"empty":           {"  model_policy: {label: x}\n", "must list loop or lanes entries"},
		"no model":        {"  model_policy:\n    loop: [{provider: example-provider}]\n", "loop.model_policy.loop[0].model"},
		"bad provider":    {"  model_policy:\n    lanes: [{provider: Example Provider, model: m}]\n", "loop.model_policy.lanes[0].provider"},
		"bad effort":      {"  model_policy:\n    loop: [{provider: p, model: m, effort: [High]}]\n", "loop.model_policy.loop[0].effort[0]"},
		"repeated effort": {"  model_policy:\n    loop: [{provider: p, model: m, effort: [high, high]}]\n", "repeats an effort level"},
		"repeated entry":  {"  model_policy:\n    loop: [{provider: p, model: m}, {provider: p, model: m}]\n", "loop.model_policy.loop[1] repeats"},
		"bad label":       {"  model_policy:\n    label: two words\n    loop: [{provider: p, model: m}]\n", "loop.model_policy.label"},
		"unknown role":    {"  model_policy:\n    reviewers: [{provider: p, model: m}]\n", "reviewers"},
		"unknown field":   {"  model_policy:\n    loop: [{provider: p, model: m, tier: top}]\n", "tier"},
	} {
		_, err := Parse([]byte(valid + c.policy))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

func TestModelPolicyCheck(t *testing.T) {
	cfg, err := Parse([]byte(valid + policyYAML))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Loop.ModelPolicy
	for _, c := range []struct {
		role, provider, model, effort string
		want                          PolicyVerdict
	}{
		{PolicyRoleLoop, "example-provider", "example-model-large", "high", PolicyInside},
		{PolicyRoleLoop, "example-provider", "example-model-large", "medium", PolicyOutside},
		{PolicyRoleLoop, "example-provider", "example-model-small", "high", PolicyOutside},
		{PolicyRoleLoop, "other-provider", "example-model-large", "high", PolicyOutside},
		{PolicyRoleLoop, "example-provider", "example-model-large", "", PolicyNotStated},
		{PolicyRoleLoop, "example-provider", "", "high", PolicyNotStated},
		{PolicyRoleLanes, "example-provider", "example-model-small", "", PolicyInside}, // no effort listed: every effort
		{PolicyRoleLanes, "example-provider", "example-model-small", "xhigh", PolicyInside},
		{PolicyRoleLanes, "example-provider", "example-model-large", "xhigh", PolicyOutside},
	} {
		if got := p.Check(c.role, c.provider, c.model, c.effort); got != c.want {
			t.Errorf("%s %s/%s/%s = %s, want %s", c.role, c.provider, c.model, c.effort, got, c.want)
		}
	}
	lanesOnly := ModelPolicy{Lanes: p.Lanes}
	if got := lanesOnly.Check(PolicyRoleLoop, "any", "any-model", "high"); got != PolicyUnconstrained {
		t.Errorf("an omitted role = %s, want unconstrained", got)
	}
}

// Every configured route is checked: the first route, each fallback whether
// switched on or not, and the successor lanes a new-conversation route
// starts, by the lanes role.
func TestModelPolicyRoutes(t *testing.T) {
	src := strings.Replace(valid, "    thread: thr_example123\n", "    thread: thr_example123\n    model: example-model-large\n    reasoning: high\n", 1)
	cfg, err := Parse([]byte(src + "  provider: example-provider\n" + policyYAML))
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	cfg.FallbackSet = &Fallbacks{Candidates: []Candidate{
		{ID: "same-small", Agent: Agent{Provider: "example-provider", BB: &BB{Thread: "thr_example123", Model: "example-model-small", Reasoning: "low"}}},
		{ID: "off-route", Disabled: true, Agent: Agent{Provider: "example-provider", Claude: &Claude{Model: "example-model-large", Effort: "xhigh"}}},
		{ID: "takeover", Agent: Agent{Provider: "example-provider", BB: &BB{NewThread: true, MoveChildren: &yes, Model: "example-model-large", Reasoning: "high", ChildModel: "example-model-large", ChildReasoning: "xhigh"}}},
		{ID: "inherit", Agent: Agent{Provider: "example-provider", BB: &BB{Thread: "thr_example123"}}},
	}}
	got := map[string]PolicyVerdict{}
	for _, r := range cfg.ModelPolicyRoutes() {
		got[r.ID+"/"+r.Role] = r.Verdict
		if r.ID == "off-route" && !r.Disabled {
			t.Error("a switched-off route must be marked")
		}
	}
	want := map[string]PolicyVerdict{
		"primary/loop":    PolicyInside,
		"same-small/loop": PolicyOutside,
		"off-route/loop":  PolicyInside,
		"takeover/loop":   PolicyInside,
		"takeover/lanes":  PolicyOutside, // the successor model, not the route's
		"inherit/loop":    PolicyNotStated,
	}
	if len(got) != len(want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
}

// Two sections that allow the same things have the same revision: entry
// order, effort order and an empty effort list do not count.
func TestModelPolicyDigestIsNormalized(t *testing.T) {
	a := ModelPolicy{Label: "a",
		Loop:  []ModelAllow{{Provider: "p", Model: "m-large", Effort: []string{"high", "xhigh"}}, {Provider: "p", Model: "m-small", Effort: []string{}}},
		Lanes: []ModelAllow{{Provider: "q", Model: "m"}, {Provider: "p", Model: "m"}},
	}
	b := ModelPolicy{Label: "a",
		Loop:  []ModelAllow{{Provider: "p", Model: "m-small"}, {Provider: "p", Model: "m-large", Effort: []string{"xhigh", "high"}}},
		Lanes: []ModelAllow{{Provider: "p", Model: "m"}, {Provider: "q", Model: "m"}},
	}
	if a.Digest() != b.Digest() {
		t.Fatalf("equivalent sections differ: %s %s", a.Digest(), b.Digest())
	}
	if a.Loop[0].Effort[0] != "high" || b.Loop[1].Effort[0] != "xhigh" || b.Loop[0].Model != "m-small" {
		t.Fatal("Digest changed the section it was given")
	}
	moved := ModelPolicy{Label: "a", Loop: a.Lanes, Lanes: a.Loop} // the same entries under the other role
	if moved.Digest() == a.Digest() {
		t.Fatal("moving entries between roles kept the revision")
	}
}
