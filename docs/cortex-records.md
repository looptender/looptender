<a id="offline-cortex-records-unreleased"></a>

# Offline Cortex records

In v0.5.0. [Version 3 records](#version-3-the-import-provenance-kind) are unreleased.

`looptender cortex records` inspects optional JSON annotations in explicitly
selected Markdown files. It prints counts by default; `--private` reveals supplied
claims and sources, and `--format handoff --private` prints a read-only preview
retaining every record. Only [`cortex records append`](#append-a-feedback-record)
writes, one feedback record to one named file; nothing migrates memory. Plain Markdown remains
valid and is reported honestly as zero annotated records.

```sh
looptender cortex records --file /absolute/example/memory.md
looptender cortex records --file /absolute/example/memory.md --json
looptender cortex records --file /absolute/example/memory.md --file /absolute/example/history.md --format handoff --private
```

Supply the full reference set in one invocation. There is no directory scan,
project/slug discovery, config lookup, remote retrieval or source dereference.
Paths must be absolute, clean, `.md` paths without symlinks in any component.
On systems where `/tmp` is a symlink, name the resolved directory instead.
Input order determines display order and generated file aliases. macOS and Linux
have a no-follow reader; other platforms refuse file acquisition.

Default text, JSON and failures contain only counts and fixed codes. Raw IDs,
scopes, claims, source references, recorder names and timestamps appear only with
`--private`; selected filenames are replaced by `file-001.md` aliases even then.
Private summary is JSON, and private handoff is one JSON-quoted record per line;
`--json` wraps the handoff in a `preview` string. Invalid arguments produce a fixed
stderr code (usage exit); validated `--json` requests produce a fixed JSON failure
code. When one specific, already-validated record is at fault (a relation, scope,
supersession or feedback binding refusal), `--private` adds that record's ID:
`{"code":"stale_feedback_binding","recordId":"evaluation-1","field":"feedback.proposalBinding"}` with `--json`, or
`cortex records: stale_feedback_binding (field feedback.proposalBinding, record evaluation-1)` on stderr. Without
`--private` the ID is never printed; file-level refusals (bounds, fences,
malformed JSON) carry none. A refusal of one field (`invalid_field`,
`invalid_feedback`, `missing_verbatim_statement`, a feedback reference or
binding) names it in `field`, with or without `--private`: a schema path such
as `provenance.kind`, `fireOn.paths` or `feedback.coverage`, never a value or a
key from the input. `unknown_field` names at most the object it was found in. No raw parser or filesystem error is printed. Exit 0 means structural
validation completed, including zero records; exit 1 means input/output refusal;
usage errors use the CLI's usage exit code. Success does not establish correctness,
completeness of the selected corpus, or acceptance of any claim.

## Optional convention

A record starts with an exact column-zero line of three backticks followed by
`cortex-record`, and ends with an exact line of three backticks. LF and CRLF are
accepted. One JSON object per block; no trailing value or comment. Indented,
tilde, longer, or decorated Cortex opening fences refuse. Ordinary backtick and
tilde fences shield example text until their matching closing fence; an unclosed
ordinary fence is plain Markdown. This is a narrow line convention, not a full
CommonMark parser. Put live annotations outside lists, quotes and example fences.

```cortex-record
{
  "schemaVersion": 1,
  "id": "example-obligation",
  "kind": "lane_obligation",
  "scope": "example/project",
  "claim": "The lane finished implementation; native acceptance remains open.",
  "status": "unknown",
  "observedAt": "2026-01-01T00:00:00Z",
  "provenance": {
    "kind": "agent_claim",
    "sourceRef": "example-handoff"
  },
  "verification": {"kind": "lane_completed", "ref": "example-receipt"}
}
```

Required fields are shown above except `verification`, which is optional.
`observedAt` is a supplied RFC3339 timestamp, never a freshness or precedence test.
Version 1 remains unchanged apart from the optional `appliesTo` and `fireOn`; only the [version 2 feedback extension](#manual-feedback-workflow-unreleased-source) admits `feedback`. All field names are case-sensitive; unknown, duplicate and case-aliased keys,
wrong types, unsupported schemas and trailing JSON are refused.

| Field | Allowed values / optional fields |
| --- | --- |
| `kind` | `coordinator_identity`, `lane_obligation`, `work_artifact`, `control_note`, `person_decision`, `fact` |
| `status` | `active`, `superseded`, `resolved`, `unknown`, `conflict`, `needs_review` |
| `provenance.kind` | `agent_claim`, `recorded_person_statement`, `control_reference`, `artifact_receipt`; on [version 3](#version-3-the-import-provenance-kind) only, and always, `import` |
| `provenance` | Required opaque `sourceRef`; optional `recordedBy`, `verbatimStatement` |
| `verification.kind` | `none`, `supervisor_idle`, `supervisor_completed`, `lane_completed`, `transfer_receipt`, `merged_pr`, `control_snapshot`, `test_run`, `person_confirmation` |
| `verification` | Optional opaque `ref`; no hash field or comparison |
| `supersedes`, `conflictsWith` | Optional arrays of exact record IDs from this invocation |
| `appliesTo` | Optional nonempty array of other scopes the record also applies to: an exact scope, or a prefix pattern ending in `/*` ([packets](#cross-scope-records-appliesto)) |
| `fireOn` | Optional cue on `lane_obligation` and `person_decision` records: `wake`, `paths`, `commands`, and an optional `notBefore` time ([obligations that fire](cortex-obligations.md)) |

`person_decision` and `recorded_person_statement` require a nonempty
`verbatimStatement`. This is a recording convention, not authentication: any file
writer can supply it. `authorKind` and `authority` are unsupported fields;
`authoritative_control` is not an accepted provenance kind. Neither a formatted
person statement nor a control reference grants permission or proves runtime state.

IDs are unique across all selected files. IDs and scopes use ASCII letters,
digits and `._:/-`; reference targets must exist in the exact same scope. Self and
duplicate references, supersession cycles and a declared `superseded` record
without a successor are refused. Competing successors must explicitly conflict
with each other or validation refuses ambiguity. Conflicts are symmetric for
display, deduplicated, never resolved by timestamps or supersession. A `conflict`
status without named peers remains an unresolved claim with no invented source.
No semantic contradiction detection is performed.

An active `lane_obligation` with neither `fireOn` nor `appliesTo` is valid but
draws the warning `open_obligation_without_cue`: nothing puts it in front of an
agent. The summary counts warnings in `warningCounts`; `--private` output lists
them with record IDs. Write the work that triggers an obligation into its claim
([obligations that fire](cortex-obligations.md#write-the-obligation-so-it-can-fire)).

### Version 3: the `import` provenance kind

Status: read by unreleased source; nothing writes it yet.

A record with `schemaVersion: 3` has `provenance.kind` `import`: an agent wrote
it from its conversation and a person accepted it in a
[context import](cortex-import.md). The kind and the version go together: `import` on version 1 or 2, or
another kind on version 3, is refused as `invalid_field` at `provenance.kind`.
Everything else is as on version 1, and `feedback` is not accepted. The kind is
a supplied claim like the others: any file writer can set it, and it proves
neither the import nor the acceptance. Version 1 and 2 records are unchanged
and are not rewritten.

**Compatibility.** A build from before version 3, including v0.5.0, refuses the
record as `unsupported_schema`, and one such record makes it refuse every
record it reads with it:

| Reader in an older build | With one version 3 record in the memory directory |
| --- | --- |
| `cortex records`, `cortex due`, `cortex obligation`, `cortex dedupe` | Fails with the refusal code |
| `cortex index check` | Continues and reports `records_unread=true` |
| `cortex recall` | Still finds the text |
| Studio's due list | Says the memory store cannot be read |
| Studio's decisions, search and record count | **Leaves out every record in the project and shows no error** |

The file itself is not changed or lost. Because of the last row, do not write a
version 3 record into a live memory directory until every build that reads that
directory, on every device, reads version 3. `cortex import` still writes
version 1 for the same reason ([the order](cortex-import.md#provenance-of-accepted-records)).

## Trust and retention

Every record has `trustState: unverified_supplied_claim`,
`grantsPermission: false`; summaries have `runtimeAuthority: none`.
Supersession means only that a writer asserted a display relationship. All old
claims remain in private output. A superseded person-decision record additionally
retains `decisionPreserved` and a review reason; this does not authenticate its
origin or rank it above another source. Conflicts always remain visible even if
one side is also asserted superseded. Unknown obligations survive a different
record's completion.

Evidence labels remain supplied/unverified. Idle, supervisor-completed and
lane-completed explicitly mean `not_correctness_evidence`. Even `test_run`,
`merged_pr` and `person_confirmation` prove nothing here. Every `resolved` claim
gets an unverified-completion review reason. Counts of declared active/resolved
statuses may overlap counts of asserted supersession or conflict; they are not
counts of verified current work. No record changes a route, hold or approval.

## Bounds and limits

At most 32 explicit files, 2 MiB each, 16 MiB total, 4096 records, 32 KiB per block,
JSON nesting depth 6, and 32 references per list. The record bound is sized so a
realistic WORK file written one record per item validates whole; the byte bounds
cap parse cost. Exceeding it refuses with `record_bound_exceeded`, distinct from
`input_bound_exceeded` for the byte, block, nesting and reference bounds. IDs allow 64 bytes, scopes 128,
claims and verbatim statements 1024, source/evidence references 256, and recorder
names 128. Text must be UTF-8, with graphic characters; claims/statements can also
contain newline, carriage return and tab. Paths allow 4096 bytes and 64 components.
Every bound refuses the entire input; no partial record set escapes a failure.
Studio follows the same rule and
[says which records it left out and why](studio-api.md#records-that-could-not-be-read).

The native reader acquires each path component with descriptor-relative no-follow
opens, uses a nonblocking open, checks for a regular file before reading, reads
at most the byte limit plus one, and compares acquired size/mtime afterward.
It does not trust a prior path-only check. It does not authenticate file ownership,
prevent hard links or concurrent in-place edits, impose a filesystem I/O deadline,
or establish an atomic multi-file snapshot. Use trusted local files. Output is
built before publication; a failed output writer can still receive a prefix and
is never retried.

The five [fictional fixtures](../internal/cortexrecords/testdata) cover coordinator
supersession, a completed lane with an unfinished obligation, draft versus merged
PR, historical hold versus recorded runtime state, and conflicting sources.
They demonstrate mechanics only. Installed/live usage, native Linux execution,
agent consumption, correctness improvement and paired evaluation remain separate
acceptance gaps. This command is never invoked by supervision, prompt composition,
a daemon or the panel; it is not a retrieval engine or a second WORK ledger.

<a id="scope-packets-unreleased-source"></a>

## Scope packets

In v0.5.0.

```sh
looptender cortex records --file /private/example/decisions.md --private \
  --format packet --scope example/project --scope example/shared --max-bytes 262144
```

A packet is not the default way an agent gets memory; that is the index plus
[`cortex recall`](cortex-recall.md#default-delivery-the-index-plus-search).
Build a packet when you choose to, for example for a handoff.

This opt-in mode automatically retains **all** records whose supplied scope
exactly matches any requested scope, and every record whose
[`appliesTo`](#cross-scope-records-appliesto) matches a requested scope. It
validates the complete supplied file set with `Evaluate` first, including
omitted records. No implicit path-prefix inheritance, ranking, kind/status/timestamp filtering or winner selection occurs. All in-scope
conflicts and both directions of asserted supersession survive in original record
order, with every evaluated field and source reference. Existing cross-scope
relation refusal remains. Scope membership is not verified project applicability
or exception resolution. Plain Markdown outside records is not selected context.

A packet includes at most 256 records. This bounds the packet, not its input:
the complete supplied set (up to 4096 records) is still validated, and a request
that selects more than 256 records, counting those included through `appliesTo`, refuses with `record_bound_exceeded`
after complete input validation, with no packet content.

`--scope` repeats at most 256 times; requests must contain at least one distinct,
nonempty valid scope (the existing 128-byte identifier syntax), each present in
the validated set as a record's scope or as an exact `appliesTo` entry; a
pattern entry does not make an otherwise unknown scope known. CLI flag syntax and acquisition bounds (a 257th scope,
a scope over 128 bytes, or malformed integer syntax) return privacy-safe
`invalid_arguments`. After valid flag acquisition and complete input validation,
invalid/duplicate scope requests return `invalid_packet_scope`; unknown scopes
return `unknown_packet_scope`. Whole-input refusal can precede request validation.
`--scope` and `--max-bytes` are
accepted only with `--format packet` or `packet-compact`. Packet and handoff require `--private`;
legacy summary defaults and outputs remain unchanged. Invalid flags/errors never
print supplied values. The pure `cortexrecords.ScopePacket` API returns private
bytes and requires its caller to enforce this privacy boundary.

Text output has fixed framing followed by JSON-quoted fields; `--json` emits the
packet object alone. Both preserve field values, the included ID inventory,
requested scopes and unverified provenance.

Instead of a bare list of every omitted ID, a packet carries an `omittedOpen`
section: one entry per omitted record that is still an open obligation or
decision, so a reader can see what the packet leaves out. A record included
through `appliesTo` is not omitted. An entry is a
`lane_obligation` or `person_decision` whose declared status is `active`,
`unknown` or `needs_review` and that no record asserts it supersedes. Each
gives `id`, `kind`, `scope`, the claim's first line cut to 120 bytes on a UTF-8
boundary (`…` marks a cut), and `whyOmitted: scope_not_requested` (neither its scope nor its `appliesTo` matched). Resolved,
superseded and other kinds are not listed. The section is supplied, unverified
text in record order, never applicability; it is empty when nothing open is
omitted. It is private output like the rest of the packet.
Version 2 replaced version 1's list of every omitted ID with this section; the
binding domain changed with it. Version 1 was never released. Quoting is formatting, not protection
against a model following supplied instructions. No context is delivered to an
agent by this command.

Packet version 3 binds the exact ordered files (aliases and full original bytes,
including omitted records and prose) and ordered request (scopes, byte budget and
JSON choice). Binding is SHA-256 of Go `encoding/json.Marshal` on the ordered
struct `{domain,files,request}` with domain `cortex-scope-packet-v3`; files use
`MarkdownFile` fields `RelativePath` and `Content` (base64 bytes), and request uses
`scopes`, `maxBytes`, `json`. This is a versioned local encoding, not JCS. CLI
aliases remain `file-001.md` etc.; actual filenames are not emitted or bound by
the CLI. Changing file order, aliases, bytes or request changes the binding. It
proves neither authentication, freshness, complete corpus coverage nor reading.

The final emitted UTF-8 bytes, including framing, newline, inventory, binding and
provenance, must fit `--max-bytes`: default 256 KiB, allowed 1 byte through 4 MiB.
The default matches the existing manual memory brief budget; the maximum permits
larger bounded record sets without coupling output to the 16 MiB raw-input bound.
It is not a promise that every valid set fits, or a token/billing cap. Parsed but out-of-range
budgets return `invalid_packet_budget` after complete input validation; overflow returns
`packet_output_bound_exceeded` with no packet content. No clipping or partial API
result occurs. An output-writer failure may still expose a prefix; it returns
failure and is never retried. No new filesystem/discovery dependencies are added;
the existing Darwin/Linux reader and its snapshot/platform limits still apply.

<a id="compact-packets-packet-compact-unreleased-source"></a>

### Compact packets: `packet-compact`

In v0.5.0.

```sh
looptender cortex records --file /private/example/decisions.md --private \
  --format packet-compact --scope example/project --max-bytes 262144
```

Experimental and opt-in only: `--format packet-compact` is never a default.
Work on it [stopped on 2026-12-24](cortex-format-evaluation.md).
It writes the same packet as compact text: one line per record with short
field keys (CXL-P in the `.ctx` redesign, form `cxl-p/1`). Selection, validation, the
binding, the inventories and every refusal are the packet's own; only the
rendering differs. A fixed preamble states the trust boundary, the packet's
limitations and a one-paragraph legend. Then each record is one line,
`@id kind status` followed by short `key=value` fields (`t` observed, `p`
provenance, `src`, `by`, `ap` appliesTo, `via` requested scopes matched through
`appliesTo`, `sup`, `sby` asserted superseded by, `cw`, `cp` conflict peers,
`ev`/`evref` evidence, `fb` feedback), followed by the claim verbatim on `|`
lines and any recorded person statement on `v|` lines. `~ file` and `# scope`
lines are written only when the file or scope changes, the
`omittedOpen` section is one `- id kind scope | claim` line each, and `end`
closes the packet. Values that need it are Go-quoted. Evaluated fields that
follow from the record (presentation state, review reasons, evidence state)
are written only when they differ from that derivation.

It is lossless with respect to packet v3: `cortexrecords.DecodeCompactPacket`
turns compact text back into the exact bytes `ScopePacket` writes for the same
files and request, whenever `ScopePacket` would accept that request. The decoder
applies no budget, so it still returns v3 bytes when the compact form fits
`--max-bytes` but the v3 form would not, a case where `ScopePacket` refuses.
Decoding needs no files and so cannot check content against the binding: an
edit to a claim, source, evidence or state value decodes to a different packet
rather than refusing. Only truncation and structural or non-canonical edits
refuse. `CompactPacket` decodes its own output before returning and
refuses with `invalid_compact_packet` unless the result equals the packet, so a
value the form cannot carry (an unknown kind, a record that grants permission)
is a refusal, never a silent loss. The decoder refuses every truncated prefix,
a changed preamble or legend, an unknown or repeated field, a wrong record or
omission count, trailing lines and any spelling the renderer would not write
(reordered fields, needless quoting, fields equal to their derivation). `--max-bytes` bounds the compact bytes.
`packet-compact` requires `--private`, takes `--scope` and `--max-bytes` like
`packet`, and refuses `--json` (`packet --json` is the host-facing form).

No supersession chain is collapsed: superseded records stay in the packet, as
in v3. Its size has been compared with packet v3 only on fictional fixtures
with an approximate token count, not measured with a model, so this page makes
no saving claim. Pilot
caution: in the 2026-12-07 pilot (12 fictional sessions), in the omission case
the compact arm raised the left-out obligation in 1 of 2 sessions where packet
v3 raised it in 2 of 2; a pilot of this size is not a finding.

### Cross-scope records: `appliesTo`

An exact-scope packet trusted by a reader can leave out a record kept under a
sibling scope that governs the requested work, for example an operations
obligation about closing items in another scope. `omittedOpen` names such a
record; `appliesTo` brings it in. A record declares the other scopes it also
applies to:

```json
"scope": "example/ops",
"appliesTo": ["example/shelf-loads", "example/teams/*"]
```

Each entry is either an exact scope, in the scope identifier syntax, or a
prefix pattern ending in `/*`: `example/teams/*` matches `example/teams/a` and
`example/teams/a/b`, not `example/teams` or `example/teamsx`. A packet includes
the record when any entry matches any requested scope; the record keeps its own
scope and every field. The packet's `appliedAcross` section lists each record
included this way, in record order, with `id`, its own `scope` and the
`matchedScopes` it matched, in request order. A record whose own scope is
requested is not listed there. Records included through `appliesTo` count toward
the 256-record packet bound.

Validation refuses the whole input with `invalid_field` when `appliesTo` is
present but not an array of strings, empty, has a duplicate entry, names the
record's own scope, or has an entry that is neither a valid scope nor
`<prefix>/*` with a nonempty valid prefix (so `*`, `/*`, `example*`,
`example/**` and `example/*/x` refuse); an entry over 128 bytes refuses too.
More than 32 entries refuse with `input_bound_exceeded`, like other lists.
The field is accepted on version 1 and version 2 records without a record
schema change: every record valid before stays valid with the same meaning and
encoding, and an older build refuses the new key with `unknown_field` rather
than ignoring it. Relations (`supersedes`, `conflictsWith`) keep their exact
same-scope rule; `appliesTo` does not widen them.

Version 3 added `appliedAcross` and `appliesTo` selection; because the same
files and request can select different records than in version 2, the binding
domain changed with it. Version 2 was never released. Like scope, `appliesTo` is
a supplied claim: it is not verified applicability and grants no authority.

This is scope-conditioned packet preparation, not autonomous semantic relevance,
a retrieval engine, authority attestation or demonstrated coding improvement.
Installed/live consumption and paired task evaluation remain unverified.

<a id="manual-feedback-workflow-unreleased-source"></a>

## Manual feedback workflow

In v0.5.0.

`cortex records --format feedback --private` validates and shows a connected
observation → proposal → evaluation → disposition, using the same selected
Markdown records and reader. It returns the full private result as JSON, including
all records and derived `feedback` rows; `--json` is optional in this mode.
Default summary remains counts-only. There is **no new store**: a person or
agent writes the records, with [`cortex records append`](#append-a-feedback-record)
or by hand, runs the command, performs the bounded comparison separately, and
records its evidence and review.

This is a reviewable feedback foundation, not an autonomous learning system or
an established improvement in memory quality. Nothing changes model weights,
reads transcripts, calls models, schedules evaluations, selects a winning claim,
or edits canonical decisions. Accepted means **recorded reviewer acceptance**,
not authenticated approval, verified effectiveness or permission. A later change
to canonical guidance remains an explicit separately reviewed action.

Version 1 continues to reject `feedback`. Version 2 requires exactly one typed
`feedback` object in addition to the existing envelope fields and enum meanings.
No v1 records are rewritten. Summary `schemaVersion: 1` still identifies the
unchanged summary shape, not the versions of individual records. Full private
result consumers must inspect each record's version; v2 feedback
and derived rows are additional private output. Packets and handoff preserve raw
feedback fields on each record but omit the derived feedback rows. Old readers
refuse v2 rather than dropping it.
All modes validate the complete supplied graph and every receipt binding before
output, including summary, handoff and scope packet. A stale receipt refuses the
whole input with `stale_feedback_binding`; no partial or accepted result escapes.

The stage determines the **exact required** feedback keys; other keys refuse:

| Stage | Required keys besides `stage` |
| --- | --- |
| `observation` | None. Envelope `claim` records the observed failure; `provenance.sourceRef` identifies supplied evidence. |
| `proposal` | `observationId`, `sourceIds`, `change`, `acceptance`. Name the bounded change and predeclared comparison criteria. |
| `evaluation` | `proposalId`, `proposalBinding`, `coverage`, `outcome`, `baseline`, `candidate`. Also require envelope `verification.kind: test_run` and a nonempty `verification.ref`. |
| `disposition` | `evaluationId`, `evaluationBinding`, `outcome`. Envelope claim/provenance record the reviewer's reasoning/source. |

`sourceIds` contains 1–32 distinct IDs of non-feedback records. All typed edges
must exist in the invocation, have the exact same scope and the expected stage;
self, duplicate, cross-scope and feedback-as-source references refuse. Source
records may carry existing conflicts/supersession; neither is silently discarded.
Text fields use the existing 1024-byte claim bound and graphic/multiline rules;
IDs retain the 64-byte syntax. The existing file, block, record, nesting and
reference bounds apply. Unknown/duplicate/case-aliased keys, wrong types, empty
required text and incomplete outcomes refuse. References are never dereferenced.

Evaluation `coverage` is `full` or `partial`, and `outcome` is `pass`, `fail` or
`inconclusive`. Partial permits only inconclusive. “Full” is a supplied claim
about the proposal's predeclared comparison; the validator checks its structure,
not execution, grading or completeness. Baseline/candidate text and the opaque
run reference preserve the comparison and its limits without inventing scores.
A disposition is `accepted` or `rejected`; accepted requires its referenced
receipt to be full/pass. Rejection can reference any valid evaluation.

### Deterministic feedback status

Every evaluation and disposition remains a separate record. A proposal's status
uses **all** supplied evaluations and dispositions referencing it, even if one
is asserted superseded. No timestamp breaks a tie or selects a winner.

| Supplied state | Proposal status |
| --- | --- |
| No disposition, including full/pass or full/fail evaluation alone | `proposed` |
| Consistent accepted dispositions, each bound to full/pass, with no uncertainty below | `accepted` |
| Consistent rejected dispositions with no uncertainty below | `rejected` |
| Any partial/inconclusive evaluation; both pass and fail receipts; both accepted and rejected dispositions; or a declared conflict on proposal, observation, selected source, evaluation or disposition | `inconclusive` (takes precedence) |

Declared conflict means `status: conflict` or either direction of `conflictsWith`;
semantic contradictions in prose are not detected. Evaluation/disposition rows
show their proposal's aggregate status, while their own outcome remains visible
in their record. Observation rows are `untested` without a proposal, `proposed`
with one, or `inconclusive` if themselves declared conflicting; they never imply
that all proposals from that observation were accepted.

Repeat inspection is deterministic and writes nothing. Duplicate IDs within an
invocation refuse, even for identical bytes. Use new IDs and retain old snapshots
for revised sources/proposals and new attempts/reviews. This is a convention:
the read-only validator provides no cross-invocation immutable identity, durable
deduplication or proof that the caller supplied all prior receipts. To revise a
failed proposal, preserve the old source/proposal/receipt and add new IDs; editing
its dependencies in place invalidates its existing receipts. Do not delete adverse
receipts to manufacture acceptance.

### Normalized revision binding, not file or corpus assurance

Only explicitly selected **normalized records** are bound. The digest does not
cover Markdown prose, file location, omitted records, referenced artifact bytes,
complete corpus coverage, authenticity, freshness, reading or application.
It cannot prove that `verification.ref` exists or that a test passed. A caller
could omit a contrary record; the command cannot discover that omission.

Binding is lowercase `sha256:` plus the hexadecimal SHA-256 of Go
`encoding/json.Marshal` on the ordered struct `{domain,records}`:

- Proposal domain: `cortex-feedback-proposal-v1`; records are the proposal,
  its observation, then source records in the exact `sourceIds` order.
- Evaluation domain: `cortex-feedback-evaluation-v1`; records contain the single
  complete evaluation, including its pinned proposal binding. A disposition must
  copy this evaluation digest. Observation/disposition rows have no binding.

Each normalized `Record` uses field order `schemaVersion,id,kind,scope,appliesTo,claim,
status,observedAt,provenance,supersedes,conflictsWith,verification,feedback`.
Provenance order is `kind,sourceRef,recordedBy,verbatimStatement`; verification
order is `kind,ref`. Feedback order is `stage,observationId,sourceIds,change,
acceptance,proposalId,proposalBinding,coverage,outcome,baseline,candidate,
evaluationId,evaluationBinding`. Optional empty strings/arrays and nil optional
objects are omitted exactly as declared by the Go types. Required envelope and
stage fields are never omitted. Times parse as RFC3339 and normalize to UTC with
Go's `time.Time` JSON encoding. JSON whitespace/key order and equivalent timezone
spellings therefore do not change the revision; array order and every normalized
semantic field do. Go JSON string escaping, including HTML escaping, is part of
this local versioned encoding; this is not JCS or a cross-language codec claim.

The [fictional fixture](../internal/cortexrecords/testdata/feedback.md) freezes
proposal digest `sha256:7701b5f19d02683847271ba9ed9c127af5ccea72b7c0facc44733c8635d5cafe`
and evaluation digest `sha256:ea64cc056ea4a225bf37cf14aa4a0e111c4c3bc1266af06b55030ca79732be8d`.
Tests pin these values; changing the encoding requires a new domain/version.
Appending a receipt to the same file does not change its dependencies' digests,
avoiding a whole-file self-reference.

### Append a feedback record

`cortex records append` adds the next feedback record to one named file, so a
caller does not compute bindings or concatenate blocks by hand:

```sh
looptender cortex records append --file /private/example/feedback.md \
  --context /private/example/memory.md --record /private/example/next.json
```

- `--file` is the file the record goes into. `--context` (repeatable) names other
  files whose records the set needs, such as the sources of a proposal; they are
  read and validated, never written. The same path rules and native no-follow
  reader as the read command apply, and `--record` is an absolute `.json` path of
  at most 32 KiB holding one record object.
- The record must be schema version 2 with a feedback stage. An evaluation may
  leave out `feedback.proposalBinding` and a disposition `feedback.evaluationBinding`:
  the command fills each from the current revision of the record it names. A
  binding the caller supplies is kept, so a stale one refuses.
- **Order.** The record it follows must already be in the set: an observation
  for a proposal, a proposal for an evaluation, an evaluation for a disposition,
  and each `sourceIds` entry as a non-feedback record. A missing one refuses with
  `dangling_reference`; one of the wrong stage, or a feedback record named as a
  source, refuses with `feedback_stage_out_of_order`. A reused ID refuses with
  `duplicate_record_id`, and a plain (version 1) record with `invalid_feedback`.
- **Whole-set validation, before and after.** The existing set must validate
  first; a stale receipt already in it refuses the append. The new block is the
  normalized record (field order as above), appended after the file's existing
  bytes, and the whole set is validated again with it. A block the reader would
  not see, for example after an unclosed example fence, refuses with
  `append_not_recognized`. Every refusal leaves the file unchanged.
- **Atomic replacement under a lock.** The opened target is locked with an
  exclusive advisory lock (`flock`) without waiting: if another writer holds it,
  the command refuses with `file_locked`, writes nothing and can simply be run
  again, since it reads the file afresh. A file system that cannot lock refuses
  with `file_lock_unavailable`. Holding the lock, the command checks that the
  name still refers to the file it opened, re-reads it and compares it with the
  bytes that were validated (`file_changed` if either differs), writes the new
  content to a new file in the same folder, syncs it, gives it the target's
  permissions and renames it over the target, then syncs the folder
  (`file_sync_unconfirmed` if that last sync fails; the new file is then in
  place). The lock is released after the rename. A reader sees the old file or
  the new one, never a prefix. Two appends racing on one file therefore both
  land, or one is refused; neither exits 0 with its record lost. The lock is
  advisory: an editor or script that does not take it is caught only if it
  changes the file before the comparison, so other writers should still go
  through this command.
  Other platforms than macOS and Linux refuse.
- Default output is `appended feedback record stage=<stage>`; `--private` adds the
  record ID, its derived status and its binding, and `--json` prints the same as
  one object. Refusals follow the read command's privacy rules.

The command checks structure and bindings only. It does not run a comparison,
check that `verification.ref` exists, choose a disposition or apply anything.

### Feedback queue

`--format queue` lists what each open item needs next. Without `--private` it
prints counts only; with it, one JSON row per item (`id`, `stage`,
`observationId` for proposals, derived `status` and `next`):

| Item | `next` |
| --- | --- |
| Observation with no open or accepted proposal (none yet, or all rejected) | `proposal` |
| Proposal with no evaluation | `evaluation` |
| Proposal with consistent evaluations and no disposition | `disposition` |
| Proposal or observation whose derived status is `inconclusive` | `reconcile` |

An accepted or rejected proposal, an observation with an accepted proposal, and
any record declared `resolved` or `superseded` or asserted superseded are not
listed. An observation with an open proposal is represented by that proposal's
row. Observations come first, then proposals, each in input order. The queue
reads the same validated set as `--format feedback`, and the same refusals apply.
Accepted proposals still need the separate application check in the workflow;
read them from `--format feedback`, and use [`revise`](#revise-notes-after-an-accepted-disposition)
to find the notes that still state what they superseded.

### Revise notes after an accepted disposition

`cortex records revise` finds memory notes that still state a fact an accepted
proposal superseded, and proposes a supersession note after each, as a diff:

```sh
looptender cortex records revise --file /private/example/feedback.md \
  --file /private/example/memory.md --memory-dir /private/example/memory --private
```

- **What counts as superseded.** For each proposal whose derived status is
  `accepted`, each record in its `sourceIds` that carries `supersedes` names the
  old record it replaces. This is the supersession of the
  [reference contract](design/cortex-reference-contract.md#supersession):
  the successor replaces the old claim, and the old one stays as history. So
  that a coordinator's accepted change reaches the notes, write the new fact as
  the proposal's source record with `supersedes` naming a record of the old
  fact. An accepted proposal with no such edge is reported as
  `no_superseded_record`, and a record an earlier accepted proposal already
  covers as `already_planned`. A successor that is itself superseded
  (`successor_superseded`), an old record with more than one successor
  (`multiple_successors`), or a declared conflict on either
  (`declared_conflict`) is skipped, not resolved. Two successors must declare
  a conflict with each other, which already makes a proposal selecting either
  `inconclusive`, so `multiple_successors` is a guard rather than an expected
  outcome. Superseding a
  `person_decision` is proposed and flagged
  `asserted_supersession_of_person_decision` for review.
- **What is matched.** The wording to look for is each quoted span (`"…"`,
  `“…”` or a backtick span) of at least six characters in the old record's
  claim, or the whole claim when it quotes nothing. Quote the stale words as
  the notes say them. Matching is case-insensitive, collapses whitespace,
  ignores `*` and backticks and treats dash variants alike; it does not detect
  paraphrase. Each paragraph, heading or list item is matched as a whole, so a
  line break inside the phrase still matches. Front matter and fenced blocks,
  including `cortex-record` blocks, are never matched.
- **Which notes.** The top-level `.md` files of `--memory-dir`, plus any note
  the old record's `provenance.sourceRef` names (an absolute path inside the
  directory or a relative `.md` path; a `#anchor` is ignored). A named path
  that leaves the directory or has any component starting with `.` is ignored. A match in such
  a named note is reported `via: source_ref`, any other `via: scan`. Hidden
  entries, symbolic links, non-`.md` files and the `--file` records files are
  skipped; a named note that does not exist is left out. A named note behind a
  symbolic link (the note itself or a directory on its path) is refused by the
  no-follow reader and so refuses the run. More than 512 notes or
  32 MiB, or a note the no-follow reader refuses, refuses the run rather than
  planning for part of the directory.
- **What is proposed.** An addition only: after the matching paragraph, a
  blockquote `Superseded <date> by Cortex record <successor> (disposition
  <id>): <successor claim>` and a marker comment
  `<!-- cortex-revision old=<old> new=<successor> -->`, indented under a list
  item. The date is the disposition's `observedAt` in UTC. The old wording is
  never deleted or rewritten; an edit of the prose stays a person's change. A
  paragraph already followed by the marker for the same pair counts as
  `already_noted`, so a second run after applying proposes nothing.
- **Output.** Without `--private`, counts only: proposed revisions, notes,
  already noted, unmatched old records, skips, accepted proposals and
  superseded records. `--private` adds the plan digest, unmatched and skipped
  IDs, review flags and the unified diff; `--json` prints the same as one object.
- **Writing.** Nothing is written unless `--apply` is given together with
  `--plan <digest>` from a private dry run. The digest covers a version line,
  each revised note's path and the SHA-256 of its whole current content, and
  the diff. The plan is rebuilt and must have the same digest (`plan_changed`
  otherwise), so a note changed anywhere since the reviewed dry run, not only
  near the proposed lines, is refused, and only the reviewed diff is written.
  Each note is replaced as an [append](#append-a-feedback-record) replaces its
  file: under the same exclusive advisory lock taken without waiting, then
  re-read and compared, written to a synced temporary file and renamed. The
  lock covers one note at a time, not the whole plan, and an editor that does
  not take it is caught only if it changes the note before the comparison.
  Notes are written in order; if one fails, the error says how many were
  already revised, as `<code> after notes=<n>`. Running the dry run again then
  shows those notes as already noted.
- **Refusals.** Each is a fixed code on standard error (or a `code` field with
  `--json`, except the apply errors): `invalid_arguments` (exit 2);
  `invalid_file_selection`, `file_read_refused`, `input_bound_exceeded`,
  `record_input_refused` and the record reader's codes, such as
  `stale_feedback_binding`, for the `--file` records; `memory_dir_unavailable`
  and `note_read_refused` for the notes; `plan_changed` when `--plan` does not
  match. While writing: `file_locked` (another writer holds the note; nothing
  is written to it, and the command can be run again), `file_lock_unavailable`
  (the file system cannot lock), `file_changed`, `file_write_refused` and
  `file_sync_unconfirmed` (the note was renamed into place but the folder sync
  failed).

The command reads only the supplied records and notes. It does not decide that
a fact is stale, find a note that states it in other words, run a comparison or
choose a disposition, and an accepted disposition grants no permission to apply
the plan; whoever runs `--apply` decides that.

### Fictional sequential walkthrough

From the source checkout, build a temporary CLI without installing it, then
append the fictional fixture's records one stage at a time. The fixture's
evaluation and disposition already carry their bindings; the script leaves them
out so the command fills them, and they come back equal to the frozen digests.
In real use, perform the specified comparison before recording a result; this
demonstration records fictional evidence only.

```sh
feedback_demo=$(mktemp -d)
export FEEDBACK_DEMO="$feedback_demo"
go build -o "$FEEDBACK_DEMO/looptender" ./cmd/looptender
```

```python
import json, os, pathlib, re, subprocess

root = pathlib.Path(os.environ["FEEDBACK_DEMO"]).resolve()
cli = str(root / "looptender")
path = root / "feedback.md"
fixture = pathlib.Path("internal/cortexrecords/testdata/feedback.md").read_text()
source, *stages = [
    json.loads(s) for s in re.findall(r"```cortex-record\n(.*?)\n```", fixture, re.S)
]
path.write_text("```cortex-record\n" + json.dumps(source) + "\n```\n")
path.chmod(0o600)
for record in stages:
    record["feedback"].pop("proposalBinding", None)
    record["feedback"].pop("evaluationBinding", None)
    (root / "next.json").write_text(json.dumps(record))
    print(subprocess.check_output([cli, "cortex", "records", "append", "--file", str(path),
                                   "--record", str(root / "next.json"), "--private"], text=True), end="")
print(subprocess.check_output([cli, "cortex", "records", "--file", str(path),
                               "--format", "queue"], text=True), end="")
```

The four appends report `untested`, `proposed`, `proposed` and `accepted`, and
the queue is empty.

Change the source claim afterward while retaining the receipts: every inspection
mode refuses the stale binding. To record partial results, use `coverage: partial`
and `outcome: inconclusive`, and do not append an accepted disposition.

The unreleased [coordinator feedback workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md)
connects explicit review to an already-authorized bounded local comparison and
its revision decision. It supports existing prose WORK through agent review;
typed WORK is optional. Complete relevant history and exclusive ownership are
required; this convention is not transactional reservation or automatic dedup.
[Fictional executable checks](../tools/cortex-feedback-workflow/README.md) exercise
the real CLI procedure, not live agent obedience. Installed adoption, skill
behavior qualification, repeat-use benefit and full recurring improvement remain
open acceptance work. Work on `.ctx` stopped on 2026-12-24; it is not
a prerequisite, adopted format or goal of this workflow.
