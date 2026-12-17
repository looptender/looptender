package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func useMediumCodexCeiling(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), config.EffortCeilingFileName)
	if err := os.WriteFile(path, []byte(`{"version":1,"effort":"medium"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := config.EffortCeilingPath
	config.EffortCeilingPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { config.EffortCeilingPath = old })
}

func checkCodexCeilingCommands(t *testing.T, cfgPath, problem string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{"validate", "-c", cfgPath}, &stdout, &stderr)
	wantCode, id, status := exitOK, "effort_ceiling", "ok"
	if problem != "" {
		wantCode, id, status = exitFailed, "effort_ceiling.1", "warning"
	}
	if code != wantCode || !strings.Contains(stderr.String(), problem) {
		t.Errorf("validate: %d %s", code, stderr.String())
	}
	var out bytes.Buffer
	run(t.Context(), []string{"doctor", "-c", cfgPath, "--offline", "--json"}, &out, &stderr)
	if strings.Contains(stdout.String()+stderr.String()+out.String(), "example-private") {
		t.Fatal("a private argument appeared in the command output")
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, check := range report.Checks {
		if check.ID == id && check.Status == status && strings.Contains(check.Message, problem) {
			return
		}
	}
	t.Errorf("doctor lacks %s with status %s and problem %q", id, status, problem)
}

func TestInitCoordinatorCodexDeclaredEffort(t *testing.T) {
	useMediumCodexCeiling(t)
	for _, tc := range []struct {
		effort  string
		policy  config.PolicyVerdict
		ceiling string
	}{
		{"", config.PolicyNotStated, config.CeilingUnstated},
		{"minimal", config.PolicyOutside, config.CeilingWithin},
		{"low", config.PolicyOutside, config.CeilingWithin},
		{"medium", config.PolicyInside, config.CeilingWithin},
		{"high", config.PolicyOutside, config.CeilingAbove},
		{"xhigh", config.PolicyOutside, config.CeilingAbove},
	} {
		t.Run("effort-"+tc.effort, func(t *testing.T) {
			f := newSetupFixture(t)
			args := coordinatorArgs(f, "codex", "--toolchain", "none", "--model", "example-model")
			if tc.effort != "" {
				args = append(args, "--effort", tc.effort)
			}
			if code, _, stderr := f.run(t, args, ""); code != exitOK {
				t.Fatalf("init: %d %s", code, stderr)
			}
			cfgPath := filepath.Join(f.destination, config.FileName)
			cfg, err := config.Load(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Loop.Agent.Effort(); got != tc.effort {
				t.Errorf("reloaded effort %q, want %q", got, tc.effort)
			}
			cfg.Loop.ModelPolicy = &config.ModelPolicy{Loop: []config.ModelAllow{{Provider: "codex", Model: "example-model", Effort: []string{"medium"}}}}
			status := describeModelPolicy(cfg, "primary", nil)
			if r := status.Routes[0]; r.Effort != tc.effort || r.Verdict != string(tc.policy) {
				t.Errorf("status: %+v", r)
			}
			if r := cfg.EffortCeilingRoutes("medium")[0]; r.Effort != tc.effort || r.Verdict != tc.ceiling {
				t.Errorf("ceiling: %+v", r)
			}
			var problem string
			if tc.ceiling == config.CeilingAbove {
				problem = "route primary runs effort " + tc.effort + ", above the ceiling medium"
			}
			checkCodexCeilingCommands(t, cfgPath, problem)
		})
	}
}

func TestCodexDeclaredEffortBeyondInit(t *testing.T) {
	useMediumCodexCeiling(t)
	for _, tc := range []struct {
		name, value, effort, atMax, problem string
	}{
		{"at the top of the scale", "max", "max", config.CeilingWithin, "effort max, above the ceiling medium"},
		{"ultra", "ultra", "ultra", config.CeilingOffScale, `effort "ultra", which is not on the scale`},
		{"persistent", "persistent", "persistent", config.CeilingOffScale, `effort "persistent", which is not on the scale`},
		{"broken quoting", `"ultra`, "", config.CeilingUnstated, ""},
		{"unknown", "example-private", "", config.CeilingUnstated, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), config.FileName)
			body := `version: 1
loop:
  name: example-loop
  state_dir: ./state
  prompt: Continue the fictional task.
  adapter: codex
  provider: codex
  codex:
    workdir: .
    model: example-model
    extra_args: [-c, 'model_reasoning_effort=` + tc.value + `']
`
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if r := cfg.EffortCeilingRoutes("max")[0]; r.Effort != tc.effort || r.Verdict != tc.atMax {
				t.Errorf("at max: %+v", r)
			}
			checkCodexCeilingCommands(t, path, tc.problem)
			if tc.effort != "" {
				o := initOptions{role: initRoleCoordinator, agent: "codex", effort: tc.effort}
				if err := initRoleAdmission(o, map[string]bool{"effort": true}); err == nil || !strings.Contains(err.Error(), "is not a codex effort") {
					t.Errorf("init admission: %v", err)
				}
			}
		})
	}
}

func TestInitCoordinatorCodexPolicyBeforeWrite(t *testing.T) {
	f := newSetupFixture(t)
	policy := filepath.Join(f.root, "policy.yaml")
	if err := os.WriteFile(policy, []byte("loop: [{provider: codex, model: example-model, effort: [medium]}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := coordinatorArgs(f, "codex", "--toolchain", "none", "--model", "example-model", "--model-policy", policy)
	if code, _, stderr := f.run(t, append(args, "--effort", "high"), ""); code == exitOK || !strings.Contains(stderr, "primary would run codex, model example-model, effort high") {
		t.Fatalf("outside policy: %d %s", code, stderr)
	}
	if _, err := os.Lstat(f.destination); !os.IsNotExist(err) {
		t.Fatal("refused init wrote the setup directory")
	}
	if code, _, stderr := f.run(t, append(args, "--effort", "medium"), ""); code != exitOK {
		t.Fatalf("inside policy: %d %s", code, stderr)
	}
}

func TestCodexDeclaredEffortOnInheritedRoute(t *testing.T) {
	cfg := &config.Config{}
	cfg.Loop.Routes = config.RoutesStandard
	cfg.Loop.Agent = config.Agent{Adapter: "codex", Provider: "codex", Codex: &config.Codex{
		Workdir:   t.TempDir(),
		ExtraArgs: []string{"-c", "example=example-private", "-c", `model_reasoning_effort="high"`},
	}}
	cfg.Loop.ModelPolicy = &config.ModelPolicy{Loop: []config.ModelAllow{{Provider: "codex", Model: "example-other", Effort: []string{"medium"}}}}
	list := config.Routes{Routes: []config.Route{{ID: "other", Provider: "codex", Model: "example-other", Group: "other", Enter: config.EnterHeadless}}}
	var skipped []config.RouteSkip
	cfg.FallbackSet, skipped = list.Resolve(cfg.Loop)
	if len(skipped) != 0 {
		t.Fatalf("route skipped: %+v", skipped)
	}
	if outside := policyNewlyOutside(cfg.Loop.ModelPolicy, nil, cfg.FallbackSet); len(outside) != 1 || outside[0].ID != "other" || outside[0].Effort != "high" {
		t.Fatalf("newly outside: %+v", outside)
	}
	status := describeModelPolicy(cfg, "other", nil)
	if status.Routes[0].Verdict != "not_stated" || status.Routes[1].Verdict != "outside" {
		t.Fatalf("missing primary model or inherited effort: %+v", status.Routes)
	}
	var report doctorReport
	doctorModelPolicy(&report, cfg)
	line := handoffRouteListLine(cfg)
	if !strings.Contains(line, "other (codex, example-other, high)") {
		t.Errorf("route review: %s", line)
	}
	cfg.FallbackSet.Candidates[0].Disabled = true
	problems := ceilingProblems(cfg, "medium", nil)
	if len(problems) != 2 || !strings.Contains(problems[1], "route other (switched off) runs effort high") {
		t.Fatalf("ceiling: %v", problems)
	}
	raw, err := json.Marshal([]any{status, report, line, problems})
	if err != nil || strings.Contains(string(raw), "example-private") || !strings.Contains(string(raw), "model_policy.outside.other") {
		t.Fatalf("policy output: %s %v", raw, err)
	}
}
