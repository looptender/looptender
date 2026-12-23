package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/schedule"
)

type defaultLoginProblem struct {
	reason, text, fix string
}

func defaultLoginFile(fromVariable bool) string {
	if fromVariable {
		return "settings.json in the folder CLAUDE_CONFIG_DIR names"
	}
	return "settings.json in ~/.claude"
}

func defaultLoginUntold() *defaultLoginProblem {
	return &defaultLoginProblem{schedule.ReasonRouteBillingUnreadable, "Looptender cannot tell which folder that is, or whether the route is paid.", "Set CLAUDE_CONFIG_DIR to an absolute path, or unset it to use ~/.claude."}
}

func defaultLoginProblemIn(dir, file, declared string) *defaultLoginProblem {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	check, _ := config.CheckAccountBilling(config.Agent{Billing: declared, Claude: &config.Claude{Env: map[string]string{"CLAUDE_CONFIG_DIR": dir}}})
	switch {
	case check.Unreadable:
		return &defaultLoginProblem{schedule.ReasonRouteBillingUnreadable, "Looptender cannot read " + file + ", so it cannot tell whether the route is paid.", "Correct the file or its permissions."}
	case check.Refused():
		return &defaultLoginProblem{schedule.ReasonRouteBillingMismatch, "The route's declared billing does not match " + file + ".", "Remove the API key, key helper or custom endpoint there, or use a route with its own subscription account folder."}
	}
	return nil
}

func noteClaudeFolder(monitor *daemoninfo.Server) {
	dir, fromVariable, err := schedule.DefaultClaudeFolder()
	if err != nil {
		dir = ""
	}
	monitor.SetClaudeFolder(dir, fromVariable)
}

type loopRoute struct {
	id    string
	agent config.Agent
}

type sessionFolder struct {
	dir, file string
	untold    string
	fix       string
	caveat    string
}

const defaultLoginStartFix = "Where supervision starts, set CLAUDE_CONFIG_DIR to an absolute path, or unset it to use ~/.claude, then restart supervision."

func routeHomeFolder(env map[string]string) (dir string, set bool) {
	name := "HOME"
	if runtime.GOOS == "windows" {
		name = "USERPROFILE"
	}
	home, set := env[name]
	return accounts.ClaudeDefaultDirectory(home), set
}

func loopSessionFolder(env map[string]string, d daemonStatus) sessionFolder {
	if _, blank := env["CLAUDE_CONFIG_DIR"]; blank {
		return sessionFolder{untold: "The route's env sets CLAUDE_CONFIG_DIR to an empty value, so Looptender cannot tell which folder that is, or whether the route is paid.", fix: "Remove CLAUDE_CONFIG_DIR from the route's env, or give it an absolute path."}
	}
	own, ownFromVariable, ownErr := schedule.DefaultClaudeFolder()
	fromVariable, recorded := ownFromVariable, d.State == "responsive" && d.claudeFolder != nil
	if recorded {
		fromVariable = d.claudeFolder.FromVariable
	}
	out := sessionFolder{}
	if !recorded {
		out.caveat = " " + unrecordedFolderReason(d) + " Doctor therefore read the folder a check started from this shell would use."
	}
	if dir, set := routeHomeFolder(env); set && !fromVariable {
		if !filepath.IsAbs(dir) {
			return sessionFolder{untold: "The home folder the route's env sets is not an absolute path, so Looptender cannot tell which folder that is, or whether the route is paid.", fix: "Correct the home folder in the route's env, or remove it."}
		}
		out.dir, out.file = dir, "settings.json in .claude in the home folder the route's env sets"
		return out
	}
	if !recorded {
		if ownErr != nil {
			untold := defaultLoginUntold()
			return sessionFolder{untold: untold.text, fix: untold.fix, caveat: out.caveat}
		}
		out.dir, out.file = own, defaultLoginFile(ownFromVariable)
		return out
	}
	if !d.claudeFolder.Known() {
		return sessionFolder{untold: "The running supervisor's CLAUDE_CONFIG_DIR is empty or not an absolute path, so Looptender cannot tell which folder that is, or whether the route is paid.", fix: defaultLoginStartFix}
	}
	candidates := []string{accounts.ClaudeDefaultDirectory(userHomeDir())}
	if ownErr == nil {
		candidates = append(candidates, own)
	}
	for _, dir := range candidates {
		if filepath.IsAbs(dir) && d.claudeFolder.Is(dir) {
			out.dir, out.file = dir, defaultLoginFile(fromVariable)
			return out
		}
	}
	return sessionFolder{caveat: " The running supervisor uses another folder than this shell does, so doctor cannot tell whether the default login is paid."}
}

func unrecordedFolderReason(d daemonStatus) string {
	switch d.State {
	case "responsive":
		return "The running supervisor's build does not report which folder that is, so doctor cannot tell."
	case "skipped":
		return "With --offline, doctor did not ask the running supervisor which folder that is, so it cannot tell."
	default:
		return "No running supervisor answered, so doctor cannot tell which folder that is."
	}
}

func doctorDefaultLogins(r *doctorReport, routes []loopRoute, d daemonStatus) {
	type finding struct {
		status, text, fix string
	}
	var order []finding
	ids := map[finding][]string{}
	note := func(f finding, id string) {
		if ids[f] == nil {
			order = append(order, f)
		}
		ids[f] = append(ids[f], id)
	}
	for _, rt := range routes {
		a := rt.agent
		if a.BB != nil && a.Provider == "claude-code" {
			note(finding{"unavailable", "runs in a BB thread, which gets its Claude Code folder from BB's environment. Doctor cannot tell which folder that is, or whether its login is paid.", "Check settings.json in the folder BB's Claude Code threads use."}, rt.id)
			continue
		}
		if a.Claude == nil || a.Claude.Env["CLAUDE_CONFIG_DIR"] != "" {
			continue
		}
		const lead = "names no account folder, so it uses the default Claude Code login. "
		folder := loopSessionFolder(a.Claude.Env, d)
		switch {
		case folder.untold != "":
			note(finding{"warning", lead + folder.untold + folder.caveat, folder.fix}, rt.id)
		case folder.dir == "":
			note(finding{"unavailable", strings.TrimSpace(lead + strings.TrimSpace(folder.caveat)), "Run doctor with the CLAUDE_CONFIG_DIR supervision was started with, or give the route its own account folder."}, rt.id)
		default:
			problem := defaultLoginProblemIn(folder.dir, folder.file, a.Billing)
			switch {
			case problem != nil && problem.reason == schedule.ReasonRouteBillingMismatch:
				note(finding{"warning", lead + problem.text + " Its turns may be billed per use." + folder.caveat + " This is a warning only: the loop keeps using the route.", problem.fix + " Every loop on this folder is affected, so correct it once."}, rt.id)
			case problem != nil:
				note(finding{"warning", lead + problem.text + folder.caveat, problem.fix}, rt.id)
			case folder.caveat != "":
				note(finding{"unavailable", lead + strings.TrimSpace(folder.caveat) + " Nothing there shows a paid login.", "Start supervision, then run doctor without --offline to check the folder the loop's sessions use."}, rt.id)
			}
		}
	}
	for _, f := range order {
		names := ids[f]
		label := "route " + names[0]
		if len(names) > 1 {
			label = "each of routes " + strings.Join(names, ", ")
		}
		r.add("agent."+names[0]+".default_login", f.status, "Loop "+r.Loop+": "+label+" "+f.text, f.fix)
	}
}
