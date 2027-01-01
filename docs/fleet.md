# One loop vs. a fleet

**Looptender's supervision guarantees hold for one loop, not for a fleet of loops.**

When you supervise a single [loop](glossary.md), Looptender observes structured
signals, wakes or re-prompts within explicit caps, enforces stop and pause
precedence, switches between your configured [routes](glossary.md) on proven
usage limits, and holds for a person when human judgement is needed.

When you run several loops or delegate parallel [lanes](glossary.md) across one
or more repositories, Looptender does not become a fleet scheduler or a merge
manager. A [coordinator](glossary.md) (or a person) still owns how work is
split, who touches which files, how changes are reviewed and merged, how shared
host and quota contention is resolved, and when a release or live check is
accepted.

This page sets out that boundary and lists the fleet-coordination helpers that
exist today, with their release and verification status.

## At a glance

| Concern | One loop (Looptender) | A fleet of loops and lanes (coordinator or person) |
| --- | --- | --- |
| **Session health and wakes** | Observes structured state; wakes idle turns, nudges stalled turns, and re-prompts failures within caps. | Decides which loops should exist, when to start or retire them, and whether an idle lane's work is actually done. |
| **Bounds and spend** | Enforces per-loop `max_sends`, `deadline`, and `no_progress_timeout`, and from v0.6.0 (fixture-tested only) `max_tokens` and `max_cost_estimate`, checked when a turn ends. | Allocates shared provider quota, disk space, and host capacity across loops; pauses lower-priority loops when resources get tight. |
| **Routes and limits** | Probes candidates, moves on a proven usage limit or `switch_at`, and returns after reset. | Chooses lane models and effort levels, and balances multi-loop demand across accounts. |
| **Safety and holds** | Enforces `stop` and `pause` first; holds on account restrictions and pending questions; never treats a refusal as a limit, nor an unknown error by itself (a person may say that one error was a limit, once). | Clears provider restrictions after resolving them, answers human gates, and approves external actions. |
| **Code and Git** | Reads Git metadata for progress; never edits, commits, or merges project repositories (beyond opt-in lane worktrees, a confirmed coordinator worktree, starter rules a person applies with [`cortex pack apply`](cortex-pack.md), or a [lane cleanup](lane-disk.md#cleanup-a-person-frees-what-the-inventory-lists) a person approves). | Assigns disjoint file and worktree ownership, resolves conflicts, reviews diffs and tests, sequences stacked PRs, and merges. |
| **Verification** | Runs structured adapter and probe checks; records private local metadata. | Performs independent review, verifies CI on the exact head and base, and runs live acceptance checks. |

## What Looptender does automatically for one loop

Within a single supervised loop on one [device](glossary.md), each
[check](glossary.md) follows the rules in [architecture](architecture.md#rules-that-do-not-bend):

- **Structured observation only.** Session state, errors, rate-limit windows,
  and pending interactions come from exit codes, JSON fields, HTTP status, and
  provider status commands. Looptender never reads transcript prose to decide
  what to do.
- **Bounded wakes and recovery.** Idle sessions are woken, stalled turns are
  nudged, and failed turns are re-prompted within explicit per-loop caps:
  `max_sends`, `deadline`, and `no_progress_timeout`. From v0.6.0
  (fixture-tested only), `max_tokens` and `max_cost_estimate` also hold the loop
  when a turn ends over the [limit](configuration.md#limits); a running turn is
  never cancelled.
- **Stop and pause precedence.** Once configuration is verified, `stop` and
  `pause` win on the next check over every other rule, including wakes, probes,
  and route moves.
- **Safeguard holds.** Refusals, policy blocks, account restrictions, and
  unclassified (`unknown`) errors never trigger a route change by themselves. An account
  restriction holds the loop for a person (`await_user`). From v0.6.0
  (`#1299`, `TOS1`, fixture-tested), a `restricted` error on a known canonical
  provider also records a [provider-wide restriction hold](accounts-and-provider-terms.md#provider-wide-restriction-holds)
  so other loops on that provider hold on their next check until a person clears
  it. From v0.7.0 (fixture-tested), a refusal about one account's plan or
  billing [holds only that account](operations.md#a-plan-or-billing-refusal-holds-one-account).
- **Route health and switching.** Scheduled and pre-handoff probes confirm a
  candidate before relying on it. On a proven usage limit (or configured
  `switch_at` threshold), the loop moves to the next eligible route and returns
  to a more preferred route after reset.
- **Direct child-lane tracking.** For a BB loop, checks track direct lanes by
  count and state, let active lanes keep the parent from looking idle, escalate
  pending lane questions to a person, report lanes in error, and retry a failed
  lane turn only when opted in with `bb.children.retry_errored`
  ([BB lane awareness](operations.md#bb-lane-awareness)). For opted-in
  [Looptender lanes](native-lanes.md), checks record settled lane outcomes and
  wake the coordinator once per finished lane.
- **Private local records.** Supervision records state, send ledgers, incident
  history, delivery history, and (`B1`, from v0.6.0) per-loop usage
  ledger metadata outside the checkout.

## What a coordinator (or person) still owns across a fleet

Running three loops on `laptop` — for example `example-app · docs`,
`example-app · api`, and `example-notes · sync` — means three independent
supervisors following their own local configs. Looptender does not coordinate
them with each other. A coordinator or person still owns four areas:

### 1. Work decomposition and non-overlapping ownership

- Choosing which tasks can safely run in parallel and which must stay
  sequential.
- Assigning disjoint file paths, branches, and worktrees so two loops or lanes
  do not overwrite or semantically collide with each other.
- Keeping an assignment ledger and reconciling idle, errored, or archived lanes
  against their handoffs ([coordinating lanes](coordinating-lanes.md#reconcile-existing-lanes-before-parking-the-coordinator)).
  Execution status alone never proves an assignment is complete.

### 2. Code review, acceptance, and merging

- Reviewing diffs, tests, and documentation changes independently.
- Verifying that required CI checks passed on the exact head commit against the
  current base branch.
- Sequencing stacked pull requests, rebasing when base moves, and merging.
  Supervision never edits, commits to, or merges the repositories its agents
  work in.

### 3. Cross-loop prioritisation, contention, and shared host resources

- Deciding which loop pauses when disk space, CPU/memory load, or a shared
  provider subscription quota gets tight.
- Per-computer [load admission](operations.md#load-admission) defers new
  provider work during a check when host load is high, and low-disk notices
  warn when the state volume runs low, but neither chooses which loop is more
  important.
- Bounds such as `max_sends`, `deadline`, `no_progress_timeout`, and per-loop
  usage ledgers apply to one loop at a time. A device-wide daily spend budget
  ([B4](roadmap.md#spend)) and cross-device fleet hops
  ([H2–H10](roadmap.md#loops-across-devices-planned), [loops across devices](devices.md))
  are planned and not yet built.

### 4. Release, live verification, and human gates

- Approving installations, binary upgrades, releases, and external
  publications.
- Resolving account restrictions with the provider and clearing local
  provider-wide holds from an ordinary terminal (`looptender accounts clear-restriction`,
  or `narrow-restriction` to hold only the refused account),
  and fixing an account's plan or billing and clearing its hold
  (`looptender accounts clear-hold`).
- Running live verification. Offline tests with stand-in agents and fictional
  fixtures check source logic, never live provider behavior, installed builds,
  or production acceptance ([availability and verification](availability.md)).

## Current fleet helpers (and their limits)

Several read-only and safety helpers already reduce manual cross-loop chores.
Each is bounded, explicit, and labelled below by its current release and
verification boundary:

| Helper | Status | What it does | What it does not do |
| --- | --- | --- | --- |
| **Studio overview & Needs attention** ([Panel](dock.md), [Studio API](studio-api.md)) | `v0.5.0`, with more in v0.6.0; handler, fixture, and browser-tested (live browser and installed acceptance open) | Shows registered loops on one device in a single local view, highlighting holds, route chains, and direct-lane summaries. | Does not discover unregistered conversations, coordinate work across loops, or aggregate multiple devices yet. |
| **`looptender delivery`** ([FC1](pr-delivery.md)) | Since v0.5.0; offline and scoped native Darwin fixtures only | Explicitly tracks one PR per initialized loop, captures structured GitHub state on request, and shows cached observations in CLI `status`, `runs --delivery`, and an explicit selected-loop panel read. | Does not poll GitHub automatically, bind PRs per lane, notify the owning agent, or infer merge readiness. |
| **`looptender pr-ready`** ([FC5](pr-ready.md)) | Released conservative subset in `v0.4.0`; offline fixtures only | Performs a read-only, double-checked inspection of one PR's mergeability, synthetic-merge checks, and structured reviews, printing the head commit to pin on exit 0. | Does not merge, queue, read prose review comments, verify head-only Actions runs, or establish independent review acceptance. |
| **`bb looptender shared-paths`** ([FC3](shared-paths.md)) | Since plugin v0.6.0 (`#761`); integrated fictional fixtures only | Reports pairwise counts of net changed tracked paths between a saved BB loop's primary conversation and its open direct lanes on an explicitly selected device. | Admits only a narrow macOS `/usr/bin/git` Apple Git 155 / Git 2.50.1 profile; performs no semantic conflict analysis, no automatic refresh, and no control actions. |
| **`looptender goal duplicates`** ([FC9](goal-duplicates.md)) | Since v0.5.0; offline fixtures only (macOS and Linux) | Compares recorded current goal ID and revision metadata across 2–16 explicitly selected local loops and flags exact revision matches or identity conflicts. | Does not scan a fleet automatically, read task files or prose, or prove that work does not overlap. |
| **Provider-wide restriction holds** ([TOS1](accounts-and-provider-terms.md#provider-wide-restriction-holds)) | From v0.6.0 (`#1299`); offline fixtures only | Records a `restricted` canonical provider in `provider-restrictions.json` so other loops on that provider hold on their next check until a person clears it. | Does not contact the provider to resolve the restriction, auto-clear holds, or apply across separate devices. |

## What is not yet built

The following fleet-level capabilities remain planned on the
[roadmap](roadmap.md#12-any-machine-anywhere-planned) and do not exist in
released or current `main` builds:

- **Automated fleet-wide PR polling and base-moved notices** ([FC1](roadmap.md#fleet-coordination)
  per-lane delivery and [FC2](roadmap.md#fleet-coordination)).
- **Cross-loop collision keys** from owner-configured path patterns ([FC4](roadmap.md#fleet-coordination)).
- **Unified blocked-by needs-you ordering** across loops ([FC7](roadmap.md#fleet-coordination)),
  **review-backlog holds** ([FC6](roadmap.md#fleet-coordination)), and
  **stale-review / failing-head holds** ([FC8](roadmap.md#fleet-coordination)).
- **Device-wide daily spend budget** spanning every loop on a device ([B4](roadmap.md#spend)).
- **Multi-device fleet enrollment, relays, cross-device panel views, and cooperative hops**
  ([H2–H10](roadmap.md#loops-across-devices-planned), [loops across devices](devices.md)).

## Related documentation

- [Coordinating lanes](coordinating-lanes.md) — conventions for a coordinator managing parallel lanes.
- [Architecture](architecture.md) — package boundaries and rules that do not bend.
- [Availability and verification](availability.md) — what is released, in source, fixture-tested, or live-verified.
- [Loops across devices](devices.md) — planned multi-device fleet design.
