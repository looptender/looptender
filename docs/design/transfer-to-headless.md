# Moving a coordinator to another harness or provider (design)

Status: **decided by the owner on 2026-12-12: option A, with the answers
recorded under [Questions for the owner](#questions-for-the-owner).** Target:
v0.6.0. Covers one Studio control for moving a coordinator to another provider
in BB or to a headless session. Nothing here touches the v0.5.0 freeze. The
session-owner form of ownership is an accepted state-format change; it ships
bundled with one other pending format change in a single one-way install that
still needs the owner's word when ready. Slice 1 (the Studio control for BB to
another BB provider) needs no state-format change.

## The problem

The owner, about today's provider move (creating a thread whose first message
is `Continue from @thread:…`): "will users really type this??". A person should
have **one control in Studio** that moves a coordinator to another harness or
provider, with no message to type. This covers two moves:

- **BB to BB on another provider** (for example Claude Code to Codex). Today a
  person creates the new thread, types `Continue from @thread:<old>` as its
  first message, and the new thread runs `transfer apply --take-over
  --allow-provider-change` and the rest of the takeover checklist.
- **BB to headless** (headless Claude Code or Codex), described below.

The section [One control in Studio](#one-control-in-studio) covers both; the
rest of this document is mostly about the headless move, which has the larger
gaps.

A loop whose target is a BB thread cannot be moved to a headless runner
(headless Claude Code or Codex) in one supported step. `transfer
preview|apply|recover` moves a loop between BB threads only, on the same
provider or with the [explicit provider change](../transfer.md#explicit-provider-change)
([transfer](../transfer.md); roadmap sections 5 and 7). Today a person does it
by hand:

1. pause the BB loop;
2. create a second loop with a headless primary (`init`), and enable
   [Looptender lanes](../native-lanes.md) for it;
3. start the new loop.

That is three person commands from a terminal. The new loop has its own state
directory, so the goal and its revision, holds, send counts, spent budgets,
history and the Cortex pointers do not carry over, and the BB thread's lanes
stay under the old thread. The owner asked that a handoff carry supervision
with no manual step, and that steps reserved for a person be an approval in
Looptender's own interface rather than a terminal command.

## What already exists

Most of the move is already built for another purpose:

- **A headless route can be a fallback of a BB loop.** A Claude Code or Codex
  candidate in the loop's `fallbacks.yaml` takes over through the ordinary
  handoff: exact probe, then a handoff brief that starts the candidate's own
  session ([adapters: handoff into a new conversation](../adapters.md#handoff-into-a-new-conversation);
  fixture evidence only). The loop keeps its state directory, so the goal,
  holds, send ledger, spent counters and history stay.
- **A person can move a loop to a configured route from Studio.**
  [Person move](person-move.md) (merged, fixture-tested) reviews and confirms
  a move in a local Studio session a person opened, writes `move-request.json`,
  and the next check decides it with the pure function `decide.PersonMove`
  and runs the existing handoff. Its mode for a headless candidate is
  `own_session`. Agents, BB threads, supervised sessions and remote devices
  are refused.
- **Unknown outcomes hold.** A brief whose delivery is unconfirmed holds the
  loop for a person and is never retried
  ([a send recorded before it is made](../operations.md#a-send-recorded-before-it-is-made)).

What is missing:

| Gap | Today |
| --- | --- |
| Ownership | Ownership follows a handoff only to a BB thread (`internal/supervise/ownerfollow.go`). After a handoff to a headless route the BB thread that was left **stays the owner**: it may still resume, enable, edit goals and retarget, and nothing fences it. `control.Ownership` can only name a BB thread (`internal/control/ownership.go`), so there is no way to record "owned by this loop's own session". |
| BB lanes | Once the target is headless, the loop no longer observes the old thread's children, so it does not hold wakes while they run. BB still wakes the old thread when one of them finishes, so the old thread can act as a second coordinator. |
| Durability | A person move is not a pin. With `switch_back` on, the loop returns to the BB primary under the preferred-routes rule. Making the headless route the first route is a separate configuration change. |
| Idle cost | An idle headless session is woken at every check with the whole task until it declares completion ([adapters, known gaps](../adapters.md)); `idle_spacing` does not cover it yet. |
| Context | The brief is the only context the headless session gets. It cannot use `Continue from @thread:` the way a BB thread does. |

## What carries over and what cannot

| Item | Carries over? | How |
| --- | --- | --- |
| Loop identity, config path, state directory | Yes | Same loop. Options A and B keep the state directory; option C does not. |
| Goal identity and revision (`goal.json`) | Yes | Unchanged file. With `prompt_goal`, the brief carries the latest goal. |
| Holds (pause, stop, await-user, completion, notes) | Yes | Unchanged controls. A move is never a way to clear one: a held loop is not moved (option A) or keeps its holds (option B). |
| Send counts and spent budgets (`sends.json`, nudges, re-prompts, handoffs, new-thread count) | Yes | A move is not a fresh budget. The brief is one send against `max_sends`. |
| Ownership generation, one owner at a time | Yes, with the new owner form | The generation advances; the BB thread left is recorded as the previous owner and refused (below). |
| Cortex pointers (`memory-dir.json`, decisions record, shared rules record, feedback records) | Yes | Pointer files in the state directory; every full wake and brief names them. Looptender opens none of them. |
| Local client registry entry | Yes | It names the config and runtime paths, which do not change. |
| Fallbacks and route list | Yes | The headless route is one of them. Old usage readings stay bound to their own route. |
| Report, incident and run history | Yes | Same `runs.jsonl`, incident journal and delivery ledger; the headless session is recorded by its saved resume ID. |
| Observations of the thread left (cursor, last state, limit and reset readings) | No, by design | Cleared as on every handoff. |
| The BB conversation itself | **No** | A headless session cannot continue a BB conversation, and Looptender never reads transcript text. The thread is left as it is: not stopped, archived, re-parented or messaged. |
| BB child lanes | **No** | A BB child needs a BB parent. See [BB lanes](#bb-lanes). |
| BB permission prompts, context window reading | No | Headless sessions run with the route's configured permission mode; there is no typed permission wait and no context reading for them yet. |

## BB lanes

BB lanes are child threads of the coordinator's thread. There is no thread to
re-parent them to once the coordinator is headless. The choices:

| Choice | What happens | Cost and risk |
| --- | --- | --- |
| **L1. Finish first (recommended)** | The review and the check refuse the move while any direct child of the old thread is `active`, `starting`, `pending`, `running`, `stopping` or in `error`, or the listing is incomplete. Idle children are allowed and are named in the review as "left under the old thread". | Cheapest and safe. The coordinator must bring its lanes to rest, or the person must stop them, before the move. Idle lanes with unmerged branches stay; the headless coordinator finds them through `transfer inventory` and Cortex, not through BB. |
| L2. Leave them running | The move proceeds; the review warns. | When a lane finishes, BB wakes the old thread, which can act while the headless coordinator also acts: two coordinators on one task. The loop no longer holds wakes for those lanes. Not recommended. |
| L3. Re-parent | Not possible: there is no destination thread. Moving them to some other BB thread would give that thread wakes it did not ask for. Clearing a parent is not something BB is known to support (unverified). | Rejected. |
| L4. Replace with Looptender lanes | New work after the move runs as [Looptender lanes](../native-lanes.md). Existing BB lanes are not converted. | Looptender lanes run on headless Claude Code routes only (the coordinator may be on Claude Code or Codex), need a person's `lanes enable` with both caps, and **cannot yet be stopped**: `lanes stop` is not built, and nothing releases an `unknown` lane. Each one is a new conversation under the third AGENTS.md case. Converting a running BB lane would put two sessions on the same work. |

Recommendation: L1 as the gate, and L4 for new work after the move, offered
as a separate line in the same Studio review (enable lanes, with both caps).
Looptender lanes belong to the loop, not to a conversation, so they survive any
later move, including a move back to BB.

## The first headless turn

The headless session gets its context only from the handoff brief and the
files it names. Looptender reads no transcript text, from BB or anywhere else.
The brief follows the existing rules
([fallbacks: what the candidate receives](../fallbacks.md#hand-off-to-a-new-conversation),
[Cortex first](../cortex-recall.md#cortex-first-in-wakes)):

- `loop.handoff_file` as is, when it exists; otherwise the generated brief:
  loop name, what happened, the repositories, honour stop and pause first,
  inspect current state, recover work without duplicating it;
- the goal (with `prompt_goal`), and the supervision context with
  `prompt_context`;
- the Cortex-first line and the memory directory, the decisions record, the
  shared rules record and the feedback records file, as pointers;
- **changed:** the fixed lane sentence, which today counts only lanes still
  working, also counts the idle BB lanes left under the old thread and the
  loop's Looptender lanes;
- **new:** one fixed sentence naming the BB thread the loop moved from, by ID
  only, that a person moved it, that the thread no longer owns the loop, and
  that the session must not message it or its lanes;
- **new:** the ownership paragraph for a session owner: the session may run
  `pause`, `stop`, `await-user` and `complete`; it may not `resume` or
  `enable`; it may spawn Looptender lanes for this loop only, when enabled.

The coordinator's predecessor writes its handoff into Cortex before the move,
as the takeover checklist already asks (shared rule 10). The headless session
reads Cortex first; the old thread ID is a pointer for a person, not something
the session is told to read.

## Fencing the old owner

The move needs one owner at every moment. Proposed new form of
`control.Ownership`:

```json
{"session": "loop", "generation": 7,
 "previous": {"threadId": "thr_example_coordinator", "status": "moved_to_session", "at": "2030-01-02T03:04:05Z"},
 "followed": {"base": 6, "from": ["thr_example_coordinator"]}}
```

- `session: "loop"` means no BB thread owns the loop; its own supervised
  session (the target) operates it, and a person operates it from Studio or an
  ordinary terminal. `threadId` is absent.
- The ownership move is saved the way a handoff's is today: first
  `pendingOwnerMove` in `state.json` with the check, then `control.json` under
  its lock. It is made only by a check already handing off under the check
  lock, so stop, pause and every hold win.
- The old thread's `enable`, `resume`, goal edits, retarget, routes and
  `--take-over` are refused with "ownership moved to this loop's headless
  session with a person's move at TIME". Like any thread, it keeps `pause`,
  `stop`, `await-user` and `complete`.
- The daemon that made the move follows it, as for a supervisor handoff,
  because the move is inside its own run. Any explicit claim afterwards ends
  the run and the daemon exits, as now.
- A supervised headless turn stays a supervised session: it cannot clear its
  own hold. Whether it may clear an `owner_request` await-user it set itself,
  as an owning thread can, is an owner question below.

**This is a state-format change.** Older builds decode `control.json`
strictly: one that meets the unknown `session` field refuses the loop's
controls, including `pause`, and one that meets an ownership without a valid
`threadId` reports invalid ownership metadata. So the field goes into the next state
format, a daemon on it never switches back to an earlier format, and the
install is one-way and needs the owner's word, as for format 11. Without it the
move can still be made, but the old thread keeps every owner right; that is
acceptable only on a fictional stand-in loop.

A supervisor started from inside the old BB thread is killed when BB restarts.
The review warns unless the loop is checked by a service or a supervisor
started from an ordinary terminal.

## Person-only steps, and where they live

All of them are Studio reviews confirmed by a person in a local session, never
a terminal command or a BB button, following person move and the approvals
direction. Agents, BB threads, supervised sessions and remote devices are
refused, with the existing `studioAccountWho(session).Caller` check.

| Step | Where | Needed for |
| --- | --- | --- |
| Add the destination route (provider, model, effort, permission mode; for headless also the account directory and working directory) | The same Studio review as the move ([one control](#one-control-in-studio)); `fallbacks add` from a terminal still works | Every option. It uses only accounts the person already holds. |
| **Move to…** the route | Studio loop detail, the existing person-move review with extra lines, in the same confirm as adding the route | Option A |
| Enable Looptender lanes, with both caps | Same review, separate line, off by default | L4 |
| Keep it there (route order or `switch_back` off) | Same review, separate line, off by default | A durable move (question 3) |
| Archive the old thread | BB, with the person's OK, after the shared rule 9 checks | Afterwards; Looptender never does it |

The review adds these lines to what person move already states:

- "Moves to a headless Claude Code (or Codex) session in DIR. The BB thread is
  left as it is, and it stops owning this loop."
- "N BB lanes are left under the old thread; none is running." (or the
  refusal: "N BB lanes are still working; finish or stop them first.")
- "Comes back to the BB thread under switch-back" or "Stays on this route".
- "Looptender lanes: off" or "on, at most A running and P a day".

## One control in Studio

Loop detail's existing **Move to…** gains destinations that are not configured
yet: "Another provider in BB…" and "A headless session…". The person picks
the harness, provider, model and effort (and, for headless, the account and the
working directory) from what the device already has; nothing is typed into a
conversation. One review, one confirm:

1. **Review.** A new Studio action, for example
   `{"action": "move_to", "harness": "bb" | "headless", "provider": "claude-code" | "codex", "model": "…", "reasoning": "…", "permissionMode": "accept-edits"}`.
   When an enabled route already matches, the review is the existing person
   move review for that route. Otherwise it shows the route it would add,
   exactly as `fallbacks add` would write it (a BB route with
   `bb.new_thread: true` on the new provider, or a headless route), then the
   move lines. It refuses, with the reason, anything person move refuses, a
   route `fallbacks add` would refuse, and an account the person has not
   configured.
2. **Confirm.** Writes the route, then the move request, both under the
   existing locks. If the second write fails, the route stays added, nothing
   moves, and the result says so; nothing is retried.
3. **Next check.** The existing handoff runs.

**BB to BB on another provider** needs no new mechanism. A person's move to a
`bb.new_thread` candidate is already the first case in AGENTS.md in which
Looptender creates a conversation ("whether a limit started it or a person
moved the loop from Studio"). Looptender spawns the thread on the new provider
with the handoff brief, `Continue from @thread:<old>.` and the ownership
paragraph as its first prompt, so the person types nothing. Then, as already
built and fixture-tested: ownership follows to the new thread at the next
generation and the daemon follows it; no await-user hold is left; the old
thread's direct children are re-parented to the new thread (within the 50-lane
cap); blocked lanes on the old provider are replaced only if the candidate
sets `bb.replace_blocked_children`; the old thread is not stopped, archived or
messaged. A person's move does not use `loop.limits.max_new_threads`, which
stays the cap on automatic creation. It is bounded instead by the person: each
creation needs its own confirmed Studio review, one request at a time, acted on
at most once within 30 minutes. It keeps the one hour between creations,
shared with automatic creations, so at most one thread an hour whoever asked.
An unknown spawn outcome holds for a person and is never retried. The brief tells the new
thread to finish the takeover checklist that is not Looptender's: rename
itself to the project's convention, update the Current block, record its
rules receipt.

What this replaces: the manual `transfer apply --take-over
--allow-provider-change` path stays for a person who already has a
destination thread, but it is no longer the way a person is told to move a
coordinator.

**BB to headless** is the same control with a headless route, plus the
additions in option A below.

### Where the destination is created, and its labels

Trial 1 found two traps in today's manual path:

- A destination thread created in a fresh BB environment cannot take over.
  `transfer preview --across-environment` reports `compatible_metadata`, but
  `apply` rejects `--across-environment` as preview-only and then refuses
  because the environments differ. Nothing tells the person to create the
  destination in the source thread's environment.
- A provider change needs `--provider`, `--model`, `--reasoning` and
  `--quota-group` typed by hand.

**Decision proposed: the move control creates the destination in the right
place. `transfer apply` is not extended across environments.** A
`bb.new_thread` handoff already spawns the thread in the project and
environment of the conversation it continues, read with `bb thread show`, so
the destination and the source cannot be in different environments. A
headless route's working directory defaults to the source thread's working
directory, and the review refuses one outside the loop's progress
repositories and their worktrees. Extending apply across environments would
need a rule for moving progress repositories, worktrees and lane parents
between checkouts. That is a larger change, and the person does not need it
once the control creates the destination.

The person types no labels. Studio offers the providers and models the device
already has, from the provider catalog, and the efforts each model accepts.
The quota group and account come from the account the person picks; with
one account for that provider, it is picked for them. The review shows every
label it will write. The default model and effort for a coordinator are those
in shared rule 1; any other choice is shown as a departure.

Two small fixes to the manual path, separate from this design and with no
state-format change:

- The preview with `--across-environment` reports, next to
  `compatible_metadata`, that `transfer apply` cannot perform this move and
  that the destination must be in the source thread's environment.
  `applySupported` is already `false` for such a plan, but the text does not
  say so.
- The `transfer apply` error for an environment difference names the source
  environment and points to the Studio control.

What is new for both: the `move_to` review and confirm that add a route and a
move in one step; listing harnesses, providers and accounts the device
already has (read only, no provider request); the "keep it there" line.

## Unknown outcomes and failures

| Moment | Result |
| --- | --- |
| Confirmed, then a stop, pause or hold before the check | Request dropped, as person move does. Nothing sent. |
| Check refuses (lanes busy, probe fails, held, expired) | Request dropped with the reason; `move-outcome.json` records it. Nothing changes. |
| Brief sent, delivery unconfirmed (wrapper never confirmed the turn, or the supervisor died after recording the send) | The loop holds for a person. The brief is never re-sent and no other route is tried. The request is already gone. |
| Brief accepted, ownership move saved in `state.json` but not in `control.json` | The next check that gets past the holds finishes it, as for a handoff. The old thread is still owner until then. |
| Headless turn fails afterwards | Ordinary error rules on the new route. A refusal, policy block or account restriction never moves the loop. |

## Rollback

Before the brief is sent, rollback is doing nothing: the BB thread remains
the target and the owner.

After the move, the old BB thread is the rollback target, so it is not
archived until the person is satisfied:

- With `switch_back` on, the loop returns to the BB primary under its
  existing policy, and ownership returns to that thread at the next
  generation. Today a switch-back moves ownership only from a thread owner;
  this design extends it to the session owner.
- Otherwise the person moves it back from Studio. Person move does not offer
  the first route today; this design adds `primary` as a move target, with the
  same review and decision rows.

No rollback is automatic after a failure, because both conversations may have
acted.

## The reverse move: headless to BB

Not symmetric:

| | BB to headless | Headless to BB |
| --- | --- | --- |
| Destination | A configured headless route; its session is started by the brief | An existing BB thread (the primary, or a configured BB candidate), or a new thread from a `bb.new_thread` candidate, within its cap and hour spacing |
| Ownership | Moves to the loop's session (new form) | Moves to the destination thread, as for any handoff to a BB thread |
| Context | Brief and Cortex only | Brief and Cortex; `Continue from @thread:` has no BB thread to name, so the brief names the headless session's saved ID as a pointer only |
| Lanes | BB lanes cannot follow (L1) | Looptender lanes stay with the loop and keep working; the BB coordinator sees them through `lanes list` and the settled-lane wake |
| Cost | Higher idle cost until headless idle spacing lands | BB idle spacing applies |

So the loop's records and Looptender lanes move both ways; conversations and
BB lanes move in neither.

## Options

### A. One Studio control on top of person move, with a session owner (recommended)

Extend person move and the handoff:

0. The `move_to` review and confirm from [One control in Studio](#one-control-in-studio),
   for both BB-to-BB provider changes and headless destinations. The BB-to-BB
   move needs nothing else.
1. `decide.PersonMove` gains rows for a headless destination: `bb_lanes_busy`
   (any direct BB child working or in error), `bb_lanes_unknown` (listing
   incomplete or over its bound). Both drop the request.
2. The session-owner form of ownership, and the old-thread refusal.
3. `primary` as a move target, for the reverse move and rollback.
4. Review lines and the optional "keep it there" and "enable lanes" lines.
5. `idle_spacing` applied to headless primaries and routes (separate slice,
   no format change).

Cost: medium. About five focused PRs; the first (`move_to`) delivers the
BB-to-BB provider move on its own, with no state-format change. One state-format change (ownership).
Reuses the tested probe, brief, unknown-outcome hold, Studio review and request
file. The move is decided by a pure function with table tests, and runs only
on a check.

Limits: the destination must already be a configured route. A held loop is
not moved (the person resumes first). The move is not durable unless the
person also chooses "keep it there".

### B. `transfer apply` to a headless destination

`transfer preview|apply|recover --to-route <id>` rewrites the primary from
`adapter: bb` to `claude` or `codex` in the config, keeps the state directory,
records a version-3 pending transfer, advances ownership to the session form,
and leaves the first turn to the next check. Studio gets a matching
prepare/confirm action.

Cost: high. A new config rewrite (adapter, working directory, account
directory, probe and timing) for a shape transfer has never written; a
version-3 pending record (a second state-format change, in the pending
record) with recovery journeys at every boundary; and transfer today refuses
loops with fallbacks, which a headless coordinator will usually have. It moves
a held loop and is durable by construction, but duplicates what the handoff
already does, and the first turn is no longer sent by the same operation that
moves the target.

### C. A successor loop, scripted

One Studio action runs what a person does by hand today: `init --succeeds`
for a new headless loop (created disabled), `transfer supersede` on the old
loop, `lanes enable`, `start`.

Cost: low. No state-format change. But the goal revision, holds, send counts,
spent budgets and history do not carry; only the memory-directory pointer is
carried by `init --succeeds`. Two loops exist, and an interrupted run leaves
one superseded and the other not started. It does not meet the "what carries
over" list above. Useful only as the stopgap the trial plan already describes.

## Acceptance tests

Every option is tested on fictional stand-ins (fake `bb`, fake `claude` and
`codex` runners); no model call. Tests that must fail on today's code are
marked ✱.

**Option A**

- Studio `move_to`: the review for a provider with no route shows the route it
  would add ✱; confirm writes the route and the request; a failed request write
  leaves the route and moves nothing; refused for an agent session, a BB
  thread, a supervised session and a remote device; refused for an
  unconfigured account.
- The created thread is in the source thread's BB environment, even when the
  person's other threads are elsewhere; a headless working directory outside
  the progress repositories is refused in the review ✱. The review fills the
  quota group and account from the chosen account and writes no label the
  person did not see.
- Preview with `--across-environment` says apply cannot perform the move ✱.
- BB to BB on another provider through `move_to`: the next check spawns exactly
  one thread on the new provider whose first prompt carries the brief and
  `Continue from @thread:<old>` with no person-typed text ✱; ownership follows,
  children are re-parented, no await-user hold; `max_new_threads` is not
  consumed; inside the hour the review refuses; an unknown spawn holds and is not retried.
- `decide.PersonMove` table: a headless route with BB lanes active, starting,
  in error, or an incomplete listing → dropped with `bb_lanes_busy` or
  `bb_lanes_unknown` ✱; idle lanes only → `allowed`; stop, pause, hold and
  expiry still win first.
- Ownership: a person move from a BB thread owner to a headless route saves
  `session: "loop"` at generation +1 with the old thread in `followed` ✱; the
  old thread's `resume`, `enable`, goal edit, retarget and `--take-over` are
  refused with the new message ✱; its `pause` and `stop` still work.
- Crash between the `state.json` and `control.json` saves: the next check
  finishes the ownership move; a stop saved in between wins.
- The daemon that made the move keeps running; a later explicit claim makes it
  exit.
- Brief: contains the old thread's ID sentence and the session ownership
  paragraph, the Cortex pointers when set, and no text from the BB stand-in's
  messages ✱ (the stand-in has a marker string that must not appear).
- Unknown outcome: a headless wrapper that never confirms → loop held, no
  second brief, no other route tried, across two later checks.
- Rollback: `switch_back` returns to the BB primary and ownership returns to
  that thread; a person move to `primary` does the same ✱.
- Older build: a format-10 or format-11 build refuses the new `control.json`
  and the daemon on the new build never switches back to it.
- Studio: prepare and confirm refused for an agent session, a BB thread, a
  supervised session and a remote device; the review shows the new lines.
- Live, the owner's step: one bounded move of a scratch loop from a BB thread
  to headless Claude Code and back, on macOS.

**Option B**: preview and apply with a headless destination ✱; interruption
at each durable boundary and `transfer recover` by ID; config rewrite from
`bb` to `claude` and `codex` keeps the goal, holds, sends and history; a stale
config copy refused; the old daemon exits; only the new target is ever sent
to; a version-3 record refused by older builds; Studio prepare/confirm refusal
rules.

**Option C**: the script stops at the first failure and says which step
remains; the superseded loop refuses resume; the new loop is created disabled
and started only by the person's confirm; an unknown at any step holds and is
not repeated.

## Out of scope

- Moving a loop between devices.
- Continuing a BB conversation's content in another harness, or reading any
  transcript to build a brief.
- Converting running BB lanes into Looptender lanes.
- Antigravity, Grok Build (formerly Cursor) and defined agents as destinations.
- Any account, login, router or subscription-switching change.
- A move triggered by a refusal, policy block or account restriction.
- Automatic moves to headless: a limit-driven handoff to a headless fallback
  already exists and is unchanged.
- Anything in v0.5.0.

## Questions for the owner

1. **Option.** A (recommended), B or C? With A, the first slice is the one
   Studio control and already covers BB-to-BB provider moves.
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: option A.
2. **Creation cap.** A coordinator moved between BB providers several times
   uses the loop's `max_new_threads` (default 3, at most 10 over its life). Keep
   that cap for person moves, or count a person's move separately?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: a person's own moves are counted separately from `max_new_threads`, which stays the cap on automatic creation.
3. **State format.** Accept the session-owner form of ownership in
   `control.json`, as the next state format, with a one-way install that
   needs your word?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: accepted as a state-format change, bundled with one other pending format change into a single one-way install that still needs the owner's word when ready.
4. **Durable or temporary.** Should a move stay there (the destination
   route becomes the first route, or `switch_back` is off), or follow
   the preferred-routes rule back to the old BB thread? Recommended: the review
   offers "keep it there" as an explicit line, off by default.
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: follow preferred routes back by default; the review offers "keep it there", off by default.
5. **BB lanes.** L1, finish first (recommended), or L2, leave them running
   with a warning?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: L1, refuse while BB lanes are working.
6. **Self-resume.** Should the headless session be able to clear an
   `await-user` it set itself, as an owning thread can (shared rule 11)?
   Recommended: not in the first slice; it widens what a supervised session
   may do.
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: no self-resume by a headless session in the first version.
7. **Lanes in the same review.** Offer "enable Looptender lanes" with both caps
   in the move review (recommended), or keep it a separate step?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: offer "enable Looptender lanes" with both caps in the same review.
8. **AGENTS.md wording.** A headless route's own session started by a brief is
   treated as the route's session, not as a created conversation, as person
   move's `own_session` mode already treats it. Confirm that no AGENTS.md
   change is needed?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: no AGENTS.md change expected; an independent reviewer confirms at build time.
9. **Codex.** A headless Codex coordinator departs from shared rule 1
   (coordinators on Claude Opus 5.5 medium on Claude Code). Allowed per trial
   with your word, or Claude Code only?
   Decided (owner, 2026-12-12), accepting the coordinator's recommendation: a headless Codex coordinator is allowed per trial.
