<a id="cortex-duplicate-finder-unreleased"></a>

# Cortex duplicate finder

In v0.5.0.

`looptender cortex dedupe propose` looks for near-duplicate records in a Cortex
memory directory and writes one proposal per pair. It never merges, edits or
deletes a memory file. A person reads each proposal and decides; accepting one
means editing memory by hand, for example adding a `supersedes` link.

```sh
looptender cortex dedupe propose -c /private/example-loop/looptender.yaml
looptender cortex dedupe propose --memory-dir /private/example/memory --threshold 0.4 --top 20 --private
looptender cortex dedupe propose --json
```

With `-c` (or the default configuration) it scans the memory directory the
loop names, as [`cortex recall`](cortex-recall.md) does. `--memory-dir` scans
an absolute directory instead, such as a private copy; the two cannot be
combined.

## What it compares

It reads Markdown files as recall does, skipping hidden entries and symbolic
links, but without recall's limits of 512 files and 8 MiB in total. It builds two
kinds of item:

- **Notes**: a file whose front matter has a `description`. Its kind is
  `note:<type>`, from the front matter `type`. The text compared is the name
  and the description.
- **Records**: each fenced [Cortex record](cortex-records.md). Its kind is
  `record:<kind>`, or `record:feedback:<stage>` for feedback records. The text
  compared is the claim. The whole record set is validated first, and a set
  the validator refuses, such as one in more than 32 files, stops the run with
  `records_refused`.

Items are compared only within one kind. Text is lower-cased, dates are
removed, common words dropped and a trailing plural `s` trimmed; the score is
the Jaccard similarity of the remaining word sets. No model is called. A pair
at or above `--threshold` (default 0.5) is proposed unless one of these holds:

| Skip | Rule |
| --- | --- |
| Pinned | Either item is a `control_note` record, or its text has a word starting with `hold`, `held`, `approv`, `authori` (authorised and authorized), `permi`, `grant` or `signoff`, or the words "sign off" or "signed off" (also written "sign-off"). These are never proposed. |
| Superseded | A record whose status is `superseded` or that another record supersedes. |
| Same chain | Both records are linked through `supersedes`, or through the IDs a feedback record names (observation, proposal, evaluation, sources). |
| Scope | Records with different `scope`, or whose `appliesTo` lists are both set and share no entry. |
| Near miss | The pair shares its words but not its decision: one side has a negation (not, never, reject, ...) and the other has none, their numbers differ, they use opposite words from a fixed list (enable/disable, allow/block, add/remove, keep/delete, before/after, required/optional, dark/light, weekday/weekend, ...), or each side has exactly one word the other lacks (a one-for-one swap such as one model name for another). |

The near-miss rules are a fixed heuristic, not a check of meaning. A pair that
differs by a swap of two or more words, or by a pair of opposites missing from
the list, can still be proposed with a suggested `supersedes` link; read both
items before accepting one.

Index upkeep (broken index links, notes missing from the index, superseded
notes still indexed, notes with the same name) is the
[index check](cortex-index.md)'s job.

## What is not compared

- Markdown files without front matter, or whose front matter has no
  `description`, unless they hold Cortex records: decision logs, work logs and
  reports are read but produce no item. The report counts them as
  `files_not_compared`.
- A note's body: only its name and description are compared.
- Files below the recall depth limit, hidden entries, symbolic links, files
  that are not `.md`, and files over 256 KiB (counted as `skipped_files`).
- Files left once 4,096 notes have been read: the scan stops there and the
  report says `truncated=true`. Records do not count toward that number.

Comparing 1,000 items takes well under a second; candidate pairs come from an
inverted word index, not from every pair.

## Proposals

Each pair becomes `.proposals/dedupe-<hash>.json` inside the memory directory
(decision D3 of the [lessons design](design/cortex-lessons.md#decisions-decided-2026-12-07)):
recall skips hidden entries and the index never lists it. The name is derived
from the two IDs, so a later run counts an existing proposal as
`already_proposed` and leaves the file as it is. A proposal whose write fails
is removed, so a failed run does not leave a partial file. A run writes at most 500
proposals and reports the rest as `capped`.

```json
{
  "v": 1,
  "type": "dedupe_proposal",
  "runtimeAuthority": "none",
  "threshold": 0.5,
  "file": "dedupe-0123456789abcdef.json",
  "kind": "note:feedback",
  "score": 0.833,
  "first": {"id": "billing-rounding.md", "source": "note", "path": "billing-rounding.md", "kind": "note:feedback"},
  "second": {"id": "invoice-rounding.md", "source": "note", "path": "invoice-rounding.md", "kind": "note:feedback"},
  "suggestedSurvivor": "billing-rounding.md",
  "reason": "newer",
  "suggestedSupersedes": {"survivor": "billing-rounding.md", "supersedes": ["invoice-rounding.md"]}
}
```

The suggested survivor is the item with more provenance (a verbatim
statement, a recorded person statement, verification evidence), then the newer
one (`observedAt`, or a note's `modified` field or first date in its
description), then the longer text.

## Report

Text and JSON give the counts (items, pairs, written, already proposed, each
skip reason, files skipped, files not compared, and whether the walk was
truncated), items and pairs by kind, and the top `--top` pairs (default 10)
with score, kind, reason and proposal file. Record IDs and note paths appear
only with `--private`.

## What it does not do

It does not merge, apply a proposal, change memory files, or read anything
outside the memory directory. It matches words, not meaning: two notes that
say the same thing in different words score low and are not proposed. On the
fictional fixtures it proposes the true duplicate and skips the near miss, the
pinned pair and the supersession chain; on one real memory directory of about
120 items it proposed no pairs at the default threshold. Whether people accept
its proposals is unmeasured.
