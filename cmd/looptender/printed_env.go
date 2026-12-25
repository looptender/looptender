package main

import (
	"runtime"

	"github.com/looptender/looptender/internal/shellline"
)

func envCommand(command string, vars ...shellline.Var) string {
	return shellline.Line{Set: vars, Command: command}.Text(runtime.GOOS, shellQuote)
}

func envSetting(name, value string) string {
	return shellline.Setting(runtime.GOOS, name, value, shellQuote)
}

func printedArgument(s string) string {
	if runtime.GOOS == "windows" {
		return shellline.QuotePowerShell(s)
	}
	return shellQuote(s)
}

func unquoted(s string) string { return s }
