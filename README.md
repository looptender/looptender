<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-hero-dark.webp">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-hero-light.webp">
  <img alt="looptender: a small dark-steel tender boat on mirror-still water connected by three taut tow lines to three larger vessels resting along a misty horizon, with a single studio-blue beacon on the tender's mast." src="docs/assets/looptender-hero-light.webp" width="1376">
</picture>

# looptender

**Looptender is the operations layer for agent work and automations.**

Its product direction is to coordinate what runs next, when and where it runs, and which configured resources it uses, while keeping progress, problems and decisions visible. Today, local supervision is the delivered foundation: waking idle sessions, handling structured failures with bounded retries, and handing off to a configured fallback after a small test request. Unified management of external schedules, opt-in Looptender-owned scheduling and allowance-aware work pooling are planned. The agent does the repository work; looptender never edits, commits to or merges a repository.

Latest release: **v0.4.0** (1 December 2026; [release notes](docs/releases/v0.4.0.md)), alpha. Every capability below is labelled **Released in v0.4.0**, **Released in v0.3.0**, **Released in v0.2.0**, or **Planned**; the [v0.4.0 notes](docs/releases/v0.4.0.md) and [changelog](CHANGELOG.md) are the authority on what v0.4.0 contains and which parts are verified only by fixtures.


> **Status: alpha.** looptender is alpha software, and every 0.x release, including v0.4.0, is alpha; it stays alpha until version 1.0. In practice: most behaviour is verified by fixtures, stand-in agents and CI rather than on real machines, commands, interfaces and saved-state formats can change between releases (the [release notes](docs/releases/v0.4.0.md) and [changelog](CHANGELOG.md) say what changed), and you should expect rough edges. What is and is not verified is in [Where it stands](#where-it-stands), [availability](docs/availability.md) and [testing](docs/testing.md). Report bugs on the [issue tracker](https://github.com/looptender/looptender/issues); report security problems as described in [SECURITY.md](SECURITY.md).

Unreleased source includes an explicit BB [shared-path observation](docs/shared-paths.md)
for saved references: bounded tracked-path intersection counts on a selected device,
with anonymous defaults and opt-in identifiers. The initial native profile is
Darwin-only; counts are not semantic conflicts, ownership or merge readiness.

## How it works

*Released in v0.2.0*

You talk to one coordinator per project. The coordinator splits work into lanes and reviews results. Around the coordinator, looptender serves as the local operations and supervision layer: today it wakes it, keeps it within limits you set, recovers it from structured failures, and holds it for you when a person is needed.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-model-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-model-light.svg">
  <img alt="Diagram: You, at the top, set goals and give approvals to a Coordinator session and receive holds when a person is needed. A supervision frame labelled looptender surrounds the coordinator: it wakes it, bounds it, recovers it, and holds for you when needed. Below the frame, the coordinator delegates to three Lane conversations, which sit outside supervision and are tracked by count and state." src="docs/assets/looptender-model-light.svg" width="960">
</picture>

Using the words in the [glossary](docs/glossary.md):

- **You** — Goals and approvals come from you. A **hold** sends nothing until a person acts.
- **Coordinator (a loop)** — The session you put under supervision. A session that delegates nothing is supervised the same way.
- **Lanes** — Child conversations a coordinator starts for parallel work, each on the model the coordinator chose for it. For a BB loop, looptender tracks their count and state so working lanes keep an idle coordinator from being woken, retries a failed lane only when opted in, and stops lanes only when a person asks (`stop --lanes`).

Supervision runs on the same machine as the agents from a single binary (macOS, Linux and Windows), using its daemon, a managed [service](docs/services.md) or an existing scheduler. The computer and the supervisor must be running for checks to happen; each session stays where it lives. See [architecture](docs/architecture.md) for boundaries and [loops across devices](docs/roadmap.md#loops-across-devices-planned) for planned multi-device work.

## What it handles today

*Released in v0.2.0*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-failures-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-failures-light.svg">
  <img alt="Diagram: one row per case and what looptender does. Limit reached: moves to the next configured route after a test request, or waits. Connection lost: checks reachability and waits offline; existing holds still apply. Turn failed: retries within a cap; unclassified errors never change routes. No progress: nudges within a cap, then holds. Needs a person: holds supervision and shows why in status and the panel. Caption: When the right move is not clear, looptender holds and asks you." src="docs/assets/looptender-failures-light.svg" width="960">
</picture>

- **Limit reached.** Waits for a reported reset, or moves to the next route in your ordered list after one small real request confirms that route works. Routes are an ordered list, not a balanced pool; returning to the first route is opt-in, and [preferred routes](docs/roadmap.md#preferred-routes-planned) are partly implemented. [Routes](docs/fallbacks.md).
- **Connection lost.** Checks configured reachability before recovery work and waits for a later check while the network is down, sending nothing. One real outage was observed; unattended lane recovery and the full network-cut procedure remain unverified ([evidence](docs/testing.md#observed-once-a-real-outage-2026-11-14)).
- **The machine sleeps or restarts.** Nothing runs while it is off. A [service](docs/services.md) or scheduler can run checks again afterwards, though that return is not yet verified live; `status` and the panel show what was recorded.
- **A turn fails.** Retries or re-prompts within a cap (a failed BB turn is retried by reference). An error looptender cannot classify from structured signals stays `unknown` and never moves the work to another route.
- **No progress.** Nudges a stalled session within a cap, then holds for a person. Optional deadlines, send limits and a Git-based no-progress timeout bound total work.
- **Needs a person.** Holds supervision and shows it in `status` and the panel until a person acts.

**When the right move is not clear, looptender holds and asks you.**

The panel's [Usage page](docs/dock.md#what-the-page-shows) and
[status diagnostics](docs/operations.md#withheld-check-and-send-counts) distinguish withheld-check
counts from current context occupancy. These records do not measure subscription
savings; cache reuse and provider accounting remain unknown. A separate
[explicit compact workflow](integrations/bb-plugin-keepgoing/skills/keepgoing/references/compaction-workflow.md)
(released in v0.4.0 as a source-only helper) supplies opt-in grants, durable attempts and continuity reconciliation; it is
never invoked by the supervisor and adds no automatic context policy.

**Usage conservation — Planned, high priority.** Keep useful work moving while
reducing avoidable subscription usage. The [roadmap](docs/roadmap.md#high-priority-conserve-subscription-usage)
covers measured usage by loop, lane and provider, cache-aware diagnostics,
redundant wakes/retries and duplicate work, lane overhead, safe context lifecycle,
and explicit user-selected model/effort policies. Each improvement must preserve
useful throughput and quality. Integrated continuous optimization is planned;
current diagnostics and the manual compact helper do not establish subscription
savings or authorize silent model downgrades.

**Consumer ranking — Released in v0.4.0 (fixture-tested; opt-in CLI).** `looptender usage-rank --evidence FILE`
(or `--collection-dir DIR`) projects explicitly supplied local records as JSON.
It ranks recorded token components only among matching provider and declared/observed
periods with complete metric coverage. Partial counts remain visible and unranked;
account/model attribution and subscription savings remain unavailable. See the
[ranking contract](docs/design/usage-measurement.md#read-only-consumer-ranking).

**Lane overhead attribution — unreleased (fixture-tested; opt-in CLI).** `looptender usage-overhead --evidence FILE`
attributes recorded lane tokens in an explicit, coordinator-written lane work export to
work, retries, duplicate assignments and lane startup, review and handoff overhead, with
acceptance, rework and latency per assignment; `--baseline FILE --candidate FILE` compares
two equivalent workloads and withholds any difference when useful work or quality dropped.
It makes no savings claim. See [lane overhead attribution](docs/design/usage-measurement.md#lane-overhead-attribution).

**Usage evidence — Released in v0.4.0 (fixture-tested; opt-in).** The Panel can read a bounded
local [measurement export](docs/design/usage-measurement.md) to show provider token
trends, observed duplicate actions suppressed, and controlled-pair estimates per
accepted work unit. Missing data stays unavailable. Opt-in `loop.usage_collection: true` adds bounded
BB Codex metadata collection after existing primary-thread checks, with durable
cursors and Panel freshness/coverage. It requires the matching BB plugin (v0.5.0);
no new service or model request is added. Installed acceptance and
subscription-quota savings remain unverified; estimates disclose their baseline,
coverage and author-attested quality/cache conditions. The file reader currently
supports macOS/Linux; other platforms show evidence unavailable.

## When a usage limit hits: takeover

- **Handoff into a new conversation** (*Released in v0.2.0*): For a BB loop, an opt-in fallback (`bb.new_thread`) can start a new conversation on another configured provider when a usage limit hits and move supervision to that conversation. Creation is opt-in per loop, capped per loop and spaced at least an hour apart, and covered by offline fixtures only. v0.4.0 also carries a useful source thread title into the successor at creation; see [naming scope and limits](docs/operations.md#bb-successor-thread-titles).
- **Ownership, child lanes and setup default** (*Released in v0.3.0*): The new conversation also takes over loop ownership, takes the old conversation's direct child lanes, and starts successor lanes for lanes blocked by the limit. The setup panel offers opt-in takeover when BB reports another usable provider, and quota `switch_at` thresholds can trigger fallback checks before exhaustion.

Takeover moves supervision to a new conversation; it does not mean work is never lost or duplicated. The previous conversation is left untouched and may still be retried by BB after its limit resets.

## What you see

- **The panel** (*Released in v0.3.0; expanded in v0.4.0*): One local page for every registered loop, served on `127.0.0.1` only with a per-run token and session cookie. Reviewed **Pause**, **Stop**, and **Resume** are enabled by default (`--read-only` disables all controls; `--allow-changes` adds routes, accounts, quotas, send-allowance editing, and binary adoption). Tested with offline fixtures and `jsdom`. [Panel](docs/dock.md).
  v0.4.0 also exposes reviewed per-loop list edits, bounded catalog-selected headless additions, and an explicit copy of standard routes through the panel API and each loop's Preferred routes card under `--allow-changes`, alongside panel mode indicators and collapsed advanced terminal commands; [scope and remaining interface work](docs/routes.md#per-loop-panel-api).
  The [panel layout](docs/dock.md#landing-view-and-evidence-limits) (v0.4.0) puts Setup map above categorized attention and adds Accounts summary/filter/density views; external BB question resolution, deadline editing and scheduler recovery remain backend gaps, with no installed rollout implied.
- **Plugin card** (*Plugin v0.5.0 released in v0.4.0; v0.4.0 in v0.3.0*): BB plugin v0.5.0 ships from the v0.4.0 tag as a separate installation (v0.4.0 shipped from the v0.3.0 tag), and v0.4.0 added the compact **Add to Looptender** modal, **Continue existing**, reboot-persistent service startup, single-line composer chips, weekly-limit status, build freshness lines, and sessionpipe visibility.
  Unreleased packaged [coordinator continuation guidance](integrations/bb-plugin-keepgoing/skills/keepgoing/references/continuation-handoff.md) directs the agent to transfer the existing loop and verify lane IDs when a person continues it, preserving holds for person resume/start. This adds no autonomous transcript discovery; installed/live workflow acceptance remains unverified.
  Plugin v0.5.0 preserves oversized pasted task text, reports UTF-8 byte counts, and uses the CLI's 1 MiB stdin task import limit throughout setup; [draft retention and larger-task limitations](integrations/bb-plugin-keepgoing/README.md#add-to-looptender). The matching v0.4.0 CLI preserves valid task bytes from stdin, `--task-file`, or `--task`: goal `task.md` is exact, while task-only `prompt.md` adds policy framing around the unchanged content. Blank-only tasks are rejected. Task-file imports, with or without a goal, require a regular file containing at most 1 MiB of valid UTF-8; symlinks to regular files are supported. Oversized or invalid input is refused unchanged before creating the setup directory. The interactive wizard accepts one task line, preserving its spaces/tabs but treating Enter (LF or CRLF) as the answer delimiter; import a file for multiline content. These storage guarantees require the v0.4.0 CLI, not only the plugin.
- **macOS menu-bar accessory** (*Menu app 0.2.0, source in v0.4.0; no separate app archive*): Developer build only; not included in CLI release archives. There is no Dock settings window or native HOME window yet. Grouped loop list, **Archive**, sessionpipe & quota summaries, panel opener, notifications, and build self-update checks. Loop ordering (menu app 0.2.0) uses saved meaningful activity within the existing status groups, with no new date labels; [ordering semantics](integrations/macos/README.md). Automatic BB display names follow the latest saved title for the current target; [custom names remain pinned](docs/operations.md#one-name-per-line-of-work).
- **Accounts, Routes and Account Router** (*Released in v0.3.0; expanded in v0.4.0*): Lists explicitly named accounts, local file login hints (plus bounded `--allow-changes` status checks and selection recovery), subscription quotas, guided route configuration, and a read-only **Account Router** overview card for `looptender router`. Saved usage and quota for connected signed-in Codex and Claude Code accounts, and connected Antigravity accounts, refresh by default about every 15 minutes with model-free reads only while the menu or a panel is running; `accounts usage-polling --default off` turns it off. When upgrading, an account paused in an earlier build is read again if eligible (pause it again, or use `--default off`); when a selected program updates in place on an eligible account, a default grant is issued (including over an older non-matching manual grant); an earlier build, after a downgrade, runs default grants already written as ordinary grants and does not know the off switch. [Accounts](docs/accounts.md#usage-kept-current-by-default).
  v0.4.0 Accounts refinements add advancing reading ages and reset countdowns, remaining quota, and explicit ended/unavailable states; a passed reset requires a new reading to confirm capacity. Explicit per-selection automatic model-free reads share the panel/menu cache with bounded cadence and backoff; the v0.4.0 menu or a non-offline panel/dock process must remain running. See [automatic usage](docs/accounts.md#automatic-selected-context-usage).
  v0.4.0 Accounts panel presentation also adds pre-click panel mode indicators (`Full mode`, `Controls mode`, `Read-only mode`), management-mode entry guidance (including macOS menu bar items) instead of non-full dead-end reconnect buttons, platform sign-in limit notes, and collapsed explanatory/secondary details without changing backend APIs, native app behavior, or claiming broader brand/dock overhaul completion.

Connection guidance (v0.4.0) makes the provider-owned choice explicit:
choose Google or email on Claude's or Codex's sign-in page when offered for that
account. Successful CLI connection prints selected-account login-check and usage
commands; it does not automatically fetch usage or enable polling. Antigravity
isolated sign-in remains unsupported. This is guidance for existing flows, not
new SSO support or installed-account acceptance; see [connecting accounts](docs/accounts.md#connect-a-subscription-from-a-terminal).

## Next owner priorities

*Planned; the existing v0.4.0 features above remain separate.*

- **A native macOS HOME:** a useful overview graph of loops, their recorded lanes, accounts and configured fallback relations, alongside a separate configurable Accounts list. The graph must distinguish observed work, configured relationships and unverified account assignments. Windows/Linux desktop equivalents are deferred; the portable CLI, core and browser panel remain supported work.
- **Allowance-aware orchestration:** build real account pooling, preferred-route selection and lane distribution from explicit memberships and fresh structured allowance evidence. Today's catalog, ordered routes and automatic usage polling do not implement a pool; BB cannot select an account per thread. The first pooling slice is a pure Codex-evidence preview with explicit account/allowance IDs and complete occupancy, without a reader, CLI or dispatch; reservations and adapter binding remain future work.
  v0.4.0 also contains an unconsumed quota-ingestion bridge tested with fictional storage and a stand-in reader. It preserves the original local request/publication proof and a single acquisition claim across recovered Begin handles; it does not add a real persistence backend, runtime collector, pooling permission or dispatch. [Source boundary](docs/accounts.md#offline-quota-ingestion-bridge).
- **Shared work intensity:** Low, Medium, High and Unleashed are planned configurable profiles with independent scope, holds, spend, reserve, effort and concurrency bounds. They require a preview and stale-data policy; no label grants unlimited work, clears a hold or changes existing permissions.
- **Find inefficiencies:** identify idle eligible capacity alongside authorized backlog, stranded or duplicate work, repeated/status-only wakes, rework, review/CI waits and stale polling from scoped structured evidence. Distinguish observations from suspected causes and measure overhead; recommend improvements in useful outcomes rather than maximizing tokens or utilization. Detection grants no adjustment authority. The [first read-only slice](docs/design/orchestration-policy.md#next-independent-implementation-slice-read-only-efficiency-findings) reuses existing records; it does not add an automatic dispatcher or replace the account/assignment stores.
- **Configurable work sources:** planned repo-docs default with optional issue/project/structured/ledger adapters later. The coordinator interprets prose; supervision checks explicit item/revision/authority bindings. v0.4.0 adds an explicit [Markdown work register](docs/project-work.md) around the [read-only coverage projection](docs/design/orchestration-policy.md#first-coverage-slice-read-only-bound-inventory). Only its strict structured block is interpreted; source discovery, arbitrary prose interpretation and automatic task admission remain unimplemented.
- **Unified automation management and scheduling:** plan one view of schedules, run history, enabled state, dependencies/concurrency, outcomes and scoped controls across configured tools. Looptender will manage supported external schedules and offer opt-in owned schedules for explicitly new/adopted jobs, with one execution owner per job. Calendar/interval triggers, bounded missed-run policies and restart reconciliation belong to the planned contract. This is a [planned design track](docs/design/orchestration-policy.md#unified-automation-management-and-scheduling-planned), not implemented job management or permission to enable/move existing jobs.
- **Useful-work continuation:** a coordinator should revisit the authorized backlog when its current assignments settle, continue independent offline work while a particular action awaits approval, and report the remaining gaps. Active lanes and finished assignments alone do not prove useful delivery or exhaust the roadmap.

See the [orchestration policy and acceptance plan](docs/design/orchestration-policy.md) and [roadmap priorities](docs/roadmap.md#owner-priorities-and-implementation-boundaries). These are design requirements, not installed controls, automatic task selection or new conversation-creation authority.

## Keeps running while you update

*Released in v0.3.0*

- **In-place build adoption:** On macOS and Linux, a running daemon whose start path now points to a newly installed build checks file ownership, permissions, handover support, state format and configuration validation, then replaces itself in place (`daemon-shutdown`). State, holds, owner and send counts stay untouched, and a build that fails any check is refused while the daemon carries on. Windows daemons keep their build.
- **Low-disk notices and whole-line writes:** Warns when the state volume falls below the larger of 1 GiB or 2% free space and reports an error below 100 MiB, sending one notice per episode with a recovery margin so free space hovering at a threshold does not repeat alerts. Append logs take a lock and write whole lines only, saved session records are replaced whole, and build adoption waits while the volume is nearly full.

## What it never does

*Released in v0.2.0*

- Edit, commit to or merge a repository.
- Read your conversation to make a decision.
- Log in, create accounts or copy credentials during supervision.
- Call a model through a connection of its own.

looptender runs your installed agent tool with the logins and permissions you already set up, including when it sends one small test request before a handoff.

**Stop and pause always win.** Once configuration is verified, a stop is handled before anything else on every check, even while a loop is paused, disabled, completed or awaiting a person.

For an existing tagged local claim, macOS and Linux can save a restrictive hold even when the configuration is missing. Unreleased source also records a goal and assignment evidence for a non-BB coordinator under such a claim. Unreleased source adds person-approved [local claim enrollment](docs/operations.md#local-claim-enrollment-unreleased-macos-and-linux) (request, then a person's approval in the dock with the system's Touch ID or password check through a signed [presence helper](docs/presence-helper.md) that no release ships yet, so released builds refuse grants; withdrawing needs none of this); supervision of an enrolled loop is pending. See [restrictive local controls](docs/operations.md#restrictive-local-controls).

## How this differs from built-in loops

Agent tools have their own loops, retries and background agents, and each knows only its own tool. looptender runs on your machine outside any one tool and watches sessions in several of them. You do not do your development through it, and it is not another chat interface: each session stays where it lives, and looptender only watches, wakes, bounds and holds it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/looptender-tools-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/looptender-tools-light.svg">
  <img alt="Diagram: one machine with four groups of agent tools side by side, each keeping its own session: BB threads, headless Claude Code and Codex, standalone Grok Build (formerly Cursor) and Antigravity CLIs, and custom or sessionpipe agents. Below them, one looptender supervisor on the same machine connects to each session to watch, wake, bound, and hold. Caption: The session stays where it lives." src="docs/assets/looptender-tools-light.svg" width="960">
</picture>

## Works with

Supervision runs on the same machine as the agent tool. None of these adapters attach to a chat already open in an IDE window.

| Tool | Status | How it runs |
| --- | --- | --- |
| **BB threads** | Released in v0.2.0 | Existing thread you pick; lane awareness, retrying a failed turn by reference, and the separate BB plugin. |
| **Claude Code** | Released in v0.2.0 | Headless sessions started and resumed by exact session ID, with wakes, bounded re-prompts, fallbacks, limits and reports (no lane support). |
| **Codex** | Released in v0.2.0 | Headless sessions started and resumed by exact session ID, with wakes, bounded re-prompts, fallbacks, limits and reports (no lane support). |
| **Grok Build CLI (formerly Cursor)** | Released in v0.2.0 | Primary-only standalone runner with exact session resume; failures stay unclassified and it cannot be a fallback. Shared offline conformance (v0.4.0) covers applicable cases with fictional CLI stand-ins; typed errors and waiting are unsupported. |
| **Antigravity CLI** | Released in v0.3.0 | Primary-only ACP adapter with exact session resume and model-free `/usage` quota reads; cannot be a fallback. [Details](docs/antigravity.md). |
| **sessionpipe** | Released in v0.3.0 (nudges, re-prompts, stop & takeover: Planned) | Reports tier-0 loop state to a configured receiver (unreleased: announces the report stream once, with later test reports preserving its lifecycle; GUI attention-display compatibility remains open); observes a tier-0 session file without sending by default, with separate explicit idle waking (`wake_only`), surfaced in the panel, macOS menu and BB plugin. v0.4.0 input validation rejects malformed sequences and reports persistent Unknown after attention tracking overflows or reader continuity is lost; no event-based recovery is supported; current receiver/GUI/phone acceptance remains open. Unreleased Darwin/Linux source adds opt-in one-slot pending reports with explicit bounded flush for qualified retained receivers; best effort remains the default. [Details](docs/sessionpipe.md#pending-report-recovery-source-only). |
| **Agents defined in configuration** | Released in v0.2.0 | Describe another command-line agent (`adapter: custom`) by its status and resume commands; tested with stand-ins only. |
| **Remote alerts** | Released in v0.3.0 (`TG5` chat steering: Planned) | Telegram bot pairing/topics/reviewed controls (`TG1`–`TG4`), plus Slack, Discord, ntfy and Pushover presets; local fixtures only. [Telegram](docs/telegram.md). |
| **Loops across devices** | Planned | Cross-device fleet coordination and remote panel access; design-only and not built. [Roadmap](docs/roadmap.md). |

Source-only opt-in [BB push reporting](docs/configuration.md#bb-push-reporter-unreleased-source) connects existing needs-person, child-error and completion events to a pinned BB conversation. It is not installed/live delivery acceptance; BB preference checks are not atomic with send.

Unreleased: [Grok Build operation ownership](docs/cursor.md#operation-ownership-unreleased)
serializes observation, session writes and launch-version publication. A sender
reserves admission before waiting up to one second for an existing observation;
new readers yield and another sender refuses immediately. This requires
cooperating upgraded callers and adds no
provider, reset or fallback capability.

Grok Build naming: the existing `cursor` adapter still runs `agent`; this does not
establish support for the new Grok Build TUI. See the [rename and compatibility
boundary](docs/cursor.md).

Telegram pairing and outgoing test alerts do not start incoming polling. For `/status`, `/help` and phone buttons, the person starts `looptender telegram poll` or installs the supported background service; see [pairing and incoming replies](docs/telegram.md#pairing-alerts-and-incoming-replies-are-separate).

What has been verified for each, and what is still open, is in [availability](docs/availability.md).

## Install

*Released in v0.4.0*

The latest release is **v0.4.0** (1 December 2026; [release notes](docs/releases/v0.4.0.md)), and it is alpha. Install with Homebrew (the tap's formula is updated only after a release is published, so until then `brew` installs the previous release; a release archive works at once):

```sh
brew install looptender/tap/looptender
looptender version
```

macOS on Apple silicon is the verified installation path; Intel macOS and Linux installations remain unverified. For other platforms, download archives and `checksums.txt` from the [v0.4.0 release page](https://github.com/looptender/looptender/releases/tag/v0.4.0). The archives are not signed or notarized: check each one against `checksums.txt` (see [verifying a download](docs/releases/v0.4.0.md#unsigned-archives-and-the-checksum)), and prefer Homebrew on macOS. The executable inside the archives is still named `keepgoing`. Installing a release does not install the BB plugin or the macOS menu, and does not upgrade an already running supervisor.

Or build from source with Go 1.24 or newer:

```sh
go install github.com/looptender/looptender/cmd/looptender@main
```

That installs source from `main` as `looptender`. Release archives, including v0.4.0's, carry the binary under its earlier name, `keepgoing`; Homebrew adds the `looptender` link; see [installing looptender](docs/install.md) for development builds and the BB plugin.

## Quick start

Sign in to a supported agent CLI first, or use an existing BB thread. From a Git project with at least one commit. The BB setup form uses the thread workspace; [workspace refusals](integrations/bb-plugin-keepgoing/README.md#add-to-looptender) distinguish confirmed non-Git metadata from the CLI’s commit/readability checks:

```sh
looptender init
```

1. Choose a task, an agent and operating limits. The default is one agent with no fallbacks. Since v0.4.0, a new setup also spaces idle wakes that change nothing (`progress.idle_spacing`, 10 minutes doubling to 50 at most; `--no-idle-spacing` leaves it out, and the saving is unmeasured).
2. Review the plan. Creation writes a **disabled** private setup outside the checkout; it runs no agent, probe, login or scheduler.
3. Run the `doctor` command setup prints, and read its warnings.
4. Run the printed `start --foreground` command to enable and supervise the loop, or `--background` to detach. Background mode installs no service.

Then, with the configuration path setup printed (this one is fictional):

```sh
looptender status -c /private/example-loop/looptender.yaml
looptender pause -c /private/example-loop/looptender.yaml --note "reviewing by hand"
looptender resume -c /private/example-loop/looptender.yaml
looptender stop -c /private/example-loop/looptender.yaml
looptender complete -c /private/example-loop/looptender.yaml --note "Task verified"
```

`stop` stops the supervised conversation at the next check (`--lanes` also stops the conversations it started); `complete` records a declaration, not a verification (in v0.4.0 it [binds to the current goal revision](docs/goals.md#completion-declarations)); `resume` clears the holds a person or looptender set. v0.4.0 refuses Resume when the configured deadline is already reached, with an instruction to review `loop.limits.deadline`; it never extends or removes that deadline. BB diagnostics label completion as a declaration for that loop, not verification of current project or thread work; new messages do not clear its hold. Enabled registrations still block duplicate attachment while held or archived. Plugin v0.5.0 status refreshes on return as well as polling, retains partial observations with explicit age, and keeps controls unavailable on failed coverage; [refresh bounds](integrations/bb-plugin-keepgoing/README.md#what-it-shows) are fixture-tested only. Disk warnings without usable measurement evidence say unverified rather than asserting current low space; see [diagnostics](docs/operations.md#bb-loop-and-disk-diagnostics). The [setup guide](docs/setup.md) covers scripted setup, accounts, limits and Windows; [operations](docs/operations.md) covers every control.

In v0.4.0, `looptender runs --state-dir /private/example/state --cooperative-daemon-sample` explicitly queries a [cooperating daemon acquisition sample](docs/run-discovery.md#cooperating-daemon-acquisition-sample). Ordinary `runs` remains file-only. The optional sample is not a kernel holder, actor permission or blocking run; run references remain unavailable. Unsupported platforms/filesystems and older or adopted daemons return unavailable. No control changes follow from it.

Unreleased `looptender runs -c example.yaml --delivery` shows the selected loop's [cached PR observation](docs/pr-delivery.md) beside recorded runs. It performs no capture and attributes the observation to no run. The flag requires one configuration-bound loop; panel, per-lane and live delivery acceptance remain open.

Unreleased source lets a BB coordinator bind an assignment to an explicitly selected Antigravity runner. The private review uses existing local records and keeps aggregate coverage partial. Status and panel loop detail can also explain a recorded permission interruption for the selected Antigravity primary turn. See [saved interaction hold](docs/antigravity.md#saved-interaction-hold) and [selected runner assignment review](docs/assignments.md#review-a-selected-antigravity-runner-unreleased).

v0.4.0 includes an explicit [Markdown project work register and reconciliation command](docs/project-work.md) (source-only helper). Its canonical Python core lives in `tools/continuity/core`, outside BB. The manual [standalone filesystem inspector](docs/project-work.md#standalone-filesystem-inspection-source-only), `python3 -B tools/continuity/inspect_work.py --work /private/example/WORK.md`, requires Python 3.9+ on macOS/Linux and no BB installation or identity; Windows is unsupported. Existing skill commands use a generated archive of that same core. A separate manual [offline projection](docs/project-work.md#manual-offline-projection-source-only) compares explicitly supplied declarations, preserves finding history and exposes conditional independent work; its output never grants continuation authority. A coordinator keeps stable work IDs, owners, acceptance and concrete waits in private `WORK.md`, then runs `init`, `read`, `check` or `checkpoint`. Local findings remain useful without runtime captures; supplied captures reuse the existing coverage/assignment bindings. Generated handoffs preserve full private text and prior snapshots. Local work has no item-count or per-item reference-count ceiling within the documented byte bound; an unsupported runtime coverage bridge stays explicitly unavailable without omitting work. The guide includes one-time recovery from available context and handoffs. This agent-operated helper adds no automatic turn-end hook, dispatch, runtime hold clearing or completion proof. BB plugin v0.5.0 adds [explicit continuity enrollment](docs/project-work.md#explicit-bb-enrollment-source-only): exact-tuple next-session pointers and packaged read-only host checks at startup and matched lifecycle events. It discovers no registers and never changes controls. Unknown transport outcomes quarantine automatic checks across reload while preserving session pointers and manual reconciliation. Correlated physical settlement releases only its exact token even if the observation is superseded; stale summaries remain rejected. Prospective host receipts allow explicit exact-attempt reconciliation after a lost reply, with atomic consumed-identity readback and no automatic redispatch. Legacy or unreceipted attempts remain quarantined; bounded metadata storage refuses without eviction. Automatic reconnect, orphan recovery and installed acceptance remain open.

In v0.4.0, native `memory setup --all --preview --json`, `memory inspect`, and `memory brief` provide a [manual memory setup preview and complete structured brief](docs/project-work.md#native-memory-preview-inspection-and-brief-source-only) (source-only helpers). The executable embeds the exact canonical helpers and their verified resource manifest; Inspect/brief require Python 3.9+ on macOS/Linux; setup captures configuration without invoking Python and reports interpreter availability separately. Windows memory commands remain unsupported. Normal use needs no checkout or BB. An explicit trusted `--source-root` remains a development override; failure never falls back to another package. Setup v2 includes both normal current and legacy setup roots, preserves ordered selected registry/config occurrences, and captures applicable fallbacks and explicitly selected standard routes. Repeatable `--setup-root` and `--saved-service-state-dir` select additional finite sources. Public output uses opaque refs, private output adds only identity/source metadata, and missing inventory/global coverage remain unavailable. Inspect/brief retain v1. An optional `loop.memory` resource binding lets `memory inspect -c` and `memory brief -c --private` select WORK with an expected register ID and strict before/after configuration captures; see [selected-config memory](docs/configuration.md#memory-resources). The reader does not create or migrate bindings; older binaries reject configs containing the new field. The v0.4.0 `init` writer accepts [memory resource flags](docs/project-work.md#new-loop-memory-bindings) for a new private setup only. `memory setup --all --preview` persists nothing. The [direct-only existing-config upgrade](docs/project-work.md#direct-only-existing-config-memory-upgrade) adds a separate explicit `--apply --expect` operation for one private external config, under an operator-controlled launch and single-writer premise. It refuses known resident/service/scheduled/client profiles, compares selected files to a retained startup-file observation without claiming loaded-image proof, and leaves deployment and all-loop coverage unverified. This is a dependency toward all configured existing and new loops receiving housekeeping through normal setup/upgrade, not installed or recurring coverage. No hooks, timers, control changes or automatic semantic writes are added.

The v0.4.0 setup command uses the canonical [reference producer](docs/project-work.md#finite-setup-reference-production-source-only) to account for these roots and saved-service declarations without per-loop enrollment. Public output relates current/legacy roles to opaque source refs; private output retains complete selected-source provenance. Combined coverage includes failed sources even when they yield no config references. Unselected custom locations, resident compatibility and all-loop deployment remain unknown. Generated references cannot authorize upgrades or supply launch profiles.

Unreleased source also adds pointer-only [`memory-dir`](docs/project-work.md#project-scoped-memory-directory-and-migration) binding (`looptender memory-dir set|show|clear` and `init --memory-dir` / `--no-memory-dir`, carried forward on `init --succeeds`), stat-verified surfacing of `memoryDir`, `decisionsRecord`, and `loop.memory` pointers on full `prompt_goal` wakes and handoff briefs without opening any file, an explicit operator-invoked `looptender memory migrate` command that consolidates legacy folders into a private project-scoped directory with conflict checks and a metadata-only manifest, and the operator-only `looptender cortex init|status|link|unlink|manifest` CLI for canonical project memory (`<Cortex root>/<slug>/memory`, by default `~/.config/looptender/projects`; see [where Cortex lives](docs/project-work.md#where-cortex-lives)) with safe opt-in Claude Code directory linking/unlinking on Unix, optional `--bind-loops` loop pointer binding, and automatic binding during `looptender init` for registered Cortex projects unless `--no-memory-dir` is passed (never invoked by supervision). The local `cortex manifest` command and pure manifest diff API provide metadata comparison, not remote sync or signer attestation; JSON retains relative filenames and digests even when host paths are redacted. The separate unreleased [`cortex records --file FILE`](docs/cortex-records.md) command validates optional fenced memory records offline, with counts-only defaults and an explicit private handoff preview or scope packet (exact requested scopes plus records whose supplied `appliesTo` matches one) with full membership inventory and byte binding; scope membership and `appliesTo` are supplied metadata, and supplied provenance and supersession never grant authority. Its opt-in [manual feedback workflow](docs/cortex-records.md#manual-feedback-workflow-unreleased-source) connects supplied observations, bounded proposals, revision-bound evaluation receipts and explicit recorded dispositions; stale bindings refuse and partial/conflicting evidence remains inconclusive. It writes nothing and does not implement automatic improvement, canonical promotion or verified effectiveness. The unreleased [coordinator feedback procedure](integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md) consumes these records during explicit authorized review, reuses prose or already-enrolled typed WORK, and separates execution, review and unknown-attempt reconciliation. Fictional CLI tests do not establish live agent compliance or recurring improvement. The agent-invoked [`cortex recall`](docs/cortex-recall.md) reads the loop's named memory directory read-only and returns a bounded JSON digest or query matches, also as an MCP tool (`--mcp`); full wakes and briefs ask agents to read Cortex before conversation history. The separate source-only [`cortex skills inventory`](docs/cortex-skills.md) observes five user skill layouts and optional project layouts offline, with redacted text/JSON and opt-in private names/paths; harness discovery verification and ownership attribution are deferred. Additional provider links and optional encrypted/remote Cloud Cortex sync across devices remain [planned](docs/roadmap.md#owner-priorities-and-implementation-boundaries). The source-only [continuity audit and external pilot protocol](docs/cortex-continuity-evaluation.md) distinguish pointer delivery, observed reading and correct application; fictional local controls do not establish live consumption or improved outcomes.


Wake guidance (v0.4.0) instructs coordinators to inventory the whole authorized backlog before `await-user`, keeping approval-dependent actions held while independent work proceeds under existing controls. The owner thread may [withdraw only its own unchanged obsolete question](docs/operations.md#withdrawing-the-sessions-own-question) with `await-user --withdraw --note`; underlying or changed holds remain protected. This is not general resume or completion renewal. [Prompt adoption and remaining runtime gaps](docs/coordinating-lanes.md#use-lanes-to-advance-independent-work) are separate from source guidance.

v0.4.0 includes a read-only [`pr-ready` helper](docs/pr-ready.md) beside `ci-wait`. It prints a commit to pin only for its conservative supported evidence subset; queue policy and head-only CI evidence remain unsupported.

Unreleased source adds a read-only [`outcome` command](docs/outcomes.md) that shows one pull request as six separate stages (implemented, reviewed, checked, merged, installed, verified), each from its own evidence and naming the commit it applies to: a green pull request is never shown as merged, nor a merge as installed. Install and verification evidence are read only from an install directory and a verification file you name. No panel view yet.

Unreleased source also provides explicit per-loop [`delivery track/capture/clear`](docs/pr-delivery.md) and cached CLI status or explicit single-loop `runs --delivery` for already initialized loops. Capture is a bounded single acquisition pass (up to six GitHub requests) with independent observations, not readiness or permission; no automatic queries, notices, run attribution or live acceptance is implied. The source panel UI offers an explicit selected-loop “Read saved PR observation” action with identifiers shown, using the separately versioned local endpoint; unsupported versions report unavailable. Ordinary panel aggregate reads skip this optional delivery cache; CLI status continues to read it.

### Withdraw only a reviewed completion

v0.4.0 on Darwin/Linux adds an external person-operated
[`client prepare-completion-renewal` / `client apply-completion-renewal`](docs/operations.md#completion-only-renewal)
pair. It withdraws one pinned completion while retaining historical notes,
questions and completion evidence, including legacy records without a goal.
It refuses other active holds and stale evidence. Ordinary later checks may
wake the existing target; this is neither acceptance nor a general resume.
An installed v0.3.0 binary does not provide these commands; native Dock/menu
Resume uses the broader resume operation. v0.4.0 also supports a
[person-issued completion-only delegation](docs/operations.md#completion-only-delegation)
to one named, non-target BB caller. Read-only review leaves legacy tickets intact;
explicit issuance opts that loop's operation slot into version2. A retained chat
instruction is not a runtime grant: a genuine external terminal issuance step
is required before leaving the delegate to act. This does not deliver recovery
from an already-AFK chat instruction or add automatic retries.
No installed-loop, Windows execution or power-loss durability is claimed.

## Where it stands

- **Latest release:** v0.4.0 (1 December 2026; [notes](docs/releases/v0.4.0.md); alpha). The [v0.3.0 notes](docs/releases/v0.3.0.md) remain for the previous release.
- **Verification evidence:** Most recovery, router, Telegram, fallback, and panel behaviours are tested offline against fixtures and stand-in agents. The full live walkthrough (setup through multiple turns, hold, restart, recovery and completion) remains unfinished.
- **Observed network outage:** One unplanned real outage was observed on 14 November 2026 on one machine (down 1h 21m 57s): four checks waited and sent nothing, and the first check after recovery sent one re-prompt. Lane recovery and the full network-cut procedure remain unverified.
- **Cross-device fleet and remote access:** Planned, not built. Today supervision and the panel run only on the machine where the agents live.

## Learn more

- [A tour of looptender](docs/overview.md): models and accounts, fallbacks, the prompt, the panel, alerts, what it does and its limits.
- [Availability](docs/availability.md): what is released, in source and verified.
- [Setup](docs/setup.md), [configuration](docs/configuration.md), [operations](docs/operations.md), [diagnostics](docs/diagnostics.md) and [services](docs/services.md).
- [Fallbacks](docs/fallbacks.md), [accounts](docs/accounts.md), [the standard route list](docs/routes.md) and [the panel](docs/dock.md).
- [Explicit duplicate-goal comparison](docs/goal-duplicates.md) (unreleased, selected local metadata only; no semantic work inference or automatic controls).
- [Shared agent engineering workflow](integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md) connects the source skill and coding handoffs; installed distribution, agent compliance and outcome improvements remain unverified.
- [Coordinating lanes](docs/coordinating-lanes.md), [goals](docs/goals.md), [transfer](docs/transfer.md) and [the BB plugin](docs/install.md#the-bb-plugin). Goal JSON imports accept up to 3 MiB without truncation (v0.4.0); existing field limits and the separate 1 MiB retained-history cap still apply.
- [Architecture](docs/architecture.md), [glossary](docs/glossary.md), [roadmap](docs/roadmap.md), [testing](docs/testing.md), [release verification](docs/release-verification.md) and the [changelog](CHANGELOG.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for commit sign-offs and the short [contributor agreement](CONTRIBUTOR_LICENSE_AGREEMENT.md). Use fictional data everywhere, and keep documentation clear about what is implemented, released and verified ([capability and documentation review](docs/testing.md#capability-and-documentation-review)).

The unreleased source adds an optional [service entry budget](docs/services.md#opt-in-service-entry-budget-unreleased-source) for newly prepared Darwin/Linux user services. It reserves entries before startup and requires an explicit person reset after a committed exhaustion latch; existing services stay unarmed. Native Linux clock and installed-service acceptance remain unverified by local source fixtures.

## License

looptender is **source-available** (not OSI-approved open source) under the [Sustainable Use License 1.0](LICENSE).

- **Permitted without a fee:** Personal use, ordinary internal company use supervising your company's own agents, using your own installation in consulting or client work, and inspecting or modifying the source for a permitted use.
- **Separate agreement required:** Selling or commercially redistributing looptender or a modified version, incorporating its implementation into a commercial product (such as an IDE, agent host or managed service), or offering it as a paid hosted service.

An agent or tool that makes itself supervisable, or that calls a permitted looptender installation through its command line and JSON output, does not by itself require a commercial agreement. See the [licensing guide](LICENSING.md) for the open boundary pledge, licensing FAQ, examples, and commercial inquiries; the license text governs.

Stored prompt files are bounded to 4 MiB of nonblank UTF-8; their policy records
are bounded to 16 KiB. These local read budgets (v0.4.0) are not provider or
final-message limits. Refused files are left unchanged, never truncated. An
unavailable policy record uses the already-read prompt without policy updates;
an unavailable prompt refuses composition. See [prompt-file limits and recovery](docs/setup.md#prompt-file-limits-and-recovery).
