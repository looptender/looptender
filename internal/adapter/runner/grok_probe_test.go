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
		name    string
		want    GrokACPSettings
		frames  []string
		ready   bool
		listed  bool
		signIn  bool
		methods string
	}{
		{"signed in and listed", GrokACPSettings{Model: "grok-example", Authenticate: true}, []string{grokInitListed, grokSetup, grokAuthOK}, true, true, false, "initialize,authenticate"},
		{"no model configured", GrokACPSettings{Authenticate: true}, []string{grokInitListed, grokAuthOK}, true, true, false, "initialize,authenticate"},
		{"model not listed", GrokACPSettings{Model: "grok-other", Authenticate: true}, []string{grokInitListed, grokAuthOK}, true, false, false, "initialize,authenticate"},
		{"model list missing", GrokACPSettings{Model: "grok-example", Authenticate: true}, []string{grokInit, grokAuthOK}, true, false, false, "initialize,authenticate"},
		{"no stored login", GrokACPSettings{Model: "grok-example"}, []string{grokInitListed}, false, false, true, "initialize"},
		{"authenticate refused", GrokACPSettings{Model: "grok-example", Authenticate: true}, []string{grokInitListed, `{"jsonrpc":"2.0","id":"keepgoing-auth","error":{"code":-32000,"message":"Authentication required"}}`}, false, false, true, "initialize,authenticate"},
		{"no sign-in offered", GrokACPSettings{}, []string{grokInitNoAuth}, true, true, false, "initialize"},
		{"several sign-in methods", GrokACPSettings{Authenticate: true}, []string{strings.Replace(grokInitListed, `[{"id":"grok.com","name":"Example sign-in"}]`, `[{"id":"grok.com","name":"A"},{"id":"other","name":"B"}]`, 1)}, false, false, false, "initialize"},
		{"authenticate never answered", GrokACPSettings{Authenticate: true}, []string{grokInitListed}, false, false, true, "initialize,authenticate"},
		{"an x.ai request", GrokACPSettings{Authenticate: true}, []string{grokInitListed, `{"jsonrpc":"2.0","id":3,"method":"_x.ai/fs/read_file","params":{}}`}, false, false, false, "initialize,authenticate"},
	} {
		got, err, methods := grokProbe(t, tc.want, tc.frames...)
		if got.Ready != tc.ready || got.ModelListed != tc.listed || got.SignInNeeded != tc.signIn || (err == nil) != tc.ready {
			t.Errorf("%s: %+v err=%v", tc.name, got, err)
		}
		if strings.Join(methods, ",") != tc.methods {
			t.Errorf("%s: sent %v", tc.name, methods)
		}
	}
}
