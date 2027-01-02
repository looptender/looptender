# Private goal metadata

In v0.1.4, `keepgoing goal create|revise|show` records what a loop is working toward. The record has a generated stable ID, an owning loop name and an ordered revision history. Its only state is `recorded`: this means a specification was saved, not that work is running, accepted or complete. Loop controls remain the authority for supervision.

This is a metadata feature. It does not generate a plan, modify the saved prompt, start a turn, execute a next action, validate a reference or run a reviewer. An explicit `loop.prompt_goal: true` setting can include the latest specification in automatic messages; see below. v0.4.0 binds each new completion declaration to the active goal ID and revision, including its descriptive evidence references. `complete` and `resume` do not change the goal record. External verification/review stages and acceptance policies remain unfinished; do not treat an old completion hold as acceptance of a newly revised goal.

<a id="read-a-project-goal-unreleased"></a>

## Read a project goal

From v0.6.0.

A project has one goal. Each loop keeps its own task. To inspect a
registered Cortex project, choose its repository or its slug.

```sh
looptender goal show --project /work/example-app
looptender goal show --slug example-app --json
looptender goal show --slug example-app --private
looptender goal show --slug example-app --previous --private
```

The summary shows the source, recorded revisions, dates, writers and item
counts. A list nobody has started differs from an explicitly empty list.
Use `--previous` to select just the preceding revision. It fails if there
is none. Only `--private` includes the person's goal, done test and item
text, as JSON. It uses the same cooperative person check as
[setting a working agreement](working-agreement.md). A session without
detectable markers can pass that check.

Before a history exists, the command shows a confirmed agreement answer
with its date. With no stated goal it prints the fixed default guidance.
This writes nothing. A damaged or conflicting source reports an error
instead of falling back to the default.

This first slice reads one bounded history segment in the registered
project folder beside `agreement.json`. Project `goal.json` uses version 2
with the project slug, stable goal ID and up to 128 ordered snapshots
within 1 MiB. The matching `goal-adoption.json` identifies the project,
goal ID and whether the first snapshot came from the agreement. Either
file alone is an error. There is no command to create, adopt or revise
these files yet. Only person-authored snapshots are supported. Project
history never enters a prompt, check or control. The commands below
continue to address a single loop.

## Create and inspect

Save a JSON specification in a private file outside the checkout. Keep sensitive text out of shell arguments and public repositories. For example, a fictional specification could contain:

```json
{
  "title": "Deliver the approved roadmap",
  "objectiveRefs": ["private/roadmap.md"],
  "acceptanceRefs": ["private/acceptance.md"],
  "scopeRefs": ["private/scope.md"],
  "authorizationRefs": ["private/authorization.md"],
  "nextAction": {
    "summary": "Verify the next approved milestone",
    "refs": ["private/next-action.md"]
  },
  "evidenceRefs": ["private/verification-notes.md"]
}
```

```sh
keepgoing goal create -c loop.yaml --file private-goal.json
keepgoing goal show -c loop.yaml --json
keepgoing status -c loop.yaml --json
```

Creation refuses an existing goal. Output and ordinary status contain only `id`, `revision` and `state`; titles, next-action text, the owning-loop field and references from the goal record are withheld. Existing status fields retain their existing behavior. To intentionally inspect the full private record, including all prior specifications:

```sh
keepgoing goal show -c loop.yaml --private
```

This prints private JSON to stdout. Use it only in a private context. No goal text is appended to run history, sent in reports or passed to a provider by these commands.

## Revise explicitly

Supply the ID and current revision from `goal show`, with a complete replacement specification:

```sh
keepgoing goal revise -c loop.yaml \
  --id goal_0123456789abcdef0123456789abcdef --revision 1 \
  --file revised-private-goal.json
```

The result is revision 2 of the same goal. Every accepted edit appends a revision, even if its contents are identical. A mismatched ID or revision is rejected without changing the record. Omitted optional fields are cleared in the new specification; earlier revisions remain intact. Evidence and authorization references are descriptive pointers only, not verified evidence, approval tokens or permission to act. No file or URL is read or executed through these references, and relative paths have no automatic resolution semantics.

Creating and revising acquire the tick lock, verify the loaded config/fallback sources, then acquire the control lock to check BB ownership and write `goal.json`. They wait up to five seconds for the tick lock, which the daemon holds for the length of a check. If it or the control lock is still held, they save nothing, exit 75 and say so: the lock is held only briefly, and running the same command again in a few seconds is the fix. Another BB owner must first use the existing explicit takeover flow. Identity-free terminal/scheduler calls can use the current claim, as other controls do. This is cooperative local coordination, not authentication. The goal's owning loop name must still match the config; a rename/migration command is not implemented.

All holds, owner claims, counters and active targets are preserved. A new goal never enables a loop or clears an existing completion/awaiting-user hold. Metadata survives process restart; ordinary target changes do not edit it. Authorized retarget and same-loop transfer retain the goal ID, every revision and all references. Revision-bound acceptance policies and external-result invalidation remain separate roadmap work. Older binaries do not understand goal metadata, and deleting/copying runtime files is outside these guarantees.


## Completion declarations

A new `keepgoing complete` declaration saves `control.completion` alongside the
completion hold: `goal_id`, `goal_revision` and `declared_at`. This identifies the
exact saved specification, including its `evidenceRefs`, at declaration time.
The control lock serializes this read/write with goal edits. With assignment
completion enabled, successful `--review-file` also saves `assignments` and
`assignment_revision`, pointing to the reviewed record with its declared handoff
evidence. The review file itself is not copied or fetched again. These remain
agent/operator declarations, separate from independent verification or any
policy-required human acceptance. External stage-result storage is not implemented.

Ordinary JSON status includes that record and `completionGoalComparison`:
`same_revision`, `different_revision`, `different_goal`, `unavailable` or `unbound`.
Text status names the declared goal/revision and the comparison. Goal titles,
references and review-file paths are excluded from this metadata. The existing
control note remains mutable control text, not an immutable evidence ledger.

Revising a goal preserves the declaration and every hold. Repeating `complete`
while already completed does not rebind the original declaration or backfill a
legacy hold. An explicit `resume` retains this latest declaration as history;
a later new completion replaces it with the then-current goal/review revision.
The `completed` flag remains the authority for the hold. Missing goal metadata
allows ordinary completion with an unbound record, preserving existing loops;
invalid or wrong-loop goal metadata refuses a new completion without changing
controls. Existing completed records without binding remain readable and unbound.
Stop and pause remain available for repair. Older binaries can ignore or discard
this optional metadata. The build-adoption state format rises to 7 so a daemon
cannot automatically switch back to a build that would drop it; mixed-version
writers and manual runtime-file changes
are outside its preservation guarantees.

Offline fixtures cover exact revision binding, reload, revised goals, retained
holds, repeated and legacy declarations, review binding, corruption, locking,
retarget round trips and transfer/recovery with unchanged goal bytes. No live
provider adoption, installed upgrade or external acceptance has been verified.

## Storage and limits

`state_dir/goal.json` is a separate private record (0600 on Unix, inside the private runtime directory), written by atomic replacement using the existing control writer. This does not promise power-loss durability or filesystem access isolation from an operator who can edit runtime files. Missing records are compatible with existing loops; corrupt, unsupported-version or non-regular records, including symlinks, refuse edits. Status reports a generic goal error without printing raw input. With the default `prompt_goal: false`, missing or invalid goal metadata does not by itself change ordinary tick decisions; stop and pause remain available. Admission of a [new ordinary completion declaration](#completion-declarations) is separate: a missing goal yields an unbound declaration, while invalid or wrong-loop metadata refuses the declaration without changing saved controls, regardless of `prompt_goal`. Opted-in messages require a valid goal for this loop before sending; stop and existing holds still win.

v0.4.0 accepts one whole JSON input object of at most 3 MiB (UTF-8 file bytes, including escapes and whitespace), with a nonblank title (up to 256 bytes) and nonempty `objectiveRefs` and `acceptanceRefs` arrays. Unknown fields and trailing JSON are rejected. Each reference array has at most 32 entries, each nonblank and at most 2,048 bytes. Optional `nextAction` needs a nonblank summary of at most 1,024 bytes. The input cap admits the largest compact canonical specification (2,367,691 bytes with worst-case six-byte JSON escapes) with formatting headroom. Oversized input is refused before parsing without echoing or truncating it. This does not increase field limits or promise that every parsed specification can be stored: the separately encoded history, including all prior revisions, is still capped at 128 revisions and 1 MiB. Escape-heavy specifications can exceed that storage cap even on creation. Reaching either cap refuses the edit without discarding history; archival/replacement workflows are not implemented.

Offline storage and command fixtures cover reload, competing edits, ownership, holds, history limits, malformed records, private output, lock contention and zero provider calls. No live goal adoption or provider walkthrough has been performed.

## Current goal context in wake messages

With v0.1.4, set `loop.prompt_goal: true` to explicitly share the current private goal specification with the agent on each wake, nudge, recovery re-prompt, handoff and switch-back. In v0.2.0 a BB recovery made by [retrying the failed turn](operations.md#recovering-a-failed-bb-turn-by-retry) sends no text, so it carries no goal. This sends the title, all current reference lists and next-action metadata, plus the goal ID/revision. Prior revision contents are excluded. The default is false, so existing loops never begin sharing private goals automatically. Goal create/revise/show still send nothing themselves.

```yaml
loop:
  # Other required loop fields are omitted here.
  prompt_file: wake-policy.md
  prompt_goal: true
```

Keep `wake-policy.md` focused on stable operating instructions. For example: “Read the current authorized roadmap and evidence before selecting the highest-priority unfinished work. Honor newer user steering.” Store the task specification once in the goal record and revise it with the expected ID/revision. Avoid copying a temporary milestone or “start with X” into the scaffold. A saved next action can also become outdated: the agent must check the current sources. Referenced files are not embedded, read or verified by looptender; relative references have no automatic base resolution, so use unambiguous references the agent can access.

The renderer reloads the latest saved revision when composing each message. Cooperative goal edits use the same tick lock as production sends. A custom handoff file replaces the ordinary scaffold but still receives the opted-in current goal context. This transports descriptive metadata, not authority to widen scope, proof of acceptance, a planner or automatic goal revision. No goal text is added to looptender's reports or incident history, but the receiving agent/provider may retain messages. Headless runner request artifacts may also contain the sent prompt under their existing private storage behavior.

Missing, corrupt or wrong-loop goal records refuse the send before reserving its send allowance; no stale cached goal is substituted. Normal status observations or probes may already have occurred. A dry-run previews decisions without validating/composing the goal message. Stop, pause, disabled, awaiting-user and completed controls keep their existing precedence. This does not update already-running turns or queued messages, fence external writers that ignore locks, detect semantic drift in a roadmap, or establish acceptance of that goal revision.

Offline fixtures cover revised goals across ticks, opt-in privacy, legacy behavior, unavailable records, handoff variants, holds, and logs/reports without private goal text. Live provider adoption remains unverified. In v0.1.5, `init --with-goal` and the wizard choice can create revision 1 and enable this transport during disabled setup; see [goal setup](setup.md#optional-goal-during-setup). The rebuilt BB setup UI exposes this choice and displays only recorded identity/revision in ordinary diagnostics. Live setup verification and external revision-bound results remain unfinished.


### Sending an unchanged goal once

Off by default. With `prompt_goal: true` every wake, nudge and re-prompt repeats the whole goal specification and its fixed preamble. Set `loop.prompt_goal_on_change: true` as well to send the goal in full only when the conversation may not have it, and otherwise one fixed line:

```text
Current keepgoing goal: goal_<id> revision <n>, unchanged since the last full copy this loop sent to this conversation. Use that copy; if you no longer have it, the full copy can be read from this loop's private goal record.
```

The line names no command: the composer knows neither the command name nor the configuration path the loop's own prompt uses, and a person or the loop's prompt can say how to read the goal record (for example `keepgoing goal show --private -c <config>`).

```yaml
loop:
  # Other required loop fields are omitted here.
  prompt_file: wake-policy.md
  prompt_goal: true
  prompt_goal_on_change: true   # needs prompt_goal
```

A wake, nudge or re-prompt carries the goal in full when any of these holds, and the short line otherwise:

- there is no record of a full copy whose adapter call returned, or the record is unreadable; a full send that failed clears it;
- the goal ID or revision differs from the copy's;
- the target differs from the copy's, as after a handoff or switch-back to another target;
- the adapter reports that the next turn starts a new conversation: a headless agent with no saved session (after `looptender session reset`, or one that never resumes a session), an ACP route (Antigravity, a generic ACP agent, Grok Build through its ACP transport) with no saved conversation, or a different conversation than the copy went to (another saved session, another BB thread). An adapter that cannot say (process adapters, Grok Build's own CLI adapter) relies on the other rules;
- 12 short sends have returned since the copy;
- the copy is 4 hours old, or its time is in the future.

The last two exist because a provider may compact a conversation and drop the copy, and looptender cannot see that. At a twenty-minute wake spacing twelve sends is about four hours, so the two bounds meet; one full copy in every twelve keeps most of the byte saving while capping how long an agent can go without the goal. The rule is a pure function, `prompt.ChooseGoalForm`, with a table test. Handoff and switch-back briefs, including a new-thread handoff, always carry the goal in full. Child-error notices that carry no goal are unchanged.

A changed [working agreement](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes) also makes the next send a full one.

The short line takes the full goal's place and nothing else moves: a wake is the BB wake header, then the configured prompt, then the goal (in full or as the short line), then, last, the supervision context block when `prompt_context` adds one. The two settings are independent and each keeps its own record of what it last sent: `goalCopy` for the goal, `contextSent` for the context.

looptender reads only the goal's ID and revision and the adapter's conversation identity for this choice. It never reads or compares goal text or conversation content. The conversation identity is kept in `state.json` only as a 16-hex-digit hash, in the `goalCopy` record, which a transfer clears.

With the setting unset every message is byte-identical to before; a fixture checks this. The saving is measured in bytes per send, not in tokens, and is small beside the context a turn already reads: a goal of a few kilobytes is a small share of a turn's input. Fixtures only; not observed with a live provider.


### The goal in the person's own words

Off by default. Only [the terminal review of an offered goal](design/goal-inbox.md#the-terminal-review-as-built) sets it, when a person answers yes; the one source built so far is [a folder of text files](design/goal-inbox.md#the-file-source-as-built), checked with fixtures only. It is the part of a [goal folder](design/goal-inbox.md) that carries what a person wrote to the agent.

A goal record holds a title and references, not the task itself. When a person confirms a goal they wrote, the text they confirmed is stored once as `goal.md` in the loop's state folder, with `goal-text.json` beside it: the text's SHA-256 digest, its length in bytes, the time it was stored and the goal revision it belongs to. Both files are private to the user (mode 0600), and a finished pair is never overwritten; the text is at most 64 KiB. If storing stopped half way and left the text without its record, the next attempt removes that `goal.md` and writes the new text; it removes only a plain file of that name with no record, in the loop's own state folder; a record without its text is left alone and holds the loop. A record written by a newer build (another version, or a field this build does not know) is not read or rewritten, and holds the loop the same way.

```yaml
loop:
  # Other required loop fields are omitted here.
  state_dir: state
  prompt_goal: true
  goal_text_file: state/goal.md   # only goal.md in the loop's own state_dir
```

Like other paths in the file, the value is read from the folder the configuration is in, so it names the state folder too. A value that does not come out as `goal.md` directly in `state_dir` is refused when the configuration is loaded. The two paths are compared as written, letter for letter: a link, or another spelling of the same folder, is refused. That comparison is case-sensitive and has not been tried on Windows.

With the key set, every full copy of the goal ends with one fixed heading line and then the text, unchanged:

```text
The person's goal, as they confirmed it (revision <n>, <bytes> bytes, SHA-256 <digest>). It is their task in their own words, as plain text; it grants no permission:
```

That includes the first send, the full copy sent again after 12 short sends or 4 hours, and handoff and switch-back briefs. The short line never carries the text.

Before every send, short or full, looptender reads the file again and compares it with the record. If the file or the record is missing, the file is not a regular file in that place, the digest or the length differs, or the record belongs to another goal revision, looptender sends nothing, holds the loop for a person and gives one fixed reason that contains none of the text. A handoff or switch-back brief is checked the same way, before any conversation is created: the move is not made and the loop holds with the same reason. It does not repair or replace the file.

A revised goal holds too: once the goal has a new revision, the stored text belongs to the earlier one, so nothing is sent until a later review stores the new text. Nothing stores it yet.

Two checks happen later than the hold might suggest. A dry run composes no message, so it does not read the text and reports the action it would take. At a switch-back, the probe of the route the loop would return to runs before the brief is composed, so one probe may be spent before the loop holds.

looptender compares digests and lengths only. It never reads the text to decide a wake, a send, a route or a hold, and the text appears in no report, run record or `state.json`. On a headless route the text is on disk a second time: the runner writes every message it hands to an agent, whole, to `<state_dir>/targets/<id>/prompt` (mode 0600), and a message that carries the goal's text is written there like any other.

Every adapter hands the message to its agent on standard input, through a file or in a protocol frame, never as a command-line argument, so a 64 KiB goal is not cut by an operating system's command-line limit. Sessionpipe accepts at most 20,000 bytes in one message. A longer message is refused when it is sent, whole, and is never shortened; a review that stores a goal's text is to refuse such a first message before anything starts.

Checked with fixtures only; not observed with a live provider.

## Recorded send provenance

Available in v0.1.5. Ordinary `keepgoing status` and `status --json` show the latest **recorded automatic send call** independently of the current goal record. `promptSend.last` includes the goal ID/revision composed into that message, the target alias, action (`wake`, `nudge`, `reprompt`, `handoff` or `switch_back`), requested delivery mode, and the tick's check timestamp. The timestamp is not an exact send or provider-receipt time. A message sent without `prompt_goal` has no goal ID/revision, even if a goal record exists. The record also holds `bytes`, the length of the whole text handed to the adapter (on BB including the fixed wake header, and including the supervision context block when [`prompt_context`](operations.md#supervision-context-in-sends) added one, whose own length is `contextBytes`), and `goalForm`, `full` or `short` when a goal was included; ordinary status prints them as a `size:` line. `promptSend.goalCopy` shows the latest full copy's goal, revision, target, time and the short sends since; see [sending an unchanged goal once](#sending-an-unchanged-goal-once). Both are diagnostic only: no rule reads the size, bytes are measured and tokens are not.

- `adapter_returned`: the adapter returned without error. A queued message may still be waiting; a process adapter may only have started a command. This does not establish receipt, agent adoption, execution or acceptance.
- `adapter_error`: the adapter returned an error, including an unsupported operation. Delivery remains uncertain; a failure does not prove that no side effect occurred. Raw error text is excluded from this record.
- `availability: unavailable`: no supported valid record was retained. This includes older binaries and states without a captured send; it does not prove that nothing was sent.

`currentGoalComparison` compares only the saved ID/revision to the current goal metadata: `same_revision`, `different_revision`, `different_goal`, `not_included` or `unavailable`. It is not a semantic drift detector. Revising a goal does not rewrite already queued prompts or their evidence. Current goal and state are independent reads without a lock; the comparison is advisory, not an authorization to resume or replay anything.

The bounded latest-call record lives in `state.json`, saved after the tick's action path. A crash or failed state write can lose newer attempt evidence and leave an older record. Only the last returned call survives when one tick tries multiple candidates; earlier attempts are not a complete history. Dry runs, failed composition/reservation and checks without sends do not invent or refresh a record. Holds preserve it across later checks and restarts. Primary transfer clears it along with old thread observations; other target aliases refer to the configuration at that historical check, not verified current session identity. No prompt text, source path, reference contents or raw adapter error is added to this metadata.

Offline fixtures cover goal changes across fresh ticks, failed and unsupported sends, queued revision history, handoff/switch-back composition, transfer reset, legacy/malformed state, status comparison and privacy. This does not add source-file revision tracking, durable pre-send intents, a full attempt ledger, confirmed delivery, incident-timeline or registered-client projection, or live provider verification. These remain separate F2 acceptance work.

v0.3.0 adds a separate opt-in [whole-objective completion review](assignments.md#whole-objective-completion-review)
for BB loops using assignment lifecycle. That opt-in additionally checks the current assignment revision and requires a whole-objective declaration.
The goal record remains descriptive and its references are not fetched or treated
as independently verified acceptance. Other loops retain ordinary declaration behavior and make no additional BB queries.
