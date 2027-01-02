package main

import (
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
)

func doctorAwayHook(r *doctorReport, id string, a config.Agent) {
	check := "agent." + id + ".away_hook"
	account, project := "", ""
	switch {
	case a.BB != nil && a.Provider == "claude-code":
		if os.Getenv("BB_THREAD_ID") != a.BB.Thread || a.BB.Thread == "" {
			r.add(check, "unavailable", "Whether the away hook is in the settings of BB's Claude threads can be checked only from this route's own BB thread.", "")
			return
		}
		account = os.Getenv("CLAUDE_CONFIG_DIR")
		if account == "" {
			account = accounts.ClaudeDefaultDirectory(userHomeDir())
		}
		project, _ = os.Getwd()
	case a.Claude != nil:
		account, project = a.Claude.Env["CLAUDE_CONFIG_DIR"], a.Claude.Workdir
		if account == "" {
			r.add(check, "unavailable", "This route names no account folder, and the default login's settings were not read for the away hook.", "")
			return
		}
	default:
		return
	}
	var all away.HookPresence
	read := func(dir, name string) bool {
		if info, err := os.Stat(dir); os.IsNotExist(err) || (err == nil && !info.IsDir()) {
			return true
		}
		raw, err := config.ReadClaudeSettingsFile(dir, name)
		if err != nil {
			return false
		}
		if raw == nil {
			return true
		}
		p, err := away.HookIn(raw)
		all.Turn, all.Start, all.AllOff = all.Turn || p.Turn, all.Start || p.Start, all.AllOff || p.AllOff
		return err == nil
	}
	ok := read(account, "settings.json")
	if project != "" {
		local := filepath.Join(project, ".claude")
		ok = read(local, "settings.json") && ok
		ok = read(local, "settings.local.json") && ok
	}
	const fix = "To add it, a person copies what `looptender away hook print claude-code` prints into Claude Code's settings. Looptender never writes them."
	switch {
	case all.AllOff:
		r.add(check, "unavailable", "A Claude Code settings file turns all hooks off, so the away hook does not run from it.", "")
	case all.Turn && all.Start:
		r.add(check, "ok", "The away hook is in Claude Code's settings for messages and for a start, resume or summary. Claude Code was not asked whether it runs.", "")
	case !ok:
		r.add(check, "unavailable", "A Claude Code settings file could not be read, so whether the away hook is there is unknown.", "")
	case all.Turn || all.Start:
		r.add(check, "warning", "Only one of the away hook's two entries is in Claude Code's settings.", fix)
	default:
		r.add(check, "ok", "The optional away hook is not in Claude Code's settings that were read, so the agent checks the away state itself.", fix)
	}
}
