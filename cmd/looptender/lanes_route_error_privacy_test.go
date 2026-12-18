package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestCodexLaneRouteReviewPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		refusal string
	}{
		{"eligible", []string{"-c", "model_reasoning_effort=medium", "--model=example-private"}, ""},
		{"profile", []string{"-pexample-private"}, "carry -p"},
		{"workdir", []string{"-C/example-private/repo"}, "carry -C"},
		{"output", []string{"-o/example-private/file=1"}, "carry -o"},
		{"sandbox", []string{"-sexample-private"}, "carry -s"},
		{"approval", []string{"-aexample-private"}, "carry -a"},
		{"long profile", []string{"--profile=example-private"}, "carry --profile"},
		{"permissions", []string{"--config", `permissions.example-private.extends=":workspace"`}, `set "permissions"`},
		{"quoted project", []string{`--config=projects."/example-private/repo".trust_level="trusted"`}, `set "projects"`},
		{"profile key", []string{"-cprofiles.example-private.model=example"}, `set "profiles"`},
		{"setting suffix", []string{"-c", "sandbox_example-private=true"}, `set "sandbox"`},
		{"setting value", []string{"-c", "default_permissions=example-private"}, `set "default_permissions"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Loop.Agent = config.Agent{Adapter: "codex", Codex: &config.Codex{
				Sandbox: "workspace-write", ExtraArgs: slices.Clone(tc.args),
			}}
			routes := lanesReviewRoutes(cfg, "codex")
			if len(routes) != 1 || (routes[0].err != nil) != (tc.refusal != "") {
				t.Fatalf("unexpected route eligibility: %+v", routes)
			}
			var out bytes.Buffer
			lanesWriteReview(&out, cfg, "codex", false, routes, 1, 2, nativelane.GitOptions{})
			want := "primary (codex)\n"
			if tc.refusal != "" {
				want = "primary (codex) refused: a Codex lane route cannot " + tc.refusal + " in extra_args"
			}
			if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "example-private") {
				t.Errorf("want %q without private details, got:\n%s", want, out.String())
			}
			if !slices.Equal(cfg.Loop.Codex.ExtraArgs, tc.args) {
				t.Error("review changed the configured arguments")
			}
		})
	}
}
