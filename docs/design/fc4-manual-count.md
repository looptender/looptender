# FC4 proposal for a manual collision count

For one saved loop on one explicitly selected enrolled device, how many
keys occur in at least two independent worktrees? Two migrations can share
a number even when [FC3](fc3-shared-paths-contract.md) reports zero shared
paths. This proposal adds one informational integer to that observation.
It grants no authority to scan, notify, schedule, message or change controls.

## Evidence and counting unit

Keep FC3's Darwin arm64 Apple Git 155 / Git 2.50.1 profile, verified
associations and explicit local ancestor per configured repository. Include
the primary and all open direct lanes. Use the same bracketed net tracked
changes from each base, including committed, staged and unstaged changes
and deletions. Untracked files and changes that cancel out contribute nothing.
A deletion can therefore contribute a key even if the file is gone.

On the selected device, reuse the complete `memberPaths` observation in
[runObservedOperation](../../internal/sharedpaths/operation_darwin.go)
before its closing checks. No second scan.

1. Partition by verified repository. Within each, collapse aliases of the
   same verified worktree, including aliases of the primary. Use the first
   invocation label as its private evaluator ID. Refuse ambiguous associations
   or inconsistent observations. A shared remote or commit proves no identity.
2. Check every raw changed path before matching or deduplication by the
   [evaluator](../../internal/sharedpaths/collision_keys.go). Require FC3
   validity and byte equality with successful `normalizeCollisionPath` output.
   A literal backslash is valid in a Darwin filename. `FindCollisions` converts
   it to a slash, so `m\07.sql` could become `m/07.sql`. Refuse the entire
   observation on any spelling change or invalid path, including controls
   and drive prefixes, even for paths no rule matches.
3. For each (repository, rule name, extracted key), collect the set of
   distinct worktrees with at least one matching path. Count the tuple once
   if the set has size two or more. Sum across repositories. Multiple paths
   in one worktree add no votes. Three claimants still contribute one.
   Identical paths in independent worktrees qualify. Keep every FC3 pair
   unchanged, including null counts for `same_worktree`.

## Owner decisions still open

Proposed storage is a private device-local rule list in the loop's captured
configuration. Review older strict readers, editing, export and diagnostics
before choosing storage. Require the same bounded, no-follow source snapshot
as the descriptor, with rule edits bound by the full sources digest and
token. Never accept inline rules or an independent unbound read.

Proposed access is an explicit owner request only, subject to a separate
decision on how to verify the caller and limit repeated queries. Changing
bases or comparing counts before and after a known edit can reveal whether
another worktree matches a guessed key. Even zero reveals information.
A saved reference, token or digest alone grants no access.

## Collect protocol

A proposed single `--collisions` flag requires explicit FC3 collect inputs
(record, host, describe token, sources, every ordered base and JSON).
Reject repeats and combinations with `--describe` or `--identifiers`.
Without opt-in, skip rule evaluation and preserve all v1 behavior, including
identifier choices, exits and the frozen [schema](../../testdata/fc3-contract/schema.json)
and vectors. Add no optional v1 fields. Describe, both validates, descriptor
token and membership stay v1.

For opted-in collect only, select separate strict schemas in
[Go](../../internal/sharedpaths/request.go) and
[TypeScript](../../integrations/bb-plugin-keepgoing/shared-paths-contract.ts).
Keep FC3 raw byte, numeric, duplicate-key, exact-field and relational checks.

| Object | Exact change from v1 |
| --- | --- |
| Collect request | Replace version with integer 2 and add required literal `collisions: true`. |
| Private collect success | Replace version with 2 and add required integer `collisionCount` in 0–8192. |
| Public success | Same change to the anonymous v1 success. Forbid `identifiers` even if empty. |
| Collect refusal | Only version 2, outcome `unavailable` and a fixed FC3 code. No partial data. |

Use FC3 tagged encoding and the unchanged `FC3-BINDING-v1` prefix plus NUL
for `requestDigest` over the entire sent request, including version, opt-in
and remaining budget. Applying only the request changes above to
[operations.json](../../testdata/fc3-contract/operations.json)'s `collectRequest`
must yield `c978d7b1a6381eb1b85c18ce0d98fa5a5c76a7ba9734d592f11e2f8132be3ae4`.
Check the expected version in both directions, then verify success digest,
attempt, token, sources, membership digest, bases, member count, pairs and
interval against FC3 constraints. Reject swapped responses, downgrade,
positive counts without an independent pair,
missing or unsolicited fields and malformed counts. Never retry as v1 or
supply zero for missing evidence.

No rule text, rule names, extracted keys, raw changed paths or collision
reports may leave the device. Keep intermediate results in memory only.
The private exchange retains FC3's required inputs and bindings, with no
additional identifiers. Keep rules out of arguments and plugin settings.
Never include quoted evaluator errors or Git diagnostics in responses.
Exclude all private inputs and diagnostics from logs and stderr.
Project public success by allowlist, excluding
private bindings, bases and digests.

## Admission and publication

Before Git, require 1–32 rules with unique names matching
`^[a-z0-9][a-z0-9_-]{0,63}$`. Use nonempty Go regular expressions up to
256 bytes and optional expansion templates up to 128 bytes. Apply evaluator
UTF-8 and control checks. Missing, empty or invalid rule sets refuse
(`unsupported_profile`) even though the evaluator alone accepts no rules.
Use the first match per rule and path. Expand a nonempty template, otherwise
take capture one if defined or the whole match if there are no captures.
Trim as in Go's `strings.TrimSpace`. Empty extraction contributes nothing.
Reject invalid UTF-8, controls or oversized keys. Keys and temporary lane IDs each fit 128 bytes.

Retain all FC3 limits, including 1–16 repositories, 200 listed children,
32 members, 496 pairs, 4096 bytes per path, 4096 paths per worktree and
16384 total. Before matching, multiply rule count by the sum of distinct
path counts over distinct worktrees across all repositories. Refuse above
16384 evaluations (`resource_limit`). Each collision consumes at least two
evaluations, hence at most 8192 collisions. Never truncate. Keep the 256 KiB
request, 1 KiB describe/validate and 128 KiB collect output ceilings.

Charge admission through final serialization to one 20 s monotonic caller
budget. Bound each BB query by 2 s and each Git call by 5 s, always within
remaining time. Pass only remaining budgets between devices. The evaluator
has no cancellation input. Require cancellation and time checks between
bounded rule/path batches and before publication. Withhold success on
expiry (including equality), cancellation, source, control, ownership or
association drift, or uncertain cleanup. Preserve FC3 failure precedence.
After device settlement, close the roster, recheck the saved reference and
validate the original token again. Check time after serialization before
returning bytes. The observation remains best effort, with no atomicity claim.

## Fictional acceptance cases

Assume the rule `^m/([0-9]+)_` and independent worktrees in one repository
unless specified. Each row is a separate observation.

| Evidence | Expected result |
| --- | --- |
| Primary changes `m/07_a`, lane changes `m/08_b` | Success 0 |
| Primary deletes `m/07_a`, lane adds tracked `m/07_b` | Success 1, exact pair count 0 |
| Primary and its alias alone change `m/07_a` | Success 0, pair count null |
| Three worktrees change `m/07_a`, one also changes `m/07_b` | Success 1 |
| One claimant per repository for 07 | Success 0 |
| Two claimants for 07 in each of two repositories | Success 2 |
| Two separately named rules each find 07 in both worktrees | Success 2 |
| Only empty extractions under a valid rule | Success 0 |
| Missing rules, duplicate name, invalid pattern or 129-byte extracted key | Refuse |
| Literal `m\07_a`, changed token, stale digest or v1 reply to v2 | Refuse |
| 32 rules × 512 paths with no matches | Success 0 |
| 32 rules × 513 paths, expired budget or unknown cleanup | Refuse |

Future Go and TypeScript fixtures should retain all v1 vectors unchanged,
exercise these cases through the connected caller and check exact output
fields and absence of private sentinel values on success and failure.

## Separate push evidence

This observation cannot establish a push or its order. The
[fleet](../fleet.md) cross-loop scope and the
[roadmap](../roadmap.md#fleet-coordination) warning on the second lane's
push require separate authority to observe pushes, compare loops and notify
a defined audience. Specify a trusted event source, repository and ref
binding to lanes, pushed commits and comparison bases, claim expiry and
withdrawal, duplicate and out-of-order events, force pushes, deletions and
one warning per new collision. Local edits, BB turn events and notification
delivery provide no such proof.
