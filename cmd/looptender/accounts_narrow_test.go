package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
)

func TestAccountsNarrowRestriction(t *testing.T) {
	sessionVars := []string{"BB_THREAD_ID", control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"}
	for _, k := range sessionVars {
		t.Setenv(k, "")
	}
	dir := holdsStatusDir(t)
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	north := nameNorth(t, dir)
	south := "fedcba9876543210fedcba9876543210"
	record := func(account, code string) {
		t.Helper()
		ev := evidence.Detail{Source: "claude_result", Code: code, HTTPStatus: evidence.Number(403)}
		if err := accounts.RecordProviderRestriction(dir, accounts.ProviderRestriction{Provider: "claude-code", RecordedAt: at, Loop: "orchard-export", Evidence: &ev, Account: account}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(wantCode int, want string, args ...string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, append([]string{"narrow-restriction", "--directory", dir}, args...), nil)
		if text := out.String() + errOut.String(); code != wantCode || !strings.Contains(text, want) {
			t.Fatalf("%q: code=%d, want %d with %q\n%s", args, code, wantCode, want, text)
		}
	}
	cfg := holdsLoop(t, "orchard-export", north)
	const hint = "accounts narrow-restriction --provider claude-code"

	run(exitUsage, "--provider is required")
	run(exitUsage, "catalog ID", "--provider", "claude-code", "--account", "north")
	run(exitUsage, "catalog ID", "--provider", "claude-code", "--account", "")
	run(exitOK, "nothing changed", "--provider", "claude-code")
	record(north, "permission_error")
	if text := holdsStatus(t, cfg, at, false); !strings.Contains(text, hint) {
		t.Fatalf("status does not offer the review:\n%s", text)
	}
	for _, k := range sessionVars {
		t.Setenv(k, "example")
		run(exitFailed, "only a person", "--provider", "claude-code", "--account", north)
		t.Setenv(k, "")
	}
	run(exitOK, "code permission_error, HTTP 403", "--provider", "claude-code")
	run(exitOK, "--account "+north, "--provider", "claude-code")
	run(exitOK, `"outcome":"review"`, "--provider", "claude-code", "--json")
	run(exitFailed, "the refused account is north", "--provider", "claude-code", "--account", south)
	if text := holdsStatus(t, cfg, at, false); !strings.Contains(text, "provider:  claude-code restricted") || strings.Contains(text, "account:   north") {
		t.Fatalf("something changed before the confirmation:\n%s", text)
	}
	run(exitOK, "Only account north is held now", "--provider", "claude", "--account", north)
	if text := holdsStatus(t, cfg, at, false); strings.Contains(text, "provider:  claude-code restricted") || !strings.Contains(text, "account:   north held since 2026-06-01T12:00:00Z, narrowed by a person") {
		t.Fatalf("status after:\n%s", text)
	}

	record(north, "permission_error")
	record(south, "permission_error")
	run(exitFailed, "more than one account was refused", "--provider", "claude-code", "--account", north)
	run(exitFailed, `"reason":"several_accounts"`, "--provider", "claude-code", "--json")
	if text := holdsStatus(t, cfg, at, false); strings.Contains(text, hint) || !strings.Contains(text, "refused on account north and at least one other route") {
		t.Fatalf("status with two refused accounts:\n%s", text)
	}
	if _, _, err := accounts.ClearProviderRestriction(dir, "claude-code"); err != nil {
		t.Fatal(err)
	}
	record(north, "account_on_hold")
	run(exitFailed, "an account on hold or a policy block", "--provider", "claude-code", "--account", north)
}
