package runner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func acpPromptingGate(t *testing.T, generic bool) *AntigravityACPGate {
	t.Helper()
	var g *AntigravityACPGate
	var err error
	if generic {
		g, err = NewGenericACPGate("")
	} else {
		g, err = NewAntigravityACPGate("")
	}
	if err != nil {
		t.Fatal(err)
	}
	step := func(_ []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	receive := func(frame string) {
		t.Helper()
		if _, err := g.Receive([]byte(frame)); err != nil {
			t.Fatalf("Receive(%s): %v", frame, err)
		}
	}
	step(g.Initialize())
	receive(`{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}}`)
	step(g.OpenSession("/example/project"))
	receive(`{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"` + acpFixtureSession + `","configOptions":[{"id":"model","currentValue":"example-model"}]}}`)
	step(g.Prompt("fictional prompt"))
	return g
}

func TestACPGateAnswersACustomRequestWithMethodNotFound(t *testing.T) {
	for _, generic := range []bool{true, false} {
		for name, id := range map[string]string{"text id": `"custom-1"`, "number id": `7`} {
			t.Run(name+" generic="+strconv.FormatBool(generic), func(t *testing.T) {
				g := acpPromptingGate(t, generic)
				frames, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":` + id + `,"method":"_example.com/ask","params":{"sessionId":"another-session","options":[{"optionId":"allow","kind":"allow_once"}],"text":"fictional private text"}}`))
				if err != nil || len(frames) != 1 {
					t.Fatalf("frames = %q, err = %v", frames, err)
				}
				var reply struct {
					JSONRPC string          `json:"jsonrpc"`
					ID      json.RawMessage `json:"id"`
					Result  json.RawMessage `json:"result"`
					Error   struct {
						Code    int    `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(frames[0], &reply); err != nil {
					t.Fatal(err)
				}
				if reply.JSONRPC != "2.0" || string(reply.ID) != id || reply.Result != nil || reply.Error.Code != -32601 || reply.Error.Message != "Method not found" {
					t.Fatalf("reply = %s", frames[0])
				}
				for _, leaked := range []string{"fictional private text", "another-session", "outcome", "allow", "_example.com"} {
					if strings.Contains(string(frames[0]), leaked) {
						t.Fatalf("reply carries %q: %s", leaked, frames[0])
					}
				}
				out := g.Outcome()
				if out.Failed || out.NeedsUser || !g.takeCustomReply() || g.takeCustomReply() {
					t.Fatalf("outcome = %+v", out)
				}
				if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"end_turn"}}`)); err != nil || !g.End().TurnReturned {
					t.Fatalf("the turn did not return: %v %+v", err, g.Outcome())
				}
			})
		}
	}
}

func TestACPGateStillFailsOtherUnknownRequests(t *testing.T) {
	for name, frame := range map[string]string{
		"a method without the underscore":  `{"jsonrpc":"2.0","id":"x-1","method":"example/ask","params":{"sessionId":"` + acpFixtureSession + `"}}`,
		"a client method never advertised": `{"jsonrpc":"2.0","id":"x-1","method":"fs/read_text_file","params":{"sessionId":"` + acpFixtureSession + `","path":"/example/file"}}`,
		"a terminal request":               `{"jsonrpc":"2.0","id":"x-1","method":"terminal/create","params":{"sessionId":"` + acpFixtureSession + `","command":"example"}}`,
		"an underscore inside the name":    `{"jsonrpc":"2.0","id":"x-1","method":"example/_ask","params":{}}`,
		"a custom request with a null id":  `{"jsonrpc":"2.0","id":null,"method":"_example.com/ask","params":{}}`,
		"a custom request, object id":      `{"jsonrpc":"2.0","id":{"a":1},"method":"_example.com/ask","params":{}}`,
		"a custom request, fraction id":    `{"jsonrpc":"2.0","id":1.5,"method":"_example.com/ask","params":{}}`,
		"a custom request with a result":   `{"jsonrpc":"2.0","id":"x-1","method":"_example.com/ask","result":{}}`,
	} {
		for _, generic := range []bool{true, false} {
			t.Run(name+" generic="+strconv.FormatBool(generic), func(t *testing.T) {
				g := acpPromptingGate(t, generic)
				frames, err := g.Receive([]byte(frame))
				if err == nil || len(frames) != 0 || !g.Outcome().Failed || g.takeCustomReply() {
					t.Fatalf("frames = %q, err = %v, outcome = %+v", frames, err, g.Outcome())
				}
			})
		}
	}
}

func TestACPGateBoundsCustomRequests(t *testing.T) {
	g := acpPromptingGate(t, true)
	for i := 0; i < acpCustomRequestLimit; i++ {
		frames, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":` + strconv.Itoa(i) + `,"method":"_example.com/ask"}`))
		if err != nil || len(frames) != 1 {
			t.Fatalf("request %d: frames = %q, err = %v", i, frames, err)
		}
	}
	if frames, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":99,"method":"_example.com/ask"}`)); err == nil || len(frames) != 0 || !g.Outcome().Failed {
		t.Fatalf("the request past the cap: frames = %q, err = %v", frames, err)
	}
}

func TestACPGateIgnoresACustomNotificationAndAnswersNothing(t *testing.T) {
	g := acpPromptingGate(t, true)
	frames, err := g.Receive([]byte(`{"jsonrpc":"2.0","method":"_example.com/note","params":{"text":"fictional private text"}}`))
	if err != nil || len(frames) != 0 || g.Outcome().Failed || g.takeCustomReply() {
		t.Fatalf("frames = %q, err = %v, outcome = %+v", frames, err, g.Outcome())
	}
}

func TestACPGateStillHoldsOnAPermissionRequestAfterACustomRequest(t *testing.T) {
	g := acpPromptingGate(t, true)
	if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"custom-1","method":"_example.com/ask"}`)); err != nil || !g.takeCustomReply() {
		t.Fatal(err)
	}
	frames, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission","params":{"sessionId":"` + acpFixtureSession + `","toolCall":{"toolCallId":"call-example-1"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"}]}}`))
	if err != nil || len(frames) != 2 || !g.Outcome().NeedsUser || g.takeCustomReply() {
		t.Fatalf("frames = %q, err = %v, outcome = %+v", frames, err, g.Outcome())
	}
	if !strings.Contains(string(frames[1]), `"cancelled"`) || strings.Contains(string(frames[1]), "-32601") {
		t.Fatalf("permission answer = %s", frames[1])
	}
}

func TestGenericACPRunnerSurvivesACustomRequest(t *testing.T) {
	root := t.TempDir()
	log := filepath.Join(root, "methods.jsonl")
	a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{"KEEPGOING_TEST_RESULT": log, "KEEPGOING_GENERIC_ACP_MODE": "custom-request"})
	if err := a.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if obs := waitGenericACPSettled(t, a); obs.State != decide.Idle {
		t.Fatalf("obs = %+v, want idle", obs)
	}
	var reply map[string]any
	for _, e := range readGenericACPLog(t, log) {
		if r, ok := e["reply"].(map[string]any); ok {
			reply = r
		}
	}
	rpcError, _ := reply["error"].(map[string]any)
	if reply["id"] != "custom-1" || rpcError["code"] != float64(-32601) || reply["result"] != nil {
		t.Fatalf("the agent received %v", reply)
	}
}

func TestGenericACPRunnerFailsOnOtherUnknownRequestsAndOnAFlood(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"a request without the underscore":  {"KEEPGOING_GENERIC_ACP_PUSH": `{"jsonrpc":"2.0","id":"x-1","method":"example/ask","params":{}}`, "KEEPGOING_GENERIC_ACP_PUSH_COUNT": "1"},
		"more custom requests than the cap": {"KEEPGOING_GENERIC_ACP_PUSH": `{"jsonrpc":"2.0","id":"x-1","method":"_example.com/ask","params":{}}`, "KEEPGOING_GENERIC_ACP_PUSH_COUNT": strconv.Itoa(acpCustomRequestLimit + 1)},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			env["KEEPGOING_GENERIC_ACP_PUSH_AT"] = "during-prompt"
			a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, env)
			if err := a.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if obs := waitGenericACPSettled(t, a); obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
				t.Fatalf("obs = %+v, want an unknown error", obs)
			}
		})
	}
}

func TestGrokACPAnswersACustomRequestButNotItsOwnNamespace(t *testing.T) {
	opened := grokOpened(grokSession, "grok-example")
	got, err, sent := grokExchange(t, "", GrokACPSettings{}, grokInit, opened, `{"jsonrpc":"2.0","id":7,"method":"_example.com/ask","params":{"text":"fictional private text"}}`, grokPromptOK)
	if err != nil || !got.TurnReturned || !strings.Contains(sent, `"code":-32601`) || strings.Contains(sent, "fictional private text") {
		t.Fatalf("outcome = %+v, err = %v, sent = %s", got, err, sent)
	}
	got, err, sent = grokExchange(t, "", GrokACPSettings{}, grokInit, opened, `{"jsonrpc":"2.0","id":7,"method":"_x.ai/fs/read_file","params":{"path":"/example"}}`, grokPromptOK)
	if err == nil || got.TurnReturned || strings.Contains(sent, "-32601") {
		t.Fatalf("outcome = %+v, err = %v, sent = %s", got, err, sent)
	}
}
