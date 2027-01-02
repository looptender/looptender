package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/supervise"
)

var lanesNativeDeps = nativelane.Deps{
	Now:   time.Now,
	Git:   nativelane.RunGit,
	Start: nativelane.StartHeadless,
}

var lanesEnableByPerson = reviewLevelByPerson

var lanesAdmitted = func() (bool, string) {
	s, _ := admission.Load()
	a := decide.Admit(s.DeferAt, supervise.ReadLoad(nil))
	return !a.Defer, a.Reason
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

var lanesEnableAnswer io.Reader = os.Stdin

func lanesEnableCommand(e env, args []string, enable bool) int {
	name := "disable"
	if enable {
		name = "enable"
	}
	fs, path := lanesNativeFlags(name)
	maxActive := fs.Int("max-active", 0, "lanes that may run at once (1-50)")
	maxPerDay := fs.Int("max-per-day", 0, "lanes that may be spawned in any 24 hours (1-500)")
	provider := fs.String("provider", "", "lane provider other than the coordinator's own: claude-code, codex or antigravity")
	yes := fs.Bool("yes", false, "skip the y/N question, for a script the person runs")
	var laneGit *bool
	var laneNetwork *string
	if enable {
		laneGit = fs.Bool("lane-git", false, "give each Codex lane its own repository and a permission profile that lets it commit there")
		laneNetwork = fs.String("lane-network", "off", "with --lane-git: on lets lanes reach any network address, and may let them reach this computer's local services, including your stored logins")
	}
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
	if err := nativelane.ValidCaps(*maxActive, *maxPerDay); err != nil {
		e.errf("lanes enable: %v", err)
		return exitUsage
	}
	primaryProvider := nativelane.RouteProvider(cfg.Loop.Agent)
	if cfg.Loop.Agent.Adapter == "bb" && cfg.Loop.Agent.Provider == "" {
		primaryProvider = ""
	}
	observed := config.ObservedOnly(cfg.Loop.Adapter)
	if observed {
		p, err := observedLaneProvider(cfg)
		if err != nil {
			e.errf("lanes enable refused, nothing written: %v", err)
			return exitFailed
		}
		primaryProvider = p
	}
	laneProvider, chosen := primaryProvider, false
	if *provider != "" {
		laneProvider, chosen = *provider, *provider != primaryProvider
	}
	if laneProvider == "" && observed {
		e.errf("lanes enable: the loop's lane routes are on more than one provider; name the lane provider with --provider claude-code or --provider codex")
		return exitUsage
	}
	if laneProvider == "" {
		e.errf("lanes enable: the primary route names no provider; name the lane provider with --provider claude-code, codex or antigravity")
		return exitUsage
	}
	if !nativelane.SupportedProvider(laneProvider) {
		e.errf("lanes enable: lanes on %q are not supported yet", laneProvider)
		return exitUsage
	}
	git := nativelane.GitOptions{On: *laneGit}
	switch *laneNetwork {
	case "on":
		git.Network = true
	case "off":
	default:
		e.errf("lanes enable: --lane-network is on or off")
		return exitUsage
	}
	if git.Network && !git.On {
		e.errf("lanes enable: --lane-network on needs --lane-git")
		return exitUsage
	}
	if git.On && laneProvider != "codex" {
		e.errf("lanes enable: --lane-git is for Codex lanes only")
		return exitUsage
	}
	routes := lanesReviewRoutes(cfg, laneProvider)
	usable := 0
	for _, r := range routes {
		if r.err == nil {
			usable++
		}
	}
	lanesWriteReview(e.stdout, cfg, laneProvider, chosen, routes, *maxActive, *maxPerDay, git)
	if usable == 0 {
		e.errf("lanes enable refused, nothing written: no route of this loop can run %s lanes", laneProvider)
		return exitFailed
	}
	if !*yes {
		fmt.Fprintf(e.stdout, "Enable lanes for %s? [y/N] ", cfg.Loop.Name)
		line, _ := bufio.NewReader(io.LimitReader(lanesEnableAnswer, 64)).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(e.stdout, "\nnothing written")
			return exitFailed
		}
	}
	if code := lanesTurnOn(e, cfg, laneProvider, *maxActive, *maxPerDay, git, nil); code != exitOK {
		return code
	}
	if observed {
		fmt.Fprintln(e.stdout)
		printChatText(e.stdout, chatPasteHeading, cfg, currentShell(exec.LookPath), cfg.Path())
	}
	return exitOK
}

func lanesTurnOn(e env, cfg *config.Config, laneProvider string, maxActive, maxPerDay int, git nativelane.GitOptions, check func(nativelane.File) error) int {
	var pendingErr error
	before := func(f nativelane.File) error {
		if check != nil {
			if err := check(f); err != nil {
				return err
			}
		}
		if f.Enabled {
			return nil
		}
		refused, err := nativelane.RefusePending(cfg.Loop.StateDir, cfg.Loop.Name, time.Now(), "it was requested before lanes were enabled")
		removed, recorded := 0, 0
		for _, r := range refused {
			if r.RequestRemoved {
				removed++
			}
			if r.RefusalRecorded {
				recorded++
			}
			err = errors.Join(err, r.Err)
		}
		if len(refused) > 0 {
			fmt.Fprintf(e.stdout, "Earlier lane requests removed: %d. Refusals recorded: %d.\n", removed, recorded)
		}
		if err != nil {
			pendingErr = fmt.Errorf("lanes enable refused, nothing enabled: %w", err)
			return pendingErr
		}
		if check != nil {
			return check(f)
		}
		return nil
	}
	if err := nativelane.EnableChecked(cfg.Loop.StateDir, maxActive, maxPerDay, laneProvider, git, before); err != nil {
		if pendingErr != nil {
			e.errf("%v", pendingErr)
			return exitFailed
		}
		e.errf("lanes enable: %v", err)
		return exitUsage
	}
	if laneProvider == "codex" {
		if err := nativelane.EnsureRequestsDir(cfg.Loop.StateDir); err != nil {
			e.errf("lanes enable: lanes are enabled, but the lane request folder could not be created: %v", err)
			return exitFailed
		}
	}
	gitNote := ""
	if git.On {
		gitNote = ", lane Git on, lane network off"
		if git.Network {
			gitNote = ", lane Git on, lane network on"
		}
	}
	fmt.Fprintf(e.stdout, "lanes enabled for %s: provider %s, max-active %d, max-per-day %d%s\n", cfg.Loop.Name, laneProvider, maxActive, maxPerDay, gitNote)
	return exitOK
}

type lanesReviewRoute struct {
	id       string
	agent    config.Agent
	err      error
	laneOnly bool
}

func lanesReviewRoutes(cfg *config.Config, provider string) []lanesReviewRoute {
	resolve := nativelane.RouteResolver(cfg)
	ids := []string{"primary"}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if !c.Disabled {
				ids = append(ids, c.ID)
			}
		}
	}
	own := len(ids)
	for _, r := range cfg.Loop.LaneRoutes {
		ids = append(ids, r.ID)
	}
	var out []lanesReviewRoute
	for i, id := range ids {
		a, ok := resolve(id)
		if !ok || nativelane.RouteProvider(a) != provider {
			continue
		}
		out = append(out, lanesReviewRoute{id: id, agent: a, err: nativelane.CheckRoute(a, provider), laneOnly: i >= own})
	}
	return out
}

func lanesWriteReview(w io.Writer, cfg *config.Config, provider string, chosen bool, routes []lanesReviewRoute, maxActive, maxPerDay int, git nativelane.GitOptions) {
	observed := config.ObservedOnly(cfg.Loop.Adapter)
	whose := "the coordinator's own"
	switch {
	case chosen:
		whose = "chosen by you"
	case observed:
		whose = "the provider of the lane routes you configured"
	}
	fmt.Fprintf(w, "Lanes for loop %s\n", cfg.Loop.Name)
	fmt.Fprintf(w, "  Lane provider   %s, %s\n", provider, whose)
	if !observed {
		fmt.Fprintf(w, "  Coordinator Git Codex permission profile selector on the primary route: %s\n", coordinatorProfilePresence(cfg.Loop.Agent))
	}
	if cfg.Loop.Agent.Adapter == "codex" {
		fmt.Fprintln(w, "                  Only codex.extra_args checked. Effective Git access is unknown.")
		fmt.Fprintln(w, "                  For a recommendation, run looptender lanes codex-profile --coordinator -c CONFIG")
	}
	if len(routes) == 0 {
		fmt.Fprintf(w, "  Routes          none on %s\n", provider)
	}
	for i, r := range routes {
		label := "  Routes          "
		if i > 0 {
			label = "                  "
		}
		model := ""
		switch {
		case r.agent.Antigravity != nil:
			a := r.agent.Antigravity
			model = fmt.Sprintf(", %s %s, sandbox %t, %s", a.Model, a.Effort, a.Sandbox, a.ModeDescription())
		case r.agent.Codex != nil && r.agent.Codex.Model != "":
			model = ", " + r.agent.Codex.Model
		case r.agent.Claude != nil && r.agent.Claude.Model != "":
			model = ", " + r.agent.Claude.Model
		}
		line := fmt.Sprintf("%s (%s%s)", r.id, r.agent.Adapter, model)
		if r.laneOnly {
			line += ", a lane route: used for lanes only, not a route of the loop"
		}
		if r.err != nil {
			line += " refused: " + strings.TrimPrefix(r.err.Error(), "native lanes: ")
		}
		fmt.Fprintf(w, "%s%s\n", label, line)
	}
	if git.On {
		lanesWriteGitReview(w, cfg, git)
	} else if provider == "antigravity" {
		fmt.Fprintln(w, "  Permissions     only routes with antigravity.mode: accept-edits. A permission request or question waits for a person.")
		fmt.Fprintln(w, "  A lane uses     its worktree and only its handoff folder as --add-dir. The route's other added folders stay out.")
		fmt.Fprintln(w, "  Network         your agy settings apply. Looptender adds no network restriction.")
		lanesWriteLocalServices(w, "                  ")
	} else if provider == "codex" {
		fmt.Fprintf(w, "  Sandbox         %s, network as each route's Codex configuration sets it\n", nativelane.CodexLaneSandbox)
		fmt.Fprintln(w, "  Network         where a route's configuration turns it on, lanes can reach any network address")
		lanesWriteLocalServices(w, "                  ")
		fmt.Fprintln(w, "  A lane writes   its worktree; its handoff folder; temporary folders (/tmp, $TMPDIR);")
		fmt.Fprintln(w, "                  and any writable folders your own Codex configuration adds")
		fmt.Fprintln(w, "  Your config     not read by Looptender: its writable roots, MCP servers, trusted projects")
		fmt.Fprintln(w, "                  and profiles apply to every lane on that account")
	} else {
		fmt.Fprintln(w, "  Permissions     each route's own Claude Code settings")
		fmt.Fprintln(w, "  A lane writes   what those settings allow; its handoff goes in its handoff folder")
		fmt.Fprintln(w, "  Network         Looptender adds no limit: unless those settings do, lanes can reach any network address")
		lanesWriteLocalServices(w, "                  ")
	}
	lanesWriteGitFolderReview(w, cfg, git.On)
	switch {
	case observed:
		lanesWriteObservedReview(w, cfg, provider)
	case provider == "codex":
		fmt.Fprintln(w, "  Started by      this loop's supervisor, when the coordinator asks; at once when you run lanes spawn")
		fmt.Fprintf(w, "  Coordinator     also writes its lane request folder, %s, from its next new Codex session\n", nativelane.RequestsDir(cfg.Loop.StateDir))
		fmt.Fprintf(w, "  Requests        wait through pauses and holds; refused unstarted after %s, and when the loop is stopped\n", nativelane.RequestTTL)
	default:
		fmt.Fprintln(w, "  Started by      lanes spawn, when the coordinator or you run it")
		if ids, _ := codexRoutes(cfg.Loop.Agent, cfg.FallbackSet); len(ids) > 0 {
			fmt.Fprintf(w, "  Coordinator     its new Codex sessions also write the request folder, %s;\n", nativelane.RequestsDir(cfg.Loop.StateDir))
			fmt.Fprintln(w, "                  this loop's supervisor starts a valid lane request it finds there")
		}
	}
	fmt.Fprintf(w, "  Caps            %d running, %d a day\n", maxActive, maxPerDay)
	fmt.Fprintln(w, "  Never           sandbox bypass, approval flags")
	if provider == "antigravity" {
		fmt.Fprintln(w, "  Usage limits    shared with the coordinator and other Antigravity sessions on this device's login. A limited lane holds and never moves.")
		if !nativelane.AntigravityLanesVerified {
			fmt.Fprintln(w, "  Start blocked  ", nativelane.ErrAntigravityTrial)
		}
		return
	}
	fmt.Fprintln(w, "  Usage limits   ", nativeLimitReview(cfg))
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if c.Lanes == config.LanesNewProvider {
				for _, line := range providerLaneTerms(c, providerLaneAccount(c, ""), providerLaneCaps(maxActive, maxPerDay)).lines() {
					fmt.Fprintln(w, "  "+line)
				}
			}
		}
	}
}

func lanesWriteObservedReview(w io.Writer, cfg *config.Config, provider string) {
	if provider == "codex" {
		fmt.Fprintln(w, "  Started by      this loop's supervisor, when the observed session asks; at once when you run lanes spawn")
		fmt.Fprintf(w, "  Requests        written to %s by lanes spawn in the observed session, if its own\n", nativelane.RequestsDir(cfg.Loop.StateDir))
		fmt.Fprintln(w, "                  permissions allow; Looptender adds no folder to a session it did not start;")
		fmt.Fprintf(w, "                  refused unstarted after %s, and when the loop is stopped\n", nativelane.RequestTTL)
	} else {
		fmt.Fprintln(w, "  Started by      lanes spawn, when the observed session or you run it; refused for the session")
		fmt.Fprintln(w, "                  while the loop is not enabled, stopped, paused, waiting for a person or completed")
	}
	fmt.Fprintf(w, "  Own session     the session whose %s equals the ID in sessionpipe.session;\n", claudeCodeSessionVar)
	fmt.Fprintln(w, "                  a cooperative check, not proof. Any other Claude Code session is refused")
	fmt.Fprintf(w, "  At its limit    status shows a lanes spawn command; keep its brief in %s\n", carryOnBriefPath(cfg))
	fmt.Fprintln(w, "                  you or the session write it; Looptender checks only that it is there and when it changed")
	fmt.Fprintln(w, "  Finished lanes  read with lanes wait, lanes list and lanes show; nothing is sent to the")
	fmt.Fprintln(w, "                  observed session, and no lane is started through Sessionpipe")
}

func lanesWriteLocalServices(w io.Writer, indent string) {
	fmt.Fprintln(w, indent+"and may reach the local services of your user on this computer, including this account's")
	fmt.Fprintln(w, indent+"stored logins and Looptender's own router")
}

func lanesWriteGitReview(w io.Writer, cfg *config.Config, git nativelane.GitOptions) {
	lane := filepath.Join(nativelane.Dir(cfg.Loop.StateDir), "<id>")
	fmt.Fprintln(w, "  Lane Git        on: each lane gets its own repository in its lane folder; it reads your")
	fmt.Fprintln(w, "                  repository's objects and writes nothing in your repository")
	fmt.Fprintf(w, "  Lane folder     %s\n", lane)
	fmt.Fprintln(w, "  Profile         a Codex permission profile made for each lane, under a random name:")
	fmt.Fprintln(w, "                  the workspace sandbox (its worktree and temporary folders), plus")
	fmt.Fprintln(w, "                  write  <lane folder>/out, the handoff folder")
	fmt.Fprintln(w, "                  write  <lane folder>/git, the lane's own Git folder")
	fmt.Fprintln(w, "                  read   <lane folder>/worktree/.git and, in the lane's Git folder, config, hooks,")
	fmt.Fprintln(w, "                         info, objects/info, commondir, config.worktree, worktrees, modules")
	fmt.Fprintln(w, "                  never your repository, another lane's folder or anything of the coordinator's")
	if git.Network {
		fmt.Fprintln(w, "  Network         on: lanes can reach any network address")
		lanesWriteLocalServices(w, "                  ")
	} else {
		fmt.Fprintln(w, "  Network         off: the coordinator fetches a lane's branch from its folder and pushes it")
	}
	fmt.Fprintln(w, "  Your config     not read by Looptender: its MCP servers and trusted projects apply to every")
	fmt.Fprintln(w, "                  lane on that account; its sandbox settings and writable roots do not")
	fmt.Fprintln(w, "  Needs           a full clone; spawn refuses a shallow or partial repository")
}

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
	if observedLaneCaller(cfg) == observedCallerOtherSession {
		return errObservedOtherSession
	}
	return nil
}

func lanesSpawnControl(cfg *config.Config) (string, error) {
	ctl, err := control.Load(cfg.Loop.StateDir)
	agent := fromAgentSession() || observedLaneCaller(cfg) == observedCallerOwnSession
	return lanesSpawnControlDecision(agent, ctl.Gate(), ctl.Summary(), err, cfg.Path())
}

func lanesSpawnControlDecision(agent bool, gate decide.Control, summary string, loadErr error, configPath string) (string, error) {
	if loadErr != nil {
		return "", fmt.Errorf("the loop's control record cannot be read: %w", loadErr)
	}
	if decide.ControlAdmitsLanes(gate) {
		return "", nil
	}
	if agent {
		return "", fmt.Errorf("the loop's control state is %q, and an agent's session cannot start lanes in that state", summary)
	}
	if gate.Stop {
		return "", fmt.Errorf("the loop is stopped; to resume it, run looptender resume -c %s", configPath)
	}
	return fmt.Sprintf("the loop's control state is %q; the lane started because a person ran this command", summary), nil
}

func lanesSpawnRequests(cfg *config.Config) bool {
	if !ownSession(cfg) && observedLaneCaller(cfg) != observedCallerOwnSession {
		return false
	}
	f, _, err := nativelane.Load(cfg.Loop.StateDir)
	return err == nil && f.Provider() == "codex"
}

func lanesSpawnCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("spawn")
	id := fs.String("id", "", "lane ID, unique in this loop: lowercase letters, digits and dashes")
	route := fs.String("route", "", "a configured route: primary, a candidate ID in the loop's fallbacks file, or a lane route ID of an observed loop")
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
	if refuseChangedConfig(e, cfg, "lanes spawn") {
		return exitFailed
	}
	if err := lanesSpawnCaller(cfg); err != nil {
		e.errf("lanes spawn refused, nothing started: %v", err)
		return exitFailed
	}
	agent, ok := nativelane.RouteResolver(cfg)(*route)
	if !ok {
		e.errf("lanes spawn: route %q is not the primary, an enabled candidate or a lane route of this loop", *route)
		return exitUsage
	}
	if ok, reason := lanesAdmitted(); !ok {
		e.errf("lanes spawn deferred, nothing started: %s; wait before starting new work", strings.TrimPrefix(reason, "deferred: "))
		return exitSkipped
	}
	spentUntil, err := nativelane.SpentUntil(cfg.Loop.StateDir, *route, lanesNativeDeps.Now())
	if err != nil {
		e.errf("lanes spawn refused, nothing started: %v", err)
		return exitFailed
	}
	req := nativelane.Request{
		MoveRoutes:   cfg.FallbackSet,
		AllowedRepos: nativelane.LoopRepos(cfg),
		OwnFolders:   cfg.Loop.LanesOwnFoldersOnly,
		LoopAgents:   nativelane.LoopAgents(cfg),
		Agreement:    prompt.WorkingAgreementObserver(cfg.Loop.StateDir),
		StateDir:     cfg.Loop.StateDir, Loop: cfg.Loop.Name, ID: *id, Route: *route, Agent: agent,
		Repo: *repo, Base: *base, Branch: *branch, PromptFile: *promptFile, SpentUntil: spentUntil,
		Bounds: config.ReadLaneBounds(cfg.Loop.ModelPolicy),
	}
	if lanesSpawnRequests(cfg) {
		_, err := nativelane.RequestSpawn(req, lanesNativeDeps.Now())
		switch {
		case errors.Is(err, nativelane.ErrCap), errors.Is(err, nativelane.ErrWindowSpent), errors.Is(err, nativelane.ErrRequestBusy):
			e.errf("lanes spawn deferred, nothing requested: %v", err)
			return exitSkipped
		case err != nil:
			e.errf("lanes spawn: %v", err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "lane %s requested on route %s, branch %s; the loop's supervisor starts it at its next check\n", *id, *route, *branch)
		return exitOK
	}
	controlNote, err := lanesSpawnControl(cfg)
	if err != nil {
		e.errf("lanes spawn refused, nothing started: %v", err)
		return exitFailed
	}
	lane, err := nativelane.Spawn(context.Background(), req, lanesNativeDeps)
	switch {
	case errors.Is(err, nativelane.ErrCap), errors.Is(err, nativelane.ErrWindowSpent):
		e.errf("lanes spawn deferred, nothing started: %v", err)
		return exitSkipped
	case err != nil:
		e.errf("lanes spawn: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "lane %s %s on route %s, branch %s\n", lane.ID, lane.State, lane.Route, lane.Branch)
	fmt.Fprintf(e.stdout, "see it in: %s\n", lanesStudioPlace(lanesStudioName(cfg), lane.ID))
	if controlNote != "" {
		fmt.Fprintln(e.stdout, controlNote)
	}
	return exitOK
}

type laneView struct {
	Blocker string `json:"blocker,omitempty"`
	nativelane.Lane
	Announced bool   `json:"announced"`
	Studio    string `json:"studio"`
}

func lanesStudioName(cfg *config.Config) string {
	if name := strings.TrimSpace(namingForConfig(cfg).DisplayName); name != "" {
		return name
	}
	return cfg.Loop.Name
}

func lanesStudioPlace(coordinator, id string) string {
	return "Studio → Work → " + coordinator + " → " + id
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
	pending, bad, scanErr := nativelane.PendingRequests(cfg.Loop.StateDir, cfg.Loop.Name)
	refused := nativelane.Refusals(cfg.Loop.StateDir)
	var views []laneView
	coordinator := lanesStudioName(cfg)
	for _, l := range f.Lanes {
		if show && l.ID != fs.Arg(0) {
			continue
		}
		blocker := ""
		if l.PersonBlocked(cfg.Loop.StateDir) {
			blocker = "person"
		}
		views = append(views, laneView{Blocker: blocker, Lane: l, Announced: l.AnnouncedAt != nil, Studio: lanesStudioPlace(coordinator, l.ID)})
	}
	if scanErr != nil && (!show || len(views) == 0) {
		e.errf("lanes %s: request scan unavailable: %v", name, scanErr)
		return exitFailed
	}
	if show && len(views) == 0 {
		for _, r := range pending {
			if r.ID == fs.Arg(0) {
				fmt.Fprintf(e.stdout, "%s\trequested\troute %s\tbranch %s\trequested %s\texpires %s\n", r.ID, r.Route, r.Branch, r.RequestedAt.UTC().Format(time.RFC3339), r.ExpiresAt().UTC().Format(time.RFC3339))
				return exitOK
			}
		}
		for _, r := range refused {
			if r.ID == fs.Arg(0) {
				fmt.Fprintf(e.stdout, "%s\trefused\t%s\trefused %s\n", r.ID, r.Reason, r.RefusedAt.UTC().Format(time.RFC3339))
				return exitOK
			}
		}
		e.errf("lanes show: no lane %q in %s", fs.Arg(0), cfg.Loop.Name)
		return exitFailed
	}
	if *asJSON {
		reqs := []map[string]any{}
		for _, r := range pending {
			reqs = append(reqs, map[string]any{"id": r.ID, "route": r.Route, "branch": r.Branch, "requestedAt": r.RequestedAt, "expiresAt": r.ExpiresAt()})
		}
		out := map[string]any{"version": nativelane.Version, "loop": cfg.Loop.Name, "enabled": f.Enabled,
			"maxActive": f.MaxActive, "maxPerDay": f.MaxPerDay, "laneProvider": f.Provider(), "laneGit": f.LaneGit,
			"laneNetwork": f.LaneNetwork, "lanes": views, "requested": reqs, "refused": refused}
		if show {
			out = map[string]any{"version": nativelane.Version, "loop": cfg.Loop.Name, "lane": views[0],
				"handoff": nativelane.HandoffFor(cfg.Loop.StateDir, views[0].ID)}
			out["record"] = lanesRecordView(cfg.Loop.StateDir, views[0].Lane)
			if views[0].State == nativelane.NoHandoff {
				out["handoffNotAccepted"], out["handoffRead"] = nativelane.HandoffNotAccepted(cfg.Loop.StateDir, views[0].ID)
			}
			if commits := nativelane.HandoffCommits(e.ctx, cfg.Loop.StateDir, views[0].Lane); len(commits) > 0 {
				out["evidenceCommits"] = commits
			}
			if r, ok := nativelane.ResumeOf(views[0].Lane); ok {
				out["resume"] = r
			}
		}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if !show {
		c := f.Count()
		fmt.Fprintf(e.stdout, "lanes of %s: %d running, %d finished (%d not yet announced), %d unknown, %d requested; enabled %v, provider %s\n",
			cfg.Loop.Name, c.Running, c.Settled, c.Unannounced, c.Unknown, len(pending), f.Enabled, f.Provider())
		for _, r := range pending {
			fmt.Fprintf(e.stdout, "%s\trequested\troute %s\tbranch %s\trequested %s\texpires %s\n", r.ID, r.Route, r.Branch, r.RequestedAt.UTC().Format(time.RFC3339), r.ExpiresAt().UTC().Format(time.RFC3339))
		}
		for _, b := range bad {
			fmt.Fprintf(e.stdout, "%s\tunreadable request\t%s; refused at the next check\n", b.Name, b.Reason)
		}
		for _, r := range refused {
			fmt.Fprintf(e.stdout, "%s\trefused\t%s\trefused %s\n", r.ID, r.Reason, r.RefusedAt.UTC().Format(time.RFC3339))
		}
	}
	for _, v := range views {
		state := v.State
		if v.Outcome != "" {
			state += " (" + v.Outcome + ")"
		}
		if v.Blocker != "" {
			state += " (blocker: " + v.Blocker + ")"
		}
		if v.ErrorClass != "" {
			state += " (" + v.ErrorClass + ")"
		}
		fmt.Fprintf(e.stdout, "%s\t%s\troute %s\tbranch %s\tspawned %s\n", v.ID, state, v.Route, v.Branch, v.SpawnedAt.UTC().Format(time.RFC3339))
		writeNativeMoves(e.stdout, cfg, v.Lane)
		fmt.Fprintf(e.stdout, "  see it in: %s\n", v.Studio)
		if show {
			fmt.Fprintf(e.stdout, "worktree: %s\nhandoff: %s\nannounced: %v\n", v.Worktree, nativelane.HandoffFor(cfg.Loop.StateDir, v.ID), v.Announced)
			rs := nativelane.RecordStatus(cfg.Loop.StateDir, v.ID)
			fmt.Fprintln(e.stdout, nativelane.DescribeRecordState(rs, v.Finished()))
			if rs.Written {
				fmt.Fprintln(e.stdout, nativelane.DescribeSignState(nativelane.SignStatus(cfg.Loop.StateDir, v.ID)))
			}
			if v.State == nativelane.NoHandoff {
				problem, path := nativelane.HandoffNotAccepted(cfg.Loop.StateDir, v.ID)
				fmt.Fprintf(e.stdout, "handoff not accepted: %s (read %s)\n", problem, path)
			}
			for _, c := range nativelane.HandoffCommits(e.ctx, cfg.Loop.StateDir, v.Lane) {
				fmt.Fprintln(e.stdout, c.Describe())
			}
			lanesWriteSession(e.stdout, v.Lane)
		}
	}
	return exitOK
}

var lanesSessionHomeText = map[string]string{
	nativelane.SessionHomeDefault:     "saved in the provider's default folder",
	nativelane.SessionHomeRoute:       "saved in the folder the route sets",
	nativelane.SessionHomeEnvironment: "saved in the folder set when the lane was spawned",
}

func lanesWriteSession(w io.Writer, l nativelane.Lane) {
	where := lanesSessionHomeText[l.SessionHome]
	switch {
	case l.SessionID != "" && where != "":
		fmt.Fprintf(w, "session: %s (%s)\n", l.SessionID, where)
	case l.SessionID != "":
		fmt.Fprintf(w, "session: %s\n", l.SessionID)
	case l.State == nativelane.Running:
		fmt.Fprintln(w, "session: recorded when the turn ends")
	default:
		fmt.Fprintln(w, "session: not recorded")
	}
	if r, ok := nativelane.ResumeOf(l); ok {
		fmt.Fprintf(w, "resume: %s\n", r.Command)
		if r.Note != "" {
			fmt.Fprintf(w, "  %s\n", r.Note)
		}
	}
}

func lanesStatusLine(stateDir string) string {
	f, exists, err := nativelane.Load(stateDir)
	switch {
	case !exists:
		return ""
	case err != nil:
		return "lanes: record unreadable (" + nativelane.RecordFile + " in the state directory)"
	}
	c := f.Count()
	line := fmt.Sprintf("lanes: %d running, %d finished (%d not yet announced), %d unknown", c.Running, c.Settled, c.Unannounced, c.Unknown)
	if n, err := nativelane.PendingCount(stateDir); err != nil {
		line += ", request count unavailable"
	} else if n > 0 {
		line += fmt.Sprintf(", %d requested", n)
	}
	return line
}
