# Cortex index check (unreleased)

`looptender cortex index check` reads one Cortex memory directory, its short
`MEMORY.md` index and the notes beside it, and reports where the two disagree.
It writes nothing unless you add `--propose`, and even then it writes only
proposal files into the hidden `.proposals/` directory. It never edits,
moves or deletes a note or the index. A person reads each finding and decides;
accepting one means editing memory by hand.

```sh
looptender cortex index check -c /private/example-loop/looptender.yaml
looptender cortex index check --memory-dir /private/example/memory --private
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
`missing_target` and `unindexed_note` findings together with decision rows
that name a missing note.
Near-duplicate wording between notes and records is the
[duplicate finder](cortex-dedupe.md)'s job; this check matches only exact,
deterministic signals. No model is called and nothing leaves the machine.

## Findings

| Finding | When | Proposed action |
| --- | --- | --- |
| `missing_target` | An index line links a file inside the memory directory that does not exist, or a `[[name]]` that matches no note | `fix_link_or_remove_index_line`; `fix_link` only when the line is pinned |
| `duplicate_index_line` | Two or more index lines open with a link to the same file and the same `#section` | `remove_index_line` for the later lines |
| `superseded_still_indexed` | An indexed file is superseded by an explicit marker (below) | `repoint_index_line` at the superseding note when that note is not indexed, otherwise `remove_index_line` |
| `unindexed_note` | A top-level note with a `description` that no index line links | `add_index_line`, with a proposed line built from its name and description |
| `same_name` | Two or more notes share a front matter `name` (compared as a slug) | `merge_by_supersession`, with a suggested survivor |
| `same_text` | Two or more notes have the same description once lower-cased, with dates and punctuation removed, and at least three words left | `merge_by_supersession`, with a suggested survivor |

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

Text and JSON give the counts (index lines, links, links not checked, notes,
each finding kind, pinned and superseded skips, files skipped, whether the walk
was truncated at 4,096 files, and whether the records could not be read), then
one line per finding with its kind, action and proposal file name. Note paths,
index lines and evidence appear only with `--private`. A record set the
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
