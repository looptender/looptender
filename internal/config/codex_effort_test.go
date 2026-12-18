package config

import (
	"slices"
	"testing"
)

func TestCodexDeclaredEffort(t *testing.T) {
	const high = `model_reasoning_effort="high"`
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"init", []string{"-c", high}, "high"},
		{"bare", []string{"-c", "model_reasoning_effort=medium"}, "medium"},
		{"long", []string{"--config", "model_reasoning_effort='low'"}, "low"},
		{"joined long", []string{"--config=model_reasoning_effort=xhigh"}, "xhigh"},
		{"joined short", []string{"-cmodel_reasoning_effort=minimal"}, "minimal"},
		{"max", []string{"-c", "model_reasoning_effort=max"}, "max"},
		{"ultra", []string{"--config", `model_reasoning_effort="ultra"`}, "ultra"},
		{"persistent", []string{"--config=model_reasoning_effort='persistent'"}, "persistent"},
		{"spaces", []string{"-c", "model_reasoning_effort = 'high'"}, "high"},
		{"other settings", []string{"-c", `example.note="model_reasoning_effort=low"`, "-c", high, "--config=example.enabled=true"}, "high"},
		{"default", nil, ""},
		{"positional", []string{high}, ""},
		{"wrong key", []string{"-c", "example.model_reasoning_effort=high"}, ""},
		{"other setting", []string{"--config=example=" + high}, ""},
		{"other option", []string{"--model", high}, ""},
		{"possible option value", []string{"--output-last-message", "-c" + high}, ""},
		{"after separator", []string{"--", "-c", high}, ""},
		{"nested flag", []string{"-c", "--config=" + high}, ""},
		{"missing argument", []string{"-c", high, "--config"}, ""},
		{"missing assignment", []string{"-c", "model_reasoning_effort", "-c", high}, ""},
		{"missing value", []string{"-c", high, "-c", "model_reasoning_effort="}, ""},
		{"invalid before valid", []string{"--config=model_reasoning_effort=true", "-c", high}, ""},
		{"leading equals", []string{"-c=" + high}, ""},
		{"quoted whitespace", []string{"-c", `model_reasoning_effort=" high "`}, ""},
		{"wrong case", []string{"-c", "model_reasoning_effort=HIGH"}, ""},
		{"unsupported", []string{"-c", "model_reasoning_effort=example-private"}, ""},
		{"unknown suffix", []string{"-c", "model_reasoning_effort=persistent-example"}, ""},
		{"off-scale conflict", []string{"-c", high, "--config=model_reasoning_effort=ultra"}, ""},
		{"profile-dependent max", []string{"--profile=example", "-c", "model_reasoning_effort=max"}, ""},
		{"mismatched quotes", []string{"-c", `model_reasoning_effort="high'`}, ""},
		{"suffix", []string{"-c", high + " extra"}, ""},
		{"embedded newline", []string{"-c", high + "\nprofile=example"}, ""},
		{"nested override", []string{"-c", high, "-cmodel_reasoning_effort.other=low"}, ""},
		{"quoted key", []string{"-c", high, "-c", `"model_reasoning_effort"="low"`}, ""},
		{"conflict", []string{"-c", high, "--config=model_reasoning_effort=low"}, ""},
		{"repeat", []string{"-c" + high, "--config", high}, ""},
		{"profile flag", []string{"--profile", "example", "-c", high}, ""},
		{"joined profile", []string{"-c", high, "-pexample"}, ""},
		{"long profile", []string{"-c", high, "--profile=example"}, ""},
		{"profile selection", []string{"-c", high, "--config=profile=example"}, ""},
		{"profile setting", []string{"-cprofiles.example.model_reasoning_effort=low", "-c", high}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.args)
			a := Agent{Adapter: "codex", Codex: &Codex{ExtraArgs: tc.args, Env: map[string]string{"EXAMPLE": high}}}
			if got := a.Effort(); got != tc.want {
				t.Errorf("effort %q, want %q", got, tc.want)
			}
			if !slices.Equal(before, a.Codex.ExtraArgs) {
				t.Error("reading effort changed extra_args")
			}
		})
	}
}
