package main

import (
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/shellline"
)

func printedForTest(name, value, command string) string {
	if runtime.GOOS == "windows" {
		return "& { $was1 = $env:" + name + "; try { $env:" + name + " = '" + strings.ReplaceAll(value, "'", "''") + "'; " + command + " } finally { $env:" + name + " = $was1 } }"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_./-]+$`).MatchString(value) {
		value = "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
	}
	return name + "=" + value + " " + command
}

func TestAccountsPrintedCommandsSuitTheShell(t *testing.T) {
	for _, dir := range []string{"/example/claude-a", "/example/claude a", "/example/it's a folder", `C:\example\it's a folder`} {
		if got, want := usageLoginCommand(dir), printedForTest("CLAUDE_CONFIG_DIR", dir, "claude auth login"); got != want {
			t.Errorf("sign-in at a usage limit\n got %s\nwant %s", got, want)
		}
		if got, want := accountSignOutCommand(accounts.Entry{Provider: "codex", Mode: "explicit_directory", Directory: dir}), printedForTest("CODEX_HOME", dir, "codex logout"); got != want {
			t.Errorf("sign-out\n got %s\nwant %s", got, want)
		}
	}
	two := envCommand("codex -p example", shellline.Var{Name: "CODEX_HOME", Value: "/example/codex a"}, shellline.Var{Name: "EXAMPLE_TRUST", Value: "/example/trust.pem"})
	if runtime.GOOS != "windows" && two != "CODEX_HOME='/example/codex a' EXAMPLE_TRUST=/example/trust.pem codex -p example" {
		t.Errorf("two variables: %s", two)
	}
}
