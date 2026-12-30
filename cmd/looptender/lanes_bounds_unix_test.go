//go:build unix

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/nativelane"
)

func (x *codexRequestFixture) spawnDocs(session string) (int, string, string) {
	x.t.Setenv("LOOPTENDER_SUPERVISED_LOOP", session)
	defer os.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	return x.cli("lanes", "spawn", "-c", x.cfg, "--id", "docs", "--route", "primary", "--repo", x.repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", x.brief)
}

func TestLanesSpawnKeepsToTheModelPolicyAndTheEffortCeiling(t *testing.T) {
	const effort = "  codex: {extra_args: [-c, 'model_reasoning_effort=\"high\"'], "
	const allowOther = "  model_policy: {label: example-policy, lanes: [{provider: codex, model: example-model-other}]}\n"
	const allowThis = "  model_policy: {label: example-policy, lanes: [{provider: codex, model: example-model, effort: [high]}]}\n"
	for _, tc := range []struct {
		name, policy, ceiling, rule string
	}{
		{"a model the policy does not list", allowOther, "", "loop.model_policy.lanes does not allow"},
		{"an effort above the ceiling", "", `{"version":1,"effort":"medium"}`, "above the ceiling medium"},
		{"a ceiling that cannot be read", "", "{", "cannot be read"},
		{"inside both", allowThis, `{"version":1,"effort":"high"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newCodexRequestFixture(t)
			ceiling := useCeiling(t)
			plain, err := os.ReadFile(x.cfg)
			if err != nil {
				t.Fatal(err)
			}
			unbounded := strings.Replace(string(plain), "  codex: {", effort, 1)
			write(t, x.cfg, unbounded, 0o600)
			x.request("docs")

			write(t, x.cfg, unbounded+tc.policy, 0o600)
			if tc.ceiling != "" {
				write(t, ceiling, tc.ceiling, 0o600)
			}
			x.cli("tick", "-c", x.cfg)
			if tc.rule == "" {
				if !x.laneStarted("docs") {
					t.Fatal("the supervisor did not start an allowed lane")
				}
				waitUntil(t, "the lane's turn to end", func() bool {
					st, err := runner.Dir(nativelane.TurnDir(x.stateDir, "docs")).Status()
					return err == nil && st.Phase == runner.Finished
				})
				return
			}
			refusals := nativelane.Refusals(x.stateDir)
			if x.laneStarted("docs") || checkedPendingCount(t, x.stateDir) != 0 || len(refusals) != 1 || !strings.Contains(refusals[0].Reason, tc.rule) {
				t.Fatalf("the supervisor's start: started %t, refusals %+v", x.laneStarted("docs"), refusals)
			}
			for _, session := range []string{"", x.stateDir} {
				code, out, errs := x.spawnDocs(session)
				if code != exitFailed || !strings.Contains(errs, tc.rule) || x.laneStarted("docs") || checkedPendingCount(t, x.stateDir) != 0 {
					t.Errorf("lanes spawn, own session %t: %d %s %s", session != "", code, out, errs)
				}
			}
		})
	}
}
