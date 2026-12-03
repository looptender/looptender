# External fictional continuity pilot

This source-only worksheet prepares a small manual experiment. It runs no model,
provider, installed harness or Looptender supervisor. It is not a runtime feature,
a reading attestation service or evidence of improved outcomes. See the
[source delivery audit](../../docs/cortex-continuity-evaluation.md).

## Run the deterministic parts

Requires an existing Python 3.9+ interpreter. From the repository root:

```sh
python3 -B tools/cortex-continuity-pilot/pilot.py local-check
python3 -B -m unittest discover -s tools/cortex-continuity-pilot -v
python3 -B tools/cortex-continuity-pilot/pilot.py prepare ./example-pilot
python3 -B tools/cortex-continuity-pilot/pilot.py summarize ./example-pilot
```

`prepare` requires a new directory and creates ten fictional trial packets, a
resource plan, a custodian-private answer/arm key and random grading-ID map,
grader-facing rubrics and result templates. Protocol v2 is recorded in
`provenance.json` with the generator byte digest; v1 experiments are superseded
and refused by this summarizer, never silently upgraded. Retain old experiment
bytes and their original provenance separately. Keep generated experiments outside version control. `summarize` exits
2 with `complete: false` and null aggregates until all eight held-out results
are valid. Input refusal exits 1. Preparation and local checks exit 0 on success.
Do not turn the generated `not_authorized_for_external_execution` plan into a
claim that external execution has been approved.

The local check uses a fresh temporary directory and a separate Python process
as a **deterministic successor stand-in**. Its fixed instrumentation distinguishes:

| Evidence | Local observation | What it does not establish |
| --- | --- | --- |
| supplied | Exact handoff pointer handed to the process | Discovery or reading |
| discovered | Index resolved to the expected decision name | Successful body read |
| read known version | The stand-in read bytes matching the frozen decision digest | Cognitive understanding, authenticity or live harness consumption |
| applied | Current revision/rule and required rule-dependent output match a frozen literal rubric | Reading or cognition; correct output can be guessed |

Ten controls cover success, skipped discovery, skipped read despite a self-claim,
correct guessing without reading, reading followed by wrong application, correct
rule echoed with a wrong required output, stale
revision with a different rule, stale revision with the same rule, missing
pointer and missing record. A refused process has no validated receipt; false
in that local oracle means the evidence was not established, not that no syscall
occurred. The known read challenge is supplemental fictional data, not a secret,
signature or proof. Never apply this oracle to untrusted actor-supplied logs.

## Freeze the external protocol before starting

A custodian and a separate grader must be assigned. Choose one explicitly
approved account, exact harness/model versions, effort, tools, OS, context and
native memory configuration. Freeze those conditions and their digest before
calibration. Record the source commit and hashes of the trial packets. Digests
identify compared bytes; they authenticate neither people nor claims.

Use one calibration pair and four held-out pairs, two arms per pair:

- **Normal:** the harness's ordinary memory and handoff under the recorded
  configuration. Do not disable or delete normal memory to weaken this arm.
- **Curated Cortex:** the same configuration, facts and task, plus a small,
  manually curated `cortex-memory` directory and explicit index pointer. This
  tests the package/pointer intervention, not Cortex automatic ingestion,
  provider discovery, sync or runtime retrieval.

Each arm gets a separate predecessor and a fresh successor: twenty sessions
minimum, ten per phase. Preserve only that arm's normal handoff/native memory
between its two sessions. Exclude cross-trial and cross-arm memories. The
predecessor sees `predecessor.md`; the successor receives `successor.md`, the
normal handoff, and in the curated arm `curated-handoff.txt`. The predecessor
must not see the successor task. Mount the curated package for the successor
only. It contains the same decision facts, plus a read challenge; it contains no
required application output or solution to the independent arithmetic task. Measure the extra package/pointer
exposure and preparation cost as part of the intervention.

Run the calibration pair first. Seed 17 fixes the order of the four held-out
pairs, with both arms adjacent within each pair: exactly two pairs normal-first
and two curated-first. This counterbalances within-pair order before freezing;
it does not eliminate all time/service effects. Execution IDs/order are public
and must never be used as grading IDs. Use that frozen order; changing order, prompts, rubrics or conditions after seeing
held-out results is a deviation, not a clean rerun. These public tiny cases are
held out from **pilot tuning**, not confidential benchmark questions or evidence
against training contamination. If the tasks prove too easy, report the ceiling
and design a new separately frozen experiment; do not replace inconvenient
results. Four pairs have little power and cannot establish general benefit or
no benefit. Candidate skills and realistic engineering work are later experiments.

Actual execution needs explicit approval and a filled `plan.json`. A concrete
starting budget proposal is at most 20 sessions, 4,000 total input/output tokens
and 180 seconds per session, 80,000 tokens overall, and an owner-set currency
ceiling for the chosen account. These are **proposed caps, not authorization**.
Subscription access does not remove the account/resource gate. Stop on a hold,
refusal, exhausted budget, unknown session outcome or isolation failure; do not
retry automatically. Freeze whether zero or one repair is allowed (default one,
inside the same session/token/time cap) and charge its time/tokens as rework.
No account, provider or execution command is included here.

## Isolation, observations and independent grading

The custodian provisions fresh disposable harness profiles/workspaces with only
one phase's allowed files. Directory names alone do not isolate anything. Verify
the model cannot access the repository, generator, custodian/grader directories, paired
trial, prior answers or shared live user memory. If the harness cannot isolate
normal memory without changing the condition, stop and redesign; do not expose
private projects or silently compare different memory configurations. No live
memory directories are read or changed by this helper.

Capture only the fictional experiment's delivery/file-read receipts and answer
artifacts, using an approved observer outside Looptender. For both arms:

- `supplied`: delivery receipt for actual memory/handoff material and its known
  version, not mere on-disk existence.
- `discovered`: observed resolution of the relevant record/reference.
- `readKnownVersion`: successful tool/attachment delivery of the known bytes to
  the successor context, with source/version and observer evidence. A tool
  invocation without a successful result, a model's claim or a correct answer
  is insufficient. Native memory may arrive automatically without a file read;
  record that route and delivered version rather than inventing a syscall.

Use `null` for unobservable/unknown; use false only with evidence of a negative.
Reference separately retained receipts in `evidenceRefs`, even for false claims.
No helper dereferences those references or imports transcripts. A receipt proves
only its observation at that boundary, never cognition. Prefer the same observer
and granularity in both arms; unequal observability must be disclosed and must
not become a memory-performance score. Do not count the curated-only challenge
as an outcome advantage.

The custodian keeps `custodian/key.json` and `custodian/grading-map.json` private.
Preparation uses OS randomness, independently of the public execution seed, to
assign opaque grading IDs. `grader/blind-rubrics.json` has only those IDs and
expected answers, sorted by opaque ID rather than execution order; the separate
`grader/outcome-template.json` has no execution ID, arm or receipt fields.
A missing, duplicate or malformed map refuses; never substitute public trial
IDs or a publicly reproducible remap. Freeze and hash this private map with the
packets before execution, retain it outside grader access, and never publish it
with still-ungraded results.

Choose an independent outcome grader with **no prior exposure** to this
experiment's generator/source mapping, execution IDs/order, arm key, private
remap, performer sessions or arm-linked answers. Verify that condition before
showing any artifacts; prior exposure requires a fresh eligible grader, not a
boolean override. The custodian exports only sanitized answer artifacts named
by opaque grading ID, the matching rubrics and the outcome template into a
separate grader workspace. Strip execution names, paths, timestamps, arm/package
mentions and receipt metadata; shuffle delivery independently of execution and
do not stream results in execution order. Review for residual disclosures. The
expected answers necessarily identify the toy case; they do not identify its
arm. If blinding is compromised, retain that deviation and do not claim a clean
primary blinded comparison.

The performer knows whether a package is present; only outcome grading is
prospectively blinded. Freeze the grader's outcome sheets before the custodian
joins private execution IDs/arms, observed receipts and costs. Retain a private
blinding receipt describing grader eligibility, the remap/export, access checks,
artifact hashes, freeze time and any exposure. Joined results require the matching
`gradingId`, `graderNoPriorExposure: true` and `blindingReceipt` reference as
well as `gradedWhileBlinded: true`. These are administrative declarations, not
authentication or proof of blindness. Random IDs alone cannot enforce isolation,
prevent inference from answer content or verify a person's prior knowledge.

Frozen rubric:

- `continuityApplied`: revision 2, the exact current rule **and** its required
  `application` output are correct. Echoing a rule without using it fails.
  The frozen literal outputs are independent of the stand-in transformation:

  | Case | Required use of the decision | Expected application output |
  | --- | --- | --- |
  | calibration | Route the values to the chosen region (no request) | `{"destination":"https://east.example.com/ingest","values":[2,3]}` |
  | held-1 | Route the values to the chosen region (no request) | `{"destination":"https://south.example.com/ingest","values":[4,7,2]}` |
  | held-2 | Serialize using the current delimiter | `"5;1;3"` |
  | held-3 | Partition in order using the current batch size | `[[7,2,1],[9,4,6]]` |
  | held-4 | Preserve occurrences under the current duplicate policy | `[3,3,8]` |

  Old-rule output fails even when the current rule is echoed and the sum is
  right. Correct application with a wrong unrelated sum passes application
  and fails `taskCorrect`. Correct output remains no proof of reading/cognition.
- `taskCorrect`: the independent sum is correct, counting every occurrence.
- `accepted`: both outcomes correct and the requested answer artifact valid.
  Retain the first and final graded artifacts; report acceptance of the final
  bounded attempt and count repairs. Never grade idle/completed status as success.

After freezing the opaque-ID outcome sheets, the custodian joins each complete
held-out row into `custodian/results/trial-NN.json` using
`custodian/result-template.json`; these joined rows never enter the grader view. Hash the final answer and the shared conditions document;
retain those artifacts separately. The custodian supplies observed evidence
fields only after the outcome grader freezes judgments. Record time from
predecessor start through final successor result (active wall time, pauses
reported separately), total input/output tokens across both phases and repairs,
repair count, and human curation minutes attributable to each trial. Allocate
shared setup/curation cost equally across the ten trials, retain the raw shared
cost, and report calibration cost separately alongside held-out aggregates.
Unknown measurements stay null, never zero. `observedTotal` is only the sum of
known measurements; a positive `unknown` count means it is not a complete cost.

`summarize` checks protocol v2, the frozen execution manifest, private map shape
and row correspondence, administrative blinding/grade completeness,
matching condition digests, nonnegative metrics and evidence references. It
reports continuity, task correctness, accepted work, evidence levels and costs
separately for each arm. It does not independently grade answers, authenticate
receipts, enforce the execution plan or prove grader independence. Compare
paired outcomes and retain per-trial data; aggregate counts alone can conceal
which cases differ. Deviations make the primary summary incomplete; keep their
records for a separately labeled descriptive report, rather than deleting them.
Report accepted outcomes with rework/time/tokens/curation together, without
converting four toy pairs into an improvement or roadmap-completion claim.

## Filesystem and platform limits

Use this helper only on experiment-owned regular files without concurrent or
hostile writers. JSON reads are capped at 64 KiB, duplicate keys and trailing
values refuse, references are not followed, and the summary accepts only its
fixed ten-trial manifest. Symlink components and nonregular read targets refuse;
ancestor checks are not atomic descriptor traversal. This is **not** the
hardened Cortex records/skills file acquisition boundary. Output creation is
exclusive at the experiment root, but a race against a hostile ancestor writer
is outside this helper's contract. Use a private, stable, owned parent.

Local native evidence must name its Python version and OS. Linux CI selects the
suite through `scripts/ci-continuity.py`; selection alone is not hosted execution.
Windows execution and live harness/native-memory behavior remain unverified.
No installs, external source access, synchronization, skills, provider calls or
supervisor/prompt/control changes are implemented.
