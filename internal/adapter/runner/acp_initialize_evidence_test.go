package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func TestGenericACPRunnerSaysWhyInitializeWasRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		code string
	}{
		"no session capability":       {map[string]string{"KEEPGOING_GENERIC_ACP_SESSIONS": "none"}, "no_session_capability"},
		"loadSession as text":         {map[string]string{"KEEPGOING_GENERIC_ACP_SESSIONS": "load-as-text"}, "no_session_capability"},
		"loadSession false":           {map[string]string{"KEEPGOING_GENERIC_ACP_SESSIONS": "load-false"}, "no_session_capability"},
		"protocol version 2":          {map[string]string{"KEEPGOING_GENERIC_ACP_PROTOCOL": "2"}, "unsupported_protocol_version"},
		"version 2 and no capability": {map[string]string{"KEEPGOING_GENERIC_ACP_PROTOCOL": "2", "KEEPGOING_GENERIC_ACP_SESSIONS": "none"}, "unsupported_protocol_version"},
		"protocol version as text":    {map[string]string{"KEEPGOING_GENERIC_ACP_PROTOCOL": "text"}, "unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			env := map[string]string{"KEEPGOING_TEST_RESULT": filepath.Join(root, "methods.jsonl")}
			for k, v := range tc.env {
				env[k] = v
			}
			a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, env)
			if err := a.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
				t.Fatalf("Send: %v", err)
			}
			obs := waitGenericACPSettled(t, a)
			if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.SessionLost {
				t.Fatalf("obs = %+v, want an unknown error", obs)
			}
			if obs.Evidence.Source != "acp" || obs.Evidence.Code != tc.code {
				t.Fatalf("evidence = %+v, want acp %s", obs.Evidence, tc.code)
			}
		})
	}
}

func TestACPGateRecordsWhyInitializeWasRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		result                 string
		noCapability, protocol bool
	}{
		"no capability":        {`{"protocolVersion":1,"agentCapabilities":{}}`, true, false},
		"version 2":            {`{"protocolVersion":2,"agentCapabilities":{"loadSession":true}}`, false, true},
		"version missing":      {`{"agentCapabilities":{"loadSession":true}}`, false, false},
		"capabilities missing": {`{"protocolVersion":1}`, false, false},
		"capabilities as text": {`{"protocolVersion":1,"agentCapabilities":"none"}`, false, false},
		"accepted":             {`{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := NewGenericACPGate("")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := g.Initialize(); err != nil {
				t.Fatal(err)
			}
			_, _ = g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-init","result":` + tc.result + `}`))
			out := g.Outcome()
			if out.NoSessionCapability != tc.noCapability || out.UnsupportedProtocolVersion != tc.protocol {
				t.Fatalf("outcome = %+v", out)
			}
			if (tc.noCapability || tc.protocol) && !out.Failed {
				t.Fatalf("outcome = %+v, want a failed turn", out)
			}
		})
	}
}

func TestGenericACPFactsReadTheEarlierRecord(t *testing.T) {
	const turn = "turn-example-0001"
	for name, tc := range map[string]struct {
		record string
		ok     bool
		want   genericACPFacts
	}{
		"earlier record":      {`{"version":1,"turn":"` + turn + `","refused":true,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0}`, true, genericACPFacts{turn: turn, refused: true}},
		"current record":      {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":true,"unsupportedProtocolVersion":false}`, true, genericACPFacts{turn: turn, noSessionCapability: true}},
		"option unavailable":  {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":false,"unsupportedProtocolVersion":false,"optionUnavailable":true}`, true, genericACPFacts{turn: turn, optionUnavailable: true}},
		"option as text":      {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":false,"unsupportedProtocolVersion":false,"optionUnavailable":"true"}`, false, genericACPFacts{}},
		"flag as text":        {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":"true","unsupportedProtocolVersion":false}`, false, genericACPFacts{}},
		"one flag missing":    {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":true}`, false, genericACPFacts{}},
		"another turn":        {`{"version":1,"turn":"turn-example-0002","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":true,"unsupportedProtocolVersion":false}`, false, genericACPFacts{}},
		"an unexpected field": {`{"version":1,"turn":"` + turn + `","refused":false,"authRequired":false,"sessionNotFound":false,"quotaExceeded":false,"resetsAtMs":0,"noSessionCapability":true,"unsupportedProtocolVersion":false,"note":"x"}`, false, genericACPFacts{}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			if err := os.WriteFile(filepath.Join(string(dir), genericACPFactsName), []byte(tc.record), 0o600); err != nil {
				t.Fatal(err)
			}
			got, ok := dir.genericACPFacts(turn)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("genericACPFacts = %+v, %v", got, ok)
			}
		})
	}
}

func TestGenericACPFactsKeepTheEarlierShapeUnlessAnOptionIsUnavailable(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		dir := Dir(t.TempDir())
		want := genericACPFacts{turn: "turn-example-0001", refused: !unavailable, optionUnavailable: unavailable}
		if err := dir.saveGenericACPFacts(want); err != nil {
			t.Fatal(err)
		}
		if got, ok := dir.genericACPFacts(want.turn); !ok || got != want {
			t.Fatalf("genericACPFacts = %+v, %v, want %+v", got, ok, want)
		}
		if fields, err := dir.readAntigravityObject(genericACPFactsName, 9); (err == nil && fields != nil) == unavailable {
			t.Fatalf("unavailable %v: read with the earlier shape = %v, %v", unavailable, fields, err)
		}
	}
}
