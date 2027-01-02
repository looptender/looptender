package ask

import (
	"encoding/json"
	"testing"
)

func TestARequestTurnsOneNamedStepOfALoopsOwnListOffOrOn(t *testing.T) {
	const own, other = "l000000000001", "l000000000002"
	steps := []CatalogStep{
		{Rank: 2, Model: "gpt-5-codex", Label: "Codex gpt-5-codex", Names: []string{"gpt-5-codex", "Codex gpt-5-codex"}},
		{Rank: 3, Model: "claude-sonnet-4-5", Label: "Claude Code claude-sonnet-4-5 (medium)", Names: []string{"claude-sonnet-4-5", "Claude Code claude-sonnet-4-5"}, Disabled: true},
		{Rank: 4, Model: "claude-opus-4-5", Label: "Claude Code claude-opus-4-5 (high)", Names: []string{"claude-opus-4-5", "Claude Code claude-opus-4-5"}},
		{Rank: 5, Model: "claude-opus-4-5", Label: "Claude Code claude-opus-4-5 (low)", Names: []string{"claude-opus-4-5", "Claude Code claude-opus-4-5"}},
	}
	base := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).WithRecords(Records{Steps: map[string][]CatalogStep{own: steps}})
	request := func(action, key, name, rest string) string {
		return `{"kind":"loop","action":"` + action + `","key":"` + key + `","name":"` + name + `"` + rest + `}`
	}
	accepted := []struct {
		name, said, raw, title, action string
		rank                           int
		model                          string
	}{
		{"off, by the model's name", "turn off the gpt-5-codex step of example-api", request("step_off", own, "gpt-5-codex", ""), "Turn off the step Codex gpt-5-codex for example-api", "off", 2, "gpt-5-codex"},
		{"off, by a part no other step has", "example-api: switch the codex fallback off", request("step_off", own, "codex", ""), "Turn off the step Codex gpt-5-codex for example-api", "off", 2, "gpt-5-codex"},
		{"on, for a step that is off", "turn the sonnet step of example-api back on", request("step_on", own, "sonnet", ""), "Turn on the step Claude Code claude-sonnet-4-5 (medium) for example-api", "on", 3, "claude-sonnet-4-5"},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			p := ValidateProposal(json.RawMessage(tc.raw), base.Saying(tc.said))
			if p == nil {
				t.Fatal("dropped")
			}
			prepare, _ := json.Marshal(p.PrepareBody)
			confirm, _ := json.Marshal(p.ConfirmBody)
			wantPrepare, _ := json.Marshal(map[string]any{"action": tc.action, "loop": own, "rank": tc.rank, "model": tc.model})
			wantConfirm, _ := json.Marshal(map[string]any{"action": tc.action, "loop": own})
			if p.Kind != "loop" || p.Key != own || p.Title != tc.title || p.ID != "" || !p.RequiresAllowChanges || p.PreparePath != "api/v2/routes/prepare" || p.ConfirmPath != "api/v2/routes/confirm" || string(prepare) != string(wantPrepare) || string(confirm) != string(wantConfirm) {
				t.Fatalf("%+v with %s and %s", p, prepare, confirm)
			}
		})
	}
	refused := []struct{ name, said, raw string }{
		{"a step the person did not name", "turn a fallback step of example-api off", request("step_off", own, "codex", "")},
		{"another step than the one they named", "turn the sonnet step of example-api on", request("step_off", own, "codex", "")},
		{"a loop the person did not name", "turn the codex step off", request("step_off", own, "codex", "")},
		{"a name two steps share", "turn the opus step of example-api off", request("step_off", own, "opus", "")},
		{"the provider two steps share", "turn the claude code step of example-api off", request("step_off", own, "claude code", "")},
		{"off, for a step that is off", "turn the sonnet step of example-api off", request("step_off", own, "sonnet", "")},
		{"on, for a step that is on", "turn the codex step of example-api on", request("step_on", own, "codex", "")},
		{"a loop whose list was not read", "turn the codex step of example-docs off", request("step_off", other, "codex", "")},
		{"no words for the step", "turn the codex step of example-api off", `{"kind":"loop","action":"step_off","key":"` + own + `"}`},
		{"a step by its place", "turn step 2 of example-api off", request("step_off", own, "2", "")},
		{"removing a step", "remove the codex step of example-api", request("step_remove", own, "codex", "")},
		{"moving a step", "move the codex step of example-api first", request("step_move", own, "codex", `,"to":1`)},
		{"adding a step", "add a codex step to example-api", request("step_add", own, "codex", "")},
		{"a mode beside it", "turn off the codex step of example-api", request("step_off", own, "codex", `,"mode":"own"`)},
		{"an allowance beside it", "turn off the codex step of example-api to 40", request("step_off", own, "codex", `,"allowance":40`)},
		{"a switch beside it", "turn off the codex step of example-api", request("step_off", own, "codex", `,"enabled":false`)},
		{"an account beside it", "turn off the codex step of example-api", request("step_off", own, "codex", `,"account":"acct-a"`)},
		{"a route id beside it", "turn off the codex step of example-api", request("step_off", own, "codex", `,"id":"own-backup"`)},
		{"words for a step on a pause", "pause example-api, the codex one", request("pause", own, "codex", "")},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			if !json.Valid([]byte(tc.raw)) {
				t.Fatalf("the example is not JSON: %s", tc.raw)
			}
			if p := ValidateProposal(json.RawMessage(tc.raw), base.Saying(tc.said)); p != nil {
				t.Fatalf("became a card: %+v", p)
			}
		})
	}
	unread := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("turn off the gpt-5-codex step of example-api")
	if p := ValidateProposal(json.RawMessage(request("step_off", own, "gpt-5-codex", "")), unread); p != nil {
		t.Fatalf("a request became a card with no steps read: %+v", p)
	}
	bad := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).WithRecords(Records{Steps: map[string][]CatalogStep{
		own:             {{Rank: 1, Model: "gpt-5-codex", Label: "Codex gpt-5-codex", Names: []string{"gpt-5-codex"}}, {Rank: 2, Model: "", Label: "Codex", Names: []string{"codex"}}, {Rank: 3, Model: "gpt-5-codex", Label: " ", Names: []string{"gpt-5-codex"}}},
		"l0000000000ff": steps,
	}})
	if len(bad.Steps[own]) != 0 || len(bad.Steps) != 1 {
		t.Fatalf("steps that cannot be addressed were kept: %+v", bad.Steps)
	}
}
