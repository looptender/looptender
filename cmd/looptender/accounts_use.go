package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

// accountUseReport is the read-only JSON output of `looptender accounts use --json`.
// It carries only opaque account handles and owner-chosen labels, never raw
// catalog IDs, filesystem paths, or credentials.
type accountUseReport struct {
	SchemaVersion int                     `json:"schemaVersion"`
	ReadAt        time.Time               `json:"readAt"`
	Catalog       string                  `json:"catalog"`  // available or unavailable
	Registry      string                  `json:"registry"` // available or unavailable
	Accounts      []accountuse.AccountUse `json:"accounts"`
	UnknownLoops  []accountuse.LoopUse    `json:"unknownLoops,omitempty"`
}

func accountsUseCommand(e env, accountsDir, regDir string, asJSON bool, now time.Time) int {
	rep := collectAccountUse(accountsDir, regDir, os.Environ(), now)
	if asJSON {
		if err := json.NewEncoder(e.stdout).Encode(rep); err != nil {
			return exitFailed
		}
		return exitOK
	}
	writeAccountUseText(e.stdout, rep)
	return exitOK
}

// collectAccountUse reads the existing accounts catalog, saved quota caches,
// login fingerprints, polling grants, and registered loops strictly read-only.
// It makes zero provider calls and zero writes.
func collectAccountUse(accountsDir, regDir string, envVars []string, now time.Time) accountUseReport {
	return collectAccountUseWithCurrent(accountsDir, regDir, envVars, nil, now)
}

type currentLoopAccountInput struct {
	Cfg   *config.Config
	State state.File
}

// accountShareStatus is status's read-only view of other active loops drawing
// on the same catalog account (or login-fingerprint group) as the inspected loop.
// It carries only opaque catalog handles and owner-chosen labels, never raw
// catalog IDs, filesystem paths, or credentials.
type accountShareStatus struct {
	Handle          string                    `json:"handle"`
	Label           string                    `json:"label"`
	Provider        string                    `json:"provider"`
	Basis           string                    `json:"basis"`
	SharedWithCount int                       `json:"sharedWithCount"`
	OtherLoops      []string                  `json:"otherLoops,omitempty"`
	Warning         *accountuse.SharedWarning `json:"warning,omitempty"`
}

func loopObservationForConfig(cfg *config.Config, activeTarget string, catalog accounts.File) accountuse.LoopObservation {
	active := activeAgentForLoop(cfg, activeTarget)
	ra := accounts.CheckRoute(&catalog, active)
	statedID := ""
	statedValid := false
	if ra.Assigned == "by_you" && ra.Account != "" {
		statedID = ra.Account
		statedValid = ra.Check == accounts.RouteConsistent || ra.Check == accounts.RouteNotVerified
	}
	rec, recErr := state.LoadRouteAccount(cfg.Loop.StateDir)
	return accountuse.LoopObservation{
		Loop:             cfg.Loop.Name,
		ActiveProvider:   active.Provider,
		ActiveIsBB:       active.BB != nil,
		StatedAccountID:  statedID,
		StatedRouteValid: statedValid,
		Observed:         rec,
		ObservedErr:      recErr,
	}
}

func cleanResolvedPath(p string) string {
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func sameCleanStateDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return cleanResolvedPath(a) == cleanResolvedPath(b)
}

func collectAccountUseWithCurrent(accountsDir, regDir string, envVars []string, current *currentLoopAccountInput, now time.Time) accountUseReport {
	now = now.UTC()
	rep := accountUseReport{
		SchemaVersion: 1,
		ReadAt:        now,
		Catalog:       "unavailable",
		Registry:      "unavailable",
		Accounts:      []accountuse.AccountUse{},
	}
	resolvedAccounts, aerr := accountsDirectory(accountsDir)
	if aerr != nil {
		return rep
	}
	catalog, err := accounts.Load(resolvedAccounts)
	if err != nil {
		return rep
	}
	rep.Catalog = "available"

	quotaViews := accounts.QuotaViews(resolvedAccounts, catalog, envVars, now)
	logins, _ := accounts.LoadLogins(resolvedAccounts)
	pollingGranted := loadPollingGrantedMap(resolvedAccounts)
	history := map[string][]accountuse.WindowSample{}

	var loopObs []accountuse.LoopObservation
	seenCurrent := false
	if resolvedReg, rerr := registryDirectory(regDir); rerr == nil {
		if reg, lerr := registry.Load(resolvedReg); lerr == nil {
			rep.Registry = "available"
			for _, entry := range reg.Entries {
				if current != nil && current.Cfg != nil &&
					(entry.Loop == current.Cfg.Loop.Name || sameCleanStateDir(entry.StateDir, current.Cfg.Loop.StateDir)) {
					if !seenCurrent {
						seenCurrent = true
						loopObs = append(loopObs, loopObservationForConfig(current.Cfg, current.State.ActiveTarget, catalog))
						if h, herr := health.Load(current.Cfg.Loop.StateDir); herr == nil && h != nil {
							extractAccountUsageHistory(current.Cfg, catalog, h, history)
						}
					}
					continue
				}
				cfg, ok := clientConfig(entry)
				if !ok {
					continue
				}
				ctl, cerr := control.Load(entry.StateDir)
				if arch, aerr := control.LoadArchive(entry.StateDir); aerr != nil || (arch != nil && (cerr != nil || control.Archived(arch, ctl))) {
					continue
				}
				st, _ := state.Load(entry.StateDir)
				loopObs = append(loopObs, loopObservationForConfig(cfg, st.ActiveTarget, catalog))
				if h, herr := health.Load(entry.StateDir); herr == nil && h != nil {
					extractAccountUsageHistory(cfg, catalog, h, history)
				}
			}
		}
	}
	if current != nil && current.Cfg != nil && !seenCurrent {
		loopObs = append(loopObs, loopObservationForConfig(current.Cfg, current.State.ActiveTarget, catalog))
		if h, herr := health.Load(current.Cfg.Loop.StateDir); herr == nil && h != nil {
			extractAccountUsageHistory(current.Cfg, catalog, h, history)
		}
	}

	sum := accountuse.SummarizeAll(catalog, accountuse.QuotaCache{
		Views:          quotaViews,
		History:        history,
		Logins:         logins,
		PollingGranted: pollingGranted,
	}, loopObs, now)
	rep.Accounts = sum.Accounts
	rep.UnknownLoops = sum.UnknownLoops
	return rep
}

// statusAccountShare summarizes account sharing for status using the read-only
// accountuse aggregation. It makes zero provider calls and fails open (nil) if
// the catalog or registry cannot be read or the loop's account is unknown.
func statusAccountShare(cfg *config.Config, st state.File, now time.Time) *accountShareStatus {
	return statusAccountShareFrom(cfg, st, "", "", os.Environ(), now)
}

func statusAccountShareFrom(cfg *config.Config, st state.File, accountsDir, regDir string, envVars []string, now time.Time) *accountShareStatus {
	if cfg == nil || cfg.Loop.Name == "" {
		return nil
	}
	rep := collectAccountUseWithCurrent(accountsDir, regDir, envVars, &currentLoopAccountInput{Cfg: cfg, State: st}, now)
	if rep.Catalog != "available" || rep.Registry != "available" {
		return nil
	}
	for _, acct := range rep.Accounts {
		var self *accountuse.LoopUse
		others := make([]string, 0, len(acct.Loops))
		for i := range acct.Loops {
			lu := &acct.Loops[i]
			if lu.Loop == cfg.Loop.Name {
				self = lu
				continue
			}
			others = append(others, lu.Loop)
		}
		if self == nil {
			continue
		}
		return &accountShareStatus{
			Handle:          acct.Handle,
			Label:           acct.Label,
			Provider:        acct.Provider,
			Basis:           self.Basis,
			SharedWithCount: len(others),
			OtherLoops:      others,
			Warning:         acct.Warning,
		}
	}
	return nil
}

func loadPollingGrantedMap(accountsDir string) map[string]bool {
	up, err := accounts.LoadUsagePolling(accountsDir)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, p := range up.Entries {
		out[p.ID] = true
	}
	return out
}

func activeAgentForLoop(cfg *config.Config, activeTarget string) config.Agent {
	if activeTarget != "" && activeTarget != "primary" {
		if fb := currentRoutes(cfg); fb != nil {
			for _, c := range fb.Candidates {
				if c.ID == activeTarget {
					return c.Agent
				}
			}
		}
	}
	return cfg.Loop.Agent
}

func extractAccountUsageHistory(cfg *config.Config, catalog accounts.File, h *health.Registry, out map[string][]accountuse.WindowSample) {
	if cfg == nil || h == nil {
		return
	}
	candidates := map[string]config.Agent{"primary": cfg.Loop.Agent}
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			candidates[c.ID] = c.Agent
		}
	}
	for id, agent := range candidates {
		ce := h.Candidates[id]
		if ce == nil || ce.UsageHistory == nil {
			continue
		}
		ra := accounts.CheckRoute(&catalog, agent)
		if ra.Assigned != "by_you" || ra.Account == "" ||
			(ra.Check != accounts.RouteConsistent && ra.Check != accounts.RouteNotVerified) {
			continue
		}
		for _, series := range ce.UsageHistory.Windows {
			var resetPtr *time.Time
			if !series.ResetsAt.IsZero() {
				reset := series.ResetsAt.UTC()
				resetPtr = &reset
			}
			var dur int64
			switch strings.ToLower(series.Key) {
			case "five_hour", "5h", "primary":
				dur = accountuse.FiveHourDurationMinutes
			case "seven_day", "weekly", "secondary":
				dur = accountuse.WeeklyDurationMinutes
			}
			for _, s := range series.Samples {
				out[ra.Account] = append(out[ra.Account], accountuse.WindowSample{
					Window:          series.Key,
					DurationMinutes: dur,
					UsedPercent:     s.Used * 100.0,
					At:              s.At.UTC(),
					ResetsAt:        resetPtr,
				})
			}
		}
	}
}

// buildDockAccountUse produces the accountUse summary for panel list from the
// already-loaded dockReport, catalog, quota views, and logins without extra
// provider calls or filesystem scans.
func buildDockAccountUse(r dockReport, catalog *accounts.File, quotaViews map[string]accounts.QuotaView, logins map[string]accounts.LoginEntry, pollingGranted map[string]bool, history map[string][]accountuse.WindowSample, now time.Time) []accountuse.AccountUse {
	if catalog == nil {
		return nil
	}
	var loopObs []accountuse.LoopObservation
	for _, l := range r.Loops {
		if l.Archived != nil {
			continue
		}
		var active *dockChainEntry
		for i := range l.Chain.Entries {
			if l.Chain.Entries[i].Current {
				active = &l.Chain.Entries[i]
				break
			}
		}
		if active == nil && len(l.Chain.Entries) > 0 {
			active = &l.Chain.Entries[0]
		}
		if active == nil {
			continue
		}
		lo := accountuse.LoopObservation{
			Loop:           l.Name,
			ActiveProvider: active.acct.provider,
			ActiveIsBB:     active.acct.selection == "bb_thread",
		}
		if a := active.CatalogAccount; a != nil && a.Assigned == "by_you" && a.Account != "" {
			lo.StatedAccountID = a.Account
			lo.StatedRouteValid = a.Check == accounts.RouteConsistent || a.Check == accounts.RouteNotVerified
		} else if o := active.ObservedAccount; o != nil && o.State == observedDirectoryOf && o.Card != "" && o.ObservedAt != nil {
			lo.ObservedMatchID = o.Card
			lo.ObservedMatchAt = o.ObservedAt
			lo.ObservedMatchSource = o.Source
		}
		loopObs = append(loopObs, lo)
	}
	return accountuse.Summarize(*catalog, accountuse.QuotaCache{
		Views:          quotaViews,
		History:        history,
		Logins:         logins,
		PollingGranted: pollingGranted,
	}, loopObs, now)
}

func writeAccountUseText(w io.Writer, rep accountUseReport) {
	if rep.Catalog != "available" {
		fmt.Fprintln(w, "Accounts catalog is unavailable.")
		return
	}
	if len(rep.Accounts) == 0 {
		fmt.Fprintln(w, "No accounts are saved in the catalog.")
	}
	for _, a := range rep.Accounts {
		header := fmt.Sprintf("%s (%s)", a.Label, a.Provider)
		if len(a.Entries) > 1 {
			aliases := make([]string, 0, len(a.Entries)-1)
			for _, e := range a.Entries[1:] {
				aliases = append(aliases, e.Label)
			}
			header += fmt.Sprintf(" [shared login with %s]", strings.Join(aliases, ", "))
		}
		fmt.Fprintln(w, header)
		if len(a.Loops) == 0 {
			fmt.Fprintln(w, "  loops: none")
		} else {
			parts := make([]string, 0, len(a.Loops))
			for _, l := range a.Loops {
				tag := l.Basis
				if l.Basis == accountuse.BasisObserved && l.ObservedAt != nil {
					tag += " " + dockAgo(rep.ReadAt, *l.ObservedAt)
				}
				parts = append(parts, fmt.Sprintf("%s (%s)", l.Loop, tag))
			}
			fmt.Fprintf(w, "  loops (%d): %s\n", len(a.Loops), strings.Join(parts, ", "))
		}
		if a.QuotaState != "reported" {
			extra := ""
			if a.PollingGranted != nil && !*a.PollingGranted {
				extra = "; automatic usage reads not granted"
			}
			fmt.Fprintf(w, "  quota: unavailable (%s%s)\n", a.QuotaReason, extra)
		} else {
			meta := a.Freshness
			if a.ReadAt != nil {
				meta = "read " + dockAgo(rep.ReadAt, *a.ReadAt) + ", " + a.Freshness
			}
			fmt.Fprintf(w, "  quota (%s, %s):\n", a.Source, meta)
			for _, win := range a.Windows {
				resetText := "reset unknown"
				if win.ResetsAt != nil {
					if win.Ended {
						resetText = "ended"
					} else {
						resetText = "resets " + win.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
					}
				}
				fmt.Fprintf(w, "    %s: %.0f%% left (%.0f%% used), %s — %s\n", win.Name, win.RemainingPercent, win.UsedPercent, resetText, win.Projection.Text)
			}
		}
		if a.Warning != nil {
			fmt.Fprintf(w, "  WARNING: %s\n", a.Warning.Text)
			if a.Warning.Note != "" {
				fmt.Fprintf(w, "    note: %s\n", a.Warning.Note)
			}
		}
	}
	if rep.Registry != "available" {
		fmt.Fprintln(w, "Note: loop registry was unavailable; loops drawing on each account could not be listed.")
	}
	if len(rep.UnknownLoops) > 0 {
		parts := make([]string, 0, len(rep.UnknownLoops))
		for _, u := range rep.UnknownLoops {
			parts = append(parts, fmt.Sprintf("%s (%s)", u.Loop, u.Reason))
		}
		fmt.Fprintf(w, "Loops with unknown account (never placed by guess): %s\n", strings.Join(parts, ", "))
	}
}
