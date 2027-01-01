package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

var newSuccessorMaker = func(cli, coordinator, stateDir string) supervise.ChildSuccessorMaker {
	return bb.NewSuccessorInspector(cli, coordinator, stateDir)
}

const replaceChildrenBudget = 5 * time.Minute

func transferReplaceChildren(e env, args []string) int {
	fs := flag.NewFlagSet("transfer replace-children", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("c", "", configFlagHelp("configuration path"))
	model := fs.String("model", "", "model of each successor thread (required unless --dry-run)")
	reasoning := fs.String("reasoning", "", "reasoning level of each successor thread")
	permission := fs.String("permission-mode", "", "accept-edits (default), auto or full")
	all := fs.Bool("all-old-provider", false, "replace every live child on another provider, not only those blocked on a usage limit")
	dryRun := fs.Bool("dry-run", false, "preview: count what would be created and create nothing")
	discard := fs.Bool("discard-pending-successor", false, "forget a successor creation that could not be confirmed (find and stop that thread in BB first); creates nothing")
	asJSON := fs.Bool("json", false, "machine-readable result")
	showIDs := fs.Bool("show-ids", false, "name the eligible lanes and each lane on another provider that is not counted")
	lanes := fs.String("lanes", "", "comma-separated child thread IDs to consider (default: all live child threads)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("transfer replace-children: invalid arguments")
		return exitUsage
	}
	lanesSet := false
	fs.Visit(func(fl *flag.Flag) { lanesSet = lanesSet || fl.Name == "lanes" })
	if *discard {
		if fs.NArg() != 0 || *dryRun || *model != "" || *all || *showIDs || lanesSet {
			e.errf("transfer replace-children: --discard-pending-successor takes only -c and --json")
			return exitUsage
		}
		return discardPendingSuccessor(e, fs, path, *asJSON)
	}
	var onlyLanes []string
	if lanesSet {
		parsed, err := parseLaneSelection(*lanes)
		if err != nil {
			e.errf("transfer replace-children: %v", err)
			return exitUsage
		}
		onlyLanes = parsed
	}
	if fs.NArg() != 0 || (!*dryRun && *model == "") || (*permission != "" && *permission != "accept-edits" && *permission != "auto" && *permission != "full") ||
		(*model != "" && !transferLabel.MatchString(*model)) || (*reasoning != "" && !transferLabel.MatchString(*reasoning)) {
		e.errf("transfer replace-children: --model is required (unless --dry-run); --permission-mode is accept-edits, auto or full")
		return exitUsage
	}
	fail := func(err error) int {
		e.errf("transfer replace-children: %v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	if !configDefault(e, "transfer replace-children", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("transfer replace-children: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if refuseChangedConfig(e, cfg, "transfer replace-children") {
		return exitFailed
	}
	if cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.HasRouteList() {
		return fail(errors.New("supported only for a single BB primary without fallbacks; a fallback uses bb.replace_blocked_children"))
	}
	if *model != "" {
		if err := modelPolicyRefusalFor(cfg.Loop.ModelPolicy, "the loop", config.PolicyRoleLanes, cfg.Loop.Provider, *model, *reasoning); err != nil {
			return fail(err)
		}
	}
	tick, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		return fail(err)
	}
	defer tick.Release()
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return fail(errors.New("control record unavailable"))
	}
	switch {
	case ctl.SupersededBy != "":
		return fail(control.ErrSuperseded)
	case ctl.PendingTransfer != nil:
		return fail(errors.New("a transfer is pending; recover it first"))
	case ctl.BBTarget != "" && ctl.BBTarget != cfg.Loop.BB.Thread:
		return fail(errors.New("configuration does not match the loop's bound thread"))
	}
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		return fail(err)
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.Target() != state.Primary {
		return fail(errors.New("primary state unavailable"))
	}
	perm := *permission
	if perm == "" {
		perm = config.DefaultNewThreadPermission
	}
	deadline := time.Now().Add(replaceChildrenBudget)
	p := supervise.ReplacePlan{Loop: cfg.Loop.Name, Name: namingForConfig(cfg).DisplayName, Coordinator: cfg.Loop.BB.Thread, Provider: cfg.Loop.Provider, Model: *model, Reasoning: *reasoning,
		Permission: perm, AllOldProvider: *all, Lifetime: cfg.Loop.Limits.MaxChildSuccessors, DryRun: *dryRun, MemoryDir: prompt.ObserveSharedPointers(cfg.Loop).MemoryDir, Only: onlyLanes}
	envm := supervise.ChildMoveEnv{
		Left: func() time.Duration { return time.Until(deadline) },
		Held: func() bool {
			c, err := control.Load(cfg.Loop.StateDir)
			return err != nil || !c.UpdatedAt.Equal(ctl.UpdatedAt)
		},
		SaveChecked: func() error {
			s, err := state.Load(cfg.Loop.StateDir)
			if err != nil {
				return err
			}
			s.ChildSuccessors, s.ChildSuccessorsCreated = st.ChildSuccessors, st.ChildSuccessorsCreated
			return state.Save(cfg.Loop.StateDir, s)
		},
		Warn: func(s string) { e.errf("warning: %s", s) },
	}
	envm.Save = func() { _ = envm.SaveChecked() }
	res, err := supervise.ReplaceChildren(e.ctx, newSuccessorMaker(cfg.Loop.BB.CLI, cfg.Loop.BB.Thread, cfg.Loop.StateDir), &st.ChildSuccessors, &st.ChildSuccessorsCreated, p, envm)
	outcome := "applied"
	switch {
	case *dryRun:
		outcome = "preview"
	case errors.Is(err, supervise.ErrSuccessorUnsettled):
		outcome = "unsettled"
	case err != nil:
		return fail(err)
	}
	if *asJSON {
		var eligibleThreads []string
		if *showIDs {
			eligibleThreads = res.EligibleIDs
		}
		out := struct {
			Outcome         string                  `json:"outcome"`
			Result          supervise.ReplaceResult `json:"result"`
			Lifetime        int                     `json:"lifetimeCreated"`
			Max             int                     `json:"lifetimeMax"`
			EligibleThreads []string                `json:"eligibleThreads,omitempty"`
			NotCounted      []notCounted            `json:"notCounted,omitempty"`
		}{outcome, res, st.ChildSuccessorsCreated, cfg.Loop.Limits.MaxChildSuccessors, eligibleThreads, groupSkipped(res.Skipped, *showIDs)}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
	} else {
		printReplaceResult(e.stdout, outcome, res, st.ChildSuccessorsCreated, cfg.Loop.Limits.MaxChildSuccessors, *all, *showIDs)
	}
	if outcome == "unsettled" {
		e.errf("transfer replace-children: a successor titled %q may exist and could not be found; nothing else was created. Look for it in BB, then run this again to look again", res.Title)
		return exitFailed
	}
	return exitOK
}

type notCounted struct {
	Reason  string   `json:"reason"`
	Count   int      `json:"count"`
	Threads []string `json:"threads,omitempty"`
}

func groupSkipped(skipped []supervise.SkippedLane, ids bool) []notCounted {
	var out []notCounted
	at := map[string]int{}
	for _, s := range skipped {
		i, ok := at[s.Reason]
		if !ok {
			i = len(out)
			at[s.Reason] = i
			out = append(out, notCounted{Reason: s.Reason})
		}
		out[i].Count++
		if ids {
			out[i].Threads = append(out[i].Threads, s.Thread)
		}
	}
	return out
}

func printReplaceResult(w io.Writer, outcome string, r supervise.ReplaceResult, created, max int, all, ids bool) {
	what := "blocked on a usage limit of another provider"
	if all {
		what = "on another provider"
	}
	if !r.Listed && outcome != "unsettled" {
		fmt.Fprintln(w, "Child threads could not be listed; nothing was created.")
		return
	}
	switch outcome {
	case "preview":
		fmt.Fprintf(w, "Would create %d successor thread(s): %d child lane(s) are %s", r.WouldCreate, r.Eligible, what)
	case "unsettled":
		fmt.Fprintf(w, "Created %d successor thread(s) before one could not be confirmed", r.Created)
	default:
		fmt.Fprintf(w, "Created %d successor thread(s) for %d child lane(s) %s", r.Created, r.Eligible, what)
	}
	if r.CappedRun > 0 {
		fmt.Fprintf(w, "; %d over the %d per run", r.CappedRun, config.ChildSuccessorsPerRun)
	}
	if r.CappedLife > 0 {
		fmt.Fprintf(w, "; %d over the loop's limit (%d of %d used)", r.CappedLife, created, max)
	}
	if r.Unknown > 0 {
		fmt.Fprintf(w, "; %d could not be inspected", r.Unknown)
	}
	fmt.Fprintf(w, ". %d lane(s) have a successor on record.\n", r.Replaced)
	if ids && len(r.EligibleIDs) > 0 {
		fmt.Fprintf(w, "Eligible lanes (%d): %s\n", len(r.EligibleIDs), strings.Join(r.EligibleIDs, ", "))
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintf(w, "Not counted, %d child lane(s) on another provider or not inspected:\n", len(r.Skipped))
		for _, g := range groupSkipped(r.Skipped, ids) {
			fmt.Fprintf(w, "  %d %s", g.Count, g.Reason)
			if len(g.Threads) > 0 {
				fmt.Fprintf(w, ": %s", strings.Join(g.Threads, ", "))
			}
			fmt.Fprintln(w)
		}
		if !ids {
			fmt.Fprintln(w, "Pass --show-ids to name their threads.")
		}
	} else if !ids && len(r.EligibleIDs) > 0 {
		fmt.Fprintln(w, "Pass --show-ids to name their threads.")
	}
	fmt.Fprintln(w, "The blocked lanes are left as they were. When their provider's limit resets, BB or a person may run them again; stopping or archiving them is your call.")
}

func parseLaneSelection(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" || !transferThreadID.MatchString(id) {
			return nil, errors.New("--lanes must be a comma-separated list of BB thread IDs")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, errors.New("--lanes must name at least one BB thread ID")
	}
	return out, nil
}

func discardPendingSuccessor(e env, fs *flag.FlagSet, path *string, asJSON bool) int {
	if !configDefault(e, "transfer replace-children", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("transfer replace-children: configuration unavailable; inspect it privately")
		return exitUsage
	}
	tick, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		e.errf("transfer replace-children: %v", err)
		if errors.Is(err, lock.ErrHeld) {
			return exitSkipped
		}
		return exitFailed
	}
	defer tick.Release()
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		e.errf("transfer replace-children: %v", err)
		return exitFailed
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil || st.ChildSuccessors == nil || st.ChildSuccessors.Intent == nil {
		e.errf("transfer replace-children: no successor creation is pending")
		return exitFailed
	}
	title := st.ChildSuccessors.Intent.Title
	st.ChildSuccessors.Intent = nil
	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		e.errf("transfer replace-children: could not save the change; nothing was discarded")
		return exitFailed
	}
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(struct {
			Outcome string `json:"outcome"`
			Title   string `json:"title"`
		}{"discarded", title})
	} else {
		fmt.Fprintf(e.stdout, "Discarded the pending successor titled %q. It stays counted. If BB has a thread with that title, or one renamed from it, stop or archive it now: looptender no longer knows about it. Resume the loop to go on.\n", title)
	}
	return exitOK
}
