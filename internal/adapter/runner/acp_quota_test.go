package runner

import (
	"fmt"
	"testing"
	"time"
)

const acpQuotaInitResponse = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":{}}}}`

const acpQuotaUpdate = `{"jsonrpc":"2.0","method":"quota/status_update","params":{"pools":[{"poolId":"plan","state":"exhausted","meters":[{"meterId":"five_hour","status":"exceeded","resetsAt":"2099-01-01T00:00:00Z"}]}]}}`

func acpQuotaGate(t *testing.T, init string) *AntigravityACPGate {
	t.Helper()
	g, err := NewAntigravityACPGate("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, init)
	return g
}

func acpQuotaOpenAndPrompt(t *testing.T, g *AntigravityACPGate) {
	t.Helper()
	if _, err := g.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"`+acpFixtureSession+`","configOptions":[{"id":"model","currentValue":"gemini-4-carbon"}]}}`)
	if _, err := g.Prompt("fictional task"); err != nil {
		t.Fatal(err)
	}
}

func TestACPQuotaExceededKeepsTheErrorCodeAndAValidReset(t *testing.T) {
	future := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	for name, tc := range map[string]struct {
		err   string
		code  int
		reset time.Time
	}{
		"with pool, meter and reset": {fmt.Sprintf(`{"code":-32003,"message":"Quota exceeded","data":{"poolId":"plan","meterId":"five_hour","resetsAt":%q}}`, future.Format(time.RFC3339)), -32003, future},
		"with an offset reset":       {fmt.Sprintf(`{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":%q}}`, future.In(time.FixedZone("example", 7*3600)).Format(time.RFC3339)), -32003, future},
		"with a past reset":          {`{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":"2001-01-01T00:00:00Z"}}`, -32003, time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)},
		"with no data":               {`{"code":-32003,"message":"Quota exceeded"}`, -32003, time.Time{}},
		"with null data":             {`{"code":-32003,"message":"Quota exceeded","data":null}`, -32003, time.Time{}},
		"with string data":           {`{"code":-32003,"message":"Quota exceeded","data":"fictional detail"}`, -32003, time.Time{}},
		"with a numeric reset":       {`{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":4102444800}}`, -32003, time.Time{}},
		"with an unparseable reset":  {`{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":"next tuesday"}}`, -32003, time.Time{}},
		"an internal error's reset":  {fmt.Sprintf(`{"code":-32603,"message":"Internal error","data":{"resetsAt":%q}}`, future.Format(time.RFC3339)), -32603, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			g := acpTestGate(t, "")
			if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":` + tc.err + `}`)); err == nil {
				t.Fatal("a failed prompt must end the exchange as failed")
			}
			out := g.Outcome()
			if !out.Failed || !out.PromptError || out.ErrorCode != tc.code || !out.QuotaResetsAt.Equal(tc.reset) {
				t.Fatalf("outcome %+v, want code %d reset %v", out, tc.code, tc.reset)
			}
		})
	}
}

func TestACPQuotaExceededAfterAPermissionIsNotRecorded(t *testing.T) {
	g := acpTestGate(t, "")
	acpTestReceive(t, g, acpPermission(`"permission-1"`, acpFixtureSession))
	_, _ = g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-prompt","error":{"code":-32003,"message":"Quota exceeded","data":{"resetsAt":"2099-01-01T00:00:00Z"}}}`))
	if out := g.Outcome(); out.PromptError || out.ErrorCode != 0 || !out.QuotaResetsAt.IsZero() || !out.NeedsUser {
		t.Fatalf("a held permission must keep the turn a hold, not a limit: %+v", out)
	}
}

func TestACPQuotaStatusUpdateIsAcceptedOnlyWhenAdvertised(t *testing.T) {
	t.Run("advertised, at every phase after initialize", func(t *testing.T) {
		g := acpQuotaGate(t, acpQuotaInitResponse)
		acpTestReceive(t, g, acpQuotaUpdate)
		if _, err := g.OpenSession(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		acpTestReceive(t, g, acpQuotaUpdate)
		acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"`+acpFixtureSession+`","configOptions":[{"id":"model","currentValue":"gemini-4-carbon"}]}}`)
		acpTestReceive(t, g, acpQuotaUpdate)
		if _, err := g.Prompt("fictional task"); err != nil {
			t.Fatal(err)
		}
		acpTestReceive(t, g, acpQuotaUpdate)
		acpTestReceive(t, g, acpResult("end_turn"))
		if out := g.End(); out.Failed || !out.TurnReturned {
			t.Fatalf("a quota snapshot must not fail the turn: %+v", out)
		}
	})
	for name, tc := range map[string]struct {
		init, frame string
	}{
		"not advertised":          {acpInitResponse, acpQuotaUpdate},
		"advertised as null":      {`{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":null}}}`, acpQuotaUpdate},
		"advertised as true":      {`{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}},"quota":true}}}`, acpQuotaUpdate},
		"sent as a request":       {acpQuotaInitResponse, `{"jsonrpc":"2.0","id":9,"method":"quota/status_update","params":{"pools":[]}}`},
		"another quota method":    {acpQuotaInitResponse, `{"jsonrpc":"2.0","method":"quota/status","params":{}}`},
		"an unknown notification": {acpQuotaInitResponse, `{"jsonrpc":"2.0","method":"example/status_update","params":{}}`},
	} {
		t.Run(name, func(t *testing.T) {
			g := acpQuotaGate(t, tc.init)
			acpQuotaOpenAndPrompt(t, g)
			if _, err := g.Receive([]byte(tc.frame)); err == nil {
				t.Fatal("frame accepted")
			}
			if out := g.Outcome(); !out.Failed || out.TurnReturned {
				t.Fatalf("outcome %+v", out)
			}
		})
	}
	t.Run("bounded", func(t *testing.T) {
		g := acpQuotaGate(t, acpQuotaInitResponse)
		acpQuotaOpenAndPrompt(t, g)
		for i := 0; i < antigravityACPQuotaUpdateLimit; i++ {
			acpTestReceive(t, g, acpQuotaUpdate)
		}
		if _, err := g.Receive([]byte(acpQuotaUpdate)); err == nil {
			t.Fatal("updates past the bound accepted")
		}
	})
}
