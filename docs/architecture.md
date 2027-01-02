# Architecture

Looptender is a headless, harness-neutral operations layer for coding agents:
it keeps long-running agent work going across your apps, accounts and limits.
Its product direction is to coordinate what runs next, when and where it runs,
and which configured resources it uses, while keeping progress, problems and decisions
visible. Local supervision is the current delivered foundation.
Its current engine is a supervisor, not a repository-working agent: beside a
running session, each tick decides whether anything should be sent, stopped,
escalated or moved under the rules below. Earlier released v0.2.0 executables
use the `keepgoing` name.

[Unified automation management and scheduling](design/orchestration-policy.md#unified-automation-management-and-scheduling-planned)
are planned capabilities: management of supported external schedules and opt-in
Looptender-owned schedules for explicitly new/adopted jobs. Federated and hybrid
integration designs must preserve a single execution owner per job. Current
loop-check timers and managed services are not a general job scheduler. This
product direction changes no package boundary, execution ownership, job adoption,
conversation-creation permission or runtime invariant here; those require a
dedicated reviewed contract before implementation.

## Rules that do not bend

- **Never change a project's code.** The tool reads Git metadata to detect progress. It never writes to a checkout of a repository its agents work in, and never commits, pushes or merges there. The one exception for supervision is `lanes spawn`, which creates a branch and a git worktree for a [Looptender lane](native-lanes.md) and nothing else. Outside supervision, `cortex pack apply`, also offered at the end of `cortex init` in a terminal, adds the [starter rules](cortex-pack.md) named or confirmed on that run to its own marked section of the project's `AGENTS.md`, and never stages or commits; no check or daemon runs it. It may write its own files (memory and records) to a repository a person has set aside for that purpose; nothing does so yet.
- **Structured signals only.** Session state and error class come from exit codes, JSON fields, HTTP status, or provider events. Transcript and message text is never read for a decision. Stderr from agent commands is never parsed for session state or error class, with one exception: the Sessionpipe wake reads at most the first 4 KiB of `sessionpipe ask` stderr only to map its refusal line to a code from a fixed set, and keeps nothing else. Separately, the Antigravity quota read checks the agent CLI's `--help` output, stderr included, only to decide whether that CLI is supported.
- **Unknown is conservative.** An unknown state means no action. An unknown error class means bounded re-prompts and then a person, never a handoff, unless that person says the error was a limit.
- **Confirmed before relied on.** A fallback receives the loop only after passing an exact-target probe in the same tick, and only while the redundancy rule is met. One exception: a [usage-aware timing](configuration.md#timing) step on the first route's own account and thread is not probed before a step; timing judges that account's windows from recorded readings, and a limit on the step is handled by the failover rules as on the first route.
- **Stop and pause win.** Once the loaded configuration is verified, a stop is handled before anything else on every tick, even while the loop is paused, disabled, completed, or awaiting a person, and even when the fingerprint or health files cannot be read. Paused, disabled, completed, or awaiting-user without a stop means the provider is not even queried and no probe runs.
- **Lanes are acted on in four cases only.** A lane (a direct child conversation of the supervised BB thread) is retried only when the loop opted in with `bb.children.retry_errored`: BB is asked to retry the failed turn of a lane a check saw working, by reference, within per-check, per-lane, per-day and per-episode bounds. A lane is stopped only when a person asks with `stop --lanes`. After a handoff, [the retry BB itself queued](fallbacks.md#replace-blocked-child-lanes) on a lane stopped at a usage limit is cancelled just before that lane is replaced, and likewise just before a lane is moved to another model in the fourth case (unreleased). With [`bb.lanes: same`](fallbacks.md#move-lanes-at-a-limit-too) on a step a person listed, a lane that stopped at a usage limit is given that step's model in its own conversation and told once to continue, and is [put back](fallbacks.md#lanes-go-back-again) on its earlier model, without a message, once that limit has passed; one whose last turn failed at a limit is [told once to continue](fallbacks.md#a-stopped-lane-goes-on) for that turn, on its earlier model when that is free again or where it is when its limit has reset (unreleased). Another loop's lane is left to that loop in all four. Apart from that one fixed message, looptender never messages a BB lane; it never creates one or moves one to another conversation, and reads only typed fields of a lane's event log, never message text.
- **A sandboxed session can only ask for a hold or for completion.** A Codex coordinator that cannot open the control lock writes one [await-user request](native-lanes.md#a-codex-coordinator-asks-for-a-person) to its loop's request folder, the one part of the state folder Looptender adds to a loop's Codex sessions, with or without lanes. The supervisor sets that hold at its next check, at most once, and never when the loop is stopped, paused or already held. The request can clear or change nothing. A [completion request](native-lanes.md#a-codex-loop-says-it-is-finished) in the same folder works the same way: the supervisor records the completion through the direct command's code, and refuses it when any hold, an await-user request, or a change to the controls, goal, task or session came first. The program also takes both requests [for a BB thread, from the BB plugin](native-lanes.md#a-bb-threads-request-through-the-plugin), bound to the thread the loop runs in and its owner; BB does not confirm that thread, and the records say so. A lane request there is refused unless a person enabled lanes for the loop.
- **Looptender lanes are started only on request.** A [Looptender lane](native-lanes.md) is requested only by `lanes spawn`, run by the loop's own session or a person, or by a request file in the loop's own request folder, which Looptender makes writable only for the loop's Codex sessions; a person enabled lanes for the loop with both caps and was shown the folders the lane may write and what of their own provider configuration applies. The command starts the lane itself, or, for a request in that loop's request folder, the loop's supervisor starts it once, after a check whose decision and send leave nothing held, re-reading the loop's control record just before the start, and before the request expires. No check or daemon starts a lane nobody requested, and a loop stopped, paused or held when its control record is read just before the start starts none, except that a person at a terminal can still start one with `lanes spawn` on a loop that is paused, held or not enabled, never on a stopped one. An unknown start holds that lane and is never retried. A check reads a lane's structured turn result and its handoff document, never its output, and wakes the parent once per finished lane. An observed Sessionpipe loop runs lanes only on the [lane routes](native-lanes.md#lanes-for-an-observed-coordinator) a person configured for it, which are never routes of the loop; its own session is told by the harness's session ID variable (a cooperative check) and counts as an agent's session for the control record read just before a start; a finished lane sends that session nothing, and it reads the result with the read-only `lanes wait`. Once a lane has settled, a writing check writes its [record](native-lanes.md#records) once, from those records, facts `lanes spawn` saved before the session started, and the lane's Git files read directly (no Git command runs at check time); `report.md` and the handoff are hashed as bytes, not read. For a loop where a person turned signing on, the same check signs the publishable bytes it just wrote, from memory, with the device key a person created; a signature that cannot be made leaves the record unsigned and changes no decision.
- **Missing control means disabled.** A tick must never wake an agent nobody asked for.
- **Pure decisions.** The decision engine is a function from inputs to one action, with a table test per rule. Side effects live in adapters and the tick orchestrator.

A manually created successor with separate loop state has no inferred relationship to its predecessor. `transfer supersede` (since v0.4.0) records an explicit source-only fence: `supersededBy` disables the effective control gate and blocks resume/enable/takeover while retaining stop and every existing hold. It neither reconciles tasks nor acts on the successor or lanes; see [manual successor limits](transfer.md#retire-an-obsolete-loop-after-a-manual-move).

## Packages

```
tools/continuity/memory.py   canonical manual inspection and complete structured brief, using the canonical core
internal/memoryresources    pure validation of binary-embedded generated Python resources; command-only use
tools/continuity/core        canonical Python WORK/checkpoint/coverage validation and bounded filesystem reads; source-only, outside BB
cmd/looptender               CLI: start, service, tick, daemon, status, open, context, timeline, goal, decisions, assignment, registry, client status/pause/stop/prepare-resume/resume/review/apply, build list/replace/undo, dock, panel, studio, telegram, transfer, control, fallbacks, report, adapter check, pr-backlog, pr-ready, ci-wait, net-retry
internal/legacyretire       explicit manual legacy retirement: private attempt journal, application guards and Darwin native observer; no replacement launch
internal/textfile           whole bounded regular-file reads for setup task imports; raw bytes only, caller-owned text policy
internal/config             a loop's configuration file (looptender.yaml, or keepgoing.yaml) and fallbacks.yaml: loading, defaults, validation; at load it reads a Claude Code route's account settings.json by names and base-URL host, and the account router's pointer state read-only, to compare a route's billing; doctor alone also reads that settings.json's permissions
internal/envvar             the environment variables' two names: LOOPTENDER_X, and the earlier KEEPGOING_X
internal/billingenv         the one list of variables that can bill a headless Claude Code or Codex turn away from the subscription: doctor's notices, the turn audit's environment filter, and what a headless Claude Code turn or check, or a scheduled Codex session, drops from its inherited environment; names only, no values
internal/billing            a route's billing basis (subscription, metered, local), the key-shaped variable names refused in a Looptender env, and the pure comparison of a declared basis with a Claude Code account directory's settings.json, read by names and the base URL's host only; it imports no other Looptender package but billingenv
internal/userdir            the per-user directories and their name: looptender, or keepgoing where one already exists; the explicit move between them
internal/sessionopen        pure provider table for opening a headless loop's saved session in a provider's app or terminal, and the rule that every way waits for a held loop with no running turn; command and Studio only, never imported by internal/decide or internal/supervise
internal/goaltext           a confirmed goal's text, stored once with its digest and checked before each send
internal/prompt             opt-in current-goal context for wake and handoff messages
internal/displayname        pure shared display-label selection and identifier masking; no I/O or decision authority
internal/decide             the pure decision engine, including the metered-route spend rules (allowance, daily ceilings per route and per loop, unknown spend, the spend class)
internal/spendlog           a loop's spend.json: one record per turn on a metered route, written before the turn starts and settled with its estimated cost, under its own lock; it decides nothing
internal/wakecache          pure labels for an idle wake against the prompt cache (evidence, no decision)
internal/loopcontext        the supervision context a session may read: built purely from configuration, control and state
internal/servicebudget      pure opt-in service-entry decisions and bounded platform clock evidence; command layer owns journal IO/locks
internal/admission          per-computer load admission settings (admission.yaml): loading, validation and default level
internal/supervise          one tick: observe, probe, decide, act, record
internal/ask                Ask: its own ask/ files (config, usage, transcripts), the provider-neutral engine interface and its Claude Code engine, the read-only MCP tools over Studio documents, cite checking, and validated non-executing action proposals
internal/nativelane         Looptender lanes: lanes.json (own version), spawn into a worktree, settle from structured results and the lane's handoff, write-once lane records (RFC 8785 JSON), read-only lookup of the commits a handoff lists as evidence
internal/recordsign         the device's lane-record signing key (macOS Keychain through /usr/bin/security, else a 0600 file) and the Traceweave draft-5 statement and DSSE bundle over a record's bytes; signs only bytes it is handed, sends nothing
internal/worklog            canonical provider-neutral per-lane event log (events.jsonl, actions.jsonl, mode 0600), isolated ACP/Claude Code/Codex/Grok Build/raw-fallback adapters and contract tests; UI and explicit person actions only, never imported by internal/decide or internal/supervise
internal/workdiff           strictly read-only, bounded per-lane Git diff, file stats and branch/dirty reader with symlink/path containment; Studio API only, never imported by internal/decide or internal/supervise
internal/workcheckpoint     turn-boundary checkpoint packet builder and mode-0600 atomic artifact store (checkpoints.jsonl); explicit person-confirmed Studio handoff only, never imported by internal/decide or internal/supervise
internal/remote             Studio remote access over tailnet: WebAuthn passkey pairing, sessions, per-action confirmation, policy, rate limits, and metadata-only audit
internal/relay              the end-to-end encrypted relay protocol, R0 fixture spike only: Noise IK and IKpsk2 over the standard library, padded frames, the pairing link, and a device engine that records what it would do and acts on nothing; imports no other Looptender package, and nothing imports it
internal/cloud              online Studio prototype client, off by default: the field list from schema/cloud-push.schema.json, the pure payload builder and masking, cloud.json and its status files, device secrets, signed pushes and the refusals of docs/cloud-protocol.md; imports only the standard library and the schema, never loops, holds, routes or Cortex
internal/adapter            the Adapter interface and the code-to-class mapping
internal/adapter/bb         BB threads over the bb CLI's JSON
internal/adapter/process    any session described by three commands
internal/adapter/runner     headless turns, run detached; one Spec per agent (Claude Code, Codex); also the person-started check of an installed Claude Code version, against a fake loopback endpoint in the macOS sandbox. internal/config keeps its result (claude-versions.json, under its own lock)
internal/adapter/contract   the runner contract as data: one declaration per registered adapter of start, resume, prompt, completion, waiting, errors, limits, stop, self-supervision and continuity; imports nothing from looptender and grants nothing
internal/adapter/factory    builds the adapter for an agent definition
internal/adapter/conformance  the adapter contract as cases that run against any adapter; used by the test suite and by `adapter check`, which runs only the case that reads; see adapters.md
internal/probe              one tiny real request to confirm a candidate works
internal/health             probe evidence and the redundancy rule
internal/routeplan          pure Route Ladder planner: worst-state rung badge precedence, Armed summary, and What-if failover simulation from saved route/account/probe/limit records; no IO
internal/allowance          usage reading history per window instance and the projection at reset; pure
internal/accountuse         cross-loop account-use summary: login-fingerprint grouping, stated/observed/unknown loop attribution, 5-hour and weekly projections, and shared-account warnings; pure and read-only
internal/poolplan           pure supplied-evidence account-allocation preview; no IO, authentication, reservation or runtime caller (poolplan.md)
internal/timing             usage-aware timing: the step decision (pure) and its input from state and health records
internal/contextwindow      context-threshold reset: the decision (pure), previewed by status only; nothing acts on it
internal/handoff            the brief a fallback receives
internal/report             selected webhook, Telegram or explicit BB push reports plus diagnostic delivery history
internal/telegram           outbound-only Telegram Bot API client, one-time pairing primitives, atomic 0600 pairing/token state, the record of failures that stop notices, redacted alert/status/resume-review formatting, compact Pause/Stop/ticketed-Resume callback codec, and per-loop private-chat topic helpers
internal/incident           bounded typed tick/control/retarget history; diagnostic only
internal/evidence           pure, allowlisted diagnostic source/code metadata
internal/registry           explicit private local loop references; independent of loop controls
internal/loopmsg            messages between loops: person-allowed directed pairs and one bounded mailbox per receiving loop under `userdir.State("messages")`, with their own lock; read by the tick's send seam for queued counts only, never by internal/decide
internal/inbox              user-level deduplicated cross-loop notice log (`inbox.jsonl`, `inbox.lock`) under `userdir.State()`, bounded and independent of the loop state format
internal/goalinbox          pure rules for a goal a person saved for pick-up (design/goal-inbox.md): the ready phrase, admission and caps, an offer's states, the confirmation decision, and the goal as a review shows it; no I/O, no clock, nothing imports it yet
internal/notesource         pure rules for Apple Notes as a place to write goals (notes-source.md): the listing the Notes app is asked for and its strict parse, which notes have their text read (new, changed, or ten minutes quiet; never shared or locked), and whether an offered note still stands; no I/O, no clock. The command layer (`cmd/looptender/notes_source.go`, `notes_reader.go`) asks the Notes app through `osascript` and keeps `notes-source.json` under `userdir.State("notes-source")`
internal/claim              a person's claims: claims/<kind>.json (mode 0600 in a 0700 directory, its own claims.lock, refused not waited on, atomic replace), versioned records with a generation; only the session kind today; the engine sees one fact, held or unreadable
internal/away               a person's away state: `userdir.State("away")/state.json` (mode 0600 in a 0700 directory, its own away.lock, atomic replace) and `history.jsonl`, versioned with a generation, and the questions agents queued (`queue.jsonl`, texts under `questions/`); the pure state machine and ceilings, and the return summary built from typed record inputs, and the fixed wake line; a check reads it only for digests and that line, and internal/decide never does
internal/reply              a person's replies to one loop: replies.json (mode 0600, control lock, atomic replace), caps, expiry, text removal and the delivery frame; the engine sees only a count
internal/rundiscovery       pure run identity/boundary contract; no IO
internal/rungraph           graph.json: persisted run references, attempts and links; diagnostic only
internal/control            control.json, goal.json and migration-review.json: holds, BB ownership/transfer fences, private goal revisions, serialized updates
internal/cortexskills       pure untrusted skill-header projection and observed-file/content comparisons; explicit offline command only, no IO or discovery authority
internal/cortexrecall       pure term selection and byte bounding of supplied memory files for the agent-invoked `cortex recall`; no IO or authority
internal/turncheck          standing-commitment phrase and correction-cue matching, Claude Code transcript readers (tail and forward) and a memory mtime check for the opt-in `cortex check-turn`; no model calls, writes nothing
internal/turnaudit          `cortex audit turns`: no-model turn selection, capped batches to a small model through the `claude -p` adapter, and proposal files under the memory directory's `.proposals/turn-audit/`
internal/cortexrecords      pure optional Markdown record validation and conflict-preserving private preview; explicit command only, no IO or authority
internal/cortexjournal      pure memory-journal entries for safe memory writes: the `by` shape, stamp line, digests and unattributed-write comparison; no IO, never note text
internal/cortexgaps         pure structural memory check: decision-record note references, plus the index check's missing-target and unindexed-note findings; paths and links only, with left-out marks judged by the caller, no IO or authority
internal/cortexpack         pure built-in starter rules and the planned `AGENTS.md` section: which bytes change, and whether a person edited it; no IO, used only by `cortex pack`
internal/cortexplacement    pure index proposals for `cortex index propose`: usage events, notes and records in, lines to add, remove or swap out, with evidence and reasons for proposing nothing; also judges which notes marked `left_out_of_index` may stay out, for `cortex index check` and `cortex check`; no IO or authority
internal/cortexsync         pure metadata-only Cortex sync manifest builder and case-collision-aware diff (`BuildManifest`, `Diff`); no IO, no network, no credentials, no prose
internal/codexreach         which folders a loop's Codex routes can write by their configuration, and whether a repository's Git folder or settings, or a state directory, is among them; reads paths and Git's settings listing, writes nothing
internal/gitexec            every Git command Looptender runs: isolated settings, and the private Git folder that status and diff read through
internal/pathlinks          every place a path passes through: each symbolic link on the way, and where it ends; reads links only, writes nothing
internal/state              state.json, sends.json, progress.json, runs.jsonl, the progress fingerprint, and read-only worktree listings
internal/window             weekly time windows
internal/lock               named advisory locks for ticks, daemon, controls, and services
internal/lock/admission     fixed-file Cursor sender reservation/nonmutating query and matching migration probe
internal/snapshot           read-only opens and atomic replacement that do not block each other on Windows; `Lstat` and `Stat` that read a file's identity at once, for every check that a file or folder was not replaced; used for the records in the state directory that one command replaces while another reads; also where the records a check saves (state, the send ledger, controls, the incident and delivery journals) are flushed to the device before they are published, which only a test binary can turn off
internal/shellline          commands printed for a person that set or clear environment variables: POSIX shell text, or PowerShell on Windows
internal/testexec           test-only installer for shell stand-in CLIs; see testing.md
internal/testtemp           test-only: moves the temporary folders a Codex sandbox may write away from the test's own files
internal/testaccess         test-only privacy check and read-only folder that work on Windows too; see testing.md
internal/testkill           test-only way to kill a process and recognise that it was killed, on Windows too; see testing.md
internal/testnpm            test-only stand-in for a program npm installed, a `.cmd` file on Windows, and the check that every outside program is started through winbatch; see testing.md
internal/testask            test-only stand-in for the provider program of an Ask turn: it reads Ask's tools through the turn's own server, starts a program that outlives it, and can load another tool or keep running
internal/winbatch           how a batch file, a person's or one npm installed, is started on Windows, so that `cmd.exe` keeps the path and each argument in one piece and runs nothing else; refuses what cannot be passed; no effect elsewhere
internal/proctree           starts a program so that everything it starts ends with it: on Windows a job the program joins before it runs; elsewhere a plain start
internal/owneronly          a temporary folder only its owner, and on Windows the system and administrators, can open; and whether another account can change a file on Windows
internal/scenario           test-only scenario suite that drives the built binary, and its stand-in for bb, claude and codex; see testing.md
internal/daemoninfo         private loopback diagnostics and authenticated shutdown transport for a running daemon
internal/netretry           retry only while the network is down
internal/ciwait             wait for CI on an exact commit
internal/prready            bounded read-only head/base/check/review evidence; conservative readiness subset
internal/outcome            pure delivery stages of one PR (implemented to verified) from GitHub, install, git ancestry and verification evidence the command reads
internal/router/route       the account router's decision, pure: which subscription serves a request of a conversation; nothing uses it yet (design/router.md)
internal/router/front       the account router's forwarding front: one fixed upstream per provider (Claude Code at the root, Codex mounted under /codex), a bounded wait for a decision, unchanged pass-through on any failure; what it knows of a provider is a Profile; standard library only, reads and writes no file
internal/router/limits      a provider's limit headers (Claude Code's and Codex's), as the front reports them, read into the routing decision's windows; pure
internal/router/core        the account router's deciding process without the outside: the routing decision, what the front reports, and an interface for logins that nothing here implements
internal/router/channel     the private channel between the front and the router: a Unix socket in a directory closed to everyone else, the peer checked to be the same user; Unix only
internal/router/loopcert    the front's loopback certificate: a self-signed leaf that cannot sign others, valid for loopback names only
internal/router/pointer     what sends a session to the front: for Claude Code, text edits of a settings file (point, un-point by rewriting with the secret taken out and rotated, remove with the original bytes restored, or without its own keys when the file was edited since; point again after the pointer check sent it direct); for Codex, a profile file of looptender's own that a launch opts into
internal/router/standin     test-only stand-in for a provider's API that records header names and the shape of a credential, never a value
```

## Source-only project continuity

`tools/continuity/core` owns the existing WORK, checkpoint and coverage schemas.
Pure validation and JSON hashing live in `validation.py`; bounded private/source
reads live in `files.py`. The WORK/coverage modules retain their existing pure
projections and explicit file operations. `tools/continuity/inspect_work.py`
exposes only the manual read-only check, requiring Python 3.9+ on macOS/Linux.
It runs without BB, and is not called by a tick or daemon. Supplied captures are
not live authenticated evidence; unknowns, source bounds, version-1 checkpoint
validation and existing check exit semantics are unchanged.

The optional BB skill scripts are compatibility entrypoints into a deterministic,
digest-checked archive of these canonical modules. The host inspector embeds the
same archive. The generator checks source/output drift; missing or damaged skill
packaging refuses rather than falling back to another implementation. Explicit
BB commands and delegation journal code remain in the plugin adapter and import
only the shared primitives; the continuity core imports neither adapter. There
is no second work ledger, scheduler, capture producer or automatic semantic edit.

`tools/continuity/projection.py` adds a source-only, pure diagnostic projection
on top of these canonical WORK/coverage reports. Its `run` boundary reads only
explicitly selected files and their pinned sources; `inspect_projection.py`
prints the result without writing a receipt. It joins the same declared source
inventory for omissions and retains bounded finding history through unavailable
evidence. It owns no work register, capture producer or continuation authority.
The optional plugin archive does not include this projection, and existing
host checks keep their current output. No tick, daemon or lifecycle listener
calls it. See [project work continuity](project-work.md) for command and packaging
limits.

The manual native memory command embeds nine exact canonical source resources
and a bound manifest through `internal/memoryresources`. A deterministic generator
owns only copies and artifact metadata; semantic code remains in `tools/continuity`.
Projection fingerprints still read the unchanged staged filesystem layout. No BB
archive or command dependency is included. Normal `go build`/`go install` carry
the committed payload; CI/release check generation drift before builds.

Only the command boundary selects an interpreter and creates private, per-call
staging. Package import, normal config parsing and supervision perform no resource
verification, Python execution or WORK reads. Cleanup of the exact owned tree
precedes forwarding any result; replaced or unknown identities refuse without
recursive removal. See [memory packaging limits](project-work.md#native-memory-preview-inspection-and-brief-source-only).
Packaging preserves binary-only relocation/replacement ownership and adds no
installer, service, schedule or automatic semantic writer. The optional
`config.Memory` resource binding is pure shape/validation/resolution in the config
package. Selected-config inspect/brief opt into strict `LoadCaptured`, pin
one original spelling and bracket canonical execution with bounded recapture of
all source identities and the resolved binding. Expected WORK identity is checked
inside the existing Python acquisition, not a parallel Go parser. No config
writer, runtime consumer or all-loop enrollment follows from this reader.

## A tick, end to end

1. Take the tick lock. If another tick holds it, exit 75. The command layer verifies the calling BB owner or the running daemon's bound ownership generation, then compares the loaded config/fallback source bytes with their private in-memory SHA256 snapshots before provider work. A mismatch or unverifiable source skips the operation, including stop execution, without changing runtime records. Early polls, retargets, and manual probe execution share this guard. Reload and retry; see [loaded configuration checks](operations.md#loaded-configuration-checks). This serializes only with writers sharing the tick lock, not arbitrary external edits.
2. Load control, state, and the active target. The target is `primary` or a fallback id.
3. If a stop is requested, observe the active target and stop it once if it is running. If the stop was asked to cover the lanes (`stop --lanes`), also walk the target's verified descendants within fixed bounds and stop the running ones (`internal/supervise/lanestop.go`; the rules are pure in `internal/decide/lanestop.go`), recording each stop first. Record and end the tick.
4. If disabled, paused, completed, or awaiting a person, record and stop here.
5. If the configured absolute deadline is reached at tick start, persist/report an awaiting-user hold before provider work. Existing controls and stop win; in-flight checks and running turns are not cancelled. Then check the configured send allowance before provider work; exhaustion holds, unavailable accounting fails closed. When a no-progress timeout is configured, verify and persist Git evidence before provider work; elapsed time without changes holds, unavailable evidence fails closed. Stop and existing holds skip this observation. Otherwise, if a yield command reports other work, record and exit 75. Then read [load admission](operations.md#load-admission): at or above this computer's admission level, new provider work is deferred for this check. The pure `decide.GateAdmission` turns a wake, nudge, re-prompt, handoff or switch-back into none; lane recovery, model steps, scheduled probes and replacement lanes are skipped; and `reserveSend` refuses any other send before recording it. Observation, recording, stops and holds go on as usual.
6. Observe the active target through its adapter. If it cannot be observed, record and take no action. Verified pending child input is decided and escalated here, before probes or fingerprinting; it persists an awaiting-user hold and reports child IDs without touching the parent.
7. Inside the time window, run any scheduled probes that are due, within the daily cap. In v0.2.0 they run only in time the [check time budget](operations.md#check-time-budget) has free, are skipped while the [connectivity check](operations.md#network-outages) fails, and wait until after the decision when a handoff is already due. The active target and candidates in its quota group are skipped, so probes never spend the pool the loop is using.
8. Evaluate redundancy among eligible fallbacks. Eligible means enabled, not the active target, and not in the active target's quota group. Report a change into or out of the degraded state.
9. Update the progress fingerprint, then run the decision engine.
10. Act. A wake or re-prompt starts or steers a turn. For an adapter that implements `adapter.TurnRetrier` (BB), a re-prompt of a session in a `network`, `overloaded` or `unknown` error re-runs the failed turn by reference instead of sending the prompt; the pure rule is `decide.RecoverBy`. A nudge is queued behind the live turn. Awaiting-user flips the control file. A handoff tries healthy candidates in order. For each one it writes the brief, runs an exact probe, runs the adapter's activate step, and sends the brief. A brief that cannot be written ends the handoff before any candidate is touched. The first success becomes the active target. A wake, nudge or re-prompt that is being sent also carries one fixed line per loop that left [messages](operations.md#messages-between-loops) for this one (`internal/supervise/loopmessages.go`), after the decision and without changing it. They are marked carried just before the send and put back in the queue if the send fails; when the mailbox cannot be read or written, nothing is carried and `loop-messages.json` records why. An ordinary wake may also end with the [no-lanes-running line](operations.md#no-lanes-running): `decide.LanesLineDue` is a pure function outside `Decide` with its own input type, called after the decision (`internal/supervise/laneline.go`), so the engine cannot read those facts. If no candidate can take over, the ordinary error rules apply to the current target. When no other move was made and the engine wakes an idle session whose turn ended, usage-aware timing may first apply a step to the loop's own BB thread (recorded before the thread is changed; stop and pause re-read just before), and the wake then goes to the new route. Earlier, after the holds, the session claim and the observation, a thread that may not match the route on record (an unsettled step, or a route that left the configuration) is set to it, between turns only and when the time budget allows.
11. On live non-dry-run checks after action and own observation, scan registered peer loops read-only via `state.ScheduleOf` (failing open on missing/unreadable shared files, ignoring self/held/archived/running peers), claiming overdue episodes atomically in `<user state>/looptender/inbox.jsonl` so the winning observer sends one `peer_overdue` report and clearing episodes once peer checks resume.
12. Save state and health, append an event to `runs.jsonl`, send any subscribed reports, and print the result.

## Adapters

An adapter implements `Name`, `Observe`, `Send`, and `Stop`. Every `Observe` and `Send` of a check runs under the tick lock, and the headless runners rely on it: starting a turn is not single-flight on its own (two starts at once never run two agents at the same moment, but each can run its turn in sequence), and a read made outside the lock while a turn is being started can see it as crashed for a moment. It may implement `WakePoller` to consume structured lifecycle notices between daemon ticks under the same tick lock. The supervisor honors control holds and checks the resulting observation with the pure decision engine before requesting an early tick; polling itself never sends or probes. It may also implement `Activate`, which runs before the first message after a handoff or switch-back, when a usage-aware timing step is applied, and when a thread is set back to the route on record. The BB adapter uses it to set the thread's model and effort. An adapter that reports saved evidence of a cancelled interaction (`DeferredInteraction`) may implement `AdoptInteraction`; the supervisor saves the awaiting-user hold first and calls it only afterwards, so unadopted evidence holds again after a restart. No registered adapter reports it yet; see the [Antigravity foundation](antigravity.md#saved-interaction-hold).

- **bb** reads `bb thread show --json`, discovers direct children with a parent-filtered listing including hidden threads, verifies each child with `thread show` (from which only the child's status, parent, title and `providerId` are read; the title is for the panel's display, the provider is held in memory for the opt-in lane model record, whether or not that key is set, and no decision uses either), checks its structured interaction status, and reads the parent's new log events when no confirmed child input already requires a hold. Verified pending child input requires an awaiting-user hold. For a parent that is not in error, verified active children and incomplete child discovery or interaction queries suppress prompts and switch-back in the pure decision engine; a parent in error gets its error rules (handoff, limit wait, re-prompts) regardless. Stop and control holds retain precedence. No child is spawned or managed. Separately, and only for a handoff to a candidate with `bb.new_thread`, the adapter can create one thread with `bb thread spawn`, read a thread's project and environment plus its structured title metadata for creation-time naming (v0.4.0), and list a place's threads to find one by its generated title; `internal/supervise/newthread.go` saves and counts the intent before the spawn, looks the thread up by title after any failure that does not prove the request never reached BB, and holds the loop for a person when it cannot be found. For a handoff or switch-back between two routes on the loop's own thread where one opts in with `bb.switch_in_place`, the adapter reads the thread's status, queue, background agents, `providerId` and `executionOptions` (model, reasoning level, permission mode) with `bb thread show`, runs one `bb thread update` with only the model and reasoning level, and reads the thread again; the pure `decide.InPlaceBefore` and `decide.InPlaceAfter` turn the two readings into a verdict, and the supervisor holds the loop for a person on an unconfirmed one ([switch in place](fallbacks.md#switch-in-place-on-the-same-thread)). bb returns events oldest first, so the adapter keeps a cursor in `targets/<id>/bb-cursor.json`. On the first tick it pages through the whole log once. After that it reads only events newer than the last one it saw, folding them into a running summary: the latest turn start, the latest error since then, the latest rate-limit window, pending interactions, and the latest structured child outcome notice. The daemon uses new child outcomes for early idle checks, with the persisted sequence preventing replay. It classifies errors from `provider/error` events, using their category, HTTP status, and provider code, and from `system/error` codes. Only errors after the latest turn started count. A `willRetry` flag means BB is already retrying, including while status remains active, so looptender waits. The flag counts only while fresh: within `bb.retry_signal_ttl` of the newest notice on an errored thread, of the newest provider or system log event on an active one (requested input does not count), or of a rate-limit notice's structured reset. After that the observation reports the notice as expired and ordinary error or stall handling applies. The supervisor passes its check time to the adapter, so the observation and the decision share one clock. Queued input does not clear that flag; matching provider message/terminal metadata or a new turn does. Incomplete retry scans suppress prompts and target moves without hiding an active stop target. A versioned cursor rebuild handles old summaries once without replaying child wakes. The supervisor persists target-scoped ordinary stall grace after observed active recovery; it leaves Git evidence, spent nudges and hard bounds unchanged. See [retry handling](operations.md#bb-retry-and-stall-handling). A blocked `provider/rateLimits/updated` window with a future reset marks the thread rate limited and supplies the reset time. The adapter also implements `adapter.ContextReader` with `bb thread context <thread> --json` for the supervised thread only; a check records the reading and a bounded history for `status` after its action, and nothing decides on it ([context window reading](operations.md#context-window-reading)). A lane's log is read in three cases only, each an opt-in. With `bb.children.retry_errored` the adapter is used as `adapter.LaneRecoverer`: it re-verifies one errored direct child, reads the typed fields of that child's log with the same cursor (no message text, summaries kept under a hash in `bb-lanes.json`), and runs `bb thread retry` on it. With `bb.children.record_models` (v0.4.0) it is used as `adapter.LaneModelReader`: for a verified direct child it reads the first events of the log once (`bb thread log <id> --json --limit 8`, output over 1 MiB refused) and decodes only `execution.model` and `execution.reasoningLevel` of the first turn request; that event also carries the request's input, which is fetched with it and never decoded, kept or shown. The supervisor records the result in `lane-models.json` after the check's decision and action (`internal/supervise/lanemodels.go`), and nothing decides on it. With `bb.lanes: same` on a step it is used as `adapter.LaneMover`, also when the other two are off: it reads the same typed fields of the log of a direct child that stopped in error, with the same cursor and `bb-lanes.json`, and derives from them the turn that failed (its request, start and error), the model and effort that turn ran on and every blocked window. While a limit on the whole login is kept from such a log, it also reads the log of the lane that showed it once that lane is no longer in error, only for when its last finished turn started. That reading is separate from the wider one lane recovery uses. With none of the three no lane's log is read. The rules are pure (`decide.LaneVerdictFor`, `decide.PlanLanes`, `decide.LanesAllowed`); the supervisor applies them in `internal/supervise/lanes.go`, and `internal/supervise/lanemoves.go` moves a lane at a limit; no other code acts on a lane.
- **sessionpipe** (v0.3.0) observes one session from a tier-0 sessionpipe file sink: it reads at most 4 MiB a check from its saved position, keeps an allowlist of event types and protocol words in `targets/<id>/sessionpipe-read.json`, and observes the session without sending by default. With `sessionpipe.children: observed` (v0.7.0) it also counts, from the same file, the sessions that name the observed one as `parent_id` or `delegated_by`, as child work (`ActiveChildren`, `ChildrenUnverified`), keeping their ids only as digests and acting on none ([observed children](sessionpipe.md#observed-children)). By default the decision engine never wakes, stops or moves this target. With [wakes enabled](sessionpipe.md#waking-an-observed-session-opt-in), the adapter can send the loop prompt to the idle session through `sessionpipe ask`. With `sessionpipe.limits_file`, a person's opt-in, it also matches events in a separate tier-1 file by metadata and turn end reason and reads the usage windows and the error class of a turn (`internal/adapter/sessionpipe/limits.go`), kept in `targets/<id>/sessionpipe-limits.json`; a known limit starts a wait. If wakes are enabled, [one wake can follow a known reset](sessionpipe.md#one-wake-after-a-limit-resets). A declined turn holds for a person. Neither case moves the session. See [observed sessions](sessionpipe.md#observed-sessions) and [limits from a tier-1 file](sessionpipe.md#limits-from-a-tier-1-file-opt-in).
- **process** runs a status command that prints a small JSON object. A non-zero exit maps through `exit_codes`. An unmapped one is a failed read unless the command also prints state `error`; a failed read is state `unknown`, not an error of the agent ([when the status command fails](configuration.md#when-the-status-command-fails)).
- **cursor** (v0.2.0) reuses the detached runner for standalone primary loops, with a bounded NDJSON lifecycle parser, matching initialization/terminal session identity and known zero exit required for turn completion. It reads prompts through stdin and preserves exact resume IDs. Missing or ambiguous identity blocks resumption. Print failures stay unknown; no fallback or switch-back path is enabled. See [Grok Build contract](cursor.md).
- **claude** and **codex** start one headless turn per send as a detached process. The process writes its stdout and exit code into the target's directory, so a short-lived tick never waits for a turn. The next tick reads the result: the `is_error`, `subtype`, and `api_error_status` fields for Claude Code, and the event types for Codex. Each new turn resumes the saved session. On macOS, Linux and Windows, a detached copy of looptender runs the turn. Each wrapper receives a fresh random stop key, withheld from the agent environment. Stop writes a bounded private request and waits for its matching fresh acknowledgement; it never signals a saved PID. The live Unix wrapper is its own process-group leader and signals that group; the Windows wrapper retains an unnamed job handle containing itself and its descendants and terminates that job. Both avoid a saved-PID validation-to-signal race. See [owned cancellation](operations.md#owned-headless-cancellation) for legacy, crash and receipt limits.

## Runner contract

v0.2.0 (roadmap K1). A command-line agent that runs one turn per process is described by one specification, `runner.Spec` in `internal/adapter/runner/spec.go`. Claude Code and Codex are on it. This section lists what the code shares and what it keeps per agent, as the code is.

**Common to every runner** (`runner.Dir` and `runner.Headless`; nothing here names an agent):

- The detached turn: a copy of the looptender binary runs the agent, so a check never waits for a turn. It records `run.json`, `stdout`, `stderr` and the exit code in `targets/<id>/`. Turn completion (v0.4.0) drains the wrapper-owned stop watcher and closes prompt/output handles before exit publication and finishing cleanup, all under the existing exclusive turn lock. Completed Status sampling uses shared mode on that same lock, rereads the generation and samples its exit/output while setup is excluded; a held exclusive lock remains running even with exit present. After releasing its lock the completing wrapper performs no more shared turn-file IO. Legacy PID interpretation and bounded crashed-finisher recovery remain. This changed wrapper contract requires handshake protocol 3 (previously 2), without a record-schema change. The probe fences new launches only; already-running protocol-2 publishers can still write after unlocking and require coordinated completion before upgrade.
- The prompt, written to a private file and given to the agent on standard input. It is never in argv.
- Session storage: one saved identifier per target, read before a turn and saved after one. Since v0.4.0, exact-resume runners report SessionLost for a finished/crashed attempt without a usable identifier and refuse direct replay. The existing explicit reset fence permits one fresh attempt without clearing supervision holds; a wrapper marked abandoned before agent startup retains its retry path. Missing or malformed turn evidence is not inferred to be a completed attempt.
- The phases `never_run`, `running`, `finished` and `crashed`, and what each means: never run is idle, running is active, crashed is an unknown error.
- For a finished turn: healthy only when the agent reported completion **and** the exit code is zero; otherwise an error with the class the output gave, or `unknown`.
- Refusing to send into a running turn, the owned stop through the live wrapper, environment overrides, output bounds and the runner's own exit evidence.

**Per agent** (the fields of `runner.Spec`):

| Part | Claude Code | Codex |
| --- | --- | --- |
| Name, default provider, default CLI | `claude`, `claude-code`, `claude` | `codex`, `codex`, `codex` |
| Account directory variable | `CLAUDE_CONFIG_DIR` | `CODEX_HOME` |
| Settings read from the loop | `cli`, `workdir`, `model`, `effort`, `permission_mode`, `max_budget_usd`, `extra_args`, `env` | `cli`, `workdir`, `model`, `sandbox`, `skip_git_repo_check`, `writable_roots`, `network_access`, `extra_args`, `env` |
| Start argv | `-p --output-format json` and flags | `exec --json` and flags, `-` last |
| Resume argv | adds `--resume <id>` before the extra arguments | inserts the `resume` subcommand, turns `-s` into a `-c sandbox_mode=` override, and puts the id before `-` |
| Prompt | standard input | standard input |
| Result reader | the last `result` object: `is_error`, `subtype`, `api_error_status`, `terminal_reason`, `session_id` | the JSONL event stream: `thread.started`, `turn.completed`, `turn.failed`, `error` and their codes |
| Structured limit lookup | none | the app-server's rate-limit snapshot, asked only when a failure is unclassified and identity recovery is not required |
| Probe | `-p` with `stream-json`, no tools, one turn; judged by the result object; the initialization message is dropped from kept output | `exec --json --ephemeral`, read-only sandbox; judged by `turn.completed` or `turn.failed` |

**The reading.** A result reader returns a `Reading`: the session identity, whether the agent reported completion, whether it reported waiting on a person, the error class (or `unknown`) and structured evidence. It reads structured fields and the exit code only, never prose, and has no side effects. The shared runner turns a reading into an observation the same way for every agent. `Waiting` is carried to the observation's awaiting-input flag only for an agent that declares structured waiting-on-person; neither ported agent does, and a stand-in specification tests both cases.

**Capabilities.** Each specification declares what the agent does itself and reports in a structured form: retries itself, fails over itself, schedules itself, has child work, exact resume, can be stopped, structured errors, structured waiting-on-person. False means "not established", not "known absent". Both ported agents declare exact resume, can be stopped and structured errors, and nothing else: the repository holds no evidence for the rest. Two parts of a specification already have an effect: structured waiting gates the awaiting-input flag, and the [capability matrix](adapters.md) takes each ported agent's decision inputs from `Spec.ObservationInputs()` (state, error class, evidence and, since v0.4.0, SessionLost for both; the reset time for Codex, which has the limit lookup). Its tests fail when a specification gains an input the table does not list, or when the shared runner refers to an observation field no specification can declare. Every declaration is tied to the code it describes by a test, so it cannot drift before K2 relies on it:

- the setting names are exactly the YAML keys of the agent's settings struct;
- the provider and default CLI are what configuration gives a loop that sets neither;
- the shared runner builds nothing for a prompt it cannot pass, and refuses to stop an agent that does not declare it can be stopped;
- exact resume means the resume command carries the saved session and the first one does not;
- structured errors means a coded failure is classified and comes with evidence;
- child work, stop, exact resume, structured errors and structured waiting agree with the capability matrix's rows;
- each ported agent's real runner is run over a healthy turn, a coded failure, an uncoded failure and unreadable output, with the limit lookup answering "blocked", and the observation fields it set must be exactly the table's inputs.

Retries itself, fails over itself and schedules itself are vocabulary for agents that supervise themselves (K3). Nothing acts on them, and a test refuses a registered agent that declares one.

### One contract for every adapter

`runner.Spec` describes agents that run one turn per process. The runner contract in `internal/adapter/contract` states the same questions for every registered adapter, whatever its transport: how a turn starts and how a later turn continues the conversation, how the prompt is passed, where completion, waiting on a person, error classes and limit resets are read, how a turn is stopped, what the agent does itself, and which continuity and transfer operations it supports. It is data, imports nothing from looptender and is read by no decision.

| Adapter | Transport | Resume | Prompt | Stop | Structured errors · waiting · limit resets |
| --- | --- | --- | --- | --- | --- |
| Claude Code | turn per process | exact session | stdin | owned process | yes · no · no |
| Codex | turn per process | exact session | stdin | owned process | yes · no · yes (app-server lookup) |
| Grok Build (`cursor`) | turn per process | exact session | stdin | owned process | no · no · no |
| Antigravity | protocol session (ACP over stdio) | exact session (`session/resume`) | inside `session/prompt` | owned process | no · yes (permission hold) · no |
| BB | host thread | the configured thread | stdin of `bb thread tell` | `bb thread stop` | yes · yes · yes |
| Generic process | status commands | the resume command's | stdin | the stop command, if configured | yes · yes · no |
| Sessionpipe | observed events | none | none (opt-in wake only) | none | yes (opt-in tier-1 limits file only) · yes · yes (opt-in tier-1 limits file only) |
| Agent defined in configuration | turn per process | as declared | as declared | as declared | as declared |

Continuity is declared operation by operation, each `supported`, `unsupported` or `not-established`: same-session continuation, attaching to a conversation looptender did not start, explicit transfer (BB only), a structured successor link (BB's handoff into a new thread) and host coordination of lanes (BB only). A declaration grants nothing: controls, holds, budgets, ownership and every rule above still apply, and a refusal or restriction never moves work whatever a contract says. A session identity in a contract is never an owner; a non-BB coordinator's authority comes from its loop's local claim, not from its runner session.

Tests in `internal/adapter/conformance` tie each contract to the code: the set of contracts is the set of registered adapters; Claude Code's and Codex's contracts equal their `runner.Spec`; structured waiting and limit resets agree with the observation fields each adapter is tested to set; structured errors, exact resume, stop, child work and host coordination agree with the capability matrix; and the conformance suite takes every subject's declarations from its contract, so `declared-matches` fails a contract that claims more than the adapter keeps (a failing control checks that). An agent defined in configuration is run with a fictional definition and stand-in, and takes its declarations from that definition's capabilities, since each definition declares its own. The [Sessionpipe fixtures](adapters.md#the-adapter-contract) check observation and structured waiting against private fictional tier-0 events. A separate fixture opts into `wake_only` and checks one delivery to a stand-in for `sessionpipe ask`.

**Registry.** `runner.Specs()` lists the built-in specifications; `runner.Resolve` also builds one from a definition. These read from it: the adapter factory, `internal/probe` (argv, verdict, kept output and the limit lookup), the saved-session check in `status`, the run graph's session link, and guided `fallbacks add` (account variable, existing logins, default quota group and the probe for a BB provider).

These still name agents and were left, with the reason:

- `internal/config` (the adapter list, defaults, validation, probe-kind defaults and probe settings) and both JSON schemas. `runner` imports `config`, so `config` cannot read the registry, and each agent's settings are a typed struct with its own YAML keys.
- `init` and the guided `fallbacks add` flow: they build those typed settings and carry per-agent wording.
- `internal/incident`'s allowed adapter names: a storage allowlist that should change deliberately.
- `doctor`'s version pattern, and the account variables `CLAUDE_CONFIG_DIR` and `CODEX_HOME` written out in `doctor` (where it reads an agent's CLI, account and working directory) and in `init` (where it builds an agent from an account directory). Both switch on the typed settings, so they were left with them.

**Partial Grok Build port (since v0.5.0).** The `Cursor` adapter (`cursor.go`) for Grok Build retains its concrete
adapter and now uses an unregistered turn specification for the shared
stopped-turn reader and identity admission. `ReadCrashed` opts into parsing an
already bounded crashed stream to recover an initialized identity, never
completion. `Reading.UnsafeSession` refuses admission before metadata is read.
The optional internal identity policy separates a bounded metadata read from
pure admission; nil preserves the existing Claude/Codex/custom behavior,
including opaque identifiers and session replacement. Publication stays in the
existing callers: Headless retains its guards, reset fences and completed
restore, while `Cursor` retains its own session writer. The
operation-race correction serializes both concrete Cursor methods with an
exclusive per-target `cursor-operation.lock` from before sampling through
session admission and final launch-version publication. The transient shared
turn sampler and Headless restoration exception are unchanged: Cursor never
writes under shared turn ownership. Send reserves admission before bounded
operation acquisition; Observe queries
admission before and freshly under operation ownership. Narrow incomplete-only
initialization finishes before operation ownership. Lock order is tick (when
held), sender admission, operation, then transient turn ownership; wrappers use
only turn ownership. Stop does not
take operation ownership and remains available for an existing owned wrapper,
without cancelling a future prelaunch send. See [the operational limits](cursor.md#operation-ownership-unreleased).


`Cursor`'s per-instance private Spec also supplies a send-only missing-session
policy to the shared admission gate. Nil policy retains the generic
exact-resume/reset/abandoned-turn rule; a lost saved identity refuses before any
policy, and a generic reset cannot bypass `Cursor`'s version rule. Observation
uses the data-only recovery predicate and never invokes this policy. `Cursor`
still owns its observation mapping, launch-version record and narrow
version-specific fresh-start refusal. Never-run Observe returns idle without
inspecting the session; never-run Send checks it before launch. `Cursor` gains no
registry entry, probes, limit lookup, usage reader, reset or conversation-key
interface. Full Headless/registry adoption and roadmap K1 remain unfinished. Antigravity has an unregistered runner of its own that no loop can select; see the [Antigravity foundation](antigravity.md#detached-runner). BB and process targets are not one-turn-per-process agents.

**Agents defined in configuration (roadmap K2, v0.2.0).** A loop or fallback may set `adapter: custom` and describe an agent looptender has no built-in runner for. `internal/config/custom.go` holds the definition and its validation; `internal/adapter/runner/definition.go` turns it into a `runner.Spec`, so it runs through the same shared runner, probe and factory as Claude Code and Codex. See [an agent defined in configuration](configuration.md#an-agent-defined-in-configuration) for the format.

To make room for it the contract no longer assumes a built-in agent:

- A specification never sees the configuration. `runner.Resolve` reads a registered agent's typed settings, or a definition's values, into `runner.Settings` (the four every runner needs, the rest by name), and `Spec.Argv` takes those.
- A limit lookup returns the general `runner.Limits`; `CodexLimits` is an alias for it.
- A probe's usage reading and its source are fields of the specification, not a table keyed by agent name.
- A probe with no configured executable uses the specification's default, not the probe kind. The usage identity keeps its earlier fingerprint, so stored readings stay valid.
- The exit code is part of each reader's "completed", so a definition can name its own healthy exit codes.
- A specification may bound the output that is read (`MaxOutput`) and may take its prompt from the private prompt file with an empty standard input (`PromptFile`). What a turn's standard input is, is an explicit start parameter that the environment cannot change.
- A turn that ended waiting on a person is reported as a deferred interaction until the supervisor has saved the awaiting-user hold (the existing `InteractionAdopter`), then no longer. After a person resumes, the turn is read by its other rules and the next send continues the session.

What a definition cannot express, by design or for now:

- Anything read from prose. A field is compared for equality with a declared code, and a value that is not shaped like a code is absent.
- State spread over several event types. One object is selected (the last, or the last whose field has a given value) and every rule reads that object; the session may select its own.
- Codex's limit lookup (a JSON-RPC exchange with a second process) and Claude's usage and credential-expiry readings. A definition's limit lookup is one command printing one JSON object; no usage reading or credential expiry is taken from a defined agent.
- Retries, failover, scheduling and child work. Validation refuses those capabilities because a definition gives no way to observe them. They are the subject of K3.
- A resume that needs a setting passed differently, beyond what a second argv can say.

## State directory

Runtime records live in `state_dir`, outside any repository. Managed service definitions additionally live in `~/Library/LaunchAgents` on macOS or `$XDG_CONFIG_HOME/systemd/user` (default `~/.config/systemd/user`) on Linux:

| File | Owner | Purpose |
| --- | --- | --- |
| `control.json` | operator, via control commands | enabled, paused, stop, stopLanesAt, awaitingUser, completed, note, ownership, pendingTransfer, bbTarget |
| `goal.json` | operator, via goal commands | bounded private specification history, stable goal identity and owning loop; independent of controls/completion |
| `decisions-record.json`, `shared-rules-record.json`, `feedback-records.json`, `memory-dir.json` | operator / setup | pointer-only references (`lstat`-only, no symlinks, outside Git checkouts and loop state directories) to a loop's decisions record, shared rules record, feedback records file and project-scoped memory directory; never opened or read by supervision, surfaced by pointer in `prompt_goal` wakes and handoff briefs |
| `claims/session.json`, `claims/claims.lock` | `looptender claim session` (a person sets it; a person or the session releases it), `archive` | a person's [claim on the loop's session](operations.md#a-person-in-the-loops-session): kind, loop, start, end, `by`, generation, release time and who released it; the check reads it before observing and again in `reserveSend` before every send to the session, withholds every send while it stands, and holds the loop for a person when it is damaged, not in force (no end, more than 12 hours after `at`, a future start) or its folder is a link or open to others; outside the adopt schema roots, so no state-format change |
| `replies.json` | `looptender reply` and the check, under `control.lock` | a person's [replies](operations.md#answering-a-waiting-loop): id, size, SHA-256 digest, surface, the owner generation and target each was written for, times and status, mode 0600 with atomic replacement; the text is kept only until it is handed to the adapter (24 hours longer when the outcome is unknown, failed or not sent), metadata 30 days; outside the adopt schema roots, so no state-format change; never read to decide anything beyond a count |
| `sends.json` | the tool | versioned total reserved send attempts while `max_sends` is enabled; independent of diagnostic state, saved before adapter sends under the tick lock |
| `progress.json` | the tool | versioned Git source/fingerprint hashes, last verified change, observation time and excluded duration (time on hold, time between checks that both read an observed chat as closed, and time before a person's Resume renewed the limit) for the optional no-progress timeout, independent of diagnostic counters |
| `progress-holds.json` | control updates | most recent 64 intervals paused or awaiting a person, for the [no-progress timeout](operations.md#no-progress-timeout) |
| `agent-unread.json` | the tool | while checks cannot read the agent: the target, since when, the number of checks, the kinds of cause and the delivery of its report; removed when the agent is read again. No provider text; never a decision input |
| `quiet-loop.json` | the tool | while [no turn finishes](operations.md#when-no-turn-finishes): the target, since when, the kind of cause and the delivery of its report; removed when a turn finishes or the loop is held. No provider text; never a decision input |
| `agent-pending.json` | the tool | while checks read the agent as `pending`: the target, a hash of its session, since when, the last such check and the number of checks; removed when another known state is read. Never a decision input |
| `lane-progress.json` | the tool | with `progress.lanes`: an identity of the target and its session, when its continuous record began, the last verified direct-lane list (hashed lane keys and execution states) and lanes that left it with when they left (together at most 200, oldest departures dropped first), the newest lane activity seen, the check that held the loop, the lane activity that last extended `progress.json`, the extensions used, when the last was made, the last Git progress before them and when a check last saw Git progress; never lane ids, titles or text |
| `lane-slots.json` | the tool | with `progress.lane_slots`: a version, a digest of the working lanes the last [free lane slots notice](operations.md#free-lane-slots) was about, and when; written before the send; names no lane; outside the adopt schema roots, so no state-format change |
| `lane-moves.json` | the tool | with `bb.lanes: same` on a step: a version; by keyed lane hash, when each lane was last seen working and the last move of each lane (its phase, the failed turn as a request hash and two log positions, the number of the send it was counted as, the step, both models (the same one when a lane was only told to continue), whether it went up to an earlier model, the model it was last put on, the provider, effort and permission before it, the effort allowed and asked for, the model and effort last read back and whether a change since then was never read, the tries at undoing it, the model it was last read on when the move was left unfinished, the reset, the steps tried in 24 hours, the models and efforts it had before, with the step, time and reset of each move, the last or unfinished return to one of them (the model and effort asked for, those before it, the tries, why it did not go back, whether it was told to continue there, and how many returns without a reported reset the day had), whether BB's own retry was cancelled for it and how often, why it was left alone when a lane left for a person was first seen without an error again, since when it is missing, and whether the coordinator was told); the moves of the current day; the limits on the whole login that lanes' logs showed (provider, window, reset, when it was logged and the lane's hash); and when the latest finished turn that shows the login works had started. No lane ID or text. A record that contradicts itself is neither written nor used, and is kept. A lane missing from the list keeps its entry until it has been missing for 24 hours and its last tried step is as old. Its own file, so the state format does not change |
| `lane-notices.json` | the tool | while [lanes move to another conversation](fallbacks.md#lanes-move-quietly-and-before-the-brief): a version; by thread ID, each lane whose parent notifications are to be put back to `auto`, both conversations, the candidate, whether it was running a turn, and when; the return whose lanes moved before its brief; earlier unfinished moves whose lanes are still to follow the loop; the lanes that finished meanwhile and are still to be named; and how many of the last move kept their notifications on. Saved before the change; if unreadable, no setting is changed; private; outside the adopt schema roots, so no state-format change |
| `lane-idle.json` | the tool | with `progress.lane_slots`: a version, an identity of the target and its session, the first check of the current run of checks that verified no lane working, and the last of them, for the [no-lanes-running line](operations.md#no-lanes-running); removed when a lane is seen working; names no lane; never a decision input; outside the adopt schema roots, so no state-format change |
| `loop-messages.json` | the tool | present only while the loop's [messages](operations.md#messages-between-loops) could not be carried: the time and a fixed problem code (`mailbox_unreadable`, `mailbox_unwritable`), read by `status`; removed at the next normal carry |
| `check-executable.json` | the check | private path/build and executable identity, separate from status; written only when changed |
| `state.json` | the tool | fingerprint, last progress, last send, re-prompt budget, active target, retry/recovery stall grace, last check decision/outcome and build label; latest returned automatic prompt provenance |
| `network-wake.json` | the tool | present only while the [connectivity check is set aside for idle wakes](operations.md#idle-wakes-and-the-network): a version and the time; removed once the check passes; outside the state format, so an older build ignores it |
| `network-seen.json` | the tool | present only while an outage is on record: a version and the time a check last found the network down, shown by `status` for [a held loop](operations.md#a-held-loop-and-a-recorded-outage); outside the state format, so an older build ignores it |
| `admission.json` | the tool | active per-computer load deferral record (since, last check, level, threshold, reason); removed when load admits again |
| `health.json` | the tool | probe evidence, the latest usage reading and its history per candidate |
| `route-current.yaml` | the tool | for a loop that follows the [standard route list](routes.md): the template of the route it is on (never the loop's environment), so it can stay there if the list changes or cannot be read |
| `probe-failures/<id>/` | the tool | raw output of the last few failed probes, for mapping new error shapes; never read for decisions |
| `runs.jsonl` | the tool | append-only events; each check's event has `lanesVerified`, `lanesWorking` when the lanes were looked at, and `lanesLine` when its wake carried the [no-lanes-running line](operations.md#no-lanes-running) |
| `graph.json`, `graph.lock` | run reference writer | versioned run, attempt and link records and the last verified child listing (32 runs/128 attempts/256 links/200 children/256 KiB); independent lock and flushed atomic replacement; a failed write never fails a tick; never a decision input |
| `incidents.json`, `incident.lock` | tick diagnostic writer | versioned rolling snapshots, capped at 256 records/512 KiB with reserved key/condition/activity/routine tiers and collapsed runs of identical checks; independent lock and atomic replacement; never a decision input |
| `sessionpipe-gate.json`, `sessionpipe.lock` | Sessionpipe reporting | private report-only ready/pending/unauthorized gate; nonwaiting send/resume lock, migration fenced; no loop authority |
| `deliveries.json`, `delivery.lock` | report diagnostic writer | bounded typed delivery evidence (64 records/128 KiB); separate short lock; never send/replay authority |
| `daemon-endpoint.json` | daemon | private loopback endpoint and random verification key; removed on clean exit, stale records do not prove liveness |
| `restart-budget.json`, `restart-budget.stage` | armed service entry/reset | bounded entry reservations and durable exhaustion latch; fixed unresolved stage refuses; retained on service removal |
| `service-launchd.json`, `service-systemd.json` | service commands | private backend-specific plan/recovery record; no task text or credentials |
| `tick.lock`, `daemon.lock`, `control.lock`, `service.lock` | the tool | advisory locks, released by the OS on exit . Every lock file the tool keeps in a loop's state directory or under the per-user directories (these, `turn.lock`, `graph.lock`, `incident.lock`, `delivery.lock`, `sessionpipe.lock`, the registry's, the inbox's (`inbox.lock`), the route list's, the panel's two, `handoff-requests.lock`, `cortex-projects.lock`, Telegram's two (`telegram.lock`, `telegram-poll.lock`), a person's claims (`claims.lock`), the away state's (`away.lock`), the lane request folder's (`.tmp-admission.lock`), and the session claims) is listed by name in `migrateLockNames` in `cmd/looptender/migrate.go`; a new one must be added there, or `migrate` neither looks at it nor holds it while the directories move |
| `targets/<id>/` | the tool | headless turn files (`run.json` with private stop key, `turn.lock` held by the live turn wrapper, `turn.started` naming the turn whose wrapper took the lock, `turn.finishing` while a wrapper publishes its exit code, stop request/acknowledgement, prompt, stdout, stderr, exit code, session id) the BB log cursor (`bb-cursor.json`), the sessionpipe reader's record (`sessionpipe-read.json`: position, a hash of the file's start, protocol words and, with `sessionpipe.children: observed`, digests of child session ids, never text), with `sessionpipe.limits_file` the limits reader's record (`sessionpipe-limits.json`: position, a hash of the file's start, the mapped class and time of the last errored turn and the last reading's usage windows, never text) and, with `sessionpipe.send: wake_only`, the last wake's record (`sessionpipe-ask.json`: process, start, outcome and refusal code, never text), and, from internal fixtures only, create-once ACP interaction-hold records (`acp-prompt-reserved.json`, `acp-needs-user.json`, `acp-hold-adopted.json`) |

## Ownership and control writes

`enable` records `BB_THREAD_ID` when present. Ownership is persistent metadata; idle, missing, archived, or unavailable thread activity does not expire it. A different BB caller needs an explicit takeover. Calls without a BB identity use the existing claim without replacing it. This is a cooperative guard for local operators and schedulers, not authentication against a caller that can edit runtime files or environment variables.

Claims and takeover hold the tick lock, then the control lock. Every runtime control read-modify-write uses the short control lock; pause and stop do not wait for the tick lock. The one exception is a stop asked to run now (`stop --immediately`, `client stop --immediately`): after its control save it takes the tick lock, waiting at most five seconds, and runs one stop-only check (`supervise.Options.StopOnly`). That check skips the owner verification of step 1. It does only what the next check would do for the saved stop. If a resume has lifted the stop, it records a check that did nothing else. Control contention returns exit 75 for retry, except for a stop or a pause: they wait up to two seconds and are then saved outside the controls (`saved-holds/`, see [holds saved outside the controls](configuration.md#holds-saved-outside-the-controls)). Every check moves such a hold into the controls before it starts anything, and `supervise.Options.SavedHold` lays one saved during a check over the controls each time that check reads them. Just before `control.json` is replaced, the writer checks that the `control.lock` it holds is still the file at that path; if it was replaced, it takes the lock again, reads the controls again and applies its change to them. A stop or pause also checks after the replacement. No provider query occurs under the control lock. An update callback can reject a claim without writing control. Low-level `control.Save` is for initialization/fixtures, not concurrent runtime updates.

A daemon binds to the current owner ID and generation (including no owner). It checks the binding under the tick lock before ticks and early polls, and exits when it changes, except for a move the supervisor made itself and for the first claim of an unowned loop by a daemon with no thread identity or the claimant's ([operations](operations.md#one-owner-per-loop)). An exit for ownership is recorded and shown in `status`, `doctor` and the panel. Takeover cannot overlap an in-flight tick; it must retry after that tick releases the lock. Generations prevent a transfer back to a previous thread from reviving its old daemon. No BB thread is stopped, spawned, or re-parented by ownership handling.

Between daemon passes, the command layer compares control metadata and an in-memory SHA-256 digest of the opened regular file's observed bytes. The streamed digest prevents equal size/mtime from masking a change, without adding a persisted counter or exposing control content. Unreadable/non-regular observations remain unavailable; the signature only requests a full check and never authorizes provider work. Cooperating control writers use atomic replacement; arbitrary concurrent in-place or hostile filesystem changes are outside this snapshot guarantee.

## Starting a daemon

The command layer implements `start`: hold the daemon lock, acquire the tick lock, validate local setup and ownership, open diagnostics, then claim/enable under the control lock without clearing holds. It releases the tick lock and enters the same daemon loop as `daemon`, retaining the daemon lock and owner generation for its lifetime. A competing start cannot enable or change an existing daemon's controls.

Background start re-executes the binary with an absolute configuration path, a detached process session/group, and a one-shot stdout pipe. The child acknowledges only after setup succeeds; the parent bounds startup time and checks the returned PID against its own child. Raw daemon output is discarded after acknowledgement; structured tick history remains in the runtime directory. No shell, provider process, or BB thread is created by validation. The daemon's subsequent ticks use the existing adapters normally. This starts a supervisor process, not a service or an external schedule.

## Managed LaunchAgents

The command layer owns service installation and removal; the decision engine and adapters remain unchanged. A deterministic label binds a LaunchAgent to the canonical state directory. The generated private plist invokes a service entrypoint that checks the configured state directory against that binding before starting the ordinary daemon. A private JSON record retains the exact definition inputs for recovery and comparison, even when the config becomes unreadable. Only PATH is captured from the installer environment; BB caller identity is explicitly cleared for the scheduler.

`service.lock` serializes install/remove. Install also acquires the daemon and tick locks for owner checks and preparation, then releases them before bootstrap so the launched daemon can acquire its locks. Controls and ownership are never rewritten by service management. A concurrent manual start can win the daemon lock after release; registration alone does not imply this service owns a healthy daemon.

Removal verifies the recorded definition, disables the exact service target, boots it out, verifies absence and daemon-lock availability, and then removes its files. Unknown manager results and changed definitions retain recovery files and return failure. Numeric launchctl status is consumed; raw output, environment values, and prose are never parsed. Filesystem and scheduler changes are not one atomic transaction: partial installation/removal is explicit and recoverable. This guard coordinates cooperative local callers; it is not authentication against someone who can edit private files.

## Managed systemd user units

Linux uses the same service command, locks, private plan format, state-bound daemon entrypoint, and control preservation. Unit generation uses systemd argument quoting, escapes percent specifiers, disables ExecStart environment expansion, and handles WorkingDirectory as a raw path. Only PATH is captured; BB_THREAD_ID is cleared. A user manager may supply other inherited environment values.

The backend consumes bounded `systemctl --user show` properties for the exact unit ID, loaded fragment path, empty drop-ins, load/active states, and enablement. Unknown, masked, aliased, overridden, or foreign units cannot be managed. Install writes its record/unit, reloads the manager, checks identity before enable/start, and verifies active/enabled state. Removal disables/stops, checks the daemon lock, deletes the exact definition, reloads, verifies absence, and only then removes the record. Missing definitions remain recoverable after an interrupted final reload. Command failures retain recovery metadata. External manual changes are not serialized by service.lock; these are cooperative local guards.

The unit uses KillMode=process to keep service removal from killing detached agent turns. It does not guarantee survival across user-manager shutdown. It never enables login lingering, changes another timer, or creates a login session.

Linux service status may bind a loop responder to the recorded user unit. New daemon diagnostic snapshots include the process PID and a validated Linux invocation ID in their authenticated response, without persisting or publicly reporting those fields. The command layer brackets a fresh challenge with strict structured manager observations and uses a pure comparison to require an unchanged active main PID/invocation and matching response. Missing, changed, or unsupported data is unavailable; a valid mismatch is reported separately. This check never controls lifecycle or failover and is not a security boundary against local writers of runtime state. macOS binding remains unavailable.

<a id="opt-in-service-entry-admission-unreleased"></a>

## Opt-in service entry admission

`internal/servicebudget` supplies pure policy/strict record validation and the
Darwin/Linux clock reader; `cmd/looptender/service_budget*` owns explicit install
arming, fixed-stage journal publication, admission, status and reset. Schema-2
plans carry independent armed invocation binding. The same daemon lock spans
strict binding, stop-only handling, durable reservation before config loading,
and the lock-owned daemon continuation. Install does not hold a lifetime service
lock in entry; reset uses nonwaiting service→daemon→tick. Existing locks already
participate in migration. An immutable disabled adopter prevents armed reloads
from probing or switching builds. No generic engine, adapter, registry or loop
control authority changes. See [service budget semantics and limits](services.md#opt-in-service-entry-budget-unreleased-source).

## BB setup integration

The BB plugin resolves existing thread/environment/host metadata on its server and runs setup through a typed host entry. The CLI remains responsible for configuration generation, private destinations, diagnostics, ownership, and background daemon startup. Browser input supplies a task and loop name, never a host, provider, executable, config path, or arbitrary command arguments. Preview tickets bind a task hash and resolved metadata/plan for one creation attempt; mutation requests are serialized within the plugin instance. Task text travels over the host RPC and subprocess stdin, not argv or plugin storage. Private plugin storage retains only setup references for subsequent host-routed status and controls.

Creating a configuration, saving its reference, and starting a daemon are separate operations. The first two can fail independently and require inspection instead of automatic retries; startup is a separate explicit UI action with fresh metadata/status/doctor checks. Those observations are not atomic with manual configuration edits or external scheduling. Holds, competing daemon locks, and owner claims remain enforced by keepgoing. The plugin never spawns/re-parents threads or makes loop decisions.

Registry attachment uses an explicit host-local registry ID. The host reads the registered config/runtime binding through CLI client/status commands, hashes the bounded private config and checks provider/target/owner metadata. The plugin revalidates the SDK target and selection inside its shared registration mutation queue and saves only `setups.v1`, merging unrelated records. Preview tickets bind config/identity/owner generation; recovery inspection only reads the saved identity and never repeats a write. Imported status revalidates the binding and keeps failed-check evidence distinct from daemon response. Attachment performs no lifecycle command or loop control write; external writers and independent snapshots remain outside the cooperative boundary. See [registry attachment](../integrations/bb-plugin-keepgoing/README.md#attach-an-existing-loop-plugin-v040).

## BB transfer integration

The plugin routes preview/apply/recovery through the recorded host and the CLI transfer protocol. Browser input contains only a registered setup ID, destination thread ID and one-use preview ticket. The server resolves both identities through BB, checks known destination conflicts, revalidates CLI metadata/controls/goal/labels, and persists a private `moves.v1` request before mutation. Only operational references are stored; no task text, raw CLI output or control notes enter this record.

Setup, transfer and resume requests share a plugin-instance queue; pause/stop bypass it and retain the CLI’s short control lock. A pending plugin request blocks start/resume and is visible on both associated threads. Managed resume also pins the expected thread, refusing stale source-view clicks after a move. Status reconciliation requires the expected primary/provider, no fallbacks, awaiting-user, final BB target binding and destination ownership before updating `setups.v1` and removing the request. These two saves are not atomic: recovery handles either boundary without replaying a verified completed move. Explicit recovery can continue a CLI pending ID or retry the saved source/destination request when no CLI move began; check-status never retries a command. The CLI remains the authority for locks, config snapshots, holds and target fencing.

This first flow supports plugin-created setups only, with no import, cancellation UI or external timer management. Plugin reload discards preview tickets but retains requests. External writers, other plugin instances and BB metadata changes are outside the in-memory queue; CLI guards still apply, and unknown state requires host inspection. Fakes verify the wire/controller/DOM paths; no live deployment is implied.

## Completion declarations

The command layer detects a new completion episode inside the serialized control update, saves `completed` before any delivery, then appends the control log and submits the subscribed `complete` report outside the lock. The saved flag is the deduplication marker; ticks never emit completion reports. Resume explicitly reopens the episode. Payloads describe an unverified declaration without private notes. The report transport uses one attempt without redirects for this event; other events retain their existing retry behavior. This favors avoiding duplicate notifications over guaranteed delivery after crashes, log/config failures or uncertain HTTP results. No independent acceptance verifier or goal revision binding is implemented yet.

## Private goal records

The control package also owns a separate, versioned `goal.json`. Goal edits acquire tick then control locks, verify the loaded config sources and current owner, and replace the private history atomically without rewriting controls. Revisions require the expected ID and current revision. Status exposes only generated identity, revision and the fixed `recorded` metadata state. References and next actions are opaque descriptions, never executable input or authorization/acceptance evidence. The decision engine does not consume this record. With explicit `prompt_goal`, the message renderer transports the latest specification to the adapter as prompt text; adapters do not read goal storage themselves. Goal-bound completion and stage results remain future work; see [private goals](goals.md).

## Tick incident snapshots

After the tick returns from its normal decision/action/recording path, `internal/incident` writes a typed snapshot under its own lock. Every writer of the journal (a tick, a daemon start or stop, a control command) waits up to 2 seconds for that lock, so two writers at the same moment both land in the history instead of one reporting a failed write; a holder that keeps it longer than that is a write failure. It never acquires the tick or control lock, so an unavailable diagnostic writer cannot prevent an already-requested stop or undo a saved hold. A write failure adds a fixed warning and returns a joined error; earlier tick effects and ordinary records remain. Pre-tick lock, ownership and source-snapshot refusals never enter this path. Process termination can leave no snapshot for an attempted action.

The storage boundary allowlists strings, omits raw errors and task/provider content, and hashes the configured target alias for correlation. It records control flags read at the tick's beginning and after its action; concurrent or between-tick changes are not a complete transition audit. BB active error classification is exposed alongside retry intent, without changing pure decision rules. Adapters attach `evidence.Detail` to the observation; the pure decision engine ignores it. Both adapters and journal storage normalize source/code/category strings through a finite diagnostic vocabulary, separate from error-classification policy. BB persists sanitized details with its error cursor, clears them on recovery and withholds them after incomplete scans. Headless results and process status use already-read structured output/exit evidence; no extra command is run. Unsupported codes, source timestamps and headless/process retry intent remain unavailable. This first R2 slice is a diagnostic foundation; it does not implement alert receipts or a timeline command. See [retention, failures and privacy](diagnostics.md#bounded-tick-incident-history).

Incident journal schema 2 adds source, category, HTTP status and exit status and fills the existing provider-code field. Read-only loading also accepts legacy versions 1 and 2; appending upgrades them to the current schema under the journal lock, preserving sequence/retention history and marking old source details unavailable. Older binaries refuse unsupported versions rather than rewriting them; downgrade does not guarantee incident-history writes. Source labels identify the structured input used, not a cause such as Wi-Fi or a provider outage. Numeric runner exit evidence is recorded only when the existing exit artifact parses successfully; this availability check does not change the runner's classification behavior.

Incident journal schema 3 also captures each tick's calls to the pure decision engine through a supervisor-local wrapper. The wrapper returns the unmodified decision and stores a bounded typed projection: no child IDs, free-text reasons or diagnostic provider payloads. It records inputs before actions can change counters and retains repeated evaluations after failed moves. These values describe engine arguments, not independently verified conditions; early paths have default unused fields. Empty captured history identifies bypassed engine calls, while schema-1/2 records have unavailable decision history. The loader retains schema-1/2/3 compatibility and append upgrades to the current schema. Diagnostic records never feed back into policy or allowance accounting.

## Saved control incident records

The command layer wraps serialized control updates for standalone commands, start and daemon takeover. It captures gate flags and owner-presence/change booleans inside the update callback, then appends a schema-4 control record only after a successful save, outside the control lock. Notes, owner IDs/generations and arbitrary callback errors never enter the journal. Capture uses callback-start and post-save observation times, not an invented exact save timestamp. Journal ordering is append order; concurrent writers, crashes, external changes and retention prevent a complete audit. Legacy records remain ticks and are not backfilled.

A distinct saved-control/history-failure error prevents callers from confusing a failed diagnostic append with an uncommitted mutation. Ordinary control commands preserve their existing log/report sequence and return failure after it; completion deduplication and delivery semantics stay intact. Startup and daemon takeover instead stop before running a daemon when their new control record cannot be written, explicitly preserving the already-saved enable/claim and all holds. Diagnostic code never acquires a control or tick lock. Automatic holds remain represented by their tick snapshots; initialization and low-level external writers are outside command capture.


## Notification delivery evidence

The command layer supplies `report.NewRecorded` to supervision and standalone report-producing controls. A failed setup still returns a reporter that records `setup_failed` only when a subscribed event is actually requested. Disabled, filtered and dry-run events create no delivery record. The explicit `report test` command records its forced test event. The webhook transport emits typed snapshots before request preparation, before each `client.Do`, and after each result. These snapshots contain fixed event/outcome labels, observation timestamps and numeric HTTP statuses, never payloads, endpoint identities, notes, secrets or raw errors.

`internal/report` saves a bounded versioned ledger under its own short advisory lock. It releases that lock before HTTP and never acquires the control/tick locks. A local sequence ties updates to a retained record; concurrent declarations get separate records. Corruption, lock contention or eviction of an in-flight record returns an explicit diagnostic error, without suppressing the original send, adding a retry or rolling back a saved hold. A crash or failed final write can leave prepared/unconfirmed evidence; it cannot authorize replay. Missing evidence does not establish that a request never occurred. Retention and external state edits prevent a complete audit.

Status and doctor read the ledger independently of the tick's last decision. Warnings describe retained historical failures or unconfirmed attempts, even if the loop is held or a later notification succeeded. HTTP acceptance does not prove application or human receipt. Ordinary retries/redirects and the completion flag's single-attempt policy remain unchanged. See [delivery evidence](diagnostics.md#notification-delivery-evidence) for gaps and read/write behavior.


## Offline incident view

`cmd/looptender` implements `timeline` as a read-only composition of `incident.Load`, `report.LoadDeliveries` and a bounded control-file projection. No new decision or storage package is introduced. The command reads these files independently, without locks or provider/daemon/scheduler/CI calls, and keeps current flags separate from historical hold entries. `--state-dir` bypasses normal config loading for copied records or broken configuration. It never consumes transcript text, raw logs or provider output. `--checks` is a second rendering of the events this composition already selected (`timeline_checks.go`): it loads nothing itself, and nothing reads its lines back.

A long limit wait is reported by the tick orchestrator after the decision and its action, never by the decision engine: `internal/supervise` reads the decision's typed limit-wait rule, the observed reset time and `errors.report_wait_after`, saves the wait to `state.json` and then requests its `limit_wait` report, so a restart cannot repeat it; the wait is cleared only on positive recovery evidence. It writes no control and returns the tick's decision unchanged. The `child_error` report for child threads in error follows the same shape: the pure rule in `internal/decide` says whether newly errored children are reported, and the orchestrator saves the episode before the one request.

Incident schema 5 records the hashed target alias after each check, typed probe results and saved manual retargets, so handoffs, switch-backs and retargets show both ends. `timeline` labels each event with fixed kinds and filters by kind, target key and time before applying the display limit; summaries ignore filters. A limit wait is labelled from a typed rule on the engine's decision, which no rule reads back, not from its reason text. Schema 6 reserves room for key events, ongoing conditions, activity and routine checks separately and folds runs of identical no-op checks, including repeated scheduled-probe results but never an attempted move or new probe result, into a count and time span on the run's latest record; tiers and run matching are derived from typed fields at the storage boundary, and `timeline` reports per-tier pruning and flags ranges that reach pruned history. Target keys remain alias hashes. Run, chat and conversation identity belongs to the [run discovery](run-discovery.md) graph (v0.2.0) and is not defined here.

The view retains normalized source/sequence references, local timestamp bases, historical build labels, typed decision inputs and delivery attempts. Sorting by local timestamps is presentation only, not causal inference. Source-wide summaries remain independent of the bounded display limit. Missing, invalid, stale, future or unsupported evidence remains explicit; partial failures print usable sources before returning failure. No diagnostic conclusion authorizes sends, control changes or replay. See the [timeline contract](diagnostics.md#offline-incident-timeline).

## Transfer preview

The command layer implements `transfer preview` as an advisory read-only view. It loads bounded control/state/goal records and optionally makes two bounded `bb thread show --json` queries through the diagnostic subprocess runner. Only validated identity/provider/status fields are projected; environment paths are compared internally and withheld. The same paths are compared with the progress repositories' registered worktrees through a read-only `git worktree list`; that comparison is advisory and never changes the outcome. It rechecks configuration source snapshots at the end, but independent reads are not an atomic snapshot and no lock or durable ticket is acquired. It never invokes adapters, controls, model changes, scheduling or thread creation. `compatible_metadata` describes only the checked subset, while `applySupported` identifies command availability rather than authorization. Model/account identity remains unavailable; see [transfer preview](transfer.md).

## Transfer inventory

The command layer implements `transfer inventory` as a read-only listing for a person planning a move: the configured BB primary, its direct child threads through the adapter's listing and `thread show`, and the progress repositories' worktrees through read-only Git commands in `internal/state` (`ListWorktrees`, `DirtyCount`, `ResolveBase`, `Ahead`). A thread is attributed to a worktree only when BB reports its working directory inside it. It reads no events, interactions, titles or message text. It takes no lock, never fetches and writes nothing. It prints paths, unlike preview, and nothing it reads is retained. See [inventory](transfer.md#inventory-what-a-move-involves).

`lanes inventory` reuses that reading to show the disk a loop's lanes use. It adds one read-only `gh pr list` per progress repository, counts untracked as well as tracked changes (`ChangedCount`), and measures sizes in `internal/lanedisk`, which never follows a symbolic link and counts only the cache directories named there. It marks reclaimable an idle lane's worktree whose branch has no open pull request and a merged or closed one, with no changed files and nothing unpushed, and that lane's caches. It removes and writes nothing. See [lane disk](lane-disk.md).

## Applying a BB transfer

The command layer serializes apply/recovery with ticks and performs bounded BB metadata checks before short control updates. `config.BBTransferEdit` retains private source/replacement bytes in memory, patches a literal BB thread scalar (and, with the v0.4.0 provider-change opt-in, explicit provider/group/model/reasoning labels while removing account/probe/timing settings), then checks and atomically replaces a regular private config. Checkout paths and YAML indirection are refused. `control.PendingBBTransfer` persists identity, before/after digests and targets inside the first control save, alongside awaiting-user. Version 2 additionally records the expected source/destination providers and explicit destination labels for roll-forward recovery; version 1 remains the same-provider contract. A partial operation is held for explicit roll-forward recovery; no background retry or transaction coordinator is introduced.

The command guards combine source snapshots with the pending or final target binding. Pending records suppress automatic work and permissive controls; stop may use only an exact before/after config. Restrictive controls retain their short independent lock. Recovery repeats the primary observation reset without changing goal or allowance files, commits the config if still at the before version, and finishes with a new owner generation and persistent `bbTarget`. This fences old daemons and copied configs even after the pending record is cleared. Begin/finish use existing saved-control incident capture; diagnostic failure never undoes a control save. Existing bindings are checked before tick/poll, manual probes/retarget, enable/resume, validate and startup.

This is a cooperative, process-crash protocol, not a multi-file atomic commit or power-loss guarantee. Model/account identity, external BB metadata changes, old binaries and writers ignoring locks are outside its guarantees. See [transfer scope, recovery and preserved state](transfer.md).

## Local client registry

`internal/registry` owns a bounded schema-1 registry of explicit config/runtime references and a separate short advisory lock. The command layer canonicalizes registry/runtime paths while retaining config-relative path semantics, refuses checkout/project destinations, loads and validates configs for add, and checks their source snapshots before registering. Reads never query registered configs or create files. Add/remove never acquire loop locks or change controls. IDs are discovery references, not authorization or durable filesystem identities; future status/control requests must revalidate their bindings. Atomic replacement preserves a previous record on failed writes, without promising power-loss durability or coordination with external writers. See [local clients](local-clients.md) for privacy, compatibility and planned control requirements.

## Registered client status

The command layer composes registry/config binding checks, bounded local control/state reads, validated goal metadata and the existing runtime/daemon diagnostics into a separate schema-1 projection. It does not serialize ordinary status wholesale: notes, paths, owner/account identities, goal references and free-text check reasons are withheld. Explicit private display contains only the current goal title and next-action summary. Binding/source checks run again after the bounded local daemon query; changed bindings discard the snapshot. Reads take no locks and form independent evidence, not an atomic snapshot or a control authorization. Providers, schedulers, transcripts and session artifacts are never queried. See [registered status](local-clients.md#registered-status-schema-1) for outcome and freshness semantics; prepared resume is a separate explicit operation below.


## Registered restrictive controls

`client pause|stop` resolves an explicit registration and uses `registry.WithEntry` to fence cooperating add/remove writers through a short local operation. The command takes the registry lock before the control lock, the first nonblocking, the second with a wait of up to two seconds, after which the hold is saved outside the controls; it never acquires the tick lock. Existing registry add/remove operations take no loop locks, and ordinary loop controls take no registry lock. The callback revalidates config/runtime/source bindings and bounded control evidence before adding one hold. The command preserves ownership, notes, other holds and pending transfer state, matching ordinary pause/stop semantics rather than claiming or transferring ownership.

The existing control incident recorder and run history receive the operation. Confirmed control saves remain confirmed when diagnostic writes fail; rejected preconditions and uncertain saves have separate versioned output. No provider, daemon, scheduler, notification or thread command runs. The saved flag is not evidence that a provider has stopped. Cooperative locks cannot fence arbitrary external file replacements; a changed config that cannot be revalidated is refused, and callers can use the original CLI with a known configuration for recovery. Registered resume uses the separate observation protocol below.


## Prepared registered resume

The command layer owns one bounded private `client-resume.json` ticket slot per runtime directory. `prepare-resume` acquires registry, tick and control locks in that order without waiting, validates owner/transfer bindings and snapshots current sources/control/state/goal evidence. It brackets the offline status projection with matching evidence reads and atomically saves a five-minute random ticket. `config.SourcesDigest` identifies config and fallback snapshots, including their paths, only for private comparison. No source digest or owner identity is projected to clients. Status remains lock-free and read-only; preparing is explicitly a write.

`resume` takes the same registry/tick locks and uses the existing checked control update/history recorder for the short control lock. It compares the ticket to fresh validated evidence and the callback's control record, persists consumption before mutating controls, then checks evidence again. Stale, expired, clock-reversed, consumed or superseded tickets are refused. A crash after consumption loses that ticket and may leave holds intact; only a new explicit preparation/action can proceed. Successful resume has ordinary CLI semantics without enabling, claiming, resetting allowances or starting work. Diagnostic failures cannot undo a saved control change. No provider, scheduler, transcript, task-file or live daemon lookup occurs under these locks.

All saved state fields are bound, so an intervening ordinary tick may require another reviewed preparation. Files referenced by the config and external session/BB metadata are not bound. This is a cooperative local stale-action guard, not authentication, an approval ledger, or a power-loss transaction. See [registered resume](local-clients.md#registered-resume) for output, privacy and recovery limits.

<a id="dock-page-unreleased"></a>

## Dock page

`cmd/looptender` implements `dock` as three separate layers so that remote reach can be added later without a rewrite. `dockGuard` accepts only loopback `Host` values, same-origin requests and `GET`/`HEAD`. `dockAuth` is an interface that decides who may read; its only implementation requires a per-run random token as the first path segment, compared in constant time. `dockReader` builds one versioned report (`/api/v1/dock`) that the embedded page consumes (the page's files are embedded on Windows only, where `dock` runs; the panel and Studio use the same reader); ages are computed against the report's read time, not the browser's clock. The listener binds `127.0.0.1` only. There is no write endpoint and no control path.

The reader composes existing reads and no new evidence: `registry.Load`, `readClientStatus` (with its bounded query of the loop's existing daemon endpoint, reused for the same loop's status read), `readStatus` (the function behind `status --json`), `readRegisteredRunsWith` (behind `runs --registry-id`), `summarize` (behind `fallbacks list`) and `readTimeline` (behind `timeline`) for recent history, the record of a hold starting and how long the last result has repeated. A read runs on the command's context with its own time limit, never a request's; each registered configuration is validated once per read and shared with the runs read; an incomplete read is marked, never cached, and its unread loops are listed as needing a look. It takes no lock, creates no file, and runs no adapter, provider, `bb`, scheduler or Git command.

`dock_route_view.go` adds one loop's last decision, hold, device, lanes and recent history from the same status, runs and `readTimeline` values, wording reasons only from the fixed cause vocabulary. A loop that is not on its first route carries what its state records of that (the handoff time, the reported reset, the last switch-back attempt, and whether switch-back is configured), and the report groups routes into allowances by account group. The newest usage reading and test result any loop holds for a route are shown on every loop that lists it, marked as another loop's. `dock_view.go` is a pure projection from those values to plain-language fields with explicit unknown and stale markers and caps on every list and string. `TestDockPhrasesFollowEvidence` maps each record to the exact phrase shown, so wording that says more than its record has to be added there. `allClear` is true only when every registered loop was read and none needs a person. A loop's current route is "in use" only when the loop is on with no hold and its last check is recent and recorded that route. Each loop carries its ordered routes (`primary`, then fallbacks), and the report groups the same entries by route (provider, quota group, model and the probe's usage identity) for the view across loops, so every view reads one feed. Identifiers and hold notes are withheld unless requested, and paths are never included. The token keeps other web origins out; it is not authentication against a local process that can read runtime files. `panel_changes.go` is the only write path, present only on a background panel server started with `--allow-changes`: two-step prepare and confirm requests with their own guard and anti-forgery values, calling `applyClientHoldFrom` and `clientResume` in-process with the immutable startup BB caller and the origin `panel`, which `updateControlFromAnnotated` records in the operation's value. See [the panel](dock.md).

## Goal-aware prompt composition

`internal/prompt` combines a configured scaffold with the latest `control.LoadGoal` specification only when `loop.prompt_goal` is true. `supervise` uses it for wake/nudge/re-prompt; `handoff` uses it for generated and custom briefs, including switch-back. Configuration parsing remains independent of goal storage. Production sends and cooperating goal edits share the tick lock; arbitrary external writers and already queued messages are outside that guarantee. Invalid/missing/wrong-loop goals return fixed errors before send reservation. No references are read or executed, no goal is revised, and no task text enters decision inputs or reports. Context transport is not approval, acceptance or semantic drift detection. With `loop.prompt_goal_on_change`, `prompt.ChooseGoalForm`, a pure rule with a table test, picks the full goal or a fixed short line from the `state.GoalCopy` record, the goal ID/revision, the target and the adapter's optional `adapter.ConversationKeyer` identity (hashed before it is stored); `supervise` updates the record after each returned send. No decision reads the record or the recorded send size.

`prompt.WorkingAgreementObserver` supplies a project's [working agreement](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes); `cmd/looptender` sets it, because the record and its confirmation are read there. `ComposeGoal` adds the agreement to full wakes and briefs unless the text already holds it, `internal/nativelane` adds it to a lane's brief, and `supervise` compares its revision hash with the one in `agreement-sent.json`. No decision reads it.

When `loop.prompt_context` is true, `supervise` appends the supervision context last, at its single send seam (`tick.send`, and the first message of a created BB thread): `loopcontext.Build` builds it from the configuration and the check's own control and state records, and `prompt.WithContext` adds the tag line and the fixed sentence. The BB wake header is added after, in front, so it stays first. Whether it is due is decided from a digest kept in `state.json` (see [operations](operations.md#supervision-context-in-sends)); the decision engine never reads it, and a notice-only message (`prompt.Message.NoticeOnly`) never carries it.


## Recorded automatic prompt provenance

Prompt and handoff composition return a private message plus the ID/revision of the exact goal read while rendering. Supervision passes that text to the adapter and captures its return as `state.PromptSend`, without rereading the goal or persisting task text. The latest returned wake, nudge, re-prompt, handoff or switch-back call is saved with ordinary tick state. Goal-disabled messages explicitly have no goal ID/revision. The record is diagnostic only; it never changes decisions, allowance reservation, retry policy or reporting.

There is no pre-send intent or complete attempt ledger: process termination or a failed final state write can leave an older record, and multiple candidate attempts retain only the last returned call. Adapter nil/error outcomes neither confirm delivery nor establish no side effects. Ordinary status compares recorded ID/revision to the independently read current goal, never to transcript text. Invalid/unsupported provenance is withheld without invalidating other state fields. Primary transfer clears the record with thread observations to avoid attributing old-primary sends to the destination. Other target aliases describe configuration at the historical check; arbitrary config edits are not tracked. Registered client status and incident journals do not yet project this evidence. See [recorded send provenance](goals.md#recorded-send-provenance).

<a id="run-discovery-unreleased"></a>

## Run discovery

`internal/rundiscovery` defines a pure value contract separate from the decision engine and controls. It distinguishes an external routine invocation, a registry reference, a durable loop, a goal revision, an execution run, a send attempt and a provider chat/session. Explicit transition types and caller-supplied IDs/timestamps keep checks, wakes, retries, restarts, holds, goal revisions, transfers and scheduled triggers from opening or closing a run. It performs no IO. The [contract tables](run-discovery.md#identity-and-run-boundary-contract-d1-internal) describe boundaries and validation.

`internal/rungraph` persists that contract as `graph.json` in the state directory and validates every stored record against it. The command layer records a run boundary after a saved control change. A tick records the boundary implied by saved control state before it runs, a send intent before each adapter send and its return afterwards, and the goal revision and chat/session reference known without a provider query. These calls sit beside the tick, not in it: they return nothing to the decision path, take only the graph lock, and a failure adds one warning. The decision engine never reads the graph. See [the persisted graph](run-discovery.md#persisted-reference-graph-d2).

Current-target resolution after transfer and lock-holder identification remain unimplemented. Graph records and adapter-return outcomes grant no authority or proof of delivery.

### Panel build replacement storage

The panel owns `build-replacements/<key>/build-update.json` and its `upgrade-backups/<time>/` binary/configuration/state snapshots under its private runtime directory, outside loop state. The key binds registration ID, configuration and state directory. The receipt expires after seven days. A startup executable handle and hash supply replacement bytes; opened-directory-relative operations bind the target. Undo only swaps the binary and invalidates the private receipt; it never writes a loop record. The state snapshot leaves out `replies.json`, so a person's reply text is never copied into a backup that outlives the reply's own 24-hour text removal; undo never restores state, so nothing is lost. See [the panel protocol](dock.md#changes-from-the-page-keepgoing-panel).

## Timing decisions and steps (U4/U5)

`internal/timing.Decide` consumes recorded facts and returns an action, stable rule and reason code, and display facts. It performs no IO and keeps no state. `status` calls it assuming the next turn boundary; the supervisor applies it only when the engine wakes a verified idle session, before that wake, without another move. Disabled supervision, holds, errors, missing/unrecognized/refusal/unknown observations, other moves and failover-selected routes gate the decision. Only recorded idle/active observations can reach a next-boundary move preview; pending, stopping and awaiting-input observations remain gated. The panel and timeline read the recorded timing cause and stable decision codes.

## Timed model switch

`decide.ModelSwitch` is pure: it judges the record, the controls, the time, the loop's route and the thread's reported options. `internal/supervise/modelswitch.go` runs its verdict before a route repair, a model step-down and any send, through the BB adapter's verified `SwitchInPlace` (read, update, read again), and rereads the controls just before the update. The record is saved before each update. `internal/control` keeps a grant outside the state directory that binds a person's confirmation to the exact request bytes. `config.EffectiveAgent` supplies the switch's values wherever an adapter is built for that route. See the [design](design/timed-model-switch.md).

## Context window reset preview

The [context efficiency proposal](design/context-efficiency.md) defines a manual
compact-trial protocol and review requirements for any later opt-in lifecycle.
Its source-only coordinator-invoked compact helper is outside the supervisor;
private intent/receipt files are separate from loop runtime. It reuses the
existing bounded command adapter and Unix private-file lock, adds no package
boundary or automatic action, and changes no conversation-creation authority.

`internal/contextwindow.Decide` is a pure function of the latest context window reading, its age, `loop.context_window.reset_at`, the controls, the last check's observation, the run graph's lane listing from that check, and the last reset (none yet). It returns would-reset or not with a stable rule and reason code. It is its own package rather than part of timing, which moves a loop between routes on one usage allowance, and `internal/decide` never reads a reading. Only `status` calls it; no check does, so decisions, sends and saved state are the same with the key set or unset. See [context window reset preview](operations.md#context-window-reset-preview).

Configuration validates optional ordered same-allowance steps after loading the loop's own fallbacks. For an externally followed standard list, unresolved or ineligible references retain a warning and withhold the preview while leaving the loop loadable. The standard resolver's primary-group exclusion is unchanged; multi-step timing needs the loop's own file. Explicit timing syntax, ceilings, thresholds and durations remain validation errors. Unreadable controls or state also withhold `timingWould`; absence is no decision. No route, control, process or account changes are made by a preview.

## Selected account metadata

The internal/accounts package stores one bounded private device-local catalog with revision-bound minimized observations. It imports existing private-file, lock and atomic-write primitives, never a provider adapter or transcript reader. The command layer owns fixed bounded status execution outside the writer lock and revalidates the selection before committing. The dock projection consumes saved snapshots; a separately authorized background worker acquires usage independently of projection. Selected-context subscription quota uses a separate bounded private cache, never catalog promotion or routing authority. The command layer performs an explicit bounded model-free RPC outside the catalog writer lock, then revalidates catalog revision, effective environment and executable/directory snapshots under that lock before atomic publication. Claude experimental quota uses its own strict private file with retrieval timestamps and fixed unknown provider freshness, leaving the Codex cache and catalog schemas unchanged. Native artifact admission and a parked control-only transport belong to the command layer; no provider session adapter is reused. Same-selection checks share a single-flight guard; unsuccessful refreshes retain the successful reading with its original time. Legacy-compatible writes retain private catalog schema 1; new plan metadata/tiers promote it to schema 2, which older strict readers refuse in full. Promotion is retained on later writes; reads do not migrate data. Catalog metadata and caller provenance grant no loop authority; route changes and panel startup authorization retain their existing boundaries. See [Accounts](accounts.md).

Explicit per-selection `usage-polling` grants live in a separate strict private
record owned by `internal/accounts`; storage never invokes providers. Only the
long-lived menu-owned or panel/dock command-layer worker services them, reusing the existing quota
adapters, binding validation and cache publication. Grants bind revision,
effective authentication context and executable/directory identities. A
catalog-wide owner lock elects one worker; a nonwaiting batch guard and durable next-attempt reservation bound
acquisition across processes; failures retain prior success timestamps and back
off. No grant means no automatic provider work or polling-record writes.
Offline reads, control review and supervision never service grants. No daemon,
provider pooling, transcript reading or routing authority is introduced. See
[automatic usage](accounts.md#automatic-selected-context-usage).
The native menu starts at most one foreground CLI child only after a successful
saved list advertises explicit valid grants. The child revalidates before every
tick and shares the same owner election. Its private stdin lease ends on app
exit/crash; revocation, sleep and Low Power Mode stop it. No service registration
or detached worker is added, and report collection remains provider-free.


## Explicit migration review

The command layer composes existing read-only transfer inventories into two compared typed observations, separate from caller-declared assignment state. It binds source/successor configuration identities, current local control/state/goal snapshots, the assignment plan and expected record revision into a preview digest. No transcript, run graph or task content decides coverage or permission. Both nonwaiting tick locks and the successor control lock guard final local validation and one bounded private publication through `internal/control.WriteMigrationReview`. BB/Git queries finish before those locks. Source records and supervisor authority are never written. Independent external reads cannot establish an atomic snapshot; post-read and ABA changes remain outside this cooperative guard.

`migration-review.json` retains immutable loop/thread/config/runtime identities, up to 32 explicit revisions, dated direct-lane/worktree observations and declared assignments. The 1 MiB record and 100 KiB input use bounded regular-file snapshots and atomic private publication; invalid or incomplete metadata refuses replacement. Unfinished IDs survive revisions, including rows whose lane disappears; the same transition rule is checked while loading persisted history. Runtime binding is checked by the loader, and status additionally checks the loaded configuration path where available before projecting counts. Ordinary status projects counts only; the dock/panel reuses this validated summary for a minimized read-only view, omitting even the review ID and digest. Unknown/missing/changed-binding evidence stays distinct from valid counts; the view is historical and neither changes control priority nor adds queries. No decision engine, prompt composer, run graph, adapter or control gate reads this record. It cannot grant reach, declare execution success or clear a hold. See [migration review](transfer.md#record-a-migration-review).

## Sessionpipe reporting (v0.3.0)

The report package owns the opt-in OUT integration described in [Sessionpipe reporting](sessionpipe.md). It reserves an opaque stream identity and sequences in a private snapshot under the existing delivery lock before bounded discovery/POST transport. No network operation holds that delivery-history lock. A separate migration-fenced, nonwaiting Sessionpipe lock serializes bounded network reporting and explicit report resume. A private gate closes before POST and persists a 401 authentication pause; pending/invalid state refuses subsequent network work. The gate resolves on HTTP headers/transport-error return, before acknowledgement/history processing, so it is not a delivery journal. Report resume checks caller ownership and transfer fences, sends nothing and changes no loop controls. A shared report.ErrNoRetry transport marker stops once-per-episode notification retry through an optional persisted retryStopped flag; it does not mark delivery sent or suppress new episodes/independent per-check reports. Ordinary webhook retries retain their behavior. Report results remain diagnostics; the pure decision engine, agent observation classifications, ownership, controls, budgets and send permissions do not read this state. No supervision adapter, provider process or inbound control channel is added.

## Bound BB registry publication

Explicit BB plugin lifecycle operations publish a CLI reference only after their own success is confirmed. The command layer preserves configuration path resolution semantics and binds config/runtime native identity, configuration sources, current BB route, owner and controls to an opaque preview, then revalidates under nonwaiting registry → tick → control locks through `registry.AddChecked`. The storage callback cannot query providers or edit controls. Existing schema-1 reference identity and unrelated entries remain intact; no new ledger or package boundary is introduced. The plugin's existing SDK target checks bind host/project/environment/path independently of progress evidence.

Lifecycle, CLI registry and private plugin-reference writes are not an atomic transaction. Publication returns separate repair-needed evidence and never causes lifecycle replay or control rollback. Explicit `registry reconcile` repairs existing references without provider queries or changing ownership/holds/accounting. Status, menu and page reads never reconcile or scan. Plugin provenance and CLI registry coverage describe distinct explicit reference sets, not a complete process inventory. Durable supersession alone controls historical/no-Resume behavior; registration never infers it from a pause.

## Explicit assignment lifecycle

`loop.assignment_lifecycle` opts a BB coordinator into a separate private
`assignments.json` record in `internal/control`, command-layer inventory/import/acknowledgement,
and a pure minimized summary. It does not overload goals, migration checklists or run graphs.
Record writes hold tick then control locks, verify source/owner/current goal bindings, use
strict regular-file snapshots and atomic replacement, and refuse stale revisions or capacity
without dropping unfinished IDs. The 32-revision/200-assignment/1-MiB limits are refusals,
not eviction. History transition invariants apply on load as well as write.

With lifecycle alone, only explicit coordinator `await-user` uses this record for a decision under those locks. The separate coordination opt-in below also permits a revision-bound wake.
All remaining unfinished work must be explicitly acknowledged as person-blocked; missing,
stale or partial evidence refuses that declaration. Pause/stop and automatic safety holds
are unchanged. Ordinary status/panel read minimized local counts/dates without new queries;
with lifecycle alone, only explicit inventory/review adds BB direct-child list/show reads. Lane execution,
assignment outcome and declared availability are independent. No transcript decisions, lane
actions, self-resume, authenticated worker publication or mandatory turn-end hook are added.
See [assignment lifecycle](assignments.md) for the explicit initial-review journey and gaps.

## PR backlog consultation

`internal/prbacklog` owns bounded read-only GraphQL acquisition through `gh`, typed aggregate projection, pure policy evaluation and validated private cache/notice records. `config` validates the explicit opt-in repository, threshold, labels and freshness policy; `state` stores one aggregate cache and one notice record. No acquisition is performed by config/state loading. The standalone command acquires fresh evidence without loading or writing loop records.

Only the ordinary-wake branch of `internal/supervise.act` consults this policy, after the existing decision and before reserving the send. Refresh uses optional time, preserves mandatory reserves, has no retries and rechecks effective controls before sending. Failure is notice evidence, never a hold, failover or permission. Cache attempts are interval-throttled; notices use semantic change/known conversation bookkeeping with a three-attempt cap, not new wake decisions. No decision-engine, lane, repository, merge or approval authority is added. See [the full freshness/privacy/acceptance contract](pr-backlog.md).

## Explicit assignment coordination

The separate `assignment_coordination` opt-in adds a minimized readiness fact to the pure
ordinary idle-wake stage. BB exposes exact direct-child execution/interaction evidence
from its existing scan, separate from diagnostic identities/titles. `internal/supervise/assignment.go`
compares that snapshot with strictly loaded current assignment declarations and performs
one bounded optional revalidation before consuming a grant. It bypasses only healthy
active-child suppression, never control gates, cadence/budgets, child authority or route rules.

The same assignments.json history holds an explicit batch selection, immutable binding,
pre-delivery attempt and explicit coordinator reconciliation. New scheduling data promotes
the record to version 2; version 1 remains readable and unsupported readers fail closed.
The tick/control lock order, optimistic record revision and source checks remain in force.
Sends allowance is reserved before atomic assignment consumption, then the existing parent
Send is called. A failed second write spends allowance but sends nothing; a crash after
consumption cannot replay the grant. Ordinary no-active-child wakes preserve the task and
retire valid grants as attempted, never delivered. No cross-file or BB observation/tell
transaction is claimed. Capacity withholds coordination notices and refuses record writes rather than dropping obligations; it does not suppress baseline ordinary wakes.

## Explicit assignment completion review

The command layer's separate `assignment_completion` opt-in guards only explicit
completion. A bounded typed private declaration identifies the current goal and
assignment revision and attests whole-objective completion. `internal/control`
checks local complete/acknowledged obligations; the command composes existing
bounded structured direct-child inventory and interaction reads under tick.lock,
then revalidates sources, goal/owner/target binding and exact decoded assignment record in the existing control mutation lock. Completed acknowledged
historical rows may remain absent after explicit inventory review; unseen
unfinished obligations never disappear. The pure local precondition cannot
infer acceptance from inventory. No new package, record schema, supervisor rule,
host hook, dispatch or authorization source is introduced. Existing completion
history/reporting projects only a successful explicit declaration. Reads of BB
and control publication are not a distributed transaction.

Explicit panel connection tasks also remain in the command layer. A session-bound
review allocates the attempt identity before starting the provider's native login
flow. Every attempt uses an exclusive new private directory and an immutable
staged executable; the original selection is never a login write target. Completion
verification belongs to that same bounded task, while status polling reads only
its local state. Catalog publication takes the existing writer lock and checks
reviewed identities again. Additive connections append a distinct selection;
replacement connections retain the old directory and revise only the selected row.
Neither path grants loop, route or BB provider authority. Cancellation never
claims credential rollback; failed/uncertain directories remain private and are
not automatically adopted. See [explicit connection limits](accounts.md#explicit-provider-sign-in).

Since v0.4.0, `daemon-shutdown` keeps lifecycle authority in the command layer: daemoninfo authenticates the invocation-bound request, then the command validator rechecks the configuration file's path and current bytes, controls, owner lease and caller under tick/control locks. It never compares with the configuration loaded at start, so an edit does not block it, and a refusal carries one of a fixed set of reasons. The endpoint says which request form it understands; a build without it gets the earlier form. Acceptance retains tick.lock through loop return and only cancels that supervisor. Busy checks refuse. It never calls target Stop or updates controls; legacy processes need their original owned lifecycle manager. See [shutdown limits](operations.md#shut-down-only-the-supervisor).

### Opt-in usage diagnostics

After a recorded check, `cmd/looptender` may collect one bounded filtered BB Codex
metadata page under the same tick/ownership fence when `loop.usage_collection`
is enabled. It does not enter the pure decision engine or the Accounts acquisition
loop. Cursor and rolling evidence share one atomic private record. Status and Panel
only read that record. See [collection contract](design/usage-measurement.md#automatic-collection-opt-in).

### Automatic BB display naming

The shared `internal/displayname` policy derives automatic display names from
`thread-title.json` only when it matches the current target thread. Observations
already made by the supervisor update that private display cache; no decision
reads it. Menu, panel and offline client views share the same result without
querying BB. BB wake headers use the same bounded, masked label, bound to the
send destination rather than the former target; they read only the existing
bounded display records and do not change stable loop identity or the wake's
nonapproval disclaimer. `display-name.json` retains custom/automatic/inherited provenance;
custom and ambiguous legacy inheritance remain pinned. No control, archive,
creation or lifecycle policy changes with display naming. `loop-role.json`,
written by `init --role coordinator`, records the role and, for a name that
follows the coordinator rule, its project and number. Display code alone reads
it (`internal/displayname.WithRole` and the limits plan, a source test holds
that). The limits plan shows the role and lists other loops last; the role
never decides what a loop does at a limit. While
`display-name.json` still holds that rule's name for that project and number,
the name is shown with the provider of the route the loop is on now. A missing,
unreadable or unknown-version role record reads as "role unknown" and leaves
the name as recorded. The record is read and written only through
`internal/pinneddir`. On Unix it opens the loop's state folder one path
component at a time from `/`, each relative to the folder opened before it
and without following a link, so a parent renamed or replaced by a link while
the path is being opened is never followed. Writing creates only a missing
last folder, inside the parent already opened; a missing parent is not created
and the role is not recorded. Reading creates nothing. The file is then opened
inside that folder without following a link and without blocking, must be a
regular file, and is read within 4 KiB; a write goes to a new temporary file
renamed into place. On Windows there is no such open. Each existing folder on
the path is checked for a link or reparse point before the missing last folder
is created, the path must resolve to itself, and the folder is opened as an
`os.Root` and checked against what was listed; a path Windows resolves
differently (such as a short name) reads as unknown. A parent replaced by a
link between those checks and the open is a window that remains on Windows:
the checks narrow it but do not close it. Studio's
coordinator lists show the same current name, while which loops count as
coordinators still comes from the recorded name; the label a successor
inherits (`livePredecessorLabel`, `inheritedName`) stays the recorded name.
`display-name.json` keeps its format, so an earlier build reads the same loop
unchanged. `internal/projectnames` keeps how this device spells each
project folder's name in `project-names.json`, keyed by the folder's resolved
path. The record and its lock file are opened through `internal/pinneddir`,
never inside a Git checkout, and a write past the reader's size limit is
refused. Only `project name` and Studio's coordinator proposal read it (a
source test holds that). Studio uses the spelling for the coordinator's display
name and first message only; the loop ID is made from the folder's name with
the same number as the name, reports and alerts name a loop by that ID, and the
online service's snapshot (`cloudSnapshotJSON`) passes every loop name through
`cloudLoopName`, which sends any name containing ` · Coordinator` as the loop
ID; a source test holds that no other path builds that payload.

## Manual memory source bridge

The native [memory command](project-work.md#native-memory-preview-inspection-and-brief-source-only)
is a command-layer diagnostic outside the supervision decision path. Inspect and
brief invoke one fixed Python entrypoint from binary-owned canonical resources,
or an explicit trusted development checkout, with isolated imports, no bytecode,
bounded time/output and a complete completion envelope. Canonical WORK/checkpoint/
coverage validation and optional offline projection stay in their existing Python
modules; no second ledger or gate schema is introduced. The brief is derived
display output, never canonical input or authority. No BB installation is required.

Setup v2 performs one canonical reference/strict-config composite capture without
Python or staging. The command pins configuration home once, includes normal
current/legacy setup roots, and passes ordered additional root/saved-service
selectors to the existing producer. It preserves original explicit indices and
all collector rows, statuses, reasons and repeat/group fields. A detached display
uses combined source/configuration coverage and acquisition totals, retaining
collector-only summaries separately. Default roles map to opaque source refs;
private output retains the complete allowed producer provenance. Generated
references never expand upgrade eligibility or become launch profiles. Applicable fallback
sources and explicitly selected standard routes use the existing captured loader;
no ambient standard-route discovery, prompt, WORK or runtime reads are added.
Private acquired descriptors and same-buffer registry admission apply to setup
only, leaving ordinary configuration loading unchanged. Public output uses opaque
refs; private output adds allowlisted identity/source metadata, never Config or
route/account/prompt content. Resource availability is separate from config
coverage. Whole-envelope output refusal never presents a prefix inventory.

Normal init can now declare optional memory resources in a new private setup.
The command owns its finite creation plan and in-memory identity recorder;
opt-in snapshot/lock/prompt/control helpers guard inner creation, publication
and cleanup while retaining canonical serializers and default callers. No new
journal, lease, work schema or authority source is introduced. See the
[new-loop binding limits](project-work.md#new-loop-memory-bindings).
A separate explicit direct-only existing-config upgrade uses immutable
`config.EditCapture` buffers and primary-only replay through the same captured
loader. The command checks exact occurrence/source/options, splices only the
supported memory declaration and compares canonical parsed semantics. It owns an
exclusive temp and one guarded rename of a private noncheckout config; directory
sync/readback and identity-only cleanup precede success. No shared snapshot or
runtime lock is introduced. Scope input selects finite direct profiles, not a
compatibility certificate: selected file equality relies on the stated trusted
controlled-launch premise and is not loaded-image proof. Known resident/service/
scheduled/client profiles refuse; no daemoninfo or adoption behavior changes.
An optional domain-separated selection digest binds validated configuration-home,
default policy and ordered root/service/host inputs into the upgrade expectation;
callers without it retain legacy fingerprint encoding. Selection binding is not
root/service observation revalidation through rename. Existing cooperative target
and direct-scope checks remain unchanged. Complete reference/private output joins
the prepublication size guard before any config staging.
Daemon/service consumption, hooks, schedules and all-loop installation remain
unwired. Source acceptance does not establish installed or natural-run coverage
across all configured loops.

<a id="offline-cortex-record-inspection-unreleased"></a>

## Offline Cortex record inspection

`internal/cortexrecords` consumes bounded caller-supplied Markdown bytes and
returns strict validated claims, asserted display relations and a counts-only
summary. `cmd/looptender/cortex_records*` owns explicit file selection, bounded
no-follow acquisition and private output gating. No config, registry, provider,
control, daemon, prompt or panel consumer reads these records. The existing
canonical WORK resources and continuity tools remain separate and unchanged.
The pure opt-in scope packet validates the complete set before retaining every
record in explicitly requested exact scopes, with complete membership inventory
and a versioned source/request binding. It does not infer applicability or resolve
exceptions. Version 2 feedback annotations reuse that pure validator and command
boundary for explicit observation/proposal/evaluation/disposition records. Typed
edges and normalized selected-record digests validate before every projection;
all receipts remain supplied claims and recorded acceptance has no authority.
No new storage, writer, execution trigger or package boundary is introduced.
See [record semantics and file limits](cortex-records.md).

<a id="sessionpipe-report-recovery-journal-unreleased"></a>

### Sessionpipe report recovery journal

Opt-in Darwin/Linux `delivery: pending` stays in internal/report. One strict
version2 record atomically carries sequence reservation and immutable tier0
bytes; a fixed stage and generation/identity checks serialize publication under
the existing sessionpipe lock. The legacy gate restricts, never authorizes, the
journal. Tick/owner/transfer checks remain command-layer responsibilities for
explicit flush/resume. No background worker, provider retry, new snapshot backend
or supervision-control authority is added. A response block exists across restart
only if persisted; otherwise the uncertain journal can be explicitly replayed
under the [qualified receiver limits](sessionpipe.md#pending-report-recovery-source-only).

<a id="explicit-cached-pr-delivery-observation-unreleased"></a>

## Explicit cached PR delivery observation

The command layer owns `delivery track/capture/clear`, physical-control and full
configuration-source checks, noncreating tick→control transactions and bounded
`pr-delivery.json` publication. `internal/prready` owns pure record validation,
raw admission and the separate single-read projection over shared fixed requests;
FC5 retains its original decoder/evaluation. No supervisor, adapter, decision,
notice or automatic consumer acts on the record. CLI status and explicit
single-loop `runs --delivery` read its bracketed cached diagnostic independently
of run history. The panel UI may explicitly request one selected-loop summary;
no automatic capture or control follows. Ordinary dock aggregate reads exclude
this optional delivery read while retaining all other status fields; the
aggregate browser projection does not consume delivery. No new lock inventory,
YAML or state/control schema
is introduced. See [PR delivery boundaries](pr-delivery.md), including
point-in-time held-file identity, cooperative namespace/ABA limits and native
platform gaps. The cache does not authenticate acquisition or grant authority.


The read-only `api/v1/pr-delivery` endpoint stays behind the dock token, on
Windows only; the panel serves the same view through Studio's loop diagnostics. It accepts only GET with one registry-derived loop key
and `identifiers=1`. It resolves a unique current entry, reads only that loop's
existing cached delivery view, then rechecks the complete entry tuple and captured
configuration sources. Changed or ambiguous bindings refuse without a fallback.
A nonwaiting gate admits one selected read per server; it adds no worker, retry
or automatic collection. These cooperative read brackets do not exclude ABA or
promise cancellation of a blocked filesystem read.

The selected PR browser adapter admits one fixed endpoint summary, including
exact decimal-string PR/revision/attempt and bounded complete field sets. It
rejects response text over 256Ki UTF-16 code units before JSON adoption (not a
streaming or wire-byte guarantee). Before writing a successful response, the
endpoint checks actual encoded bytes: 512 for the binding, 32 KiB per capture,
and 256 KiB for the complete response including its newline. At most two
captures are included; oversized or unsupported summaries are refused whole.
One request serial binds ephemeral data to the selected key and identifiers
mode. Navigation, privacy, selection uncertainty and expiry invalidate it before
any deferred rendering. Late responses cannot update newer busy/result state.
No request is made by render or aggregate refresh, and freshness-at-read is never
recomputed in JavaScript. An older binary without this endpoint reports
unsupported. Browser, installed and live acceptance require separate evidence.
See [explicit panel reads](pr-delivery.md#explicit-selected-loop-panel-read-unreleased).

### Source-only shared-paths guardian

The Darwin `internal/sharedpaths` collector runs each fixed Git operation through
one same-current-executable guardian. The command entry
`__shared-paths-guardian` is private and precedes ordinary command/runtime setup;
it requires the bounded inherited-pipe protocol described in
[the guardian addendum](design/fc3-guardian-protocol.md). A held executable identity
comes from `os.Executable`, never the supplied host request. No arbitrary command,
environment or alternative program is delegated to the guardian.

The parent observes READY before sending GO, validates correlated worker status,
and signals the still-owned guardian group before reaping or waiting for output
EOF. Signal errors, missing status, stream overflow and unknown closure refuse
results and retain scratch. Known worker exit status remains distinct from the
guardian's expected termination. This supports the cooperative pinned Git profile,
not universal descendant extinction or hostile-process containment. Package
fixtures and hidden-entry source support are not installed, SDK or live project
acceptance. The explicit BB command now connects typed host describe/validate/collect
to bounded configuration/control admission and this collector; see
[shared-path observation](shared-paths.md). The command compares complete source
bindings before dispatch and again before returning, without creating state or
clearing holds. Frozen request fields remain supplied data, not authentication.

### Explicit duplicate-goal projection (source only)

`goal duplicates` compares current typed goal revisions from 2..16 explicitly
selected registry references. Registry and captured config bindings, private goal
records and physical config/runtime aliases are checked in two passes. Only the
same identity/revision and UTC-normalized full typed contents produce a match;
conflicting contents stay identity_conflict and partial evidence remains visible.
Normal labels are generated L1/L2 aliases; registry IDs require --private. No paths,
text or digests are emitted. The command neither follows goal refs nor reads prompt,
task, control or provider state; no durable ledger, locks or runtime mutations are
added. The consumed control parser preserves ordinary LoadGoal semantics while the
new path prevalidates strictly. Final-component/cooperative acquisition is not
ancestor fencing or an atomic fleet snapshot. See [contract and limits](goal-duplicates.md).
