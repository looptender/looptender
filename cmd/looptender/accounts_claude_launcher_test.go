package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/testexec"
)

type claudeInstall struct {
	root, versions, launcher string
}

func newClaudeInstall(t *testing.T) claudeInstall {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix launcher layout")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := claudeInstall{root: root, versions: filepath.Join(root, "home", ".local", "share", "claude", "versions"), launcher: filepath.Join(root, "home", ".local", "bin", "claude")}
	for _, d := range []string{c.versions, filepath.Dir(c.launcher)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func (c claudeInstall) update(t *testing.T, version, body string) string {
	t.Helper()
	path := filepath.Join(c.versions, version)
	testexec.Script(t, path, body)
	next := c.launcher + ".next"
	if err := os.Symlink(path, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, c.launcher); err != nil {
		t.Fatal(err)
	}
	return path
}

func (c claudeInstall) selection(t *testing.T, cli string) (string, accounts.Entry) {
	t.Helper()
	dir := filepath.Join(c.root, "catalog")
	var e accounts.Entry
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e = accounts.NewEntry(*f, accounts.Entry{Label: "Example workshop", Provider: "claude-code", Mode: "inherited", CLI: cli, Workdir: c.root}, "thr_example_actual", time.Now().UTC(), os.Environ())
		o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "reported_present", Plan: "max"}
		e.Last, e.Attempt = &o, &o
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir, e
}

func TestClaudePrunedSelectionFollowsTheLauncherWithoutARepoint(t *testing.T) {
	c := newClaudeInstall(t)
	pinned := c.update(t, "2.1.326", "#!/bin/sh\n")
	dir, e := c.selection(t, pinned)
	before, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	c.update(t, "2.1.341", "#!/bin/sh\nexit 0\n")
	if err := os.Remove(pinned); err != nil {
		t.Fatal(err)
	}
	after, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil || after.Bound != before.Bound || after.Entry.CLI != pinned {
		t.Fatalf("pruned selection not followed: %v", err)
	}
	if before.same(after) || accountUsageStamp(before) == accountUsageStamp(after) {
		t.Fatal("an updated build kept the earlier stamp")
	}
	if !accountContextExists(e) {
		t.Fatal("followed selection reported missing")
	}
	at := time.Now().UTC()
	view := accounts.ReadView(dir, at)
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	card := view.Cards[0]
	wantUsage := "default_pending"
	if !panelQuotaProviderSupported("claude-code") {
		wantUsage = "off"
	}
	if card.ProgramMissing || card.Status.State != accounts.StatusSignedIn || card.UsageUpdating == nil || card.UsageUpdating.State != wantUsage || card.UsageUpdating.Reason == usageDefaultNoProgram {
		t.Fatalf("card after the prune: %+v %+v", card.Status, card.UsageUpdating)
	}
	f, _ := accounts.Load(dir)
	if f.Entries[0].CLI != pinned {
		t.Fatal("the selection was rewritten")
	}
	var ran []string
	run := func(ctx context.Context, cli string, args, environment []string, cwd string) ([]byte, error) {
		ran = append(ran, cli)
		return nil, errors.New("fixture")
	}
	_ = accountCheck(context.Background(), dir, e.ID, "thr_example_actual", run, time.Now().UTC())
	if len(ran) == 0 || ran[0] != filepath.Join(c.versions, "2.1.341") {
		t.Fatalf("the sign-in check ran %q", ran)
	}
}

func TestClaudeReadRunsOnlyASignedCopy(t *testing.T) {
	c := newClaudeInstall(t)
	marker := filepath.Join(c.root, "ran")
	c.update(t, "2.1.341", "#!/bin/sh\nprintf '%s' \"$0\" > '"+marker+"'\n")
	t.Setenv("TMPDIR", t.TempDir())
	var checked string
	accountClaudeSignature = func(_ context.Context, image string) error {
		checked = image
		return errors.New("unverified_cli")
	}
	t.Cleanup(func() { accountClaudeSignature = accountClaudeCodesign })
	pruned := filepath.Join(c.versions, "2.1.326")
	if _, err := accountClaudeQuotaRead(context.Background(), pruned, nil, c.root); err == nil || err.Error() != "unverified_cli" {
		t.Fatalf("unsigned build: %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an unsigned build ran")
	}
	if checked == "" || strings.HasPrefix(checked, c.root) {
		t.Fatalf("signature checked on %q, not on the private copy", checked)
	}
	var launched string
	accountClaudeSignature = func(_ context.Context, image string) error {
		launched = image
		return nil
	}
	if _, err := accountClaudeQuotaRead(context.Background(), pruned, nil, c.root); err == nil {
		t.Fatal("a stand-in answered as Claude Code")
	}
	ran, err := os.ReadFile(marker)
	if err != nil || launched == "" || string(ran) != launched {
		t.Fatalf("launched %q, verified %q: %v", ran, launched, err)
	}
	if !strings.HasPrefix(launched, accountClaudeImageRoot()+string(filepath.Separator)) {
		t.Fatalf("launched %q outside the private copies", launched)
	}
}

func TestAccountsAddKeepsTheClaudeLauncher(t *testing.T) {
	c := newClaudeInstall(t)
	target := c.update(t, "2.1.341", "#!/bin/sh\n")
	for _, tc := range []struct{ provider, cli, want string }{{"claude-code", c.launcher, c.launcher}, {"claude-code", target, target}, {"codex", c.launcher, target}} {
		dir := filepath.Join(t.TempDir(), "accounts")
		var out, errs bytes.Buffer
		code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", tc.provider, "--label", "Example", "--cli", tc.cli, "--workdir", c.root}, nil)
		if code != exitOK {
			t.Fatalf("add %s %s: %d %s", tc.provider, tc.cli, code, errs.String())
		}
		f, err := accounts.Load(dir)
		if err != nil || len(f.Entries) != 1 || f.Entries[0].CLI != tc.want {
			t.Fatalf("add %s %s recorded %+v %v", tc.provider, tc.cli, f.Entries, err)
		}
	}
}

func TestClaudePinnedOlderBuildIsNotReplaced(t *testing.T) {
	c := newClaudeInstall(t)
	older := c.update(t, "2.1.334", "#!/bin/sh\n")
	c.update(t, "2.1.341", "#!/bin/sh\nexit 0\n")
	dir, e := c.selection(t, older)
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(older)
	if err != nil || !os.SameFile(s.CLI, info) {
		t.Fatal("a pinned build that still exists was replaced by the launcher's")
	}
	var ran []string
	run := func(ctx context.Context, cli string, args, environment []string, cwd string) ([]byte, error) {
		ran = append(ran, cli)
		return nil, errors.New("fixture")
	}
	_ = accountCheck(context.Background(), dir, e.ID, "thr_example_actual", run, time.Now().UTC())
	if len(ran) == 0 || ran[0] != older {
		t.Fatalf("the sign-in check ran %q", ran)
	}
}
