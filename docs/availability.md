# Availability and verification

What each part of looptender does today, which release it is in, and what has and has not been verified. The [README](../README.md) gives the short version.

## Where it works best

BB threads get the most: lane awareness, retrying a failed turn by reference, and the BB plugin. Coordinators still own [reconciling existing lane obligations](coordinating-lanes.md#reconcile-existing-lanes-before-parking-the-coordinator): idle/error/archive status is not completion, and newer owner direction requires explicit assignment review rather than automatic dispatch or hold clearing. Headless Claude Code and Codex sessions get the general behaviour (wakes, limited re-prompts with exact session resume, routes, limits and reports) but nothing for lanes. Grok Build and Antigravity run as standalone first routes only and cannot be fallbacks ([Antigravity details](antigravity.md)). A session sessionpipe reports can be [observed](sessionpipe.md#observed-sessions) (v0.3.0): looptender reads its state and holds or reports, and sends it nothing unless the loop opts in to waking it when idle. Agents defined in configuration have been tested only with stand-ins. Much of the rest is fixture-tested and the full live walkthrough is unfinished; the table below says what has been verified where.

In v0.3.0, a recognized structured Claude error takes precedence over a success flag or exit zero in turn status and fallback probes. This is covered by local fixtures; it does not establish live provider behavior.

Generic process adapters retain at most 1 MiB of command stdout in v0.3.0. Overflow reports an unknown outcome; it is not treated as a configured rate-limit exit. Excess bytes are discarded while the command finishes under its existing timeout. Headless Claude Code and Codex observations read at most 8 MiB of a completed turn; larger output stays unknown and supplies no session or limit evidence. Their private output files are not size-capped. These bounds do not add descendant cleanup or an automatic retry guarantee.

## What is released, in source and verified

**Version guide: CLI [v0.4.0](https://github.com/looptender/looptender/releases/tag/v0.4.0) + BB plugin v0.5.0 (macOS menu app 0.2.0, source only), from the same tag; alpha.** It is distributed under the [Sustainable Use License 1.0](../LICENSE). Its [release notes](releases/v0.4.0.md) say what is new, what changes on upgrade and how to go back to v0.3.0, which is not a simple downgrade because saved state moves one way. Release evidence is [recorded here](release-verification.md#v040-release-and-package-evidence); the earlier [v0.3.0 notes](releases/v0.3.0.md) and [v0.3.0 evidence](release-verification.md#v030-release-and-package-evidence) stay as they were. Check `looptender version` (or `keepgoing version`) for the installed package. Installing a release does not upgrade a separately deployed supervisor executable or install the BB plugin or macOS companion.

v0.3.0 adds `looptender session reset` to deliberately forget a saved Claude Code, Codex or resumable defined-agent session. It sends nothing and clears no hold; see [reset behavior and refusals](operations.md#starting-a-new-conversation-on-purpose).

v0.3.0 CLI `pause` can preserve malformed control bytes in a restrictive freeze on macOS/Linux. Ownership remains unknown and no repair or resume is available. Windows refuses this operation. See [damaged-control limits](operations.md#damaged-control-pause-freeze).

v0.3.0 headless runner completion requires wrapper protocol 3 (previously 2). Before upgrading from v0.2.0, stop supervision and let old detached turns finish, or use owned stop and confirm actual exit, then replace/restart. The handshake protects new launches only; see [completion and upgrade limits](operations.md#owned-headless-cancellation).

| Surface | What you can use | Verification boundary |
| --- | --- | --- |
| Core CLI | Setup, start, controls, bounds, diagnostics, goals, archive, Account Router, and BB transfer | v0.3.0 adds `looptender` naming, Account Router, `switch_at`, headless outage recovery, and the rest in its [notes](releases/v0.3.0.md); broad offline tests, with partial live BB evidence |
| Headless Claude Code / Codex | New sessions, saved-session resume and configured account environments | Implemented; full live multi-turn, cancellation, outage recovery and separate-account handoff checks remain open |
| BB plugin | Setup, Continue existing, status, controls, reboot-surviving service install, and transfer for plugin-created loops | Separate installation (v0.5.0 at the `v0.4.0` tag); newer UI flows are fixture-tested, with live deployment verification open |
| macOS menu preview | Narrow grouped local loop list; pause, stop, resume, archive and build updates after a native confirmation showing the panel's review | Developer build only; no confirmation answered by a person yet; packaging and accessibility verification remain open |
| Panel page | `looptender panel` (controls enabled by default; `--read-only` disables them) and `looptender dock`: a local page for every registered loop on 127.0.0.1 only, Accounts & Routes editors, Usage/Versions/Archive views, and (`--allow-changes`) reviewed per-loop binary replacement | Released in v0.3.0; Go `-race` + `jsdom` fixtures only. Configuration, a tray item on other platforms, installation and remote access are planned |
| Grok Build CLI | Primary-only adapter, guided setup and doctor checks (since v0.2.0) | Offline fixtures; one CLI version inspected on macOS, with one live walkthrough of first turn, resume and stop; cannot be a fallback; existing IDE-chat attachment remains open |
| Agents defined in configuration | `adapter: custom` (since v0.2.0): describe another command-line agent by its documented interface ([format](configuration.md#an-agent-defined-in-configuration)) | Offline fixtures with stand-in agents; no real agent has been run from a definition, and guided setup does not create one |
| Antigravity CLI | Primary-only ACP adapter (`adapter: antigravity`, `agy acp --stdio`), doctor checks, and model-free `/usage` account quota (v0.3.0) | Offline fixtures + live `agy 1.5.13` macOS checks (`initialize`, 2-turn `session/new` → `session/resume`, `/usage`); cannot be a fallback; guided setup creates disabled loops; installed macOS two-turn/resume/stop evidence is recorded; live macOS permission holds and manual same-session report completion verified; unattended permission recovery, installed Linux/Windows checks, chat-only questions and existing IDE-chat attachment remain open |
| Account Router | `looptender router start\|stop\|status\|service` local HTTP proxy and read-only Panel Router card (v0.3.0) | Offline fixtures and stand-ins only; live multi-account failover through the router proxy remains open |
| Sessionpipe | Released in v0.3.0: reporting loop events to a sessionpipe receiver (`loop.report.format: sessionpipe`); observing one session read from a tier-0 file sink (`adapter: sessionpipe`); opt-in waking of that session when it is idle (`sessionpipe.send: wake_only`, through `sessionpipe ask`); `init --agent sessionpipe` and doctor checks ([details](sessionpipe.md)) | Observing checked once live, on one real headless Claude Code session in an isolated lab ([evidence](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)); no wake delivered to a real session yet; otherwise fixture-tested with stand-in receivers, events files and a stand-in sessionpipe command; no real receiver or phone yet. Planned: nudges, re-prompts, stopping and takeover through sessionpipe; error classes and usage are not read |
| Slack, Discord, ntfy and Pushover alerts | Released in v0.3.0: `loop.report.format: slack`, `discord`, `ntfy` or `pushover` presets ([Slack](configuration.md#slack-notification-preset), [Discord](configuration.md#discord-notification-preset), [ntfy](configuration.md#ntfy-notification-preset), [Pushover](configuration.md#pushover-notification-preset)) | Local fixtures only; live delivery and phone receipt are unverified |
| Telegram remote channel | Released in v0.3.0: `looptender telegram setup\|status\|test\|poll\|topics\|disconnect` (and `service`) and `loop.report.format: telegram` over outbound HTTPS with a personal `@BotFather` bot ([design](telegram.md)) | Offline HTTP stand-ins only; no live Telegram Bot API check yet. Polling supports `/status`, `Pause`, `Stop` and ticketed `Resume`, with per-loop topics; opt-in `chat` steering (`TG5`) remains planned |

v0.3.0 also allows Windows readers to retain a headless turn record while its replacement is published; [turn-record fixture evidence](testing.md#windows-turn-record-publication) covers that record only. Completion publication and cleanup now stay under the turn lock, with shared completed-status reads fencing rollover. This is fixture-tested source behavior, not installed-service or live-provider acceptance.

The v0.3.0 changes add on top of v0.2.0: a loop that has run on v0.3.0 needs [these steps](releases/v0.3.0.md#going-back-to-v020) before v0.2.0 can run it again (and [these steps](releases/v0.2.0.md#going-back-to-v015) before v0.1.5 can run it). See the [changelog](../CHANGELOG.md) and [release evidence](release-verification.md) for exact scope.

The complete live setup → multiple turns → hold → restart → recovery → completion walkthrough is still unfinished. Existing tests and package installation do not establish readiness to migrate other threads. The [roadmap](roadmap.md) tracks those acceptance checks separately from implementation.

## Status detail by area

The [README](../README.md) describes what looptender is and does. This section keeps the release labels, the boundaries between fixture-tested and live-verified behaviour, and the source-only notes it used to carry, grouped by area. The [changelog](../CHANGELOG.md) and [release notes](releases/v0.4.0.md) remain the authority on what each release contains; the [roadmap](roadmap.md) tracks planned work.

### Merged since v0.4.0: memory, lanes, schedules and Studio

Everything here is merged source, fixture-tested and unreleased. None of it is in the installed build (main at `89dc46d7`, state format 10), and none has run on a live loop unless the line says so.

| Surface | In source | Verification boundary |
| --- | --- | --- |
| Cortex delivery | The memory index plus `cortex recall --query` (or the `cortex_recall` MCP tool) is the [default delivery](cortex-recall.md#default-delivery-the-index-plus-search) in wakes and briefs ([#873](https://github.com/looptender/looptender/pull/873)); recall matches whole words with simple endings ([#883](https://github.com/looptender/looptender/pull/883)); an opt-in [compact packet form](cortex-records.md#compact-packets-packet-compact-unreleased-source) ([#857](https://github.com/looptender/looptender/pull/857)) | Fixture tests. The compact form has not been read by a model and no saving is claimed |
| Cortex obligations | `fireOn` cues, `cortex due`, `cortex obligation resolve` and `defer` ([obligations](cortex-obligations.md), [#860](https://github.com/looptender/looptender/pull/860)) | Fixture tests. An older build refuses a memory directory holding a `fireOn` record, so the build must be installed for every loop using that directory first |
| Cortex checks and proposals | [`cortex check-turn`](cortex-check-turn.md) and its Claude Code Stop adapter ([#876](https://github.com/looptender/looptender/pull/876), corrections in [#882](https://github.com/looptender/looptender/pull/882)); [`cortex audit turns`](cortex-audit-turns.md), which sends turn excerpts to a small model through the person's Claude Code login ([#882](https://github.com/looptender/looptender/pull/882)); [`cortex dedupe propose`](cortex-dedupe.md) ([#881](https://github.com/looptender/looptender/pull/881)); [`cortex lesson probe`](cortex-recall.md#checking-a-proposed-lesson-looptender-cortex-lesson-probe) ([#878](https://github.com/looptender/looptender/pull/878)) | Fixture tests; the turn detectors were evaluated offline over recorded transcripts and the audit over a fictional day. Nothing schedules the audit or the duplicate finder |
| Cortex usage log | Opt-in private [usage log](cortex-usage.md) fed by a Claude Code hook, and `cortex usage report` ([#875](https://github.com/looptender/looptender/pull/875)); `cortex hook print claude-code` prints both Claude Code hooks as one settings snippet ([#884](https://github.com/looptender/looptender/pull/884)) | Fixture tests only; no live session has written a log |
| Looptender lanes | Slice 1: `lanes enable\|disable\|spawn\|list\|show` for headless Claude Code lanes, off by default ([Looptender lanes](native-lanes.md), [#866](https://github.com/looptender/looptender/pull/866)) | Stand-in agents only; a real Claude Code lane in a worktree is still open |
| Owned schedules | Slice 1: `looptender schedule` with a store, `tick` and `daemon` ([owned schedules](schedules.md), [#865](https://github.com/looptender/looptender/pull/865)) | Fixture tests; live provider runs, service registration and the panel card are open |
| Studio | The panel serves [Studio API v2](studio-api.md) ([#868](https://github.com/looptender/looptender/pull/868)) and the embedded Looptender Studio with read-only memory documents ([#886](https://github.com/looptender/looptender/pull/886)), on `127.0.0.1` only | Handler and fixture tests; remote access is design work and off |

### Usage records and measurement

The panel's [Usage page](dock.md#what-the-page-shows) and
[status diagnostics](operations.md#withheld-check-and-send-counts) distinguish withheld-check
counts from current context occupancy. These records do not measure subscription
savings; cache reuse and provider accounting remain unknown. A separate
[explicit compact workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/compaction-workflow.md)
(released in v0.4.0 as a source-only helper) supplies opt-in grants, durable attempts and continuity reconciliation; it is
never invoked by the supervisor and adds no automatic context policy.

**Usage conservation — Planned, high priority.** Keep useful work moving while
reducing avoidable subscription usage. The [roadmap](roadmap.md#high-priority-conserve-subscription-usage)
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
[ranking contract](design/usage-measurement.md#read-only-consumer-ranking).

**Lane overhead attribution — unreleased (fixture-tested; opt-in CLI).** `looptender usage-overhead --evidence FILE`
attributes recorded lane tokens in an explicit, coordinator-written lane work export to
work, retries, duplicate assignments and lane startup, review and handoff overhead, with
acceptance, rework and latency per assignment; `--baseline FILE --candidate FILE` compares
two equivalent workloads and withholds any difference when useful work or quality dropped.
It makes no savings claim. See [lane overhead attribution](design/usage-measurement.md#lane-overhead-attribution).

**Usage evidence — Released in v0.4.0 (fixture-tested; opt-in).** The Panel can read a bounded
local [measurement export](design/usage-measurement.md) to show provider token
trends, observed duplicate actions suppressed, and controlled-pair estimates per
accepted work unit. Missing data stays unavailable. Opt-in `loop.usage_collection: true` adds bounded
BB Codex metadata collection after existing primary-thread checks, with durable
cursors and Panel freshness/coverage. It requires the matching BB plugin (v0.5.0);
no new service or model request is added. Installed acceptance and
subscription-quota savings remain unverified; estimates disclose their baseline,
coverage and author-attested quality/cache conditions. The file reader currently
supports macOS/Linux; other platforms show evidence unavailable.

### Takeover when a usage limit hits

- **Handoff into a new conversation** (*Released in v0.2.0*): For a BB loop, an opt-in fallback (`bb.new_thread`) can start a new conversation on another configured provider when a usage limit hits and move supervision to that conversation. Creation is opt-in per loop, capped per loop and spaced at least an hour apart, and covered by offline fixtures only. v0.4.0 also carries a useful source thread title into the successor at creation; see [naming scope and limits](operations.md#bb-successor-thread-titles).
- **Ownership, child lanes and setup default** (*Released in v0.3.0*): The new conversation also takes over loop ownership, takes the old conversation's direct child lanes, and starts successor lanes for lanes blocked by the limit. The setup panel offers opt-in takeover when BB reports another usable provider, and quota `switch_at` thresholds can trigger fallback checks before exhaustion.

Takeover moves supervision to a new conversation; it does not mean work is never lost or duplicated. The previous conversation is left untouched and may still be retried by BB after its limit resets.

### Panel, plugin, menu and accounts

- **The panel** (*Released in v0.3.0; expanded in v0.4.0*): One local page for every registered loop, served on `127.0.0.1` only with a per-run token and session cookie. Reviewed **Pause**, **Stop**, and **Resume** are enabled by default (`--read-only` disables all controls; `--allow-changes` adds routes, accounts, quotas, send-allowance editing, and binary adoption). Tested with offline fixtures and `jsdom`. [Panel](dock.md).
  v0.4.0 also exposes reviewed per-loop list edits, bounded catalog-selected headless additions, and an explicit copy of standard routes through the panel API and each loop's Preferred routes card under `--allow-changes`, alongside panel mode indicators and collapsed advanced terminal commands; [scope and remaining interface work](routes.md#per-loop-panel-api).
  The [panel layout](dock.md#landing-view-and-evidence-limits) (v0.4.0) puts Setup map above categorized attention and adds Accounts summary/filter/density views; external BB question resolution, deadline editing and scheduler recovery remain backend gaps, with no installed rollout implied.
- **Plugin card** (*Plugin v0.5.0 released in v0.4.0; v0.4.0 in v0.3.0*): BB plugin v0.5.0 ships from the v0.4.0 tag as a separate installation (v0.4.0 shipped from the v0.3.0 tag), and v0.4.0 added the compact **Add to Looptender** modal, **Continue existing**, reboot-persistent service startup, single-line composer chips, weekly-limit status, build freshness lines, and sessionpipe visibility.
  Unreleased packaged [coordinator continuation guidance](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/continuation-handoff.md) directs the agent to transfer the existing loop and verify lane IDs when a person continues it, preserving holds for person resume/start. This adds no autonomous transcript discovery; installed/live workflow acceptance remains unverified.
  Plugin v0.5.0 preserves oversized pasted task text, reports UTF-8 byte counts, and uses the CLI's 1 MiB stdin task import limit throughout setup; [draft retention and larger-task limitations](../integrations/bb-plugin-keepgoing/README.md#add-to-looptender). The matching v0.4.0 CLI preserves valid task bytes from stdin, `--task-file`, or `--task`: goal `task.md` is exact, while task-only `prompt.md` adds policy framing around the unchanged content. Blank-only tasks are rejected. Task-file imports, with or without a goal, require a regular file containing at most 1 MiB of valid UTF-8; symlinks to regular files are supported. Oversized or invalid input is refused unchanged before creating the setup directory. The interactive wizard accepts one task line, preserving its spaces/tabs but treating Enter (LF or CRLF) as the answer delimiter; import a file for multiline content. These storage guarantees require the v0.4.0 CLI, not only the plugin.
- **macOS menu-bar accessory** (*Menu app 0.2.0, source in v0.4.0; no separate app archive*): Developer build only; not included in CLI release archives. There is no Dock settings window or native HOME window yet. Grouped loop list, **Archive**, sessionpipe & quota summaries, panel opener, notifications, and build self-update checks. Loop ordering (menu app 0.2.0) uses saved meaningful activity within the existing status groups, with no new date labels; [ordering semantics](../integrations/macos/README.md). Automatic BB display names follow the latest saved title for the current target; [custom names remain pinned](operations.md#one-name-per-line-of-work).
- **Accounts, Routes and Account Router** (*Released in v0.3.0; expanded in v0.4.0*): Lists explicitly named accounts, local file login hints (plus bounded `--allow-changes` status checks and selection recovery), subscription quotas, guided route configuration, and a read-only **Account Router** overview card for `looptender router`. Saved usage and quota for connected signed-in Codex and Claude Code accounts, and connected Antigravity accounts, refresh by default about every 15 minutes with model-free reads only while the menu or a panel is running; `accounts usage-polling --default off` turns it off. When upgrading, an account paused in an earlier build is read again if eligible (pause it again, or use `--default off`); when a selected program updates in place on an eligible account, a default grant is issued (including over an older non-matching manual grant); an earlier build, after a downgrade, runs default grants already written as ordinary grants and does not know the off switch. [Accounts](accounts.md#usage-kept-current-by-default).
  v0.4.0 Accounts refinements add advancing reading ages and reset countdowns, remaining quota, and explicit ended/unavailable states; a passed reset requires a new reading to confirm capacity. Explicit per-selection automatic model-free reads share the panel/menu cache with bounded cadence and backoff; the v0.4.0 menu or a non-offline panel/dock process must remain running. See [automatic usage](accounts.md#automatic-selected-context-usage).
  v0.4.0 Accounts panel presentation also adds pre-click panel mode indicators (`Full mode`, `Controls mode`, `Read-only mode`), management-mode entry guidance (including macOS menu bar items) instead of non-full dead-end reconnect buttons, platform sign-in limit notes, and collapsed explanatory/secondary details without changing backend APIs, native app behavior, or claiming broader brand/dock overhaul completion.

Connection guidance (v0.4.0) makes the provider-owned choice explicit:
choose Google or email on Claude's or Codex's sign-in page when offered for that
account. Successful CLI connection prints selected-account login-check and usage
commands; it does not automatically fetch usage or enable polling. Antigravity
isolated sign-in remains unsupported. This is guidance for existing flows, not
new SSO support or installed-account acceptance; see [connecting accounts](accounts.md#connect-a-subscription-from-a-terminal).

### Planned priorities

- **A native macOS HOME:** a useful overview graph of loops, their recorded lanes, accounts and configured fallback relations, alongside a separate configurable Accounts list. The graph must distinguish observed work, configured relationships and unverified account assignments. Windows/Linux desktop equivalents are deferred; the portable CLI, core and browser panel remain supported work.
- **Allowance-aware orchestration:** build real account pooling, preferred-route selection and lane distribution from explicit memberships and fresh structured allowance evidence. Today's catalog, ordered routes and automatic usage polling do not implement a pool; BB cannot select an account per thread. The first pooling slice is a pure Codex-evidence preview with explicit account/allowance IDs and complete occupancy, without a reader, CLI or dispatch; reservations and adapter binding remain future work.
  v0.4.0 also contains an unconsumed quota-ingestion bridge tested with fictional storage and a stand-in reader. It preserves the original local request/publication proof and a single acquisition claim across recovered Begin handles; it does not add a real persistence backend, runtime collector, pooling permission or dispatch. [Source boundary](accounts.md#offline-quota-ingestion-bridge).
- **Shared work intensity:** Low, Medium, High and Unleashed are planned configurable profiles with independent scope, holds, spend, reserve, effort and concurrency bounds. They require a preview and stale-data policy; no label grants unlimited work, clears a hold or changes existing permissions.
- **Find inefficiencies:** identify idle eligible capacity alongside authorized backlog, stranded or duplicate work, repeated/status-only wakes, rework, review/CI waits and stale polling from scoped structured evidence. Distinguish observations from suspected causes and measure overhead; recommend improvements in useful outcomes rather than maximizing tokens or utilization. Detection grants no adjustment authority. The [first read-only slice](design/orchestration-policy.md#next-independent-implementation-slice-read-only-efficiency-findings) reuses existing records; it does not add an automatic dispatcher or replace the account/assignment stores.
- **Configurable work sources:** planned repo-docs default with optional issue/project/structured/ledger adapters later. The coordinator interprets prose; supervision checks explicit item/revision/authority bindings. v0.4.0 adds an explicit [Markdown work register](project-work.md) around the [read-only coverage projection](design/orchestration-policy.md#first-coverage-slice-read-only-bound-inventory). Only its strict structured block is interpreted; source discovery, arbitrary prose interpretation and automatic task admission remain unimplemented.
- **Unified automation management and scheduling:** plan one view of schedules, run history, enabled state, dependencies/concurrency, outcomes and scoped controls across configured tools. Looptender will manage supported external schedules and offer opt-in owned schedules for explicitly new/adopted jobs, with one execution owner per job. Calendar/interval triggers, bounded missed-run policies and restart reconciliation belong to the planned contract. This is a [planned design track](design/orchestration-policy.md#unified-automation-management-and-scheduling-planned), not implemented job management or permission to enable/move existing jobs.
- **Useful-work continuation:** a coordinator should revisit the authorized backlog when its current assignments settle, continue independent offline work while a particular action awaits approval, and report the remaining gaps. Active lanes and finished assignments alone do not prove useful delivery or exhaust the roadmap.

See the [orchestration policy and acceptance plan](design/orchestration-policy.md) and [roadmap priorities](roadmap.md#owner-priorities-and-implementation-boundaries). These are design requirements, not installed controls, automatic task selection or new conversation-creation authority.

### Updating in place and low disk

- **In-place build adoption:** On macOS and Linux, a running daemon whose start path now points to a newly installed build checks file ownership, permissions, handover support, state format and configuration validation, then replaces itself in place (`daemon-shutdown`). State, holds, owner and send counts stay untouched, and a build that fails any check is refused while the daemon carries on. Windows daemons keep their build.
- **Low-disk notices and whole-line writes:** Warns when the state volume falls below the larger of 1 GiB or 2% free space and reports an error below 100 MiB, sending one notice per episode with a recovery margin so free space hovering at a threshold does not repeat alerts. Append logs take a lock and write whole lines only, saved session records are replaced whole, and build adoption waits while the volume is nearly full.

### Local claims

For an existing tagged local claim, macOS and Linux can save a restrictive hold even when the configuration is missing. Unreleased source also records a goal and assignment evidence for a non-BB coordinator under such a claim. Unreleased source adds person-approved [local claim enrollment](operations.md#local-claim-enrollment-unreleased-macos-and-linux) (request, then a person's approval in the dock with the system's Touch ID or password check through a signed [presence helper](presence-helper.md) that no release ships yet, so released builds refuse grants; withdrawing needs none of this); supervision of an enrolled loop is pending. See [restrictive local controls](operations.md#restrictive-local-controls).

### Tools and alerts

Supervision runs on the same machine as the agent tool. None of these adapters attach to a chat already open in an IDE window.

| Tool | Status | How it runs |
| --- | --- | --- |
| **BB threads** | Released in v0.2.0 | Existing thread you pick; lane awareness, retrying a failed turn by reference, and the separate BB plugin. |
| **Claude Code** | Released in v0.2.0 | Headless sessions started and resumed by exact session ID, with wakes, bounded re-prompts, fallbacks, limits and reports (no lane support). |
| **Codex** | Released in v0.2.0 | Headless sessions started and resumed by exact session ID, with wakes, bounded re-prompts, fallbacks, limits and reports (no lane support). |
| **Grok Build CLI (formerly Cursor)** | Released in v0.2.0 | Primary-only standalone runner with exact session resume; failures stay unclassified and it cannot be a fallback. Shared offline conformance (v0.4.0) covers applicable cases with fictional CLI stand-ins; typed errors and waiting are unsupported. |
| **Antigravity CLI** | Released in v0.3.0 | Primary-only ACP adapter with exact session resume and model-free `/usage` quota reads; cannot be a fallback. [Details](antigravity.md). |
| **sessionpipe** | Released in v0.3.0 (nudges, re-prompts, stop & takeover: Planned) | Reports tier-0 loop state to a configured receiver (unreleased: announces the report stream once, with later test reports preserving its lifecycle; GUI attention-display compatibility remains open); observes a tier-0 session file without sending by default, with separate explicit idle waking (`wake_only`), surfaced in the panel, macOS menu and BB plugin. v0.4.0 input validation rejects malformed sequences and reports persistent Unknown after attention tracking overflows or reader continuity is lost; no event-based recovery is supported; current receiver/GUI/phone acceptance remains open. Unreleased Darwin/Linux source adds opt-in one-slot pending reports with explicit bounded flush for qualified retained receivers; best effort remains the default. [Details](sessionpipe.md#pending-report-recovery-source-only). |
| **Agents defined in configuration** | Released in v0.2.0 | Describe another command-line agent (`adapter: custom`) by its status and resume commands; tested with stand-ins only. |
| **Remote alerts** | Released in v0.3.0 (`TG5` chat steering: Planned) | Telegram bot pairing/topics/reviewed controls (`TG1`–`TG4`), plus Slack, Discord, ntfy and Pushover presets; local fixtures only. [Telegram](telegram.md). |
| **Loops across devices** | Planned | Cross-device fleet coordination and remote panel access; design-only and not built. [Roadmap](roadmap.md). |

Source-only opt-in [BB push reporting](configuration.md#bb-push-reporter-unreleased-source) connects existing needs-person, child-error and completion events to a pinned BB conversation. It is not installed/live delivery acceptance; BB preference checks are not atomic with send.

Unreleased: [Grok Build operation ownership](cursor.md#operation-ownership-unreleased)
serializes observation, session writes and launch-version publication. A sender
reserves admission before waiting up to one second for an existing observation;
new readers yield and another sender refuses immediately. This requires
cooperating upgraded callers and adds no
provider, reset or fallback capability.

Grok Build naming: the existing `cursor` adapter still runs `agent`; this does not
establish support for the new Grok Build TUI. See the [rename and compatibility
boundary](cursor.md).

Telegram pairing and outgoing test alerts do not start incoming polling. For `/status`, `/help` and phone buttons, the person starts `looptender telegram poll` or installs the supported background service; see [pairing and incoming replies](telegram.md#pairing-alerts-and-incoming-replies-are-separate).

### Installing a release

The latest release is **v0.4.0** (1 December 2026; [release notes](releases/v0.4.0.md)), and it is alpha. Install it with Homebrew, `brew install looptender/tap/looptender`, as the README's [Install](../README.md#install) section shows. The tap's formula is updated only after a release is published, so until then `brew` installs the previous release; a release archive works at once.

macOS on Apple silicon is the verified installation path; Intel macOS and Linux installations remain unverified. For other platforms, download archives and `checksums.txt` from the [v0.4.0 release page](https://github.com/looptender/looptender/releases/tag/v0.4.0). The archives are not signed or notarized: check each one against `checksums.txt` (see [verifying a download](releases/v0.4.0.md#unsigned-archives-and-the-checksum)), and prefer Homebrew on macOS. The executable inside the archives is still named `keepgoing`. Installing a release does not install the BB plugin or the macOS menu, and does not upgrade an already running supervisor.

Building with `go install github.com/looptender/looptender/cmd/looptender@main` installs source from `main` as `looptender`. Release archives, including v0.4.0's, carry the binary under its earlier name, `keepgoing`; Homebrew adds the `looptender` link; see [installing looptender](install.md) for development builds and the BB plugin.

### Setup, controls and commands

The README's [Quick start](../README.md#quick-start) and the [setup guide](setup.md) give the steps. Before `looptender init`, sign in to a supported agent CLI or use an existing BB thread, and run it from a Git project with at least one commit. The BB setup form uses the thread workspace; [workspace refusals](../integrations/bb-plugin-keepgoing/README.md#add-to-looptender) distinguish confirmed non-Git metadata from the CLI’s commit/readability checks.

In the first step of `looptender init` you choose a task, an agent and operating limits; the default is one agent with no fallbacks. Since v0.4.0, a new setup also spaces idle wakes that change nothing (`progress.idle_spacing`, 10 minutes doubling to 50 at most; `--no-idle-spacing` leaves it out, and the saving is unmeasured).

Of the controls (`looptender status`, `pause`, `resume`, `stop` and `complete`, each taking `-c` with the configuration path that setup printed): `stop` stops the supervised conversation at the next check (`--lanes` also stops the conversations it started); `complete` records a declaration, not a verification (in v0.4.0 it [binds to the current goal revision](goals.md#completion-declarations)); `resume` clears the holds a person or looptender set. v0.4.0 refuses Resume when the configured deadline is already reached, with an instruction to review `loop.limits.deadline`; it never extends or removes that deadline. BB diagnostics label completion as a declaration for that loop, not verification of current project or thread work; new messages do not clear its hold. Enabled registrations still block duplicate attachment while held or archived. Plugin v0.5.0 status refreshes on return as well as polling, retains partial observations with explicit age, and keeps controls unavailable on failed coverage; [refresh bounds](../integrations/bb-plugin-keepgoing/README.md#what-it-shows) are fixture-tested only. Disk warnings without usable measurement evidence say unverified rather than asserting current low space; see [diagnostics](operations.md#bb-loop-and-disk-diagnostics). The [setup guide](setup.md) covers scripted setup, accounts, limits and Windows; [operations](operations.md) covers every control.

In v0.4.0, `looptender runs --state-dir /private/example/state --cooperative-daemon-sample` explicitly queries a [cooperating daemon acquisition sample](run-discovery.md#cooperating-daemon-acquisition-sample). Ordinary `runs` remains file-only. The optional sample is not a kernel holder, actor permission or blocking run; run references remain unavailable. Unsupported platforms/filesystems and older or adopted daemons return unavailable. No control changes follow from it.

Unreleased `looptender runs -c example.yaml --delivery` shows the selected loop's [cached PR observation](pr-delivery.md) beside recorded runs. It performs no capture and attributes the observation to no run. The flag requires one configuration-bound loop; panel, per-lane and live delivery acceptance remain open.

Unreleased source lets a BB coordinator bind an assignment to an explicitly selected Antigravity runner. The private review uses existing local records and keeps aggregate coverage partial. Status and panel loop detail can also explain a recorded permission interruption for the selected Antigravity primary turn. See [saved interaction hold](antigravity.md#saved-interaction-hold) and [selected runner assignment review](assignments.md#review-a-selected-antigravity-runner-unreleased).

v0.4.0 includes an explicit [Markdown project work register and reconciliation command](project-work.md) (source-only helper). Its canonical Python core lives in `tools/continuity/core`, outside BB. The manual [standalone filesystem inspector](project-work.md#standalone-filesystem-inspection-source-only), `python3 -B tools/continuity/inspect_work.py --work /private/example/WORK.md`, requires Python 3.9+ on macOS/Linux and no BB installation or identity; Windows is unsupported. Existing skill commands use a generated archive of that same core. A separate manual [offline projection](project-work.md#manual-offline-projection-source-only) compares explicitly supplied declarations, preserves finding history and exposes conditional independent work; its output never grants continuation authority. A coordinator keeps stable work IDs, owners, acceptance and concrete waits in private `WORK.md`, then runs `init`, `read`, `check` or `checkpoint`. Local findings remain useful without runtime captures; supplied captures reuse the existing coverage/assignment bindings. Generated handoffs preserve full private text and prior snapshots. Local work has no item-count or per-item reference-count ceiling within the documented byte bound; an unsupported runtime coverage bridge stays explicitly unavailable without omitting work. The guide includes one-time recovery from available context and handoffs. This agent-operated helper adds no automatic turn-end hook, dispatch, runtime hold clearing or completion proof. BB plugin v0.5.0 adds [explicit continuity enrollment](project-work.md#explicit-bb-enrollment-source-only): exact-tuple next-session pointers and packaged read-only host checks at startup and matched lifecycle events. It discovers no registers and never changes controls. Unknown transport outcomes quarantine automatic checks across reload while preserving session pointers and manual reconciliation. Correlated physical settlement releases only its exact token even if the observation is superseded; stale summaries remain rejected. Prospective host receipts allow explicit exact-attempt reconciliation after a lost reply, with atomic consumed-identity readback and no automatic redispatch. Legacy or unreceipted attempts remain quarantined; bounded metadata storage refuses without eviction. Automatic reconnect, orphan recovery and installed acceptance remain open.

In v0.4.0, native `memory setup --all --preview --json`, `memory inspect`, and `memory brief` provide a [manual memory setup preview and complete structured brief](project-work.md#native-memory-preview-inspection-and-brief-source-only) (source-only helpers). The executable embeds the exact canonical helpers and their verified resource manifest; Inspect/brief require Python 3.9+ on macOS/Linux; setup captures configuration without invoking Python and reports interpreter availability separately. Windows memory commands remain unsupported. Normal use needs no checkout or BB. An explicit trusted `--source-root` remains a development override; failure never falls back to another package. Setup v2 includes both normal current and legacy setup roots, preserves ordered selected registry/config occurrences, and captures applicable fallbacks and explicitly selected standard routes. Repeatable `--setup-root` and `--saved-service-state-dir` select additional finite sources. Public output uses opaque refs, private output adds only identity/source metadata, and missing inventory/global coverage remain unavailable. Inspect/brief retain v1. An optional `loop.memory` resource binding lets `memory inspect -c` and `memory brief -c --private` select WORK with an expected register ID and strict before/after configuration captures; see [selected-config memory](configuration.md#memory-resources). The reader does not create or migrate bindings; older binaries reject configs containing the new field. The v0.4.0 `init` writer accepts [memory resource flags](project-work.md#new-loop-memory-bindings) for a new private setup only. `memory setup --all --preview` persists nothing. The [direct-only existing-config upgrade](project-work.md#direct-only-existing-config-memory-upgrade) adds a separate explicit `--apply --expect` operation for one private external config, under an operator-controlled launch and single-writer premise. It refuses known resident/service/scheduled/client profiles, compares selected files to a retained startup-file observation without claiming loaded-image proof, and leaves deployment and all-loop coverage unverified. This is a dependency toward all configured existing and new loops receiving housekeeping through normal setup/upgrade, not installed or recurring coverage. No hooks, timers, control changes or automatic semantic writes are added.

The v0.4.0 setup command uses the canonical [reference producer](project-work.md#finite-setup-reference-production-source-only) to account for these roots and saved-service declarations without per-loop enrollment. Public output relates current/legacy roles to opaque source refs; private output retains complete selected-source provenance. Combined coverage includes failed sources even when they yield no config references. Unselected custom locations, resident compatibility and all-loop deployment remain unknown. Generated references cannot authorize upgrades or supply launch profiles.

Unreleased source also adds pointer-only [`memory-dir`](project-work.md#project-scoped-memory-directory-and-migration) binding (`looptender memory-dir set|show|clear` and `init --memory-dir` / `--no-memory-dir`, carried forward on `init --succeeds`), stat-verified surfacing of `memoryDir`, `decisionsRecord`, and `loop.memory` pointers on full `prompt_goal` wakes and handoff briefs without opening any file, an explicit operator-invoked `looptender memory migrate` command that consolidates legacy folders into a private project-scoped directory with conflict checks and a metadata-only manifest, and the operator-only `looptender cortex init|status|link|unlink|manifest` CLI for canonical project memory (`<Cortex root>/<slug>/memory`, by default `~/.config/looptender/projects`; see [where Cortex lives](project-work.md#where-cortex-lives)) with safe opt-in Claude Code directory linking/unlinking on Unix, optional `--bind-loops` loop pointer binding, and automatic binding during `looptender init` for registered Cortex projects unless `--no-memory-dir` is passed (never invoked by supervision). The local `cortex manifest` command and pure manifest diff API provide metadata comparison, not remote sync or signer attestation; JSON retains relative filenames and digests even when host paths are redacted. The separate unreleased [`cortex records --file FILE`](cortex-records.md) command validates optional fenced memory records offline, with counts-only defaults and an explicit private handoff preview or scope packet (exact requested scopes plus records whose supplied `appliesTo` matches one) with full membership inventory and byte binding; scope membership and `appliesTo` are supplied metadata, and supplied provenance and supersession never grant authority. Its opt-in [manual feedback workflow](cortex-records.md#manual-feedback-workflow-unreleased-source) connects supplied observations, bounded proposals, revision-bound evaluation receipts and explicit recorded dispositions; stale bindings refuse and partial/conflicting evidence remains inconclusive. It writes nothing and does not implement automatic improvement, canonical promotion or verified effectiveness. The unreleased [coordinator feedback procedure](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md) consumes these records during explicit authorized review, reuses prose or already-enrolled typed WORK, and separates execution, review and unknown-attempt reconciliation. Fictional CLI tests do not establish live agent compliance or recurring improvement. The agent-invoked [`cortex recall`](cortex-recall.md) reads the loop's named memory directory read-only and returns a bounded JSON digest or query matches, also as an MCP tool (`--mcp`); full wakes and briefs ask agents to read Cortex before conversation history. The separate source-only [`cortex skills inventory`](cortex-skills.md) observes five user skill layouts and optional project layouts offline, with redacted text/JSON and opt-in private names/paths; harness discovery verification and ownership attribution are deferred. Additional provider links and optional encrypted/remote Cloud Cortex sync across devices remain [planned](roadmap.md#owner-priorities-and-implementation-boundaries). The source-only [continuity audit and external pilot protocol](cortex-continuity-evaluation.md) distinguish pointer delivery, observed reading and correct application; fictional local controls do not establish live consumption or improved outcomes.

Wake guidance (v0.4.0) instructs coordinators to inventory the whole authorized backlog before `await-user`, keeping approval-dependent actions held while independent work proceeds under existing controls. The owner thread may [withdraw only its own unchanged obsolete question](operations.md#withdrawing-the-sessions-own-question) with `await-user --withdraw --note`; underlying or changed holds remain protected. This is not general resume or completion renewal. [Prompt adoption and remaining runtime gaps](coordinating-lanes.md#use-lanes-to-advance-independent-work) are separate from source guidance.

v0.4.0 includes a read-only [`pr-ready` helper](pr-ready.md) beside `ci-wait`. It prints a commit to pin only for its conservative supported evidence subset; queue policy and head-only CI evidence remain unsupported.

Unreleased source adds a read-only [`outcome` command](outcomes.md) that shows one pull request as six separate stages (implemented, reviewed, checked, merged, installed, verified), each from its own evidence and naming the commit it applies to: a green pull request is never shown as merged, nor a merge as installed. Install and verification evidence are read only from an install directory and a verification file you name. No panel view yet.

Unreleased source also provides explicit per-loop [`delivery track/capture/clear`](pr-delivery.md) and cached CLI status or explicit single-loop `runs --delivery` for already initialized loops. Capture is a bounded single acquisition pass (up to six GitHub requests) with independent observations, not readiness or permission; no automatic queries, notices, run attribution or live acceptance is implied. The source panel UI offers an explicit selected-loop “Read saved PR observation” action with identifiers shown, using the separately versioned local endpoint; unsupported versions report unavailable. Ordinary panel aggregate reads skip this optional delivery cache; CLI status continues to read it.

### Withdrawing only a reviewed completion

v0.4.0 on Darwin/Linux adds an external person-operated
[`client prepare-completion-renewal` / `client apply-completion-renewal`](operations.md#completion-only-renewal)
pair. It withdraws one pinned completion while retaining historical notes,
questions and completion evidence, including legacy records without a goal.
It refuses other active holds and stale evidence. Ordinary later checks may
wake the existing target; this is neither acceptance nor a general resume.
An installed v0.3.0 binary does not provide these commands; native Dock/menu
Resume uses the broader resume operation. v0.4.0 also supports a
[person-issued completion-only delegation](operations.md#completion-only-delegation)
to one named, non-target BB caller. Read-only review leaves legacy tickets intact;
explicit issuance opts that loop's operation slot into version2. A retained chat
instruction is not a runtime grant: a genuine external terminal issuance step
is required before leaving the delegate to act. This does not deliver recovery
from an already-AFK chat instruction or add automatic retries.
No installed-loop, Windows execution or power-loss durability is claimed.

### Verification summary

- **Latest release:** v0.4.0 (1 December 2026; [notes](releases/v0.4.0.md); alpha). The [v0.3.0 notes](releases/v0.3.0.md) remain for the previous release.
- **Verification evidence:** Most recovery, router, Telegram, fallback, and panel behaviours are tested offline against fixtures and stand-in agents. The full live walkthrough (setup through multiple turns, hold, restart, recovery and completion) remains unfinished.
- **Observed network outage:** One unplanned real outage was observed on 14 November 2026 on one machine (down 1h 21m 57s): four checks waited and sent nothing, and the first check after recovery sent one re-prompt. Lane recovery and the full network-cut procedure remain unverified.
- **Cross-device fleet and remote access:** Planned, not built. Today supervision and the panel run only on the machine where the agents live.

### Other notes

Unreleased source includes an explicit BB [shared-path observation](shared-paths.md)
for saved references: bounded tracked-path intersection counts on a selected device,
with anonymous defaults and opt-in identifiers. The initial native profile is
Darwin-only; counts are not semantic conflicts, ownership or merge readiness.

- [Explicit duplicate-goal comparison](goal-duplicates.md) (unreleased, selected local metadata only; no semantic work inference or automatic controls).
- [Shared agent engineering workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md) connects the source skill and coding handoffs; installed distribution, agent compliance and outcome improvements remain unverified.
- [Coordinating lanes](coordinating-lanes.md), [goals](goals.md), [transfer](transfer.md) and [the BB plugin](install.md#the-bb-plugin). Goal JSON imports accept up to 3 MiB without truncation (v0.4.0); existing field limits and the separate 1 MiB retained-history cap still apply.

The unreleased source adds an optional [service entry budget](services.md#opt-in-service-entry-budget-unreleased-source) for newly prepared Darwin/Linux user services. It reserves entries before startup and requires an explicit person reset after a committed exhaustion latch; existing services stay unarmed. Native Linux clock and installed-service acceptance remain unverified by local source fixtures.

Stored prompt files are bounded to 4 MiB of nonblank UTF-8; their policy records
are bounded to 16 KiB. These local read budgets (v0.4.0) are not provider or
final-message limits. Refused files are left unchanged, never truncated. An
unavailable policy record uses the already-read prompt without policy updates;
an unavailable prompt refuses composition. See [prompt-file limits and recovery](setup.md#prompt-file-limits-and-recovery).
