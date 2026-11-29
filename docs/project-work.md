# Project work continuity (unreleased)

An external coordinator can keep unfinished project work in a private `WORK.md`
and run a local reconciliation command after a handoff, before waiting, or after
restarting. This is a usable source-checkout helper, not an installed supervisor
feature. It keeps work visible even when no goal, assignment inventory or current
runtime capture is available. Missing evidence remains explicit; an empty file,
completed lane, commit or green CI run never proves project completion.

`WORK.md` is the single work register. Its prose is retained verbatim but only one
strict fenced JSON block is interpreted. `PROJECT.md` and `DECISIONS.md` may hold
context and acceptance descriptions. A generated `HANDOFF.md` is a derived
snapshot of the full register and findings, not a second editable work store.
There is no database, daemon, source discovery, transcript reader, automatic
assignment, dispatch, host compaction or enforced turn-end hook.

## Standalone filesystem inspection (source only)

Looptender owns the canonical implementation in `tools/continuity/core`, outside
BB. With Python 3.9 or later on macOS/Linux and no third-party packages, run:

```sh
python3 -B tools/continuity/inspect_work.py --work /private/example/WORK.md \
  --previous /private/example/HANDOFF.md --private
```

Omit `--previous` when no native checkpoint exists. Optional `--context`,
`--assignments` and `--max-age` have the same meaning as the existing `check`
command below. This manual command prints that same report and uses the same
exit codes; it has no write subcommands. BB installation, identity, database,
SDK and CLI are unnecessary. The entire `tools/continuity` directory can be
copied separately from the plugin. Windows is unsupported because the readers
require Unix no-follow opens and file ownership checks. This is an unreleased
Python source tool, not a command in a released Go executable or an installer.

The inputs are supplied declarations and captures, not authenticated live
observations. The inspector neither acquires captures nor refreshes timestamps.
No scheduler, new readiness projection, receipt migration or automatic memory edit
is included. A successful inspection never establishes completion or authority
to wake, dispatch, retry or clear a hold.

The old skill script paths retain `init`, `read`, `check`, `checkpoint` and
coverage-command compatibility. They import the canonical modules from the
generated `continuity-core.zip` beside the scripts, checking its exact size and
digest first. Missing or corrupt packaging refuses with
`continuity_core_unavailable`; there is no checkout fallback. Keep the scripts,
generated bootstrap and archive together when copying the skill. BB delegation
and journal operations remain separate adapter modules and are never imported
by the inspection path.

In an embedding Python process, preloaded `continuity` modules and package
search paths must belong to that same archive. A standalone source package or
another archive already loaded in the process also refuses with
`continuity_core_unavailable`, even if its source matches. Existing modules are
not replaced or cleared; use separate processes for the standalone and skill
import interfaces. Repeated imports from the same archive remain supported.
Each compatibility entrypoint selects its bootstrap by neighboring filename.
Cached bootstraps, compatibility aliases and coordinator adapters from another
skill directory refuse before dependent imports, including when the invoked
skill's archive is missing or corrupt. This also applies to the explicit compact
adapter's imports; compact workflow behavior is unchanged. A foreign directory
earlier on Python's search path cannot select that directory's dependencies.

## Continuity observation foundation

Unreleased BB plugin source explicitly enrolls an existing private register for
one exact thread/project/environment/host tuple. Enrollment is opt-in; installing
the plugin discovers no registers. The observer remains advisory and the explicit
workflow below remains necessary.

### Explicit BB enrollment (source only)

Invoke the plugin-contributed `continuity` command through its installed BB CLI
namespace (for example, `bb looptender continuity status`). Rebuilt server and
host artifacts are required; this source change is not an installed rollout.
Use `status` to obtain the registry epoch, then explicitly supply all identities
and absolute private host paths. The example starts with an empty registry:

```sh
bb looptender continuity status
bb looptender continuity attach 0 work_example 1 thr_example project_example env_example host_example /private/example/WORK.md --context /private/example/context.json --assignments /private/example/assignments.json
bb looptender continuity check work_example 1
bb looptender continuity status
bb looptender continuity detach 1 work_example 1
```

Optional `--context`, `--assignments` and `--previous` each accept one absolute
path. Quote paths containing spaces. `attach` and `detach` require the current
registry epoch; stale writes refuse. Changing any path or identity requires a
higher binding revision (or a new binding ID). A detached ID cannot reuse its old
revision. The entire bounded registry is validated without selecting a prefix.
An oversized session pointer refuses attachment before persistence.

Startup and matched active/idle/failed events request read-only checks; removal,
identity change and worker exit invalidate observations. Metadata is checked
before dispatch and after the response. `check` requests an observation, returning
immediately; `status` shows its phase. No file text or private diagnostics appear
in status. The exact enrolled next provider session receives a quoted file pointer
and the existing keepgoing skill; children, forks and other tuple members do not
inherit it. Existing live sessions are not updated retroactively.

Before dispatch, an atomic plugin-private database transaction saves a host check
token. Only an entirely valid response from the selected host, correlated to that
exact token and proving physical inspector settlement, can remove it atomically.
Removal uses the latest registry and exact host/token ownership, independently of
an old enrollment, epoch or lifecycle event. A superseded observation is still
rejected: acknowledged settlement is not permission to publish stale evidence.
After removal, logical metadata revalidation is bounded by the observer's existing
cancellation deadline; a late result cannot remove or block newer host work.
Transport rejection, malformed or uncorrelated replies and unknown physical
settlement retain the host exclusion token. A token can survive a crash before
dispatch, so it does not prove that a child is running. New source uses the
prospective receipt protocol below; a source update cannot clear a legacy token
without its original correlated settlement proof. Never edit the database to retry.
This quarantine affects **automatic observation only**: agent turns,
session pointers, other authorized work and manual file-backed reconciliation
remain usable. It sets no loop hold and does not mean a person must act before
work continues. Database failure refuses dispatch; host identity reads never
hold a database transaction open.

#### Prospective lost-reply reconciliation (unreleased)

Rebuild both plugin entries together. New checks reserve an exact attempt in the
host's private plugin data directory before spawning the fixed read-only helper.
The request binds registry namespace, original enrollment tuple/revision, path
digest and packaged helper digest. Only that invocation can publish a terminal
receipt, after no child was started or its owned child closed. A receipt proves
physical settlement, never WORK acceptance or current observation freshness.

The authoritative registry migrates to version 2. Older strict readers refuse it;
legacy pending records remain opaque quarantines, with no invented original
binding. There is no fallback to an unreceipted check if the host capability is
missing. Installation, old-token recovery and live adoption are not established
by source fixtures.

Use the actual contributed namespace. These commands inspect only the exact
saved attempt; they do not start a helper or scan processes:

```sh
bb looptender continuity status
bb looptender continuity attempt-status host_example 00000000-0000-4000-8000-000000000001
# Use the requestDigest and receiptDigest returned by the exact lookup:
bb looptender continuity reconcile host_example 00000000-0000-4000-8000-000000000001 REQUEST_DIGEST RECEIPT_DIGEST
```

`attempt-status` reports `receipt_available` only for a complete matching host
receipt; absence, malformed storage or unsupported execution stays unavailable.
`legacy_receipt_unavailable` has no supported clear/retry path. Lookup may start
an SDK worker, but never the continuity helper. It does not consume anything.
`reconcile` re-fetches the exact receipt and atomically retains its consumed
identity while removing only its original pending token. Wrong digests, changed
ownership or unknown settlement refuse. An uncertain commit is checked against
that exact consumed identity; repeated apply reports `already_consumed` and never
replays the helper. Receipt identities and fixed reasons are shown without task
text or paths. Existing status tuple fields remain private CLI detail.

Reconciliation also retires the exact in-memory flight and suppresses queued
checks across the same host's bindings. It publishes no old summary and starts
nothing. `reconciled_observation_unavailable` means a later explicit
`continuity check BINDING_ID REVISION` or ordinary authorized lifecycle event
must resolve the current enrollment afresh. Independent work, session pointers
and manual reconciliation remain available throughout. No controls, holds,
deadlines, budgets, grants or provider sessions change.

The host store accepts only private owned regular records and non-symlink
directories on macOS/Linux. Exclusive reservations persist across worker changes;
an existing, corrupt or partial reservation never admits another spawn. Each
record is capped at 16 KiB. An 8 MiB aggregate budget charges three record slots
(48 KiB) per retained attempt, including the temporary publication slot, and
refuses further reservations when exhausted. The registry retains its 256 KiB
bound. There is no automatic eviction, pruning or reset: capacity failure retains
all prior evidence and leaves automatic checking unavailable. These metadata
bounds do not remove or truncate WORK obligations or checkpoints.

A crash during admission can leave the admission gate closed; exact receipt reads
remain possible but new reservations refuse. A crash after reservation and before
a durable terminal receipt remains unknown, even if execution never started or
already closed. A durable receipt followed by reply loss is recoverable. Storage
loss, copied/reset directories, hostile same-user replacement, orphan reaping and
power-loss guarantees on untested filesystems are outside this protocol. Worker
exit, timeout, cancellation, idle or a later successful check never substitute for
a receipt. Windows remains unsupported. Native fictional macOS tests cover owned
child close, concurrent reservation and process/storage fault windows; they do not
certify an installed transport, Linux native execution or live project adoption.

The controller accepts normalized lifecycle events for a configured coordinator
and an injected inspector. Each trigger invalidates the prior observation
immediately. Repeated triggers coalesce while an inspection is pending; delayed
successes and failures cannot replace a newer binding or observation. A timeout
requests cancellation but retains the inspection slot until the inspector
settles. An inspector that ignores cancellation leaves that binding unavailable;
other bindings can proceed. The registered adapter also retains a durable host guard when transport cannot
prove physical settlement; it does not assume a timeout stopped the process.

Observations contain binding revisions, sequence numbers, counts and nullable
supplied evidence. `available` means the injected inspection supplied an accepted
summary. It does not establish current file contents, an agent read, complete
runtime coverage or task completion. The helper verdict remains
`reconciliation_required` or `runtime_held`; `cannot_assess` stays unavailable.
Zero findings never changes `objectiveComplete:false`. No item text, private
paths, transcript text or exception messages are published.

Configuration replacement validates the entire set before changing bindings.
Published snapshots are frozen and delivered synchronously. Asynchronous
transport would need its own revision check when committing a result. Clock
scheduling is injected: callbacks run after scheduling returns and cancellation
removes future callbacks. These dependency contracts do not authenticate hosts
or prove that an inspector read the intended register.

The host inspector packages the same canonical Python modules and package
initializers deterministically; it introduces no second WORK validator. Explicit
absolute input paths and Python 3.9+ on macOS/Linux are required; Windows is
unsupported. Its fixed isolated `check` invocation never checkpoints. Strict,
whole-report normalization publishes only counts, verdict and supplied evidence;
malformed, unfamiliar or oversized output becomes wholly unavailable, never a
prefix or subset. Run `python3 continuity-host-inspector-generate.py --check`
from the plugin directory in a source checkout to reject packaged-source drift.
The generator produces the host asset, identical skill archive and digest-bound
bootstrap from `tools/continuity/core`; edit only those canonical source modules,
then run the generator without `--check`. Checks bind every packaged dependency
and all three generated outputs. Updating source does not update an installed
plugin or skill copy.

The host runner requests termination after cancellation or its 12-second limit,
escalates after 250ms, and retains the physical flight and temporary asset until
Node reports child `close`. Timeout or a successful signal alone never proves
termination; an unconfirmed close leaves the operation pending. No raw output or
private exception is logged or returned. Temporary asset cleanup is attempted
after close. Existing file/permission/source validation remains in the canonical
helper. Host transport correlation is not file identity authentication or proof of an
installed rollout.

Automatic reconnect reconciliation and installed acceptance remain open.
BB lifecycle notifications cannot veto a turn ending; session
instructions apply when a provider session is constructed, not on every existing
turn. This controller neither checkpoints on idle nor clears holds, dispatches
work or prevents an agent from forgetting to invoke the explicit workflow.

Focused fictional checks use a fake clock and injected inspections, including
ignored cancellation, replacement during publication, stale errors, malformed
summaries and missing evidence. From the plugin directory, run
`node --import tsx --test continuity-observer.test.ts`. No running BB or native
platform behavior is established by these tests.

## Start, edit, read and check

Python 3.9 or later on macOS/Linux is required; there are no third-party packages.
Run from a source checkout. Use an existing private directory (0700), absolute
paths and owner-private regular inputs (0600). Paths with symlinked components
are refused for the register, captures and output; use their real absolute paths.
Keep real project text outside the public repository.

```sh
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  init --work /private/example/WORK.md --id example-project
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  read --work /private/example/WORK.md --private
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  check --work /private/example/WORK.md --private
```

`init` creates an empty template and refuses any existing destination. The
coordinator edits `WORK.md` under its existing permission, preserving stable IDs,
incrementing the register revision for semantic edits, and each changed item's
revision. Reconcile dependencies and acceptance when an item revision changes.
No command edits the register, fills in authority, or silently marks items done.
The initial check reports missing bindings/sources and empty scope rather than
inventing work or asking for a redundant grant.

A complete minimal fictional register is:

````markdown
# Example project

Keep full private notes here. Checkboxes in prose are not acceptance.

```looptender-work
{
  "version": 1,
  "id": "example-project",
  "revision": 1,
  "binding": null,
  "assignmentRecord": null,
  "assignmentRevision": null,
  "scopeComplete": false,
  "workSources": [],
  "authoritySources": [],
  "items": [{
    "id": "observer-visibility",
    "revision": 1,
    "title": "Review fictional ended-session visibility",
    "owner": null,
    "scopeRefs": ["PROJECT.md#visibility"],
    "acceptanceRefs": ["PROJECT.md#acceptance"],
    "state": "open",
    "dependsOn": [],
    "nextAction": "Review the board fixture and record remaining acceptance",
    "evidenceRefs": ["private:research-review"],
    "blockingObligation": null,
    "workSource": null,
    "authorization": {"state": "unknown", "refs": []},
    "personGate": {"state": "unknown", "refs": []},
    "waitRefs": [],
    "assignment": null,
    "acceptance": null
  }]
}
```
````

This incomplete example is valid and useful: it reports unfinished unowned work
and explicit unavailable coverage. It does not establish permission to execute
that work. References are opaque text, never fetched or executed. Research,
review, imagery and other artifacts can be evidence; commits are not required.

Default output minimizes private names/text to counts, fixed reason codes and
hashes. `--private` intentionally prints full IDs and next actions; `read --private`
also returns the exact Markdown. Preserve private output outside repositories.
Nothing silently truncates private text: exceeding a bound refuses the input.

## Schema and the existing coverage bridge

The top-level fields and each item's existing coverage fields reuse the
[coverage inventory contract](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/coordinator-coverage.md#structured-evidence-and-schema).
This helper adds a file-backed input to that existing projection. It does not
create a second runtime assignment or completion lifecycle.

- `id` is a stable register/item ID of 1–64 ASCII letters, digits, `_` or `-`,
  starting with a letter; case is significant. `revision` is a positive integer.
  Duplicate IDs, JSON fields (including escaped equivalents), unknown fields,
  malformed types and contradictory owner/wait fields are refused.
- `binding` is null until the existing goal/assignment binding is available.
  Otherwise use the exact existing loop/config/runtime/coordinator/owner,
  generation, goal ID and goal revision. `assignmentRecord` and
  `assignmentRevision` are either both null or the existing capture's identity.
  No synthetic runtime identity is generated.
- `workSources` and `authoritySources` retain coverage's explicit source IDs,
  revisions, absolute paths and SHA256 pins. `workSource` on an item can be null
  until pinned. Use a separate scope/acceptance source such as `PROJECT.md`, not
  a self-referential hash of `WORK.md`. Source contents are hashed, never
  interpreted. Source drift calls for scope reconciliation and repinning existing
  authority, not automatic reapproval. New scope still needs its own authority.
- `title`, nonempty `acceptanceRefs`, `nextAction` and `evidenceRefs` keep the
  human task, acceptance contract and follow-through visible. References are
  descriptive pointers. A true `scopeComplete` is a declaration of reviewed
  scope, never semantic proof that every project obligation was found.
- `owner` is null (unassigned), `{kind:"coordinator",id:"thr_example_parent"}`
  matching a supplied coordinator binding, or `{kind:"assignment",id:"build"}`
  with the matching existing `assignment:{id,revision,handoffRevision}`. These
  are declared responsibility and references, not a new claim/reservation store.
- `state` is `open`, `waiting`, `closed` or `unknown`. `dependsOn:[]` explicitly
  declares no dependencies; null means unknown. Edges are `{id,revision}`.
  Unknown, changed, cyclic or unaccepted dependencies cannot release work.
- A `waiting` item must have nonempty `waitRefs` and a concrete
  `blockingObligation:{id,revision}` pointing to another item, for example a
  release decision or review result. That obligation has its own next action,
  person gate and acceptance. Non-waiting rows must have null blocking obligation
  and empty wait refs. A person-only decision remains a held action; other
  authorized work stays visible. General policies belong in context, not endless
  actionable obligations. There are no aggregation or “non-counting rollup”
  semantics: every structured row is counted, regardless of prose labels.
- `acceptance` uses the existing coverage mapping: `accepted`, `itemRevision`,
  `workSourceRevision`, `workSourceDigest`, `evidenceRefs`. It is allowed only on
  a closed row with a source binding. A closed declaration without a current
  positive mapping produces an acceptance gap. Changing acceptance criteria
  requires a new item revision and corresponding mapping. The helper does not
  inspect the evidence or certify that it satisfies the criteria.

Provide current private captures to activate the bridge:

```sh
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  check --work /private/example/WORK.md \
  --context /private/example/context.json \
  --assignments /private/example/assignments.json --private
```

The capture formats, 300-second default age (1–3600 seconds), exact goal/owner
bindings, assignment revisions and acknowledged handoffs are unchanged from
[coordinator coverage](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/coordinator-coverage.md).
The helper never obtains captures from BB or refreshes timestamps. Malformed
provided input refuses the report, including malformed assignment captures when
local runtime bindings are absent. Capture validation checks the consumed structure;
it does not replace the runtime lifecycle validator or authenticate a live host.
Partial observations remain explicitly incomplete. Omitted metadata produces
useful local findings plus `coverage_inputs_unavailable`. Every item remains listed, even if
one missing source binding prevents the runtime projection. Existing source pins
are reread and the coverage projection checks the remaining claims for drift.

Findings include unfinished unowned work; missing/changed/unaccepted dependencies;
stale assignment acknowledgement; completed child handoff with project acceptance
or follow-through still open; stale checkpoints; changed items without revision
increments; and items removed since a checkpoint, including rows previously
labelled closed. Removal always requires explicit reconciliation; a prior closed
label cannot silently erase missing acceptance. A wait linked
to a current, accepted declared obligation produces `wait_obligation_resolved`.
This recommends reconciling the wait only: it changes no item, permission or hold.
All findings bind the exact register bytes/revision and relevant capture/source
hashes, include unknowns, and have `autoAction:none`. Independent work remains
visible beside unknowns. Actual supplied runtime holds win over coverage advice.

## Checkpoint and restart

Write a separate generated snapshot after reviewing a phase, before a context
reset, or when handing responsibility back. This is explicit coordinator work;
there is no automatic host hook.

```sh
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  checkpoint --work /private/example/WORK.md --output /private/example/HANDOFF.md
python3 -B integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/project_work.py \
  check --work /private/example/WORK.md --previous /private/example/HANDOFF.md --private
```

A checkpoint contains the full original Markdown, its SHA256 and revision, and
the reconciliation report in a strict `looptender-handoff` block. It preserves
unknowns; writing a checkpoint is not progress or acceptance. After restarting,
read `WORK.md`, compare the checkpoint, review its next actions and refresh any
needed captures. The checkpoint is not imported as live goal/control state.
Manual handoff notes are not native checkpoints; choose a separate output path.

For a later checkpoint at the same path, pass the previous successful command's
`checkpointSha256` using `--expect-previous <exact-sha256>`. The command compares
that digest under a cooperative nonblocking lock, retains the previous complete
bytes as `HANDOFF.md.<sha256>.md`, then replaces `HANDOFF.md`. A stale/missing
expected digest refuses overwrite. Existing checkpoints are used automatically
for revision comparison; `--previous` cannot select a different checkpoint when
replacing an existing output. For a new output, it may select a prior native
checkpoint. Archives are never evicted. A conflicting archive, malformed prior
snapshot or different register ID refuses replacement; no deletion is needed
for ordinary updates. Both the report and archive preserve removed obligations
for review rather than silently erasing them.

Only explicit `init`/`checkpoint` write local private artifacts. Initial creation
publishes a complete same-directory temporary file via exclusive hard link;
updates archive before atomic replacement. Failed publication may leave a valid
archive; abrupt interruption can leave a temporary file. This is cooperative
single-coordinator editing, not a cross-loop lock/claim service, authenticated
filesystem isolation, atomic multi-file transaction or power-loss durability
promise. No command clears actual holds, deadlines, budgets, questions or
completion flags, or changes a provider/account/permission setting.

## One-time adoption and recovery

The coordinator first reconciles available project context, roadmap, prior handoffs
and relevant older decisions under the existing authorization. Record each
still-relevant unfinished obligation with a stable ID, declared owner or unassigned
state, acceptance references and concrete next action. Keep cancelled or superseded
decisions and their rationale in supporting context; do not silently lose their
history or revive them as new authority. Disclose unavailable history and uncertain
scope with `scopeComplete:false` and explicit next actions to resolve those gaps.
This is a coordinator procedure, not automated transcript discovery.

Pin the reviewed scope and existing authorization sources, run `read` and `check`,
and review useful local findings beside unavailable runtime coverage. Preserve any
manual handoff and choose a separate native checkpoint output. After restarting,
repeat the read/check comparison and update the checkpoint with its exact prior
digest. Actual adoption in each project requires its coordinator to use this
workflow; a generated checkpoint does not establish that adoption happened or
that the backlog is complete. Existing holds and permissions remain unchanged.

## Bounds, exit codes and verification

`WORK.md` is limited to 256 KiB, including all prose. There is no local item-count,
source item-ID-count or dependency-count ceiling. All declared items are checked
and retained in checkpoints; oversized input is refused without changing the
register or existing checkpoint. The practical item count depends on the size of
its text and edges. A fictional compact 256-item chain exercises the full command
and checkpoint round-trip, including an unresolved last item. Dependency analysis
uses an iterative O(items + edges) pass; source membership is indexed.

Local per-item reference lists have no count ceiling within the complete WORK
byte budget: acceptance/evidence, scope/wait, authorization/person-gate and nested
acceptance evidence are all retained. Lists remain unique, required lists remain
nonempty, and every reference must be a nonempty control-free string of at most
256 UTF-8 bytes. Titles are at most 256 UTF-8 bytes and next actions 2048 bytes.
Existing coverage bounds apply to source records and captures: source bytes together at most 1 MiB; work plus current captures at most 1 MiB.

The existing runtime coverage projection still accepts at most 32 items, 32 IDs
per source, 32 dependencies per item and 32 entries in each shared per-item
reference list. Exceeding any of these produces
`runtime_coverage_capacity_unavailable` for the entire bridge. It never projects a
prefix or claims complete runtime coverage: every local obligation and local
finding remains present. This compatibility limit does not restrict the register
or require splitting it into competing files. Local-only acceptance/evidence
lists are not exported to that existing bridge. References are declarations, not
automatically traversed documents; linking an evidence index does not cause its
contents to be read or replace an explicit read/check.

Checkpoints are at most 4 MiB and never discard text to fit. Input/source reads use existing nonblocking no-follow descriptor opens and regular-file
validation. Files are reread to detect changes during inspection. This is not an
atomic or live-authenticated snapshot, or a hard deadline for blocked filesystem
syscalls; the existing source reader has a cooperative ten-second budget.

`init`, `read` and `checkpoint` exit 0 on successful local IO/validation, even if a
checkpoint reports gaps. `check` exits 1 when findings or missing evidence require
reconciliation, 0 only for a report without them. It never certifies objective
completion (`objectiveComplete:false` always), permission, dispatch or a justified
whole-loop wait. Invalid input/IO exits 1; invalid CLI syntax exits 2. Inspect the
structured report rather than treating exit 0 as an acceptance gate.

Fictional tests exercise completed-child Sessionpipe follow-through, fulfilled
waits with independent work, current/stale source and assignment bindings,
dependencies, person/runtime holds, missing versus empty inventory, lossless
restart/checkpoints, overwrite/history refusal, publication failure, privacy,
FIFO/nonregular/oversized inputs, byte-bounded inventories above 32 items, dense
and deep dependency graphs, removed closed rows, malformed captures without
bindings, and trapped runtime commands. Run:

```sh
python3 -B -m unittest discover -s tools/coordinator-workflow -p test_project_work.py -v
python3 -B -m unittest discover -s tools/coordinator-workflow -p test_coverage.py -v
python3 -B -m unittest discover -s tools/coordinator-workflow -p test_extraction.py -v
```

Extraction fixtures compare exact reports and exit codes from the old script,
standalone source, host archive and an isolated skill copy. They retain a native
version-1 checkpoint, exercise byte boundaries and unavailable inputs, and trap
network, subprocess, BB command imports and writes during inspection. Generated
dependency/output drift and missing/corrupt skill archives are refusal cases.
Import-cache fixtures also check foreign source/archive refusals, unchanged
caller module state, and exact report parity after repeated same-archive imports.

The existing plugin coordinator test wrapper also discovers these tests in CI.
Native macOS fixture execution, Linux CI execution, released packaging, installed
adoption, actual coordinator invocation/continuation and measured context-cost
improvement are distinct evidence. Windows is explicitly unsupported. The helper
cannot enforce invocation, validate arbitrary acceptance semantics, discover
forgotten prose tasks, or prevent two unrelated coordinators claiming shared work.
