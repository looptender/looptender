# Cortex dual-format evaluation (stopped)

**Work on `.ctx` stopped on 2026-12-24**, by the owner's decision ([D3](releases/v0.6.0-plan.md#4-decisions-decided-2026-12-24)), which answers "adopt, revise or stop" below. The [memory index plus search](cortex-recall.md#default-delivery-the-index-plus-search) stays the default delivery. The compact packet stays in source, experimental and opt-in. The rest of this page is the plan as it stood, kept as a record.

This is a staged experiment plan, not an implemented format or a migration.
Cortex stays in Looptender, with pure semantic/codec boundaries separated from
host delivery adapters. The [unchecked CXT milestones](roadmap.md#cortex-dual-format-evaluation-planned)
track review and acceptance. Custom encoding does not imply closed licensing,
repository extraction or a production global store.

## One editable experimental reference

For this experiment, JSON is the authoritative reference dataset. Generate an
experimental `.ctx` representation and, optionally, a readable Markdown view
from the same source revision. Bind generated outputs to that revision and a
content digest; never edit both copies independently or silently import changes
from a generated view. A mismatch must remain visible or refuse the affected
comparison, rather than allowing stale content to appear current.

“Authoritative” here identifies the experiment's editable source, not permission
or authenticated authorship. Digests bind bytes, not authors or model consumption.
Supplied provenance and record relationships cannot clear a hold or authorize an
action. This adds no signing infrastructure or automatic promotion.

Current [offline Cortex records](cortex-records.md) are optional JSON annotations
in selected Markdown files, with supplied claims, explicit reference validation
and conflict-preserving previews. They do not implement this proposed reference
schema or `.ctx` codec. Existing project Markdown memory remains intact. Contract
review must map compatibility and unsupported concepts explicitly; proposed
revocation/expiry semantics must not be described as current record behavior.

## Contract and codec acceptance

CXT1 defines the finite supported semantic domain before choosing encoding:
types and bounds, record/reference identity, scope, supersession rules, conflicting
claims, revocation versus expiry, source attribution, and how incomplete coverage
or mandatory omissions are represented. Unknown authority stays unknown. Use
fictional fixtures over a common supported domain; do not compare two encodings
that silently discard different information. Independent review of this contract
precedes CXT2 implementation. The proposed contract is
[cortex-reference-contract.md](design/cortex-reference-contract.md).

CXT2 must demonstrate all of the following within that domain:

- JSON to `.ctx` to decoded records preserves defined semantic equality,
  including relationships and distinctions required by the contract. Optional
  Markdown is a generated view, not an additional editable source.
- Output is deterministic and bounded. Corrupt, truncated, stale source
  revision/hash, unknown-version and unsupported inputs are refused according
  to the reviewed contract; nothing important silently vanishes.
- Positive fixtures and independent negative controls distinguish faithful
  round trips from a decoder accepting malformed data, dropping fields or
  ignoring references. Codec correctness is separate from model usefulness.

No existing external prototype is adopted or repaired by this plan. Storage
compression alone is not evidence of model-token savings: a host may decode or
expand a file before presenting it to the model.

## Redesign: compact packet rendering (2026-12-07)

The binary/structural `.ctx` codec path for CXT2 is superseded and stopped. Its
prototype and evidence are kept, not deleted. Storage size is not what costs:
the model never read the binary form, and the measured cost is the selected
packet placed in context every session. `.ctx` now means a compact, model-read
rendering of a selected packet, built from the live `cortex-record` blocks
through `cortexrecords`, so there is one record system.

Step 1 is the [compact packet](cortex-records.md#compact-packets-packet-compact-unreleased-source)
(`--format packet-compact`): it decodes to the exact packet v3 bytes or refuses.
Its size was compared with packet v3 only in approximate tokens on fictional
fixtures, not with a model, and that is no saving claim. The next step was to be one
bounded, predeclared pilot comparing packet v3 with the compact form on the same
scenarios, reporting billed usage per session and whether the agent acts
correctly; a pilot of that size is not a finding.
Collapsing supersession chains before rendering is not part of step 1.

## Qualify delivery independently

CXT3 can proceed independently of codec development. Select one supported host
and pin the installed route, relevant versions and observation method. Determine
its discovery paths, precedence/overrides, import behavior, context budget and
truncation behavior using fictional project-local cases: ordinary placement,
shadowed content, oversized input and stale revisions.

Keep evidence of **file written**, **discovered/loaded**, **included in a request**
and **correctly applied** separate. A digest, file-read receipt or correct answer
cannot prove every stage. Record unknown when the installed host exposes no
supported observation boundary. The existing [continuity audit](cortex-continuity-evaluation.md#evidence-and-gaps)
also separates supplied, discovered, read and applied evidence; its offline
controls do not qualify a new host or release.

The first one-host run, Claude Code 2.1.337 as a CLI, is recorded in
[Cortex delivery qualification](cortex-delivery-qualification.md).

Qualification does not assume interception proxies, credential changes, settings
changes or global provider-file writes. Any needed installation or live action
retains its existing approval boundary. Unsupported observation is a limit to
report, not permission to extend the host's reach.

## Controlled selection and application

CXT4 requires the reviewed semantic contract and qualified delivery. An encoding
comparison additionally requires CXT2. A selection/application comparison need
not wait for `.ctx` if it uses standard representations and holds encoding fixed.
Keep the same available evidence and a competent baseline; include a superseded
decision and a project-specific exception without publishing hidden answers.
Freeze independent grading before participants see cases. Separate selection,
representation and delivery effects, changing one factor per comparison. Never
send both representations to one arm as a substitute for a controlled comparison.

Predeclare finite session/attempt counts, exclusions, acceptance criteria and stop
rules before execution. Record failed/aborted attempts and incomplete accounting,
not only successful tasks. Measure task correctness, decision application and
repair burden alongside preparation and maintenance work, elapsed time,
provider-native request/session usage and aggregate usage. Report storage bytes,
model tokens and cost separately; unavailable usage/cost fields remain unknown.
Observed usage or a proposed token budget is not an enforceable billing ceiling.

This direction does not silently resume or expand an earlier participant
protocol. Fixtures, installed delivery evidence and controlled model outcomes
are separate acceptance obligations. Existing bounded testing authority and
person-controlled gates still govern any execution.

## Adopt, revise or stop

Before CXT4, define what useful measured benefit would justify added complexity
and which correctness failures stop a comparison. CXT5 then reviews the complete
evidence and accounting:

- **Adopt for a separately scoped next step** only if semantic correctness and
  delivery are established and the measured benefit justifies preparation and
  maintenance costs. Prefer a standard encoding when it is sufficient; `.ctx`
  must earn advancement rather than being the presumed destination.
- **Revise** the bounded contract or protocol when failures identify a specific
  repairable gap. Unknown delivery or incomplete accounting cannot count as
  evidence for or against an encoding's effectiveness.
- **Stop** the affected comparison on silent information loss, stale-revision
  acceptance, invalid grading or unsafe delivery; retain the failure evidence.
  Stop advancing the custom encoding if no useful benefit is demonstrated within
  the predeclared scope. A small pilot supports only a bounded conclusion, not a
  general superiority or noninferiority claim.

No outcome automatically changes current memory, enables a global store, syncs
provider files, extracts a repository or changes the license. Those remain
separate decisions. Neither this plan nor passing codec fixtures closes existing
Cortex installed/live, consumption, privacy or outcome acceptance.

## Feedback foundation alongside the experiment

The unreleased [manual record workflow](cortex-records.md#manual-feedback-workflow-unreleased-source)
can retain an observed failure, bounded proposal, revision-bound comparison
receipt and explicit recorded disposition using existing Markdown annotations.
It does not implement the experimental JSON reference or `.ctx` codec, run this
protocol, authenticate outcomes or promote canonical guidance. Partial evidence
remains inconclusive. An unreleased [explicit coordinator procedure](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md)
connects local review and bounded execution through the agent, with deterministic
CLI fixtures only. Installed consumption, agent behavior and recurring benefit
remain open; no CXT acceptance is closed by saving a receipt.
