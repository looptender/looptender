package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/spendlog"
)

const meteredUsage = "usage: looptender metered show [-c looptender.yaml] [--json]\n" +
	"       looptender metered approve [-c looptender.yaml] [--dry-run]\n" +
	"       looptender metered withdraw [-c looptender.yaml]\n" +
	"       looptender metered clear --turn ID [-c looptender.yaml]\n" +
	"       looptender metered check-version [--list | --remove VERSION]"

const meteredPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can approve metered routes or clear unknown spend; withdrawing an approval is allowed for any caller"

func meteredCommand(e env, args []string) int {
	return meteredRun(e, args, os.LookupEnv, time.Now())
}

func meteredRun(e env, args []string, lookup func(string) (string, bool), now time.Time) int {
	if len(args) == 0 {
		e.errf("%s", meteredUsage)
		return exitUsage
	}
	sub := args[0]
	if sub == "check-version" {
		return meteredCheckVersion(e, args[1:], lookup, installedClaudeCheck)
	}
	fs := flag.NewFlagSet("metered "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	var asJSON, dryRun *bool
	var turn *string
	switch sub {
	case "show":
		asJSON = fs.Bool("json", false, "machine-readable result")
	case "approve":
		dryRun = fs.Bool("dry-run", false, "preview only; write nothing")
	case "clear":
		turn = fs.String("turn", "", "the ID of the one turn with unknown spend, from metered show")
	case "withdraw":
	default:
		e.errf("metered: unknown subcommand\n%s", meteredUsage)
		return exitUsage
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || (turn != nil && *turn == "") {
		e.errf("%s", meteredUsage)
		return exitUsage
	}
	if !configDefault(e, "metered", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("metered %s: the configuration could not be used: %v", sub, err)
		return exitUsage
	}
	approvalsPath, err := config.MeteredApprovalsPath()
	if err != nil {
		e.errf("metered %s: the user configuration directory is unavailable; nothing changed", sub)
		return exitFailed
	}
	if sub == "approve" || sub == "clear" {
		if _, person := timingCaller(lookup); !person || ceilingChainAgent() {
			e.errf("metered %s: refused, nothing changed: %s", sub, meteredPersonOnly)
			return exitUsage
		}
	}
	switch sub {
	case "show":
		return meteredShow(e, cfg, *asJSON, now)
	case "approve":
		return meteredApprove(e, cfg, approvalsPath, *dryRun, now)
	case "clear":
		return meteredClear(e, cfg, *turn, now)
	}
	if err := config.WithdrawMetered(approvalsPath, cfg.Loop.StateDir); err != nil {
		e.errf("metered withdraw: the approval could not be withdrawn: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "No metered route is approved for loop %s. Its next check uses none.\n", cfg.Loop.Name)
	return exitOK
}

func meteredShow(e env, cfg *config.Config, asJSON bool, now time.Time) int {
	out := meteredStatusOf(cfg, now)
	if out == nil {
		out = &meteredStatus{Day: decide.UTCDay(now), Routes: []meteredRouteView{}}
	}
	if asJSON {
		b, _ := json.MarshalIndent(struct {
			SchemaVersion int `json:"schemaVersion"`
			*meteredStatus
		}{1, out}, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	if len(out.Routes) == 0 {
		fmt.Fprintf(e.stdout, "Loop %s allows no metered route.\n", cfg.Loop.Name)
	}
	if len(out.Routes)+len(out.Turns) > 0 || out.SpendUnreadable {
		fmt.Fprintf(e.stdout, "Loop %s, UTC day %s: %s.\n", cfg.Loop.Name, out.Day, out.text(" spent on metered routes"))
	}
	printMeteredRoutes(e.stdout, out)
	if len(out.Routes)+len(out.Turns) > 0 {
		for _, p := range claudeVersionProblems() {
			fmt.Fprintf(e.stdout, "%s %s\n", p.text, p.fix)
		}
	}
	return exitOK
}

func meteredApprove(e env, cfg *config.Config, path string, dryRun bool, now time.Time) int {
	routes := cfg.MeteredRoutes()
	if len(routes) == 0 {
		e.errf("metered approve: this loop has no metered route that loop.metered.allow lists; nothing changed")
		return exitUsage
	}
	a := config.MeteredApproval{Loop: cfg.Loop.Name, DailyCeilingUSD: cfg.Loop.Metered.DailyCeilingUSD, Routes: map[string]config.MeteredRouteApproval{}, By: "person", At: now.UTC()}
	approvals, err := config.LoadMeteredApprovals(path)
	if err != nil {
		e.errf("metered approve: %v; nothing changed", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Loop %s may spend up to an estimated $%.2f per UTC day across its metered routes:\n", cfg.Loop.Name, a.DailyCeilingUSD)
	for _, r := range routes {
		a.Routes[r.ID] = config.MeteredRouteApproval{DailyCeilingUSD: r.DailyCeilingUSD, AccountDir: r.AccountDir}
		fmt.Fprintf(e.stdout, "  %s: up to $%.2f, with the account in %s\n", r.ID, r.DailyCeilingUSD, r.AccountDir)
	}
	fmt.Fprintln(e.stdout, "The amounts are the agent program's own estimate, and a turn can end slightly above its cap. Set a spend cap with the provider too: Looptender cannot stop a bill.")
	if dryRun {
		fmt.Fprintln(e.stdout, "Dry run: nothing written.")
		return exitOK
	}
	if err := config.ApproveMetered(path, cfg.Loop.StateDir, a, approvals.Withdrawals[cfg.Loop.StateDir]); err != nil {
		e.errf("metered approve: the approval could not be saved: %v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "Approved. Raising an amount, adding a route or changing its account directory needs a new approval; changing a route's model, or the endpoint in its account directory, does not.")
	return exitOK
}

func meteredClear(e env, cfg *config.Config, id string, now time.Time) int {
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if errors.Is(err, lock.ErrHeld) {
		e.errf("metered clear: a check is running, so nothing changed; try again in a moment")
		return exitSkipped
	}
	if err != nil {
		e.errf("metered clear: %v; nothing changed", err)
		return exitFailed
	}
	defer l.Release()
	f, err := spendlog.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("metered clear: %v; nothing changed", err)
		return exitFailed
	}
	turn, _ := f.Find(id)
	if turn.Open {
		r, err := meteredReader(cfg, turn.Route)
		running := false
		if err == nil {
			running, err = r.TurnRunning()
		}
		if err != nil {
			e.errf("metered clear: refused, nothing changed: whether a turn on route %s still runs could not be read: %v", turn.Route, err)
			return exitFailed
		}
		last := ""
		if running {
			last, _ = r.LastTurn()
		}
		if running && f.RunningTurn(turn.Route, last) == id {
			e.errf("metered clear: refused, nothing changed: that turn on route %s is still running, so what it costs is not known yet; try again when it has ended", turn.Route)
			return exitUsage
		}
		if s, ok := r.LatestTurnSpend(); ok {
			if f, err = spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) error { return f.Settle(turn.Route, s, now) }); err != nil {
				e.errf("metered clear: %v; nothing changed", err)
				return exitFailed
			}
			if turn, _ = f.Find(id); turn.CostUSD != nil && !turn.At.After(now) {
				fmt.Fprintf(e.stdout, "Turn %s on route %s has ended with an estimated cost of $%.2f%s, which now counts. There was nothing to clear.\n", id, turn.Route, *turn.CostUSD, turn.Marks().TurnText())
				return exitOK
			}
		}
	}
	var cleared spendlog.Turn
	_, err = spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) (err error) {
		cleared, err = f.Clear(id, now)
		return err
	})
	if errors.Is(err, spendlog.ErrNoUnknownTurn) {
		e.errf("metered clear: %v; looptender metered show lists them", err)
		return exitUsage
	}
	if err != nil {
		e.errf("metered clear: %v; nothing changed", err)
		return exitFailed
	}
	counts := "It counts as $0.00 against the ceilings, so check what it cost with the provider."
	if cleared.ClearedAt.IsZero() {
		counts = fmt.Sprintf("It was dated %s, ahead of this device's clock; its estimated $%.2f%s now counts on UTC day %s.", turn.At.UTC().Format(time.RFC3339), *cleared.CostUSD, cleared.Marks().TurnText(), decide.UTCDay(cleared.At))
	}
	fmt.Fprintf(e.stdout, "Cleared %s on route %s only. %s If the loop is held, resume it.\n", cleared.ID, cleared.Route, counts)
	return exitOK
}

func validateMetered(e env, cfg *config.Config) {
	if cfg.Loop.Metered == nil {
		return
	}
	known := map[string]bool{}
	for _, r := range cfg.MeteredRoutes() {
		known[r.ID] = true
		fmt.Fprintf(e.stdout, "metered (%s): allowed, up to an estimated $%.2f per UTC day\n", r.ID, r.DailyCeilingUSD)
	}
	fmt.Fprintf(e.stdout, "metered (loop): up to an estimated $%.2f per UTC day across its metered routes\n", cfg.Loop.Metered.DailyCeilingUSD)
	for _, a := range cfg.Loop.Metered.Allow {
		if !known[a.Route] {
			e.errf("warning: loop.metered.allow names %s, which is not a metered route in this loop's order", a.Route)
		}
	}
	path, err := config.MeteredApprovalsPath()
	if err != nil {
		return
	}
	_, refused := approvedMetered(cfg, path)
	for _, r := range cfg.MeteredRoutes() {
		if why := refused[r.ID]; why != "" {
			e.errf("warning: %s", strings.TrimSpace(why))
		}
	}
}
