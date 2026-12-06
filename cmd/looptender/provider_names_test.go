package main

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The cursor provider and adapter are shown as Grok Build (formerly Cursor);
// the identifier itself is unchanged.
func TestProviderDisplayNameGrokBuild(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"account provider", accountProviderLabel("cursor"), "Grok Build (formerly Cursor)"},
		{"account provider claude-code", accountProviderLabel("claude-code"), "Claude Code"},
		{"account provider unknown", accountProviderLabel("example-provider"), "example-provider"},
		{"loop tool", dockTool("cursor"), "Grok Build (formerly Cursor)"},
		{"route plan host", routePlanHostLabel("cursor"), "Grok Build (formerly Cursor)"},
		{"unknown account title", dockAccountTitle("cursor"), "Grok Build (formerly Cursor) routes (account unknown)"},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
	if grokBuildShortName != "Grok Build" {
		t.Errorf("short name: got %q", grokBuildShortName)
	}
}

func TestPanelProviderDisplayNameGrokBuild(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	js := strings.ReplaceAll(dockUIText(t, "dock.js"), "\r\n", "\n")
	source := "const assert=require('node:assert/strict');\n"
	for _, head := range []string{"function accountProviderLabel(provider) {", "function routeProvider(provider) {"} {
		source += jsFunction(t, js, head) + "\n}\n"
	}
	source += `
assert.equal(accountProviderLabel('cursor'),'Grok Build (formerly Cursor)');
assert.equal(accountProviderLabel('codex'),'Codex');
assert.equal(accountProviderLabel('example-provider'),'example-provider');
assert.equal(accountProviderLabel(''),'Unknown');
assert.equal(routeProvider('cursor'),'Grok Build (formerly Cursor)');
assert.equal(routeProvider('claude-code'),'Claude Code');
assert.equal(routeProvider(''),'Configured provider');
console.log('provider display names PASS');
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=commonjs", "-")
	cmd.Stdin = bytes.NewBufferString(source)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("provider display names: %v\n%s", err, out)
	}
}
