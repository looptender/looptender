<a id="cached-per-loop-pr-observations-unreleased"></a>

# Cached per-loop PR observations

In v0.5.0.

`delivery` explicitly binds one PR to an **already initialized loop**, captures
one bounded structured GitHub observation on request, and shows the cached result
in CLI `status` or explicit single-loop `runs --delivery`. This is a partial source
implementation of FC1. It is independent
of [`pr-ready`](pr-ready.md): no readiness, merge permission, queue membership,
actual tested tree or task completion is inferred. No daemon, scheduler or notice
queries or acts on this cache. Explicit runs only reads it. The source panel UI
supports an explicit selected-loop read through its versioned local endpoint.
Per-lane binding remains unimplemented. Ordinary panel aggregate status reads
skip the optional delivery-cache reader; ordinary CLI status retains it.

```sh
looptender delivery track -c example.yaml --repo example-org/example-app --pr 42 --expected-revision 0
looptender delivery capture -c example.yaml --expected-revision 1 --json
looptender status -c example.yaml --json
looptender runs -c example.yaml --delivery --json
looptender delivery clear -c example.yaml --expected-revision 1
```

Use the current binding revision from status for each mutation. Track increments
that revision even for the same PR; clear increments it and leaves a tombstone.
Both invalidate pending and cached observations. Initial track requires expected
revision zero and a missing record. Missing at a nonzero expected revision,
corrupt/future records, contention and exhausted counters refuse. Clear is not
file deletion. External deletion of all evidence is outside the cooperating
revision guard; it is not an anti-deletion witness.

The existing configuration selector applies. There are no new YAML fields,
configuration edits, inferred repositories or setup/repair operations. The state
directory, regular `tick.lock` and `control.lock`, and a physically present valid
`control.json` must already exist. Track creates only `pr-delivery.json` there.
The diagnostic accepts ordinary paused, stopped, disabled or completed loops;
it does not change their controls. Unknown ownership, pending transfer,
supersession, mismatched BB target or changed configuration sources refuse.
A BB caller must match the existing claim; the supervision-only followed-owner
exception does not apply. Existing manual callers may use a claim without
becoming its owner. Caller stamps authenticate neither a person nor permission.

## What capture means

Capture invokes the existing `gh` executable with fixed read-only github.com
GraphQL/REST requests. It uses the same request construction and bounded transport
as `pr-ready`, but separate raw admission and single-pass orchestration. FC5's
original decoder, request order, evaluator and exit behavior are unchanged.
No repository operation, retry, pagination loop or second matching read occurs.

At most six calls share 30 seconds, capped by the caller context. Each response
is at most 256 KiB, depth 32 and 65,536 JSON tokens. The existing subprocess has
a one-second pipe wait delay. These are acquisition limits, not hard operating
system, remote-settlement or filesystem deadlines. No live GitHub acquisition
or authentication acceptance is established by fictional fixtures.

The projection retains independent PR/merge identity, checks, statuses, reviews,
threads and policy dimensions. A closed/conflicted PR without a potential merge
still supplies head observations. Missing merge identity never causes a request
against an older cached SHA. Queue requirement is separate from membership,
position and candidate identity, which remain `not_collected`. Commit statuses
are `present_unsupported`; complete empty inventories are not proof that no
checks are required. Unknown lifecycle values remain unknown. Check identity
precedes counting; contradictory status/conclusion/time values cannot count as
terminal success. Duplicate name/app attempts remain ambiguous without choosing
a timestamp winner. Latest structured review per author is an aggregate only;
COMMENTED reviews and general comments do not prove independent review acceptance.

Supported field duplicates and case aliases refuse raw admission, including
within supported nested objects. Required identities cannot be absent/null or
coerced numbers. Nullable running-check timestamps/conclusion and nullable review
decision/potential merge retain their distinctions. Unrelated upstream extension
values are excluded, still under the whole-response limits; this is not universal
unknown-field rejection. Raw prose, URLs, authors, policy parameters and API error
messages are not persisted. The cache retains aggregate review counts, bounded
check IDs/names/results, field-presence labels and queried identities; a saved
projection is diagnostic data, not proof of authenticated collection.

Exit zero from capture means the observation was saved with checked local
settlement, all planned endpoints admitted and complete unambiguous inventories,
**not passing CI**. Known failed
checks can exit zero. A saved partial/error observation exits one. Local or
uncertain settlement also exits one and may leave pending or committed evidence;
there is no automatic replay. Inspect status before deciding on any later explicit
command. A later explicit capture can reserve a new attempt after a valid pending
record; there is no permanent recovery lockout.

## Reservation, publication and cached status

Short transactions take the existing tick then control lock nonwaitingly, without
creating either. They compare the actual held file's `FileInfo` with pre-open and
current path identities, plus directory handle/path and canonical address. They
check the full `SourcesDigest` and `CheckSources`, including fallback/route source
bytes, paths and absence states, rather than only the primary-file hash.

Reservation atomically saves a pending attempt and moves the previous settled
observation to history. Checked release/close precedes every remote request; no
lock or directory descriptor is held during acquisition. Publication reacquires
the same fences and requires the exact reserved record, physical control bytes,
owner/caller, full sources, original directory identity and canonical address.
A newer capture, clear/rebind, owner/source change or migration prevents the old
response from publishing. Checks repeat immediately before staging/replacement.
No missing old directory or lock is recreated.

The private record uses file sync and same-filesystem atomic replacement, not
directory fsync, a multi-record transaction or a power-loss guarantee. Write,
chmod, sync, close, replacement and owned-temp cleanup failures refuse success;
lock-release/directory-close errors also refuse success even if publication may
have happened. Legacy lock acquisition cannot expose every failure-path cleanup
fact; such cleanup remains unverified. No cleanup scan, adoption or retry occurs.

Status takes no locks, queries or writes. It brackets full sources and directory
identity, physical control, and two complete bounded delivery reads; changed or
unavailable reads cannot produce latest-green attribution. It compares the whole
record, including attempt/pending/result state, rather than only binding revision.
Missing/corrupt control is unavailable, not an observed unowned loop. A delivery
error does not suppress independent status fields or change existing whole-status
exit policy. Untracked status creates nothing.

Each displayed observation keeps its capture finish, `single_read`, collection
outcomes, freshness and attribution. A matching local binding remains remotely
`uncompared`. Five minutes exactly is fresh by display policy; older is historical.
Future, backwards or out-of-range times are unknown. Supported timestamps span
years 2000–9999; instant comparisons avoid saturated duration arithmetic. Pending
or failed acquisition cannot restore an earlier successful capture as latest.
Both retained projections remain separately historical when appropriate.

Default status includes the explicit repo/PR and structured remote diagnostic
identities/results. Private source/address/control hashes, owner/caller identifiers
and ambient configuration content are excluded. There is no raw-cache dump flag.
Do not treat the cache as an authenticated receipt or its timestamps as a clock
attestation.

## Bounds and qualification limits

The owned cache rejects unknown fields/versions, duplicates, case aliases, missing
required fields, trailing values and invalid typed bounds. It is at most 256 KiB
including the final newline; at most two projections are each at most 96 KiB;
binding/stamp components are at most 8 KiB. Each head/merge inventory has at most
100 rows, reviews/threads at most 100, and effective rule classifications at most
100. Supported enumeration totals/general-comment totals are bounded at 1,000,000;
they do not assert complete coverage of a truncated inventory. Names/opaque IDs
are at most 256 UTF-8 bytes, codes at most 64, and SHAs/digests exact lowercase
40/64 hex. Invalid or oversized candidates refuse as a whole without trimming
history or changing completeness. Oversized settlement retains the reservation.

Identity checks rely on cooperating writers and a stable namespace during each
short transaction. They are point-in-time evidence, not protection against
hostile ancestor replacement, noncooperating lock substitution, hardlink/inode
ABA, arbitrary change-and-revert or later movement. Matching status reads are not
an atomic snapshot. Migration preserves cache/tombstone bytes but invalidates
old attribution until an explicit capture under the destination binding.

Local deterministic fixtures and Darwin native filesystem execution do not
qualify Linux/Windows native behavior, installed releases, real migration or live
GitHub permissions/data. Unsupported/error identity operations refuse. In
particular, compilation alone does not establish Windows directory-handle and
sharing behavior. FC1's wider consumer/live acceptance and FC5's existing gaps
remain open; there is no roadmap acceptance checkoff.

<a id="explicit-selected-loop-panel-read-unreleased"></a>

## Explicit selected-loop panel read

In v0.5.0.

Under “Checks and diagnostics”, the collapsed “Saved PR observation” section
contains no PR identifiers. With identifiers hidden it only asks you to show
them. Showing identifiers does not fetch a PR observation. “Read saved PR
observation” requests one local saved summary for the selected loop; it does not
contact GitHub, capture, track, clear, merge or act on the loop. The UI requires
the matching endpoint implementation; an older endpoint reports unsupported,
not an absent PR. This source slice is not installed/live acceptance.

The endpoint rechecks the selected registry binding and configuration sources
around the saved read. It admits one such request at a time per server and
returns busy rather than queuing another. Responses contain at most two capture
summaries and are limited to 256 KiB of encoded JSON; unsupported or oversized
summaries are refused whole. These read brackets do not make the saved evidence
an atomic or current remote observation.

PR, binding revision and attempt retain exact decimal strings. Counts,
completeness, failures, missing evidence, historical captures and unknown queue
membership remain separate; none is readiness or merge permission. Freshness
is labeled “Freshness when files were read” beside the exact source read time
and capture time. Later renders say “Read earlier; freshness shown at read”;
the browser never recalculates that classification using its clock.

Only an explicit click requests another observation. Aggregate refresh,
visibility changes and navigation never fetch it. Hiding identifiers, leaving
the selected loop, unavailable binding or session expiry clears retained data
and invalidates late replies. Abort requests do not prove local filesystem reads
have stopped. One ephemeral result is retained; nothing is stored in browser
storage or attached to runs, needs-you or AllClear. Failed/unsupported/oversized
summaries are rejected whole without rendering raw error details or identifiers.
