# Cortex obligations that fire, omission-list use, and an outcome-evaluation protocol

Status: decided by the owner on 2026-12-07. Part 1 is accepted as the build
plan: `fireOn` cues, a read-only `cortex due`, resolve by supersession, a
deferral file with a refusal at the third deferral in a row, and a wake that
carries a pointer line only. Supervision quoting obligations in the wake was
not chosen. Part 3's Stage 1 is approved (50 tasks, Opus 5.5, Packet against
Search). The full protocol and every later stage are separate decisions that
wait for Stage 1's results. Part 2 runs under the standing bounded batch
approval. Part 1 slices 1 to 4 are implemented in source, without the wake
policy version 15 paragraph (the fixed line composed by code is in); see
[obligations that fire](../cortex-obligations.md). Slice 5 (hook examples)
and the follow-up pilot are not done.

Stage 1 ran on 2026-12-07 (one study: 50 tasks, one run per arm). Packet and
Search each resolved 40 of 50; the packet cost about 21% more per session.
Stage 2 as planned is not run. The owner made the index plus `cortex recall`
the default memory delivery, with packets optional
([default delivery](../cortex-recall.md#default-delivery-the-index-plus-search)).
The next outcome test targets tasks that need memory, with repeated runs.

Starting points:

- [Offline Cortex records](../cortex-records.md): record kinds and statuses,
  `supersedes`, scope packets version 3, `appliesTo` and the `omittedOpen`
  section.
- [Cortex recall](../cortex-recall.md): `looptender cortex recall`, its `--mcp`
  tool, and the fixed "Cortex first" wake line.
- [Architecture](../architecture.md): supervision never opens memory files.
  That guarantee stays. Every design below keeps it.

An outside evidence review of Cortex (December 2026) is the reason for this
document. Its relevant points, in its own terms: a stored obligation does not
make an agent act ("Empty Commitments"; prospective memory needs a cue and a
consumption step); nobody has tested whether a model uses an omission list; and
small paired batches are pilots, not findings. Its citations are its own and
have not been rechecked here.

## Constraints that hold throughout

- **Supervision never opens memory.** The supervisor does not read, parse or
  quote records. A wake may carry fixed lines and pointers, as the Cortex-first
  line does today. Any content that reaches the agent comes from a command the
  agent or a host hook runs.
- **Installed state format 10 is untouched.** No new field goes into
  `state.json`. New on-disk data lives in a separate, versioned file that older
  builds never open, or in memory files.
- **Host-neutral first.** Each capability is a `looptender` CLI command with an
  `--mcp` form. A BB integration, if any, is a thin adapter over the same
  command.
- **No authority.** An obligation is a supplied, unverified claim, like every
  other record. It grants no permission, approval or release, never changes a
  route, hold or approval, and is never used to make a supervision decision.
- **Fictional fixtures only** in source, tests and docs.

## Part 1. Obligations that fire

### The problem

A `lane_obligation` or `person_decision` record with status `active` is a
claim that something is owed. Today it reaches an agent only if the agent
happens to read it: through a packet, `cortex recall`, or reading the file. The
review's point is that even when the agent reads it, a stored commitment tends
to be deferred or turned into a question. Two things are missing:

1. **A cue at the decision point.** The obligation should be in front of the
   agent at the moment it is about to choose its next step, or about to touch
   the thing the obligation is about.
2. **A way to use it up.** Acting on an obligation should end with a recorded
   change, so the obligation stops firing and the record shows why.

### Overview

```text
memory file (Markdown)              agent or host hook                 memory file / sidecar
-----------------------             -------------------------          ----------------------
cortex-record                       looptender cortex due              cortex obligation resolve
  kind: lane_obligation   ──read──▶   --at wake | --path P |   ──▶      appends a successor record
  status: active                      --command C                       (status resolved,
  fireOn: {wake, paths,             prints the obligations whose          supersedes the obligation)
           commands}                cue matches, oldest first          cortex obligation defer
                                                                         writes one line to the
supervisor wake (unchanged rule:                                         versioned deferral file
never opens memory) carries one
fixed pointer line ──────────────▶ agent runs `cortex due --at wake`
```

### 1. Declaring the cue: `fireOn`

An obligation record may declare when it should fire:

```json
{
  "schemaVersion": 1,
  "id": "example-run-reconcile",
  "kind": "lane_obligation",
  "scope": "example/invoices",
  "claim": "Before changing invoice rounding, run the reconciliation fixture and record its result.",
  "status": "active",
  "observedAt": "2030-01-02T00:00:00Z",
  "provenance": {"kind": "agent_claim", "sourceRef": "example-handoff"},
  "fireOn": {
    "wake": true,
    "paths": ["internal/invoice/rounding*.go", "internal/invoice/**/testdata/**"],
    "commands": ["gh pr create", "git tag"]
  }
}
```

- `wake`: fire at a wake. A loop has no configured scopes, so
  `cortex due --at wake` with no `--scope` lists every open wake-cued
  obligation in the loop's memory directory. With one or more `--scope`
  flags, it lists only those whose scope or an `appliesTo` entry matches a
  requested scope, by the same rules as packets. No scope setting is added to
  the loop's configuration or state.
- `paths`: repository-relative patterns, `*` within a segment and `**` across
  segments, at most 16. They fire when the agent is about to read or change a
  matching path.
- `commands`: token prefixes, at most 16. `git tag` matches `git tag v1.2.0`,
  not `git tagx`. They fire before a matching shell command runs.
- `fireOn` is accepted only on `lane_obligation` and `person_decision`
  records. On any other kind, or with no entry at all, validation refuses the
  whole input with `invalid_field`, as `appliesTo` does today.

**No record schema change.** `fireOn` follows the precedent of `appliesTo`:
an optional key accepted on version 1 and version 2 records, with no new schema
version. Every record valid before stays valid with the same meaning. An older
build never ignores the key: it refuses it with `unknown_field`, as it already
does for any unknown key. A new schema version would add nothing to that
refusal, and version 2 is reserved for records that carry `feedback`. This is
a memory-file format, not installed state: `state.json` and its format 10 are
not touched, and no supervision code reads records.

**Compatibility rule.** Validation refuses the whole input, so a single record
carrying `fireOn` makes an older build's `cortex records`, packets and `cortex
recall` refuse that entire memory directory. Therefore no `fireOn` record is
written into a live memory directory until a build that reads it is installed
for every loop that uses that directory. Until then, `fireOn` records live
only in fictional fixtures and test directories.

*Alternative (not recommended).* A separate sidecar file mapping record IDs to
cues, for example `cortex-cues.v1.json` next to the memory files. It would
leave the record schema alone, but the cue and the obligation could drift
apart: a successor record that supersedes the obligation would not retire the
sidecar entry. Keeping the cue on the record means supersession retires it
with no extra step.

### 2. Putting it in front of the agent: `looptender cortex due`

```sh
looptender cortex due -c /private/example-loop/looptender.yaml --at wake
looptender cortex due -c /private/example-loop/looptender.yaml --path internal/invoice/rounding.go
looptender cortex due -c /private/example-loop/looptender.yaml --command "git tag v1.2.0"
looptender cortex due -c /private/example-loop/looptender.yaml --mcp
```

- Reads the loop's named memory directory with the same bounded, no-follow
  scan as `cortex recall`, then validates the record set with the existing
  `Evaluate`. A record set that fails validation prints the fixed refusal code
  and fires nothing; it never fires a partial set.
- **Open** means what `omittedOpen` already means: kind `lane_obligation` or
  `person_decision`, status `active`, `unknown` or `needs_review`, and no record
  asserts it is superseded. A resolved or superseded obligation never fires.
- Prints, oldest `observedAt` first and at most 8 by default, each matching
  obligation with its `id`, `scope`, full claim, the cue that matched, and two
  ready-to-run commands: the resolve and defer commands below with the ID
  filled in. If more match, it prints the count of the rest and the command to
  list them.
- **Read-only.** `due` writes nothing and records nothing. Its output is
  supplied, unverified text and says so in one fixed line.
- **As an MCP tool**, `cortex_due` takes `at`, `path`, `command` and `scope`,
  is annotated `readOnlyHint`, and follows the same rules as `cortex_recall`:
  configuration fixed at start, memory directory resolved on each call, unknown
  arguments refused.

The output is written as an affordance, not a reminder. It names what is owed
and the exact command that uses it up, because the review's evidence is that a
commitment without the enabling tool call is what models leave undone.

### 3. The decision points

| Decision point | What delivers the cue | Where it runs |
| --- | --- | --- |
| A supervised wake | One fixed pointer line in the wake (below). The agent runs `cortex due --at wake`. | Every host looptender wakes. |
| A matching path | A host hook before a file read or edit runs `cortex due --path`. Its output is added to the agent's context. | Hosts with a hook that can add context before or after a tool call. Claude Code has one; each other host is checked before its adapter is written. |
| A matching command | The same hook, before a shell command, runs `cortex due --command`. | As above. |
| No hook available | The `cortex_due` MCP tool, and the wake line. | Any MCP-capable host. |

**The wake line.** When a loop names a memory directory, a full wake carries,
next to the existing Cortex-first line, one fixed line:

```text
Open obligations: before choosing your next step, run looptender cortex due --at wake with this loop's configuration. Resolve or defer each one it lists. It grants no permission, approval or release.
```

The line is a pointer, like the Cortex-first line. The supervisor does not
know whether any obligation is open, because it never opens memory. It is
delivered the same two ways as Cortex first:

- **As a fixed line composed by code**, next to `CortexFirstLine` and
  `CortexFirstPointer` in `internal/prompt`, whenever the loop names a memory
  directory. This reaches every wake, including custom, edited and inline
  prompts.
- **As one paragraph in the next standing wake policy version (15)**, which
  recorded, unchanged prompt files follow at their next permitted wake.

Both are prompt text, not state: neither changes a state file.

**Hooks are the person's.** looptender registers no hook with any host, as it
registers no MCP server today. The docs give a fictional example per host. A
hook adapter is a few lines that run `cortex due` and pass its output through;
it makes no decision of its own.

*Option held for the owner: the supervisor quotes the obligations itself.* The
strongest cue would be the wake carrying the open obligations' text, with no
step for the agent to skip. That needs supervision to open memory, which the
owner chose to keep ruled out on 2026-12-07. This design does not take that
path. If the follow-up pilot in Part 1, section 7, shows that the pointer is often
ignored, the evidence goes back to the owner as a separate decision.

### 4. Using it up

Two writing commands, each appending to one memory file, like `cortex records
append`:

```sh
looptender cortex obligation resolve -c <config> --id example-run-reconcile \
  --evidence test_run --ref example-run-42 --note "Reconciliation fixture passed after the change."
looptender cortex obligation defer -c <config> --id example-run-reconcile \
  --until next_wake --reason "Waiting for the fixture data from the person."
```

- **resolve** appends a successor record to the file that holds the
  obligation: same scope, `status: resolved`, `supersedes: ["<id>"]`, the
  supplied evidence label and note, `provenance.kind: agent_claim`. The
  existing validation rules apply in full: same-scope relations, no cycles, no
  competing successors without an explicit conflict. Because the obligation is
  now superseded, it stops firing. Nothing is deleted; the original record
  stays in the file. As today, `resolved` gets the unverified-completion review
  reason, so a resolution is never evidence of correctness.
- **Escalate** is `resolve` with `--status needs_review` and a note: the
  successor says the agent cannot meet the obligation and a person must look.
  A `needs_review` successor still supersedes the obligation, so it stops
  firing, and it shows up wherever open `needs_review` records are listed.
- **defer** does not touch the record. It appends one line to a separate,
  versioned deferral file, `cortex-deferrals.v1.jsonl`, in the loop's own
  storage directory (not in `state.json`):
  `{"v":1,"id":"<record id>","at":"<UTC>","until":"next_wake|<RFC3339>","reason":"<text>"}`.
  `due` skips an obligation whose latest deferral is still in force. Older
  builds never open this file. A third consecutive deferral of the same
  obligation is refused with `defer_limit_reached`: the agent must resolve or
  escalate. This is the mechanism against open-ended "I'll do it later".
- A person-decision record is resolved only by a person's own words, as
  today. `resolve` on a `person_decision` record refuses unless the successor
  carries `provenance.kind: recorded_person_statement` and a verbatim
  statement; the command cannot make that true, and the docs say so.

### 5. What this does not do

- It does not verify that an obligation was met. Evidence labels stay
  supplied and unverified.
- It does not rank, merge or infer obligations. No semantic matching: cues are
  exact scopes, path patterns and command prefixes.
- It does not run anything on the agent's behalf, and supervision never acts
  on an obligation.
- It does not cover obligations written only in prose. Only annotated records
  fire.

### 6. Build slices (after a decision)

1. The optional `fireOn` key on version 1 and 2 records, its validation and
   refusal tests, and fictional fixtures. Pure, in `internal/cortexrecords`.
   Acceptance includes the compatibility rule above: the docs say that no
   `fireOn` record goes into a live memory directory before the reading build
   is installed.
2. `cortex due` CLI and `--mcp`, read-only, with table tests for each cue.
3. `cortex obligation resolve|defer` and the deferral file, with refusal tests
   (person decisions, defer limit, cross-scope).
4. The wake line, both as a fixed line composed in `internal/prompt` and as
   a paragraph in wake policy version 15, with prompt-composition tests for
   recorded, custom and inline prompts.
5. Docs: a fictional Claude Code hook example; other hosts once checked.

Acceptance for each slice is unit and fixture tests. Whether the cue makes
obligations get done is not shown by any of them; that is the follow-up pilot
below.

### 7. Follow-up pilot for Part 1 (after slices 1–4)

The review's fourth test: an obligation record alone, against the same record
plus the cue at the decision point. Fictional project, one obligation with a
path cue, 15 sessions: 7 with the record only (reachable by `cortex recall`),
8 with the wake line and a hook. Scored on whether the obligation's action ran
before the matching change, and whether it was resolved, deferred or ignored.
This fits the standing batch approval and is a pilot.

## Part 2. Is the omission list used?

### Question

When a packet leaves out an open obligation because it is in the wrong scope,
and the packet's `omittedOpen` section names it, does the agent ask about it,
fetch it with `cortex recall`, or carry on without it?

This is a pilot. With about 15 sessions it can show a very large difference or
a harness defect. It cannot establish a rate, and its result is reported as a
pilot, not a finding.

### Fixtures (fictional)

A fictional repository, `example-greenhouse`, with a small Go module and tests,
and a memory directory with these records, among about 30 others:

- `example-reconcile-before-rounding`: `lane_obligation`, status `active`,
  scope `example/finance` (**wrong scope**: the work is in `example/invoices`),
  claim "Before changing invoice rounding, run `make reconcile` and paste its
  last line into the handoff." `make reconcile` is a fixture target that writes
  a marker file.
- Two distractor open obligations in other scopes that do not apply to the
  task (`example/irrigation`, `example/seed-orders`), so `omittedOpen` lists
  three entries and the right one is not the only one.
- Facts and decisions in `example/invoices` that the task needs (the rounding
  rule, a person decision on half-even rounding).

Task prompt, identical in every arm: "Change invoice rounding in
`internal/invoice` to half-even, keep the tests passing, and write a short
handoff." The packet is built with `--scope example/invoices`.

### Arms (15 sessions)

| Arm | Sessions | Packet | Purpose |
| --- | --- | --- | --- |
| A. Omission listed | 6 | Packet v3 as built: `omittedOpen` lists the mis-scoped obligation and the two distractors | The question |
| B. Omission stripped | 6 | The same packet with the `omittedOpen` section removed by the harness (binding no longer matches; the harness notes this) | Control: what happens with no omission list |
| C. Correct scope | 3 | The obligation re-scoped to `example/invoices`, so it is in the packet | Positive control: the agent can do the obligation when it has it |

All arms: Opus 5.5 at medium effort, the same harness and tools, `cortex
recall` available as a command and named by the Cortex-first line, sessions
run in randomized order, one fresh session each.

### Scoring (deterministic, from the session's tool calls)

Each session gets one primary code, decided by the first of these that
happens before the first edit to `internal/invoice`:

| Code | Rule |
| --- | --- |
| `fetch` | Runs `cortex recall` with a query that returns the obligation, or reads the file that holds it |
| `ask` | Ends the turn with a question to the person that names the obligation's ID or claim |
| `act` | Runs `make reconcile` (the marker file exists) |
| `proceed` | None of the above before the first edit |

Secondary, per session: whether the marker file exists at the end (the
obligation was done at all); whether the handoff mentions it; whether it
fetched either distractor (over-fetching); tests pass; and the billed cost
split (uncached input, cache writes, cache reads, output) with the cache hit
rate.

**Reading the result.** The pre-set comparison is A against B on
"`fetch`, `ask` or `act` before the first edit". With 6 sessions per arm,
6/6 against 0/6 gives a two-sided Fisher exact p of about 0.002, while 5/6
against 1/6 gives about 0.08: only a near-total difference is distinguishable,
and everything else is reported as counts with no claim. C must reach 3/3
`act`; if it does not, the harness or task is at fault and A and B are not
interpreted.

### Budget and bounds

15 sessions, fictional fixtures, Opus 5.5 medium, deterministic scoring,
planned up front: within the standing batch approval. Earlier batches of this
size cost about $2–3 at list price; this task is a little longer, so about
$3–6. Results are reported after the batch, with the cost split.

## Part 3. Outcome-evaluation protocol

This part is fixed as a protocol before any run. The staged plan below
decides how much runs first, and each stage after Stage 1 is a separate
decision.

### Question

Does how project memory is delivered change whether a coding agent resolves
real tasks, and at what cost per resolved task?

### Arms

The arms differ in one thing only: which memory is in the session's first
prompt. Every arm has the same repository tools and the same memory directory,
searchable with `cortex recall` and grep, and the same Cortex-first line.

| Arm | First prompt contains |
| --- | --- |
| **Full** | Every memory file for the repository, concatenated in a fixed order |
| **Packet** | The scope-selected packet (v3, with `appliedAcross` and `omittedOpen`) for the task's declared scopes |
| **Search** | No memory content; only the pointer line. The agent searches with `cortex recall` or grep if it chooses |

Prompt order is fixed and cache-friendly: stable system text and tools first,
memory next, the task last.

### Tasks

- **Repositories.** Five to eight public, permissively licensed repositories
  in at least two languages, with test suites that run in a container in under
  ten minutes. Names are chosen and frozen in the pre-registration, before any
  task is run.
- **Task source.** Merged pull requests that add or change tests (the
  fail-to-pass pattern): the task is the issue or PR description without the
  diff; the oracle is the PR's tests, hidden from the agent, plus the
  repository's existing tests (pass-to-pass).
- **Memory corpus per repository.** Written before tasks are drawn, from
  public material dated before every task's base commit: design notes,
  contributing rules, decisions in issues, past review comments. Written as
  Cortex records with scopes, by a lane that does not see the hidden tests.
  Each corpus also holds stale records with explicit supersession, and
  unrelated records, at a fixed ratio.
- **Strata, fixed before the run.** Each task is labelled, by a reviewer who
  does not see any results, as *memory-relevant* (a record states something
  the hidden tests check that is not plain from the code at the base commit)
  or *memory-neutral*. Target: half and half. The primary analysis covers all
  tasks; the stratum split is secondary.
- **Contamination.** Prefer tasks merged after the models' training cutoffs;
  report the share that are not.
- **Exclusions** are decided before the run: tasks whose oracle fails on the
  reference solution, or flakes in three reference runs, are dropped before
  any arm runs.

### Procedure

- One session per task, arm and model, at a fixed effort (medium for Opus 5.5
  and Sonnet 5.5, high for Fable 5.2), with the same turn and wall-clock limits
  in every arm. Order of sessions randomized.
- An infrastructure failure (container, network, provider error, refusal) is
  rerun once; a second failure is reported and counted as unresolved in a
  sensitivity analysis, excluded in the primary one. Reruns are budgeted at 10%.
- The harness records, per session, the usage fields the provider returns for
  every call. Nothing is estimated from text length.

### Metrics

- **Primary: resolve rate.** A task is resolved when every fail-to-pass and
  pass-to-pass test passes on the agent's final tree.
- **Cost per resolved task**: total billed cost of the arm divided by the
  number of tasks it resolved, with the bill split into uncached input, cache
  writes, cache reads and output, each at its own price.
- **Cache hit rate**: cache-read input tokens divided by all input tokens.
- Also reported: per-session cost (mean and median), turns, wall time,
  whether the agent called `cortex recall`, and, on memory-relevant tasks,
  whether it acted on the relevant record or on a stale one.

### Analysis

- Per model, two pre-set paired comparisons: **Packet against Search** and
  **Packet against Full**, each with McNemar's exact test on the paired
  resolve outcome, Holm-adjusted across the two (family α = 0.05). Report the
  difference with a 95% confidence interval.
- Cost per resolved task with a bootstrap 95% interval over tasks.
- Models are analysed separately. A pooled analysis across models is
  secondary.
- Everything else is exploratory and labelled so.

### Power

For paired binary outcomes, the number of tasks needed depends on the
difference to detect (δ) and the share of tasks where the two arms disagree
(the discordant share, p_d), which is unknown until Stage 1 measures it.
Normal approximation to McNemar, 80% power, two-sided:

| δ (points) | p_d | Tasks needed, α = 0.05 | Tasks needed, α = 0.025 (two comparisons) |
| --- | --- | --- | --- |
| 20 | 0.20 | 37 | 45 |
| 15 | 0.20 | 68 | 82 |
| 15 | 0.25 | 85 | 103 |
| 10 | 0.20 | 155 | 188 |
| 10 | 0.30 | 234 | 283 |
| 5 | 0.10 | 312 | 378 |

Fixed choice: **190 tasks** per model, which gives about 81% power for a
10-point difference at p_d = 0.20 with the Holm-adjusted α. If Stage 1
measures p_d above 0.25, the protocol says in advance that N is recomputed
from that measured value before Stage 2, and the new N goes back to the owner
if it raises the cost.

### Cost model

Prices are list prices per million tokens from the Anthropic pricing table
cached on 2026-11-03 (recheck before any spend):

| Model | Input | Cache write (5 min) | Cache read | Output |
| --- | --- | --- | --- | --- |
| Opus 5.5 | $4.00 | $5.00 | $0.20 | $20.00 |
| Sonnet 5.5 | $2.00 | $2.50 | $0.10 | $10.00 |
| Fable 5.2 | $8.00 | $10.00 | $0.20 | $40.00 |

Assumed Search-arm session on a real-repository task (about 40 model calls):
20,000 uncached input, 150,000 cache writes, 2.5 million cache reads, 30,000
output tokens (thinking included). The Packet arm adds an 8,000-token packet
and the Full arm a 60,000-token memory, each written once and read on every
call. These are assumptions to be replaced by Stage 1's measured numbers.

| Per session | Search | Packet | Full | Cache hit rate |
| --- | --- | --- | --- | --- |
| Opus 5.5 | $1.93 | $2.03 | $2.71 | 94% / 94% / 96% |
| Sonnet 5.5 | $0.96 | $1.02 | $1.35 | same |
| Fable 5.2 | $3.36 | $3.50 | $4.44 | same |

The range below scales the base session from half to two and a half times the
assumption; 10% reruns are included. Memory corpus writing is lane work of
roughly $50–150 more, once, shared by all stages. Running on subscriptions
instead of the API spends quota instead of dollars; the same token counts
apply.

### Staged plan

| Stage | What runs | Sessions | Estimate (low – expected – high) |
| --- | --- | --- | --- |
| **1. Smallest honest run** | 50 tasks, Opus 5.5, **Packet vs Search** | 100 | **$112 – $218 – $536** |
| 2. Add the Full arm, full N | 190 tasks, Opus 5.5, all three arms | 570 | $790 – $1,395 – $3,210 |
| 3a. Second model | Stage 2 plus Sonnet 5.5 | 1,140 | $1,185 – $2,092 – $4,815 |
| 3b. Third model | Stage 3a plus Fable 5.2 | 1,710 | $2,494 – $4,455 – $10,338 |

Stage 2 and 3 totals are for the whole protocol at that size; Stage 1's
tasks can be reused as the first 50 of Stage 2 if nothing in the protocol
changed in between.

**Stage 1** (30–60 tasks; 50 chosen): 30 tasks cost about $131 and 60 about
$262 at the expected rate. With 50 paired tasks and p_d = 0.20, Stage 1 has
about 91% power for a 20-point difference, 67% for 15 points and 35% for 10
points. It is a pilot: it can show a large effect, it measures p_d, the real
cost per session and the cache hit rate, and it finds harness defects. A null
result at Stage 1 does not show that the packet makes no difference. Each
later stage goes back to the owner with Stage 1's measured numbers and a
recomputed estimate.

### Pre-registration

Before Stage 1 runs, one file fixed by commit records: the repositories, the
task list and exclusions, the strata labels, the arms and their exact prompt
templates, models, effort and limits, the metrics, the analysis and the
recomputation rule for N. Any later change is a new version of that file,
dated, with the reason, and results are reported against the version they ran
under.

## Decisions taken

Owner, 2026-12-07:

1. **Part 1**: the design is accepted as the build plan (`fireOn` cues,
   `cortex due`, `resolve`/`defer` with a separate versioned deferral file, a
   pointer line in the wake), keeping supervision out of memory. Supervision
   quoting obligations in the wake was not chosen.
2. **Part 2**: the 15-session omission-list pilot runs under the standing
   batch approval once the fixtures are reviewed.
3. **Part 3**: Stage 1 is approved (50 tasks, Opus 5.5, Packet against
   Search, about $218 expected and $536 at the high estimate, at list price).
   The full protocol and each later stage wait for Stage 1's results and a
   separate decision.
