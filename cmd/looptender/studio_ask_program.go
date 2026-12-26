package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/billingenv"
	"github.com/looptender/looptender/internal/owneronly"
	"github.com/looptender/looptender/internal/state"
)

var studioAskProgramNames = map[string]string{"claude-code": "claude"}

var studioAskUnixSystemDirs = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

var studioAskWindowsPrograms = map[string]bool{".exe": true, ".com": true, ".cmd": true, ".bat": true}

func studioAskEnv(env []string, key string) string {
	if runtime.GOOS != "windows" {
		return envValue(env, key)
	}
	value := ""
	for _, pair := range env {
		if k, v, ok := strings.Cut(pair, "="); ok && strings.EqualFold(k, key) {
			value = v
		}
	}
	return value
}

func studioAskSystemDirs(env []string) []string {
	if runtime.GOOS != "windows" {
		return studioAskUnixSystemDirs
	}
	root := studioAskEnv(env, "SystemRoot")
	if !filepath.IsAbs(root) {
		return nil
	}
	return []string{filepath.Join(root, "System32"), root}
}

func studioAskUsualDirs(env []string) []string {
	home := studioAskEnv(env, "HOME")
	if runtime.GOOS == "windows" {
		home = studioAskEnv(env, "USERPROFILE")
	}
	var dirs []string
	if filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"))
	}
	if runtime.GOOS == "windows" {
		if data := studioAskEnv(env, "APPDATA"); filepath.IsAbs(data) {
			dirs = append(dirs, filepath.Join(data, "npm"))
		}
		return dirs
	}
	return append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
}

func studioAskSafeDir(dir string) bool {
	return state.SafeDir(dir) && owneronly.OthersCannotChange(dir)
}

func studioAskSafeProgram(path string) (string, bool) {
	if runtime.GOOS != "windows" {
		return path, state.SafeProgram(path)
	}
	if !filepath.IsAbs(path) {
		return "", false
	}
	path, err := exec.LookPath(path)
	if err != nil || !studioAskWindowsPrograms[strings.ToLower(filepath.Ext(path))] || !state.SafeProgram(path) {
		return "", false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	for _, p := range []string{path, filepath.Dir(path), real, filepath.Dir(real)} {
		if !owneronly.OthersCannotChange(p) {
			return "", false
		}
	}
	return path, true
}

func studioAskProgram(e accounts.Entry, env []string) (string, bool) {
	candidates := []string{accounts.ProgramPath(e), e.CLI}
	if name := studioAskProgramNames[e.Provider]; name != "" {
		dirs := append(filepath.SplitList(studioAskEnv(env, "PATH")), studioAskUsualDirs(env)...)
		for _, dir := range dirs {
			if filepath.IsAbs(dir) {
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if program, ok := studioAskSafeProgram(c); ok {
			return program, true
		}
	}
	return "", false
}

func studioAskSearchPath(program string, env []string) string {
	dirs := []string{filepath.Dir(program)}
	if real, err := filepath.EvalSymlinks(program); err == nil {
		dirs = append(dirs, filepath.Dir(real))
	}
	dirs = append(dirs, filepath.SplitList(studioAskEnv(env, "PATH"))...)
	dirs = append(dirs, studioAskUsualDirs(env)...)
	dirs = append(dirs, studioAskSystemDirs(env)...)
	seen := map[string]bool{}
	var keep []string
	for _, d := range dirs {
		if seen[d] || !studioAskSafeDir(d) {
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
		name, _, _ := strings.Cut(kv, "=")
		if name != "PATH" && (runtime.GOOS != "windows" || !strings.EqualFold(name, "PATH")) {
			out = append(out, kv)
		}
	}
	acct.Env = append(out, "PATH="+studioAskSearchPath(program, env))
	return acct
}
