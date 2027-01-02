package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/report"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/sharedpaths"
)

var version = "dev"

const (
	exitOK      = 0
	exitFailed  = 1
	exitUsage   = 2
	exitSkipped = 75
)

const usage = `looptender keeps a coding-agent loop going.

Usage:
  looptender <command> [flags]

Supervision (read -c FILE; default ./looptender.yaml, or ./keepgoing.yaml when only that is there):
  control stop --local-runtime DIR --incarnation ID  Save a restrictive stop for tagged local control
  local enroll --request|--show|--approve DIGEST|--reject DIGEST  File, show, or (a person only) approve or reject a local claim enrollment, advance, re-enrollment or withdrawal
  tick                     Run one pass and exit (cron, launchd, CI, BB automations)
  hint                     Record a payload-free wake hint (--source; --check runs one bounded pass)
  start                    Validate, enable, and run (--foreground or --background); --goal FILE sets up and starts a loop from a text file
  service install|remove|status|budget|print-system-unit  Manage a macOS/Linux user service or print a Linux system unit
  daemon                   Run passes on an interval; control changes act within seconds
  daemon-shutdown          Shut down only the owned supervisor; preserve loop controls
  schedule add|list|show|enable|disable|run-now|history|reconcile
                           Owned schedules: a route, a prompt file and a working directory
                           on a cron or interval trigger; created disabled
  schedule tick|daemon     Run owned schedules once, or about once a minute until stopped
  legacy-retire prepare|execute|reconcile  Explicit Darwin legacy supervisor retirement; no replacement
  status                   Show control, active target, window, and fallback health
  open                     Show how to open a headless loop's session in its provider's app or
                           terminal, and whether a turn is running now. --pause (a person only)
                           pauses the loop and waits for no running turn; --launch WAY (a person
                           only) opens it. Resume hands the session back
  context                  Show what a supervised session may know about its loop: owner, holds,
                           bounds used and remaining, lane policy, session commands and retained
                           authority (text or --json); read-only, no provider or daemon queries.
                           --here finds the loop of the calling session instead of reading -c
                           (BB_THREAD_ID, else the loop that observes this chat, else the working directory)
                           Opt-in timing preview only, not acted on; multi-step previews need
                           the loop's own fallbacks file (standard routes exclude its allowance)
  validate                 Check the configuration file and its fallbacks file
  config move --to DIR     Copy the configuration, fallbacks and prompt files to another folder and
                           point the loop registry at the copy; changes no loop control
  memory setup|inspect|brief  Manual memory setup preview, inspection and brief
                           Optional --source-root selects a trusted development override
                           Explicit setup --apply upgrades one private config; direct-only scope
  memory migrate           Explicit migration consolidates legacy folders into one private project memory directory
  cortex skills inventory               Observe selected skill layouts offline (discovery/ownership deferred)
  cortex records --file FILE             Inspect optional memory records offline (private handoff/packet opt-in)
  cortex recall [--query TEXT] [--mcp]  Read the loop's memory directory, bounded and read-only (JSON, or an MCP tool)
  cortex check-turn                     Flag a turn with a standing commitment or the person's correction and no Cortex memory change (also a Claude Code Stop hook)
  cortex hook print claude-code         Print one settings snippet with the check-turn Stop hook and the Cortex usage hook (--route-account adds the route-account note hook); writes nothing
  cortex audit turns --since 24h        Review the day's unsaved commitments and corrections with a capped model call; writes proposals only
  cortex pack preview|apply             Show the built-in starter rules, or add the ones you choose to the project's AGENTS.md; never commits
  cortex init|status|link|unlink|manifest  Manage canonical project memory, opt-in Claude Code links, and metadata-only sync manifests (operator-only)
  project agreement show|set  Show or set a registered project's working agreement (Standard or Local only); set is a person's
  project name show|set|forget  Show, set or forget how this device spells a project folder's name; kept privately on this device
  doctor                   Diagnose setup and recent checks without model calls
  runs                     Show recorded runs, sends and chat/session references offline; follow one with --id (text or --json)
  adapter check            Check one process status observation; no resume/stop or loop-state writes by this command
  model-step               Step the loop's conversation down a model at one model's weekly limit, and back after it resets (--models A,B, --off)
  model-switch set|show|end  Set a model and effort on the loop's BB conversation for a while (--model, --effort, --for 12h), put back by itself; set and end are a person's
  route-account note       Record which Claude directory this BB thread runs with, for a loop (display only; --hook claude-code: as a Claude Code hook)
  usage-watch              Warn a loop's agent once before its account's weekly window runs out (--account ID, --off)
  timing preview           What usage-aware timing would have done, from recorded readings only; no probe, no write
  timeline                 Explain retained incident history offline, or one line per check with --checks; filter with --kind, --target, --since, --until (text or --json)

Transfer planning:
  transfer preview         Inspect a proposed BB move without changing it
  transfer reconcile       Record an explicit private migration review checklist
  transfer inventory       List a loop's target, lanes and progress worktrees, read-only
  transfer apply|recover   Move a BB primary with an explicit recovery hold
  transfer replace-children Replace child lanes blocked on another provider with successors
  transfer supersede       Permanently hold an obsolete BB loop after a manual move
  records key create|show|retire  This device's lane-record signing key; create and retire only from a person's terminal
  records signing          Turn lane-record signing on or off for a loop (-c FILE on|off); only from a person's terminal

Lanes (parallel work; each has its own options, see lanes <command> --help):
  lanes enable|disable     Turn lanes on for a loop with --max-active and --max-per-day, or off; enable is a person's
  lanes spawn              Start a lane: an agent session with its own worktree, branch and brief
  lanes wait               Wait until a lane has something to read; run it in the background
  lanes list               List a loop's lanes and their states
  lanes show               Show one lane: its branch, worktree and handoff
  lanes inventory          List the disk a loop's lanes use and what could be freed, read-only
  lanes cleanup            Dry-run what could be freed, or --request it for a person to approve in the panel

Local client discovery:
  usage-rank               Rank explicit local usage evidence as JSON (usage-rank --help)
  usage-overhead           Attribute lane overhead in an explicit lane work export as JSON (usage-overhead --help)
  client status            Read a registered loop snapshot without controlling it
  client pause|stop        Save a restrictive hold for a registered loop
  client prepare-resume    Prepare a short-lived snapshot/ticket for review
  client resume            Clear holds using an unchanged prepared ticket
  accounts list|add|update|remove|check|usage|use|order  Select private account contexts; explicit status or read-only cross-loop account use, no model calls
  accounts connect|disconnect  Connect a subscription: a new private directory, the provider's own sign-in, a label; or take one out of the list
  registry add|list|remove|reconcile  Register private loop references; never start supervision
  registry current         Which registered loop and thread carry a project's or a loop's work now;
                           --thread prints only that thread's ID, for a callback that must survive a handoff
                           (--project DIR | --loop NAME), following succession and successor records
  inbox [list]             Read deduplicated cross-loop notices (--all includes cleared; --json)
  messages                 Short reports between loops a person paired: send, read, list, pairs, allow, withdraw
  names                    Coordinators whose shown name would change to the naming rule, side by side;
                           a person renames one (names rename) or undoes it (names undo); only the shown name changes
  migrate                  Say what moving the per-user directories from keepgoing/ to looptender/ would do;
                           --apply moves them and leaves a link, --undo --apply moves them back
  dock                     Windows only: serve the read-only old panel page on 127.0.0.1; elsewhere use panel
  panel                    Open Looptender Studio in your browser, starting it when needed; also status, stop, list
  menu open                macOS: open the menu app of this install in the menu bar, for a person in their own
                           terminal at the computer; never a second menu; an agent's session is told how the person can
  menu status              macOS: say whether the menu is running and what the last request to open it did (--json)
  menu login               macOS: show or change whether the menu app starts at login (status, on, off, not-now);
                           on and not-now only from a person's terminal, off from anywhere
  build list               List which build each registered loop, the BB plugin and the macOS menu runs, from saved records
  build replace|undo       Preview or confirm replacing a loop's private build with this executable, or undo it within 7 days (a person's terminal outside BB only)
  studio                   Open Looptender Studio in your browser, starting it when needed; also status, stop, list, remote
  studio remote            Reach Studio from your own devices over your tailnet with passkeys: enable, serve, pair, devices, revoke, off, forget, status
  cloud                    Online Studio prototype, off by default: status, preview, connect (a person, with the
                           Touch ID or password check), off, masking, push, disconnect, delete-account

Goal metadata:
  assignment inventory|review|handoff|acknowledge|ready|reconcile-wake|show  Explicit BB assignment evidence (opt-in; no dispatch)
  goal create|revise|show   Record private, revisioned goal metadata
  goal show --project DIR  Show project goal history (--slug NAME, --previous, --private, --json)
  goal duplicates          Compare current goal revisions of 2..16 explicitly selected registrations
  prompt-policy show|apply  Show whether the standing wake policy comes from this build; apply makes the prompt file follow it

Control:
  enable | disable         Turn supervision on or off (nothing is sent while off)
                           enable, resume, start, daemon and tick take --routine source/routine[/invocation]
                           to record which scheduler entry and trigger called them
  pause | resume           Pause; resume also clears stop, awaiting-user, and completion;
                           resume --await-user-only --since TIME: a person clears only the
                           await-user hold; TIME is the control record's last change, as status prints it;
                           resume --as-limit QUESTION: a person says the unknown error status asks about is a usage limit, once
  reply                    Answer a waiting loop: text on standard input goes once, unchanged, with its next
                           wake (-c FILE | --loop NAME; --resume also resumes its await-user hold;
                           --list [--show], --withdraw ID); only from a person's terminal
  claim                    claim session (-c FILE | --loop NAME) [--for 2h]: a person is in the loop's session, so
                           its wakes are withheld until --release or expiry (at most 12h); claim list [--json]
  afk | back | away        afk [--for 2h | --24h | --until 18:30] [--scope project:NAME]: a person records that they are
                           away, and agents in scope are told with their next wake (--level quiet|routine|extended);
                           back ends it and prints a summary built from records;
                           away status|line|hook|ask|lower|summary|history [--json]
  stop                     Stop the running session on the next pass, then send nothing
  complete                 Mark the task finished; hold until resume. complete and await-user take
                           --request --via bb-plugin|bb-plugin-tool [--note-stdin]: leave a request for
                           the BB thread in BB_THREAD_ID, which the loop's supervisor decides at its next check
  await-user               Mark the loop as waiting for a person; --withdraw --note WHY: the
                           loop's own thread takes back the await-user it set, if nothing changed since
  wait --until CONDITION   Send nothing until host-session, network, time:RFC3339 or limit-reset
                           holds, then carry on by itself (--for, default 24h, then an ordinary await-user)
  archive | unarchive      List a loop that is not supervising apart (--note TEXT), or normally again;
                           an archived loop needs nobody and cannot be resumed until unarchived.
                           Neither changes a hold; unarchive resumes nothing
  successor --thread ID    Declare the BB thread where this loop's work continues (--clear removes it);
                           a declaration only: it moves, resumes, archives and creates nothing
  decisions set --path FILE Name the loop's decisions record, a private file outside any repository
                           (show [--private], clear); looptender only stats it, never opens it
  memory-dir set --path DIR Name the loop's project memory directory, a private folder outside any repository
                           (show [--private], clear); looptender only stats it, never opens files inside it
  shared-rules set --path FILE Name the loop's shared rules record, rules for every project, outside any
                           repository (show [--private], clear); prompt_goal wakes point at it, never opened
  feedback-records set --path FILE Name the loop's Cortex feedback records file, outside any repository
                           (show [--private], clear); prompt_goal wakes point at it, never opened
  review-level set LEVEL   Set how review lanes treat Low and nit findings: light, standard or thorough
                           (show, clear); lowering it only from a person's terminal; no level skips review
  timing on|off            Turn usage-aware timing on or off for every loop on this device (show);
                           each loop's own loop.timing setting is kept. on only from a person's terminal
  timing set --reserve P   Set a loop's timing reserve, the share of each named window kept for you (-c or --loop)
  effort-ceiling set LEVEL Set the owner's effort ceiling for every loop on this device (show, clear); validate
                           refuses a loop above it. Lowering is open to any caller; raising or clearing is a person's
  metered show|approve     Show a loop's metered routes, their daily spend ceilings and today's estimated spend;
                           approve is a person's, and no metered turn starts without it (withdraw, clear --turn ID)
  metered check-version    Check the installed Claude Code on this device, on macOS, so its resumed metered turns
                           count only their own cost (--list, --remove VERSION); running it is a person's
  display-name [NAME]      Show, or set, the one name every list shows for this line of work
                           (one line up to 80 characters; the slug and the BB thread keep theirs)
  session reset            Forget a headless target's saved session, so its next turn starts
                           a new conversation on purpose (--target NAME; default the active one)
  session clear-unconfirmed
                           Clear an unconfirmed Antigravity or generic ACP turn record after a crash,
                           preserving any saved session and holds (--target NAME)
  retarget <id|primary>    Point the loop at a fallback or back at the primary
                           (--discard-pending-thread: give up on an unsettled BB thread creation)

Fallbacks:
  fallbacks add            Guide adding a provider, account or model; preview, then confirm
  fallbacks arm            Give a BB loop a takeover by a new conversation on another provider
  fallbacks handoff on|off Turn automatic handoff for rate limits on or off
  fallbacks remove ID      Take a fallback out of the loop; preview, then confirm
  fallbacks move ID --to N Change a fallback's place in the handoff order
  fallbacks check          Probe candidates now (--dry-run previews; --id ID, --exact)
  fallbacks list           Show recorded health and the redundancy picture
                           Every fallbacks command takes --loop NAME in place of -c
  limits plan              What each coordinator does when a limit hits: what it runs now, its fallbacks in order,
                           whether each is ready, and what to fix; reads saved records only (--loop NAME, --json)
  limits set               Set the whole list of fallbacks, in order, for coordinators or the default list;
                           preview, then confirm (limits set --help)
  routes list              Show the standard route list and each registered loop's routes
  routes add|move|remove|off|on
                           Change the standard route list (a person only), or with
                           --loop NAME a loop's own list; preview, then confirm
  routes check             Validate the standard list; --loop NAME [ID] probes that loop's routes
  routes follow-standard | own
                           Make a loop follow the standard list, or keep a copy of it as its own

Reporting:
  report test              Send a test webhook (--dry-run prints it instead)
  report flush             Explicit bounded Sessionpipe pending-batch attempt
  report resume            Clear a Sessionpipe report pause without sending or resuming a loop
  telegram setup|status|test|poll|topics|disconnect
                           Pair and run a personal Telegram bot over outbound HTTPS

PR observations (requires configuration and an initialized loop):
  delivery                 Track, capture or clear cached per-loop PR observations

Tools (no config needed):
  init                     Guide setup of a disabled loop outside the checkout
  finish LOOP              Finish the setup of an observed session in one review: its sink, the loop
                           itself and, if you add them, wakes and lanes; only from a person's terminal
  pr-backlog               Check configured GitHub PR WIP policy (read-only)
  pr-ready                 Check exact head/base readiness (read-only)
  outcome                  Which delivery stages a PR's evidence supports, merge to verified (read-only)
  ci-wait                  Wait for every CI workflow on a PR head or exact commit
  admission check          Whether this computer's load admits new work (exit 75: wait)
  net-retry -- cmd...      Rerun a network command only while the network is down
  version                  Print the version

Exit codes: 0 ok, 1 failed, 2 usage or config error, 75 skipped (lock held, yielded, or new work deferred).
`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__shared-paths-guardian" {
		if len(os.Args) != 2 {
			os.Exit(2)
		}
		os.Exit(sharedpaths.RunGuardian())
	}
	if len(os.Args) > 1 && os.Args[1] == "__shared-paths" {
		os.Exit(sharedPathsCommand(os.Args[2:], os.Stdin, os.Stdout))
	}
	runner.MaybeRunTurn()
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		s := <-signals
		receivedSignal.Store(signalName(s))
		cancel()
	}()
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}

var receivedSignal atomic.Value

func stopSignal() string {
	s, _ := receivedSignal.Load().(string)
	return s
}

func signalName(s os.Signal) string {
	switch s {
	case os.Interrupt:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGHUP:
		return "SIGHUP"
	}
	return "other"
}

type env struct {
	ctx    context.Context
	stdout io.Writer
	stderr io.Writer
}

type routineKey struct{}

type routineIgnoredKey struct{}

const routineUsageMsg = "--routine takes source/routine or source/routine/invocation; each part is 1-128 letters, digits and . _ : @ -, starting with a letter or digit"

func suppliedRoutine(ctx context.Context) rd.RoutineRef {
	r, _ := ctx.Value(routineKey{}).(rd.RoutineRef)
	return r
}

func routineFlagString(r rd.RoutineRef) string {
	if r == (rd.RoutineRef{}) {
		return ""
	}
	if r.Invocation == "" {
		return r.Source + "/" + r.Routine
	}
	return r.Source + "/" + r.Routine + "/" + r.Invocation
}

func (e env) errf(format string, a ...any) { fmt.Fprintf(e.stderr, format+"\n", a...) }

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	e := env{ctx: ctx, stdout: stdout, stderr: stderr}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "control":
		return localRuntimeCommand(e, rest)
	case "hint":
		return hintCommand(e, rest)
	case "local":
		return localCommand(e, rest)
	case "legacy-retire":
		return legacyRetireCommand(e, rest)
	case "client":
		return clientCommand(e, rest)
	case "memory":
		return memoryCommand(e, rest)
	case "cortex":
		return cortexCommand(e, rest)
	case "project":
		return projectCommand(e, rest)
	case "ask-tools":
		return askToolsCommand(e, rest)
	case "registry":
		return registryCommand(e, rest)
	case "inbox":
		return inboxCommand(e, rest)
	case "cloud":
		return cloudCommand(e, rest)
	case "messages":
		return messagesCommand(e, rest)
	case "names":
		return namesCommand(e, rest, time.Now())
	case "migrate":
		return migrateCommand(e, rest)
	case "accounts":
		return accountsCommand(e, rest, accountExec)
	case "routes":
		return routesCommand(e, rest)
	case "limits":
		return limitsCommand(e, rest)
	case "successor":
		return successorCommand(e, rest)
	case "handoff-request":
		return handoffRequestCommand(e, rest)
	case "decisions":
		return decisionsCommand(e, rest)
	case "memory-dir":
		return memoryDirCommand(e, rest)
	case "shared-rules":
		return sharedRulesCommand(e, rest)
	case "review-level":
		return reviewLevelCommand(e, rest)
	case "reply":
		return replyCommand(e, rest)
	case "records":
		return recordsCommand(e, rest)
	case "claim":
		return claimCommand(e, rest)
	case "afk":
		return afkCommand(e, rest)
	case "back":
		return backCommand(e, rest)
	case "away":
		return awayCommand(e, rest)
	case "feedback-records":
		return feedbackRecordsCommand(e, rest)
	case "transfer":
		if len(rest) > 0 && rest[0] == "reconcile" {
			return transferReconcileCommand(e, rest, doctorExec, doctorExecLimit(inventoryListLimit))
		}
		if len(rest) > 0 && rest[0] == "inventory" {
			return transferInventoryCommand(e, rest, doctorExec, doctorExecLimit(inventoryListLimit))
		}
		code := transferCommand(e, rest, transferExec)
		if code == exitOK && len(rest) > 0 && (rest[0] == "preview" || rest[0] == "apply") {
			if p := transferConfigArg(rest[1:]); p != "" {
				if cfg, err := config.Load(p); err == nil {
					printDecisionsNotice(e, cfg, "this loop is moving to another thread")
				}
			}
		}
		return code
	case "open":
		return openCommand(e, rest)
	case "lanes":
		return lanesCommand(e, rest, doctorExec, doctorExecLimit(inventoryListLimit))
	case "assignment":
		return assignmentCommand(e, rest, doctorExecLimit(inventoryListLimit))
	case "goal":
		return goalCommand(e, rest)
	case "goals":
		return goalsCommand(e, rest)
	case "prompt-policy":
		return promptPolicyCommand(e, rest)
	case "config":
		return configCommand(e, rest)
	case "service":
		return serviceCommand(e, rest, localServiceHost())
	case "schedule":
		return scheduleCommand(e, rest)
	case "router":
		return routerCommand(e, rest)
	case "__router-run":
		return routerRunCommand(e, rest)
	case "__router-front":
		return routerFrontCommand(e, rest)
	case "__service-daemon":
		return serviceDaemon(e, rest)
	case adoptCommandName:
		return adoptBuildCommand(e, rest)
	case "daemon-shutdown":
		return daemonShutdownCommand(e, rest)
	case "start":
		return startCommand(e, rest, nil)
	case "__start-background":
		return startChild(e, rest)
	case "model-step":
		return modelStepCommand(e, rest)
	case "model-switch":
		return modelSwitchCommand(e, rest)
	case "route-account":
		return routeAccountCommand(e, rest)
	case "usage-rank":
		return usageRankCommand(e, rest)
	case "usage-overhead":
		return usageOverheadCommand(e, rest)
	case "usage-watch":
		return usageWatchCommand(e, rest)
	case "timing":
		return timingCommand(e, rest)
	case "effort-ceiling":
		return ceilingCommand(e, rest)
	case "metered":
		return meteredCommand(e, rest)
	case "timeline":
		return timelineCommand(e, rest)
	case "runs":
		return runsCommand(e, rest)
	case "adapter":
		return adapterCommand(e, rest)
	case "dock":
		return dockCommand(e, rest)
	case "panel":
		return panelCommand(e, rest)
	case "menu":
		return menuCommand(e, rest)
	case "build":
		return buildCommand(e, rest)
	case "studio":
		return studioCommand(e, rest)
	case "__panel-server":
		return panelServerCommand(e, rest)
	case "telegram":
		return telegramCommand(e, rest)
	case "doctor":
		return doctor(e, rest, doctorExec)
	case "init":
		return initLoop(e, rest)
	case "finish":
		return finishCommand(e, rest, os.Stdin, exec.LookPath, doctorExec)
	case "version", "--version":
		fmt.Fprintln(stdout, version)
		return exitOK
	case "pr-backlog":
		return prBacklogCommand(e, rest, nil)
	case "delivery":
		return deliveryCommand(e, rest, nil)
	case "pr-ready":
		return prReady(e, rest, nil)
	case "outcome":
		return outcomeCommand(e, rest, outcomeDeps{})
	case "ci-wait":
		return ciWait(e, rest)
	case "admission":
		return admissionCommand(e, rest)
	case "net-retry":
		return netRetry(e, rest)
	case "fallbacks", "report", "session":
		if len(rest) == 0 {
			e.errf("%s needs a subcommand; see looptender help", cmd)
			return exitUsage
		}
		if cmd == "fallbacks" {
			args, code, ok := fallbacksByLoop(e, rest[0], rest[1:])
			if !ok {
				return code
			}
			switch rest[0] {
			case "add":
				return fallbacksAddCommand(e, args)
			case "arm":
				return fallbacksArmCommand(e, args)
			case "handoff", "remove", "move":
				return fallbacksManageCommand(e, rest[0], args)
			}
			rest = append([]string{rest[0]}, args...)
		}
		cmd, rest = cmd+" "+rest[0], rest[1:]
	}
	positional, rest := splitPositional(rest)
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	f := cliFlags{
		cfgPath:     fs.String("c", "", configFlagHelp("path to the config file")),
		asJSON:      fs.Bool("json", false, "print machine-readable JSON"),
		dryRun:      fs.Bool("dry-run", false, "tick/daemon: record decisions only; fallbacks check/report test: preview only"),
		now:         fs.String("now", "", "RFC 3339 time to use instead of the clock"),
		reviewFile:  fs.String("review-file", "", "complete: bounded private whole-objective and assignment review JSON"),
		note:        fs.String("note", "", "a short note stored in control.json"),
		until:       fs.String("until", "", "wait: what to wait for: host-session, network, time:RFC3339 or limit-reset"),
		waitFor:     fs.Duration("for", 0, "wait: how long before the wait becomes an ordinary await-user (default 24h, at most 7 days)"),
		request:     fs.Bool("request", false, "complete/await-user: leave a request that the loop's supervisor decides at its next check, for the BB thread in BB_THREAD_ID (needs --via)"),
		via:         fs.String("via", "", "complete/await-user --request: how the caller says the BB plugin was asked: bb-plugin (its command; BB does not confirm the thread) or bb-plugin-tool (its tool, where BB supplies the thread); recorded as unchecked"),
		noteStdin:   fs.Bool("note-stdin", false, "complete/await-user --request: read the note from standard input"),
		withdraw:    fs.Bool("withdraw", false, "await-user: the owner thread takes back the await-user it set (needs --note)"),
		succeededBy: fs.String("succeeded-by", "", "archive: the configuration of the loop that continues this one; this loop is archived after its first completed check"),
		acceptHold:  fs.Bool("accept-predecessor-hold", false, "archive --succeeded-by: a person continues this loop despite its succession hold, after reading why; only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker"),
		id:          fs.String("id", "", "fallbacks check: only this candidate"),
		exact:       fs.Bool("exact", false, "fallbacks check: probe the target model, not the cheap one"),
		discard:     fs.Bool("discard-pending-thread", false, "retarget: give up on a BB thread creation whose outcome is unknown, after checking BB for the thread yourself"),
		takeOver:    fs.Bool("take-over", false, "enable/daemon: explicitly transfer loop ownership; validate: preview transfer eligibility"),
		keepStop:    fs.Bool("keep-stop", false, "resume: clear the other holds and settle a brief hold, but keep a requested stop"),
		awaitOnly:   fs.Bool("await-user-only", false, "resume: a person clears only the await-user hold and keeps a pause, stop or completion; only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker"),
		asLimit:     fs.String("as-limit", "", "resume: the id of the question status prints; a person says the unknown error it asks about is a usage limit, for that error only; only from an ordinary terminal outside BB"),
		holdSince:   fs.String("since", "", "resume --await-user-only: the time of the control record's last change, exactly as status prints it"),
		routine:     fs.String("routine", "", "enable/resume/tick: scheduler identity to record with the run, as source/routine[/invocation]"),
		staleAfter:  fs.Duration("stale-after", defaultStaleAfter, "status: age at which recorded history is stale"),
		client:      fs.String("client", "", "status: the calling program's NAME@VERSION (bb-plugin, macos-menu), recorded for looptender build list"),
		allowShare:  fs.Bool("allow-second-loop", false, "enable: turn this loop on even though another enabled loop supervises the same session"),
		lanes:       fs.Bool("lanes", false, "stop: also stop the lanes, the conversations the supervised one started and theirs"),
		immediately: fs.Bool("immediately", false, "stop: carry the stop out in this command instead of leaving it to the next check"),
		dropQueued:  fs.Bool("drop-queued", false, "stop --lanes: also delete the messages queued in lanes that have not started or are idle; their text is not kept"),
		target:      fs.String("target", "", "session reset: the target whose saved session is forgotten (default: the active target)"),
		here:        fs.Bool("here", false, "context: show the loop of the calling session (BB_THREAD_ID, else the loop that observes this chat's session ID, else the working directory) instead of reading -c"),
	}
	if err := fs.Parse(rest); err != nil {
		return exitUsage
	}
	positional = append(positional, fs.Args()...)
	if (*f.until != "" || *f.waitFor != 0) && cmd != "wait" {
		e.errf("--until and --for are only supported by wait")
		return exitUsage
	}
	if (*f.via != "" || *f.noteStdin) && !*f.request || *f.request && cmd != "complete" && cmd != "await-user" {
		e.errf("--request, --via and --note-stdin are only supported together by complete and await-user")
		return exitUsage
	}
	if *f.request {
		return threadRequestCommand(e, cmd, fs, positional, *f.via, *f.noteStdin, func() (*config.Config, bool) {
			if !configDefault(e, "config", fs, f.cfgPath) {
				return nil, false
			}
			cfg, err := config.Load(*f.cfgPath)
			if err != nil {
				e.errf("config: %v", err)
				return nil, false
			}
			if refuseOtherStateFolder(e, cfg, cmd) {
				return nil, false
			}
			return cfg, true
		})
	}
	if *f.withdraw && cmd != "await-user" {
		e.errf("--withdraw is only supported by await-user")
		return exitUsage
	}
	if *f.succeededBy != "" && cmd != "archive" {
		e.errf("--succeeded-by is only supported by archive")
		return exitUsage
	}
	if *f.acceptHold && *f.succeededBy == "" {
		e.errf("--accept-predecessor-hold is only supported by archive --succeeded-by and init --succeeds")
		return exitUsage
	}
	if *f.reviewFile != "" && cmd != "complete" {
		e.errf("--review-file is only supported by complete")
		return exitUsage
	}
	if *f.takeOver && cmd != "enable" && cmd != "daemon" && cmd != "validate" {
		e.errf("--take-over is only supported by enable, daemon, and validate")
		return exitUsage
	}
	if (*f.lanes || *f.immediately || *f.dropQueued) && cmd != "stop" {
		e.errf("--lanes, --immediately and --drop-queued are only supported by stop")
		return exitUsage
	}
	if *f.dropQueued && !*f.lanes {
		e.errf("--drop-queued is only supported with --lanes")
		return exitUsage
	}
	if *f.client != "" && cmd != "status" {
		e.errf("--client is only supported by status, client status and panel list")
		return exitUsage
	}
	if *f.keepStop && cmd != "resume" {
		e.errf("--keep-stop is only supported by resume")
		return exitUsage
	}
	if *f.holdSince != "" && !*f.awaitOnly {
		e.errf("--since is only supported by resume --await-user-only")
		return exitUsage
	}
	if *f.awaitOnly && (cmd != "resume" || *f.keepStop) {
		e.errf("--await-user-only is only supported by resume, without --keep-stop")
		return exitUsage
	}
	if *f.awaitOnly && !replyByPerson() {
		e.errf("resume --await-user-only refused: %s; nothing changed. Studio's Resume… in Needs you is the same person's step from Looptender Studio", awaitOnlyNotPerson)
		return exitFailed
	}
	if *f.asLimit != "" && (cmd != "resume" || *f.awaitOnly || *f.keepStop) {
		e.errf("--as-limit is only supported by resume, without --await-user-only or --keep-stop")
		return exitUsage
	}
	if *f.asLimit != "" && !control.QuestionIDPattern.MatchString(*f.asLimit) {
		e.errf("--as-limit takes the id of the question status prints, such as q_ and 32 characters")
		return exitUsage
	}
	if *f.asLimit != "" && !peerChainReadable {
		e.errf("resume --as-limit refused: %s; nothing changed", asLimitNotHere)
		return exitFailed
	}
	if *f.asLimit != "" && !answerByPerson() {
		e.errf("resume --as-limit refused: %s; nothing changed", asLimitNotPerson)
		return exitFailed
	}
	if *f.allowShare && cmd != "enable" {
		e.errf("--allow-second-loop is only supported by enable, start and init")
		return exitUsage
	}
	if *f.discard && cmd != "retarget" {
		e.errf("--discard-pending-thread is only supported by retarget")
		return exitUsage
	}
	if *f.here && cmd != "context" {
		e.errf("--here is only supported by context")
		return exitUsage
	}
	if *f.here {
		if len(positional) != 0 || *f.cfgPath != "" {
			e.errf("usage: looptender context --here [--json]")
			return exitUsage
		}
		now := time.Now()
		if *f.now != "" {
			var err error
			if now, err = time.Parse(time.RFC3339, *f.now); err != nil {
				e.errf("-now: %v", err)
				return exitUsage
			}
		}
		return contextHereCmd(e, now, *f.asJSON)
	}
	if *f.target != "" && cmd != "session reset" {
		e.errf("--target is only supported by session reset")
		return exitUsage
	}
	if *f.takeOver && *f.dryRun && cmd == "daemon" {
		e.errf("daemon --take-over cannot be combined with --dry-run; use validate --take-over to preview")
		return exitUsage
	}
	routineSet := false
	fs.Visit(func(fl *flag.Flag) { routineSet = routineSet || fl.Name == "routine" })
	if routineSet {
		if cmd != "enable" && cmd != "resume" && cmd != "tick" && cmd != "daemon" {
			e.errf("--routine is only supported by enable, resume, tick, start, and daemon")
			return exitUsage
		}
		r, err := rd.ParseRoutine(*f.routine)
		switch {
		case err == nil:
			e.ctx = context.WithValue(e.ctx, routineKey{}, r)
		case cmd == "tick":
			e.ctx = context.WithValue(e.ctx, routineIgnoredKey{}, true)
		default:
			e.errf("%s", routineUsageMsg)
			return exitUsage
		}
	}
	if !configDefault(e, "config", fs, f.cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*f.cfgPath)
	hold := cmd == "stop" || cmd == "pause"
	saveOutside := func() int {
		if *f.dryRun || len(positional) != 0 {
			return exitUsage
		}
		return holdUnreadableConfig(e, *f.cfgPath, cmd, *f.note, *f.lanes, *f.dropQueued, *f.immediately)
	}
	if hold || cmd == "status" {
		if err != nil {
			cfg = nil
		}
		if lost := lostStateFolder(*f.cfgPath, cfg); lost != "" {
			if hold {
				if *f.dryRun || len(positional) != 0 {
					return exitUsage
				}
				return holdWithoutFolder(e, *f.cfgPath, cmd, *f.note, lost, *f.lanes, *f.dropQueued, *f.immediately)
			}
			e.errf("status: %s", lost)
			savedHoldStatus(e, *f.cfgPath, cfg)
			return exitFailed
		}
		if recorded, why := recordedStateConfig(*f.cfgPath, cfg); recorded != nil {
			if err != nil {
				e.errf("config: %v", err)
			}
			registered, _ := registeredEntry(recorded.Path())
			if req, local := configuredLocalHold(recorded, map[string]string{"stop": "stop", "pause": "paused"}[cmd], registered); hold && local && req.check == nil {
				e.errf("the controls of this loop are a local control record in its state folder on record (%s), which cannot be read or was made for another configuration.", recorded.Loop.StateDir)
				return saveOutside()
			}
			if dir, apart := registeredApartFrom(recorded); hold && apart {
				e.errf(registeredApart, recorded.Loop.StateDir, dir)
				return saveOutside()
			}
			e.errf("%s", why)
			cfg, err = recorded, nil
		} else if r := loadConfigRecord(*f.cfgPath); r != nil && r.unreadable && hold {
			if err == nil {
				e.errf(recordedDirUncertain+"This %s goes to the one the configuration names now, and nowhere else: %s", cmd, cfg.Loop.StateDir)
			} else {
				e.errf(recordedDirUncertain + "The configuration cannot be loaded either.")
				return saveOutside()
			}
		} else if err != nil && hold {
			e.errf("config: %v", err)
			return saveOutside()
		}
	}
	if err != nil {
		e.errf("config: %v", err)
		if cmd == "tick" {
			if code, held := holdUnloadedConfig(e, *f.cfgPath, *f.dryRun); held {
				return code
			}
		}
		return exitUsage
	}
	now := time.Now()
	if *f.now != "" {
		if now, err = time.Parse(time.RFC3339, *f.now); err != nil {
			e.errf("-now: %v", err)
			return exitUsage
		}
	}
	if cmd == "pause" || cmd == "stop" {
		gate := "paused"
		if cmd == "stop" {
			gate = "stop"
		}
		if note := holdIsForLoopNamedNow(cfg.Path(), cfg, cmd); note != "" {
			e.errf("%s", note)
		}
		registered, _ := registeredEntry(cfg.Path())
		if req, ok := configuredLocalHold(cfg, gate, registered); ok {
			if *f.note != "" || *f.dryRun || *f.lanes || *f.dropQueued || *f.immediately || len(positional) != 0 {
				return exitUsage
			}
			also := alsoHoldOutside(e, cfg, cmd, "", false, false)
			if code := localHoldResult(e, req); code == exitOK && !also {
				return exitFailed
			} else if code == exitOK || !holdOutsideControls(e, cfg.Path(), cfg, cmd, "", false, false) {
				return code
			}
			fmt.Fprintf(e.stdout, "%s saved\n", cmd)
			return exitOK
		}
	}
	switch cmd {
	case "resume", "await-user", "complete", "enable", "disable", "archive", "unarchive", "display-name", "wait", "retarget", "session reset", "session clear-unconfirmed", "report flush", "report resume":
		if refuseOtherStateFolder(e, cfg, cmd) {
			return exitFailed
		}
	}
	also := !hold || alsoHoldOutside(e, cfg, cmd, *f.note, *f.lanes, *f.dropQueued)
	saved := func(code int) int {
		if code == exitOK && !also {
			return exitFailed
		}
		return code
	}
	switch cmd {
	case "validate":
		return validate(e, cfg, *f.cfgPath, *f.takeOver)
	case "tick":
		code := tickOnce(e, cfg, now, *f.dryRun, *f.now != "")
		if !*f.dryRun {
			superviseRouterPointers(e)
		}
		return code
	case "daemon":
		return daemon(e, cfg, *f.cfgPath, *f.dryRun, *f.takeOver)
	case "status":
		if *f.staleAfter <= 0 {
			e.errf("status: stale-after must be positive")
			return exitUsage
		}
		readable := savedHoldStatus(e, *f.cfgPath, cfg)
		code := status(e, cfg, now, *f.asJSON, *f.staleAfter)
		if !readable && code == exitOK {
			code = exitFailed
		}
		noteClient(*f.client, "")
		return code
	case "context":
		if len(positional) != 0 {
			e.errf("usage: looptender context [-c looptender.yaml | --here] [--json]")
			return exitUsage
		}
		return contextCmd(e, cfg, *f.cfgPath, now, *f.asJSON)
	case "enable":
		if !checkSecondLoop(e, cfg, "enable", *f.allowShare) {
			return exitFailed
		}
		if code, ok := refuseStartForSuccession(e, cfg, "enable", false); !ok {
			return code
		}
		if problem := firstSessionEnableProblem(cfg, *f.cfgPath); problem != "" {
			e.errf("%s", problem)
			return exitFailed
		}
		code := turnLoopOn(e, cfg, *f.note, *f.takeOver)
		if code == exitOK {
			admitFirstSessionByPerson(cfg, firstSessionByEnable)
		}
		return code
	case "stop":
		return saved(stopCmd(e, cfg, *f.note, *f.lanes, *f.dropQueued, *f.immediately))
	case "archive":
		if len(positional) != 0 || (*f.succeededBy != "" && *f.note != "") {
			e.errf("usage: looptender archive [-c looptender.yaml] [--note TEXT | --succeeded-by NEW_CONFIG] [--json]")
			return exitUsage
		}
		if *f.succeededBy != "" {
			return succeededByCmd(e, cfg, *f.succeededBy, now, *f.asJSON, *f.acceptHold)
		}
		return archiveCmd(e, cfg, *f.note, now, *f.asJSON)
	case "display-name":
		if len(positional) > 1 {
			e.errf("usage: looptender display-name [-c looptender.yaml] [NAME]")
			return exitUsage
		}
		name := ""
		if len(positional) == 1 {
			name = positional[0]
		}
		return displayNameCmd(e, cfg, name, len(positional) == 1, now)
	case "unarchive":
		if len(positional) != 0 || *f.note != "" {
			e.errf("usage: looptender unarchive [-c looptender.yaml] [--json]")
			return exitUsage
		}
		return unarchiveCmd(e, cfg, *f.asJSON)
	case "complete":
		code := completionCommand(e, cfg, *f.note, *f.reviewFile)
		if code == exitOK && completionRecorded(cfg.Loop.StateDir) {
			printCompletionUsage(e.stdout, cfg.Loop.StateDir)
			printDecisionsNotice(e, cfg, "the loop was marked complete")
		}
		return code
	case "wait":
		if len(positional) != 0 || *f.until == "" {
			e.errf("usage: looptender wait --until host-session|network|time:RFC3339|limit-reset [--for DURATION] [--note TEXT] [-c looptender.yaml]")
			return exitUsage
		}
		return waitCmd(e, cfg, *f.until, *f.note, *f.waitFor, now)
	case "await-user":
		if *f.withdraw {
			return withdrawCmd(e, cfg, *f.note)
		}
		return controlCmd(e, cfg, cmd, *f.note, *f.takeOver, *f.keepStop)
	case "disable", "pause", "resume":
		if *f.awaitOnly {
			return awaitOnlyResume(e, cfg, *f.note, *f.holdSince)
		}
		if *f.asLimit != "" {
			e.ctx = context.WithValue(e.ctx, asLimitKey{}, *f.asLimit)
		}
		heldForFirstSession := cmd == "resume" && heldForFirstSession(cfg)
		code := saved(controlCmd(e, cfg, cmd, *f.note, *f.takeOver, *f.keepStop))
		if code == exitOK && heldForFirstSession {
			admitFirstSessionByPerson(cfg, firstSessionByResume)
		}
		return code
	case "session reset":
		if *f.dryRun {
			e.errf("session reset does not support --dry-run; no session reset")
			return exitUsage
		}
		if len(positional) != 0 {
			e.errf("usage: looptender session reset [--target NAME] [-c looptender.yaml]")
			return exitUsage
		}
		return sessionReset(e, cfg, *f.target, *f.note, *f.asJSON)
	case "session clear-unconfirmed":
		if *f.dryRun {
			e.errf("session clear-unconfirmed does not support --dry-run; unconfirmed turn not cleared")
			return exitUsage
		}
		if len(positional) != 0 {
			e.errf("usage: looptender session clear-unconfirmed [--target NAME] [-c looptender.yaml]")
			return exitUsage
		}
		return sessionClearUnconfirmed(e, cfg, *f.target, *f.note, *f.asJSON)
	case "retarget":
		if len(positional) != 1 {
			e.errf("usage: looptender retarget <candidate-id|primary> [--discard-pending-thread] [-c looptender.yaml]")
			return exitUsage
		}
		return retarget(e, cfg, positional[0], *f.note, *f.discard)
	case "fallbacks check":
		if len(positional) != 0 {
			e.errf("fallbacks check: use --id to select a candidate; positional arguments are not accepted")
			return exitUsage
		}
		if refuseChangedConfig(e, cfg, cmd) {
			return exitFailed
		}
		return fallbacksCheck(e, cfg, now, *f.id, *f.exact, *f.asJSON, *f.dryRun)
	case "fallbacks list":
		return fallbacksList(e, cfg, now, *f.asJSON)
	case "report flush":
		if *f.dryRun || len(positional) != 0 {
			e.errf("usage: looptender report flush [-c looptender.yaml]")
			return exitUsage
		}
		return changeReport(e, cfg, true)
	case "report resume":
		if *f.dryRun || len(positional) != 0 {
			e.errf("usage: looptender report resume [-c looptender.yaml]; sends nothing")
			return exitUsage
		}
		return resumeReport(e, cfg)
	case "report test":
		return reportTest(e, cfg, *f.dryRun)
	}
	e.errf("unknown command %q\n\n%s", cmd, usage)
	return exitUsage
}

type cliFlags struct {
	staleAfter                      *time.Duration
	cfgPath, now, note, id, routine *string
	reviewFile, succeededBy, until  *string
	waitFor                         *time.Duration
	withdraw                        *bool
	request, noteStdin              *bool
	via                             *string
	acceptHold                      *bool
	client                          *string
	target                          *string
	here                            *bool
	asJSON, dryRun, exact, takeOver *bool
	discard, allowShare, keepStop   *bool
	awaitOnly                       *bool
	asLimit                         *string
	holdSince                       *string
	lanes, immediately, dropQueued  *bool
}

func splitPositional(args []string) ([]string, []string) {
	var pos []string
	for len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		pos = append(pos, args[0])
		args = args[1:]
	}
	return pos, args
}

type unsentReport struct {
	e      env
	events *config.Report
	note   string
}

func (u unsentReport) Report(_ context.Context, ev report.Event) error {
	if u.events.ReportsEvent(ev.Type) {
		u.e.errf("warning: the report was not sent: %s", u.note)
	}
	return nil
}

func reporter(e env, cfg *config.Config) report.Reporter {
	if cfg.Loop.Report == nil {
		return awayBatched(report.Nop{}, cfg)
	}
	if record, changed := configChanged(cfg); changed {
		return awayBatched(unsentReport{e: e, events: cfg.Loop.Report, note: record.note()}, cfg)
	}
	w, err := report.NewRecorded(*cfg.Loop.Report, cfg.Loop.StateDir)
	if err != nil {
		e.errf("warning: reports disabled: %v", err)
		return w
	}
	return awayBatched(withCompletionUsage(w, cfg.Loop.StateDir), cfg)
}
