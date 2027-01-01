package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

const limitsSetUsage = `usage: looptender limits set (--loop NAME ... | --default) --step STEP ... [--yes | --dry-run] [--json]
       looptender limits set --loop NAME ... --use-default [--yes | --dry-run] [--json]
       looptender limits set --loop NAME ... --go-back automatic|person [--yes | --dry-run] [--json]

Set the whole list of fallbacks, in order, for one or more coordinators. The
list you give replaces the one they have: leave a step out to remove it, change
the order to reorder. It shows the change and asks before it saves.

  --loop NAME      a coordinator, by its loop name; repeat for several
  --default        also make this the default list
  --use-default    give the coordinator the default list again
  --step STEP      PROVIDER:MODEL[:EFFORT][,OPTION...]; repeat, in order
  --lanes WHAT     same (the default), keep, or MODEL[:EFFORT], for every step
  --go-back WHO    after the reset: automatic (by itself) or person (only when a
                   person moves it back); alone it changes nothing else
  --yes            save without asking
  --dry-run        show the change and save nothing
  --json           print the review or the results as JSON; needs --yes or --dry-run
  --directory DIR  another private loop registry

PROVIDER is claude-code or codex. Options of a step:
  permission=accept-edits|auto|full   what it may do; what it has now if left out
  network=on|off                      network access of a headless Codex step
  folders=coordinator|none            extra folders of a headless step
  lanes=same|keep|MODEL[/EFFORT]      this step's lanes
  lanes=new-provider|stay             Looptender lanes on this headless step only
  account=HANDLE                      a saved account
  kind=same_conversation|new_conversation|headless
  switch-at=SHARE                     move before the limit, such as 0.8
  off                                 keep the step, switched off

Example:
  looptender limits set --loop example-atlas --step claude-code:claude-sonnet-5-6:medium --step codex:gpt-5.3-codex:medium
`

type limitsFlagList []string

func (l *limitsFlagList) String() string     { return strings.Join(*l, ", ") }
func (l *limitsFlagList) Set(v string) error { *l = append(*l, v); return nil }

func parseLimitsLanes(value, separator string) *limitsSetupLanes {
	switch value {
	case "", "same":
		return nil
	case "keep":
		return &limitsSetupLanes{Keep: true}
	}
	model, effort, _ := strings.Cut(value, separator)
	return &limitsSetupLanes{Model: model, Effort: effort}
}

func parseLimitsStep(value string, lanes *limitsSetupLanes) (limitsSetupStep, error) {
	parts := strings.Split(value, ",")
	names := strings.SplitN(parts[0], ":", 3)
	if len(names) < 2 || names[0] == "" || names[1] == "" {
		return limitsSetupStep{}, fmt.Errorf("--step %q: write PROVIDER:MODEL or PROVIDER:MODEL:EFFORT", bbLabel(value, 80))
	}
	step := limitsSetupStep{Provider: names[0], Model: names[1], Lanes: lanes}
	if len(names) == 3 {
		step.Effort = names[2]
	}
	for _, option := range parts[1:] {
		name, v, _ := strings.Cut(option, "=")
		switch name {
		case "off":
			step.Off = true
		case "switch-at":
			at, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return limitsSetupStep{}, errors.New("--step: switch-at takes a share between 0 and 1, such as 0.8")
			}
			step.SwitchAt = &at
		case "permission":
			step.Permission = v
		case "network":
			if v != "on" && v != "off" {
				return limitsSetupStep{}, errors.New("--step: network takes on or off")
			}
			on := v == "on"
			step.Network = &on
		case "folders":
			step.Folders = v
		case "account":
			step.Account = v
		case "kind":
			step.Kind = v
		case "lanes":
			if v == "new-provider" || v == "stay" {
				step.NativeLanes = v
				step.Lanes = nil
			} else {
				step.NativeLanes = ""
				step.Lanes = parseLimitsLanes(v, "/")
			}
		default:
			return limitsSetupStep{}, fmt.Errorf("--step: %q is not an option of a step; looptender limits set --help lists them", bbLabel(name, 40))
		}
	}
	return step, nil
}

func limitsSetCommand(e env, args []string, input io.Reader) int {
	fs := flag.NewFlagSet("limits set", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var loops, steps limitsFlagList
	fs.Var(&loops, "loop", "")
	fs.Var(&steps, "step", "")
	asDefault, useDefault, lanes := fs.Bool("default", false, ""), fs.Bool("use-default", false, ""), fs.String("lanes", "same", "")
	goBack := fs.String("go-back", "", "")
	yes, dry, asJSON, dir := fs.Bool("yes", false, ""), fs.Bool("dry-run", false, ""), fs.Bool("json", false, ""), fs.String("directory", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(e.stdout, limitsSetUsage)
			return exitOK
		}
		fmt.Fprint(e.stderr, limitsSetUsage)
		return exitUsage
	}
	if len(loops) == 0 && !*asDefault || len(steps) > 0 && *useDefault || len(steps) == 0 && !*useDefault && (*goBack == "" || *asDefault) || *yes && *dry || *asJSON && !*yes && !*dry {
		fmt.Fprint(e.stderr, limitsSetUsage)
		return exitUsage
	}
	refused := func(text string) int {
		e.errf("limits set: nothing was changed. %s", text)
		return exitUsage
	}
	registryDir, err := registryDirectory(*dir)
	if err != nil {
		return refused("The list of coordinators cannot be read. Check it with looptender registry list, then try again.")
	}
	f, err := registry.Load(registryDir)
	if err != nil {
		return refused("The list of coordinators cannot be read. Check it with looptender registry list, then try again.")
	}
	req := limitsSetupRequest{Default: *asDefault, UseDefault: *useDefault, GoBack: *goBack}
	for _, name := range loops {
		at := slices.IndexFunc(f.Entries, func(x registry.Entry) bool { return x.Loop == name })
		if at < 0 {
			return refused(fmt.Sprintf("No loop here is named %q (looptender registry list).", bbLabel(name, 64)))
		}
		req.Loops = append(req.Loops, dockKey(f.Entries[at].ID))
	}
	if *lanes == "new-provider" {
		return refused("Choose lanes=new-provider on each headless step you want to allow.")
	}
	all := parseLimitsLanes(*lanes, ":")
	for _, value := range steps {
		step, err := parseLimitsStep(value, all)
		if err != nil {
			return refused(err.Error() + ".")
		}
		req.Steps = append(req.Steps, step)
	}
	setup := newLimitsSetup(*dir, usageWatchAccountsDir, os.Getenv("BB_THREAD_ID"), req, limitsClock().UTC())
	setup.within = firstNonEmptyText(os.Getenv(control.SupervisedLoopVar), os.Getenv("KEEPGOING_SUPERVISED_LOOP"))
	review, err := setup.review("cli")
	if err != nil {
		return refused(err.Error())
	}
	preview := review.preview()
	if *asJSON && (*dry || !preview.Can) {
		return limitsPrintJSON(e, limitsPrepared{SchemaVersion: 1, Preview: preview}, exitOK)
	}
	if !*asJSON {
		printLimitsPreview(e.stdout, preview, *asDefault)
	}
	switch {
	case *dry:
		fmt.Fprintln(e.stdout, "\nNothing was saved.")
		return exitOK
	case !preview.Can:
		if !*asJSON {
			fmt.Fprintln(e.stdout, "\nThere is nothing to save.")
		}
		if slices.ContainsFunc(preview.Loops, func(c *limitsLoopChange) bool { return c.Change == limitsRefused }) {
			return exitUsage
		}
		return exitOK
	case !*yes:
		w := &fallbackAddWizard{e: e, r: bufio.NewReader(input)}
		ok, err := w.askYesNo("Save this? (yes/no)", "no")
		if err != nil || !ok {
			fmt.Fprintln(e.stdout, "\nNothing was saved.")
			return exitOK
		}
	}
	held, err := lock.AcquireNamed(registryDir, registry.LockName)
	if err != nil {
		return refused("The list of coordinators is changing. Try again in a moment.")
	}
	results, ok := review.save("cli")
	_ = held.Release()
	if !ok {
		return refused("Something changed since it was shown. Run the command again.")
	}
	code := exitOK
	if slices.ContainsFunc(results, func(r limitsResult) bool { return r.Outcome == limitsRefused || r.Outcome == limitsUnknown }) {
		code = exitFailed
	}
	if *asJSON {
		return limitsPrintJSON(e, limitsConfirmed{SchemaVersion: 1, Results: results, Summary: limitsResultSummary(results)}, code)
	}
	fmt.Fprintln(e.stdout)
	for _, r := range results {
		fmt.Fprintf(e.stdout, "%s: %s\n", r.Title, r.Text)
	}
	if req.onlyGoBack() {
		return code
	}
	fmt.Fprintln(e.stdout, "Check the steps now, with one small real request each: looptender routes check --loop NAME --exact")
	return code
}

func limitsPrintJSON(e env, v any, code int) int {
	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	if enc.Encode(v) != nil {
		return exitFailed
	}
	return code
}

func printLimitsPreview(w io.Writer, p limitsPreview, asDefault bool) {
	if p.Lead != "" {
		fmt.Fprintf(w, "When a limit hits: %s\n", p.Lead)
	}
	for i, step := range p.Steps {
		fmt.Fprintf(w, "  Step %d: %s", i+1, limitsWords(step.ModelName, step.Effort, "on", step.ProviderName))
		if step.AccountLabel != "" {
			fmt.Fprintf(w, ", %s", step.AccountLabel)
		}
		if step.Off {
			fmt.Fprint(w, " (off)")
		}
		fmt.Fprintln(w)
	}
	others := false
	for _, c := range p.Loops {
		if c.Other && !others {
			others = true
			fmt.Fprintln(w, "\nLoops that are not coordinators")
		}
		fmt.Fprintf(w, "\n%s", c.Title)
		switch c.Change {
		case limitsRefused:
			fmt.Fprint(w, ": cannot be changed")
		case limitsSame:
			fmt.Fprint(w, ": already like this")
		default:
			fmt.Fprintf(w, "\n  Before: %s\n  After:  %s", c.Before, c.After)
		}
		if c.GoBack != nil {
			fmt.Fprintf(w, "\n  After the reset: %s", c.GoBack.Text)
			if was := limitsBackSaid[c.GoBack.Before]; was != "" && c.GoBack.Before != c.GoBack.After {
				fmt.Fprintf(w, " Before: %s.", was)
			}
		}
		for _, change := range c.Changes {
			if c.GoBack != nil && change == c.GoBack.Text {
				continue
			}
			fmt.Fprintf(w, "\n  %s", change)
		}
		if c.Text != "" {
			fmt.Fprintf(w, "\n  %s", c.Text)
		}
		fmt.Fprintln(w)
	}
	if asDefault {
		fmt.Fprintf(w, "\nDefault list\n  Before: %s\n  After:  %s\n", p.Default.Before, p.Default.After)
		for _, change := range p.Default.Changes {
			fmt.Fprintf(w, "  %s\n", change)
		}
		fmt.Fprintf(w, "  %s\n", p.Default.Text)
		for _, c := range p.Default.Loops {
			fmt.Fprintf(w, "  %s: %s\n", c.Title, strings.Join(append([]string{c.Text}, c.Changes...), " "))
		}
	}
	if len(p.Notes) > 0 {
		fmt.Fprintln(w)
	}
	for _, note := range p.Notes {
		fmt.Fprintln(w, note)
	}
	if len(p.Allows) > 0 {
		fmt.Fprintln(w, "\nSaving this allows:")
	}
	for _, a := range p.Allows {
		fmt.Fprintf(w, "  %s %s\n", a.Title, a.Text)
	}
}
