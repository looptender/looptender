# Looptender lanes (design)

Status: design, approved. The owner approved decisions A–D as written at
`b786cd6b` on 2026-12-07 (comment on pull request #862, recorded in the
coordinator's decision record). Slice 1 is pull request #866.

## Why

Today Looptender has lanes only through its BB integration, where a lane is
a child thread of the coordinator's thread. Looptender observes those children
(count, state, errors, pending questions) and never creates one
([what looptender does for lanes today](../coordinating-lanes.md#what-looptender-does-for-lanes-today)).
A coordinator on any other harness has no lanes Looptender can see.

The owner's direction on 2026-12-07 is that Looptender is separate from every
coding harness and drives them through adapters. Portable lanes have been a
priority since 2026-12-05. This design gives Looptender its own lanes: a
worktree, a headless session on a configured route, a parent link in
Looptender's records, completion read from structured results and the lane's
own handoff, and a wake for the parent coordinator. The BB integration's child
threads become one backend among several.

## Design choices

- **Parent link.** A lane record names its parent loop. Lanes do not spawn
  lanes in slice 1, so nesting is one level by construction. Deeper nesting
  stays a [coordinator convention](../coordinating-lanes.md#keep-nesting-shallow).
- **One notice rule.** Every finished lane is announced to its parent once.
  There is no per-lane notice setting. A coordinator that wants fewer wakes
  batches its lanes.
- **Fixed-field notices.** Looptender never reads transcript text, so the
  notice carries the lane ID, its state, the handoff outcome and the command
  that shows the rest. It never carries the lane's output.
- **Settled from structured fields.** A finished turn is classified from the
  runner's exit status and the agent's result JSON, then from the lane's
  handoff document.
- **Worktrees without deletion.** `lanes spawn` runs `git worktree add -b`.
  Looptender never deletes a worktree or branch by itself. Removal goes
  through the existing person-approved [`lanes cleanup`](../lane-disk.md).
- **Refuse rather than queue.** A per-loop cap on running lanes plus the
  existing [admission check](../coordinating-lanes.md#use-lanes-to-advance-independent-work).
  Over the cap, spawn refuses with exit 75 and the coordinator tries again
  later. There is no queue in slice 1.

## Commands

The `lanes` command already has `inventory` and `cleanup` ([lane disk](../lane-disk.md)).
The new subcommands sit beside them, so there is one word for lanes:

```sh
looptender lanes spawn -c LOOP.yaml --id docs --route claude-b \
  --repo /work/example-app --base origin/main --branch lt/docs \
  --prompt-file /private/example/briefs/docs.md
looptender lanes list  -c LOOP.yaml [--json]
looptender lanes show  -c LOOP.yaml docs [--json]
looptender lanes stop  -c LOOP.yaml docs
```

- `--id` is the coordinator's name for the lane, unique within the loop.
- `--route` names a route the person already configured: `primary`, or the id
  of a candidate in the loop's fallbacks file. Slice 1 accepts only headless
  Claude Code (`adapter: claude`); Codex (`adapter: codex`) follows, then ACP
  (Antigravity). The route's account, model, effort, permission mode, budget
  and environment are used as configured. Only `workdir` is replaced by the
  lane's worktree.
- `--prompt-file` is copied into the lane's directory, so a later edit to the
  brief does not change what the lane was given.
- `list` and `show` only read. `stop` asks the running turn to stop and
  records `stopped`; it deletes nothing.

`status` gains one line per loop with lanes: running, settled, and
announced counts.

## Records

Nothing goes into `state.json`. Installed state format 10 is unchanged.

```text
<state_dir>/native-lanes/lanes.json      version 1, the lane records and policy
<state_dir>/native-lanes/<id>/           one directory per lane
    prompt.md                            the brief as given
    turn files                           the existing headless runner's (run.json, stdout, exit, session)
    handoff.json                         written by the lane, read by settle
    worktree/                            the git worktree (default location)
```

`lanes.json` is a separate versioned file. It is written atomically under the
loop's tick lock. A reader refuses any version it does not know rather than
rewriting it. Older builds never open it. Each lane record holds its id,
parent loop name and config path, route id, adapter, repository, base,
branch, worktree path, spawned-at time, state, the handoff outcome once read,
announced-at time and notice attempts. It holds no prompt text and no output.

### Reserving a move at a usage limit

Unreleased. A check can resume a [Looptender lane](../native-lanes.md#moving-at-a-usage-limit)
after reserving its move. The runner checks the session and failed turn
under the turn lock. The supervisor checks the current step, limits and
controls again before starting. Only a confirmed start changes `unknown`
to `running`. The next ordinary wake can carry the move notice.

Only a finished turn with a structured `rate_limit` and a known session
can qualify. The coordinator can be at a usage limit in the same check.
The decision uses the coordinator's order and checks for the later steps,
leaving out models already at a limit and steps this lane has tried. The
chosen step must say `lanes: same` for a resume. A different agent
requires the separate rule below. A login change alone holds. A lane with its own Codex permission profile also holds.

Version 4 of `native-lanes/lanes.json` adds five optional fields.

- `moveLogin` identifies the provider and login folder for comparing limits.
  With no move rule, the digest is kept in `spawn-login.sha256` beside
  the prompt, bound to the loop, lane, route, adapter and spawn time.
  If a later check collects a limit, it copies the identity into the
  record with the limit. A different login on the route prevents a live
  lookup. Evidence from the original
  turn still counts against the original login. Without a saved login it
  counts against every login of the lane's provider. Identity alone never
  permits a move.

- `moveSettings` is a digest of the route settings as applied to the lane.
  It includes the home folder and environment names. It excludes credential
  values and their hashes. An endpoint for the provider in the route or
  loop environment rules out a move, even if both steps set it. An
  inherited login or billing override outside the route also rules it out.
  The digest detects changes to names and folders. It cannot detect a
  change to another environment value under the same name. A missing
  digest or inherited login folder leaves the lane held.
  A build that adds a field to these settings can change the digest too.
  In that case waiting lanes hold. It cannot detect a person changing the login inside the same folder.
- `limit` identifies a failed turn by the runner's start time within this
  session and records any reset, model family or whole-login limit. Only a
  direct limit on the Claude Code result or Codex failed turn qualifies.
  The reader requires one session and one terminal failure. For an unfamiliar
  `seven_day_` window the suffix counts as a family only when it occurs in
  the failed model name. Other unfamiliar windows cover the failed model.
  A Claude result without a named rejected window holds the whole login
  unless a [fresh usage reading](../native-lanes.md) identifies the
  blocked family for lane moves. Version 5 saves `scope` on such a
  failure. It starts at `pending`, changes to `retry` before the first
  attempt and `spent` before the second. The previous reader refuses the
  new field and version. The reading stays in memory for that check.
  Reservation and start require the same failed turn, still without
  a named window, and the same usage grant. A move keeps the blocked
  families. No reset is inferred for the coordinator.
  A result with `is_error: true` can have subtype `success`. The terminal
  reason `api_error` and stop reason `stop_sequence` do not identify a
  cause. All reported causes must agree on a usage limit.
  A blocked window alone cannot turn an unknown or network error into a move.
- `pendingMove` binds that failure to a step and its settings before the
  handoff is archived. Recovery checks the same turn, step, settings,
  controls and limits again. No slot or daily start has been charged yet.
- `moves` records each reservation in order, with both route IDs and models,
  whether the turn started and the coordinator was told, the time, the reset if known and the effort for the next turn.
  A different failed turn is required for another move. The lane keeps
  its ID, branch, worktree, session and every tried step for its lifetime.
  Each reservation uses
  a running slot and counts against the rolling 24-hour lane cap. The limit
  is five per check. The loop's send count stays unchanged.

Under the lanes lock, the reservation saves any old handoff as
`out/handoff.before-move-N.json`. It links the file there before removing
the old name. If both names refer to one file, recovery finishes removing the old name.
If they name different files, the lane holds and keeps both.
If interrupted after removal but before saving the record, the next
reservation can proceed with the earlier result still in the archive.
When the pending step no longer qualifies, it can be cleared before a
new decision. The old handoff stays archived. The failed turn names the
archive so the final record can digest that result if the move is abandoned.
A lane with a final record can never move. The reservation reads the clock
under the lane lock.
The record then changes the route and sets the lane to `unknown` in one
write. An interruption after that write leaves the slot taken and the
lane held, even if no turn started. No check retries it.

Older records without these fields keep their existing version until a new lane or limit needs them. The previous
reader rejects unknown fields and checks the version against the contents,
so it refuses version 4 on read and cannot rewrite it. The separate
installed state format stays at 18. See [rollback](../native-lanes.md#enable-with-caps).

### A lane rule for another provider

Version 6 of the lane file adds `providerRule` only for lanes with a
qualifying destination at spawn. The version 5 reader refuses the new
fields and the version. The adoption format is separate. A rule holds
the digest of the original task, its length before trailing line feeds,
their count and a settings digest per approved step. The task is the
prefix of the saved prompt before the working agreement and handoff
instructions. Restoring its trailing line feeds and checking the digest
lets the decision reject changed tasks without saving a second copy.
The rule contains no transcript or credential.

The decision uses the current list and checks a step against its saved
digest. It checks the source session and finished turn again, verifies
the original task and proposes a pending step tied to that session and
turn. A pending step for another provider cannot authorize a resume.
Before archiving a handoff, the check saves the pending step and the
archive name. Recovery can still choose again before a start is charged.
Under the lane lock the check validates the proposal again and reserves
the start as `unknown`. This writes version 7. Version 6 refuses the
new move fields. The reservation saves the source adapter, login digest,
session ID and limit scope. Earlier moves count against that same source
login. The destination becomes the lane's route and gets a fresh turn
folder, `provider-turn`. The old turn folder stays intact.

Immediately before launch the runner checks the reservation and repeats
the decision with the charged slot and daily start accounted for once.
The worktree must still match the Git link recorded at spawn. The original
task must still match its digest. The old runner must still show the same
finished failure and no stop request. The control record is read again.
Only a confirmed launch changes the reservation to `running`. A crash or
unknown outcome leaves the charge in place and permits no retry.

Settlement reads the destination turn, keeps the original lane ID and
writes one final result. A limit on this session is final. The usual
finished-lane notice includes both providers.

### Assignment model

The lane writes the same handoff document as any other lane
([lane document](../assignments.md#lane-document-coordinator-import-acknowledgement)),
with `declaredBy` set to its lane id. Looptender checks it with the existing
handoff validator, except that `declaredBy` is the lane ID rather than a thread or ACP lane key. A coordinator
that uses the assignment lifecycle imports and acknowledges it exactly as
today. Slice 1 does not write `assignments.json`: putting a native lane into
that record needs a new session backend (`looptender`) and a new record
version, which older readers would refuse. That is a later, separately
reviewed slice.

## Lifecycle

```text
spawn -> running -> ended -> settled (complete | unfinished | waiting | superseded)
                          -> no_handoff
                 -> error (class from structured fields)
                 -> stopped
spawn failed before the wrapper confirmed it ran -> unknown (held, never retried)
```

A turn ending is not completion. `settle` reads the runner's exit status and
Claude Code's result JSON (`is_error`, `subtype`, `api_error_status`,
`stop_reason`), never the result text. Then it reads `handoff.json`:

| Turn | Handoff | Lane state |
| --- | --- | --- |
| still running | n/a | `running` |
| ended cleanly | valid, outcome X | `settled`, outcome X |
| ended cleanly | missing or invalid | `no_handoff` (unknown outcome: the coordinator decides) |
| ended with an error class | any | `error`, class kept |
| stopped by `lanes stop` | any | `stopped` |
| wrapper never confirmed | n/a | `unknown`: counts against the caps, held, never retried |

A refusal (`stop_reason: refusal`) is recorded as `error` with class
`refused`. It is never retried and never moved to another route.

## Waking the parent

The parent loop's ordinary check runs `settle` for its lanes under its tick
lock. Then:

1. Running native lanes count as active child work. This is the same
   suppression a BB loop gets from its children: the coordinator is not woken
   or nudged while its lanes work.
2. When a lane has settled and is not yet announced, the decision engine
   sends one wake (`lane settled`). It uses the same gates as the existing
   child-error wake: the session is idle, inside its window, no retry or queue
   pending, minimum wake interval kept. Every hold, pause and stop still wins.
3. The wake prompt carries one fixed line per settled lane, for example
   `Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c LOOP.yaml docs`.
4. When the adapter accepts the send, the lanes are marked announced in
   `lanes.json`. A send it does not accept counts an attempt. After
   `loop.errors.max_reprompts` attempts the notice is given up and `status`
   says so, as for child errors.

A lane waiting on a person (`waiting` with blocker `person`) is announced like
any settled lane. Looptender never answers it. The coordinator decides, and a
person gate stays held.

This works for any parent adapter. A BB coordinator with native lanes gets the
same wake.

## Caps, disk and cleanup

- **Opt-in, by a person.** Spawning creates a conversation and a worktree, so
  it is off until a person enables it for the loop:
  `looptender lanes enable -c LOOP.yaml --max-active 2 --max-per-day 12`.
  This is refused from inside a supervised session (the existing supervised
  marker check). Disabling is never refused.
- **Caps.** Spawn refuses (exit 75) at `max-active` running lanes, at
  `max-per-day` spawns in a rolling 24 hours, or when `admission check` says
  the machine is overloaded. Unknown spawns count against both caps.
- **Spacing.** None beyond the caps. A lane is a bounded task the coordinator
  chose, not an automatic retry.
- **Disk.** Lanes use the shared build caches
  ([share build caches](../coordinating-lanes.md#share-build-caches-across-lanes)):
  spawn passes `GOCACHE` and the npm/pip cache variables from the loop's
  environment unchanged. `lanes inventory` learns native lanes in slice 3,
  using the same reclaimable rules: idle, clean, no open pull request, a
  merged or closed one, nothing unpushed.
- **Cleanup.** Never without a person. `lanes cleanup --request` stays the
  only path that removes a worktree. A settled lane's record and turn files
  are kept as history.

## A coordinator outside BB

A coordinator running as a headless Claude Code loop (the loop's primary is
`adapter: claude`) drives lanes with the same commands from its own turn:

1. It writes a brief to a file it owns and runs `looptender lanes spawn ...`.
   The command returns once the lane's wrapper holds its turn lock.
2. It ends its turn. Looptender keeps it from being woken while the lane runs.
3. When the lane settles, Looptender wakes it with the fixed notice. It runs
   `looptender lanes show ... docs`, reads the handoff's evidence refs, and
   reviews the pull request.

Spawning from inside a supervised session is allowed only for that loop's own
config (the supervised marker must match the `-c` loop). A session cannot
spawn lanes for another loop. A person at a terminal can spawn for any loop
they own.

## BB stays an adapter

A lane record has a `backend` field. Slice 1 writes only `headless`. BB
children keep their current path: observed through `bb thread`, counted, never
created by Looptender. A later slice can add `backend: bb` so `lanes list`
shows BB children in the same view, and optionally `lanes spawn --backend bb`
calling `bb thread spawn`. That would be a second conversation-creating path
and needs its own decision. The supervisor core (decide, settle, records) does
not know which backend a lane uses beyond that field.

## Authority this grants

The original command design changed two rules in [AGENTS.md](../../AGENTS.md) and
[architecture](../architecture.md#rules-that-do-not-bend):

1. *"It never edits, commits to, or merges repositories."* `lanes spawn`
   creates a branch and a worktree (`git worktree add -b`). It never commits,
   pushes, merges, rebases or deletes. The lane agent commits under its own
   authority.
2. *"It creates a conversation in exactly one case."* `lanes spawn` is a
   second case. It is opt-in per loop by a person, capped, and an unknown
   outcome holds and is never retried. In the first slice, only the coordinator
   or a person running the command could start a lane.

Later changes allow the supervisor to [start a requested lane](../native-lanes.md#a-codex-coordinator-requests-the-supervisor-starts)
and, in unreleased source, [move an existing lane at a usage limit](../native-lanes.md#moving-at-a-usage-limit).
The latter can start a new session for the same lane only with a person's
`lanes: new-provider` rule.

Decisions, approved by the owner on 2026-12-07:

- **A.** Accept the two rule changes above, scoped to `lanes spawn`.
- **B.** Worktrees under `<state_dir>/native-lanes/<id>/worktree` by default.
  The alternative is next to the repository, which is easier to find but
  mixes Looptender state into the person's project folder.
- **C.** Enabling is a person's action, with both caps required.
- **D.** Command names: `lanes spawn|list|show|stop|enable`.

## Slices

1. **Slice 1 (separate PR).** Headless Claude Code only. `spawn`, `list`,
   `show`, `settle` inside the check, one wake per settled lane, `status`
   counts. Tests use fake-claude stand-ins only, with no real model spend.
   In slice 1 `enable` is a flag in `lanes.json` written by `lanes enable`.
2. **Per-lane usage**, then the Codex route, `lanes stop`, and a follow-up
   turn (`lanes tell`, resuming the saved session) for unfinished lanes.
   Usage: when `settle` records a finished turn, it also records the usage
   from the agent's structured result (token counts, and the billed cost
   where the agent reports one) in the lane record, summed over the lane's
   turns. `lanes list --json` and `lanes show --json` expose it, so an
   interface can show usage per lane rather than `not_reported`. Usage is
   never estimated, and missing fields stay missing. The headless runner
   already reads Codex turn usage (`TurnUsage`). Claude Code needs the same
   capability added to its runner spec, reading `usage` and
   `total_cost_usd` from the `claude -p` result. That changes the runner
   contract, so it is its own reviewed step and not part of slice 1.
3. ACP (Antigravity) route. Native lanes in `lanes inventory`, `transfer
   inventory` and archive. Assignment import with a `looptender` session
   backend (new record version).
4. Panel and dock views. BB children shown through the same lane view.

## Not covered and not verified

- No live run: every check is a fixture. Real Claude Code behavior inside a
  worktree, and its permission prompts in headless mode, are unverified.
- A lane's write to `handoff.json` depends on its permission mode allowing
  writes outside the worktree. Slice 1 passes the path in
  `LOOPTENDER_LANE_HANDOFF`. A route with a stricter sandbox may need
  `--add-dir`, which slice 1 does not add.
- Moving a loop to another device does not move its native lanes yet.
- Windows: the runner already supports it, but worktree creation and the lane
  wrapper are tested only on Unix in slice 1.
