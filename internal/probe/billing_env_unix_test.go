//go:build unix

package probe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/testexec"
)

func TestClaudeProbeDropsInheritedBillingAndOthersKeepIt(t *testing.T) {
	var names []string
	for _, v := range billingenv.Claude {
		t.Setenv(v.Name, "example-anthropic-key-value-0000")
		names = append(names, v.Name)
	}
	for _, tc := range []struct{ kind, provider string }{{"claude", "claude-code"}, {"command", "claude-code"}, {"command", "codex"}} {
		kind := tc.kind
		t.Run(kind+" "+tc.provider, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "received")
			script := fake(t, testexec.ReportNames(out, names...)+`echo '{"type":"result","subtype":"success","is_error":false,"result":"OK"}'`)
			c := cand(kind, script)
			c.Provider = tc.provider
			if kind == "command" {
				c.Probe.Command = []string{script}
			}
			Run(context.Background(), c, Scheduled, 10*time.Second)
			b, _ := os.ReadFile(out)
			got := strings.Fields(string(b))
			var want []string
			for _, v := range billingenv.Claude {
				if tc.provider != "claude-code" || v.Routing {
					want = append(want, v.Name)
				}
			}
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Fatalf("received %v, want %v", got, want)
			}
		})
	}
}
