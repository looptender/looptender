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
	"github.com/looptender/looptender/internal/spendlog"
)

const meteredUsage = "usage: looptender metered show [-c looptender.yaml] [--json]\n" +
	"       looptender metered approve [-c looptender.yaml] [--dry-run]\n" +
	"       looptender metered withdraw [-c looptender.yaml]\n" +
	"       looptender metered clear --turn ID [-c looptender.yaml]"

const meteredPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can approve metered routes or clear unknown spend; withdrawing an approval is allowed for any caller"

type meteredOut struct {
	SchemaVersion   int                `json:"schemaVersion"`
	Day             string             `json:"utcDay"`
	DailyCeilingUSD float64            `json:"dailyCeilingUsd"`
	SpentUSD        float64            `json:"estimatedSpentUsd"`
	Routes          []meteredRouteView `json:"routes"`
}

type meteredRouteView struct {
	ID              string              `json:"id"`
	DailyCeilingUSD float64             `json:"dailyCeilingUsd"`
	SpentUSD        float64             `json:"estimatedSpentUsd"`
	Hold            string              `json:"hold,omitempty"`
	Unknown         []meteredUnknownRow `json:"unknownTurns,omitempty"`
}

type meteredUnknownRow struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

func meteredCommand(e env, args []string) int {
	return meteredRun(e, args, os.LookupEnv, time.Now())
}

func meteredRun(e env, args []string, lookup func(string) (string, bool), now time.Time) int {
	if len(args) == 0 {
		e.errf("%s", meteredUsage)
		return exitUsage
	}
	sub := args[0]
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
		return meteredShow(e, cfg, approvalsPath, *asJSON, now)
	case "approve":
		return meteredApprove(e, cfg, approvalsPath, *dryRun, now)
	case "clear":
		return meteredClear(e, cfg, *turn, now)
	}
	if err := config.SaveMeteredApproval(approvalsPath, cfg.Loop.StateDir, nil); err != nil {
		e.errf("metered withdraw: the approval could not be withdrawn: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "No metered route is approved for loop %s. Its next check uses none.\n", cfg.Loop.Name)
	return exitOK
}

func approvedMetered(cfg *config.Config, path string) (decide.MeteredPolicy, map[string]string) {
	agents := map[string]config.Agent{}
	for _, r := range cfg.MeteredRoutes() {
		if c, ok := cfg.FallbackSet.Find(r.ID); ok {
			agents[r.ID] = c.Agent
		} else {
			agents[r.ID] = cfg.Loop.Agent
		}
	}
	approvals, err := config.LoadMeteredApprovals(path)
	return cfg.Loop.ApprovedMeteredPolicy(approvals, err, agents)
}

func meteredShow(e env, cfg *config.Config, path string, asJSON bool, now time.Time) int {
	policy, refused := approvedMetered(cfg, path)
	f, readErr := spendlog.Load(cfg.Loop.StateDir)
	day := decide.SumSpend(f.Records(""), now)
	out := meteredOut{SchemaVersion: 1, Day: day.Day, DailyCeilingUSD: policy.LoopDailyCeilingUSD, SpentUSD: day.Loop, Routes: []meteredRouteView{}}
	for _, r := range cfg.MeteredRoutes() {
		v := meteredRouteView{ID: r.ID, DailyCeilingUSD: r.DailyCeilingUSD, SpentUSD: day.Routes[r.ID], Hold: refused[r.ID]}
		if v.Hold == "" {
			v.DailyCeilingUSD = policy.Routes[r.ID]
			v.Hold = decide.GateMeteredTurn(policy, r.ID, day).Reason
		}
		if readErr != nil {
			v.Hold = decide.SpendUnknown + ": " + readErr.Error()
		}
		for _, u := range f.Unknown(r.ID, day.Day) {
			v.Unknown = append(v.Unknown, meteredUnknownRow{ID: u.ID, At: u.At})
		}
		out.Routes = append(out.Routes, v)
	}
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	if len(out.Routes) == 0 {
		fmt.Fprintf(e.stdout, "Loop %s allows no metered route.\n", cfg.Loop.Name)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Loop %s, UTC day %s: an estimated $%.2f of $%.2f spent on metered routes.\n", cfg.Loop.Name, out.Day, out.SpentUSD, out.DailyCeilingUSD)
	for _, r := range out.Routes {
		fmt.Fprintf(e.stdout, "  %s: an estimated $%.2f of $%.2f\n", r.ID, r.SpentUSD, r.DailyCeilingUSD)
		if r.Hold != "" {
			fmt.Fprintf(e.stdout, "    no turn starts: %s\n", r.Hold)
		}
		for _, u := range r.Unknown {
			fmt.Fprintf(e.stdout, "    unknown spend, or still running: %s at %s\n", u.ID, u.At.UTC().Format(time.RFC3339))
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
	if err := config.SaveMeteredApproval(path, cfg.Loop.StateDir, &a); err != nil {
		e.errf("metered approve: the approval could not be saved: %v", err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, "Approved. Raising an amount, adding a route or changing its account directory needs a new approval.")
	return exitOK
}

func meteredClear(e env, cfg *config.Config, id string, now time.Time) int {
	var cleared spendlog.Turn
	_, err := spendlog.Update(cfg.Loop.StateDir, func(f *spendlog.File) (err error) {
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
	fmt.Fprintf(e.stdout, "Cleared %s on route %s only. It counts as $0.00 against today's ceilings, so check what it cost with the provider. If the loop is held, resume it.\n", cleared.ID, cleared.Route)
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
