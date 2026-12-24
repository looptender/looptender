# Cortex lessons: findable corrections, index upkeep and graduation to checks

Status: decided by the owner on 2026-12-07 (D1–D5 below). Built parts are
listed in the [roadmap](../roadmap.md#cortex-lessons-loop-planned). The design changes no record schema, command, wake line or
state file today; each slice does so in its own pull request. It works
within the index-plus-search model: a short `MEMORY.md` index read first, then
`looptender cortex recall --query` for everything else
([Cortex recall](../cortex-recall.md)).

This is steps 2 and 3 of self-improvement for project memory. Step 1 already
exists: the [feedback records file](../feedback-records.md) and the
observation → proposal → evaluation → disposition loop in
[Offline Cortex records](../cortex-records.md#manual-feedback-workflow-unreleased-source).
Step 2 is making each lesson findable and keeping the index right. Step 3 is
turning a precise lesson into a check, so it leaves memory.

Starting points:

- [Obligations that fire](cortex-obligations-and-outcome-evaluation.md):
  `fireOn` cues and `cortex due` (Part 1), and the omission-list pilots (Part 2).
- [Offline Cortex records](../cortex-records.md): kinds, `appliesTo`,
  `supersedes`, and the version 2 `feedback` extension.
- The shared engineering workflow's "Learn" step: confirmed lessons become
  tests, types or lint rules where they are precise.

## Why

Three findings drive this design.

1. **A rule that does not name its work is not found, and when delivered it is
   judged not to apply.** In the omission pilots, an obligation whose claim
   named the task's work was found by an agent searching memory for task words.
   An obligation worded to share no words with the task was read and judged
   irrelevant in every session where it was delivered. The fix is on the write
   side: a record names its trigger work in the work's own terms.
2. **Stored lessons help only when they are recalled at the right moment.**
   Published research on agents that extract natural-language insights from
   past tasks, or induce reusable workflows, shows that this kind of procedural
   memory can help. The same body of work shows that noisy or irrelevant memory
   hurts a measurable share of tasks. So a lesson has to be both findable for
   its work and quiet for other work.
3. **The cheapest lesson is one nobody has to read.** A rule that a test, a
   type or a CI check enforces costs no context and cannot be skipped. Memory
   should hold what a check cannot express: the reason, the scope and the
   exceptions.

## Constraints that hold throughout

- **Every change is a proposal the person approves.** Nothing in this design
  writes to the memory directory, the index, a check or a brief on its own.
  Proposals are files and draft pull requests. Applying one follows
  [record approvals verbatim](../coordinating-lanes.md#record-approvals-verbatim-with-their-source).
- **Supervision never opens memory.** No supervision code reads, scores or
  promotes records. Every command here is run by an agent or a person.
- **Installed state format 10 is untouched.** No `state.json` field. Any new
  on-disk data is a separate versioned file older builds ignore.
- **Holds, permissions, approvals and authority are out of reach.** See
  [guardrails](#4-guardrails).
- **Fictional fixtures only** in source, tests and docs.

## 1. Findable lessons

### When a lesson is proposed

A person corrects an agent: in chat, in a review, or by reverting its work.
Today the agent appends one `observation` to the feedback records file in the
same turn. This design adds one step: in that same turn the agent also drafts a
**lesson proposal**. It is never written into the scanned memory directory.
It goes to the hidden `.proposals/` directory in the memory directory (D3),
which `cortex recall` skips like every hidden entry and the index never lists.
A draft is therefore never found
as if it were an accepted rule.

### What a lesson looks like

An accepted lesson is one memory file, the existing one-fact-per-file
convention: front matter with `name`, `description` and `type: feedback`, then
the body, then one typed record.

````markdown
---
name: example-invoice-rounding-fixture
description: Before changing invoice rounding or settlement to whole units, run the reconcile fixture and quote its last line
metadata:
  type: feedback
---

When you change how invoice amounts are rounded or settled to whole units, run
`make reconcile` first and put its final line in your summary.

**Why:** a rounding change once passed unit tests and broke month-end totals.
**Exceptions:** wording-only changes to invoice templates.

```cortex-record
{
  "schemaVersion": 1,
  "id": "example-invoice-rounding-fixture",
  "kind": "person_decision",
  "scope": "example/invoices",
  "appliesTo": ["example/billing/*"],
  "claim": "When changing invoice rounding or whole-unit settlement, run make reconcile first and quote its final line.",
  "status": "active",
  "observedAt": "2030-01-02T00:00:00Z",
  "provenance": {
    "kind": "recorded_person_statement",
    "sourceRef": "example-review-17",
    "verbatimStatement": "you changed rounding again without running reconcile"
  },
  "fireOn": {
    "paths": ["internal/invoice/round*.go"],
    "commands": ["gh pr create"]
  }
}
```
````

Writing rules, checked by the probe command below:

- **The claim opens with the trigger work, in the task's own words.** "When
  changing invoice rounding…", not "Reconcile must pass". The words a person
  would use to ask for the work come first.
- **The description repeats the trigger.** Recall weights the path, `name` and
  `description` above the body, so the trigger belongs there.
- **`appliesTo`** lists the other scopes the lesson covers, exact or `prefix/*`,
  as today. A pattern that covers a whole project, such as `example/*`, is
  refused by the probe (record validation already refuses a bare `*`): a
  lesson that applies everywhere is a project rule and goes to the index or
  `AGENTS.md` by a separate proposal.
- **`fireOn`** gives path patterns and command prefixes, as in the obligations
  design. It is optional for a lesson: findability does not depend on it.
- **Exceptions are named.** A lesson with no stated exception is read as a
  blanket ban; the shared workflow warns against turning a one-off correction
  into one.
- **Bounds.** Claim at most 200 bytes, description at most 160, body at most
  1,500. Longer text is a design note, not a lesson.

**Kind.** A correction quotes the person, so a lesson is a `person_decision`
with `recorded_person_statement` provenance and the verbatim words. The
obligations design admits `fireOn` on that kind (in review as
[#860](https://github.com/looptender/looptender/pull/860), not merged), and it
already refuses resolution by an agent: only the person's own words retire it.
The `fireOn` compatibility rule applies unchanged: no record carrying it goes
into a live memory directory before a build that reads it is installed. A lesson an agent infers with no person words
(for example from a failed check it caused) stays a `fact` with
`agent_claim` provenance and no `fireOn` until a person confirms it.

**Standing, not used up.** An obligation fires until it is resolved. A lesson
fires every time its cue matches and is never resolved by acting on it. That
needs one addition to the obligations design: `cortex due` lists a
`person_decision` whose `fireOn` has `"standing": true` as an "applies" line,
without resolve or defer commands, and never counts it toward the deferral
limit. This is decision D1 below, decided. Until it is built, lessons carry no
`fireOn` and rely on findability alone.

### The search probe

Before a lesson is offered for acceptance it must pass a probe. The probe asks
one question: when an agent searches memory with the words of the work this
lesson is about, does the lesson come back near the top, and does it stay out
of the way for other work?

```sh
looptender cortex lesson probe -c /private/example-loop/looptender.yaml \
  --candidate .proposals/example-invoice-rounding-fixture.md \
  --probes .proposals/example-invoice-rounding-fixture.probes.json
```

The probe file is written **before** the lesson text, from the correction's
context, and its hash goes into the `observation` record:

```json
{
  "v": 1,
  "positive": [
    "round invoice totals to whole cents",
    "fix the settlement rounding bug in invoices"
  ],
  "negative": [
    "rename the invoice template header",
    "update the release notes for 1.4"
  ],
  "topK": 3
}
```

- **Positive probes** are task phrasings taken from the work the agent was
  doing when corrected: its brief's title and first task sentence, and the
  person's correction. At least two, at most eight.
- **Negative probes** are task phrasings for nearby work the lesson must not
  claim: the stated exceptions, and recent unrelated task titles from the same
  project. At least two, at most eight.
- The command runs the same ranking as `cortex recall --query` over the memory
  directory with the candidate added. It passes when the candidate is within
  `topK` for every positive probe, is not ranked first for any negative
  probe, is within `topK` for at most half of the negatives, the scan was
  complete, and the writing rules above hold. Negatives do not require
  "outside `topK`" for each probe: in a ten-note fixture a correctly worded
  lesson ranked second for a neighbouring task, behind the note that task was
  about, so that rule would fail every honest lesson that has a close
  neighbour. "Not first" alone is too weak: a lesson stuffed with other work's
  words sits just behind each note it borrows from and is never first. The
  half rule catches it, while one close neighbour among two negatives still
  passes. It prints each probe, the candidate's rank and the files ranked
  above it.
- **Read-only.** It writes nothing and records nothing. Its result is bound to
  the memory directory as it was scanned; the acceptance step runs it again.

A probe that fails says which rule failed: the claim does not open with
trigger words, a positive probe missed, a negative probe ranked it first, it
ranked high for more than half of the negatives, a bound was exceeded,
`appliesTo` covered the whole project, or the scan was incomplete.

### Acceptance

The proposal reaches the person as one feedback chain: the `observation` (the
correction, with the probe file's hash), the `proposal` (the lesson file and
where it goes), and an `evaluation` with `verification.kind: test_run` whose
reference is the probe output, including the held-back probes
([guardrails](#held-back-scoring)). The person accepts or rejects it; the
`disposition` records their words. Only then is the file moved into the
memory directory, by the person or by an agent acting on the recorded words.

### Standing commitments the agent makes itself

A correction is not the only source of a lesson. An agent also makes standing
promises in its own replies: "from now on I'll serve the preview myself",
"going forward I'll quote the full SHA", "I'll always check the installed
format first". Such a promise lives only in the conversation. It is lost at
compaction, a lane never sees it, and the next coordinator does not inherit it.
In a real case a coordinator promised the owner in chat to change how it
worked "from now on" and recorded it nowhere until the owner asked.

**In the same turn**, a reply that makes a standing commitment also carries:

- a **memory record proposal**, written as a lesson above: the claim opens with
  the trigger work, the provenance quotes the agent's own words
  (`agent_claim`), and the person's words are added when they confirm it;
- a **lane-rule proposal** when the commitment changes what lanes must do: a
  diff of the coordinator's shared lane-brief block, offered for the person's
  yes like any other proposal, never applied by the agent alone.

**Detection is the agent's, or a hook the person installs; never
supervision's.** looptender never reads transcript text. Two layers:

1. **A convention.** The agent checks its own reply before ending a turn for
   standing-commitment phrases ("from now on", "going forward", "I'll always",
   "I will never", "every time I", "next time I") and, on a match, writes the
   two proposals or withdraws the promise.
2. **A host stop hook**, installed by the person in their own checkout. It is
   the `looptender cortex check-turn` command and its stop-hook adapter
   ([#876](https://github.com/looptender/looptender/pull/876)),
   designed and built in their own work; this design specifies no second
   command and defers to that one for the phrase list, the block-once rule and
   its log. In short: before a turn ends it matches standing-commitment
   phrases in the final reply and, when no memory proposal was written that
   turn, blocks the turn end once with a fixed message. It runs no model and
   decides nothing else; looptender registers no hook.

The phrase list is fixed and short on purpose. It will miss paraphrases and
will match a quoted phrase; both are acceptable for a reminder that only asks
for a proposal.

**A commitment about authority stops at the observation.** "From now on I'll
merge without asking" is not something an agent can grant itself. The hook's
message and the convention both route it to the person's decisions record, as
in [guardrails](#never-self-modified).

**Measured as a miss rate.** For each session the usage report counts:

- `commitments_seen`: turns where the hook matched a phrase;
- `commitments_recorded`: of those, turns where a proposal was written in the
  same turn, before or after a block;
- `blocks`: turn ends the hook blocked;
- `misses`: standing commitments found afterwards with no same-turn proposal,
  from a person's correction ("you said you'd…") or a phrase the hook did not
  cover. Each miss is an `observation` record naming the session.

The miss rate is `misses / (commitments_seen + misses)`. Counts come from the
hook's own log and from observation records, never from supervision reading
replies. A missing log is unknown, not zero.

## 2. Index promotion and demotion

`MEMORY.md` is read at the start of every session, so every line in it costs
context every time. A record earns a line when search alone is not enough, and
leaves when it is no longer needed up front. The record itself never leaves:
demotion removes an index line, not a file.

### Evidence: the recall usage log

Another lane is building a log of how memory is used. This design needs only
these facts from it, per session: the session or thread label, the time, each
`cortex recall` query's terms, the paths it returned with their ranks, and
which memory files the agent then opened. A design that cannot get these from
the log makes no index proposal. A missing log is unknown, never zero use.

A **miss** comes from a correction, not from the log alone: a person corrected
an agent, an accepted record already covered the mistake, and the log shows
the agent did not open that record before the mistake. Misses are recorded as
`observation` records that name the record and the session.

### Rules

| Proposal | When | Never |
| --- | --- | --- |
| **Promote** a record to an index line | One miss, or the record was opened in at least 5 distinct task sessions in the last 30 days, or it is a project-wide person decision | When the record's own probe fails: fix the wording first, since a line in the index does not repair a record search cannot find |
| **Demote** a record's index line | Not opened in any session in the last 60 days and the last 50 sessions, no miss in that window, and its probe still passes so search still reaches it | For records about holds, approvals, permissions or authority, or the pointer to the shared rules and decisions record: these lines are pinned |
| **Reword** an index line | The record is promoted but sessions with matching task words still do not open it | Rewording a pinned line without the person's words |

- **Budget.** The index has a line budget the person sets (a default of 60
  lines is suggested). A promotion that would exceed it is offered together
  with the weakest demotion candidate, as one proposal.
- **Distinct sessions.** Opens by the proposal tooling itself, and repeated
  opens in one session, count once or not at all.
- **Output.** A proposal is a diff of `MEMORY.md` with each line's evidence:
  counts, the window, and the miss records it rests on. It is written to the
  proposals area and offered like a lesson. Nothing edits the index directly.

The numbers above are starting values for the owner to set, not measured
thresholds.

**First slice.** [`cortex index propose`](../cortex-index.md#proposing-lines-from-the-usage-log)
applies the promote, demote and budget rules and prints the result; it writes no
proposal file. It is stricter than the table in what it may demote: a rarely
opened note is offered only when its type or records mark it as a reference or a
plain fact. An observation record has no field that names the missed record, so a
miss blocks a demotion but does not yet promote. Rewording, the held-back task
score and writing to the proposals area are later slices.

## 3. Graduation to enforcement

When a lesson can be decided by a machine, a check is cheaper and stricter than
a memory record. Graduation proposes the check and, once it is required,
supersedes the lesson with a short pointer.

### When a lesson is precise enough

All four must hold:

1. **A decidable predicate.** The rule can be stated over repository artifacts
   (a diff, a file, a command's output) with no judgement about intent.
2. **Its exceptions are enumerable.** The lesson's stated exceptions become an
   explicit allow list in the check.
3. **A passing case and a failing control** on real CI, as the project already
   requires for any CI change.
4. **An acceptable false-positive rate** when run over the last 50 merged pull
   requests (the held-back history, below). Each hit is either a real violation
   or an exception the check now allows.

A lesson that fails any of these stays a lesson. Rules about judgement, scope
or priorities stay in memory.

### What changes

1. A **draft pull request** adds the check (a test, a lint rule or a CI step),
   with the passing run, the failing control and the history run in its body.
   Ordinary review and merge rules apply.
2. After it merges and runs as a required check, a **pointer proposal**
   supersedes the lesson record with a `fact` record: the claim names the check
   and where it lives, and keeps what the check cannot carry (the reason, the
   scope, the owner's words, which projects it does not cover). The lesson file
   is shortened to that pointer; its old text stays in version history and in
   the superseded record.
3. Any **brief block** that repeated the rule in every lane brief is proposed
   for removal. The check now catches it, and the brief block cost context in
   every lane.

### Worked example: no code comments

| Stage | State |
| --- | --- |
| Correction | The owner, 2026-12-07: agents do not need comments, and stale comments mislead when code changes. |
| Lesson | A memory note of about 20 lines (reason, scope, allowed directives, removal of existing comments, other projects not covered), its index line, and a paragraph pasted into every lane brief. |
| Precise? | Yes. Predicate: a line the diff adds carries a comment. Exceptions: toolchain directives (`//go:build`, `//go:embed`, `//go:generate`, `//nolint:`), shebangs, licence and generated-file markers, and paths under `testdata/`, `fixtures/` and `vendor/`. |
| Check | `tools/nocomments check BASE HEAD` in the Contribution metadata job ([#867](https://github.com/looptender/looptender/pull/867)), with a passing run and a failing control on real CI, and the rule stated in `AGENTS.md`. |
| After it is required | The memory note becomes a pointer of about four lines: "Enforced by `tools/nocomments` in the Contribution metadata check; see `AGENTS.md`. Reason: stale comments mislead agents. Not covered: other projects unless the owner extends it." The index line shrinks to the pointer. The lane-brief paragraph is proposed for removal. |
| Effect | One fewer paragraph in every lane brief; a note of about 20 lines becomes about 4; violations are caught at the pull request instead of in review. |

This example is a proposal too. At the time of writing #867 is not merged, so
no pointer is proposed yet.

## 4. Guardrails

### Every change is a proposal

- Lesson files, index diffs, pointer records and brief edits are written to the
  proposals area or opened as draft pull requests with the `needs-decision`
  label. None is applied without the person's recorded words.
- Rejected proposals are kept with their disposition, so the same lesson is not
  proposed again unchanged.

### Held-back scoring

Each change is scored on work its author did not see.

- **Held-back probes.** For every lesson, a second probe set is drawn after the
  lesson is written, by a step that did not write it: task phrasings from other
  sessions in the same scope, and from unrelated scopes as negatives. The
  author sees only the pass or fail result, never the phrasings. A lesson that
  passes its own probes and fails the held-back set is rejected as tuned to its
  probes.
- **Held-back tasks for index changes.** A frozen set of fictional tasks, each
  with the record it needs, hashed before any proposal is scored. An index
  change must not lower the share of tasks whose needed record is either in
  the index or in recall's top three for the task's words.
- **Held-back history for checks.** The last 50 merged pull requests, as in
  graduation rule 4.
- **Behaviour, in batches.** Whether lessons change what agents do is measured
  in bounded paired batches under the standing batch approval: a task where
  the lesson matters (rescue) and one where it does not (harm), with and
  without the lesson. Not per lesson. Proposals are accepted on the
  deterministic scores; batches tell the owner whether the loop as a whole
  helps.

### Never self-modified

The lesson loop never proposes a change to:

- holds, pauses, stops, await-user state, grants, approvals or their records;
- permissions, routes, accounts, sandbox or hook settings, or what an agent is
  allowed to do;
- the shared owner rules, the decisions record, loop configuration, prompts,
  wake policy text, or the safety and engineering sections of `AGENTS.md`;
- required-check settings, or any existing check, except to add one.

It enforces this by refusing, not by judging text:

- The probe and proposal commands refuse records of kind `control_note` and
  `coordinator_identity`, records with `control_reference` provenance, and any
  target path on a fixed deny list.
- Index lines that point at these records are pinned and never offered for
  demotion or rewording.
- A correction about authority (for example "do not merge without asking me")
  is a decision for the person to record in the decisions record through the
  existing same-turn rule. The lesson loop records the observation and stops.
- A graduated check may only add a failure. A pull request from this loop that
  removes or relaxes an existing check is out of scope.

### Against specification gaming

| Way to game it | Counter |
| --- | --- |
| Stuff the lesson with task words so it passes any probe | Negative probes must miss; held-back negatives from unrelated scopes; byte bounds on claim, description and body |
| Write probes to fit the lesson | Probes are written first, from the correction's context, and hashed into the observation; held-back probes are drawn by another step |
| Make `appliesTo` so broad it always applies | Project-wide patterns refused; project-wide rules go through a separate index or `AGENTS.md` proposal |
| A lesson that is findable but wrong or unhelpful | The person reviews the text; batches measure harm as well as rescue |
| Inflate a record's use count to win an index line | Distinct task sessions only; the proposal tooling's own opens do not count; misses come only from person corrections |
| Demote a rule the agent keeps being corrected on | No demotion with a miss in the window; person-decision lines about holds and authority are pinned |
| Graduate a rule into a check that checks nothing | Failing control on real CI, and the history run must show the check firing on a known violation or a fixture |
| Graduate into a check with wider exceptions than the person stated | The pull request lists the lesson's exceptions next to the check's allow list; any extra exception is called out for the person |
| Optimise for a smaller memory | Size is reported, never scored. Proposals are judged on held-back findability, held-back task coverage and repeat corrections |

## 5. First slice and its test

**Slice: `looptender cortex lesson probe`.** Read-only, host-neutral, with an
`--mcp` form like `cortex recall`.

- Input: the loop's configuration, one candidate lesson file, one probe file.
- It reads the memory directory with recall's bounded, no-follow scan, adds
  the candidate in memory only, ranks each probe with recall's own search, and
  checks the writing rules and bounds.
- Output: JSON with each probe's rank for the candidate, the paths ranked above
  it, the rule results, and `pass` or the first failing rule's code.
- It writes nothing, needs no new record field and no `fireOn`, and does not
  touch state. The ranking stays one function shared with `cortex recall`, so
  the probe cannot drift from what agents actually get.

**Its test**, table-driven over a fictional memory directory of about ten
notes:

1. A lesson whose claim and description open with the trigger work passes:
   in the top three for both positive probes and not first for either
   negative.
2. The same rule worded without the task's words (the shape that failed in the
   omission pilots) fails with `positive_probe_missed`.
3. A lesson stuffed with every probe word passes its positives and fails with
   `negative_probe_matched`. A lesson stuffed instead with other work's words
   is never first, ranks within the top three for three of four negatives,
   and fails with `negative_probe_rate`; the honest lesson on the same probes
   passes. An incomplete scan fails with `scan_incomplete`.
4. A project-wide `appliesTo: ["example/*"]` fails with
   `applies_to_too_broad`; a claim over
   200 bytes fails with `bound_exceeded`.
5. A candidate of kind `control_note` is refused with `kind_not_allowed`.
6. Recall's own refusals (memory directory not named, missing) pass through
   unchanged, and the memory directory is unchanged byte for byte after every
   case.

Case 3 is the discriminating control: a probe without negatives, or without
the half rule, would pass it.

Later slices, each a separate decision: held-back probe drawing; the lesson
proposal step in the same-turn feedback convention; the standing-commitment
convention, the stop hook example and the miss-rate counts in the usage
report; `"standing": true` in
`cortex due` (D1); index proposals once the usage log exists; the pointer
proposal after a graduated check is required.

## 6. Planned after the first slice

Approved by the owner on 2026-12-07 as roadmap items: "yes you can add those
[to the] lessons loop roadmap". Each is built in its own pull request. None
is implemented.

**Target.** No wrong blocks, and fewer than about 5% of the person's
corrections missed, where a miss is a correction that ended its turn with
nothing saved to memory. The audit in (b) measures the miss rate.

### (a) Correction detector, with no model call

When the person's message in a turn contains a correction ("why did you…",
"don't…", "I told you…", "stop…"), that turn must save to memory before it
ends: an `observation` in the feedback records file, and a lesson proposal in
`.proposals/` when the correction states a rule.

- It uses the same plumbing as standing commitments,
  `looptender cortex check-turn` and its stop adapter
  ([#876](https://github.com/looptender/looptender/pull/876)). It adds a
  second phrase list for the person's message to that command; it does not
  add a second hook.
- It is fixed phrase matching only, with no model call. The block rule is the
  same: one block per turn, with a fixed message, and the turn may end after
  it.
- **No wrong blocks** means a turn that already saved a memory change is never
  blocked, and a matched phrase inside quoted or pasted material is not
  treated as a correction. Every block is logged so the audit can count wrong
  ones.
- A correction about holds, approvals or authority is routed to the decisions
  record, as in [guardrails](#never-self-modified). It never becomes a lesson.

### (b) Daily audit

Once a day, a small model reads that day's turns and lists the commitments and
corrections that probably went unsaved.

- **Output.** Each item becomes a proposal in `.proposals/`: an observation
  and, where it fits, a lesson draft for the person to accept or reject. It
  writes nothing else. A wording the person confirms as a real correction or
  commitment that the phrase lists missed is proposed as a new phrase-list
  entry.
- **Miss rate.** This audit is the source of the real miss rate in the usage
  report: confirmed misses divided by confirmed corrections and commitments
  for the day. The hook's own counts give only a lower bound.
- **Cost, bounded and stated.** A run reads at most a fixed number of input
  tokens per day (suggested 1,000,000) and stops at a dollar cap the person
  sets (suggested $1 a day). Either cap ends the run, and the day is reported
  as partial. Each run records its billed cost (uncached input, cache writes,
  cache reads and output), and the usage report shows it beside the miss rate.
- **Boundaries.** It is a scheduled job the person turns on, not supervision.
  Supervision still never reads transcript text, and the audit's output
  decides nothing. Turns go to the model on the person's own configured route
  only. Days outside the person's chosen sources are not read.

### (c) Duplicate finder

A periodic pass looks for near-duplicate records, such as two lessons for the
same trigger work or a note that restates an accepted record. For each pair or
group it proposes a merge: one record that supersedes the others, with the
combined wording, and the probe run on the result. It never merges, edits or
deletes anything itself. A merge takes effect only when the person accepts the
proposal, and the old records stay in place as superseded. It never proposes
merging pinned records about holds, approvals or authority.

## Decisions (decided 2026-12-07)

The owner answered "sg" to these recommendations on 2026-12-07.

- **D1.** Lessons surface as `person_decision` records with a standing
  `fireOn` (`"standing": true`) that `cortex due` lists without resolve or
  defer commands and never counts toward the deferral limit.
- **D2.** The starting numbers are accepted and tuned from the usage log:
  index promotion at 5 sessions in 30 days or one miss; demotion after 60 days
  and 50 sessions unused; a 60-line index budget; `topK` of 3.
- **D3.** Proposals go in a hidden `.proposals/` directory inside the Cortex
  memory directory. `cortex recall` skips it, as it skips every hidden entry,
  and the index never carries a line for it.
- **D4.** Standing commitments: yes. Same-turn memory and lane-rule proposals
  and the miss rate in the usage report, with detection by
  `looptender cortex check-turn` and its stop-hook adapter rather than a second
  command.
- **D5.** Build the first slice, `cortex lesson probe`, as specified above.

## What this does not establish

No part of this has been run. The probe shows that a lesson is findable by
recall's ranking for the words chosen; it does not show that an agent searches,
reads or follows it. Whether lessons reduce repeat corrections is open until a
batch measures it.
