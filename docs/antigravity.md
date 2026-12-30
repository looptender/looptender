# Antigravity integration

**Standalone adapter (released in v0.3.0).** `adapter: antigravity` runs `agy acp --stdio` through the detached ACP runner (`runner.Antigravity`) with checkpointed prompt reservations, exact `session/resume`, owned process-tree stops, and durable `DeferredInteraction` holds on permission requests. `init --agent antigravity` creates a disabled loop. Since v0.5.0 it also sets the route's [model and effort](#model-and-effort) exactly, refuses Opus, and reads a [usage limit](#usage-limits) from the model-free `/usage` reading before a prompt is sent, never from a failed turn. An Antigravity route at a limit waits for a near reset or hands off to the next route; it can be a fallback candidate, probed without a model request, and switched back to; see [Antigravity in route lists](design/antigravity-routes.md). Timing probes, `switch_at` and IDE-chat attachment remain unavailable. One Antigravity login per device: `agy` offers no way to choose a login per launch.

**Live CLI evidence (`agy 1.5.13`, macOS arm64):** `agy --version`, `agy acp --stdio` `initialize` (`sessionCapabilities.resume: {}`), a two-turn scratch-dir `session/new` → `session/resume` check (`stopReason: "end_turn"`, exit `0`), and `agy --print /usage --mode plan --output-format json` were verified on macOS arm64. The installed macOS two-turn/resume/stop walkthrough is recorded below; live permission holds and manual same-session report completion were also verified; unattended permission recovery and installed Linux/Windows checks remain open; see [Installed testing and debugging](#installed-testing-and-debugging). `agy 1.6.5` was checked on 2026-12-30 only signed out and with no network, against a stand-in: see [Stand-in check](#stand-in-check-agy-165-macos-arm64). No live turn has run on a version after `1.5.13`.

For coordinator and lane model choices and quota habits on Antigravity and Gemini 4, see [Coordinating lanes — Antigravity and Gemini 4 model tiers](coordinating-lanes.md#antigravity-and-gemini-4-model-tiers).

## Protocol contract

The official [headless guide](https://antigravity.google/docs/cli/headless/) documents NDJSON input/output and lifecycle envelopes. The encoder prepares one user message for stdin. A future caller must select both streaming formats, omit `-p`, and close stdin after that message. Task text stays out of arguments.

The parser accepts one init, optional steps, and one result with a consistent conversation UUID. A supplied saved ID must match exactly. `--conversation` is the documented exact-resume option; `--continue` selects the most recent conversation and is unsuitable for target identity. See the [CLI reference](https://antigravity.google/docs/cli/reference/).

Terminal interpretation requires known process-exit evidence:

| Evidence | Internal interpretation |
| --- | --- |
| `SUCCESS`, exit 0 | Turn returned; idle |
| `SUCCESS`, nonzero exit | Unknown error |
| `WAITING` | Pending human input |
| `ERROR`, `CANCELED`, `INTERRUPTED`, `INVALID` | Unknown error; no inferred failover class |
| `RUNNING` after exit, unknown status, incomplete output or unavailable exit | Unknown |

A valid init without a result retains its identity as incomplete evidence. Malformed input, duplicate lifecycle keys/events, mismatched IDs, unsupported event types or data after the result invalidate the outcome. Inputs/streams are capped at 4 MiB and must be valid UTF-8. The encoder checks the encoded size as well as the source text. A future runner must also bound its file reads; this parser does not implement capture or file retention.

Only transport fields affect the outcome. Response text, error prose, tool output and model-produced `structured_output` never provide provider health, limits, reset times or completion authority. An unfamiliar status is not retained as free text.

## Permissions remain a delivery gate

The [headless permission contract](https://antigravity.google/docs/cli/headless/#permissions-in-headless-mode) allows a run to return successfully after a tool action is denied because approval is unavailable. It describes notices on stderr. looptender does not parse those notices. A successful result therefore proves neither that all requested tools ran nor that the task finished.

This foundation grants no permissions and makes no sandbox guarantee. A future adapter must establish structured permission evidence or a supported interaction bridge before ordinary unattended setup is exposed. The official [ACP guide](https://antigravity.google/docs/ide/extensions/acp) documents permission requests, cancellation, steering and saved-session operations, making it a candidate for further investigation. That interface does not establish looptender ownership or safe attachment to another already-running IDE conversation.

## Internal ACP permission gate

The official [provider ACP guide](https://antigravity.google/docs/ide/extensions/acp) identifies a structured interaction path: permission requests pause a turn, cancellation abandons them, and sessions can be resumed. Existing permission rules still apply without prompting. Clients without form support receive questions in chat. These facts make ACP a candidate; they do not establish an unattended adapter or clearance of every requested action.

`AntigravityACPGate` is a pure in-memory protocol component. It starts no process and reads no credentials or runtime files. It encodes one [ACP v1 initialization](https://agentclientprotocol.com/protocol/v1/initialization), declaring looptender's identity and no optional client capabilities. It requires the agent's [exact-resume capability](https://agentclientprotocol.com/protocol/v1/session-setup) before either fresh creation or resume. Saved opaque IDs are preserved exactly; a failed resume never becomes a fresh session. Session setup must return before one prompt is encoded. No second prompt can be encoded on that gate.

A correlated [permission request](https://agentclientprotocol.com/protocol/v1/tool-calls) latches `NeedsUser`, emits `session/cancel` once, and answers each pending permission request with a cancelled outcome. It never selects an allow or deny option. Ordinary pending tool updates and message content do not count as requests. The latch survives subsequent completion, cancellation, malformed evidence or disconnection. The gate itself keeps this evidence in memory only; the [saved interaction hold](#saved-interaction-hold) is what carries it across a restart.

Only a matching prompt response with `end_turn` and no latched interaction marks a returned turn. Other documented [stop reasons](https://agentclientprotocol.com/protocol/v1/prompt-turn) do not grant return eligibility; unknown reasons fail closed. Neither return nor process success establishes task completion. A notification the gate does not handle (a method with no `id`) is ignored, as [ACP asks](https://agentclientprotocol.com/protocol/v1/extensibility#custom-notifications): its content is not read, logged or used to decide anything. Unsupported client requests, wrong sessions, duplicate/ambiguous control fields and unmatched responses fail closed without a failover classification. Message, tool and error prose never determine an outcome.

Incoming and encoded frames are capped at 1 MiB, permission requests at 64, pre-prompt updates at 256, pre-prompt quota snapshots and ignored notifications at 256 each, and post-cancel drain frames of any kind at 1024; streaming updates, quota snapshots and ignored notifications during an active turn are bounded per message rather than across the whole turn. IDs have a 256-byte bound and reject control characters and lossy Unicode escapes. Permission options are bounded and validated, but never selected. The gate consumes complete frames; the internal exchange below bounds framing before calling it. Other transports must apply the same read bounds. It is not a general ACP client and does not act on extensions or accept replay streams.

General unattended acceptance remains open. The registered [detached runner](#detached-runner) connects the exchange to private stdin/stdout with bounded setup, write, cancel-drain and exit limits, send/session reconciliation and turn rollover on top of the saved hold. The remaining permission and question limitations follow. Structured [elicitation](https://agentclientprotocol.com/protocol/v1/elicitation) needs a real user handoff; the gate advertises none. Modes where questions fall back to chat must refuse unattended setup until a typed alternative exists. No transcript parser, automatic permission grant or invented event can fill that gap.

## Internal stream exchange

`ExchangeAntigravityACP` accepts an injected reader/writer and drives a single handshake, session setup and prompt. Its [ACP v1 framing](https://agentclientprotocol.com/protocol/v1/transports) requires UTF-8 JSON messages ending in LF; stderr is never protocol input. Fragmented reads are assembled within the gate's per-frame limit, using a fixed-size read buffer. An incomplete frame, EOF before the prompt result, malformed evidence or a short/failed write fails closed. Writes are never replayed, including when a prefix might already have reached the peer. Local session/cwd/prompt validation occurs before initialization; new-session prompt preflight reserves the maximum bounded session-ID encoding overhead.

A required checkpoint callback runs before the prompt and before each batch of permission cancellation/reply frames. The first record contains exact session identity and a pending prompt attempt, not proof of delivery. Subsequent records assert human-input evidence without clearing earlier reservations or holds. The caller must bind records to its target/turn and return only after durable persistence; callback failure prevents subsequent writes. The exchange stores nothing itself; the saved interaction hold below is the one implementation of this callback, and the [detached runner](#detached-runner) is its only caller.

The function is synchronous, creates no goroutines, and owns no process or stream closure. Context is checked between operations; the caller must use deadlines or close its transport to interrupt blocked reads/writes and must bound its checkpoint callback. This is a byte/count bound, not a wall-time guarantee. The caller must close or terminate on failure and must not automatically replay an ambiguous attempt. The exclusive connection is not reusable through this API because buffered data may extend past the terminal response. A returned turn establishes neither process exit nor task acceptance.

## Saved interaction hold

`Dir.AntigravityACPHoldCheckpoint` implements the exchange's checkpoint callback for one target directory and one caller-supplied turn identity. Each fact is its own small file beside the other turn files: `acp-prompt-reserved.json` when a prompt write is reserved and `acp-needs-user.json` when the runner observed a permission request and prepared its cancellation frames. Each holds only a version and the exact turn and session identities: no prompt text, permission option, tool detail or provider output. A file is written and synced under a private temporary name, then published with an exclusive hard link, so it is complete before it is visible and exists before the prompt frame or any cancellation frame leaves the process. That survives process exit and restart. It is not a power-loss or storage guarantee, the sync call is not fault-tested, and a filesystem without hard links fails closed. The temporary name is removed afterwards with a short retry. A `.acp-hold-*` file can still remain if the process dies first, or on Windows if a reader has the new record open at that moment; it holds the same two identities as the records, is never read, and is not cleaned up, because another process's unpublished file looks the same.

Since v0.5.0, `looptender status` and panel loop detail explain a recorded permission interruption for the selected Antigravity primary turn. In status JSON, `targetSession.permissionHistory` is `permission_observed` for a matching checkpoint and `unavailable` when the source cannot be verified. Unsupported targets omit the field, as do valid absences: no current turn, a turn with no needs-user checkpoint, and a turn recorded as never started or not yet confirmed when it has no exchange record. `unavailable` also covers states that cannot be bound to a confirmed worker: a cleared start, an exchange record beside an unconfirmed start, and, for a confirmed start only, a run record from an older build without liveness or a run abandoned after that start. A start abandoned before it was confirmed is recorded as never started and omits the field. A record written while status or assignment review reads makes that one read `unavailable`; the next read sees the settled records. The checkpoint precedes the writes, so cancellation delivery and the turn result remain unknown. Adoption or resume can occur later. The explanation describes the recorded turn and offers no reply to the earlier request. Status stores no additional permission data.

Nothing replaces or removes a published record. A reader therefore never blocks a writer, including on Windows, and no update can lose another. Because the reservation is an exclusive create, at most one exchange for a target is told it may write a prompt, whether the others are restarts or still-running duplicates. Human-input evidence requires the same turn's reservation, so two exchanges cannot leave records that disagree. The checkpoint and the reader apply one consistency rule: reservation, then evidence, then adoption, all naming the same turn and session. A reader takes records in the reverse of the order they are written: the turn's outcome before its hold, and adoption, then evidence, then the reservation. A turn that moves on between two reads is therefore seen at an earlier, consistent point and never as a disagreement, while records that really disagree are still refused. A prompt after human-input evidence, another turn, another session, and any unreadable, oversized, duplicated, non-regular, unknown-version or inconsistent record are refused and left as they are, so no frame is released on top of records the supervisor could not read. A refused restart has still sent `initialize` and session setup before reaching the checkpoint; a runner should read the record first. The records themselves never roll over: one directory holds one exchange. The [detached runner](#detached-runner) gives each turn its own directory and reconciles an unconfirmed reservation before it starts another. A reservation whose prompt was never written looks the same as one that was, and blocks the target equally.

An adapter that reads these records reports `DeferredInteraction` while the evidence is unadopted. Unlike a still-pending provider interaction, which the decision engine waits on, this maps to an awaiting-user hold with a fixed reason. On a tick that observes the target, the supervisor saves that hold in `control.json` before scheduled probes, redundancy, the progress fingerprint and recovery, as it does for pending lane input. The earlier tick gates still come first: an existing hold, the deadline, the send allowance, a configured no-progress check and a busy yield can each end a tick before observation, without a send and without this hold. After saving it, the supervisor calls the adapter's optional `AdoptInteraction`, which publishes `acp-hold-adopted.json` for the same turn and session.

Adoption is what separates an explicit resume from an automatic restart. While the hold stands, restarts neither observe nor send. If the supervisor fails after saving the hold but before adopting it, the evidence raises the hold once more after the operator resumes; the cost is a second resume, never a lost hold or a send. Once adopted, a resume is not held again by the same evidence. Resuming approves nothing and does not make the cancelled turn eligible to continue. Stop and pause are handled first and leave the evidence unadopted, so it still holds when they are lifted. A hold owned by another rule, such as pending lane input or a missing target, does not adopt it. An adoption file without the evidence it names is treated as unreadable rather than trusted.

Human-input evidence is recorded once per turn. Further permission requests while the same cancelled turn drains add nothing, also after adoption and resume; a runner must keep reporting that turn as running until its worker has exited. Handoff and switch-back reach an Antigravity target only through its send, which is refused while unadopted evidence stands, so a held target is never sent to. A deferred interaction does not request an early daemon check; it is held on the next ordinary tick.

Permission-hold fixtures exercise the real stream exchange and saved records, with supervisor ticks testing adoption and restart behavior against a stand-in agent. The registered detached runner reports the same observation for configured primary loops. Two live macOS permission-hold and manual recovery walkthroughs are now recorded [below](#manual-recovery-of-permission-held-local-tests); unattended permission recovery remains open.

## Detached runner

`runner.Antigravity` is an adapter type for one ACP conversation per target. YAML configuration and the adapter factory select it with `adapter: antigravity`; guided setup exposes `init --agent antigravity`. The configured executable defaults to `agy`, invoked with `acp --stdio`. Setup creates a disabled loop and does not attach to an existing IDE chat. It reports no usage limit or reset time ([Usage limits](#usage-limits) describes why) and is probed as [Routes and probes](#routes-and-probes) describes.

Each send starts one detached worker through the same wrapper the other runners use, and returns without waiting. The worker starts the agent in its own process group (Unix) or nested job object (Windows) with private pipes for stdin, stdout and stderr, drives one `ExchangeAntigravityACP`, and exits:

- **Private structured stdin and bounded stderr.** The prompt is written to the private prompt file, then framed as one ACP message on the agent's stdin. It is never an argument. The protocol stream is not stored; the agent's stderr is copied into a file capped at 64 KiB that nothing reads.
- **One turn per send, with bounded turn retention.** Send records a random turn identity in `acp-turn.json` and creates `acp-turns/<turn>/`. The saved hold records live there, so they stay create-once while later turns roll over to new directories; once a new turn is recorded, older turn directories beyond the current and immediately preceding turn are removed. The worker refuses to run for any turn but the one recorded last, and checks again before it writes its prompt and before it writes the target's shared exit record, so a worker overtaken by a later turn does neither.
- **Confirmed worker and unconfirmed recovery.** Before spawning the worker, Send records the turn's per-turn stop key in `acp-pending.json`; after spawning, it publishes `acp-started.json` with that key, or `acp-not-started.json` when no process could be created. The run record must carry the confirmed key. A turn with neither confirmation record is unconfirmed, so observation is unknown and every send is refused until cleared. Send holds a private `acp-send.lock` from before its first record until it returns, so a check that finds a turn with neither confirmation record while that lock is held reads the turn as starting (active), not as unconfirmed; a second send, or `ClearUnconfirmed`, is refused while it is held. Only a turn whose send has ended without confirming it is unconfirmed. A check whose reads straddle a send that ends meanwhile (an unconfirmed turn whose lock is then free, or a run record older than the turn it reads) reads everything again, up to three times, and still fails closed if the records disagree. `Stop` can still stop a live unconfirmed worker through its recorded stop key, and `ClearUnconfirmed` stops any running unconfirmed worker, waits for exit, preserves any saved session or unadopted hold, and writes create-once `acp-cleared.json` so a later send can roll over.
- **Checkpointed prompt attempt.** The hold checkpoint publishes `acp-prompt-reserved.json` before the prompt frame is written and `acp-needs-user.json` before any permission cancellation. After the exchange the worker publishes `acp-outcome.json` (turn, conversation and three booleans: returned, needs a person, failed) and then the agent's exit status.
- **Exact conversation resume.** The conversation identity is opaque and kept byte for byte in `acp-session.json`, written once from the first reservation. Every later turn resumes it; a turn that names another conversation is refused, and a saved conversation never falls back to a new one, also when [`agy` no longer has it](#a-conversation-agy-no-longer-has). If no prompt was ever reserved, nothing left the worker, and the next send may start a new conversation.
- **No duplicate sends.** A running turn refuses a send. An earlier turn whose worker is gone is rolled over, never replayed: a reservation without an outcome means delivery is unknown, the observation is an unknown error, and a later send is a new prompt in the same conversation.
- **Owned stop.** Stop writes a request for the live worker's per-turn key. The worker acknowledges it and, when the prompt has been sent, first sends ACP's `session/cancel` for that session and waits at most two seconds (less if `CancelTimeout` is shorter) for the agent to exit; an agent that answers the cancel has its stdin closed so it can leave by itself. The worker then ends both the agent's process group or nested job and its own group or job, whether or not the agent answered. Before the prompt is sent there is nothing to cancel, so the worker ends the groups at once. Once a stop is under way the worker records no new permission hold and publishes no exit code, and the cancelled turn is recorded as failed, as a stopped turn was before. Nothing but `session/cancel` is sent to the agent. A saved process ID is never signalled.
- **Saved hold.** After the worker has exited, unadopted human-input evidence is reported as `DeferredInteraction`, and a send is refused until the supervisor adopts it. A cancelled turn still running is reported as running until it drains or hits `CancelTimeout`. After adoption the turn is an ordinary unknown failure.
- **Fail closed.** Unreadable or disagreeing records (another turn, another conversation, a return without a reservation, a stray protocol output file) make the observation unknown with a fixed error and refuse sends.

An observation is idle only when the worker recorded exit 0, the reservation exists without human-input evidence, and the outcome says the turn returned. Everything else that is not running is an error: `refused` for the ACP stop reason `refusal`, `rate_limit` for the [ACP error `-32003`](#a-failed-turn-is-a-limit-only-when-acp-says-so), and `unknown` for the rest, with the [usage reading](#usage-limits) attached as evidence after a prompt error (other stop reasons, protocol failures, a killed or failed agent, a missing outcome) and [`unauthenticated`](#sign-in-needed-is-shown-never-acted-on) when the agent said sign-in is required. The worker writes `acp-turn-facts.json` beside the outcome with the session's model, whether the turn was refused or refused to start on an Opus model, the JSON-RPC error code when the prompt request was answered with an error, whether that error was a declared `Quota exceeded` and its future reset, whether session setup or the prompt was answered with `Authentication required`, whether a `session/load` after a failed resume was answered with `Session not found`, and when the turn ended; it holds no prompt or response text. Stderr and message text are never read.

Time limits: observing, sending and stopping inside a check do bounded file work and return; stop waits at most three seconds for the worker's acknowledgement, as for the other runners, and each honours a cancelled check; it does not wait for the cancel drain, which ends within two seconds of the acknowledgement. Inside the worker, four limits are enforced by terminating the agent's entire process group (Unix) or nested job object (Windows) and closing the pipes: session setup (`HandshakeTimeout`, default two minutes), individual stdin frame writes (`WriteTimeout`, default ten seconds, preventing pipe-buffer deadlock on large prompts), draining after a permission cancellation (`CancelTimeout`, default ten seconds, so a saved hold is surfaced promptly), and agent exit after the turn (`ExitTimeout`, default ten seconds); all four are configurable up to ten minutes. Active streaming turns are bounded per frame (1 MiB) and by permission-request count (64), not by a whole-turn frame or byte total.

<a id="what-blocks-registration"></a>

### Remaining permission and platform gates

Registration and guided setup are implemented. Per-message turn bounds, cancel-drain timeouts, process-group/job termination, unconfirmed-worker recovery, retention limits and write deadlines have fixture coverage. Registration does not close these remaining acceptance gaps:

1. **Questions asked in chat.** The gate advertises no elicitation, so an agent that needs an answer may ask in its message text and end the turn normally. That is indistinguishable from a returned turn, and a loop would wake it again instead of holding for a person. No typed evidence for this exists, and message text is never read.
2. **Permission rules that apply without a request.** Existing rules can allow or deny a tool with no permission request. The absence of a request therefore proves nothing about what ran, and only a request can raise the hold.
3. **Remaining installed checks.** macOS `agy 1.5.13` command, resume and stop evidence is recorded below. Live permission holds and manual same-session report completion are recorded below. Unattended recovery and installed Linux/Windows checks remain open. Native stand-in execution does not establish real provider behavior on those platforms.

Unconfirmed-worker recovery is exposed through `looptender session clear-unconfirmed -c loop.yaml`. It preserves saved session and unadopted hold evidence; clearing uncertainty is not task completion or permission approval.

## Live CLI verification (`agy 1.5.13`, macOS arm64)

Verified against an installed `agy 1.5.13` binary on macOS arm64 (2026-11-19):

- **`agy --version`** returns `1.5.13`.
- **`agy acp --stdio`** starts the ACP v1 stdio server (`Antigravity ACP Server 1.5.13`). Its `initialize` response returns `protocolVersion: 1` and advertises `agentCapabilities.sessionCapabilities.resume: {}`, matching `AntigravityACPGate`. Closing stdin exits cleanly with code `0`.
- **Two-turn exact resume (scratch temp dir):** `session/new` returned a 36-byte conversation ID and `session/prompt` returned `stopReason: "end_turn"` with exit `0`; a fresh `agy acp --stdio` process calling `session/resume` with that exact ID returned `stopReason: "end_turn"` (with cached read tokens confirming conversation continuity) and exit `0`.
- **Model-free `/usage`:** `agy --print /usage --mode plan --output-format json` returned `status: "SUCCESS"`, `num_turns: 0`, `command.name: "usage"`, buckets `gemini-weekly`, `gemini-5h`, `3p-weekly`, `3p-5h`, and exit `0`, matching the parser in `cmd/looptender/accounts_antigravity_quota.go`.

## Stand-in check (`agy 1.6.5`, macOS arm64)

On 2026-12-30 the installed `agy 1.6.5` was run as `agy acp --stdio` against a stand-in, with no sign-in and no request to the provider: a scratch home and temporary folder, a fake endpoint on loopback, and `sandbox-exec` denying every non-loopback connection, every write outside the scratch folder, and reads of the device's own Antigravity folder and keychains. The fake endpoint received no request, the CLI's own log shows its provider calls failing at name lookup, and the process exited 0 with nothing left running. The made-up login was a fictional `GEMINI_API_KEY` given through ACP `authenticate` by the test client, which Looptender itself never sends. The published CLI changelog ended at `1.5.30` on that date, so what changed up to `1.6.5` was read from the binary's answers, not from release notes.

- **`initialize`:** `protocolVersion: 1`; `agentCapabilities.sessionCapabilities` lists `resume`, `load`, `list`, `close`, `fork` and `additionalDirectories`; `auth.logout`; three `authMethods`. No `quota` capability. This is what `AntigravityACPGate` requires.
- **Signed out:** `session/new` is answered with JSON-RPC error `-32000`.
- **Options:** with the fictional key, `session/new` lists `configOptions` `model` (values such as `gemini-4-neon` and `gemini-4-carbon`, without an effort suffix), `thought_level` (`low`, `medium`, `high`, `xhigh`) and `mode`: the identifiers and value shapes `antigravity.model` and `antigravity.effort` set.
- **A conversation that does not exist:** `session/resume` is answered with `-32603` and a message only; `session/load` for the same identity is answered with `-32002`. Looptender opens with `session/resume` and, since this was seen, [confirms a failed resume with `session/load`](#a-conversation-agy-no-longer-has).
- **No network:** one fictional prompt got no answer in 90 seconds while the CLI retried by itself. Looptender has no whole-turn time limit, so such a turn reads as running.

Not checked on `1.6.5`: a real turn, `/usage`, `agy login --status`, permission requests, refusals and limits. Each needs the real account.

## Model and effort

`antigravity.model` and `antigravity.effort` name an ACP config option value, for example `gemini-4-carbon` and `medium` (the values `session/new` lists under `configOptions`, not the `agy models` IDs with an effort suffix). Before every prompt the worker sends `session/set_config_option` for each one that differs and waits for the agent to echo the requested value; a refusal or a different echo ends the turn before the prompt is sent. A resumed session starts on the agent's default model again (seen with `agy` 1.5.28), which is why the model is set every turn.

Whether or not a model is configured, the session's model is read from `configOptions`. If it is not reported, or it is an Opus model, the prompt is not sent and the turn fails as `unknown`; nothing reaches the model. An Opus model is shown with evidence code `model_not_allowed`, so the person sees why the loop holds. When a model is configured, the prompt is sent only if the last `configOptions` reported before it name that model, so an effort reply that reports another model also ends the turn. A `config_option_update` that changes the model after it was confirmed, including during the turn, fails the turn closed. Configuration naming an Opus model is refused at validation: Antigravity's third-party quota is too small to keep a loop going, so Opus runs on Claude Code.

## Usage limits

### A limit is read before a send

A usage limit is a fact of the provider's own usage figures, not of a failure. While an Antigravity session is idle (before its first turn, or after a turn that returned), the adapter checks the model-free reading `agy --print /usage --mode plan --output-format json` for the route's `antigravity.model` family before the next prompt is sent:

- **Fresh.** A reading at most ten minutes old is used. A reading polled by `looptender accounts usage` is reused when it is newer than the saved one and at most ten minutes old, it belongs to an Antigravity account on the inherited login whose catalog revision it was taken for, the route sets no `env` of its own, and no window in it is at 100%: the poll rounds to 0.1%, so a window that looks spent is read again exactly. Otherwise a reading is taken then. Either way it is saved as `acp-usage-reading.json` in the target directory, so an idle route is read at most once every ten minutes. A reading that cannot be saved is still used for that check, and the supervisor keeps it in memory while saving fails, so the bound holds. A failed reading is saved too and means no limit is known.
- **Strict.** The reading goes through the same checks and parser as `looptender accounts usage`. Only a window of the route's family (`gemini-5h` or `gemini-weekly` for `gemini-*` models, `3p-5h` or `3p-weekly` for `claude-*` and `gpt-*`) with exactly 0 left and a reset in the future counts. A stale, partial, failed or unparseable reading, or a route without a model of a known family, means no limit is known, and the prompt is sent as usual.
- **The route's own login.** A reading the adapter takes runs with the route's `cli` and `env`, so it reads the login that route's sessions use. A reused polled reading ran with the catalog account's `cli`, not the route's, and is used only for a route with no `env`, which inherits the same login. Each saved reading carries a digest of the route's `cli` and the program it resolves to, the names of the route's `env`, and the login context the account catalog binds to (the effective user, home and config locations, and the provider's credential and tool variables). A saved reading whose digest no longer matches is not used, and the route is read again. With one Antigravity login per device, every Antigravity route on the device shares it.
- **What follows.** A spent window makes the idle session a `rate_limit` that resets with the window (the later reset when both windows are spent), with evidence `antigravity_usage` / `usage_limit_reached`. Nothing is sent; the ordinary limit rules apply: wait if the reset is within `errors.wait_if_reset_within`, otherwise hand off to the next route. Running lanes still come first: while child work is running and no wake is due, the loop waits for it exactly as an idle route does, and the limit applies only when a wake or send would otherwise happen. A return waits for the `antigravity` probe to find room again after the reset.

A limit reached during a turn is noticed only at the next reading. That turn usually fails as `unknown` first and holds, as below; the limit is read at the next idle check after a person resumes or a later turn returns.

### A failed turn is a limit only when ACP says so

The one structured limit on a turn is ACP's `Quota exceeded` error: the `session/prompt` request answered with JSON-RPC error `-32003`, before any permission request in that turn, by an agent whose `initialize` answer advertised the `quota` capability (an object). That turn is a `rate_limit`, with evidence `antigravity_acp` / `quota_exceeded`. Its reset is `data.resetsAt` when that is an RFC 3339 time in the future and at most 35 days ahead; otherwise the reset is unknown and the [unknown-reset rules](operations.md#a-limit-with-no-reset-time) apply. Requiring `quota` is Looptender's rule, not ACP's: ACP reserves `-32003` for `Quota exceeded` and allows an agent to send it without advertising `quota`. Looptender is stricter because a restriction or policy block sent with the same code must never move work, and an agent that declared the quota extension is the only evidence it has that the code means an allowance. From an agent that did not advertise `quota`, `-32003` is an ordinary prompt error: `unknown`, with the usage reading as evidence. The capability does not prove the meaning: ACP has no field yet that separates a used-up allowance from an account hold. The worker keeps `quotaExceeded` and the reset (`resetsAtMs`, 0 when none) in `acp-turn-facts.json`. No usage reading is taken for a declared `-32003`. `data.poolId` and `data.meterId` are not read. The `1.5.28` binary has not been seen sending `-32003`, and `1.6.5` does not advertise `quota` in its `initialize` answer, so this rule cannot apply to it; this follows the ACP schema (`unstable_quota`) and is fixture-tested only.

Every other failed turn but a refusal stays `unknown`, which holds and never hands off, whatever the usage reading says. A refusal, a policy block, a sign-in failure or an account restriction therefore never causes a move; only the provider's own usage figures can. What `agy` returns at a spent quota is not documented. The 1.5.28 binary and its changelog point to a generic turn error: the `session/prompt` request is answered with a JSON-RPC error such as `-32603`, whose only other content is a message. Nothing in it tells a usage limit from a policy block, a sign-in problem or an account restriction, and the message is prose, so it is never read.

The model-free reading is still taken, to show the person what was spent. It is taken only when the `session/prompt` request itself was answered with a JSON-RPC error, before any permission request in that turn. It is never taken for a crash, an early exit, a stop reason (`max_tokens`, `max_turn_requests`, `cancelled`, `refusal`), a turn held for a person, or a turn stopped before its model was known.

- **One reading per failed turn.** The worker saves the error code and the time the turn ended in `acp-turn-facts.json`. The first check after the turn claims the reading in `acp-usage-claim.json`, runs `agy --print /usage --mode plan --output-format json` (the same reading, checks and parser as `looptender accounts usage`) and saves the result in `acp-usage-check.json`. Later checks use the saved result. A claimed reading that never finished is not taken again.
- **Taken soon after the failure.** No reading is taken more than two minutes after the turn ended, and one taken before the turn ended is not used.
- **Shown, not acted on.** The session's model picks the windows: `gemini-*` models use `gemini-5h` and `gemini-weekly`, `claude-*` and `gpt-*` models use `3p-5h` and `3p-weekly`. When a window has nothing left and resets in the future, the failure carries evidence `antigravity_usage` / `usage_limit_reached` and the spent window, but stays `unknown` with no reset time. A window can be spent by other work on the same login while the turn failed for another reason, so the reading alone does not prove the turn hit a limit.

### Sign-in needed is shown, never acted on

The [ACP guide](https://antigravity.google/docs/ide/extensions/acp) documents JSON-RPC error `-32000`, `Authentication required`, for requests made without cached credentials. When `session/new`, `session/resume`, a `session/set_config_option` or `session/prompt` is answered with `-32000`, before any permission request in that turn, the worker records it in `acp-turn-facts.json` and the failure carries evidence `antigravity_acp` / `unauthenticated`, so status and Studio show why the turn failed: sign in with `agy login`, then resume. Only the code is read; the message is not.

The turn stays `unknown`. It is re-prompted under `errors.max_reprompts` and then holds for a person like any other unknown failure, it never hands off, and no usage reading is taken for it. The other ACP adapters class this code as `auth`, which the decision engine may hand off on when a fallback is eligible. Antigravity does not: nothing in the answer separates a login that expired from an account the provider signed out, and only the provider's own usage figures may move an Antigravity route. Looptender never sends `authenticate` and never signs in. The fact is written only for such a turn, so a turn record without it reads the same on an earlier build.

### A conversation `agy` no longer has

A saved conversation is opened with `session/resume`. `agy 1.6.5` answers a resume of a conversation it does not have with `-32603` and a message, which says nothing structured, and answers `session/load` for the same identity with `-32002`, the code its [ACP guide](https://antigravity.google/docs/ide/extensions/acp) documents as `Session not found` ([design](design/antigravity-lost-conversation.md)). So when a resume is answered with any JSON-RPC error but `-32000`, and the agent's `initialize` answer advertised `loadSession: true` or `sessionCapabilities.load`, the worker sends one `session/load` for the same conversation on the same connection.

- **Only `-32002` answering that load is a lost conversation.** The worker records it in `acp-turn-facts.json`, and the turn is observed as a lost session with evidence `antigravity_acp` / `not_found_error`. The loop holds for a person at once with the [lost-session reason](operations.md#starting-a-new-conversation-on-purpose): no re-prompt, no handoff, no usage reading.
- **Anything else changes nothing.** A load that succeeds, fails with another code, replays more than 256 updates or names another conversation, a permission request meanwhile, or an agent that does not advertise loading leaves the turn the `unknown` failure it was. A conversation that loads after its resume failed is not continued: no prompt is sent on it. When that load fails with any JSON-RPC error other than `-32002` and `-32000`, the turn also records that [the saved conversation could not be opened](#a-saved-conversation-that-will-not-open).
- **Nothing new is started.** The load reaches no model and creates nothing, the saved conversation stays saved, and `session/new` is never sent in its place. A person starts a new conversation on purpose with [`looptender session reset`](operations.md#resetting-an-antigravity-target), then `looptender resume`. An older build does not read the reset record, so going back to one after a reset may resume the old conversation.

The fact is written only for such a turn, so every other turn record reads the same on an earlier build. Fixture-tested with a stand-in agent; the two error codes were seen from `agy 1.6.5` in a sandboxed stand-in run, and a conversation removed with `agy conversations clean` was not tried.

### A saved conversation that will not open

Unreleased; fixture-tested with a stand-in agent only. A conversation can still be in `agy`'s store and fail to open: `agy 1.6.5` answered both `session/resume` and `session/load` with `-32603` when the conversation's file had been replaced, emptied, cut in half or made unreadable (sandboxed stand-in runs; the [design note](design/antigravity-unopenable-conversation.md) has the table). The code does not say which, and the message is never read.

When the resume fails and the one `session/load` is answered with a JSON-RPC error whose code is neither `-32002` nor `-32000`, the worker records it in `acp-turn-facts.json` and the failed turn shows evidence `antigravity_acp` / `conversation_unopenable`. Nothing else changes: the class stays `unknown`, so the loop re-prompts under `errors.max_reprompts` with backoff (each attempt fails the same way without reaching the model, and a file that was only briefly unreadable recovers), then holds for a person. It never hands off and never starts a new conversation.

A person who sees that evidence can open the conversation with `agy --conversation` to check it, or start a new one with [`looptender session reset`](operations.md#resetting-an-antigravity-target) and then `looptender resume`. The fact is written only for such a turn, so every other turn record reads the same on an earlier build; an earlier build that meets such a record reads that turn without its facts, as a plain `unknown` failure.

## Routes and probes

An Antigravity loop may have `loop.fallbacks`, `loop.routes: standard` and `loop.switch_back`, and an Antigravity agent may be a fallback candidate, provided it names `antigravity.model` of a known family (`gemini-`, `claude-` or `gpt-`): the family decides which quota windows count. An Antigravity candidate, and an Antigravity primary with switch-back, must use the `antigravity` probe; another kind would skip its login, model and quota checks, so it is refused. An Antigravity route moves on only when the usage reading before a send shows its family spent (see [Usage limits](#usage-limits)); a failed turn on it holds for a person. An Antigravity candidate is taken under the ordinary [handoff](fallbacks.md#handoff) rules, caps and holds when another route reaches a limit.

The probe kind `antigravity` (the default for `provider: antigravity`) sends nothing to the model. `login --status` and `models` create no conversation; for the `/usage` reading only its reported `num_turns` of 0 is checked. It runs `agy login --status` (exit 1 is an `auth` failure), checks that `agy models` lists the model (with the configured effort, when the model has effort levels), and reads `/usage`: a spent window of the model's family fails the probe as `rate_limit` with its reset; no reading, or no window for the family, fails it as `unknown`. It does not prove the model answers. An Opus model is never probed healthy.

An Antigravity send only starts a detached worker, so most takeover failures happen after the handoff has already moved the loop: a model that cannot be set, an echo of another model, or an Opus default ends that first turn as `unknown` on the new route. The loop then re-prompts it under `errors.max_reprompts` and holds for a person with "error persisted after re-prompts"; it does not skip the candidate or return to the previous route. Only a send refused before the worker starts (for example an unadopted permission interruption, or a worker that could not be created) counts as a [rejected takeover](operations.md#rejected-takeover-briefs). When the worker was launched and its start could not be confirmed, the brief may be running, so the loop holds for a person at once and tries no other candidate.

The first handoff to an Antigravity candidate starts a new ACP conversation with the brief in that candidate's own target directory; later turns, and a later handoff to the same candidate, resume it. A switch-back to an Antigravity primary resumes its saved conversation; no test covers that yet. The probe does not read permission holds: a candidate holding an unadopted permission interruption can be probed healthy, and its send is then refused, which counts as a [rejected takeover](operations.md#rejected-takeover-briefs).

Guided `fallbacks add` adds Claude Code, Codex and BB fallbacks to an Antigravity primary that names its model; an Antigravity candidate is written by hand, as in [Candidates](fallbacks.md#candidates).

## Local and remote workspaces

The adapter starts `agy acp --stdio` on the device running looptender, using the configured working directory and that device's provider context. A remote Antigravity project is a separate execution environment: creating it or attaching a repository does not install either CLI or attach looptender to its chat. The current adapter has no remote-project selector or existing-chat attachment operation. Verify CLI availability on the intended device before setup; do not substitute a local path for a remote workspace.

## Configuration

`adapter: antigravity` is registered as a loop adapter and a fallback candidate adapter (`timing` and `switch_at` are rejected; `fallbacks` and `switch_back` need `antigravity.model`). `looptender` runs `agy acp --stdio` with optional `--sandbox`, `--agent`, and `--add-dir` flags, and **never** passes `--dangerously-skip-permissions`:

```yaml
version: 1
loop:
  name: example-antigravity
  state_dir: state
  adapter: antigravity
  antigravity:
    cli: agy           # optional; defaults to "agy"
    workdir: ./project # required
    sandbox: true      # optional; passes --sandbox
    agent: ""          # optional; passes --agent <name>
    add_dir: []        # optional; repeatable --add-dir (max 16)
    env: {}            # optional extra environment variables
    model: gemini-4-carbon # optional; set exactly before every prompt; Opus is refused
    effort: medium     # optional; the thought_level option
  prompt: Complete the fictional example task.
```

## Installed testing and debugging

After building and installing `looptender` from `main` (for example `go install github.com/looptender/looptender/cmd/looptender@main`, making sure `$(go env GOPATH)/bin` is first on `PATH` or invoking `$(go env GOPATH)/bin/looptender`):

1. **Create a standalone loop with guided setup (or write `loop.yaml`):**
   ```bash
   looptender init --agent antigravity --project /path/to/project --directory /path/to/loop-dir
   ```
   Or create `loop.yaml` directly as shown above.
2. **Verify CLI and loop diagnostics:**
   ```bash
   looptender doctor -c /path/to/loop.yaml
   ```
   Confirm `agy --version` resolves cleanly and review the capability/account notes.
3. **Verify model-free `/usage` account quota:**
   ```bash
   looptender accounts add --label "Example Antigravity" --provider antigravity --selection inherited
   looptender accounts usage --id <ID> --json
   ```
   Confirm `state: "reported"`, `source: "agy:/usage"`, `freshness: "provider_unknown"`, and the four Gemini / Claude-GPT windows.
4. **Scratch-directory two-turn, hold, and stop walkthrough:**
   - Create a temporary scratch directory and `loop.yaml` with `adapter: antigravity` and `antigravity.workdir` pointing to the scratch directory.
   - Enable the loop (`looptender enable -c loop.yaml`), run `looptender tick -c loop.yaml` for turn 1, wait for the worker to exit, and run `looptender tick -c loop.yaml` for turn 2; confirm `acp-session.json` holds the exact conversation ID and turn 2 resumes it.
   - Test a turn that requires a tool permission: confirm the loop enters `AwaitingUser` hold (`DeferredInteractionReason`) and does not send again until `looptender resume -c loop.yaml`.
   - Test `looptender stop -c loop.yaml -immediately` during an active turn and confirm the `agy acp --stdio` process group exits cleanly.
   - **Live installed walkthrough (2026-11-20, `agy 1.5.13`, macOS arm64):** verified `looptender accounts add`/`usage` (all 4 buckets reported), `looptender init --non-interactive --agent antigravity`, `looptender doctor -c` (`0600` config/task, CLI version `1.5.13`), `looptender enable -c`, turn 1 `wake` → `active` (no duplicate send) → `idle` with `0600` `acp-session.json` and zero stderr, turn 2 `wake` resuming the saved session, and `looptender stop -c <config> -immediately` stopping an active turn cleanly (`decision: stop; outcome succeeded`). Live permission-hold walkthrough and Linux/Windows installed checks remain open.
5. **Debugging turn state on disk** (under `<state_dir>/targets/primary/`):
   - `acp-turn.json` — current turn identity.
   - `acp-session.json` — exact opaque conversation ID written once on the first prompt reservation.
   - `acp-session-reset.json` — the turn whose conversation a person forgot with `session reset`; present only after one.
   - `acp-turns/<turn>/` — per-turn records (current and immediately preceding turn are retained; older turn directories are pruned automatically):
     - `acp-pending.json` — stop key recorded before worker spawn.
     - `acp-started.json` / `acp-not-started.json` / `acp-cleared.json` — worker confirmation/recovery records.
     - `acp-prompt-reserved.json` — durable prompt reservation written before the prompt frame leaves the worker.
     - `acp-needs-user.json` / `acp-hold-adopted.json` — saved permission-request hold and supervisor adoption.
     - `acp-outcome.json` — boolean transport outcome (`returned`, `needsUser`, `failed`; never prompt or response text).
   - `stderr` — bounded 64 KiB capture from `agy acp --stdio` for manual inspection (never parsed by `looptender`).
   - If a crash left a turn unconfirmed (`acp-pending.json` without `acp-started.json` or `acp-not-started.json`), the loop fails closed with `errAntigravityUnconfirmed` until cleared with `looptender session clear-unconfirmed -c loop.yaml`.

## Remaining acceptance gates

- Complete the remaining installed scratch-project checks (live tool permission hold + `looptender resume`) and test on Linux and Windows.
- Resolve chat-only questions without ACP elicitation (currently indistinguishable from a returned `end_turn`) and permission rules that allow/deny without emitting a request.
- Fallbacks both ways and switch-back run only against stand-in agents and CLIs; no real handoff to or from Antigravity has been observed. Existing graphical IDE-chat attachment remains a separate investigation.
- A conversation `agy` no longer has [holds as a lost session](#a-conversation-agy-no-longer-has), and [`session reset`](operations.md#resetting-an-antigravity-target) starts a new one on purpose: fixture-tested only; a conversation removed with `agy conversations clean` has not been tried.
- A second Antigravity login on one device is not supported: `agy` keeps one login in the system keyring and offers no way to choose one per launch.

## Verification

`go test -race ./internal/adapter/runner -run '^TestAntigravity'` exercises fictional streams and stdin envelopes: non-ASCII/control-character round trips, encoded-size bounds, exact identity, partial output, every documented terminal state, conflicting exits, malformed/duplicate output, and typed-looking model/tool text that must not influence classification.

`go test -race ./internal/adapter/runner -run '^TestAntigravityACP'` covers fictional handshake/new/resume exchanges, string/numeric request correlation, cancellation and sticky input evidence, stop reasons, malformed/duplicate/wrong-session evidence, Unicode identities, long streaming turns alongside per-frame/permission/pre-prompt/cancel-drain bounds, and model-text isolation.

`go test -race ./internal/adapter/runner -run '^TestAntigravityACPExchange|^TestAntigravityACPFrameReader'` additionally exercises fragmented streams, a two-way in-memory pipe peer, prompt/hold checkpoint ordering and failures, short writes without replay, EOF/truncation, local-input preflight, long streaming turns and per-frame/cancel-drain limits.

`go test -race ./internal/adapter/runner -run '^TestAntigravityACPHold'`, `go test -race ./internal/decide -run '^TestDeferredInteraction'` and `go test -race ./internal/supervise -run '^TestDeferredInteraction'` cover the saved hold, concurrent reservations, adoption, and restart resilience; `go test -race ./internal/adapter/runner -run '^TestAntigravity(HoldReadsRecordsPublishedBetweenItsReads|ObserveReadsATurnThatEndsBetweenItsRecords)$'` pins the read order. `go test -race ./internal/adapter/runner -run '^TestAntigravityCheck'` covers a check during each stage of a send and a send that ends during a check.

`go test -race ./internal/adapter/runner -run '^TestAntigravityRunner'` runs the detached runner against a stand-in ACP agent across two-turn exact resume, permission holds, `CancelTimeout`, `WriteTimeout`, descendant process-group/job termination, 64 KiB stderr cap, `acp-turns/` pruning, `ClearUnconfirmed` recovery, and malformed record rejection on macOS, Linux, and Windows CI.

`go test -race ./internal/supervise -run '^TestAntigravityRunnerSupervise'` and `go test -race ./internal/adapter/conformance -run '^TestAntigravityRunnerKeepsTheContract'` run full supervisor ticks and the shared adapter conformance suite directly against `runner.Antigravity` with a stand-in ACP agent: two-turn exact resume across rebuilt adapters, permission-request hold/adoption/resume, unknown error non-failover, owned stop, and all applicable adapter conformance contracts (with zero known gaps, including `bounded-output`).

`go test -race ./internal/adapter/runner -run '^TestAntigravityACPGate(SetsModel|SkipsOptions|FailsClosed|RefusesOpus|RecordsRefusal)|^TestAntigravityFamilyLimit|^TestAntigravityRunner(ReadsUsageOnce|SetsConfiguredModel)|^TestAntigravityUsageCheck'` covers exact model and effort setting, the Opus refusal before any prompt, refusal recording, the family window rule, and the single bounded usage reading after a prompt error that never becomes a limit, against a stand-in ACP agent and fictional readings.

`go test -race ./internal/adapter/runner -run '^TestAntigravity(ACPGateRecordsSignInNeeded|RunnerShowsSignInNeededAndNeverMoves|FactsKeepTheEarlierShapeUnlessSignInIsNeeded)$'` and `go test -race ./internal/supervise -run '^TestAntigravitySignedOutTurnDoesNotHandOff$'` cover the sign-in evidence: `-32000` at session setup and at the prompt, other codes and a held permission left alone, no usage reading, no handoff with a confirmed fallback, and a turn record that keeps its earlier shape otherwise.

`go test -race ./internal/adapter/runner -run '^TestAntigravity(ACPGateConfirmsALostConversationWithOneLoad|RunnerHoldsALostConversationAndNeverStartsAnother|FactsRecordALostConversationOnly)$'` and `go test -race ./internal/supervise -run '^TestAntigravityLostConversationHoldsAtOnceAndDoesNotHandOff$'` cover the lost conversation: one `session/load` after a failed resume, `-32002` alone as lost, every other answer left `unknown`, no prompt, no new conversation, an immediate hold and no handoff with confirmed fallbacks.

`go test -race ./internal/adapter/runner -run '^TestAntigravityReset'` and `go test ./cmd/looptender -run '^TestSessionResetAcceptsAnAntigravityTarget$'` cover `session reset` for an Antigravity target: a new conversation on the next send, nothing sent by the reset, checks that do not restore the old one, the lost-conversation hold cleared, each refusal, and an incomplete reset that fails closed until it is finished.

`go test ./internal/probe -run '^TestAntigravity'` runs the model-free probe against stand-in `agy` scripts (Unix only), and `go test -race ./internal/supervise -run '^TestAntigravity(PrimaryAtASpentWindow|PrimaryWithRoom|CandidateTakesOver)'` keeps an Antigravity primary after a prompt error whether or not its family's window is spent, and hands off to an Antigravity candidate in a new conversation, through supervisor ticks with a stand-in ACP agent.

`go test -race ./internal/config -run '^TestAntigravity'` and `go test -race ./internal/adapter/factory -run '^TestFactoryBuildsAntigravityRunner'` verify YAML defaults, path resolution, route-list and model constraints, JSON schema definitions, and factory wiring.

## Manual recovery of permission-held local tests

On 2026-11-21, two authorized bounded local report tasks on macOS with `agy 1.5.13` and a Looptender binary built from `25fcb250` each made one send and recorded `needsUser=true`. The next check adopted awaiting-user; a subsequent check made no additional send. The worker's exit 0 did not override the structured permission evidence.

A person opened each saved session using `agy --conversation <saved-session-id>`. Each initially showed an interrupted turn, rather than a pending permission card. The person requested continuation of the original bounded task and reviewed the required permission. Both reports were written, and each completion command succeeded after permission for writing its loop state outside the workspace. Independent file read-back confirmed `completed=true` and `awaitingUser=false`. The reports listed documented verification commands; neither project's test suite was run.

This verifies manual same-session recovery, not unattended ACP recovery. The original cancelled requests' tool/action details were not retained, so the later completion-command approval cannot identify or replay the original request. A permission handoff still needs actionable bounded evidence and a supported continuation path. This walkthrough did not test owned stop, install into a remote workspace, attach an existing IDE chat, or change blanket permission rules.

Completed controls retained the historical `openQuestion`, even with awaiting-user cleared. Do not resume a completed test to remove that history. A different coordinator loop can remain held independently: continuing its chat is not an explicit supervision resume. A person's reviewed resume clears that loop's hold; client labels may lag until their next refresh.
