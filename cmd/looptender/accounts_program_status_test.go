package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func programFixture(t *testing.T, provider, name string, env []string) (string, accounts.Entry) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(root, "versions")
	if err := os.Mkdir(versions, 0o700); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(versions, name)
	if err := os.WriteFile(cli, []byte("fictional stand-in"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "catalog")
	var e accounts.Entry
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e = accounts.NewEntry(*f, accounts.Entry{Label: "Example workshop", Provider: provider, Mode: "inherited", CLI: cli, Workdir: root}, "thr_example_actual", time.Now().UTC(), env)
		o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "reported_present", Plan: "max"}
		e.Last, e.Attempt = &o, &o
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir, e
}

func TestUsageSaysTheSelectedProgramIsGone(t *testing.T) {
	at := time.Now().UTC()
	dir, e := programFixture(t, "claude-code", "2.1.326", os.Environ())
	if err := os.Remove(e.CLI); err != nil {
		t.Fatal(err)
	}
	if view := accounts.ReadView(dir, at); len(view.Cards) != 1 || !view.Cards[0].ProgramMissing || view.Cards[0].Status.State != accounts.StatusProgramMissing || !strings.Contains(view.Cards[0].Status.Text, "Claude Code") {
		t.Fatalf("Claude Code card does not say the program is gone: %+v", view.Cards)
	}
	dir, e = programFixture(t, "codex", "codex", os.Environ())
	if err := os.Remove(e.CLI); err != nil {
		t.Fatal(err)
	}
	view := accounts.ReadView(dir, at)
	if len(view.Cards) != 1 || !view.Cards[0].ProgramMissing || view.Cards[0].Status.State != accounts.StatusProgramMissing {
		t.Fatalf("card does not say the program is gone: %+v", view.Cards)
	}
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	u := view.Cards[0].UsageUpdating
	if u == nil || u.Reason != usageDefaultNoProgram || !strings.Contains(u.Text, "no longer exists") {
		t.Fatalf("usage updates do not say the program is gone: %+v", u)
	}
	if accountUsageDefaultWork(dir, os.Environ(), at) {
		t.Fatal("a missing program was offered to the worker")
	}
}

func TestAccountsListSaysOnlyThisSessionDiffers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recorded []string
		holds    bool
	}{
		{"recorded where the panel runs", nil, true},
		{"recorded with a configuration directory the panel lacks", []string{"CLAUDE_CONFIG_DIR=/example/claude"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, _ := programFixture(t, "claude-code", "2.1.341", append(panelServerEnvironment(), tc.recorded...))
			t.Setenv("CLAUDE_CODE_EXAMPLE_SESSION_SETTING", "fictional")
			var stdout, stderr bytes.Buffer
			code := accountsCommand(env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}, []string{"list", "--directory", dir}, nil)
			out := stdout.String()
			if code != exitOK {
				t.Fatalf("list: %d %s", code, stderr.String())
			}
			says := strings.Contains(out, "only this terminal's environment differs")
			if says != tc.holds || (!tc.holds && !strings.Contains(out, "Needs review")) {
				t.Fatalf("list output:\n%s", out)
			}
		})
	}
}
