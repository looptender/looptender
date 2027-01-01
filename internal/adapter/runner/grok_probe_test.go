package runner

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const grokInitListed = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}},"authMethods":[{"id":"grok.com","name":"Example sign-in"}],"_meta":{"modelState":{"currentModelId":"grok-example","availableModels":[{"modelId":"grok-example","name":"Example"},{"modelId":"grok-example-fast","name":"Example fast"}]}}}}`

func grokProbe(t *testing.T, want GrokACPSettings, frames ...string) (GrokACPProbe, error, []string) {
	t.Helper()
	var out bytes.Buffer
	got, err := ProbeGrokACP(context.Background(), strings.NewReader(strings.Join(frames, "\n")+"\n"), &out, want)
	return got, err, methodsSent(t, out.String())
}

func TestGrokProbeSendsNoSessionOrPrompt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		want   GrokACPSettings
		frames []string
		ready  bool
		listed bool
	}{
		{"listed", GrokACPSettings{Model: "grok-example"}, []string{grokInitListed, grokSetup}, true, true},
		{"opted in, still no authenticate", GrokACPSettings{Model: "grok-example", Authenticate: true}, []string{grokInitListed}, true, true},
		{"no model configured", GrokACPSettings{}, []string{grokInitListed}, true, true},
		{"model not listed", GrokACPSettings{Model: "grok-other"}, []string{grokInitListed}, true, false},
		{"model list missing", GrokACPSettings{Model: "grok-example"}, []string{grokInit}, true, false},
		{"no sign-in offered", GrokACPSettings{}, []string{grokInitNoAuth}, true, true},
		{"several sign-in methods", GrokACPSettings{}, []string{strings.Replace(grokInitListed, `[{"id":"grok.com","name":"Example sign-in"}]`, `[{"id":"grok.com","name":"A"},{"id":"other","name":"B"}]`, 1)}, true, true},
		{"several sign-in methods, one malformed", GrokACPSettings{}, []string{strings.Replace(grokInitListed, `[{"id":"grok.com","name":"Example sign-in"}]`, `[{"id":"grok.com","name":"A"},{"id":7,"name":"B"}]`, 1)}, false, false},
		{"no answer", GrokACPSettings{}, nil, false, false},
		{"an x.ai request", GrokACPSettings{}, []string{`{"jsonrpc":"2.0","id":3,"method":"_x.ai/fs/read_file","params":{}}`, grokInitListed}, false, false},
	} {
		got, err, methods := grokProbe(t, tc.want, tc.frames...)
		if got.Ready != tc.ready || got.ModelListed != tc.listed || (err == nil) != tc.ready {
			t.Errorf("%s: %+v err=%v", tc.name, got, err)
		}
		if strings.Join(methods, ",") != "initialize" {
			t.Errorf("%s: sent %v", tc.name, methods)
		}
	}
}
