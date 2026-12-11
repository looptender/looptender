//go:build unix

package main

import (
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestStudioRouterViewKeepsOnlyClaudeCodeSubscriptions(t *testing.T) {
	cat := accounts.File{Salt: "00112233445566778899aabbccddeeff", Entries: []accounts.Entry{
		{ID: "example-claude-a", Provider: "claude-code"},
		{ID: "example-codex-a", Provider: "codex"},
		{ID: "example-claude-b", Provider: "claude-code"},
	}}
	status := routerStatusOut{Next: "example-claude-b", NextState: "account", Subscriptions: []routerSubscriptionOut{
		{ID: "example-claude-a", Room: "open"},
		{ID: "example-codex-a", Room: "open", Held: true},
		{ID: "example-claude-b", Room: "avoided"},
	}}
	v := studioRouterViewOf(cat, status)
	if v == nil {
		t.Fatal("no view")
	}
	want := []string{cat.Handle("example-claude-a"), cat.Handle("example-claude-b")}
	if len(v.order) != 2 || v.order[0] != want[0] || v.order[1] != want[1] {
		t.Fatalf("order %v, want only the Claude Code subscriptions %v", v.order, want)
	}
	if v.next != want[1] || v.held[cat.Handle("example-codex-a")] {
		t.Fatalf("next %q held %v", v.next, v.held)
	}
}
