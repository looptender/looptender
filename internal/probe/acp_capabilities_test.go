package probe

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readACPCapabilitiesFromStandIn(t *testing.T, mode, initResult string, timeout time.Duration) (ACPCapabilities, error, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "methods.log")
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	caps, err := ReadACPCapabilities(ctx, []string{self}, map[string]string{
		"KEEPGOING_PROBE_ACP_HELPER": "1",
		"KEEPGOING_PROBE_ACP_MODE":   mode,
		"KEEPGOING_PROBE_ACP_INIT":   initResult,
		"KEEPGOING_PROBE_ACP_LOG":    log,
		"GORACE":                     "atexit_sleep_ms=0",
	}, dir)
	b, _ := os.ReadFile(log)
	return caps, err, string(b)
}

func TestReadACPCapabilitiesSendsOnlyInitialize(t *testing.T) {
	for name, tc := range map[string]struct {
		init string
		want ACPCapabilities
	}{
		"resume and quota": {
			`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{}},"agentInfo":{"name":"example-acp-agent","title":"Example","version":"1.2.3"}}`,
			ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: true, AgentName: "example-acp-agent", AgentVersion: "1.2.3"},
		},
		"load only": {
			`{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}`,
			ACPCapabilities{ProtocolVersion: 1, LoadSession: true},
		},
		"both, with auth status": {
			`{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{},"list":{}},"auth":{"status":{},"logout":{}}}}`,
			ACPCapabilities{ProtocolVersion: 1, Resume: true, LoadSession: true, AuthStatus: true},
		},
		"neither": {
			`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"list":{}},"loadSession":false}}`,
			ACPCapabilities{ProtocolVersion: 1},
		},
		"load as text is not advertised": {
			`{"protocolVersion":1,"agentCapabilities":{"loadSession":"true","sessionCapabilities":{"resume":true}}}`,
			ACPCapabilities{ProtocolVersion: 1},
		},
		"no capabilities object": {
			`{"protocolVersion":1}`,
			ACPCapabilities{ProtocolVersion: 1},
		},
		"another protocol version": {
			`{"protocolVersion":2,"agentCapabilities":{"loadSession":true},"agentInfo":{"name":"example-acp-agent","version":"9.0.0"}}`,
			ACPCapabilities{ProtocolVersion: 2, AgentName: "example-acp-agent", AgentVersion: "9.0.0"},
		},
		"unprintable or long agent info is dropped": {
			`{"protocolVersion":1,"agentCapabilities":{"loadSession":true},"agentInfo":{"name":"example\u001b[31m","version":"` + strings.Repeat("9", 65) + `"}}`,
			ACPCapabilities{ProtocolVersion: 1, LoadSession: true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err, methods := readACPCapabilitiesFromStandIn(t, "", tc.init, 10*time.Second)
			if err != nil {
				t.Fatalf("ReadACPCapabilities: %v", err)
			}
			if got != tc.want {
				t.Fatalf("capabilities = %+v, want %+v", got, tc.want)
			}
			if methods != "initialize\n" {
				t.Fatalf("the agent received %q, want only initialize", methods)
			}
		})
	}
}

func TestReadACPCapabilitiesFailsClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		mode, init string
		timeout    time.Duration
		want       error
	}{
		"authentication required": {"init-auth-error", "", 10 * time.Second, ErrACPAuthRequired},
		"not JSON":                {"non-json", "", 10 * time.Second, ErrACPHandshake},
		"oversized":               {"oversized", "", 10 * time.Second, ErrACPHandshake},
		"capabilities not object": {"", `{"protocolVersion":1,"agentCapabilities":[]}`, 10 * time.Second, ErrACPHandshake},
		"no protocol version":     {"", `{"agentCapabilities":{"loadSession":true}}`, 10 * time.Second, ErrACPHandshake},
		"no answer":               {"hang", "", 500 * time.Millisecond, ErrACPTimedOut},
	} {
		t.Run(name, func(t *testing.T) {
			got, err, methods := readACPCapabilitiesFromStandIn(t, tc.mode, tc.init, tc.timeout)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got != (ACPCapabilities{}) {
				t.Fatalf("a failed handshake reported %+v", got)
			}
			if strings.Contains(methods, "session/") || strings.Contains(methods, "auth/") || strings.Contains(methods, "quota/") {
				t.Fatalf("the agent received %q", methods)
			}
		})
	}
	if _, err := ReadACPCapabilities(context.Background(), []string{filepath.Join(t.TempDir(), "missing-example-agent")}, nil, t.TempDir()); !errors.Is(err, ErrACPNotRunnable) {
		t.Fatalf("missing executable: %v", err)
	}
	if _, err := ReadACPCapabilities(context.Background(), nil, nil, t.TempDir()); !errors.Is(err, ErrACPNotRunnable) {
		t.Fatalf("empty command: %v", err)
	}
}

func TestACPProbeNeedsASessionCapability(t *testing.T) {
	for name, tc := range map[string]struct {
		init        string
		wantOK      bool
		wantDetail  string
		wantMethods string
	}{
		"resume":                 {`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{}}}`, true, "", "initialize\nquota/status\n"},
		"load only":              {`{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"quota":{}}}`, true, "", "initialize\nquota/status\n"},
		"neither":                {`{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"list":{}},"quota":{}}}`, false, "acp initialize: no session capability advertised", "initialize\n"},
		"neither, sign-in known": {`{"protocolVersion":1,"agentCapabilities":{"auth":{},"quota":{}}}`, false, "acp initialize: no session capability advertised", "initialize\n"},
		"capabilities as text":   {`{"protocolVersion":1,"agentCapabilities":{"loadSession":"true","sessionCapabilities":{"resume":true},"quota":{}}}`, false, "acp initialize: no session capability advertised", "initialize\n"},
		"no capabilities":        {`{"protocolVersion":1}`, false, "acp initialize: missing agentCapabilities", "initialize\n"},
		"another version":        {`{"protocolVersion":2,"agentCapabilities":{"loadSession":true,"quota":{}}}`, false, "acp initialize: unsupported protocolVersion", "initialize\n"},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := acpProbeCandidate(t, "healthy", "", "")
			c.ACP.Env["KEEPGOING_PROBE_ACP_INIT"] = tc.init
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if res.OK != tc.wantOK || (!tc.wantOK && res.Detail != tc.wantDetail) {
				t.Fatalf("probe = %+v, want ok=%t detail %q", res, tc.wantOK, tc.wantDetail)
			}
			if !tc.wantOK && res.ErrorClass != "unknown" {
				t.Fatalf("class = %q, want unknown so the candidate is never taken for a limit", res.ErrorClass)
			}
			b, _ := os.ReadFile(log)
			if string(b) != tc.wantMethods {
				t.Fatalf("the agent received %q, want %q", b, tc.wantMethods)
			}
		})
	}
}

func TestACPProbeAsksForSignInStatusOnlyWhenAdvertised(t *testing.T) {
	for name, tc := range map[string]struct {
		capabilities string
		wantMethods  string
	}{
		"auth.status advertised":           {`"auth":{"status":{}}`, "initialize\nauth/status\nquota/status\n"},
		"auth.status beside logout":        {`"auth":{"logout":{},"status":{}}`, "initialize\nauth/status\nquota/status\n"},
		"auth with nothing in it":          {`"auth":{}`, "initialize\nquota/status\n"},
		"auth with logout only":            {`"auth":{"logout":{}}`, "initialize\nquota/status\n"},
		"auth.status null":                 {`"auth":{"status":null}`, "initialize\nquota/status\n"},
		"auth.status true":                 {`"auth":{"status":true}`, "initialize\nquota/status\n"},
		"auth as text":                     {`"auth":"status"`, "initialize\nquota/status\n"},
		"a top-level authStatus marker":    {`"authStatus":{}`, "initialize\nquota/status\n"},
		"an authStatus marker under _meta": {`"_meta":{"authStatus":{}}`, "initialize\nquota/status\n"},
		"no auth capability":               {`"promptCapabilities":{}`, "initialize\nquota/status\n"},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := acpProbeCandidate(t, "auth-ok-quota-ok", "", "")
			c.ACP.Env["KEEPGOING_PROBE_ACP_INIT"] = `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{},` + tc.capabilities + `}}`
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if !res.OK {
				t.Fatalf("probe = %+v, want ok", res)
			}
			b, _ := os.ReadFile(log)
			if string(b) != tc.wantMethods {
				t.Fatalf("the agent received %q, want %q", b, tc.wantMethods)
			}
		})
	}
}

func TestReadACPCapabilitiesReadsSignInStatusFromAuthStatusOnly(t *testing.T) {
	for capabilities, want := range map[string]bool{
		`"auth":{"status":{}}`:      true,
		`"auth":{}`:                 false,
		`"auth":{"logout":{}}`:      false,
		`"auth":{"status":null}`:    false,
		`"authStatus":{}`:           false,
		`"_meta":{"authStatus":{}}`: false,
	} {
		caps, err := acpCapabilitiesFromInitialize(map[string]json.RawMessage{
			"protocolVersion":   json.RawMessage(`1`),
			"agentCapabilities": json.RawMessage(`{"loadSession":true,` + capabilities + `}`),
		})
		if err != nil || caps.AuthStatus != want {
			t.Fatalf("%s: AuthStatus = %v, err = %v", capabilities, caps.AuthStatus, err)
		}
	}
}
