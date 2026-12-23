# Cortex reference contract (CXT1, experimental)

Status: independently reviewed on [PR #839](https://github.com/looptender/looptender/pull/839). This is roadmap item
[CXT1](../roadmap.md#cortex-dual-format-evaluation-planned) of the
[dual-format evaluation](../cortex-format-evaluation.md). It defines what a
Cortex reference **means** before any codec exists. CXT2 (`.ctx` and Markdown
codecs) does not start until this contract is reviewed, and nothing here runs
an evaluation.

Artifacts:

- [JSON reference schema](../schemas/cortex-reference-v1.schema.json): the
  structural shape (keys, types, enumerations, bounds).
- [`internal/cortexref`](../../internal/cortexref): a pure offline validator
  that applies the schema **and** the graph rules below, which a JSON Schema
  cannot express. A document is valid only when the validator accepts it.
- [Fictional fixtures](../../internal/cortexref/testdata): a supersession
  chain, a revoked record, an expired record, a conflict and a mandatory
  omission, each accepted, plus refusal tests that mutate them.

Nothing here is wired into supervision, the CLI, prompts, the panel or any
host. The existing [records convention](../cortex-records.md) and its scope
packets are unchanged.

## Encoding neutrality

The contract defines a finite set of semantic **values**, not a byte format.
The JSON document is the experiment's single editable reference; it is one
spelling of a value. Two representations are semantically equal exactly when
they decode to equal validated `Document` values: key order, whitespace and
equivalent timezone offsets do not matter; every field, every list's order and
every relation do. Order inside every list (`appliesTo`, `supersedes`,
`conflictsWith`, `revokes`, `incomplete`, and `records` and `omissions`
themselves) is significant: two permutations of one list are distinct values,
and a derived representation must keep the order exactly rather than sort it.
A derived representation (CXT2) must decode to the same value or refuse; it
may not carry extra meaning or drop any.

Order is part of the value, so "one value per meaning" holds only once order
is counted as meaning. Within that, the contract refuses alternative spellings:
`null` is never accepted (absence is the only "not supplied"), optional lists
are absent or nonempty (never `[]`), and keys are case-sensitive and exact.
Nothing in the contract depends on JSON in particular, so the evidence that
selection matters more than encoding at this scale can be tested without the
contract favouring an encoding.

## Supported domain

A **document** is:

| Field | Meaning |
| --- | --- |
| `referenceVersion` | Exactly `1`. Any other number refuses with `unsupported_version`. |
| `revision` | Supplied revision label (identifier syntax, ≤64 bytes). CXT2 binds derived copies to it and a content digest; the contract does not compute one. |
| `asOf` | RFC3339 timestamp with an offset, normalized to UTC. The instant against which expiry is read. Never the clock. |
| `coverage` | `complete` or `partial`: the writer's claim about whether every known record of the subject is carried. Supplied, never verified. |
| `records` | Up to 4096 entries together with `omissions`. |
| `omissions` | Optional, nonempty when present: records known to exist but not carried ([omissions](#omissions-and-incomplete-records)). |

A **record** is:

| Field | Required | Meaning |
| --- | --- | --- |
| `id` | yes | ASCII letters, digits and `._:/-`, ≤64 bytes; unique across records and omissions. |
| `kind` | yes | `coordinator_identity`, `lane_obligation`, `work_artifact`, `control_note`, `person_decision`, `fact`. |
| `scope` | yes | Identifier syntax, ≤128 bytes. |
| `appliesTo` | no | Same rule as records today: exact scopes or `<prefix>/*`, never the own scope, ≤32. |
| `claim` | yes | UTF-8 graphic text plus newline/tab/CR, ≤1024 bytes. |
| `status` | yes | `active`, `superseded`, `revoked`, `resolved`, `unknown`, `conflict`, `needs_review`. There is no `expired` status. |
| `observedAt` | yes, or declared incomplete | RFC3339, normalized to UTC. Never a precedence or freshness test. |
| `validUntil` | no | RFC3339. Absent means no declared expiry. Must be after `observedAt`. |
| `provenance` | yes, or declared incomplete | Supplied source attribution ([below](#supplied-source-attribution)). |
| `verification` | no | Supplied evidence `{kind, ref}`, same kinds as records today. |
| `supersedes`, `conflictsWith`, `revokes` | no | 1–32 distinct IDs each ([relations](#relations)). |
| `incomplete` | no | Facets explicitly unknown: `observedAt`, `provenance`, `validUntil`. |

Bounds match the records convention where a concept is shared: 64-byte IDs,
128-byte scopes, 1024-byte claims and statements, 256-byte source and evidence
references, 128-byte recorder names, 32 references per list, 4096 entries,
JSON nesting depth 6 and a 16 MiB document. Every violation refuses the whole
document with a fixed code; no partial result is returned.

## Relations

All three relations point from the record that declares them to a target that
must be a carried record or a declared omission **in the same scope**;
any other target refuses with `cross_scope_reference`.
`appliesTo` never widens a relation. Self references and duplicate targets
within one list refuse.

### Supersession

`B.supersedes: [A]` asserts that B replaces A's claim. A stays in the
document as history; nothing is deleted.

- The supersession graph over carried records is acyclic (`supersession_cycle`).
- A record declaring `status: superseded` needs a carried successor
  (`superseded_without_successor`). The reverse is not required: an edge makes
  its target superseded even if the target still declares `active`, as in
  records today.
- A target with two successors is accepted only when the successors declare a
  conflict with each other (`ambiguous_supersession` otherwise). Chains are
  accepted at any length within the bounds.
- Superseding a `person_decision` is accepted and flagged
  `asserted_supersession_of_person_decision` for review.

### Revocation

`B.revokes: [A]` withdraws A **without** replacing it. A revoked fact or
decision stops standing, and no successor claim takes its place. This is the
distinction from supersession, which the records convention cannot express
today.

- A record declaring `status: revoked` needs a carried revoker
  (`revoked_without_revoker`); an edge revokes its target whatever it declares.
- Only a `person_decision` with `recorded_person_statement` provenance may
  revoke a `person_decision` (`revocation_of_person_decision`). An agent can
  still mark a person decision `conflict` or `needs_review`; it cannot
  withdraw one in the reference. This is a recording rule, not
  authentication: anyone who can write the file can write that provenance.
- A revoker cannot itself be revoked (`revocation_chain`). Reinstating a
  withdrawn claim means writing a new record that states it again, so
  "revoke the revocation" never silently restores an old claim.
- One record cannot both supersede and revoke the same target
  (`overlapping_relation`). Superseding and conflicting with the same target
  stays accepted, as in records today.
- A target that is both superseded and revoked, or revoked twice, needs its
  sources to declare a conflict with each other (`ambiguous_lapse`).

### Conflict

`conflictsWith` says two claims are incompatible and **neither is resolved**.
It is symmetric for reading, deduplicated, and listed as pairs in document
order (records first, then omissions). Nothing resolves a conflict: not a
later `observedAt`, not supersession, revocation or expiry of one side. A
conflict stays visible with the `unresolved_conflict` review reason even when
one side has otherwise lapsed. `status: conflict` without named peers is an
unresolved claim with no invented counterpart. No semantic contradiction
detection is performed.

### Expiry

Expiry is a **property of one record**, not a relation and not a status. A
record with `validUntil` is expired when `asOf ≥ validUntil`. Because `asOf`
is in the document, the same document always reads the same way.

- Expiry settles nothing. An expired `lane_obligation` or `person_decision`
  whose status is still `active`, `unknown` or `needs_review` and that has no
  successor or revoker is flagged `expired_unsettled`: the information is
  stale, not the obligation done.
- Expiry never creates a successor, never revokes and never resolves a conflict.
- `validUntil` must be after a known `observedAt` (`invalid_validity_window`).
- A record that declares `validUntil` incomplete has unknown expiry
  (`expiry_unknown`), which is different from having none.

### Derived standing

Each record gets one `standing`, by this precedence: `revoked` (an edge or the
declared status), `superseded`, `expired`, `conflict` (named peers or the
declared status), then the declared status (`active` reads as `current`). The
standing never hides a fact: `supersededBy`, `revokedBy`, `conflictPeers`,
`expired` and the review reasons are always reported alongside it. A target's standing comes from the
edges pointing at it, not from the standing of their sources: a successor
that is itself revoked, superseded or expired, or a revoker that is superseded
or expired, still leaves its target superseded or revoked. A lapsed source
never restores its target; restoring a claim takes a new record. Every
record has `trustState: unverified_supplied_claim` and
`grantsPermission: false`; the result has `runtimeAuthority: none`.

## Supplied source attribution

`provenance` is `{kind, sourceRef, recordedBy?, verbatimStatement?}` with the
records convention's kinds: `agent_claim`, `recorded_person_statement`,
`control_reference`, `artifact_receipt`. `sourceRef` is opaque and never
dereferenced. A `person_decision`, and any `recorded_person_statement`, needs a
nonempty `verbatimStatement`. None of this authenticates an author or proves
runtime state; unknown authority stays unknown and there is no `authority`
field. When the source is genuinely unknown, the record omits `provenance` and
lists it in `incomplete`; a `person_decision` cannot do that
(`incomplete_person_decision`), because a decision without its recorded words
is not a decision in this domain.

## Omissions and incomplete records

**Silence never means unknown.** A required facet is either present or
explicitly declared in `incomplete`; omitting it otherwise refuses
(`missing_field`), and declaring a present facet incomplete refuses
(`contradictory_incomplete`). The claim, kind, scope and status can never be
incomplete: a record without them is not a record. A record with any
incomplete facet carries the `incomplete_record` review reason.

An **omission** `{id, scope, kind, reason}` declares a known record the
document does not carry. Reasons: `withheld_private`, `out_of_scope`,
`not_collected`, `bound_exceeded`. The rules that make omissions mandatory:

- Every relation target that is not carried must be declared as an omission;
  otherwise the document refuses with `dangling_reference`. A writer cannot
  cut a record out of a document and leave its references pointing nowhere.
- `coverage: complete` with any omission refuses (`complete_with_omissions`).
- Omission IDs share the record ID space (`duplicate_record_id`) and obey the
  same-scope relation rule.
- Every omission is part of the semantic value. A consumer or codec that drops
  one has lost information; CXT2 round trips must preserve them in order.
- A record whose relation reaches an omission is flagged
  `relates_to_omitted_record`, so a reader knows the other side is withheld.
- The kind on an omission is load-bearing: revoking an omitted
  `person_decision` follows the same rule as revoking a carried one.

What the validator cannot see: an omitted record that nothing references. A
`partial` document may leave such records undeclared; declaring them is the
writer's obligation, and `coverage` is the writer's claim about it. No
completeness of the corpus is established.

## What is covered today

The reference does not change records v1/v2 or packet v3. This maps the
existing convention onto it; "converted" would be a separate, reviewed tool,
not built here.

| Today (records v1/v2, packet v3) | Reference v1 |
| --- | --- |
| Per-record `schemaVersion` 1, 2 or 3 | Dropped; `referenceVersion` covers the document. |
| `id`, `kind`, `scope`, `claim`, `status`, `appliesTo` | Same names, values, syntax and bounds (tested against the records constants). |
| `observedAt` required | Required unless declared `incomplete`. |
| `provenance`, `verification` | Same shape and enumerations, except the version 3 `import` provenance kind, which this contract does not have; provenance may be declared `incomplete` except on a person decision. |
| `supersedes`, `conflictsWith` | Same meaning and same-scope rule; competing successors still need a declared conflict. A target may now be a declared omission. |
| Cross-scope relation refuses `cross_scope_reference` (Go constant `RefusalInvalidScope`) | Same code, `cross_scope_reference`; now also applies to a declared omission in another scope. |
| Empty `supersedes`/`conflictsWith` lists (`[]`) accepted | Refused; the same value is spelled by leaving the key out. |
| `status: superseded` without successor refuses `dangling_reference` | Refuses `superseded_without_successor`. |
| No revocation | `revokes` and `status: revoked`: new, no records equivalent. |
| No expiry | `validUntil` against document `asOf`: new. |
| No explicit incompleteness | `incomplete`: new. |
| `feedback` (records v2 stages) | Outside the domain. A feedback record has no reference form; a converter must refuse it rather than drop it. |
| Selected Markdown files and prose | Not part of the value. Prose outside records is not carried. |
| Packet `omittedOpen` (open records outside the requested scopes, first line of claim) | Document `omissions` declare withheld records by id, scope, kind and reason; they are not a scope filter and carry no claim text. |
| Packet `appliedAcross` and scope selection | Not part of the contract. Selection is a later step over a valid document. |
| Packet binding `cortex-scope-packet-v3`, feedback bindings | Unchanged. The reference has no digest; CXT2 defines one for derived copies. |
| Presentation states, `decisionPreserved` | Replaced by `standing` plus explicit edge lists and review reasons in the reference's own result. |

A records v1/v2 set without feedback, with every relation target present,
maps one-to-one onto a reference record set, once empty lists are dropped. The
one non-obvious difference: a records file is validated as supplied, while a
reference document refuses a relation to an absent record unless the absence
is declared.

## Limits

- Offline fixtures only. No installed build, CLI command, host delivery or
  model has read a reference document. CXT3 qualified host delivery of packet
  v3 files on Claude Code, not of reference documents; CXT4 remains open.
- The validator is Go and uses Go's RFC3339 parser and JSON decoder; another
  implementation must match the fixtures, not this code's quirks.
- Recording rules (who may revoke a decision, verbatim statements) are
  conventions about supplied text, not authentication.
- The independent review covers this contract only. CXT2 starts as its own
  reviewed work; it is not implied by this document.
