# Adapter capabilities

looptender is meant to supervise every popular coding agent, not only BB threads. This page says what each adapter can do today, how strong the evidence is, and what is missing. It documents the source on `main`; see [integrations](integrations.md) for what is in a published release.

An adapter is how the supervisor talks to one kind of agent. The decision engine is the same for all of them, but it can only act on what an adapter reports and can only do what an adapter can carry out.

## How to read the matrix

Each cell is a status and an evidence level:

| Status | Meaning |
| --- | --- |
| `yes` | Implemented. |
| `partial` | Implemented in part; the detail says which part. |
| `missing` | Not implemented. |
| `n/a` | Cannot apply to this kind of agent; the detail says why. |

| Evidence | Meaning |
| --- | --- |
| `live` | Observed at least once with the real provider. It is not a claim about every version or platform. |
| `fixture` | Tests with stand-in executables or fake adapters only. |
| `none` | Nothing exercises it. |

The live evidence for [BB child-work awareness](#child-work-awareness) covers the basic check. The [concurrent checks for large groups of lanes](testing.md#large-bb-lane-lists) have fixture coverage and one live comparison. The comparison establishes no minimum throughput.

Antigravity is a registered standalone ACP adapter that sets its route's model exactly, refuses Opus, proves a usage limit from the model-free `/usage` reading, and can hand off, be switched back to, and be a fallback candidate. Each matrix cell retains its own capability and evidence status; see [Antigravity integration](antigravity.md#installed-testing-and-debugging) for version/platform-specific installed and live checks and remaining gaps. Timing probes, `switch_at` and IDE-chat attachment remain unavailable; registration does not establish unattended permission recovery or installed Linux/Windows acceptance.

The last column is every [agent defined in configuration](configuration.md#an-agent-defined-in-configuration). What such an agent can do depends on what its definition declares, so most of its cells are `partial` and say which declaration the behaviour needs. All of its evidence is `fixture`: no real agent has been run from a definition.

## How the matrix is kept true

The matrix below is generated from one Go table, [`internal/adapter/capability`](../internal/adapter/capability/capability.go). `go test ./internal/adapter/capability` fails when:

- `decide.Observation` gains a field the table does not list. A new decision input cannot be introduced silently.
- An adapter's source refers to an Observation field the table does not list for it, or stops referring to one it lists. An adapter cannot start reporting a new input without its column changing.
- The adapter factory builds an adapter the table does not register, or the other way round.
- An adapter gains or loses the optional activate, wake-poll, context window reading or last-turn record interface, or a check records a session reference for a different set of adapters than the table says. The idle wake spacing row is `yes` exactly for the adapters with a turn fact: BB's turn counts or a runner's last-turn record.
- A BB cell with live evidence does not say on which provider (Claude Code or Codex) it was seen, or a provider is given evidence other than live or fixture. Fixture and none evidence is the same for every provider, because the stand-in `bb` is provider-neutral.
- A cell is empty, an implemented cell has no evidence or no reference, or a reference names a file or test that does not exist.
- An agent on the runner contract, built in or defined in configuration, sets a field the table does not list for it: its real runner is run over sample turns and the fields it set are compared with the table. For defined agents a definition that declares everything must produce exactly the column's inputs, and one that declares nothing must produce only state, error class and evidence.
- This document's matrix differs from the table.

What the test cannot check is whether a cell's status is true where no code difference would show it, such as `live` evidence or a behaviour that is the same code for every adapter. Those rest on the linked tests and records.

To change the matrix, edit the table and run `KEEPGOING_UPDATE_ADAPTERS_DOC=1 go test ./internal/adapter/capability -run TestDocumentMatchesTheTable`.

## Matrix

The generated "Grok Build (formerly Cursor) headless" column is the existing
`cursor` adapter, not the unverified Grok Build TUI. See [compatibility](cursor.md).

BB is one adapter whatever provider the thread runs, so it has one cell per
behaviour, shown in two columns: BB thread on Claude Code and BB thread on Codex.
Both columns share the status; live evidence is shown only on the provider it
was seen on, and the detail below says where it came from.

<!-- capability-matrix:begin -->
| Behaviour | BB thread · Claude Code | BB thread · Codex | Claude Code headless | Codex headless | Grok Build (formerly Cursor) headless or ACP | Antigravity ACP | Generic ACP | Generic process | Sessionpipe (observed) | Agent defined in configuration |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| [Explicit whole-objective completion guard](#explicit-whole-objective-completion-guard) | yes · fixture | yes · fixture | n/a | n/a | n/a | missing · none | n/a | n/a | n/a | n/a |
| [Observe state](#observe-state) | yes · live | yes · live | yes · fixture | yes · fixture | yes · live | yes · fixture | yes · fixture | yes · fixture | yes · fixture | yes · fixture |
| [Structured error classes](#structured-error-classes) | yes · live | yes · fixture | yes · fixture | yes · live | partial · fixture | partial · fixture | partial · fixture | yes · fixture | partial · fixture | partial · fixture |
| [Refusals continue, restrictions hold](#refusals-continue-restrictions-hold) | partial · fixture | partial · fixture | yes · fixture | partial · fixture | partial · fixture | partial · fixture | partial · fixture | yes · fixture | partial · fixture | partial · fixture |
| [Stale retry-notice expiry](#stale-retry-notice-expiry) | yes · fixture | yes · fixture | n/a | n/a | n/a | missing · none | n/a | n/a | n/a | n/a |
| [Recover a failed turn: re-prompt](#recover-a-failed-turn-re-prompt) | yes · fixture | yes · fixture | yes · fixture | yes · fixture | yes · live | missing · none | yes · fixture | yes · fixture | n/a | yes · fixture |
| [Recover a failed turn: exact session resume](#recover-a-failed-turn-exact-session-resume) | n/a | n/a | yes · fixture | yes · fixture | yes · live | yes · fixture | yes · fixture | n/a | n/a | partial · fixture |
| [Recover a failed turn: retry the turn](#recover-a-failed-turn-retry-the-turn) | yes · fixture | yes · fixture | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none | n/a | missing · none |
| [Connection loss and the network check](#connection-loss-and-the-network-check) | yes · fixture | yes · fixture | yes · fixture | yes · fixture | yes · fixture | missing · none | missing · none | yes · fixture | n/a | yes · fixture |
| [Idle wake spacing](#idle-wake-spacing) | yes · fixture | yes · fixture | yes · fixture | yes · fixture | partial · fixture | partial · fixture | partial · fixture | partial · fixture | partial · fixture | yes · fixture |
| [Telling a normal turn end](#telling-a-normal-turn-end) | partial · fixture | partial · fixture | yes · fixture | yes · fixture | missing · none | yes · fixture | yes · fixture | missing · none | missing · none | partial · fixture |
| [Child-work awareness](#child-work-awareness) | yes · live | yes · fixture | n/a | n/a | n/a | missing · none | n/a | partial · fixture | partial · fixture | n/a |
| [Explicit independent-work coordinator wake](#explicit-independent-work-coordinator-wake) | yes · fixture | yes · fixture | n/a | n/a | n/a | missing · none | n/a | n/a | n/a | n/a |
| [Child failure notice and report](#child-failure-notice-and-report) | yes · fixture | yes · fixture | n/a | n/a | n/a | missing · none | n/a | n/a | n/a | n/a |
| [Lane recovery: retry a failed child's turn](#lane-recovery-retry-a-failed-childs-turn) | yes · fixture | yes · fixture | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none | n/a | missing · none |
| [Handoff away from it](#handoff-away-from-it) | yes · live | yes · fixture | yes · fixture | yes · live | partial · fixture | yes · fixture | yes · fixture | yes · fixture | n/a | yes · fixture |
| [Handoff to it](#handoff-to-it) | yes · live | yes · live | yes · live | yes · fixture | partial · fixture | yes · fixture | yes · fixture | yes · fixture | n/a | partial · fixture |
| [Switch-back](#switch-back) | yes · fixture | yes · fixture | yes · fixture | yes · fixture | partial · fixture | partial · fixture | yes · fixture | yes · fixture | n/a | yes · fixture |
| [Probes](#probes) | yes · live | yes · live | yes · live | yes · live | partial · fixture | partial · fixture | partial · fixture | yes · fixture | n/a | partial · fixture |
| [Quota readings](#quota-readings) | partial · live | partial · live | yes · live | partial · live | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none |
| [Context window reading](#context-window-reading) | yes · fixture | yes · fixture | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none | missing · none |
| [Supervision context in sends](#supervision-context-in-sends) | yes · fixture | yes · fixture | yes · fixture | yes · fixture | yes · fixture | missing · none | missing · none | yes · fixture | n/a | yes · fixture |
| [Turn usage reading](#turn-usage-reading) | missing · none | missing · none | missing · none | yes · fixture | partial · live | missing · none | missing · none | missing · none | missing · none | missing · none |
| [Handoff into a new conversation](#handoff-into-a-new-conversation) | yes · fixture | yes · live | yes · fixture | yes · fixture | partial · fixture | missing · none | yes · fixture | n/a | n/a | yes · fixture |
| [Run graph and looptender runs](#run-graph-and-looptender-runs) | yes · live | yes · fixture | yes · fixture | yes · fixture | yes · fixture | missing · none | missing · none | partial · fixture | n/a | partial · fixture |
| [Stop and owned cancellation](#stop-and-owned-cancellation) | yes · live | yes · fixture | yes · fixture | yes · fixture | yes · live | yes · fixture | yes · fixture | partial · fixture | n/a | partial · fixture |
| [Stop the lanes too](#stop-the-lanes-too) | yes · fixture | yes · fixture | n/a | n/a | n/a | missing · none | n/a | n/a | n/a | n/a |
| [Permission prompts](#permission-prompts) | yes · live | yes · live | missing · none | missing · none | partial · live | yes · fixture | yes · fixture | yes · fixture | yes · fixture | partial · fixture |

### Explicit whole-objective completion guard

Separately opt in to current goal/review-bound attestation and completed acknowledged direct-child obligations; never infer whole-objective acceptance from idle or missing workers.

- **BB thread:** yes, evidence fixture. Command-layer guard only (v0.3.0). Fresh bounded structured inventory/interaction checks, owner/target/source revalidation, reviewed historical completed absence and supervised hold-clear refusal. No new schema, automatic completion or installed/live claim. [`TestAssignmentCompletionJourneyAndHistoricalAbsence`](../cmd/looptender/assignment_completion_test.go) [`TestAssignmentCompletionPublicationRevalidation`](../cmd/looptender/assignment_completion_test.go) [assignments.md#whole-objective-completion-review](assignments.md#whole-objective-completion-review)
- **Claude Code headless:** n/a. Requires a BB primary and explicit assignment lifecycle.
- **Codex headless:** n/a. Requires a BB primary and explicit assignment lifecycle.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. Requires a BB primary and explicit assignment lifecycle.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. Requires a BB primary and explicit assignment lifecycle.
- **Generic process:** n/a. Requires a BB primary and explicit assignment lifecycle.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** n/a. Requires a BB primary and explicit assignment lifecycle.

### Observe state

Report idle, active, error or unknown from structured status, never from transcript text.

- **BB thread:** yes, evidence live. Thread status, log events and the interaction list. By provider: on Claude Code live, on Codex live. A supervised coordinator has run on a BB Codex thread for several days, as well as on BB Claude Code threads. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestObserveIdle`](../internal/adapter/bb/bb_test.go)
- **Claude Code headless:** yes, evidence fixture. The turn's process state, exit code and result object. [`TestClaudeTurnLifecycle`](../internal/adapter/runner/runner_test.go)
- **Codex headless:** yes, evidence fixture. The turn's process state, exit code and event stream. [`TestCodexTurn`](../internal/adapter/runner/runner_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence live. The turn's process state, exit code and bounded event stream. Live once in print mode, on one CLI version on macOS, and once through ACP with Grok 1.0.116 on macOS. [cursor.md#grok-live-check-1-0-116](cursor.md#grok-live-check-1-0-116) [cursor.md](cursor.md) [`TestCursorLifecycleOnThisPlatform`](../internal/adapter/runner/cursor_test.go)
- **Antigravity ACP:** yes, evidence fixture. The owned worker's phase, exit and the session/prompt reply's stopReason; the adapter conformance suite runs it against a stand-in ACP agent. [antigravity.md#detached-runner](antigravity.md#detached-runner) [`TestAntigravityRunnerKeepsTheContract`](../internal/adapter/conformance/antigravity_test.go)
- **Generic ACP:** yes, evidence fixture. The owned worker's phase, exit and the session/prompt reply's stopReason; the adapter conformance suite runs it against a stand-in stdio ACP agent. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent) [`TestGenericACPRunnerKeepsTheContract`](../internal/adapter/conformance/acp_generic_test.go)
- **Generic process:** yes, evidence fixture. The JSON the status command prints. [`TestObserveJSON`](../internal/adapter/process/process_test.go)
- **Sessionpipe (observed):** yes, evidence fixture. A tier-0 sessionpipe file sink the person adds: the session's turn, heartbeat, attention and session events, from an allowlist of types and protocol words. A line above tier 0 makes the file unreadable until it is replaced. Silence past stale_after is unknown, never idle. Titles, folders and every other field are never kept. [`TestObserveTierZeroLifecycle`](../internal/adapter/sessionpipe/sessionpipe_test.go) [`TestObserveSilenceIsUnknown`](../internal/adapter/sessionpipe/sessionpipe_test.go) [`TestObserveRefusesAboveTierZero`](../internal/adapter/sessionpipe/sessionpipe_test.go) [`TestObserveKeepsNoText`](../internal/adapter/sessionpipe/sessionpipe_test.go)
- **Agent defined in configuration:** yes, evidence fixture. The turn's process state, its exit code and the JSON fields the definition names. Output over the definition's limit is not read. [`TestDefinedAgentTurnLifecycle`](../internal/adapter/runner/definition_unix_test.go) [`TestDefinedAgentOutputBound`](../internal/adapter/runner/definition_unix_test.go)

### Structured error classes

Classify a failure as rate_limit, auth, restricted, refused, overloaded or network from structured fields. Anything else is unknown, and unknown never fails over.

- **BB thread:** yes, evidence live. From real provider error and rate-limit events. By provider: on Claude Code live, on Codex fixture. No Codex limit inside a BB thread has been seen classified by looptender. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestObserveStructuredRateLimit`](../internal/adapter/bb/bb_test.go)
- **Claude Code headless:** yes, evidence fixture. Recorded on Claude Code 2.1.337 at a weekly limit for all models with --output-format stream-json --verbose. The result had is_error true and api_error_status 429 despite subtype success. The rejected rate_limit_event supplied the reset time. Looptender requests json for turns and cannot rely on receiving that event. [`TestClaudeErrorClassification`](../internal/adapter/runner/runner_test.go) [`TestClaudeStructuredFailureOverridesExitZero`](../internal/adapter/runner/claude_result_precedence_test.go)
- **Codex headless:** yes, evidence live. Live for a usage limit, read from the app-server's structured snapshot because the event stream carries it only as prose. Other classes are fixture-only. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestCodexTurnLimitClassifiedFromAppServerNotProse`](../internal/adapter/runner/runner_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp, -32003 on session/prompt is a limit only with advertised quota or a rate-limited retry_state for that turn. Conflicting or uncertain retry evidence makes it unknown even with quota. A reset needs a future RFC 3339 data.resetsAt within 35 days. A -32000 reply to initialize, session/new, session/resume or session/prompt identifies the failed turn and holds for sign-in. A person can resume that turn once on the same route. Stand-in frames only. Print mode failures remain unknown. [cursor.md#the-acp-transport](cursor.md#the-acp-transport) [`TestGrokACPGateReadsOnlyA429AsALimit`](../internal/adapter/runner/grok_acp_test.go) [`TestGrokRunnerClassifiesOnlyARateLimit`](../internal/adapter/runner/grok_acp_test.go) [`TestGrokReadsAQuotaResetOnlyWhenItIsAFutureRFC3339Time`](../internal/adapter/runner/grok_acp_test.go) [`TestGrokAuthIdentity`](../internal/adapter/runner/grok_acp_test.go) [`TestGrokRetryEvidence`](../internal/adapter/runner/grok_acp_test.go) [`TestSignInResumeAppliesOnceToTheHeldTurn`](../internal/supervise/hostsession_test.go) [`TestCursorFailuresRemainUnknown`](../internal/adapter/runner/cursor_test.go)
- **Antigravity ACP:** partial, evidence fixture. Refused, from the ACP stopReason, and rate_limit with its reset while the session is idle, from a fresh model-free agy /usage reading (at most ten minutes old) that shows the route's model family spent; the limit is read before a prompt is sent, never from a failure. A prompt answered with ACP's Quota exceeded error (-32003) by an agent that advertised quota is rate_limit, with its reset from a future RFC 3339 data.resetsAt at most 35 days ahead, or an unknown reset; agy has not been seen sending it. Every other failed turn but a refusal is unknown: agy's -32603 carries no field that tells a usage limit from an account restriction. After a JSON-RPC error answering the prompt, one model-free agy /usage reading for the route's model family is saved with the turn and shown as evidence; it never sets a reset or hands off. ACP's Authentication required error (-32000) answering session setup or the prompt, before any permission request, is unknown with evidence unauthenticated: it tells the person to sign in, takes no usage reading and never hands off; agy 1.6.5 sent it for session/new in a signed-out stand-in run. A real limit has not been captured. [`TestAntigravityRunnerShowsSignInNeededAndNeverMoves`](../internal/adapter/runner/antigravity_limits_test.go) [antigravity.md#usage-limits](antigravity.md#usage-limits) [`TestAntigravityRunnerReadsUsageOnceAfterAPromptErrorAndNeverInfersALimit`](../internal/adapter/runner/antigravity_limits_test.go) [`TestAntigravityRunnerTakesACPQuotaExceededAsALimitWithoutAUsageRead`](../internal/adapter/runner/antigravity_limits_test.go) [`TestAntigravityUsageCheckIsBoundedAfterTheFailure`](../internal/adapter/runner/antigravity_limits_test.go) [`TestAntigravityUsageLimit`](../internal/adapter/runner/antigravity_usage_limit_test.go) [`TestAntigravityRunnerReadsUsageBeforeASendOncePerFreshWindow`](../internal/adapter/runner/antigravity_usage_limit_test.go)
- **Generic ACP:** partial, evidence fixture. From structured ACP replies only: stopReason refusal is refused; -32000 is auth; -32003 answering session/prompt is rate_limit only when initialize advertised quota (with reset read from a future RFC 3339 data.resetsAt at most 35 days ahead, else reset unknown); unadvertised -32003, -32603 and non-JSON output stay unknown. Stand-in fixtures only. [`TestGenericACPRunnerQuotaExceededRequiresCapability`](../internal/adapter/runner/acp_generic_test.go) [`TestGenericACPRunnerClassifiesErrorsAndRefusals`](../internal/adapter/runner/acp_generic_test.go)
- **Generic process:** yes, evidence fixture. From errorClass in the status JSON or the exit_codes map. [`TestObserveExitCodeMap`](../internal/adapter/process/process_test.go)
- **Sessionpipe (observed):** partial, evidence fixture. Off unless a person opts in. Tier 0 says that a turn ended in error, not why, so every error is unknown. With `sessionpipe.limits_file`, a second, separate tier-1 file sink, the harness's own class of an errored turn is looked up in a fixed table per harness: Claude Code `rate_limit` and `authentication_failed`; Codex `usage_limit_exceeded`, `server_overloaded`, `unauthorized` and `cyber_policy`. Any other class, and any other harness, stays unknown. The session's own usage windows give the reset time; without a spent window the reset is unknown. A known limit gives the wait and the reset time and stops wakes into it; the loop still has no fallbacks. The reader uses event metadata and the turn end reason to match turns. It skips tool names, paths and message text. The Claude Code path is also run against the real program; the Codex classes are fixtures only. [`TestErrorTurnHasNoClass`](../internal/adapter/sessionpipe/sessionpipe_test.go) [`TestHarnessClassTable`](../internal/adapter/sessionpipe/limits_test.go) [`TestTierOneFileGivesTheClassOfTheErroredTurn`](../internal/adapter/sessionpipe/limits_test.go) [`TestIdleSessionAtASpentWindowReadsAsAtALimit`](../internal/adapter/sessionpipe/limits_test.go) [`TestLimitsFileAboveTierOneIsNotRead`](../internal/adapter/sessionpipe/limits_test.go) [`TestObservedLimitWaitsAndDeclinedTurnsHold`](../internal/decide/observed_test.go) [sessionpipe.md#limits-from-a-tier-1-file-opt-in](sessionpipe.md#limits-from-a-tier-1-file-opt-in)
- **Agent defined in configuration:** partial, evidence fixture. With structured_errors: the codes, HTTP status field and exit codes the definition maps. Everything else, and every failure without that declaration, is unknown. [`TestDefinedAgentErrorClassification`](../internal/adapter/runner/definition_unix_test.go) [`TestDefinitionReadings`](../internal/adapter/runner/definition_test.go)

### Refusals continue, restrictions hold

Recognise, from a structured field, a provider denying permission (restricted) or a model or provider declining the turn (refused). A restriction holds for a person at once and a person's resume asks for exactly one more try. A refusal is continued in the same session with spacing that grows to 10 minutes, and after refusal.ask_after refusals in a row asks a person; until a turn finishes without a refusal, no error on that route moves the work. A restriction outranks a refusal. A restriction holds every route of its provider on the device; only a billing_error on a route that states its account holds that account alone. Neither ever causes a handoff. A refusal no structured field reports stays unknown or looks like a finished turn.

- **BB thread:** partial, evidence fixture. Restricted: a provider error with HTTP 403, a permission code or oauth_org_not_allowed, in any field, including BB's category "unauthorized" with status 403. Refused: BB's category "policy". Shapes read from BB 0.48.1's bundled providers, not captured live. A model refusal that ends a turn normally is not reported by BB in a structured form and looks idle. When the provider answers with another model after a refusal (provider/modelFallback with reason refusal), that is a timeline note only: no hold and no continue. An errored turn is named by its thread and the log position of its start, so a refused turn is counted once. [`TestObserveForbiddenIsRestricted`](../internal/adapter/bb/bb_test.go) [`TestObserveNamesTheErroredTurn`](../internal/adapter/bb/bb_test.go) [`TestObserveModelFallbackAfterARefusal`](../internal/adapter/bb/bb_test.go) [`TestObservePolicyBlockIsRefused`](../internal/adapter/bb/bb_test.go) [`TestRestrictedHoldsAndNeverMoves`](../internal/decide/restricted_test.go) [`TestRefusedContinuesWithSpacingAndNeverMoves`](../internal/decide/restricted_test.go)
- **Claude Code headless:** yes, evidence fixture. Restricted: HTTP 403 in api_error_status, or a permission code in any result field. Refused: stop_reason "refusal", which Claude Code documents for a declined turn, whether or not the result is marked as an error. Neither has been captured from the real CLI. [`TestClaudeErrorClassification`](../internal/adapter/runner/runner_test.go) [`TestRestrictedHoldsAndNeverMoves`](../internal/decide/restricted_test.go) [`TestRefusedContinuesWithSpacingAndNeverMoves`](../internal/decide/restricted_test.go)
- **Codex headless:** partial, evidence fixture. Restricted: an event carrying HTTP 403 or a permission code. Refused: the codes cyberPolicy and misalignmentPolicyViolation, or the type policy. Whether codex exec prints those codes was not captured; a failure carried only as a message is unknown or looks like a finished turn. [`TestParseCodexEventsRestricted`](../internal/adapter/runner/runner_test.go) [`TestRestrictedHoldsAndNeverMoves`](../internal/decide/restricted_test.go) [`TestRefusedContinuesWithSpacingAndNeverMoves`](../internal/decide/restricted_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp only: refused is the ACP stopReason "refusal"; a 403 is -32603 and stays unknown, so restricted is never reported. Stand-in frames only. The print transport reports neither. [`TestGrokRunnerClassifiesOnlyARateLimit`](../internal/adapter/runner/grok_acp_test.go) [`TestRefusedContinuesWithSpacingAndNeverMoves`](../internal/decide/restricted_test.go)
- **Antigravity ACP:** partial, evidence fixture. Refused: the ACP stopReason "refusal". Restricted is not reported in a structured form. Not captured from the real CLI. [`TestAntigravityACPGateRecordsRefusal`](../internal/adapter/runner/antigravity_limits_test.go) [`TestAntigravityRunnerFailuresAreNeverLimits`](../internal/adapter/runner/antigravity_runner_test.go)
- **Generic ACP:** partial, evidence fixture. Refused: the ACP stopReason "refusal" stays distinct from rate limits. Restricted is not reported in a structured form. Stand-in fixtures only. [`TestGenericACPRunnerClassifiesErrorsAndRefusals`](../internal/adapter/runner/acp_generic_test.go)
- **Generic process:** yes, evidence fixture. When the status command reports errorClass restricted or refused, or an exit code is mapped to either. [`TestObserveRestricted`](../internal/adapter/process/process_test.go) [`TestRestrictedHoldsAndNeverMoves`](../internal/decide/restricted_test.go) [`TestRefusedContinuesWithSpacingAndNeverMoves`](../internal/decide/restricted_test.go)
- **Sessionpipe (observed):** partial, evidence fixture. Only with `sessionpipe.limits_file`. A class the table maps to restricted or refused holds the loop for a person at once: the session is never woken or re-prompted for it and it is never read as a limit, whatever the usage windows say. The table has one such class today, Codex `cyber_policy`; Claude Code reports none in a turn's error class, so a declined Claude Code turn still reads as unknown or as finished. [`TestTierOneFileGivesTheClassOfTheErroredTurn`](../internal/adapter/sessionpipe/limits_test.go) [`TestObservedLimitWaitsAndDeclinedTurnsHold`](../internal/decide/observed_test.go) [sessionpipe.md#limits-from-a-tier-1-file-opt-in](sessionpipe.md#limits-from-a-tier-1-file-opt-in)
- **Agent defined in configuration:** partial, evidence fixture. A definition may map its agent's own codes or exit codes to restricted or refused, and HTTP 403 in http_status_field is restricted; either in any field wins over a limit and over a matching finished rule, and restricted wins over refused. Validation refuses a definition that maps a code looptender itself reads as a refusal or restriction to a class a loop may fail over on. What the agent does not report in a declared field stays unknown or looks like a finished turn. [`TestDefinitionDeclaredRefusalsAndRestrictions`](../internal/adapter/runner/definition_test.go) [`TestDeclinedTurnIsNotFinished`](../internal/adapter/runner/definition_test.go) [`TestCustomDefinitionCannotRelabelARefusalAsALimit`](../internal/config/custom_test.go)

### Stale retry-notice expiry

Stop honouring a provider's "retrying" notice when nothing fresh stands behind it.

- **BB thread:** yes, evidence live. The age-based expiry is running on one live loop. Dropping a fresh notice at once when BB's retry plugin has declined the failure and has nothing pending is fixture-tested only. By provider: on Claude Code fixture, on Codex fixture. The provider of the one live loop is not recorded, so neither provider column claims it. [operations.md#bb-retry-and-stall-handling](operations.md#bb-retry-and-stall-handling) [`TestStaleRetryNoticeOnErroredThreadExpires`](../internal/adapter/bb/stale_retry_test.go) [`TestDeclinedRetryNoticeIsDroppedAtOnce`](../internal/adapter/bb/retry_plugin_test.go)
- **Claude Code headless:** n/a. A headless turn is one process that is running, finished or gone. The CLI retries inside that process and reports no retry notice that could go stale.
- **Codex headless:** n/a. A headless turn is one process that is running, finished or gone. The CLI retries inside that process and reports no retry notice that could go stale.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. A headless turn is one process that is running, finished or gone. The CLI retries inside that process and reports no retry notice that could go stale.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. A headless ACP turn is one detached worker exchange; it reports no retry notice that could go stale.
- **Generic process:** n/a. The status contract has no retry notice.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** n/a. A turn is one process that is running, finished or gone, as for the built-in headless agents.

### Recover a failed turn: re-prompt

After an error, send the task prompt again, with backoff, up to errors.max_reprompts, then ask for a person.

- **BB thread:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. A real retry exhaustion and explicit resume were observed once. [`TestErrorRepromptsThenAwaitsUser`](../internal/supervise/supervise_test.go) [integrations.md#agent-providers](integrations.md#agent-providers)
- **Claude Code headless:** yes, evidence fixture. Run end to end with a stand-in CLI. [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Codex headless:** yes, evidence fixture. Run end to end with a stand-in CLI. [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence live. A failed turn is re-prompted in its verified session. Live once after a usage-limit failure and after a stop; connection loss is fixture-only (including stand-in any-duration outage recovery). [cursor.md](cursor.md) [`TestCursorRecoversInitializedSessionAfterWrapperCrash`](../internal/adapter/runner/cursor_recovery_test.go) [`TestCursorConnectionLossKeepsSessionAndStaysUnknown`](../internal/adapter/runner/cursor_test.go) [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestErrorRepromptsThenAwaitsUser`](../internal/supervise/supervise_test.go)
- **Generic process:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestErrorRepromptsThenAwaitsUser`](../internal/supervise/supervise_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. An errored session is recorded and never re-prompted. [`TestObservedTargetIsNeverWoken`](../internal/decide/observed_test.go)
- **Agent defined in configuration:** yes, evidence fixture. Run end to end with a stand-in agent. [`TestDefinedAgentJourney`](../internal/scenario/defined_agent_test.go)

### Recover a failed turn: exact session resume

Continue the same conversation by its saved identifier, never "the most recent".

- **BB thread:** n/a. The configured thread is the conversation; every message goes to that thread ID.
- **Claude Code headless:** yes, evidence fixture. --resume with the saved session ID. Holds a finished or crashed attempt with no usable identity (v0.3.0); explicit session reset permits one fresh attempt and preserves supervision holds. [`TestClaudeTurnLifecycle`](../internal/adapter/runner/runner_test.go) [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Codex headless:** yes, evidence fixture. exec resume with the saved thread ID. Holds a finished or crashed attempt with no usable identity (v0.3.0); explicit session reset permits one fresh attempt and preserves supervision holds. [`TestCodexResumeArgs`](../internal/adapter/runner/runner_test.go) [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence live. --resume with the saved session ID, live once across three turns; verified end to end across stand-in outages too. A new conversation is refused when the previous turn's identity is unverified, unless that turn exited 1 having written nothing on a CLI version whose start order is verified. With cursor.transport acp, session/resume with the saved ACP session ID, live once with Grok 1.0.116 on macOS, only under the GROK_HOME it was started under; under another the loop holds as session lost (fixture only). [cursor.md#grok-live-check-1-0-116](cursor.md#grok-live-check-1-0-116) [`TestGrokSessionIsBoundToTheGrokHomeItWasCreatedUnder`](../internal/adapter/runner/grok_acp_test.go) [cursor.md](cursor.md) [`TestCursorSessionSafety`](../internal/adapter/runner/cursor_test.go) [`TestCursorFreshStartNeedsExactShapeAndVerifiedVersion`](../internal/adapter/runner/cursor_test.go) [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go)
- **Antigravity ACP:** yes, evidence fixture. session/resume with the saved ACP session ID; never session/new in its place. A resume answered with an error is followed by one session/load, and only -32002 answering it holds as a lost session; any other error but -32000 answering it is shown as evidence that the saved conversation could not be opened and stays unknown; session reset forgets the saved conversation so the next turn starts a new one. The adapter conformance suite checks resume after a restart against a stand-in. [`TestAntigravityRunnerHoldsALostConversationAndNeverStartsAnother`](../internal/adapter/runner/antigravity_limits_test.go) [`TestAntigravityResetStartsANewConversationOnTheNextSend`](../internal/adapter/runner/antigravity_reset_test.go) [antigravity.md#detached-runner](antigravity.md#detached-runner) [`TestAntigravityRunnerKeepsTheContract`](../internal/adapter/conformance/antigravity_test.go)
- **Generic ACP:** yes, evidence fixture. session/resume with the saved ACP session ID across restarts, or session/load with the same ID when the agent advertises loadSession and not session/resume; -32002 (session discarded/not found) from either reports SessionLost and holds for a person instead of falling back to session/new; session reset forgets the saved session so the next turn starts a new one. An agent that advertises neither is refused before a session opens. Stand-in fixtures only. [`TestGenericACPRunnerSessionNewThenResumeAcrossRestart`](../internal/adapter/runner/acp_generic_test.go) [`TestGenericACPRunnerDiscardedSessionFailsClosed`](../internal/adapter/runner/acp_generic_test.go) [`TestGenericACPRunnerLoadsSavedSessionWhenResumeIsNotAdvertised`](../internal/adapter/runner/acp_load_test.go) [`TestGenericACPRunnerLoadOfDiscardedSessionFailsClosed`](../internal/adapter/runner/acp_load_test.go) [`TestGenericACPRunnerKeepsTheContract`](../internal/adapter/conformance/acp_generic_test.go)
- **Generic process:** n/a. The resume command owns session identity.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** partial, evidence fixture. With exact_resume: the resume command with the saved session identifier, read from a declared field or file. An unusable saved identifier, or (since v0.3.0) a finished/crashed attempt with no identifier, holds the loop for a person; no new conversation is started in its place until someone runs looptender session reset. Without exact_resume every turn starts a new session. [`TestDefinedAgentTurnLifecycle`](../internal/adapter/runner/definition_unix_test.go) [`TestDefinedAgentLostSessionHoldsInsteadOfStartingAnother`](../internal/adapter/runner/definition_unix_test.go) [`TestDefinitionSessionFile`](../internal/adapter/runner/definition_test.go)

### Recover a failed turn: retry the turn

Ask the provider to retry the failed turn itself, instead of sending a new prompt.

- **BB thread:** yes, evidence fixture. A re-prompt of a thread in a network, overloaded or unknown error runs `bb thread retry`, which re-submits the failed turn by reference with no new prompt, under the re-prompt cap, backoff and send allowance. The prompt is sent only when BB reports no failed turn or has no such command. No live thread has been retried by looptender. [`TestRetryFailedTurnReadsOnlyTheStructuredResult`](../internal/adapter/bb/turn_retry_test.go) [`TestFailedTurnIsRetriedByReferenceNotPromptedAgain`](../internal/supervise/turnretry_test.go) [`TestTurnRetryAfterAnOutageOfAnyLength`](../internal/supervise/turnretry_test.go) [`TestTickRetriesAFailedBBTurnByReference`](../cmd/looptender/turn_retry_test.go) [operations.md#recovering-a-failed-bb-turn-by-retry](operations.md#recovering-a-failed-bb-turn-by-retry)
- **Claude Code headless:** missing, evidence none. A re-prompt is always a new turn in the resumed session.
- **Codex headless:** missing, evidence none. A re-prompt is always a new turn in the resumed session.
- **Grok Build (formerly Cursor) headless or ACP:** missing, evidence none. A re-prompt is always a new turn in the resumed session.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. A re-prompt is always a new turn in the resumed session.
- **Generic process:** missing, evidence none. The contract has a resume command only.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** missing, evidence none. A re-prompt is always a new turn.

### Connection loss and the network check

Tell an outage from a provider failure, wait it out without spending re-prompts or probes, and act on the first check after it returns.

- **BB thread:** yes, evidence fixture. The supervisor checks connectivity before an idle wake, re-prompt, handoff, hold for an errored thread or probe, and waits while it fails. Run for outages of 20 minutes to 3 weeks with a stand-in bb. A turn whose log (Turn) shows it silent since before an outage or a sleep has the nudges due to it held back, not sent; a log that cannot be read (TurnUnknown) changes nothing. [`TestOfflineForAnyLengthThenRecoversOnce`](../internal/supervise/offline_scenario_unix_test.go) [`TestHungTurnActsAsTheStallRuleExceptForTheNudges`](../internal/supervise/hungturn_vs_main_test.go) [operations.md#network-outages](operations.md#network-outages) [operations.md#a-turn-that-hung-through-an-outage](operations.md#a-turn-that-hung-through-an-outage)
- **Claude Code headless:** yes, evidence fixture. As for BB. A turn already running when the network drops is lost; nothing else is spent, and no hold is raised. Run end to end with a stand-in CLI. [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go) [`TestScenarioHeadlessIdleOutage`](../internal/scenario/headless_outage_test.go) [operations.md#network-outages](operations.md#network-outages)
- **Codex headless:** yes, evidence fixture. As for Claude Code. [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go) [operations.md#network-outages](operations.md#network-outages)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence fixture. As for Claude Code and Codex, with connection/reconnecting records and no provider probe: a turn already running when the network drops is lost, nothing else is spent, and no hold is raised. Run end to end with a stand-in CLI (`agent`). No live outage has been observed. [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go) [`TestOutageDoesNotSpendRepromptsOrProbes`](../internal/supervise/network_test.go) [operations.md#network-outages](operations.md#network-outages)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestOutageDoesNotSpendRepromptsOrProbes`](../internal/supervise/network_test.go) [operations.md#network-outages](operations.md#network-outages)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** yes, evidence fixture. As for the built-in headless agents. A turn already running when the network drops is lost; nothing else is sent and no hold is raised until the network returns. Run end to end with a stand-in agent. [`TestDefinedAgentOutage`](../internal/scenario/defined_agent_test.go) [operations.md#network-outages](operations.md#network-outages)

### Idle wake spacing

With `progress.idle_spacing`, space idle wakes after which no change looptender watches was seen (files Git does not track yet are not counted), from structured facts only, and with `hold_after` hold in place of a wake only when the comparison is complete. A changed fact (a hold released, a goal revision, a lane result, Git progress, a resume, another turn) wakes at the next check; an error, a limit, stop and pause follow their own rules first.

- **BB thread:** yes, evidence fixture. The turn fact is BB's count of turn requests and starts: the wake's own turn is expected, and any other turn, such as a person's message, starts the count over. The wake goes to the same thread. With `prompt_goal_on_change` the goal is one line; the wake policy and task are sent in full. [`TestIdleSpacingSpacesUnchangedIdleWakes`](../cmd/looptender/idle_spacing_test.go) [`TestIdleSpacingHoldAfterHoldsAndResumeWakes`](../cmd/looptender/idle_spacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Claude Code headless:** yes, evidence fixture. The turn fact is the runner's record of its last turn. A turn that finished with exit code 0 leaves the session idle; the turn the wake started is expected, and any other turn starts the count over, so `hold_after` can hold. Each wake resumes the exact saved session. With `prompt_goal_on_change` the goal is one line; the wake policy and task are sent in full. Run with a stand-in CLI over a simulated idle day at the default 5-minute check interval. [`TestScenarioHeadlessIdleDay`](../internal/scenario/headless_idle_day_test.go) [`TestScenarioHeadlessIdleSpacingMustWake`](../internal/scenario/headless_idle_day_test.go) [`TestIdleSpacingInputFactsFromTheRunnersLastTurn`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Codex headless:** yes, evidence fixture. As for Claude Code. [`TestScenarioHeadlessIdleDay`](../internal/scenario/headless_idle_day_test.go) [`TestScenarioHeadlessIdleSpacingMustWake`](../internal/scenario/headless_idle_day_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. Spaced by the same rule, but the adapter reports no turn fact, so the comparison is incomplete: `hold_after` never holds, and a turn started by another kind of wake is not seen. Each wake resumes the saved session. [`TestHeadlessIdleSpacingKeepsTheMustWakeCases`](../internal/decide/idle_spacing_test.go) [`TestIdleSpacingFactsWithoutATurnFactAreIncomplete`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Antigravity ACP:** partial, evidence fixture. Spaced by the same rule, but the adapter reports no turn fact, so the comparison is incomplete: `hold_after` never holds, and a turn started by another kind of wake is not seen. Each wake resumes the saved ACP session. [`TestHeadlessIdleSpacingKeepsTheMustWakeCases`](../internal/decide/idle_spacing_test.go) [`TestIdleSpacingFactsWithoutATurnFactAreIncomplete`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Generic ACP:** partial, evidence fixture. Spaced by the same rule, but the adapter reports no turn fact, so the comparison is incomplete: `hold_after` never holds, and a turn started by another kind of wake is not seen. Each wake resumes the saved ACP session. [`TestHeadlessIdleSpacingKeepsTheMustWakeCases`](../internal/decide/idle_spacing_test.go) [`TestIdleSpacingFactsWithoutATurnFactAreIncomplete`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Generic process:** partial, evidence fixture. Spaced by the same rule, but the adapter reports no turn fact, so the comparison is incomplete: `hold_after` never holds, and a turn started by another kind of wake is not seen. The resume command owns the session. [`TestHeadlessIdleSpacingKeepsTheMustWakeCases`](../internal/decide/idle_spacing_test.go) [`TestIdleSpacingFactsWithoutATurnFactAreIncomplete`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Sessionpipe (observed):** partial, evidence fixture. Only with `sessionpipe.send: wake_only`: idle wakes are spaced by the same rule and never held, because `hold_after` is set aside for an observed session. [`TestObservedWakeIsSpacedButNeverHeld`](../internal/decide/idle_spacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)
- **Agent defined in configuration:** yes, evidence fixture. The same runner record as Claude Code and Codex. A wake resumes the saved session only when the definition declares exact resume; otherwise each wake starts a new conversation. [`TestIdleSpacingInputFactsFromTheRunnersLastTurn`](../internal/supervise/idlespacing_test.go) [configuration.md#spacing-idle-wakes-that-changed-nothing](configuration.md#spacing-idle-wakes-that-changed-nothing)

### Telling a normal turn end

Say from a structured record that a turn ended normally, and not by a refusal, an interruption or a limit. Only this brings the [away line](away-mode.md#what-agents-are-told) back after a refusal, policy block or restriction. Where an adapter cannot tell, the line waits until a person resumes the loop or a new away state starts. An adapter that declares nothing cannot tell.

- **BB thread:** partial, evidence fixture. Only on a Codex thread: `turn/completed` with status `completed`. In recorded threads a turn a person stopped read as `interrupted` and a policy block as `failed`. A Claude Code thread also records a person's stop as `interrupted`, but how it records a refusal was not seen, and some turns that carried a provider error read as completed, so it cannot tell. A thread on an ACP provider records a refusal as completed, so it cannot tell either. [`TestOnlyACodexTurnReportedCompletedCountsAsANormalEnd`](../internal/adapter/bb/turnend_test.go)
- **Claude Code headless:** yes, evidence fixture. The result's `subtype` is `success`, `is_error` is false, no API error is set, `stop_reason` is `end_turn`, `terminal_reason` is `completed` or absent, and the exit code is 0. Any other value is not a normal end. [`TestOnlyAPlainClaudeSuccessIsANormalEnd`](../internal/adapter/runner/turn_end_test.go)
- **Codex headless:** yes, evidence fixture. `turn.completed` with no `turn.failed` after it, no refusal or restriction code, and exit code 0. [`TestOnlyACompletedCodexTurnIsANormalEnd`](../internal/adapter/runner/turn_end_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** missing, evidence none. The CLI's success event does not say whether the turn was refused. Grok Build over ACP uses the Antigravity runner and does tell.
- **Antigravity ACP:** yes, evidence fixture. The ACP stop reason is `end_turn`, nothing waits for a person, and the exit code is 0. [`TestAntigravityRunnerTwoTurnsResumeExactlyOnThisPlatform`](../internal/adapter/runner/antigravity_runner_test.go)
- **Generic ACP:** yes, evidence fixture. The ACP stopReason is `end_turn`, nothing waits for a person, and the exit code is 0; LastTurnEndedAt reports the worker's finish time. [`TestGenericACPRunnerTurnEndReader`](../internal/adapter/runner/acp_generic_test.go)
- **Generic process:** missing, evidence none. The status JSON does not say how a turn ended.
- **Sessionpipe (observed):** missing, evidence none. Tier 0 gives no reason beyond stop, interrupt and error, so a refused turn can read as stopped.
- **Agent defined in configuration:** partial, evidence fixture. The person's own `finished` rule decides. When it reads a field of the result, a turn that matches it ended normally; a rule on exit codes alone cannot tell. [`TestACustomAgentTellsOnlyWhenItsFinishedRuleReadsAField`](../internal/adapter/runner/turn_end_test.go)

### Child-work awareness

Normally hold a parent that is not in error while conversations it started are still working, and say which. A parent in error is recovered regardless.

- **BB thread:** yes, evidence live. Direct child threads are listed and verified on each check. By provider: on Claude Code live, on Codex fixture. BB listed 50 lanes under the new Codex parent. That list does not show whether a check withheld a wake while a lane was working. [run-discovery.md#live-check-waiting-on](run-discovery.md#live-check-waiting-on) [`TestObserveActiveChildSuppressesParentUntilFinished`](../internal/adapter/bb/children_test.go)
- **Claude Code headless:** n/a. A headless turn has no child conversations outside its own process. Subagents the CLI starts live and end inside the turn.
- **Codex headless:** n/a. A headless turn has no child conversations outside its own process. Subagents the CLI starts live and end inside the turn.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. A headless turn has no child conversations outside its own process. Subagents the CLI starts live and end inside the turn.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. A headless ACP turn has no child conversations outside its own process.
- **Generic process:** partial, evidence fixture. A background count in the status JSON holds the loop. No child identities are reported. [`TestObserveJSON`](../internal/adapter/process/process_test.go)
- **Sessionpipe (observed):** partial, evidence fixture. The count of background work a turn's end reports. With `sessionpipe.children: observed` (v0.7.0), also a count of the sessions in the same tier-0 file that name the observed session as `parent_id` or `delegated_by`: one that is working keeps an opted-in loop from being woken, and one that went silent or an overfull set reads as unverified. Their ids are kept only as digests; none is ever woken, stopped, messaged or adopted as a lane. Claude Code and Codex subagents are tier-1 events inside the parent session and are not read. [`TestObserveTierZeroLifecycle`](../internal/adapter/sessionpipe/sessionpipe_test.go) [`TestObservedChildrenCountAsChildWork`](../internal/adapter/sessionpipe/children_test.go) [`TestChildrenAreNotReadWithoutTheKey`](../internal/adapter/sessionpipe/children_test.go) [sessionpipe.md#observed-children](sessionpipe.md#observed-children)
- **Agent defined in configuration:** n/a. A definition cannot declare work that outlives a turn, so none is assumed.

### Explicit independent-work coordinator wake

Permit one existing coordinator wake alongside healthy busy direct children, only for explicitly declared independent assignments with current typed idle evidence.

- **BB thread:** yes, evidence fixture. Separate assignment_coordination opt-in. Exact revision-bound readiness, complete current direct-child evidence and one bounded optional revalidation; existing holds, cadence and send allowances retain precedence. Durable pre-delivery attempt consumption prevents automatic replay; no child dispatch, self-resume, authenticated handoff or mandatory turn-end hook. No installed/live acceptance. [`TestAssignmentSchedulingFullJourney`](../cmd/looptender/assignment_scheduling_test.go) [`TestAssignmentObservationTimeCountsTowardGrantAge`](../internal/supervise/assignment_age_test.go) [assignments.md](assignments.md)
- **Claude Code headless:** n/a. This BB direct-child assignment contract is not supported by this adapter.
- **Codex headless:** n/a. This BB direct-child assignment contract is not supported by this adapter.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. This BB direct-child assignment contract is not supported by this adapter.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. This BB direct-child assignment contract is not supported by this adapter.
- **Generic process:** n/a. This BB direct-child assignment contract is not supported by this adapter.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** n/a. This BB direct-child assignment contract is not supported by this adapter.

### Child failure notice and report

Tell the parent conversation, and optionally the owner, when a child fails.

- **BB thread:** yes, evidence fixture. Running on one live loop; a notice has not been captured there. [`TestChildWorkListsErroredChildren`](../internal/adapter/bb/children_test.go) [operations.md](operations.md)
- **Claude Code headless:** n/a. No child conversations.
- **Codex headless:** n/a. No child conversations.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. No child conversations.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. No child conversations.
- **Generic process:** n/a. No child identities are reported.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** n/a. No child conversations.

### Lane recovery: retry a failed child's turn

Ask the provider to retry the failed turn of a lane (a direct child conversation) that was seen working and then failed with a connection, overload or unknown error.

- **BB thread:** yes, evidence fixture. Opt-in with `bb.children.retry_errored`, off by default. Runs `bb thread retry` on the lane, by reference and with no message, at most 5 lanes a check, 3 attempts a lane 10 minutes apart and 20 retries a failure (all configurable). To tell what failed, the typed fields of the lane's event log are read (event type, error category and codes, will-retry flag); message text is never decoded or stored. Lane recovery never messages, stops, creates or moves a lane (only an explicit `stop --lanes` stops one), leaves another loop's lane alone, and one waiting on a person, rate limited or needing a login is left alone. No live lane has been retried by looptender. The only other read of a lane's log is the separate opt-in `bb.children.record_models` (v0.4.0, fixture-tested): two typed fields of each lane's first turn request, for the count of lanes by model in `status`; it acts on no lane. [`TestInspectLaneEstablishesEachFact`](../internal/adapter/bb/lanes_test.go) [`TestLaneMessageTextIsNeverDecodedOrStored`](../internal/adapter/bb/lanes_test.go) [`TestLaneRetriesAreBoundedPerCheckPerLaneAndReportedOnce`](../internal/supervise/lanes_test.go) [`TestLanesWaitOutAnOutageOfAnyLength`](../internal/supervise/lanes_test.go) [`TestEndToEndFailedLaneIsRetriedByReferenceWhenOptedIn`](../cmd/looptender/lane_recovery_test.go) [`TestScenarioOutage`](../internal/scenario/outage_test.go) [`TestReadLaneModel`](../internal/adapter/bb/lanemodel_test.go) [operations.md#lane-recovery](operations.md#lane-recovery) [operations.md#what-lanes-were-started-with](operations.md#what-lanes-were-started-with)
- **Claude Code headless:** missing, evidence none. No child conversations to recover.
- **Codex headless:** missing, evidence none. No child conversations to recover.
- **Grok Build (formerly Cursor) headless or ACP:** missing, evidence none. No child conversations to recover.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. No child conversations to recover.
- **Generic process:** missing, evidence none. No child identities are reported.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** missing, evidence none. A defined agent reports no child conversations to recover.

### Handoff away from it

When it is the active target and hits a configured error class, move the loop to a confirmed fallback.

- **BB thread:** yes, evidence live. A rate-limited primary handed off on a live loop. By provider: on Claude Code live, on Codex fixture. No handoff away from a BB Codex thread has been seen. [run-discovery.md#live-check](run-discovery.md#live-check) [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)
- **Claude Code headless:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)
- **Codex headless:** yes, evidence live. Live once on macOS: a weekly usage limit that was already reached before the loop's first turn moved it to Claude Code. A limit met during work has not been seen. [live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25](live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25) [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp, a confirmed limit without a reset time hands off to a confirmed fallback. With none the loop gets one re-prompt and then holds for a person. Uncertain or conflicting retry evidence prevents handoff even with advertised quota. A sign-in request holds on the same route. The print transport refuses fallbacks. A real limit has not been captured. [cursor.md#the-acp-transport](cursor.md#the-acp-transport) [`TestALimitWithNoResetTimeHandsOffToAConfirmedFallback`](../internal/supervise/unknown_reset_test.go) [`TestCursorLoopsTakeFallbacksOnlyThroughACP`](../internal/config/cursor_test.go)
- **Antigravity ACP:** yes, evidence fixture. From the usage reading, before a send: an idle Antigravity route whose fresh model-free /usage reading shows its model family spent is a rate_limit, so it waits for a near reset or hands off. A failed turn hands off only when ACP's Quota exceeded error (-32003) answered the prompt from an agent that advertised quota; any other failed turn never hands off, whatever the reading, so a limit reached mid-turn without -32003 holds once before the next reading. A stand-in ACP agent was used; a real spent window has not been captured. [antigravity.md#usage-limits](antigravity.md#usage-limits) [`TestAntigravityPrimaryAtASpentWindowBeforeASend`](../internal/supervise/antigravity_runner_test.go) [`TestAntigravityFailedTurnAtASpentWindowDoesNotHandOff`](../internal/supervise/antigravity_runner_test.go) [`TestAntigravityQuotaExceededTurnHandsOffToAConfirmedFallback`](../internal/supervise/antigravity_runner_test.go) [`TestAntigravityPrivateMinus32003WithoutQuotaDoesNotHandOff`](../internal/supervise/antigravity_runner_test.go) [`TestAntigravityPrimaryWithRoomDoesNotHandOff`](../internal/supervise/antigravity_runner_test.go)
- **Generic ACP:** yes, evidence fixture. Hands off to a confirmed fallback when a turn fails with capability-gated ACP Quota exceeded (-32003); unadvertised -32003, -32000 auth errors and refusals never hand off. Stand-in fixtures only. [`TestACPPrimaryQuotaExceededHandoffAndModelFreeSwitchBack`](../internal/supervise/acp_fallback_test.go) [`TestACPUnadvertisedQuotaAndAuthErrorsNeverHandOffOrProbeHealthy`](../internal/supervise/acp_fallback_test.go)
- **Generic process:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. Configuration refuses fallbacks, routes, switch-back and timing for it. [`TestSessionpipeTargetIsStandaloneAndPromptless`](../internal/config/sessionpipe_test.go)
- **Agent defined in configuration:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)

### Handoff to it

Be a fallback candidate that takes the work over after an exact probe.

- **BB thread:** yes, evidence live. An existing thread, with an optional model switch before the brief, or a new thread when configured. By provider: on Claude Code live, on Codex live. Codex took over in a new thread at a Claude Code weekly limit. Taking over in an existing Codex thread remains unverified. [run-discovery.md#live-check](run-discovery.md#live-check) [live-account-journey.md#bb-handoff-to-codex-2027-01-01](live-account-journey.md#bb-handoff-to-codex-2027-01-01) [`TestSendStopActivate`](../internal/adapter/bb/bb_test.go)
- **Claude Code headless:** yes, evidence live. Live once on macOS: it took over from Codex at a usage limit and ran two turns. Guided setup creates it; that path was run only against stand-in CLIs. [live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25](live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25) [fallbacks.md](fallbacks.md)
- **Codex headless:** yes, evidence fixture. Guided setup creates it; run only against stand-in CLIs. [fallbacks.md](fallbacks.md)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp only, with its own GROK_HOME for another account; confirmed by the model-free grok probe. Guided fallbacks add writes it. Run only against stand-in agents. [cursor.md#the-acp-transport](cursor.md#the-acp-transport) [`TestFallbacksAddWritesAGrokBuildFallback`](../cmd/looptender/fallbacks_add_grok_test.go) [`TestCursorFallbacksNeedTheACPTransport`](../internal/config/cursor_test.go) [`TestGrokProbeIsModelFree`](../internal/probe/grok_test.go)
- **Antigravity ACP:** yes, evidence fixture. Written by hand with antigravity.model and the antigravity probe; the first handoff brief starts a new ACP conversation, and a later handoff to the same candidate resumes it. Guided setup does not create it. Run only against a stand-in ACP agent. [fallbacks.md#candidates](fallbacks.md#candidates) [`TestAntigravityCandidateTakesOverInANewConversation`](../internal/supervise/antigravity_runner_test.go)
- **Generic ACP:** yes, evidence fixture. Takes over in a new ACP conversation on the first handoff and resumes the saved session on a subsequent handoff; probed with the model-free acp probe. Stand-in fixtures only. [`TestACPCandidateTakesOverAndResumesOnSubsequentHandoff`](../internal/supervise/acp_fallback_test.go)
- **Generic process:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestHandoffToFirstCandidatePassingExactProbe`](../internal/supervise/supervise_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. Configuration refuses fallbacks, routes, switch-back and timing for it. [`TestSessionpipeTargetIsStandaloneAndPromptless`](../internal/config/sessionpipe_test.go)
- **Agent defined in configuration:** partial, evidence fixture. With a probe in the definition, or a command probe. Guided setup does not create it; the candidate is written by hand. [`TestCustomAgentDefinition`](../internal/config/custom_test.go) [configuration.md#an-agent-defined-in-configuration](configuration.md#an-agent-defined-in-configuration)

### Switch-back

Return to the primary once its limit has lifted, when enabled.

- **BB thread:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go)
- **Claude Code headless:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go)
- **Codex headless:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. With cursor.transport acp only; the primary is probed with the model-free grok probe, which cannot see whether the limit has lifted. A supervisor tick switched back to a stand-in Grok Build primary after the grok probe. [`TestSwitchBackToAGrokBuildPrimaryProbesItWithGrok`](../internal/supervise/grok_candidate_test.go) [`TestGrokProbeIsModelFree`](../internal/probe/grok_test.go)
- **Antigravity ACP:** partial, evidence fixture. Configuration accepts it and the primary is probed with the model-free antigravity probe, but no test switches back to an Antigravity primary, resumes its saved conversation or meets its deferred hold; an Antigravity primary leaves on its own only at a spent usage reading or ACP's Quota exceeded error (-32003). [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go) [`TestAntigravityProbeIsModelFree`](../internal/probe/antigravity_test.go)
- **Generic ACP:** yes, evidence fixture. Uses the model-free acp probe (initialize, auth/status only when agentCapabilities.auth.status is advertised, and quota/status when advertised) to stay on fallback while quota is exhausted and switch back once headroom returns. Stand-in fixtures only. [`TestACPPrimaryQuotaExceededHandoffAndModelFreeSwitchBack`](../internal/supervise/acp_fallback_test.go)
- **Generic process:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. Configuration refuses fallbacks, routes, switch-back and timing for it. [`TestSessionpipeTargetIsStandaloneAndPromptless`](../internal/config/sessionpipe_test.go)
- **Agent defined in configuration:** yes, evidence fixture. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestSwitchBackAfterThePrimaryResets`](../internal/supervise/supervise_test.go)

### Probes

Check a candidate's account and model with a small real request before relying on it.

- **BB thread:** yes, evidence live. A BB candidate is probed through its provider's CLI (Claude Code or Codex), not through BB. By provider: on Claude Code live, on Codex live. A BB candidate is probed through its provider's CLI; the Claude Code and Codex probes have both run live. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestClaudeProbe`](../internal/probe/probe_test.go)
- **Claude Code headless:** yes, evidence live. One real healthy probe. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestClaudeProbe`](../internal/probe/probe_test.go)
- **Codex headless:** yes, evidence live. A real probe, and a real probe on a limited account. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestCodexProbe`](../internal/probe/probe_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp only, and model-free: grok agent --no-leader stdio, initialize only (never authenticate), and the model in the initialize model list. No session is opened and no request reaches a model, so it proves neither that the model answers nor that a limit has lifted. Run only against stand-in agents. [cursor.md#the-acp-transport](cursor.md#the-acp-transport) [`TestGrokProbeIsModelFree`](../internal/probe/grok_test.go) [`TestGrokProbeSendsNoSessionOrPrompt`](../internal/adapter/runner/grok_probe_test.go)
- **Antigravity ACP:** partial, evidence fixture. Model-free, so it sends no request to the model: agy login --status, the model in agy models, and room in the model family's /usage windows. It does not prove the model answers. Run only against stand-in CLIs. [fallbacks.md#probes](fallbacks.md#probes) [`TestAntigravityProbeIsModelFree`](../internal/probe/antigravity_test.go)
- **Generic ACP:** partial, evidence fixture. Model-free (probe.kind: acp): runs initialize, auth/status only when agentCapabilities.auth.status is advertised, and quota/status when agentCapabilities.quota is advertised; never opens a session or sends a prompt. Fails closed as unknown when the agent advertises neither session/resume nor loadSession, when quota is not advertised or when no meters are reported. Stand-in fixtures only. [fallbacks.md#probes](fallbacks.md#probes) [`TestACPProbeIsModelFreeAndClassifiesStructuredReplies`](../internal/probe/acp_test.go)
- **Generic process:** yes, evidence fixture. A command probe. [`TestCommandProbe`](../internal/probe/probe_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. Configuration refuses fallbacks, routes, switch-back and timing for it. [`TestSessionpipeTargetIsStandaloneAndPromptless`](../internal/config/sessionpipe_test.go)
- **Agent defined in configuration:** partial, evidence fixture. With a probe in the definition: one small request with the prompt passed as a turn's is, judged by the finished and error rules. [`TestCustomProbe`](../internal/probe/custom_test.go)

### Quota readings

Record how much of a usage window is used, from structured fields a probe already returns.

- **BB thread:** partial, evidence live. Readings come from the candidate's provider probe. BB's own rate-limit events supply reset times only. By provider: on Claude Code live, on Codex live. Readings come from each provider's probe; both have been recorded live. [fallbacks.md](fallbacks.md) [integrations.md#agent-providers](integrations.md#agent-providers)
- **Claude Code headless:** yes, evidence live. One real manual probe recorded a reading. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestClaudeProbeJudgesStreamAndPlainOutputAlike`](../internal/probe/probe_test.go)
- **Codex headless:** partial, evidence live. Structured usage is collected after successful probes and unknown failures, without another model call. Successful-probe collection is fixture-tested; the failed-probe limit lookup has live evidence. [`TestCodexProbeRecordsUsageFromSuccessfulAndUnknownProbes`](../internal/probe/probe_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** missing, evidence none. No probe contract.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** missing, evidence none. A command probe reports health only.
- **Sessionpipe (observed):** missing, evidence none. No usage reading is recorded. sessionpipe reports usage windows only at tier 1; with `sessionpipe.limits_file` the session's own windows are read only to tell that a window is spent and when it resets. [sessionpipe.md#limits-from-a-tier-1-file-opt-in](sessionpipe.md#limits-from-a-tier-1-file-opt-in)
- **Agent defined in configuration:** missing, evidence none. No usage reading is taken. A limit lookup, when defined, only says whether an unclassified failure is a usage limit and when it resets. [`TestDefinedAgentLimitLookup`](../internal/adapter/runner/definition_unix_test.go)

### Context window reading

Record how much of the model's context window the supervised conversation uses, for status only. No decision, send, allowance or hold reads it.

- **BB thread:** yes, evidence fixture. `bb thread context <thread> --json` for the supervised thread only, never a lane: used tokens, the window and BB's estimated flag. Read after a check's wake, re-prompt or nudge, or when it first sees a turn ended, within what is left of the check's budget, and once by `init` on an existing thread for a context import's cost estimate; anything malformed, slow or missing (older bb) is unavailable. The shape was seen on one bb build; the parser runs against fixtures only. [`TestReadContextAcceptsOnlyTheKnownShape`](../internal/adapter/bb/context_test.go) [`TestContextReadingChangesNoDecision`](../internal/supervise/context_test.go) [operations.md#context-window-reading](operations.md#context-window-reading)
- **Claude Code headless:** missing, evidence none. Unavailable: no reading is taken.
- **Codex headless:** missing, evidence none. Unavailable. The per-turn token counts in the event stream are recorded as turn usage, which is not a context window size.
- **Grok Build (formerly Cursor) headless or ACP:** missing, evidence none. Unavailable: no reading is taken.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** missing, evidence none. Unavailable: no reading is taken.
- **Sessionpipe (observed):** missing, evidence none. sessionpipe reports no context window size.
- **Agent defined in configuration:** missing, evidence none. Unavailable: a definition declares no context window reading.

### Supervision context in sends

With `loop.prompt_context` (off by default), append the loop's supervision context, as `context` shows it, to wakes, nudges, re-prompts and handoff briefs: on the first send after the key is turned on, after a control save (enable, resume, a change of owner), with every handoff and switch-back brief, and when its content changes. Never to the notice-only lane-error wake. With the key off every sent byte is unchanged.

- **BB thread:** yes, evidence fixture. Last in the text `bb thread tell` sends, after the fixed wake header and the whole message; in a thread looptender creates for a handoff, last in its first message. BB has no session reset, so only the events above send it again. Run against a stand-in bb only. [`TestScenarioPromptContextBB`](../internal/scenario/prompt_context_test.go) [`TestPromptContextOnlyWhereDue`](../internal/supervise/promptcontext_test.go) [`TestPromptContextInANewThreadsFirstMessage`](../internal/supervise/promptcontext_test.go) [`TestPromptContextOffSendsMainBytes`](../internal/supervise/sent_bytes_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)
- **Claude Code headless:** yes, evidence fixture. Last in the turn's prompt, on standard input or in the private prompt file, with no wake header. The turn that a `session reset` starts, a new conversation, carries it again. Never in a probe's request. Run against a stand-in CLI only. [`TestScenarioPromptContextHeadless`](../internal/scenario/prompt_context_test.go) [`TestPromptContextAfterASessionReset`](../internal/supervise/promptcontext_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)
- **Codex headless:** yes, evidence fixture. As for Claude Code, through the same runner. The scenario runs with Claude Code's stand-in only. [`TestPromptContextAfterASessionReset`](../internal/supervise/promptcontext_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence fixture. Last in the prompt the Grok Build (formerly Cursor) runner sends. looptender cannot see a new Grok Build conversation, and the turn after `session reset` does not get it again either, so only the events above send it again. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestPromptContextResendRules`](../internal/supervise/promptcontext_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** yes, evidence fixture. Last on the resume command's standard input, after the prompt. The status, stop and probe commands never receive it. looptender cannot see which conversation the command reaches, so a new one there does not send it again; a pause and resume does. [`TestPromptContextOnAProcessStandIn`](../internal/supervise/promptcontext_process_unix_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** yes, evidence fixture. Last in the prompt, passed as the definition declares, with no wake header. With exact_resume, the turn a `session reset` starts carries it again; without it every turn starts a new session, so every turn carries it. The decision is the same for every adapter and is tested with a fake adapter, not with this one. [`TestPromptContextAfterASessionReset`](../internal/supervise/promptcontext_test.go) [operations.md#supervision-context-in-sends](operations.md#supervision-context-in-sends)

### Turn usage reading

Record the token counts the agent reports for each finished turn, for status only. No decision, send, allowance or hold reads it, and no figure the agent did not report is estimated.

- **BB thread:** missing, evidence none. Unavailable: the agent reports no per-turn token counts that are read.
- **Claude Code headless:** missing, evidence none. Not captured: no Claude Code result object with usage fields has been recorded, so none is read. [`TestClaudeReportsNoTurnUsage`](../internal/adapter/runner/turnusage_test.go)
- **Codex headless:** yes, evidence fixture. The typed usage object of `turn.completed` in `codex exec --json` and `codex exec resume --json`: input, cached input, cache write input, output and reasoning output tokens. Codex counts cached input inside input and reasoning inside output; both are taken out, so each token counts once. Only plain integers up to ten billion are kept; anything else is absent. Because `codex exec resume --json` reports cumulative session-to-date totals on each resumed turn, the runner keeps a private per-session watermark (`codex-turn-usage.json`, mode `0600`) in the target's runner directory and emits nonnegative per-turn deltas. Repeat reads of the same turn are idempotent, a new session resets the watermark, a counter decrease excludes that counter for the turn and resets its baseline without emitting a negative count, and the first resumed turn after an upgrade without an existing watermark seeds the baseline instead of recording the session's prior cumulative total as one turn. Each turn is counted once, by its run record. The parser and differencing run against fixtures only. [`TestCodexTurnUsageReadsOnlyTypedCounts`](../internal/adapter/runner/turnusage_test.go) [`TestCodexCumulativeTurnUsageDeltas`](../internal/adapter/runner/turnusage_test.go) [`TestTurnUsageChangesNoDecision`](../internal/supervise/turnusage_test.go) [`TestSuperviseCodexCumulativeTurnUsageAndWakeCache`](../internal/supervise/turnusage_test.go) [operations.md#turn-usage-reading](operations.md#turn-usage-reading)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence live. With cursor.transport acp only: the counts Grok Build puts in the session/prompt result, under _meta.usage: input, cached input, cache write input, output and reasoning output tokens of that turn. Input leaves out cached and cache write input, and output leaves out reasoning, so each token counts once. Recorded live for three turns with Grok 1.0.116 on macOS, one of them cancelled at a permission request; ACP does not define the field. A result marked incomplete is not read. The print transport's counts are not read. [cursor.md#grok-live-check-1-0-116](cursor.md#grok-live-check-1-0-116) [`TestGrokTurnUsageReadsOnlyTypedCounts`](../internal/adapter/runner/grok_usage_test.go) [`TestGrokRunnerReportsATurnsTokenCounts`](../internal/adapter/runner/grok_usage_test.go) [operations.md#turn-usage-reading](operations.md#turn-usage-reading)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** missing, evidence none. Unavailable: the agent reports no per-turn token counts that are read.
- **Sessionpipe (observed):** missing, evidence none. sessionpipe reports no per-turn token counts at tier 0.
- **Agent defined in configuration:** missing, evidence none. Unavailable: a definition declares no per-turn token counts.

### Handoff into a new conversation

Take the work over in a conversation that did not exist before the handoff.

- **BB thread:** yes, evidence live. A candidate with bb.new_thread can receive a handoff in a new thread within loop.limits.max_new_threads. By provider: on Claude Code fixture, on Codex live. The January 1 handoff created a Codex thread. Claude Code was the source. Taking over in a new Claude Code thread remains unverified. [live-account-journey.md#bb-handoff-to-codex-2027-01-01](live-account-journey.md#bb-handoff-to-codex-2027-01-01) [`TestHandoffToANewThreadCreatesItOnce`](../internal/supervise/newthread_test.go) [fallbacks.md](fallbacks.md)
- **Claude Code headless:** yes, evidence fixture. A headless candidate has no saved session, so the handoff brief starts one. [`TestClaudeTurnLifecycle`](../internal/adapter/runner/runner_test.go)
- **Codex headless:** yes, evidence fixture. A headless candidate has no saved session, so the handoff brief starts one. [`TestCodexTurn`](../internal/adapter/runner/runner_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence fixture. With cursor.transport acp only: a candidate has no saved session, so the handoff brief opens one with session/new. A stand-in ACP agent took over through a supervisor tick; one that needed a sign-in held the loop for a person. [`TestGrokBuildCandidateTakesOverInANewConversation`](../internal/supervise/grok_candidate_test.go) [`TestGrokBuildCandidateThatNeedsASignInHoldsForAPerson`](../internal/supervise/grok_candidate_test.go)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** yes, evidence fixture. A fallback candidate has no saved session, so the first handoff opens one with session/new and a later handoff reopens it with session/resume (session/load when the agent advertises only that; the fixture uses session/resume). Stand-in fixtures only. [`TestACPCandidateTakesOverAndResumesOnSubsequentHandoff`](../internal/supervise/acp_fallback_test.go)
- **Generic process:** n/a. The resume command decides which conversation receives the brief.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. Configuration refuses fallbacks, routes, switch-back and timing for it. [`TestSessionpipeTargetIsStandaloneAndPromptless`](../internal/config/sessionpipe_test.go)
- **Agent defined in configuration:** yes, evidence fixture. A candidate has no saved session, so the handoff brief starts one. [`TestDefinedAgentTurnLifecycle`](../internal/adapter/runner/definition_unix_test.go)

### Run graph and looptender runs

Record runs, sends and the conversation reference, and show them offline.

- **BB thread:** yes, evidence live. The configured thread, labelled configured. By provider: on Claude Code live, on Codex fixture. The live check's target was a BB Claude Code thread. [run-discovery.md#live-check](run-discovery.md#live-check) [`TestTickRecordsRunIntentBeforeSendSessionAndGoal`](../internal/supervise/graph_test.go)
- **Claude Code headless:** yes, evidence fixture. The runner's saved resume ID, labelled observed. [`TestHeadlessTargetRecordsItsSavedSession`](../internal/supervise/graph_test.go)
- **Codex headless:** yes, evidence fixture. The runner's saved resume ID, labelled observed. [`TestHeadlessTargetRecordsItsSavedSession`](../internal/supervise/graph_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence fixture. The runner's saved resume ID, labelled observed. [`TestHeadlessTargetRecordsItsSavedSession`](../internal/supervise/graph_test.go)
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** missing, evidence none. Not supported by the generic ACP adapter. [configuration.md#generic-acp-agent](configuration.md#generic-acp-agent)
- **Generic process:** partial, evidence fixture. Runs and sends are recorded. No conversation reference exists to record. [`TestHeadlessTargetRecordsNoChildListing`](../internal/supervise/graph_test.go)
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** partial, evidence fixture. Runs and sends are recorded. The session identifier is the agent's own shape and is not shown. [`TestDefinitionBecomesASpecification`](../internal/adapter/runner/definition_test.go)

### Stop and owned cancellation

Stop a running turn on request, signalling only a process looptender itself started and still owns.

- **BB thread:** yes, evidence live. bb thread stop on the configured thread. By provider: on Claude Code live, on Codex fixture. No stop of a BB Codex thread has been seen. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestSendStopActivate`](../internal/adapter/bb/bb_test.go)
- **Claude Code headless:** yes, evidence fixture. The live turn wrapper stops its own process group on a private per-turn request. A saved PID never authorizes a signal. [`TestStopKillsTurnAndCrashIsUnknown`](../internal/adapter/runner/runner_test.go) [testing.md#lifecycle-and-platform-review](testing.md#lifecycle-and-platform-review)
- **Codex headless:** yes, evidence fixture. The same wrapper as Claude Code. [`TestStopKillsTurnAndCrashIsUnknown`](../internal/adapter/runner/runner_test.go)
- **Grok Build (formerly Cursor) headless or ACP:** yes, evidence live. The same wrapper. Live once on macOS; a helper process Cursor leaves running per project is not managed. [cursor.md](cursor.md) [`TestCursorOwnedStopOnThisPlatform`](../internal/adapter/runner/cursor_test.go)
- **Antigravity ACP:** yes, evidence fixture. The owned worker stops its own process group; a saved PID never authorizes a signal. The adapter conformance suite checks it against a stand-in. [antigravity.md#detached-runner](antigravity.md#detached-runner) [`TestAntigravityRunnerKeepsTheContract`](../internal/adapter/conformance/antigravity_test.go)
- **Generic ACP:** yes, evidence fixture. The owned worker stops its own process group; a saved PID never authorizes a signal. The adapter conformance suite checks it against a stand-in. [`TestGenericACPRunnerKeepsTheContract`](../internal/adapter/conformance/acp_generic_test.go)
- **Generic process:** partial, evidence fixture. Only if a stop command is configured; looptender owns no process to cancel. [`TestStopUnsupported`](../internal/adapter/process/process_test.go)
- **Sessionpipe (observed):** n/a. looptender never stops an observed session. A stop request ends checking; the session is not signalled. [`TestObservedTargetIsNeverWoken`](../internal/decide/observed_test.go) [`TestSendAndStopAreUnsupported`](../internal/adapter/sessionpipe/sessionpipe_test.go)
- **Agent defined in configuration:** partial, evidence fixture. With can_be_stopped: the same wrapper as the built-in headless agents. Without it a stop is refused and nothing is signalled. [`TestDefinedAgentStop`](../internal/adapter/runner/definition_unix_test.go)

### Stop the lanes too

On a person's request (`keepgoing stop --lanes`), stop the conversations the supervised one started, and theirs, along with it.

- **BB thread:** yes, evidence fixture. Verified descendants by parentThreadId, 3 levels and 50 threads at most; running ones and those in error with a retry queued are stopped with `bb thread stop`, BB's own queued retry is cancelled and a message that was never delivered is kept, only with `--drop-queued`, the messages queued in a lane that has not started or is idle are deleted with `bb thread queue delete`, and another loop's lane is left to that loop. Each stop is recorded first. Run against a stand-in bb only. [`TestStopWithLanesStopsTheRunningLanesOnce`](../internal/supervise/lanestop_test.go) [`TestLaneStopRecoversAfterACheckKilledMidStop`](../internal/supervise/lanestop_test.go) [`TestScenarioStopLanesNow`](../internal/scenario/stop_lanes_test.go) [operations.md#stopping-the-lanes-too](operations.md#stopping-the-lanes-too)
- **Claude Code headless:** n/a. Not applicable: a headless turn has no child conversations outside its own process. The stop goes ahead and its report says lanes do not apply.
- **Codex headless:** n/a. Not applicable: a headless turn has no child conversations outside its own process. The stop goes ahead and its report says lanes do not apply.
- **Grok Build (formerly Cursor) headless or ACP:** n/a. Not applicable: a headless turn has no child conversations outside its own process. The stop goes ahead and its report says lanes do not apply.
- **Antigravity ACP:** missing, evidence none. Not supported by the Antigravity ACP adapter. [antigravity.md](antigravity.md)
- **Generic ACP:** n/a. Not applicable: a headless ACP turn has no child conversations outside its own process.
- **Generic process:** n/a. Not applicable: no child identities are reported. The stop goes ahead and its report says lanes do not apply.
- **Sessionpipe (observed):** n/a. An observed Sessionpipe loop sends nothing unless wakes are enabled. With wake_only it can wake an idle session and, with limits_file, send one wake after a known usage limit resets. [sessionpipe.md#observed-sessions](sessionpipe.md#observed-sessions)
- **Agent defined in configuration:** n/a. Not applicable: a defined agent reports no child conversations. The stop goes ahead and its report says lanes do not apply.

### Permission prompts

Notice that the agent is waiting for a person to approve something, hold, and report it once.

- **BB thread:** yes, evidence live. From the interaction list; shapes come from real lifecycle events. By provider: on Claude Code live, on Codex live. Permission prompts have been seen on BB threads on both providers. [integrations.md#agent-providers](integrations.md#agent-providers) [`TestPendingInteractionMeansWaitingOnAPerson`](../internal/adapter/bb/bb_test.go)
- **Claude Code headless:** missing, evidence none. permission_mode is passed to the CLI. A headless turn cannot wait for approval and reports no typed permission state. [configuration.md](configuration.md)
- **Codex headless:** missing, evidence none. The sandbox setting is passed to the CLI. No typed permission state is read. [configuration.md](configuration.md)
- **Grok Build (formerly Cursor) headless or ACP:** partial, evidence live. No force or approval flag is added. Print mode has no typed permission-wait signal. Through the ACP transport the gate cancels permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold (stand-in fixtures). It holds the same way on Grok Build's own question and plan approval requests, _x.ai/ask_user_question and _x.ai/exit_plan_mode. Grok 1.0.116 sent all three requests in offline runs with a stand-in model; no ACP form was seen. Live once, with Grok 1.0.116 on macOS: a permission request held the loop and nothing was written. A question and a plan approval were not seen with a real login. [cursor.md#grok-live-check-1-0-116](cursor.md#grok-live-check-1-0-116) [cursor.md#grok-questions-1-0-116](cursor.md#grok-questions-1-0-116) [`TestGrokACPHoldsOnItsOwnQuestionAndPlanApproval`](../internal/adapter/runner/acp_question_profiles_test.go) [`TestGenericAndGrokACPExchangesSaveTheHoldBeforeAnsweringAQuestion`](../internal/adapter/runner/acp_question_profiles_test.go)
- **Antigravity ACP:** yes, evidence fixture. ACP gate cancels permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold, reported once its worker exits (stand-in fixtures). A real agy has not been seen sending a form. Questions asked only in message text and silent permission rules remain open. [antigravity.md](antigravity.md)
- **Generic ACP:** yes, evidence fixture. ACP gate cancels session/request_permission requests, and questions sent as ACP forms (it declares form elicitation and answers cancel), and saves a durable DeferredInteraction hold adopted via AdoptInteraction across restarts (stand-in fixtures). No real agent has been seen sending a form. [`TestGenericACPRunnerPermissionHoldAndAdopt`](../internal/adapter/runner/acp_generic_test.go) [`TestGenericACPRunnerKeepsTheContract`](../internal/adapter/conformance/acp_generic_test.go)
- **Generic process:** yes, evidence fixture. awaitingInput in the status JSON. [`TestObserveAwaitingInput`](../internal/adapter/process/process_test.go)
- **Sessionpipe (observed):** yes, evidence fixture. attention.needed of kind permission, question or elicitation reads as waiting on a person until attention.cleared or the session's next turn event. Nothing is answered. [`TestObserveWaitingOnPerson`](../internal/adapter/sessionpipe/sessionpipe_test.go)
- **Agent defined in configuration:** partial, evidence fixture. With structured_waiting: a turn that ends on the declared waiting rule raises one awaiting-user hold. Nothing is approved or answered. [`TestDefinedAgentWaitingRaisesOneHold`](../internal/adapter/runner/definition_unix_test.go)
<!-- capability-matrix:end -->

## The offline scenario on headless Claude Code, Codex and Cursor

The scenario: the network drops while a turn is running; the host may sleep; the outage lasts twenty minutes, four hours, three days or three weeks; and the network returns behind a captive portal. It was run with stand-in executables in [`TestScenarioHeadlessOutage`](../internal/scenario/headless_outage_test.go), alongside multi-hour budget/session preservation and `pause`/`stop` precedence checks in `TestScenarioHeadlessOutageBudget` and `TestScenarioHeadlessOutageHoldPrecedence`, through the real commands, with the check clock moved forward. Nothing here was run against the real CLIs, and how the real CLIs print a network failure is an assumption: the stand-ins print the documented result shape with an error and no recognised code (Claude Code), print a stream-disconnect code (Codex), print `connection/reconnecting` stream records (Cursor), print nothing, or print an HTML page.

What happens, with default settings and the connectivity check on (v0.2.0). Before the check existed, three re-prompts went into the outage ten minutes apart, the loop was on an awaiting-user hold within half an hour, and nothing brought it back:

| Moment | What looptender does |
| --- | --- |
| The CLI exits on the network failure | The runner records the exit code and the CLI's output for that turn. The saved session ID is not changed. |
| Next check | The turn is an error. Before re-prompting, looptender checks connectivity; it fails, so nothing is sent. The check records `network down; waiting for connectivity`. |
| Still offline, at 20 minutes, four hours, three days, three weeks | The same, at every check. No re-prompt is spent and no hold is raised. About once an hour Claude Code and Codex ask the provider directly with one probe, which does not get through; Cursor has no probe and keeps waiting while repeating `network_wait` reports (when subscribed) at each interval. |
| The network returns behind a captive portal | Still `network down`: the check target does not answer as itself. |
| The portal is cleared | The first check sends one re-prompt, which resumes the saved session, and the loop carries on. |

In this scenario the network drops after the check, during the turn, so that turn is lost. An idle session whose wake comes due while the network is already down is not woken until it returns (from v0.6.0). See [network outages](operations.md#network-outages).

The four questions:

- **What does the runner record when the CLI exits on a network failure?** The exit code, standard output and standard error of that turn, in the target's private directory. No network state is recorded: an outage is not told apart from any other failure unless the CLI prints a recognised code.
- **Is the saved session ID reused exactly?** Yes. Every send after the first passed the saved ID (`--resume <id>` for Claude Code, `exec resume … <id>` for Codex, `--resume=<id>` for Cursor), including three weeks later. A failed turn does not change it.
- **Can a re-prompt duplicate work?** Yes, in two ways. Every re-prompt carries the whole task prompt again, into the same conversation, so the agent is asked to do the task again and it is the agent that must notice what is done. Releases before v0.3.0 also started a fresh conversation on each re-prompt when the first turn reported no session ID. Since v0.3.0, looptender instead holds when a finished or crashed attempt has no usable identity. `session reset` explicitly permits one fresh attempt; it preserves holds, so a person must also resume. A reset attempt that again reports no identity holds again ([`TestScenarioHeadlessFirstTurnFails`](../internal/scenario/headless_outage_test.go)). Files the earlier turns changed are still on disk either way.
- **What does a weeks-old session do on resume?** looptender always resumes the saved ID and never falls back to a new session. If the provider no longer has that session, the resume fails like any other error, three re-prompts are spent, and the loop holds. Whether the real CLIs keep a session for weeks was not tested.

Not exercised: the host sleeping. A sleeping host suspends the turn's process with everything else, so a check after wake-up sees the turn still running until the CLI exits; this is reasoning from the code, not a test.

A reboot, or anything else that ends the turn's wrapper before it records an exit code, is read as a crashed turn, which a check treats as an unknown error and re-prompts when a saved session is available. Since v0.3.0, absent identity instead requires an explicit session reset and resume. A turn is "running" only while its wrapper holds the turn lock, which the operating system releases when the wrapper ends. The saved PID is not consulted, so an unrelated process that later gets that PID cannot make a dead turn look alive ([`TestKilledWrapperIsCrashedEvenWhenItsPIDIsReused`](../internal/adapter/runner/liveness_unix_test.go)). The one exception is a turn started by a build from before this change, which holds no lock and is still judged by its PID until it ends, unless the machine has restarted since it began ([upgrading](operations.md#owned-headless-cancellation)).

## Gaps this exposed

Unless a row says otherwise, none of these is fixed. Each needs a decision or is not small.

| Gap | Affects | Evidence |
| --- | --- | --- |
| **Closed in v0.2.0: an outage ended in a hold that needed a person.** Re-prompts were spent into a dead network, and nothing acted when it returned. The connectivity check now waits the outage out. An idle wake waits too (from v0.6.0). What remains: a turn already running when the network drops is lost, and a provider outage with a working network is still re-prompted into. | Every adapter | The scenario above; [network outages](operations.md#network-outages) |
| **Closed in v0.2.0: `resume` did not recover an error hold on a headless loop.** The spent re-prompts were kept, so the loop held again at once and the way out was `retarget primary`, then `resume`. An explicit `resume` now starts a new error episode. | Headless Claude Code, Codex, Cursor | [`TestResumeStartsANewErrorEpisodeAndRefundsNoLoopWideLimit`](../cmd/looptender/resume_episode_test.go); [what `resume` starts over](operations.md#what-resume-starts-over) |
| **Guarded since v0.3.0: a prior attempt with no usable session identity no longer starts fresh conversations on re-prompt.** Finished/crashed attempts hold; direct sends refuse. Explicit session reset permits one fresh attempt and preserves holds. An abandoned wrapper that provably ran no agent may retry. Unknown/malformed turn records remain unavailable; no identity is inferred from transcript or provider files. Deleted turn history cannot be reconstructed. | Headless Claude Code, Codex and configured agents declaring exact resume | [`TestScenarioHeadlessFirstTurnFails`](../internal/scenario/headless_outage_test.go) |
| **Narrowed: an idle headless session is woken at every check** only without `progress.idle_spacing`, which setup has written since v0.4.0; with it, headless loops are spaced by the same rule as BB (288 wakes a day down to 31 at setup's values). From v0.6.0: Claude Code and Codex headless report their last turn, so `hold_after` can hold them. What remains: every wake carries the whole wake policy and task, and only the goal has a one-line form (`prompt_goal_on_change`). | Headless Claude Code, Codex; Cursor without a turn fact | [Idle wake spacing](#idle-wake-spacing); [`TestScenarioHeadlessIdleDay`](../internal/scenario/headless_idle_day_test.go) |
| **No typed permission state.** A headless turn cannot wait for approval, and a denial is not reported as waiting on a person. | Headless Claude Code, Codex, Cursor | Matrix, permission prompts |
| **A session the provider no longer has is not recognised.** It fails as `unknown` until the re-prompts are spent. | Headless Claude Code, Codex, Cursor | Reasoning from the code; not tested against a real expired session |
| **Cursor reports every failure as `unknown`**, so it has no limits, no handoff and no probes. | Cursor | Matrix |
| **Little live evidence for a headless loop** beyond probes: [one Codex loop moved to Claude Code](live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25) at a real limit and ran two turns there, and [one Claude Code loop](release-verification.md#first-supervised-loop-timed-2026-12-26) resumed its session once and completed. No live check of a stop or a switch-back is recorded for Claude Code or Codex, nor of an exact resume for Codex. | Headless Claude Code, Codex, Cursor | [integrations](integrations.md#agent-providers) |

## The adapter contract

`looptender adapter check --list` lists the contract cases without running them. See [offline coverage by adapter](#offline-coverage-by-adapter) for the cases the test suite exercises and skips.

| Case | Contract |
| --- | --- |
| `one-state` | A status read returns exactly one of idle, active, pending, stopping, error or unknown, inside the call limit. An error carries `rate_limit`, `auth`, `restricted`, `refused`, `overloaded` or `network` only when something structured says so. |
| `known-situations` | An idle agent reads as idle and a working agent as active. |
| `never-guess` | Output that is not the agent's status format reads as unknown, never as idle, active or a specific error class. |
| `waiting-on-person` | An agent blocked on a person is reported as awaiting input, or, when its turn ended waiting on one, as an interaction for a person, so the supervisor holds and does not send to it. |
| `structured-errors-only` | A failure is classified from a machine-readable code. Prose on standard output or standard error, even prose that names a limit, is `unknown`, and so is a code that maps to no class. Neither can cause a handoff by itself. |
| `failed-is-not-healthy` | A failed status read by the BB or process adapter with healthy-looking output returns unknown with a read error and no other facts. A turn with a failed exit or missing result reports error of class unknown. A structured rate-limit rejection overrides apparent success. |
| `send-once` | One send delivers the prompt exactly once, unchanged, on standard input or in a file only the owner can read, never in a command's arguments or environment. Reading status again or restarting the supervisor does not deliver it again. |
| `send-while-working` | A send while the agent is working is refused or reaches that same agent. It never starts a second agent beside the first. |
| `observe-during-send` | Status can be read while a send is in progress: every read is one valid state and the prompt is still delivered once. |
| `state-unwritable` | When the state directory cannot be written, a send fails and says so or still delivers once. It never reports success for a prompt that did not arrive. |
| `exact-resume` | The session the agent reported is saved in the state directory, and after the supervisor is stopped and started the next send continues exactly that session. |
| `hang-is-cut` | A status read returns inside the call limit when the agent's command never returns, and does not report idle or a specific class. |
| `stop-own-work` | Stop ends a turn this supervisor started and leaves alone anything it did not start. |
| `bounded-output` | Output far larger than any real status is not read as healthy. |
| `writes-stay-inside` | Nothing is created, changed or removed in the project, the home directory or the temporary directory. The one exception is looptender's own note of the running turn, in `running-turns/` of the user state directory ([where the configuration may live](configuration.md#where-the-configuration-may-live)). |
| `declared-matches` | Every capability the adapter declares (exact resume, can be stopped, structured errors, structured waiting) passed its case. |

The cases live in `internal/adapter/conformance`. The [offline suite](testing.md#adapter-contract-suite-t1) uses stand-ins and fictional event files to exercise applicable cases. The Codex stand-in fails the way the recorded Codex limit does: the turn's output carries only prose, and the limit is told from any other failure by what the stand-in's app-server answers. [Fault tests](../internal/adapter/conformance/faults_test.go) break an in-memory adapter and require each injected fault to fail its own case with a useful diagnostic. The two file permission cases skip on Windows and when running as root.

Grok Build-specific factory fixtures also reconstruct the adapter after an initialized
turn without a terminal result, then verify exact resume and unchanged private
stdin delivery. Conflicting initialization/result identities, duplicate session
keys, a result without initialization, a changed completed session and an empty
failed turn on an uninspected fictional version refuse another send without
replacing or inventing the saved identity. These are offline stand-in cases, not
new provider support or a port to `runner.Spec`; see
[`TestCursorConformanceInitializedFailureResumesExactly`](../internal/adapter/conformance/cursor_test.go)
and `TestCursorConformanceUnsafeLifecycleNeverReplays`.

### Offline coverage by adapter

| Adapter | Result |
| --- | --- |
| Generic process | Passes the staged cases, including `bounded-output` (1 MiB retained stdout limit). `exact-resume` does not apply: the wrapper owns its session. A turn that ends without a result is not staged: the adapter starts no turn. Outside the shared cases, `TestProcessStatusThatCannotAskIsUnverified` requires a status command that exits 1 with no output to return the exit error and only state `unknown`. From v0.6.0, `failed-is-not-healthy` requires the same when the command prints valid idle JSON and exits 3. |
| Headless Claude Code | Passes the staged cases, including `bounded-output` (8 MiB observation limit; private output files are not capped). `waiting-on-person` does not apply: it has no such state. |
| Headless Codex | The same as Claude Code. |
| Grok Build | Passes applicable shared cases through the real factory with a fictional CLI (v0.4.0). Declares exact resume and owned stop; waiting and typed errors are unsupported/skipped. Separate prose/stderr checks require unknown classification. No real CLI/account/version is queried. |
| Generic ACP | [`TestGenericACPRunnerKeepsTheContract`](../internal/adapter/conformance/acp_generic_test.go) exercises the runner against a fictional agent over standard input and output. It reports skipped cases separately. |
| Antigravity ACP | Passes the staged cases with a stand-in ACP agent (`TestAntigravityRunnerKeepsTheContract`). Its contract declares structured waiting (permission requests become a saved interaction hold), which the stand-in cannot stage yet, so `declared-matches` reports it as declared but unchecked. |
| Agent defined in configuration | A definition written only from a fictional agent's documented interface (start, resume with a session field, exit codes and result fields for finished, waiting and errors, a limits command) passes every staged case (`TestBuiltInAdaptersKeepTheContract/custom`). Its declarations come from the definition's capabilities. A turn that ends on the waiting rule is reported once as a deferred interaction. Failing controls: the same definition with the documented limit code unmapped fails `structured-errors-only`, and with a wrong waiting exit code fails `waiting-on-person`; both fail `declared-matches` (`TestAMisstatedDefinitionFailsTheSuite`). No real agent has been run from a definition. |
| Sessionpipe (observation only) | [`TestSessionpipeObservation`](../internal/adapter/conformance/sessionpipe_test.go) builds the adapter through the factory with private fictional tier-0 event files. It passes `one-state`, `known-situations`, `never-guess` (malformed input with no prior state), `waiting-on-person` and `declared-matches`, and, with a fictional tier-1 limits file added, `structured-errors-only`. Replacing a permission request with idle attention makes the waiting case fail. The other ten cases are skipped. This covers observation only. |
| Sessionpipe (`wake_only`) | [`TestSessionpipeWakeOnlySendOnce`](../internal/adapter/conformance/sessionpipe_test.go) runs only the shared `send-once` case. The factory builds an opted-in adapter for a fictional idle tier-0 session. A stand-in receives one `ask` with the exact prompt on standard input. The fixture looks for the prompt token in arguments, the environment and readable regular files up to 1 MiB in adapter state. It requires an `answered` outcome before counting deliveries. Repeated observations and a factory rebuild deliver nothing more. The negative control sends again on rebuild and must fail the shared count check. No live session is involved. |
| BB | Built by the real factory with the test binary as a fictional `bb` CLI for one thread (command time limit shortened to two seconds). From v0.6.0, `bounded-output` and `failed-is-not-healthy` pass. When `bb thread show` prints valid idle JSON and exits 3, the [fixture](testing.md#adapter-contract-suite-t1) requires the exit error and only state `unknown`. A successful read can report a failed turn with state `error` and class `unknown`. `exact-resume` does not apply: the configured thread is the conversation. Lane recovery, retries and handoff into a new thread keep their own fixtures. |

From v0.6.0 the BB adapter retains at most 8 MiB of stdout per `bb thread show`, matching the Claude Code and Codex observation limit. The [fictional CLI](../internal/adapter/conformance/standin_bb_test.go) returns valid idle JSON with 12 MiB of padding. The adapter drains stdout under the existing command deadline and discards the entire response on overflow, including any error envelope. The observation stays unknown, with no error classification, wake, retry or indication that the thread is gone. Child and lane checks cannot verify that thread. An injected runner's result is checked after it returns. This ceiling does not bound that runner's allocations, concurrent reads in aggregate or other commands such as `thread log` and `thread list`.

Each subject's declarations (exact resume, can be stopped, structured errors, structured waiting) come from its [runner contract](architecture.md#runner-contract), not from the test. The exception is an agent defined in configuration: its contract says only that each definition declares its own, so the subject's declarations come from the fixture definition's `capabilities`. The built-in stand-ins in [TestBuiltInAdaptersKeepTheContract](../internal/adapter/conformance/builtin_test.go) must pass `failed-is-not-healthy`. A skip fails that test. Headless fixtures include a valid stream prefix followed by exit zero without a terminal event.

What the kit does not check:

- It checks an adapter, not a check. That a session awaiting input is never sent to and that an unknown failure never causes a handoff by itself are decided in `internal/decide`; that a check ends inside its time limit, in `internal/supervise`; the offline scenario, in `internal/scenario`.
- `writes-stay-inside` watches the project, the home directory and the temporary directory. A write to some other absolute path is not seen.
- `state-unwritable` and the file-mode part of `send-once` do not run on Windows or as root.
- A send that times out is not exercised.
- The four declarations about what an agent does for itself (retries, provider failover, scheduling, lane work) are not yet compared with behaviour.

### Checking your own wrapper

```sh
keepgoing adapter check -c /private/example-loop/looptender.yaml
```

Use the generated configuration path with `-c`. Without `-c`, the command uses the [usual configuration name rules](configuration.md); an explicitly empty path or two distinct default files is refused. Loaded configuration sources are checked again before the status command starts; this takes no lock and cannot fence external edits.

For a loop on the process adapter this attempts one invocation of the configured status command and reports its observation, so a wrapper that always answers unknown is visible. Construction or launch failure can prevent execution. It fails when the read takes longer than `--limit` (default 30s) or returns something that is not one valid state. It invokes no resume or stop command, takes no lock and does not itself write loop state. The configured status program is not sandboxed: its writes and other external behavior belong to that program. `--target ID` checks a fallback candidate. `--json` prints a versioned report (`schemaVersion` 1). The exit code is 1 when a case fails. The report never prints the task prompt, a command, a path or the wrapper's output.

Only `one-state` runs against the configured process. The other 15 results are skipped. For fictional situations, use the [checkout example](#staging-a-fictional-process-in-a-checkout).

It is refused for every other adapter, before anything is built or started, because their status reads are not free of side effects: a BB read advances the loop's saved position in the thread's log and takes notices a check is waiting for, a Codex read of a failed turn starts the Codex app-server, and a Claude Code, Codex or Grok Build read saves the session a finished turn reported. The [offline suite](#offline-coverage-by-adapter) stages BB cases with a fictional `bb` CLI. Offline coverage leaves the process-only restriction in place.

The command never invokes the configured resume or stop program. Recognizing `restricted` or `refused` does not authorize failover; the existing decision rules keep both on the current route. Prose alone remains unknown. A way to send one test prompt to a real agent would have to pass the same ownership, pause and stop rules as a check, count against the send limit and appear in the timeline; that is a [roadmap](roadmap.md) item, not part of this command.

### Staging a fictional process in a checkout

From the repository root, run the example unchanged first.

```sh
go test -mod=readonly ./internal/adapter/conformance -run '^TestBuiltInAdaptersKeepTheContract$/^process$' -count=1 -v
```

1. In [standin_test.go](../internal/adapter/conformance/standin_test.go), edit the body of `exampleProcessWrapper` locally. Keep it in package `conformance`. The example answers a `status` request for `Waiting` with `{"state":"idle","awaitingInput":true}` and delegates everything else to `standInProcess`. Substitute your reviewed fictional Go logic for the cases you want to exercise. Delegated cases still test the repository fixture.
2. Leave the [factory and fresh subjects](../internal/adapter/conformance/builtin_test.go), declarations, timeouts and command vectors intact. Each eligible case gets a fresh subject. Changing only the initial subject's `New` misses those calls. Each verb re-executes the test binary. The child reads the staged situation from `dir` and passes it to the example alongside the verb (`args[0]`). The first `one-state` read has no staged situation and can return unknown.
3. Preserve the receipts. For `status`, write the fictional response to stdout and return the exit code. For each `resume` delivery, read stdin unchanged and call `record(dir, Sent{Prompt: string(prompt), Argv: args})` before returning. It appends to `sent.jsonl` and flags the test token in the environment. Keep duplicate deliveries visible. For `stop`, append to `stops` and write `Idle` to `situation`, including on cleanup. The process fixture waits for no background work.
4. Repeat the command. The test checks all 16 results internally. Verbose output lists skips and failures. Expect 15 passes and only `exact-resume` skipped because the wrapper owns session continuity. On Windows or as root, also expect `state-unwritable` to skip, leaving 14 passes.

The [idle-instead-of-waiting control](../internal/adapter/conformance/process_staging_test.go) must also pass. It checks normal waiting on another fresh subject, then uses a marker in that subject's temporary directory to substitute plain idle for waiting status. It verifies the idle observation and requires `waiting-on-person` to reject it. With that failure and the other original verdicts, `declared-matches` must reject structured waiting. To see both failures in the full run, temporarily remove `,"awaitingInput":true` from the example response, repeat the command, then restore the field and rerun.

Use only trusted test code, synthetic prompts and temporary fixture files. Receipts are self-reported. The child inherits the working directory and a filtered environment. The redirected home and temporary paths and the checks on three directories provide no sandbox. Keep credentials, live agents, external services, shell commands and executable selection out of the example. This checkout exercise exposes no public API and cannot certify an installed wrapper, count independent agents or prove that stop spares unrelated work.

## Chats already open in an IDE

A different question from the adapters above: can an outside process observe and continue a chat that is already open in an IDE window, through a documented interface? The answers below come only from the vendors' published documentation, read on 2026-11-13. Nothing was reverse engineered and no application storage was read. The pages were read through a fetching tool that summarises long pages; the sentences quoted were each checked a second time against the page, except where marked.

**Corrected on 2027-01-01** for VS Code, Claude Code and Codex; see [the review of that date](#review-of-2027-01-01). The other entries were not checked again.

**At the review dates, no documented open-window interface was found for any of the thirteen entries** (the first five reviewed on 2026-11-13, eight more on 2026-11-14). None of the vendor pages reviewed on those dates documented an interface that let a separate program attach to the chat open in a local window, read its state on demand and send it a message at a time of the program's choosing. Three vendors document hooks, which the IDE itself runs at fixed points; one documents an open protocol that reaches a different host process, not the open window; three document handing a conversation over to their own CLI.

| IDE | Observe an open chat from outside | Continue it from outside | What is documented instead |
| --- | --- | --- | --- |
| Cursor | No documented interface. Hooks only. | No documented interface. Hooks only. | CLI, ACP, SDK and Cloud Agents API, each for its own sessions |
| Antigravity | No documented interface. Hooks only. | No documented interface. Hooks only. | Headless CLI and SDK for their own sessions; a browser remote control for people |
| VS Code agent chat | Yes for chats its local Agent Host runs, described in VS Code's source and not on its documentation site ([2027-01-01](#review-of-2027-01-01)). No adapter is planned; not tried here. | The same. | An open protocol, for local, standalone and remote Agent Hosts |
| Windsurf (now Devin Desktop) | No documented interface. Hooks only. | No documented interface. Hooks only. | Devin CLI and ACP server for their own sessions |
| Zed | No documented interface. | No documented interface. | Zed runs other agents over ACP; nothing drives Zed's own thread |
| Claude Code (VS Code, JetBrains) | No interface to query. Its hooks run in the extension, so [sessionpipe](sessionpipe.md#observed-sessions) can report the chat ([2027-01-01](#review-of-2027-01-01)). | Handover to the CLI: `claude --resume` | The extension and the CLI share conversation history; the docs warn against using one conversation in two places at once |
| Kiro | No documented interface. | Handover to the CLI (experimental) | "Open with Kiro CLI" resumes an IDE session in Kiro CLI; a session is active in one process at a time |
| Devin Desktop | No live interface. | Handover to the CLI: `devin -r` | Sessions are shared between Devin Desktop and the Devin CLI; a session open elsewhere can be force-opened |
| Codex IDE extension | No documented interface for the open window. Its program runs hooks a person has trusted, so sessionpipe can report the chat ([2027-01-01](#review-of-2027-01-01)). | Not documented. | The app-server powers the VS Code extension and lists its threads; attaching to the server an open editor runs is not documented |
| Cline | Not documented for the shipped extension. | Not documented for the shipped extension. | Its SDK's hub lets several clients attach to one session; the docs do not say the VS Code extension uses it |
| JetBrains AI Assistant and Junie | No documented interface. | No documented interface. | ACP lets the IDE start outside agents; Junie's remote mode covers CLI sessions only |
| Visual Studio (Copilot chat) | No documented interface. | No documented interface. | An in-IDE history panel, and MCP servers the chat can call |
| Xcode | No documented interface. | No documented interface. | Outside agents can use Xcode's tools over MCP; nothing reaches its chats |

**Cursor.** The [hooks reference](https://cursor.com/docs/hooks) says "Hooks are spawned processes that communicate over stdio using JSON in both directions." They are started by Cursor, from a `hooks.json` file, at points such as session start, before a tool runs and when the agent stops. The `stop` hook's input has a `status` of `completed`, `aborted` or `error`, and the page says an optional `followup_message` is submitted as the next user message (this last sentence was read through the summarising tool only). So a script Cursor runs can learn that a turn ended and add one message at that moment. That is not an interface a supervisor can query or send through at another time, and no "waiting for approval" event is documented. The [CLI](https://cursor.com/docs/cli/overview), [ACP mode](https://cursor.com/docs/cli/acp), [SDK](https://cursor.com/docs/sdk/typescript) and [Cloud Agents API](https://cursor.com/docs/cloud-agent/api/endpoints) each start or resume their own sessions; no page says an editor chat's ID can be passed to them. [Deeplinks](https://cursor.com/docs/reference/deeplinks) need the user to confirm. A [remote control](https://cursor.com/docs/cloud-agent/mobile) for local agents exists as a phone app for a person, with no documented programmatic access.

**Antigravity.** The [hooks page](https://antigravity.google/docs/hooks/) says "Hooks allow you to run custom scripts or shell commands at specific points during Antigravity's execution loop" and lists the App, the CLI and the IDE under "Available on". A hook can return `injectSteps`, a "List of steps to inject into the conversation trajectory", including a user message. As with Cursor, this runs only at hook time, inside Antigravity's own loop. The [headless CLI](https://antigravity.google/docs/cli/headless/) and the [SDK](https://antigravity.google/docs/sdk/overview/) run their own conversations; no page says an IDE conversation is reachable from them. [Remote control](https://antigravity.google/docs/remote-control/) is a browser interface for a person and lists the App and CLI, not the IDE. The ACP pages for the CLI and IDE extensions were not read.

**VS Code agent chat.** VS Code documents the most. The [Agent Host page](https://code.visualstudio.com/docs/agents/concepts/agent-host) says "The Agent Host is a dedicated process that runs agent harnesses and manages their sessions" and "multiple clients can observe and control the same session, staying in sync." The [Agent Host Protocol](https://microsoft.github.io/agent-host-protocol/) is published with client libraries, and says "A client sends a message by issuing `chat/turnStarted` as a `dispatchAction`". But the documented way in for another client is a host you start yourself: "To run your own standalone Agent Host, use `code agent host`. By default, the command starts a server on localhost and protects it with a connection token." The page does not say that a third-party client can connect to the host behind an editor window that is already open, and gives no address or token for one. So a supervisor could, on that page, run and drive its own Agent Host session; the page gives it no way to attach to the chat a person already has open. VS Code's source does ([2027-01-01](#review-of-2027-01-01)). The [extension API](https://code.visualstudio.com/api/references/vscode-api) gives an extension only its own participant's messages in the current session (the part of the reference that was read), and [`code chat`](https://code.visualstudio.com/docs/configure/command-line) opens a new session.

**Windsurf.** The Windsurf documentation now redirects to Devin Desktop, whose [Cascade page](https://docs.devin.ai/desktop/cascade.md) says "Cascade is the legacy agent in Devin Desktop. Devin Desktop no longer starts new Cascade conversations and no longer opens old ones." For Devin Desktop's current agent, [lifecycle hooks](https://docs.devin.ai/cli/extensibility/hooks/lifecycle-hooks.md) fire in the desktop app, the CLI and cloud sessions, including a permission-request event and a stop event that can block with a reason. They are hooks, as above. The [Devin CLI](https://docs.devin.ai/cli/reference/commands.md) has print mode, `--resume` and an ACP server for its own sessions; no page says it can resume a desktop session. The hooks and CLI pages were read through the summarising tool only.

**Zed.** [External agents](https://zed.dev/docs/ai/external-agents) "run as separate processes that communicate with Zed over ACP": Zed drives other agents, and nothing documented drives Zed. The [CLI reference](https://zed.dev/docs/reference/cli) lists only file and window flags; none concerns the agent panel, a thread or a prompt. Zed's extension API was not read, so "an extension cannot reach a thread" is unverified.

### Review of 2026-11-14

This preserves the documentation review made on that date, not a new compatibility check. The eight additional entries include Devin Desktop separately from its legacy Windsurf/Cascade entry. Vendor handover support does not establish looptender adoption support.

Eight more products were checked from their vendors' documentation, and the gaps above were rechecked. Each sentence quoted below was confirmed against the page's own text, not only through a summarising tool.

**Handover, not attachment.** Three vendors document a way to move a conversation from the IDE to their own CLI. None of them is a way to watch or drive the chat while it stays open in the window.

- **Claude Code.** The [VS Code page](https://code.claude.com/docs/en/vs-code) says "The extension and CLI share the same conversation history. To continue an extension conversation in the CLI, run `claude --resume` in the terminal." It also warns: "Using it in two places at once can mix up its messages." The [JetBrains plugin](https://code.claude.com/docs/en/jetbrains) runs the `claude` command in the IDE's terminal, so its conversation is an ordinary CLI session.
- **Kiro.** The [Agent Focus Mode page](https://kiro.dev/docs/ide/experimental/focus-mode/), marked experimental, says "Select Open with Kiro CLI on a session to resume that conversation in Kiro CLI." The [CLI's session page](https://kiro.dev/docs/cli/chat/session-management/) says sessions are active in one process at a time.
- **Devin Desktop.** Its [changelog](https://docs.devin.ai/desktop/changelog) says "sessions can be accessed from both Windsurf and the CLI", and the [CLI changelog](https://docs.devin.ai/cli/changelog/stable) adds a way to force open a session held elsewhere.

**Closer, but not documented for the open window.**

- **Codex.** The [app-server page](https://developers.openai.com/codex/app-server) says "app-server is the interface Codex uses to power rich clients (for example, the Codex VS Code extension)". Nothing says another program can attach to the server an open editor is running, or that `codex resume` reaches an extension thread.
- **Cline.** Its SDK's [hub](https://docs.cline.bot/sdk/architecture/hub-spoke) says "Another client can attach to the same session and pick up the event stream mid-flight." The docs do not say the shipped VS Code extension runs on it.
- **Antigravity.** The [IDE extension's ACP page](https://antigravity.google/docs/ide/extensions/acp/) lists loading, resuming, listing and closing sessions, but for agents the editor starts, not the IDE's own conversations. [Remote control](https://antigravity.google/docs/remote-control) still covers the desktop app and the CLI, not the IDE.

**No documented interface:** [JetBrains AI Assistant's ACP support](https://www.jetbrains.com/help/ai-assistant/acp.html) lets the IDE start outside agents, and [Junie's remote mode](https://junie.jetbrains.com/docs/junie-cli-remote-mode.html) covers CLI sessions only. [Visual Studio's Copilot chat](https://learn.microsoft.com/en-us/visualstudio/ide/visual-studio-github-copilot-chat?view=visualstudio) resumes conversations from its own history panel. [Xcode](https://developer.apple.com/documentation/xcode/giving-external-agents-access-to-xcode) gives outside agents its tools, not its chats. [Zed's extensions](https://zed.dev/docs/extensions/capabilities) have three capabilities (running processes, downloading files, installing npm packages), none of which reaches the agent panel, and its [ACP extensions are deprecated](https://zed.dev/docs/extensions/agent-servers).

**Still unverified:** the Junie plugin's Marketplace page did not render; a search result claiming that the Codex desktop app and IDE "share active chats" was not found on any vendor page; whether Kiro's IDE can stay on a conversation handed to its CLI is not documented. For Cursor, VS Code's Agent Host and Zed, "unchanged since 2026-11-13" was checked against the current pages, not against a saved copy (VS Code's page is dated 2026-11-11).

### Review of 2027-01-01

Only VS Code, Claude Code and Codex were reviewed. What it means for a person is
in [Looptender for people who work in VS Code](design/vscode.md).

- **VS Code has a way in to an open window, for the chats it runs itself.** Its
  source ([LOCAL_ENDPOINT.md at 1.151.1](https://github.com/microsoft/vscode/blob/1.151.1/src/vs/platform/agentHost/LOCAL_ENDPOINT.md))
  says: "VS Code's local agent host exposes the Agent Host Protocol (AHP) to
  other processes running as the same user." Each host, an editor window's
  included, writes its address and a token to a private file. That file has been
  in the repository since 2026-07-23, so the November reviews, which read only
  the documentation site, missed it. It covers chats in VS Code's own Agent Host
  (Copilot, Claude, Codex), not the Anthropic or OpenAI extensions' panels.
  Looptender has no adapter for it and plans none: on 2027-01-01 the owner
  [decided](design/vscode.md#decided-2027-01-01) against an extension or adapter
  for each editor. Nothing was run against it.
- **Claude Code's hooks run in its extension.** The [hooks page](https://code.claude.com/docs/en/hooks)
  says: "Hooks run in the terminal, IDE extensions, the Desktop app, and cloud
  sessions." The program inside extension 2.1.353, run in a scratch home with a
  stand-in model, gave sessionpipe 0.22.1 the session's start, turns, a wait for
  a permission and its end, and a Looptender v0.6.0 loop read `working` and then
  `waiting on a person`.
- **Codex's hooks run in its extension's program once trusted.** The program
  inside extension 26.1215.41732 (`codex app-server`, 0.179.0-alpha.5.1), run the
  same way, reported only turn ends until its hooks were trusted, and then the
  session's start, turns and end.

A Claude Code chat was then watched [inside a running VS Code](design/vscode.md#seen-in-vs-code-on-2027-01-01);
Codex was not.

What this means for looptender: apart from VS Code's own chats, the dated review found no documented way to supervise a chat while it remains open in one of these IDEs. The currently supported headless adapters supervise sessions looptender starts through their supported command-line interfaces. For the three vendors whose reviewed pages documented hooks, looptender has no hook of its own. Sessionpipe installs hooks for several of these tools, and a loop can [observe](sessionpipe.md#observed-sessions) what they report; for an editor's chat that was tested only as the review above says. A third option follows from the handover above: for Claude Code, a person could close an extension conversation and hand it to a looptender loop, which resumes sessions by identifier already. Neither v0.2.0 nor this source revision has a command to adopt a session it did not start; `looptender session adopt` is planned for a headless Claude Code loop. Kiro's and Devin Desktop's handovers are documented by those vendors and not supported by looptender.

## Sessionpipe: an observed target and a report format

`adapter: sessionpipe` observes one [session](sessionpipe.md#observed-sessions) from a tier-0 file sink. By default Send is unsupported. With `sessionpipe.send: wake_only`, looptender can wake an idle session through `sessionpipe ask`. With `sessionpipe.limits_file`, a second opt-in, it matches turns by event metadata and turn end reason and reads usage windows and the error class from a [separate tier-1 file](sessionpipe.md#limits-from-a-tier-1-file-opt-in). With both options enabled, [one wake can follow a known reset](sessionpipe.md#one-wake-after-a-limit-resets). Stop remains unsupported in both modes, and a closed session [waits to be opened again](sessionpipe.md#a-closed-chat-waits) without a hold. No activation, retry, lane, context, usage or remote control capability is exposed, and `adapter check` refuses it because a read saves the reader's position.

[Sessionpipe reporting](sessionpipe.md) is separate: an OUT report format, not an adapter. A persistent POST-401 report pause and explicit `report resume` affect future reports only; they grant no agent or loop resume capability. IN starts with the observed target above; BACK is held by #233.

## BB creation titles

`internal/adapter/bb/titles.go` reads only the explicitly continued thread's
`id`, `title` and `titleFallback` from `bb thread show --json`. The optional
`ContinuationTitle` method supplies display metadata before the coordinator or
existing blocked-lane creation intent is saved. It does not inspect transcripts
or affect supervision decisions. Direct `SpawnRequest.Title` values are passed
unchanged; no `thread update --title` or `regenerate-title` is issued.
See [successor title semantics and recovery limits](operations.md#bb-successor-thread-titles).
`TestContinuationTitleMetadata`, `TestContinuationTitleBoundsAndInvalidSource`
and `TestUsefulContinuationTitleSurvivesUncertainCreation` cover synthetic
metadata, conservative failures and persisted-title recovery. These are offline
fixtures, not live provider acceptance.
