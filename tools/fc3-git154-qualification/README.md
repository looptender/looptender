# Git-154 candidate qualification tooling (not profile admission)

This is a **test-only candidate**, based on frozen PR761 head
`e83c8c9c99a3de8461009bc560277a953d6d48f8`. It does not change the production
Git-155 fence, its tests' expectations, native lifecycle, wire fixtures or ordinary
CI gates. No release, installed/live or Git-154 support is claimed.

## Prepare without executing native work

```sh
python3 -B tools/fc3-git154-qualification/test_qualify.py
python3 -B tools/fc3-git154-qualification/qualify.py --output /tmp/fc3-overlay-example
```

Output must be new and outside the checkout. Preparation checks the frozen source
manifest and permitted changed-path inventory, then replaces **three exact version
literal occurrences in two files** using a Go compiler overlay. Source bytes stay
unchanged. Any source/hash/count mismatch refuses. Receipts record before/after
hashes, current head and candidate inputs; compilation does not execute fixtures.
The manifest covers existing sharedpaths, command, plugin and wire sources plus
module pins; changed tracked inputs outside tooling/new qualification tests refuse.

## Proposed native execution, separately admitted

On the exact reviewed hosted candidate checkout, with Go1.26.11 darwin/arm64,
Node22 and the existing locked plugin dependencies provisioned:

```sh
python3 -B tools/fc3-git154-qualification/qualify.py --output "$RUNNER_TEMP/fc3-git154-evidence" --execute
```

`qualification.workflow.yml` is an **inert file outside `.github/workflows`**.
It proposes manual-only execution and evidence retention, separate from ordinary
checks. Root must admit its placement, exact reviewed revision and execution.
If placed at `.github/workflows/fc3-git154-qualification.yml`, the runner requires
byte equality to this candidate; edits to ordinary workflow/selector files refuse.
No ordinary check name is reused and no failure is waived. Manual-only workflows
may require an approved default-branch workflow before dispatch; this artifact is
not a claim it can be dispatched from an unpublished branch.

The hosted bootstrap is explicit: `go mod download` plus the package's locked
`npm ci --no-audit --no-fund`. The SDK fake harness needs better-sqlite3's native
addon, so install scripts/build or a compatible supplied artifact are required;
`--ignore-scripts` alone is not claimed sufficient. A temporary in-memory database
probe refuses unavailable tooling. This is a proposed hosted dependency step,
**not local installation authorization**; no versions or locks are changed.

Execution checks actual OS15.8.2/build24H232, arm64, runner image20261130.0572.1,
Go1.26.11 and fixed `/usr/bin/git` output2.39.5 Apple Git-154. The image label is
not immutable: deviations refuse before qualification groups. It records fixed
and developer-resolved Git identities/hashes at both ends, using a sanitized
Git/developer environment without changing global selection. Version equality is
not binary provenance: initial resolved hashes are newly observed evidence for
review, not prequalified hashes or host attestation. No Homebrew substitution.

Groups run sequentially: unchanged production collector refusal; exact environment
and admission stages; scratch/sentinel semantics; six net-path positives; unsupported
configuration/index/attributes and helper-marker refusal; parent lifecycle; final
cleanup/binding/deadline boundaries; isolated omission controls; then built candidate
CLI through existing registered plugin/mock SDK/real host adapter fixture. Each Go
run emits JSON; required named starts and terminal outcomes must agree exactly,
with no skips, missing groups or zero-test success. Net/sentinel/helper child cases
are explicitly required. Connected JS uses a narrow JSON outcome reporter and
requires its exact five named passes. There is no actual SDK RPC or real project.

Five omission controls retain original test cleanup: auto-refresh disabled detects
cancellation errors; signal omitted detects the known residual child's missing exit
and performs cleanup while the leader is still unreaped; status binding omitted
fails malformed protocol; scratch identity omitted fails replacement preservation;
final serialized deadline omitted fails equality. Native publication-without-sentinel
is the existing positive control, not replaced by a version-string comparison.
No production source is edited for controls. Failed build/import/no tests do not
count as a detected assertion. A timeout or unexpected failure produces STOP.json
and ends admission; no retry or later group. Runner timeout termination is limited
to its direct subprocess and does not establish descendant cleanup; such settlement
remains unknown. Receipt size checking is post-completion, not an output acquisition
hard cap. Production guardian and per-command limits are unchanged.

## Evidence limits that remain after candidate execution

Helper-marker cases prove refusal without marker invocation, after real positive
collection is established. They **do not** prove every marker would be reached by
Git if guards were removed. Prior private Git-155 helper controls are historical,
not newly executed Git-154 evidence; native helper-admission/driver omission controls
(including textconv's compound admission-plus-patch bypass) remain an explicit gate
before a production expansion. The runner records that remaining gate, never
`qualified:true`. Likewise the unchanged production control invokes the real Go
collector in its test binary, not a separately installed CLI.

Candidate success also needs independent exact-result review. Preserve ordinary
CI failures until a separately reviewed production profile decision. Do not treat
this tooling or finite fixtures as universal child extinction, hostile-writer
safety, reproducible Apple binary provenance, portable collection, installed SDK
routing, live usefulness or a checked-off roadmap item. No fresh native evidence
exists merely because the candidate compiles.
