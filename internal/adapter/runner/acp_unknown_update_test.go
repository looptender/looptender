package runner

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func acpUnknownUpdate(session, kind string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":%q,"content":{"type":"text","text":"fictional later-version detail"}}}}`, session, kind)
}

func acpPromptingGates(t *testing.T) map[string]*AntigravityACPGate {
	t.Helper()
	generic, err := NewGenericACPGate("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generic.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, generic, acpInitResponse)
	if _, err := generic.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, generic, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"`+acpFixtureSession+`"}}`)
	if _, err := generic.Prompt("fictional task"); err != nil {
		t.Fatal(err)
	}
	return map[string]*AntigravityACPGate{"antigravity": acpTestGate(t, ""), "generic": generic}
}

func TestACPGateDropsAnUnknownUpdateKind(t *testing.T) {
	for name, g := range acpPromptingGates(t) {
		t.Run(name, func(t *testing.T) {
			for _, kind := range []string{"example_future_update", "example.other/kind", "permission_request"} {
				frames, err := g.Receive([]byte(acpUnknownUpdate(acpFixtureSession, kind)))
				if err != nil || len(frames) != 0 || g.Outcome().NeedsUser || g.Outcome().Failed {
					t.Fatalf("unknown kind %q: frames %q, err %v, outcome %+v", kind, frames, err, g.Outcome())
				}
			}
			looksLikePermission := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"example_future_update","toolCall":{"toolCallId":"call-example"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"}]}}}`, acpFixtureSession)
			if frames, err := g.Receive([]byte(looksLikePermission)); err != nil || len(frames) != 0 || g.Outcome().NeedsUser {
				t.Fatalf("an unknown kind's content was acted on: frames %q, err %v, outcome %+v", frames, err, g.Outcome())
			}
			acpTestReceive(t, g, acpResult("end_turn"))
			if out := g.Outcome(); !out.TurnReturned || out.Failed || out.NeedsUser {
				t.Fatalf("outcome after unknown kinds = %+v, want a returned turn", out)
			}
		})
	}
}

func TestACPGateBoundsUnknownUpdateKinds(t *testing.T) {
	for name, g := range acpPromptingGates(t) {
		t.Run(name, func(t *testing.T) {
			frame := []byte(acpUnknownUpdate(acpFixtureSession, "example_future_update"))
			for i := 0; i < acpUnknownUpdateLimit; i++ {
				if _, err := g.Receive(frame); err != nil {
					t.Fatalf("unknown update %d of %d refused: %v", i+1, acpUnknownUpdateLimit, err)
				}
			}
			if _, err := g.Receive([]byte(acpUnknownUpdate(acpFixtureSession, "agent_message_chunk"))); err != nil {
				t.Fatalf("a known kind was refused at the unknown-kind limit: %v", err)
			}
			if _, err := g.Receive(frame); err == nil {
				t.Fatal("a flood of unknown update kinds was accepted past the limit")
			}
			if _, err := g.Receive([]byte(acpResult("end_turn"))); err == nil || g.Outcome().TurnReturned {
				t.Fatal("the turn returned after the flood failed it")
			}
		})
	}
}

func TestACPGateStillFailsOnUnsafeUnknownUpdates(t *testing.T) {
	permission := acpPermission(`9`, "another-example-session")
	for name, frame := range map[string]string{
		"another session":       acpUnknownUpdate("another-example-session", "example_future_update"),
		"as a request":          strings.Replace(acpUnknownUpdate(acpFixtureSession, "example_future_update"), `{"jsonrpc":"2.0",`, `{"jsonrpc":"2.0","id":7,`, 1),
		"kind missing":          fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"content":{}}}}`, acpFixtureSession),
		"kind not text":         fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":7}}}`, acpFixtureSession),
		"kind empty":            acpUnknownUpdate(acpFixtureSession, ""),
		"kind blank":            acpUnknownUpdate(acpFixtureSession, "  "),
		"kind with a control":   acpUnknownUpdate(acpFixtureSession, "example\nupdate"),
		"kind too long":         acpUnknownUpdate(acpFixtureSession, strings.Repeat("k", 257)),
		"update not an object":  fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":"example_future_update"}}`, acpFixtureSession),
		"permission elsewhere":  permission,
		"permission without id": fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":%q,"toolCall":{"toolCallId":"call-example"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"}]}}`, acpFixtureSession),
	} {
		for gate, g := range acpPromptingGates(t) {
			t.Run(name+"/"+gate, func(t *testing.T) {
				if _, err := g.Receive([]byte(frame)); err == nil {
					t.Fatalf("accepted %s", frame)
				}
				if out := g.Outcome(); !out.Failed || out.TurnReturned {
					t.Fatalf("outcome = %+v, want a failed turn", out)
				}
			})
		}
	}
}

func TestACPGateCountsUnknownUpdateKindsDuringSetup(t *testing.T) {
	g, err := NewGenericACPGate(acpFixtureSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, acpInitResponse)
	if _, err := g.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	frame := []byte(acpUnknownUpdate(acpFixtureSession, "example_future_update"))
	for i := 0; i < antigravityACPReadyUpdateLimit; i++ {
		if _, err := g.Receive(frame); err != nil {
			t.Fatalf("setup update %d refused: %v", i+1, err)
		}
	}
	if _, err := g.Receive(frame); err == nil {
		t.Fatal("unknown update kinds escaped the setup limit")
	}
}

func TestGenericACPRunnerSurvivesAnUnknownUpdateKind(t *testing.T) {
	frame := acpUnknownUpdate(genericACPSession, "example_future_update")
	for _, at := range []string{"after-open", "during-prompt"} {
		t.Run(at, func(t *testing.T) {
			obs, methods, target := runGenericACPPush(t, at, frame, 3)
			if obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone || obs.SessionLost || obs.DeferredInteraction {
				t.Fatalf("a healthy turn became %+v", obs)
			}
			if want := []string{"initialize", "session/new", "session/prompt"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("agent received %v, want %v", methods, want)
			}
			err := filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				for _, private := range []string{"fictional later-version detail", "example_future_update"} {
					if strings.Contains(string(b), private) && !strings.Contains(string(b), "KEEPGOING_GENERIC_ACP_PUSH") {
						t.Errorf("%s keeps the unknown update", d.Name())
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGenericACPRunnerFailsOnAFloodOfUnknownUpdateKinds(t *testing.T) {
	obs, methods, _ := runGenericACPPush(t, "during-prompt", acpUnknownUpdate(genericACPSession, "example_future_update"), acpUnknownUpdateLimit+1)
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.SessionLost || obs.DeferredInteraction {
		t.Fatalf("obs = %+v, want an unknown error", obs)
	}
	if want := []string{"initialize", "session/new", "session/prompt"}; !reflect.DeepEqual(methods, want) {
		t.Fatalf("agent received %v, want %v", methods, want)
	}
}
