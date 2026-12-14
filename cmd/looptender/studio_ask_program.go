package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/state"
)

var studioAskProgramNames = map[string]string{"claude-code": "claude"}

var studioAskSystemDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

func studioAskUsualDirs(home string) []string {
	var dirs []string
	if filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"))
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
}

func studioAskProgram(e accounts.Entry, env []string) (string, bool) {
	candidates := []string{accounts.ProgramPath(e), e.CLI}
	if name := studioAskProgramNames[e.Provider]; name != "" {
		dirs := append(filepath.SplitList(envValue(env, "PATH")), studioAskUsualDirs(envValue(env, "HOME"))...)
		for _, dir := range dirs {
			if filepath.IsAbs(dir) {
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
	}
	for _, c := range candidates {
		if c != "" && state.SafeProgram(c) {
			return c, true
		}
	}
	return "", false
}

func studioAskSearchPath(program string, env []string) string {
	dirs := []string{filepath.Dir(program)}
	if real, err := filepath.EvalSymlinks(program); err == nil {
		dirs = append(dirs, filepath.Dir(real))
	}
	dirs = append(dirs, filepath.SplitList(envValue(env, "PATH"))...)
	dirs = append(dirs, studioAskUsualDirs(envValue(env, "HOME"))...)
	dirs = append(dirs, studioAskSystemDirs...)
	seen := map[string]bool{}
	var keep []string
	for _, d := range dirs {
		if seen[d] || !state.SafeDir(d) {
			continue
		}
		seen[d] = true
		keep = append(keep, d)
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

func studioAskAccount(e accounts.Entry, environ []string) ask.Account {
	env := accounts.ExecutionEnvironment(e, environ)
	if e.Provider == "claude-code" {
		env = billingenv.WithoutBilling(billingenv.Claude, env)
	}
	acct := ask.Account{ID: e.ID, Label: e.Label, Provider: e.Provider, Env: env}
	program, ok := studioAskProgram(e, env)
	if !ok {
		acct.NoProgram = true
		return acct
	}
	acct.Executable = program
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	acct.Env = append(out, "PATH="+studioAskSearchPath(program, env))
	return acct
}
