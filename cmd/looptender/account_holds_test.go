package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/evidence"
)

func holdsStatusDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "accounts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	prev := providerRestrictionsAccountsDir
	providerRestrictionsAccountsDir = dir
	t.Cleanup(func() { providerRestrictionsAccountsDir = prev })
	return dir
}

func holdsLoop(t *testing.T, name, account string) *config.Config {
	t.Helper()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Update(stateDir, func(f *control.File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	return &config.Config{Version: 1, Loop: config.Loop{Name: name, StateDir: stateDir,
		Agent: config.Agent{Adapter: "bb", Provider: "claude-code", Account: account, BB: &config.BB{Thread: "thr_example_b"}}}}
}

func holdsStatus(t *testing.T, cfg *config.Config, at time.Time, asJSON bool) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := status(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, cfg, at, asJSON, time.Hour); code != exitOK {
		t.Fatalf("status: code=%d stderr=%q", code, errOut.String())
	}
	return out.String()
}

func nameNorth(t *testing.T, dir string) string {
	t.Helper()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	home, workdir, cli := filepath.Join(root, "north"), filepath.Join(root, "work"), filepath.Join(root, "example-cli")
	for _, d := range []string{home, workdir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{Label: "north", Provider: "claude-code", Mode: "explicit_directory", Directory: home, CLI: cli, Workdir: workdir},
			"person", time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC), []string{"HOME=/example"})
		f.Entries = append(f.Entries, e)
		id = e.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestStatusNamesTheAccountBehindAProviderRestriction(t *testing.T) {
	dir := holdsStatusDir(t)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	north := nameNorth(t, dir)
	if err := accounts.RecordProviderRestriction(dir, accounts.ProviderRestriction{Provider: "claude-code", RecordedAt: t0, Loop: "orchard-export", Account: north}); err != nil {
		t.Fatal(err)
	}
	cfg := holdsLoop(t, "orchard-docs", "")
	if text := holdsStatus(t, cfg, t0, false); !strings.Contains(text, "provider:  claude-code restricted since 2026-06-01T12:00:00Z, refused on account north (held for a person;") {
		t.Fatalf("status:\n%s", text)
	}
	var got struct {
		ProviderRestriction *providerRestrictionStatus `json:"providerRestriction"`
	}
	if err := json.Unmarshal([]byte(holdsStatus(t, cfg, t0, true)), &got); err != nil {
		t.Fatal(err)
	}
	if r := got.ProviderRestriction; r == nil || r.Account != north || r.AccountLabel != "north" {
		t.Fatalf("providerRestriction = %+v", got.ProviderRestriction)
	}
}

func TestAccountHoldStatusAndClear(t *testing.T) {
	for _, k := range []string{"BB_THREAD_ID", control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		t.Setenv(k, "")
	}
	dir := holdsStatusDir(t)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	north := nameNorth(t, dir)
	ev := evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(402)}
	if err := accounts.RecordAccountHold(dir, accounts.AccountHold{Account: north, Provider: "claude-code", RecordedAt: t0, Loop: "orchard-export", Evidence: &ev, SetBy: accounts.HoldSetBySignal}); err != nil {
		t.Fatal(err)
	}
	on, off := holdsLoop(t, "orchard-export", north), holdsLoop(t, "orchard-docs", "")
	want := "account:   north held since 2026-06-01T12:00:00Z, refused for a plan or billing reason (held for a person; clear with looptender accounts clear-hold --account " + north + ")\n"
	if text := holdsStatus(t, on, t0, false); !strings.Contains(text, want) {
		t.Fatalf("status:\n%s", text)
	}
	if text := holdsStatus(t, off, t0, false); strings.Contains(text, "clear-hold") {
		t.Fatalf("a loop that states no account shows the hold:\n%s", text)
	}
	var got struct {
		AccountHold *accountHoldStatus `json:"accountHold"`
	}
	if err := json.Unmarshal([]byte(holdsStatus(t, on, t0, true)), &got); err != nil {
		t.Fatal(err)
	}
	if h := got.AccountHold; h == nil || !h.Active || h.Account != north || h.AccountLabel != "north" || h.Loop != "orchard-export" || h.SetBy != "signal" || h.Evidence == nil || h.Evidence.Code != "billing_error" {
		t.Fatalf("accountHold = %+v", got.AccountHold)
	}

	clear := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, append([]string{"clear-hold", "--directory", dir}, args...), nil)
		return code, out.String(), errOut.String()
	}
	for _, k := range []string{"BB_THREAD_ID", control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		t.Setenv(k, "example")
		if code, _, errOut := clear("--account", north); code != exitFailed || !strings.Contains(errOut, "only a person") {
			t.Fatalf("%s: code=%d stderr=%q", k, code, errOut)
		}
		t.Setenv(k, "")
	}
	for _, args := range [][]string{nil, {"--account", "north"}, {"--provider", "claude-code"}} {
		if code, _, _ := clear(args...); code != exitUsage {
			t.Fatalf("%q: code=%d", args, code)
		}
	}
	if f, err := accounts.LoadAccountHolds(dir); err != nil || len(f.Holds) != 1 {
		t.Fatalf("a refused clear changed the record: %+v %v", f, err)
	}
	if code, out, errOut := clear("--account", north, "--json"); code != exitOK || !strings.Contains(out, `"outcome":"cleared"`) || !strings.Contains(out, `"accountLabel":"north"`) {
		t.Fatalf("clear: code=%d %q %q", code, out, errOut)
	}
	if code, out, _ := clear("--account", north); code != exitOK || !strings.Contains(out, "No hold is recorded for account north") {
		t.Fatalf("second clear: code=%d %q", code, out)
	}

	if err := os.WriteFile(filepath.Join(dir, accounts.AccountHoldsFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text := holdsStatus(t, off, t0, false); !strings.Contains(text, "account:   hold record unreadable") {
		t.Fatalf("status:\n%s", text)
	}
	if code, _, errOut := clear("--account", north); code != exitFailed || !strings.Contains(errOut, "nothing changed") {
		t.Fatalf("unreadable clear: code=%d %q", code, errOut)
	}
}
