package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/goaltext"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/loopcontext"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/userdir"
	"gopkg.in/yaml.v3"
)

type initOptions struct {
	configureCreation                                    func(*initCreation)
	memoryWork, memoryID, memoryPrevious, memoryOriginal string
	noMemory                                             bool
	memoryInheritedFrom                                  string
	memory                                               *config.Memory
	creation                                             *initCreation
	noProgressTimeout                                    time.Duration
	maxSends                                             int64
	name, project, directory, task, taskFile             string
	displayName                                          string
	grokTransport                                        string
	succeeds                                             string
	reviewCarry                                          *reviewLevelCarryPlan
	decisionsPath                                        string
	createDecisions, noDecisions                         bool
	decisions                                            *initDecisionsPlan
	memoryDirPath                                        string
	noMemoryDir                                          bool
	memoryDir                                            *initMemoryDirPlan
	agreementPreset, agreementGoal, agreementDoneWhen    string
	agreement                                            *initAgreementPlan
	feedbackRecords                                      *initFeedbackRecordsPlan
	succeedsVia                                          string
	acceptPredecessorHold                                bool
	predecessorLocked                                    bool
	deadline                                             string
	agent, thread, provider, account, group, model       string
	acpCommand, acpRegistry, acpAgent                    string
	acpArgs                                              []string
	modelPolicyPath                                      string
	noModelPolicy                                        bool
	routeProfile, routeProfileFrom                       string
	modelPolicyFrom                                      string
	routes                                               string
	accountID                                            string
	accountEntry                                         *accounts.Entry
	fallbacks                                            []initFallback
	newThread                                            newThreadChoice
	offer                                                *newThreadOffer
	detectTakeover                                       bool
	stall, wake, backoff, interval                       time.Duration
	nudges, reprompts, probeCap                          int
	nonInteractive, dryRun, withGoal, allowShare         bool
	noMenu                                               bool
	confirmSecondAccount                                 bool
	contextImport                                        string
	importCost                                           *contextimport.CostEstimate
	advanced, terminal, short                            bool
	goalGiven, limitsGiven                               bool
	prompter                                             initPrompter
	noIdleSpacing                                        bool
	wakeWhenIdle                                         bool
	networkURL                                           string
	noNetworkCheck                                       bool
	laneProgress                                         bool
	laneExtensions                                       int
	laneSlots                                            int
	prBacklogRepo                                        string
	prBacklogMaxOpen                                     int
	prBacklog                                            *initPRBacklog
	idleSpacing                                          initIdleSpacing

	role            string
	report          string
	toolchains      []string
	toolchainsGiven bool
	pathTools       []string
	effort          string
	coordinator     *initCoordinatorProfile

	agentPermissions string
	permissions      *initAgentPermissions
	taskInline       bool
	goalFile         string
	goalText         string
	review           initReview

	configLoop     map[string]any
	configSpacing  bool
	configStandard *config.Routes

	repositoryFlags        repositoryFlags
	repositories           []initRepository
	repositoriesNotCarried string
}

type initFallback struct {
	kind, group, account string
	accountEntry         *accounts.Entry
}

func initLoop(e env, args []string) int {
	return setupLoop(e, args, os.Stdin, exec.LookPath)
}

func setupLoop(e env, args []string, input io.Reader, lookPath func(string) (string, error)) int {
	return setupLoopWithCreation(e, args, input, lookPath, nil)
}
func setupLoopWithCreation(e env, args []string, input io.Reader, lookPath func(string) (string, error), configure func(*initCreation)) int {
	return setupLoopReviewed(e, args, input, lookPath, configure, nil)
}

type initReview func(o initOptions, cfg *config.Config, files map[string][]byte) error

var errInitReviewDeclined = errors.New("the review was not confirmed")

func setupLoopReviewed(e env, args []string, input io.Reader, lookPath func(string) (string, error), configure func(*initCreation), review initReview) int {
	return setupLoopPreset(e, args, input, lookPath, configure, review, nil)
}

func setupLoopPreset(e env, args []string, input io.Reader, lookPath func(string) (string, error), configure func(*initCreation), review initReview, preset func(*initOptions)) int {
	var o initOptions
	if preset != nil {
		preset(&o)
	}
	o.configureCreation = configure
	o.review = review
	var asJSON bool
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.StringVar(&o.name, "name", "", "loop name: lowercase letters, digits, hyphens")
	fs.StringVar(&o.project, "project", "", "existing Git project with a commit (default: current directory)")
	fs.StringVar(&o.succeeds, "succeeds", "", "the configuration of the loop this one continues: it is archived after this loop's first completed check, and this loop takes its display name")
	fs.StringVar(&o.succeedsVia, "succeeds-via", "", "with --succeeds: "+viaFlagHelp)
	fs.StringVar(&o.decisionsPath, "decisions-record", "", "the loop's decisions record: a private file outside any repository where the agent keeps the person's standing decisions; looptender only stats it, never opens it")
	fs.BoolVar(&o.createDecisions, "create-decisions-record", false, "with --decisions-record, create that file empty (mode 0600); refused if it exists or is inside a Git worktree")
	fs.BoolVar(&o.noDecisions, "no-decisions-record", false, "with --succeeds, do not carry over the earlier loop's decisions record")
	fs.StringVar(&o.memoryDirPath, "memory-dir", "", "the loop's private project memory directory outside any repository; looptender only stats it, never opens files inside it")
	fs.BoolVar(&o.noMemoryDir, "no-memory-dir", false, "do not automatically bind a registered Cortex project memory directory or carry over a predecessor loop's project memory directory")
	fs.BoolVar(&o.acceptPredecessorHold, "accept-predecessor-hold", false, "with --succeeds: a person continues a held loop despite its succession hold, after reading why; only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker")
	fs.StringVar(&o.displayName, "display-name", "", "the readable name every list shows for this line of work (default: the BB thread's title at the first check, else --name); one line up to 80 characters")
	fs.StringVar(&o.directory, "directory", "", "new private setup directory outside any checkout")
	fs.StringVar(&o.memoryWork, "memory-work", "", "absolute WORK resource reference; setup does not read or create it")
	fs.StringVar(&o.memoryID, "memory-work-id", "", "declared WORK identity for later manual inspection")
	fs.StringVar(&o.memoryPrevious, "memory-previous", "", "optional absolute checkpoint reference")
	fs.BoolVar(&o.noMemory, "no-memory", false, "with --succeeds, do not carry over the earlier loop's memory binding")
	fs.StringVar(&o.task, "task", "", "task text (use --task-file to keep it out of shell history)")
	fs.StringVar(&o.contextImport, "context-import", "", "bb: current asks the thread's next full wake to write proposed project memory for the person to review; none does not ask (a person's choice, refused from an agent session)")
	fs.StringVar(&o.agreementPreset, "agreement-preset", "", "the registered Cortex project's working agreement when it has none: standard or local (a person's choice, refused from an agent session)")
	fs.StringVar(&o.agreementGoal, "goal", "", "with --agreement-preset: the project's goal, at most 300 bytes")
	fs.StringVar(&o.agreementDoneWhen, "done-when", "", "with --agreement-preset: how we will know the goal is met, at most 200 bytes")
	fs.BoolVar(&o.withGoal, "with-goal", false, "record a goal referencing the private task snapshot and share its current revision in future prompts")
	fs.StringVar(&o.taskFile, "task-file", "", "import task text once; - reads up to 1 MiB from stdin with --non-interactive")
	fs.StringVar(&o.goalFile, "goal-file", "", "with --non-interactive: record a goal that refers to this text file where it is, instead of importing a copy; the agent is told to read it at the start of every turn, so a saved edit reaches its next turn")
	fs.DurationVar(&o.noProgressTimeout, "no-progress-timeout", 0, "hold after this time without verified Git changes; zero disables")
	fs.Int64Var(&o.maxSends, "max-sends", 0, "total automatic send attempts while this limit is enabled; zero disables")
	fs.StringVar(&o.deadline, "deadline", "", "RFC3339 cutoff for future supervision; does not cancel running turns")
	fs.StringVar(&o.agent, "agent", "", "bb, claude, codex, cursor, antigravity, acp, or sessionpipe (an observed session, never woken unless --wake-when-idle); detects installed CLIs")
	fs.StringVar(&o.grokTransport, "grok-transport", "", "cursor (Grok Build): print runs one agent -p command per turn; acp runs grok agent stdio, which can report a rate limit, hold for permission requests and use fallbacks and --account-dir (experimental: tried once with a real login, on macOS). Default: print when the agent command is on PATH, otherwise acp")
	fs.StringVar(&o.acpCommand, "acp-command", "", "acp: explicit locally installed ACP agent executable name or path (never downloaded or auto-installed)")
	fs.Func("acp-arg", "acp: argument passed to --acp-command; repeatable", func(s string) error {
		o.acpArgs = append(o.acpArgs, s)
		return nil
	})
	fs.StringVar(&o.acpRegistry, "acp-registry", "", "acp: local agent.json or registry.json manifest file path (used with --acp-agent; never fetched over the network)")
	fs.StringVar(&o.acpAgent, "acp-agent", "", "acp: agent ID to select from --acp-registry")
	var spSession, spEventsFile string
	fs.StringVar(&spSession, "session", "", "sessionpipe: the session to observe, as <harness>:<id> (default: the chat's own session, when run in the shell of a Claude Code or Codex chat)")
	fs.StringVar(&spEventsFile, "events-file", "", "sessionpipe: the tier-0 events file sessionpipe writes (default: inside the new setup directory)")
	fs.BoolVar(&o.wakeWhenIdle, wakeWhenIdleFlag, false, "sessionpipe: also wake the session when it is idle, with the text of --task or --task-file and at most --max-sends times; shows what it will send and writes only after you type yes (a person's choice, refused from an agent session)")
	fs.StringVar(&o.thread, "thread", "", "existing BB thread ID; required for bb")
	fs.StringVar(&o.provider, "provider", "", "existing BB thread provider label; required for bb")
	fs.StringVar(&o.account, "account-dir", "", "existing Claude Code or Codex account configuration directory, or with --grok-transport acp a Grok Build home")
	fs.StringVar(&o.accountID, "account", "", "accounts catalog ID of the account you name for the first route (looptender accounts list); fills --account-dir from it and writes account: ID")
	fs.StringVar(&o.group, "group", "", "primary quota pool label (default: the named account's label, else provider)")
	fs.StringVar(&o.model, "model", "", "headless model (default: CLI configuration)")
	fs.StringVar(&o.modelPolicyPath, "model-policy", "", "a file holding the loop's model and effort policy (label, loop, lanes, as loop.model_policy); a route or new-conversation model outside it is refused (default: with --succeeds, the continued loop's policy)")
	fs.BoolVar(&o.noModelPolicy, "no-model-policy", false, "with --succeeds, do not carry over the earlier loop's model policy")
	fs.StringVar(&o.routes, "routes", "", "standard: follow your standard route list for handoffs; own (the default without asking): only --fallback")
	fs.Func("fallback", "ordered headless fallback: ADAPTER[:GROUP][=ACCOUNT_DIR]; repeatable", func(s string) error {
		kindGroup, account, _ := strings.Cut(s, "=")
		kind, group, _ := strings.Cut(kindGroup, ":")
		o.fallbacks = append(o.fallbacks, initFallback{kind: kind, group: group, account: account})
		return nil
	})
	fs.StringVar(&o.newThread.Provider, "new-thread-provider", "", "bb: on a usage limit, start a new conversation on this provider (claude-code or codex) that takes over; none declines it")
	fs.StringVar(&o.newThread.Model, "new-thread-model", "", "bb: the model of that new conversation (required with --new-thread-provider)")
	fs.StringVar(&o.newThread.Reasoning, "new-thread-reasoning", "", "bb: the reasoning level of that new conversation")
	fs.BoolVar(&o.detectTakeover, "detect-takeover", false, "bb, with --non-interactive: ask bb which other provider is usable for a takeover and name it (newThreadOffer in --json); runs bb provider list and models, nothing else")
	fs.StringVar(&o.newThread.Permission, "new-thread-permission-mode", "", "bb: its permission mode: accept-edits (default), auto or full")
	fs.Var(&o.repositoryFlags, "repository", "a Git repository this loop tracks for progress, repeatable (default: the project, or with --succeeds the repositories the continued loop tracked)")
	fs.DurationVar(&o.stall, "stall-after", config.DefaultStallAfter, "time without Git progress before nudging")
	fs.DurationVar(&o.wake, "wake-every", config.DefaultMinWakeInterval, "minimum time since last send before a stall nudge; idle wakes follow check interval")
	fs.DurationVar(&o.backoff, "backoff", config.DefaultBackoff, "delay between error re-prompts")
	fs.DurationVar(&o.interval, "interval", config.DefaultDaemonInterval, "daemon tick interval")
	fs.IntVar(&o.nudges, "max-nudges", config.DefaultMaxNudges, "stall nudges before awaiting a person")
	fs.IntVar(&o.reprompts, "max-reprompts", config.DefaultMaxReprompts, "error re-prompts before awaiting a person")
	fs.IntVar(&o.probeCap, "probe-daily-cap", 2, "scheduled probes per fallback per UTC day; exact/manual probes are additional")
	fs.BoolVar(&o.nonInteractive, "non-interactive", false, "require missing inputs as flags; do not prompt")
	fs.BoolVar(&o.advanced, "advanced", false, "on a terminal, ask every setup question instead of the short four")
	fs.BoolVar(&o.dryRun, "dry-run", false, "preview the resolved setup without writing files")
	fs.BoolVar(&o.noMenu, "no-menu", false, "macOS: do not offer to open the Looptender menu at the end of setup")
	fs.BoolVar(&o.noIdleSpacing, "no-idle-spacing", false, "leave progress.idle_spacing out of the new configuration: an idle session is then woken at every eligible check (setup otherwise writes first 10m, max 50m)")
	fs.StringVar(&o.networkURL, "network-url", "", "the connectivity check asks this http or https address before a wake, instead of the default (loop.network.url); for a machine or network that cannot reach the default, name an address it can reach that answers a GET itself")
	fs.BoolVar(&o.noNetworkCheck, "no-network-check", false, "turn the connectivity check off in the new configuration (loop.network.check: off): wakes are then attempted whatever the network is doing")
	fs.IntVar(&o.laneSlots, "lane-slots", 0, fmt.Sprintf("opt in: how many lanes this coordinator is expected to keep busy, %d to %d (progress.lane_slots); an idle coordinator is told once per change in its working lanes that slots are free, and an ordinary wake says so when no lane has been working for 30 minutes. Neither grants anything. With --succeeds, the continued loop's number is carried unless this is given", decide.MinLaneSlots, decide.MaxLaneSlots))
	fs.StringVar(&o.prBacklogRepo, "pr-backlog-repo", "", "opt in, with --pr-backlog-max-open: the github.com repository, as OWNER/NAME, whose open pull requests this loop limits (pr_backlog.repo). GitHub is read only at an ordinary wake, with the existing gh login")
	fs.IntVar(&o.prBacklogMaxOpen, "pr-backlog-max-open", 0, "opt in, with --pr-backlog-repo: at this many open pull requests, drafts included, an ordinary wake asks the agent to finish existing work before starting more (pr_backlog.max_open). It blocks nothing and grants nothing. With --succeeds, the continued loop's setting is carried unless both are given")
	fs.BoolVar(&o.laneProgress, "lane-progress", false, "opt in: also count a lane starting or finishing a turn as progress for --no-progress-timeout, a bounded number of times without Git progress (progress.lanes; for a coordinator whose lanes do the work; with --succeeds, the continued loop's setting is carried)")
	fs.BoolVar(&o.allowShare, "allow-second-loop", false, "set up this loop even though another enabled loop supervises the same session")
	fs.BoolVar(&o.confirmSecondAccount, "confirm-second-account", false, "confirm configuring more than one subscription account of the same provider (may conflict with provider terms)")
	fs.StringVar(&o.role, "role", "", "task (the default) or coordinator: with a headless --agent claude or codex, coordinator writes the coordinator profile (permissions, commands, writable folders and PATH) from a fixed template; with --agent bb it records the role and name only")
	fs.Func("toolchain", "with --role coordinator: a toolchain the coordinator may run (go, node, cargo, python, or none); repeatable or comma-separated (default: chosen from go.mod, package.json, Cargo.toml and pyproject.toml in the project root)", func(s string) error {
		o.toolchainsGiven = true
		for _, name := range strings.Split(s, ",") {
			o.toolchains = append(o.toolchains, strings.TrimSpace(name))
		}
		return nil
	})
	fs.Func("path-tool", "with --role coordinator and a headless agent: another tool the coordinator needs, by command name or absolute path; its folder goes last on the coordinator's PATH and no permission is added; repeatable", func(s string) error {
		o.pathTools = append(o.pathTools, strings.TrimSpace(s))
		return nil
	})
	fs.StringVar(&o.effort, "effort", "", "with --role coordinator: the route's effort (Claude Code effort, or Codex model_reasoning_effort)")
	fs.StringVar(&o.agentPermissions, "agent-permissions", "", "headless claude or codex: edit writes the settings that let the agent change files in the project and mark this loop complete, nothing else (a person's choice, refused from an agent session); none (the default) writes no permission")
	fs.StringVar(&o.report, "report", "", "telegram: send this loop's reports to the Telegram chat paired on this device; off (the default): no reports")
	fs.BoolVar(&asJSON, "json", false, "print a versioned setup result; requires --non-interactive")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("init: unexpected positional arguments")
		return exitUsage
	}
	if o.advanced && o.nonInteractive {
		e.errf("init: --advanced applies to the questions; --non-interactive asks none")
		return exitUsage
	}
	if problem := grokTransportProblem(&o); problem != "" {
		e.errf("init: %s", problem)
		return exitUsage
	}
	if o.report != "" && o.report != initReportTelegram && o.report != initReportOff {
		e.errf("init: --report is telegram or off")
		return exitUsage
	}
	o.terminal = !o.nonInteractive && initInputIsTerminal(input)
	o.short = o.terminal && !o.advanced && o.succeeds == ""
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if o.wakeWhenIdle && o.agent == config.SessionpipeAdapter {
		if err := wakeSetupInsideAChatProblem(spSession); err != nil {
			e.errf("init: %v", err)
			return exitUsage
		}
	}
	if o.wakeWhenIdle {
		if err := wakeWhenIdleProblem(o, asJSON, visited); err != nil {
			e.errf("init: %v; nothing was written", err)
			return exitUsage
		}
	}
	if (asJSON || o.taskFile == "-") && !o.nonInteractive {
		e.errf("init: --json and stdin task input require --non-interactive")
		return exitUsage
	}
	o.goalGiven = visited["with-goal"]
	if provider := strings.TrimSpace(o.provider); initLooksLikeThread(provider) {
		e.errf("init: --provider: %v; give the thread with --thread; no setup written", initThreadAsProvider(provider))
		return exitUsage
	}
	for _, f := range []string{"stall-after", "wake-every", "backoff", "interval", "max-nudges", "max-reprompts"} {
		o.limitsGiven = o.limitsGiven || visited[f]
	}
	if o.noModelPolicy && (o.succeeds == "" || o.modelPolicyPath != "") {
		e.errf("init: --no-model-policy applies only with --succeeds, and not with --model-policy")
		return exitUsage
	}
	if _, ok := viaOrigin(o.succeedsVia); !ok || (visited["succeeds-via"] && (o.succeeds == "" || o.succeedsVia == "")) {
		e.errf("init: --succeeds-via is %s or %s, and only with --succeeds", viaBBPluginForm, viaBBPlugin)
		return exitUsage
	}
	if visited["succeeds-via"] {
		if why := viaCallerProblem(""); why != "" {
			e.errf("init: --succeeds-via refused: %s; nothing was created", why)
			return exitFailed
		}
		if o.acceptPredecessorHold {
			e.errf("init: %v; nothing was created", errViaOverride)
			return exitFailed
		}
	}
	if err := initGoalFileAdmission(&o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := initMemoryAdmission(&o, visited, runtime.GOOS); err != nil {
		e.errf("init: %v", err)
		return exitUsage
	}
	if err := initPRBacklogAdmission(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := initRoleAdmission(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := initPermissionsAdmission(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if o.agent != "" {
		if err := validateInitACPFlags(o, visited); err != nil {
			e.errf("init: %v; nothing was written", err)
			return exitUsage
		}
	}
	if o.agent == config.SessionpipeAdapter && o.contextImport == initContextImportCurrent {
		e.errf("init: --context-import current: %v; nothing was created", contextimport.ErrNoConversation)
		return exitUsage
	}
	if o.agent == config.SessionpipeAdapter && initAgreementFlagsGiven(visited) {
		e.errf("init: --agreement-preset, --goal and --done-when do not apply to --agent sessionpipe; nothing was created")
		return exitUsage
	}
	if o.agent == config.SessionpipeAdapter && (visited["network-url"] || visited["no-network-check"]) {
		e.errf("init: --network-url and --no-network-check do not apply to --agent sessionpipe, which is sent nothing; nothing was created")
		return exitUsage
	}
	if o.agent == config.SessionpipeAdapter {
		return setupSessionpipe(e, o, spSession, spEventsFile, input, visited, asJSON, lookPath)
	}
	if visited["session"] || visited["events-file"] {
		e.errf("init: --session and --events-file apply only to --agent sessionpipe")
		return exitUsage
	}
	if err := collectInit(e, &o, input, lookPath, visited); err != nil {
		if o.memory != nil {
			err = snapshot.ErrCreation
		}
		e.errf("init: %v", err)
		return exitUsage
	}
	if err := initRoleAdmission(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := initPermissionsAdmission(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := validateInitACPFlags(o, visited); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := initContextImportProblem(o, visited); err != nil {
		e.errf("init: %v; nothing was created", err)
		return exitUsage
	}
	if o.nonInteractive && o.detectTakeover && o.agent == "bb" && !visited["new-thread-provider"] && len(o.fallbacks) == 0 && o.routes != config.RoutesStandard {
		o.offer = detectNewThreadOffer(e.ctx, strings.TrimSpace(o.provider), lookPath)
	}
	if o.taskFile == "-" {
		task, err := readInitTask(e.ctx, input)
		if err != nil {
			e.errf("init: %v", err)
			return exitUsage
		}
		o.task = task
	}
	inheritInitMemory(e, &o, runtime.GOOS)
	files, cfg, err := planInit(e.ctx, &o, lookPath)
	if err != nil {
		e.errf("init: %v", err)
		return exitUsage
	}
	if warning := initPRBacklogWarning(o); warning != "" {
		e.errf("init: warning: %s", warning)
	}
	if problem := initProgramProblem(cfg, o.project, args); problem != "" {
		e.errf("init refused, no setup written: %s", problem)
		return exitFailed
	}
	if warning := initProgramWarning(cfg); warning != "" {
		e.errf("init: warning: %s; service install will refuse it", warning)
	}
	if err := planInitDecisions(e, &o, cfg); err != nil {
		e.errf("init: %v", err)
		return exitUsage
	}
	o.reviewCarry = planReviewLevelCarry(o.succeeds)
	if err := planInitMemoryDir(e, &o, cfg); err != nil {
		e.errf("init: %v", err)
		return exitUsage
	}
	if cfg, err = applyInitCoordinatorProfile(&o, files, cfg, lookPath); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if cfg, err = applyInitAgentPermissions(e, &o, files, cfg); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	if err := planInitAgreement(&o, visited); err != nil {
		e.errf("init: %v; nothing was created", err)
		if errors.Is(err, errAgreementNotPerson) {
			return exitFailed
		}
		return exitUsage
	}
	if err := refuseAgentWritingState(cfg); err != nil {
		e.errf("init: %v; nothing was written", err)
		return exitUsage
	}
	planInitFeedbackRecords(e, &o, cfg)
	others := findOtherLoops(cfg)
	if msg := refuseSecondLoop(cfg, others, "init"); msg != "" && !o.allowShare {
		e.errf("%s", msg)
		if asJSON {
			printSecondLoopRefusal(e, secondLoopConflict(cfg, others))
		}
		return exitFailed
	}
	releasePredecessor, code, refused := initSuccessionGuard(e, o, cfg, asJSON)
	if refused {
		return code
	}
	defer releasePredecessor()
	o.predecessorLocked = o.succeeds != "" && !o.dryRun
	if problem := goalFileReadProblem(o, cfg, runtime.GOOS); problem != "" {
		e.errf("init: %s; no setup written", problem)
		return exitUsage
	}
	for _, w := range sharedLoopWarnings(cfg, others) {
		e.errf("warning: %s", w)
	}
	if w := singleRouteWarning(cfg); w != "" {
		e.errf("warning: %s %s", w, singleRouteFix(cfg, filepath.Join(o.directory, config.FileName)))
	}
	for _, p := range successorPlans(cfg) {
		e.errf("warning: %s", p.Text())
	}
	secondAccountFindings := initSecondSubscriptionAccounts(cfg, o)
	if len(secondAccountFindings) > 0 {
		if o.nonInteractive && !o.dryRun && !o.confirmSecondAccount {
			e.errf("init: %s; nothing was written", secondAccountRefusalText(secondAccountFindings))
			return exitUsage
		}
		e.errf("warning: %s", secondAccountWarningText(secondAccountFindings))
	}
	if o.agent == "bb" && o.nonInteractive && o.contextImport == initContextImportCurrent {
		cost := initImportCost(e.ctx, cfg.Loop.BB.Thread, lookPath)
		o.importCost = &cost
	}
	var goal *control.Goal
	if asJSON {
		if err := e.ctx.Err(); err != nil {
			e.errf("init: %v", err)
			return exitFailed
		}
		if !o.dryRun {
			if o.review != nil {
				if err := o.review(o, cfg, files); err != nil {
					if !errors.Is(err, errInitReviewDeclined) {
						e.errf("init: %v; nothing was written", err)
					}
					return exitFailed
				}
				if err := e.ctx.Err(); err != nil {
					e.errf("init: %v", err)
					return exitFailed
				}
			}
			if goal, err = writeSelectedInit(o, files, setupGoalSpec(o)); err != nil {
				e.errf("init: %v", err)
				return exitFailed
			}
			initRecordNames(e, o, filepath.Join(o.directory, config.FileName), e.stderr)
			initRecordRegistration(e, filepath.Join(o.directory, config.FileName))
			initRecordDecisions(e, o, cfg.Loop.StateDir, e.stderr)
			initRecordReviewLevel(e, o, cfg.Loop.StateDir)
			initRecordMemoryDir(e, o, cfg.Loop.StateDir, e.stderr)
			initRecordFeedbackRecords(e, o, cfg.Loop.StateDir, e.stderr)
			initRecordContextImport(e, o, filepath.Join(o.directory, config.FileName), e.stderr)
			initRecordCoordinatorBriefs(o, e.stderr)
			initRecordAgreement(e, o, e.stderr)
			warnInitNetworkCheck(e, initNetworkCheck(e.ctx, cfg.Loop, filepath.Join(o.directory, config.FileName)))
		}
		return printInitJSON(e, o, cfg, goal)
	}
	printInitSummary(e.stdout, o, filepath.Join(o.directory, config.FileName))
	fmt.Fprintf(e.stdout, "Loop: %s\nTarget: %s\nProvider: %s; quota group: %s\nProject: %s\nConfiguration: %s\nState: %s\n", o.name, cfg.Loop.Agent.Describe(), cfg.Loop.Provider, cfg.Loop.Group, o.project, filepath.Join(o.directory, config.FileName), cfg.Loop.StateDir)
	if o.displayName != "" {
		fmt.Fprintf(e.stdout, "Display name: %s\n", o.displayName)
	}
	for _, r := range o.repositories {
		where := "inside the project"
		if !r.InProject {
			where = "outside the project"
		}
		fmt.Fprintf(e.stdout, "Tracks: %s (%s; %s)\n", r.Path, where, map[string]string{"flag": "chosen with --repository", "predecessor": "tracked by the loop this one continues", "project": "the project"}[r.From])
	}
	if o.repositoriesNotCarried != "" {
		fmt.Fprintf(e.stdout, "Not carried: %s\n", o.repositoriesNotCarried)
	}
	fmt.Fprintln(e.stdout, initBindingNotice(o))
	if o.agent == "cursor" {
		fmt.Fprintln(e.stdout, initGrokNotice(o.grokTransport))
	}
	if o.agent == "antigravity" {
		fmt.Fprintln(e.stdout, initAntigravityNotice)
	}
	if o.agent == "acp" {
		fmt.Fprintln(e.stdout, initACPNotice)
	}
	printInitAccount(e.stdout, cfg.Loop.Agent)
	fmt.Fprintf(e.stdout, "Limits: stall nudge spacing >= %s; stall %s; %d nudges; %d error re-prompts with %s backoff; check every %s\n", o.wake, o.stall, o.nudges, o.reprompts, o.backoff, o.interval)
	fmt.Fprintln(e.stdout, o.idleSpacing.Text)
	if line := setupNetworkCheckLine(o.networkURL, o.noNetworkCheck); line != "" {
		fmt.Fprintln(e.stdout, line)
	}
	if o.noProgressTimeout > 0 {
		fmt.Fprintf(e.stdout, "No-progress timeout: %s without verified Git changes (includes downtime; resume does not reset)\n", o.noProgressTimeout)
	}
	if o.laneSlots > 0 {
		fmt.Fprintf(e.stdout, "Lane slots: %d; an idle coordinator with fewer lanes working is told once per change in its working lanes, and in an ordinary wake when none has been working for 30 minutes\n", o.laneSlots)
	}
	printInitPRBacklog(e.stdout, o.prBacklog)
	if o.laneProgress {
		fmt.Fprintf(e.stdout, "Lane progress: on; a lane starting or finishing a turn extends the no-progress timeout, at most %d time(s) without Git progress\n", config.Progress{Lanes: true, LaneExtensions: o.laneExtensions}.LaneExtensionsAllowed())
	}
	if o.maxSends > 0 {
		fmt.Fprintf(e.stdout, "Send limit: %d total attempts (failed attempts count; resume does not reset)\n", o.maxSends)
	}
	if o.deadline != "" {
		fmt.Fprintf(e.stdout, "Deadline: %s (next check holds supervision; running turns are not cancelled)\n", o.deadline)
	}
	if cfg.Loop.FollowsStandard() {
		applies := candidateIDs(cfg.FallbackSet)
		fmt.Fprintf(e.stdout, "Routes: follows your standard route list; %d apply to this loop: %s. Changes to the list reach the loop at its next check.\n", len(applies), idList(applies))
		for _, s := range cfg.RouteList.Skipped {
			fmt.Fprintf(e.stdout, "  not used here: %s (%s)\n", s.ID, s.Reason)
		}
		fmt.Fprintln(e.stdout, "After enable: rate-limit handoffs only, exact probe required; probes follow the standard list's policy. Switch-back is off.")
	} else if cfg.FallbackSet == nil {
		fmt.Fprintln(e.stdout, "Fallbacks: none; automatic handoffs disabled.")
	} else {
		for i, c := range cfg.FallbackSet.Candidates {
			fmt.Fprintf(e.stdout, "Fallback %d: %s; quota group: %s\n", i+1, c.Agent.Describe(), c.Group)
			printInitAccount(e.stdout, c.Agent)
			if isNewThreadCandidate(c) {
				printNewThreadPlan(e.stdout, cfg.Loop.Provider, c, initNewThreadOff)
				fmt.Fprintln(e.stdout, takeoverReadiness(cfg, c.Provider, c.Group, time.Now()))
			}
		}
		fmt.Fprintf(e.stdout, "After enable: rate-limit handoffs only, exact probe required; scheduled probes every 12h, cap %d per fallback per UTC day. Exact/manual probes are additional model calls. Switch-back is off.\n", o.probeCap)
	}
	if o.offer != nil {
		fmt.Fprintf(e.stdout, "Takeover: not set up. %s is usable for a new conversation that would take over on a usage limit; add --new-thread-provider %s --new-thread-model %s to set it up, or --new-thread-provider none to say no.\n", o.offer.Provider, o.offer.Provider, o.offer.Model)
	}
	printInitAgentPermissions(e.stdout, o, cfg)
	for _, notice := range initHeadlessNotices(o, cfg.Loop.Agent) {
		fmt.Fprintln(e.stdout, "Permissions: "+notice)
	}
	if notice := initBBCompletionNotice(e.ctx, cfg.Loop.Agent, cfg.Loop.StateDir, o.nonInteractive); notice != "" {
		fmt.Fprintln(e.stdout, "Completion: "+notice)
	}
	if o.memory == nil {
		fmt.Fprintln(e.stdout, "Setup leaves supervision disabled. No agents, probes, logins, or schedulers are started. Existing provider permissions are inherited; account identity and access have not been verified.")
	} else {
		fmt.Fprintln(e.stdout, "This invocation does not enable or start supervision. Existing provider permissions are inherited; account identity and access have not been verified.")
	}
	if !o.short || o.memory != nil {
		printInitMemory(e.stdout, o)
	}
	if o.succeeds != "" {
		fmt.Fprintln(e.stdout, successionFreshText)
	}
	printInitDecisions(e.stdout, o)
	printReviewLevelCarry(e.stdout, o.reviewCarry)
	printInitMemoryDir(e.stdout, o)
	printRequestFolderSetup(e.stdout, cfg)
	for _, p := range agentReachProblems(e.ctx, cfg) {
		fmt.Fprintf(e.stdout, "Sandbox: %s. %s.\n", p.Text, p.Fix)
	}
	printInitAgreement(e.stdout, o)
	if o.importCost != nil {
		fmt.Fprintf(e.stdout, "Context import cost: %s\n", o.importCost.Text)
	}
	printInitModelPolicy(e.stdout, cfg, o)
	printInitRouteProfile(e.stdout, cfg, o)
	printInitCoordinatorProfile(e.stdout, o)
	printInitReport(e.stdout, o)
	if o.short {
		printShortInitDefaults(e.stdout, o)
	}
	if o.dryRun {
		fmt.Fprintln(e.stdout, "Dry run: no files written.")
		return exitOK
	}
	if len(secondAccountFindings) > 0 && !o.nonInteractive && !o.confirmSecondAccount {
		fmt.Fprintln(e.stdout, secondAccountWarningText(secondAccountFindings))
		choice, err := o.prompter.ask(secondAccountPromptLabel, "no")
		if err != nil {
			e.errf("init: %v; nothing was written", err)
			return exitUsage
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "yes", "y":
		case "no", "n":
			fmt.Fprintln(e.stdout, "Cancelled: nothing written.")
			return exitOK
		default:
			e.errf("init: confirmation choice must be yes or no; nothing was written")
			return exitUsage
		}
	}
	if o.short {
		create, err := confirmShortInit(e, o.prompter, o.name)
		if err != nil {
			e.errf("init: %v", err)
			return exitFailed
		}
		if !create {
			fmt.Fprintln(e.stdout, "Cancelled: the answer was not the loop's name. Nothing written, so there is no doctor or start command to run.")
			return exitFailed
		}
	}
	if err := e.ctx.Err(); err != nil {
		e.errf("init: %v", err)
		return exitFailed
	}
	if goal, err = writeSelectedInit(o, files, setupGoalSpec(o)); err != nil {
		e.errf("init: %v", err)
		return exitFailed
	}
	cfgPath := filepath.Join(o.directory, config.FileName)
	initRecordNames(e, o, cfgPath, e.stdout)
	initRecordRegistration(e, cfgPath)
	initRecordDecisions(e, o, cfg.Loop.StateDir, e.stdout)
	initRecordReviewLevel(e, o, cfg.Loop.StateDir)
	initRecordMemoryDir(e, o, cfg.Loop.StateDir, e.stdout)
	initRecordFeedbackRecords(e, o, cfg.Loop.StateDir, e.stdout)
	initRecordContextImport(e, o, cfgPath, e.stdout)
	initRecordCoordinatorBriefs(o, e.stdout)
	initRecordAgreement(e, o, e.stdout)
	if goal != nil {
		printGoal(e, goal.Summary(), false)
	}
	sh := currentShell(lookPath)
	printInitStep(e.stdout, "Created private setup. Review the task and configuration, then run diagnostics:", sh.command(cfgPath, "doctor"))
	printInitStep(e.stdout, "Then explicitly start supervision:", sh.command(cfgPath, "start", "--foreground"))
	fmt.Fprintln(e.stdout, "Or choose --background to keep the daemon running after this terminal closes. Start validates local setup and enables the loop; existing holds remain. No service is installed.")
	if svc := serviceInstallCommand(cfgPath); svc != nil {
		printInitStep(e.stdout, "Or, instead of start, keep checks running across restarts with a service the operating system restarts, the recommended way (see Services in the looptender documentation). A service does not enable the loop, so enable it first:",
			sh.command(cfgPath, "enable"), sh.command(cfgPath, "service", "install"))
	}
	warnInitNetworkCheck(e, initNetworkCheck(e.ctx, cfg.Loop, cfgPath))
	initMenuOpen(e, o)
	initMenuLogin(e, o)
	return exitOK
}

const initGitRemedyText = `choose a Git checkout with at least one commit (in a new repository: git init, then git commit --allow-empty -m "Initial commit")`

const initGitRemedy = initGitRemedyText + "; no setup written"

func collectInit(e env, o *initOptions, input io.Reader, lookPath func(string) (string, error), visited map[string]bool) error {
	if o.task != "" && o.taskFile != "" {
		return errors.New("choose --task or --task-file, not both")
	}
	if o.nonInteractive {
		if o.name == "" || o.agent == "" || (o.task == "" && o.taskFile == "" && o.goalFile == "" && o.goalText == "") {
			return errors.New("--non-interactive requires --name, --agent, and --task, --task-file or --goal-file")
		}
		return nil
	}
	p := initPrompter{e: e, r: bufio.NewReader(input), terminal: o.terminal}
	if f, ok := input.(*os.File); ok && o.terminal {
		p.tty = f
	}
	o.prompter = p
	ask := p.ask
	str := func(flag, label string, value *string, def string) error {
		if visited[flag] {
			return nil
		}
		s, err := ask(label, def)
		*value = s
		return err
	}
	var installed []string
	for _, a := range []string{"codex", "claude", "bb", "cursor", "antigravity"} {
		if _, err := lookPath(initCLIName(a)); err == nil || a == "cursor" && initFound(grokProgram, lookPath) {
			installed = append(installed, a)
		}
	}
	fmt.Fprintf(e.stdout, "Detected CLIs: %s\n", strings.Join(installed, ", "))
	_, missing := lookPath(config.SessionpipeAdapter)
	if missing == nil && !visited["agent"] {
		fmt.Fprintln(e.stdout, "sessionpipe is installed too: to watch a session you already have open, run init --agent sessionpipe instead.")
	}
	if len(installed) == 0 {
		if missing == nil {
			return errors.New("no agent CLI that looptender can start was found on PATH; to watch a session sessionpipe reports, run init --agent sessionpipe")
		}
		return errors.New("no supported CLI found on PATH (codex, claude, bb, Grok Build (formerly Cursor) CLI agent or grok, or Antigravity CLI agy)")
	}
	if o.short {
		return collectShortInit(e, o, p, installed, lookPath, visited)
	}
	checked := func(flag, label string, value *string, def string, check func(string) error) error {
		if visited[flag] {
			return nil
		}
		s, err := p.valid(label, def, false, check)
		*value = s
		return err
	}
	if err := checked("name", "Loop name", &o.name, "my-loop", initNameProblem); err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := checked("project", "Project directory", &o.project, cwd, initProjectProblem(e.ctx)); err != nil {
		return err
	}
	if o.task == "" && o.taskFile == "" {
		if o.taskFile, err = ask("Task file (blank to enter a task)", ""); err != nil {
			return err
		}
		if o.taskFile == "" {
			if o.task, err = p.valid("Task and completion criteria", "", true, initTaskProblem); err != nil {
				return err
			}
		}
	}
	if !visited["with-goal"] {
		choice, err := ask("Record a goal and share its current revision with the agent? (yes/no)", "yes")
		if err != nil {
			return err
		}
		switch strings.ToLower(choice) {
		case "yes", "y":
			o.withGoal = true
		case "no", "n":
			o.withGoal = false
		default:
			return errors.New("goal choice must be yes or no")
		}
	}
	if !visited["agent"] && o.terminal {
		if o.agent, err = p.agent(installed); err != nil {
			return err
		}
	} else if err := checked("agent", "Agent", &o.agent, installed[0], initAgentProblem(installed)); err != nil {
		return err
	}
	if o.agent == "bb" {
		if err := checked("thread", "Existing BB thread ID (bb status in that thread shows it)", &o.thread, "", initRequired("enter the thread ID; bb status in that thread shows it")); err != nil {
			return err
		}
		if err := collectFullProvider(e, o, p, lookPath, visited); err != nil {
			return err
		}
		if !visited["account"] {
			entry, _, err := initPickAccount(e.stdout, ask, "bb", o.provider, false)
			if err != nil {
				return err
			}
			o.accountEntry = entry
		}
	} else {
		switch o.agent {
		case "cursor":
			if err := askGrokTransport(e.stdout, o, p, lookPath, visited); err != nil {
				return err
			}
		case "antigravity":
			fmt.Fprintln(e.stdout, "Antigravity uses the agy CLI over ACP and inherits its existing login. Separate account directories are unsupported. Fallbacks are added after setup and need a model: pass --model to init, then use looptender fallbacks add.")
		default:
			if !visited["account"] && !visited["account-dir"] {
				entry, dir, err := initPickAccount(e.stdout, ask, o.agent, "", true)
				if err != nil {
					return err
				}
				o.accountEntry, o.account = entry, dir
			}
		}
		if o.agent != "antigravity" {
			if err := str("model", "Model (blank inherits CLI configuration)", &o.model, ""); err != nil {
				return err
			}
		}
	}
	provider := o.provider
	if o.agent == "claude" {
		provider = "claude-code"
	} else if o.agent == "codex" || o.agent == "cursor" || o.agent == "antigravity" {
		provider = o.agent
	}
	groupDef := provider
	if o.accountEntry != nil {
		if g := setupGroupFromLabel(o.accountEntry.Label); g != "" {
			groupDef = g
		}
	}
	if err := str("group", "Primary quota pool label", &o.group, groupDef); err != nil {
		return err
	}
	if !visited["model-policy"] && !visited["no-model-policy"] && o.succeeds == "" {
		path, err := ask("Model and effort policy file (label, loop, lanes as loop.model_policy; blank for none)", "")
		if err != nil {
			return err
		}
		if path != "" {
			if _, err := readModelPolicyFile(path); err != nil {
				return err
			}
			o.modelPolicyPath = path
		}
	}
	if !visited["routes"] && !visited["fallback"] && initCanFollow(o.agent) {
		if applies, total := initStandardOffer(o, lookPath); applies > 0 {
			verb := "apply"
			if applies == 1 {
				verb = "applies"
			}
			choice, err := ask(fmt.Sprintf("Follow your standard route list for handoffs? %d of its %d switched-on routes %s to this loop. (yes/no)", applies, total, verb), "yes")
			if err != nil {
				return err
			}
			switch strings.ToLower(choice) {
			case "yes", "y":
				o.routes = config.RoutesStandard
			case "no", "n":
				o.routes = "own"
			default:
				return errors.New("route list choice must be yes or no")
			}
		}
	}
	if o.agent == "bb" && !visited["new-thread-provider"] && !visited["fallback"] && o.routes != config.RoutesStandard {
		if offer := detectNewThreadOffer(e.ctx, o.provider, lookPath); offer != nil {
			printNewThreadPlan(e.stdout, o.provider, offerCandidate(*offer, o.newThread.Permission), initNewThreadOff)
			fmt.Fprintln(e.stdout, takeoverReadiness(nil, offer.Provider, offer.Provider, time.Now()))
			choice, err := ask(fmt.Sprintf("On a usage limit, start a new conversation on %s that takes over this loop, with its child lanes? (yes/no)", offer.Provider), "yes")
			if err != nil {
				return err
			}
			switch strings.ToLower(choice) {
			case "yes", "y":
				o.newThread.Provider = offer.Provider
				if o.newThread.Model, err = ask("Model of that new conversation", offer.Model); err != nil {
					return err
				}
			case "no", "n":
				o.newThread.Provider = "none"
			default:
				return errors.New("takeover choice must be yes or no")
			}
		}
	}
	if !visited["fallback"] && (o.agent != "cursor" || o.grokTransport == config.CursorTransportACP) && o.agent != "antigravity" && o.routes != config.RoutesStandard && (o.newThread.Provider == "" || o.newThread.Provider == "none") {
		fmt.Fprint(e.stdout, "Optional fallbacks use existing logins. Use the same quota label for accounts sharing limits. Blank keeps a single agent.")
		if o.agent != "cursor" {
			fmt.Fprint(e.stdout, " To add a second model on the same login, finish setup, then run looptender fallbacks add with --model and a --group of its own.")
		}
		fmt.Fprintln(e.stdout)
		for {
			a, err := ask("Next fallback agent (claude/codex, blank to finish)", "")
			if err != nil {
				return err
			}
			if a == "" {
				break
			}
			entry, account, err := initPickAccount(e.stdout, ask, a, "", true)
			if err != nil {
				return err
			}
			pool := a
			if a == "claude" {
				pool = "claude-code"
			}
			if entry != nil {
				if g := setupGroupFromLabel(entry.Label); g != "" {
					pool = g
				}
			}
			group, err := ask("Fallback quota pool label", pool)
			if err != nil {
				return err
			}
			o.fallbacks = append(o.fallbacks, initFallback{a, group, account, entry})
		}
	}
	for _, q := range []struct {
		flag, label string
		value       *time.Duration
	}{
		{"wake-every", "Minimum time since last send before a stall nudge", &o.wake}, {"stall-after", "Stall time before nudging", &o.stall}, {"backoff", "Error re-prompt delay", &o.backoff}, {"interval", "Check interval", &o.interval},
	} {
		if visited[q.flag] {
			continue
		}
		s, err := ask(q.label, q.value.String())
		if err != nil {
			return err
		}
		v, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("%s: %w", q.flag, err)
		}
		*q.value = v
	}
	for _, q := range []struct {
		flag, label string
		value       *int
	}{
		{"max-nudges", "Maximum stall nudges", &o.nudges}, {"max-reprompts", "Maximum error re-prompts", &o.reprompts}, {"probe-daily-cap", "Scheduled probes per fallback per UTC day", &o.probeCap},
	} {
		if visited[q.flag] || (q.flag == "probe-daily-cap" && len(o.fallbacks) == 0) {
			continue
		}
		s, err := ask(q.label, fmt.Sprint(*q.value))
		if err != nil {
			return err
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("%s: expected an integer", q.flag)
		}
		*q.value = v
	}
	if err := askInitPRBacklog(e, o, p, visited); err != nil {
		return err
	}
	if err := str("directory", "New private setup directory (blank uses user configuration directory)", &o.directory, ""); err != nil {
		return err
	}
	return initAskContextImport(e.ctx, o, lookPath, visited, ask, e.stdout)
}

func planInit(ctx context.Context, o *initOptions, lookPath func(string) (string, error)) (map[string][]byte, *config.Config, error) {
	fail := func(err error) (map[string][]byte, *config.Config, error) {
		if o.memory != nil {
			return nil, nil, snapshot.ErrCreation
		}
		return nil, nil, err
	}
	var err error
	chooseGrokTransport(o, lookPath)
	if o.agent == "cursor" && o.grokTransport != config.CursorTransportACP && len(o.fallbacks) > 0 {
		return fail(errors.New("Grok Build in print mode cannot have --fallback; add --grok-transport acp to use fallbacks (docs/cursor.md#the-acp-transport)"))
	}
	if o.agent == "antigravity" && len(o.fallbacks) > 0 {
		return fail(errors.New("antigravity does not support --fallback in init; set up the loop, then add fallbacks with fallbacks add (antigravity.model must be set)"))
	}
	if o.project == "" {
		o.project, err = os.Getwd()
		if err != nil {
			return fail(err)
		}
	}
	o.project, err = existingDirectory(o.project)
	if err != nil {
		return fail(fmt.Errorf("project: %w", err))
	}
	if _, err := state.FingerprintContext(ctx, []string{o.project}); err != nil {
		return fail(fmt.Errorf("project needs readable Git worktree metadata and an initial commit: %w; %s", err, initGitRemedy))
	}
	if o.laneSlots == 0 {
		o.laneSlots = predecessorLaneSlots(o.succeeds)
	}
	if o.laneSlots != 0 && (o.laneSlots < decide.MinLaneSlots || o.laneSlots > decide.MaxLaneSlots) {
		return fail(fmt.Errorf("--lane-slots must be from %d to %d", decide.MinLaneSlots, decide.MaxLaneSlots))
	}
	if o.prBacklog, err = planInitPRBacklog(*o); err != nil {
		return fail(err)
	}
	if lanes, extensions, ok := predecessorLaneProgress(o.succeeds); ok && lanes {
		o.laneProgress, o.laneExtensions = true, extensions
	}
	inherited, notCarried := predecessorRepositories(o.succeeds)
	if len(o.repositoryFlags) == 0 {
		o.repositoriesNotCarried = notCarried
	}
	o.repositories, err = chooseInitRepositories(o.project, o.repositoryFlags, inherited, existingDirectory)
	if err != nil {
		return fail(err)
	}
	for _, r := range o.repositories {
		if _, err := state.FingerprintContext(ctx, []string{r.Path}); err != nil {
			return fail(fmt.Errorf("repository %s needs readable Git worktree metadata and an initial commit: %w; %s", r.Path, err, initGitRemedy))
		}
	}
	if o.taskFile != "" && o.taskFile != "-" {
		b, err := readSetupTask(o.taskFile)
		if err != nil {
			return fail(err)
		}
		o.task = string(b)
	}
	if o.goalFile != "" {
		if o.goalFile, err = admitGoalFile(o.goalFile); err != nil {
			return fail(err)
		}
	} else if o.goalText != "" {
		if len(o.goalText) > goaltext.MaxBytes || !utf8.ValidString(o.goalText) || strings.TrimSpace(o.goalText) == "" {
			return fail(errors.New("the goal's text must be UTF-8 text of at most 64 KiB and not empty; no setup written"))
		}
	} else if initTaskProblem(o.task) != nil {
		return fail(fmt.Errorf("%w; no setup written", errInitTaskEmpty))
	}
	if err := initNameProblem(o.name); err != nil {
		return fail(err)
	}
	if o.displayName != "" {
		o.displayName = state.CleanDisplayName(o.displayName)
		if o.displayName == "" {
			return fail(errors.New("display-name must contain printable characters"))
		}
	}
	if o.directory == "" {
		o.directory, err = userdir.Config("loops", o.name)
		if err != nil {
			return fail(err)
		}
	}
	if o.memory != nil {
		o.memoryOriginal = o.directory
		o.directory, _, _, err = initCreationPath(o.directory)
	} else {
		o.directory, err = canonicalFuturePath(o.directory)
	}
	if err != nil {
		return fail(err)
	}
	if _, err := os.Lstat(o.directory); !errors.Is(err, os.ErrNotExist) {
		return fail(fmt.Errorf("setup directory must be new: %s", o.directory))
	}
	if pathWithin(o.project, o.directory) {
		return fail(errors.New("setup directory must be outside the project"))
	}
	for p := filepath.Dir(o.directory); ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
			return fail(errors.New("setup directory must be outside every Git checkout"))
		} else if !errors.Is(err, os.ErrNotExist) {
			return fail(err)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	network, err := setupNetworkCheck(o.networkURL, o.noNetworkCheck)
	if err != nil {
		return fail(err)
	}
	if o.stall < time.Minute || o.wake < time.Minute || o.interval < 10*time.Second || o.backoff <= 0 {
		return fail(errors.New("stall-after and wake-every must be at least 1m, interval at least 10s, and backoff positive"))
	}
	if o.nudges < 1 || o.reprompts < 1 || o.probeCap < 1 {
		return fail(errors.New("max-nudges, max-reprompts, and probe-daily-cap must be positive"))
	}
	if o.accountEntry == nil && strings.TrimSpace(o.accountID) != "" {
		entry, err := setupAccountEntry(o.accountID)
		if err != nil {
			return fail(err)
		}
		o.accountEntry = entry
	}
	if o.agent == "claude" || o.agent == "codex" {
		o.account = setupAccountDir(o.accountEntry, o.account)
	}
	if strings.TrimSpace(o.group) == "" && o.accountEntry != nil {
		o.group = setupGroupFromLabel(o.accountEntry.Label)
	}
	var primary config.Agent
	if o.agent == "acp" {
		primary, err = initACPAgent(*o, lookPath)
	} else if o.agent == "cursor" && o.grokTransport == config.CursorTransportACP {
		primary, err = initGrokACPAgent(*o, lookPath)
	} else {
		primary, err = initAgent(o.agent, o.account, o.group, o.model, o.project, lookPath)
	}
	if err != nil {
		return fail(err)
	}
	if o.agent == "bb" {
		o.thread, o.provider = strings.TrimSpace(o.thread), strings.TrimSpace(o.provider)
		if o.thread == "" || o.provider == "" {
			return fail(errors.New("bb needs an existing thread ID (--thread; bb status in that thread shows it) and its provider label (--provider, for example claude-code or codex); init does not create or move threads, and no setup was written"))
		}
		if o.model != "" || o.account != "" {
			return fail(errors.New("bb uses the existing thread's model and login; --model and --account-dir are headless-only"))
		}
		primary.BB.Thread, primary.Provider = o.thread, o.provider
		if primary.Group == "" {
			primary.Group = o.provider
		}
	} else if o.thread != "" || o.provider != "" {
		return fail(errors.New("--thread and --provider are only used with bb"))
	}
	if err := setupCheckAccount(&primary, o.accountEntry); err != nil {
		return fail(err)
	}
	var standard *config.Routes
	switch o.routes {
	case "", "own":
	case config.RoutesStandard:
		if len(o.fallbacks) > 0 {
			return fail(errors.New("--routes standard and --fallback exclude each other: a loop follows the standard list or has its own"))
		}
		if !initCanFollow(o.agent) {
			return fail(errors.New("--routes standard covers bb, claude and codex loops"))
		}
		path, err := config.StandardRoutesPath()
		if err == nil {
			standard, err = config.LoadRoutes(path)
		}
		if err != nil {
			code := config.RoutesProblem(err)
			if code == "" {
				return fail(errors.New("--routes standard: no standard route list has been written yet; add a route first with looptender routes add"))
			}
			return fail(fmt.Errorf("--routes standard: the standard route list cannot be used (%s): %s", code, routesProblemText(code)))
		}
		if len(standard.Routes) == 0 {
			return fail(errors.New("--routes standard: the standard route list has no routes yet; add one first with looptender routes add"))
		}
	default:
		return fail(errors.New("--routes is standard or own"))
	}
	if err := o.carryRouteProfile(standard); err != nil {
		return fail(err)
	}
	fallbacks := config.Fallbacks{Version: 1, Redundancy: config.Redundancy{MinHealthy: 1, Span: "group"}, Probe: config.ProbePolicy{Every: config.Duration{Duration: 12 * time.Hour}, TTL: config.Duration{Duration: 24 * time.Hour}, DailyCap: o.probeCap}}
	groups := map[string]bool{primary.Group: true}
	for i, spec := range o.fallbacks {
		if spec.kind != "claude" && spec.kind != "codex" {
			return fail(errors.New("fallback must be claude or codex, optionally :GROUP=ACCOUNT_DIR"))
		}
		a, err := initAgent(spec.kind, spec.account, spec.group, "", o.project, lookPath)
		if err != nil {
			return fail(err)
		}
		if err := setupCheckAccount(&a, spec.accountEntry); err != nil {
			return fail(fmt.Errorf("fallback %d: %w", i+1, err))
		}
		if groups[a.Group] {
			return fail(fmt.Errorf("fallback %d shares quota group %q with an earlier target; choose an independent account and label, or omit it. For a second model on the same login that has a limit of its own, finish setup, then run looptender fallbacks add with --model and a new --group", i+1, a.Group))
		}
		groups[a.Group] = true
		fallbacks.Candidates = append(fallbacks.Candidates, config.Candidate{ID: fmt.Sprintf("fallback-%d", i+1), Agent: a, Probe: config.Probe{Kind: spec.kind}})
	}
	if p := o.newThread.Provider; p != "" && p != "none" {
		switch {
		case o.agent != "bb":
			return fail(errors.New("--new-thread-provider is for bb loops: a takeover starts a new BB conversation"))
		case len(o.fallbacks) > 0:
			return fail(errors.New("--new-thread-provider and --fallback exclude each other"))
		case o.routes == config.RoutesStandard:
			return fail(errors.New("--new-thread-provider and --routes standard exclude each other: a loop follows the standard list or has its own"))
		}
		if err := validNewThreadChoice(o.newThread, primary.Provider); err != nil {
			return fail(err)
		}
		c, err := newThreadCandidate(o.newThread, primary.BB.CLI, lookPath)
		if err != nil {
			return fail(err)
		}
		fallbacks.Candidates = append(fallbacks.Candidates, c)
	} else if o.newThread.Model != "" || o.newThread.Reasoning != "" || o.newThread.Permission != "" {
		return fail(errors.New("--new-thread-model, --new-thread-reasoning and --new-thread-permission-mode need --new-thread-provider"))
	}
	var spacing *config.IdleSpacing
	spacing, o.idleSpacing = setupIdleSpacing(o.noIdleSpacing, false)
	loop := map[string]any{"name": o.name, "state_dir": filepath.Join(o.directory, "state"), "adapter": primary.Adapter, "provider": primary.Provider, "group": primary.Group, "prompt_file": "prompt.md",
		"progress": config.Progress{Repositories: repositoryPaths(o.repositories), StallAfter: config.Duration{Duration: o.stall}, MinWakeInterval: config.Duration{Duration: o.wake}, MaxNudges: o.nudges, IdleSpacing: spacing, Lanes: o.laneProgress, LaneExtensions: o.laneExtensions, LaneSlots: o.laneSlots},
		"errors":   map[string]any{"max_reprompts": o.reprompts, "backoff": o.backoff.String(), "failover_on": []string{}}, "daemon": config.Daemon{Interval: config.Duration{Duration: o.interval}}}
	if primary.Account != "" {
		loop["account"] = primary.Account
	}
	if o.prBacklog != nil {
		loop["pr_backlog"] = o.prBacklog.policy
	}
	if network != nil {
		loop["network"] = network
	}
	if o.report == initReportTelegram {
		loop["report"] = map[string]any{"format": "telegram"}
	}
	if o.deadline != "" || o.maxSends != 0 || o.noProgressTimeout != 0 {
		loop["limits"] = config.Limits{Deadline: o.deadline, MaxSends: o.maxSends, NoProgressTimeout: config.Duration{Duration: o.noProgressTimeout}}
	}
	switch {
	case primary.BB != nil:
		loop["bb"] = primary.BB
	case primary.Claude != nil:
		loop["claude"] = primary.Claude
	case primary.Codex != nil:
		loop["codex"] = primary.Codex
	case primary.Cursor != nil:
		loop["cursor"] = primary.Cursor
	case primary.Antigravity != nil:
		loop["antigravity"] = primary.Antigravity
	case primary.ACP != nil:
		loop["acp"] = primary.ACP
	}
	files := map[string][]byte{}
	if len(fallbacks.Candidates) > 0 {
		loop["fallbacks"] = "fallbacks.yaml"
		loop["errors"].(map[string]any)["failover_on"] = []string{"rate_limit"}
		b, err := yaml.Marshal(fallbacks)
		if err != nil {
			return fail(err)
		}
		if _, err := config.ParseFallbacks(b); err != nil {
			return fail(err)
		}
		files["fallbacks.yaml"] = b
	}
	if standard != nil {
		loop["routes"] = config.RoutesStandard
		if o.routeProfile != "" {
			loop["route_profile"] = o.routeProfile
		}
		loop["errors"].(map[string]any)["failover_on"] = []string{"rate_limit"}
	}
	if o.withGoal {
		if err := validateSetupGoal(*o); err != nil {
			return fail(err)
		}
		loop["prompt_goal"] = true
		if o.goalText != "" {
			loop["goal_text_file"] = filepath.Join(o.directory, "state", goaltext.FileName)
		}
	}
	if o.memory != nil {
		loop["memory"] = o.memory
	}
	var policy *config.ModelPolicy
	o.modelPolicyFrom = ""
	switch {
	case o.modelPolicyPath != "":
		if policy, err = readModelPolicyFile(o.modelPolicyPath); err != nil {
			return fail(err)
		}
	case o.succeeds != "" && !o.noModelPolicy:
		if pred, perr := config.Load(o.succeeds); perr == nil && pred.Loop.ModelPolicy != nil {
			p := *pred.Loop.ModelPolicy
			policy, o.modelPolicyFrom = &p, pred.Loop.Name
		}
	}
	if policy != nil {
		loop["model_policy"] = policy
	}
	o.configLoop, o.configSpacing, o.configStandard = loop, spacing != nil, standard
	cfg, err := finishInitConfig(o, files)
	if err != nil {
		return fail(err)
	}
	files["prompt.md"] = []byte(initPrompt(o.task, filepath.Join(o.directory, config.FileName)))
	if o.withGoal {
		if o.goalFile == "" && o.goalText == "" {
			files["task.md"] = []byte(o.task)
			o.taskInline = initTaskInline(*o, cfg, runtime.GOOS)
		}
		files["prompt.md"] = []byte(initGoalPrompt(*o))
	}
	if err := prompt.ValidatePolicyOutput(files["prompt.md"]); err != nil {
		return fail(fmt.Errorf("generated prompt refused (%s); no setup written", config.PromptFileProblem(err)))
	}
	if err := initMemoryPlan(o, files); err != nil {
		return fail(err)
	}
	return files, cfg, nil
}

func finishInitConfig(o *initOptions, files map[string][]byte) (*config.Config, error) {
	b, err := yaml.Marshal(map[string]any{"version": 1, "loop": o.configLoop})
	if err != nil {
		return nil, err
	}
	if o.configSpacing {
		b = append([]byte(setupIdleSpacingComment), b...)
	}
	cfg, err := config.Parse(b)
	if err != nil {
		return nil, err
	}
	if _, ok := files["fallbacks.yaml"]; ok {
		cfg.FallbackSet, _ = config.ParseFallbacks(files["fallbacks.yaml"])
	}
	if o.configStandard != nil {
		cfg.FallbackSet, cfg.RouteList.Skipped = o.configStandard.Resolve(cfg.Loop)
		cfg.RouteList.Source, cfg.RouteList.Profile = config.RoutesStandard, cfg.Loop.RouteProfile
	}
	if err := modelPolicyRefusal(cfg.Loop.ModelPolicy, config.Outside(cfg.ModelPolicyRoutes())); err != nil {
		if o.modelPolicyFrom != "" {
			err = fmt.Errorf("%w\n  The policy was carried over from loop %s; name another with --model-policy FILE, or decline it with --no-model-policy.", err, o.modelPolicyFrom)
		}
		return nil, err
	}
	files[config.FileName] = b
	return cfg, nil
}

func initAgent(kind, account, group, model, project string, lookPath func(string) (string, error)) (config.Agent, error) {
	a := config.Agent{Adapter: kind, Group: strings.TrimSpace(group)}
	if strings.Trim(a.Group, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.") != "" {
		return a, errors.New("quota group labels may contain only letters, digits, hyphens, underscores, and dots")
	}
	if kind != "bb" && kind != "claude" && kind != "codex" && kind != "cursor" && kind != "antigravity" {
		return a, errors.New("agent must be bb, claude, codex, cursor, or antigravity")
	}
	if kind == "cursor" && account != "" {
		return a, errors.New("Grok Build in print mode does not support --account-dir and inherits the existing login; add --grok-transport acp to use a Grok Build home")
	}
	if kind == "antigravity" && account != "" {
		return a, errors.New("antigravity does not support --account-dir; existing Antigravity CLI login and environment are inherited")
	}
	cli, err := lookPath(initCLIName(kind))
	if err != nil {
		if kind == "cursor" {
			return a, errors.New("Grok Build (formerly Cursor) CLI executable \"agent\" not found on PATH; the desktop cursor launcher is not supported")
		}
		if kind == "antigravity" {
			return a, errors.New("Antigravity CLI executable \"agy\" not found on PATH")
		}
		return a, fmt.Errorf("%s CLI not found on PATH", kind)
	}
	cli, err = filepath.Abs(cli)
	if err != nil {
		return a, err
	}
	var env map[string]string
	if account != "" {
		if kind == "bb" {
			return a, errors.New("account-dir is only supported for headless agents")
		}
		account, err = existingDirectory(account)
		if err != nil {
			return a, fmt.Errorf("account directory: %w", err)
		}
		key := "CODEX_HOME"
		if kind == "claude" {
			key = "CLAUDE_CONFIG_DIR"
		}
		env = map[string]string{key: account}
	}
	switch kind {
	case "bb":
		a.BB = &config.BB{CLI: cli}
	case "claude":
		a.Provider = "claude-code"
		a.Claude = &config.Claude{CLI: cli, Workdir: project, Model: model, Env: env}
	case "codex":
		a.Provider = "codex"
		a.Codex = &config.Codex{CLI: cli, Workdir: project, Model: model, Env: env}
	case "cursor":
		a.Provider = "cursor"
		a.Cursor = &config.Cursor{CLI: cli, Workdir: project, Model: model}
	case "antigravity":
		a.Provider = "antigravity"
		a.Antigravity = &config.Antigravity{CLI: cli, Workdir: project, Model: model}
	}
	if a.Group == "" {
		a.Group = a.Provider
	}
	return a, nil
}

const initAntigravityNotice = "Antigravity runs as a standalone ACP loop (agy acp --stdio). Existing login and permissions are inherited; permission requests hold for a person. Fallbacks and switch-back need antigravity.model; add fallbacks after setup with looptender fallbacks add. IDE-chat attachment is unavailable."

func initCanFollow(agent string) bool { return agent == "bb" || agent == "claude" || agent == "codex" }

func initStandardOffer(o *initOptions, lookPath func(string) (string, error)) (int, int) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return 0, 0
	}
	r, err := config.LoadRoutes(path)
	if err != nil || switchedOn(r) == 0 {
		return 0, 0
	}
	a, err := initAgent(o.agent, o.account, o.group, o.model, o.project, lookPath)
	if err != nil {
		return 0, switchedOn(r)
	}
	if a.BB != nil {
		a.BB.Thread, a.Provider = strings.TrimSpace(o.thread), strings.TrimSpace(o.provider)
		if a.Group == "" {
			a.Group = a.Provider
		}
	}
	profile, _, _ := predecessorRouteProfile(o.succeeds)
	if narrowed, ok := r.ForProfile(profile); ok {
		r = narrowed
	}
	fb, _ := r.Resolve(config.Loop{Name: o.name, Agent: a})
	return len(candidateIDs(fb)), switchedOn(r)
}

func standardRoutesWritten() (int, bool) {
	path, err := config.StandardRoutesPath()
	if err != nil {
		return 0, false
	}
	r, err := config.LoadRoutes(path)
	if err != nil || len(r.Routes) == 0 {
		return 0, false
	}
	return len(r.Routes), true
}

func initCLIName(kind string) string {
	switch kind {
	case "cursor":
		return "agent"
	case "antigravity":
		return "agy"
	default:
		return kind
	}
}

func existingDirectory(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", p)
	}
	return p, nil
}

func canonicalFuturePath(p string) (string, error) {
	return canonicalFuturePathWith(p, os.Lstat, filepath.EvalSymlinks)
}

func canonicalFuturePathWith(p string, lstat func(string) (os.FileInfo, error), eval func(string) (string, error)) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if _, err := lstat(p); err == nil {
		return eval(p)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parentDir := filepath.Dir(p)
	if parentDir == p {
		return "", fmt.Errorf("root path does not exist: %s", p)
	}
	parent, err := canonicalFuturePathWith(parentDir, lstat, eval)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(p)), nil
}

func pathWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func writeInit(dir string, files map[string][]byte, spec *control.GoalSpec) (*control.Goal, error) {
	return writeInitWithCreation(dir, files, spec, nil)
}
func writeInitDefault(dir string, files map[string][]byte, spec *control.GoalSpec) (*control.Goal, error) {
	return writeInitDefaultWith(dir, files, spec, nil)
}

func writeInitDefaultWith(dir string, files map[string][]byte, spec *control.GoalSpec, prepare func(dir string) (string, error)) (*control.Goal, error) {
	if b, ok := files["prompt.md"]; ok {
		if err := prompt.ValidatePolicyOutput(b); err != nil {
			return nil, fmt.Errorf("generated prompt refused (%s); no setup written", config.PromptFileProblem(err))
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	var created []string
	ok := false
	defer func() {
		if !ok {
			for i := len(created) - 1; i >= 0; i-- {
				if filepath.Base(created[i]) == control.GoalName {
					_ = snapshot.Remove(created[i])
				} else {
					_ = os.Remove(created[i])
				}
			}
			_ = os.Remove(dir)
		}
	}()
	if prepare != nil {
		p, err := prepare(dir)
		if p != "" {
			if info, lerr := os.Lstat(p); lerr == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				created = append(created, p)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	for name, b := range files {
		p := filepath.Join(dir, name)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		created = append(created, p)
		_, err = f.Write(b)
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if b, ok := files["prompt.md"]; ok {
		promptFile := filepath.Join(dir, "prompt.md")
		created = append(created, prompt.PolicyRecordPath(promptFile))
		if err := prompt.RecordPolicy(promptFile, b); err != nil {
			return nil, err
		}
	}
	var goal *control.Goal
	if spec != nil {
		stateDir := filepath.Join(dir, "state")
		if err := os.Mkdir(stateDir, 0o700); err != nil {
			return nil, err
		}
		created = append(created, stateDir, filepath.Join(stateDir, "tick.lock"), filepath.Join(stateDir, "control.lock"), filepath.Join(stateDir, control.GoalName))
		l, err := lock.Acquire(stateDir)
		if err != nil {
			return nil, err
		}
		defer l.Release()
		cfg, err := config.Load(filepath.Join(dir, config.FileName))
		if err != nil || cfg.Loop.StateDir != stateDir || !cfg.Loop.PromptGoal {
			return nil, errors.New("goal setup configuration changed or unavailable")
		}
		if err := cfg.CheckSources(); err != nil {
			return nil, errors.New("goal setup configuration changed or unavailable")
		}
		goal, err = control.WriteGoal(stateDir, cfg.Loop.Name, "", *spec, "", 0)
		if err != nil {
			return nil, err
		}
	}
	ok = true
	return goal, nil
}

func keepgoingExecutable() string {
	p, err := os.Executable()
	if err != nil {
		return "keepgoing"
	}
	return p
}

func commandQuote(s string) string { return loopcontext.Quote(s) }

func initCommandPrefix() string {
	prefix := commandQuote(keepgoingExecutable())
	if runtime.GOOS == "windows" {
		prefix = "& " + prefix
	}
	return prefix
}

func initPrompt(task, cfgPath string) string {
	return prompt.GeneratedPrompt(initCommandPrefix(), commandQuote(cfgPath), task)
}

func printInitAccount(w io.Writer, a config.Agent) {
	var values map[string]string
	if a.Claude != nil {
		values = a.Claude.Env
	}
	if a.Codex != nil {
		values = a.Codex.Env
	}
	for _, path := range values {
		fmt.Fprintf(w, "  Account directory: %s (existing configuration)\n", path)
	}
	if a.Account != "" {
		label := a.Account
		if f := setupCatalog(); f != nil {
			if e := accounts.Find(f, a.Account); e != nil {
				label = setupLabel(*e)
			}
		}
		fmt.Fprintf(w, "  Named account: %s, stated by you (written as account: %s)\n", label, a.Account)
	}
}

func initPickAccount(w io.Writer, ask func(label, value string) (string, error), kind, bbProvider string, withDir bool) (*accounts.Entry, string, error) {
	f := setupCatalog()
	choices := setupAccountChoices(f, kind, bbProvider)
	if len(choices) == 0 {
		if !withDir {
			return nil, "", nil
		}
		if f != nil {
			fmt.Fprintln(w, "Name your accounts with looptender accounts add to pick them here.")
		}
		dir, err := ask("Existing account directory (blank inherits current login)", "")
		return nil, dir, err
	}
	printSetupAccountChoices(w, choices)
	label := "Which named account does this thread use? (number, blank for none)"
	if withDir {
		label = "Account (number, existing directory, blank inherits current login)"
	}
	for {
		s, err := ask(label, "")
		if err != nil {
			return nil, "", err
		}
		entry, isNumber, err := setupPickNumber(s, choices)
		switch {
		case err != nil:
			fmt.Fprintf(w, "  ! %v\n", err)
		case entry != nil:
			return entry, setupAccountDir(entry, ""), nil
		case strings.TrimSpace(s) == "":
			return nil, "", nil
		case !isNumber && withDir:
			return nil, s, nil
		default:
			fmt.Fprintf(w, "  ! Choose a number from 1 to %d, or leave it blank.\n", len(choices))
		}
	}
}

func readInitLine(ctx context.Context, r *bufio.Reader) (string, error) {
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() { line, err := r.ReadString('\n'); done <- result{line, err} }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case v := <-done:
		return v.line, v.err
	}
}

const initRegistrationWarning = "init: warning: the loop was created but its reference was not registered, so Studio does not list it and BB may offer Add to Looptender on its thread until it is started; register it with looptender registry add -c %s"

func initRecordRegistration(e env, cfgPath string) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		e.errf(initRegistrationWarning, commandQuote(cfgPath))
		return
	}
	if cfg.CheckSources() != nil || registryCommand(env{e.ctx, io.Discard, io.Discard}, []string{"add", "-c", cfg.Path()}) != exitOK {
		e.errf(initRegistrationWarning, commandQuote(cfgPath))
	}
}

func initRecordNames(e env, o initOptions, cfgPath string, tell io.Writer) {
	if o.displayName != "" {
		if cfg, err := config.Load(cfgPath); err != nil || state.SaveDisplayName(cfg.Loop.StateDir, o.displayName, state.DisplayNameSet, time.Now()) != nil {
			e.errf("init: warning: the display name could not be recorded; set it with looptender display-name -c %s", commandQuote(cfgPath))
		}
	}
	if initRoleName(o) == initRoleCoordinator {
		role := state.LoopRole{Role: state.RoleCoordinator}
		if p, ok := coordname.Parse(o.displayName); ok {
			role.Project, role.Number = state.CleanDisplayName(p.Project), p.Number
		}
		if cfg, err := config.Load(cfgPath); err != nil || state.SaveLoopRole(cfg.Loop.StateDir, role, time.Now()) != nil {
			e.errf("init: warning: the loop's role could not be recorded; its name is still shown as it was given")
		}
	}
	if o.succeeds != "" {
		pred, perr := config.Load(o.succeeds)
		succ, serr := config.Load(cfgPath)
		switch {
		case perr != nil || serr != nil:
			e.errf("init: warning: the succession was not recorded: a configuration could not be loaded; record it with looptender archive -c OLD --succeeded-by %s", commandQuote(cfgPath))
		default:
			if _, err := declareSuccession(pred, succ, "declared", time.Now(), successionOpts{accept: o.acceptPredecessorHold, locked: o.predecessorLocked, via: o.succeedsVia}); err != nil {
				e.errf("init: warning: the succession was not recorded: %v", err)
			} else {
				fmt.Fprintf(tell, "This loop continues loop %s and is shown by its name; %s is archived after this loop's first completed check.\n", pred.Loop.Name, pred.Loop.Name)
				printDecisionsNotice(e, pred, "a successor loop was declared")
			}
		}
	}
}
