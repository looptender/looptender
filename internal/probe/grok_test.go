//go:build unix

package probe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const grokProbeInit = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{}}},"authMethods":[{"id":"grok.com","name":"Example sign-in"}],"_meta":{"modelState":{"currentModelId":"grok-example","availableModels":[{"modelId":"grok-example","name":"Example"}]}}}}`

func grokCandidate(t *testing.T, init string, signedIn bool) (config.Candidate, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "calls")
	cli := fake(t, `echo "args $*" >> '`+log+`'
echo "home $GROK_HOME" >> '`+log+`'
while IFS= read -r line; do
  case "$line" in
    *'"method":"initialize"'*) echo initialize >> '`+log+`'; printf '%s\n' '`+init+`' ;;
    *'"method":"authenticate"'*) echo authenticate >> '`+log+`'; printf '%s\n' '{"jsonrpc":"2.0","id":"keepgoing-auth","result":{}}' ;;
    *) echo other >> '`+log+`'; exit 3 ;;
  esac
done`)
	home := t.TempDir()
	if signedIn {
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"fictional":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := config.Candidate{ID: "grok-example", Probe: config.Probe{Kind: KindGrok}}
	c.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{Transport: config.CursorTransportACP, CLI: cli, Workdir: t.TempDir(), Model: "grok-example", Authenticate: true, Env: map[string]string{"GROK_HOME": home}}}
	return c, log
}

func TestGrokProbeIsModelFree(t *testing.T) {
	for name, tc := range map[string]struct {
		init     string
		signedIn bool
		edit     func(*config.Candidate)
		ok       bool
		class    string
		detail   string
		calls    string
	}{
		"healthy, opted in with a stored login": {grokProbeInit, true, nil, true, "", "no model request", "initialize"},
		"no stored login":                       {grokProbeInit, false, nil, true, "", "no model request", "initialize"},
		"model not listed":                      {grokProbeInit, true, func(c *config.Candidate) { c.Cursor.Model = "grok-other" }, false, "unknown", "model not listed", "initialize"},
		"print transport":                       {grokProbeInit, true, func(c *config.Candidate) { c.Cursor.Transport = "" }, false, "unknown", "not a Grok Build ACP agent", ""},
		"malformed answer":                      {`not json`, true, nil, false, "unknown", "handshake failed", "initialize"},
	} {
		t.Run(name, func(t *testing.T) {
			c, log := grokCandidate(t, tc.init, tc.signedIn)
			if tc.edit != nil {
				tc.edit(&c)
			}
			res := Run(context.Background(), c, Exact, 10*time.Second)
			if res.OK != tc.ok || res.ErrorClass != tc.class || !strings.Contains(res.Detail, tc.detail) {
				t.Fatalf("got %+v", res)
			}
			raw, _ := os.ReadFile(log)
			var methods []string
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				switch {
				case line == "":
				case strings.HasPrefix(line, "args "):
					if line != "args agent --no-leader stdio" {
						t.Fatalf("launched %q", line)
					}
				case strings.HasPrefix(line, "home "):
					if line != "home "+c.Cursor.Env["GROK_HOME"] {
						t.Fatalf("account directory %q", line)
					}
				default:
					methods = append(methods, line)
				}
			}
			if strings.Join(methods, ",") != tc.calls {
				t.Fatalf("sent %v", methods)
			}
		})
	}
}
