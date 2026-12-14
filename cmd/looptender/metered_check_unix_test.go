//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACheckOfAMeteredRouteIsAskedForByNameAndOnlyByAPerson(t *testing.T) {
	_, path := meteredFixture(t)
	dir := filepath.Dir(path)
	ran := filepath.Join(dir, "ran")
	if err := os.WriteFile(filepath.Join(dir, "fallbacks.yaml"), []byte(`version: 1
candidates:
  - id: example-gateway
    adapter: claude
    provider: claude-code
    group: example-gateway
    billing: metered
    claude: {workdir: `+dir+`, env: {CLAUDE_CONFIG_DIR: `+filepath.Join(dir, "accounts", "example-gateway")+`}}
    probe: {kind: command, command: [/usr/bin/touch, `+ran+`]}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(b), "  metered:\n", "  fallbacks: fallbacks.yaml\n  metered:\n", 1) + "      - {route: example-gateway, daily_ceiling_usd: 5}\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := ceilingChainAgent
	defer func() { ceilingChainAgent = old }()
	for _, tc := range []struct {
		name, thread string
		chain        bool
		args         []string
		says         string
		runs         bool
	}{
		{"every route", "", false, nil, "Not checked, because a check of a metered route spends money: example-gateway", false},
		{"preview by name", "", false, []string{"--id", "example-gateway", "--dry-run"}, "it spends money", false},
		{"from a thread", "thr_example", false, []string{"--id", "example-gateway"}, "refused, nothing was run", false},
		{"below an agent", "", true, []string{"--id", "example-gateway"}, "refused, nothing was run", false},
		{"by a person", "", false, []string{"--id", "example-gateway"}, "it spends money", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, v := range completionMarkers {
				t.Setenv(v, "")
			}
			t.Setenv("BB_THREAD_ID", tc.thread)
			ceilingChainAgent = func() bool { return tc.chain }
			var out, errb bytes.Buffer
			run(context.Background(), append([]string{"fallbacks", "check", "-c", path}, tc.args...), &out, &errb)
			_, statErr := os.Stat(ran)
			if !strings.Contains(out.String()+errb.String(), tc.says) || (statErr == nil) != tc.runs {
				t.Fatalf("ran %v\n%s\n%s", statErr == nil, out.String(), errb.String())
			}
		})
	}
}
