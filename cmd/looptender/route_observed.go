package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

// Which saved account a BB route was observed to run under: display only.
// BB runs its agents itself and reports no account, so the one thing that
// can be observed is the account directory BB's environment names for a
// provider (state.RouteAccount). This file turns that into words. It never
// claims the account: a directory can be logged in to another account at
// any time, so the words are "the directory of <label>" with the date its
// login was last checked. Nothing decides on any of it.

// observedMaxAge is how old an observation may be and still be said. BB can
// be given another directory at any time and does not say when, so an
// observation is only as good as it is recent.
const observedMaxAge = 24 * time.Hour

// States of an observed account.
const (
	observedDirectoryOf = "directory_of"    // one catalog entry names the observed directory
	observedInherited   = "inherited_login" // the provider's default login, and one entry is saved for it
	observedNoEntry     = "no_entry"        // observed, and no catalog entry names it
	observedUnknown     = "unknown"
)

// observedAccount is the observation in words, for status, the panel and
// the menu. It carries no path and no directory digest.
type observedAccount struct {
	State string `json:"state"`
	// Reason says why State is unknown: not_observed, stale,
	// record_unreadable, catalog_unavailable or ambiguous.
	Reason   string `json:"reason,omitempty"`
	Provider string `json:"provider"`
	// Card is the catalog ID of the entry and Label its label; Handle is
	// the entry's handle, as panel list names accounts.
	Card   string `json:"card,omitempty"`
	Handle string `json:"handle,omitempty"`
	Label  string `json:"label,omitempty"`
	// Text is the whole sentence. Command, for no_entry, adds an entry.
	Text    string `json:"text"`
	Command string `json:"command,omitempty"`
	// ObservedAt and Source are the observation's; LoginCheckedAt is when
	// the entry's login was last checked, absent when it never was.
	ObservedAt     *time.Time `json:"observedAt,omitempty"`
	Source         string     `json:"source,omitempty"`
	LoginCheckedAt *time.Time `json:"loginCheckedAt,omitempty"`
}

// known says the observation names a saved account's directory or login.
func (o *observedAccount) known() bool {
	return o != nil && (o.State == observedDirectoryOf || o.State == observedInherited)
}

var observedUnknownText = map[string]string{
	"not_observed":        "unknown: nothing has been observed yet. A supervisor started from a BB thread records it at its next check; `looptender route-account note -c CONFIG`, run in a BB thread, records it now.",
	"stale":               "unknown: the last observation is more than a day old, and BB may have been given another directory since.",
	"record_unreadable":   "unknown: the saved observation could not be read.",
	"catalog_unavailable": "unknown: the accounts catalog could not be read.",
	"ambiguous":           "unknown: more than one saved account names what was observed.",
}

var observedSourceText = map[string]string{
	state.RouteAccountFromSupervisor: "the environment of a supervisor started from a BB thread",
	state.RouteAccountFromThread:     "a command run in a BB thread",
	state.RouteAccountFromPlugin:     "the BB plugin",
}

var observedVariable = map[string]string{"claude-code": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}

// observedProvider says whether an agent is a BB route of a provider whose
// account directory can be observed.
func observedProvider(a config.Agent) bool {
	return a.BB != nil && observedVariable[a.Provider] != ""
}

// observeRouteAccount is the pure rule. rec is the loop's record (nil when
// there is none) and recErr its read error; catalog is nil when it could
// not be read; logins may be nil.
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
	if now.Sub(at) > observedMaxAge || at.Sub(now) > time.Minute {
		return unknown("stale")
	}
	if catalog == nil {
		return unknown("catalog_unavailable")
	}
	var found []accounts.Entry
	for _, e := range catalog.Entries {
		if e.Provider != provider || e.Mode != obs.Selection {
			continue
		}
		if obs.Selection == "inherited" || (e.Directory != "" && state.RouteDirectoryDigest(rec.Key, provider, e.Directory) == obs.DirectoryDigest) {
			found = append(found, e)
		}
	}
	switch {
	case len(found) > 1:
		return unknown("ambiguous")
	case len(found) == 0 && obs.Selection == "inherited":
		out.State = observedNoEntry
		out.Text = "running on the " + provider + " default login, which no saved account names."
		out.Command = "looptender accounts add --label NAME --provider " + provider + " --selection inherited"
		return out
	case len(found) == 0:
		out.State = observedNoEntry
		out.Text = "running on a directory no saved account names."
		out.Command = "looptender accounts add --label NAME --provider " + provider + ` --selection explicit_directory --account-dir "$` + observedVariable[provider] + `"`
		return out
	}
	e := found[0]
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
	if obs.Selection == "inherited" {
		out.State = observedInherited
		out.Text = "running on the " + provider + " default login, saved as " + out.Label + " · " + checked
	}
	return out
}

// observedAccountsDir is the catalog observations are matched against: ""
// is the default catalog; only tests set another.
var observedAccountsDir string

// describeRouteAccount reads a loop's record, the catalog and the login
// fingerprints (files only) for a BB route's provider. nil when the agent
// is not such a route.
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
	return observeRouteAccount(a.Provider, rec, recErr, catalog, logins, now)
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

// printRouteAccount is status's line for it.
func printRouteAccount(w io.Writer, o *observedAccount, now time.Time) {
	if o == nil {
		return
	}
	fmt.Fprintf(w, "account (BB's %s threads): %s", observedProviderName(o.Provider), o.Text)
	if o.ObservedAt != nil && o.State != observedUnknown {
		fmt.Fprintf(w, " (observed %s, from %s)", dockAgo(now, *o.ObservedAt), observedSourceText[o.Source])
	}
	fmt.Fprintln(w)
	if o.Command != "" {
		fmt.Fprintf(w, "  to save it as an account, in a BB thread: %s\n", o.Command)
	}
}

// observedLimitReason is the menu's line for a loop waiting on a usage
// limit whose account directory was observed: which saved account's
// directory BB's threads are on, the limit and its reset, and the other
// saved account of that provider with the most quota left at its last
// reading. "" when nothing was observed, so the row keeps its own words.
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
	on := "the directory of " + o.Label
	if o.State == observedInherited {
		on = "the default login, saved as " + o.Label
	}
	text := "BB's " + observedProviderName(o.Provider) + " threads are on " + on + " (" + limit + ", " + when + ")"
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
			others = append(others, other{clip(c.Label, 120), left, *at})
		}
	}
	if len(others) == 0 {
		return text + "; no other saved " + observedProviderName(o.Provider) + " account has a quota reading."
	}
	sort.SliceStable(others, func(i, j int) bool { return others[i].left > others[j].left })
	return fmt.Sprintf("%s; %s has %.0f%% left, read %s.", text, others[0].label, others[0].left, dockAgo(now, others[0].at))
}

// routeAccountCommand is "route-account note": it records, for a loop, the
// account directory this command's own environment names for a provider.
// It is meant to be run in a BB thread, whose environment is the one BB
// gives its agents; with --source plugin the BB plugin passes the directory
// it runs with instead. It writes the loop's observation record and nothing
// else: no route, account, control or login is changed, and no provider is
// contacted.
func routeAccountCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "note" {
		e.errf("usage: route-account note -c CONFIG [--provider claude-code|codex] [--source plugin --account-dir DIR]")
		return exitUsage
	}
	fs := flag.NewFlagSet("route-account note", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", "the loop's configuration")
	provider := fs.String("provider", "", "claude-code or codex (default: the first route's)")
	source := fs.String("source", "", "plugin, when the BB plugin passes the directory")
	dir := fs.String("account-dir", "", "with --source plugin: the directory BB runs the provider with; empty for its default login")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *cfgPath == "" || (*source != "" && *source != "plugin") || (*source == "" && *dir != "") {
		e.errf("usage: route-account note -c CONFIG [--provider claude-code|codex] [--source plugin --account-dir DIR]")
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("route-account note: %v", err)
		return exitFailed
	}
	a := cfg.Loop.Agent
	if *provider == "" {
		*provider = a.Provider
	}
	if a.BB == nil || observedVariable[*provider] == "" {
		e.errf("route-account note: only a BB loop's claude-code or codex routes have an account directory to observe")
		return exitUsage
	}
	from, seen := state.RouteAccountFromThread, os.Getenv(observedVariable[*provider])
	switch {
	case *source == "plugin":
		from, seen = state.RouteAccountFromPlugin, *dir
	case os.Getenv("BB_THREAD_ID") == "":
		e.errf("route-account note: this is not a BB thread, so its environment says nothing about BB's threads; nothing recorded")
		return exitFailed
	}
	if seen != "" && (!filepath.IsAbs(seen) || len(seen) > 4096) {
		e.errf("route-account note: the directory is not an absolute path; nothing recorded")
		return exitFailed
	}
	now := time.Now()
	if _, err := state.NoteRouteAccount(cfg.Loop.StateDir, *provider, seen, from, now); err != nil {
		e.errf("route-account note: not recorded: %v", err)
		return exitFailed
	}
	agent := a
	agent.Provider = *provider
	printRouteAccount(e.stdout, describeRouteAccount(cfg.Loop.StateDir, agent, now), now)
	return exitOK
}
