package runner

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func runGenericACPTwoTurns(t *testing.T, second map[string]string) (decide.Observation, []string, string) {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	firstLog := filepath.Join(root, "turn1.jsonl")
	secondLog := filepath.Join(root, "turn2.jsonl")
	first := map[string]string{"KEEPGOING_TEST_RESULT": firstLog}
	if sessions, ok := second["KEEPGOING_GENERIC_ACP_SESSIONS"]; ok {
		first["KEEPGOING_GENERIC_ACP_SESSIONS"] = sessions
	}
	a1 := newGenericACPTestRunner(t, target, root, first)
	if err := a1.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	if obs := waitGenericACPSettled(t, a1); obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		t.Fatalf("turn 1 obs = %+v", obs)
	}
	env := map[string]string{"KEEPGOING_TEST_RESULT": secondLog}
	for k, v := range second {
		env[k] = v
	}
	a2 := newGenericACPTestRunner(t, target, root, env)
	if err := a2.Send(context.Background(), "turn two", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	obs := waitGenericACPSettled(t, a2)
	var methods []string
	loaded := ""
	for _, e := range readGenericACPLog(t, secondLog) {
		if m, ok := e["method"].(string); ok {
			methods = append(methods, m)
		}
		if s, ok := e["loaded"].(string); ok {
			loaded = s
		}
	}
	return obs, methods, loaded
}

func TestGenericACPRunnerLoadsSavedSessionWhenResumeIsNotAdvertised(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"empty result":            {"KEEPGOING_GENERIC_ACP_SESSIONS": "load"},
		"null result":             {"KEEPGOING_GENERIC_ACP_SESSIONS": "load", "KEEPGOING_GENERIC_ACP_LOAD_RESULT": "null"},
		"long replay":             {"KEEPGOING_GENERIC_ACP_SESSIONS": "load", "KEEPGOING_GENERIC_ACP_REPLAY": "600"},
		"other capabilities only": {"KEEPGOING_GENERIC_ACP_SESSIONS": "load-with-other-capabilities", "KEEPGOING_GENERIC_ACP_REPLAY": "4"},
	} {
		t.Run(name, func(t *testing.T) {
			obs, methods, loaded := runGenericACPTwoTurns(t, env)
			if obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone || obs.SessionLost || obs.DeferredInteraction {
				t.Fatalf("turn 2 obs = %+v, want a healthy idle turn", obs)
			}
			if want := []string{"initialize", "session/load", "session/prompt"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("agent received %v, want %v", methods, want)
			}
			if loaded != genericACPSession {
				t.Fatalf("loaded session %q, want the saved %q", loaded, genericACPSession)
			}
		})
	}
}

func TestGenericACPRunnerPrefersResumeWhenBothAreAdvertised(t *testing.T) {
	obs, methods, _ := runGenericACPTwoTurns(t, map[string]string{"KEEPGOING_GENERIC_ACP_SESSIONS": "both"})
	if obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		t.Fatalf("turn 2 obs = %+v", obs)
	}
	if want := []string{"initialize", "session/resume", "session/prompt"}; !reflect.DeepEqual(methods, want) {
		t.Fatalf("agent received %v, want %v", methods, want)
	}
}

func TestGenericACPRunnerLoadOfDiscardedSessionFailsClosed(t *testing.T) {
	obs, methods, _ := runGenericACPTwoTurns(t, map[string]string{
		"KEEPGOING_GENERIC_ACP_SESSIONS": "load",
		"KEEPGOING_GENERIC_ACP_MODE":     "session-not-found",
	})
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || !obs.SessionLost {
		t.Fatalf("obs = %+v, want Error/ErrUnknown/SessionLost", obs)
	}
	if obs.Evidence.Source != "acp" || obs.Evidence.Code != "not_found_error" {
		t.Fatalf("evidence = %+v", obs.Evidence)
	}
	if want := []string{"initialize", "session/load"}; !reflect.DeepEqual(methods, want) {
		t.Fatalf("agent received %v, want %v", methods, want)
	}
}

func TestGenericACPRunnerLoadReplayFailsClosed(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"another session's update": {"KEEPGOING_GENERIC_ACP_REPLAY": "2", "KEEPGOING_GENERIC_ACP_REPLAY_SESSION": "another-example-session"},
		"permission request":       {"KEEPGOING_GENERIC_ACP_REPLAY_PERMISSION": "1"},
	} {
		t.Run(name, func(t *testing.T) {
			env["KEEPGOING_GENERIC_ACP_SESSIONS"] = "load"
			obs, methods, _ := runGenericACPTwoTurns(t, env)
			if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.SessionLost || obs.DeferredInteraction {
				t.Fatalf("obs = %+v, want an unknown error with no hold", obs)
			}
			if want := []string{"initialize", "session/load"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("agent received %v, want %v", methods, want)
			}
		})
	}
}

func TestGenericACPRunnerRefusesAnAgentThatCannotReopenSessions(t *testing.T) {
	for _, sessions := range []string{"none", "load-as-text", "load-false"} {
		t.Run(sessions, func(t *testing.T) {
			root := t.TempDir()
			log := filepath.Join(root, "methods.jsonl")
			a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{
				"KEEPGOING_TEST_RESULT":          log,
				"KEEPGOING_GENERIC_ACP_SESSIONS": sessions,
			})
			if err := a.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
				t.Fatalf("Send: %v", err)
			}
			obs := waitGenericACPSettled(t, a)
			if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
				t.Fatalf("obs = %+v, want an unknown error", obs)
			}
			var methods []string
			for _, e := range readGenericACPLog(t, log) {
				if m, ok := e["method"].(string); ok {
					methods = append(methods, m)
				}
			}
			if want := []string{"initialize"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("agent received %v, want %v", methods, want)
			}
		})
	}
}

func TestACPGateLoadsOnlyForGenericAgents(t *testing.T) {
	const loadOnly = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`
	g, err := NewAntigravityACPGate(acpFixtureSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Receive([]byte(loadOnly)); err == nil {
		t.Fatal("the Antigravity gate accepted an agent that advertised no session/resume")
	}
	generic, err := NewGenericACPGate(acpFixtureSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generic.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, generic, loadOnly)
	frame, err := generic.OpenSession(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(frame), `"method":"session/load"`) || !strings.Contains(string(frame), `"sessionId":"`+acpFixtureSession+`"`) {
		t.Fatalf("generic gate opened with %s", frame)
	}
	if _, err := generic.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-open","result":null}`)); err != nil {
		t.Fatalf("null session/load result: %v", err)
	}
	resumed, err := NewGenericACPGate(acpFixtureSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resumed.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, resumed, acpInitResponse)
	if _, err := resumed.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := resumed.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-open","result":null}`)); err == nil {
		t.Fatal("a null session/resume result was accepted")
	}
}
