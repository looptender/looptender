package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioAskDropsInheritedBillingForClaudeCode(t *testing.T) {
	environ := []string{"ANTHROPIC_API_KEY=example-anthropic-key-value-0000", "CLAUDE_CODE_USE_VERTEX=1", "ANTHROPIC_BASE_URL=http://127.0.0.1:47100", "PATH=/private/example/none", "HOME=/private/example/home"}
	got := strings.Join(studioAskAccount(accounts.Entry{ID: "example", Provider: "claude-code"}, environ).Env, "\n")
	if strings.Contains(got, "ANTHROPIC_API_KEY") || strings.Contains(got, "CLAUDE_CODE_USE_VERTEX") {
		t.Fatalf("an Ask turn would inherit a billing variable:\n%s", got)
	}
	if !strings.Contains(got, "ANTHROPIC_BASE_URL=http://127.0.0.1:47100") {
		t.Fatal("the routing variable was dropped")
	}
}
