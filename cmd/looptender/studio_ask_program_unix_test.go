//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
)

const studioAskPanelPath = "/usr/bin:/bin:/usr/sbin:/sbin"

const studioAskStandIn = `#!/bin/sh
cat >/dev/null
printf '%s\n' '{"type":"system","subtype":"init","tools":["mcp__ask__snapshot"]}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"{\"parts\":[{\"t\":\"fictional answer\"}]}","usage":{"input_tokens":1,"output_tokens":1}}'
`

func studioAskProgramWorld(t *testing.T, selected func(home string) string) (*studioAsk, accounts.Entry, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	for _, d := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".local", "share", "claude", "versions")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", studioAskPanelPath)
	dir := filepath.Join(root, "catalog")
	var e accounts.Entry
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e = accounts.NewEntry(*f, accounts.Entry{Label: "Example A", Provider: "claude-code", Mode: "inherited", CLI: selected(home), Workdir: root}, "thr_example_actual", time.Now().UTC(), os.Environ())
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return &studioAsk{accountsDir: dir}, e, home
}

func removedVersion(home string) string {
	return filepath.Join(home, ".local", "share", "claude", "versions", "9.0.1")
}

func writeStandIn(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(studioAskStandIn), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func studioAskEnvPath(env []string) string {
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	return path
}

func studioAskTurn(t *testing.T, acct ask.Account) ask.EngineResult {
	t.Helper()
	turn := ask.EngineTurn{Executable: acct.Executable, Env: acct.Env, Workdir: t.TempDir(), Model: "claude-haiku-5-5", ToolNames: ask.ToolNames(), MaxToolCalls: 8, Timeout: 20 * time.Second, Prompt: "q"}
	return ask.Claude{}.Run(context.Background(), turn)
}

func TestStudioAskFollowsTheLauncherPastARemovedVersion(t *testing.T) {
	a, e, home := studioAskProgramWorld(t, removedVersion)
	current := filepath.Join(home, ".local", "share", "claude", "versions", "9.0.2")
	writeStandIn(t, current, 0o700)
	if err := os.Symlink(current, filepath.Join(home, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	acct, err := a.account(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res := studioAskTurn(t, acct); res.Outcome != ask.Answered {
		t.Fatalf("executable %q under the panel's PATH: %+v", acct.Executable, res)
	}
}

func TestStudioAskFindsClaudeOutsideThePanelPath(t *testing.T) {
	a, e, home := studioAskProgramWorld(t, func(home string) string { return filepath.Join(home, "gone", "claude") })
	launcher := filepath.Join(home, ".local", "bin", "claude")
	writeStandIn(t, launcher, 0o700)
	acct, err := a.account(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res := studioAskTurn(t, acct); res.Outcome != ask.Answered {
		t.Fatalf("executable %q under the panel's PATH: %+v", acct.Executable, res)
	}
	if acct.Executable != launcher {
		t.Fatalf("executable = %q, want %q", acct.Executable, launcher)
	}
	if dirs := filepath.SplitList(studioAskEnvPath(acct.Env)); len(dirs) == 0 || dirs[0] != filepath.Dir(launcher) {
		t.Fatalf("child PATH = %v", dirs)
	}
}

func TestStudioAskRefusesAnUnsafeProgram(t *testing.T) {
	a, e, home := studioAskProgramWorld(t, removedVersion)
	launcher := filepath.Join(home, ".local", "bin", "claude")
	writeStandIn(t, launcher, 0o770)
	acct, err := a.account(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !acct.NoProgram || acct.Executable != "" {
		t.Fatalf("a group-writable program was offered: %+v", acct)
	}

	open := filepath.Join(home, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o777); err != nil {
		t.Fatal(err)
	}
	writeStandIn(t, filepath.Join(open, "claude"), 0o700)
	t.Setenv("PATH", open+string(os.PathListSeparator)+studioAskPanelPath)
	if acct, _ := a.account(e.ID); !acct.NoProgram {
		t.Fatalf("a program in a folder anyone can write was offered: %+v", acct)
	}
}

func TestStudioAskUsesTheSelectedProgram(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(root, "claude")
	writeStandIn(t, selected, 0o700)
	a, e, home := studioAskProgramWorld(t, func(string) string { return selected })
	writeStandIn(t, filepath.Join(home, ".local", "bin", "claude"), 0o700)
	acct, err := a.account(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if acct.Executable != selected {
		t.Fatalf("executable = %q, want the selected %q", acct.Executable, selected)
	}
	for _, dir := range filepath.SplitList(studioAskEnvPath(acct.Env)) {
		if dir == "" || !filepath.IsAbs(dir) {
			t.Fatalf("child PATH has an unsafe entry: %q", studioAskEnvPath(acct.Env))
		}
	}
}
