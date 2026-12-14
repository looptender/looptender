package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestAccountsBillingFlags(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(root, "fixture-cli.exe")
	if err := os.WriteFile(cli, []byte("fictional stand-in"), 0o700); err != nil {
		t.Fatal(err)
	}
	gateway := filepath.Join(root, "example-gateway")
	if err := os.Mkdir(gateway, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "catalog")
	cmd := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, append(args, "--directory", dir), nil)
		return code, out.String() + errOut.String()
	}
	add := []string{"add", "--provider", "claude-code", "--selection", "explicit_directory", "--account-dir", gateway, "--cli", cli, "--workdir", root, "--label", "example-gateway"}
	for _, tc := range []struct {
		name  string
		extra []string
		text  string
	}{
		{"metered without a key source", []string{"--billing", "metered"}, "needs --key-source"},
		{"environment key source", []string{"--billing", "metered", "--key-source", "environment"}, "must be tool_store or keychain_helper: the name of where"},
		{"a command as key source", []string{"--billing", "metered", "--key-source", "security find-generic-password -w"}, "never a command or the key itself"},
		{"unknown basis", []string{"--billing", "prepaid"}, "must be subscription, metered or local"},
		{"key source alone", []string{"--key-source", "keychain_helper"}, "applies only to a metered or local account"},
	} {
		if code, text := cmd(append(append([]string{}, add...), tc.extra...)...); code != exitUsage || !strings.Contains(text, tc.text) {
			t.Fatalf("%s: code %d %s", tc.name, code, text)
		}
	}
	if code, text := cmd("add", "--provider", "codex", "--label", "example-codex", "--cli", cli, "--workdir", root, "--billing", "metered", "--key-source", "tool_store"); code != exitUsage || !strings.Contains(text, "Claude Code account directory") {
		t.Fatalf("codex metered: %d %s", code, text)
	}
	if _, err := os.Stat(filepath.Join(dir, accounts.FileName)); err == nil {
		t.Fatal("a refused add wrote the catalog")
	}
	code, text := cmd(append(add, "--billing", "metered", "--key-source", "keychain_helper")...)
	if code != exitOK || strings.Count(text, "notice: the accounts catalog is now schema 5") != 1 || !strings.Contains(text, "its account router will not start on it") {
		t.Fatalf("add: %s", text)
	}
	f, err := accounts.Load(dir)
	if err != nil || f.SchemaVersion != accounts.BillingSchema {
		t.Fatalf("schema %d err %v", f.SchemaVersion, err)
	}
	e := f.Entries[0]
	if e.Billing != "metered" || e.KeySource != accounts.KeySourceKeychainHelper {
		t.Fatalf("entry %+v", e)
	}
	if code, text := cmd("update", "--id", e.ID, "--expect", e.Revision, "--provider", "claude-code", "--selection", "explicit_directory", "--account-dir", gateway, "--cli", cli, "--workdir", root, "--label", "example-gateway renamed"); code != exitOK {
		t.Fatalf("relabel: %s", text)
	} else if strings.Contains(text, "notice:") {
		t.Fatalf("a later write repeated the notice: %s", text)
	}
	f, _ = accounts.Load(dir)
	if e = f.Entries[0]; e.Billing != "metered" || e.Label != "example-gateway renamed" {
		t.Fatalf("relabel dropped billing: %+v", e)
	}
	if code, text := cmd("update", "--id", e.ID, "--expect", e.Revision, "--provider", "claude-code", "--selection", "explicit_directory", "--account-dir", gateway, "--cli", cli, "--workdir", root, "--label", "example-gateway", "--billing", "subscription"); code != exitOK {
		t.Fatalf("back to subscription: %s", text)
	}
	f, _ = accounts.Load(dir)
	if e = f.Entries[0]; e.Billing != "" || e.KeySource != "" || f.SchemaVersion == accounts.BillingSchema {
		t.Fatalf("clearing: schema %d entry %+v", f.SchemaVersion, e)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if strings.Contains(string(raw), "billing") {
		t.Fatalf("cleared entry still writes billing: %s", raw)
	}
}

func TestBillingSchemaNoticeNamesADifferentRouterProgram(t *testing.T) {
	if got := billingSchemaNotice(""); strings.Contains(got, "router service runs") || !strings.Contains(got, "nothing was refused") {
		t.Fatal(got)
	}
	if got := billingSchemaNotice("/private/example/older/looptender"); !strings.Contains(got, "The router service runs /private/example/older/looptender, not this program") {
		t.Fatal(got)
	}
}
