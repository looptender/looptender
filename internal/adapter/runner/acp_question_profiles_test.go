package runner

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func genericQuestionGate(t *testing.T, prompt bool) *AntigravityACPGate {
	t.Helper()
	g, err := NewGenericACPGate("")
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
	acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"`+acpFixtureSession+`"}}`)
	if prompt {
		if _, err := g.Prompt("fictional task"); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func TestGenericACPGateHoldsOnATypedQuestion(t *testing.T) {
	g := genericQuestionGate(t, true)
	frames := acpTestReceive(t, g, acpQuestion(`7`, acpFixtureSession, "form"))
	if len(frames) != 2 || !strings.Contains(string(frames[0]), `"session/cancel"`) || !strings.Contains(string(frames[1]), `"id":7`) || !strings.Contains(string(frames[1]), `"result":{"action":"cancel"}`) {
		t.Fatalf("frames: %q", frames)
	}
	permission := acpTestReceive(t, g, acpPermission(`9`, acpFixtureSession))
	if len(permission) != 1 || !strings.Contains(string(permission[0]), `{"outcome":{"outcome":"cancelled"}}`) {
		t.Fatalf("permission after a question: %q", permission)
	}
	acpTestReceive(t, g, acpResult("cancelled"))
	if got := g.End(); !got.NeedsUser || got.TurnReturned || got.Failed {
		t.Fatalf("outcome: %+v", got)
	}
}

func TestGenericACPGateFailsClosedOnOtherQuestions(t *testing.T) {
	for name, tc := range map[string]struct {
		frame  string
		prompt bool
	}{
		"url mode":        {acpQuestion(`1`, acpFixtureSession, "url"), true},
		"no mode":         {fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"elicitation/create","params":{"sessionId":%q}}`, acpFixtureSession), true},
		"no session":      {`{"jsonrpc":"2.0","id":1,"method":"elicitation/create","params":{"requestId":"request-example","mode":"form"}}`, true},
		"another session": {acpQuestion(`1`, "other-session", "form"), true},
		"null request id": {acpQuestion(`null`, acpFixtureSession, "form"), true},
		"before a prompt": {acpQuestion(`1`, acpFixtureSession, "form"), false},
	} {
		t.Run(name, func(t *testing.T) {
			g := genericQuestionGate(t, tc.prompt)
			if out, err := g.Receive([]byte(tc.frame)); err == nil || len(out) != 0 {
				t.Fatalf("accepted: %q %v", out, err)
			}
			if got := g.Outcome(); !got.Failed || got.TurnReturned || got.NeedsUser {
				t.Fatalf("not failed closed: %+v", got)
			}
		})
	}
}

func TestGenericAndGrokACPExchangesSaveTheHoldBeforeAnsweringAQuestion(t *testing.T) {
	for name, run := range map[string]func(*acpExchangeWriter, func(context.Context, AntigravityACPCheckpoint) error) (bool, bool, error){
		"generic": func(w *acpExchangeWriter, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (bool, bool, error) {
			stream := strings.Join([]string{acpInitResponse, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"` + acpFixtureSession + `"}}`, acpQuestion(`1`, acpFixtureSession, "form"), acpResult("cancelled")}, "\n") + "\n"
			out, err := ExchangeGenericACP(context.Background(), strings.NewReader(stream), w, "", t.TempDir(), "fictional task", checkpoint)
			return out.NeedsUser, out.TurnReturned || out.Failed, err
		},
		"grok": func(w *acpExchangeWriter, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (bool, bool, error) {
			stream := strings.Join([]string{grokInit, grokSetup, grokOpened(grokSession, "grok-example"), acpQuestion(`1`, grokSession, "form"), acpResult("cancelled")}, "\n") + "\n"
			out, err := ExchangeGrokACP(context.Background(), strings.NewReader(stream), w, "", t.TempDir(), "fictional task", GrokACPSettings{Latch: func() error { return nil }}, checkpoint)
			return out.NeedsUser, out.TurnReturned || out.Failed, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			saved := false
			w := &acpExchangeWriter{}
			w.before = func(p []byte) {
				if (strings.Contains(string(p), `"session/cancel"`) || strings.Contains(string(p), `"action"`)) && !saved {
					t.Errorf("wrote %s before the hold was saved", p)
				}
			}
			needsUser, wrong, err := run(w, func(_ context.Context, c AntigravityACPCheckpoint) error {
				if c.NeedsUser {
					saved = true
				}
				return nil
			})
			if err != nil || !saved || !needsUser || wrong {
				t.Fatalf("needsUser=%v wrong=%v err=%v saved=%v writes=%q", needsUser, wrong, err, saved, w.frames)
			}
			last := string(w.frames[len(w.frames)-1])
			if !strings.Contains(last, `"result":{"action":"cancel"}`) || strings.Contains(last, "accept") || strings.Contains(last, "decline") {
				t.Fatalf("reply: %s", last)
			}
		})
	}
}

func TestGenericACPRunnerHoldsOnATypedQuestion(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	log := filepath.Join(root, "turn1.jsonl")
	a := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "question",
		"KEEPGOING_TEST_RESULT":      log,
	})
	if err := a.Send(context.Background(), "fictional task", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if obs := waitGenericACPSettled(t, a); !obs.DeferredInteraction || obs.State != decide.Error {
		t.Fatalf("obs = %+v, want DeferredInteraction", obs)
	}
	cancels, reply := 0, ""
	for _, e := range readGenericACPLog(t, log) {
		if e["method"] == "session/cancel" {
			cancels++
		}
		if r, ok := e["questionReply"].(string); ok {
			reply = r
		}
	}
	if cancels != 1 || reply != `{"action":"cancel"}` {
		t.Fatalf("cancels=%d reply=%q", cancels, reply)
	}
	restarted := newGenericACPTestRunner(t, targetDir, root, map[string]string{"KEEPGOING_GENERIC_ACP_MODE": "ok"})
	if obs, err := restarted.Observe(context.Background()); err != nil || !obs.DeferredInteraction {
		t.Fatalf("after restart: %+v %v", obs, err)
	}
	if err := restarted.Send(context.Background(), "should refuse", adapter.ModeAuto); err == nil {
		t.Fatal("Send succeeded while the question hold was unadopted")
	}
	if err := restarted.AdoptInteraction(context.Background()); err != nil {
		t.Fatal(err)
	}
	if obs, err := restarted.Observe(context.Background()); err != nil || obs.DeferredInteraction {
		t.Fatalf("after adopt: %+v %v", obs, err)
	}
}

func grokQuestion(method, id, session string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":%q,"params":{"sessionId":%q,"toolCallId":"call-example","questions":[{"question":"fictional private question","options":[{"label":"Red"},{"label":"Blue"}],"multiSelect":false}],"mode":"default"}}`, id, method, session)
}

func TestGrokACPHoldsOnItsOwnQuestionAndPlanApproval(t *testing.T) {
	for _, method := range []string{"_x.ai/ask_user_question", "_x.ai/exit_plan_mode"} {
		t.Run(method, func(t *testing.T) {
			saved := false
			w := &acpExchangeWriter{}
			stream := strings.Join([]string{grokInit, grokSetup, grokOpened(grokSession, "grok-example"), grokQuestion(method, `0`, grokSession), acpResult("cancelled")}, "\n") + "\n"
			checkpoint := func(_ context.Context, c AntigravityACPCheckpoint) error {
				if c.NeedsUser {
					if strings.Contains(string(bytes.Join(w.frames, nil)), "session/cancel") {
						t.Error("the question was answered before the hold was saved")
					}
					saved = true
				}
				return nil
			}
			out, err := ExchangeGrokACP(context.Background(), strings.NewReader(stream), w, "", t.TempDir(), "fictional task", GrokACPSettings{}, checkpoint)
			if err != nil || !saved || !out.NeedsUser || out.TurnReturned || out.Failed {
				t.Fatalf("out = %+v, saved = %v, err = %v", out, saved, err)
			}
			sent := string(bytes.Join(w.frames, nil))
			if strings.Index(sent, `"session/cancel"`) < 0 || strings.Index(sent, `"session/cancel"`) > strings.Index(sent, `{"id":0,"jsonrpc":"2.0","result":{"outcome":"cancelled"}}`) || strings.Contains(sent, "fictional private question") {
				t.Fatalf("sent = %s", sent)
			}
		})
	}
}

func TestGrokACPFailsClosedOnAMalformedQuestion(t *testing.T) {
	opened := grokOpened(grokSession, "grok-example")
	good := grokQuestion("_x.ai/ask_user_question", `1`, grokSession)
	for name, frames := range map[string][]string{
		"another session":    {grokInit, opened, grokQuestion("_x.ai/ask_user_question", `1`, "other-session")},
		"null request id":    {grokInit, opened, grokQuestion("_x.ai/ask_user_question", `null`, grokSession)},
		"no tool call":       {grokInit, opened, strings.Replace(good, `"toolCallId":"call-example",`, "", 1)},
		"before a prompt":    {grokInit, good, opened},
		"an unknown request": {grokInit, opened, grokQuestion("_x.ai/other_question", `1`, grokSession)},
	} {
		t.Run(name, func(t *testing.T) {
			out, err, sent := grokExchange(t, "", GrokACPSettings{}, frames...)
			if err == nil || !out.Failed || out.NeedsUser || strings.Contains(sent, "session/cancel") {
				t.Fatalf("out = %+v, err = %v, sent = %s", out, err, sent)
			}
		})
	}
}
