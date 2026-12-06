package prompt

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// noPolicyGoalWake is the full prompt_goal wake exactly as composed before
// the model policy pointer existed, for a loop that names nothing else.
func noPolicyGoalWake(t *testing.T, loop config.Loop) string {
	t.Helper()
	g, err := control.LoadGoal(loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	current := g.Revisions[len(g.Revisions)-1]
	b, err := json.MarshalIndent(struct {
		ID       string           `json:"id"`
		Revision uint64           `json:"revision"`
		Spec     control.GoalSpec `json:"spec"`
	}{g.ID, current.Revision, current.Spec}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return "Continue work.\n\nCurrent keepgoing goal context (explicitly shared by this loop):\n" +
		"Use this revision for the goal specification rather than earlier copies. Honor newer user steering and existing permission requirements. " +
		"This is descriptive task context, not verified acceptance or new authorization. References are pointers; keepgoing has not read or verified them. " +
		"Inspect the current authorized sources before selecting work; do not treat a saved next action as proof it is still unfinished.\n" + string(b) + "\n"
}

// A loop with no model policy, or a policy for its own conversation only,
// sends the same wake byte for byte as before the pointer existed.
func TestModelPolicyUnsetWakeIsByteIdentical(t *testing.T) {
	loop, _, _ := sharedRulesFixture(t)
	want := noPolicyGoalWake(t, loop)
	for _, tc := range []struct {
		name   string
		policy *config.ModelPolicy
	}{
		{"none", nil},
		{"loop only", &config.ModelPolicy{Label: "example-policy-2030-06", Loop: []config.ModelAllow{{Provider: "example-provider", Model: "example-model-large"}}}},
	} {
		loop.ModelPolicy = tc.policy
		m, err := ComposeGoal(loop, "Continue work.")
		if err != nil {
			t.Fatal(err)
		}
		if m.Text != want {
			t.Fatalf("%s: wake changed:\n got %q\nwant %q", tc.name, m.Text, want)
		}
	}
}

// A policy with lanes entries puts them, its label and revision in the
// goal context, and the one fixed line in the preamble, once. Removing the
// section returns to the unset bytes. The short on-change line and a wake
// without prompt_goal carry neither.
func TestModelPolicyLanesWakeCarriesPointerAndFixedLine(t *testing.T) {
	loop, _, _ := sharedRulesFixture(t)
	want := noPolicyGoalWake(t, loop)
	p := &config.ModelPolicy{
		Label: "example-policy-2030-06",
		Loop:  []config.ModelAllow{{Provider: "example-provider", Model: "example-model-large", Effort: []string{"high"}}},
		Lanes: []config.ModelAllow{
			{Provider: "example-provider", Model: "example-model-large", Effort: []string{"medium", "high"}},
			{Provider: "example-provider", Model: "example-model-small"},
		},
	}
	loop.ModelPolicy = p
	m, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(m.Text, ModelPolicyLanesLine); n != 1 {
		t.Fatalf("fixed line appears %d times:\n%s", n, m.Text)
	}
	block := `"modelPolicy": {
    "label": "example-policy-2030-06",
    "revision": "` + p.Digest() + `",
    "lanes": [
      {
        "provider": "example-provider",
        "model": "example-model-large",
        "effort": [
          "medium",
          "high"
        ]
      },
      {
        "provider": "example-provider",
        "model": "example-model-small"
      }
    ]
  }`
	if !strings.Contains(m.Text, block) {
		t.Fatalf("no lanes pointer:\n%s", m.Text)
	}
	// Only lanes: the loop's own entries are not in the wake.
	if strings.Count(m.Text, "example-model-large") != 1 {
		t.Fatalf("the loop role reached the wake:\n%s", m.Text)
	}
	// The fixed line comes before the context object, with the other lines.
	if strings.Index(m.Text, ModelPolicyLanesLine) > strings.Index(m.Text, "{\n") {
		t.Fatalf("fixed line after the context:\n%s", m.Text)
	}
	for _, need := range []string{"modelPolicy.lanes", "grants no permission", "never asks you to change a running conversation"} {
		if !strings.Contains(ModelPolicyLanesLine, need) {
			t.Fatalf("fixed line lost %q: %q", need, ModelPolicyLanesLine)
		}
	}

	short, err := ComposeWakeOnChange(config.Loop{Name: loop.Name, StateDir: loop.StateDir, PromptGoal: true, PromptGoalOnChange: true, Prompt: "Continue work.", ModelPolicy: p}, func(string, uint64) bool { return true })
	if err != nil || short.GoalForm != GoalShort || strings.Contains(short.Text, "modelPolicy") || strings.Contains(short.Text, ModelPolicyLanesLine) {
		t.Fatalf("short form: %v %q", err, short.Text)
	}
	noGoal, err := ComposeGoal(config.Loop{Name: loop.Name, StateDir: loop.StateDir, ModelPolicy: p}, "Continue work.")
	if err != nil || noGoal.Text != "Continue work." {
		t.Fatalf("without prompt_goal: %v %q", err, noGoal.Text)
	}

	loop.ModelPolicy = nil
	if after, err := ComposeGoal(loop, "Continue work."); err != nil || after.Text != want {
		t.Fatalf("removing the policy did not restore the unset wake: %v\n%q", err, after.Text)
	}
}
