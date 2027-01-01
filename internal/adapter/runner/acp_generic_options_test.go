package runner

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type genericACPStandInOptions struct {
	shape, fault  string
	model, effort string
}

func newGenericACPStandInOptions() *genericACPStandInOptions {
	o := &genericACPStandInOptions{
		shape:  os.Getenv("KEEPGOING_GENERIC_ACP_OPTIONS"),
		fault:  os.Getenv("KEEPGOING_GENERIC_ACP_OPTION_FAULT"),
		model:  "example-model-small",
		effort: "low",
	}
	if o.shape == "preset" {
		o.model, o.effort = "example-model-large", "high"
	}
	return o
}

func (o *genericACPStandInOptions) ids() (model, effort string) {
	if o.shape == "ids" {
		return "model", "thought_level"
	}
	return "example-model-choice", "example-thinking"
}

func (o *genericACPStandInOptions) set(id, value string) {
	if o.fault == "ignore-set" {
		return
	}
	model, effort := o.ids()
	switch id {
	case model:
		o.model = value
	case effort:
		o.effort = value
		if o.fault == "effort-resets-model" {
			o.model = "example-model-small"
		}
	}
}

func (o *genericACPStandInOptions) list() []any {
	modelID, effortID := o.ids()
	values := func(v ...string) []any {
		out := []any{}
		for _, s := range v {
			out = append(out, map[string]any{"value": s, "name": "fictional " + s})
		}
		return out
	}
	model := map[string]any{"id": modelID, "name": "Model", "type": "select", "currentValue": o.model, "options": values("example-model-small", "example-model-large")}
	effort := map[string]any{"id": effortID, "name": "Thinking", "type": "select", "currentValue": o.effort, "options": values("low", "high")}
	mode := map[string]any{"id": "example-mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": "ask", "options": values("ask", "auto")}
	toggle := map[string]any{"id": "example-toggle", "name": "Toggle", "type": "boolean", "currentValue": true}
	switch o.shape {
	case "ids":
	case "grouped":
		model["category"], effort["category"] = "model", "thought_level"
		model["options"] = []any{map[string]any{"group": "example-group", "name": "Group", "options": values("example-model-small", "example-model-large")}}
	case "wrong-category":
		model["id"], model["category"] = "model", "mode"
		effort["category"] = "thought_level"
	case "model-only":
		model["category"] = "model"
		return []any{mode, model, toggle}
	default:
		model["category"], effort["category"] = "model", "thought_level"
	}
	return []any{mode, toggle, model, effort}
}

func (o *genericACPStandInOptions) opened(result map[string]any) map[string]any {
	switch o.shape {
	case "", "absent":
		return result
	case "malformed":
		result["configOptions"] = "none"
		return result
	}
	result["configOptions"] = o.list()
	return result
}

func (o *genericACPStandInOptions) drift() map[string]any {
	switch o.fault {
	case "model-drift":
		o.model = "example-model-small"
	case "effort-drift":
		o.effort = "low"
	case "unrelated-update":
	default:
		return nil
	}
	return map[string]any{"sessionUpdate": "config_option_update", "configOptions": o.list()}
}

type genericACPOptionRun struct {
	obs  decide.Observation
	sets [][2]string
	sent []string
}

func runGenericACPOptionTurns(t *testing.T, model, effort string, env map[string]string, turns int) []genericACPOptionRun {
	t.Helper()
	root := t.TempDir()
	log := filepath.Join(root, "methods.jsonl")
	all := map[string]string{"KEEPGOING_TEST_RESULT": log}
	for k, v := range env {
		all[k] = v
	}
	a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, all)
	a.cfg.Model, a.cfg.Effort = model, effort
	var out []genericACPOptionRun
	seen := 0
	for i := 0; i < turns; i++ {
		if err := a.Send(context.Background(), "fictional turn", adapter.ModeAuto); err != nil {
			t.Fatalf("Send: %v", err)
		}
		run := genericACPOptionRun{obs: waitGenericACPSettled(t, a)}
		entries := readGenericACPLog(t, log)
		for _, e := range entries[seen:] {
			if m, ok := e["method"].(string); ok {
				run.sent = append(run.sent, m)
			}
			if id, ok := e["set"].(string); ok {
				run.sets = append(run.sets, [2]string{id, e["value"].(string)})
			}
		}
		seen = len(entries)
		out = append(out, run)
	}
	return out
}

func TestGenericACPRunnerSetsModelAndEffort(t *testing.T) {
	for name, tc := range map[string]struct {
		shape, model, effort string
		sets                 [][2]string
	}{
		"by category":              {"categories", "example-model-large", "high", [][2]string{{"example-model-choice", "example-model-large"}, {"example-thinking", "high"}}},
		"by id without a category": {"ids", "example-model-large", "high", [][2]string{{"model", "example-model-large"}, {"thought_level", "high"}}},
		"grouped values":           {"grouped", "example-model-large", "high", [][2]string{{"example-model-choice", "example-model-large"}, {"example-thinking", "high"}}},
		"model only":               {"model-only", "example-model-large", "", [][2]string{{"example-model-choice", "example-model-large"}}},
		"effort only":              {"categories", "", "high", [][2]string{{"example-thinking", "high"}}},
		"already set":              {"preset", "example-model-large", "high", nil},
		"already the default":      {"categories", "example-model-small", "low", nil},
	} {
		t.Run(name, func(t *testing.T) {
			runs := runGenericACPOptionTurns(t, tc.model, tc.effort, map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": tc.shape}, 2)
			for i, run := range runs {
				if run.obs.State != decide.Idle {
					t.Fatalf("turn %d: obs = %+v, want idle", i+1, run.obs)
				}
				if !reflect.DeepEqual(run.sets, tc.sets) {
					t.Fatalf("turn %d: set %v, want %v", i+1, run.sets, tc.sets)
				}
				if last := run.sent[len(run.sent)-1]; last != "session/prompt" {
					t.Fatalf("turn %d: agent received %v", i+1, run.sent)
				}
				for _, set := range run.sets {
					if set[0] == "example-mode" || set[0] == "example-toggle" {
						t.Fatalf("turn %d: set %v", i+1, run.sets)
					}
				}
			}
			if runs[1].sent[1] != "session/resume" {
				t.Fatalf("second turn: agent received %v", runs[1].sent)
			}
		})
	}
}

func TestGenericACPRunnerSetsModelAndEffortAfterALoad(t *testing.T) {
	runs := runGenericACPOptionTurns(t, "example-model-large", "high", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_SESSIONS": "load", "KEEPGOING_GENERIC_ACP_REPLAY": "4"}, 2)
	want := [][2]string{{"example-model-choice", "example-model-large"}, {"example-thinking", "high"}}
	if runs[1].obs.State != decide.Idle || runs[1].sent[1] != "session/load" || !reflect.DeepEqual(runs[1].sets, want) {
		t.Fatalf("second turn = %+v", runs[1])
	}
}

func TestGenericACPRunnerSendsNoPromptWhenModelOrEffortCannotBeSet(t *testing.T) {
	for name, tc := range map[string]struct {
		model, effort string
		env           map[string]string
		sets          int
		code          string
	}{
		"no options offered":              {"example-model-large", "", map[string]string{}, 0, "option_unavailable"},
		"malformed options":               {"example-model-large", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "malformed"}, 0, "unavailable"},
		"value not offered":               {"example-model-huge", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories"}, 0, "option_unavailable"},
		"effort value not offered":        {"example-model-large", "extreme", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories"}, 0, "option_unavailable"},
		"no effort option":                {"example-model-large", "high", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "model-only"}, 0, "option_unavailable"},
		"model id under another category": {"example-model-large", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "wrong-category"}, 0, "option_unavailable"},
		"a mode value as the model":       {"auto", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories"}, 0, "option_unavailable"},
		"the agent refuses the change":    {"example-model-large", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_OPTION_FAULT": "refuse-set"}, 1, "unavailable"},
		"the agent keeps another value":   {"example-model-large", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_OPTION_FAULT": "ignore-set"}, 1, "unavailable"},
		"effort moves the model":          {"example-model-large", "high", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_OPTION_FAULT": "effort-resets-model"}, 2, "unavailable"},
		"a load-only agent, no options":   {"example-model-large", "", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "absent", "KEEPGOING_GENERIC_ACP_SESSIONS": "load"}, 0, "option_unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			run := runGenericACPOptionTurns(t, tc.model, tc.effort, tc.env, 1)[0]
			if run.obs.State != decide.Error || run.obs.ErrorClass != decide.ErrUnknown {
				t.Fatalf("obs = %+v, want an unknown error", run.obs)
			}
			if run.obs.Evidence.Source != "acp" || run.obs.Evidence.Code != tc.code {
				t.Fatalf("evidence = %+v, want acp %s", run.obs.Evidence, tc.code)
			}
			if len(run.sets) != tc.sets {
				t.Fatalf("set %v, want %d changes", run.sets, tc.sets)
			}
			if strings.Contains(strings.Join(run.sent, " "), "session/prompt") {
				t.Fatalf("agent received %v, want no prompt", run.sent)
			}
		})
	}
}

func TestGenericACPRunnerFailsATurnWhoseModelChanges(t *testing.T) {
	for name, tc := range map[string]struct {
		fault string
		state decide.State
	}{
		"model changed":    {"model-drift", decide.Error},
		"effort changed":   {"effort-drift", decide.Idle},
		"unrelated update": {"unrelated-update", decide.Idle},
	} {
		t.Run(name, func(t *testing.T) {
			run := runGenericACPOptionTurns(t, "example-model-large", "high", map[string]string{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_OPTION_FAULT": tc.fault}, 1)[0]
			if run.obs.State != tc.state || (tc.state == decide.Error && (run.obs.ErrorClass != decide.ErrUnknown || run.obs.Evidence.Code != "unavailable")) {
				t.Fatalf("obs = %+v", run.obs)
			}
		})
	}
}

func TestGenericACPRunnerLeavesOptionsAloneWithoutModelOrEffort(t *testing.T) {
	for _, env := range []map[string]string{
		{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories"},
		{"KEEPGOING_GENERIC_ACP_OPTIONS": "malformed"},
		{"KEEPGOING_GENERIC_ACP_OPTIONS": "categories", "KEEPGOING_GENERIC_ACP_OPTION_FAULT": "model-drift"},
	} {
		run := runGenericACPOptionTurns(t, "", "", env, 1)[0]
		if run.obs.State != decide.Idle || len(run.sets) != 0 {
			t.Fatalf("%v: run = %+v", env, run)
		}
	}
}

func TestACPGateRecordsAnOptionTheAgentDoesNotOffer(t *testing.T) {
	const model = `{"id":"example-model-choice","category":"model","currentValue":"example-model-small","options":[{"value":"example-model-small"},{"value":"example-model-large"}]}`
	for name, tc := range map[string]struct {
		settings    GenericACPSettings
		options     string
		unavailable bool
		failed      bool
	}{
		"no options":              {GenericACPSettings{Model: "example-model-large"}, ``, true, true},
		"an empty list":           {GenericACPSettings{Model: "example-model-large"}, `,"configOptions":[]`, true, true},
		"value not offered":       {GenericACPSettings{Model: "example-model-huge"}, `,"configOptions":[` + model + `]`, true, true},
		"effort not offered":      {GenericACPSettings{Model: "example-model-large", Effort: "high"}, `,"configOptions":[` + model + `]`, true, true},
		"options as text":         {GenericACPSettings{Model: "example-model-large"}, `,"configOptions":"none"`, false, true},
		"an option without an id": {GenericACPSettings{Model: "example-model-large"}, `,"configOptions":[{"category":"model"}]`, false, true},
		"offered":                 {GenericACPSettings{Model: "example-model-large"}, `,"configOptions":[` + model + `]`, false, false},
		"nothing configured":      {GenericACPSettings{}, `,"configOptions":[]`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := NewGenericACPGateWith("", tc.settings)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.Initialize(); err != nil {
				t.Fatal(err)
			}
			if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := g.OpenSession(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			_, _ = g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"session-example-0001"` + tc.options + `}}`))
			out := g.Outcome()
			if out.OptionUnavailable != tc.unavailable || out.Failed != tc.failed {
				t.Fatalf("outcome = %+v", out)
			}
		})
	}
}

func TestGenericACPGateRefusesInvalidSettings(t *testing.T) {
	for _, bad := range []GenericACPSettings{{Model: "two words"}, {Effort: "line\nbreak"}, {Model: strings.Repeat("m", 129)}} {
		if _, err := NewGenericACPGateWith("", bad); err == nil {
			t.Fatalf("%+v accepted", bad)
		}
	}
	if _, err := NewGenericACPGateWith("", GenericACPSettings{Model: "example-provider/example-model:large", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
}

func TestACPOptionValueRule(t *testing.T) {
	for v, want := range map[string]bool{
		"example-model-large": true, "example-provider/example-model:large[1m]": true, "high": true,
		"": false, " high": false, "high ": false, "two words": false, "tab\tbed": false, "bell\a": false, strings.Repeat("x", 128): true, strings.Repeat("x", 129): false, "bad\xffutf": false,
	} {
		if config.ValidACPOption(v) != want {
			t.Fatalf("ValidACPOption(%q) != %v", v, want)
		}
	}
}
