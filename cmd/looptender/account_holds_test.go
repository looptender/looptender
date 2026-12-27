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
