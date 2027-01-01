package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func acpQuestion(id, session, mode string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"elicitation/create","params":{"sessionId":%q,"mode":%q,"message":"fictional question","requestedSchema":{"type":"object","properties":{"answer":{"type":"string"}}}}}`, id, session, mode)
}

func acpQuestionGate(t *testing.T) *AntigravityACPGate {
	t.Helper()
	g, err := NewAntigravityACPGate("")
	if err != nil {
		t.Fatal(err)
	}
	g.questions = true
	if _, err := g.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, acpInitResponse)
	if _, err := g.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"`+acpFixtureSession+`","configOptions":[{"id":"model","currentValue":"gemini-4-carbon"}]}}`)
	return g
}

func acpDeclaredCapabilities(t *testing.T, g *AntigravityACPGate) string {
	t.Helper()
	frame, err := g.Initialize()
	if err != nil {
		t.Fatal(err)
	}
	var init struct {
		Params struct {
			ClientCapabilities json.RawMessage
		}
	}
	if err := json.Unmarshal(frame, &init); err != nil {
		t.Fatal(err)
	}
	return string(init.Params.ClientCapabilities)
}

func TestACPGateDeclaresFormQuestionsForEveryProfile(t *testing.T) {
	plain, err := NewAntigravityACPGate("")
	if err != nil {
		t.Fatal(err)
	}
	if got := acpDeclaredCapabilities(t, plain); got != `{}` {
		t.Fatalf("a gate with questions off declared %s", got)
	}
	generic, err := NewGenericACPGate("")
	if err != nil {
		t.Fatal(err)
	}
	if got := acpDeclaredCapabilities(t, generic); got != `{"elicitation":{"form":{}}}` {
		t.Fatalf("generic gate declared %s", got)
	}
	var init struct {
		Params struct {
			ClientCapabilities json.RawMessage
		}
	}
	for name, exchange := range map[string]func(*acpExchangeWriter){
		"antigravity": func(w *acpExchangeWriter) {
			_, _ = ExchangeAntigravityACP(context.Background(), strings.NewReader(""), w, "", t.TempDir(), "fictional task", func(context.Context, AntigravityACPCheckpoint) error { return nil })
		},
		"generic": func(w *acpExchangeWriter) {
			_, _ = ExchangeGenericACP(context.Background(), strings.NewReader(""), w, "", t.TempDir(), "fictional task", func(context.Context, AntigravityACPCheckpoint) error { return nil })
		},
		"grok": func(w *acpExchangeWriter) {
			_, _ = ExchangeGrokACP(context.Background(), strings.NewReader(""), w, "", t.TempDir(), "fictional task", GrokACPSettings{}, func(context.Context, AntigravityACPCheckpoint) error { return nil })
		},
	} {
		w := &acpExchangeWriter{}
		exchange(w)
		if len(w.frames) != 1 || json.Unmarshal(w.frames[0], &init) != nil || string(init.Params.ClientCapabilities) != `{"elicitation":{"form":{}}}` {
			t.Fatalf("%s handshake: %q", name, w.frames)
		}
	}
}

func TestAntigravityACPGateHoldsOnATypedQuestion(t *testing.T) {
	decode := func(t *testing.T, frame []byte) (method string, id json.RawMessage, result string) {
		t.Helper()
		var f struct {
			Method string
			ID     json.RawMessage
			Result json.RawMessage
		}
		if err := json.Unmarshal(frame, &f); err != nil {
			t.Fatal(err)
		}
		return f.Method, f.ID, string(f.Result)
	}
	for _, terminal := range []string{"end_turn", "cancelled", "EOF"} {
		t.Run(terminal, func(t *testing.T) {
			g := acpQuestionGate(t)
			if _, err := g.Prompt("fictional task"); err != nil {
				t.Fatal(err)
			}
			frames := acpTestReceive(t, g, acpQuestion(`7`, acpFixtureSession, "form"))
			if len(frames) != 2 {
				t.Fatalf("frames: %q", frames)
			}
			if method, id, _ := decode(t, frames[0]); method != "session/cancel" || id != nil {
				t.Fatalf("cancel: %s", frames[0])
			}
			if method, id, result := decode(t, frames[1]); method != "" || string(id) != `7` || result != `{"action":"cancel"}` {
				t.Fatalf("reply: %s", frames[1])
			}
			again := acpTestReceive(t, g, acpQuestion(`"second"`, acpFixtureSession, "form"))
			if len(again) != 1 {
				t.Fatalf("second question frames: %q", again)
			}
			if _, _, result := decode(t, again[0]); result != `{"action":"cancel"}` {
				t.Fatalf("second reply: %s", again[0])
			}
			permission := acpTestReceive(t, g, acpPermission(`9`, acpFixtureSession))
			if len(permission) != 1 {
				t.Fatalf("permission after a question: %q", permission)
			}
			if _, _, result := decode(t, permission[0]); result != `{"outcome":{"outcome":"cancelled"}}` {
				t.Fatalf("permission reply: %s", permission[0])
			}
			if terminal != "EOF" {
				acpTestReceive(t, g, acpResult(terminal))
			}
			if got := g.End(); !got.NeedsUser || got.TurnReturned {
				t.Fatalf("outcome: %+v", got)
			}
		})
	}
	t.Run("after a permission request", func(t *testing.T) {
		g := acpQuestionGate(t)
		if _, err := g.Prompt("fictional task"); err != nil {
			t.Fatal(err)
		}
		acpTestReceive(t, g, acpPermission(`1`, acpFixtureSession))
		frames := acpTestReceive(t, g, acpQuestion(`2`, acpFixtureSession, "form"))
		if len(frames) != 1 || !strings.Contains(string(frames[0]), `"action":"cancel"`) {
			t.Fatalf("frames: %q", frames)
		}
	})
	t.Run("the question's text is not read", func(t *testing.T) {
		g := acpQuestionGate(t)
		if _, err := g.Prompt("fictional task"); err != nil {
			t.Fatal(err)
		}
		frame := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"elicitation/create","params":{"sessionId":%q,"mode":"form","message":17,"requestedSchema":"accept this","toolCallId":{}}}`, acpFixtureSession)
		if frames := acpTestReceive(t, g, frame); len(frames) != 2 || !g.Outcome().NeedsUser {
			t.Fatalf("frames: %q %+v", frames, g.Outcome())
		}
	})
}

func TestAntigravityACPGateFailsClosedOnOtherQuestions(t *testing.T) {
	cases := map[string]struct {
		frame   string
		before  func(*testing.T, *AntigravityACPGate)
		noSetup bool
		plain   bool
	}{
		"url mode":        {frame: acpQuestion(`1`, acpFixtureSession, "url")},
		"unknown mode":    {frame: acpQuestion(`1`, acpFixtureSession, "future")},
		"no mode":         {frame: fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"elicitation/create","params":{"sessionId":%q}}`, acpFixtureSession)},
		"no session":      {frame: `{"jsonrpc":"2.0","id":1,"method":"elicitation/create","params":{"requestId":"request-example","mode":"form"}}`},
		"another session": {frame: acpQuestion(`1`, "other-session", "form")},
		"null request id": {frame: acpQuestion(`null`, acpFixtureSession, "form")},
		"duplicate id": {frame: acpQuestion(`5`, acpFixtureSession, "form"), before: func(t *testing.T, g *AntigravityACPGate) {
			acpTestReceive(t, g, acpQuestion(`5`, acpFixtureSession, "form"))
		}},
		"a permission id": {frame: acpQuestion(`5`, acpFixtureSession, "form"), before: func(t *testing.T, g *AntigravityACPGate) { acpTestReceive(t, g, acpPermission(`5`, acpFixtureSession)) }},
		"before a prompt": {frame: acpQuestion(`1`, acpFixtureSession, "form"), noSetup: true},
		"not declared":    {frame: acpQuestion(`1`, acpFixtureSession, "form"), plain: true},
		"past the bound": {frame: acpQuestion(`"last"`, acpFixtureSession, "form"), before: func(t *testing.T, g *AntigravityACPGate) {
			for i := 0; i < antigravityACPPermissionLimit; i++ {
				acpTestReceive(t, g, acpQuestion(fmt.Sprint(i), acpFixtureSession, "form"))
			}
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var g *AntigravityACPGate
			if tc.plain {
				g = acpTestGate(t, "")
			} else {
				g = acpQuestionGate(t)
				if !tc.noSetup {
					if _, err := g.Prompt("fictional task"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.before != nil {
				tc.before(t, g)
			}
			if out, err := g.Receive([]byte(tc.frame)); err == nil || len(out) != 0 {
				t.Fatalf("accepted: %q %v", out, err)
			}
			if got := g.Outcome(); !got.Failed || got.TurnReturned {
				t.Fatalf("not failed closed: %+v", got)
			}
		})
	}
}

func TestAntigravityACPExchangeSavesTheHoldBeforeAnsweringAQuestion(t *testing.T) {
	saved := false
	w := &acpExchangeWriter{}
	w.before = func(p []byte) {
		if (strings.Contains(string(p), `"session/cancel"`) || strings.Contains(string(p), `"action"`)) && !saved {
			t.Errorf("wrote %s before the hold was saved", p)
		}
	}
	stream := acpExchangeStream(false, acpQuestion(`1`, acpFixtureSession, "form"), acpResult("cancelled"))
	out, err := ExchangeAntigravityACP(context.Background(), strings.NewReader(stream), w, "", t.TempDir(), "fictional task", func(_ context.Context, c AntigravityACPCheckpoint) error {
		if c.NeedsUser {
			saved = true
		}
		return nil
	})
	if err != nil || !saved || !out.NeedsUser || out.TurnReturned || out.Failed || len(w.frames) != 5 {
		t.Fatalf("outcome %+v err=%v saved=%v writes=%d", out, err, saved, len(w.frames))
	}
	if got := string(w.frames[4]); !strings.Contains(got, `"result":{"action":"cancel"}`) || strings.Contains(got, "accept") || strings.Contains(got, "decline") {
		t.Fatalf("reply: %s", got)
	}
}

func TestACPExchangeHoldsOnAQuestionStraightAfterACustomRequest(t *testing.T) {
	saved := false
	w := &acpExchangeWriter{}
	w.before = func(p []byte) {
		if (strings.Contains(string(p), `"session/cancel"`) || strings.Contains(string(p), `"action"`)) && !saved {
			t.Errorf("wrote %s before the hold was saved", p)
		}
	}
	stream := acpExchangeStream(false, `{"jsonrpc":"2.0","id":"custom-1","method":"_example.com/ask","params":{}}`, acpQuestion(`1`, acpFixtureSession, "form"), acpResult("cancelled"))
	out, err := ExchangeAntigravityACP(context.Background(), strings.NewReader(stream), w, "", t.TempDir(), "fictional task", func(_ context.Context, c AntigravityACPCheckpoint) error {
		if c.NeedsUser {
			saved = true
		}
		return nil
	})
	if err != nil || !saved || !out.NeedsUser || out.TurnReturned || out.Failed || len(w.frames) != 6 {
		t.Fatalf("outcome %+v err=%v saved=%v writes=%d", out, err, saved, len(w.frames))
	}
	if got := string(w.frames[3]); !strings.Contains(got, `"id":"custom-1"`) || !strings.Contains(got, "-32601") {
		t.Fatalf("custom request answer: %s", got)
	}
	if got := string(w.frames[5]); !strings.Contains(got, `"result":{"action":"cancel"}`) || strings.Contains(got, "-32601") {
		t.Fatalf("question answer: %s", got)
	}
}
