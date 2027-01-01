package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testhome"
)

func TestMain(m *testing.M) {
	if os.Getenv("KEEPGOING_PROBE_ACP_HELPER") == "1" {
		runProbeACPStandIn()
		os.Exit(0)
	}
	testhome.Main(m)
}

func runProbeACPStandIn() {
	mode := os.Getenv("KEEPGOING_PROBE_ACP_MODE")
	logPath := os.Getenv("KEEPGOING_PROBE_ACP_LOG")
	resetA := os.Getenv("KEEPGOING_PROBE_ACP_RESET_A")
	resetB := os.Getenv("KEEPGOING_PROBE_ACP_RESET_B")

	note := func(method string) {
		if logPath == "" {
			return
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.WriteString(method + "\n")
		_ = f.Close()
	}
	send := func(v map[string]any) {
		v["jsonrpc"] = "2.0"
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	if mode == "non-json" {
		_, _ = os.Stdout.WriteString("rate limit 429 quota exceeded retry after 60s\n")
		os.Exit(1)
	}
	if mode == "oversized" {
		_, _ = os.Stdout.WriteString(`{"jsonrpc":"2.0","id":"keepgoing-init","result":{"pad":"` + strings.Repeat("x", acpProbeFrameLimit+128) + `"}}` + "\n")
		os.Exit(0)
	}
	if mode == "hang" {
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}

	push := func() {
		count, _ := strconv.Atoi(os.Getenv("KEEPGOING_PROBE_ACP_PUSH_COUNT"))
		for i := 0; i < count; i++ {
			_, _ = os.Stdout.WriteString(os.Getenv("KEEPGOING_PROBE_ACP_PUSH") + "\n")
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 2<<20)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		if req.Method != "" {
			note(req.Method)
		}
		push()
		if raw := os.Getenv("KEEPGOING_PROBE_ACP_ANSWERS"); raw != "" && req.Method != "initialize" {
			var answers map[string]json.RawMessage
			_ = json.Unmarshal([]byte(raw), &answers)
			answer, ok := answers[req.Method]
			switch {
			case !ok || string(answer) == `"silent"`:
				continue
			case string(answer) == `"noise"`:
				_, _ = os.Stdout.WriteString("fictional stray output\n")
				continue
			case string(answer) == `"update"`:
				send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "fictional", "update": map[string]any{"sessionUpdate": "agent_message_chunk"}}})
				continue
			case string(answer) == `"request"`:
				send(map[string]any{"id": 7, "method": "fs/read_text_file", "params": map[string]any{"path": "fictional"}})
				continue
			case string(answer) == `"null result"`:
				send(map[string]any{"id": req.ID, "result": nil})
				continue
			case string(answer) == `"other id"`:
				send(map[string]any{"id": "fictional-other", "result": map[string]any{}})
				continue
			case string(answer) == `"request with a result"`:
				send(map[string]any{"id": 7, "method": "fs/read_text_file", "result": map[string]any{}})
				continue
			case string(answer) == `"exit"`:
				os.Exit(0)
			}
			var body map[string]any
			_ = json.Unmarshal(answer, &body)
			body["id"] = req.ID
			send(body)
			continue
		}
		switch req.Method {
		case "initialize":
			if raw := os.Getenv("KEEPGOING_PROBE_ACP_INIT"); raw != "" {
				send(map[string]any{"id": req.ID, "result": json.RawMessage(raw)})
				continue
			}
			if mode == "init-auth-error" {
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "auth required"}})
				return
			}
			caps := map[string]any{
				"sessionCapabilities": map[string]any{"resume": map[string]any{}},
			}
			if mode != "no-quota-cap" && mode != "auth-ok-no-quota-cap" {
				caps["quota"] = map[string]any{}
			}
			if strings.HasPrefix(mode, "auth-") {
				caps["auth"] = map[string]any{"status": map[string]any{}}
			}
			send(map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": caps,
				},
			})
		case "auth/status":
			switch mode {
			case "auth-ok-quota-ok", "auth-ok-no-quota-cap":
				send(map[string]any{"id": req.ID, "result": map[string]any{"status": "authenticated"}})
			case "auth-unauthenticated":
				send(map[string]any{"id": req.ID, "result": map[string]any{"status": "unauthenticated"}})
			case "auth-login-required":
				send(map[string]any{"id": req.ID, "result": map[string]any{"status": "login_required"}})
			case "auth-bool-false":
				send(map[string]any{"id": req.ID, "result": map[string]any{"authenticated": false}})
			case "auth-rpc-32000":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "login required"}})
			case "auth-method-not-found":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		case "quota/status":
			switch mode {
			case "healthy", "auth-ok-quota-ok", "auth-method-not-found":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{"id": "five_hour", "remaining": 0.4, "usedPercent": 60, "status": "ok"},
								},
							},
						},
					},
				})
			case "healthy-with-notification":
				send(map[string]any{
					"method": "quota/status_update",
					"params": map[string]any{"pools": []any{}},
				})
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"meters": []any{
							map[string]any{"id": "daily", "used": 10, "limit": 100},
						},
					},
				})
			case "quota-auth-error":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "auth required"}})
			case "quota-32003-reset":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32003, "message": "quota exceeded", "data": map[string]any{"resetsAt": resetA}}})
			case "quota-32003-far":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32003, "message": "quota exceeded", "data": map[string]any{"resetsAt": "9999-12-31T23:59:59Z"}}})
			case "quota-remaining-zero":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{"id": "five_hour", "remaining": 0, "resetsAt": resetA},
								},
							},
						},
					},
				})
			case "quota-used-percent-100":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{"id": "weekly", "usedPercent": 100, "resetsAt": resetA},
								},
							},
						},
					},
				})
			case "quota-multi-meter-tiebreak":
				send(map[string]any{
					"id": req.ID,
					"result": map[string]any{
						"pools": []any{
							map[string]any{
								"id": "plan",
								"meters": []any{
									map[string]any{"id": "healthy_soon", "remaining": 0.5, "resetsAt": time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)},
									map[string]any{"id": "weekly", "status": "exhausted", "resetsAt": resetB},
									map[string]any{"id": "five_hour", "remaining": 0, "resetsAt": resetA},
								},
							},
						},
					},
				})
			case "quota-empty-pools":
				send(map[string]any{"id": req.ID, "result": map[string]any{"pools": []any{}}})
			case "quota-32603":
				send(map[string]any{"id": req.ID, "error": map[string]any{"code": -32603, "message": "quota exceeded 429 in prose"}})
			}
		}
	}
}

func acpProbeCandidate(t *testing.T, mode string, resetA, resetB string) (config.Candidate, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "methods.log")
	c := config.Candidate{
		ID:    "acp-example",
		Probe: config.Probe{Kind: KindACP},
		Agent: config.Agent{
			Adapter:  "acp",
			Provider: "acp",
			ACP: &config.ACPConfig{
				Command: []string{self},
				Workdir: t.TempDir(),
				Env: map[string]string{
					"KEEPGOING_PROBE_ACP_HELPER":  "1",
					"KEEPGOING_PROBE_ACP_MODE":    mode,
					"KEEPGOING_PROBE_ACP_LOG":     logPath,
					"KEEPGOING_PROBE_ACP_RESET_A": resetA,
					"KEEPGOING_PROBE_ACP_RESET_B": resetB,
					"GORACE":                      "atexit_sleep_ms=0",
				},
			},
		},
	}
	return c, logPath
}

func TestACPProbeIsModelFreeAndClassifiesStructuredReplies(t *testing.T) {
	resetEarly := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	resetLate := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Second)

	cases := []struct {
		name        string
		mode        string
		resetA      string
		resetB      string
		wantOK      bool
		wantClass   string
		wantReset   *time.Time
		wantMethods string
	}{
		{
			name:        "healthy quota available",
			mode:        "healthy",
			wantOK:      true,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "healthy with interleaved quota notification",
			mode:        "healthy-with-notification",
			wantOK:      true,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "auth ok and quota ok",
			mode:        "auth-ok-quota-ok",
			wantOK:      true,
			wantMethods: "initialize,auth/status,quota/status",
		},
		{
			name:        "auth method not found falls through to quota",
			mode:        "auth-method-not-found",
			wantOK:      true,
			wantMethods: "initialize,auth/status,quota/status",
		},
		{
			name:        "initialize -32000 is auth",
			mode:        "init-auth-error",
			wantClass:   "auth",
			wantMethods: "initialize",
		},
		{
			name:        "auth/status unauthenticated is auth",
			mode:        "auth-unauthenticated",
			wantClass:   "auth",
			wantMethods: "initialize,auth/status",
		},
		{
			name:        "auth/status login_required is auth",
			mode:        "auth-login-required",
			wantClass:   "auth",
			wantMethods: "initialize,auth/status",
		},
		{
			name:        "auth/status authenticated false is auth",
			mode:        "auth-bool-false",
			wantClass:   "auth",
			wantMethods: "initialize,auth/status",
		},
		{
			name:        "auth/status -32000 is auth",
			mode:        "auth-rpc-32000",
			wantClass:   "auth",
			wantMethods: "initialize,auth/status",
		},
		{
			name:        "quota/status -32000 is auth",
			mode:        "quota-auth-error",
			wantClass:   "auth",
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status -32003 with future reset is rate_limit",
			mode:        "quota-32003-reset",
			resetA:      resetEarly.Format(time.RFC3339),
			wantClass:   "rate_limit",
			wantReset:   &resetEarly,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status -32003 with far future reset drops reset",
			mode:        "quota-32003-far",
			wantClass:   "rate_limit",
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status remaining 0 is rate_limit",
			mode:        "quota-remaining-zero",
			resetA:      resetEarly.Format(time.RFC3339),
			wantClass:   "rate_limit",
			wantReset:   &resetEarly,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status usedPercent 100 is rate_limit",
			mode:        "quota-used-percent-100",
			resetA:      resetEarly.Format(time.RFC3339),
			wantClass:   "rate_limit",
			wantReset:   &resetEarly,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status multi-meter tie-break picks earliest exhausted reset",
			mode:        "quota-multi-meter-tiebreak",
			resetA:      resetEarly.Format(time.RFC3339),
			resetB:      resetLate.Format(time.RFC3339),
			wantClass:   "rate_limit",
			wantReset:   &resetEarly,
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "unadvertised quota capability fails closed as unknown",
			mode:        "no-quota-cap",
			wantClass:   "unknown",
			wantMethods: "initialize",
		},
		{
			name:        "auth ok without quota capability fails closed as unknown",
			mode:        "auth-ok-no-quota-cap",
			wantClass:   "unknown",
			wantMethods: "initialize,auth/status",
		},
		{
			name:        "empty quota pools fails closed as unknown",
			mode:        "quota-empty-pools",
			wantClass:   "unknown",
			wantMethods: "initialize,quota/status",
		},
		{
			name:        "quota/status -32603 stays unknown",
			mode:        "quota-32603",
			wantClass:   "unknown",
			wantMethods: "initialize,quota/status",
		},
		{
			name:      "non-json stdout stays unknown",
			mode:      "non-json",
			wantClass: "unknown",
		},
		{
			name:      "oversized frame stays unknown",
			mode:      "oversized",
			wantClass: "unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, logPath := acpProbeCandidate(t, tc.mode, tc.resetA, tc.resetB)
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if res.OK != tc.wantOK || res.ErrorClass != tc.wantClass {
				t.Fatalf("got %+v, want OK=%v ErrorClass=%q", res, tc.wantOK, tc.wantClass)
			}
			if tc.wantReset == nil && res.ResetsAt != nil {
				t.Fatalf("got ResetsAt=%v, want nil", res.ResetsAt)
			}
			if tc.wantReset != nil && (res.ResetsAt == nil || !res.ResetsAt.Equal(*tc.wantReset)) {
				t.Fatalf("got ResetsAt=%v, want %v", res.ResetsAt, *tc.wantReset)
			}
			raw, _ := os.ReadFile(logPath)
			var methods []string
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if line != "" {
					if strings.HasPrefix(line, "session/") {
						t.Fatalf("model-free probe sent forbidden method %q", line)
					}
					methods = append(methods, line)
				}
			}
			if tc.wantMethods != "" && strings.Join(methods, ",") != tc.wantMethods {
				t.Fatalf("methods = %q, want %q", strings.Join(methods, ","), tc.wantMethods)
			}
		})
	}
}

func TestACPProbeTimeoutAndMissingConfig(t *testing.T) {
	c, _ := acpProbeCandidate(t, "hang", "", "")
	res := Run(context.Background(), c, Exact, 300*time.Millisecond)
	if res.OK || res.ErrorClass != "unknown" || !res.TimedOut {
		t.Fatalf("timeout result = %+v, want TimedOut unknown", res)
	}

	missing := config.Candidate{ID: "acp-missing", Probe: config.Probe{Kind: KindACP}}
	resMissing := Run(context.Background(), missing, Exact, 2*time.Second)
	if resMissing.OK || resMissing.ErrorClass != "unknown" || !strings.Contains(resMissing.Detail, "not an ACP agent") {
		t.Fatalf("missing config result = %+v", resMissing)
	}
}

func TestACPProbeIgnoresUnhandledNotifications(t *testing.T) {
	for name, tc := range map[string]struct {
		frame  string
		count  int
		wantOK bool
	}{
		"auth":                     {`{"jsonrpc":"2.0","method":"auth/status_update","params":{"state":"unauthenticated"}}`, 3, true},
		"private auth":             {`{"jsonrpc":"2.0","method":"_auth/status_update","params":{"state":"unauthenticated"}}`, 3, true},
		"custom without params":    {`{"jsonrpc":"2.0","method":"_com.example/note"}`, 1, true},
		"at the limit":             {`{"jsonrpc":"2.0","method":"_auth/status_update","params":{}}`, acpProbeNotificationLimit, true},
		"over the limit":           {`{"jsonrpc":"2.0","method":"_auth/status_update","params":{}}`, acpProbeNotificationLimit + 1, false},
		"unknown request":          {`{"jsonrpc":"2.0","id":7,"method":"_com.example/ask","params":{}}`, 1, false},
		"auth update as a request": {`{"jsonrpc":"2.0","id":7,"method":"_auth/status_update","params":{}}`, 1, false},
		"session update":           {`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"another-example-session"}}`, 1, false},
		"scalar params":            {`{"jsonrpc":"2.0","method":"_auth/status_update","params":"example"}`, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := acpProbeCandidate(t, "healthy", "", "")
			c.Agent.ACP.Env["KEEPGOING_PROBE_ACP_PUSH"] = tc.frame
			c.Agent.ACP.Env["KEEPGOING_PROBE_ACP_PUSH_COUNT"] = strconv.Itoa(tc.count)
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if res.OK != tc.wantOK || !tc.wantOK && res.ErrorClass != "unknown" {
				t.Fatalf("got %+v, want OK=%v", res, tc.wantOK)
			}
			if strings.Contains(res.Detail, "unauthenticated") {
				t.Fatalf("detail repeats notification content: %q", res.Detail)
			}
		})
	}
}
