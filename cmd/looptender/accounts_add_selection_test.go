package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

// A provider whose sign-in looptender does not check (cursor, bb, other) can
// only be stored as externally_managed. add chooses that when --selection is
// not given, and any refusal names the flag to change.
func TestAccountsAddExternallyManagedSelection(t *testing.T) {
	run := func(dir string, args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{"add", "--directory", dir}, args...), nil)
		return code, errs.String()
	}
	for _, provider := range []string{"cursor", "bb", "other"} {
		dir := filepath.Join(t.TempDir(), "accounts")
		if code, errs := run(dir, "--provider", provider, "--label", "Example "+provider); code != exitOK {
			t.Fatalf("%s: add without --selection = %d, %q", provider, code, errs)
		}
		f, err := accounts.Load(dir)
		if err != nil || len(f.Entries) != 1 || f.Entries[0].Mode != "externally_managed" || f.Entries[0].Provider != provider {
			t.Fatalf("%s: catalog = %+v, %v", provider, f.Entries, err)
		}
		if code, _ := run(dir, "--provider", provider, "--label", "Explicit "+provider, "--selection", "externally_managed"); code != exitOK {
			t.Fatalf("%s: explicit externally_managed refused", provider)
		}
		code, errs := run(dir, "--provider", provider, "--label", "Wrong "+provider, "--selection", "inherited")
		if code != exitUsage || !strings.Contains(errs, "--selection must be externally_managed for "+provider) {
			t.Fatalf("%s: inherited = %d, %q", provider, code, errs)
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
		code, errs := run(dir, c.args...)
		if code != exitUsage || !strings.Contains(errs, c.want) || strings.Contains(errs, "catalog or selected operation unavailable") {
			t.Fatalf("%v = %d, %q; want %q", c.args, code, errs, c.want)
		}
	}
	if f, err := accounts.Load(dir); err == nil && len(f.Entries) != 0 {
		t.Fatalf("refusals wrote entries: %+v", f.Entries)
	}
}
