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
)

const ceilingUsage = "usage: looptender effort-ceiling show [--json]\n" +
	"       looptender effort-ceiling set LEVEL [--dry-run] [--json]\n" +
	"       looptender effort-ceiling clear [--dry-run] [--json]\n" +
	"LEVEL is one of " + "minimal, low, medium, high, xhigh, max"

const ceilingPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can raise or clear the effort ceiling; lowering it is allowed for any caller"

const ceilingRule = "owner effort ceiling (" + config.EffortCeilingFileName + ")"

type ceilingOut struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Effort        string              `json:"effort"`
	By            string              `json:"by,omitempty"`
	At            time.Time           `json:"at,omitzero"`
	Outcome       string              `json:"outcome,omitempty"`
	Changes       []ceilingChangeView `json:"changes,omitempty"`
}

type ceilingChangeView struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Caller string    `json:"caller"`
	Via    string    `json:"via"`
	At     time.Time `json:"at"`
}

var ceilingChainAgent = func() bool { return peerChainAgent(systemPeerProcess{}, os.Getpid(), os.Getuid()) }

func ceilingCommand(e env, args []string) int {
	return ceilingRun(e, args, os.LookupEnv, time.Now())
}

func ceilingRun(e env, args []string, lookup func(string) (string, bool), now time.Time) int {
	if len(args) == 0 {
		e.errf("%s", ceilingUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	var level string
	switch sub {
	case "show", "clear":
	case "set":
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			e.errf("effort-ceiling set: name a level\n%s", ceilingUsage)
			return exitUsage
		}
		level, rest = rest[0], rest[1:]
		if config.EffortRank(level) < 0 {
			e.errf("effort-ceiling set: %q is not an effort level\n%s", level, ceilingUsage)
			return exitUsage
		}
	default:
		e.errf("effort-ceiling: unknown subcommand; use show, set or clear\n%s", ceilingUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("effort-ceiling "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "machine-readable result")
	dryRun := fs.Bool("dry-run", false, "preview only; write nothing")
	if err := fs.Parse(rest); err != nil || fs.NArg() != 0 || (sub == "show" && *dryRun) {
		e.errf("%s", ceilingUsage)
		return exitUsage
	}
	path, err := config.EffortCeilingPath()
	if err != nil {
		e.errf("effort-ceiling: the user configuration directory is unavailable; nothing changed")
		return exitFailed
	}
	cur, curErr := config.LoadEffortCeiling(path)
	out := ceilingOut{SchemaVersion: 1, Effort: ceilingState(cur, curErr), By: cur.By, At: cur.At}
	if sub == "show" {
		for i := len(cur.History) - 1; i >= 0 && len(out.Changes) < timingChangeLimit; i-- {
			h := cur.History[i]
			out.Changes = append(out.Changes, ceilingChangeView{From: ceilingLevelWord(h.From), To: ceilingLevelWord(h.To), Caller: h.Caller, Via: h.Via, At: h.At})
		}
		text := "Effort ceiling: " + out.Effort + "."
		switch out.Effort {
		case "none":
			text = "No effort ceiling is set on this device; loops are not compared with one."
		case "unreadable":
			text = "The effort ceiling file cannot be read; validate refuses every loop until a person replaces it with looptender effort-ceiling set LEVEL or clear."
		default:
			text += " validate refuses a loop configured above it."
		}
		return ceilingPrint(e, out, *asJSON, text)
	}
	from := cur.Effort
	if curErr != nil {
		from = "unreadable"
	}
	dir := config.CeilingDirection(from, level)
	if dir == config.CeilingSame {
		out.Outcome = "unchanged"
		return ceilingPrint(e, out, *asJSON, "The effort ceiling is already "+ceilingLevelWord(level)+"; nothing changed.")
	}
	who, person := timingCaller(lookup)
	if person && ceilingChainAgent() {
		who, person = config.TimingChanger{By: "unverified session", Caller: "unverified_session", Via: "command"}, false
	}
	if dir == config.CeilingRaise && !person {
		e.errf("effort-ceiling %s: refused, nothing changed: %s", sub, ceilingPersonOnly)
		return exitUsage
	}
	text := fmt.Sprintf("Change the effort ceiling for every loop on this device from %s to %s, as %s.", ceilingLevelWord(from), ceilingLevelWord(level), who.By)
	if level != "" {
		text += " From now on validate refuses a loop with a route, or the lanes a route starts, above " + level + ". Running loops are not moved; doctor reports any above it."
	} else {
		text += " Loops are no longer compared with a ceiling."
	}
	if *dryRun {
		out.Outcome = "preview"
		return ceilingPrint(e, out, *asJSON, text+"\nDry run: nothing written.")
	}
	saved, err := config.SetEffortCeiling(path, level, who, now)
	if err != nil {
		e.errf("effort-ceiling %s: the ceiling could not be saved; nothing changed", sub)
		return exitFailed
	}
	out = ceilingOut{SchemaVersion: 1, Effort: ceilingState(saved, nil), By: saved.By, At: saved.At, Outcome: "changed"}
	return ceilingPrint(e, out, *asJSON, text+"\nDone.")
}

func ceilingState(c config.EffortCeiling, err error) string {
	switch {
	case err != nil:
		return "unreadable"
	case c.Effort == "":
		return "none"
	}
	return c.Effort
}

func ceilingLevelWord(level string) string {
	if level == "" {
		return "none"
	}
	return level
}

func ceilingPrint(e env, out ceilingOut, asJSON bool, text string) int {
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
		return exitOK
	}
	fmt.Fprintln(e.stdout, text)
	return exitOK
}

func loadCeiling() (string, error) {
	path, err := config.EffortCeilingPath()
	if err != nil || path == "" {
		return "", nil
	}
	c, err := config.LoadEffortCeiling(path)
	return c.Effort, err
}

func ceilingRouteName(r config.CeilingRoute) string {
	name := r.ID
	if r.Role == config.PolicyRoleLanes {
		name = "the lanes route " + r.ID + " starts"
	} else {
		name = "route " + name
	}
	if r.Disabled {
		name += " (switched off)"
	}
	return name
}

func ceilingUnreadProblem(subject string, readErr error) string {
	if errors.Is(readErr, config.ErrEffortCeilingUnreadable) {
		return ceilingRule + ": the file cannot be read, so " + subject + " cannot be shown to be within it; a person replaces it with looptender effort-ceiling set LEVEL or clear"
	}
	return ceilingRule + ": " + readErr.Error()
}

func ceilingEffortProblem(route, effort, ceiling string) string {
	switch config.EffortCeilingVerdict(effort, ceiling) {
	case config.CeilingAbove:
		return fmt.Sprintf("%s: %s runs effort %s, above the ceiling %s; lower its effort, or a person raises the ceiling", ceilingRule, route, effort, ceiling)
	case config.CeilingOffScale:
		return fmt.Sprintf("%s: %s runs effort %q, which is not on the scale %s, so it cannot be shown to be at or below the ceiling %s", ceilingRule, route, effort, strings.Join(config.EffortScale, " < "), ceiling)
	}
	return ""
}

func ceilingProblems(cfg *config.Config, ceiling string, readErr error) []string {
	if readErr != nil {
		return []string{ceilingUnreadProblem("this loop", readErr)}
	}
	var out []string
	for _, r := range cfg.EffortCeilingRoutes(ceiling) {
		if problem := ceilingEffortProblem(ceilingRouteName(r), r.Effort, ceiling); problem != "" {
			out = append(out, problem)
		}
	}
	return out
}

func validateEffortCeiling(e env, cfg *config.Config) bool {
	ceiling, err := loadCeiling()
	problems := ceilingProblems(cfg, ceiling, err)
	for _, p := range problems {
		e.errf("error: %s", p)
	}
	return len(problems) == 0
}

func doctorEffortCeiling(r *doctorReport, cfg *config.Config) {
	ceiling, err := loadCeiling()
	if err == nil && ceiling == "" {
		return
	}
	problems := ceilingProblems(cfg, ceiling, err)
	if len(problems) == 0 {
		r.add("effort_ceiling", "ok", fmt.Sprintf("Every configured route is at or below the owner's effort ceiling, %s, or does not state an effort.", ceiling), "")
		return
	}
	for i, p := range problems {
		r.add(fmt.Sprintf("effort_ceiling.%d", i+1), "warning", p+". The loop is not moved because of the ceiling; validate refuses it.",
			"Lower the route's effort in the loop's configuration, or have a person raise the ceiling with looptender effort-ceiling set LEVEL.")
	}
}
