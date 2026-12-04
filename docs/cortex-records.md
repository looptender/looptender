# Offline Cortex records (unreleased)

`looptender cortex records` inspects optional JSON annotations in explicitly
selected Markdown files. It prints counts by default; `--private` reveals supplied
claims and sources, and `--format handoff --private` prints a read-only preview
retaining every record. Nothing writes or migrates memory. Plain Markdown remains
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
code. No raw parser or filesystem error is printed. Exit 0 means structural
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
All field names are case-sensitive; unknown, duplicate and case-aliased keys,
wrong types, unsupported schemas and trailing JSON are refused.

| Field | Allowed values / optional fields |
| --- | --- |
| `kind` | `coordinator_identity`, `lane_obligation`, `work_artifact`, `control_note`, `person_decision`, `fact` |
| `status` | `active`, `superseded`, `resolved`, `unknown`, `conflict`, `needs_review` |
| `provenance.kind` | `agent_claim`, `recorded_person_statement`, `control_reference`, `artifact_receipt` |
| `provenance` | Required opaque `sourceRef`; optional `recordedBy`, `verbatimStatement` |
| `verification.kind` | `none`, `supervisor_idle`, `supervisor_completed`, `lane_completed`, `transfer_receipt`, `merged_pr`, `control_snapshot`, `test_run`, `person_confirmation` |
| `verification` | Optional opaque `ref`; no hash field or comparison |
| `supersedes`, `conflictsWith` | Optional arrays of exact record IDs from this invocation |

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

At most 32 explicit files, 2 MiB each, 16 MiB total, 256 records, 32 KiB per block,
JSON nesting depth 6, and 32 references per list. IDs allow 64 bytes, scopes 128,
claims and verbatim statements 1024, source/evidence references 256, and recorder
names 128. Text must be UTF-8, with graphic characters; claims/statements can also
contain newline, carriage return and tab. Paths allow 4096 bytes and 64 components.
Every bound refuses the entire input; no partial record set escapes a failure.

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

## Exact-scope packets (unreleased source)

```sh
looptender cortex records --file /private/example/decisions.md --private \
  --format packet --scope example/project --scope example/shared --max-bytes 262144
```

This opt-in mode automatically retains **all** records whose supplied scope
exactly matches any requested scope. It validates the complete supplied file set
with `Evaluate` first, including omitted records. No path-prefix inheritance,
ranking, kind/status/timestamp filtering or winner selection occurs. All in-scope
conflicts and both directions of asserted supersession survive in original record
order, with every evaluated field and source reference. Existing cross-scope
relation refusal remains. Scope membership is not verified project applicability
or exception resolution. Plain Markdown outside records is not selected context.

`--scope` repeats at most 256 times; requests must contain at least one distinct,
nonempty valid scope (the existing 128-byte identifier syntax), each present in
the validated set. CLI flag syntax and acquisition bounds (a 257th scope,
a scope over 128 bytes, or malformed integer syntax) return privacy-safe
`invalid_arguments`. After valid flag acquisition and complete input validation,
invalid/duplicate scope requests return `invalid_packet_scope`; unknown scopes
return `unknown_packet_scope`. Whole-input refusal can precede request validation.
`--scope` and `--max-bytes` are
accepted only with `--format packet`. Packet and handoff require `--private`;
legacy summary defaults and outputs remain unchanged. Invalid flags/errors never
print supplied values. The pure `cortexrecords.ScopePacket` API returns private
bytes and requires its caller to enforce this privacy boundary.

Text output has fixed framing followed by JSON-quoted fields; `--json` emits the
packet object alone. Both preserve field values, included/omitted ID inventories,
requested scopes and unverified provenance. Quoting is formatting, not protection
against a model following supplied instructions. No context is delivered to an
agent by this command.

Packet version 1 binds the exact ordered files (aliases and full original bytes,
including omitted records and prose) and ordered request (scopes, byte budget and
JSON choice). Binding is SHA-256 of Go `encoding/json.Marshal` on the ordered
struct `{domain,files,request}` with domain `cortex-scope-packet-v1`; files use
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

This is scope-conditioned packet preparation, not autonomous semantic relevance,
a retrieval engine, authority attestation or demonstrated coding improvement.
Installed/live consumption and paired task evaluation remain unverified.
