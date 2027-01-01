package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

const genericACPSession = "example-acp-session-01"

func genericACPStandIn() {
	mode := os.Getenv("KEEPGOING_GENERIC_ACP_MODE")
	quotaCap := os.Getenv("KEEPGOING_GENERIC_ACP_QUOTA") == "1"
	resetsAt := os.Getenv("KEEPGOING_GENERIC_ACP_RESETS_AT")
	logPath := os.Getenv("KEEPGOING_TEST_RESULT")
	note := func(v map[string]any) {
		if logPath == "" {
			return
		}
		b, _ := json.Marshal(v)
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(2)
		}
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}
	send := func(v map[string]any) {
		v["jsonrpc"] = "2.0"
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}
	if mode == "noise" {
		_, _ = os.Stdout.WriteString("rate limit 429: non-json noise\n")
		os.Exit(1)
	}
	push := func(at string) {
		if os.Getenv("KEEPGOING_GENERIC_ACP_PUSH_AT") != at {
			return
		}
		count, _ := strconv.Atoi(os.Getenv("KEEPGOING_GENERIC_ACP_PUSH_COUNT"))
		for i := 0; i < count; i++ {
			_, _ = os.Stdout.WriteString(os.Getenv("KEEPGOING_GENERIC_ACP_PUSH") + "\n")
		}
	}
	r := bufio.NewReaderSize(os.Stdin, 2<<20)
	session := genericACPSession
	options := newGenericACPStandInOptions()
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		var f struct {
			ID     json.RawMessage            `json:"id"`
			Method string                     `json:"method"`
			Params map[string]json.RawMessage `json:"params"`
		}
		if json.Unmarshal(line, &f) != nil {
			continue
		}
		if f.Method != "" {
			note(map[string]any{"method": f.Method})
		}
		switch f.Method {
		case "initialize":
			push("before-initialize-reply")
			caps := map[string]any{}
			switch os.Getenv("KEEPGOING_GENERIC_ACP_SESSIONS") {
			case "":
				caps["sessionCapabilities"] = map[string]any{"resume": map[string]any{}}
			case "both":
				caps["sessionCapabilities"] = map[string]any{"resume": map[string]any{}}
				caps["loadSession"] = true
			case "load":
				caps["loadSession"] = true
			case "load-with-other-capabilities":
				caps["sessionCapabilities"] = map[string]any{"list": map[string]any{}}
				caps["loadSession"] = true
			case "load-as-text":
				caps["loadSession"] = "true"
			case "load-false":
				caps["loadSession"] = false
			}
			if quotaCap {
				caps["quota"] = map[string]any{}
			}
			var protocol any = 1
			switch os.Getenv("KEEPGOING_GENERIC_ACP_PROTOCOL") {
			case "2":
				protocol = 2
			case "text":
				protocol = "1"
			}
			send(map[string]any{
				"id": f.ID,
				"result": map[string]any{
					"protocolVersion":   protocol,
					"agentCapabilities": caps,
				},
			})
			push("after-initialize")
		case "session/new":
			if mode == "stall-open" {
				time.Sleep(60 * time.Second)
				os.Exit(0)
			}
			if mode == "auth-on-open" {
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32000, "message": "authentication required"}})
				os.Exit(1)
			}
			send(map[string]any{"id": f.ID, "result": options.opened(map[string]any{"sessionId": session})})
			push("after-open")
		case "session/resume":
			var sid string
			_ = json.Unmarshal(f.Params["sessionId"], &sid)
			note(map[string]any{"resumed": sid})
			if mode == "session-not-found" {
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32002, "message": "session not found"}})
				os.Exit(1)
			}
			session = sid
			send(map[string]any{"id": f.ID, "result": options.opened(map[string]any{})})
		case "session/set_config_option":
			var id, value string
			_ = json.Unmarshal(f.Params["configId"], &id)
			_ = json.Unmarshal(f.Params["value"], &value)
			note(map[string]any{"set": id, "value": value})
			if options.fault == "refuse-set" {
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32602, "message": "invalid params"}})
				continue
			}
			options.set(id, value)
			send(map[string]any{"id": f.ID, "result": options.opened(map[string]any{})})
		case "session/load":
			var sid string
			_ = json.Unmarshal(f.Params["sessionId"], &sid)
			note(map[string]any{"loaded": sid})
			if mode == "session-not-found" {
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32002, "message": "session not found"}})
				os.Exit(1)
			}
			session = sid
			replayed := sid
			if other := os.Getenv("KEEPGOING_GENERIC_ACP_REPLAY_SESSION"); other != "" {
				replayed = other
			}
			count, _ := strconv.Atoi(os.Getenv("KEEPGOING_GENERIC_ACP_REPLAY"))
			for i := 0; i < count; i++ {
				kind := "user_message_chunk"
				if i%2 == 1 {
					kind = "agent_message_chunk"
				}
				send(map[string]any{"method": "session/update", "params": map[string]any{
					"sessionId": replayed,
					"update":    map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": "fictional earlier message"}},
				}})
			}
			if os.Getenv("KEEPGOING_GENERIC_ACP_REPLAY_PERMISSION") == "1" {
				send(map[string]any{
					"id":     "perm-replay",
					"method": "session/request_permission",
					"params": map[string]any{
						"sessionId": sid,
						"toolCall":  map[string]any{"toolCallId": "call-example-1"},
						"options":   []any{map[string]any{"optionId": "allow", "name": "Allow once", "kind": "allow_once"}},
					},
				})
			}
			if os.Getenv("KEEPGOING_GENERIC_ACP_LOAD_RESULT") == "null" {
				send(map[string]any{"id": f.ID, "result": nil})
			} else {
				send(map[string]any{"id": f.ID, "result": options.opened(map[string]any{})})
			}
		case "session/prompt":
			push("during-prompt")
			if update := options.drift(); update != nil {
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": session, "update": update}})
			}
			switch mode {
			case "await-cancel", "ignore-cancel", "permission-on-cancel":
				marker := os.Getenv("KEEPGOING_GENERIC_ACP_MARKER")
				for {
					nextLine, err := r.ReadBytes('\n')
					if err != nil {
						os.Exit(1)
					}
					var next struct {
						Method string                     `json:"method"`
						Params map[string]json.RawMessage `json:"params"`
					}
					if json.Unmarshal(nextLine, &next) != nil || next.Method != "session/cancel" {
						continue
					}
					var sid string
					_ = json.Unmarshal(next.Params["sessionId"], &sid)
					note(map[string]any{"cancelled": sid})
					break
				}
				switch mode {
				case "await-cancel":
					send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "cancelled"}})
					_, _ = io.Copy(io.Discard, r)
					_ = os.WriteFile(marker+".clean-exit", nil, 0o600)
					os.Exit(0)
				case "permission-on-cancel":
					send(map[string]any{
						"id":     "perm-late",
						"method": "session/request_permission",
						"params": map[string]any{
							"sessionId": session,
							"toolCall":  map[string]any{"toolCallId": "call-example-1"},
							"options":   []any{map[string]any{"optionId": "allow", "name": "Allow once", "kind": "allow_once"}},
						},
					})
				}
				time.Sleep(3500 * time.Millisecond)
				_ = os.WriteFile(marker+".survived", nil, 0o600)
				os.Exit(0)
			case "ok", "":
				send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "end_turn"}})
				push("after-prompt")
				os.Exit(0)
			case "quota":
				errObj := map[string]any{"code": -32003, "message": "quota exceeded"}
				if resetsAt != "" {
					errObj["data"] = map[string]any{"resetsAt": resetsAt}
				}
				send(map[string]any{"id": f.ID, "error": errObj})
				os.Exit(1)
			case "auth":
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32000, "message": "authentication required"}})
				os.Exit(1)
			case "internal-error":
				send(map[string]any{"id": f.ID, "error": map[string]any{"code": -32603, "message": "rate limit 429 in prose"}})
				os.Exit(1)
			case "refusal":
				send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "refusal"}})
				os.Exit(0)
			case "question":
				send(map[string]any{
					"id":     "question-1",
					"method": "elicitation/create",
					"params": map[string]any{
						"sessionId":       session,
						"mode":            "form",
						"message":         "fictional question",
						"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"answer": map[string]any{"type": "string"}}},
					},
				})
				for {
					nextLine, err := r.ReadBytes('\n')
					if err != nil {
						os.Exit(1)
					}
					var reply map[string]json.RawMessage
					if json.Unmarshal(nextLine, &reply) != nil {
						continue
					}
					var method string
					if json.Unmarshal(reply["method"], &method) == nil && method != "" {
						note(map[string]any{"method": method})
					}
					if string(reply["id"]) == `"question-1"` {
						note(map[string]any{"questionReply": string(reply["result"])})
						send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "cancelled"}})
						os.Exit(0)
					}
				}
			case "custom-request":
				send(map[string]any{"id": "custom-1", "method": "_example.com/ask", "params": map[string]any{"sessionId": "another-session", "text": "fictional private text"}})
				nextLine, err := r.ReadBytes('\n')
				if err != nil {
					os.Exit(1)
				}
				var reply map[string]any
				_ = json.Unmarshal(nextLine, &reply)
				note(map[string]any{"reply": reply})
				send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "end_turn"}})
				os.Exit(0)
			case "permission":
				send(map[string]any{
					"id":     "perm-1",
					"method": "session/request_permission",
					"params": map[string]any{
						"sessionId": session,
						"toolCall":  map[string]any{"toolCallId": "call-example-1"},
						"options": []any{
							map[string]any{"optionId": "allow", "name": "Allow once", "kind": "allow_once"},
						},
					},
				})
				for {
					nextLine, err := r.ReadBytes('\n')
					if err != nil {
						os.Exit(1)
					}
					var reply map[string]json.RawMessage
					if json.Unmarshal(nextLine, &reply) == nil && string(reply["id"]) == `"perm-1"` {
						send(map[string]any{"id": f.ID, "result": map[string]any{"stopReason": "cancelled"}})
						os.Exit(0)
					}
				}
			}
		}
	}
	os.Exit(0)
}

func newGenericACPTestRunner(t *testing.T, dir, workdir string, extraEnv map[string]string) *Antigravity {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"KEEPGOING_TEST_HELPER": "generic-acp",
		"GORACE":                "atexit_sleep_ms=0",
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	return NewGenericACP(AntigravityConfig{
		Command:          []string{self},
		Workdir:          workdir,
		Env:              env,
		HandshakeTimeout: 5 * time.Second,
		ExitTimeout:      3 * time.Second,
		CancelTimeout:    3 * time.Second,
		WriteTimeout:     3 * time.Second,
	}, dir)
}

func waitGenericACPSettled(t *testing.T, a *Antigravity) decide.Observation {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		obs, err := a.Observe(context.Background())
		if err != nil {
			t.Fatalf("Observe: %v", err)
		}
		if obs.State != decide.Active {
			return obs
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("generic ACP turn did not finish before deadline")
	return decide.Observation{}
}

func readGenericACPLog(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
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

func TestGenericACPRunnerSessionNewThenResumeAcrossRestart(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	logPath := filepath.Join(root, "events.jsonl")

	a1 := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "ok",
		"KEEPGOING_TEST_RESULT":      logPath,
	})
	if a1.Name() != "acp" {
		t.Fatalf("Name() = %q, want acp", a1.Name())
	}
	if err := a1.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	obs1 := waitGenericACPSettled(t, a1)
	if obs1.State != decide.Idle || obs1.ErrorClass != decide.ErrNone {
		t.Fatalf("turn 1 obs = %+v", obs1)
	}

	a2 := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "ok",
		"KEEPGOING_TEST_RESULT":      logPath,
	})
	if err := a2.Send(context.Background(), "turn two", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	obs2 := waitGenericACPSettled(t, a2)
	if obs2.State != decide.Idle || obs2.ErrorClass != decide.ErrNone {
		t.Fatalf("turn 2 obs = %+v", obs2)
	}

	events := readGenericACPLog(t, logPath)
	var newCount, resumeCount int
	var resumedID string
	for _, e := range events {
		if e["method"] == "session/new" {
			newCount++
		}
		if e["method"] == "session/resume" {
			resumeCount++
		}
		if s, ok := e["resumed"].(string); ok {
			resumedID = s
		}
	}
	if newCount != 1 || resumeCount != 1 || resumedID != genericACPSession {
		t.Fatalf("newCount=%d resumeCount=%d resumedID=%q", newCount, resumeCount, resumedID)
	}
}

func TestGenericACPRunnerDiscardedSessionFailsClosed(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	log1 := filepath.Join(root, "turn1.jsonl")
	log2 := filepath.Join(root, "turn2.jsonl")

	a1 := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "ok",
		"KEEPGOING_TEST_RESULT":      log1,
	})
	if err := a1.Send(context.Background(), "turn one", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 1: %v", err)
	}
	if obs := waitGenericACPSettled(t, a1); obs.State != decide.Idle {
		t.Fatalf("turn 1 obs = %+v", obs)
	}

	a2 := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "session-not-found",
		"KEEPGOING_TEST_RESULT":      log2,
	})
	if err := a2.Send(context.Background(), "turn two", adapter.ModeAuto); err != nil {
		t.Fatalf("Send turn 2: %v", err)
	}
	obs := waitGenericACPSettled(t, a2)
	if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || !obs.SessionLost {
		t.Fatalf("discarded session obs = %+v, want Error/ErrUnknown/SessionLost", obs)
	}
	if obs.Evidence.Source != "acp" || obs.Evidence.Code != "not_found_error" {
		t.Fatalf("evidence = %+v", obs.Evidence)
	}
	for _, e := range readGenericACPLog(t, log2) {
		if e["method"] == "session/new" {
			t.Fatal("discarded session fell back to session/new; must fail closed")
		}
	}
}

func TestGenericACPRunnerQuotaExceededRequiresCapability(t *testing.T) {
	future := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	past := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)

	cases := []struct {
		name             string
		quotaCap         string
		resetsAt         string
		wantClass        decide.ErrorClass
		wantReset        time.Time
		wantResetUnknown bool
		wantCode         string
	}{
		{
			name:      "advertised quota with future RFC3339 reset",
			quotaCap:  "1",
			resetsAt:  future.Format(time.RFC3339),
			wantClass: decide.ErrRateLimit,
			wantReset: future,
			wantCode:  "quota_exceeded",
		},
		{
			name:             "advertised quota with past reset marks reset unknown",
			quotaCap:         "1",
			resetsAt:         past.Format(time.RFC3339),
			wantClass:        decide.ErrRateLimit,
			wantResetUnknown: true,
			wantCode:         "quota_exceeded",
		},
		{
			name:             "advertised quota without reset marks reset unknown",
			quotaCap:         "1",
			resetsAt:         "",
			wantClass:        decide.ErrRateLimit,
			wantResetUnknown: true,
			wantCode:         "quota_exceeded",
		},
		{
			name:      "unadvertised -32003 stays unknown",
			quotaCap:  "0",
			resetsAt:  future.Format(time.RFC3339),
			wantClass: decide.ErrUnknown,
			wantCode:  "unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{
				"KEEPGOING_GENERIC_ACP_MODE":      "quota",
				"KEEPGOING_GENERIC_ACP_QUOTA":     tc.quotaCap,
				"KEEPGOING_GENERIC_ACP_RESETS_AT": tc.resetsAt,
			})
			if err := a.Send(context.Background(), "prompt", adapter.ModeAuto); err != nil {
				t.Fatalf("Send: %v", err)
			}
			obs := waitGenericACPSettled(t, a)
			if obs.State != decide.Error || obs.ErrorClass != tc.wantClass {
				t.Fatalf("obs = %+v, want Error/%s", obs, tc.wantClass)
			}
			if !obs.ResetsAt.Equal(tc.wantReset) || obs.ResetUnknown != tc.wantResetUnknown {
				t.Fatalf("reset = (%v, unknown=%v), want (%v, unknown=%v)", obs.ResetsAt, obs.ResetUnknown, tc.wantReset, tc.wantResetUnknown)
			}
			if obs.Evidence.Source != "acp" || obs.Evidence.Code != tc.wantCode {
				t.Fatalf("evidence = %+v, want source=acp code=%s", obs.Evidence, tc.wantCode)
			}
		})
	}
}

func TestGenericACPRunnerClassifiesErrorsAndRefusals(t *testing.T) {
	cases := []struct {
		name      string
		mode      string
		wantClass decide.ErrorClass
		wantCode  string
	}{
		{name: "-32000 on prompt is ErrAuth", mode: "auth", wantClass: decide.ErrAuth, wantCode: "unauthenticated"},
		{name: "-32000 on session/new is ErrAuth", mode: "auth-on-open", wantClass: decide.ErrAuth, wantCode: "unauthenticated"},
		{name: "-32603 stays ErrUnknown", mode: "internal-error", wantClass: decide.ErrUnknown, wantCode: "unavailable"},
		{name: "non-JSON noise stays ErrUnknown", mode: "noise", wantClass: decide.ErrUnknown, wantCode: "unavailable"},
		{name: "stopReason refusal is ErrRefused", mode: "refusal", wantClass: decide.ErrRefused, wantCode: "refusal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{
				"KEEPGOING_GENERIC_ACP_MODE": tc.mode,
			})
			if err := a.Send(context.Background(), "prompt", adapter.ModeAuto); err != nil {
				t.Fatalf("Send: %v", err)
			}
			obs := waitGenericACPSettled(t, a)
			if obs.State != decide.Error || obs.ErrorClass != tc.wantClass {
				t.Fatalf("obs = %+v, want Error/%s", obs, tc.wantClass)
			}
			if obs.Evidence.Source != "acp" || obs.Evidence.Code != tc.wantCode {
				t.Fatalf("evidence = %+v, want source=acp code=%s", obs.Evidence, tc.wantCode)
			}
		})
	}
}

func TestGenericACPRunnerPermissionHoldAndAdopt(t *testing.T) {
	root := t.TempDir()
	targetDir := filepath.Join(root, "target")
	a := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "permission",
	})
	if err := a.Send(context.Background(), "prompt", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	obs := waitGenericACPSettled(t, a)
	if !obs.DeferredInteraction || obs.State != decide.Error {
		t.Fatalf("obs = %+v, want DeferredInteraction", obs)
	}

	restarted := newGenericACPTestRunner(t, targetDir, root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "ok",
	})
	obsRestarted, err := restarted.Observe(context.Background())
	if err != nil || !obsRestarted.DeferredInteraction {
		t.Fatalf("after restart obs = %+v err = %v, want DeferredInteraction", obsRestarted, err)
	}
	if err := restarted.Send(context.Background(), "should refuse", adapter.ModeAuto); err == nil {
		t.Fatal("Send succeeded while DeferredInteraction was unadopted")
	}
	if err := restarted.AdoptInteraction(context.Background()); err != nil {
		t.Fatalf("AdoptInteraction: %v", err)
	}
	obsAdopted, err := restarted.Observe(context.Background())
	if err != nil || obsAdopted.DeferredInteraction {
		t.Fatalf("after adopt obs = %+v err = %v, want DeferredInteraction=false", obsAdopted, err)
	}
}

func TestGenericACPRunnerTurnEndReader(t *testing.T) {
	root := t.TempDir()
	a := newGenericACPTestRunner(t, filepath.Join(root, "target"), root, map[string]string{
		"KEEPGOING_GENERIC_ACP_MODE": "ok",
	})
	var reader adapter.TurnEndReader = a
	if at, ok := reader.LastTurnEndedAt(); ok || !at.IsZero() {
		t.Fatalf("before turn: LastTurnEndedAt = (%v, %v), want zero/false", at, ok)
	}
	before := time.Now().UTC().Add(-time.Second)
	if err := a.Send(context.Background(), "prompt", adapter.ModeAuto); err != nil {
		t.Fatalf("Send: %v", err)
	}
	obs := waitGenericACPSettled(t, a)
	if obs.State != decide.Idle {
		t.Fatalf("obs = %+v", obs)
	}
	at, ok := reader.LastTurnEndedAt()
	if !ok || at.Before(before) || at.After(time.Now().UTC().Add(time.Minute)) {
		t.Fatalf("after turn: LastTurnEndedAt = (%v, %v)", at, ok)
	}
}
