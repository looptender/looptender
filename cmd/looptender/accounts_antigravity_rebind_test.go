package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

// An Antigravity check asks no CLI, but still records the accepted binding in
// place of an earlier definition's, as Claude Code and Codex checks do.
func TestAccountCheckRebindsAnAntigravityEntry(t *testing.T) {
	dir, e := accountFixture(t, "antigravity")
	earlier := strings.Repeat("ab", 32) // a binding from before keyed tags
	if err := accounts.Update(dir, func(f *accounts.File) error { f.Entries[0].Context = earlier; return nil }); err != nil {
		t.Fatal(err)
	}
	run := func(context.Context, string, []string, []string, string) ([]byte, error) {
		t.Fatal("an Antigravity check ran a command")
		return nil, nil
	}
	if err := accountCheckWithEnv(context.Background(), dir, e.ID, "", run, os.Environ, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	f, _ := accounts.Load(dir)
	got := f.Entries[0]
	if got.Context == earlier || got.Context != accounts.Context(f, got, os.Environ()) {
		t.Fatal("binding not replaced by the current definition")
	}
	if got.Attempt == nil || got.Attempt.Reason != "unsupported" || got.Attempt.Context != got.Context {
		t.Fatal("attempt", got.Attempt)
	}
	if _, ok := accounts.Bound(f, got, os.Environ()); !ok {
		t.Fatal("recorded binding refused")
	}
}
