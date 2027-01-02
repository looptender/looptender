package main

import (
	"os"
	"slices"
	"strings"
)

const (
	menuOriginVar     = "LOOPTENDER_MENU_ORIGIN"
	menuOriginAgent   = "agent-request"
	menuOriginSession = "this Studio session was opened from a menu an agent asked for; confirm it's you in the menu, or quit the menu and open it yourself"
	menuOriginRefusal = "refused: this command was run by a Looptender menu that an agent asked for or that was started from an agent's session. Such a menu shows state, pauses and stops, and nothing else. Confirm it's you in the menu, or quit the menu and open it yourself."
)

var personMarkers = append(slices.Clone(completionMarkers), menuOriginVar)

var menuOriginLookup = os.LookupEnv

func menuOriginMarked() bool {
	_, ok := menuOriginLookup(menuOriginVar)
	return ok
}

func menuOriginAny([]string) bool { return true }

func menuOriginWord(rest []string, at int, allowed ...string) bool {
	return len(rest) > at && slices.Contains(allowed, rest[at])
}

var (
	menuOriginClientActions = []string{"pause", "stop"}
	menuOriginLoginVerbs    = []string{"status", "off", menuLoginReportRegistered, menuLoginReportFailed, menuLoginReportUnconfirmed}
)

var menuOriginAllowed = map[string]func(rest []string) bool{
	"panel": func(rest []string) bool {
		return len(rest) == 0 || strings.HasPrefix(rest[0], "-") || menuOriginWord(rest, 0, "list", "status", "stop") ||
			(menuOriginWord(rest, 0, "notify") && menuOriginWord(rest, 1, "heartbeat"))
	},
	"__panel-server": menuOriginAny,
	"menu": func(rest []string) bool {
		return menuOriginWord(rest, 0, "status") || (menuOriginWord(rest, 0, "login") && menuOriginWord(rest, 1, menuOriginLoginVerbs...))
	},
	"registry": func(rest []string) bool { return menuOriginWord(rest, 0, "list") },
	"accounts": func(rest []string) bool { return menuOriginWord(rest, 0, "usage-worker") },
	"client": func(rest []string) bool {
		return menuOriginWord(rest, 0, "status") || (menuOriginWord(rest, 0, "review", "apply") && menuOriginWord(rest, 1, menuOriginClientActions...))
	},
}

func menuOriginClientAction(action string) bool {
	return !menuOriginMarked() || (slices.Contains(menuOriginClientActions, action) && !panelPersonOnlyActions[action])
}

var menuOriginRefused = []string{
	"control", "hint", "local", "legacy-retire", "memory", "cortex", "project", "ask-tools", "inbox", "cloud", "messages", "names", "migrate",
	"routes", "limits", "successor", "handoff-request", "decisions", "memory-dir", "shared-rules", "review-level", "reply", "records", "claim",
	"afk", "back", "away", "feedback-records", "transfer", "open", "lanes", "assignment", "goal", "prompt-policy", "config", "service", "schedule",
	"router", "__router-run", "__router-front", "__service-daemon", "daemon-shutdown", "start", "__start-background", "finish", "goals", "model-step", "model-switch",
	"route-account", "usage-rank", "usage-overhead", "usage-watch", "timing", "effort-ceiling", "metered", "timeline", "runs", "adapter", "dock",
	"studio", "build", "telegram", "doctor", "init", "version", "--version", "pr-backlog", "delivery", "pr-ready", "outcome", "ci-wait", "admission",
	"net-retry", "fallbacks", "report", "session", adoptCommandName, "resume", "await-user", "complete", "enable",
	"disable", "archive", "unarchive", "display-name", "wait", "retarget", "session reset", "session clear-unconfirmed", "report flush",
	"report resume", "validate", "tick", "daemon", "status", "context", "stop", "pause", "fallbacks check", "fallbacks list", "report test",
}

func menuOriginAllows(args []string) bool {
	if len(args) == 0 {
		return false
	}
	rule := menuOriginAllowed[args[0]]
	return rule != nil && rule(args[1:])
}
