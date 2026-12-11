package main

import (
	"strings"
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
	Fix    string `json:"fix,omitempty"`
}

type studioFixContext struct {
	provider          string
	canReauth         bool
	launcherVersion   string
	launcherSupported bool
	launcherUnsigned  bool
	launcherUnchecked bool
}

type dockAccountUpdating struct {
	updating *accounts.UsageUpdating
	status   accounts.Status
}

var studioUpdatesLabel = map[string]string{
	usageDefaultNeedsReview:    "review needed",
	usageDefaultUnverifiable:   "program not verified",
	"program_missing":          "program missing",
	accounts.StatusNotSignedIn: "not signed in",
	accounts.StatusNotChecked:  "needs a sign-in check",
	accounts.StatusCheckFailed: "sign-in check failed",
	accounts.StatusUnsupported: "no sign-in check here",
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
	usageReadShellRoute:        "no reading on this install",
	usageDefaultNoGrok:         "grok not found",
}

func studioUpdatesOf(u *accounts.UsageUpdating, status accounts.Status, fc studioFixContext) studioAccountUpdates {
	if u == nil {
		return studioAccountUpdates{State: studioUpdatesUnknown}
	}
	out := studioAccountUpdates{Reason: u.Reason, Text: studioSentence(u.Text)}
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
		out.State = studioUpdatesNotRunning
		out.Label = studioUpdatesLabel["stopped"]
		if out.Reason == usageReadShellRoute {
			out.State, out.Label = studioUpdatesNone, studioUpdatesLabel[usageReadShellRoute]
		}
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
	out.Action, out.Fix = studioFixFor(u.State, out.Reason, status, fc)
	return out
}

func studioSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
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

func studioAccountUpdatesFor(a accountuse.AccountUse, updating map[string]dockAccountUpdating, canReauth map[string]bool, launcher dockClaudeLauncher) studioAccountUpdates {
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
		got := studioUpdatesOf(u.updating, u.status, studioFixContext{provider: a.Provider, canReauth: canReauth[h], launcherVersion: launcher.version, launcherSupported: launcher.supported, launcherUnsigned: launcher.unsigned, launcherUnchecked: launcher.unchecked})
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

func studioFixFor(state, reason string, status accounts.Status, fc studioFixContext) (string, string) {
	switch {
	case reason == "program_missing":
		if fc.provider != "claude-code" {
			return "", "Select the provider's current program with looptender accounts update --cli."
		}
		if fc.launcherSupported {
			return studioActionAccountUseLauncher, ""
		}
		if fc.launcherUnchecked {
			return "", "Checking the installed Claude Code (" + fc.launcherVersion + "); the fix appears here once that check finishes."
		}
		if fc.launcherUnsigned {
			return "", "The installed Claude Code (" + fc.launcherVersion + ") does not carry Anthropic's code signature, so the usage reader will not run it. Reinstall Claude Code, then use the fix here."
		}
		if fc.launcherVersion != "" {
			return "", "The installed Claude Code (" + fc.launcherVersion + ") is older than the usage reader supports. Update Claude Code, then use the fix here."
		}
		return "", "No Claude Code launcher was found on PATH or at ~/.local/bin/claude. Install or update Claude Code, then use the fix here."
	case reason == usageReadShellRoute:
		return "", "Nothing to fix here. This Grok install answers grok usage on its shell route, which gives no reading; looptender does not start Grok's background service or change its settings to get one. It checks again once a day, and at once when the grok program changes."
	case reason == usageDefaultNoGrok:
		return "", "Install Grok Build's grok command on this device's PATH; updates then start on their own."
	case reason == usageDefaultNeedsReview || status.Action == panelAccountSelectionAction:
		return panelAccountSelectionAction, ""
	case state == "stopped" && usageReadCannotHeal(reason):
		return "", studioStopCannotHealFix(reason)
	case reason == accounts.StatusNotChecked, reason == accounts.StatusCheckFailed:
		return studioActionAccountCheck, ""
	case state == "stopped", state == "paused", reason == usageDefaultAccountOff, reason == usageDefaultDeviceOff:
		return studioActionAccountKeepUpdated, ""
	case reason == accounts.StatusNotSignedIn:
		if fc.canReauth {
			return studioActionAccountReauth, ""
		}
		return "", "Sign in with the provider's own tool for this account's directory (for Claude Code, claude auth login with that CLAUDE_CONFIG_DIR), then use Check sign-in here."
	case reason == "quota_unavailable":
		return "", "The CLI reports no quota for this login, which usually means its session lapsed while the account sat unused. Use the account once in its own CLI, or sign in again with the provider's tool for that account directory; reads then pick it up."
	case reason == "scheduler_not_running":
		return "", "Reads run only while the looptender menu or a panel is running. Open the menu, or keep this Studio's panel running."
	case reason == "settings_unavailable":
		return "", "The usage update settings file cannot be read. Run looptender accounts usage-polling --default off to replace it, then turn updates on again."
	case reason == usageDefaultUnverifiable:
		return "", "The selected program or a directory changed in place. Select it again with looptender accounts update."
	}
	return "", ""
}

func studioStopCannotHealFix(reason string) string {
	switch reason {
	case "unverified_cli":
		return "The selected program is not one the usage reader runs. Select a supported program with looptender accounts update; updates then start on their own."
	case "isolation_unavailable":
		return "Claude Code would not give an isolated usage read. Either a managed hook policy is active or unreadable for this account, NODE_OPTIONS, NODE_PATH, BUN_OPTIONS, BUN_INSPECT, DYLD_* or LD_* is set where the menu or panel runs, or Claude Code did not confirm an isolated session (hooks not applied, a session that was not idle, a version the reader does not support, or extra behaviours in its answer). Remove the cause you can find (a managed policy belongs to whoever manages this Claude Code; a version is fixed by updating Claude Code), then turn updates on again with looptender accounts usage-polling --id ACCOUNT_ID --enable."
	case "no_account", "api_key", "account_type":
		return "This login is not a subscription the usage reader can read. Sign in to a subscription with the provider's own tool for this account's directory, then select it again with looptender accounts update; updates then start on their own."
	}
	return "This looptender cannot read the provider's answer for this account. Updates start again after a successful read, or with a looptender that reads it."
}
