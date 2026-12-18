# Usage measurement and comparable savings

Status: source-only diagnostic slice. It was first stacked on the compact
lifecycle proposal, which is still a draft
([#855](https://github.com/looptender/looptender/pull/855)). An opt-in collector is
implemented below; no runtime installation or live control change is implied.
The Panel reads a bounded explicit `usage-evidence.json` export from each loop's
state directory during its existing status read. Missing evidence is unavailable.
The producer must publish an entire export atomically with private permissions.
Do not put private exports in the repository. The reader never follows source
labels as paths or URLs and never inspects transcript text.

See the complete [fictional export](../examples/usage-evidence.json) for the wire
format. It is sample data, not a collector or evidence of real savings.

## What this slice measures

The export declares version 1, exact loop name, UTC `from`/`to` (at most 31 days,
ending no later than the status read), an `evidence` label, `method` of
`observational` or `controlled-replay`, and `semantics` of
`cumulative-inclusive-v1`. The latter explicitly means input includes cached
input and output includes reasoning output. Exporters must establish those
provider semantics before using this format; other providers require a separate
normalization contract. Account percentages and API prices are not token counters.

`samples` contain opaque `stream` (one lane/provider session), `provider`, `model`,
`seq`, `at`, and `counters` (`input`, `cached`, `output`, `reasoning`; unknown values
are null or omitted). A stream cannot change provider/model. New sessions need
new stream identities. Identical stream/sequence records count once; conflicting
duplicates invalidate the export. Sort by sequence, require nondecreasing time,
and sum only consecutive nonnegative cumulative changes. First snapshots supply
baselines, not usage. A counter drop excludes the interval and invalidates complete
comparison coverage; it never becomes zero consumption. Uncached input is derived
only from compatible input/cached changes. Components are never summed twice.

The Panel shows observed intervals by ending UTC day, stream, provider and model,
with field-specific coverage. This is a trend of recorded intervals, not exact
midnight allocation or a complete accounting of all activity. Retention gaps,
missing snapshots outside the export and freshness beyond its displayed end time
remain unknown. The opt-in BB collector is described below. Existing
runner turn records remain separate because their semantics/coverage are different.

`actions` is optional. Omitted means unavailable; an explicit empty list means
zero supplied action records, not proof of zero global waste. Each action has
`id`, `original`, `kind` (`wake` or `retry`), `disposition` (`accepted` or
`suppressed_duplicate`) and `at` within the export period. A suppressed duplicate
must reference an accepted original of the same kind at an earlier/equal time.
Unique suppressed action identities are counted once. These supplied identity
records are evidence of avoided actions, not tokens; timer-withheld checks do not
qualify. The reader checks consistency, not independent authenticity.

## Savings estimate contract

Only `controlled-replay` exports can estimate token differences. Each `pairs`
entry names distinct `baseline` and `treatment` streams, a common `workload` and
`acceptance` version label, positive `baselineWork`/`treatmentWork` counts of useful
accepted work units, and true declarations for `qualityAccepted`,
`continuityAccepted`, `coverageComplete`, `cacheComparable`, `overheadIncluded`.
All pairs use the same provider/model, no stream is reused, and every included
field must cover every observed interval in both sides. A declaration cannot fix
an observed reset or missing field. Unknown quality or coverage leaves savings
unavailable. The Panel explicitly labels these declarations as author-attested;
it cannot validate task quality from counters.

For each component and pair, calculate baseline tokens per accepted work unit
minus treatment tokens per accepted work unit. Show the unweighted mean across
pairs, sample size, observed minimum/maximum and each baseline/workload/acceptance
reference. Negative differences remain visible. The range is descriptive, not a
confidence interval. One pair is an exploratory estimate, not a generalizable
saving. Preserve unsuccessful work, retries, compaction/handoff, measurement cost
and warmup within each side's counters; exclude neither merely to improve results.
Export authors must retain private provenance, exact trial periods, acceptance
results, cache conditions and the work-unit definition for review. Unmatched
workload, cache lifetime, input size or overhead invalidates comparability.

Raw token differences do not measure saved subscription quota or money. No API
price conversion or percentage claim is supplied. A causal claim needs replicated
controlled trials with equivalent work, quality and continuity and provider-specific
accounting evidence. The helper does not initiate those trials.

## Bounds and acceptance

One read is capped at 128 KiB, 512 snapshots, 16 streams, 32 daily stream rows,
128 action records and 8 comparison pairs, with at most 6 KiB of projected
details per loop (narrow the export period if exceeded). Invalid/oversized exports fail closed;
no raw input or filesystem path appears in the diagnostic. Rendering uses text
nodes and the existing responsive list layout. Report reads add no polling, model requests, account refreshes or runtime writes. Accounts acquisition remains a
separate implementation owned by its lane.

Open: installed acceptance of the bounded BB Codex collector; broader provider
normalization; automatic identity-based avoided-action instrumentation; provider and
lane coverage; collection cost accounting; independently reviewed matched trials;
subscription-specific attribution; installed/native acceptance. No conservation
roadmap item is closed by fictional fixtures or author declarations.

### Strict ingestion boundary

On macOS/Linux the actual open uses no-follow and nonblocking flags. Before any
read, descriptor metadata must identify the same regular file seen in the initial
path check and remain within the byte limit. A FIFO, symlink, different replacement
or oversized descriptor is refused. An ordinary concurrent atomic publication may
therefore produce an unavailable reading until the next existing refresh; it never
starts a retry loop. Byte limits do not promise a deadline for arbitrary stalled
filesystem I/O. Other platforms currently fail closed with unavailable evidence;
a native safe-reader implementation and acceptance remain open.

A bounded token pass checks exact JSON field names and rejects duplicate keys,
including escaped duplicates, unknown fields and case aliases at every nesting
level before typed decoding or estimate qualification. Labels are 1–80 ASCII
characters: start with a letter/digit, followed only by letters/digits, spaces,
periods, underscores or hyphens. Path separators, colons and URL forms are refused;
exporters must supply safe aliases for private source references.

## Automatic collection (opt-in)

Set `loop.usage_collection: true` only after installing matching reviewed CLI and
BB plugin builds. No installation is performed by this feature. The existing check
owns collection under its tick lock and BB ownership/configuration guards; no new
service, scheduler, Accounts polling or provider/model request is started. Stop,
pause, holds, dry runs, transfers and handoffs skip collection. Only the configured
primary BB thread is supported; lanes, fallbacks and other adapters are unavailable.
The configured BB CLI and its existing endpoint/environment select the device;
no accounts, credentials or other devices are discovered.

The plugin command `bb looptender usage-events <thread> <latest|after-seq>` reads
exact-thread metadata, requires the Codex provider (whose total input includes
cached input), and calls SDK `threads.events.list` with only
`thread/tokenUsage/updated`, a sequence cursor, and fixed limits. No CLI log or
timeline fallback is allowed. Other providers fail closed until their normalization
has been reviewed. Current thread metadata does not establish historical model or
account attribution; the export labels those unavailable. The source is BB's
normalized cumulative `total` fields, never `last`, context occupancy or API cost.
Provider session IDs become opaque hashes; paths, titles and raw errors are not
published. No accepted work, avoided actions or savings pairs are invented.

The first read takes only the latest snapshot as a baseline and skips history.
Subsequent reads take at most 32 events ascending from the durable cursor, once
per five minutes at most (the existing loop interval may be longer). One attempt
has a two-second command deadline plus at most 100 ms pipe cleanup, 32 KiB stdout,
one metadata read and one filtered page. No immediate retry/backlog draining occurs.
This optional work follows the recorded check and can add that bounded command
latency to it; stop is not cancelled or delayed by a separate background collector.
Arbitrary stalled filesystem I/O is not covered by the command deadline.

A single private 0600 atomic `usage-collection.json` stores cursor and rolling
export together. The attempt is flushed before querying, so failed queries and
restarts retain spacing. Failed commits replay only from the previous durable
cursor; counters are recomputed, never added to an independent accumulator. Damage
holds collection rather than rescanning. Exact configured thread, CLI, provider,
account or BB endpoint changes reset the baseline after spacing; source changes
cannot join old and new totals. An unseen replacement behind the same endpoint or
an event-sequence rewind cannot be identified automatically: coverage remains
unknown and the old cursor is never reset on a guessed empty result.

Retain at most 128 snapshots, 16 sessions and 24 hours. First snapshots, counter
resets, unknown fields and removed history are not counted as zero. Sequence gaps
are normal in a filtered event stream and cannot prove retention completeness.
Full pages are marked potentially backlogged; no extra query is made to prove an
empty tail. No exact midnight allocation is claimed. The Panel displays last
successful read, stale after ten minutes, latest outcome, request attempts, latest
read duration and returned bytes. Those are collection overhead measurements, not
saved tokens. A successful empty page confirms the query, not provider coverage.

When enabled, the Panel reads this automatic record; otherwise it reads the
imported export. Imported evidence is never overwritten. Both remain bounded,
nonblocking regular-file reads on macOS/Linux; other platforms are unavailable.
The Panel never invokes collection and remains readable while a writer holds the
tick lock. No verified subscription savings or automatic optimization policy is
claimed. Native Linux, installed BB integration and wider attribution remain open.


## Read-only consumer ranking

`looptender usage-rank --evidence export.json --collection-dir example-state`
prints JSON from at most eight explicitly supplied sources. Repeat either option;
no configuration, registry, provider, transcript or new collector is consulted.
Each export retains the existing 128 KiB/512-snapshot/16-stream validation and
projection bounds. Collection directories use the existing strict private-record
reader. macOS/Linux use the existing nonblocking, no-follow regular-file boundary;
other platforms report unavailable. No files are changed. File errors expose only
source indices, never paths or raw values. The output itself can contain supplied
loop/stream aliases: treat real reports as private artifacts.

Each row identifies its supplied loop, stream, provider, imported/automatic source,
declared period, first/last unique snapshot, metric and covered/possible intervals.
The shared Panel calculator deduplicates exact snapshots, rejects conflicting
snapshots/JSON keys and excludes resets. Partial observed counts are retained but
unranked; no measured interval means null, not zero. Total input plus output is
emitted only when both components cover every interval. Cached input and reasoning
are already included and never added again. Uncached input uses compatible deltas.
Repeated loop sources are all refused, rather than guessing overlap or merging
identities. There is no aggregate loop total across potentially overlapping streams.

Ranks compare recorded deltas only within identical provider, metric, declared
period and observed first/last timestamps. Full metric coverage and at least two
comparable streams are required. Unknown/unavailable provider attribution is
unranked. Equal counts share a competition rank. Different periods are separate
cohorts, never extrapolated to an hourly rate. Coverage counts describe supplied
intervals, not retention completeness: sequence gaps in filtered events cannot
prove missing usage, and matching endpoints cannot prove complete history.
The period end and optional last successful collection timestamp expose freshness;
they do not prove a live query or a current automatic source binding.

Provider labels in imported evidence remain author-attested. Automatic records
currently retain unavailable historical attribution; the command does not promote
current configuration to historical provider, model or account evidence. Model
and account attribution, complete lane coverage, accepted useful work, comparable
savings and subscription charges remain unavailable. This is a bounded diagnostic
projection, not a recommendation to change routes or proof of avoided consumption.
Fictional CLI/pure-function tests establish source behavior only. Wider provider
normalization, automatic lane discovery, installed/native acceptance and live
ranking/quality validation remain open; no roadmap live criterion is closed.

## Lane overhead attribution

`looptender usage-overhead --evidence lane-work.json` attributes recorded lane
tokens in one explicit lane work export; `--baseline a.json --candidate b.json`
compares two. It prints JSON and reads nothing else: no configuration, registry,
provider, assignment record, transcript or collector. The file boundary is the
one `usage-rank` uses (128 KiB, nonblocking, no-follow regular file); repeated
keys, case-insensitive aliases, unknown fields and trailing values are refused,
and errors never contain a path. It writes no file and sends nothing; its
output repeats the export's workload label, lane labels and assignment IDs, which must be
short labels (letters, digits, `_`, `.`, `-` and spaces), so no path appears in
it. Fictional examples are in
[`cmd/looptender/testdata/laneoverhead`](../../cmd/looptender/testdata/laneoverhead).

The export is written by the coordinator, version 1, with a workload label, a
declared period and at most 500 attempts. Each attempt names its assignment and
assignment revision, the lane that ran it, the lane the assignment record names
as owner of that revision (empty when none was recorded; every attempt of one
revision must carry the same value), an optional explicit
parallel declaration, a kind (`work`, `startup`, `review`, `handoff`), an
optional `retryOf` link to an earlier work attempt of the same revision, an outcome
(`accepted`, `rejected`, `failed`, `unknown`), start and end times, and input and
output token counters of at most 10^15 each. Missing counters are unknown, not zero; cached input and
reasoning are not accepted, so no subset is added twice. An invalid export is
refused whole.

To decide whether a revision was accepted when work started, consider only
other attempts on that assignment revision that ended at or before the start.
The last review to finish decides. If reviews share the latest end time and
their outcomes differ, the decision stays unknown until a later review resolves
it. If no review has finished, the first accepted work to finish decides.
Without either, there is no decision.

`retryOf` points to work listed earlier in the export, even if the attempts
overlap. A retry uses the linked attempt's recorded outcome unless it was
accepted, in which case the revision's decision at the retry's start applies.
Each attempt gets the first matching category below.

| Category | Structured evidence |
| --- | --- |
| lane startup, review, handoff | the attempt's kind |
| retry after a rejected or failed attempt | the linked work failed or was rejected, or it was accepted and the revision's decision was `rejected`, `failed` or absent |
| redundant retry of accepted work | the linked work was accepted and the revision was accepted when the retry started |
| unresolved: retry after an unknown outcome | the linked outcome was unknown, or the linked work was accepted and the revision's review decision was unknown, including conflicting reviews |
| repeated work after acceptance | the revision was accepted when the work started |
| declared parallel work | work the coordinator declared parallel |
| duplicate assignment | work by a lane other than the recorded owner |
| unresolved: ownership not recorded | no recorded owner and another lane worked the same revision without a parallel declaration |
| work | everything else |

The three repeated-or-misassigned categories are flagged; that marks evidence
for a coordinator, not work proven avoidable at a lower cost. Unresolved
categories are where the structured fields cannot tell duplication from useful
work, and stay unresolved.

For final acceptance the report applies the same rule to the assignment's
highest revision through the end of the export. Only an accepted decision
gives an acceptance source (review or work) and latency from the assignment's
first start to the deciding end time. Rejected, failed and unknown outcomes
are counted as recorded for work and reviews. A conflict adds no extra outcome.

Rework includes each `retry after a rejected or failed attempt`. Work also
counts as rework if a rejected or failed work attempt or review on a lower
revision of the same assignment ended at or before the work started. This
uses the individual recorded outcomes, even when reviews disagree. A review
still in progress when the work started cannot make that work count as rework.
Each qualifying attempt and its recorded tokens count once, even when both
rules apply.

A comparison reports a recorded token difference only when both exports are
valid, carry the same workload label and the same assignments, every
assignment accepted in the baseline is accepted in the candidate, and accepted
by review there when the baseline's acceptance was by review, the candidate
has no more rework and no more rejected, failed or unknown outcomes (an unknown
outcome is not a pass), and every attempt on both sides has counters. Latency
is reported beside the result but does not gate it. Otherwise its status is
`not comparable`, `useful work lost`, `quality regressed` or `incomplete token
coverage`, and no difference is given: fewer tokens with lost work is not an
improvement. A recorded difference is one supplied pair, not a measured
subscription saving.

Fictional pure-function and CLI tests establish source behaviour only. No
collector writes these exports yet: building one from assignment records and
per-lane usage, installed use and live comparisons of equivalent workloads remain
open.
