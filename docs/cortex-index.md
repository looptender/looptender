<a id="cortex-index-check-and-proposals-unreleased"></a>

# Cortex index check and proposals

`cortex index check` is in v0.5.0. `cortex index propose`, the index size check and
the marks for notes left out on purpose are from v0.6.0.

Two commands look after the short `MEMORY.md` index. `cortex index check`, first
below, finds where the index and the notes disagree.
[`cortex index propose`](#proposing-lines-from-the-usage-log) suggests which
notes to move into or out of the index, from the opt-in usage log.

`looptender cortex index check` reads one Cortex memory directory, its short
`MEMORY.md` index and the notes beside it, and reports where the two disagree.
It writes nothing unless you add `--propose`, and even then it writes only
proposal files into the hidden `.proposals/` directory. It never edits,
moves or deletes a note or the index. A person reads each finding and decides;
accepting one means editing memory by hand.

```sh
looptender cortex index check -c /private/example-loop/looptender.yaml
looptender cortex index check --memory-dir /private/example/memory --private
looptender cortex index check --memory-dir /private/example/memory --left-out
looptender cortex index check --memory-dir /private/example/memory --propose --json
```

With `-c` (or the default configuration) it checks the memory directory the
loop names, as [`cortex recall`](cortex-recall.md) does. `--memory-dir` checks
an absolute directory instead, such as a private copy; the two cannot be
combined. A directory without `MEMORY.md` is refused with `index_unavailable`.

It is the index half of the [lessons loop](design/cortex-lessons.md) upkeep.
To change the index without losing another writer's line, use
[`cortex index line add` and `replace`](cortex-safe-writes.md#cortex-index-line-add--replace--digest);
[`cortex check`](cortex-safe-writes.md#cortex-check) reports this check's
`missing_target` and `unindexed_note` findings, following left-out marks as this check does,
together with decision rows that name a missing note.
Near-duplicate wording between notes and records is the
[duplicate finder](cortex-dedupe.md)'s job; this check matches only exact,
deterministic signals. No model is called and nothing leaves the machine.

## Findings

| Finding | When | Proposed action |
| --- | --- | --- |
| `missing_target` | An index line, or a pointer line of an [index note](#a-second-index), links a file inside the memory directory that does not exist, or a `[[name]]` that matches no note | `fix_link_or_remove_index_line`; `fix_link` only when the line is pinned |
| `duplicate_index_line` | Two or more index lines open with a link to the same file and the same `#section` | `remove_index_line` for the later lines |
| `superseded_still_indexed` | An indexed file is superseded by an explicit marker (below) | `repoint_index_line` at the superseding note when that note is not indexed, otherwise `remove_index_line` |
| `unindexed_note` | A top-level note with a `description` that no index line links and no [index note](#a-second-index) lists | `add_index_line`, with a proposed line built from its name and description |
| `same_name` | Two or more notes share a front matter `name` (compared as a slug) | `merge_by_supersession`, with a suggested survivor |
| `same_text` | Two or more notes have the same description once lower-cased, with dates and punctuation removed, and at least three words left | `merge_by_supersession`, with a suggested survivor |
| `index_over_limit` | `MEMORY.md` is over a load limit of Claude Code ([size](#index-size)) | `shorten_index`; the finding lists the lines past the limit |
| `left_out_but_indexed` | A note is [marked as left out on purpose](#leaving-a-note-out-on-purpose), but an index line links it | `remove_index_line_or_mark`; `remove_mark` only when the note reads as a rule or the line is pinned |
| `left_out_rule` | A note marked as left out holds, or reads as, a rule, hold, decision or obligation | `add_index_line_and_remove_mark` |
| `left_out_unreadable` | The mark has no usable reason, so the note counts as not marked | `fix_mark` |
| `index_note_not_linked` | A top-level note is marked as an [index note](#a-second-index) and no index line links it, so the notes it lists do not count as indexed | `add_index_line`, with a proposed line when the note has a description |

Each finding carries its evidence: the note paths, the index lines with their
numbers, and the marker or field that matched. The suggested survivor of a
group is the newest note (front matter `modified`, or the first date in its
description), then an indexed one, then the first by path.

**Explicit supersession markers.** Only these count; prose such as "this note
is out of date" does not:

- a note's front matter `supersedes:` naming another note (a path ending in
  `.md`, a note name, or `[[name]]`; a single value, an inline `[a, b]` list or
  a `- item` list);
- a note's own `superseded_by:` (or `supersededBy:`) or `status: superseded`;
- a file whose [Cortex records](cortex-records.md) are all superseded, by
  their `status` or by another record's `supersedes`. The superseding file is
  the one that holds the superseding record.

## Index size

Claude Code loads only the start of `MEMORY.md` at session start, so notes at
the end of a long index are never seen. Its documentation gives the limit as
"the first 200 lines or 25KB of `MEMORY.md`, whichever comes first"
([memory](https://code.claude.com/docs/en/memory#how-it-works)) and says
everything past it is dropped
([errors](https://code.claude.com/docs/en/errors#memory-index-is-over-its-read-limit)),
read on 2026-12-23. These are Claude Code's limits, not Cortex's: Cortex search
reads the notes whatever the index size, and nothing here describes another
provider.

The documentation does not say how many bytes 25KB is. Claude Code has printed
the limit as "24.4KB", which is 25,000 bytes divided by 1,024, so the check uses
25,000 bytes, the stricter reading. Size is counted in bytes, not characters: an
accented letter or a dash takes two or three.

| State | When |
| --- | --- |
| `ok` | Below 90% of both limits |
| `close` | From 90% of either limit (180 lines or 22,500 bytes) up to and including the limit. A notice, not a finding |
| `over` | More than 200 lines or 25,000 bytes. An `index_over_limit` finding |

```text
index size bytes=15210 lines=203 limit_bytes=25000 limit_lines=200 limit_source=claude_code state=over lines_past=3 entries_past=3 first_line_past=201
```

A line counts as past the limit when any of it is, including its line ending.
Blank lines count as lines but not as entries. With `--private` the finding
shows each entry past the limit. `--json` has the same values in `indexSize`:
`bytes`, `lines`, `limitBytes`, `limitLines`, `limitSource`, `state`,
`firstLinePast` (0 when nothing is past), `linesPast` and `entriesPast`.

The whole file is measured. Claude Code 2.1.211 and later leave front matter and
block-level HTML comments out of their count, so for an index that has them this
check can warn early.

**What helps:** shorter lines, merging entries, or leaving a note out of the
index. Removing a line never removes the note, and search still reads it. A
top-level note left out is listed as `unindexed_note` while it has a
`description`, unless it is
[marked as left out on purpose](#leaving-a-note-out-on-purpose). Nothing
shortens the index for you.

## A second index

When the index outgrows its size limit, some of its lines can move to a note
that is itself a list of pointers. Mark that note in its own front matter, at
the top level, and keep one index line that links it:

```yaml
---
name: older-notes
description: Second index of example notes, by date
memory_index: true
metadata:
  type: reference
---

- [Spring results](spring-results.md) — example results from spring
```

A note such a marked index note links then counts as indexed, so it is not
reported as `unindexed_note`. Supersession is checked the same way in both
places: a superseded note an index note lists is reported as
`superseded_still_indexed`, as it would be in `MEMORY.md`, and a superseding
note an index note lists counts as indexed. The rules are narrow on purpose:

- **The mark is exact.** Only `memory_index: true`, at the top level of the
  front matter, counts. Any other value, or the key under `metadata`, is no
  mark.
- **`MEMORY.md` has to link the index note, and the note sits at the top
  level.** A marked note that no index line links lists nothing, and is
  reported as `index_note_not_linked`, with or without a description.
- **Only list lines are pointers.** A line counts when it starts with `- `,
  `* ` or `+ `, as an index line does. A link in a sentence of the note's text
  lists nothing. A link back to `MEMORY.md`, or to the index note itself, is
  ignored.
- **One level only.** An index note listed by another index note is not
  followed, so its notes still count as not indexed, and two index notes that
  link each other cannot loop.
- **Links are checked.** A pointer line that links a file that is not there is
  a `missing_target` finding whose evidence names the index note and its line.
- **Duplicate lines are checked.** Two pointer lines in one index note that
  open with a link to the same file and section are a `duplicate_index_line`
  finding. A note listed both in `MEMORY.md` and in an index note is not a
  finding; it counts once, for `MEMORY.md`.
- **Its size is not checked.** The [size limit](#index-size) is about what a
  session loads, which is `MEMORY.md` only.

A `missing_target`, `duplicate_index_line` or `superseded_still_indexed`
finding says which index it is about: the report line ends with
`origin=index_note` for an index note, and `--json` has `origin` as
`main_index` or `index_note`. A missing file that both link is one finding,
with `main_index`. Such a finding from an index note has no `indexLines`, which
are lines of `MEMORY.md`; its evidence names the index note's line.

The report says where the count came from:

```text
files indexed from MEMORY.md=150 index_note_1=60 index_notes=1
```

The first number is the files `MEMORY.md` links, not counting the index notes
themselves; each index note follows, in the order the index links them, with
the files only it lists. `--private` shows the
index note's path in place of `index_note_1`; `--json` has the same values as
`indexes`, a list of `path` and `targets`. The left-out findings still look at
`MEMORY.md` alone, and a session still loads
only `MEMORY.md`: a note listed in a second index is found by opening that
index or by search, so keep rules and holds in `MEMORY.md` itself.
[`cortex check`](cortex-safe-writes.md#cortex-check) counts a note an index
note lists as indexed in the same way, and reports an index note that
`MEMORY.md` does not link as `note_not_indexed`; it does not report a missing
link inside an index note, which this check does. The
[safe writes](cortex-safe-writes.md#cortex-index-line-add--replace--digest)
count such a note as indexed too, so they add no `MEMORY.md` line for it.

## Leaving a note out on purpose

Some notes do not need an index line: old results, history, or a note reached
from another note. Say so in the note's own front matter, with a short reason:

```yaml
---
name: spring-results
description: Example results from spring
left_out_of_index: old results, reached from the results note
metadata:
  type: project
---
```

The check then counts the note in one line instead of listing it:

```text
notes left out on purpose=1; add --left-out to list them with their reasons
```

`--left-out` prints each note's path and reason, with or without `--private`.
`--json` always has the count as `leftOut`, and the list as `leftOutNotes` with
`--left-out`.

The key is one line of plain text, like `superseded_by`, and the reason is its
value, so a mark cannot be written without one. It is separate from `status`,
which says whether a note still holds: a note left out of the index can be
current. It is read at the top level or directly under `metadata`. The reason
is words, at most 200 bytes, on one line.

**A mark that cannot be read counts as no mark.** An empty value, `true` or
another bare yes or no, a number, a list, block text, an unclosed quote, a
reason that is too long or continues on the next line, a character that cannot
be shown, or the key written twice is reported as `left_out_unreadable`. The
note is then also listed as `unindexed_note` when that applies. A misspelled key
is not recognised, so the note is listed as before.

**A rule cannot be left out.** Leaving it out would hide it from a session, so
a marked note is reported as `left_out_rule`, and not counted as left out, when:

- it holds a [record](cortex-records.md) that is not superseded and is anything
  but a plain fact or work artifact, or its records could not be read;
- its type is not `reference` or `project`. `feedback` and `user` notes, and
  notes with no type or an unknown one, are refused;
- its path, name or description has one of the words that keep a line in
  [`cortex index propose`](#what-is-never-proposed-for-removal);
- its text has one of those words, except everyday ones such as "only", "should"
  and "until", which most result notes contain.

Unlike `cortex index propose`, this accepts a `project` note with no records,
because a person wrote the mark and the reason. The words are English, so a rule
filed as `project` or `reference` with none of them is not recognised. A fully
superseded note is not reported as a rule.

[`cortex check`](cortex-safe-writes.md#cortex-check) judges marks the same way:
an accepted mark means no `note_not_indexed` gap, and a marked rule or a mark
that cannot be read still gives one. It does not list marked notes or report a
mark that disagrees with the index; this check does. `cortex index propose`
follows the same judgement. Search, records and the duplicate finder ignore the
key. No command writes it; a person or an agent edits the note.

## What is not a finding

- Links outside the directory (absolute paths, `..`, `~`), web links, and
  links through a symbolic link are counted as `links_not_checked`, never as
  missing.
- Two index lines that link different `#sections` of one note.
- A superseded note with no index line (counted as `skipped_superseded`), and
  superseded notes in name and text groups.
- Notes in subfolders are not expected to have their own index line; they
  still take part in name and text groups.
- Similar but different notes: names that only share a prefix
  (`invoice-rounding` and `invoice-rounding-exceptions`), and descriptions that
  differ by a number, a "not" or any other word.
- **Pinned.** A superseded line, or a name or text group, whose note or index
  line mentions a hold, approval, authority, permission, grant or sign-off
  (the duplicate finder's pinned words) is never proposed for removal or merge
  and is counted as `skipped_pinned`. A missing link on a pinned line is still
  reported, with `fix_link` as its only action.

## Report

Exit status: `0` when the check ran, whatever it found; `1` when it could not
run, for example without `MEMORY.md`; `2` for wrong arguments. Findings,
including those about marks, never change it, so a script must read the counts.

Text and JSON give the [index size](#index-size) and the counts (index lines, links, links not checked, notes,
each finding kind, pinned and superseded skips, the files each index lists ([above](#a-second-index)), notes left out on purpose, files skipped, whether the walk
was truncated at 4,096 files, and whether the records could not be read), then
one line per finding with its kind, action and proposal file name. Note paths,
index lines and evidence appear only with `--private`, except the list
`--left-out` asks for. A record set the
validator refuses does not stop the check: it reports `records_unread=true`
and checks the rest.

It reads the same Markdown files recall reads, skipping hidden entries,
symbolic links, files deeper than recall's depth limit and files over 256 KiB.

## Proposals

With `--propose`, each finding becomes `.proposals/index-<hash>.json` inside
the memory directory (decision D3 of the
[lessons design](design/cortex-lessons.md#decisions-decided-2026-12-07)), which
recall skips and the index never lists. The name is derived from the finding
kind and the paths, not from line numbers, so a later run counts an existing
proposal as `already_proposed` and leaves it as it is, even after lines move.
A proposal whose write fails is removed. A run writes at most 500 proposals and
reports the rest as `capped`.

```json
{
  "v": 1,
  "type": "index_proposal",
  "runtimeAuthority": "none",
  "file": "index-0123456789abcdef.json",
  "finding": "superseded_still_indexed",
  "action": "repoint_index_line",
  "target": "deploy-window-v1.md",
  "paths": ["deploy-window-v1.md", "deploy-window-v2.md"],
  "indexLines": [{"line": 4, "text": "- [Deploy window](deploy-window-v1.md) — weekdays only"}],
  "evidence": ["deploy-window-v2.md front matter supersedes: deploy-window-v1.md"],
  "suggestedSurvivor": "deploy-window-v2.md",
  "reason": "the superseding note is not indexed; point this line at it"
}
```

## What it does not do

It does not edit the index, apply a proposal, move or delete a note, or read
anything outside the memory directory. It does not judge meaning: two notes
that state one fact in different words are not grouped here (try the duplicate
finder), and an index line whose text is stale but whose link works is not a
finding. Nothing runs it on a schedule. On fictional fixtures it reports each
finding kind and leaves the lookalike controls alone. On a private copy of one
real memory directory of about 90 notes it reported one duplicate index line
and 13 notes with no index line. Before two lines linking different sections
of one note were treated as distinct, it also wrongly reported those as
duplicates. Whether people accept its proposals is unmeasured.

## Proposing lines from the usage log

```sh
looptender cortex index propose --slug example-svc
looptender cortex index propose --slug example-svc --private
looptender cortex index propose --project /private/example/checkout --budget 80 --json
```

`cortex index propose` reads a registered project's memory directory and its
[usage log](cortex-usage.md), and proposes index lines to add, remove or swap.
It is read-only: it writes no note, no index line and no proposal file, calls no
model and sends nothing. A person decides, then changes the index with
[`cortex index line`](cortex-safe-writes.md#cortex-index-line-add--replace--digest)
or by hand. Removing a line never removes the note. The rules are those of the
[lessons design](design/cortex-lessons.md#2-index-promotion-and-demotion); the
numbers are its starting values, not measured thresholds.

| Proposal | When |
| --- | --- |
| `promote` | A note with no index line was opened in at least 5 distinct sessions in the last 30 days, or it holds an active `person_decision` record whose `appliesTo` covers the whole project. Search must also find it |
| `demote` | An indexed note was not opened in the last 60 days or in the last 50 sessions, whichever reaches further back, and search still finds it once the line is gone |
| `swap` | An addition would take the index over `--budget` lines (default 60), so it comes with the weakest removal: opened longest ago, then returned least by recall. With no removal to pair it with, the addition is withheld and counted as `over_budget_without_demotion` |

**Search finds it** means its saved probe in `.proposals/` still passes. A note
with no saved probe is searched for by the words of its index line, or its
description for an addition, and must rank in the top three. That is a weaker
test: the words come from the note itself.

**Size.** The budget counts every line, blank ones included, with the same
measurement as [index size](#index-size), and the report starts with the same
size line. The budget is the person's choice; it is separate from Claude Code's
load limit. An addition or swap that would leave the index over that limit is
still offered, with a `notice:` saying so. A second notice says when all the
additions together would pass it. `--json` has the size now in `indexSize`,
after each proposal in `indexSizeAfter`, and after all additions in
`indexSizeAfterAdditions`.

**Listed in a second index.** A note that a marked
[index note](#a-second-index) lists is not proposed as an addition; the report
counts it under `notes used enough but not proposed` as
`listed_in_an_index_note`. The line that links a marked index note is never
proposed for removal, and is counted as kept under `index_note`, while that
note lists at least one file that exists. The mark on a note that lists nothing
keeps no line.

**Left out on purpose.** A note with a readable
[`left_out_of_index`](#leaving-a-note-out-on-purpose) mark is not proposed as an
addition. The report counts each one that would have been, under `notes used
enough but not proposed`: `left_out_on_purpose`, or `left_out_rule` when
`cortex index check` reports the mark as a finding. A mark that cannot be read
does not count, and the proposal's evidence says so. Each proposed removal names
the key to add to the note, so that the check does not then report the note as
missing; `--json` has it as `frontMatterKey`. Nothing adds it for you.

### Too little data means no proposal

With the log off or empty, or when a note could not be read, it proposes
nothing. It proposes no removal, and says why, when:

| Reason | Meaning |
| --- | --- |
| `log_shorter_than_window` | The oldest event is less than 60 days old |
| `too_few_sessions` | Fewer than 50 sessions touched this memory; a session that only read conversation history does not count |
| `recording_changed_in_window` | The log was turned on, or turned on again, inside the window |
| `unread_log_lines` | A log line could not be read, and it could have been an open |
| `records_unread` | The record validator refused the memory's records |

The log keeps at most 90 days, less when it reaches its size limit, so a busy
project can stay short of the window.

### What is never proposed for removal

Being rarely opened is no reason to remove a rule. A removal is considered only
when the note is marked as something else: its front matter type is `reference`,
or it is `project` and every record in it is a plain fact or work artifact with
no person's words, cue or feedback stage, and none came from a
[context import](cortex-import.md) a person accepted. Everything else keeps its line,
including `feedback` and `user` notes, notes with no type and `project` notes
with no records.

A note that passes this still keeps its line when:

- its path, text or index line has a word for a hold, approval, authority, rule,
  decision, owner or obligation (`rule_hold_or_decision_words`);
- an `observation` record in the same memory names it, which may be a miss
  (`named_in_an_observation`);
- the note changed inside the window (`changed_in_window`);
- its line links anything else, continues on the next line, or is one of several
  for that note (`line_is_not_one_note`);
- it is superseded, which `cortex index check` handles.

This errs towards keeping lines. Most notes in a memory without `reference`
types or records are never offered.

### Output

Each proposal carries its evidence: sessions, opens, the window, recall counts
and the search result. The report also counts the lines kept and the additions
refused, by reason, and lists the limits below. Note paths and index lines
appear only with `--private`, as `+` and `-` lines.

### Limits

- The log holds only what the installed hook saw. A note read through another
  agent host, a shell command such as `cat`, or another copy of the memory
  counts as not opened.
- An index line can do its work without its note being opened.
- An open does not show that the session was task work or that the note helped.
- The log does not say when an index line was added. Only the note's own date is
  checked, so a new line for an old note can be offered.
- An observation record has no field naming the note it missed, so a miss blocks
  a removal but never supports an addition.
- The type and records are what the note's author wrote. A rule filed as
  `reference` with none of the listed English words is not recognised; read the
  note before removing its line.

Rewording a line, writing proposals to `.proposals/`, standing `fireOn` lessons
and pointer records are not built. It is tested on fictional memory only and has
not been run against a real usage log.
