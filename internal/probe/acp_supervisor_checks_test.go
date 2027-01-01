package probe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runACPSupervisorChecksOnStandIn(t *testing.T, initResult string, answers map[string]any, timeout time.Duration) (ACPSupervisorChecks, error, []string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "methods.log")
	raw, err := json.Marshal(answers)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	checks, err := RunACPSupervisorChecks(ctx, []string{self}, map[string]string{
		"KEEPGOING_PROBE_ACP_HELPER":  "1",
		"KEEPGOING_PROBE_ACP_INIT":    initResult,
		"KEEPGOING_PROBE_ACP_ANSWERS": string(raw),
		"KEEPGOING_PROBE_ACP_LOG":     log,
		"GORACE":                      "atexit_sleep_ms=0",
	}, dir)
	b, _ := os.ReadFile(log)
	return checks, err, strings.Fields(string(b))
}

func acpCheckError(code int) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": "fictional"}}
}

func TestACPSupervisorChecksAskOnlyWhatIsAdvertisedAndJudgeByCode(t *testing.T) {
	const full = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}},"quota":{},"auth":{"status":{}}}}`
	const loadOnly = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}`
	conforming := map[string]any{
		"session/resume":    acpCheckError(-32002),
		"session/load":      acpCheckError(-32002),
		"_looptender/check": acpCheckError(-32601),
		"auth/status":       map[string]any{"result": map[string]any{"authenticated": true}},
		"quota/status":      map[string]any{"result": map[string]any{}},
	}
	with := func(method string, answer any) map[string]any {
		out := map[string]any{}
		for k, v := range conforming {
			out[k] = v
		}
		out[method] = answer
		return out
	}
	for name, tc := range map[string]struct {
		init                                 string
		answers                              map[string]any
		methods                              string
		lost, extension, auth, quota, framed string
		lostCode                             int
	}{
		"conforming, everything advertised": {full, conforming, "initialize session/resume _looptender/check auth/status quota/status", ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, -32002},
		"load only":                         {loadOnly, conforming, "initialize session/load _looptender/check", ACPCheckPass, ACPCheckPass, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckPass, -32002},
		"an unknown session answered as an internal error": {loadOnly, with("session/load", acpCheckError(-32603)), "initialize session/load _looptender/check", ACPCheckDeviates, ACPCheckPass, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckPass, -32603},
		"an unknown session answered as found":             {full, with("session/resume", map[string]any{"result": map[string]any{}}), "initialize session/resume _looptender/check auth/status quota/status", ACPCheckDeviates, ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, 0},
		"sign-in required before a session is looked up":   {full, with("session/resume", acpCheckError(-32000)), "initialize session/resume _looptender/check auth/status quota/status", ACPCheckSignIn, ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, -32000},
		"no way to reopen a session":                       {`{"protocolVersion":1,"agentCapabilities":{}}`, conforming, "initialize _looptender/check", ACPCheckNotAsked, ACPCheckPass, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckPass, 0},
		"a bare auth capability":                           {`{"protocolVersion":1,"agentCapabilities":{"auth":{}}}`, conforming, "initialize _looptender/check", ACPCheckNotAsked, ACPCheckPass, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckPass, 0},
		"an unknown extension answered with a result":      {loadOnly, with("_looptender/check", map[string]any{"result": map[string]any{}}), "initialize session/load _looptender/check", ACPCheckPass, ACPCheckDeviates, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckPass, -32002},
		"auth/status refused":                              {full, with("auth/status", acpCheckError(-32601)), "initialize session/resume _looptender/check auth/status quota/status", ACPCheckPass, ACPCheckPass, ACPCheckDeviates, ACPCheckPass, ACPCheckPass, -32002},
		"quota/status as a limit":                          {full, with("quota/status", acpCheckError(-32003)), "initialize session/resume _looptender/check auth/status quota/status", ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckPass, -32002},
		"quota/status as an internal error":                {full, with("quota/status", acpCheckError(-32603)), "initialize session/resume _looptender/check auth/status quota/status", ACPCheckPass, ACPCheckPass, ACPCheckPass, ACPCheckDeviates, ACPCheckPass, -32002},
		"stray output":                                     {full, with("_looptender/check", "noise"), "initialize session/resume _looptender/check", ACPCheckPass, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckDeviates, -32002},
		"the agent ends at the unknown session":            {full, with("session/resume", "exit"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckEnded, 0},
		"a session update instead of an answer":            {full, with("session/resume", "update"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnexpected, 0},
		"a request instead of an answer":                   {full, with("session/resume", "request"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnexpected, 0},
		"an answer that is null":                           {full, with("session/resume", "null result"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnexpected, 0},
		"an answer to another request":                     {full, with("session/resume", "other id"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnexpected, 0},
		"a request that carries a result":                  {full, with("session/resume", "request with a result"), "initialize session/resume", ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckUnanswered, ACPCheckDeviates, 0},
		"another protocol version":                         {`{"protocolVersion":2}`, conforming, "initialize", ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckNotAsked, ACPCheckNotAsked, 0},
	} {
		t.Run(name, func(t *testing.T) {
			checks, err, methods := runACPSupervisorChecksOnStandIn(t, tc.init, tc.answers, 20*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(methods, " "); got != tc.methods {
				t.Fatalf("methods sent: %q, want %q", got, tc.methods)
			}
			for _, method := range methods {
				if method == "session/new" || method == "session/prompt" || method == "authenticate" || method == "session/set_config_option" {
					t.Fatalf("sent %s", method)
				}
			}
			if checks.Requests != len(methods) || checks.Requests > ACPCheckRequestLimit {
				t.Fatalf("requests counted %d for %v", checks.Requests, methods)
			}
			got := []string{checks.LostSession.Outcome, checks.UnknownExtension.Outcome, checks.AuthStatus.Outcome, checks.QuotaStatus.Outcome, checks.Framing.Outcome}
			want := []string{tc.lost, tc.extension, tc.auth, tc.quota, tc.framed}
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Fatalf("outcomes %v, want %v", got, want)
			}
			if (tc.framed == ACPCheckDeviates || tc.framed == ACPCheckEnded || tc.framed == ACPCheckUnexpected) && checks.Framing.Method != methods[len(methods)-1] {
				t.Fatalf("framing names %q after %v", checks.Framing.Method, methods)
			}
			if tc.lostCode != 0 && (!checks.LostSession.HasCode || checks.LostSession.Code != tc.lostCode) {
				t.Fatalf("lost session code: %+v", checks.LostSession)
			}
		})
	}
}

func TestACPSupervisorChecksStopAtTheTimeLimit(t *testing.T) {
	const full = `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{}}}`
	started := time.Now()
	checks, err, methods := runACPSupervisorChecksOnStandIn(t, full, map[string]any{"session/resume": acpCheckError(-32002), "_looptender/check": "silent"}, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("took %s", time.Since(started))
	}
	if strings.Join(methods, " ") != "initialize session/resume _looptender/check" {
		t.Fatalf("methods sent: %v", methods)
	}
	if checks.LostSession.Outcome != ACPCheckPass || checks.UnknownExtension.Outcome != ACPCheckUnanswered || checks.QuotaStatus.Outcome != ACPCheckUnanswered || checks.Framing.Outcome != ACPCheckUnanswered {
		t.Fatalf("%+v", checks)
	}
}

func TestACPSupervisorChecksReportAFailedHandshake(t *testing.T) {
	if _, err, _ := runACPSupervisorChecksOnStandIn(t, `{"protocolVersion":"one"}`, nil, 10*time.Second); err != ErrACPHandshake {
		t.Fatalf("malformed initialize: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := RunACPSupervisorChecks(ctx, []string{filepath.Join(t.TempDir(), "absent-example-agent")}, nil, t.TempDir()); err != ErrACPNotRunnable {
		t.Fatalf("absent agent: %v", err)
	}
}
