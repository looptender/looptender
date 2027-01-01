package supervise

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const superviseAGYSession = "session-example/supervise-1"

func runSuperviseAntigravityStandIn() {
	fixtureDir := os.Getenv("KEEPGOING_SUPERVISE_AGY_DIR")
	modeBytes, _ := os.ReadFile(filepath.Join(fixtureDir, "mode"))
	mode := strings.TrimSpace(string(modeBytes))

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 2<<20)
	writeFrame := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	appendLog := func(entry map[string]any) {
		b, _ := json.Marshal(entry)
		f, err := os.OpenFile(filepath.Join(fixtureDir, "log.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}

	_, authErr := os.Stat(filepath.Join(fixtureDir, "auth-methods"))
	needsAuth, authenticated := authErr == nil, false
	for sc.Scan() {
		var msg struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "session/load":
			appendLog(map[string]any{"op": "session/load"})
			code := -32002
			if mode == "unopenable" {
				code = -32603
			}
			writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": code, "message": "fictional usage limit reached 429"}})
		case "initialize":
			result := map[string]any{
				"protocolVersion": 1,
				"agentCapabilities": map[string]any{
					"sessionCapabilities": map[string]any{
						"resume": map[string]any{},
					},
				},
			}
			if mode == "quota_exceeded" || mode == "quota_far" {
				result["agentCapabilities"].(map[string]any)["quota"] = map[string]any{}
			}
			if mode == "lost" || mode == "unopenable" {
				result["agentCapabilities"].(map[string]any)["loadSession"] = true
			}
			if needsAuth {
				result["authMethods"] = []any{map[string]any{"id": "example.com", "name": "Example sign-in"}}
			}
			writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		case "authenticate":
			var p struct {
				MethodID string `json:"methodId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendLog(map[string]any{"op": "authenticate", "methodId": p.MethodID})
			authenticated = true
			writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/new":
			if needsAuth && !authenticated {
				appendLog(map[string]any{"op": "session/new refused"})
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			appendLog(map[string]any{"op": "session/new"})
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"sessionId": superviseAGYSession, "configOptions": []any{map[string]any{"id": "model", "currentValue": "gemini-4-carbon"}}},
			})
		case "session/resume":
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendLog(map[string]any{"op": "session/resume", "sessionId": p.SessionID})
			if mode == "lost" || mode == "unopenable" {
				writeFrame(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32603, "message": "fictional usage limit reached 429"}})
				continue
			}
			writeFrame(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"configOptions": []any{map[string]any{"id": "model", "currentValue": "gemini-4-carbon"}}},
			})
		case "session/prompt":
			appendLog(map[string]any{"op": "session/prompt", "mode": mode})
			if f, err := os.OpenFile(filepath.Join(fixtureDir, "prompts.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
				_, _ = f.Write(append(append([]byte(nil), msg.Params...), '\n'))
				_ = f.Close()
			}
			switch mode {
			case "ok":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
				return
			case "permission":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": superviseAGYSession,
						"toolCall":  map[string]any{"toolCallId": "tc-1"},
						"options": []map[string]any{
							{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
						},
					},
				})
				for sc.Scan() {
					var next struct {
						ID     any    `json:"id"`
						Method string `json:"method"`
					}
					_ = json.Unmarshal(sc.Bytes(), &next)
					if next.ID == "perm-1" {
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      msg.ID,
							"result":  map[string]any{"stopReason": "cancelled"},
						})
						return
					}
				}
				return
			case "question", "question_url":
				form := "form"
				if mode == "question_url" {
					form = "url"
				}
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      "question-1",
					"method":  "elicitation/create",
					"params": map[string]any{
						"sessionId": superviseAGYSession,
						"mode":      form,
						"message":   "fictional question",
					},
				})
				for sc.Scan() {
					var next struct {
						ID     any `json:"id"`
						Result struct {
							Action string `json:"action"`
						} `json:"result"`
					}
					_ = json.Unmarshal(sc.Bytes(), &next)
					if next.ID == "question-1" {
						appendLog(map[string]any{"op": "question-reply", "action": next.Result.Action})
						writeFrame(map[string]any{
							"jsonrpc": "2.0",
							"id":      msg.ID,
							"result":  map[string]any{"stopReason": "end_turn"},
						})
						return
					}
				}
				return
			case "prompt_error":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32603, "message": "fictional quota exhausted"},
				})
				return
			case "quota_exceeded":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32003, "message": "fictional quota exceeded", "data": map[string]any{"poolId": "plan", "meterId": "five_hour", "resetsAt": time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)}},
				})
				return
			case "quota_far":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32003, "message": "fictional quota exceeded", "data": map[string]any{"resetsAt": "9999-12-31T23:59:59Z"}},
				})
				return
			case "private_32003":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32003, "message": "fictional account suspended", "data": map[string]any{"resetsAt": time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)}},
				})
				return
			case "signed_out":
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32000, "message": "fictional usage limit reached 429"},
				})
				return
			case "refusal_prose":
				_, _ = os.Stderr.WriteString("rate limit 429 quota exceeded retry after 60s\n")
				writeFrame(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"stopReason": "refusal"},
				})
				os.Exit(1)
			case "hang":
				_ = os.WriteFile(filepath.Join(fixtureDir, "hanging"), []byte("1"), 0o600)
				time.Sleep(30 * time.Second)
				return
			}
		}
	}
}

type agySuperviseWorld struct {
	*world
	fixtureDir string
	targetDir  string
	workDir    string
	usage      []runner.AntigravityUsageBucket
}

func newAGYSuperviseWorld(t *testing.T, withFallback bool) *agySuperviseWorld {
	t.Helper()
	w := newWorld(t, true, withFallback)
	root := t.TempDir()
	fixtureDir := filepath.Join(root, "fixture")
	workDir := filepath.Join(root, "work")
	for _, d := range []string{fixtureDir, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a := &agySuperviseWorld{
		world:      w,
		fixtureDir: fixtureDir,
		targetDir:  filepath.Join(w.dir, "targets", "primary"),
		workDir:    workDir,
	}
	t.Cleanup(func() {
		if err := a.newRunner(t).Stop(context.Background()); err != nil {
			t.Errorf("stop fixture worker: %v", err)
		}
		a.waitNotRunning(t)
	})
	return a
}

func (a *agySuperviseWorld) setMode(t *testing.T, mode string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.fixtureDir, "mode"), []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (a *agySuperviseWorld) newRunner(t *testing.T) *runner.Antigravity {
	t.Helper()
	return a.runnerAt(t, a.targetDir)
}

func (a *agySuperviseWorld) runnerAt(t *testing.T, targetDir string) *runner.Antigravity {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return runner.NewAntigravity(runner.AntigravityConfig{
		Command:          []string{self},
		Workdir:          a.workDir,
		Model:            "gemini-4-carbon",
		HandshakeTimeout: 10 * time.Second,
		ExitTimeout:      5 * time.Second,
		CancelTimeout:    5 * time.Second,
		WriteTimeout:     5 * time.Second,
		Env: map[string]string{
			"KEEPGOING_SUPERVISE_AGY_HELPER": "1",
			"KEEPGOING_SUPERVISE_AGY_DIR":    a.fixtureDir,
			"GORACE":                         "atexit_sleep_ms=0",
		},
		ReadUsage: func(context.Context) ([]runner.AntigravityUsageBucket, error) {
			if a.usage == nil {
				return nil, errors.New("fictional usage reading unavailable")
			}
			return a.usage, nil
		},
	}, targetDir)
}

func (a *agySuperviseWorld) tick(t *testing.T, at time.Time) (Result, error) {
	t.Helper()
	opts := a.opts(at)
	opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
		if target == "primary" {
			return a.newRunner(t), nil
		}
		return a.world.opts(at).NewAdapter(ag, stateDir, target)
	}
	return Tick(context.Background(), a.cfg, opts)
}

func (a *agySuperviseWorld) waitNotRunning(t *testing.T) decide.Observation {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		obs, err := a.newRunner(t).Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State != decide.Active {
			return obs
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("antigravity worker did not exit in time")
	return decide.Observation{}
}

func (a *agySuperviseWorld) readLog(t *testing.T) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(a.fixtureDir, "log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestAntigravityRunnerSuperviseTwoTurnsExactResume(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "ok")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	res1, err := w.tick(t, t0)
	if err != nil || res1.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res1, err)
	}
	obs1 := w.waitNotRunning(t)
	if obs1.State != decide.Idle || obs1.ErrorClass != decide.ErrNone {
		t.Fatalf("after turn 1: obs=%+v", obs1)
	}

	res2, err := w.tick(t, t0.Add(10*time.Minute))
	if err != nil || res2.Action != string(decide.Wake) {
		t.Fatalf("tick 2: res=%+v err=%v", res2, err)
	}
	obs2 := w.waitNotRunning(t)
	if obs2.State != decide.Idle || obs2.ErrorClass != decide.ErrNone {
		t.Fatalf("after turn 2: obs=%+v", obs2)
	}

	entries := w.readLog(t)
	var ops []string
	var loadedSession string
	for _, e := range entries {
		op, _ := e["op"].(string)
		ops = append(ops, op)
		if op == "session/resume" {
			loadedSession, _ = e["sessionId"].(string)
		}
	}
	wantOps := "session/new,session/prompt,session/resume,session/prompt"
	if got := strings.Join(ops, ","); got != wantOps {
		t.Fatalf("ops=%q want %q", got, wantOps)
	}
	if loadedSession != superviseAGYSession {
		t.Fatalf("resumed session=%q want %q", loadedSession, superviseAGYSession)
	}
}

func TestAntigravityGoalCopyIsTiedToTheSavedConversation(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "ok")
	w.cfg.Loop.PromptGoal, w.cfg.Loop.PromptGoalOnChange = true, true
	spec := control.GoalSpec{Title: "fictional-goal-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	sends := 0
	send := func(wantForm, wantConversation string) {
		t.Helper()
		if res, err := w.tick(t, at.Add(time.Duration(sends)*10*time.Minute)); err != nil || res.Action != string(decide.Wake) {
			t.Fatalf("tick %d: res=%+v err=%v", sends+1, res, err)
		}
		sends++
		w.waitNotRunning(t)
		st, err := state.Load(w.dir)
		if err != nil || st.LastPromptSend == nil || st.LastPromptSend.GoalForm != wantForm {
			t.Fatalf("send %d: %+v err=%v, want goal form %s", sends, st.LastPromptSend, err, wantForm)
		}
		if st.GoalCopy == nil || st.GoalCopy.Conversation != wantConversation {
			t.Fatalf("send %d: goal copy=%+v, want conversation %q", sends, st.GoalCopy, wantConversation)
		}
	}
	saved := prompt.ConversationHash(superviseAGYSession)
	send(prompt.GoalFull, "")
	send(prompt.GoalShort, saved)
	send(prompt.GoalShort, saved)
	if had, err := w.newRunner(t).ResetSession(); !had || err != nil {
		t.Fatalf("reset: had=%v err=%v", had, err)
	}
	if key, known := w.newRunner(t).ConversationKey(); key != "" || !known {
		t.Fatalf("no saved conversation: key=%q known=%v", key, known)
	}
	send(prompt.GoalFull, "")
	send(prompt.GoalShort, saved)
	var opened []string
	for _, e := range w.readLog(t) {
		if op, _ := e["op"].(string); op == "session/new" || op == "session/resume" {
			opened = append(opened, op)
		}
	}
	if got, want := strings.Join(opened, ","), "session/new,session/resume,session/resume,session/new,session/resume"; got != want {
		t.Fatalf("sessions opened=%q want %q", got, want)
	}
}

func TestAntigravityRunnerSupervisePermissionHoldAndResume(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "permission")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	res1, err := w.tick(t, t0)
	if err != nil || res1.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res1, err)
	}
	obs1 := w.waitNotRunning(t)
	if !obs1.DeferredInteraction {
		t.Fatalf("expected DeferredInteraction after permission request, got %+v", obs1)
	}

	res2, err := w.tick(t, t0.Add(10*time.Minute))
	if err != nil || res2.Action != string(decide.AwaitUser) || res2.Reason != decide.DeferredInteractionReason {
		t.Fatalf("tick 2: res=%+v err=%v", res2, err)
	}
	ctl, err := control.Load(w.dir)
	if err != nil || !ctl.AwaitingUser || ctl.Note != decide.DeferredInteractionReason {
		t.Fatalf("control after hold: %+v err=%v", ctl, err)
	}

	beforeCount := len(w.readLog(t))
	res3, err := w.tick(t, t0.Add(20*time.Minute))
	if err != nil || res3.Action != string(decide.None) {
		t.Fatalf("tick 3 while held: res=%+v err=%v", res3, err)
	}
	if got := len(w.readLog(t)); got != beforeCount {
		t.Fatalf("sent while held: log grew from %d to %d", beforeCount, got)
	}

	w.setMode(t, "ok")
	if _, err := control.Update(w.dir, func(f *control.File) { f.AwaitingUser = false }); err != nil {
		t.Fatal(err)
	}
	res4, err := w.tick(t, t0.Add(30*time.Minute))
	if err != nil || res4.Action != string(decide.Reprompt) {
		t.Fatalf("tick 4 after resume: res=%+v err=%v", res4, err)
	}
	obs4 := w.waitNotRunning(t)
	if obs4.State != decide.Idle || obs4.DeferredInteraction {
		t.Fatalf("after resumed turn: obs=%+v", obs4)
	}
}

func TestAntigravityTypedQuestionHoldsForAPersonAndDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "question")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	if res, err := w.tick(t, t0); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res, err)
	}
	if obs := w.waitNotRunning(t); !obs.DeferredInteraction || obs.State == decide.Idle {
		t.Fatalf("a question that ended with end_turn must not look returned: %+v", obs)
	}
	replies := 0
	for _, e := range w.readLog(t) {
		if e["op"] == "question-reply" {
			replies++
			if e["action"] != "cancel" {
				t.Fatalf("question answered with %v", e["action"])
			}
		}
	}
	if replies != 1 {
		t.Fatalf("question replies=%d", replies)
	}

	res2, err := w.tick(t, t0.Add(10*time.Minute))
	if err != nil || res2.Action != string(decide.AwaitUser) || res2.Reason != decide.DeferredInteractionReason || res2.Target != "primary" {
		t.Fatalf("tick 2: res=%+v err=%v", res2, err)
	}
	if ctl, err := control.Load(w.dir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("control after hold: %+v err=%v", ctl, err)
	}
	before := len(w.readLog(t))
	if res, err := w.tick(t, t0.Add(20*time.Minute)); err != nil || res.Action != string(decide.None) {
		t.Fatalf("tick 3 while held: res=%+v err=%v", res, err)
	}
	if got := len(w.readLog(t)); got != before {
		t.Fatalf("sent while held: log grew from %d to %d", before, got)
	}
	if fb := w.adapters["fallback"]; fb != nil && len(fb.sent) != 0 {
		t.Fatalf("fallback received %d sends after a question", len(fb.sent))
	}
}

func TestAntigravityQuestionItCannotHoldIsUnknownAndDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "question_url")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	if res, err := w.tick(t, t0); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res, err)
	}
	if obs := w.waitNotRunning(t); obs.ErrorClass != decide.ErrUnknown || obs.DeferredInteraction {
		t.Fatalf("after the turn: %+v", obs)
	}
	for i := 1; i <= 4; i++ {
		res, err := w.tick(t, t0.Add(time.Duration(i)*20*time.Minute))
		if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
			t.Fatalf("tick %d: res=%+v err=%v", i+1, res, err)
		}
		w.waitNotRunning(t)
	}
	for _, e := range w.readLog(t) {
		if e["op"] == "question-reply" {
			t.Fatalf("answered a question it does not support: %v", e)
		}
	}
	if fb := w.adapters["fallback"]; fb != nil && len(fb.sent) != 0 {
		t.Fatalf("fallback received %d sends", len(fb.sent))
	}
	if ctl, err := control.Load(w.dir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("after the re-prompts ran out the loop did not hold: %+v err=%v", ctl, err)
	}
}

func TestAntigravityRunnerSuperviseRefusalNeverFailsOver(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "refusal_prose")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	res1, err := w.tick(t, t0)
	if err != nil || res1.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res1, err)
	}
	obs1 := w.waitNotRunning(t)
	if obs1.ErrorClass != decide.ErrRefused {
		t.Fatalf("expected a refusal, got %+v", obs1)
	}

	res2, err := w.tick(t, t0.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("tick 2: err=%v", err)
	}
	if res2.Action == string(decide.Handoff) || res2.Target != "primary" {
		t.Fatalf("a refusal must never trigger failover: res=%+v", res2)
	}
	if obs := w.waitNotRunning(t); obs.ErrorClass != decide.ErrRefused {
		t.Fatalf("after retry: expected a refusal, got %+v", obs)
	}
	if fb := w.adapters["fallback"]; fb != nil && len(fb.sent) != 0 {
		t.Fatalf("fallback received %d sends after a refusal", len(fb.sent))
	}
}

func TestAntigravityRunnerSuperviseOwnedStop(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "hang")
	t0 := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	res1, err := w.tick(t, t0)
	if err != nil || res1.Action != string(decide.Wake) {
		t.Fatalf("tick 1: res=%+v err=%v", res1, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(w.fixtureDir, "hanging")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(w.fixtureDir, "hanging")); err != nil {
		t.Fatal(fmt.Errorf("stand-in did not reach hanging state: %w", err))
	}

	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	res2, err := w.tick(t, t0.Add(time.Minute))
	if err != nil || res2.Action != string(decide.Stop) {
		t.Fatalf("tick 2 stop: res=%+v err=%v", res2, err)
	}
	obs := w.waitNotRunning(t)
	if obs.State == decide.Active {
		t.Fatalf("expected runner stopped, got %+v", obs)
	}
}

func TestAntigravityFailedTurnAtASpentWindowDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	w.usage = []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0.2, Resets: reset}, {ID: "gemini-weekly", Remaining: 0.5, Resets: reset.Add(24 * time.Hour)}}
	w.setMode(t, "prompt_error")
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	w.usage = []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0, Resets: reset}, {ID: "gemini-weekly", Remaining: 0.5, Resets: reset.Add(24 * time.Hour)}}
	obs := w.waitNotRunning(t)
	if obs.ErrorClass != decide.ErrUnknown || !obs.ResetsAt.IsZero() || obs.Evidence.Code != "usage_limit_reached" {
		t.Fatalf("a spent window was read as a limit, or not shown: %+v", obs)
	}
	res, err := w.tick(t, at.Add(10*time.Minute))
	if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
		t.Fatalf("tick 2 moved the work: %+v %v", res, err)
	}
	for id, fb := range w.adapters {
		if id != "primary" && fb != nil && len(fb.sent) != 0 {
			t.Fatalf("%s received a brief", id)
		}
	}
	w.waitNotRunning(t)
}

func TestAntigravityQuotaExceededTurnHandsOffToAConfirmedFallback(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.setMode(t, "quota_exceeded")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if obs.ErrorClass != decide.ErrRateLimit || obs.ResetUnknown || !obs.ResetsAt.After(at.Add(2*time.Hour)) || obs.Evidence.Code != "quota_exceeded" {
		t.Fatalf("ACP Quota exceeded was not read as a limit with its reset: %+v", obs)
	}
	res, err := w.tick(t, at.Add(time.Minute))
	if err != nil || res.Action != string(decide.Handoff) || res.Target != "claude-other" {
		t.Fatalf("tick 2: %+v %v", res, err)
	}
}

func TestAntigravityFarFutureQuotaResetIsUnknownNotAWait(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "quota_far")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if obs.ErrorClass != decide.ErrRateLimit || !obs.ResetUnknown || !obs.ResetsAt.IsZero() {
		t.Fatalf("a year-9999 reset must count as unknown: %+v", obs)
	}
	res, err := w.tick(t, at.Add(time.Minute))
	if err != nil || res.Action != string(decide.Reprompt) {
		t.Fatalf("tick 2 must re-prompt once, not wait: %+v %v", res, err)
	}
	w.waitNotRunning(t)
}

func TestAntigravityPrivateMinus32003WithoutQuotaDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.setMode(t, "private_32003")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if obs.ErrorClass != decide.ErrUnknown || !obs.ResetsAt.IsZero() || obs.ResetUnknown {
		t.Fatalf("-32003 from an agent that did not advertise quota was read as a limit: %+v", obs)
	}
	res, err := w.tick(t, at.Add(time.Minute))
	if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
		t.Fatalf("tick 2 moved the work: %+v %v", res, err)
	}
	for id, fb := range w.adapters {
		if id != "primary" && fb != nil && len(fb.sent) != 0 {
			t.Fatalf("%s received a brief", id)
		}
	}
	w.waitNotRunning(t)
}

func TestAntigravityUnopenableConversationIsShownRepromptedAndNeverHandedOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.setMode(t, "ok")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	if obs := w.waitNotRunning(t); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	w.setMode(t, "unopenable")
	if res, err := w.tick(t, at.Add(time.Hour)); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 2: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if obs.SessionLost || obs.ErrorClass != decide.ErrUnknown || obs.Evidence.Source != "antigravity_acp" || obs.Evidence.Code != "conversation_unopenable" {
		t.Fatalf("observation: %+v", obs)
	}
	reprompts := 0
	for i := 1; i <= 6; i++ {
		res, err := w.tick(t, at.Add(time.Hour+time.Duration(i)*20*time.Minute))
		if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
			t.Fatalf("tick %d: %+v %v", i+2, res, err)
		}
		if res.Action == string(decide.Reprompt) {
			reprompts++
		}
		w.waitNotRunning(t)
	}
	if reprompts == 0 {
		t.Fatal("the failure was never re-prompted")
	}
	news, prompts := 0, 0
	for _, e := range w.readLog(t) {
		switch e["op"] {
		case "session/new":
			news++
		case "session/prompt":
			prompts++
		}
	}
	if news != 1 || prompts != 1 {
		t.Fatalf("new conversations=%d prompts=%d; a re-prompt reached the model or started a conversation", news, prompts)
	}
	if fb := w.adapters["fallback"]; fb != nil && len(fb.sent) != 0 {
		t.Fatalf("fallback received %d sends", len(fb.sent))
	}
	if ctl, err := control.Load(w.cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser {
		t.Fatalf("after the re-prompts ran out the loop did not hold: %+v %v", ctl, err)
	}
}

func TestAntigravityLostConversationHoldsAtOnceAndDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.setMode(t, "ok")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	if obs := w.waitNotRunning(t); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	w.setMode(t, "lost")
	if res, err := w.tick(t, at.Add(time.Hour)); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 2: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if !obs.SessionLost || obs.ErrorClass != decide.ErrUnknown || obs.Evidence.Code != "not_found_error" {
		t.Fatalf("a conversation the agent no longer has was not reported lost: %+v", obs)
	}
	res, err := w.tick(t, at.Add(time.Hour+time.Minute))
	if err != nil || res.Action != string(decide.AwaitUser) || res.Reason != decide.SessionLostReason || res.Target != "primary" {
		t.Fatalf("tick 3 did not hold for a person at once: %+v %v", res, err)
	}
	res, err = w.tick(t, at.Add(time.Hour+2*time.Minute))
	if err != nil || res.Action == string(decide.Handoff) || res.Action == string(decide.Reprompt) || res.Action == string(decide.Wake) || res.Target != "primary" {
		t.Fatalf("tick 4 acted on a lost conversation: %+v %v", res, err)
	}
	ctl, err := control.Load(w.cfg.Loop.StateDir)
	if err != nil || !ctl.AwaitingUser {
		t.Fatalf("hold: %+v %v", ctl, err)
	}
	for id, fb := range w.adapters {
		if id != "primary" && fb != nil && len(fb.sent) != 0 {
			t.Fatalf("%s received a brief", id)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(w.fixtureDir, "log.jsonl"))
	if n := strings.Count(string(raw), `"op":"session/new"`); n != 1 || strings.Count(string(raw), `"op":"session/load"`) != 1 || strings.Count(string(raw), `"op":"session/prompt"`) != 1 {
		t.Fatalf("the agent was asked more than one load, a second prompt or a new conversation: %s", raw)
	}
}

func TestAntigravitySignedOutTurnDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.setMode(t, "signed_out")
	at := time.Now().UTC().Truncate(time.Second)
	if res, err := w.tick(t, at); err != nil || res.Action != string(decide.Wake) {
		t.Fatalf("tick 1: %+v %v", res, err)
	}
	obs := w.waitNotRunning(t)
	if obs.ErrorClass != decide.ErrUnknown || obs.Evidence.Source != "antigravity_acp" || obs.Evidence.Code != "unauthenticated" || !obs.ResetsAt.IsZero() || obs.ResetUnknown {
		t.Fatalf("a sign-in error was not shown as unknown with its evidence: %+v", obs)
	}
	res, err := w.tick(t, at.Add(time.Minute))
	if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
		t.Fatalf("tick 2 moved the work: %+v %v", res, err)
	}
	for id, fb := range w.adapters {
		if id != "primary" && fb != nil && len(fb.sent) != 0 {
			t.Fatalf("%s received a brief", id)
		}
	}
	w.waitNotRunning(t)
}

func TestAntigravityPrimaryAtASpentWindowBeforeASend(t *testing.T) {
	for name, tc := range map[string]struct {
		resetIn time.Duration
		action  decide.Action
		target  string
	}{
		"hands off when the reset is far": {3 * time.Hour, decide.Handoff, "claude-other"},
		"waits when the reset is near":    {10 * time.Minute, decide.None, "primary"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAGYSuperviseWorld(t, true)
			w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
			at := time.Now().UTC().Truncate(time.Second)
			reset := at.Add(tc.resetIn)
			w.usage = []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0, Resets: reset}, {ID: "gemini-weekly", Remaining: 0.5, Resets: reset.Add(48 * time.Hour)}}
			w.setMode(t, "ok")
			res, err := w.tick(t, at)
			if err != nil || res.Action != string(tc.action) || res.Target != tc.target {
				t.Fatalf("tick: %+v %v", res, err)
			}
			if obs, _ := w.newRunner(t).Observe(context.Background()); obs.ErrorClass != decide.ErrRateLimit || !obs.ResetsAt.Equal(reset) {
				t.Fatalf("observation %+v", obs)
			}
			if _, err := os.Stat(filepath.Join(w.fixtureDir, "log.jsonl")); err == nil {
				t.Fatal("the spent Antigravity route was started")
			}
			if fb := w.adapters["claude-other"]; (tc.action == decide.Handoff) != (fb != nil && len(fb.sent) == 1) {
				t.Fatalf("fallback sends: %+v", fb)
			}
		})
	}
}

func TestAntigravityPrimaryWithRoomDoesNotHandOff(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
	w.usage = []runner.AntigravityUsageBucket{{ID: "gemini-5h", Remaining: 0.3, Resets: time.Now().Add(time.Hour)}, {ID: "3p-5h", Remaining: 0, Resets: time.Now().Add(time.Hour)}}
	w.setMode(t, "prompt_error")
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if _, err := w.tick(t, at); err != nil {
		t.Fatal(err)
	}
	if obs := w.waitNotRunning(t); obs.ErrorClass != decide.ErrUnknown {
		t.Fatalf("a spent window of another family proved a limit: %+v", obs)
	}
	res, err := w.tick(t, at.Add(10*time.Minute))
	if err != nil || res.Action == string(decide.Handoff) || res.Target != "primary" {
		t.Fatalf("unknown error moved the work: %+v %v", res, err)
	}
	w.waitNotRunning(t)
}

func TestAntigravityCandidateTakesOverInANewConversation(t *testing.T) {
	w := newAGYSuperviseWorld(t, true)
	w.setMode(t, "ok")
	candidate := config.Candidate{ID: "antigravity-example", Probe: config.Probe{Kind: "antigravity"}}
	candidate.Agent = config.Agent{Adapter: "antigravity", Provider: "antigravity", Group: "antigravity", Antigravity: &config.Antigravity{CLI: "agy", Workdir: w.workDir, Model: "gemini-4-carbon"}}
	w.cfg.FallbackSet.Redundancy.MinHealthy = 1
	w.cfg.FallbackSet.Candidates = []config.Candidate{candidate}
	w.probeOK["antigravity-example"] = true
	w.primary(limited)
	candidateDir := filepath.Join(w.dir, "targets", "antigravity-example")
	opts := w.opts(t0)
	opts.NewAdapter = func(ag config.Agent, stateDir, target string) (adapter.Adapter, error) {
		if target == "antigravity-example" {
			return w.runnerAt(t, candidateDir), nil
		}
		return w.world.opts(t0).NewAdapter(ag, stateDir, target)
	}
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Action != string(decide.Handoff) || res.Target != "antigravity-example" {
		t.Fatalf("handoff: %+v %v", res, err)
	}
	t.Cleanup(func() { _ = w.runnerAt(t, candidateDir).Stop(context.Background()) })
	deadline := time.Now().Add(20 * time.Second)
	for {
		obs, err := w.runnerAt(t, candidateDir).Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State == decide.Idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("candidate turn did not return: %+v", obs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var ops []string
	for _, e := range w.readLog(t) {
		op, _ := e["op"].(string)
		ops = append(ops, op)
	}
	if got := strings.Join(ops, ","); got != "session/new,session/prompt" {
		t.Fatalf("ops=%q, want a new conversation with the brief", got)
	}
}
