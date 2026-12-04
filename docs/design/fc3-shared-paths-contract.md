# FC3 explicit shared-paths contract, version 1

This freezes the first connected implementation contract, not an implemented
collector or permission to scan a project. FC3 remains unchecked. One explicit
BB CLI invocation may obtain informational counts from the exact enrolled host
associated with an existing saved loop reference. No automatic capture, timer,
control, notice, cache, thread action, task ownership or merge authority follows.
Default output contains invocation labels and counts, not paths or identifiers.

Source baseline: `65a89238f6fd3feba0649ee3cb7187b07f6c3af8`.
The plugin public SDK is pinned to `@get-bb/plugin-sdk` **0.6.104**.
Native profile evidence is Darwin arm64, Apple Git 155 / Git 2.50.1;
primary sources are Git `v2.50.1` and Apple `Git-155/src/git`.
This document freezes the accepted host-v5 token and corrections, copied-index-v2,
closed config-v3 exact snapshot boundary, bounded attribute acquisition and its
closing deadline correction, helper refusal and standard linked-worktree
association. Their finite evidence is not integrated source/native acceptance.

Read [architecture](../architecture.md),
[coordination](../coordinating-lanes.md) and
[capability/lifecycle review](../testing.md) when implementing this contract.
The [roadmap](../roadmap.md) remains the acceptance inventory.

## Structural and semantic admission

[JSON schemas](../../testdata/fc3-contract/schema.json) define exact owned
objects. Select the named `$defs` for the operation; the schema document itself
is not a permissive entry point. Structural validity is necessary, not sufficient.
Raw byte admission, UTF-8 byte limits, physical association, state/source/owner
brackets and the cross-field rules below are mandatory. Schema `maxLength` is
an additional character ceiling, never a substitute for the byte ceiling.
There are no implementation defaults for missing fields, implicit schema versions
or catch-all additional properties. Version is the integer literal 1.

Before any typed parse, limit the complete input to 262144 bytes (256 KiB),
require strict UTF-8 without BOM, one complete JSON value and only JSON whitespace
outside it. Reject duplicate decoded object keys at every depth, including
escaped spellings; reject case aliases of recognized keys, unknown owned fields,
unpaired surrogates, missing/null required identity and noncanonical numeric
lexemes. Numeric lexemes are `0` or `[1-9][0-9]*`: no signs, fraction, exponent
or leading zero. Booleans are never integers. Decode integers exactly, with
upper bound 18446744073709551615 before applying narrower field limits. No
parse-through-JavaScript-Number rounding is permitted. Application quantities
in these schemas are safe integers; the generic tagged encoder still supports
all uint64 values. Reject depth above 16 (root depth 1), including unknown fields
before discarding them. Check bounds while acquiring/decoding, not after an
unbounded allocation. Null is legal only where explicitly specified.

Public SDK objects are already decoded typed observations. This contract
requires explicit field presence/type/identity checks there and allows unrelated
upstream extension fields; it does not certify raw REST duplicate-key rejection.
Do not weaken other collectors or add a general schema framework.

## Explicit consumer and operation routing

```
bb looptender shared-paths --describe --record record-example --host host_example --json
bb looptender shared-paths --record record-example --host host_example --describe-token <token> --sources <digest> --base 1:<oid> --json [--identifiers]
```

Flags are exact, nonrepeating except `--base`. No positional path/config/binary,
implicit record/name lookup or partial repository selection. Unknown/repeated
flags refuse. The configured program is resolved from existing plugin settings;
record/host must select exactly one saved setup/imported reference, not create
one. Configured BB primary identity remains explicit even during fallback.

Use typed methods `sharedPathsDescribe`, `sharedPathsValidate`,
`sharedPathsCollect`, explicitly targeting the admitted record's host. None is
retryable. The entire filesystem/Git operation executes there; no server-local
collection after an identity RPC. A host field echoed by a response is not
transport proof. No server opening of a remote config path.

The host's fixed command is exactly:

```
<configured-program> __shared-paths <describe|validate|collect> --request-stdin --json
```

There is no other argv and no shell. The mode selects the request/response schema;
it is not a caller-supplied executable or free operation string inside JSON.
Stdin is exactly one bounded JSON request followed by EOF. Stdout is exactly one
bounded response JSON plus optional terminal LF; stderr is bounded, private and
never forwarded as a public reason. Exit 0 is required even for a well-formed
unavailable response. A nonzero exit, extra output or parse failure invalidates
any success-shaped stdout. The wrapper calls the exact configured program once,
without alternate bare-name fallback. Preserve other command wrappers unchanged.
A direct hidden-command invocation is only a supplied-input diagnostic: it cannot
establish enrolled host/member provenance or return a host-authorized claim.

### Request/response definitions

All exact property lists and structural types are in `schema.json`:

| Operation | Request definition | Response definition | Maximum response bytes |
| --- | --- | --- | --- |
| describe | describeRequest | describeResponse | 1024 |
| validate | validateRequest | validateResponse | 1024 |
| collect | collectRequest | collectResponse | 131072 |

Describe request: `{version,attempt,record,executable,host,budgetMs}`.
Validate adds `selection`. Collect adds to validate exactly
`{describeToken,sources,bases,membership,membershipDigest}`.
Attempt is fresh per explicit invocation, ASCII `[A-Za-z0-9_-]{1,128}`;
all methods within that invocation use that attempt. It is not a retry key,
persistent ledger or authentication. Budget is integer 1..20000 milliseconds.
Host equals record.hostId; executable is the effective configured program string.
No supplied field independently grants filesystem access.

Describe loads the descriptor on the selected host, without Git collection,
and returns `{version,outcome,requestDigest,token,sources,repositories,selection}`.
Repositories here contain **only** `{index}`; no roots. It is an explicitly private
preparation result. Validate returns exactly
`{version,requestDigest,token,outcome}` on success. It recomputes the current host
descriptor but never adopts that token in the caller: compare against the fixed
caller-supplied expected token. Collect independently reloads/recomputes that
same expected token before acquisition, then closes its descriptor and all
source/owner/association brackets. Caller closing validate is a separate check.

Collect success contains exactly the fields of `collectAvailable`: attempt,
complete request/token/source/membership/base bindings, scope/consistency/coverage,
member count, all pairs, interval and version/outcome. No raw paths or IDs return
from the host. Matching echo fields alone do not prove the checks happened;
implementation review and source-connected tests must establish that.

Unavailable is always exactly `{version:1,outcome:"unavailable",code:<code>}`.
No token, counts, partial map, raw diagnostics or success payload accompanies it.
The caller emits only publicAvailable or unavailable. CLI exit is 0 for admitted
available/describe success, 1 for unavailable and 2 for CLI usage errors.
This CLI exit policy is distinct from the hidden protocol's exit policy.

## Token and digest bytes

The private token payload is exactly:
`{version,record,executable,host,config,sources,repositories,selection}`.
Config equals record.configPath; host equals record.hostId. Sources is the full
64 lowercase hex `Config.SourcesDigest`, binding all captured source paths/bytes,
not the primary-only digest. Roots are derived from that same host config,
ordered exactly as configured, 1..16 repositories; indices contiguous 1..N.
Selection equals the entire `[1,...,N]`, with no duplicate/reorder/subset.
Bases are **not** token fields: their exact ordered full coverage is bound by
the collect request digest. This first profile permits only 40 lowercase hex
locally available commit OIDs; each is an ancestor of the applicable member HEAD.
No inferred merge base, symbolic base/ref, fetch or lazy retrieval.

Record required fields: id,threadId,environmentId,projectId,hostId,project,
provider,configPath,loop. Each is a nonempty scalar string of at most4096 UTF-8
bytes. Optional fields only: publication,registryId,registryStateDir,startJson,
startJsonBin,followsStandard. Optional absence remains absence; null refuses.
startJson/followsStandard if present are literal true. Registry ID is `loop_`
plus32 lowercase hex. Publication is exactly either registered/cli_registry/id
or repair_needed/cli_registry without id, as defined by the schema. Other
optional strings and executable/root are nonempty, at most4096 bytes.
The whole tagged record must fit65536 bytes. Config path/project spelling and
host path validation still apply; a syntactically valid record need not be
collectable under the narrow native profile.

Define E recursively (all lengths/counts canonical unsigned decimal ASCII):

| Value | Bytes |
| --- | --- |
| null | `n` |
| false / true | `f` / `t` |
| uint64 | `i` + decimal + `;` |
| scalar string | `s` + UTF-8 byte length + `:` + exact UTF-8 bytes |
| array | `a` + count + `:` + E of each element in order |
| object | `o` + count + `:` + E(key),E(value), keys sorted by unsigned UTF-8 bytes |

No Unicode normalization. Encoded root depth <=16 and total tagged payload
<=262144 bytes. Hash is lowercase SHA256 of ASCII `FC3-BINDING-v1` + NUL + E(value).
The prefix is included in SHA256 but not `encodingHex` in the fixtures.
`framedHex` includes it. This same definition hashes the descriptor token,
complete operation request (`requestDigest`) and entire membership object
(`membershipDigest`). Hash the request exactly as sent, including its remaining
budget; no self-digest field is present in requests. Request digest excludes the
out-of-band mode, matching host-v5. Exact mode-specific schemas disallow cross-mode
responses. Describe/validate requests have different exact shapes.
A digest is equality binding, not authority, signature, executable-content hash
or attestation. A token is not durable revision/ownership or anti-deletion proof.

The [encoding vectors](../../testdata/fc3-contract/encoding-vectors.json) retain
the full v5 payload (all optional record fields), exact body bytes and digest
`59b3a714f01c8efb4e12dbeec8256c5754b12fb9f8d3e699544911eaf189265d`.
Its followsStandard field is intentionally preserved even though this first
collector profile refuses that configuration. Encoder admission is not scan
admission. Generic raw encoder-only maximum integers likewise are not valid
operation request roots.

## Generalized membership and pair invariants

Membership is exact `{members,excluded}`. Included member tuple:
`{label,role,threadId,parentThreadId,projectId,environmentId,hostId,path,status}`.
Status is normalized literal `open`, not a guessed runtime state. Establish it
from explicit known SDK lifecycle/archive/deletion and identity fields; idle or
error does not mean archived/complete. Missing/unknown fields refuse. All strings
are nonempty <=4096 UTF-8 bytes, labels L1..L32, role primary/child.

Include primary L1 first; it must exactly match the saved thread/environment/
project/host, with its actual observed nullable parent preserved. A configured
primary may itself be a child. Included children have exact primary parent and
same project and admitted host, sorted by unsigned UTF-8 thread ID bytes as
L2...Ln. IDs are unique. Each environment/path association is independently
re-resolved; apparent identical paths on another device never qualify.
There are 1..32 TOTAL included conversations (primary included), hence at most496
pairs. Zero members refuses, not an empty complete success.

Excluded tuple: `{threadId,parentThreadId,projectId,archivedAt,deletedAt}`.
Parent/project must match, timestamps explicitly present, each null or integer
0..9007199254740991, at least one non-null. No ID may be both included/excluded.
Excluded IDs sort by unsigned UTF-8 bytes. Included children + excluded <=200;
primary is not counted as a listed child. Excluded rows remain in the digest and
closing bracket even though not scanned. There is no inferred absent row.

Acquire hidden-inclusive parent-bound lists for both archived branches with
bounded supported pagination through a terminal empty page. No guessed cap,
short-page, count API or missing/error=>empty proof. Reject overflow, duplicate/
repeated pages, contradictory branch fields, unbound parents or incomplete
identity resolution. Reacquire the full list and all relevant identity/record/
executable associations after collection and compare exactly. Offset pagination
and matching brackets are not a transactional roster or protection against ABA.
If endpoint exhaustion cannot be established, return unavailable_membership.
SDK type declarations alone do not prove server paging behavior.

Each included member maps to exactly one configured repository by physical
association below. Zero/multiple associations refuse. Reuse each unique W once.
Distinct configured repository namespaces never intersect. Return every unordered
label pair once, in numeric label order `(L1,L2),(L1,L3),...,(Ln-1,Ln)`;
no extras, reversals, duplicates or omissions. memberCount exactly n. One member
has an empty pair array. Complete independent disjoint evidence permits zero.
For independently verified identical worktree identity return count:null and
relationship:same_worktree, never zero or an ordinary integer. String equality
of paths is not that identity proof. Independent pairs have integer0..4096 and
relationship:independent. Count cannot exceed either admitted member path-set
size. Response validation must check full relational coverage, not array size.

Scope is literal tracked_net_from_explicit_common_base. Untracked paths,
including ignored untracked files, gitlinks/submodule changes/interiors and
intermediate changes canceled back to base are excluded. A tracked path remains
eligible even when it matches an ignore pattern; ignore rules never remove a
tracked path from this net-tracked scope. Paths are exact UTF-8 bytes, repository-namespaced, no
normalization/case folding. Renames disabled yields old/new names. Counts are
informational path intersection, never semantic conflict or merge readiness.

`--identifiers` adds exactly one `{label,threadId,role}` per included member,
ordered identically, from this SAME frozen observation; otherwise the key is
absent, not null/empty. No second listing/title query, persistent map or role
inference. Public counts output removes attempt/digests/bases and raw IDs.
Describe's explicit private binding metadata is a separate output contract.

## Native acquisition and supported profile

First supported native boundary: Darwin with qualified `/usr/bin/git` Apple155 /
Git2.50.1; other platforms/Git builds refuse before collection. Unsupported
platform must refuse before file/process/scratch IO, not fall back. Pure
protocol parsing/validation is portable. No general Linux/Windows acceptance,
remote filesystem or hostile-namespace sandbox claim.

Support ordinary non-bare SHA1 files-ref repositories, DIRCv2 with valid checksum,
validated entries and understood TREE only, loose symbolic branch HEAD and bounded
ordinary loose branch ref. Reject packed-ref dependency, detached/nonstandard
refs, indexv3/v4/unknown extensions, split/shared/link, sparse/masked/unmerged,
shallow/partial/promisor/alternates/replacements, relocation/includes/worktreeConfig
and unknown config policy. Pack object storage is not packed-ref support.
Closed original Git config uses accepted practical core/user/remote/branch grammar,
not Python INI rules: only explicit core repositoryformatversion0/barefalse and
required filemode, known core boolean keys ignorecase/precomposeunicode/
logallrefupdates, inert user name/email and narrowly admitted remote/branch keys.
Every normalized duplicate key, control value, unknown/helper/conversion key
refuses. Implementation must port the exact accepted grammar, not this summary
as an open allowlist. Git parser runs only against exact owned snapshot bytes,
`--no-includes`, an identity-proven empty private git-dir/cwd and sanitized env.

Bound loop config via captured full-source inspection; physically present,
private/no-follow primary and fallback, no ambient standard-route selection.
Require readable initialized ownership/control and no unresolved migration/
transfer, with closing equality. Do not claim ownership, change holds or create
runtime locks/records. Reacquire bounded captures with identical explicit options;
ordinary unbounded Load/CheckSources is not bounded inspection freshness.

Derive only configured R and exact SDK-selected W. Permit standard main .git
directory or gitfile->A/commondir->C with exact backlink A/gitdir->W/.git, physical
C equality with configured R, true A/index and A/HEAD. W may be a sibling outside
R after this association; same URL/OID is insufficient. No enumeration of other
worktrees/projects. Fixed standard pointers may be relative/absolute; authenticate
components/parents/handles and bracket before/after, not just no-follow leaf.

Original Git config<=64KiB, pointer/HEAD/ref<=4KiB each, source index<=16MiB.
Before Git, bound original reads and source identities/digests, refuse unsafe
leaves/parents/locks and unknown formats; split/link refuses before shared-index
reads. Snapshot expected length/hash comes from ORIGINAL supplied bytes before
write; exact short-write loop, no-progress/error refusal, no-follow regular
readback<=expected+1 with exact bytes/identity, verify before parsing and in finally
after parser returns/errors. Every close/cleanup failure withholds success.

Scratch is fresh exclusively owned private storage OUTSIDE original W/A/C.
Copy true member index, retain source mtime via fd+readback and exact bytes.
Refresh remains ENABLED on the copy; no original index/stat/lock update. Every Git
command has scratch GIT_INDEX_FILE, empty identity-proven owned hooks, disabled
fsmonitor/untracked cache, no-ext-diff/no-textconv/no-renames, raw NUL/full OIDs,
ignore-submodules, no pager/maintenance/gc/network/lazy fetch/replacements and the
protected environment allowlist. These flags alone do not suppress clean/process
filters; config/attribute/helper admission is a prerequisite to content readers.

Metadata-only base ls-tree and bounded index metadata precede diff; refuse
.gitattributes in base/index fallback/info/worktree without reading attribute
content. Stream working-tree acquisition by descriptor, reject unexpected .git,
no symlink following or gitlink interiors. Bound admitted admin/gitlink exclusions,
not blanket name skips. Close original config/source/owner/pointer/HEAD/ref/index/
attribute/path observations around collection. Do not ship experiment whole-tree
fingerprints, unbounded directory walks or AST imports. Cooperative brackets are
not atomicity, universal ABA prevention or safety against noncooperating writers.

### Closed config parser grammar

Run `/usr/bin/git --no-pager --git-dir=<owned-empty-directory> config --file
<owned-bound-snapshot> --no-includes --null --list` with owned private cwd, never
original repository discovery. Output is at most1MiB; decode NUL rows, split on
FIRST newline only. Without newline value is implicit, not empty. Require final
NUL, strict UTF-8, at most256 entries, key<=512bytes/value<=4096bytes.
Reject duplicate Git-normalized keys even when values agree. Values cannot
contain C0 or DEL. Every admitted entry must match exactly one row:

| Key | Value |
| --- | --- |
| core.repositoryformatversion | explicit `0` |
| core.bare | explicit lowercase false/no/off/0/empty |
| core.filemode, core.logallrefupdates, core.ignorecase, core.precomposeunicode | implicit or ASCII case-insensitive true/yes/on/1/false/no/off/0/empty |
| user.name, user.email | explicit nonempty UTF-8 <=4096bytes |
| remote.NAME.url, remote.NAME.pushurl | explicit nonempty inert string <=4096bytes |
| remote.NAME.fetch | explicit `+?refs/heads/X:refs/remotes/NAME/Y`, X/Y nonempty with no ASCII space/colon (C0/DEL already forbidden) |
| branch.BRANCH.remote, branch.BRANCH.pushremote | explicit `.` or NAME |
| branch.BRANCH.merge | explicit prefix `refs/heads/`, no Unicode whitespace |

NAME is ASCII `[A-Za-z0-9][A-Za-z0-9_-]{0,63}`. BRANCH is ASCII
`[A-Za-z0-9][A-Za-z0-9_./-]{0,127}`. Required keys are
core.repositoryformatversion, core.bare, core.filemode. Git parser output supplies
normalized section/key spelling; preserve subsection bytes/case, do not globally
lowercase a remote/branch subsection. URL/ref metadata never grants network or ref
write authority. Repeated keys are refused, not merged as multivalue.
This is the accepted finite grammar, not general Git configuration support.

Protected collection environment is constructed, not inherited: PATH=/usr/bin:/bin,
LC_ALL=C, TZ=UTC, GIT_CONFIG_NOSYSTEM=1, GIT_CONFIG_SYSTEM=/dev/null,
GIT_CONFIG_GLOBAL=/dev/null, GIT_ATTR_NOSYSTEM=1, GIT_OPTIONAL_LOCKS=0,
GIT_NO_REPLACE_OBJECTS=1, GIT_NO_LAZY_FETCH=1, GIT_TERMINAL_PROMPT=0, and exact
owned GIT_INDEX_FILE for repository commands. No other inherited GIT_*, HOME,
XDG_CONFIG_HOME, author/committer/config injection is forwarded. `/dev/null`
is the fixed Darwin empty special file, not an arbitrary supplied path.
Every repository Git command has fixed --no-optional-locks plus command-local
`-c` settings: core.hooksPath=<owned-empty-hooks>, core.fsmonitor=false,
core.untrackedCache=false, core.attributesFile=/dev/null, diff.external=,
protocol.allow=never, diff.autoRefreshIndex=true, maintenance.auto=false, gc.auto=0.
Use explicit --git-dir=A and --work-tree=W. Metadata commands are restricted to
fixed local object/HEAD/base/ancestor and index/attribute inventory reads.
Content command is `diff --raw -z --no-abbrev --no-renames --no-ext-diff
--no-textconv --ignore-submodules=all <base> --`; repeat observation/HEAD equality
for the closing bracket. Parse exact NUL records, never patch output or stderr.
No generic caller argv, status, merge-tree, object/ref writes or network command.
Native source fixtures must assert complete argv/environment and source
preservation; this frozen profile is not a claim that arbitrary Git commands
are safe with those overrides.

## Budgets, publication and failure classification

Caller monotonic total20s begins before admission. BB queries each<=2s and remaining
caller budget, Git each<=5s and remaining host budget. Each method receives a
positive remaining budget; spawn/decode/admission time counts. Never compare
monotonic values across devices, reset the total per phase or let host success
time override caller expiry. Final caller check occurs AFTER complete bounded
serialization immediately before returning bytes. At equality refuse. Describe
and explicit collect are separate invocations; no automatic describe/adopt/retry.

Interval exact `{startedUnixMs,finishedUnixMs,elapsedMs}` is host observation
metadata: safe nonnegative integer milliseconds, finish>=start and elapsed<=budget
at completion. Duration uses monotonic time; Unix fields are informational only,
not used to establish elapsed, freshness or cross-host causality. A backwards
wall interval cannot satisfy this shape and withholds success. Millisecond display
is not a physical atomic snapshot. Final caller latency may exceed host interval.

Traversal max16384 entries, depth16,255bytes/name,1MiB total names and128 combined
nonoverlapping admitted admin/gitlink exclusions. Overflow may observe ONE extra
name without stat/open/retention; no eager whole-directory materialization.
Other caps:16 repositories,32 included conversations,200 listed children,
64 unique worktrees,4096 changed paths/worktree,16384 total changed paths,
4096bytes/path,1MiB Git/list stdout,64KiB show/stderr,16MiB source index,
64KiB tagged record,256KiB request/tagged payload,128KiB host/final collect output.
Reject overflows during acquisition/encoding, never trim or emit partial coverage.

Owned worker lifecycle uses bounded raw-byte pipes and the current child/process
group identity, no persisted PID or retry. Reap/settle and close before publishing
success. Cleanup deletes only identity-proven owned scratch entries; unexpected
entry/substitution, inspection/close/reap failure means no available result.
Filesystem IO may not be physically interruptible; timeout/transport cancellation
can leave settlement unknown. Never infer remote cleanup from a caller timeout,
wait indefinitely, kill unowned work, or claim a universal sandbox/atomic bracket.

| Code | Meaning |
| --- | --- |
| invalid_request | raw/schema/relational CLI-host protocol admission failed |
| unsupported_platform | native implementation unavailable before file/process IO |
| unsupported_git | exact native executable/build profile not supported |
| unsupported_profile | known unsupported layout/config/index/ref feature |
| unavailable_reference | saved selection/host/program/imported reference unavailable |
| unavailable_membership | incomplete/ambiguous/malformed roster or identity |
| unavailable_association | no unique verified configured-R/member-W association |
| unavailable_sources | bounded physical loop/Git source capture unavailable |
| unavailable_owner | missing/corrupt/unresolved ownership/control/transfer state |
| binding_changed | established identity/token/source/closing binding changed |
| unavailable_base | local commit/ancestry evidence unavailable |
| unavailable_index | unreadable/locked/corrupt index evidence |
| unavailable_attributes | attributes gate cannot establish supported absence |
| unsafe_path | detected unsafe path/type/component/substitution |
| resource_limit | any finite byte/count/depth/output bound exceeded |
| deadline | at/after monotonic admission/publication budget |
| cancelled | caller cancellation observed |
| process_failure | start/nonzero/malformed worker execution failure |
| cleanup_unknown | resource cleanup/closure/settlement could not be established |
| transport_unknown | disconnect/timeout/unknown host completion |
| internal_unknown | otherwise unclassified internal failure, no fallback |

These codes are fixed classifications, never stderr parsing or authority to retry.
Fail admission before IO. For simultaneous later failures, withhold success and
choose cleanup_unknown over cancellation/deadline; otherwise cancellation over
deadline, then the first observed stage failure, then internal_unknown. Caller
unknown transport is transport_unknown even if remote cleanup status is unknown.
Do not claim the selected reason proves all other operations did not happen.
No failure returns counts/map/token, including cleanup after successful collection.
A later explicit invocation is a new observation, not completion of an unknown one.

## Fixtures and source acceptance

- [Operations](../../testdata/fc3-contract/operations.json): generalized exact
  requests/responses and descriptor/membership/request digests.
- [Membership](../../testdata/fc3-contract/membership-vectors.json):0 refused,
  1 with0pairs,32 with496pairs and shared-worktree null. Shared identity is a
  fictional native precondition, not inferred just from the tuple's path.
- [Raw negatives](../../testdata/fc3-contract/raw-vectors.json): exact bytes
  retained as hex, including escaped duplicates and invalid UTF-8. Encoder-only
  integers do not admit arbitrary operation roots.
- [Schema cases](../../testdata/fc3-contract/schema-vectors.json): typed exact
  positives and rejection cases; lexical/byte/relational admission remains needed.

Go and TS implementations must consume these same fixtures, validate all relevant
layers and add connected production-path tests. Detect omission of closing
membership/token/source checks, server-local execution, inherited environment,
wrong true member index/HEAD, copied mtime, attribute source, cleanup and final
post-serialization deadline. Native tests use fictional owned repositories and
finite processes. Include a tracked path matching an ignore pattern and an
ignored untracked path: the former remains eligible, the latter is excluded.
Whole original fingerprints are TEST evidence only, never a
production walker. No install/live/other-platform claim from compilation or a
selected test name. Record capability/lifecycle docs, real execution versus skips,
remaining limitations and independent reviews before source acceptance.
