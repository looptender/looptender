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
)

const (
	cursorSignedIn  = `{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,"userInfo":{"email":"someone@example.com","userId":12345,"firstName":"Example","lastName":"Person","createdAt":"2030-01-01T00:00:00.000Z"}}`
	cursorNoAccount = `{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,"message":"Logged in (unable to fetch user details)"}`
	cursorSignedOut = `{"status":"unauthenticated","isAuthenticated":false,"hasAccessToken":false,"hasRefreshToken":false}`
	cursorPartial   = `{"status":"partially-authenticated","isAuthenticated":false,"hasAccessToken":true,"hasRefreshToken":false}`
)

func TestParseCursorLogin(t *testing.T) {
	for _, c := range []struct {
		raw                  string
		confirmed, signedOut bool
		recognized           bool
	}{
		{cursorSignedIn, true, false, true},
		{cursorNoAccount, false, false, true},
		{cursorSignedOut, false, true, true},
		{cursorPartial, false, false, true},
		{`{"status":"authenticated","isAuthenticated":true,"hasAccessToken":true,"hasRefreshToken":true,"userInfo":{"email":"","userId":"12345"}}`, false, false, true},
		{`{"status":"authenticated"}`, false, false, false},
		{`not json`, false, false, false},
	} {
		r := parseCursorLogin([]byte(c.raw))
		if r.confirmed() != c.confirmed || r.signedOut() != c.signedOut || r.recognizedShape != c.recognized {
			t.Errorf("%s: %+v", c.raw, r)
		}
	}
}

// A Cursor entry is externally managed, with no executable selected. Its
// check finds agent on PATH, runs only --version and status --format json,
// records the result in fields an earlier build still reads, and names the
// executable in the command's output, never in the catalog.
func TestAccountsCheckCursor(t *testing.T) {
	saved := accountCursorLookPath
	t.Cleanup(func() { accountCursorLookPath = saved })
	const exe = "/example/cursor-agent/versions/2030.01.02-abcdef1/cursor-agent"
	add := func(t *testing.T) (string, string) {
		dir := filepath.Join(t.TempDir(), "accounts")
		var out, errs bytes.Buffer
		if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", "cursor", "--label", "Example Cursor", "--selection", "externally_managed"}, nil); code != exitOK {
			t.Fatalf("add = %d, %s", code, errs.String())
		}
		f, err := accounts.Load(dir)
		if err != nil || len(f.Entries) != 1 {
			t.Fatalf("catalog = %v", err)
		}
		if s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status; s.State != accounts.StatusNotChecked {
			t.Fatalf("new Cursor card = %+v", s)
		}
		return dir, f.Entries[0].ID
	}
	fake := func(status string, statusErr error, calls *[]string) accountRun {
		return func(_ context.Context, cli string, args, _ []string, _ string) ([]byte, error) {
			*calls = append(*calls, cli+" "+strings.Join(args, " "))
			if len(args) == 1 && args[0] == "--version" {
				return []byte("2030.01.02-abcdef1\n"), nil
			}
			if strings.Join(args, " ") == "status --format json" {
				return []byte(status), statusErr
			}
			return nil, errors.New("unexpected command")
		}
	}
	t.Setenv("CURSOR_API_KEY", "")
	t.Setenv("CURSOR_AUTH_TOKEN", "")
	// The environment the entry was added in, so its binding holds.
	plainEnv := os.Environ
	for _, c := range []struct {
		name      string
		status    string
		statusErr error
		env       func() []string
		lookErr   error
		state     string
		auth      string
		text      string
		ran       bool
	}{
		{"signed in", cursorSignedIn, nil, plainEnv, nil, accounts.StatusSignedIn, "reported_present", "Signed in.", true},
		{"signed out", cursorSignedOut, nil, plainEnv, nil, accounts.StatusNotSignedIn, "reported_absent", "Not signed in.", true},
		{"no account identity", cursorNoAccount, nil, plainEnv, nil, accounts.StatusCheckFailed, "", "Grok Build (formerly Cursor) did not confirm an account", true},
		{"partial login", cursorPartial, nil, plainEnv, nil, accounts.StatusCheckFailed, "", "Grok Build (formerly Cursor) did not confirm an account", true},
		{"unrecognised output", `{}`, nil, plainEnv, nil, accounts.StatusCheckFailed, "", "the status output was not recognized", true},
		{"status command failed", "", errors.New("exit status 1"), plainEnv, nil, accounts.StatusCheckFailed, "", "Grok Build (formerly Cursor) did not confirm an account", true},
		{"api key set", cursorSignedIn, nil, func() []string { return append(plainEnv(), "CURSOR_API_KEY=example") }, nil, accounts.StatusCheckFailed, "", "CURSOR_API_KEY or CURSOR_AUTH_TOKEN is set", false},
		{"no agent on PATH", cursorSignedIn, nil, plainEnv, errors.New("not found"), accounts.StatusCheckFailed, "", "not found on PATH", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "api key set" {
				t.Setenv("CURSOR_API_KEY", "example")
			}
			dir, id := add(t)
			accountCursorLookPath = func([]string) (string, error) { return exe, c.lookErr }
			var calls []string
			used, err := accountCheckRun(context.Background(), dir, id, "thr_example_owner", fake(c.status, c.statusErr, &calls), c.env, time.Now().UTC())
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if c.ran != (used == exe) || c.ran != (len(calls) > 0) {
				t.Fatalf("executable %q, calls %q", used, calls)
			}
			for _, call := range calls {
				if call != exe+" --version" && call != exe+" status --format json" {
					t.Fatalf("ran %q", call)
				}
			}
			f, err := accounts.Load(dir)
			if err != nil {
				t.Fatalf("catalog unreadable after check: %v", err)
			}
			e := f.Entries[0]
			if e.CLI != "" || e.Workdir != "" || e.Mode != "externally_managed" {
				t.Fatalf("entry changed: %+v", e)
			}
			if c.ran && e.Attempt.Version != "2030.01.02" {
				t.Fatalf("version %q", e.Attempt.Version)
			}
			if c.auth != "" && (e.Last == nil || e.Last.Auth != c.auth) {
				t.Fatalf("last = %+v", e.Last)
			}
			s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status
			if s.State != c.state || !strings.Contains(s.Text, c.text) {
				t.Fatalf("card = %+v", s)
			}
		})
	}
}

// The check through the command names the executable it found.
func TestAccountsCheckCursorNamesExecutable(t *testing.T) {
	saved := accountCursorLookPath
	t.Cleanup(func() { accountCursorLookPath = saved })
	accountCursorLookPath = func([]string) (string, error) { return "/example/bin/agent", nil }
	t.Setenv("CURSOR_API_KEY", "")
	t.Setenv("CURSOR_AUTH_TOKEN", "")
	dir := filepath.Join(t.TempDir(), "accounts")
	var out, errs bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errs}
	if code := accountsCommand(e, []string{"add", "--directory", dir, "--provider", "cursor", "--label", "Example Cursor", "--selection", "externally_managed"}, nil); code != exitOK {
		t.Fatalf("add = %d, %s", code, errs.String())
	}
	f, _ := accounts.Load(dir)
	run := func(_ context.Context, _ string, args, _ []string, _ string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("2030.01.02-abcdef1"), nil
		}
		return []byte(cursorSignedIn), nil
	}
	out.Reset()
	if code := accountsCommand(e, []string{"check", "--directory", dir, "--id", f.Entries[0].ID}, run); code != exitOK {
		t.Fatalf("check = %d, %s", code, errs.String())
	}
	if !strings.Contains(out.String(), "Checked with /example/bin/agent, found on PATH.") || !strings.Contains(out.String(), "Signed in.") || strings.Contains(out.String(), "example.com") {
		t.Fatalf("output: %s", out.String())
	}
}

func TestAccountCursorLookPathUsesTheCheckEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	agent := filepath.Join(dir, "agent")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(agent)
	if got, err := accountCursorLookPath([]string{"PATH=relative" + string(os.PathListSeparator) + dir}); err != nil || got != want {
		t.Fatalf("found %q, %v", got, err)
	}
	if _, err := accountCursorLookPath([]string{"PATH=" + t.TempDir()}); err == nil {
		t.Fatal("found agent on a PATH without it")
	}
	if _, err := accountCursorLookPath(nil); err == nil {
		t.Fatal("found agent with no PATH")
	}
}

// A Cursor entry that an earlier build checked carries an "unsupported"
// attempt. It now reads as not checked, with the action to check it.
func TestCursorEntryCheckedByAnEarlierBuild(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	var out, errs bytes.Buffer
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", "cursor", "--label", "Example Cursor", "--selection", "externally_managed"}, nil); code != exitOK {
		t.Fatalf("add = %d, %s", code, errs.String())
	}
	now := time.Now().UTC()
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e := &f.Entries[0]
		e.Attempt = &accounts.Observation{Revision: e.Revision, Context: e.Context, At: now, Auth: "unavailable", Reason: "unsupported"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s := accounts.ReadView(dir, now).Cards[0].Status
	if s.State != accounts.StatusNotChecked || s.Action != "check" {
		t.Fatalf("card = %+v", s)
	}
}

// Adding a Cursor entry from a Claude/Codex environment (such as a BB Claude
// thread with CLAUDE_CONFIG_DIR set) must not bind unrelated provider variables,
// so checking it later in an environment without them succeeds cleanly.
func TestAccountsCheckCursorIgnoresUnrelatedProviderEnv(t *testing.T) {
	saved := accountCursorLookPath
	t.Cleanup(func() { accountCursorLookPath = saved })
	accountCursorLookPath = func([]string) (string, error) { return "/example/bin/agent", nil }
	t.Setenv("CURSOR_API_KEY", "")
	t.Setenv("CURSOR_AUTH_TOKEN", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "/example/a")
	t.Setenv("CODEX_HOME", "/example/b")
	t.Setenv("ANTHROPIC_API_KEY", "fictional-claude-key")

	dir := filepath.Join(t.TempDir(), "accounts")
	var out, errs bytes.Buffer
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", "cursor", "--label", "Example Cursor", "--selection", "externally_managed"}, nil); code != exitOK {
		t.Fatalf("add = %d, %s", code, errs.String())
	}
	f, err := accounts.Load(dir)
	if err != nil || len(f.Entries) != 1 {
		t.Fatalf("load = %v", err)
	}

	withoutOtherProviders := func() []string {
		var filtered []string
		for _, pair := range os.Environ() {
			k, _, _ := strings.Cut(pair, "=")
			if k == "CLAUDE_CONFIG_DIR" || k == "CODEX_HOME" || k == "ANTHROPIC_API_KEY" {
				continue
			}
			filtered = append(filtered, pair)
		}
		return filtered
	}
	run := func(_ context.Context, _ string, args, _ []string, _ string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("2030.01.02-abcdef1"), nil
		}
		return []byte(cursorSignedIn), nil
	}
	used, err := accountCheckRun(context.Background(), dir, f.Entries[0].ID, "thr_example_owner", run, withoutOtherProviders, time.Now().UTC())
	if err != nil || used != "/example/bin/agent" {
		t.Fatalf("check = %q, %v", used, err)
	}
	f, _ = accounts.Load(dir)
	e := f.Entries[0]
	if e.Attempt == nil || e.Attempt.Reason != "" || e.Attempt.Auth != "reported_present" {
		t.Fatalf("unexpected attempt after clean check: %+v", e.Attempt)
	}
}

// When a Cursor-specific variable (CURSOR_*) differs between add and check,
// the card offers review_selection (never a deadlocked "Check again"), and
// reviewing the selection in the panel rebinds cleanly so the next check passes.
func TestAccountsCheckCursorContextChangedRecoverable(t *testing.T) {
	saved := accountCursorLookPath
	t.Cleanup(func() { accountCursorLookPath = saved })
	accountCursorLookPath = func([]string) (string, error) { return "/example/bin/agent", nil }
	t.Setenv("CURSOR_API_KEY", "")
	t.Setenv("CURSOR_AUTH_TOKEN", "")
	t.Setenv("CURSOR_CONFIG_DIR", "/example/cursor-a")
	t.Setenv("BB_THREAD_ID", "thr_example_owner")

	dir := filepath.Join(t.TempDir(), "accounts")
	var out, errs bytes.Buffer
	if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", "cursor", "--label", "Example Cursor", "--selection", "externally_managed"}, nil); code != exitOK {
		t.Fatalf("add = %d, %s", code, errs.String())
	}
	f, _ := accounts.Load(dir)
	id := f.Entries[0].ID

	t.Setenv("CURSOR_CONFIG_DIR", "")
	panelEnv := os.Environ()

	// Before any check, ReadView in the panel env sees the mismatch and offers review_selection.
	if s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status; s.State != accounts.StatusNeedsReview || s.Action != "review_selection" {
		t.Fatalf("unbound pre-check status = %+v", s)
	}

	reader := &dockReader{accountsDir: dir, directory: t.TempDir(), refresh: 15 * time.Second, now: time.Now}
	c, err := newPanelChanges(context.Background(), "", reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.quotaEnv = panelEnv
	c.checkRun = func(_ context.Context, _ string, args, _ []string, _ string) ([]byte, error) {
		if args[0] == "--version" {
			return []byte("2030.01.02-abcdef1"), nil
		}
		return []byte(cursorSignedIn), nil
	}

	// Attempting a check before reviewing refuses with context_changed, and cardStatus stays review_selection (no deadlock).
	refused := c.runAccountCheck(id)
	if refused.Result == nil || refused.Result.Outcome != "refused" || !strings.Contains(refused.Result.Text, "Review the selection") {
		t.Fatalf("refused = %+v", refused.Result)
	}
	if s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status; s.State != accounts.StatusNeedsReview || s.Action != "review_selection" {
		t.Fatalf("post-refusal status = %+v", s)
	}

	// Reviewing the selection rebinds cleanly for the panel's environment.
	prep := c.prepareAccountSelection("session", id)
	if prep.Preview == nil {
		t.Fatalf("prepare failed: %+v", prep.Result)
	}
	conf := c.confirmAccountSelection("session", id, prep.Preview.Form)
	if conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm failed: %+v", conf.Result)
	}
	if s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status; s.State != accounts.StatusNotChecked || s.Action != "check" {
		t.Fatalf("post-review status = %+v", s)
	}

	// Now checking succeeds.
	okReply := c.runAccountCheck(id)
	if okReply.Result == nil || okReply.Result.Outcome != "done" || !strings.Contains(okReply.Result.Text, "/example/bin/agent") {
		t.Fatalf("check after review = %+v", okReply.Result)
	}
	if s := accounts.ReadView(dir, time.Now().UTC()).Cards[0].Status; s.State != accounts.StatusSignedIn {
		t.Fatalf("final status = %+v", s)
	}
}

func TestCursorCredentialVariableAndLookPath(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     []string
		windows bool
		want    bool
	}{
		{"cleared last wins unix", []string{"CURSOR_API_KEY=old", "CURSOR_API_KEY="}, false, false},
		{"other var stays set unix", []string{"CURSOR_API_KEY=old", "CURSOR_AUTH_TOKEN=tok", "CURSOR_API_KEY="}, false, true},
		{"re-set last wins unix", []string{"CURSOR_API_KEY=", "CURSOR_API_KEY=new"}, false, true},
		{"mixed case ignored on unix", []string{"cursor_api_key=tok"}, false, false},
		{"mixed case matched on windows", []string{"cursor_api_key=tok"}, true, true},
		{"mixed case cleared on windows", []string{"cursor_api_key=old", "Cursor_Api_Key="}, true, false},
		{"auth token mixed case windows", []string{"Cursor_Auth_Token=tok"}, true, true},
	} {
		if got := cursorCredentialVariableForOS(tc.env, tc.windows); got != tc.want {
			t.Errorf("%s: got %t, want %t", tc.name, got, tc.want)
		}
	}

	t.Run("continues past failing EvalSymlinks entry", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("unix executable mode")
		}
		dir1 := t.TempDir()
		dir2 := t.TempDir()
		badAgent := filepath.Join(dir1, "agent")
		goodAgent := filepath.Join(dir2, "agent")
		if err := os.WriteFile(badAgent, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goodAgent, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		savedEval := accountCursorEvalSymlinks
		t.Cleanup(func() { accountCursorEvalSymlinks = savedEval })
		accountCursorEvalSymlinks = func(p string) (string, error) {
			if p == badAgent {
				return "", errors.New("broken symlink")
			}
			return filepath.EvalSymlinks(p)
		}
		want, _ := filepath.EvalSymlinks(goodAgent)
		got, err := accountCursorLookPathForOS([]string{"PATH=" + dir1 + string(os.PathListSeparator) + dir2}, false)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	})

	t.Run("windows mixed-case Path and .cmd/.exe", func(t *testing.T) {
		dirCmd := t.TempDir()
		dirExe := t.TempDir()
		cmdFile := filepath.Join(dirCmd, "agent.cmd")
		exeFile := filepath.Join(dirExe, "agent.exe")
		if err := os.WriteFile(cmdFile, []byte("@echo off\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exeFile, []byte("MZ"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantCmd, _ := filepath.EvalSymlinks(cmdFile)
		got, err := accountCursorLookPathForOS([]string{"PATH=" + t.TempDir(), "Path=" + dirCmd}, true)
		if err != nil || got != wantCmd {
			t.Fatalf(".cmd via mixed-case Path: got %q, %v; want %q", got, err, wantCmd)
		}
		wantExe, _ := filepath.EvalSymlinks(exeFile)
		got, err = accountCursorLookPathForOS([]string{"Path=" + dirExe}, true)
		if err != nil || got != wantExe {
			t.Fatalf(".exe via mixed-case Path: got %q, %v; want %q", got, err, wantExe)
		}
	})
}
