package config

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestBudgetLimitsParseAndValidate(t *testing.T) {
	cfg, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Limits.MaxTokens != 0 || cfg.Loop.Limits.MaxCostEstimate != 0 {
		t.Fatalf("defaults = (%d, %v), want (0, 0)", cfg.Loop.Limits.MaxTokens, cfg.Loop.Limits.MaxCostEstimate)
	}

	cfg, err = Parse([]byte(valid + "  limits:\n    max_tokens: 250000\n    max_cost_estimate: 12.5\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Limits.MaxTokens != 250000 {
		t.Fatalf("max_tokens = %d, want 250000", cfg.Loop.Limits.MaxTokens)
	}
	if cfg.Loop.Limits.MaxCostEstimate != 12.5 {
		t.Fatalf("max_cost_estimate = %v, want 12.5", cfg.Loop.Limits.MaxCostEstimate)
	}
	if got := cfg.Loop.Limits.Configured(); !reflect.DeepEqual(got, []string{"max_tokens", "max_cost_estimate"}) {
		t.Fatalf("Configured() = %v, want [max_tokens max_cost_estimate]", got)
	}

	cfg, err = Parse([]byte(valid + "  limits:\n    max_tokens: 0\n    max_cost_estimate: 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Loop.Limits.Configured(); len(got) != 0 {
		t.Fatalf("zero limits Configured() = %v, want empty", got)
	}

	cfg, err = Parse([]byte(valid + "  limits:\n    max_cost_estimate: 1000000\n"))
	if err != nil {
		t.Fatalf("ceiling cost rejected: %v", err)
	}
	if cfg.Loop.Limits.MaxCostEstimate != MaxCostEstimateCeiling {
		t.Fatalf("max_cost_estimate = %v, want %v", cfg.Loop.Limits.MaxCostEstimate, MaxCostEstimateCeiling)
	}
}

func TestBudgetLimitsRejectInvalidValues(t *testing.T) {
	cases := map[string]struct {
		yaml    string
		wantErr string
	}{
		"negative max_tokens": {
			yaml:    valid + "  limits:\n    max_tokens: -1\n",
			wantErr: "loop.limits.max_tokens must be nonnegative",
		},
		"negative max_cost_estimate": {
			yaml:    valid + "  limits:\n    max_cost_estimate: -0.01\n",
			wantErr: "loop.limits.max_cost_estimate",
		},
		"above ceiling max_cost_estimate": {
			yaml:    valid + "  limits:\n    max_cost_estimate: 1000000.01\n",
			wantErr: "loop.limits.max_cost_estimate",
		},
		"nan max_cost_estimate": {
			yaml:    valid + "  limits:\n    max_cost_estimate: .nan\n",
			wantErr: "loop.limits.max_cost_estimate",
		},
		"inf max_cost_estimate": {
			yaml:    valid + "  limits:\n    max_cost_estimate: .inf\n",
			wantErr: "loop.limits.max_cost_estimate",
		},
		"neg inf max_cost_estimate": {
			yaml:    valid + "  limits:\n    max_cost_estimate: -.inf\n",
			wantErr: "loop.limits.max_cost_estimate",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	for name, bad := range map[string]float64{
		"NaN":  math.NaN(),
		"+Inf": math.Inf(1),
		"-Inf": math.Inf(-1),
		"neg":  -1,
		"high": MaxCostEstimateCeiling + 1,
	} {
		t.Run("validate_"+name, func(t *testing.T) {
			cfg, err := Parse([]byte(valid))
			if err != nil {
				t.Fatal(err)
			}
			cfg.Loop.Limits.MaxCostEstimate = bad
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "loop.limits.max_cost_estimate") {
				t.Fatalf("Validate(%v) = %v, want max_cost_estimate error", bad, err)
			}
		})
	}
}
