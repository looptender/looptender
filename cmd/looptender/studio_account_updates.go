package main

import (
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
)

const studioReadingStaleAfter = 3 * accountUsageDefaultCadence

const (
	studioUpdatesRunning    = "running"
	studioUpdatesStarting   = "starting"
	studioUpdatesRetrying   = "retrying"
	studioUpdatesNotRunning = "not_running"
	studioUpdatesOff        = "off"
	studioUpdatesNone       = "none"
	studioUpdatesUnknown    = "unknown"
)

type studioAccountUpdates struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Label  string `json:"label,omitempty"`
	Text   string `json:"text,omitempty"`
	Action string `json:"action,omitempty"`
}

type dockAccountUpdating struct {
	updating *accounts.UsageUpdating
	status   accounts.Status
}

var studioUpdatesLabel = map[string]string{
	usageDefaultNeedsReview:    "review needed",
	usageDefaultUnverifiable:   "program not verified",
	"program_missing":          "program missing",
	"program_unsupported":      "build not supported",
	accounts.StatusNotSignedIn: "not signed in",
	accounts.StatusNotChecked:  "sign-in not checked",
	accounts.StatusCheckFailed: "sign-in check failed",
	accounts.StatusUnsupported: "sign-in not checked",
	usageDefaultDeviceOff:      "off on this device",
	usageDefaultAccountOff:     "turned off",
	usageDefaultNoReader:       "no usage reading",
	usageDefaultPaidOnly:       "only a paid probe here",
	usageDefaultUnsupported:    "no free reading here",
	usageDefaultOptIn:          "not on by default",
	"scheduler_not_running":    "menu and panel closed",
	"stopped":                  "stopped after failed reads",
	"settings_unavailable":     "settings unavailable",
	"selection_changed":        "selection changed",
	"quota_unavailable":        "no quota from the CLI",
	"read_failed":              "last read failed",
}

func studioUpdatesOf(u *accounts.UsageUpdating, status accounts.Status, canReauth bool) studioAccountUpdates {
	if u == nil {
		return studioAccountUpdates{State: studioUpdatesUnknown}
	}
	out := studioAccountUpdates{Reason: u.Reason, Text: u.Text}
	switch u.State {
	case "enabled":
		out.State = studioUpdatesRunning
	case "default_pending":
		out.State = studioUpdatesStarting
	case "backoff":
		out.State = studioUpdatesRetrying
		if out.Reason == "" {
			out.Reason = "read_failed"
		}
	case "waiting":
		out.State, out.Reason = studioUpdatesNotRunning, "scheduler_not_running"
	case "stopped":
		out.State, out.Action = studioUpdatesNotRunning, studioActionAccountRefreshQuota
		out.Label = studioUpdatesLabel["stopped"]
	case "paused":
		out.State = studioUpdatesNotRunning
		if out.Reason == "" {
			out.Reason = "selection_changed"
		}
	case "unavailable":
		out.State, out.Reason = studioUpdatesNotRunning, "settings_unavailable"
	default:
		switch u.Reason {
		case usageDefaultDeviceOff, usageDefaultAccountOff:
			out.State = studioUpdatesOff
		case usageDefaultNoReader, usageDefaultPaidOnly, usageDefaultUnsupported, usageDefaultOptIn:
			out.State = studioUpdatesNone
		default:
			out.State = studioUpdatesNotRunning
		}
	}
	if out.Label == "" {
		out.Label = studioUpdatesLabel[out.Reason]
	}
	if out.Action == "" {
		switch {
		case out.Reason == usageDefaultNeedsReview || status.Action == panelAccountSelectionAction:
			out.Action = panelAccountSelectionAction
		case canReauth && (out.Reason == accounts.StatusNotSignedIn || out.Reason == accounts.StatusCheckFailed):
			out.Action = studioActionAccountReauth
		}
	}
	return out
}

func studioUpdatesRefresh(state string) bool {
	return state == studioUpdatesRunning || state == studioUpdatesStarting || state == studioUpdatesRetrying
}

func studioReadingStale(observedAt *time.Time, updates studioAccountUpdates, now time.Time) bool {
	if observedAt == nil {
		return false
	}
	return !studioUpdatesRefresh(updates.State) || now.Sub(*observedAt) > studioReadingStaleAfter
}

func studioAccountUpdatesFor(a accountuse.AccountUse, updating map[string]dockAccountUpdating, canReauth map[string]bool) studioAccountUpdates {
	handles := []string{a.Handle}
	for _, e := range a.Entries {
		if e.Handle != a.Handle {
			handles = append(handles, e.Handle)
		}
	}
	var first *studioAccountUpdates
	for _, h := range handles {
		u, ok := updating[h]
		if !ok {
			continue
		}
		got := studioUpdatesOf(u.updating, u.status, canReauth[h])
		if studioUpdatesRefresh(got.State) {
			return got
		}
		if first == nil {
			first = &got
		}
	}
	if first == nil {
		return studioAccountUpdates{State: studioUpdatesUnknown}
	}
	return *first
}
