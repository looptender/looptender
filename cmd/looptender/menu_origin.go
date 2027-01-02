package main

import (
	"os"
	"slices"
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

var menuOriginClient = []string{"status", "review", "apply"}

func menuOriginAllows(args []string) bool {
	if len(args) == 0 {
		return false
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch args[0] {
	case "panel", "studio":
		return true
	case "menu":
		return sub == "status" || sub == "login"
	case "registry":
		return sub == "list"
	case "accounts":
		return sub == "usage-worker"
	case "client":
		return slices.Contains(menuOriginClient, sub) && !slices.Contains(args[2:], "resume")
	}
	return false
}
