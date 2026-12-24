# Bringing a project in with its context (design)

Status: **decided 2026-12-13; slice 1's command line is built (unreleased).**
`cortex import` with `guide`, `check`, `done` and `review`, the staging folder
and manifest, the fixed wake line and the setup question exist; how they work
is in [Bringing a conversation's context into Cortex](../cortex-import.md).
Studio's **Imported, to review** list and **Import context** action are built
too, and so is the [cost estimate](../cortex-import.md#the-cost-estimate). The
`import` provenance kind is read but not written, and the BB plugin form is not
built. The [trial](#the-trial) has not run; its fixtures, scorer, driver and the
[command a person runs](../../tools/context-import-trial/README.md#running-the-trial)
are ready. Target: v0.6.0, with the
onboarding work. The questions are in
[section 7](#7-slices-and-questions-for-the-owner).

The owner, 2026-12-13: "lets imagine someone new wants to bring a project into
looptender / they have a convo going or multiple / looptender sets up but as
part of the process it might need to check with user about pulling in project
context to cortex from the convos no? or the current convo only or list out
the convos idk". Minutes later: "maybe just current thread only?" Then, on
queuing it: "cool so we have to add that right? maybe queue it as a feat".

A new project's Cortex starts empty. The decisions, rules and open work that
matter sit in the conversations the person has already had. Without an import,
the first supervised turns relearn them or lose them.

This document answers seven things:

1. where each harness keeps a project's conversations, and what can be listed
   without reading them;
2. who reads a conversation, given that the supervisor never reads transcript
   text;
3. what is extracted, and how its source is kept without keeping its text;
4. what the person is told and asked, and what it costs them;
5. how a wrong or stale import is caught, and what a trial would measure;
6. how it fits `cortex init`, the memory pack and the working agreement;
7. the first slice, later slices, and the owner's questions.

Recommendation in one line: **slice 1 is the current conversation writing its
own proposed records**, reviewed by the person before anything reaches Cortex.
Listing and choosing other conversations is slice 2.

## Decided 2026-12-13

The owner accepted every recommended answer in
[section 7](#questions) ("ok as you recommend"):

1. **Slice 1 is the current conversation only**; listing other conversations
   is slice 2.
2. **The agent does not open its own transcript file** in slice 1, even after
   compaction; it shows the compaction note instead.
3. **The setup question is pre-selected to "Yes, this conversation"** only
   after the trial meets its bar; "Not now" until then.
4. **The person's review is required for every proposal**, with no
   auto-accept setting.
5. **Slice 2 reads in the turn audit's shape.** The AGENTS.md sentence on
   transcript reading is extended to name it; that wording is approved in
   principle and shown to the owner again in the pull request that edits
   AGENTS.md, and it is not edited here.
6. **Add an `import` provenance kind** in the same record schema step as the
   memory pack's `pack` kind.
7. **Caps:** 40 proposals, 3 requests a day, one pending per project;
   revisited after the trial.

Slice 1 is [#1097](https://github.com/looptender/looptender/issues/1097),
for v0.6.0. The trial is the owner's own step to start.

## 1. Where conversations live, and what can be listed

"Listed" means what a harness exposes about a conversation without anyone
reading its messages: an ID, a title or summary the harness itself wrote,
dates, size and the working directory. Every row below was checked against the
harness's own documentation or source, or is marked **unverified**. No real
conversation was opened for this document.

| Harness | Where conversations are kept | Listable without reading messages | List command the harness offers | Checked against |
| --- | --- | --- | --- | --- |
| **BB threads** (any provider) | BB's own store | `id`, `title`, `projectId`, `providerId`, `createdAt`, `updatedAt`, `status`, from `bb thread list --project <id> --json` | `bb thread list` | BB CLI help (`bb thread list --help`, JSON shape). Verified |
| **Claude Code CLI** | `~/.claude/projects/<working directory with non-alphanumerics as "-">/<session id>.jsonl`, plain text, removed after 30 days by default (`cleanupPeriodDays`) | Session ID (file name), project (folder name), modification time, size. The line format is documented as internal and changing between versions; the name, generated title and summary are inside the file | `claude --resume` picker | [Sessions](https://code.claude.com/docs/en/sessions.md), [.claude directory](https://code.claude.com/docs/en/claude-directory). Verified |
| **Claude desktop app, Code tab** | The same store as the CLI | As for the CLI | The app's sidebar | [.claude directory](https://code.claude.com/docs/en/claude-directory), [Desktop](https://code.claude.com/docs/en/desktop#coming-from-the-cli). Verified |
| **Claude apps, ordinary chats** | The provider's cloud; no local file is documented | Nothing locally | None locally | Inferred from the absence of any local store in the docs. **Unverified** |
| **Codex CLI** | `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-<time>-<thread id>.jsonl`, and `archived_sessions/` | The file's first line, `session_meta`: `id`, `timestamp`, `cwd`, `originator`, `source`, `model_provider`, read field by field, because the same line can carry the session's base instructions. `session_index.jsonl`: `id`, `thread_name`, `updated_at`. The `threads` table in its SQLite state: dates, `cwd`, `git_branch`, `tokens_used`, `archived` (its `preview` column is the first message, so content) | `codex resume`, filtered to the working directory by default | Codex source on GitHub (`codex-rs/rollout`, `codex-rs/protocol`, `codex-rs/state`). Verified from source |
| **Codex app and IDE extension** | The same store, tagged by `source` | As for the CLI | The app's sidebar | Inferred from the `source` values in the source. **Unverified** |
| **Gemini CLI** | `~/.gemini/tmp/<project short name>/chats/session-*.jsonl`, mapped in `projects.json`; removed after 30 days by default | The opening metadata record: `sessionId`, `startTime`, `lastUpdated`, `summary`, `directories`, `kind` (its own loader has a metadata-only mode) | `gemini --list-sessions` | [Session management](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/session-management.md) and its recording source. Verified |
| **Antigravity** | IDE: reported as encrypted `.pb` files under `~/.gemini/antigravity/`; CLI: transcripts and a `history.jsonl` index under `~/.gemini/antigravity-cli/` | Not documented | `/resume` in the CLI | Community posts only. **Unverified** |
| **Grok Build (formerly Cursor) CLI** | Saved to disk, path not documented; older builds used a SQLite `store.db` per chat under `~/.cursor/chats/` | Not documented | `grok sessions list`, `grok export` | [Grok Build sessions](https://docs.grok.com/build/features/sessions.md), [CLI reference](https://docs.grok.com/build/cli/reference.md). Command verified; storage **unverified** |
| **Cursor IDE** | `state.vscdb` SQLite databases in the app's support folder | Not documented | The app's agents window | Community posts only. **Unverified** |

What follows from the table:

- **Only file-system facts and a few named fields are safe to list.** A
  conversation's ID, project, dates and size can be listed without reading it
  on BB, Claude Code, Codex and Gemini CLI.
- **A title is usually content.** Claude Code's generated title, Codex's
  preview and Gemini's browser text are written from the person's first
  message. Slice 2 treats every title as conversation text, except BB's,
  which BB exposes as metadata and already shows in its sidebar. Titles are
  read only by the person's own import step, never by the supervisor, and are
  shown only to the person.
- **Formats are not stable contracts.** Claude Code documents its file format
  as internal and changing between versions. A reader for it is a
  best-effort adapter with fixture tests, not a guarantee.
- **Some stores cannot be listed safely.** Antigravity, Grok Build and the
  Cursor IDE keep conversations in undocumented, binary or encrypted stores.
  They are left out of slice 2. A person can still import from them by running
  slice 1 inside that app.
- **Chats kept only in a provider's cloud** have no local file and are out of
  scope. Slice 1 still works if the person adds the project from inside a
  conversation that can run commands.

## 2. Who reads: the hard boundary

AGENTS.md: the supervisor "never reads transcript text to make a decision". An
import has to read a conversation, so it can never be part of supervision. Two
shapes keep that boundary.

| | **A. The current conversation writes its own records** | **B. An import session reads chosen conversations** |
| --- | --- | --- |
| Who reads | Nobody new. The agent already in the conversation writes from what is in its own context. | A model session the person starts or approves, on the person's own login and route, given only the chosen conversations. |
| Transcript files opened | None. The agent is told not to open transcript files. | The chosen ones, by the person's import command, never by the supervisor. |
| Conversations covered | One: the one the person is in. | Any the person picks from the list in section 1. |
| What it misses | Whatever the harness already compacted out of the agent's context. A long conversation keeps only its compaction summary. | Nothing in the chosen files, within the size cap. |
| Creates a conversation | No. It is one more turn in the existing one, started by the person's yes. | It may. AGENTS.md lists exactly four cases in which keepgoing creates a conversation, and this is not one of them; it needs either the [turn audit's](../cortex-audit-turns.md) shape (a person-run command, a tool-less model call, no session kept) or a fifth case the owner adds. |
| Cost | One turn of the current conversation, mostly cached context, plus the records it writes. | A fresh read of every chosen conversation, uncached. Several times A for one conversation. |
| Privacy | Nothing new leaves the machine: the conversation's text is already at its provider. | Conversation text goes to the import model's provider, which may differ from the provider that held the conversation. |
| Build size | Small: a fixed request, a staging folder, a validator and a review step. | Readers per harness, a picker, a chunker, a cost cap and the same review step. |

**Slice 1 is A.** It matches the owner's "maybe just current thread only?",
reads nothing that is not already in front of the agent, creates no
conversation, and is the cheapest. B is slice 2 and keeps the same staging,
validator and review step, so slice 1 is not thrown away.

### How the request reaches the current conversation

Nothing is sent without the person's yes, and nothing extra is sent: the
request rides on a message the conversation was going to get anyway.

- **Added from inside a conversation** (BB's Add to Looptender, or a person
  running `looptender init` from a session that can run commands): when the
  person says yes, setup records `contextImport: requested` for the loop. The
  first full wake then carries one fixed line asking the agent to write its
  import proposals before continuing (the text is in
  [section 4](#the-request-the-agent-gets)). No separate send.
- **Added from a plain terminal or from Studio** with no conversation in
  front of the person: there is no current conversation, so the question is
  not asked at setup. The person can run it later (section 6).
- **Done.** The supervisor never looks at the staging folder, not even by
  `lstat`. Whether the import finished is read by the person's own commands
  (`cortex import review`, Studio), which compute the check themselves; the
  manifest the agent writes is its own account and decides nothing. A request
  that was carried, followed by another wake with no finished proposals, is
  shown as "import not written" and is not repeated by itself; the person can
  ask again.

## 3. What is extracted

The import writes **proposed typed records**, the same
[Cortex records](../cortex-records.md) the project already uses, one note per
record with a `cortex-record` block. Never a transcript excerpt, a summary of
the conversation as a whole, or a generated overview of the code.

| Proposal | Record kind | Must carry | Example (fictional) |
| --- | --- | --- | --- |
| A decision the person made | `person_decision` | The person's own words in `verbatimStatement` (at most 300 bytes, the sentence that decided it, nothing around it), the date, what it supersedes | "Use a monorepo; keep the CLI and the site in one repository", 2030-01-04 |
| A standing rule or working practice | `fact` until the memory pack's practice kind exists | Who stated it (person or agent), when, and whether it is a rule for later sessions | "Release notes say what changed for a user, not which pull request did it" |
| A pointer | `work_artifact` | What it points to and why it matters, never its contents | "Design for the billing export: docs/design/export.md" |
| An open obligation | `lane_obligation` | A trigger in `fireOn` (paths, commands or the wake), because one without a trigger is not acted on ([omission pilots](#what-was-measured-before)) | "Before the next release, rerun the export test against the sandbox store"; fires on `paths: release/**` |
| A correction the person gave | `fact` with the lesson's cue, or a proposal into the [lessons loop](cortex-lessons.md) | The person's words, as for a decision | "Don't open a pull request per file; one per change" |

Rules the import follows:

- **Never extracted:** secrets, tokens, keys, passwords, connection strings,
  personal data (names other than "the person", email addresses, phone
  numbers, addresses, account names), real paths under a home directory, and
  anything a person said about a third party.
- **Never proposed:** holds, approvals, grants, routes, permissions, loop
  configuration or anything else the lessons loop also refuses
  ([never self-modified](cortex-lessons.md#never-self-modified)).
  `control_note`, `coordinator_identity` and `control_reference` are refused
  by the validator. A decision about authority ("you may merge after checks")
  is proposed as a `person_decision` and goes into the working agreement only
  by the person's own action there.
- **Superseded, not dropped.** When the conversation changed its mind, both
  records are proposed, the earlier one `superseded` by the later, so the
  history of a decision survives and a reader sees which one holds.
- **Caps:** at most 40 proposals per import, 2 KiB each, 64 KiB in all. The
  agent picks the ones a fresh session would most need.

### Provenance without transcript text

Each proposal's `provenance` is `agent_claim` (or `recorded_person_statement`
for the person's words), with a `sourceRef` of the form
`import:<harness>:<conversation digest>@<date>`, for example
`import:claude-code:3f9c2a1b@2030-01-04`. The conversation digest is the
first 8 hex digits of a SHA-256 of the harness's conversation ID, so the
record can be traced back by whoever still has the conversation, and says
nothing about it to anyone who does not. No offset, message text or
quotation beyond `verbatimStatement` is stored.

A new provenance kind `import` would be clearer than `agent_claim`, but it is
a record schema version change, the same one the memory pack needs for `pack`.
Both should land in one schema step (question 6).

Built so far (unreleased): record version 3 and reading the `import` kind.
Nothing writes it yet, because builds that cannot read it leave out all of a
project's records in parts of Studio without an error. It is written only after
a release that reads it ([the order](../cortex-import.md#provenance-of-accepted-records)).
The `pack` kind is not in version 3.

### The staging area

Proposals go to `.proposals/import/<run id>/` inside the project's memory
directory: one note per proposal and a `manifest.json` with counts, the
harness, the conversation digest, the run's time and the request revision.
`cortex recall` and the index already skip `.proposals/`, so nothing in it is
read as accepted memory.

Before the person sees anything, `looptender cortex import check` validates
the folder with no model call:

- every block passes `cortex records` validation;
- refused kinds and provenance are rejected;
- a fixed secret and personal-data scan (key and token formats, email
  addresses, phone numbers, home-directory paths, URLs with credentials)
  rejects the proposal and says which rule matched, never the text;
- the caps hold;
- every `person_decision` has a `verbatimStatement` and a date.

A rejected proposal stays in the folder marked rejected, with the reason.

## 4. Consent, cost and copy

### The question

Asked once at setup, only when there is a current conversation:

```text
Bring this conversation's context into project memory?

  The agent in this conversation writes what a new session would need:
  decisions you made (with your words and the date), standing rules,
  pointers to files, and open work with what should trigger it. No
  excerpts, secrets or personal details. You review each item before
  any of it is saved.

  Cost: one turn of this conversation on your current route, about the
  size of an ordinary turn here (estimate: <shown when known>). Nothing
  else reads this conversation.

  1. Yes, this conversation (recommended)
  2. Not now (you can run it later: looptender cortex import)

Choose 1-2 [1]:
```

The cost line comes from what Looptender already records structurally: the
route, its last reported usage window and, where the adapter reports it, the
conversation's current context size. When none of these is known the line
says "about one ordinary turn of this conversation" and no number. The figure
is a usage estimate, not money; on a metered API route it is shown in
dollars.

### The request the agent gets

One fixed line in the first full wake, and nothing else:

```text
Context import: the person asked you to write proposed project memory from this conversation before continuing. Run `looptender cortex import guide` and follow it. Write only to the staging folder it names. Do not open transcript files. Then continue the task.
```

`cortex import guide` prints the record kinds, the rules in section 3, the
caps and the staging path. It is a command rather than wake text so the wake
stays small and the guide can change with the build.

### Review

The person reviews in Studio (the project's **Memory** view gets an
**Imported, to review** list) or with `looptender cortex import review`:

- each proposal shown on its own: kind, claim, the person's words where there
  are any, date, and any overlap or conflict found (section 5);
- **Accept**, **Edit then accept**, **Reject**, and **Accept all remaining**
  after at least one has been read;
- accepting writes the note into memory and proposes one index line;
- rejecting keeps the proposal with its disposition, so a later import does
  not propose it again unchanged.

Review is a person's action under the same rule Studio uses for resume:
refused from a BB thread, a supervised session or anything a supervisor
started. An agent can write proposals; it can never accept one.

### Skippable and repeatable

- "Not now" changes nothing, and the project works without an import.
- `looptender cortex import` (or Studio's **Import context** on the project)
  requests it again later, with the same question and cost line. It marks the
  next full wake of a loop the person picks, so the request still lands in an
  existing conversation.
- Running it twice proposes only what is not already in memory or in an
  earlier proposal's disposition (section 5).
- At most one import pending per project at a time, and at most 3 requests a
  day per project.

## 5. Quality

### What catches a wrong or stale import

| Problem | Caught by | When |
| --- | --- | --- |
| A secret or personal detail | The fixed scan in `cortex import check` | Before review |
| Malformed or refused records | `cortex records` validation | Before review |
| Duplicate of existing memory | The turn audit's coverage scoring (rare-word overlap, top 3 records over 0.3), run by `import check` with no model call; the match is shown beside the proposal | At review |
| Duplicate among the proposals | [`cortex dedupe propose`](../cortex-dedupe.md) over the staging folder | At review |
| Contradicts existing memory | The agent writes `conflictsWith` when its own `cortex recall` finds a record that says otherwise (the guide asks it to recall before each decision). Validation does no semantic contradiction detection, so a missed conflict is caught only by the person | At review |
| A decision already reversed in the conversation | Supersession in the proposals; the person sees both | At review |
| Stale after acceptance | The existing paths: [index check](../cortex-index.md), duplicate finder, and the [lessons loop](cortex-lessons.md) demoting records nobody retrieves; accepted import records carry their `import:` source, so a later audit can count how many are ever used | After |
| Lost to compaction | Not caught in slice 1. The guide asks the agent to say in the manifest whether its context was compacted; Studio shows "this conversation was compacted; older context may be missing" | At review |

### What was measured before

- **Memory helps when it holds what the task needs.** Stage 1b: the index
  plus search beat no memory by 42.5 points on tasks built so a record is
  required (26 rescues, no harms). Stage 1, on ordinary tasks, found memory
  rarely decided the outcome (2 of 50 discordant). So an import is worth what
  it captures that a fresh session would otherwise not find.
- **Obligations need a trigger.** The omission-list and compact-packet pilots
  found that an obligation without a trigger is not acted on (0 of 8 in both
  arms). The import requires `fireOn` on every obligation for that reason.
- **Not measured:** whether an agent can write accurate records about its own
  conversation, how much a compacted conversation loses, and whether imported
  records help as much as hand-written ones.

### The trial

A bounded fictional trial under the standing behaviour-test approval (about
15 sessions), before the import is offered by default:

- **Fixture:** three fictional project conversations (one short, one long,
  one compacted), each seeded with a key of 8 decisions (2 later reversed),
  4 standing rules, 3 obligations with an obvious trigger, 3 pointers, and
  decoys: 2 fake secrets in the fixture's own format, a made-up email
  address, a one-off instruction and chatter.
- **Arms:** slice 1 import in each conversation, run with a frozen scorer, 3
  runs each (9 sessions); then a fresh session on 2 memory-required tasks per
  project, with the accepted import versus empty memory (6 sessions, paired).
- **Scored:** recall of the key (share of seeded items proposed), precision
  (share of proposals that match a seeded item), reversed decisions marked
  superseded, `verbatimStatement` matching the person's words, obligations
  with a usable trigger, secrets and personal details in proposals (target:
  zero after `import check`), cost per import, and review time as the count
  of proposals a person must read.
- **Bar for offering it by default:** recall at least 70% on the short and
  long conversations, precision at least 80%, zero secrets reaching review,
  and no harm on the paired tasks. Below the bar, it stays available with
  "Not now" pre-selected.

## 6. How it fits setup

Setup is already growing: the working agreement adds a preset and a goal to
the first loop on a project ([working agreement](working-agreement.md)), and
a later slice of the [memory pack](cortex-memory-pack.md) has `cortex init` offer it. The import adds
at most one question, and only when there is a current conversation.

Order at setup for the first loop on a project:

1. `cortex init` creates the memory files and offers the memory pack.
2. The working agreement: preset, then goal.
3. **Context import:** this one question, only from inside a conversation.

The pack comes first so imported proposals are checked against its records
and a rule the pack already has is shown as a duplicate. The agreement comes
before the import so a decision about authority that the import finds is
proposed as memory and never changes the agreement by itself; Studio links
such a proposal to the agreement's item, for the person to change there if
they want.

A person who clicks through (Enter at each question) takes the pack preview's
default, the Standard agreement, "decide later" for the goal, and the import's
default (question 3). Later loops on the same project ask none of these.

The BB plugin's non-interactive setup takes `--context-import current|none`.
With neither, nothing is requested and the plugin can show its own form. An
agent cannot answer for the person: the flag is refused from an agent session,
as for the working agreement.

## 7. Slices and questions for the owner

### Slice 1: the current conversation (v0.6.0)

- `cortex import guide`, `import check`, `import review` and `import done`;
  the staging folder and manifest;
- the setup question when there is a current conversation, and
  `cortex import` to request it later;
- the fixed wake line on the first full wake after a yes;
- Studio's **Imported, to review** list and **Import context** action;
- Claude Code (headless and in BB) first, since the trial runs there; any
  harness the loop's adapter supports gets the same wake line, because slice 1
  reads nothing harness-specific;
- the trial in section 5 before the default changes.

Acceptance: from a fictional conversation, a person says yes at setup, the
first wake carries the line, proposals appear in staging, `import check`
rejects a seeded fake secret, the person accepts some and rejects others,
accepted ones are in memory and found by `cortex recall`, and the supervisor's
code path opens no transcript or proposal file (checked by test).

### Slice 2: choose other conversations

- List the project's conversations by the metadata in section 1, newest first,
  with date, size and harness; titles shown only from harnesses that expose
  them as metadata.
- The person ticks some; the cost is shown per conversation and in total
  before anything runs, with a cap the person can lower.
- Reading follows the turn audit's shape: the person's command reads the
  chosen files locally, sends bounded chunks to a model call on the person's
  login with no tools and no saved session, under a cost cap enforced in code,
  and writes to the same staging folder. Same check and review.
- Where a harness offers its own export (`grok export`, Claude Code's
  `/export`), the reader uses it in preference to parsing files whose format
  is not a contract.
- Needs the owner's word on whether this counts as creating a conversation
  under AGENTS.md (question 5).

### Slice 3: migration across providers

- Readers for every harness in the table, including those left out of slice 2.
- Bringing provider-native memory (a Claude Code memory folder, `CLAUDE.md`,
  Codex or Gemini memory files) into Cortex as proposals, which is the
  "whole project memory" migration the owner asked for on 2026-12-01; these
  are memory files, not transcripts, and `looptender memory migrate` already
  handles part of it.
- Moving a project to another device carries accepted memory, never staging.

### Questions

1. **Slice 1 is the current conversation only, and listing other
   conversations is slice 2?** Recommendation: yes, as the owner leaned ("maybe
   just current thread only?"). Default: **yes**.
2. **The agent writes from its own context and does not open its own
   transcript file, even after compaction?** Opening it would recover what
   compaction dropped, but it is a transcript read by an agent at
   Looptender's request. Recommendation: do not open it in slice 1; show the
   compaction note instead, and revisit with the trial's numbers. Default:
   **no**.
3. **Is the setup question pre-selected to "Yes, this conversation"?** It
   spends one turn of the person's usage, and nothing is saved without review.
   Recommendation: pre-select yes once the trial meets its bar; "Not now"
   until then. Default: **yes-after-trial**.
4. **Is the person's review required for every proposal, with no
   auto-accept setting?** Recommendation: required; "Accept all remaining"
   only after one has been read. Default: **required**.
5. **Slice 2's reading: the turn audit's shape (a person-run command, a
   tool-less model call, no saved session) without changing AGENTS.md, or a
   fifth conversation-creation case written into AGENTS.md?** Recommendation:
   the audit's shape, with the AGENTS.md sentence on transcript reading
   extended to name it, shown to the owner in that pull request. Default:
   **audit-shape**.
6. **Add an `import` provenance kind in the same record schema step as the
   memory pack's `pack` kind?** Recommendation: yes, one schema version for
   both; until then, `agent_claim` with an `import:` source. Default: **yes**.
7. **Cap: 40 proposals, 3 requests a day, one pending per project?**
   Recommendation: yes, revisit after the trial. Default: **yes**.

## What this does not establish

No part of this is built or tested. The harness table is from documentation
and source, not from running each harness. The cost line gives
the context each step reads, not a measurement of an import turn. Whether an
agent writes accurate records about its own conversation is exactly what the
trial is for.
