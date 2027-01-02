# Diagnostics

`keepgoing doctor` checks a loop without starting an agent, running a probe, changing a login, or writing runtime state. It is implemented on `main`; v0.1.1 does not include it. A separate loop skill is not required.

```sh
keepgoing doctor -c /private/example-loop/keepgoing.yaml
keepgoing doctor -c /private/example-loop/keepgoing.yaml --json
keepgoing doctor -c /private/example-loop/keepgoing.yaml --offline
```

The ordinary command resolves configured executable paths and runs supported agents' `--version` commands, BB's `thread show <id> --json`, `plugin config provider-claude-code --json` for a BB Claude Code thread in a sandboxed permission mode (only `sandboxEnabled` is used), and headless providers' login-status commands described below. For a BB thread it also lists each progress repository's worktrees with `git worktree list --porcelain`, without optional Git locks. That Git command is the exception to the stdout limit below: like the progress fingerprint's Git commands, its output is not capped, and it is bounded only by the per-command timeout. In v0.2.0 it also runs the loop's [connectivity check](operations.md#network-outages) once, reported as `network.check`: one request to the configured target, or one run of `network.command`. Each command has a five-second timeout and a 64 KiB stdout limit. `--timeout` changes the per-command deadline. `--offline` skips all command execution and local daemon queries while still inspecting configuration, files, and executable availability. Custom process-adapter commands, lifecycle logs, model calls, and probe commands are never executed. Explicit diagnostics can query BB even when the loop is held; they do not change that hold.

Text output starts with a verdict line after the header: `verdict: ready to start` (on a disabled loop), `verdict: held (paused)` and the like when a hold (stop requested, paused, awaiting a person, completed) means the loop sends nothing until `resume`, or `verdict: no problems found`, then what needs attention: `N to fix first (ids)` for errors, warnings to read, and how many checks are `[unavailable]` or `[unknown]`, which before a loop's first check is usually expected and under `--offline` is the checks that option skips. Every check line follows as before. `--json` is unchanged and has no verdict field.

## What goes over the network

From v0.6.0:

| Command | What it sends |
| --- | --- |
| `status` | Nothing leaves this computer. It asks the loop's daemon at its loopback address. |
| `validate` | Nothing. |
| `doctor --offline` | Nothing. |
| `doctor` | A name lookup of `github.com` for `host.session`, and the loop's [connectivity check](operations.md#network-outages): by default one `GET https://api.github.com/zen`. `network: {check: "off"}` stops both. It also asks the daemon and the [account router](design/router.md) at loopback addresses, and runs the agents' own programs (`--version`, login status, BB's read-only queries), which can make requests of their own. |
| `init` | After v0.6.0, not in a release yet: the same connectivity check, once, after it writes a new loop's configuration. A preview (`--dry-run`) sends nothing. Before that, `init` sent nothing. |
| `ci-wait`, `net-retry` | After a failure, the same connectivity check, repeated until the network is back or the wait ends. They read no loop configuration, so `network: {check: "off"}` does not stop it: set `LOOPTENDER_NET_PROBE` (a command) or `LOOPTENDER_NET_PROBE_URL` (an address) to [replace it](operations.md#net-retry). `ci-wait` also reads GitHub through `gh`, and `net-retry` runs your command. |

Up to v0.5.0, `status`, `doctor --offline`, the panel and Studio also looked up
`github.com`, whatever the loop's routes, to show whether names resolve. No
request followed the lookup and no decision used it.

## What it checks

- Configuration and fallback parsing/validation, task-file readability, state/control/health readability, and private-file Unix mode bits. Separate read-only OS checks inspect runtime path access on macOS/Linux/Windows and ACL metadata on Linux/macOS/Windows as described below. Doctor does not print task text or control notes or change permissions. Full ACL privacy evaluation is unavailable.
- Executable availability and recognized version output for the primary and enabled fallback agents (`agent.<id>.version`). It displays only a narrowly recognized provider version, never arbitrary stdout or stderr, and compares that version against the adapter's recorded tested versions in `internal/adapter/capability/tested_versions.go`: `ok` when it matches a recorded exact version or meets `minVersion`, `warning` when it falls outside the recorded tested versions, `ok` with an explicit unpinned notice when no version range is recorded, and `unavailable` when empty or unrecognized. A recognized or tested version does not establish compatibility with every required provider feature. `looptender adapter check` (excluding `--list`) exposes the same record in its additive `testedVersions` JSON field and text warning. Offline fixtures only; live upstream compatibility remains unverified.
- BB thread identity from structured JSON, including explicit not-found, archived, and deleted results. A missing ID, mismatched ID, malformed JSON, or failed query is unverified. The configured primary differing from the caller's `BB_THREAD_ID` produces a warning; doctor never transfers the loop.
- Where a BB thread works (v0.3.0): `agent.<id>.workspace` compares the working directory BB reports for a verified thread with the loop's `progress.repositories` and every worktree registered in them (`git worktree list --porcelain`, read-only). It is `ok` when the directory is inside one, `warning` when it is outside all of them, and `unavailable` with no progress repositories, an unverified thread, offline mode, or a repository whose worktrees cannot be listed. It only warns and never changes the exit status: an agent may work somewhere else on purpose. The warning catches a thread whose BB environment is a checkout of a different repository, so its work is invisible to progress detection. Paths are compared internally and never printed. Limitation: the comparison is case-sensitive after resolving symbolic links, so on a case-insensitive disk (the macOS default) a BB path and a configured path that spell the same folder with different letter case give a false `warning`.
- Explicit headless account-directory overrides for existence and absolute paths. Account directory values and all other environment values are withheld. Directory existence does not verify credentials, subscription identity, or independent quota. Inherited account selection is reported as unverified.
- For a loop with a metered route, whether a Claude Code program that failed this device's version check is still used here or on `PATH`: `routes.claude_versions`, a warning, absent when none is found (from v0.6.0). To compare SHA-256 values it reads the registered loops' configurations, the account list and those program files, and shows none of their paths ([details](api-routes.md#when-doctor-stops-naming-a-failure)).
- Billing variables a headless Claude Code or Codex turn would inherit: `agent.<target>.environment.<name>`, an `ok` notice for a Claude Code variable Looptender removes, a warning for a Codex key, and a routing notice for `ANTHROPIC_BASE_URL`, from the running supervisor's recorded names when it answers, names only ([details](#billing-variables-a-headless-turn-would-inherit)).
- The default Claude Code login of a route that names no account folder: `agent.<target>.default_login` warns when its `settings.json` shows it is paid or cannot be read ([details](#the-default-claude-code-login)).
- Whether a headless Claude Code or Codex route has a permission to edit files: `agent.<target>.permission` ([details](#permission-to-edit-files)).
- Whether a headless route's agent can run the looptender commands in the wake policy: `agent.<target>.allow_list` for Claude Code ([details](#allow-list-for-looptender-commands)) and `agent.<target>.completion` for Codex ([details](#codex-and-looptender-complete)).
- Whether a BB thread's agent can mark the loop complete or ask for a person: `agent.<target>.completion`, from the permission mode and sandbox setting BB reports ([details](operations.md#which-bb-permission-modes-let-a-thread-complete-its-loop), from v0.7.0). `ok` in Full Access, `warning` in a mode where BB's Claude Code sandbox is on, and `unavailable` when BB does not report the mode or the setting, the sandbox is off, the provider is another one, the state folder is inside the thread's folder, or in offline mode.
- Whether new sessions on a headless Codex route are given the loop's request folder, which they need to ask for a person or say the loop is finished: `agent.<target>.request_folder` ([details](native-lanes.md#the-request-folder-of-a-codex-loop), from v0.6.0). It warns when the folder is withheld or the route sets the read-only sandbox. It reads the configuration and the folder, and does not ask Codex.
- For a loop with a Codex route in the workspace sandbox, or one that sets no sandbox: whether that agent can write the Git folder or a Git settings file of the loop's repositories (`sandbox.git_folder`, [why it matters for lanes](native-lanes.md#git-folder-outside-the-sandbox)), and whether it can write Looptender's per-user state directory or the loop's own (`sandbox.state_folder`). The second also covers an Antigravity route with `sandbox: true`, the temporary folders of a Codex route, and, as a warning only, a BB thread whose project holds the directory; it looks at enabled routes, and its `ok` names the sandboxed ones only ([details](configuration.md#a-state-directory-the-agent-can-write)). The `ok` for the Git folder does not cover repositories below the temporary folders. Both warn with the folder and the fix, are absent for other loops, and read the configuration and Git's own paths, not Codex's `config.toml`.
- The recorded active target and quota group, current control state, and last completed tick. A missing or disabled active fallback is an error. Status history is not read from agent transcripts.
- On macOS and Linux, with a recorded user service, `service.search_path` (from v0.7.0) warns when the service's recorded `PATH` or executable is relative or in a folder the loop's agent may write, or a program it looks up there is a link into one, names each one, and says how to replace the service ([details](services.md#which-path-and-executable-a-service-may-record)). It also warns when the configuration names no project folder to check against. `config.programs` (from v0.7.0) warns, with or without a service, when a program the configuration names by its path is in such a folder or is a link into one, and says which setting to change. `config.arguments` warns when a configured command is given a file in such a folder. They read files only and also run under `--offline`.
- `loop.state_folder` (from v0.7.0) is an error when the path of the loop's state folder leads to another folder than the loop's own, or through a link Looptender cannot place. It prints the commands that end the hold ([details](configuration.md#a-state-folder-that-was-replaced)). `loop.saved_hold` is an error when a stop or a pause [saved outside the controls](configuration.md#holds-saved-outside-the-controls) cannot be read, and a warning that names each one that holds this loop.
- `config.location` (from v0.7.0) warns when the configuration, the fallbacks file or the followed standard route list is in a folder a sandboxed agent of the loop may write, and gives the command that fixes it ([details](configuration.md#where-the-configuration-may-live)). When such a file changed after looptender recorded it, this is an error and `doctor` runs none of its other checks. `config.location.1` and so on are cases that are only warned about, such as the prompt file. It reads files only.
- On Linux hosts with a recorded systemd user service (from v0.6.0), `service.boot_start` checks whether the unit is enabled and login lingering is on ([details](#linux-boot-start-and-lingering)). `service.memory_policy` warns when an earlier version wrote the unit, and names the [command that updates it](services.md#memory-kills).

Checks have stable IDs and one of four statuses:

| Status | Meaning |
| --- | --- |
| `ok` | The specific check passed; this is not a blanket claim that the loop is ready. |
| `warning` | Something needs review, such as stale history or broad file permissions. |
| `error` | A concrete failure, such as invalid configuration, missing CLI, or missing BB thread. |
| `unavailable` | The check is unsupported, deliberately skipped, not yet applicable, or could not establish a result. |

Exit status is **1** if any check is `error`, **0** otherwise, and **2** for invalid flags. Exit 0 may include warnings and unavailable checks; scripts must inspect the report for their own readiness requirements. Invalid configuration also produces a JSON report when `--json` is requested. Parser errors and raw command output are withheld because they can contain private values.

JSON has `schemaVersion: 1`, `version` (this doctor's binary), `device` (this machine's own name, also a line in the text; absent when it cannot be read), `checkedAt`, `staleAfter`, `nextCheck`, and `checks`. With valid configuration it also identifies the loop, recorded target, configured target agent and quota group, readable control state, and last recorded check when available. Each check has `id`, `status`, `message`, and an optional `fix`. Treat IDs and statuses as machine fields; messages are explanatory text. No credentials, environment maps, prompts, or control notes are included.

<a id="cursor-diagnostics"></a>

For a headless Claude Code, Codex, Grok Build or Antigravity route whose working directory is missing or is not a directory, `agent.<target>.workdir` is an `error`, and doctor does not run the CLI there: its version and login checks are `unavailable`. Doctor never creates the directory. Before this check, the version check alone failed and did not say why.

<a id="acp-capability-check"></a>

For a [generic ACP agent](configuration.md#generic-acp-agent) (`adapter: acp`), doctor starts the configured command in `acp.workdir` with `acp.env`, sends one ACP `initialize` request and ends the process. It opens no session, sends no prompt, and calls neither `auth/status` nor `quota/status`; nothing the agent answers is stored. It waits at most `--timeout` (5 seconds by default). It reports:

- `agent.<target>.handshake`: `ok` when the agent answered with protocol version 1, naming the agent and version when `agentInfo` gives them (each at most 64 printable characters, otherwise left out). `error` when the agent could not be started, did not answer in time, answered `-32000` (authentication required), answered something malformed, or answered another protocol version; the checks below are then absent.
- `agent.<target>.sessions`: `ok` when the agent advertises `session/resume`, or `loadSession` without it (later turns then use `session/load`). `error` when it advertises neither: Looptender cannot continue a conversation with that agent, and every turn would fail as `unknown` after `initialize`.
- `agent.<target>.minimum_version`: the [minimum version](design/acp-lanes.md#released-adapter-versions-from-the-acp-coordinator-2026-12-13) for the two adapters that have one, compared with what the agent says about itself in `agentInfo`. `ok` when `@agentclientprotocol/claude-agent-acp` reports 0.117.1 or later, or `@agentclientprotocol/codex-acp` reports 2.14.0 or later. `error` when either reports an earlier release, or when the agent reports `codex-acp` with a 0.x version, which is the archived adapter: below the minimum a usage limit is not reported in the form Looptender reads. `unavailable` when the agent gives no name, is another agent, gives no version, or gives anything but a plain `major.minor.patch` release, such as a preview or prerelease build, which is not compared. The name and version are the agent's own statement. The finding is advice to a person: it changes no route and no check reads it.
- `agent.<target>.quota`: `ok` when the agent advertises the ACP `quota` capability, otherwise a `warning` that no usage limit is recognized, so the loop neither hands off at a limit nor switches back.
- `agent.<target>.fallback_use`: present only when the quota capability is missing and that matters for the loop's routes, always a `warning`. For a fallback candidate it says the candidate is never chosen automatically: its `acp` probe reports `unknown`, and `unknown` never selects a route; a person can still move the loop to it with `retarget`. For the first route of a loop with enabled fallback candidates outside its own quota group it says how many there are and that the loop never hands off to them at a limit. A first route with no such candidates gets no such finding. Whether handoff is otherwise turned off is not considered.

The check is not run, and `agent.<target>.handshake` is `unavailable`, with `--offline` and from a session that carries a BB thread or supervisor marker (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`): it starts the agent, so doctor runs it only for a person. That is a cooperative check, not proof of a person. It is also skipped when the executable or working directory check failed. No check or daemon runs it, and `start` inspects agents without starting them.

<a id="acp-supervisor-checks"></a>

### Supervisor checks that need no model (`--acp-checks`)

Unreleased. `looptender doctor --acp-checks` goes one step further for each `adapter: acp` target whose capability check passed. It starts the agent a second time, sends `initialize`, then at most four more requests, and ends the process. None of them opens a session or sends a prompt: doctor never sends `session/new`, `session/prompt`, `authenticate` or `session/set_config_option`. Without the flag doctor behaves as described above.

| Finding | What is sent | `ok` | `warning` |
| --- | --- | --- | --- |
| `agent.<target>.check_lost_session` | `session/resume` (or `session/load` when only that is advertised) for a fixed fictional session id, with `acp.workdir` and no MCP servers | the agent answered `-32002`: a session it has discarded holds the loop for a person with the lost-session reason | any other answer: such a session would show as an `unknown` error and be re-prompted up to `errors.max_reprompts` before a person is asked |
| `agent.<target>.check_unknown_extension` | one request named `_looptender/check` with empty params | `-32601`, as ACP asks | any other answer; it does not affect a loop today |
| `agent.<target>.check_auth_status` | `auth/status`, only when `agentCapabilities.auth.status` is advertised | a sign-in state was returned | an error or no state: a probe of this route cannot read the sign-in state |
| `agent.<target>.check_quota_status` | `quota/status`, only when `agentCapabilities.quota` is advertised | a result, or `-32003` | another error: a probe of this route reports `unknown` |
| `agent.<target>.check_framing` | nothing extra | every line the agent wrote was an ACP message within the 1 MiB limit | something else was written, the agent sent well-formed output these checks do not expect (such as a request, a session update, an answer to another request or a result that is not an object), or it ended or closed its output before it answered; the finding says which and names the request, and the checks stop there |

A request that is not advertised is not sent, and its finding is `unavailable` with the reason. So is a check the agent answered with `-32000` (sign-in required) and one left unanswered. `agent.<target>.checks` says how many requests were sent, or why the checks were not run. No finding here is ever an `error`, none changes doctor's exit code, and none changes a loop's routes, holds or controls: they tell a person what to expect. Looptender does not work around a deviating answer.

Limits and refusals:

- **A person runs it.** With the flag, doctor refuses to start from a session that carries a BB thread or supervisor marker (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`) and says a person runs it from an ordinary terminal. That is a cooperative check, not proof of a person. It also refuses `--offline`. No check, daemon or `start` runs it.
- **Bounded.** At most five requests including `initialize`, and at most five times `--timeout` in all (25 seconds by default). A request left unanswered ends the checks.
- **What is read.** Whether each answer is a result or an error, the error code, and for `auth/status` only whether a state field is present. Message text and error data are not read, stored or shown, and nothing the agent answers is stored.
- **Risk: a side effect in the agent.** Asking an agent to reopen a session it does not have is harmless by the protocol, but a program could create, write or log something when asked. That is why the checks are off unless a person asks for them. A signed-in agent may also contact its provider to answer `auth/status` or `quota/status`.
- **They say nothing about turns.** What an agent does with a prompt, a permission request, a cancellation or a limit is not checked here.

Run by hand on 2026-12-30 against two real programs, each in an empty scratch home with the network denied and no sign-in: Gemini CLI 0.70.0 (`gemini --acp`) answered the unknown session with `-32603` on `session/load`, and Grok Build 1.0.116 (`grok agent --no-leader stdio`, as `adapter: acp`) answered it with `-32603` on `session/resume`; both answered the unknown extension with `-32601`; neither advertises `auth.status` or `quota`, so those two were not asked. Three requests were sent to each.

<a id="permission-to-edit-files-unreleased"></a>

## Permission to edit files

From v0.6.0.

A headless turn cannot ask a person for permission. For each headless Claude Code or Codex route, `agent.<target>.permission` says whether the route has a setting that lets its agent change files. It is a warning, never an error, and the verdict line counts it.

| Status | When |
| --- | --- |
| `ok` | The route sets a permission mode or sandbox that can allow edits, or an `--allowedTools` rule for them. For Claude Code, also when the account folder's `settings.json` has such a mode or rule |
| `warning` | Nothing doctor read allows edits, the mode is `default`, `manual`, `plan` or `dontAsk` with no rule for edits, the sandbox is `read-only`, or a deny or ask rule names edits. The fix names the setting a person can add |
| `unavailable` | The route passes `--settings`, or a Codex route sets no sandbox but has `extra_args` |

What a warning does not know:

- **Claude Code.** Doctor reads `permissions` in the `settings.json` of the account folder the route names, the same file as for [route billing](#route-billing), and prints no rule from it. A route that names no account folder uses the default login, whose settings are not read. Project and managed settings are not read either. Any of these can allow edits.
- **Codex.** Its `config.toml` is not read and can set a sandbox.

An `ok` means the setting is there. Neither program was asked what it allows. To add a permission, see [let a headless agent edit files](setup.md#let-a-headless-agent-edit-files).

<a id="task-files-outside-the-project-unreleased"></a>

## Task files outside the project

From v0.6.0.

A headless Claude Code turn refuses to read a file outside its working directory unless a rule allows it. When a loop shares a goal, `agent.<target>.task_access` says whether a Claude Code route's agent gets its task.

| Status | When |
| --- | --- |
| `ok` | The task text is in the prompt file, so it is sent with every turn |
| `warning` | The goal names an existing file outside the project that no rule allows; or the task text in the prompt file and in the task file differ |

There is no check when every file the goal names is in the project or allowed by a rule, when a reference is not an absolute path to a file, or when the route passes `--settings` or `--add-dir` or uses the `auto` or `bypassPermissions` mode. The rules read are the same as for [the allow-list](#allow-list-for-looptender-commands). Of file rules, only `Read` and the exact rule setup writes are recognised.

<a id="codex-and-looptender-complete-unreleased"></a>

## Codex and `looptender complete`

From v0.6.0.

`agent.<target>.completion` says whether a Codex route's agent can mark the loop complete. Codex's sandbox refuses the loop's state folder, so the agent can only leave a [completion request](native-lanes.md#a-codex-loop-says-it-is-finished), and only where the sandbox lets it write one.

| Status | When |
| --- | --- |
| `ok` | The sandbox is `workspace-write`: the agent can request completion, and the supervisor records it at its next check |
| `warning` | The sandbox is `read-only`, which refuses the request too; the loop's request folder is withheld (see `agent.<target>.request_folder`); or the route names no sandbox, so Codex's own default applies: read-only, unless its `config.toml`, which is not read, names another |
| `unavailable` | The route sets no sandbox but has `extra_args`, or the state folder is inside a folder the route may write |

There is no check for `sandbox: danger-full-access`. After a warning, a person can allow `workspace-write` or [complete the loop](setup.md#let-the-agent-mark-the-task-complete). Do not make the state folder writable: that would also let the agent change the loop's stops, pauses and holds. The check reads the configuration and the folder, and does not ask Codex.

<a id="allow-list-for-looptender-commands-unreleased"></a>

## Allow-list for looptender commands

From v0.6.0.

A wake policy tells the agent to run looptender by the program's path, for example `/opt/example/bin/looptender complete -c ...`. A Claude Code rule for the bare name, `Bash(looptender:*)`, does not match that, so the command can be refused. If `complete` is refused, a finished loop keeps sending turns. For each headless Claude Code route, `agent.<target>.allow_list` compares two sets of rules with the commands in the wake policy (`complete`, `await-user` and `cortex recall`): `--allowedTools` and `--disallowedTools` in the route's `extra_args`, and the allow, ask and deny rules in the `settings.json` of the account folder the route names.

For a coordinator the fix names one rule for every looptender command, as `init --role coordinator` writes; for any other loop it names one exact rule for each missing command, as `init` writes when a person [allows it](setup.md#let-a-headless-agent-edit-files). `cortex recall` counts for such a loop only when it has a project memory directory. A loop counts as a coordinator here when its configuration has `lanes_own_folders_only: true` or its native lanes are on.

| Status | When |
| --- | --- |
| `ok` | Every command the loop needs is covered, or the permission mode is `bypassPermissions` |
| `warning` | A command is not covered, or a deny rule, or an ask rule in the account folder, refuses it. The fix names the rule a person can add |
| `unavailable` | It could not be checked: an entry that might apply has a form looptender does not understand, the prompt does not hold the generated wake policy, the mode is `auto`, the route passes `--settings`, or the system is Windows |

It reads the rule forms in [Claude Code's permission documentation](https://code.claude.com/docs/en/permissions): `Bash`, `Bash(command)`, a `*` anywhere, and `:*` at the end. An entry with a backslash, `$` or `~`, or with quotes that do not match the command as written, is not guessed at when it could name the program.

Limits: the rules are compared as text and Claude Code is not asked. A rule counts when it matches the command with the quotes around the paths, or without them when the paths have no space. Claude Code 2.1.354 matched both forms for the program's path, and refused the unquoted form for a path with a space. Project and managed settings can hold rules too and are not read, nor are the default login's settings when the route names no account folder, so a warning can be wrong when the rule is there. The check only informs: it never changes an allow-list, a permission, `PATH` or the configuration, and it does not change doctor's exit status.

## Grok Build diagnostics

For a Grok Build loop, doctor resolves the configured `agent` executable and may read `--version`; `--offline` skips that call. It recognizes the date/hash version shape and, on the ACP transport, the version `grok` prints, without treating it as a verified compatibility range. Account identity, login health and quota state remain unavailable. The `agent.<target>.capabilities` check also describes the missing IDE attachment, interactive permission bridge and quota/reset/fallback support. Doctor never runs Grok Build login, model-list or prompt commands. These source-only checks do not establish real-provider readiness; see [Grok Build evidence](cursor.md).

## BB automation diagnostics

Select an existing script automation explicitly:

```sh
keepgoing doctor -c /private/example-loop/keepgoing.yaml \
  --bb-automation auto_example --bb-project proj_example --json
```

The two selection flags are required together. `--bb-cli /path/to/bb` optionally selects the BB executable for this query, independently of the loop's provider CLI. The selection is used only for this diagnostic invocation and is not written into configuration. No automation is discovered by matching prompt or script text.

Doctor calls only `bb automation show <id> --project <id> --json`, under the ordinary command timeout and output limit. It verifies both returned IDs, requires a script automation and an explicit enabled field, and parses timestamps as Unix milliseconds. `scheduler.bb` reports disabled automation, missing or overdue next-run metadata, and a reported failed last run as warnings. Missing CLIs, query errors, unexpected shapes or timestamps, and agent-mode automations remain unavailable. Unknown last-run outcomes are shown as `unknown`, never raw text.

The optional `bbAutomation` JSON object contains `state` (`registered`, `unavailable`, or `offline`), the selected `id` and `projectId`, `enabled`, UTC `nextRunAt`/`lastRunAt` when present, a recognized `lastRunStatus`, `loopVerified: false`, and an explanatory message. No automation name, script, prompt, environment, script path, error text, or run output is displayed or used for a decision. `--offline` skips the query even if the selected CLI is missing.

This is registration and historical run metadata, **not verified loop scheduling**. An enabled record does not prove that the scheduler process is alive, its binary is current, or its script invokes this loop. A skipped run may be a normal silent tick; a successful script does not establish task progress. The selected automation's next-run time stays separate from the report's `nextCheck`, which still requires a responding built-in daemon. Doctor never runs, pauses, resumes, edits, or creates an automation, and never changes loop control holds.

Offline fixtures cover the read-only command and deadline, identity mismatches, unsupported modes, redaction, stale/disabled/failed metadata, invalid selection, and unchanged held state. A read-only macOS smoke check against an existing BB script automation verifies the live response shape; it does not run the script or verify its loop binding. These automation checks do not inspect launchd, systemd, cron, or Windows Task Scheduler. Managed launchd/systemd diagnostics are available separately through [service status](services.md).

## Runtime path access

`state.write_access` checks write and search permission on the runtime directory using the OS access API on macOS and Linux. If the directory does not exist, it checks the nearest existing ancestor and labels that result explicitly. It never creates directories or temporary files. An inaccessible path, read-only filesystem, non-directory ancestor, or dangling directory symlink is reported without exposing the path or raw filesystem error.

Existing regular `runs.jsonl`, `tick.lock`, and `daemon.lock` files get separate `state.<filename>.write_access` checks: history needs write access, while locks need read/write access. Append/lock symlinks and other special files are skipped with an unavailable result. Atomic JSON records are replaced through their directory; doctor does not incorrectly require direct write permission on their existing files. Their readability checks still apply.

These checks run offline too and never write data, take a lock, change permissions, or alter control holds. They use the caller's current host context, which may differ from the scheduler's. On macOS/Linux, the OS access API evaluates real credentials, so doctor supports only ordinary non-root callers with matching real/effective user and group IDs. Unix checks never open files for writing. Privileged or mismatched Unix identities and unsupported platforms are explicitly unavailable.

On Windows, doctor uses [CreateFileW](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew) with `OPEN_EXISTING`, requests the needed rights, and immediately closes the handle without reading or writing data. It permits read/write/delete sharing and never creates or truncates a file. Directory checks request file creation, subdirectory creation, and traversal rights; history checks match Go's append-open rights, while lock checks request read/write rights. Directory handles require `FILE_FLAG_BACKUP_SEMANTICS`, so doctor first excludes thread impersonation and enabled backup/restore privileges to avoid a permission bypass. Unknown token information remains unavailable; no privileges are enabled or changed. Sharing conflicts are unavailable, not classified as permission denials.

An `ok` result means the OS allowed the requested access at check time. It does not guarantee a future write, sufficient disk space, lock acquisition, file replacement, or access to every nested target directory. ACLs may affect the OS decision, but this is **not an ACL privacy audit**: owner-only mode bits alone do not prove that nobody else has access. No ACL entries or account identifiers are printed. Permission denials are errors; unclassified filesystem failures remain unavailable.

Offline fixtures cover denied/read-only/unknown results, missing ancestors, dangling links, append/lock selection, unchanged held state, and redaction. Native macOS/Linux tests exercise read-only directory and lock permissions under an ordinary user. Native Windows CI fixtures exercise allowed and denied directory access, missing ancestors without creation, append-only DACLs, read-only files, sharing conflicts, unchanged contents, released handles, and offline held state. Test DACL changes are confined to temporary fixtures; production doctor never changes permissions. Pure fixtures cover enabled/disabled privilege filtering and malformed token metadata. These tests do not verify remote shares, every reparse-point type, impersonation behavior, or every Windows architecture; DACL privacy inspection is separate below.

## Linux ACL metadata

Each successfully opened file or directory checked by doctor also gets a `<check-id>.acl` entry, such as `config.permissions.acl`, `task.acl`, or `state.directory.acl`. On Linux, doctor queries only the sizes of `system.posix_acl_access` and, for directories, `system.posix_acl_default`. It never loads ACL values or principal identifiers, executes an ACL command, or changes filesystem metadata. These checks work offline and preserve control holds.

Present metadata produces a warning to review ACL rules alongside mode bits. A directory's default ACL governs inheritance for new objects and can exist while that directory still has owner-only mode bits; see [Linux ACL semantics](https://man7.org/linux/man-pages/man5/acl.5.html). Presence alone does not establish that another user can access private data: doctor does not evaluate ACL entries or effective permissions for other users.

`ENODATA` is reported as **not reported (absent or hidden)**, because [the Linux API documents both possibilities](https://man7.org/linux/man-pages/man2/getxattr.2.html). Unsupported filesystems, permission errors, unexpected results, and other platforms are unavailable. No detected metadata is never treated as a privacy all-clear. If either query detects metadata, the check warns even when the other query is unavailable, with both results shown.

This Linux check inspects the configured path's target, following symlinks like the existing readability check. It does not inspect ancestor ACLs, missing paths, every nested runtime file, or non-POSIX ACL formats. macOS and Windows metadata have separate implementations below. Results are observations at query time, not a guarantee against subsequent filesystem changes. Mode-bit and runtime-access checks remain separate.

Fixtures cover present/default/unknown/hidden metadata, error redaction, and offline held loops without provider calls. A native Linux fixture creates a default ACL in a temporary directory, verifies detection despite `0700` mode bits, and confirms the query leaves ACL bytes and files unchanged. The native fixture skips filesystems without POSIX ACL support; CI logs that case separately so its execution can be verified.

## macOS ACL metadata

The same `<check-id>.acl` entries inspect macOS extended ACL metadata through `getattrlist`, requesting only `ATTR_CMN_EXTENDED_SECURITY`. A fixed 12-byte buffer receives the length and attribute reference. `FSOPT_REPORT_FULLSIZE` supplies the full required size while leaving the variable security payload outside that buffer. Doctor validates the header layout and length arithmetic, then reports metadata presence without loading ACL entries, owner/group identifiers, or principal UUIDs. The interface is described by [Apple's metadata API](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/getattrlist.2.html) and the current [SDK definitions](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/attr.h).

Present metadata warns even when Unix mode bits are owner-only. A zero-length payload is **not reported (absent or unsupported)**; failed queries and malformed headers are unavailable. None is a privacy all-clear. An empty ACL structure can still count as present metadata: doctor does not inspect entry counts, allow/deny rules, or inheritance flags, and does not apply Linux default-ACL semantics to macOS.

The query follows the configured symlink target and runs offline without commands, writes, or locks. It checks the same successfully opened paths as the other file diagnostics, not ancestors or every nested runtime file. Native temporary-file and directory tests add an ACL while retaining `0600`/`0700` mode bits, verify the warning, exercise symlink targets and removal, and check that inspection leaves file contents, modes, modification times, and ACL presence unchanged. Separate fixtures cover malformed/truncated headers, offset and length overflow, failed queries, private output, and held state. No real account changes or provider calls are used.

## Windows DACL metadata

Windows uses the same `<check-id>.acl` entries. Doctor resolves the configured symlink path and calls [GetNamedSecurityInfoW](https://learn.microsoft.com/en-us/windows/win32/api/aclapi/nf-aclapi-getnamedsecurityinfow) for DACL information only. Windows allocates a security descriptor; doctor asks native APIs for DACL presence and entry count, then frees that allocation. Unlike the Unix size-only queries, this API obtains the descriptor in native memory, but doctor never parses ACEs, resolves SIDs, requests owner/group/SACL information, or prints descriptor contents.

The result distinguishes four cases:

| DACL metadata | Status | Meaning |
| --- | --- | --- |
| Null or absent | `error` | The DACL allows unrestricted access; other security mechanisms are not evaluated. |
| Empty | `warning` | No access is granted through DACL entries. Review whether the supervisor can operate. |
| Contains entries | `warning` | Rules exist, but their effective grants, denies, and inheritance were not evaluated. |
| Query failed or unavailable | `unavailable` | No conclusion; raw errors and descriptor contents are withheld. |

[Microsoft distinguishes null and empty DACLs](https://learn.microsoft.com/en-us/windows/win32/secauthz/null-dacls-and-empty-dacls). A populated or empty DACL is not reported as a privacy all-clear. These checks do not evaluate the caller's token, privileges, integrity level, share permissions, effective write access, ancestor ACLs, or every nested runtime file. They inspect only paths that passed the existing readability/type checks, and cannot guarantee that permissions remain unchanged after the query.

Inspection works offline without commands, permission changes, temporary writes, or locks. Dedicated Windows CI runs native in-memory null/absent/empty/populated descriptor fixtures and temporary-file/directory queries, plus shared redaction and held-loop fixtures. No descriptor is installed onto a real file by these tests. They verify local native APIs, not every filesystem, remote share, reparse-point type, or Windows architecture.

## Saved headless sessions

For each configured primary or enabled fallback using the Claude Code or Codex headless adapter (and the primary-only Grok Build adapter in v0.2.0), doctor inspects `targets/<target>/session` under the loop's state directory. The `agent.<target>.session` check and the JSON `sessions` map identify the saved resume ID. Text output labels it as saved and unverified live. BB and custom process targets do not have these fields.

Each map entry has `state` (`saved`, `missing`, or `unavailable`), an optional `id`, `source: "runner_session_file"`, `liveVerified: false`, and an explanatory `message`. Missing records are normal before a resume ID is saved. An unreadable or unrecognized record produces a warning without displaying its content. Only UUID-shaped IDs from regular files of at most 128 bytes are displayed; symlink records are not followed. Other ID formats still work as before in the runner, but diagnostics withhold them.

This inspection works in offline mode, does not modify holds or session files, and never reads prompt, stdout, stderr, or transcript files. A saved ID may belong to a previous turn; it does not prove that a process is running, that provider history still exists, or that a session can resume under the current account/settings. A first turn can be active before any ID has been saved. Live identity checks remain planned.

## Stated accounts

When a route names an [accounts catalog](accounts.md#say-which-account-a-route-uses) entry with `account`, doctor compares it with the catalog for consistency only: the entry exists, has the route's provider, and names the same account or config directory when both name one. The `agent.<route>.account` check is `ok` with the entry's label, an `error` for a headless or command route that does not match, and a `warning` for a BB thread route whose ID is not in the catalog (a BB thread route is otherwise assigned by you and not verified). A catalog that cannot be read is one `accounts.catalog` warning and never stops supervision. Routes without `account` add no check. Nothing is run and no credential or directory is read or printed.

Doctor also reads the catalog for Claude Code entries whose selection is `explicit_directory` and whose directory is Claude Code's default config directory (`~/.claude`, `%USERPROFILE%\.claude` on Windows; compared after resolving symlinks, and without regard to case on Windows). Each is an `accounts.<id>.directory` `warning`, never an error: Claude Code treats CLAUDE_CONFIG_DIR set to that directory as a different login context from the default login, so the entry can report no login while you are signed in. The fix is `--selection inherited` for the default login; an explicit directory is for a second, separate config directory. Codex entries are not flagged, because the same behaviour is not established for CODEX_HOME. A missing or unreadable catalog adds nothing here. Nothing is run and no credential is read.

## Headless login status

For primary and enabled fallback headless agents, doctor runs the provider's status command with the target's environment overrides and working directory. See [Headless sign-in](headless-signin.md) for per-provider and per-platform authentication steps on machines without a local browser.

- Claude Code: `claude auth status --json`. A boolean `loggedIn: true` with exit 0 is `ok` (or `warning` if a reported RFC 3339 `expiresAt` / `tokenExpiresAt` timestamp has passed or is within 24 hours); `loggedIn: false` with exit 0 or 1 is a `warning`. When present, allowlisted `authMethod` (`credential source`) and `apiProvider` (`provider`) tokens are surfaced; when no expiry timestamp is reported, doctor notes `expiry not reported by CLI`. On a route configured for subscription billing (the default), doctor (`doctorClaudeLoginWithBasis`) also warns if `authMethod` reports an API-key credential (`api_key`, `console`, `bedrock`, `vertex`, `foundry`)—advising either signing in with the intended subscription account or configuring the route as metered—or if `authMethod` is `"none"` or `loggedIn` is `false`, noting that headless `claude -p` requires a signed-in subscription (or explicit metered configuration if `-p` defaults to `--bare`). Missing/malformed JSON, contradictory success with a failed command, and other failures are `unavailable`. The command and its exit codes are described in the [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference).
- Codex: `codex login status`. Exit 0 is `ok`, meaning credentials are present according to the [Codex CLI reference](https://developers.openai.com/codex/cli/reference/); doctor notes that credential source and expiry are not reported by `codex login status`. Any failure is `unavailable`: doctor cannot distinguish missing credentials from an unsupported command or operational error using a nonzero exit alone. It never parses the prose output.
- Antigravity: `agy login --status`, run only when `agy --version` reports 1.5.28 or later, the first version whose [CLI reference](https://antigravity.google/docs/cli/reference/) documents it: exit 0 if signed in, 1 otherwise. Exit 0 is `ok`, exit 1 is a `warning` that the route is signed out, and any other exit, error or timeout is `unavailable`, as is an earlier or unrecognized version. Only the exit status is read. It does not show which account is signed in or whether a turn will be accepted.

These checks report local provider status, not server validation, subscription identity, available quota, or model access. They do not sign in, sign out, or make model requests. Account identifiers, emails, org names/IDs, subscription types, tokens, paths returned by providers, unrecognized values, and raw output are withheld. Doctor does not open credential files itself. The provider may perform its own ordinary CLI housekeeping.

`--offline` skips these commands. BB-managed provider authentication remains unavailable. A headless target with `extra_args` also has an unavailable login check, except a Claude Code route whose `extra_args` holds only `--allowedTools` rules (from v0.6.0): arbitrary turn arguments can override authentication settings, and doctor does not replay them. Disabled fallback agents are not queried. The doctor's inherited environment may differ from an external scheduler's; run diagnostics in that scheduler's context when checking its account selection.

## Route billing

For a headless Claude Code route with its own account directory, doctor compares the declared [billing basis](api-routes.md#how-the-account-directory-is-read) with the directory's `settings.json`, by names and the base URL's host only:

| Check | Status |
| --- | --- |
| `agent.<target>.billing` | `ok` when they agree; `warning` when the declaration is looser than the directory, or when `settings.json` could not be read; when the account router's state could not be read, a loopback address reads as local and the reason says so |
| `routes.<id>.billing` | `warning`: the route is left out of this loop's order (`billing_mismatch`), with the reason |
| `config.env.<name>` | `warning`: a name in a Looptender `env` ends in `_TOKEN`, `_KEY` or `_SECRET` and looks like a credential; only the name is shown |

A key-shaped name in a Looptender `env` never reaches doctor: the configuration is refused at load.

## Billing variables a headless turn would inherit

A headless Claude Code or Codex turn runs with the supervisor's whole environment, less BB and supervisor-session variables, plus the route's `env`. Some variables in that environment decide who pays: in non-interactive mode Claude Code uses `ANTHROPIC_API_KEY` "always … when present" and ranks it, `ANTHROPIC_AUTH_TOKEN`, the cloud-provider switches and a profile named in `ANTHROPIC_PROFILE` above the subscription login ([authentication](https://code.claude.com/docs/en/authentication), [environment variables](https://code.claude.com/docs/en/env-vars)); `codex exec` reads `CODEX_API_KEY`, which "takes precedence over any other auth method" in Codex's own source ([non-interactive mode](https://learn.chatgpt.com/docs/non-interactive-mode), `codex-rs/login/src/auth/manager.rs`). So a route the person thinks of as a subscription can be billed to a key. Since API routes ([API routes](api-routes.md)), no Claude Code session Looptender starts (turns, checks, owned schedules, Ask) inherits the Claude Code variables in the table below except `ANTHROPIC_BASE_URL`: Looptender removes them from the environment it passes on, and a route's own `env` cannot set a key-shaped one. An owned schedule's Codex session does not inherit `CODEX_API_KEY` ([schedules](schedules.md#billing-variables-in-the-executors-environment)); a loop's Codex turns still do.

For each primary and enabled fallback, doctor adds one `agent.<target>.environment.<name>` check for each of these variables that is set to a non-empty value:

| Route | Variables | Check |
| --- | --- | --- |
| Claude Code | `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` | inherited: `ok`, removed from the route's turns and checks; in a route's `env`: refused at load |
| Claude Code | `ANTHROPIC_PROFILE` | inherited: `ok`, removed; in a route's `env`: `warning`, turns may be billed to that Anthropic profile |
| Claude Code | `ANTHROPIC_FEDERATION_RULE_ID`, `ANTHROPIC_ORGANIZATION_ID` | inherited: `ok`, removed; in a route's `env`: `warning`, turns may be billed to a Console organization through Workload Identity Federation, which needs both of them and an identity token ([WIF reference](https://platform.claude.com/docs/en/manage-claude/wif-reference)) |
| Claude Code | `CLAUDE_CODE_USE_BEDROCK` (Amazon Bedrock), `CLAUDE_CODE_USE_VERTEX` (Google Cloud's Agent Platform), `CLAUDE_CODE_USE_FOUNDRY` (Microsoft Foundry), `CLAUDE_CODE_USE_ANTHROPIC_AWS` (Claude Platform on AWS), `CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD` (Claude Models on Google Cloud), `CLAUDE_CODE_USE_MANTLE` (Amazon Bedrock Mantle) | inherited: `ok`, removed; in a route's `env`: `warning`, turns may be billed through that provider |
| Claude Code | `ANTHROPIC_BASE_URL` | `ok`, a routing notice: requests go to that endpoint; with no key or token set the subscription login is still used ([LLM gateway](https://code.claude.com/docs/en/llm-gateway)), and the endpoint sees its requests |
| Codex | `CODEX_API_KEY` | `warning`: turns may be billed to that key |

The variable is looked up in the route's `env` first: set there, the check says the route's `env` sets it; set there to an empty value, nothing is reported, because the turn then gets the empty value. Otherwise doctor uses the names the loop's running supervisor recorded when it started. At start, the daemon notes which variables from this list it inherited with a non-empty value: the names only, never a value, its length or any part of it, and nothing outside the list. It keeps them in memory and gives them only in its answer on the authenticated local channel `status` and `doctor` already use; nothing new is written to disk, and nothing decides anything from them. A variable the supervisor inherited gets the warning (or the routing notice) saying so. A variable set where doctor runs but not inherited by the supervisor gets an `ok` line saying the supervisor did not inherit it, so an exported key in a developer shell no longer warns when supervision runs as a service without it. That covers only turns the running supervisor starts: a `looptender tick` run from that shell, or by an external scheduler with that environment, takes only the check lock, can run beside the daemon, and passes its own environment to its turn. The set is the one the daemon started with: after changing a service manager's environment, restart supervision before checking again. Any process running as the same user can read the private endpoint file and query the daemon, so it can read these names; they tell it nothing new, because such a process can already read the daemon's environment, values included (for example with `ps -E` on macOS).

When no supervisor answers, with `--offline`, or when the supervisor's build does not record the names (any build before this change, v0.5.0 included), doctor looks the variable up in its own environment instead and the message says which of those applied. A daemon started with `start --background` from the same environment has the same variables; a service started by launchd or systemd has only what its service file and service manager give it (the service files looptender writes set only `PATH` and an empty `BB_THREAD_ID`).

Any non-empty value of a `CLAUDE_CODE_USE_*` switch is reported, `0` and `false` included. Claude Code documents that it "treats the empty value as unset for provider selection", but not how it reads `0` or `false` for these switches, so whether such a value turns the switch off is not verified.

Every Claude Code session Looptender starts, and the Cortex turn audit's `claude -p` call, removes the same Claude Code variables from its environment, from the same list (`internal/billingenv`), and keeps `ANTHROPIC_BASE_URL` ([turn audit](cortex-audit-turns.md)).

Only the variable's name is shown, in text and JSON, never its value, length or any part of it. The check never changes the exit status, removes nothing from any environment itself, changes no route and never holds a loop. For a Codex route, the fix is to unset the variable where supervision starts (`unset NAME`, or `Remove-Item Env:NAME` in PowerShell on Windows); for a service, first remove it from the service manager's environment (`launchctl unsetenv` on macOS, `systemctl --user unset-environment` on Linux, and from `~/.config/environment.d` if it is set there, or it returns at the next login); then restart supervision. A route's own `env` is edited in the configuration.

Not checked: archived loops, disabled fallbacks, and every route kind other than headless Claude Code and Codex: BB routes (a BB thread runs in BB's environment), Grok Build (its own API-key variable is not checked here), Antigravity, sessionpipe, process and defined agents. Not covered for Claude Code and Codex: `OPENAI_API_KEY`, which the Codex source reads only for `codex login`, not as a turn credential (not verified against a live Codex); `CODEX_ACCESS_TOKEN`, which Codex reads before the route's stored login, and `CLAUDE_CODE_OAUTH_TOKEN`, both subscription or workspace tokens rather than metered keys, though either can select a different identity from the route's account directory; `ANTHROPIC_IDENTITY_TOKEN`, `ANTHROPIC_IDENTITY_TOKEN_FILE` and `ANTHROPIC_WORKSPACE_ID`, which do not turn on federation without the two variables above; `ANTHROPIC_CUSTOM_HEADERS`, which can carry an authorization header, though its effect on billing is not documented; a Codex `model_providers` entry's `env_key` and Claude Code's `apiKeyHelper`, which are in settings files this check does not read ([the default login](#the-default-claude-code-login) and [route billing](#route-billing) read Claude Code's). There is no way to acknowledge a warning: the daemon's recorded set is what doctor reports.

## The default Claude Code login

A headless Claude Code route that names no account folder runs on the default login. If `settings.json` in that folder sets an API key, a key helper or a custom endpoint, the loop can be billed per use while its route says subscription. Doctor reads the file with the check [owned schedules](schedules.md#a-route-on-the-default-claude-code-login) use, for the primary and each enabled fallback, and adds `agent.<target>.default_login`:

| Finding | Status |
| --- | --- |
| The settings show a paid login or a custom endpoint | `warning`, with the loop, the route and what to remove |
| `settings.json` or the folder cannot be read | `warning` |
| `CLAUDE_CONFIG_DIR` is empty or not an absolute path where supervision started or in the route's `env` | `warning`: doctor cannot tell which folder that is |
| The running supervisor uses a folder this shell does not | `unavailable`: doctor cannot tell, and reads no other folder |
| The route runs in a BB thread on Claude Code | `unavailable`: the folder comes from BB's environment |
| No `settings.json`, no folder yet, or nothing paid | no line |

Routes of the loop that share a finding share one line, named after the first of them. Doctor checks one loop at a time, so another loop on the same folder shows the warning in its own report; correct the folder once.

**Which folder.** A loop's session gets the supervisor's environment plus the route's `env`: the folder is the one `CLAUDE_CONFIG_DIR` names there, or `.claude` in the home folder. A service often has no `CLAUDE_CONFIG_DIR` although a shell has one. The running supervisor therefore reports which folder it uses, as a keyed digest on the local diagnostic channel, never as a path, and doctor compares it with `~/.claude` and with the folder of its own shell. When no supervisor answers, with `--offline`, or when the supervisor's build does not report the folder, doctor says it cannot tell. It then reads the folder a check started from its own shell would use, and says so: a paid or unreadable one is a `warning`, otherwise the line is `unavailable`.

This is a warning only. Loops, routing, `validate`, holds, sends and the exit status are unchanged. No value from the file and no folder path is shown. The address [subscription switching](accounts.md) writes is accepted. Not seen: a Console login Claude Code stores itself, a project's `.claude/settings.json` and managed settings. Codex files are not read.

## Recent history is not scheduler health

A last check older than `--stale-after` produces a warning. The default is 30 minutes; set it above your external scheduler's interval:

```sh
keepgoing doctor -c /private/example-loop/keepgoing.yaml --stale-after 2h
```

`supervisor.failed_checks` warns while the last recorded checks in a row failed to observe or act, with the count and since when. v0.6.0 counts a check that read the agent's state as `unknown` too, and say so. The reports a person gets are described in [when the agent cannot be read](operations.md#when-the-agent-cannot-be-read).

From v0.6.0: `supervisor.agent_pending` warns when the last check read the agent as `pending` and it had been so for 3 hours or more, with since when and what to look at. It is absent otherwise, and `unavailable` if the record of it cannot be read. See [when the agent stays pending](operations.md#when-the-agent-stays-pending).

No history means no completed tick is recorded; enabling alone does not run a supervisor. A future timestamp warns about clock differences or a test using `--now`. A recent tick, including a dry-run tick, is historical evidence only: it does not prove the daemon or scheduler is still alive.

New ticks record their build label: doctor compares that historical label with its own and warns if they differ. Empty or `dev` labels cannot identify a build. A historical match does not prove which binary is currently running; a mismatch does not establish which is newer. Legacy tick records without a build label remain unavailable.

## Live daemon diagnostics

New `keepgoing daemon` instances provide a loopback-only diagnostic endpoint. Status and doctor send a fresh challenge and verify the reply against the private endpoint record and the state directory identity. A stale file, copied endpoint from another loop, or reused listening port cannot by itself establish liveness. Queries never acquire the daemon lock, start an agent, or alter control state. New snapshots also carry optional process/invocation metadata for Linux [service binding](services.md#linux-service-to-daemon-binding); public status and doctor reports omit the IDs, and responsiveness alone does not verify a service relationship. If diagnostics cannot start, the daemon warns and continues supervising.

JSON includes `daemon` with `state` (`responsive`, `not_recorded`, `unavailable`, or `skipped`), an explanatory `message`, `binaryComparison`, `dryRun`, and `nextCheck`. A verified response also supplies `phase` (`checking` or `waiting`), `startedAt` (when the daemon process started; after a switch to the installed build, `buildStartedAt` is when that build took over), `observedAt`, and `nextCheckAt` while waiting. `scheduler` is `ok` only for a verified response; `supervisor.live_version` compares that daemon's build label, independently of the historical `supervisor.version` check. Raw build labels, the verification key, and endpoint address are withheld.

A responding daemon is not necessarily making progress: it can be stuck in a check while its diagnostic endpoint still responds. The next normal check is due after the current pass plus the configured interval, subject to control-poll timing. Control changes can trigger an earlier pass. These times are not a promise of execution through sleep, shutdown, or a stuck pass. Dry-run daemons report their mode explicitly.

The query is capped at one second (a shorter doctor `--timeout` applies). Endpoint records and responses have size limits; the endpoint binds only to `127.0.0.1`. The record is private runtime state and contains a random verification key, which is neither sent in requests nor printed in reports. Clean daemon shutdown removes its record. Failures remain unavailable, and `--offline` skips the query entirely.

Older daemons and external schedulers, including BB automations, launchd, systemd, cron, and Task Scheduler, are **not inspected** by this interface. No endpoint does not mean no supervisor. Service installation is also unverified. The configured daemon interval is never used to invent an external scheduler's next-run time.

<a id="linux-boot-start-and-lingering-unreleased-source"></a>

## Linux boot-start and lingering

From v0.6.0.

On Linux hosts, when a recorded systemd user service plan exists for the loop's state directory, `doctor` adds a read-only `service.boot_start` check using the same inspection as [`looptender service status`](services.md#boot-time-start-detection-and-system-unit-template):

- `ok`: the systemd user unit is enabled and login lingering is on for the current Linux user, so systemd can start it at boot without a login session.
- `warning`: the user unit is absent or disabled, or login lingering is off. The check's `fix` prints the exact manual command to run (`sudo loginctl enable-linger <user>`, `systemctl --user enable <label>`, or `looptender service print-system-unit --user <user> -c <config>`).
- `unavailable`: unit registration, enablement, or login lingering could not be determined, or the recorded service plan could not be validated.

The check is skipped under `--offline`, on non-Linux hosts, and when no systemd user service record exists. It never enables lingering, writes files, or calls mutating `systemctl` or `loginctl` commands. Live Linux ARM64 hardware and reboot verification remain open.

Live headless session identity is **not implemented**. Doctor does not start an app-server or resume a session to infer it. Use [`fallbacks check --dry-run`](fallbacks.md#preview-manual-probes) to preview selected models, timeouts, and the scheduled cap without model calls or state changes. Dollar cost is explicitly unknown; monetary estimation and spending limits are not implemented. Removing `--dry-run` makes this a separate explicit operation outside the scheduled daily cap. Doctor never runs it automatically.

## Verification

Offline tests cover structured target results, account environment propagation, privacy, missing executables, corrupt records, stale/future timestamps, disabled or missing active fallbacks, and unchanged control state. Unix subprocess fixtures cover time and output limits and stderr suppression. Login fixtures cover logged-in/out signals, command failures, deadlines, working directories, separate account overrides, disabled fallbacks, extra-argument skips, and redaction. Workspace fixtures use temporary Git repositories with a linked worktree and cover inside, outside, unverified, path-free and offline results with an unchanged exit status. These checks do not establish server-side credential validity, paid handoff, external scheduler health, or full ACL/effective-access evaluation. Local daemon fixtures cover fresh challenges, wrong/copied/stale endpoints, deadlines, live build redaction, control changes, and state-directory reload rejection.

## Incident investigation: current coverage and priority gaps

Today looptender owns `control.json`, the last recorded check in `state.json`, and the decision history in `runs.jsonl`. These can distinguish an explicit hold from a supervisor that has stopped checking. Tick output can include report-delivery warnings; a scheduler wrapper may save that output separately or discard it, so an automation's successful/silent-skip status alone does not prove delivery. Inspect the configured wrapper's output destination when investigating existing installations. Do not assume a background daemon preserves raw stdout/stderr.

The [bounded tick history](#bounded-tick-incident-history) preserves normalized observations, supported structured provider codes/categories, retry intent, decision inputs and saved control changes. The separate [delivery ledger](#notification-delivery-evidence) records notification outcomes. [`timeline`](#offline-incident-timeline) combines these records offline; provider-host logs may still be needed for details outside this sampled contract, including root-cause investigation. No raw transcript or stderr is interpreted.

The [priority reliability checkpoints](roadmap.md#priority-reliability-checkpoints) cover active retry classification, keepgoing-owned structured evidence across adapters, failed-alert visibility, a read-only timeline and recovery verification. Active BB retry handling is available in v0.1.3 and fixture-tested; see [retry handling and recorded reasons](operations.md#bb-retry-and-stall-handling). Common evidence, decision inputs, control-save records and combined chronology acceptance are implemented below with offline fixtures; delivery diagnostics and the offline timeline are also implemented below with fixtures; existing-loop deployment and live recovery verification remain separate; see [release evidence](release-verification.md#v013-reliability-release-evidence). Records must exclude task/transcript text and secrets; unsupported provider details remain unavailable. Connectivity recovery alone must never resume an explicit hold.

### Interrupted BB turns and host availability

In v0.1.5, diagnostic records retain the finite code `thread_command_failed` from structured BB failures. The code remains an **unknown** decision error: it does not prove a host disconnect, network outage, quota limit or authentication problem. Error message/detail text is neither classified nor saved. Older redacted records cannot be recovered. This diagnostic correction is released in v0.1.5.

`TestIncidentJourneyBBInterruptedCommandRecovery` verifies the following offline through fresh CLI harness invocations and fictional BB responses:

- A failing status command or invalid JSON records unavailable observation, sends nothing and spends no recovery attempt.
- A readable `error` status with an interrupted terminal event and generic failure code stays unknown. Queued work prevents another prompt. Once the queue is empty, the existing policy permits one recovery attempt in this fixture: a continuation prompt through v0.1.5, and in v0.2.0 one retry of the failed turn with no prompt.
- If the error persists after the configured attempt cap, supervision enters an awaiting-user hold. A new active turn cannot clear that hold; explicit resume permits observation again and clears stale error evidence on the new turn.
- An isolated copy of looptender's journal reconstructs the sequence through `timeline`, including the generic code, unavailable observations and hold transitions, without provider logs or private error text.

This tests existing bounded re-prompt behavior. Through v0.1.5 the adapter recovers with `bb thread tell`. In v0.2.0 the same re-prompt decision retries the failed turn by reference with `bb thread retry` and sends no prompt; see [recovering a failed BB turn](operations.md#recovering-a-failed-bb-turn-by-retry). It does not restart BB's host daemon or distinguish the host cause from a generic failure. Checks cannot run while their own host or scheduler is unavailable. A transient failure that starts and ends between checks may leave no failure snapshot. Live unattended recovery from a host disconnect and host-specific structured classification remain unverified.

## Bounded tick incident history

Available in v0.1.3 or newer; **offline fixtures only**. Every invocation that reaches the supervisor tick attempts to write `incidents.json` in the configured private state directory, including held checks, failed observations and dry runs. Supported control commands also append records as described below. No new provider call is made for diagnostics. A hold records `not_observed`; a failed adapter call records `unavailable`. Successful adapter results retain their normalized state/error class and queue/child counts. BB retry intent is `retrying`, `not_retrying`, `unverified`, `expired` (a [stale retry notice](operations.md#stale-retry-notices) that was no longer honored), `declined` (v0.2.0: a notice dropped because [BB had already declined the retry](operations.md#a-notice-bb-has-already-declined)) or `unavailable`; headless/process retry intent is explicitly unavailable. These are check-time observations, not continuous event capture.

Recognized build labels include numeric release versions, `dev`, commit hashes (with optional `smoke-` prefix and `-dirty` suffix), and, after v0.1.3, numeric versions followed by `-dev.<7–40 lowercase hex characters>` or `-rc.<digits>`. Other suffixes remain `unavailable` rather than exposing arbitrary build text. Earlier records already redacted as `unavailable` cannot be reconstructed. A label is caller-supplied historical metadata, not a verified binary fingerprint.

Schema version 4 contains a monotonic sequence within retained history, check-start time, recognized build label, adapter kind, hashed configured-target alias, normalized decision action/cause/outcome, nudge/re-prompt counts after the tick, control flags before/after, and the last persisted active-recovery timestamp for that target. A missing control snapshot is null; `countersAvailable: false` means the recorded zero counters are placeholders because state could not be loaded. The target key correlates an alias; it neither identifies a provider session nor anonymizes guessable aliases. Only release-style numeric versions, `dev` and recognized commit/smoke hashes are retained as build labels; other labels are unavailable. Provider event time remains unavailable. The source/code fields below describe structured inputs and never infer a network root cause. Counts and recovery metadata come from supervisor state; they are not independent proof of progress or of the agent's current liveness.

The rolling JSON file retains at most **256 records and 512 KiB**. Through v0.1.5 it prunes the oldest record first, which at ten-minute intervals covers roughly 42 hours. v0.2.0 keeps the same total bound but splits it into [retention tiers and collapses repeated checks](#retention-tiers-and-collapsed-checks), so moves and holds cannot be evicted by routine checks or probe noise. `dropped` counts retention pruning, not failed writes or missed checks. Each write uses a 0600 temporary file, syncs it and replaces the previous snapshot under `incident.lock`. Readers can use the complete old or new file without locking. Runtime filesystem modes follow existing platform guarantees; Windows ACL evaluation is separate. Corrupt/truncated, oversized, future-schema and symlinked journals are refused without automatic reset. Unknown string values normalize to unavailable. This is not tamper-proof storage; deletion/rollback, external writers, disk failure, a crash during a tick and power-loss durability of directory metadata are outside its guarantees.

The history excludes task text, raw provider output/errors, lane/provider thread IDs, account/environment values, paths and webhook URLs. Read-only consumers should use the typed loader rather than treating legacy `runs.jsonl` or headless stdout as this contract. Existing history/artifact formats retain their previous behavior and are not covered by these new content guarantees.

A journal write failure produces a fixed warning and a non-success tick result **after** normal tick work; it cannot retract a prompt or undo a saved hold/stop. Existing `state.json`/`runs.jsonl` may already record the action, and they are not rewritten to include this later failure. Inspect the tick result/scheduler output for it. No notification is sent or replayed automatically. Checks refused before the tick (including lock/ownership/config guards), early notification polls and external file edits are not recorded here. Supported standalone control saves are captured below. The before/after control snapshots are not a complete control audit. Decision inputs are captured as described below. Combined R2 chronology acceptance is verified below; R3 adds durable delivery diagnostics; R4 adds the read-only incident view.

Offline tests reconstruct a synthetic BB retry, unavailable scan, recovery, lane-input hold and continued held checks using only this journal. Other fixtures execute a local process status command and read synthetic Claude/Codex result files through the actual adapters, exercise restart/retention, reject malformed/aliased history, exclude secret markers, and verify that journal contention does not block stop or undo holds. They do not verify a live provider outage or installed loop.

### Structured source metadata

Schema 2 adds `source`, `category`, `httpStatus` and `exitCode` and fills `providerCode` when a token is recognized. Unrecognized/missing strings are `unavailable`, unsupported numbers are null, and `sourceTime` remains `unavailable`. A numeric zero exit is distinct from a missing exit. The vocabulary is finite; raw unknown tokens, error messages and transcript text are never stored. These diagnostic fields are ignored by the decision engine and cannot authorize failover.

| Source | Evidence represented |
| --- | --- |
| `bb_status` | Structured thread status; no retained provider-error details. |
| `bb_provider_error`, `bb_system_error`, `bb_failure_event` | Recognized fields from the retained error summary. Complete log scans refresh that summary; it is not a timestamped stream of every error. |
| `bb_error_summary` | Legacy cursor classification with no detailed metadata; no log replay is added solely to reconstruct it. |
| `bb_rate_limits` | A blocked structured rate-limit window supplies the effective error classification. |
| `process_json`, `process_exit` | Parsed status JSON or the status command's exit; a process exit is not the supervised agent's own exit unless that command defines it so. |
| `runner_state`, `runner_exit` | Headless wrapper state or its recorded exit, without a recognized result/event. |
| `claude_result`, `codex_events` | Structured result/event fields already parsed by the adapter, plus a valid wrapper exit when available. |
| `codex_rate_limits` | The existing structured app-server limit check confirmed a blocked window. |

BB error metadata survives restart with the cursor and clears on recognized recovery/new turn. Incomplete log scans withhold details. Codex event metadata follows its existing accumulated classification; a later unknown token does not make an earlier classified error fresh. Retained details can therefore describe an older failure within the turn. Check-start time is the supervisor's observation time, not the provider error's occurrence time. This remains a sampled summary, not a complete incident event stream.

Loading a version-1 journal is read-only and keeps its version. The next successful append upgrades it to the current schema, preserving sequence numbers, retained records and pruning counts; old records keep their new fields unavailable. An older binary refuses the newer journal rather than overwriting it, which can make its tick return a history-write failure after normal actions. Keep tested and installed build labels explicit when deploying or rolling back. Offline fixtures cover upgrade/restart/recovery, partial scans, malformed numeric statuses, source distinctions, secret-marker rejection and metadata's independence from decision policy. No installed loop or live outage was used for these checks.

### Decision evaluations

Schema 3 records the ordered calls to the pure decision engine within each tick. `decisions.availability: captured` with an empty `evaluations` array means the engine was not called, for example because a saved hold or failed observation ended the check early. Legacy records have `availability: unavailable`; that is not evidence of an early hold. Loading versions 1 and 2 leaves the file unchanged; the next append upgrades to the current schema without fabricating old inputs. Older writers refuse the newer journal.

Each evaluation records a fixed stage, proposed action, normalized cause and a typed projection of policy inputs: control flags, state/error class, queue/child counts, retry flags, window eligibility, reached bounds, stall/wake/backoff durations, pre-action counters and thresholds, failover eligibility/availability and switch-back readiness. Durations are integer nanoseconds (fields ending in `Ns`), including negative clock deltas. Lane IDs, provider metadata and free-text reasons are excluded. Missing/unknown enum values are unavailable.

These are **values passed to the engine**, not proof that every condition was independently checked or every branch evaluated. `normal`, `switch_back_failed` and `handoff_failed` supply the ordinary policy inputs; early `deadline`, `progress_limit`, `send_limit`, `child_input` and `stop` evaluations supply only their applicable gate/observation/bound fields. Other zero/false values in those early evaluations are defaults, not verified clearance. Decision flags record that a hard bound was reached, not its configured deadline, total send usage or Git metadata. Observation availability remains in the tick snapshot.

A failed handoff or switch-back probe can produce a second evaluation with changed eligibility, and send reservation can produce a later bound evaluation. Proposed actions may differ from the tick's final action (for example an already-sent stop is suppressed) or may fail during execution. The record's outcome and final action remain separate; this is not proof of successful delivery. Pre-action decision counters can differ from the post-tick counters. Keep at most eight evaluations per tick, retaining the newest and recording omitted evaluations in `decisions.dropped` (separate from journal retention pruning). Current paths need fewer; the cap bounds future additions.

Offline fixtures cover stall/nudge/hold reconstruction, all early engine paths, failed handoff/switch-back re-evaluation, stop deduplication, dry-run adapter checks, exact negative duration preservation, privacy, retention and legacy migration. This adds no provider work, changes no decision policy and does not deploy the new binary to existing loops.

### Saved control changes

Schema 4 distinguishes `kind: tick` from `kind: control`. The CLI records successful saves by `enable`, `disable`, `pause`, `resume`, `stop`, `complete`, `await-user`, `start`, and `daemon --take-over`. Since v0.3.0, a [`session reset`](operations.md#starting-a-new-conversation-on-purpose) is recorded the same way, as operation `session_reset_by_thread` or `session_reset_by_terminal`, with unchanged gate flags. A [`session clear-unconfirmed`](antigravity.md#detached-runner) that cleared a turn is `session_clear_unconfirmed_by_thread` or `session_clear_unconfirmed_by_terminal`; up to v0.6.0 it was saved as `unavailable`, and those records stay as they are. Ownership that follows a handoff the supervisor made itself (see [fallbacks](fallbacks.md#hand-off-to-a-new-conversation)) is recorded as operation `supervisor_handoff`. An await-user hold the supervisor set from a [request file](native-lanes.md#a-codex-coordinator-asks-for-a-person) is recorded as `await-user_requested`, with caller `unavailable`. A completion the supervisor recorded from a [completion request](native-lanes.md#a-codex-loop-says-it-is-finished) is `complete_requested`, also with caller `unavailable`. The same two asked [through the BB plugin](native-lanes.md#a-bb-threads-request-through-the-plugin) are `bb_plugin_await-user_requested` and `bb_plugin_complete_requested`, or `bb_plugin_tool_await-user_requested` and `bb_plugin_tool_complete_requested` when the request names the plugin's tool, which is not checked (from v0.7.0; an older build shows the operation as `unavailable`). Repeated commands are recorded even if their gate flags do not change. A control record contains the operation, build, before/after gate flags, owner-presence flags and whether the owner identity/generation changed. Private notes, owner/thread IDs, owner generations and previous-owner details are excluded. No adapter, target, decision inputs, progress counters or recovery metadata are inferred for a control save.

The flags are copied inside the serialized control update, so an intervening writer cannot corrupt the before/after pair. `checkStartedAt` is the start of that locked update callback; `controlChange.saveObservedAt` is when the caller observed a successful save after the control lock was released. Neither is claimed as the exact filesystem commit time. `outcome: control_saved` says only that the save succeeded, not that a stop reached the agent, a daemon started, a report arrived or the overall CLI command succeeded. Rejected updates and failed saves produce no success record.

The journal append follows the control save and runs outside the control lock. Its sequence orders appends, not concurrent control mutations or overlapping ticks. Another control update can finish before the earlier record is appended; a crash can leave a saved change with no record. Clock changes also limit timestamp ordering. Tick snapshots include their own before/after observations and can overlap command records; they are not additional control mutations. This is bounded diagnostic evidence, not a complete or tamper-proof audit. Manual edits, setup initialization, low-level control writers and changes made by older binaries are not backfilled. Automatic holds retain their existing tick snapshots.

If the journal is locked, malformed or unwritable, the save stays in place. Standalone control commands emit a fixed warning, continue their existing log/report processing and return failure. A new completion declaration still gets its existing single delivery attempt, and repeating the command cannot replay it; no new notification retry is introduced. Existing control-log failures retain their prior report-skipping behavior. For `start` or `daemon --take-over`, a journal failure stops startup with an explicit saved-control error; the enabled flag or owner claim may already have changed, and all holds remain. Inspect status and repair history storage before retrying startup. An already-running supervisor can still observe those saved flags.

Schema-1/2/3 records load read-only as ticks with no control-change details. The next append upgrades to the current schema, preserving existing sequence/pruning counts and available observations/decision evidence. Older binaries refuse the newer journal. Tick and control records share the same retention budget. Offline fixtures cover command/held-tick chronology, no-op commands, owner privacy, startup/takeover, rejected/failed saves, history contention/corruption, migration, and preserved completion/report semantics. No installed loop was changed and no live provider was called.

### Target moves, probes and limit waits

Released in v0.2.0; **offline fixtures only**. Schema 5 adds the evidence needed to see how a loop was passed between targets:

- `targetKeyAfter` on tick records: the hashed alias of the active target after the check. It differs from `targetKey` only when that check handed off or switched back, so a move records both ends.
- `probes` on tick records: up to eight results per check, each with a hashed candidate alias, the tier (`scheduled` or `exact`; `manual` on the schema 13 records of a manual check), pass/fail and a normalized error class. `captured` with no results means the check ran no probe. Probe output, models, latency and reset times stay in the existing private health records.
- `kind: retarget`: a successful manual `retarget`, with the hashed source and destination aliases and `outcome: target_saved`. The `--note` text stays in `runs.jsonl` and never enters this history. A retarget observes, probes and sends nothing, and the record claims none of that. Retargeting to the already-active target moves nothing and appends no record.
- Causes `limit_wait`, `limit_no_fallback` and `limit_failover_disabled` replace `other` when a check sent nothing because of a provider limit: one with a known reset or, for `limit_no_fallback`, also one with no reported reset while another step may come back (unreleased). The cause is the decision engine's typed rule, not a match on reason text, so it also covers a wait decided after every handoff candidate failed its probe or after a failed switch-back probe. The reset interval remains in the recorded decision input (`resetInNs`).

These are hashes of configured aliases, exactly as `targetKey` already was. They name no thread, session, account or model, and they do not anonymize a guessable alias. Loading schema 1–4 is read-only and leaves these fields `unavailable`; the next append upgrades the file. Older binaries refuse a schema-5 journal, as with earlier upgrades. The 256-record and 512 KiB caps are unchanged; the new fields add roughly 50 bytes to an ordinary check and about 130 bytes per probe result, so probe-heavy history reaches the byte cap slightly sooner. A retarget whose history append fails keeps the saved target, prints a fixed warning and exits 1; it is not rolled back.

Not retained: manual `fallbacks check` probes and an automatic return to the primary when the active fallback is removed or disabled, before schema 13 (see below); target changes written by older binaries; and anything done outside keepgoing. In particular, work continued by hand in a different conversation leaves no record here. Run and chat identity belongs to the [run and conversation discovery](run-discovery.md) graph (D1–D3), which v0.2.0 records and `keepgoing runs` shows. This history deliberately defines no run, chat or conversation identity of its own, so the two cannot disagree; its events do not yet reference that graph's node IDs (roadmap R7c).

### Retention tiers and collapsed checks

Released in v0.2.0; **offline fixtures only**. Schema 6 keeps the total bound of 256 records and 512 KiB and reserves part of it for each of four tiers:

| Tier | Reserved | Records |
| --- | --- | --- |
| `key` | 64 | Who had the loop and whether it was held: a check that moved the target (handoff or switch-back), a retarget, an ownership change, daemon takeover or transfer step, and any check or control save that changed a hold flag (entered or cleared). |
| `condition` | 48 | Evidence of an ongoing problem: limit-wait checks, checks with a failed probe, and handoff or switch-back attempts that did not move the target. |
| `activity` | 80 | Wakes, nudges, re-prompts and stops; control commands that changed no flag; failed checks; records of unknown kind. |
| `routine` | 64 | Checks that executed nothing and changed nothing, including held checks and dry runs. |

**Reservations.** The reservations add up to 256. A tier may hold more than its reservation while the journal has room to spare. Once the journal is full, each append prunes the oldest record of a tier that holds more than its reservation, taking routine first, then activity, then condition, and key last. A tier at or under its reservation never loses a record to another tier's volume, and a higher tier's borrowed records are not taken while a lower tier is also over its reservation: a stream of wakes prunes older wakes, not moves. Probe failures and failed attempts are in `condition` precisely so that they cannot consume the room reserved for moves and holds. Within `key`, `route_change` records (edits to a loop's own route list) are capped at 16, the oldest pruned first, so list edits cannot consume it either. A tier still prunes its own oldest records once it alone exceeds what is available.

**Collapsed runs.** A check is repeatable when it executed no action, left the controls and the target unchanged, and attempted no move: no exact-tier probe ran and the engine was not re-evaluated after a failed handoff or switch-back. A dry run is always repeatable. Consecutive repeatable checks that are identical apart from their time, decision inputs and scheduled probes form a run. A run keeps its first check and its latest as full records; every check between them is folded into `collapsed` on the latest: `count`, `firstAt` and `lastAt` (the earliest and latest folded check times, even if the host clock moved backwards between them), `passedProbes` and `failedProbes`.

Scheduled probe results are folded only when they repeat that candidate's last result in the run's retained records. A candidate's first result in a run, a first failure, a failure with a different error class and a recovery each stay as their own record. Nothing is assumed: if the record that showed a candidate failing has since been pruned, its next result is retained whatever it is. Folded results are counted in `passedProbes` and `failedProbes`, and `probeTargetKeys` lists up to eight of the candidates they probed. Folded checks lose their own decision inputs (for example each check's remaining reset interval) and which result belonged to which candidate; retained records keep theirs. Any other record ends the run: a send, a control save, a different observation or counter, a new build label, an attempted move.

Examples, at ten-minute checks: a limit wait in which no probe runs is two `condition` records however long it lasts. With one fallback probed on a schedule, passing or failing every time, it is four: both ends of the wait before the first probe result, that first result, and the latest check carrying the counts. A handoff attempt whose candidates pass their exact probes but cannot be activated is its own record between the waits on either side, although its final action and cause match theirs. Failed switch-back probes after a handoff are attempted moves, usually followed by a wake of the fallback, and are never folded; they fill and then prune the `condition` tier and leave the handoff in `key`. Repeated failed checks collapse the same way in the `activity` tier.

**Accounting.** Sequence numbers are no longer contiguous. `nextSequence - 1` always equals retained records plus `dropped` (pruned) plus `collapsed` (folded), and a journal that does not add up is refused, as is a summary on a record that is not repeatable or whose span is inverted. `pruned` gives each tier's pruned count and `newestAt`, the local time of the newest record pruned from that tier: that tier's history is incomplete up to that time. When a record carrying a summary is pruned, its folded checks stay in the journal's `collapsed` total and no longer appear on any record.

**Limits of the design.** The reservations are record counts, not time guarantees, and the 512 KiB cap usually binds before 256 records do. Measured sizes: a retarget is about 1.0 KiB, a control save or a held check 1.2 KiB, a check or wake with one decision evaluation 1.9 KiB, and a failed switch-back wake (two evaluations and a probe) 2.8 KiB. Only a journal made of records at or under 2 KiB reaches 256; one made of failed switch-back wakes holds about 187, and a mix of the two lands in between. When the byte cap forces pruning while some tier is over its reservation, that tier is pruned as above. When no tier is over, the same order still applies and takes tiers below their reservations: routine is emptied first, then activity, then condition, and key last. So under sustained byte pressure the newest routine and activity history is what is given up to keep moves, holds and conditions; the newest record always survives. In time: a loop that wakes every ten minutes produces six activity records an hour, so the whole journal is at most about 40 hours of wakes, and about 13 hours once the other tiers hold their reservations. More than 64 moves, retargets, ownership changes and hold changes will prune the oldest of them once the journal is full. The tier and the collapse rule are derived from typed fields when a record is written or loaded, never from stored text, and nothing in the journal is read back by a decision.

**Upgrade.** Schema 1–5 journals load read-only and unchanged. The next append replays the retained legacy records through the same rules: runs of identical checks are collapsed, and since a legacy journal holds at most 256 records the replay itself prunes nothing. Sequence numbers and the legacy `dropped` count are preserved. From then on a full journal prunes one record per append from the lowest tier over its reservation, which for a legacy journal of checks that cannot collapse is the routine tier. Records an older build dropped have no tier or time. Older binaries refuse a schema-6 journal, as with earlier upgrades.

Offline fixtures cover the tier and repeatability of each record shape; a 720-check limit wait surviving 1,000 later checks; ten-day waits with a fallback failing scheduled probes at three intervals; 1,000 failed switch-back attempts not evicting a handoff; a stream of wakes not evicting borrowed key records; probe news (first result, first failure, changed class, recovery, and a recovery after its failure record was pruned) staying retained; filters by probe and by target matching a summary; a failed handoff attempt driven through the supervisor staying out of the surrounding wait; run boundaries; borrowed and reserved room; byte-pressure pruning; clock rollback; a pruned first record; legacy upgrades, including 256 checks that cannot collapse; refused inconsistent accounting; and caller-supplied summaries being ignored. No installed loop was upgraded.

### Combined incident acceptance

R2 acceptance is verified by `cmd/looptender/incident_journey_test.go` with offline fixtures. Each command invocation reloads config and persisted state through the CLI harness. Checks use an explicit fictional timestamp to avoid waiting through backoff; local headless subprocesses actually run, emit structured output and terminate. This is not a live provider walkthrough or a separate supervisor-process restart test.

| Fixture | Sequence verified from common history |
| --- | --- |
| BB stand-in CLI | Active network retry persists across checks; retry ends with a structured failure, one re-prompt exhausts the configured allowance, and the next check saves a hold. Provider recovery while held does not cause observation or clear the hold. Explicit resume permits a fresh observation of matching provider activity, clearing old error metadata. |
| Local process commands | Structured network error and exhausted retry allowance produce a hold. Changing the status fixture to active does not clear it; explicit resume exposes the healthy status. Unsupported retry intent and HTTP/event-time details remain unavailable. |
| Claude/Codex stand-in processes | Failed local turns emit network-error results/events and exit 1. Re-prompt exhaustion persists a hold. A repaired stand-in and increased configured allowance do not reopen it until resume. The resume of that hold starts a new error episode (v0.2.0; through v0.1.5 the spent retries stayed recorded); the next resumed process succeeds, exits 0 and is observed as idle before another ordinary wake. Session-resume arguments reach the stand-ins; this proves fixture behavior only. |

The reconstruction assertions copy **only `incidents.json`** into a fresh directory and read it with the typed loader. No BB logs/cursor, config, control file, runner stdout, session artifacts or transcripts are available to that reader. Assertions check actions, normalized source/error/retry evidence, decision thresholds, before/after controls, unobserved held checks, recovered observations, sequence/build/check metadata and secret-marker exclusion; reading leaves the copy unchanged. Existing tests separately cover bounded retention, schema migration, malformed storage and control/report behavior under journal failure.

An observation timestamp records when looptender sampled a source, not the source event's occurrence or freshness. No source-event timestamp is fabricated, and unsupported headless/process retry intent remains unavailable. Retention, concurrent appends, crashes and external edits retain the gaps documented above. These passing fixtures complete R2's common-evidence acceptance, not R3 delivery tracking, the R4 user-facing timeline, R5 live verification or the BB-pilot-readiness gate. The code is available in v0.1.3; fixture verification does not install it into an existing loop.


## Notification delivery evidence

In v0.1.3 or newer, `status`, `status --json`, and `doctor --offline --json` read private `deliveries.json`. Failed or unconfirmed notifications remain visible even when subsequent held checks succeed or an external scheduler labels them silent skips. Reading status/diagnostics never sends a report, changes a hold, repairs storage or replays a completion. This is delivery evidence, not a connectivity diagnosis, current endpoint-health check, or the combined incident timeline.

The version-1 file holds up to **64 deliveries / 128 KiB**, with monotonically allocated sequence numbers and a count of evicted records. Each retained delivery has a fixed event label, local start/update times, outcome, `receipt: unverified`, and at most two request-attempt records with start/finish times and available numeric HTTP status. Times come from the host clock, not the provider or receiver. Sequence order reflects recording at preparation, not response or control-save order. An ordinary attempt is one `client.Do` call and may include its existing redirects; per-redirect hops and wire-byte counts are unavailable.

| Outcome | Evidence |
| --- | --- |
| `prepared` | Reporting began; no request attempt has yet been recorded. A crash can leave this state. |
| `setup_failed`, `body_failed`, `sign_failed`, `request_failed` | Local preparation failed. Setup/body/sign failures have no request attempts; request construction can fail before a retry. |
| `attempt_started` | Intent was recorded immediately before calling the HTTP client. It does not prove bytes were sent. A live in-flight request, crash or failed final write can leave this state. |
| `transport_failed` | The client returned an error without a usable response; delivery may already have occurred. Raw errors and URLs are withheld. |
| `http_rejected` | The final response was outside 2xx. The numeric status is retained; downstream processing/receipt remains unknown. |
| `not_sent` | The check had no time left for this report, so no request was made (v0.2.0). A build older than this outcome treats a history containing it as unavailable. |
| `http_accepted` | The client observed 2xx. This proves HTTP acceptance only; destination application and human receipt remain unverified. |

Text status prints historical warnings, their times, request counts and final HTTP statuses. JSON `notifications` contains `state` (`not_recorded`, `recorded`, `unavailable`), `latest` (most recently started retained delivery), `warnings` and `dropped`. Every retained delivery without final HTTP acceptance appears in `warnings`. Later acceptance of another event does not erase an older failure; these warnings age out only with bounded retention. A retry that receives 2xx leaves earlier attempt evidence within that delivery, without a final-failure warning. Doctor adds the same typed summary and a `notifications` check; missing evidence is unavailable, never an all-clear. Reporting disabled/unsubscribed, no invocation, older builds, deletion and crash gaps can all produce no evidence. Do not infer receipt from an empty warning list.

Sessionpipe reporting (v0.3.0) adds optional `notifications.sessionpipeGate`:
`ready`, `pending`, `unauthorized`, or `unavailable`. It is read from a separate
private report gate, not inferred from historical HTTP failures. `status` and
`doctor` show a closed/unavailable gate even without delivery history. Inspect
credentials, then explicitly use `report resume` for a valid pause; this sends
nothing, does not replay or clear loop holds, and refuses corrupt gate evidence.
Older builds ignore the gate and cannot preserve the authentication pause. See
[Sessionpipe authentication resume](sessionpipe.md#authentication-pause-and-explicit-resume).

Records exclude endpoint URLs, secrets, signing IDs, headers, event text/data, notes, account/thread/loop identities and raw errors. Unknown event names become `unknown`; readers reject unknown fields, unsupported schemas, invalid enum values, oversized/non-regular files and symlinks. Status itself still contains its existing private fields such as control notes; only the new delivery metadata is redacted. Store the state directory outside repositories.

Writes use a separate nonblocking `delivery.lock`, a synced owner-private temporary file and atomic replacement. No delivery lock is held during HTTP; a stop/pause can still update control while a report is in flight. A write failure warns through the existing report-error path after the original send policy runs. It does not roll back a hold, suppress a send, add retries, or refund completion deduplication. Missing/corrupt history is never silently repaired by the reader; failed writes can leave missing or stale evidence. Lock contention, process crashes, power loss, external writers and retention prevent this from being a complete audit. There is no automatic resend or failure-acknowledgement command.

Completion still submits once without redirects on its persisted false-to-true declaration; repeated commands, restarts and held ticks do not replay. Ordinary reports still retry once for transport errors/5xx. `report test` also records evidence and says HTTP accepted rather than delivered; its dry run records nothing. A crash or control-log failure before reporting begins leaves no delivery record. Diagnostic history is never a send authorization ledger. Inspect setup and the receiver before any manual resend; do not resume a completed loop merely to retry an alert.

Offline acceptance uses local HTTP 2xx/4xx/5xx/redirect fixtures, transport failures, fresh CLI harness invocations and isolated ledger readers. It verifies automatic lane escalation and explicit await-user/completion holds, warnings across later held checks, no provider work or report replay while held, setup failure, retention, privacy, corrupted/contended storage, and unconfirmed intent after a lost final write. Existing completion concurrency/deduplication tests remain in force. These are local fixtures, not an installed-loop restart, live webhook receipt, real outage or migration-readiness certification.


## Offline incident timeline

Available in v0.1.3 or newer; **offline fixtures only**:

```sh
keepgoing timeline -c keepgoing.yaml
keepgoing timeline -c keepgoing.yaml --json --limit 100 --stale-after 1h
# v0.2.0: who had the loop, and when it changed hands.
keepgoing timeline -c keepgoing.yaml --kind moves --since 168h
keepgoing timeline -c keepgoing.yaml --kind limit_wait,probe --target primary --json
# Inspect copied/private records even when configuration cannot be loaded:
keepgoing timeline --state-dir /private/example-loop --json
```

`timeline` is always offline. It reads only `incidents.json`, `deliveries.json`, a bounded projection of `control.json` and, to mark wakes that carried the [no-lanes-running line](operations.md#no-lanes-running), the newest 2 MiB of `runs.jsonl` from the selected directory. With `-c` (default `looptender.yaml`, or `keepgoing.yaml` when only that is in the working directory), normal config loading locates `state_dir`; `--state-dir` skips config/task/fallback loading entirely. Do not supply both. It never queries providers, scheduler APIs, daemon endpoints, CI, subprocesses or Git, acquires writer locks, creates state directories, or changes controls/history. There is no `--now`, resend or repair mode.

The text view first shows current saved flags, then retained evidence summaries and chronological events. It answers what was last **recorded**: a check, an active observation (which may include retries), a send-related action, a transition into a hold, held checks, and failed/unconfirmed notifications. An action/outcome is not proof that a message was sent or work succeeded. A last historical hold is deliberately not attributed as the cause of current flags: intervening changes, missing records, retargeting or reused directories can break that link. The hold event includes recorded cause and decision inputs where available, such as spent re-prompts and configured thresholds. It does not rerun the decision engine or invent missing reasons.

With `-c`, the text names the [device](glossary.md#naming-the-device) under its heading and JSON has an optional `device`. With `--state-dir` neither does, because the records may be a copy from another machine.

JSON schema 11 (v0.2.0 prints schema 6; schema 7 added the route-list kinds, schema 9 the `return` kind, schema 10 daemon lifecycle/refused-check kinds and schema 11 `checkLines`, printed only with [`--checks`](#one-line-per-check); v0.1.3–v0.1.5 print schema 1 without `filter`, `retention`, event `kinds`, the `target_moves` layer or the target-move and limit-wait summaries) includes:

- `control`: current flag availability/state, flags and available save timestamp, excluding notes and ownership identities. Missing control is explicitly `not_recorded`, with the supervisor's disabled default. Unreadable, non-regular, symlinked, oversized (over 64 KiB) or invalid control is `unavailable`.
- `retention`: for `incidents.json`, the total record and byte bounds, each tier's reservation, retained count (which can exceed the reservation while the journal has spare room), pruned count and `prunedThrough` time, `collapsedChecks` (folded into retained records), `collapsedPruned` (folded into records since pruned) and `untieredPruned` (dropped by an older build). See [what the view shows about missing history](#collapsed-and-pruned-history).
- `sources`: per-file availability, loaded schema version, retained and dropped counts. Empty/missing journals are `not_recorded`; a schema version on an empty source is the loader's default, not proof that the file existed. Invalid or unsupported history is `unavailable` and is not repaired.
- `summary`: source/sequence references for latest check, last non-dry-run active observation, last non-dry-run send-related action and last retained hold entry, plus counts of retained checks, non-dry-run checks with pre-existing holds, and notification warnings. These summaries use all retained evidence, even if the display limit hides their referenced rows. They use source sequence order, which can differ from clock order.
- `events`: normalized typed incident/delivery snapshots, descriptions, source/sequence, timestamp basis and freshness. Incident fields retain available adapter/build/target-key/source evidence and ordered decision inputs. Delivery fields retain per-attempt observations and explicitly unverified receipt. Unknown incident strings remain normalized/unavailable; arbitrary payloads and raw errors are never echoed.
- `events[].lanesLine`: true on a wake that carried the [no-lanes-running line](operations.md#no-lanes-running), and absent otherwise. It comes from `runs.jsonl`, so the incident and timeline schemas are unchanged; a wake older than the part read, or an unreadable file, leaves it absent.
- `events[].kinds`: fixed labels derived from the typed record, listed under [navigating events](#navigating-events).
- `filter`: the applied kinds, target key and time bounds, with `matched` and `excluded` event counts.
- `layers`, `limitations`, `nextSteps`: distinguish historical supervisor checks, provider connectivity and notification evidence from unavailable scheduler/liveness/CI/progress evidence, with actions for inspecting incomplete storage, stale checks or alerts. Suggestions never authorize resuming or sending anything.

The display includes the newest 40 events by local timestamp by default; `--limit` accepts 1–320, the combined retention cap. Rows are presented oldest first, ties ordered by source then sequence. `omitted` counts rows hidden by the display limit, separately from records dropped by storage retention. Tick rows use check-start time, control rows use post-save observation time, and delivery rows use their latest recorded update. A delivery is one snapshot with its attempt list, not a separate row for each attempt. Source sequences remain available to reconstruct each file's ordering. Local clocks, explicit test tick timestamps, late webhook results and concurrent file reads prevent cross-source ordering from establishing causality.

### One line per check

After v0.6.0, not in a release yet; **offline fixtures only**. `--checks` prints the same events as one line each, for "what did this loop do, and why" over a time range:

```sh
looptender timeline -c looptender.yaml --checks --since 2030-01-02T09:00:00Z --until 2030-01-02T10:10:00Z
looptender timeline -c looptender.yaml --checks --inputs --since 2h
looptender timeline --state-dir /private/example-loop --checks --json
```

```text
release-prep on laptop
checks 2030-01-02T09:00:00Z to 2030-01-02T10:10:00Z; 6 lines, 1 folded check; history complete for this range

time                  saw                      did       sent                                  rule
2030-01-02T09:00:04Z  active                   none      nothing                               normal / active
2030-01-02T09:10:04Z  error network, no retry  none      nothing                               network_down / network_down
2030-01-02T09:30:04Z  error network, no retry  none      nothing                               network_down / network_down
                      + 1 identical check at 09:20:04Z, folded in the record
2030-01-02T09:40:04Z  error network, no retry  reprompt  turn retry: retried; 2 lanes retried  normal / other
2030-01-02T09:50:04Z  active                   none      nothing                               normal / active
2030-01-02T10:00:04Z  idle                     wake      wake, 412 bytes of context            normal / idle

not shown: what the connectivity check found, how many messages each check sent, replies delivered (not in this record)
```

It reads the same three files in the same way: offline, without a lock, and writing nothing. It opens no `runs.jsonl`, session file or transcript.

| Column | What it holds |
| --- | --- |
| `time` | When the check started, by the device's clock. A control save or a notification has its own recorded time. |
| `saw` | The recorded observation: state, error class, retry intent, and queued messages and lanes when there are any. `not observed (paused)` is a held check, `unavailable` a failed read. On a control save it is the controls before and after. |
| `did` | The final action, with `(failed)` or `(dry run)` when it did not simply succeed, and both routes when the loop moved. On other lines it is the event: `pause, by terminal`, `retarget primary -> fallback 1a2b3c4d`, `daemon_stop: signal SIGTERM`. |
| `sent` | What the check asked for: a wake, nudge, re-prompt or move, a turn retry and its answer, lane-recovery counts, bytes of context, a long limit wait's report. Not proof that a message arrived. A notification has its own line with its delivery outcome. |
| `rule` | Stage and cause of the last evaluation. After a failed handoff or switch-back, the evaluation before the failure comes first, then the last one. `held before the engine`, `engine not called` and `not recorded` say why there is none. |

- `-` means the column does not apply to that line.
- `--inputs` adds, under each line, the record's sequence number, build, adapter, cause and error evidence, the controls, route, counters and probes, and every evaluation with its recorded inputs, for example `reprompts 1/3, backoff 5m, since last 12m`. An input that is zero, false or was not set is left out. It needs `--checks`.
- A cause of `other` means the record has no fixed word for the engine's reason. The action and the observation still say what happened.
- The line under the heading says whether the range reaches history that was not kept. `--limit` still defaults to the newest 40 events, and the view says how many it hides.
- `--kind`, `--target`, `--since`, `--until`, `--limit` and `--state-dir` work as they do without `--checks`, and so do the exit codes.
- The loop's name and the device are printed only in the terminal view with `-c`. The name comes from the configuration, not from the record. `checkLines` holds neither; the report's own `device` field is unchanged.
- With `--json` the report gains `checkLines`: one object per line with `at`, `source`, `sequence`, `build`, `saw`, `did`, `sent`, `rule`, `controls`, `route`, `counters` and `folded`, leaving out those that do not apply. `did.kind` names the kind of record. Every string is a time, a build label, a route label (`primary` or `fallback` and eight characters of the hashed alias) or a word from a fixed list. `rule.evaluations[].input` is there only with `--inputs`. `events` and the rest of the report are unchanged.

Later stages are in the [design](design/check-lines.md#staged-plan).

### Navigating events

Released in v0.2.0; **offline fixtures only**. Every event carries one or more kinds, and four flags narrow the displayed events. Filters apply before `--limit`. Summaries, sources and layers always describe all retained evidence, filtered or not.

| Kind | Event |
| --- | --- |
| `check` | Any recorded check. `dry_run` marks one that executed no action; a dry run is never labelled as a send, and as a move only for a `return` it saved. |
| `wake`, `nudge`, `reprompt`, `stop` | The check's final recorded action. An action is not proof that a message was delivered. |
| `handoff`, `switch_back` | A check that moved the loop to a fallback or back to the primary. From schema 5 the row shows both targets, and the kind requires them to differ: a handoff or switch-back that failed without changing the target is only a `check`. Older records lack the second target, so the kind requires a succeeded outcome. |
| `timing_move` | A check in which [usage-aware timing](configuration.md#timing) moved the loop: its cause is `timing_step_up`, `timing_step_down` or `timing_return`, and a timing evaluation among the record's decisions carries the decision's rule (stage `timing_<rule>`) and reason code (cause), beside the engine's own evaluation. It counts as the last move. |
| `timing_repair` | A check that set the thread to the route on record (cause `timing_repair`, reason `unsettled_step` or `route_left_configuration`). Kept in the condition tier and never folded into a run of routine checks. |
| `return` | A check that began on a fallback the loop could no longer use (removed from the configuration, disabled, or a new-thread fallback with no created thread on record) and returned it to the primary before anything else. The check itself ran on the primary. A return is recorded only once the check has saved it, so it counts whatever the check's outcome, a failed check or a dry run included. Incident schema 13. |
| `retarget` | A saved manual retarget. |
| `ownership` | A control save that changed the loop owner, a daemon takeover, or a transfer step. Owner identities are withheld. |
| `probe` | A check that ran at least one scheduled or exact probe, a check that summarizes folded checks which did, or a manual `fallbacks check` (incident schema 13). |
| `limit_wait` | A check that sent nothing because a provider limit has a known reset. |
| `limit_wait_report` | The check that detected a long limit wait with no handoff possible and requested its one report (or recorded that none was sent). |
| `turn_retry` | A re-prompt that asked the provider to re-run the failed turn by reference. The row says what the provider answered and whether a prompt was sent instead. |
| `child_retry` | A check that did [lane recovery](operations.md#lane-recovery) work: lanes whose failed turn BB was asked to retry, lanes given up, lanes put off for lack of time. Counts only. |
| `route_list` | A check of a loop that follows the [standard route list](routes.md) that read it changed since the loop's previous check. Recorded once per change. |
| `route_change` | A saved change to the loop's routes: `routes --loop`, `fallbacks add`, `move`, `remove` or `handoff`, `routes follow-standard` or `own`. It records the operation, the route's hashed key when it names one, and who made it as a role (`owner_thread` or `terminal`). |
| `hold` | A check or control save that entered a stop, pause, disable, awaiting-user or completed state. |
| `control` | Any saved control command. |
| `collapsed` | A check that also summarizes identical earlier checks. |
| `notification` | A delivery record. |

- `--kind` takes a comma-separated list; an event matches when it has any listed kind. `moves` is shorthand for `handoff,switch_back,return,timing_move,retarget,ownership`: every recorded change of who has the loop.
- `--target` takes `primary`, a fallback id, or a 64-character target key copied from JSON. An alias is hashed locally and never echoed; the report shows only the key. It matches a record's target before or after the check, the fallback a check returned from, any candidate it probed, and any candidate whose probes were folded into its summary. Control saves and deliveries record no target, so a target filter hides them, including `hold`, `control` and `ownership` events that came from a control command; combine `--target` with check-based kinds. Text rows name `primary` and shorten any other key to `fallback <first 8 characters>`; a hash cannot be turned back into a fallback id.
- `--since` and `--until` take an RFC 3339 time or a positive duration meaning that long before the read time (`--since 72h`). Bounds are inclusive and compare the local timestamps used for ordering. A record that summarizes collapsed checks matches when any part of its span falls in the range: from the earliest of its folded checks and its own time to the latest of them.

Invalid filters exit 2 with a fixed message that does not repeat the rejected value. A filter that matches nothing is a successful, empty view, not evidence that nothing happened.

When the latest retained check is a limit wait, `nextSteps` says so. looptender sends no prompt during that wait. The check that first finds the reset further away than `errors.report_wait_after`, with no handoff possible, is marked `limit_wait_report` and says whether its one report was requested, failed or not subscribed; `summary.lastLimitWaitReport` references it. See [a long limit wait](operations.md#a-long-limit-wait-with-no-way-out). The marker is incident schema 7 (`limitWaitReport` on tick records: `none`, `requested`, `delivery_failed` or `not_subscribed`); a marked check is never collapsed and is kept in the `condition` tier. Timeline JSON is schema 4 with this addition.

Incident schema 8 adds `turnRetry` on tick records: `none`, `retried`, `queued`, `nothing_to_retry`, `not_in_error`, `already_queued`, `queue_unconfirmed`, `refused` or `unsupported`. The observation's `retry` value gains `declined` beside `expired`, for a notice dropped because BB's retry plugin had declined the failure; no schema change is needed, and an older build reads it as `unavailable`. The same holds for the error classes `restricted` and `refused`, which are new values of an existing field. `summary.lastTurnRetry` references the newest marked check, and timeline JSON is schema 5 with it. Older binaries refuse a schema-8 journal, as with earlier upgrades.

Incident schema 9 adds two fields to a control record's `controlChange`: `caller`, the role that saved the control (`owner_thread`, `other_thread`, `terminal`, `client`, or `unavailable` where it is not recorded; never an identity), and `newEpisode`, true when a `resume` cleared a hold looptender had raised for a spent per-episode allowance and so [started a new error episode](operations.md#what-resume-starts-over). `timeline` prints both. Older binaries do not read a schema 9 journal.

Incident schema 10 adds `lanes` on tick records: the counts `retried`, `givenUp` and `deferred` of that check's [lane recovery](operations.md#lane-recovery) work, all zero for a loop without `bb.children.retry_errored` and for records loaded from an older journal. A check that did lane work is never folded into its neighbours and is kept in the `condition` tier. The timeline JSON is schema 6: it adds the `child_retry` kind and `summary.lastChildRetry`. A build older than this change refuses a schema 10 journal.

Incident schema 11 (route-list notes) adds `routeListChanged` on tick records, set when a loop that follows the standard route list read it changed since its previous check; such a check is never folded into its neighbours. It adds `route_change` records, kept in the `key` tier, with `routeChange`: `operation` (`move`, `remove`, `off`, `on` or `add`, with the route's key, or `handoff_on`, `handoff_off`, `follow_standard` or `own`, with `targetKey: "unavailable"`), `targetKey` (the route's hashed key) and `caller` (`owner_thread` or `terminal`). The timeline JSON is schema 7 (route-list notes): it adds the `route_list` and `route_change` kinds. A build older than this change refuses a schema 11 journal; move `incidents.json` aside to run one.

Incident schema 12 records [refused and restricted turns](operations.md#a-refused-or-restricted-turn). Tick records gain `refusal`: `refused` when the check counted a newly refused turn, `recovered` when it saw a turn end without a refusal after a continue, and absent otherwise; and `modelFallback`, true when the check saw a new record that the provider answered with another model after a refusal (BB only; a note, looptender takes no action). A check with either is never folded into its neighbours. The causes `restricted`, `refused_continue`, `refused_wait`, `refusal_ask` and `decline_acknowledged` are new. Control records gain the operations `question_raised`, `question_answered` (kept for the answer commands, not written yet) and `question_withdrawn`, with `controlChange.questionId`, the [question's](operations.md#the-question) ID and nothing else. The timeline JSON is schema 8: `--kind refusal` shows each refusal, each recovery and each model fallback. A build older than this change refuses a schema 12 journal.

The cause `idle_unchanged` (v0.3.0) is for a check that spaced an idle wake under [`progress.idle_spacing`](configuration.md#spacing-idle-wakes-that-changed-nothing). The schema is unchanged; a build that does not know the cause reads it as `unavailable`. The cause `idle_unchanged_hold` (v0.4.0) is for the check that holds a loop under `idle_spacing.hold_after`; the same applies.

In v0.4.0, every loop keeps `wake-cache.json` in its state directory, the per-day counts behind the `idle wakes and the prompt cache:` line of `status` and `wakeCache` in `status --json` ([idle wakes and the prompt cache](configuration.md#idle-wakes-and-the-prompt-cache)). It holds a lifetime, the latest idle wake's time and label, and counts; no identifier and no text. The BB log summary (`bb-cursor.json`) gains `turnEndedAt`, the time BB gave the latest `turn/completed` event, absent when it gave none that is usable; an earlier build ignores the field and drops it when it saves the summary. From v0.6.0, `TurnEndReader` extends `wakeCache` turn-end timing coverage beyond `bb` to `runner.Headless` (Claude Code, Codex, and custom headless), `runner.Cursor` (Grok Build), and `runner.Antigravity`, reading only the private turn-completion timestamp and never transcript or prompt text. None of these is read by a decision.

Unreleased: the BB log summary (`bb-cursor.json`) keeps `unfamiliar`, a yes or no for whether the last error carried a code Looptender does not know. The code itself is not kept there: a later check reads that one event again. Only the open [question](operations.md#an-error-looptender-does-not-know) in `control.json` holds it, on this device, until the question ends; reports, webhooks and the cloud snapshot do not carry it, and the Studio API sends it only with identifiers. `usage-after-error.json` holds one usage reading (route, time, window, percent, reset or why it was not read), and `limit-answer.json` a person's one-time answer (question, route, model, short hashes of the account and the turn, the error's category, code, HTTP status and exit code, the window, times). `unfamiliar-try.json` holds which unfamiliar errors had their re-prompt in this episode, as short hashes, with a time and a count.

Since v0.5.0: the BB log summary also keeps `outputTurnSeq`, the log sequence of the latest turn in which agent output was seen; only event types, item IDs (not kept) and the provider thread are read, never message text. The loop's state directory gains `turn-episode.json` (version 1): a short hash of the turn the latest errored check saw fail, the target that check observed, whether the current episode was already started over once, and the count and time of those restarts, for the [error episode that a worked turn starts](operations.md#bounds-on-repeated-work). It is its own record, not part of `state.json`, so no build-adoption state format changes: an earlier build neither reads nor rewrites it and never starts such an episode. A record that cannot be read, or has another version, gives no earlier turn to compare with, which keeps the current episode, and is replaced by one that counts that episode as already started over, so it cannot allow a second restart; the next recovery clears it, and its count of restarts is lost. A restart whose record cannot be saved is not made.

In v0.4.0, a loop with `progress.idle_spacing` off keeps `idle-repeat.json` in its state directory, the per-day counts behind the `idle spacing: off; ...` line of `status` and `idleSpacing.whileOff` in `status --json` ([before turning it on](configuration.md#spacing-idle-wakes-that-changed-nothing)). It is not part of the incident journal or of `state.json`, holds a version, a digest and counts only (no identifier and no text), and is read by no decision. A record this build cannot read or validate is shown as unavailable and left alone.

From v0.7.0, every loop keeps `early-checks.json` in its state directory: a version, a digest, the time of the latest idle wake and how many short turns in a row changed nothing. The daemon reads it only to decide whether a turn's end may bring the next check forward ([when early checks stop](operations.md#when-early-checks-stop)). It holds no identifier and no text. An earlier build neither reads nor rewrites it.

In v0.4.0, a BB loop that sets `bb.children.record_models` keeps `lane-models.json` in its state directory, the record behind the `lanes by model:` line of `status` and `laneModels` in `status --json` ([what lanes were started with](operations.md#what-lanes-were-started-with)). It holds hashed lane keys, plain provider, model and effort names and read times, never a thread ID, a title or message text, and is read by no decision.

Replacement adds the operation `panel_replace_build` without a path or build label. Undo restores only the binary and adds no history or control record. Earlier development builds could write `panel_undo_replace_build`; that operation remains readable for compatibility. These operation names need no schema bump: an older build reads an unknown operation as "unavailable". See [build replacement](dock.md#changes-from-the-page-keepgoing-panel).

Incident schema 13 (returns and manual probes) records two events that left no trace before:

- `returned` on tick records: set on a check that began on a fallback it could no longer use and returned the loop to the primary, with `fromKey`, the hashed alias of that fallback, and `reason`: `removed` (no longer in the configuration), `disabled`, or `no_created_thread` (a new-thread fallback with no created thread on record). `targetKey` is the primary's, as the check ran there. It is set only once `state.json` holding the return is saved, so a check that failed afterwards still records it, and a check whose save failed (which moved nothing) does not. Such a check is kept in the `key` tier and never folded, has the `return` kind whatever its outcome, and is its own line on the panel. The field is absent on other records.
- `kind: probe`: one record for each manual `fallbacks check` that ran probes, after their results are saved, with up to eight results of tier `manual` (or `exact` with `--exact`) and `outcome: probes_saved`. It observes no session, decides nothing and sends nothing, and the record claims none of that. A failed probe puts it in the `condition` tier, otherwise `activity`. A dry run probes nothing and records nothing. If the history write fails, the results stay saved, the command prints a fixed warning and exits 1. At most 16 manual probe records are kept, oldest out first and counted as pruned in their tier, so a schedule of manual checks cannot fill the `condition` or `activity` tier.

The timeline JSON is schema 9, with the `return` kind; a return is also `summary.lastTargetMove`. v0.2.0 and older refuse a schema 13 journal, as with earlier upgrades. If it is left in place, v0.2.0 still makes and acts on each check's decision, but cannot record it: `tick` exits 1 with `incident history unavailable; check private state storage` on every check, so a scheduler that counts failures may stop calling it, and `timeline` exits 1 with the source unavailable. `status` works, and the journal is left as it was. So move `incidents.json` aside before running v0.2.0; v0.2.0 then starts a new journal. After upgrading again, the moved file can be put back (this build reads it, and v0.2.0's own journal can be discarded or kept aside). v0.2.0's scenario `TestScenarioFilesFromANewerBuild` covers that behaviour.

Incident schema 14 (supervision context in sends, v0.3.0) adds `contextBytes` on tick records: the length in bytes of the [supervision context](operations.md#supervision-context-in-sends) the check's sends carried, counting only sends the adapter did not refuse to start, and absent when there was none. A schema 13 journal has none, so a length in one is dropped on load. As with schema 13, an older build refuses a schema 14 journal: it still decides each check but cannot record it, so `tick` exits 1 with `incident history unavailable; check private state storage` until `incidents.json` is moved aside.

**A provider command ended by a Unix signal.** A `bb` command that terminates by a Unix signal outside the adapter timeout/cancellation is counted during the observation: `N provider command(s) during this observation terminated by a Unix signal outside the adapter timeout/cancellation; signal source and cause are unknown; affected reads remain unverified`. Self-signals and crashes also qualify: the exit status identifies neither who sent the signal nor why, and does not establish a host, memory, load or provider cause. This diagnostic changes no error classification, hold, retry or route decision; an unverified read remains unverified. Only the counter difference across that observation is reported, even when an adapter is reused. Windows exits are not counted this way, so Windows gives no such warning.

Offline fixtures cover each kind, combined filters, relative and absolute bounds, alias hashing, filter-independent summaries, limit ordering, refused arguments, legacy records without target evidence, dry runs and unchanged runtime files. They use fictional journals; no live handoff, switch-back or limit was observed for this change.

### Collapsed and pruned history

Released in v0.2.0; **offline fixtures only**. The view never leaves a gap unexplained:

- A record that summarizes a run says so in its description (`COLLAPSED: 298 identical earlier checks from … to … are summarized here`, with counts of folded passing and failed probe results) and carries `incident.collapsed`. `summary.heldChecks` and `summary.limitWaitChecks` count folded checks too; `summary.retainedChecks` counts records, and the text view prints the folded total beside it.
- The `retention` line shows, per tier, how many records are retained, its reservation, how many were pruned and through what time, plus the collapsed totals.
- `filter.reachesPrunedHistory` is true, and the text view prints a `NOTE`, when the selected range extends to or before a time through which some tier was pruned, or when an older build dropped records without recording when. With no `--since`, any pruning sets it. It concerns the time range only: it is set even when the kinds you selected were not the ones pruned, so read the per-tier line for which history is incomplete.

An empty result is therefore one of three things: nothing recorded in a fully retained range, checks folded into a summary outside the selected kinds, or pruned history. The view distinguishes the third; it cannot recover it.

Freshness is `recent`, `stale` (older than the positive `--stale-after`, default 30 minutes) or `future` (timestamp after the view's read time). It describes the local record's recency, not provider-event freshness or current liveness. Current control flags remain authoritative for the view even if their save timestamp is old. Source event times, internet root cause, installed/running build identity, useful task progress and delivery receipt are unavailable. Build labels describe recorded commands only; target keys correlate aliases, not verified session identity. Use `status` for a separate current daemon check, or `doctor` for setup and explicitly selected scheduler diagnostics.

Exit 0 means the view was produced, including historical failures, holds or missing evidence; it is not a health certification. A corrupt/unreadable source yields a partial report from other sources and exit 1. Invalid arguments or config selection yield exit 2 with redacted errors; `--state-dir` remains available when config is broken. Do not discard records or clear holds to obtain exit 0.

Acceptance tests run the command on the existing BB/process/Claude/Codex fixture journeys, including isolated journal copies with no config or adapter logs. A combined local process/HTTP fixture verifies failure, bounded re-prompt, persistent hold, rejected escalation, continued held checks and explicit recovery. It checks the text/JSON explanation and unchanged runtime files/provider/report activity. Additional fixtures cover control precedence, dry runs, privacy, missing/corrupt/oversized/legacy evidence, partial source failures, retention, display limiting and clock reorderings. This is not a live outage, installed-loop restart or migration-readiness certification; R5 remains pending.

### Configuration file unavailable in a running daemon

v0.3.0+ adds optional `configUnavailableSince` to the authenticated live daemon snapshot and the status/doctor daemon object. It dates when that daemon first recorded an unavailable configuration source; a successful source-verified reload clears it. This is separate from historical checks and from the generic overdue rule. The panel uses the existing `unreadable` need with `sinceEvidence: daemon_reported`, including when the registered configuration binding cannot load; it does not infer a current target or enable controls from that response. No incident or timeline format changes. See [configuration recovery and at-most-once reporting limits](operations.md#when-the-configuration-file-is-unavailable).

## Local Telegram setup

Opt in with `looptender doctor --telegram --offline -c example.yaml`. `--telegram-dir /private/example/telegram` selects the same private pairing directory as `telegram status --dir`; without it, the user state directory is used. `--telegram-dir` requires `--telegram`. This local check also runs when the selected loop configuration is unavailable; ordinary configuration diagnostics still determine the command exit status.

The `telegram.pairing` check distinguishes absent, locally valid and unreadable/invalid saved pairing. `telegram.token_file` checks only that a regular saved token file exists, is owned by this user and has no group or other permission bits (an error if it is not), and holds something with a bot token's form (an error if it cannot be read or does not). It does not show the token or ask Telegram whether it is valid. `telegram.notices` appears when Telegram refused the token or the paired chat at the last sends (an error), or could not be reached (a warning), from the [local record](telegram.md#when-notices-cannot-be-sent) of the HTTP status and Bot API code. Without `--telegram`, `doctor` adds the same `telegram.notices` check whenever notices cannot be sent, including when the saved pairing or token cannot be used. A separate `telegram.token_env` warning appears when the token variable is set; its value is never shown. `telegram.delivery` remains unavailable because no network request takes place. Pairing identities, paths and raw parser errors are withheld. No directory, token, pairing, hold or loop is changed. Local evidence does not establish remote authorization or successful alert receipt.


### Daemon lifecycle and refused checks

Schema 15 (v0.4.0) adds `daemon_start`, `daemon_stop` and `check_refused`
records. `runtime.reason` is a fixed local reason code; `runtime.signal` retains
only a known shutdown signal or `unavailable`. Timeline exposes those same
three filter kinds, with `dry_run` additionally labelling dry-run entries. Their
`timeBasis` is `runtime_observed_at`, using the local `checkStartedAt` timestamp
as the operation observation time rather than asserting a completed check.
They have no session observation, decision inputs or send/counter evidence.
They use the activity retention tier and do not collapse. Loading older journals
remains read-only; the next append upgrades them, and older binaries refuse the
new schema. See [operational limits and rollback](operations.md#daemon-lifecycle-and-refused-check-history)
for missing-stop cases, refused startup/config-load limits and write failures.

One decision cause is new without a schema change: `limit_reset_unknown`, a [limit with no reset time](operations.md#a-limit-with-no-reset-time) held for a person after its one re-prompt. A build from before it reads it as `unavailable`.

Another is new in the same way: `limit_reset_wake`, the [one wake after a usage limit](sessionpipe.md#one-wake-after-a-limit-resets) of a session observed through Sessionpipe. A build from before it reads it as `unavailable`.

### Structured error evidence in `error-evidence.json`, `runs.jsonl` and `status`

When a check observes a target in `error`, the supervisor writes the sanitized `evidence.Detail` (`source`, `category`, `code`, `httpStatus`, `exitCode`) into a private `error-evidence.json` sidecar in the loop's state directory (`<loop state dir>/error-evidence.json`, written atomically at mode `0600`, bound to that check's `checkAt` timestamp, 4096-byte read cap) and records `errorEvidence` on the `tick` event in `runs.jsonl` and `tick --json`. Non-error checks remove `error-evidence.json` and omit `errorEvidence` from `runs.jsonl`. The sidecar does not change `state.json` or the build-adoption state format, and earlier builds ignore it. `looptender status` prints an `error evidence:` line and exposes `errorEvidence` in `--json` only when `lastCheck` observed `error` and the sidecar's `checkAt` matches `lastCheck.at`; stale or mismatched sidecars are ignored, and loaded records are re-sanitized through `evidence.Clean`. Only strictly allowlisted structured tokens (such as `model_not_found`, `unsupported_model`, `invalid_request_error`, and, from v0.6.0, `error_max_budget_usd` and `budget_exhausted` for [a turn stopped by its spending cap](operations.md#a-turn-stopped-by-its-spending-cap)) and numeric HTTP (`100`–`599`) or non-negative exit codes are kept; unrecognized or secret values normalize to `unavailable`. An older build reads a token it does not know the same way, and writes `unavailable` when it next saves the incident journal. Non-failover provider error codes remain `unknown` in the decision engine and never trigger failover by themselves.

### Private diagnostic sidecars and privacy bounds

The nine private sidecars added alongside `state.json` and the accounts directory are private records written atomically at mode `0600` (with symlink rejection on load). None of them persists transcript text, prompt text, filesystem paths, or secrets, and none is part of an online Studio push. Figures from two of them leave the file:

- **`activity-rollup.json`.** In local Studio sessions, [Device activity](studio-api.md#device-activity) reads its counts while Overview is open, and [Loop diagnostics](studio-api.md#loop-diagnostics) when a person asks. Remote Studio, snapshots and cloud reports omit both.
- **`usage-ledger.json`.** A `complete` report adds its token totals and runner-reported cost for the `standard`, `text` and `telegram` formats, so they reach that webhook or Telegram ([completion reports](operations.md#per-loop-usage-ledger)). Other formats leave them out.


| Sidecar | Path & mode | Retention & cleanup | Stored fields |
| --- | --- | --- | --- |
| `error-evidence.json` | `<loop state dir>/error-evidence.json` (`0600`, atomic) | Removed on every non-error check; ignored by `status` unless `checkAt` matches `lastCheck.at`; 4096-byte read cap; re-sanitized through `evidence.Clean` on load | `checkAt` (UTC) and allowlist-cleaned `detail` (`source`, `category`, `code`, `httpStatus` `100`–`599`, non-negative `exitCode`) |
| `activity-rollup.json` | `<loop state dir>/activity-rollup.json` (`0600`, atomic) | Rolling 31 UTC days, oldest days dropped first with `since` advanced; 256 KiB cap; dry runs omitted | `version`, `since`, `lastAt`, and per-UTC-day fixed-key counts (`sends`, `withheldWakes`, `checksSentNothing`, `contextBlocks`, `contextBytes`) |
| `codex-turn-usage.json` | `<target runner dir>/codex-turn-usage.json` (`0600`, atomic) | Single overwritten watermark per runner directory; resets on a new `session_id`; seeds baseline on upgrade without emitting prior cumulative totals | `version`, `sessionId`, `lastTurnId` (run-record digest), `lastRaw`/`lastDelta` integer token counts (`0`–`10,000,000,000`), `hasDelta`, `pendingSessionId`, `pendingTurnKey` |
| `provider-restrictions.json` | `<accounts dir>/provider-restrictions.json` (`0600`, atomic under `provider-restrictions.lock`) | Device-wide map keyed by canonical provider name (`MaxEntries` cap, 64 KiB cap); kept until cleared from a terminal with `looptender accounts clear-restriction --provider <provider>`; dry runs never write it; unreadable file fails closed and holds checks | `schemaVersion`, `restrictions` map of canonical `provider`, `recordedAt` (UTC), optional bounded `loop` label (max 120 printable chars), and optional allowlist-cleaned `evidence` (`source`, `category`, `code`, `httpStatus`, `exitCode`) |
| `account-holds.json` (from v0.7.0) | `<accounts dir>/account-holds.json` (`0600`, atomic under `provider-restrictions.lock`) | Device-wide, 64 KiB cap, `MaxEntries` cap; `restrictedAccounts` entries go when a person clears or narrows the restriction they belong to, `holds` entries with `looptender accounts clear-hold --account <id>`; dry runs never write it; unreadable file fails closed and holds checks; earlier releases ignore it | `schemaVersion`; `restrictedAccounts`: per canonical provider, the refused `account` (catalog ID), `recordedAt` (UTC) and optional `several`, true when another route was refused too; `holds`: per account ID, `account`, `provider`, `recordedAt` (UTC), optional bounded `loop`, `setBy` (`signal` or `person`) and optional allowlist-cleaned `evidence` |
| `hold-notices.json` (from v0.7.0) | `<accounts dir>/hold-notices.json` (`0600`, atomic under `hold-notices.lock`) | At most 256 notices, 64 KiB cap; notices about holds that no longer stand are dropped at the next write; dry runs never write it; a missing or unreadable file means every loop reports for itself; earlier releases ignore it | `schemaVersion`; `notices`: `hold` and `channel` (SHA-256 digests), `sentAt` (UTC), `expected` (registration IDs of loops that have not held yet; honoured for an hour after `sentAt`), `told` (registration IDs of loops that reported or were covered) |
| `restriction-recorded.json` (from v0.7.0) | `<loop state dir>/restriction-recorded.json` (`0600`, atomic) | One record, overwritten when a new refused turn is recorded; removed when a check reads the route in any state other than a restriction or `unknown`; dry runs never change it; a missing or unreadable file means the turn is recorded again | `version`, `target` (route name), optional hashed `turn`, `at` (UTC) |
| `usage-ledger.json` | `<loop state dir>/usage-ledger.json` (`0600`, atomic) | Cumulative `totals` since `since` plus rolling 31 UTC days (oldest day dropped first) and bounded 64-entry SHA-256-truncated turn-key dedupe ring; 256 KiB cap; dry runs omitted; fixture-tested only | `version`, `since`, `lastAt`, hashed `lastTurnKey`/`recentTurnKeys`, `totals` and per-UTC-day `days` (`input`, `cachedInput`, `cacheWriteInput`, `output`, `reasoningOutput`, runner-reported `costUsd`, `turnsWithTokens`, `turnsWithoutTokens`, `turnsWithCost`, `turnsWithoutCost`) |
| `limit-notice.json` (unreleased) | `<loop state dir>/limit-notice.json` (`0600`, atomic) | One record: the last time a person was told that a wait at a usage limit began; replaced by the next one; written before the notice is sent and once when that wait ends; dry runs write nothing; a damaged file is kept and no such notice is sent; independent of the build-adoption state format; read by no decision; fixture-tested only | `version`, `target` (the route's id), `at`, `ended` |
| `wake-hint.json` | `<loop state dir>/wake-hint.json` (`0600`, atomic under `wake-hint.lock`) | Single overwritten state file per loop; 256 KiB cap; `recentTriggers` pruned to a rolling 1-hour window (ceiling 240/hr), `seenEventIds` capped at 64 entries (max 64 chars `[A-Za-z0-9._:-]+`), `metrics.recentDelays` capped at 32 samples; payload-free; fixture-tested only | `version`, `pending`, `coalescedCount`, `firstPendingAt`, `lastHintAt`, `lastSource` (`headless_exit`, `bb_plugin`, `hook`, `cli`, `scheduler`), `lastTriggeredAt`, `recentTriggers`, `seenEventIds`, and optional `metrics` (`bySource` verdict counters and `recentDelays` samples of `source`, `receivedAt`, `triggeredAt`, `delayMs`) |
| `unrecognized-shapes.json` | `<loop state dir>/unrecognized-shapes.json` (`0600`, atomic) | Up to 64 distinct `(source, kind, key)` shapes (`overflowCount` counts excess), rolling 64-entry hashed turn-key dedupe ring, 128 KiB cap; `SanitizeShapeKey` redacts unsafe, path, or secret-like tokens to `redacted:<12-hex>`; independent of the build-adoption state format; surfaced in `looptender status` / `--json` (`unrecognizedShapes`); classification stays `unknown`; an ACP agent's [unknown `session/update` kind](configuration.md#generic-acp-agent) is recorded by name only (`acp`, `enum_value`, `session_update:<kind>`, or `session_update_unnamed`), never its content; fixture-tested only | `version`, `since`, `lastAt`, `totalCount`, `overflowCount`, hashed `lastTurnKey`/`recentTurnKeys`, and `shapes` entries (`source` in `claude_result`/`codex_events`/`acp`/`bb_status`, `kind` in `event_type`/`field`/`enum_value`/`error_code`, sanitized `key`, `count`, `firstAt`, `lastAt`) |
| `unknown-errors.json` (unreleased) | `<loop state dir>/unknown-errors.json` (`0600`, atomic) | At most 50 kinds of error of class `unknown`; a new one replaces the one not seen for longest (`dropped` counts those); 64 KiB cap; dry runs write nothing; a damaged file is kept and nothing is counted; independent of the build-adoption state format; shown in `looptender status` / `--json` (`unknownErrors`); read by no decision; fixture-tested only | `version`, hashed `lastTurn`, `lastAt`, `dropped`, and `kinds` entries (`app`, `provider`, `type`, `code`, `httpStatus`, `exitCode`, the program's `version`, `count`, `firstAt`, `lastAt`); a value that does not look like a code, or looks like a path, an address or an id, is `not a code`, and the message is never kept |
| `format-changes.json` (unreleased) | `<loop state dir>/format-changes.json` (`0600`, atomic) | At most 40 changes in what an app sends, one per app version, source and key; a new one replaces the one not seen for longest; 32 KiB cap; each headless turn is judged once, and otherwise a lasting change is written at most once a day; dry runs write nothing; a damaged file is kept and nothing is recorded; independent of the build-adoption state format; shown for a week after it was last seen in `doctor`, `looptender status` / `--json` (`appFormat`) and an `app_format` notice; read by no decision; fixture-tested only | `version` and `changes` entries (`app`, the program's `version`, `source`, `kind` `field` or `event_type`, `key` as `missing.<field>`, `type.<field>:<JSON type>` or an event name, `firstAt`, `lastAt`), and `judgedTurns`: SHA-256-truncated keys of the last 8 headless turns judged; an event name that looks like a path, an address or an id is not kept, and field values never are |
| `probe-history.json` | `<loop state dir>/probe-history.json` (`0600`, atomic) | Rolling 64 recent probe entries plus cumulative totals; 128 KiB cap; `SanitizeProbeHistoryToken` redacts unsafe, path, or secret-like candidate/model tokens to `redacted:<12-hex>`; independent of the build-adoption state format; recorded on supervisor probes and live `fallbacks check` (dry runs omitted); surfaced in `looptender status` / `--json` (`probeHistory`); fixture-tested only | `version`, `since`, `lastAt`, `totalProbes`, `okProbes`, `failedProbes`, `byTier` (`scheduled`, `exact`, `manual`), `byKind`, `probesWithUsage`, `probesWithoutUsage`, `probesWithCost`, cumulative `tokens` (`input`, `output`, `cacheRead`, `cacheWrite`, `reasoning`, `total`), runner-reported `totalCostUsd`, and `recent` entries (`at`, sanitized `candidate`/`model`, `tier`, `kind`, `ok`, `latencyMs`, `errorClass`, optional `tokens`, optional `costUsd`) |
