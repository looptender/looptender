package runner

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const (
	acpAuthUpdate        = `{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"unauthenticated","accounts":[{"label":"Fictional plan","email":"person@example.com"}]}}`
	acpPrivateAuthUpdate = `{"jsonrpc":"2.0","method":"_auth/status_update","params":{"state":"unauthenticated","accounts":[{"label":"Fictional plan","email":"person@example.com"}]}}`
	acpOtherSession      = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"another-example-session","update":{"sessionUpdate":"agent_message_chunk"}}}`
)

func runGenericACPPush(t *testing.T, at, frame string, count int) (decide.Observation, []string, string) {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "target")
	log := filepath.Join(root, "methods.jsonl")
	a := newGenericACPTestRunner(t, target, root, map[string]string{
		"KEEPGOING_TEST_RESULT":            log,
		"KEEPGOING_GENERIC_ACP_PUSH":       frame,
		"KEEPGOING_GENERIC_ACP_PUSH_AT":    at,
		"KEEPGOING_GENERIC_ACP_PUSH_COUNT": strconv.Itoa(count),
	})
	if err := a.Send(context.Background(), "example task", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	obs := waitGenericACPSettled(t, a)
	var methods []string
	for _, e := range readGenericACPLog(t, log) {
		if m, ok := e["method"].(string); ok {
			methods = append(methods, m)
		}
	}
	return obs, methods, target
}

func TestGenericACPRunnerIgnoresUnhandledNotifications(t *testing.T) {
	for name, frame := range map[string]string{
		"auth":           acpAuthUpdate,
		"private auth":   acpPrivateAuthUpdate,
		"custom":         `{"jsonrpc":"2.0","method":"_com.example/note","params":{"sessionId":"another-example-session"}}`,
		"without params": `{"jsonrpc":"2.0","method":"_com.example/note"}`,
	} {
		for _, at := range []string{"before-initialize-reply", "after-initialize", "after-open", "during-prompt", "after-prompt"} {
			t.Run(name+"/"+at, func(t *testing.T) {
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
					for _, private := range []string{"person@example.com", "Fictional plan", "unauthenticated"} {
						if strings.Contains(string(b), private) && !strings.Contains(string(b), "KEEPGOING_GENERIC_ACP_PUSH") {
							t.Errorf("%s keeps notification content", d.Name())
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
}

func TestGenericACPRunnerStillFailsOnUnsafeTraffic(t *testing.T) {
	for name, tc := range map[string]struct {
		frame string
		count int
	}{
		"unknown request":            {`{"jsonrpc":"2.0","id":7,"method":"com.example/ask","params":{}}`, 1},
		"custom request flood":       {`{"jsonrpc":"2.0","id":7,"method":"_com.example/ask","params":{}}`, acpCustomRequestLimit + 1},
		"auth update as a request":   {`{"jsonrpc":"2.0","id":7,"method":"auth/status_update","params":{"state":"authenticated"}}`, 1},
		"null request id":            {`{"jsonrpc":"2.0","id":null,"method":"auth/status_update","params":{"state":"authenticated"}}`, 1},
		"another session's update":   {acpOtherSession, 1},
		"update without a session":   {`{"jsonrpc":"2.0","method":"session/update","params":{}}`, 1},
		"update without params":      {`{"jsonrpc":"2.0","method":"session/update"}`, 1},
		"permission without an id":   {`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + genericACPSession + `"}}`, 1},
		"unadvertised quota update":  {acpQuotaUpdate, 1},
		"scalar params":              {`{"jsonrpc":"2.0","method":"auth/status_update","params":"example"}`, 1},
		"method that is not text":    {`{"jsonrpc":"2.0","method":7,"params":{}}`, 1},
		"empty method":               {`{"jsonrpc":"2.0","method":"","params":{}}`, 1},
		"notification with a result": {`{"jsonrpc":"2.0","method":"auth/status_update","params":{},"result":{}}`, 1},
		"wrong protocol":             {`{"jsonrpc":"1.0","method":"auth/status_update","params":{}}`, 1},
		"duplicate key":              {`{"jsonrpc":"2.0","method":"auth/status_update","method":"auth/status_update","params":{}}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			obs, _, _ := runGenericACPPush(t, "during-prompt", tc.frame, tc.count)
			if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
				t.Fatalf("obs = %+v, want Error/unknown", obs)
			}
		})
	}
}

func TestGenericACPRunnerBoundsIgnoredNotificationsOnlyDuringSetup(t *testing.T) {
	over := acpIgnoredNotificationLimit + 1
	for at, want := range map[string]decide.State{"after-initialize": decide.Error, "during-prompt": decide.Idle} {
		t.Run(at, func(t *testing.T) {
			obs, methods, _ := runGenericACPPush(t, at, acpAuthUpdate, over)
			if obs.State != want {
				t.Fatalf("obs = %+v, want %s", obs, want)
			}
			if want == decide.Error && (obs.ErrorClass != decide.ErrUnknown || slices.Contains(methods, "session/prompt")) {
				t.Fatalf("setup flood: %+v, agent received %v", obs, methods)
			}
		})
	}
}

func TestACPNotificationCountsApplyOnlyDuringSetup(t *testing.T) {
	for name, tc := range map[string]struct {
		frame string
		limit int
	}{
		"ignored": {acpAuthUpdate, acpIgnoredNotificationLimit},
		"quota":   {acpQuotaUpdate, antigravityACPQuotaUpdateLimit},
	} {
		t.Run(name+"/setup", func(t *testing.T) {
			g := acpQuotaGate(t, acpQuotaInitResponse)
			for i := 0; i < tc.limit; i++ {
				acpTestReceive(t, g, tc.frame)
			}
			if _, err := g.Receive([]byte(tc.frame)); err == nil || !g.Outcome().Failed {
				t.Fatal("setup notifications past the bound accepted")
			}
		})
		t.Run(name+"/prompt", func(t *testing.T) {
			g := acpQuotaGate(t, acpQuotaInitResponse)
			for i := 0; i < tc.limit; i++ {
				acpTestReceive(t, g, tc.frame)
			}
			acpQuotaOpenAndPrompt(t, g)
			for i := 0; i < 4*tc.limit; i++ {
				acpTestReceive(t, g, tc.frame)
			}
			acpTestReceive(t, g, acpResult("end_turn"))
			if out := g.End(); out.Failed || !out.TurnReturned {
				t.Fatalf("a long healthy turn failed: %+v", out)
			}
		})
		t.Run(name+"/cancel drain", func(t *testing.T) {
			g := acpQuotaGate(t, acpQuotaInitResponse)
			acpQuotaOpenAndPrompt(t, g)
			acpTestReceive(t, g, acpPermission(`1`, acpFixtureSession))
			for i := 0; i < antigravityACPCancelFrameLimit; i++ {
				acpTestReceive(t, g, tc.frame)
			}
			if _, err := g.Receive([]byte(tc.frame)); err == nil || !g.Outcome().NeedsUser {
				t.Fatal("cancel drain unbounded or hold lost")
			}
		})
	}
	t.Run("oversized during the prompt", func(t *testing.T) {
		g := acpTestGate(t, "")
		oversized := strings.Replace(acpAuthUpdate, "Fictional plan", strings.Repeat("x", antigravityACPFrameLimit), 1)
		if _, err := g.Receive([]byte(oversized)); err == nil || !g.Outcome().Failed {
			t.Fatal("oversized notification accepted")
		}
	})
}

func TestACPIgnoredNotificationsDecideNothing(t *testing.T) {
	plain, noisy := acpTestGate(t, ""), acpTestGate(t, "")
	for _, frame := range []string{acpAuthUpdate, acpPrivateAuthUpdate, `{"jsonrpc":"2.0","method":"_com.example/model","params":{"configOptions":[{"id":"model","currentValue":"another-model"}]}}`} {
		if frames := acpTestReceive(t, noisy, frame); len(frames) != 0 {
			t.Fatalf("answered a notification: %q", frames)
		}
	}
	if !reflect.DeepEqual(plain.Outcome(), noisy.Outcome()) || plain.phase != noisy.phase || plain.model != noisy.model {
		t.Fatalf("an ignored notification changed the turn: %+v, want %+v", noisy.Outcome(), plain.Outcome())
	}
	acpTestReceive(t, noisy, acpPermission(`1`, acpFixtureSession))
	acpTestReceive(t, noisy, acpAuthUpdate)
	if out := noisy.Outcome(); !out.NeedsUser {
		t.Fatalf("an ignored notification cleared a permission hold: %+v", out)
	}
}

func TestGrokACPGateIgnoresAnAuthStatusUpdate(t *testing.T) {
	opened := grokOpened(grokSession, "grok-example")
	for _, frame := range []string{acpAuthUpdate, acpPrivateAuthUpdate} {
		got, err, _ := grokExchange(t, "", GrokACPSettings{}, frame, grokInit, frame, opened, frame, grokPromptOK)
		if err != nil || !got.TurnReturned || got.SignInNeeded {
			t.Fatalf("an auth notification changed the turn: %+v %v", got, err)
		}
	}
}
