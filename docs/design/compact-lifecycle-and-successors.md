# Opt-in compact lifecycle and successor creation

Status: **design decided by the owner on 2026-12-07 (see [Decisions](#decisions));
implementation not started.** It answers two
items in the [high-priority usage roadmap](../roadmap.md#high-priority-conserve-subscription-usage):
the opt-in compact lifecycle contract and successor creation. It builds on, and
does not replace, the [usage conservation design](context-efficiency.md), the
source-only [explicit compact helper](../../integrations/bb-plugin-keepgoing/skills/keepgoing/references/compaction-workflow.md),
the [context handoff proposal](../operations.md#context-handoff-proposal) and
the existing [hand off to a new conversation](../fallbacks.md#hand-off-to-a-new-conversation)
contract. Until a slice below is reviewed, merged and installed, the rules in
AGENTS.md stand as written: looptender creates a conversation only in the cases
AGENTS.md lists, and asks no host to compact.

## Starting point

Three facts shape this design.

1. **Coordinators do not hand off for context size.** Providers compact a long
   conversation automatically, and the same conversation and loop carry on. A
   coordinator hands off only for a usage limit, a provider change or a
   person's request ([coordinating lanes](../coordinating-lanes.md#use-lanes-to-advance-independent-work);
   standing wake policy 13 and later). Nothing below reintroduces a
   context-size handoff.
2. **Claude Code already compacts.** Its automatic compaction runs at a
   threshold the person sets in the account's own settings. looptender neither
   reads nor writes that setting, and no structured metadata it reads today
   exposes the threshold, so to looptender the host's trigger is unknown.
3. **Handoffs should carry supervision with no manual step.** The person
   should not run a terminal command to put a successor under supervision, and
   authority that a person grants goes through the dock with a presence check
   (Touch ID or password where available). Removing authority never prompts.

So the compact lifecycle is a narrow complement to the host's own compaction,
not a replacement for it, and successor creation is a turnkey version of a
handoff that is already allowed, not a new reason to hand off.

## Part 1: compact lifecycle

### Modes per loop

| Mode | What looptender does | Default |
| --- | --- | --- |
| `off` | Nothing beyond today's context readings in `status`. | yes |
| `observe` | Records natural compactions it sees in structured metadata and shows them in `status` and the dock. Sends nothing. | no |
| `request` | May ask the host to compact the loop's own conversation, under every rule below. Offered only on hosts without automatic compaction. | no |

`observe` needs no grant: it reads only what a check already reads, and it
ships first. `request` is enrollment, needs the person's grant, and is offered
only where the [host matrix](#hosts-with-and-without-automatic-compaction)
records `auto: no`. On a host that compacts on its own, looptender observes and
never asks.

### When looptender would ask a host to compact

Only in `request` mode, at a check, and only when every rule passes, in this
order. The first that fails names a stable rule and reason, as the reset
preview does today:

| Rule | Passes when |
| --- | --- |
| `enrollment` | A current, unwithdrawn grant exists and every binding below still matches. |
| `controls` | The loop is not stopped, paused, switched off, awaiting a person, completed, or in a transfer or succession. Stop and pause win on the next check, also between preparation and request. |
| `host` | The target's host records `auto: no` and has a structured compact request **and** a structured completion signal this build recognises (see the [host matrix](#hosts-with-and-without-automatic-compaction)). |
| `identity` | The [pre-attempt identity checks](#pre-attempt-identity-checks) pass. |
| `idle` | The last check saw the target idle after a turn: no queued or background work, no pending interaction, no error, limit wait or retry, and a complete lane listing with no lane active or awaiting input. |
| `reading` | The latest context reading is current (no turn since it was taken, by `lastSentAt` and `turnEndSeenAt`) and at or above the loop's threshold. |
| `natural` | No natural compaction is recorded since the reading crossed the threshold, and none within the cooldown. |
| `cooldown` | The cooldown since the last attempt's dispatch, known or unknown outcome, has passed. |
| `caps` | The daily and lifetime caps have room. |
| `unknown` | No earlier attempt is still `unknown`. |
| `revalidate` | Immediately before the request, a fresh structured read of status, queue, interactions, lanes and controls still agrees. |

Any unreadable or unrecognised input defers with its reason. The decision is a
pure function with table tests; the request and the journal live in an adapter.

A check never stops, interrupts or delays active work to make an idle
boundary, and it never compacts a lane.

### Explicit opt-in per loop

- **Where it is kept.** A separate versioned file in the loop's state
  directory, `compact-lifecycle.json` (`version` 1). Older builds do not read
  it. `state.json` and the installed state format are untouched.
- **What a grant binds.** Loop name, canonical config path, target thread,
  host, provider, model and effort as configured, owner and ownership
  generation, threshold, cooldown, caps and the policy revision. A change to
  any of them voids the grant (`needs-person: binding_changed`); it is never
  carried over or adapted.
- **Granting** (enroll, raise a cap, shorten the cooldown, lower the
  threshold, re-enroll after a void): a dock click plus the OS presence
  prompt, as for local claim enrollment. Until the [presence helper](../presence-helper.md)
  ships, granting is refused. A terminal or an agent never grants.
- **Withdrawing** (switch to `observe` or `off`, lengthen the cooldown, lower a
  cap): from the dock, the command line or the loop's own thread,
  with no prompt.
- **Scope.** One loop per grant. No project-wide or fleet-wide enrollment.

### Cooldown

- Measured from the attempt's recorded dispatch time, not preparation time.
- An attempt counts whatever its outcome: accepted, completed, refused by the
  host after dispatch, or unknown.
- A natural compaction seen in structured metadata starts a new cooldown too:
  the host just did the work.
- The cooldown can only be shortened by a new grant. Restarting the daemon,
  reinstalling or editing the policy does not reset it.

### Pre-attempt identity checks

Read and compared twice, at preparation and in `revalidate`:

- The target thread id is the loop's active target, and BB (or the host) still
  reports the bound project, environment, provider and model.
- The loop's owner and ownership generation match the grant, and no transfer,
  succession or successor declaration is pending.
- The executable that will send the request is the one pinned by the build.
- The journal has no `unknown` attempt and its reservations match the caps.
- The continuity pointers the loop names (decisions record, Cortex memory,
  feedback records, handoff file) still exist, by `stat` only. looptender does
  not open them; a missing one defers with `continuity_missing`.

These reads are not a transaction. A person or the host can still submit work
after the last read; the design records that race rather than claiming
fencing.

### Caps

- A daily cap (UTC) and a lifetime cap per grant, both counted from journal
  reservations, which are written before the request and survive restarts and
  policy revisions.
- Starting values, as decided: 2 per day and 8 per grant, with a 6-hour
  cooldown. These match the reset preview and the helper's existing bounds;
  they are safety bounds, not a tuned cadence.
- Reaching a cap defers with `cap_reached`; it is not an error and holds
  nothing.

### Hold on unknown

An attempt whose request returned nothing usable, or that was accepted but
shows no matching structured completion within a bounded wait, is `unknown`.

- It is never retried.
- It holds **lifecycle authority only**: no further compact requests for this
  loop until a person reconciles it in the dock. The loop's ordinary wakes
  continue under the existing idle and queue checks, because the host queues
  a wake behind a running compaction. The loop keeps working; it is not held
  as a whole (decision 3).
- Reconciliation reads structured metadata for a completion matching the
  attempt; a context drop or an idle status alone does not settle it.

### What it never does on its own

- Change the host's automatic compaction setting or threshold.
- Clear or reset context as a substitute for compaction.
- Start a new conversation, hand off or move the loop because of context size.
- Compact a lane, or a thread the loop does not own.
- Change route, model, effort, account or permission mode.
- Resume, unhold or complete a loop, including after a successful compaction.
- Retry an unknown attempt.
- Read transcript text, or open a memory or continuity file.
- Report a compaction or a smaller context as subscription savings.

### Hosts with and without automatic compaction

looptender keeps a small capability matrix per host, filled only from captured
structured shapes in fixtures:

| Capability | Meaning |
| --- | --- |
| `auto` | The host compacts on its own (`yes`, `no`, `unknown`). |
| `request` | A structured command asks it to compact the exact target. |
| `completion` | A structured event or item says a compaction finished, matchable to the attempt. |
| `threshold` | Structured metadata exposes the host's own trigger. |

How the lifecycle uses it:

- **Automatic compaction present (Claude Code).** The host is the
  mechanism. `observe` is the only mode offered beyond `off`; looptender
  records natural compactions and never asks the host to compact.
- **No automatic compaction, structured request available.** `request` is the
  only way the conversation is compacted without a person. The same rules
  apply.
- **Neither.** looptender does nothing. When the host reports a structured
  context-full error, the loop holds for a person with that reason. It does
  not fail over, change route or start a successor: a person may then ask for
  a successor under Part 2.
- **`unknown`** offers `observe` only. `request` needs a captured fixture
  showing `auto: no` and the request and completion shapes.

The existing `propose_handoff_at_tokens` proposal stays status-only and is kept
only for hosts with `auto: no` (decision 6). On a host that compacts on its
own, context size is not a handoff reason, so `status` proposes nothing there.

## Part 2: successor creation

A successor is a new conversation that carries a loop's work, with supervision
following it. The existing usage-limit fallback (`bb.new_thread`) is one case
and stays exactly as it is. This part adds a second, separately opted-in case.

### When a successor may be created

Only for the reasons the shared rules allow a handoff:

| Trigger | Who starts it | Approval |
| --- | --- | --- |
| Usage limit | looptender, at a fallback handoff | Existing `bb.new_thread` opt-in; unchanged. |
| Provider or model change | The coordinator declares it (a proposed `looptender successor --request` form) | Always a person's click in the dock, even under a standing grant. |
| Person's request | The person, in the dock | The request is the person's action. |

Never for context size, a refusal, a policy block, an account restriction, an
unknown outcome or a hold its own thread could not clear.

### Explicit opt-in

- A separate versioned file, `successor-policy.json` (`version` 1), in the
  loop's state directory. No state format change.
- The grant names: allowed providers, models and efforts (each also inside the
  loop's `model_policy`), project and environment, permission mode (at most
  `accept-edits` unless the person picks higher in the dock), whether direct
  lanes move, the creation cap (1 per day, 3 per grant, as decided) and spacing
  (at least 1 hour, as for `bb.new_thread`).
- The grant bounds what a successor may be; it does not approve one. Every
  provider or model change still needs a person's click in the dock
  (decision 4).
- Granting and widening use the dock with presence; withdrawing never prompts.

### One owner at every stage

Each successor attempt is one record in `successions.jsonl`, with an immutable
attempt id written before anything is created. Ownership passes only at the
latch, under the predecessor's tick and control locks.

| Stage | Owner of the loop | What happens |
| --- | --- | --- |
| `requested` | predecessor thread | Request recorded with its trigger and source. |
| `approved` | predecessor thread | Request inside the grant, and a person approved it in the dock (a person's own dock request is its approval). |
| `reserved` | predecessor thread | Cap and spacing reserved; the predecessor's own `await-user` taken so nothing else is sent. |
| `created` | predecessor thread | One `bb thread spawn` (or host equivalent), switched-off: no supervision send yet. |
| `verified` | predecessor thread | Structured reads confirm the new thread's host, project, environment, provider, model and permission mode. |
| `latched` | successor thread | `init --succeeds`-equivalent link and ownership move under locks; lanes moved and their ids recorded. |
| `running` | successor thread | The successor loop's first check sends its first wake; supervision continues. |
| `retired` | successor thread | Predecessor archived as a loop. Its thread is left to the BB plugin's handoff checklist; looptender does not touch it. |

No stage has two owners, and no stage is skipped. The design does not assume
one coordinator per project forever: ownership is per loop, so several loops
could later coexist for one project without changing this table.

### Supervision carried with no manual step

The person does nothing after the dock approval or the dock request. The
latch, the successor loop's start and the predecessor loop's archive run as one
looptender operation. This differs from today's `init --succeeds`, which
leaves the new loop for a person to start: here the dock click is the person's
action, so no separate resume is asked for.

What does not change:

- A predecessor held for any reason other than the succession's own
  `await-user` (a refusal, a policy block, an unknown outcome, a pause, a stop,
  a person's question) is refused with `predecessor_held` and goes to the dock
  as a Needs-you item. The grant never overrides a hold.
- The successor's first wake goes through the same admission, controls and
  idle checks as any other wake.

### Successor brief

The first prompt is the generated handoff brief, as for `bb.new_thread`, with
pointers only (looptender opens none of these files):

- The Cortex-first line and the memory directory, the decisions record, the
  shared rules record and the feedback records file, when the loop names them,
  as every brief carries since #841.
- The predecessor's handoff file, if one was declared, and its thread id.
- Goal and task file paths, open lane ids with their states, pending person
  gates and holds by name, and the attempt id.
- One instruction: retitle the thread to the project's naming convention, and
  reconcile lanes against their handoffs before new work.

### Person approval where authority moves

The dock with presence is needed to: grant or widen a successor policy; accept
a permission mode above `accept-edits`; approve every provider or model change;
and accept a predecessor hold (a person only, as today). Withdrawing a grant,
cancelling a pending request and rejecting an approval never prompt.

### Retiring the predecessor

- The predecessor **loop** is archived at the successor's first completed
  check, as succession does today.
- The predecessor **thread** stays with the BB plugin's handoff checklist,
  as now (decision 5). The checklist retitles it `retired` with a pointer to
  the successor and archives it only after a clean check of every child
  worktree; there is no blanket archive.
- looptender core never retitles, archives or messages the conversation it
  leaves, as AGENTS.md says. This design needs no change to that rule.

### Failure and rollback

| Failure | Result |
| --- | --- |
| Refused before `created` (cap, spacing, binding, hold) | Nothing created. The predecessor withdraws its own `await-user` with the guarded withdrawal and carries on. |
| `bb thread spawn` outcome unknown | Attempt `unknown`; never retried. The predecessor keeps ownership and stays on `await-user`. The dock shows the attempt and the title token, so a person can find a thread that was created. |
| Created, verification fails | No latch. The new thread is recorded as `orphan` with the reason, left as it is, and shown in the dock. The predecessor stays owner. |
| Latch refused (lock busy, drift since `verified`) | Latch retried only while nothing has changed and within a short bound; it creates nothing. Otherwise `orphan` as above. |
| Successor's first check fails or holds | The successor loop holds for a person. No automatic rollback: both conversations may have acted. A person can move the loop back with `transfer`. |
| Lane move partly fails | Moved and unmoved lane ids recorded; unmoved lanes stay with the predecessor thread and are named in the dock. |

Before `latched`, rollback is the predecessor carrying on. After it, rollback
is a person's transfer.

### Proposed AGENTS.md wording

Not part of this PR's diff. When a successor slice is reviewed and merged,
the Engineering paragraph that says looptender creates a conversation "in
exactly four cases" would gain a fifth:

> The fifth is a successor for a provider or model change, inside a
> successor policy the loop's person granted in the dock and approved by a
> person's click for each attempt, or requested by a person in the dock.
> It is capped per loop and spaced at least an hour apart, and an unknown
> outcome holds the predecessor for a person and is never retried. It is
> never created for context size.

## Part 3: acceptance criteria and test plan

All tests use fictional loops (`example-coordinator`), threads
(`thr_example_a`, `thr_example_b`) and a stand-in `bb`. For every guard, a
temporary mutation that removes it must make a named test fail, and a nearby
permitted case must pass. Targeted package tests only.

### Compact lifecycle slices

| Slice | Accept when |
| --- | --- |
| C1 pure planner | `compactlifecycle.Decide` returns the rule and reason for every row of the rule table, including each unknown input; table tests cover stop/pause arriving between preparation and revalidation, a natural compaction inside the cooldown, and a reading taken before the last send. |
| C2 grant file | `compact-lifecycle.json` v1 reads, refuses unknown keys and versions, and is ignored by a format-10 build; a binding change voids it; granting without presence is refused; withdrawing writes without a prompt. |
| C3 request adapter | The reservation is written before the stand-in request; a lost response records `unknown` and a second check sends nothing; caps and cooldown survive a restart and a policy edit. |
| C4 reconciliation | Only a completion matching the attempt settles it; an older or unrelated completion does not; a context drop alone does not. |
| C5 observe and display | `status`, `status --json` and the dock show mode, last natural compaction, next eligible time and any unknown attempt; `off` loops print nothing new. |

Failing controls to prove: remove the cooldown check (C3 sends twice); count
only accepted attempts (C3 unknown does not consume the cap); accept any
completion item (C4 settles on a stale item); skip `revalidate` (C1 sends after
a pause).

### Successor slices

| Slice | Accept when |
| --- | --- |
| S1 pure state machine | Every stage transition in the table, and every refusal, is a table test; no transition gives two owners. |
| S2 grant file | `successor-policy.json` v1, the same grant and withdraw rules as C2, and refusal of models outside `model_policy`. |
| S3 creation | One spawn per attempt with the reservation written first; an unknown spawn is never retried and leaves the predecessor owner; spacing and caps hold across restarts. |
| S4 latch and lanes | Latch under the predecessor's locks; a held predecessor is refused; moved lane ids recorded; the successor starts with no person step. |
| S5 brief | The brief carries the Cortex-first line once, the named pointers and no file contents. |
| S6 retirement | The predecessor loop archives at the successor's first completed check; looptender sends no retitle, archive or message to the predecessor thread. |
| S7 failure table | One test per row of the failure table, including partial lane moves. |

Failing controls to prove: retry an unknown spawn (S3 creates twice); latch
without the hold check (S4 continues a refused predecessor); include memory
contents in the brief (S5 fails on a fixture sentinel); retitle the
predecessor thread from core (S6 sees a call on the stand-in bb).

Live acceptance stays separate for every slice: an installed build, one real
loop the owner names, and recorded evidence.

## Decisions

The owner answered the six open questions on 2026-12-07 (00:43 UTC): "all as
you suggest on 1-6". Recorded as:

1. **Modes.** Observe compaction first. Offer `request` only on hosts without
   automatic compaction.
2. **Numbers.** Start as proposed: compactions 2 a day, 8 per grant, 6-hour
   cooldown; successors 1 a day, 3 per grant, at least an hour apart.
3. **Unknown compaction.** An unconfirmed compaction holds lifecycle authority
   only; the loop keeps working.
4. **Coordinator-declared successors.** No provider or model change without a
   person's click in the dock, even under a standing grant.
5. **Predecessor thread.** The BB plugin's handoff checklist keeps retitling
   and archiving the predecessor thread; looptender core does not, and
   AGENTS.md is unchanged on this point.
6. **Context handoff proposal.** Keep `propose_handoff_at_tokens` only for
   hosts without automatic compaction.

These settle the design. Implementation has not started; each slice in Part 3
still needs its own reviewed change, and live acceptance stays separate.
