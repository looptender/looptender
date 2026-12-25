# Project work continuity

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

## Project-scoped memory directory and migration

Persistent coordinator files (`WORK.md`, decisions/ledger records, and memory
notes) should live in one private, project-scoped directory outside every Git
checkout and outside any single per-thread scratch folder, so Antigravity,
Claude, Codex, and Grok Build sessions can be given the same durable pointers
across handoffs. A stored pointer or directory link does not prove a later
session discovered or read its contents.

- **Bind a pointer (`lstat`-only):** pass `--memory-dir DIR` to `looptender init`,
  rely on automatic binding when tracked repositories match a single registered
  Cortex project (or automatic carry-over on `init --succeeds`), decline either
  with `--no-memory-dir`, or run `looptender memory-dir set --path DIR | show [--private] | clear`.
  Precedence during `looptender init` is explicit `--memory-dir DIR` (`named`),
  then `--no-memory-dir`, then predecessor carry-over on `--succeeds`
  (`inherited`), then single-match Cortex lookup (`cortex`). Looptender records
  only the pointer in `state/memory-dir.json` and never opens or reads files
  inside the directory during supervision. Full `prompt_goal` wakes and handoff
  briefs include the stat-verified `memoryDir`, `decisionsRecord`, and
  `loop.memory` (`work_file` / `previous_file`) pointers so the receiving agent
  finds them on turn 1, with a line that says to read the memory index and
  then search with `cortex recall`. That is the
  [default delivery](cortex-recall.md#default-delivery-the-index-plus-search):
  pointers and search, no memory content and no scope packet.
- **Explicit one-time migration (operator-invoked only):** run
  `looptender memory migrate --from DIR [--from DIR...] [--to DIR] [--dry-run] [--conflict-policy fail|skip] [--json]`
  to consolidate files from provider-specific login directories or legacy
  per-thread folders into one private folder (defaulting to
  `<Cortex root>/<project-slug>/memory`, see [where Cortex lives](#where-cortex-lives);
  the registered slug when the project is registered there). Never invoked by
  ticks or daemons; never silently overwrites conflicting files; writes a
  metadata-only `migration-manifest.json` (hashes, sizes, timestamps — no prose)
  and prints the exact `--memory-dir`, `--decisions-record`, and `--memory-work`
  flags to bind on the next loop. Each scan is bounded: at most 4096 files,
  folders 12 deep, 8 MiB per file and 256 MiB in total by default, sized
  above a real store of about 600 notes. `--max-files`, `--max-depth`,
  `--max-file-mib` and `--max-total-mib` raise a limit, never past 65536
  files, 32 levels, 64 MiB and 1024 MiB. A source over a limit is refused
  before anything is written, and the message names the limit and the flag
  that raises it. Files are hashed and copied one at a time through a 32 KiB
  buffer, never held whole in memory, so memory use does not grow with the
  limits. Each copy must match the size and SHA-256 found by the scan; a
  source changed in between is refused, nothing is put in its place, and
  files copied before it stay. `cortex link`, `unlink` and `manifest` use the defaults.
  When `project-memory/<slug>` in the user configuration directory, the
  default before the Cortex root, exists, the output says so; it is written
  only when named with `--to`.
- **Canonical project memory & Claude Code linking (`looptender cortex`, operator-invoked only):**
  Building on `memory-dir` and `memory migrate`, v0.5.0 adds
  `looptender cortex` to manage one canonical, provider-independent project
  memory directory at `<Cortex root>/<slug>/memory`
  (`0700` dirs) backed by a metadata-only project registry at
  `<Cortex root>/registry.json` (`0600`, `schemaVersion: 1`,
  mapping canonical project root path to slug and memory directory — never
  written inside any Git repository, never storing memory prose, and never read
  by ticks or daemons). These management subcommands accept `--project DIR` (defaults to the
  working directory), `--slug NAME` (`[a-z0-9][a-z0-9-]{0,47}`), `--private`
  (paths are redacted in text and JSON output unless `--private` is passed), and
  `--json`:
  - `looptender cortex pack preview|apply` is separate from this memory: it adds
    chosen [starter rules](cortex-pack.md) to the project's `AGENTS.md`.
  - `looptender cortex init [--project DIR] [--slug NAME] [--coordinator-files] [--no-pack] [--private] [--json]`
    creates `<Cortex root>/<slug>/memory` (`0700`) and
    registers the project in `projects/registry.json` (idempotent for the same
    project; refuses hijacking an existing slug bound to another project or
    paths inside Looptender config/state directories). Subsequent
    `looptender init` runs whose tracked repositories match that registered
    project automatically bind its canonical memory directory (`source: "cortex"`)
    unless overridden with `--memory-dir DIR`, inherited via `--succeeds`, or
    declined with `--no-memory-dir`. With `--coordinator-files` it also
    creates the files a coordinator's first turn fills in (shared rule 13):
    `MEMORY.md`, `PROJECT.md`, `coordinator-takeover.md` with a `## Current`
    block, `coordinator/WORK.md` and `coordinator/DECISIONS.md`, plus
    `shared-owner-rules-record.md` for read receipts. Each holds headings only
    (mode `0600`); `MEMORY.md` links to the others and, when the shared rules
    file is there beside the Cortex projects folder, to it. A file that is
    already there, or a symbolic link in its place, is left unchanged and
    reported as `kept`; nothing is ever overwritten. It refuses, writing
    nothing more, when the memory directory or its `coordinator` folder holds
    a Git checkout (`.git`) or `coordinator` is a symbolic link. On macOS and
    Linux every folder from `/` down to the memory directory's canonical
    path is opened without following links, and each file is created relative to that open folder, so a
    folder swapped meanwhile is not written through. On Windows, which has
    no such relative creation, every folder on the path is checked for links,
    the folder is checked before each file is
    created, the new file is written to only when it is the one at its path
    and the folder is unchanged, and it is removed when the folder changed.
    A swap timed exactly between those checks can still leave an empty file
    elsewhere. JSON adds
    `files: [{name, outcome}]` with `created` or `kept`. Afterwards, in a
    terminal, it [offers the starter rules](cortex-pack.md#the-offer-in-cortex-init)
    for `AGENTS.md`; `--no-pack` skips that.
  - `looptender cortex status [--project DIR] [--slug NAME] [--private] [--json]`
    performs a stat-only check of the canonical directory (`present`, `missing`,
    `unsupported`), discovers Claude Code memory targets for the project (default
    `~/.claude/projects/<encoded>/memory` plus every configured `claude-code`
    account with `selection: explicit_directory` whose base directory exists),
    reports each target's state (`linked`, `unlinked_empty`, `unlinked_data`,
    `diverged_symlink`, `unsupported`), and reports each registered loop tracking
    the project (`bound`, `bound_other`, `unbound`, `unavailable`).
  - `looptender cortex link [--project DIR] [--slug NAME] [--dry-run] [--conflict-policy fail|skip] [--bind-loops] [--private] [--json]`
    (Unix only; Windows returns unsupported) scans every `unlinked_data` target
    using the same bounded no-symlink scanner and SHA-256 + case-folded conflict
    detection as `memory migrate` before modifying anything. Under the default
    `--conflict-policy fail`, any conflict aborts with zero writes and reports
    conflicting relative paths, hashes, sizes, and timestamps (no prose). On
    apply, non-conflicting unique files are copied atomically (`0600`) into the
    canonical directory with a metadata-only `migration-manifest.json`, each
    `unlinked_data` directory is renamed to a non-colliding
    `memory.bak-<YYYYMMDD-HHMMSS>` backup before creating the symlink (never
    deleting user data), each `unlinked_empty` target whose config root exists
    on disk is symlinked, and `diverged_symlink` / `unsupported` targets are
    never touched. With `--bind-loops`, unbound registered loops tracking the
    project have `state/memory-dir.json` saved through the same control lock and
    `memory-dir` validation without clobbering loops bound elsewhere.
  - `looptender cortex unlink [--project DIR] [--slug NAME] [--dry-run] [--private] [--json]`
    (Unix only; Windows returns unsupported) replaces each `linked` symlink with
    an independent private copy (`0700` dir, `0600` files, bounded safe copy)
    while leaving the canonical Cortex directory and `projects/registry.json`
    intact.
  - `looptender cortex manifest [--project DIR] [--slug NAME] [--private] [--json]`
    (operator-invoked only; never called by supervision) scans the canonical
    Cortex memory directory with the bounded no-symlink scanner (excluding
    `migration-manifest.json`), builds a deterministic metadata-only
    `cortexsync.Manifest` (`schemaVersion: 1`, sorted POSIX relative paths,
    lowercase SHA-256 digests, byte counts, UTC modification times, and
    canonical `treeSha256`), and outputs JSON or a calm human summary with zero
    memory prose and redacted host paths unless `--private` is passed. The pure
    `internal/cortexsync` package defines `BuildManifest` and `Diff`
    (`unchanged`, `local_only`, `remote_only`, `diverged`, with case-normalized
    collision guards) with zero network, filesystem I/O, credentials, or prose as
    the local contract for future Cloud Cortex sync.
    This is a local inventory/comparison contract, not network synchronization
    or signer attestation. Digests do not establish authorship, semantic accuracy
    or safety. JSON still includes relative filenames and hashes without
    `--private`; host-path redaction is not metadata confidentiality.
  - **Read-only local panel visibility:** On a loop's detail page
    (`#/loop/<key>`) only (leaving Overview untouched), the local panel shows a
    calm, stat-only `Cortex` summary row when the loop has a `memory-dir`
    binding or matches a registered Cortex project (`linked`, `drifted`,
    `bound`, `unlinked`, `missing`, `unsupported`, `unavailable`, with target
    counts and a calm `looptender cortex link` hint when drifted or unbound;
    zero filesystem paths and zero memory prose). Loops using neither Cortex nor
    `memory-dir` omit the row cleanly.
  - Legacy `<userConfigDir>/looptender/project-memory/<slug>` paths remain
    allowlisted alongside `<userConfigDir>/looptender/projects/<slug>/memory`
    for `memory-dir`, `decisions`, and `memory migrate`, while all other
    Looptender config/state paths (including `projects/` and
    `projects/registry.json`) remain forbidden.
  - Additional provider links (Codex, Antigravity, Grok Build) and optional
    encrypted/remote **Cloud Cortex** sync across devices remain
    [planned](roadmap.md#owner-priorities-and-implementation-boundaries),
    aligned with the open local runtime boundary.

## Where Cortex lives

The Cortex root is the folder that holds `registry.json` and one
`<slug>/memory` folder per project. Every `cortex` command, `init`'s Cortex
lookup and `memory migrate`'s default destination use the same root, chosen
in this order:

1. **`LOOPTENDER_CORTEX_ROOT`** (or its earlier name `KEEPGOING_CORTEX_ROOT`),
   when set. It must be an absolute, clean path; any other value is refused,
   never skipped, and the two names must not name different places. A folder
   inside looptender's own configuration or state directories, the loop
   registry or a registered loop's folders is refused before anything is
   created; the platform root below is the one such folder allowed.
2. **The canonical root, when it holds `registry.json`:**
   `$XDG_CONFIG_HOME/looptender/projects`, or `~/.config/looptender/projects`
   when `XDG_CONFIG_HOME` is not set. This is the documented home of Cortex
   on every platform but Windows, where it is the platform root below.
3. **The platform root, when it holds `registry.json`:** `projects` in the
   tool's folder in the user configuration directory (on macOS
   `~/Library/Application Support/looptender/projects`, or `keepgoing/` on a
   computer that [already uses that name](configuration.md#per-user-directories)).
   Builds before this one registered projects there, so such a registry keeps
   working, and nothing is moved. On Linux this is usually the canonical root.
4. **Otherwise the canonical root**, which `cortex init` creates.

Neither the root nor its parent may be a symbolic link, and the root must be
outside every Git checkout. A symbolic link inside a registered project's
folder, and every `memory-dir` pointer a loop already holds, is unchanged:
pointers name their folder directly and do not follow the root.

`looptender doctor` reports the root in effect and why (`cortex.root`). It
warns when another root holds a registry that is not read
(`cortex.root.unread.N`), and when the canonical root holds project folders
but no registry while another root is in effect (`cortex.root.canonical`).
It reads folder names only.

**Moving to the canonical root** is a person's choice, made once per
computer, and moves no file:

1. Run `looptender doctor` and read the `cortex.root` lines.
2. For each project, run
   `LOOPTENDER_CORTEX_ROOT=~/.config/looptender/projects looptender cortex init --project DIR --slug NAME`
   with the slug of its folder there. `init` adopts an existing `memory`
   folder with its files as they are, and sets it, its project folder and
   the root to mode `0700`. The first run writes `registry.json` there.
3. From then on the canonical root is used without the variable. The
   earlier registry is left as it was and `doctor` reports it as not read.
   A loop keeps the `memory-dir` it was bound to until a person names the
   new folder with `memory-dir set`; `cortex link --bind-loops` binds only
   loops that have none.

To keep the platform root instead, do nothing, or set the variable to it.

A registered project can also hold a [working agreement](working-agreement.md)
(from v0.6.0) in `agreement.json`, beside its `memory` folder:
`looptender project agreement show` reads it, and a person sets it with
`looptender project agreement set` or while setting up the project's first
loop.

How this device spells a project folder's name, such as "Example Notes" for
`example-notes`, is kept by `looptender project name` (from v0.6.0):
`show`, `set --name NAME` and `forget`, each for `--project DIR` (the current
folder by default), with `--json` for `show`. Studio proposes the kept spelling
when it names a new coordinator for that folder. The spelling is keyed by the
folder's resolved path, so a moved or renamed folder has no spelling and is
asked again; nothing is guessed from a similar path. `forget` also works for
a folder that no longer exists.

A kept spelling appears in the coordinator's display name, its thread title,
Studio, and the coordinator's own first message. It is never used in the loop
ID, and never in anything that leaves the device as a report or alert
(Telegram, webhooks, the other report channels, the online service): reports
and alerts name the loop by its folder-based loop ID, as before, and the online
service gets every loop whose display name contains ` · Coordinator` under its
loop ID instead. A second coordinator for the same folder takes one
number for both its name and its ID, such as `Examplecoral · Coordinator 2` and
`example-app-coordinator-2`.

The spellings are kept in `project-names.json` under Looptender's state folder
(mode 0600). The record is refused inside a Git checkout, holds at most 500
folders (the oldest is dropped first), and a change that would make it larger
than its 512 KiB read limit is refused, leaving the record as it was.

<a id="optional-cortex-memory-records-unreleased"></a>

## Optional Cortex memory records

In v0.5.0.

The separate [`looptender cortex records --file FILE`](cortex-records.md) command
reads explicitly selected Markdown files offline. It supports optional fenced
JSON provenance, asserted supersession and conflict references, with counts-only
default output and a private handoff preview. It has no project/slug discovery
and does not participate in canonical memory management or runtime decisions.
Its scope packets are opt-in: no wake, handoff brief or `memory brief` attaches
one.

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
require Unix no-follow opens and file ownership checks. This is a source-only
Python tool, not a command in a released Go executable or an installer.

The inputs are supplied declarations and captures, not authenticated live
observations. The inspector neither acquires captures nor refreshes timestamps.
This existing check command includes no scheduler, receipt migration or automatic
memory edit. The separate manual projection below adds conditional findings only. A successful inspection never establishes completion or authority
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

The BB plugin explicitly enrolls an existing private register for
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

#### Prospective lost-reply reconciliation (plugin v0.5.0)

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

## Manual offline projection (source only)

With the same Python 3.9+/macOS/Linux prerequisites, a coordinator may manually
compare explicitly supplied structured evidence with the existing WORK report:

```sh
python3 -B tools/continuity/inspect_projection.py \
  --work /private/example/WORK.md --capture /private/example/capture.json \
  --trigger handoff
```

Optional `--context`, `--assignments` and `--previous` select the existing coverage
context, assignment record and native checkpoint formats. Optional `--prior`
selects an earlier projection receipt, **not** a WORK checkpoint. Every selected
path must be absolute and refer to a private, owned regular file. The command
prints one JSON result; it has no output-file or write option. Keep private output
private if saving it manually, and retain the last successful receipt on failure.
No receipt is automatically adopted, migrated, published or delivered.

`turn_end`, `handoff`, `context_recovery`, `startup` and the default `timer` are
caller-supplied labels. They do not install hooks, enforce a handoff, start a
timer or prove that a lifecycle event occurred. No cadence is selected. The
projection does not read runtime directories implicitly, execute a process
status command, query BB/providers or produce captures. This source tool is not
included in the Go executable, installer, plugin archive or automatic host check.

### Supplied capture contract

The capture is strict version-1 JSON with exactly these top-level fields:

| Field | Meaning and bounds |
| --- | --- |
| `version` | Integer `1`. |
| `workId`, `workSha256` | Exact register ID and SHA256 of the complete selected Markdown bytes. |
| `binding` | Existing coverage binding (loop/config/runtime/coordinator/owner/generation/goal/goalRevision), or `null` for unavailable identity. |
| `observedAt` | Declared timestamp. An invalid, future or older-than-300-seconds timestamp cannot establish current evidence. |
| `adapter` | `process`, `runner`, `sessionpipe` or `bb`; a label, not capability verification. |
| `controls` | Exactly `stop`, `pause`, `budget`, `permission`, `person`, `disabled`, `completed`, `superseded`, `transfer`, each boolean or `null` (unknown). |
| `execution` | `active`, `idle`, `pending` or `unknown`. Idle does not establish available authorized work. |
| `tasks` | At most 512 keyed item declarations, each with `itemRevision`, `assignment`, `owner`, `activity`, `outcome`, `evidence`. Identity must match WORK and applicable current assignment coverage. |
| `capacity` | `null`, or `{free, compatible}` with integer free slots 0–64 and at most 512 item IDs. Unknown compatible work makes capacity unavailable. |

Task `activity` is `available`, `active`, `ci_wait`, `external_wait` or `unknown`;
`outcome` is `settled` or `unknown`; `evidence` is `present`, `missing` or `unknown`.
The owner/assignment fields use WORK's existing declarations. A task's settled
operation outcome is separate from accepted work completion. Copied WORK values,
a stated adapter, or `evidence: present` do not verify those claims. A production
capture producer remains deferred; this command supplies no trusted substitute.

All inputs, including authority, acceptance, controls and capacity, remain
untrusted declarations. The fixed 300-second freshness comparison is a diagnostic
policy, not authenticated observation or a recommended polling interval.
`captureCurrent` reports only the capture's declared identity/time match; required
context, task and assignment evidence can still be unavailable.

### Findings and retained uncertainty

`ready` and `independent_ready` mean conditional eligibility under the supplied
declarations. `wouldReviewStop` flags declared idle execution at a labelled turn
end with such work. Neither value authorizes an agent to continue. For example,
a fictional process coordinator can have an active author task and a dependent
review waiting on it, while an independent authorized task appears eligible.
Person-gated release or billing work stays held. Active work and CI waits are
valid waits, not filler opportunities. `avoidableCapacityUpperBound` is a
conditional upper bound from declared compatible slots, not measured capacity.

`ready_unserved`, `acceptance_gap`, `unknown_outcome` and `scope_omission` have
three-valued predicates: open, resolved or unknown. Revision/event changes alone
never resolve findings. Missing, stale or foreign evidence retains unknowns and
the last conclusive occurrence; recurrence after a genuine false predicate opens
a new occurrence. An unknown operation outcome remains fenced, without retry
permission. Current identity/context and applicable assignment evidence can
settle that outcome independently of unrelated readiness restrictions.

Applicable current holds suppress work. A stale or foreign hold cannot prove
that an earlier finding is resolved. A declared `completed` hold also remains
separate from unfinished WORK and missing acceptance; the command clears none
of them. Existing checkpoints preserve removed unfinished obligations. The
projection adds an omission join against the existing pinned source `itemIds`;
the canonical WORK inspector alone does not emit this join. Missing source pins
make omission evidence unavailable, and unrecorded scope remains unknowable.

The version-2 receipt records complete items/findings, input hashes, canonical
report evidence, source implementation/helper hashes and observation times.
`autoAction: none`, `objectiveComplete: false`, `semanticProgress: false`,
`evidenceClass: supplied_unattested_capture` and `digestDelivery: not_attempted`
remain explicit. It is a derived diagnostic, not another intake ledger. Finding
notification flags only describe occurrence transitions; no alert is sent and
no exactly-once delivery or causal improvement is claimed.

### Refusal, history and API limits

The projection retains the canonical WORK/source/checkpoint and coverage bounds.
Capture JSON is limited to 128 KiB; context and assignments to 1 MiB each; prior
and checkpoint to 4 MiB each. Selected input bytes together are limited to 12 MiB.
A receipt retains at most 512 current items and 8,192 findings including prior
history, with a complete serialized result below 4 MiB (the printed newline fits
within that bound). Exceeding any limit refuses the whole result; it never emits
a prefix. These diagnostic limits do not truncate or rewrite WORK.

A prior must match the strict version-2 schema, register identity, rules, source
hashes and internal history/evidence constraints. Version 1, altered policy types,
other implementation hashes or malformed histories refuse. Receipts from another
source revision, including a private prototype, require explicit external review;
there is no silent migration or history reset. The reader can accept a raw prior
of exactly 4 MiB including whitespace, but validates its decoded full result.

File reads are bounded and bracketed with readbacks, using the canonical no-follow,
nonblocking regular-file readers. This detects ordinary cooperative changes, not
an atomic multi-file snapshot, hostile replacement or ABA changes. It supplies no
new filesystem hard deadline. Source files referenced by WORK follow the existing
source-reader rules, which differ from private selected-input permissions.

Exit 0 means successful inspection, even with open/unknown findings. Exit 2 means
invalid syntax or an unassessable input; input failures print a fixed
`cannot_assess` result without private exception detail. A consumer must retain
prior evidence on refusal. No exit status certifies completion or permission.

For Python callers, `continuity.projection.project(...)` is the pure projection
of already validated WORK, its exact raw bytes, the matching canonical report and
supplied evidence at an explicit aware time. It is not a parser for arbitrary
unvalidated objects. When the report selected a context, pass that exact context;
omitting it leaves the relevant evidence unknown and a mismatched digest refuses.
`run(...)` is the bounded filesystem entrypoint and `validate_prior(...)` checks
receipts. Pure callers may omit raw-input hashes; present hashes must agree.
The module imports only the canonical core and the standard library.

Run the fictional projection regressions with:

```sh
python3 -B -m unittest discover -s tools/continuity/tests -v
```

The existing coordinator test wrapper also discovers this suite. Tests cover
serial work, holds, unknown assignments/capacity/outcomes, active lane/CI waits,
missing context, removal/omission, repeated unknown history, strict priors, file
changes and a standalone CLI without BB. Offline tests are not production capture,
lifecycle delivery, coordinator continuation or measured premature-stop acceptance.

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

## Native memory preview, inspection and brief (source-only)

v0.4.0 adds three manual commands. They use the standalone canonical
WORK/checkpoint/coverage modules and the existing offline projection. BB is
optional. These commands are a dependency toward housekeeping for **every
configured loop**, including existing loops through normal setup/upgrade; they
do not provide that deployment, enroll loops, or own periodic checks.

The built v0.4.0 executable embeds the canonical Python helpers and a bound
resource manifest. `inspect` and `brief` need **Python 3.9+ on macOS/Linux**,
but no source checkout or BB installation. Setup performs config capture without
invoking Python; interpreter availability is reported separately. Python is
selected as `python3` from PATH, resolved to an absolute executable, and run with
`-I -S -B`. Python is not bundled or installed automatically. A missing or
unsupported interpreter makes inspect/brief unavailable; setup retains its config
inventory with helper availability unverified. Ordinary configuration and
supervision are unchanged.
Windows memory commands still refuse. Compilation is not native execution.

```sh
looptender memory setup --all --preview --json --directory /private/example/registry --config /private/example/loop.yaml --private
looptender memory inspect --work /private/example/WORK.md
looptender memory brief --work /private/example/WORK.md --previous /private/example/HANDOFF.md --private
```

### Selected-config memory reader

`memory inspect -c /private/example/loop.yaml` and
`memory brief -c /private/example/loop.yaml --private` use the optional
[`loop.memory` resource binding](configuration.md#memory-resources).
With neither `-c` nor `--work`, they use the existing current/legacy default
config selection once. Two different default files remain ambiguous. A same-file
alias uses the existing preferred regular spelling; an explicitly selected final
symlink still fails strict capture. Explicit-empty `-c` or `--work` refuses,
rather than falling through to a default.

Mode selection uses flag presence. Config mode rejects every explicit `--work`,
`--previous`, `--context`, `--assignments`, `--capture` or `--prior` input, including
an empty value. Existing explicit `--work` mode remains available for these
separately supplied captures, with no expected-ID requirement. It cannot be
combined with `-c` or `--standard-routes`. `brief` still requires `--private`.

The command pins the selected absolute original config spelling and captures
its configuration sources with bounded strict descriptor admission. Applicable
fallback files are included; a standard-route list must be selected explicitly
with `--standard-routes`. Normally warning-valid but missing/unusable standard
routes leave memory evidence incomplete. No ordinary unbounded loader or source
recheck is used as a fallback. Config parsing and resolution perform no Go WORK
read and do not select Python.

The canonical helper checks the configured `work_id` against its current WORK
acquisition, including in the embedded package. The helper's optional
`--expect-work-id` remains absent-compatible for existing callers; an explicitly
empty value refuses. It retains its bounded cooperative rereads and validates the
whole current register; neither an ID match nor a config mapping proves current
scope acceptance or runtime ownership. Shared WORK does not transfer a loop's
assignment, holds or authority to another loop.

Before forwarding content, the command recaptures the exact selected config and
standard-route options. Completeness, ordered source kinds/paths/digests and
resolved memory binding must still match. Detected drift withholds all helper
content. This is cooperative bracketing, not an atomic snapshot or a universal
filesystem I/O deadline. Missing mappings and unavailable sources remain unknown,
not empty or complete. Public failures use fixed codes (`invalid_request`,
`invalid_config_selection`, `unsupported_platform`, `config_sources_unavailable`,
`memory_mapping_missing`, `memory_binding_invalid`, `memory_execution_unavailable`
or `config_sources_changed`) without private paths, IDs or helper errors.

Inspect retains the v1 public summary; `--private` includes full structured
fields. A private brief remains whole and bounded by `--max-bytes`; it is never
shortened to fit. Too-small budgets emit no partial JSON. Output I/O failure
cannot retract bytes already written and is not retried. Setup's v2 inventory
and direct-WORK v1 contracts are otherwise unchanged. None of these readers
creates a binding, changes prompts, writes WORK, schedules housekeeping, clears
holds or establishes all configured loops have been enrolled or upgraded.

For development, `--source-root /private/example/looptender-source` explicitly
selects trusted executable source instead. Its fixed files are checked before
and after execution. A broken override refuses; it never falls back to embedded
resources. Default mode never searches adjacent files, loop directories or BB
packages. Choose an interpreter and any explicit source override you trust;
isolation flags are not a sandbox for hostile code or the interpreter's stdlib.

The default bridge verifies embedded archive/manifest digests and exact members,
then stages unchanged bytes in a fresh private temporary directory. The resolved
temp parent must be current-user-owned without group/other write access, or a
root/current-user-owned sticky directory. A checkout ancestor or unknown trust
refuses staging without selecting another temp root. Recorded directory identity,
owner, private mode and a bounded exact tree are checked before/after execution
and before cleanup. Cleanup deletes only the validated known files/directories
and must finish before content is forwarded. A missing/replaced/unknown stage
withholds output and leaves the replacement untouched. These cooperative checks
are not atomic fencing against privileged/same-user writers or proof about all
ancestor ownership. A killed process may leave a bounded code-only temporary
directory; no recurring cleaner is installed.

The existing `sourceOnly` and `source_only_manual_inspection` fields remain
compatibility labels of the canonical manual diagnostic protocol. They do not
mean a checkout is needed, or that packaged execution establishes installed
memory consumption, recurring execution or completion authority. Setup reports
`embedded_resources_verified_interpreter_unverified` only after checking package
bytes and finding the interpreter; it does not execute Python or stage files to
produce an availability report. Unavailable resources/interpreter preserve the
selected reference inventory and its existing coverage fields.

Default `setup` requires `--all --preview --json` and emits **version 2**.
The explicit one-config upgrade below also supports guarded `--apply --expect`. Its `inventory`
replaces the earlier preview's `locations`/`references` view; `inspect` and `brief`
retain version 1. Here `--all` accounts for **all selected references**, not all
loops on a device. Without `--directory` or a registry environment override,
both current and legacy registry locations are selected. Both normal setup roots
are included independently of registry selection; see [finite setup references](#finite-setup-reference-production-source-only)
for custom-root and saved-service flags. Default locations are optional: absent optional registries have zero entries, missing required or
invalid registries have null membership, and captured empty registries have zero
entries. None establishes the universe of configured loops.

Repeat `--config` for up to 256 absolute config references. Clean path spellings,
selection order and repeated occurrences are preserved; the 257th argument
refuses the whole invocation. A conflicting environment selection, invalid
metadata or rejected registry directory policy performs no inventory acquisition.
Known registry selectors remain unavailable with null membership and known
explicit occurrences remain unprocessed. Unknown registry members cannot be
inventoried. Registry paths must be private and outside checkouts; resolving a
directory for that policy check does not permit acquiring a final directory link.

One strict bounded capture supplies registry parsing, config parsing, hashes and
relative-path resolution. Primary/fallback files and registry files require
private acquired descriptors before content reads and refuse final links. Setup
captures applicable external fallbacks. A loop following standard routes needs an
explicit `--standard-routes /private/example/routes.yaml` selector; setup never
selects ambient standard routes. Standard routes retain their separate ownership
and link policy. Omission or an unusable standard list leaves config coverage
incomplete; a required fallback failure remains unavailable. A supplied but unused
standard selector is reported separately and is not a captured source.

Public JSON retains every ordered collector ref, status, reason, repeat/runtime
group field. Detached coverage summaries include producer failures, with local
collector summaries retained separately. It exposes opaque correlation refs rather than paths,
loop labels, registration IDs or source hashes. `--private` adds only declared and
captured identity, registry selection roles and ordered source
kind/path/hash/byte/problem metadata; it
never includes parsed Config, route/account/command/prompt content or parser error
text. Digests and opaque refs are not anonymity or authority proofs. A shared
runtime group or drift does not erase an occurrence's acquisition failure or
identity mismatch, and does not grant ownership or control.

No disabled, stopped, paused, completed or archived loop is filtered out: runtime
controls are not read. Config completeness concerns the selected config sources
only. WORK mapping remains not assessed, global/runtime coverage unavailable,
deployment false, and the configured-loop denominator null. Source/interpreter
availability is independent of these rows. Setup always reports `cannot_assess`
and exits nonzero; it persists nothing, invokes no Python and performs no staging.
Periodic ownership remains unknown and future configuration ownership is normal
Looptender setup/upgrade. No external schedule is inspected, adopted, duplicated
or disabled.

`inspect` returns minimized canonical findings by default. `--private` includes
all supplied records and exact IDs. `brief` requires `--private` and freshly
inspects the same inputs before rendering every current structured item and every
item removed since the selected checkpoint, with full fields, source declarations,
canonical findings and missing evidence. Stable ordering and escaped JSON records
are checked for exact field/ID equality, including a round trip of displayed
records. Same-count substitution and revision-only changes cannot establish
coverage or settle a finding. This is lossless representation of **supplied
declarations**, not proof of semantic completeness or authentic authority; the
brief may be larger than the original. It does not summarize or interpret prose.

Both accept optional absolute `--previous`, `--context`, `--assignments`,
`--capture` and `--prior` inputs. `--prior` requires `--capture`. A supplied capture
uses the unchanged offline projection and preserves its holds, active waits,
unknown outcomes and compatible history bounds. No capture is fabricated; absent
runtime coverage stays unavailable. The projection's conditional readiness is
unattested diagnostic evidence and grants no continuation authority. A stale
Completed declaration and unresolved work remain separate from permission to
clear a runtime hold or quarantine.

Complete display output defaults to 256 KiB, adjustable with `--max-bytes` up to
1 MiB. Overflow refuses the whole output without dropping records. Inputs retain
the canonical private-file and byte limits. Setup acquisition is bounded to
1 MiB per source and a conservative 12 MiB aggregate reservation budget with a
cooperative ten-second context. Root enumeration and saved-service acquisition
spend from that same aggregate before collector work; they do not reset its budget.
The remaining allowance determines how many config captures can run. Known late
occurrences remain unprocessed
with budget/cancellation reasons. These limits do not interrupt filesystem calls.
The complete setup JSON envelope, private expansion and newline must fit
`--max-bytes` (default 256 KiB, maximum 1 MiB); overflow refuses the whole inventory.
If even the fixed refusal cannot fit, stdout is empty with a fixed diagnostic.
Output is attempted once and short/error writes fail without a second JSON.
The inspect/brief child has a fifteen-second deadline, bounded stdout/stderr
transport and no retry. Nonzero exit, timeout, missing or
invalid completion, changed source bytes or transport overflow produces only an
unavailable result. The trusted Python layer validates canonical reports; Go
checks the complete transport, safety fields, content digest and display shape.
A successful inspection exit means a diagnostic was produced, never that work is
complete, dispatch is allowed, or installed housekeeping is healthy.

Reads bracket selected bytes to detect cooperative changes; they are not atomic
snapshots, hostile-writer isolation or multi-device fencing. Rescans recover only
retained state, not uncaptured transient events. Heartbeat absence establishes no
cause. Human abandonment cannot settle an unknown execution or release its replay
fence. These memory inspection/preview commands write no WORK, checkpoints,
bindings, controls or schedules. Normal init has the separate new-loop-only
binding path below.

Deployment still requires reviewed package/interpreter distribution, compatible
config bindings through normal setup and existing-loop upgrade, complete
configured-loop accounting across adapters, generated/custom/inline guidance
paths, supported exact-job external-schedule cutover, passive production evidence,
and recurring execution and agent-consumption acceptance. An older executable
rejecting a newer config schema is not a safe rollback path. These source-only
commands leave those obligations open.


### New-loop memory bindings

Normal `looptender init` accepts `--memory-work /absolute/WORK.md` and
`--memory-work-id ExampleWork` together, with optional
`--memory-previous /absolute/checkpoint.json`. These are coordinator-owned
resource references, not inspected WORK contents, authority or acceptance.
Paths must be absolute UTF-8 strings of at most 4096 bytes without NUL/CR/LF;
empty supplied flags and incomplete pairs refuse. No shell/home expansion,
resource creation, copying or semantic WORK write occurs. References may be
unavailable; later manual inspection reports that state.

The same flags work with BB, Claude, Codex, Grok Build, Antigravity and observed
Sessionpipe init. Ordinary task/task-file, `--with-goal`, prompt policy receipts,
`--display-name`, `--succeeds`, `--decisions-record` (and `--create-decisions-record` /
`--no-decisions-record`) and configured fallbacks retain their existing semantics on
non-Sessionpipe loops. With `--succeeds`, an existing predecessor `loop.memory` binding
is carried over automatically unless explicit memory flags replace it or `--no-memory`
declines it (the destination parent still requires a private 0700 directory). Sessionpipe
still rejects task, goal, route, display-name, succession, decisions-record and `--no-memory`
options. No-memory creation keeps its previous behavior.

On macOS/Linux, the writer reserves only a new destination outside checkouts,
under an existing owned private (0700) directory. Missing parents are created
individually; no existing directory permissions are changed. Stable ancestor
symlinks are allowed only while their identities, targets and resolved ancestry
remain unchanged. Private file creation is exclusive. Policy/goal publication
uses a same-directory complete temp and a create-only hard link; unsupported
filesystems refuse without an overwrite fallback. Per-invocation identities,
finite membership and bounded byte checks guard publication and cleanup.
Foreign, changed or unknown objects are retained. These are cooperative checks,
not protection against hostile ancestor races, a multi-host fence, an IO deadline
or a power-loss transaction. Windows and other unsupported private-write
platforms refuse supplied memory flags before destination creation, including
preview; this does not change no-memory init support.

Both init JSON reports add `memory.binding` (`missing`/`declared`),
`coverage: incomplete`, and `execution` (`not_checked`/`unsupported`). A declared
binding adds literal argv for `memory inspect -c CONFIG` and
`memory brief -c CONFIG --private`; absent bindings have no unusable commands.
WORK IDs and resource paths are not included in these reports. Ordinary Next
remains an object; Sessionpipe Next remains its three strings and its sink is
not run. Text reports the same states and commands. Preview writes nothing.
Failures cannot emit a created-success report. When identity or cleanup is
unknown, diagnostics state that this invocation did not enable or start
supervision; they do not assert a replacement destination is disabled.

This setup owns no periodic checker and installs none. Existing external checks
remain externally owned pending a reviewed exact-job cutover. The flags do not
migrate existing configs, seal records, change prompts' policy-following rules,
clear quarantine or execution fences, or establish agent consumption of a brief.
All existing and new configured loops receiving housekeeping through normal
setup/upgrade remains unmet; supported upgrade, installed readers, complete
inventory and recurring verification are separate acceptance requirements.


### Direct-only existing-config memory upgrade

One manual `memory setup` operation now supports dry-run and guarded replacement
of an existing private config on macOS/Linux. It adds an absent/null `loop.memory`
declaration or observes an exact existing match without changing bytes. A
different mapping refuses. This includes process/custom configs; it does not
create WORK/checkpoints, rewrite tasks/prompts, register a loop, run Python,
install anything or change controls. Inspect/brief and normal loading are
unchanged. Windows memory commands remain unsupported.

First review the **actual direct launch selections for this config**. Install the
chosen compatible artifact normally while the old config remains valid, and
maintain a controlled launch and single-config-writer interval through apply.
Known residents, services, scheduled commands and resident clients are deferred;
do not omit one to make a direct-only scope pass. The command does not discover
omitted readers or attest their absence. Current-process canonical parsing is
real parser evidence. Selected executable files must equal its retained startup
file under that operator premise; this is not kernel-loaded-image proof,
authentication or a compatibility permission. Another artifact with the same
version still refuses. No resident probe, startup action or lifecycle lock is
performed. A future resident operation needs separately reviewed phase and
transition-free maintenance evidence; disk equality cannot supply it.

Prepare a private mode0600 scope file in an existing owned mode0700 directory
outside any checkout. It is ephemeral operator input, never a product-maintained
ledger or an accepted pass certificate. All fields below are required, including
an empty `standardRoutes` when no standard source is selected. Repeat profiles
only for actual selected direct executable/config/cwd choices; at most 16
profiles and 64KiB. Unsupported kinds and unknown/verdict fields refuse.

```json
{
  "version": 1,
  "profiles": [{
    "id": "direct-example",
    "kind": "direct",
    "executable": "/private/example/bin/looptender",
    "config": "/private/example/loop.yaml",
    "workingDirectory": "/private/example",
    "standardRoutes": ""
  }]
}
```

Use a complete, explicit source selection. `--upgrade-occurrence` is the
zero-based index among repeated `--config` arguments, not an inventory row index.
Its exact spelling must match `--upgrade-config`. Every captured observation of
that same target must be complete and agree; a successful alias or first success
cannot replace a conflicting/unprocessed occurrence. Every inventory row/status/
reason remains, including unrelated unknown coverage and MI-R1 distinctions.

```sh
looptender memory setup --all --preview --json --private \
  --config /private/example/loop.yaml \
  --upgrade-config /private/example/loop.yaml --upgrade-occurrence 0 \
  --memory-work /private/example/WORK.md --memory-work-id work_example \
  --upgrade-scope /private/example/selected-launches.json
```

After reviewing the private `upgrade.private.expect` token, repeat the same
selection/options with `--apply --expect TOKEN` in place of `--preview`. The token
binds source/request/occurrence/identity/scope/proposed bytes and output options;
it detects stale inputs, not authority or completeness. Optional
`--memory-previous` and explicit `--standard-routes` select only those references.
No implicit WORK, ambient standard list or alternate source is chosen. Public
output retains opaque refs/statuses; private output supplies token/hash pins,
never YAML, inline tasks or scope content. Resource/Python availability is
independent of the config transaction. Zero exit for an explicit upgrade means
a fully checked proposal or verified replacement/no-op with delivered output,
not installed memory consumption. Default preview retains its existing exits.

A changing edit requires one UTF-8 YAML document, uniform LF/CRLF and final
newline, a plain top-level `loop:` block with two-space child keys, and absent or
single-line null/empty/~ memory. Normal block values and inline tasks remain
byte-preserved. Flow collections, duplicate/complex keys, anchors/aliases/merge
keys, explicit tags/directives/document markers, ambiguous indentation and mixed
line endings refuse instead of being normalized. Only the new memory block is
emitted; canonical parsing before/after must agree on every other field. An
immutable edit capture retains original path/options and copied dependencies;
replay can replace only primary bytes and performs no filesystem fallback.
An exact existing resolved mapping is a byte-preserving no-op, not repair.

The config must be a unique regular mode0600 current-user-owned file with an
existing owned mode0700 parent. Final symlinks, hardlinks, unknown identities,
checkout ancestors (including `.git` files), unsafe ancestors and changed links
refuse. Selected executable files must be regular, root/current-user owned and
not group/world writable, with owner execute permission for current-user files
or other execute permission for root-owned files; final executable symlinks refuse. No chmod, relocation,
mkdir, backup or shared runtime-state write is attempted. Source captures are
at most 1MiB each, two sources per capture; upgrade adds a reserved 16MiB read
budget to the existing inventory budget. Artifact observation is bounded to
16 selected files of at most 128MiB per pass, two passes, plus the retained
startup-file check; equal observed file identities share hash work within a pass.
Ancestor traversal and complete output are bounded. Cancellation is cooperative;
these limits do not impose a hard filesystem I/O deadline or hostile-writer CAS.

Apply creates one exclusive private same-parent temp, checks write/sync/close,
revalidates sources/path/scope/artifacts, then attempts one rename, directory sync
and exact identity/full-source readback. Only the recorded temp identity can be
cleaned up; replacements are never removed recursively. Rename, durability,
readback or post-publication output uncertainty returns failure and must be
reconciled by reading current bytes/identity before any new attempt. No automatic
retry, rollback, fallback destination or old-temp adoption occurs. A matching
mapping observed later is only a no-op, not retroactive durability evidence.

After a successful operation, selected-config inspect/brief is a separate manual
verification using the same launch choice. It can still fail for missing WORK,
Python or resource evidence. This one-config path does not close all configured
existing/new loop accounting, checkout/unsupported targets, installed compatible
readers, custom prompt guidance, periodic consumption or deployment acceptance.


### Finite setup reference production (source-only)

`memory setup --all --preview --json` calls `captureMemoryReferenceInventory`
once. It includes the current `looptender/loops` and legacy `keepgoing/loops`
roots under the selected configuration home, even with a custom registry. Both
`looptender.yaml` and `keepgoing.yaml` are considered in each immediate child;
there is no per-loop enrollment and no recursive search. Original `--config`
order, repeated occurrences and zero-based upgrade indices stay unchanged.
Generated occurrences cannot become explicit upgrade targets or launch profiles.

Repeat `--setup-root /private/example/setups` to select additional required
parent directories, or `--saved-service-state-dir /private/example/state` to
select saved managed-service declarations for the current user/platform. The
latter does not discover service state directories or inspect a service manager.
Use `--config` for an arbitrary individual file. Paths must be absolute and
clean; duplicate selections retain separate identities. Each path and the whole
request are byte bounded, with no new root/service count ceiling. Config home is
selected once and reused for registry defaults, roots and service metadata.
Missing host metadata refuses acquisition while retaining known selected scopes.
`--standard-routes` remains explicit; source defaults do not discover it.

The existing v2 operation, exit behavior and conservative global fields remain.
The additive `referenceInventory` contains the full producer observations,
combined enumeration/configuration coverage and acquisition totals, and a
`selection` mapping from current/legacy/custom/service roles to opaque refs.
An unavailable default selection has an explicit unknown marker. The displayed
`inventory` uses the same combined summaries, while
`referenceInventory.collectorSelectedSourcesOnly` retains the local collector
summaries. Ordered collector rows and their statuses/reasons are unchanged.
Private output additionally retains exact selection metadata, original versus
generated references, parent edges, lossless base64 names, record digests and
config-reference edges. Config, prompt, account and service executable/PATH
contents are never included. Registry-policy/selection refusal has
`producer: null`; unsupported platforms refuse before any source or host reads.

For example, this manual preview includes the normal roots plus two finite
selections, without changing configuration or reading WORK:

```sh
looptender memory setup --all --preview --json --private \
  --setup-root /private/example/setups \
  --saved-service-state-dir /private/example/state
```

An explicit direct-only upgrade also binds a bounded, domain-separated selection
digest into its private `--expect` token: configuration home/default policy,
ordered root identities/paths/required flags, and ordered saved-service selection
and host metadata. Adding, removing, reordering or duplicating a selection changes
the token even if a failed source emitted no references. This binds selected
inputs; it does **not** prove producer roots or saved-service observations remain
unchanged through rename. Existing cooperative target/source and direct-scope
revalidation remains the final write check; generated observations are historical.
Generated rows can require a conservative target-disagreement refusal, never grant
new target eligibility or resident compatibility.

A composite result retains source failures and private provenance alongside the
collector report. Combined configuration coverage requires complete enumeration
and no unresolved selection. Invalid names have lossless opaque identities and
remain unavailable observations; they never become sanitized config paths.
Duplicate paths remain distinct, and both default filenames remain visible with
selection ambiguity. Saved-service parsing validates exact keys, types, framing
and declared identity from the same captured bytes. A saved declaration proves
neither service installation nor running state. No service manager is queried.

The producer and collector share a 12 MiB acquisition reservation. Directory
opens reserve 4096 application units and each single-entry directory read reserves
8192, including EOF/error attempts; service records retain their 64 KiB byte cap.
These are conservative application budgets, not physical I/O measurements or a
filesystem deadline. Complete private and public metadata are bounded to 1 MiB;
overflow refuses the whole result without truncation or eviction. Known entries
survive partial enumeration with unknown remaining membership. Exhausted budgets
and unsupported platforms prohibit further collector acquisition too.

Native private acquisition supports macOS/Linux. Windows and other platforms
return unavailable observations without producer or collector reads. Linked roots,
unreadable sources and missing required selections remain unavailable; absent
optional roots differ from unread membership. Other users/devices, arbitrary
custom directories, unselected service state directories, external schedulers and
resident readers remain unknown. This API reads no WORK, transcripts or controls,
changes no configuration or holds, and supplies no write/continuation authority.
Installed validation, recurring consumption and all-loop setup/upgrade acceptance
remain separate work. Resource availability stays independent of reference and
configuration coverage. The complete command envelope, including private
provenance and newline, must fit `--max-bytes` (default 256 KiB, maximum 1 MiB);
overflow withholds it whole. Explicit upgrade preflight checks that same enriched
envelope before staging or rename. No provenance is dropped to make it fit.
