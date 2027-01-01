<a id="cursor-cli-supervision"></a>

# Grok Build CLI supervision

Grok Build (formerly Cursor) is the product name announced on
[2026-11-30](https://grok.com/news/cursor-is-now-grok-build). This guide covers
looptender's existing `cursor` adapter for the `agent` CLI. Keep `adapter: cursor`,
`cursor.*` configuration keys, provider IDs, environment variables, paths and
commands unchanged. The announcement says command-line and API automations using
`agent` continue to work; it does not establish compatibility with every new build.

The Grok Build TUI is a separate terminal product. Looptender has not verified its
new harness or added a TUI adapter. Existing version-specific evidence below does
not certify that TUI or attachment to a desktop conversation. The announced
`@Cursor` to `@Build` integration mention change was set for **2026-12-07**;
Looptender does not use those mentions and has not checked it. Historical
inspection and walkthrough records retain the name used when they were recorded.

The Grok Build adapter is **v0.2.0**, with offline fixture coverage. Published v0.1.5 does not contain it. Guided `init` selection and capability-aware `doctor` checks are in v0.2.0 too. One CLI version has been inspected on one platform; live provider acceptance, fallback probes, automatic limit/reset recovery and existing Grok Build IDE chat attachment remain unfinished. One authorized [live walkthrough](#live-walkthrough-c4) covered first turn, exact resume and stop on the pre-rename Cursor CLI version; permission rejection was not observable.

This adapter starts a separate Grok Build CLI conversation in a chosen project and resumes that exact conversation on later turns. Open the project in any editor; this does not attach to an existing editor chat. looptender supplies the repeated task and common controls; no separate loop skill is required.

## Configure a primary loop

With a build containing this adapter, use [guided setup](setup.md#cursor-setup) with `init --agent cursor`, or place the configuration and runtime directory outside the checkout:

```yaml
version: 1
loop:
  name: cursor-example
  state_dir: ~/.local/state/agent-loops/cursor-example
  adapter: cursor
  cursor:
    cli: agent
    workdir: ~/src/example-app
    model: example-model
  prompt_file: ./task.md
  limits: {max_sends: 10}
```

Replace `example-model` with a model available to your account, or omit the model field to use Grok Build's configured default. looptender does not refresh the model catalog or select a replacement automatically. Use the existing `doctor`, `start`, `status`, `pause`, `stop`, `await-user` and `complete` commands with this configuration. Setup starts disabled until explicitly enabled or started. Guided setup discovers the `agent` and `grok` executables, never the desktop `cursor` launcher. It supports private task import, optional `--with-goal`, `--model`, bounds and previews without invoking Grok Build. It writes the print transport, which rejects `--account-dir` and `--fallback`, or with `--grok-transport acp` [the ACP transport](#the-acp-transport), which accepts both ([how setup chooses](setup.md#cursor-setup)).

The `cursor` block accepts `cli` (default `agent`), required `workdir`, optional `model`, and optional `env` overrides. Paths follow the normal [configuration rules](configuration.md). Credentials can come from the existing Grok Build login or inherited `CURSOR_API_KEY`; `env` refuses a key-shaped name such as `CURSOR_API_KEY`, because a Looptender file never holds a key ([configuration](configuration.md#claude)). No login, account creation, credential migration or independent account-directory scheme is performed. Before the first turn, open the project once with Grok Build's own CLI and answer its workspace-trust question: in a directory Grok Build does not trust, every print-mode turn exits with an error before it starts, and looptender never passes `--trust`.

`doctor` resolves the executable, reads its version and says whether that is an [inspected version](#what-the-inspected-cli-exposes). It runs `agent status --format json` and reports a confirmed login only when Grok Build returns an authenticated status, all three token flags and an account identity (an email string or a numeric user ID); the identity is never displayed. Stored credentials without an identity, and the signed-out and partially signed-in replies, are reported as unavailable: the first because the CLI answers `authenticated` from stored tokens even when its account lookup fails, the others because those reply shapes were read in the CLI's source and never observed. When `CURSOR_API_KEY` or `CURSOR_AUTH_TOKEN` is present in the loop or launching environment the status command is not run, because it describes the stored login rather than that credential. The status command is also not run unless `--version` answered with one agent CLI version such as `2026.09.18-9a7762b`. When the answer is a `grok X.Y.Z` line, the executable is [the Grok binary](#the-agent-command-can-be-the-grok-binary): `doctor` reports the version and build the runner would record, says whether a turn that build fails before startup may be followed by a new conversation (the same rule the runner applies, including `cursor.fresh_start_versions`; when the answer names no build, it says that nothing is recorded and nothing can be listed), warns that print mode is unverified against it, and leaves the login unavailable. Any other answer, or none, leaves the version and the login unavailable. The model catalog, the configured model, quota, workspace trust and permissions are always shown as unavailable: the CLI offers no structured form of them. `doctor --offline` runs nothing.

## Turns, identity and controls

Each send launches `agent -p --output-format stream-json` through looptender's existing detached wrapper. Task text travels through private stdin, never command arguments. A configured model is passed explicitly. Later sends use only the saved session ID with `--resume=<id>`, never the latest conversation. A running turn cannot receive a second queued or steering prompt.

Completion requires a valid initialization, a matching terminal success record with an explicit false `is_error`, and a known zero process exit. This is **turn completion**, not task completion: the loop continues until an explicit control hold or `keepgoing complete` stops further wakes. Message and tool payloads never establish lifecycle or error state.

Initialized identity is preserved after a partial turn when the stream remains well formed. Conflicting IDs, duplicate top-level keys, invalid metadata and unavailable session storage refuse automatic resumption. A previously started turn without a verified session ID cannot silently start a new conversation, with one exception. When the previous turn finished with exit code 1, its output file exists and is empty, and the installed CLI is a version whose start order is verified, the next bounded re-prompt starts a conversation. That is the observed shape of a refusal before startup, such as an untrusted workspace. The verified versions are the [inspected ones](#what-the-inspected-cli-exposes), in which the CLI writes its initialization and user records before it submits the prompt; the Grok binary 1.0.116 build `d45bc0d81417`, where that order was [observed against a stand-in](#grok-print-mode-start-order); and any listed in `cursor.fresh_start_versions` by an operator who has checked that for their version (`2030.01.02-abcdef0` for an agent CLI, `grok 1.2.3 (0123456789ab)` for the Grok binary: its version and build, without the channel). The version that counts is the one that ran the failed turn: looptender runs `agent --version` as it starts each turn and saves the answer beside the turn's records (`cursor-version`; for the Grok binary, its version and build as printed, such as `grok 1.2.3 (0123456789ab)`, without the channel in square brackets, which depends on the person's settings), so a CLI that updates itself before the re-prompt does not change the verdict. A turn with no such record, including one started by an earlier build, is refused.

This rests on looptender's own record of the turn, not on a statement from Grok Build that no conversation began; the CLI offers none (no exit code specific to the refusal, no structured session listing). A `cursor.cli` that points at a wrapper which discards output and exits 1 would look the same, and would be given the task again. Everything else keeps the refusal: any other exit code, including 127, 130 and 143; any output; a missing output file; a crashed wrapper; a turn whose CLI version is unverified, unreadable or was not recorded. In those cases each re-prompt fails with the reason, and after `errors.max_reprompts` the loop holds for a person.

A person can always start a new conversation on purpose with [`looptender session reset`](operations.md#starting-a-new-conversation-on-purpose) (fixture-tested with a stand-in executable only). It forgets the saved session and records the reset against the last turn, so the next send starts without `--resume`, whatever that turn's exit code, output or CLI version; later checks do not restore the old session from that turn's output. It is refused while a turn is running or another looptender operation on the target is in progress. If the reset is recorded but the saved session could not be removed, the reset is unfinished: every check and every send on that target fails with a message saying so, no turn starts, and running `session reset` again finishes it. It sends nothing to Grok Build, so the old conversation stays in Grok Build's own store, and it is the person's statement that a new conversation is wanted: looptender still has no proof of whether the failed turn began one.

Once that hold is reached, fix the cause and run `keepgoing resume`. As for every adapter, resuming a hold raised because the re-prompt cap was spent starts a new error episode: the re-prompt count starts over and the next check re-prompts, so `errors.max_reprompts` does not need raising. Loop-wide limits are not refunded. See [what `resume` starts over](operations.md#what-resume-starts-over).

Stop uses the existing [owned cancellation channel](operations.md#owned-headless-cancellation), not a saved PID. Pause, awaiting-user and completed holds prevent further sends; pause does not cancel a running turn. In the 2026-11-13 walkthrough, one live stop ended the inspected Cursor CLI `2026.09.18-9a7762b` and the processes in the wrapper's group on macOS. That version left a separate per-project helper outside the group, which looptender did not manage. Cursor is now branded Grok Build; this observation does not establish the behavior of newer builds.

<a id="operation-ownership-unreleased"></a>

## Operation ownership (since v0.5.0)

Both observation and sending acquire an exclusive per-target
`cursor-operation.lock` before sampling and hold it through session writes,
version lookup, startup waiting and final version publication. A sender first
reserves `cursor-admission.lock` without waiting. Another sender refuses
immediately; new observations return unknown before operation acquisition.
Observers also query admission freshly under operation ownership, so a reader
that passed the first check cannot sample after a sender reserved admission.
The admitted sender waits for an existing finite observation under a fixed
one-second monotonic budget capped by the caller's context. Only exact operation
contention is retried. Cancellation or expiry before final admission reports
no-start; existing version and turn work then uses the original caller context.
This is bounded availability, not a scheduling or filesystem latency guarantee.
No contention authorizes another route.

An ordinary missing-state observation creates no admission file. Idle observation
still skips session inspection but may create the target directory and empty
operation lock. Only an exact incomplete admission sentinel, without accompanying
cancellation or cleanup uncertainty, permits one pre-operation exclusive
initialization and checked release followed by fresh queries. Corrupt, unsafe or
otherwise unknown state refuses. A stop check also observes and may perform this
narrow one-byte initialization, but creates no turn/session and invokes no
provider command. Disabled, paused, completed and awaiting-user holds without a
stop still skip observation entirely. Ordinary filesystem calls can stall;
neither admission nor cleanup has a universal IO timeout.

The turn sampler's shared lock remains transient. The wrapper does not need the
operation lock, so its existing startup handshake can finish. Stop stays outside
operation ownership and can stop an already running owned wrapper. Stop during a
prelaunch version query does not cancel a future launch; existing tick/control
ordering still applies.

Generation checks detect a changed record, including a newly created first
record, before returning idle, saving a session or invalidating version evidence.
These checks are defensive, not atomic fencing against writers that ignore the
lock. The launch must clear the old version marker successfully (or find it
absent); other removal failures refuse before delivery. Version lookup failure
still yields an empty token and may launch after admission. Since v0.5.0, version
capture retains at most 128 stdout bytes and refuses overflow before parsing;
excess output is drained under the existing command deadline. This is a retained
capture bound; overall process memory and filesystem IO time remain separate
limits. Missing/failed new version publication is conservative; it never restores the old marker. Atomic
publication retains its existing non-durable (sync=false) semantics; it promises
no power-loss durability. A failed launch after invalidation may leave the prior
turn without version evidence and therefore reduce its fresh-start retry
eligibility.

All participating adapter processes must use this locking contract. Coordinate
upgrades; older binaries, direct runner starts, hostile writers and network
filesystem lock semantics are not made safe by it. A crashed wrapper's orphan
may still write output: this lock does not prove final output or orphan death.
Current structured initialized-identity recovery and unknown-error behavior are
unchanged, with no new shared-lock write exception. The one reset authority is a person's
[`session reset`](operations.md#starting-a-new-conversation-on-purpose), which takes this operation lock like an observation,
refuses while a sender holds admission or a turn is running, and records the reset against
the last turn; a send that finds that record starts without the saved session and skips the
fresh-start rule for that one turn.

Post-start operation/admission cleanup failures are ordinary errors, retaining
the spent send and failure receipt. A successful Start retains its explicit
started outcome in the cleanup diagnostic; an ambiguous launch remains unknown
and cannot claim no-start. Prelaunch refusal does not claim a successful Start.
Cleanup does not grant retry authority.

Migration recognizes existing operation and admission lock files in the per-user
trees it walks, using the matching OFD-aware admission probe on Linux, and
refuses while one is held. Empty admission state is not initialized by migration. A probe
timeout refuses the whole migration without moves and reports acquisition and
cleanup settlement unknown; one eventual-result owner releases any late guard.
After actual moves, admission cleanup uncertainty still permits normal reference
rebasing, but reports failed/partial with moved facts and skips final cleanup
(Finish), leaving any remaining continuation state untouched. Normal completed
moves may already have removed their markers. Windows retains probe-only
migration, without a retained move fence. It does not close races with new
files created after enumeration, or recursively inspect external registered state directories (which retain their existing daemon/tick
checks). Native platform execution and deployment remain separate acceptance.

<a id="the-acp-transport"></a>

## The ACP transport

**Experimental: offline fixtures only; not run against a live provider.** With `cursor.transport: acp`, looptender drives Grok Build through the Agent Client Protocol on the same runner as [Antigravity](antigravity.md), instead of print mode. The research behind it is [Grok Build through ACP](design/grok-build-acp.md).

The three checks the design note sets before this transport is relied on are **not met**. Until a person has done them, treat it as experimental:

1. **A real permission request.** Seen from the real program, [offline with a stand-in model](#grok-questions-1-0-116), in the shape looptender expects. Not yet seen with a real login, and no person has answered one.
2. **A first live turn and resume** on a real login.
3. **`authenticate` is safe with a stored grok.com login.** It is unknown whether `authenticate` with a grok.com login (as opposed to the external-token login used in the research) completes on its own or starts a browser or device sign-in. That is why it is off unless a person turns it on. A [stand-in run on `grok` 1.0.116](#grok-acp-sign-in-1-0-116) narrows this without closing it: with no login, `authenticate` with the one offered method started a browser sign-in and did not answer; with a made-up token command and no login file it completed on its own and left a login file. A real grok.com login is still untested.

With `loop.prompt_goal_on_change`, the session saved for this transport (hashed) is what [ties a full goal copy to a conversation](goals.md#sending-an-unchanged-goal-once): a send with no saved session carries the goal in full. Print mode cannot say, and relies on the other rules.

Grok Build does not offer ACP's `auth/status`, a read-only request for the sign-in state: in the [same stand-in run](#grok-acp-sign-in-1-0-116), `grok` 1.0.116 advertised an empty `auth` capability and answered `auth/status` with `-32601` (method not found). Other versions, and a run with a real sign-in, are unverified. If a later version offers it, a change could let the probe ask it instead of leaving a needed sign-in for a turn to find; today the `grok` probe does not send `auth/status`.

**Several sign-in methods (`grok` 1.0.116).** With a login file present, that build's `initialize` offers two sign-in methods and opens a session without `authenticate`. Until this rule changed, looptender failed any exchange whose `initialize` offered more than one method, so a loop with a login present on that build could not complete an ACP turn, and its probe failed. Now the number of methods offered matters only when opening the session answers `-32000`; the [evidence](#grok-acp-sign-in-1-0-116) is below.

```yaml
  adapter: cursor
  cursor:
    transport: acp
    cli: grok
    workdir: ~/src/example-app
    model: example-model
    env:
      GROK_HOME: /home/example/.config/grok-home
```

- **Launch.** Each turn starts `grok agent --no-leader stdio` (with `--model` when one is configured) through the detached worker. `cli` defaults to `grok` for this transport. looptender never passes `--always-approve` or any other approval flag; a permission request holds the loop for a person, as for Antigravity. A question sent as an ACP form holds it the same way: the transport declares `clientCapabilities.elicitation: {"form": {}}` and answers a session's `elicitation/create` with `cancel` only, by [the Antigravity profile's rules](antigravity.md#a-question-sent-as-a-form). So a loop now holds for a person where it used to wake the agent again, if Grok Build sends a form instead of asking in its message text: `looptender status` shows the loop waiting for a person; answer in Grok Build's own tool, then run `looptender resume`. No `elicitation/create` frame from Grok Build has been seen; Grok Build 1.0.116 accepted the declared capability at `initialize` without a sign-in. Grok Build asks with requests of its own instead, `_x.ai/ask_user_question` and `_x.ai/exit_plan_mode`, and these [hold the loop the same way](#grok-questions-1-0-116).
- **Sign-in.** looptender never signs in. Whether sign-in is needed is read only from the structured answer to opening the session: `session/new` or `session/resume` failing with JSON-RPC `-32000` (ACP's "authentication required" code; the message text is not read). What `initialize` offers is not taken as a sign-in request, so a signed-in login runs turns with the opt-in off. With `cursor.authenticate` off (the default), that `-32000` ends the turn as an `auth` failure and nothing else is sent. With `cursor.authenticate: true`, looptender sends ACP `authenticate` once, only when the agent offered exactly one sign-in method and `$GROK_HOME/auth.json` (default `~/.grok/auth.json`) exists as a non-empty regular file, and then opens the session again; a second `-32000` ends as `auth`. The stored-login guard is a file-presence check only: the file is never read, so it does not show that the login is valid, and what `authenticate` does with a stale or revoked login (refresh it, fail, or start a browser or device sign-in) is unknown. Before sending `authenticate` it records a latch in the route's target directory, and removes it only when the session then opens. While the latch is there, no turn on that route sends `authenticate` again, so one that failed, got no answer before the handshake timeout, or whose outcome is unknown ends as `auth`, and the next `-32000` does too, until a person resumes the loop, which clears the latches of every route. When several sign-in methods are offered and the session opens, the turn goes on: the methods are checked for shape and not otherwise used. When several are offered and opening the session answers `-32000`, the turn ends as `unknown`: looptender never chooses between methods, sends no `authenticate` whatever the opt-in says, and does not read `_meta.defaultAuthMethodId`. A method entry that is not an object with a usable `id`, or more than 16 entries, fails the exchange at `initialize` as before ([what `grok` 1.0.116 offers](#grok-acp-sign-in-1-0-116)). An `auth` failure holds the loop for a person unless the loop lists `auth` in `errors.failover_on`, in which case it moves to a confirmed fallback like any listed class. Sign in with Grok Build's own login command in that `GROK_HOME`. `doctor` says whether the opt-in is on, reports the same file check and runs only `--version`.
- **`GROK_HOME`.** If set, it must be an absolute path; a leading `~/` is expanded when the configuration is loaded. A relative path is refused, because looptender and Grok Build would resolve it from different directories.
- **Model and session.** A configured model must be the session's current model, or the turn fails before the prompt. Later turns resume the saved session exactly; a resume that fails never starts a new conversation.
- **Grok Build's own notifications.** Notifications in Grok Build's `_x.ai/` namespace carry no lifecycle and are ignored, with one exception: during the prompt, a `_x.ai/session_notification` for the session whose `update` has `sessionUpdate: "retry_state"` and says the request was rate limited is noted for the error rule below. It says so with `error_type: "rate_limited"`, or, when it has no `error_type`, with `type: "exhausted"` and `is_rate_limited: true`. Only those fields and the session ID are read, up to a bound before the prompt. Two `_x.ai/` requests that expect an answer, a question and a plan approval, [hold the loop for a person](#grok-questions-1-0-116). Any other fails the turn closed.
- **Errors.** The JSON-RPC error `-32003` answering the prompt is a limit (`rate_limit`) only with one of two structured signs that it is an allowance: Grok Build's `initialize` advertised ACP's `quota` capability, or Grok Build's own `retry_state` notification earlier in that turn said the request was rate limited. `grok` 1.0.116 says that in two ways (offline runs with a stand-in answering 429): `error_type: "rate_limited"` when it retries, and only `type: "exhausted"` with `is_rate_limited: true` when it does not retry, as with `max_retries = 1` in its own configuration. Grok Build advertises no `quota`; at an HTTP 429 it sends that retry state and then `-32003`, so its 429 is a limit. A `-32003` with neither sign is `unknown` and never moves work; an account suspension sent with that code is `unknown` unless a `rate_limited` retry state came first in the same prompt: a restriction must never move a loop, and the `-32003` itself carries no structured status (its `data` is a string, and message text is never read). Its reset is read only from `data.resetsAt` when that is an RFC 3339 time in the future and at most 35 days ahead, as ACP's quota extension sends it (a later time is treated as no reset, so the loop cannot wait on it indefinitely); then the ordinary limit-wait rules apply. Grok Build has sent no such field, so in practice the reset is unknown, and Grok Build has already retried inside the turn. Whether Grok Build would send a `rate_limited` retry state for an account or plan restriction is not known; if it did, looptender would read it as a limit. A `refusal` stop reason is `refused` and never moves work. Every other error, including `-32603` with any HTTP status (overload, server error, a forbidden request), is `unknown` and uses the ordinary bounded re-prompts. No message text is read.
- **A saved session Grok Build no longer has.** Known limit: `grok` 1.0.116 answers `session/resume` for a session it does not have with JSON-RPC `-32603`, not ACP's `-32002` for an unknown session. That was seen in a sandboxed run of the binary, signed out, with a scratch home and the network refused; a signed-in run and `session/load` were not tried. `-32603` is the code of any internal error, and its message and `data` are not read, so looptender cannot tell a session that is gone from another fault: the turn is `unknown`, is re-prompted within the ordinary bounds, and the loop then holds for a person. It is never reported as a lost session and never moves work. The only lost-session sign on this transport is a changed `GROK_HOME`, above.
- **Quota snapshots.** If Grok Build ever advertises the `quota` capability, a `quota/status_update` notification arriving during the turn is accepted and not read; without the capability it fails the turn closed.
- **Other notifications.** Any other notification looptender does not handle, such as ACP's `auth/status_update`, is ignored and not read; at most 256 are accepted before the prompt, with no count limit during it. A request looptender does not handle fails the turn closed.
- **A limit with no reset time.** The loop hands off when a confirmed fallback can take the work. Otherwise it re-prompts once and then holds for a person; `resume` allows one more try. See [a limit with no reset time](operations.md#a-limit-with-no-reset-time).
- **Moving to another route.** A loop with this transport may have fallbacks and switch-back, and Grok Build through ACP may be a fallback candidate, written by hand ([candidates](fallbacks.md#candidates)). At a rate limit the loop moves to the next confirmed route in the person's order and starts a new conversation there with the brief; a conversation is never carried to another login. looptender records the `GROK_HOME` a route's conversation was started under, next to its saved session; if the route's `GROK_HOME` is later changed, it sends no `session/resume` there and the loop holds for a person (the saved session cannot be used). Run [`looptender session reset`](operations.md#resetting-an-antigravity-target) to start a new conversation under the new `GROK_HOME` on purpose, then resume: it forgets the saved session and the `GROK_HOME` recorded with it, sends nothing to Grok Build, and leaves the old conversation in the old `GROK_HOME` (fixture-tested with a stand-in agent only). If it refuses because the last turn's start is unconfirmed, run `looptender session clear-unconfirmed` first. A print-mode target is reset by the same command, with its own code. A refusal or an `unknown` failure never moves work.
- **Another login.** Each Grok Build login lives in its own `GROK_HOME`. Sign in yourself with Grok Build's own login command in a new folder, add it as an [account directory](accounts.md) and set `env: {GROK_HOME: ...}` on the route. looptender never signs in, copies or reads a login.
- **The probe.** The `grok` probe (the default for this transport) launches the same command, sends `initialize` and nothing else, and checks that the configured model is in the `initialize` model list; several offered sign-in methods, which is what `grok` 1.0.116 offers [with a login file present](#grok-acp-sign-in-1-0-116), do not fail it, and a malformed method entry does. It never sends `authenticate`: it opens no session, so it never receives the `-32000` that says sign-in is needed. It sends nothing to a model, so it proves the handshake and the model offer, not the sign-in, that the model answers or that a limit has lifted; a turn finds a needed sign-in. The probe reads no quota or reset time; the separate [usage reader](#the-grok-build-usage-reader) fills an Accounts row only where `grok usage --json` answers, and the probe does not use it. See [switching back](fallbacks.md#switching-back) for what that means for a return.

## Permissions and unsupported recovery

looptender never adds `--force`, `--yolo`, `--approve-mcps`, or `--trust`. Grok Build's existing workspace trust, permissions and approval configuration still apply. Print mode can edit permitted workspace files and run permitted commands; it rejects actions that require interactive approval. Existing unrestricted settings can allow more actions. This adapter does not offer an interactive permission bridge or infer a permission wait from response prose. See [Grok Build's headless permissions](https://cursor.com/docs/cli/headless).

In print mode, Grok Build documents failures that emit only a nonzero exit and stderr, potentially without terminal JSON. All print-mode failures therefore remain `unknown` ([the ACP transport](#the-acp-transport) classifies a rate limit, when Grok Build's own retry state or ACP's quota capability marks the `-32003`, and a refusal); quota, reset, authentication and network text are not classified. Unknown errors use looptender's bounded retry policy and never trigger failover by themselves. A print-mode loop cannot configure fallbacks or switch-back, and a print-mode fallback candidate is rejected; both are allowed [through ACP](#the-acp-transport). See [Grok Build's output schema](https://cursor.com/docs/cli/reference/output-format) and [what is missing for a probe](#why-cursor-is-not-a-fallback-candidate).

## What the inspected CLI exposes

Read-only inspection of Cursor CLI `2026.09.18-9a7762b` on macOS 26.4 (arm64): its help, its `status`, `about` and `models` commands, and its bundled source. No model request was made for this table. Other versions and platforms are unverified.

| Question | Structured evidence in this version | How looptender uses it |
| --- | --- | --- |
| Is there a login? | `agent status --format json`: `status` (`authenticated`, `partially-authenticated`, `unauthenticated`), `isAuthenticated`, `hasAccessToken`, `hasRefreshToken`, and `userInfo` when the account lookup succeeded. The source answers `authenticated` from stored tokens even when that lookup fails. | `doctor` only. Confirmed needs the status, all three flags and an identity. |
| Which account? | `userInfo.email`, `userInfo.userId` in the same reply; `about --format json` has `userEmail` and `subscriptionTier`. | Presence only, never the value. Not tied to a turn: a print-mode stream names no account, only `apiKeySource`. |
| Which CLI version? | `--version` prints one token; `about --format json` has `cliVersion`, `latestStatus`, `latestVersion`. | `doctor` reads `--version` and compares it with the inspected versions. |
| Which models? | `agent models` and `--list-models` print human-readable `id - Name` lines. There is no JSON form (`models --format json` is rejected). | Not parsed. Shown as unavailable. |
| Which model ran a turn? | The stream's `system`/`init` record has `model`, which is the display name, not the configured ID. | Not used: an ID cannot be matched to a display name without the text catalog. |
| Did a turn succeed? | One `result` record with `subtype: "success"`, `is_error: false` and the session ID, then exit 0 (observed live). The source emits no other `result` shape. | Turn completion, with the matching initialization and a known zero exit. |
| Why did a turn fail? | Nothing structured. The source prints the error text to stderr and exits 1 (130 when interrupted). No error record, code or class. Observed live for an untrusted directory and for a usage limit. | Every failure is `unknown`. Stderr is never read. |
| Rate limit, quota, reset time? | Nothing structured, in the stream or in any command. A live usage-limit failure was one stderr line after `init` and `user` records. | Unavailable. Never inferred. |
| Connection trouble inside a turn? | Unpublished `connection` records (`reconnecting` with an attempt number, `reconnected`) and `retry` records (`starting`, `resuming`) in `stream-json` output. | Diagnostic only; see [connection loss](#connection-loss-during-a-turn). |
| A turn whose wrapper never started | looptender's own record: the turn is marked abandoned under the turn lock, so no process ran it. | The next send starts normally, as after a turn that was never started. |
| Workspace trust, permissions? | Nothing structured. An untrusted directory prints a notice to stderr and exits 1 with empty stdout (observed live). | Unavailable. Exit 1 with empty output on a verified version allows a later fresh start. |

<a id="grok-print-mode-start-order"></a>

### Print-mode start order in `grok` 1.0.116

Checked on 2026-12-30 with `grok` 1.0.116, build `d45bc0d81417`, on macOS (arm64), in stand-in runs only: a scratch `HOME` and `GROK_HOME`, a made-up token from `auth_provider_command`, the session endpoint pointed at a stand-in on `127.0.0.1`, auto-update off, and the binary inside a `sandbox-exec` profile that refuses every connection but loopback and every read of the person's own Grok home except the binary. The system log shows the sandbox refusing the binary's outbound connections to port 443 and a read of the real Grok home. No request reached a provider and nothing was signed in.

| Run (`-p --output-format stream-json`, prompt on stdin) | Result |
| --- | --- |
| No login | Exit 1, nothing on stdout, the reason on stderr. No session, no request for a model. With `--output-format json`, exit 1 and one `{"type":"error","message":…}` object whose message is free text |
| Made-up login, stand-in answers the model request with 403 | The `system`/`init` and `user` records were already on stdout when the first model request (`POST /responses`) reached the stand-in. Then exit 1, no `result` record, the error on stderr |
| Same, in a folder with a project `.grok/config.toml` that was never trusted | The same: the turn started and the model request was sent. The refusal the Cursor CLI gave in an untrusted folder was not seen |

So on this version a turn that exited 1 having written nothing had not asked a model anything, which is what the fresh-start rule needs. Before this, looptender recorded no version for the Grok binary, so a first turn that failed while signed out could never be followed by a new conversation, and `cursor.fresh_start_versions` refused a Grok version. Everything else about print mode against the Grok binary stays unverified.

**What the default rests on, and a newer version.** Allowing `grok 1.0.116 (d45bc0d81417)` without listing it rests on one observed stand-in run of each case above, on one platform, not on Grok's source. It stops helping as soon as the Grok binary updates itself: the version that counts is the one that ran the failed turn, and any other Grok version or build is refused until a person lists it. The build is part of the match, as the commit is for an agent CLI version, so another build that carries the same version number does not inherit this observation. To opt a newer one in, check that it still writes its `system`/`init` record before it asks a model anything, then list the version and build as `grok --version` prints them, without the channel in square brackets:

```yaml
  cursor:
    cli: agent
    workdir: ~/src/example-app
    fresh_start_versions: ["grok 1.2.3 (0123456789ab)"]
```

A version line with no build in that form records nothing, so the rule does not apply to it. `looptender doctor` prints the version and build to list. Then run `looptender resume` if the loop is held; the next re-prompt starts a conversation. A turn that already failed is judged by the version recorded with it, so listing a build also frees a loop that is stuck on a turn that build ran, provided a looptender with this rule started that turn; an earlier one recorded nothing for the Grok binary.

**The rule holds for `stream-json` only.** Looptender starts every print-mode turn with `--output-format stream-json`, and the runs above used it. The same two cases were repeated with `--output-format streaming-messages-json` on the same build, and neither premise held there. Signed out, stdout was not empty: it held a `system`/`init` record whose `session_id` was an empty string and a `result` record with `subtype: "error_during_execution"` and a null `stop_reason`; exit 1. With the stand-in answering 403, stdout was still empty when the model request arrived, and the `init` record was written afterwards, with a session ID that a later `--resume` did continue. So a change of output format for the Grok binary would undo this rule and needs its own evidence and its own rule first.

**Not covered.** The stand-in exercised a signed-out start and a refused model request. Whether the Grok binary can exit 1 with nothing on stdout after it has contacted a provider on some other path (a session service that fails after accepting the prompt, a hook, a managed-settings check) was not exercised; if it can, the task would be given again in a new conversation. The version is read just before the launch, not by the launch itself, so a self-update between the two would record the older build for a turn the newer one ran.

<a id="grok-print-mode-refusal"></a>

### A refused print-mode turn in `grok` 1.0.116

**A refused print-mode turn looks finished.** Refusals for Grok Build are read over [`cursor.transport: acp`](#the-acp-transport) only. Print mode has no refusal class, for the agent CLI or for the Grok binary, and this section records why.

Same stand-in setup, build and date as [the start-order check](#grok-print-mode-start-order), with the stand-in answering the model request (`POST /responses`) with a streamed reply. No real refusal was captured: the stand-in ended its reply as `incomplete` with reason `content_filter`, which is this note's guess at how a provider declines, and the Grok binary reported that as stop reason `refusal`. A reply made only of a refusal content part was reported as an empty response (exit 1), not as a refusal.

| Output format | A finished turn | The turn Grok reported as `refusal` |
| --- | --- | --- |
| `stream-json`, the format looptender uses | `system`/`init`, `user`, `assistant`, then `result` with `subtype: "success"`, `is_error: false`; exit 0 | The same records and exit code. Nothing structured tells the two apart |
| `streaming-messages-json` | `system`/`init`, `assistant`, then `result` with `subtype: "success"`, `is_error: false`, `stop_reason: "end_turn"`; exit 0 | `result` with `subtype: "error_during_execution"`, `is_error: true`, `stop_reason: "refusal"`; exit 0. Grok's guide says such a turn reports `success`; this build did not |
| `streaming-json` | `end` with `stopReason: "end_turn"`; exit 0 | `end` with `stopReason: "refusal"`; exit 0. No record names the session before the end |
| `json` | Not run | One object printed over several lines; exit 0 |

So the stop reason exists, but only in formats looptender does not use. Switching the Grok binary to `streaming-messages-json` was tried and dropped (decided 2026-12-30): in that format the two premises of the fresh-start rule do not hold, as [the repeat runs](#grok-print-mode-start-order) show. A signed-out turn writes an `init` record with an empty `session_id` and an error `result`, so stdout is not empty and the loop could not start again; and with the stand-in answering 403 the `init` record was written only after the model request had been sent. Reading the refusal would have undone the recovery from a failed first turn.

What this means for a print-mode loop: a turn the model or provider declined is an ordinary completed turn to looptender. The loop wakes it again on its usual schedule; the refusal rule (growing spacing, then a question for a person after `refusal.ask_after`) does not apply, and since print mode has no fallbacks nothing is moved either way. A loop that needs refusals recognised uses `cursor.transport: acp`.

<a id="grok-usage-on-1-0-106"></a>

### The usage command in `grok` 1.0.106

Checked on 2026-12-11 with `grok` 1.0.106 (`f5c6f2a85b5a`) on macOS 26.4 (arm64), against a real signed-in install. Looptender read no login; the CLI was the only reader. The [router design](design/router.md#grok-build) lists what a router profile would need from the same CLI.

`grok usage [--json]` with no session ID is documented as "Print your plan's usage limit", which "needs Grok's background service". Grok runs a command on one of two routes. Only the daemon route, which goes through Grok's background service, reads the plan. The shell route refuses without reading the account. Grok's documentation does not say how a route is chosen.

| Run | Result |
| --- | --- |
| All outbound network denied except loopback and Unix sockets (`sandbox-exec`), on a separate background-service socket | stderr ``Error: `grok usage` can't show your plan's usage here yet. Run /usage inside grok instead.``, stdout empty, exit 1 |
| Same, with `GROK_SHARED_DAEMON=1` | Same refusal and exit 1: the variable does not choose the route |
| Network allowed, every outbound connection reported, open sockets polled | Same refusal and exit 1. No connection was opened, no background service started, and the `--debug` log stayed empty |

So on this install the command takes the shell route. It is free: it makes no model request, opens no connection, and triggers no sign-in or token refresh. It also returns no reading, so the JSON shape of a plan reading was never seen. Reaching the daemon route would mean starting Grok's background service or changing Grok's configuration. The background service reads remote settings and refreshes tokens, so that would not be a free read, and Looptender does neither.

Limit detection has no structured source either. A headless run exits 1 for an authentication failure, a network error and a runtime error alike, and the `error` in its `json` output is free text. Grok's `StopFailure` hook has a `rate_limit` class, but that class also covers capacity errors (503 and 529), and using it would mean installing a hook in the person's Grok configuration. A print-mode failure therefore stays `unknown` and never triggers failover by itself; [the ACP transport](#the-acp-transport) has a structured sign for a rate limit.

<a id="grok-usage-reader"></a>

### The Grok Build usage reader

Looptender reads Grok Build usage only from what `grok usage --json` prints, so the Accounts row fills in on an install that answers on the daemon route and stays empty on one that refuses, as this one does.

**Where the shape comes from.** The daemon-route reply was never seen on this install. Its shape was taken on 2026-12-11 from the source and tests of a public BB usage plugin, [robertsinke/bb-plugin-grok-usage](https://github.com/robertsinke/bb-plugin-grok-usage) at commit `b9957da`, which has no licence file, so nothing is copied from it. Its README calls `grok usage --json` "the supported report". Grok's own documentation does not describe the reply. Public issue reports ([get-bb/bb#3313](https://github.com/get-bb/bb/issues/3313), [quailyquaily/mistermorph#93](https://github.com/quailyquaily/mistermorph/issues/93), [ELU-Labs/elu#57](https://github.com/ELU-Labs/elu/pull/57)) confirm the shell-route refusal, not the fields.

The reader accepts one JSON object whose fields are only `status`, `plan`, `period`, `usedPercent`, `resetsAt`, `payAsYouGo` and `partialFailure`:

| Reply | Accounts row |
| --- | --- |
| `status` `ok`, `period` `weekly` or `monthly`, a non-negative `usedPercent`, `resetsAt` an RFC 3339 time with a zone or null, `partialFailure` null or absent | One window, "Grok Build · 7-day" or "Grok Build · monthly", with the percent used (above 100 is shown as 100) and the reset. `plan` and `payAsYouGo` are checked for type and not shown |
| A non-null `partialFailure` | No reading: "marked its usage reading incomplete" |
| `status` `apiKey`; `managedByTeam`, `selfMetered` or `modelEndpoint`; `noBillingData` | No reading: an API-key login; usage managed elsewhere; no supported quota detail |
| A non-zero exit, whatever it prints (the shell-route refusal exits 1) | No reading, reason `status_unavailable`: a failure of unknown cause |
| Any other field, status, period or type; malformed JSON; more than one value; exit 0 with no JSON or with prose | No reading, reason `schema_unavailable` |

No reading is ever shown as a number. A failed read keeps an earlier reading with its own time, as for every provider.

**What the read does.** It finds `grok` on the PATH of the environment the panel or menu runs in, runs `grok --version` and refuses to go on unless the reply is one `grok X.Y.Z` line, then runs `grok usage --json` with no input and a 15-second limit, 64 KiB of output and 16 KiB of error output. It is the same bounded, model-free kind of read as the Codex and Antigravity readers. It never starts Grok's background service, sets `GROK_SHARED_DAEMON`, edits Grok's configuration, opens `auth.json`, drives `/usage` in a terminal, or calls a billing endpoint: which route answers is Grok's decision. Which Grok login answered is not verified, and the reply gives no time of its own, so the card shows the retrieval time and says provider freshness is unknown.

**How often.** By default, once the Grok Build entry is bound and `grok` is found, like Antigravity, and every 15 minutes after that, or about every 5 while the account is [in use](accounts.md#usage-kept-current-by-default). The `agent` sign-in check does not gate it, because that check is of a different program's login. The reader never reads the text `grok` prints: the shell-route refusal is not told apart from any other failure, so it backs off, stops and is retried as [accounts.md](accounts.md) describes for every failure of unknown cause, and never moves work to another route. The macOS menu's own usage list still shows only Codex, Claude Code and Antigravity, but a Grok Build entry with updates on keeps the menu's reader running.

**Limits.** A reading feeds the same account-usage views as the other providers: a window at 100% with a reset still ahead shows as at its limit until that reset, as other providers' readings do. It does not classify a turn's failure: a failed print-mode turn is still `unknown`, and an ACP turn is classified only by [its own error rule](#the-acp-transport).

<a id="grok-acp-sign-in-1-0-116"></a>

### Sign-in over ACP in `grok` 1.0.116

This is stand-in evidence only. `grok 1.0.116 (d45bc0d81417)` ran as `grok agent --no-leader stdio` with a scratch `HOME` and `GROK_HOME`, inside a `sandbox-exec` profile that refuses every connection except loopback, against a fake endpoint on loopback, with automatic updates off. No real login was used, read or copied. The system log shows the sandbox refusing one outbound connection, in the run with no login after `authenticate` started the sign-in, none in the runs with a login, and reads of the real Grok folder refused throughout. What a real grok.com login offers is not known from this. Only the runs of looptender's own exchange, described below the table, sent a model request, and it went to the fake endpoint.

| Login state in the scratch `GROK_HOME` | Sign-in methods in `initialize` | `session/new` without `authenticate` | `authenticate` |
| --- | --- | --- | --- |
| None: no `auth.json`, no token command | One, `grok.com`; `_meta.defaultAuthMethodId` is null | Fails with `-32000`, `data` a string | With `grok.com`: no answer in 25 seconds; the binary printed a browser sign-in address on stderr and waited. The sandbox refuses opening a browser |
| A made-up token from `auth_provider_command`, no `auth.json` | One, `grok.com`, its entry carrying `_meta.external_provider`; `_meta.defaultAuthMethodId` is null | Fails with `-32000`, `data` a string | With `grok.com` and `_meta.headless: true`: a result, whose `_meta` carries account fields that are never recorded here. The binary then wrote `auth.json`, and `session/new` opened |
| That token command and the `auth.json` the binary wrote | Two, `cached_token` then `grok.com`; `_meta.defaultAuthMethodId` is `cached_token` | Opens a session | With `cached_token`: a result, with and without `_meta.headless: true` |
| That `auth.json`, token command removed | Two, `cached_token` then `grok.com`; `_meta.defaultAuthMethodId` is `cached_token` | Opens a session | Not sent |

An earlier version of this table gave the second row two methods. That run had a login file left by a run before it, so it was the third state.

In all four states `initialize` answered `protocolVersion: 1` with the capabilities `loadSession`, `mcpCapabilities`, `promptCapabilities`, `sessionCapabilities` (`close`, `list`, `resume`) and an empty `auth` object. There was no `quota` capability. `auth/status` and `quota/status` each answered `-32601`. The binary sent no request to the client; it sent `_x.ai/` notifications before the session opened, which looptender already accepts and does not read.

**looptender's own exchange against the binary.** In the third state, looptender's probe and turn exchange were run against the sandboxed binary, with the fake endpoint answering the model request. Before the rule changed, the probe and the turn both failed at `initialize`. After it, the probe was ready with the model listed, and four turns in a row sent `initialize`, `session/new` and `session/prompt`, sent no `authenticate`, and returned. One earlier turn, run with this same rule after a login file had been written, ended as sign-in needed instead. The rule can report sign-in needed only when `initialize` offered at most one method and opening the session answered `-32000`; two methods with a `-32000` end as `unknown`. So in that run the binary offered at most one method although a login file was present. Its frames were not recorded and it did not happen again, so why the binary did that is unknown. In the second state the turn ended as sign-in needed, as the rule says.

What follows for looptender:

- **A login file no longer fails the exchange.** Two offered methods are accepted when the session opens. This differs from `grok` 1.0.106, where the [design note](design/grok-build-acp.md) saw one method and a `-32000` until `authenticate` was sent, which is the second state here.
- **`cursor.authenticate` did nothing in these states.** Its stored-login guard needs a non-empty `auth.json`; in the two states that have one, the session opened without `authenticate`. In the two without one, the guard keeps `authenticate` from being sent, so a token command alone ends as `auth` and holds for a person.
- **A limit keeps resting on the retry state.** With no `quota` capability, a `-32003` is a limit only after Grok Build's own `rate_limited` retry state, as [the error rule](#the-acp-transport) says.
- **`_meta.defaultAuthMethodId` and `_meta.external_provider` are structured fields** that say which method the binary would use and whether a method takes an external token. Nothing reads them.

Not covered: a real grok.com login; a stored login that has expired or been revoked; a permission request, a resume or a limit over ACP with a login present; any other version.

<a id="grok-questions-1-0-116"></a>

### Permission requests, questions and plan approval in `grok` 1.0.116

Checked on 2027-01-01 with `grok` 1.0.116, build `d45bc0d81417`, on macOS (arm64), offline: a scratch `HOME` and `GROK_HOME`, a made-up token, a `sandbox-exec` profile that refuses every connection except loopback, and a stand-in model on loopback that answered with one tool call. No real login was used.

| The stand-in model called | What Grok Build sent over ACP | After `session/cancel` and a cancelled answer |
| --- | --- | --- |
| `write`, a new file in the project | `session/request_permission` with a `toolCall` and three options (`allow_always`, `allow_once`, `reject_once`) | The turn ended `cancelled`; the file was not written |
| `ask_user_question` | The request `_x.ai/ask_user_question`, with `sessionId`, `toolCallId` and `questions` | The turn ended `cancelled`; the session resumed and ran another turn |
| `exit_plan_mode`, in plan mode | The request `_x.ai/exit_plan_mode`, with `sessionId`, `toolCallId` and `planContent` | The turn ended `cancelled`; the session resumed and ran another turn. |
| `run_terminal_command`, `touch` on a file in the project | No request: the command ran | Not applicable |

So a question and a plan approval hold the loop for a person, like a permission request. looptender saves the hold first, then sends `session/cancel` and the answer `{"outcome":"cancelled"}`. It reads only the session and tool call IDs, never the question or the plan. `looptender status` shows the loop waiting for a person: open the session in Grok Build, answer there, then run `looptender resume`. Before this, either request ended the turn as `unknown`, and the loop asked the agent again until its re-prompts were spent.

The last row means that Grok Build, not looptender, decides which commands need approval. In print mode the same question never reaches a person: Grok Build answered it itself, saying that no user was available.

<a id="why-cursor-is-not-a-fallback-candidate"></a>

## Why Grok Build is not a fallback candidate

This section is about the print transport. Through [ACP](#the-acp-transport), Grok Build may be a fallback candidate and a loop may have fallbacks.

A fallback is only used after an exact probe has confirmed that this account and this model work now, and the loop only leaves a target on a classified error. Grok Build's print mode does not provide that contract:

1. **No structured model identity.** A probe turn would report a display name. The only mapping from the configured model ID to that name is the human-readable catalog, which looptender does not parse, so a probe cannot confirm it exercised the configured model.
2. **No account bound to a turn.** `status` can name the stored login, but a print-mode turn reports only `apiKeySource`.
3. **No failure classes.** A failed probe or turn is an exit code and stderr text. Rate limit, authentication, overload and network cannot be told apart, so a Grok Build target could never justify a handoff away from it either.
4. **No check without a model request.** `status` confirms a login, not model access or remaining quota.

So `fallbacks.yaml` and guided `fallbacks add` refuse a print-mode Grok Build candidate, and a print-mode Grok Build loop refuses fallbacks.

## Connection loss during a turn

From the inspected Cursor CLI `2026.09.18-9a7762b` source, not from a live outage: while it tries to restore a dropped connection the CLI writes `connection`/`reconnecting` records and may write `retry` records; if it gives up it prints the error to stderr and exits 1 without a `result` record. If it reconnects it writes `connection`/`reconnected` and the turn can still end with a success record.

looptender treats these records as follows. They were not part of the Cursor schema reviewed for that inspection, so they never invalidate a stream, establish identity, mark success or change the error class. A failed turn whose last connection record for its session is `reconnecting` gets the diagnostic category `connection_error`; its class stays `unknown`, so it is retried within `errors.max_reprompts` and `errors.backoff` and can never trigger a handoff by itself. Each re-prompt is one new turn resuming the saved session with `--resume=<id>`; nothing is sent to a turn that is still running. A turn that reconnects and succeeds is an ordinary completed turn.

Offline fixtures drive this through the real commands with a native stand-in, including the any-duration stand-in outage scenarios in [`internal/scenario/headless_outage_test.go`](../internal/scenario/headless_outage_test.go) (20m to 3w offline, captive portals, tight budget preservation, and `pause`/`stop` precedence). What only a live outage can confirm: that the CLI emits these records at all when the network drops, how long it retries before exiting, its exit code in that case, and whether the resumed session then contains the interrupted prompt once or twice. looptender sends one prompt per re-prompt decision; it cannot see whether Grok Build recorded the interrupted one.

## Evidence and next gates

Official documentation provides [print/resume/model parameters](https://cursor.com/docs/cli/reference/parameters) and a separate [ACP interface](https://cursor.com/docs/cli/acp). ACP provides structured permissions and cancellation for custom clients. The experimental [ACP transport](#the-acp-transport) uses it for the `grok` binary; it does not prove attachment to existing IDE chats.

Read-only local inspection of Cursor CLI `2026.09.18-9a7762b` on macOS confirmed the version/help interface. Isolated evaluation of its installed prompt-building function with fictional Latin/CJK input confirmed stdin-only UTF-8 input, internal newlines and trimming of boundary whitespace. That inspection made no provider request. It is transport evidence for that installed version, not a supported-version range; the live lifecycle evidence is the [walkthrough](#live-walkthrough-c4) below.

Offline subprocess fixtures cover exact session reuse after reconstruction, independent targets, Unicode paths/stdin, active-send rejection, owned stop, missing output, nonzero and malformed results, ambiguity, output bounds and common holds. A combined command journey reloads config/control/state and reconstructs the adapter on every invocation: active pause/await-user/complete/disable holds, completion while held, stop precedence, exact resumption after stop, retry backoff and retry-budget exhaustion all use a native stand-in executable. A separate fixture kills its own retained wrapper process handle after initialization, waits for the disposable child to exit, then reconstructs and resumes the verified session. Those Go fixtures reconstruct command/adapter state; a separate [binary recovery smoke](release-verification.md#check-recovery-with-local-stand-ins), enabled with `--include-cursor`, starts actual temporary daemons, kills held supervisors and restarts them against the same state. It verifies persistent awaiting-user/completed holds, stale endpoint replacement, unknown-error history, unchanged ownership/send accounting and no alert/completion replay. Explicit resume then reuses the exact session UUID across successful stand-in turns. No service is installed and the provider remains fictional. Live first turn, exact resume and stop are recorded in the [walkthrough](#live-walkthrough-c4); supervisor restart during a live turn, permission rejection and outage behavior are still unverified. Setup fixtures also verify CLI discovery, existing default selection, disabled task/goal creation, private stdin/JSON previews, rejection before writes and no provider invocation. Native platform execution and release evidence must be recorded separately before recommending this path for unattended work.

<a id="the-agent-command-can-be-the-grok-binary"></a>

**The `agent` command can now be the Grok binary.** On one Mac inspected on 2026-12-11, `agent` on `PATH` resolved to `grok` 1.0.106, not to the Cursor CLI above; on 2026-12-30 it was `grok` 1.0.116, with the Cursor CLI left only under the name `cursor-agent`. Neither build is an inspected version. The Grok binary has no `status` command: its `--help` lists none, so it reads `status` as a prompt word, and its user guide says a prompt given without a terminal runs as a headless turn. On 1.0.106 the unknown `--format` flag made the call a usage error (exit 2), and nothing else stood between `doctor`'s login check and a model request. `doctor` therefore sends `status --format json` only to an executable whose `--version` answer is an agent CLI version, and for the Grok binary it warns and cannot confirm a login. This was read from `--version` and `--help` only; the tests use a stand-in executable. [Grok Build through ACP](design/grok-build-acp.md) covers the binary's ACP interface and recommends driving it through the shared ACP runner.

## Live walkthrough (C4)

Run once on 2026-11-13 with the owner's authorization: a build of this branch, Cursor CLI `2026.09.18-9a7762b`, macOS 26.4 (arm64), the existing stored login, a new empty scratch project outside every repository, a scratch state directory and `limits: {max_sends: 5}`. The task asked for one line to be created in, or appended to, one file. Paths, the account and the conversation are not recorded here. Seven CLI turns were started: two in a directory Cursor did not yet trust, which made no request, and five counted sends afterwards, three of which completed a model turn.

| Step | What Cursor did | What looptender did |
| --- | --- | --- |
| First turn, directory not trusted | Exit 1, nothing on stdout, a workspace-trust notice on stderr. No session, no model request. | `error`, class `unknown`. Before the rule above existed, every later send was refused; with it, the next re-prompt started a turn, which failed the same way. |
| Trust | `agent` was run once in the scratch directory and its trust question accepted, with no prompt sent. Cursor created a per-project folder under its own data directory holding a `.workspace-trusted` file (`trustedAt`, `workspacePath`). | Nothing; looptender never passes `--trust`. |
| Turn with a model over its usage limit | `system`/`init` and `user` records, then exit 1 with one line on stderr saying the usage limit was reached and when it resets. No `result` record, no error record, no code. | `error`, class `unknown`; the session ID from `init` was saved. No handoff, no probe, no reset time. This is the real shape of a Cursor limit: nothing structured. |
| Re-prompt on Cursor's default model | The same session resumed: `init` (`apiKeySource: "login"`, `permissionMode: "default"`, `model` as a display name), `user`, `thinking` records, `assistant`, `tool_call` started/completed, then `result` with `subtype: "success"`, `is_error: false`, `usage` token counts and a request ID; exit 0. The file was created. | Bounded re-prompt with `--resume=<saved id>`; the stream's session ID matched the saved one; `idle` afterwards. |
| Second completed turn | Same record shapes, exit 0, one line appended. | Ordinary idle wake. Every record in the stream carried the saved session ID, and the saved ID did not change. |
| Stop during a turn | Five seconds into the turn the CLI had written nothing to stdout. After the stop, the wrapper and the three processes in its group were gone; no exit record, empty stdout and stderr. The file was not changed. | `stop` on the next check, within a second; a matching stop acknowledgement was written; later checks reported the stop and sent nothing. |
| Resume after the stop | Same session again, exit 0, one more line appended (three in total). | `keepgoing resume`, then a re-prompt, because the stopped turn left no exit record and is observed as an unknown error; `--resume=<saved id>`. |
| Send limit | Not contacted. | The sixth check held the loop as awaiting-user at `max_sends: 5`. |

What this establishes for that version and platform: first turn, exact resume across three later turns including after a failed turn and after a stop, owned stop of the real CLI, the success record's fields, and that both an untrusted directory and a usage limit are stderr-only failures.

What it does not establish:

- **Permission rejection was not observed.** In print mode the CLI ran its shell tool without asking for approval under this account's existing settings, so there was nothing to reject. Observing a rejection needs an account or project whose settings require approval; that was not changed.
- Whether the stopped turn's prompt had reached Cursor. Nothing was written before the stop, and the resumed turn showed no sign of it.
- A network outage, the signed-out and API-key states, other CLI versions, Linux and Windows.

Two things to know when operating it. The model named `auto` was used after the cheapest listed model was refused for usage; the choice of model is the user's. After the last turn exited, a Cursor `worker-server` helper for the project was still running; looptender does not start, track or stop it.

Cleanup: the scratch project and state directories were deleted, the leftover helper for the scratch project was stopped, and Cursor's per-project folder for the scratch directory, including its `.workspace-trusted` file, was removed. Nothing else in Cursor's configuration was changed. The conversation itself remains in Cursor's own chat store.

To repeat it: create a new empty directory and a scratch state directory; run `agent` once there and accept the trust question without sending a prompt; write a configuration with `adapter: cursor`, the scratch `workdir`, a model the account can use, a one-line file task and `limits: {max_sends: 5}`; run `keepgoing validate` and `keepgoing doctor`; then `enable` and `tick` for the first turn, `tick` again for the resume, `tick` then `stop` then `tick` for the stop, and `resume` then `tick` for the turn after it. After each turn record the record types and keys, the exit code and whether the stream's session ID equals the saved one, never the ID, the account or the text. Finish by deleting both directories and Cursor's per-project folder for the scratch directory.
