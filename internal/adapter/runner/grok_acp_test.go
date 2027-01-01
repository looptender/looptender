package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const (
	grokSession    = "01a26235-0000-7000-8000-fictional0001"
	grokInit       = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"list":{},"resume":{},"close":{}}},"authMethods":[{"id":"grok.com","name":"Example sign-in"}],"_meta":{"agentVersion":"0.0.0-fictional"}}}`
	grokInitQuota  = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"quota":{},"sessionCapabilities":{"list":{},"resume":{},"close":{}}},"authMethods":[{"id":"grok.com","name":"Example sign-in"}],"_meta":{"agentVersion":"0.0.0-fictional"}}}`
	grokInitNoAuth = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}},"authMethods":[]}}`
	grokAuthNeeded = `{"jsonrpc":"2.0","id":"keepgoing-open","error":{"code":-32000,"message":"Authentication required","data":"no auth method id provided"}}`
	grokAuthOK     = `{"jsonrpc":"2.0","id":"keepgoing-auth","result":{"_meta":{"auth_mode":"External","email":null}}}`
	grokSetup      = `{"jsonrpc":"2.0","method":"_x.ai/session/setup","params":{"method":"session/new","phase":"auth","sessionId":null}}`
	grokRetry      = `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + grokSession + `","update":{"sessionUpdate":"retry_state","type":"retrying","error_type":"rate_limited"}}}`
	grokRetryAPI   = `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + grokSession + `","update":{"sessionUpdate":"retry_state","type":"failed","error_type":"api"}}}`
	grokExhausted  = `{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"` + grokSession + `","update":{"sessionUpdate":"retry_state","type":"exhausted","attempts":0,"reason":"stand-in","is_rate_limited":true}}}`
	grokSuspended  = `{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"Account suspended for policy violation"}}`
	grokPromptOK   = `{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"end_turn"}}`
	grokLimited    = `{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"Rate limited","data":"API error (status 429 Too Many Requests): stand-in"}}`
)

func grokOpened(session, model string) string {
	return `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"` + session + `","models":{"currentModelId":"` + model + `"},"configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"` + model + `","options":[{"value":"` + model + `","name":"Example"}]}]}}`
}

func grokHTTPError(status int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32603,"message":"Internal error","data":{"message":"API error (status %d)","http_status":%d}}}`, status, status)
}

func grokExchange(t *testing.T, saved string, want GrokACPSettings, frames ...string) (GrokACPOutcome, error, string) {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(frames, "\n") + "\n")
	cwd := filepath.Join(t.TempDir(), "café-项目")
	if want.Latch == nil {
		want.Latch = func() error { return nil }
	}
	got, err := ExchangeGrokACP(context.Background(), in, &out, saved, cwd, "fictional task", want, func(context.Context, AntigravityACPCheckpoint) error { return nil })
	return got, err, out.String()
}

func methodsSent(t *testing.T, written string) []string {
	t.Helper()
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(written), "\n") {
		var v map[string]any
		if json.Unmarshal([]byte(line), &v) != nil {
			t.Fatalf("written frame is not JSON: %q", line)
		}
		if m, ok := v["method"].(string); ok {
			out = append(out, m)
		}
	}
	return out
}

func TestGrokACPGateReadsOnlyA429AsALimit(t *testing.T) {
	signedIn := GrokACPSettings{Authenticate: true}
	opened := grokOpened(grokSession, "grok-example")
	for _, tc := range []struct {
		name     string
		frames   []string
		limited  bool
		returned bool
		failed   bool
	}{
		{"end_turn", []string{grokInit, grokSetup, opened, grokPromptOK}, false, true, false},
		{"429 as -32003 with quota advertised", []string{grokInitQuota, grokSetup, opened, grokRetry, grokLimited}, true, false, false},
		{"-32003 with quota advertised and no retry state", []string{grokInitQuota, opened, grokLimited}, true, false, false},
		{"429 as -32003 with a rate_limited retry state", []string{grokInit, grokSetup, opened, grokRetry, grokLimited}, true, false, false},
		{"429 as -32003 that Grok Build did not retry", []string{grokInit, opened, grokExhausted, grokLimited}, true, false, false},
		{"exhausted without the rate limit flag", []string{grokInit, opened, strings.Replace(grokExhausted, `"is_rate_limited":true`, `"is_rate_limited":false`, 1), grokLimited}, false, false, true},
		{"exhausted with the flag as a string", []string{grokInit, opened, strings.Replace(grokExhausted, `"is_rate_limited":true`, `"is_rate_limited":"true"`, 1), grokLimited}, false, false, true},
		{"exhausted with the flag and an api error type", []string{grokInit, opened, strings.Replace(grokExhausted, `"attempts":0`, `"error_type":"api"`, 1), grokLimited}, false, false, true},
		{"the flag on a retry that is not exhausted", []string{grokInit, opened, strings.Replace(grokExhausted, `"type":"exhausted"`, `"type":"failed"`, 1), grokLimited}, false, false, true},
		{"exhausted for another session", []string{grokInit, opened, strings.Replace(grokExhausted, grokSession, "another-session", 1), grokLimited}, false, false, true},
		{"exhausted with the flag and a 503", []string{grokInit, opened, grokExhausted, grokHTTPError(503)}, false, false, true},
		{"-32003 with neither", []string{grokInit, grokSetup, opened, grokLimited}, false, false, true},
		{"a suspension as -32003 with neither", []string{grokInit, opened, grokSuspended}, false, false, true},
		{"a suspension as -32003 after an api retry state", []string{grokInit, opened, grokRetryAPI, grokSuspended}, false, false, true},
		{"a rate_limited retry state for another session", []string{grokInit, opened, strings.Replace(grokRetry, grokSession, "another-session", 1), grokLimited}, false, false, true},
		{"a rate_limited retry state before the prompt", []string{grokInit, grokRetry, opened, grokLimited}, false, false, true},
		{"rate_limited on an update that is not a retry state", []string{grokInit, opened, strings.Replace(grokRetry, `"sessionUpdate":"retry_state"`, `"sessionUpdate":"turn_completed"`, 1), grokLimited}, false, false, true},
		{"a rate_limited retry state on another x.ai method", []string{grokInit, opened, strings.Replace(grokRetry, `"_x.ai/session_notification"`, `"_x.ai/session/other"`, 1), grokLimited}, false, false, true},
		{"a rate_limited retry state with a 503", []string{grokInit, opened, grokRetry, grokHTTPError(503)}, false, false, true},
		{"403", []string{grokInit, opened, grokHTTPError(403)}, false, false, true},
		{"500", []string{grokInit, opened, grokHTTPError(500)}, false, false, true},
		{"503", []string{grokInit, opened, grokHTTPError(503)}, false, false, true},
		{"529", []string{grokInit, opened, grokHTTPError(529)}, false, false, true},
		{"refusal", []string{grokInit, opened, `{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"refusal"}}`}, false, false, false},
		{"-32003 answering the session open", []string{grokInit, `{"jsonrpc":"2.0","id":"keepgoing-open","error":{"code":-32003,"message":"Rate limited"}}`}, false, false, true},
		{"-32003 with a foreign id", []string{grokInit, opened, `{"jsonrpc":"2.0","id":"other","error":{"code":-32003,"message":"Rate limited"}}`}, false, false, true},
		{"-32003 as a string", []string{grokInit, opened, `{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":"-32003","message":"Rate limited"}}`}, false, false, true},
		{"an x.ai request", []string{grokInit, opened, `{"jsonrpc":"2.0","id":7,"method":"_x.ai/fs/read_file","params":{"path":"/example"}}`}, false, false, true},
	} {
		got, err, _ := grokExchange(t, "", signedIn, tc.frames...)
		if got.RateLimited != tc.limited || got.TurnReturned != tc.returned || (err != nil) != tc.failed {
			t.Errorf("%s: limited=%v returned=%v err=%v", tc.name, got.RateLimited, got.TurnReturned, err)
		}
		if tc.name == "refusal" && (!got.Refused || got.RateLimited) {
			t.Errorf("refusal: a refusal is recorded and is never a limit: %+v", got)
		}
	}
}

func TestGrokACPGateAuthenticatesOnlyWhenTheOpenSaysSignInIsNeeded(t *testing.T) {
	opened := grokOpened(grokSession, "grok-example")
	optIn := GrokACPSettings{Authenticate: true}
	got, err, written := grokExchange(t, "", GrokACPSettings{}, grokInit, opened, grokPromptOK)
	if err != nil || !got.TurnReturned || strings.Join(methodsSent(t, written), ",") != "initialize,session/new,session/prompt" {
		t.Fatalf("a signed-in login runs a turn with the opt-in off: %+v %v %q", got, err, written)
	}
	got, err, written = grokExchange(t, "", optIn, grokInit, opened, grokPromptOK)
	if err != nil || !got.TurnReturned || strings.Contains(written, "authenticate") {
		t.Fatalf("an offered method alone is never authenticated: %+v %v %q", got, err, written)
	}
	got, err, written = grokExchange(t, "", GrokACPSettings{}, grokInit, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
	if err == nil || !got.SignInNeeded || strings.Contains(written, "authenticate") || strings.Contains(written, "session/prompt") {
		t.Fatalf("sign-in needed with the opt-in off holds: %+v %v %q", got, err, written)
	}
	got, err, written = grokExchange(t, "", optIn, grokInit, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
	if err != nil || !got.TurnReturned {
		t.Fatalf("opted in: %+v %v", got, err)
	}
	if sent := methodsSent(t, written); strings.Join(sent, ",") != "initialize,session/new,authenticate,session/new,session/prompt" {
		t.Fatalf("order: %v", sent)
	}
	got, err, written = grokExchange(t, "", optIn, grokInit, grokAuthNeeded, grokAuthOK, grokAuthNeeded, opened, grokPromptOK)
	if err == nil || !got.SignInNeeded || strings.Count(written, "authenticate") != 1 {
		t.Fatalf("authenticate is sent once: %+v %v %q", got, err, written)
	}
	got, err, written = grokExchange(t, "", optIn, grokInitNoAuth, grokAuthNeeded, opened, grokPromptOK)
	if err == nil || !got.SignInNeeded || strings.Contains(written, "authenticate") {
		t.Fatalf("no offered method: %+v %v", got, err)
	}
	other := strings.Replace(grokAuthNeeded, "-32000", "-32001", 1)
	got, err, _ = grokExchange(t, "", optIn, grokInit, other, opened, grokPromptOK)
	if err == nil || got.SignInNeeded {
		t.Fatalf("another error code is not sign-in: %+v %v", got, err)
	}
	text := strings.Replace(grokAuthNeeded, `"code":-32000`, `"code":-32603`, 1)
	got, err, _ = grokExchange(t, "", optIn, grokInit, text, opened, grokPromptOK)
	if err == nil || got.SignInNeeded {
		t.Fatalf("the message text alone is not sign-in: %+v %v", got, err)
	}
	got, err, _ = grokExchange(t, "", optIn, grokInit, grokAuthNeeded, `{"jsonrpc":"2.0","id":7,"method":"_x.ai/fs/read_file","params":{}}`)
	if err == nil || got.SignInNeeded {
		t.Fatalf("a protocol fault after authenticate is not a sign-in failure: %+v %v", got, err)
	}
	got, err, _ = grokExchange(t, "", optIn, grokInit, grokAuthNeeded)
	if err == nil || !got.SignInNeeded {
		t.Fatalf("an unanswered authenticate is a sign-in failure: %+v %v", got, err)
	}
	got, err, _ = grokExchange(t, "", optIn, grokInit, grokAuthNeeded, `{"jsonrpc":"2.0","id":"keepgoing-auth","error":{"code":-32000,"message":"Authentication required"}}`)
	if err == nil || !got.SignInNeeded {
		t.Fatalf("a refused sign-in: %+v %v", got, err)
	}
	two := strings.Replace(grokInit, `[{"id":"grok.com","name":"Example sign-in"}]`, `[{"id":"grok.com","name":"A"},{"id":"other","name":"B"}]`, 1)
	got, err, written = grokExchange(t, "", optIn, two, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
	if err == nil || got.SignInNeeded || got.TurnReturned || strings.Join(methodsSent(t, written), ",") != "initialize,session/new" {
		t.Fatalf("two sign-in methods are never chosen between, and are not a sign-in failure: %+v %v %q", got, err, written)
	}
}

func grokInit116(methods, defaultMethod string) string {
	return `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"mcpCapabilities":{"http":true,"sse":true},"sessionCapabilities":{"list":{},"resume":{},"close":{}},"auth":{},"_meta":{}},"authMethods":[` + methods + `],"_meta":{"agentVersion":"0.0.0-fictional","defaultAuthMethodId":` + defaultMethod + `,"modelState":{"currentModelId":"grok-example","availableModels":[{"modelId":"grok-example","name":"Example"}]}}}}`
}

func TestGrokACPGateFollowsTheLoginStatesOfGrok116(t *testing.T) {
	const (
		browser = `{"id":"grok.com","name":"Example sign-in","description":"Fictional"}`
		cached  = `{"id":"cached_token","name":"Example cached sign-in","description":"Fictional"}`
		tagged  = `{"id":"grok.com","name":"Example sign-in","description":"Fictional","_meta":{"external_provider":true}}`
	)
	opened := grokOpened(grokSession, "grok-example")
	for _, tc := range []struct {
		name   string
		init   string
		answer string
		sent   string
		turn   bool
		signIn bool
	}{
		{"no login", grokInit116(browser, "null"), grokAuthNeeded, "initialize,session/new", false, true},
		{"a token command and no login file", grokInit116(tagged, "null"), grokAuthNeeded, "initialize,session/new", false, true},
		{"a token command and a login file", grokInit116(cached+","+tagged, `"cached_token"`), opened, "initialize,session/new,session/prompt", true, false},
		{"a stored login file", grokInit116(cached+","+browser, `"cached_token"`), opened, "initialize,session/new,session/prompt", true, false},
		{"several methods and sign-in needed", grokInit116(cached+","+browser, `"cached_token"`), grokAuthNeeded, "initialize,session/new", false, false},
	} {
		for _, want := range []GrokACPSettings{{Model: "grok-example"}, {Model: "grok-example", Authenticate: true}} {
			if tc.signIn && want.Authenticate {
				continue
			}
			frames := []string{tc.init, grokSetup, tc.answer, grokPromptOK}
			if !tc.turn {
				frames = []string{tc.init, grokSetup, tc.answer, grokAuthOK, opened, grokPromptOK}
			}
			got, err, written := grokExchange(t, "", want, frames...)
			if got.TurnReturned != tc.turn || (err == nil) != tc.turn || got.SignInNeeded != tc.signIn || strings.Join(methodsSent(t, written), ",") != tc.sent {
				t.Errorf("%s (authenticate %v): %+v err=%v sent=%v", tc.name, want.Authenticate, got, err, methodsSent(t, written))
			}
		}
	}
	for name, methods := range map[string]string{
		"an empty id":                    cached + `,{"id":"","name":"B"}`,
		"an id that is not a string":     cached + `,{"id":7,"name":"B"}`,
		"a method that is not an object": cached + `,"grok.com"`,
		"no id":                          cached + `,{"name":"B"}`,
		"a malformed entry first":        `{"id":7,"name":"B"},` + cached,
	} {
		got, err, written := grokExchange(t, "", GrokACPSettings{}, grokInit116(methods, `"cached_token"`), opened, grokPromptOK)
		if err == nil || got.TurnReturned || strings.Join(methodsSent(t, written), ",") != "initialize" {
			t.Errorf("%s: %+v err=%v sent=%v", name, got, err, methodsSent(t, written))
		}
	}
	many := strings.Repeat(cached+",", grokACPAuthMethodLimit) + browser
	if got, err, written := grokExchange(t, "", GrokACPSettings{}, grokInit116(many, `"cached_token"`), opened, grokPromptOK); err == nil || got.TurnReturned || strings.Join(methodsSent(t, written), ",") != "initialize" {
		t.Errorf("more methods than the limit: %+v err=%v sent=%v", got, err, methodsSent(t, written))
	}
	limit := strings.Repeat(cached+",", grokACPAuthMethodLimit-1) + browser
	if got, err, written := grokExchange(t, "", GrokACPSettings{}, grokInit116(limit, `"cached_token"`), opened, grokPromptOK); err != nil || !got.TurnReturned || strings.Join(methodsSent(t, written), ",") != "initialize,session/new,session/prompt" {
		t.Errorf("as many methods as the limit: %+v err=%v sent=%v", got, err, methodsSent(t, written))
	}
	several := grokInit116(cached+","+browser, `"cached_token"`)
	for _, want := range []GrokACPSettings{{}, {Authenticate: true}} {
		for _, code := range []string{"-32001", "-32002", "-32603"} {
			other := strings.Replace(grokAuthNeeded, "-32000", code, 1)
			if got, err, written := grokExchange(t, "", want, several, other, grokAuthOK, opened, grokPromptOK); err == nil || got.TurnReturned || got.SignInNeeded || strings.Join(methodsSent(t, written), ",") != "initialize,session/new" {
				t.Errorf("several methods and open error %s (authenticate %v): %+v err=%v sent=%v", code, want.Authenticate, got, err, methodsSent(t, written))
			}
		}
		got, err, written := grokExchange(t, grokSession, want, several, opened, grokPromptOK)
		if err != nil || !got.TurnReturned || got.SessionID != grokSession || strings.Join(methodsSent(t, written), ",") != "initialize,session/resume,session/prompt" {
			t.Errorf("several methods on resume (authenticate %v): %+v err=%v sent=%v", want.Authenticate, got, err, methodsSent(t, written))
		}
		got, err, written = grokExchange(t, grokSession, want, several, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
		if err == nil || got.TurnReturned || got.SignInNeeded || strings.Join(methodsSent(t, written), ",") != "initialize,session/resume" {
			t.Errorf("several methods and sign-in needed on resume (authenticate %v): %+v err=%v sent=%v", want.Authenticate, got, err, methodsSent(t, written))
		}
	}
}

func TestGrokACPGateChecksTheModelAndResumesExactly(t *testing.T) {
	got, err, written := grokExchange(t, "", GrokACPSettings{Authenticate: true, Model: "grok-other"}, grokInit, grokOpened(grokSession, "grok-example"), grokPromptOK)
	if err == nil || !got.ModelMismatch || strings.Contains(written, "session/prompt") {
		t.Fatalf("another model is never prompted: %+v %v", got, err)
	}
	update := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSession + `","update":{"sessionUpdate":"session_info_update"}}}`
	got, err, written = grokExchange(t, grokSession, GrokACPSettings{Authenticate: true}, grokInit, update, grokOpened(grokSession, "grok-example"), grokPromptOK)
	if err != nil || !got.TurnReturned || got.SessionID != grokSession || !strings.Contains(written, `"method":"session/resume"`) || strings.Contains(written, "session/new") {
		t.Fatalf("resume: %+v %v %q", got, err, written)
	}
	foreign := strings.Replace(update, grokSession, "another-session", 1)
	if _, err, _ = grokExchange(t, grokSession, GrokACPSettings{Authenticate: true}, grokInit, foreign, grokOpened(grokSession, "grok-example"), grokPromptOK); err == nil {
		t.Fatal("an update for another session during resume is refused")
	}
}

func TestGrokACPGateBoundsSetupNotifications(t *testing.T) {
	frames := []string{grokInit}
	for i := 0; i <= grokACPSetupFrameLimit; i++ {
		frames = append(frames, grokSetup)
	}
	if _, err, _ := grokExchange(t, "", GrokACPSettings{Authenticate: true}, append(frames, grokOpened(grokSession, "grok-example"), grokPromptOK)...); err == nil {
		t.Fatal("setup notifications are bounded")
	}
	frames = []string{grokInitQuota, grokOpened(grokSession, "grok-example")}
	for i := 0; i <= grokACPSetupFrameLimit; i++ {
		frames = append(frames, grokRetry)
	}
	if got, err, _ := grokExchange(t, "", GrokACPSettings{Authenticate: true}, append(frames, grokLimited)...); err != nil || !got.RateLimited {
		t.Fatalf("notifications during a turn are bounded per frame only: %+v %v", got, err)
	}
}

func TestGrokStoredLoginIsAFileCheckOnly(t *testing.T) {
	home := t.TempDir()
	if GrokStoredLogin(map[string]string{"GROK_HOME": home}) {
		t.Fatal("an empty home has no login")
	}
	if err := os.Mkdir(filepath.Join(home, "auth.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if GrokStoredLogin(map[string]string{"GROK_HOME": home}) {
		t.Fatal("a directory is not a login")
	}
	other := t.TempDir()
	write(t, filepath.Join(other, "auth.json"), `{"fictional":true}`)
	if !GrokStoredLogin(map[string]string{"GROK_HOME": other}) {
		t.Fatal("a stored login file")
	}
}

func grokStandIn() {
	mode := os.Getenv("KEEPGOING_GROK_MODE")
	in := json.NewDecoder(os.Stdin)
	send := func(s string) { _, _ = os.Stdout.WriteString(s + "\n") }
	_, stored := os.Stat(filepath.Join(os.Getenv("GROK_HOME"), "auth.json"))
	signedIn := stored == nil && mode != "auth_needed" && mode != "auth_hangs"
	for {
		var req map[string]any
		if in.Decode(&req) != nil {
			os.Exit(0)
		}
		switch req["method"] {
		case "initialize":
			send(grokSetup)
			if strings.HasPrefix(mode, "limited") && mode != "limited_retry_state" && mode != "limited_bare" {
				send(grokInitQuota)
			} else {
				send(grokInit)
			}
		case "authenticate":
			if f := os.Getenv("KEEPGOING_GROK_AUTH_LOG"); f != "" {
				_ = os.WriteFile(f, []byte("authenticate"), 0o600)
			}
			if mode == "auth_hangs" {
				time.Sleep(30 * time.Second)
				os.Exit(0)
			}
			signedIn = true
			send(grokAuthOK)
		case "session/new":
			if !signedIn {
				send(grokAuthNeeded)
				continue
			}
			send(grokSetup)
			send(grokOpened(grokSession, "grok-example"))
		case "session/resume":
			if !signedIn {
				send(grokAuthNeeded)
				continue
			}
			send(grokOpened(grokSession, "grok-example"))
		case "session/prompt":
			switch mode {
			case "limited_bare":
			case "suspended":
				send(grokRetryAPI)
			default:
				send(grokRetry)
			}
			switch mode {
			case "limited", "limited_retry_state", "limited_bare":
				send(grokLimited)
			case "suspended":
				send(grokSuspended)
			case "limited_reset":
				send(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"Rate limited","data":{"poolId":"example-pool","meterId":"example-meter","resetsAt":"` + time.Now().Add(3*time.Hour).UTC().Format(time.RFC3339) + `"}}}`)
			case "limited_past":
				send(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"Rate limited","data":{"resetsAt":"2020-01-02T03:04:05Z"}}}`)
			case "overloaded":
				send(grokHTTPError(503))
			case "used":
				send(grokPromptUsed)
			case "refused":
				send(`{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"refusal"}}`)
			default:
				send(grokPromptOK)
			}
		}
	}
}

func newGrokRunner(t *testing.T, mode string, signedIn bool) *Antigravity {
	t.Helper()
	return newGrokRunnerWith(t, mode, signedIn, true, 20*time.Second)
}

func newGrokRunnerWith(t *testing.T, mode string, signedIn, optIn bool, handshake time.Duration) *Antigravity {
	t.Helper()
	root := filepath.Join(t.TempDir(), "café-项目")
	home := filepath.Join(root, "grok-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if signedIn {
		write(t, filepath.Join(home, "auth.json"), `{"fictional":true}`)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"KEEPGOING_TEST_HELPER": "grok-acp", "KEEPGOING_GROK_MODE": mode, "GROK_HOME": home, "KEEPGOING_GROK_AUTH_LOG": filepath.Join(root, "auth-sent")}
	a := NewAntigravity(AntigravityConfig{Command: []string{self, "agent", "--no-leader", "stdio"}, Workdir: root, Env: env, Profile: ACPProfileGrok, Authenticate: optIn, HandshakeTimeout: handshake, ExitTimeout: 10 * time.Second}, filepath.Join(root, "state", "targets", "primary"))
	t.Cleanup(func() { _ = a.Stop(context.Background()) })
	return a
}

func settle(t *testing.T, a *Antigravity) decide.Observation {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		obs, err := NewAntigravity(a.cfg, string(a.dir)).Observe(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if obs.State != decide.Active {
			return obs
		}
	}
	t.Fatal("the turn never ended")
	return decide.Observation{}
}

func TestGrokRunnerClassifiesOnlyARateLimit(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		signedIn bool
		state    decide.State
		class    decide.ErrorClass
		reset    bool
	}{
		{"ok", true, decide.Idle, decide.ErrNone, false},
		{"limited", true, decide.Error, decide.ErrRateLimit, true},
		{"limited_retry_state", true, decide.Error, decide.ErrRateLimit, true},
		{"limited_bare", true, decide.Error, decide.ErrUnknown, false},
		{"suspended", true, decide.Error, decide.ErrUnknown, false},
		{"overloaded", true, decide.Error, decide.ErrUnknown, false},
		{"refused", true, decide.Error, decide.ErrRefused, false},
		{"ok", false, decide.Error, decide.ErrAuth, false},
	} {
		a := newGrokRunner(t, tc.mode, tc.signedIn)
		if a.Name() != "cursor" {
			t.Fatalf("name %q", a.Name())
		}
		if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
			t.Fatalf("%s: send: %v", tc.mode, err)
		}
		obs := settle(t, a)
		if obs.State != tc.state || obs.ErrorClass != tc.class || obs.ResetUnknown != tc.reset || !obs.ResetsAt.IsZero() {
			t.Errorf("%s signed in %v: %+v", tc.mode, tc.signedIn, obs)
		}
	}
}

func TestGrokRunnerAuthenticatesOnlyWhenAPersonOptedIn(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mode          string
		signedIn      bool
		optIn         bool
		class         decide.ErrorClass
		authenticated bool
	}{
		{"signed in, no opt-in", "ok", true, false, decide.ErrNone, false},
		{"signed in, opt-in", "ok", true, true, decide.ErrNone, false},
		{"sign-in needed, no opt-in", "auth_needed", true, false, decide.ErrAuth, false},
		{"sign-in needed, opt-in, no stored login", "ok", false, true, decide.ErrAuth, false},
		{"sign-in needed, opt-in and stored login", "auth_needed", true, true, decide.ErrNone, true},
		{"authenticate never answers", "auth_hangs", true, true, decide.ErrAuth, true},
	} {
		a := newGrokRunnerWith(t, tc.mode, tc.signedIn, tc.optIn, 3*time.Second)
		if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
			t.Fatalf("%s: send: %v", tc.name, err)
		}
		obs := settle(t, a)
		if obs.ErrorClass != tc.class {
			t.Errorf("%s: %+v", tc.name, obs)
		}
		_, err := os.Stat(filepath.Join(a.cfg.Workdir, "auth-sent"))
		if (err == nil) != tc.authenticated {
			t.Errorf("%s: authenticate sent %v", tc.name, err == nil)
		}
	}
}

func TestGrokReadsAQuotaResetOnlyWhenItIsAFutureRFC3339Time(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		reset bool
	}{
		{"limited", false},
		{"limited_reset", true},
		{"limited_past", false},
	} {
		a := newGrokRunner(t, tc.mode, true)
		if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
			t.Fatalf("%s: send: %v", tc.mode, err)
		}
		obs := settle(t, a)
		if obs.ErrorClass != decide.ErrRateLimit || obs.ResetUnknown == tc.reset || obs.ResetsAt.IsZero() != !tc.reset {
			t.Errorf("%s: %+v", tc.mode, obs)
		}
		if tc.reset && (obs.ResetsAt.Before(time.Now().Add(2*time.Hour)) || obs.ResetsAt.After(time.Now().Add(4*time.Hour))) {
			t.Errorf("%s: reset %v", tc.mode, obs.ResetsAt)
		}
	}
}

func TestACPQuotaResetIsStrict(t *testing.T) {
	for _, tc := range []struct {
		data string
		ok   bool
	}{
		{`{"resetsAt":"2030-01-02T03:04:05Z"}`, true},
		{`{"resetsAt":"2030-01-02T03:04:05+02:00","poolId":"example"}`, true},
		{`"API error (status 429 Too Many Requests)"`, false},
		{`{"resetsAt":"in an hour"}`, false},
		{`{"resetsAt":1893553445}`, false},
		{`{"resetsAt":"2030-01-02 03:04:05"}`, false},
		{`{"resetsAt":"0001-01-01T00:00:00Z"}`, false},
		{`{}`, false},
		{`null`, false},
	} {
		body := map[string]json.RawMessage{"code": json.RawMessage(`-32003`), "data": json.RawMessage(tc.data)}
		at, ok := acpQuotaReset(body)
		if ok != tc.ok || ok == at.IsZero() {
			t.Errorf("%s: %v %v", tc.data, at, ok)
		}
	}
	if _, ok := acpFutureReset(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)); ok {
		t.Error("a past reset was accepted")
	}
	if acpResetHorizon != 35*24*time.Hour {
		t.Fatalf("reset horizon %v, want 35 days", acpResetHorizon)
	}
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		at time.Time
		ok bool
	}{
		"in five hours":         {now.Add(5 * time.Hour), true},
		"in seven days":         {now.Add(7 * 24 * time.Hour), true},
		"in a 31-day month":     {now.Add(31 * 24 * time.Hour), true},
		"at the horizon":        {now.Add(acpResetHorizon), true},
		"just past the horizon": {now.Add(acpResetHorizon + time.Second), false},
		"in year 9999":          {time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), false},
		"now":                   {now, false},
	} {
		if at, ok := acpFutureReset(tc.at, now); ok != tc.ok || (ok && !at.Equal(tc.at)) {
			t.Errorf("%s: %v %v", name, at, ok)
		}
	}
}

func TestGrokGateLatchesBeforeAuthenticateAndReleasesAfterTheOpen(t *testing.T) {
	opened := grokOpened(grokSession, "grok-example")
	var calls []string
	want := GrokACPSettings{Authenticate: true, Latch: func() error { calls = append(calls, "latch"); return nil }, Release: func() error { calls = append(calls, "release"); return nil }}
	got, err, _ := grokExchange(t, "", want, grokInit, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
	if err != nil || !got.TurnReturned || strings.Join(calls, ",") != "latch,release" {
		t.Fatalf("signed in after authenticate: %+v %v %v", got, err, calls)
	}
	calls = nil
	got, err, _ = grokExchange(t, "", want, grokInit, grokAuthNeeded, grokAuthOK, grokAuthNeeded)
	if err == nil || !got.SignInNeeded || strings.Join(calls, ",") != "latch" {
		t.Fatalf("still needs sign-in: the latch stays: %+v %v %v", got, err, calls)
	}
	calls = nil
	got, err, written := grokExchange(t, "", GrokACPSettings{Authenticate: true, Latch: func() error { return os.ErrPermission }}, grokInit, grokAuthNeeded, grokAuthOK, opened, grokPromptOK)
	if err == nil || !got.SignInNeeded || strings.Contains(written, "authenticate") {
		t.Fatalf("a latch that cannot be recorded sends nothing: %+v %v %q", got, err, written)
	}
}

func TestGrokAuthenticateIsLatchedUntilAPersonResumes(t *testing.T) {
	a := newGrokRunnerWith(t, "auth_hangs", true, true, 3*time.Second)
	state := filepath.Dir(filepath.Dir(string(a.dir)))
	if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
		t.Fatal(err)
	}
	if obs := settle(t, a); obs.ErrorClass != decide.ErrAuth || !a.dir.GrokAuthLatched() {
		t.Fatalf("unanswered authenticate: %+v latched %v", obs, a.dir.GrokAuthLatched())
	}
	authLog := filepath.Join(a.cfg.Workdir, "auth-sent")
	again := func() decide.Observation {
		t.Helper()
		_ = os.Remove(authLog)
		cfg := a.cfg
		cfg.Env = maps.Clone(a.cfg.Env)
		cfg.Env["KEEPGOING_GROK_MODE"] = "auth_needed"
		b := NewAntigravity(cfg, string(a.dir))
		if err := b.Send(context.Background(), "fictional task", "auto"); err != nil {
			t.Fatal(err)
		}
		return settle(t, b)
	}
	if obs := again(); obs.ErrorClass != decide.ErrAuth {
		t.Fatalf("latched: %+v", obs)
	}
	if _, err := os.Stat(authLog); err == nil {
		t.Fatal("authenticate was sent again while latched")
	}
	if err := ReleaseGrokAuthLatches(state); err != nil || a.dir.GrokAuthLatched() {
		t.Fatalf("release: %v", err)
	}
	if obs := again(); obs.ErrorClass != decide.ErrNone {
		t.Fatalf("after a person resumed: %+v", obs)
	}
	if _, err := os.Stat(authLog); err != nil || a.dir.GrokAuthLatched() {
		t.Fatalf("after a person resumed authenticate is sent once and the latch released: %v latched %v", err, a.dir.GrokAuthLatched())
	}
}

func TestGrokSessionIsBoundToTheGrokHomeItWasCreatedUnder(t *testing.T) {
	a := newGrokRunner(t, "ok", true)
	if err := a.Send(context.Background(), "fictional task", "auto"); err != nil {
		t.Fatal(err)
	}
	if obs := settle(t, a); obs.State != decide.Idle {
		t.Fatalf("first turn: %+v", obs)
	}
	if s, err := a.dir.antigravitySession(); err != nil || s != grokSession {
		t.Fatalf("session %q %v", s, err)
	}
	moved := func(home string) *Antigravity {
		cfg := a.cfg
		cfg.Env = maps.Clone(a.cfg.Env)
		cfg.Env["GROK_HOME"] = home
		return NewAntigravity(cfg, string(a.dir))
	}
	other := filepath.Join(t.TempDir(), "grok-home-b")
	b := moved(other)
	obs, err := b.Observe(context.Background())
	if err != nil || !obs.SessionLost {
		t.Fatalf("another GROK_HOME: %+v %v", obs, err)
	}
	if err := b.Send(context.Background(), "fictional task", "auto"); !errors.Is(err, errGrokHomeMoved) {
		t.Fatalf("send under another GROK_HOME: %v", err)
	}
	if obs, _ := b.Observe(context.Background()); !obs.SessionLost || obs.State == decide.Active {
		t.Fatalf("nothing was started: %+v", obs)
	}
	same := moved(a.cfg.Env["GROK_HOME"] + string(filepath.Separator))
	if obs, err := same.Observe(context.Background()); err != nil || obs.SessionLost {
		t.Fatalf("the same GROK_HOME, cleaned: %+v %v", obs, err)
	}
	if err := os.Remove(a.dir.path(grokACPSessionHomeName)); err != nil {
		t.Fatal(err)
	}
	if obs, _ := a.Observe(context.Background()); !obs.SessionLost {
		t.Fatalf("a saved session with no recorded GROK_HOME is not resumed: %+v", obs)
	}
}

func TestGrokRunnerNamesItsOwnEvidenceSource(t *testing.T) {
	for profile, want := range map[string]string{ACPProfileGrok: "grok_acp", ACPProfileGeneric: "acp", "": "antigravity_acp"} {
		a := &Antigravity{cfg: AntigravityConfig{Profile: profile}}
		if got := a.evidenceSource(); got != want {
			t.Errorf("profile %q: source %q, want %q", profile, got, want)
		}
	}
}
