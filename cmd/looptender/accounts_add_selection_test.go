package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestAccountsAddExternallyManagedSelection(t *testing.T) {
	run := func(dir string, op string, args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{op, "--directory", dir}, args...), nil)
		return code, errs.String()
	}
	for _, provider := range []string{"cursor", "bb", "other"} {
		dir := filepath.Join(t.TempDir(), "accounts")
		if code, errs := run(dir, "add", "--provider", provider, "--label", "Example "+provider); code != exitOK {
			t.Fatalf("%s: add without --selection = %d, %q", provider, code, errs)
		}
		f, err := accounts.Load(dir)
		if err != nil || len(f.Entries) != 1 || f.Entries[0].Mode != "externally_managed" || f.Entries[0].Provider != provider {
			t.Fatalf("%s: catalog = %+v, %v", provider, f.Entries, err)
		}
		entry := f.Entries[0]
		if code, errs := run(dir, "add", "--provider", provider, "--label", "Explicit "+provider, "--selection", "externally_managed"); code != exitOK {
			t.Fatalf("%s: explicit externally_managed refused: %d, %q", provider, code, errs)
		}
		code, errs := run(dir, "add", "--provider", provider, "--label", "Wrong "+provider, "--selection", "inherited")
		if code != exitUsage || !strings.Contains(errs, "--selection must be externally_managed for "+provider) {
			t.Fatalf("%s: inherited = %d, %q", provider, code, errs)
		}
		for _, bad := range []struct {
			flag, value string
		}{
			{"--cli", "/example/agent"},
			{"--workdir", "/example/work"},
			{"--account-dir", "/example/account"},
		} {
			code, errs := run(dir, "add", "--provider", provider, "--label", "Flag "+provider, bad.flag, bad.value)
			if code != exitUsage || !strings.Contains(errs, bad.flag) {
				t.Fatalf("%s: %s = %d, %q; want flag named", provider, bad.flag, code, errs)
			}
		}

		if code, errs := run(dir, "update", "--id", entry.ID, "--expect", entry.Revision, "--provider", provider, "--label", "Updated "+provider); code != exitOK {
			t.Fatalf("%s: update without --selection = %d, %q", provider, code, errs)
		}
		updated, err := accounts.Load(dir)
		if err != nil || len(updated.Entries) != 2 || updated.Entries[0].Label != "Updated "+provider || updated.Entries[0].Mode != "externally_managed" {
			t.Fatalf("%s: updated catalog = %+v, %v", provider, updated.Entries, err)
		}
		rev := updated.Entries[0].Revision
		code, errs = run(dir, "update", "--id", entry.ID, "--expect", rev, "--provider", provider, "--label", "Wrong update", "--selection", "inherited")
		if code != exitUsage || !strings.Contains(errs, "--selection must be externally_managed for "+provider) {
			t.Fatalf("%s: update inherited = %d, %q", provider, code, errs)
		}
		code, errs = run(dir, "update", "--id", entry.ID, "--expect", rev, "--provider", provider, "--label", "Flag update", "--cli", "/example/agent")
		if code != exitUsage || !strings.Contains(errs, "--cli") {
			t.Fatalf("%s: update --cli = %d, %q", provider, code, errs)
		}
	}
	dir := filepath.Join(t.TempDir(), "accounts")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--label", "Example"}, "--provider is required"},
		{[]string{"--provider", "example", "--label", "Example"}, "--provider must be"},
		{[]string{"--provider", "cursor"}, "--label is required"},
		{[]string{"--provider", "cursor", "--label", "Example", "--selection", "example"}, "--selection must be inherited, explicit_directory or externally_managed"},
		{[]string{"--provider", "codex", "--label", "Example", "--selection", "externally_managed"}, "only for cursor, bb and other"},
	} {
		code, errs := run(dir, "add", c.args...)
		if code != exitUsage || !strings.Contains(errs, c.want) || strings.Contains(errs, "catalog or selected operation unavailable") {
			t.Fatalf("%v = %d, %q; want %q", c.args, code, errs, c.want)
		}
	}
	if f, err := accounts.Load(dir); err == nil && len(f.Entries) != 0 {
		t.Fatalf("refusals wrote entries: %+v", f.Entries)
	}

	fullDir := filepath.Join(t.TempDir(), "accounts-full")
	now := time.Now().UTC()
	if err := accounts.Update(fullDir, func(f *accounts.File) error {
		for i := range accounts.MaxEntries {
			f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{
				Label:    fmt.Sprintf("Example %02d", i+1),
				Provider: "cursor",
				Mode:     "externally_managed",
			}, "", now, nil))
		}
		return nil
	}); err != nil {
		t.Fatalf("seed full catalog: %v", err)
	}
	code, errs := run(fullDir, "add", "--provider", "cursor", "--label", "One too many")
	if code != exitFailed || !strings.Contains(errs, fmt.Sprintf("already holds %d accounts", accounts.MaxEntries)) || strings.Contains(errs, "catalog or selected operation unavailable") {
		t.Fatalf("full catalog add = %d, %q", code, errs)
	}
	if f, err := accounts.Load(fullDir); err != nil || len(f.Entries) != accounts.MaxEntries {
		t.Fatalf("full catalog modified: len=%d, err=%v", len(f.Entries), err)
	}
}

func TestAccountsAddGrokBuildAccountDirectory(t *testing.T) {
	run := func(dir string, args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{"add", "--directory", dir}, args...), nil)
		return code, errs.String()
	}
	dir := filepath.Join(t.TempDir(), "accounts")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if code, errs := run(dir, "--provider", "cursor", "--label", "Example Grok B", "--selection", "explicit_directory", "--account-dir", home); code != exitOK {
		t.Fatalf("add = %d, %q", code, errs)
	}
	f, err := accounts.Load(dir)
	if err != nil || len(f.Entries) != 1 {
		t.Fatalf("%+v %v", f.Entries, err)
	}
	e := f.Entries[0]
	if e.Mode != "explicit_directory" || e.Directory != home || e.CLI != "" || e.Workdir != "" {
		t.Fatalf("%+v", e)
	}
	got := accounts.ExecutionEnvironment(e, []string{"GROK_HOME=/example/other", "PATH=/example/bin"})
	if strings.Join(got, ",") != "PATH=/example/bin,GROK_HOME="+home {
		t.Fatalf("environment %v", got)
	}
	for _, bad := range [][]string{
		{"--provider", "cursor", "--label", "No dir", "--selection", "explicit_directory"},
		{"--provider", "cursor", "--label", "With cli", "--selection", "explicit_directory", "--account-dir", home, "--cli", "/example/grok"},
		{"--provider", "cursor", "--label", "Inherited", "--selection", "inherited"},
	} {
		if code, _ := run(dir, bad...); code == exitOK {
			t.Fatalf("%v accepted", bad)
		}
	}
}
