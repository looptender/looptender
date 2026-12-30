package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaneBoundsCheck(t *testing.T) {
	policy := &ModelPolicy{Label: "example-policy", Lanes: []ModelAllow{
		{Provider: "example-provider", Model: "example-model-large", Effort: []string{"medium", "high"}},
		{Provider: "example-provider", Model: "example-model-small"},
	}}
	loopOnly := &ModelPolicy{Loop: []ModelAllow{{Provider: "example-provider", Model: "example-model-large"}}}
	const policyRule, ceilingRule = "loop.model_policy.lanes does not allow", "owner effort ceiling (effort-ceiling.json)"
	for _, tc := range []struct {
		name                    string
		bounds                  LaneBounds
		provider, model, effort string
		want                    []string
	}{
		{"no bounds", LaneBounds{}, "example-provider", "example-model-other", "max", nil},
		{"a policy for the loop alone", LaneBounds{Policy: loopOnly}, "example-provider", "example-model-other", "max", nil},
		{"model and effort listed", LaneBounds{Policy: policy}, "example-provider", "example-model-large", "high", nil},
		{"model listed with any effort", LaneBounds{Policy: policy}, "example-provider", "example-model-small", "max", nil},
		{"model not listed", LaneBounds{Policy: policy}, "example-provider", "example-model-other", "high", []string{policyRule, "example-policy, revision ", "route docs", "example-model-other", "it allows example-provider model example-model-large (effort medium or high)"}},
		{"provider not listed", LaneBounds{Policy: policy}, "other-provider", "example-model-large", "high", []string{policyRule, "other-provider"}},
		{"effort not listed", LaneBounds{Policy: policy}, "example-provider", "example-model-large", "xhigh", []string{policyRule, "effort xhigh"}},
		{"model not stated", LaneBounds{Policy: policy}, "example-provider", "", "high", nil},
		{"effort not stated", LaneBounds{Policy: policy}, "example-provider", "example-model-large", "", nil},
		{"at the ceiling", LaneBounds{Ceiling: "medium"}, "example-provider", "example-model-large", "medium", nil},
		{"above the ceiling", LaneBounds{Ceiling: "medium"}, "example-provider", "example-model-large", "high", []string{ceilingRule, "effort high, above the ceiling medium"}},
		{"off the scale", LaneBounds{Ceiling: "max"}, "example-provider", "example-model-large", "ultra", []string{ceilingRule, "not on the scale"}},
		{"effort not stated under a ceiling", LaneBounds{Ceiling: "low"}, "example-provider", "example-model-large", "", nil},
		{"unreadable ceiling", LaneBounds{CeilingUnreadable: true}, "example-provider", "example-model-large", "low", []string{ceilingRule, "cannot be read"}},
		{"inside the policy, above the ceiling", LaneBounds{Policy: policy, Ceiling: "medium"}, "example-provider", "example-model-large", "high", []string{ceilingRule}},
		{"outside both names the policy", LaneBounds{Policy: policy, Ceiling: "medium"}, "example-provider", "example-model-large", "max", []string{policyRule}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.bounds.Check("docs", tc.provider, tc.model, tc.effort)
			if (err != nil) != (tc.want != nil) || (err != nil && !errors.Is(err, ErrLaneOutsideBounds)) {
				t.Fatalf("got %v, want refusal %t", err, tc.want != nil)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q lacks %q", err, want)
				}
			}
		})
	}
}

func TestReadLaneBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), EffortCeilingFileName)
	old := EffortCeilingPath
	EffortCeilingPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { EffortCeilingPath = old })
	policy := &ModelPolicy{}
	for _, tc := range []struct {
		name, file string
		want       LaneBounds
	}{
		{"no file", "", LaneBounds{Policy: policy}},
		{"a ceiling", `{"version":1,"effort":"medium"}`, LaneBounds{Policy: policy, Ceiling: "medium"}},
		{"a damaged file", "{", LaneBounds{Policy: policy, CeilingUnreadable: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.file != "" {
				if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := ReadLaneBounds(policy); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
