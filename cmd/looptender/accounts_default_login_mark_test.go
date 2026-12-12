package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
)

func TestAccountsDefaultLoginClearIsAPersonsStep(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(root, "fixture-cli.exe")
	if err := os.WriteFile(cli, []byte("fictional stand-in"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "catalog")
	accountDir := filepath.Join(root, "main")
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	if code := accountsCommand(e, []string{"add", "--directory", dir, "--provider", "claude-code", "--selection", "explicit_directory", "--account-dir", accountDir, "--cli", cli, "--workdir", root, "--label", "Example main"}, nil); code != exitOK {
		t.Fatalf("add: %s", errOut.String())
	}
	if err := accounts.Update(dir, func(f *accounts.File) error {
		f.Entries[0].DefaultLogin = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	errOut.Reset()
	if code := accountsCommand(e, []string{"add", "--directory", dir, "--provider", "claude-code", "--selection", "inherited", "--cli", cli, "--workdir", root, "--label", "Example default"}, nil); code != exitFailed || !strings.Contains(errOut.String(), "accounts default-login --clear") {
		t.Fatalf("an inherited account beside the mark: %d %s", code, errOut.String())
	}

	out.Reset()
	if code := accountsCommand(e, []string{"default-login", "--directory", dir}, nil); code != exitOK || !strings.Contains(out.String(), "Example main is this computer's default Claude Code login") {
		t.Fatalf("show: %d %s", code, out.String())
	}

	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	errOut.Reset()
	if code := accountsCommand(e, []string{"default-login", "--directory", dir, "--clear"}, nil); code != exitFailed || !strings.Contains(errOut.String(), "only a person") {
		t.Fatalf("clear from a BB thread: %d %s", code, errOut.String())
	}
	if f, _ := accounts.Load(dir); accounts.DefaultLoginEntry(f) == nil {
		t.Fatal("an agent cleared the mark")
	}
	t.Setenv("BB_THREAD_ID", "")

	out.Reset()
	if code := accountsCommand(e, []string{"default-login", "--directory", dir, "--clear", "--json"}, nil); code != exitOK || strings.TrimSpace(out.String()) != `{"outcome":"cleared","account":"Example main"}` {
		t.Fatalf("clear: %d %s", code, out.String())
	}
	f, err := accounts.Load(dir)
	if err != nil || accounts.DefaultLoginEntry(f) != nil || f.SchemaVersion >= accounts.DefaultLoginSchema {
		t.Fatalf("after clear: schema %d err %v", f.SchemaVersion, err)
	}
	if code := accountsCommand(e, []string{"default-login", "--directory", dir, "--id", f.Entries[0].ID}, nil); code != exitUsage {
		t.Fatalf("an id on default-login: %d", code)
	}
}
