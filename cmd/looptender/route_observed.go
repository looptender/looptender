package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

const observedMaxAge = 24 * time.Hour

const (
	observedDirectoryOf = "directory_of"
	observedNoEntry     = "no_entry"
	observedUnknown     = "unknown"
)

type observedAccount struct {
	State          string     `json:"state"`
	Reason         string     `json:"reason,omitempty"`
	Provider       string     `json:"provider"`
	Card           string     `json:"card,omitempty"`
	Handle         string     `json:"handle,omitempty"`
	Label          string     `json:"label,omitempty"`
	Text           string     `json:"text"`
	Seen           string     `json:"seen,omitempty"`
	Command        string     `json:"command,omitempty"`
	ObservedAt     *time.Time `json:"observedAt,omitempty"`
	Source         string     `json:"source,omitempty"`
	LoginCheckedAt *time.Time `json:"loginCheckedAt,omitempty"`
	Configured     string     `json:"configured,omitempty"`
	Differs        bool       `json:"differs,omitempty"`
}

func sameLogin(logins map[string]accounts.LoginEntry, a, b string) bool {
	la, oka := logins[a]
	lb, okb := logins[b]
	return oka && okb && la.Last.Fingerprint != "" && la.Last.Fingerprint == lb.Last.Fingerprint
}

func (o *observedAccount) againstConfigured(statedID string, catalog *accounts.File, logins map[string]accounts.LoginEntry) *observedAccount {
	if o == nil || statedID == "" || (o.State != observedDirectoryOf && o.State != observedNoEntry) || o.Card == statedID {
		return o
	}
	label := statedID
	if catalog != nil {
		if e := accounts.Find(catalog, statedID); e != nil {
			label, statedID = clip(e.Label, 120), e.ID
		}
	}
	if o.Card == statedID || (o.Card != "" && sameLogin(logins, o.Card, statedID)) {
		return o
	}
	o.Configured, o.Differs = label, true
	if o.State == observedDirectoryOf {
		_, checked, _ := strings.Cut(o.Text, " · ")
		o.Text = "using the directory for " + o.Label + ", but its route names " + label + " · unclear whose limits apply"
		if checked != "" {
			o.Text += " · " + checked
		}
	} else {
		o.Text = "running on a directory no saved account names, not " + label + " that its route names."
	}
	return o
}

func (o *observedAccount) known() bool {
	return o != nil && o.State == observedDirectoryOf
}

const observedHookText = " The hook `looptender cortex hook print claude-code --route-account` prints, once you add it to Claude Code's settings, records it at each turn of the loop's own thread."

var observedUnknownText = map[string]string{
	"not_observed":        "unknown: nothing has been observed. `looptender route-account note -c CONFIG`, run in one of BB's Claude threads, records the directory BB gives it (CLAUDE_CONFIG_DIR), or that it runs on Claude's default login." + observedHookText,
	"stale":               "unknown: the last observation is more than a day old, and BB may have been given another directory since. `looptender route-account note -c CONFIG`, run in one of BB's Claude threads, records it again." + observedHookText,
	"record_unreadable":   "unknown: the saved observation could not be read.",
	"catalog_unavailable": "unknown: the accounts catalog could not be read.",
	"ambiguous":           "unknown: more than one saved account names what was observed.",
}

var observedSourceText = map[string]string{
	state.RouteAccountFromSupervisor: "in the environment a supervisor was started with",
	state.RouteAccountFromThread:     "in a BB thread's turn",
}

var observedVariable = map[string]string{"claude-code": "CLAUDE_CONFIG_DIR"}
var observedMarker = map[string]string{"claude-code": "CLAUDECODE"}

func observedProvider(a config.Agent) bool {
	return a.BB != nil && observedVariable[a.Provider] != ""
}

func observeRouteAccount(provider string, rec *state.RouteAccount, recErr error, catalog *accounts.File, logins map[string]accounts.LoginEntry, now time.Time) *observedAccount {
	out := &observedAccount{State: observedUnknown, Provider: provider}
	unknown := func(reason string) *observedAccount {
		out.Reason, out.Text = reason, observedUnknownText[reason]
		return out
	}
	if recErr != nil {
		return unknown("record_unreadable")
	}
	obs, ok := rec.For(provider)
	if !ok {
		return unknown("not_observed")
	}
	at := obs.ObservedAt
	out.ObservedAt, out.Source = &at, obs.Source
	out.Seen = "seen " + dockAgo(now, at) + ", " + observedSourceText[obs.Source]
	if now.Sub(at) > observedMaxAge || at.Sub(now) > time.Minute {
		return unknown("stale")
	}
	if catalog == nil {
		return unknown("catalog_unavailable")
	}
	var found []accounts.Entry
	home := userHomeDir()
	for _, e := range catalog.Entries {
		if accountuse.RecordMatches(e, provider, obs, rec.Key, home) {
			found = append(found, e)
		}
	}
	switch {
	case len(found) > 1:
		return unknown("ambiguous")
	case len(found) == 0:
		out.State = observedNoEntry
		out.Text = "running on a directory no saved account names."
		out.Command = "looptender accounts add --label NAME --provider " + provider + ` --selection explicit_directory --account-dir "$` + observedVariable[provider] + `"`
		if obs.Selection == state.RouteAccountInherited {
			out.Text = "running on the default login, which no saved account names."
			out.Command = "looptender accounts add --label NAME --provider " + provider + " --selection inherited"
		}
		return out
	}
	e := found[0]
	settingOf := e
	if obs.Selection == state.RouteAccountInherited && e.DefaultLogin {
		settingOf = accounts.Entry{Provider: e.Provider, Mode: "inherited"}
	}
	if setting := accounts.EntryLoginSetting(settingOf, home); setting != "" {
		out.Reason = "login_setting"
		out.Text = "unknown: " + observedProviderName(provider) + "'s own settings can choose another login (" + setting + ")."
		return out
	}
	out.Card, out.Handle, out.Label = e.ID, catalog.Handle(e.ID), clip(e.Label, 120)
	checked := "login never checked"
	if l, ok := logins[e.ID]; ok && !l.Last.At.IsZero() {
		at := l.Last.At
		out.LoginCheckedAt = &at
	} else if e.Last != nil && !e.Last.At.IsZero() {
		at := e.Last.At
		out.LoginCheckedAt = &at
	}
	if out.LoginCheckedAt != nil {
		checked = "login last checked " + out.LoginCheckedAt.UTC().Format("2006-01-02")
	}
	if l, ok := logins[e.ID]; ok && l.Previous != nil {
		checked += ", when it was a different login than on " + l.Previous.At.UTC().Format("2006-01-02")
	}
	out.State = observedDirectoryOf
	out.Text = "running on the directory of " + out.Label + " · " + checked
	return out
}

var observedAccountsDir string

func describeRouteAccount(stateDir string, a config.Agent, now time.Time) *observedAccount {
	if !observedProvider(a) {
		return nil
	}
	rec, recErr := state.LoadRouteAccount(stateDir)
	var catalog *accounts.File
	var logins map[string]accounts.LoginEntry
	if dir, err := accountsDirectory(observedAccountsDir); err == nil {
		if f, err := accounts.Load(dir); err == nil {
			catalog = &f
			logins, _ = accounts.LoadLogins(dir)
		}
	}
	return observeRouteAccount(a.Provider, rec, recErr, catalog, logins, now).againstConfigured(a.Account, catalog, logins)
}

func observedProviderName(provider string) string {
	switch provider {
	case "claude-code":
		return "Claude"
	case "codex":
		return "Codex"
	}
	return provider
}

func printRouteAccount(w io.Writer, o *observedAccount, now time.Time) {
	if o == nil {
		return
	}
	fmt.Fprintf(w, "account (a BB %s thread): %s", observedProviderName(o.Provider), o.Text)
	if o.Seen != "" && o.State != observedUnknown {
		fmt.Fprintf(w, " (%s)", o.Seen)
	}
	fmt.Fprintln(w)
	if o.Command != "" {
		fmt.Fprintf(w, "  to save it as an account, in a BB thread: %s\n", o.Command)
	}
}

const observedLineLabel = 16

func observedLimitReason(o *observedAccount, u *usageLimitStatus, cards []accounts.Card, now time.Time) string {
	if !o.known() || u == nil || u.ResetsAt.IsZero() {
		return ""
	}
	limit := strings.TrimSpace(u.Words)
	if limit == "" {
		limit = "usage limit"
	}
	when := "resets " + u.ResetsAt.UTC().Format("2 Jan 15:04 UTC")
	if u.ResetPassed {
		when = "its reset has passed"
	}
	text := "A BB " + observedProviderName(o.Provider) + " thread was on the directory of " + clip(o.Label, observedLineLabel)
	if o.ObservedAt != nil {
		text += " " + dockAgo(now, *o.ObservedAt)
	}
	text += " (" + clip(limit, 26) + ", " + when + ")"
	type other struct {
		label string
		left  float64
		at    time.Time
	}
	var others []other
	for _, c := range cards {
		if c.ID == o.Card || c.Provider != o.Provider || c.Quota == nil {
			continue
		}
		s := accounts.SummarizeQuota(*c.Quota, now)
		at := s.ObservedAt
		if at == nil {
			at = s.RetrievedAt
		}
		left, have := 0.0, false
		for _, r := range s.Rows {
			if r.RemainingPercent != nil && !r.Ended && (!have || *r.RemainingPercent < left) {
				left, have = *r.RemainingPercent, true
			}
		}
		if s.State == "reported" && have && at != nil {
			others = append(others, other{clip(c.Label, observedLineLabel), left, *at})
		}
	}
	if len(others) == 0 {
		return text + "; no other saved " + observedProviderName(o.Provider) + " account has a reading."
	}
	sort.SliceStable(others, func(i, j int) bool { return others[i].left > others[j].left })
	return fmt.Sprintf("%s; %s has %.0f%% left, read %s.", text, others[0].label, others[0].left, dockAgo(now, others[0].at))
}

const routeAccountUsage = "usage: route-account note -c CONFIG\n       route-account note --hook claude-code"

func routeAccountCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "note" {
		e.errf(routeAccountUsage)
		return exitUsage
	}
	if checkTurnHookRequested(args[1:]) {
		return routeAccountHook(args[1:], time.Now())
	}
	fs := flag.NewFlagSet("route-account note", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", "the loop's configuration")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *cfgPath == "" {
		e.errf(routeAccountUsage)
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("route-account note: %v", err)
		return exitFailed
	}
	a := cfg.Loop.Agent
	seen, err := threadRouteDirectory(a)
	if err != nil {
		e.errf("route-account note: %v; nothing recorded", err)
		return exitFailed
	}
	now := time.Now()
	if err := noteThreadRoute(cfg.Loop.StateDir, a.Provider, seen, now); err != nil {
		e.errf("route-account note: not recorded: %v", err)
		return exitFailed
	}
	printRouteAccount(e.stdout, describeRouteAccount(cfg.Loop.StateDir, a, now), now)
	return exitOK
}

func threadRouteDirectory(a config.Agent) (string, error) {
	if !observedProvider(a) {
		return "", errors.New("only a BB loop on Claude Code has an account directory looptender can observe")
	}
	if os.Getenv("BB_THREAD_ID") == "" || os.Getenv(observedMarker[a.Provider]) != "1" {
		return "", errors.New("this is not a BB thread running Claude Code, so its environment says nothing about BB's Claude threads")
	}
	if os.Getenv("BB_THREAD_ID") != a.BB.Thread {
		return "", errors.New("this is not the loop's own BB thread, and another thread's environment says nothing about it")
	}
	if name := accounts.LoginSelector(a.Provider, accounts.EnvironmentNames(os.Environ())); name != "" {
		return "", fmt.Errorf("%s is set in this thread, so its login may not come from a directory", name)
	}
	seen := os.Getenv(observedVariable[a.Provider])
	settingsDir := seen
	if settingsDir == "" {
		settingsDir = accounts.ClaudeDefaultDirectory(userHomeDir())
	}
	cwd, err := os.Getwd()
	if err != nil || settingsDir == "" {
		return "", errors.New("the settings Claude Code reads here could not be found")
	}
	if found := accounts.ClaudeSettingsSelector(accounts.ClaudeSettingsPaths(settingsDir, accounts.ProjectDirectories(cwd)...)); found != "" {
		return "", fmt.Errorf("Claude Code's settings can choose the login here (%s)", found)
	}
	if seen != "" && (!filepath.IsAbs(seen) || len(seen) > 4096) {
		return "", errors.New("the directory is not an absolute path")
	}
	return seen, nil
}

func noteThreadRoute(stateDir, provider, dir string, now time.Time) error {
	var err error
	if dir == "" {
		_, err = state.NoteRouteAccountUnset(stateDir, provider, state.RouteAccountFromThread, now, now)
	} else {
		_, err = state.NoteRouteAccount(stateDir, provider, dir, state.RouteAccountFromThread, now, now)
	}
	return err
}

func userHomeDir() string {
	home, _ := os.UserHomeDir()
	return home
}
