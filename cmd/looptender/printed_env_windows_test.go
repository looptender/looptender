package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/sessionopen"
	"github.com/looptender/looptender/internal/shellline"
)

func TestAccountsPrintedCommandsRunInPowerShell(t *testing.T) {
	root := t.TempDir()
	seen := filepath.Join(root, "seen.txt")
	work := filepath.Join(root, "work [a] it's")
	programs := filepath.Join(root, "programs it's")
	home := filepath.Join(root, "home")
	for _, dir := range []string{work, programs, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := "@echo off\r\nsetlocal DisableDelayedExpansion\r\n(\r\nset CLAUDE_CONFIG_DIR\r\nset CODEX_HOME\r\nset EXAMPLE_TRUST\r\ncd\r\necho args %*\r\n) > \"%EXAMPLE_SEEN%\" 2>nul\r\n"
	for _, name := range []string{"claude.cmd", "codex.cmd"} {
		if err := os.WriteFile(filepath.Join(programs, name), []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := `C:\example\it's a “folder” ’b’ & $env:PATH`
	open := func(env map[string]string, cli string) string {
		r := sessionopen.Ways(sessionopen.Input{Adapter: "claude", CLI: cli, Workdir: work, Env: env, Session: "example-session-1", GOOS: "windows"})
		return r.Ways[0].Command
	}
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		path, err := exec.LookPath(shell)
		if err != nil {
			t.Fatalf("%s is not here: %v", shell, err)
		}
		for name, tc := range map[string]struct {
			line string
			want []string
			lack string
		}{
			"sign in":      {usageLoginCommand(dir), []string{"CLAUDE_CONFIG_DIR=" + dir, "CODEX_HOME=before", "args auth login"}, "EXAMPLE_TRUST="},
			"sign out":     {accountSignOutCommand(accounts.Entry{Provider: "codex", Mode: "explicit_directory", Directory: dir}), []string{"CODEX_HOME=" + dir, "args logout"}, "CLAUDE_CONFIG_DIR="},
			"two settings": {envCommand("codex -p example", shellline.Var{Name: "CODEX_HOME", Value: dir}, shellline.Var{Name: "EXAMPLE_TRUST", Value: `C:\example\a b.pem`}), []string{"CODEX_HOME=" + dir, `EXAMPLE_TRUST=C:\example\a b.pem`, "args -p example"}, "CLAUDE_CONFIG_DIR="},
			"open":         {open(map[string]string{"CLAUDE_CONFIG_DIR": dir}, ""), []string{"CLAUDE_CONFIG_DIR=" + dir, `\` + filepath.Base(work) + "\r\n", "args --resume example-session-1"}, "EXAMPLE_TRUST="},
			"open by path": {open(nil, filepath.Join(programs, "claude.cmd")), []string{`\` + filepath.Base(work) + "\r\n", "args --resume example-session-1"}, "CLAUDE_CONFIG_DIR="},
		} {
			t.Run(strings.TrimSuffix(shell, ".exe")+"/"+name, func(t *testing.T) {
				_ = os.Remove(seen)
				file := filepath.Join(t.TempDir(), "line.ps1")
				after := "\r\n\"after CLAUDE=[$env:CLAUDE_CONFIG_DIR] set=$(Test-Path Env:CLAUDE_CONFIG_DIR) CODEX=[$env:CODEX_HOME] TRUST=$(Test-Path Env:EXAMPLE_TRUST)\"\r\n"
				if err := os.WriteFile(file, []byte("\ufeff"+tc.line+after), 0o600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file)
				for _, v := range os.Environ() {
					name, _, _ := strings.Cut(v, "=")
					if !slices.Contains([]string{"PATH", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"}, strings.ToUpper(name)) {
						cmd.Env = append(cmd.Env, v)
					}
				}
				cmd.Env = append(cmd.Env, "PATH="+programs+string(os.PathListSeparator)+os.Getenv("PATH"), "CODEX_HOME=before", "EXAMPLE_SEEN="+seen, "USERPROFILE="+home, "APPDATA="+home, "LOCALAPPDATA="+home)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s\n%v\n%s", tc.line, err, out)
				}
				if !strings.Contains(string(out), "after CLAUDE=[] set=False CODEX=[before] TRUST=False") {
					t.Errorf("the window's own variables changed: %s\n%s", tc.line, out)
				}
				raw, err := os.ReadFile(seen)
				if err != nil {
					t.Fatalf("%s started nothing: %v\n%s", tc.line, err, out)
				}
				for _, want := range tc.want {
					if !strings.Contains(string(raw), want) {
						t.Errorf("%s\nthe program did not see %q:\n%s", tc.line, want, raw)
					}
				}
				if strings.Contains(string(raw), tc.lack) {
					t.Errorf("%s\nthe program saw %s:\n%s", tc.line, tc.lack, raw)
				}
			})
		}
	}
}
