<a id="bringing-a-conversations-context-into-cortex-unreleased"></a>

# Bringing a conversation's context into Cortex

From v0.6.0.

A new project's Cortex starts empty, while the decisions, rules and open work
that matter sit in the conversation the person already has. `looptender
cortex import` asks that conversation to write them down as proposed
[Cortex records](cortex-records.md). The person reviews every proposal, and
nothing reaches project memory unreviewed.

This is slice 1 of the [design](design/onboarding-context-import.md): the
current conversation only. Choosing other conversations from a list, and
migration across providers, are later slices and are not built.

```sh
looptender cortex import -c /private/example-loop/looptender.yaml
looptender cortex import review -c /private/example-loop/looptender.yaml
```

## Who reads what

- **Nobody new reads the conversation.** The agent already in the
  conversation writes from its own context. The request tells it not to open
  transcript files, even if its context was compacted.
- **The supervisor reads no transcript and no proposal.** It carries one fixed
  line in the next full wake and records that it did. It never opens the
  staging folder. A static test checks that the supervisor, the packages it
  uses and the commands that run it name neither the staging folder nor any
  transcript store; on macOS a second test runs the supervisor in a sandbox
  that kills it on any read of the staging folder or a transcript store.
- **Nothing the agent writes is trusted.** The command computes the check
  itself every time a person lists or reviews; it never reads a check or
  review file from the staging folder. What reaches memory is rebuilt from
  the parsed record, and only the exact bytes the person was shown.
- **Nothing new leaves the machine.** The conversation's text is already at its
  provider; the proposals and the check stay in the project's memory directory.

## Asking for it

Ask once, from an ordinary terminal or at setup:

- `looptender init` asks the question when the loop is set up on an existing BB
  thread (`--agent bb`), the only setup with a conversation already in front of
  the person. The default answer is **Not now** until the
  [trial](design/onboarding-context-import.md#the-trial) meets its bar.
  Non-interactive setup takes `--context-import current|none`.
- `looptender cortex import` asks the same question later, for the loop named
  by `-c`. `--yes` answers it with yes. `--json` prints the request.

The question:

```text
Bring this conversation's context into project memory?

  The agent in this conversation writes what a new session would need:
  decisions you made (with your words and the date), standing rules,
  pointers to files, and open work with what should trigger it. No
  excerpts, secrets or personal details. You review each item before
  any of it is saved.

  Cost: about one ordinary turn of this conversation on its current
  route. Estimate: each step of that turn reads about 84,000 tokens of
  context (reported by BB, read just now), and the turn writes at most
  64 KiB of proposals. This is usage, not money. Nothing else reads
  this conversation.

  1. Yes, this conversation
  2. Not now (you can run it later: looptender cortex import)

Choose 1-2 [2]:
```

A request is refused when:

- it comes from an agent: a BB thread, a supervised session, or a process with
  either marker among its parents. This check is cooperative, like every other
  person-only step: it reads environment markers and the process chain, and a
  determined program could hide them;
- the computer runs Windows. Looptender does not read project memory records
  there, so it could not check or review the proposals. The request is refused
  with "not supported on Windows" and nothing is recorded;
- the loop observes a session (`sessionpipe`), which Looptender does not wake
  by default ([wake options](sessionpipe.md#waking-an-observed-session-opt-in));
  the request is refused with or without them;
- the loop names no project memory directory (`looptender memory-dir set`, or
  `cortex init` and setup);
- an import is already pending on the project: requested but not yet carried,
  or written and not fully reviewed;
- the project already had 3 requests in the last 24 hours, counted over every
  registered loop that names the same memory directory.

Saying yes stores `context-import.json` in the loop's state directory, with
the conversation the loop was on when the person asked, and starts the
person's own record of that import outside the staging folder (see
[Review](#review)). Only imports with such a record are listed, reviewed or
counted as pending; a folder that appears in staging without one is ignored
and reported as not requested. Nothing is sent then:
the request rides on the next full wake. `init` applies the same pending and
daily limits.

### The cost estimate

The estimate is made from recorded sizes. It reads no transcript text and makes
no model call.

- **Where the size comes from.** `init` asks BB for the thread's
  [context size](operations.md#context-window-reading) once (`bb thread
  context`, token counts only, at most 5 seconds), only to show the question or
  when given `--context-import current`. `cortex import` and Studio's
  **Import context** use the size the loop's last check recorded for its current
  route, and ask BB nothing.
- **What the number is.** The conversation's context size, rounded to two
  figures, which each step of the import turn reads; providers usually serve
  much of it from cache. The number of steps is not known, so there is no total.
  The 64 KiB is the cap on proposals, not a prediction.
- **When it says unknown.** The line reads `Estimate: unknown` with the reason,
  and gives no number, when there is no usable reading, the last one is over 24
  hours old, or the loop's agent does not report a size (every agent except a BB
  thread). On a [metered route](api-routes.md) it says the turn costs money and
  that the amount is unknown, because Looptender has no price for the route.
- **Weekly usage.** When the loop has a `usage-watch` and it has a reading from
  the last 24 hours, `cortex import` and Studio add the account's last weekly
  percentage. It is context for the choice; no share of it is attributed to the
  import. `init` has no loop to read it from.

`init --non-interactive --json` reports it on a BB thread as `contextImport`:
`choice` (`current`, `none` or `unset`) and, with `current`, `costEstimate`.
With `--dry-run` that shows the cost and requests nothing. With `none` or no
choice, setup asks BB nothing and reports no estimate. `cortex import --yes --json` has the same `costEstimate`:

| Field | Meaning |
| --- | --- |
| `state` | `estimated` or `unknown` |
| `reason` | With `unknown`: `no_context_size`, `context_size_too_old`, `context_size_not_reported` or `metered_price_unknown` |
| `contextTokens`, `windowTokens` | The conversation's size and the model's window, unrounded; only with `estimated` |
| `sizeSource` | `reported`, or `estimated` when BB marks its own figure as an estimate |
| `readAt` | When the size was read |
| `weeklyUsage` | `usedPercent`, `readAt` and `resetsAt`, when shown |
| `text` | The sentence the question shows; do not parse it |

`init --non-interactive --context-import current` without `--json` prints the
same sentence as `Context import cost:`.

## What the agent gets

The next full wake (not a short goal reminder and not a notice-only wake)
carries one line and nothing else:

```text
Context import: the person asked you to write proposed project memory from this conversation before continuing. Run `looptender cortex import guide` and follow it. Write only to the staging folder it names. Do not open transcript files. Then continue the task.
```

The line is carried at most once. The supervisor marks the request delivered
under the loop's control lock before it sends, so a failed or repeated send
never carries it twice; if the lock is busy the line waits for a later wake. A
pause or stop holds it like any other wake.

The request belongs to the conversation it was made in. If the loop has
moved to another conversation by the time of the wake (a handoff, a move, a
session reset), the line is not carried and the import is listed as **not
sent**; the person asks again from the conversation they want. The guide
refuses to run for a request that was not carried, so no proposal names a
conversation that did not write it.

After the line is carried the import is **writing** until the loop's
following wake. Only if that wake comes and no proposals were finished is it
listed as **import not written**; it is not repeated by itself, and the
person can ask again.

`looptender cortex import guide` prints the record kinds, the rules, the caps
and the staging folder, `.proposals/import/<run id>/` inside the memory
directory, which recall and the index already skip. It creates that folder.
The guide asks for:

| Proposal | Record kind | Must carry |
| --- | --- | --- |
| A decision the person made | `person_decision` | The person's own words in `verbatimStatement` (at most 300 bytes) and the date in `observedAt`; `supersedes` when it replaced an earlier decision |
| A standing rule or practice, or a correction | `fact` | Who stated it, and the person's words where there are any |
| A pointer | `work_artifact` | What it points to and why, never its contents |
| Open work | `lane_obligation` | A trigger in `fireOn` |

Every record's `provenance.sourceRef` is `import:<harness>:<digest>@<date>`,
where the digest is the first 8 hex digits of a SHA-256 of the ID of the
conversation the line was carried to. The digest is unsalted, and it is
written to the memory folder, which may be a repository. That holds for every
route that can name its conversation: a BB thread, a headless Claude Code or
Codex session and, unreleased, an Antigravity or other ACP conversation. The check accepts only that exact
value for the import: any other source, including another conversation's
`import:` reference, is rejected (`source_ref_mismatch`). The provenance kind
is `agent_claim`, or `recorded_person_statement` for the person's words.

Each proposal file is one `cortex-record` block and nothing else: no
heading, no notes around it. A decision that replaced an earlier one is two
proposals: the earlier one with status `superseded`, and the later one listing
the earlier id in `supersedes`. The two are accepted or rejected together.

When done, the agent runs `looptender cortex import done` (with `--compacted`
if its context was compacted). It writes `manifest.json` with the counts, the
harness, the conversation digest, the time and the request, and prints the
check. The manifest is the agent's own account and is shown as such; nothing
is decided from it.

### Provenance of accepted records

An accepted record keeps the kind it was proposed with, and its `import:`
source is what says it came from an import. This build also reads the `import`
provenance kind ([record version 3](cortex-records.md#version-3-the-import-provenance-kind)),
in the cortex commands and in Studio's Memory page, but does not write it. The
check refuses a proposal that claims it (`refused_provenance`).

Writing it waits because an older build, v0.5.0 included, would show none of a
project's records in Studio's decisions and search, with no error. The order is:

1. release a build that reads the kind;
2. once every device that reads the memory directory runs that build or a later
   one, change accepting to write `import` in place of `agent_claim`.

Records accepted before step 2 are not rewritten.

## The check

`looptender cortex import check` (also run by `done`, by every listing and
before every review action) validates the folder with no model call. It
writes nothing to the staging folder. A proposal is rejected, with the rule
that matched and never the text, when:

- it is not exactly one valid [Cortex record](cortex-records.md), or the file
  has any text outside the record block;
- its status is anything but `active`, or `superseded` with a successor among
  the proposals;
- its kind is `control_note` or `coordinator_identity`, or its provenance is
  `control_reference`, `artifact_receipt` or `import`;
- its source is not an `import:` reference, or not the exact reference the
  guide printed for this import;
- a decision or a person's statement has no words, the words are over 300
  bytes, or the record has no date;
- an obligation has no trigger;
- it names a record that is neither among the proposals nor in memory;
- the fixed scan matches: private keys, common API key and token formats
  (including `sk_live_`, `glpat-` and `npm_` tokens), `password=`-style
  assignments, URLs with credentials, connection strings, email addresses
  (including `name at example dot com`), phone numbers, or paths under a named
  home directory or `~/`. The scan runs on the raw bytes and again on the
  decoded values the person will see, after JSON unescaping and Unicode
  normalisation, so `\u002d` or full-width characters do not hide a match;
- accepting it together with the passing proposals would leave project memory
  failing the record check;
- it is over the caps: 40 proposals, 2 KiB each, 64 KiB in all;
- an earlier import's review rejected the same kind and claim.

A rejected proposal stays in the folder, marked with its reasons. Its text is
never printed, by the check or by review, in text or `--json`. The check
also shows, beside each passing proposal, up to three memory files whose words
overlap its claim by at least 30%, using the turn audit's coverage scoring.
It does not detect contradictions: the agent lists `conflictsWith` from its
own recall, and the person catches the rest.

### When not all memory was read

The check compares proposals with project memory, so it says when it did not
see all of it: a `Comparison incomplete (<code>)` line in the text output and in
Studio's accept dialog, and an `unread` list in `check --json`, `done --json`,
`review --json` (inside `check`) and [Studio's document](studio-api.md#imported-memory).
Each entry has a `code`, the number of `files` when known, `acceptRefused` (not
in Studio's document) and a `text` to show as it is. The codes are those of
Studio's [unread memory](studio-api.md#memory-read-only):

| `code` | When | Accepting |
| --- | --- | --- |
| `memory_scan_incomplete` | a memory file, a folder or the memory directory could not be read | refused, with nothing written, until all of it can be read; the review offers no accept digest |
| `byte_limit` | files over 256 KiB, or past the 8 MiB that search reads in total | still works |
| `file_limit` | files past the first 512 | still works |

- An unread file may hold a record with the same id, or one a proposal refers
  to, so nothing is accepted without it. A proposal that refers to a record in
  it is listed as `unknown_reference`, and its import stays to review.
- The two limits apply only to the overlap comparison. Typed records are read
  past both of them, from every Markdown file up to 2 MiB, and an accept is
  checked against them. A file over 2 MiB is counted under `byte_limit`: no
  cortex command reads its records, so an accept is not checked against them.
- Rejecting never depends on memory and works in every case.
- Hidden files, symbolic links and folders below the fourth level are left out
  by every cortex command and are not counted here.
- The accept check keeps the [record set limits](cortex-records.md). In a
  project over them (more than 32 record files, for example), or with more than
  32 memory files and records the check already refuses, an accept is not
  checked against the existing records.

## Review

`looptender cortex import review` lists imports and their state. From an
ordinary terminal it then walks the newest import's proposals one at a time:
the record exactly as it would be written, with its group, conflicts and
overlaps, and asks **accept**, **edit then accept**, **reject**, or **accept
all remaining** (offered once at least one is decided). The same steps as
flags:

```sh
looptender cortex import review
looptender cortex import review --accept decision-release-window.md --digest 0123456789abcdef
looptender cortex import review --edit decision-release-window.md
looptender cortex import review --reject rule-changelog.md
looptender cortex import review --accept-remaining --digest fedcba9876543210
looptender cortex import review --json
```

- Accepting is bound to what the person saw. The listing prints a digest
  beside each proposal and beside **accept all remaining**; the accept
  command needs it, and is refused if the proposals changed since (`changed
  since you reviewed it`). The interactive walk binds the digest itself at
  the moment it shows the record.
- Accepting re-reads project memory and is refused when
  [some of it could not be read](#when-not-all-memory-was-read).
- Accepting re-runs the check, writes the record rebuilt from its parsed
  fields into the memory directory under its own name (never over an existing
  file), and prints one proposed index line for `MEMORY.md`; it does not edit
  the index. Proposals linked by `supersedes` or `conflictsWith` are accepted
  or rejected together; accepting one alone is refused.
- Editing opens a private copy outside the staging folder, checks the edited
  record and accepts what was saved. A proposal in a group cannot be edited.
- Rejecting keeps the proposal and records the disposition, so a later import
  does not propose it again unchanged.
- The request and the decisions are kept in the person's own record, outside
  the staging folder, under looptender's registry directory with mode 0600.
  After the line is carried, the import's source reference is read from the
  loop's control record. It is saved into the person's record at the first
  review action on that import, or when the next import is requested,
  whichever comes first, so a later request does not change what an earlier
  import accepts.
  It is not named in the
  guide and an agent is not told about it. This is cooperative, not a
  boundary: an agent running as the same user could write there, as it could
  edit memory directly. A review or check file an agent writes in the staging
  folder is ignored.
- Every review action is a person's: it is refused from a BB thread, a
  supervised session or a process started by one, with the same cooperative
  check as the request. Listing is open to anyone. There is no auto-accept.

Accepted records are ordinary memory: `cortex recall` finds them, and the
[index check](cortex-index.md), [duplicate finder](cortex-dedupe.md) and
lessons loop treat them like any other note.

## In Studio

A project's **Memory** view has an **Imported, to review** section. It lists
each proposal that waits for a decision, with its kind, date, claim, the
person's words, what it supersedes or conflicts with, and which notes it
overlaps, and the proposals the check rejected with their reason codes only.
The record exactly as it would be written, and the proposals linked to it,
are shown in the review dialog, not the list. Only imports a person
requested are listed; a folder that appears in staging without a request is
left out. It also says when an import was
requested and is still being written, was not sent because the loop moved to
another conversation, was not written, or when the conversation was
compacted. Studio computes the check itself each time; it reads no check or
review file from the staging folder.

In a person's local Studio session with changes on:

- **Accept…** and **Reject…** each go through a review dialog that shows the
  record exactly as it would be written, with any linked proposals, and do
  what `cortex import review --accept` and `--reject` do. The
  dialog's confirm is bound to the content digest of what it showed: if a
  proposal changed in between, the confirm is refused and nothing is written.
  A proposal the check rejected has no Accept.
- **Accept all remaining…** appears once at least one proposal in the run has
  been decided, as on the command line, with the same binding.
- **Import context from <loop>…** asks one of the project's loops for an
  import, under the same caps. A loop that cannot take a request says why.

Accepting writes the record into the memory directory; the `MEMORY.md` index
line is shown, not written. Reading the section writes nothing. Agents, BB
threads, supervised sessions, read-only panels and remote devices are
refused, as for other person-only Studio actions. The API is in
[the Studio API](studio-api.md#imported-memory).

## Limits

- Only the conversation the loop wakes. A conversation that was compacted
  keeps only its summary; the manifest says so and the review shows it.
- The scan is a fixed list of patterns. It catches common formats, not every
  secret or personal detail. It cannot catch a password written as prose
  ("the password is ..."), names of people, postal addresses, bare base64 or
  hex secrets with no known prefix, or a secret split across fields; the
  person's review is the protection there.
- Every person-only step and the person's review record are cooperative
  checks, not a boundary against a program running as the same user.
- Studio reviews whole proposals only. Editing a proposal before accepting
  it is the command line's `cortex import review --edit`.
- The BB plugin's setup form does not pass `--context-import` yet: it runs
  `init` with the thread's identity, which the person-only check refuses.
- Whether an agent writes accurate records about its own conversation is not
  measured; the [trial](design/onboarding-context-import.md#the-trial) is for
  that, and the question's default stays **Not now** until it passes. Its
  fixtures and scorer are in
  [tools/context-import-trial](../tools/context-import-trial/README.md); it
  has not been run.
