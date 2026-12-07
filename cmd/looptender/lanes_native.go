package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
)

// Looptender lanes: a worktree and a headless session started for a loop and
// recorded with it as parent. See docs/design/native-lanes.md.

// lanesNativeDeps are the side effects of lanes spawn, replaced in tests.
var lanesNativeDeps = nativelane.Deps{
	Now:   time.Now,
	Git:   runGit,
	Start: nativelane.StartHeadless,
}

// lanesEnableByPerson is the person evidence for enabling lanes; tests
// replace it. Cooperative evidence, not authentication.
var lanesEnableByPerson = reviewLevelByPerson

// lanesAdmitted reports whether the machine's load admits new work.
var lanesAdmitted = func() (bool, string) {
	s, _ := admission.Load()
	a := decide.Admit(s.DeferAt, supervise.ReadLoad(nil))
	return !a.Defer, a.Reason
}

func runGit(ctx context.Context, dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

func lanesNativeFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("lanes "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs, fs.String("c", "", configFlagHelp("configuration path"))
}

func lanesNativeParse(e env, name string, fs *flag.FlagSet, path *string, args []string) (*config.Config, int) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return nil, exitOK
		}
		e.errf("lanes %s: invalid arguments; see lanes %s --help", name, name)
		return nil, exitUsage
	}
	if !configDefault(e, "lanes", fs, path) {
		return nil, exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("lanes %s: configuration unavailable or invalid; inspect it privately", name)
		return nil, exitUsage
	}
	return cfg, -1
}

func lanesEnableCommand(e env, args []string, enable bool) int {
	name := "disable"
	if enable {
		name = "enable"
	}
	fs, path := lanesNativeFlags(name)
	maxActive := fs.Int("max-active", 0, "lanes that may run at once (1-50)")
	maxPerDay := fs.Int("max-per-day", 0, "lanes that may be spawned in any 24 hours (1-500)")
	cfg, code := lanesNativeParse(e, name, fs, path, args)
	if code >= 0 {
		return code
	}
	if fs.NArg() != 0 {
		e.errf("lanes %s takes no positional arguments", name)
		return exitUsage
	}
	if !enable {
		if err := nativelane.Disable(cfg.Loop.StateDir); err != nil {
			e.errf("lanes disable: %v", err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "lanes disabled for %s; existing lanes are kept\n", cfg.Loop.Name)
		return exitOK
	}
	if !lanesEnableByPerson() {
		e.errf("lanes enable refused, nothing written: enabling lanes is a person's action; run it from an ordinary terminal outside BB, with no supervised-loop marker")
		return exitFailed
	}
	if err := nativelane.Enable(cfg.Loop.StateDir, *maxActive, *maxPerDay); err != nil {
		e.errf("lanes enable: %v", err)
		return exitUsage
	}
	fmt.Fprintf(e.stdout, "lanes enabled for %s: max-active %d, max-per-day %d\n", cfg.Loop.Name, *maxActive, *maxPerDay)
	return exitOK
}

// lanesSpawnCaller refuses a caller that is not this loop's own session or
// a person: another loop's session, a BB thread other than the loop's, or a
// lane (no nested lanes yet).
func lanesSpawnCaller(cfg *config.Config) error {
	if os.Getenv(nativelane.EnvLaneID) != "" {
		return errors.New("a lane cannot spawn lanes")
	}
	if os.Getenv(control.SupervisedLoopVar) != "" && !supervisedBy(cfg.Loop.StateDir) {
		return errors.New("a supervised session can spawn lanes only for its own loop")
	}
	if id := os.Getenv("BB_THREAD_ID"); id != "" && id != bbThreadOf(cfg) {
		return errors.New("a BB thread can spawn lanes only for the loop it is the session of")
	}
	return nil
}

func lanesSpawnCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("spawn")
	id := fs.String("id", "", "lane ID, unique in this loop: lowercase letters, digits and dashes")
	route := fs.String("route", "", "a configured route: primary, or a candidate ID in the loop's fallbacks file")
	repo := fs.String("repo", "", "absolute path of the repository to branch")
	base := fs.String("base", "", "base to branch from, for example origin/main")
	branch := fs.String("branch", "", "new branch for the lane's worktree")
	promptFile := fs.String("prompt-file", "", "the lane's brief; copied when the lane is spawned")
	cfg, code := lanesNativeParse(e, "spawn", fs, path, args)
	if code >= 0 {
		return code
	}
	if fs.NArg() != 0 || *id == "" || *route == "" || *repo == "" || *base == "" || *branch == "" || *promptFile == "" {
		e.errf("usage: looptender lanes spawn -c CONFIG --id ID --route ROUTE --repo DIR --base REF --branch NAME --prompt-file FILE")
		return exitUsage
	}
	if err := lanesSpawnCaller(cfg); err != nil {
		e.errf("lanes spawn refused, nothing started: %v", err)
		return exitFailed
	}
	agent, ok := nativelane.RouteResolver(cfg)(*route)
	if !ok {
		e.errf("lanes spawn: route %q is not the primary or an enabled candidate of this loop", *route)
		return exitUsage
	}
	if ok, reason := lanesAdmitted(); !ok {
		e.errf("lanes spawn deferred, nothing started: %s; wait before starting new work", strings.TrimPrefix(reason, "deferred: "))
		return exitSkipped
	}
	lane, err := nativelane.Spawn(context.Background(), nativelane.Request{
		StateDir: cfg.Loop.StateDir, Loop: cfg.Loop.Name, ID: *id, Route: *route, Agent: agent,
		Repo: *repo, Base: *base, Branch: *branch, PromptFile: *promptFile,
	}, lanesNativeDeps)
	switch {
	case errors.Is(err, nativelane.ErrCap):
		e.errf("lanes spawn deferred, nothing started: %v", err)
		return exitSkipped
	case err != nil:
		e.errf("lanes spawn: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "lane %s %s on route %s, branch %s\n", lane.ID, lane.State, lane.Route, lane.Branch)
	return exitOK
}

// laneView is one lane as list and show print it. The worktree path is the
// person's own; it is shown, never sent anywhere.
type laneView struct {
	nativelane.Lane
	Announced bool `json:"announced"`
}

func lanesListCommand(e env, args []string, show bool) int {
	name := "list"
	if show {
		name = "show"
	}
	fs, path := lanesNativeFlags(name)
	asJSON := fs.Bool("json", false, "versioned JSON")
	cfg, code := lanesNativeParse(e, name, fs, path, args)
	if code >= 0 {
		return code
	}
	if (show && fs.NArg() != 1) || (!show && fs.NArg() != 0) {
		e.errf("usage: looptender lanes %s -c CONFIG%s [--json]", name, map[bool]string{true: " ID"}[show])
		return exitUsage
	}
	f, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil {
		e.errf("lanes %s: %v", name, err)
		return exitFailed
	}
	var views []laneView
	for _, l := range f.Lanes {
		if show && l.ID != fs.Arg(0) {
			continue
		}
		views = append(views, laneView{Lane: l, Announced: l.AnnouncedAt != nil})
	}
	if show && len(views) == 0 {
		e.errf("lanes show: no lane %q in %s", fs.Arg(0), cfg.Loop.Name)
		return exitFailed
	}
	if *asJSON {
		out := map[string]any{"version": nativelane.Version, "loop": cfg.Loop.Name, "enabled": f.Enabled,
			"maxActive": f.MaxActive, "maxPerDay": f.MaxPerDay, "lanes": views}
		if show {
			out = map[string]any{"version": nativelane.Version, "loop": cfg.Loop.Name, "lane": views[0],
				"handoff": nativelane.HandoffPath(cfg.Loop.StateDir, views[0].ID)}
		}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if !show {
		c := f.Count()
		fmt.Fprintf(e.stdout, "lanes of %s: %d running, %d finished (%d not yet announced), %d unknown; enabled %v\n",
			cfg.Loop.Name, c.Running, c.Settled, c.Unannounced, c.Unknown, f.Enabled)
	}
	for _, v := range views {
		state := v.State
		if v.Outcome != "" {
			state += " (" + v.Outcome + ")"
		}
		if v.ErrorClass != "" {
			state += " (" + v.ErrorClass + ")"
		}
		fmt.Fprintf(e.stdout, "%s\t%s\troute %s\tbranch %s\tspawned %s\n", v.ID, state, v.Route, v.Branch, v.SpawnedAt.UTC().Format(time.RFC3339))
		if show {
			fmt.Fprintf(e.stdout, "worktree: %s\nhandoff: %s\nannounced: %v\n", v.Worktree, nativelane.HandoffPath(cfg.Loop.StateDir, v.ID), v.Announced)
		}
	}
	return exitOK
}

// lanesStatusLine is status's line for a loop with Looptender lanes, or "".
func lanesStatusLine(stateDir string) string {
	f, exists, err := nativelane.Load(stateDir)
	switch {
	case !exists:
		return ""
	case err != nil:
		return "lanes: record unreadable"
	}
	c := f.Count()
	return fmt.Sprintf("lanes: %d running, %d finished (%d not yet announced), %d unknown", c.Running, c.Settled, c.Unannounced, c.Unknown)
}
