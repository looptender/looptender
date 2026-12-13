# Safe memory writes (unreleased)

Agents and people edit a project's Cortex memory with their own file tools.
When two writers do that at once, one can lose the other's change, and nobody
can tell who wrote what. A decision can also be recorded in the decision
record while the note it names is never written, so a session that starts from
`MEMORY.md` never sees it. These commands close both gaps for writers that use
them, and `cortex check` and `cortex status` show what other writers did.

They come from section 2 of the
[one owner at a time design](https://github.com/looptender/looptender/pull/1108) (`docs/design/one-owner-at-a-time.md` on that pull request), decided by the
owner on 2026-12-13. Unreleased source, fixture-tested only.

```sh
echo "Next: release notes for 0.6." | looptender cortex note append --memory /private/example/memory --file coordinator/WORK.md --loop example-coordinator
looptender cortex index line add --memory /private/example/memory --line "- [Example route](example-route.md) — routing choice"
looptender cortex index line digest --memory /private/example/memory
looptender cortex index line replace --memory /private/example/memory --expect sha256:… --old "- [Old](old.md) — …" --new "- [New](new.md) — …"
echo "Route lanes to the fictional provider." | looptender cortex decision add --memory /private/example/memory --note example-routing --description "routing choice"
looptender cortex decision add --memory /private/example/memory --one-off --text "Rerun the check once."
looptender cortex check --memory /private/example/memory --private
```

Every command takes `--memory DIR` (an absolute path; a symbolic link to the
folder, such as a provider's memory path linked to Cortex, is resolved once)
or `-c looptender.yaml` for the folder the loop names. Writes take `--json`.

## What every write does

- **Stays inside the memory folder.** Paths are relative, plain names
  (letters, digits, `.`, `_`, `-`), at most eight folders deep, ending in
  `.md`. Hidden folders such as `.journal` and `.proposals` cannot be named,
  and no part of the path may be a symbolic link inside the folder.
- **Takes the same lock as typed records.** Each file is opened without
  following links, must be a regular file, and is locked exclusively without
  waiting, as [`cortex records append`](cortex-records.md#append-a-feedback-record)
  does. If another writer holds it the command refuses with `file_locked`; if
  the file was replaced while it waited, `file_changed`. Both say to try again.
  The lock is advisory: an editor that does not take it is not held off, and
  its change shows as unattributed (below).
- **Is atomic and never truncates.** The new content is written to a private
  temporary file beside the target, synced and renamed over it, so a crash
  leaves the old file or the new one. An append keeps every earlier byte.
- **Keeps file modes.** An existing file keeps its mode; a new file is `0600`
  and a new folder `0700`.
- **Is journaled without text.** One line per changed file goes into
  `.journal/writes.jsonl` (`0600`, in a `0700` folder): sequence number,
  operation, file, SHA-256 before and after, size, time and `by`. Never the
  text. The journal is capped at 64 MiB; notes and the index at 2 MiB.

### Who wrote it

`by` is the shape the design fixes, shared with the accounts design:
`{kind, loop, lane, device, person}`.

| Kind | When |
| --- | --- |
| `person` | No agent marker is set (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP`, `KEEPGOING_SUPERVISED_LOOP`). `person` stays empty until accounts define one. |
| `loop` | An agent session. It must name its loop with `-c` or `--loop`; without one it is refused with `by_loop_required`. An agent session never writes as a person. |
| `lane` | `--lane NAME`, with the loop from `-c` or `--loop` when given. |
| `automation` | `--automation NAME`, for a scheduled run such as the daily sweep. |

The markers are a cooperative check, not proof of a person. `device` is not
filled yet: there is no local device identifier to use.

## `cortex note append`

Appends standard input (or `--text`) to one existing Markdown file in the
memory. A missing file is refused (`file_missing`). With a stamp, one line
comes first so readers see who wrote it without any tool:

```text
2030-01-02 03:04 UTC · loop example-coordinator
Next: release notes for 0.6.
```

The stamp is on by default for files under `coordinator/` and off elsewhere;
`--stamp=true|false` overrides it. Text is at most 64 KiB of UTF-8.

## `cortex index line add | replace | digest`

The index is edited, not appended to, so two writers can each read it, change
a line and write it back, losing the other's line.

- `add` appends one line. It must link at least one note inside the memory,
  every linked note must exist (`target_missing`), and no other index line may
  already link it (`duplicate_target`).
- `replace` is compare-and-swap. `--expect` is the digest `digest` printed
  when you read the index. If the index changed since, it is refused with
  `index_changed` and nothing is written. `--old` must match exactly one line;
  `--new` follows the same rules as `add`, ignoring the line it replaces.
- `digest` prints `sha256:<hex>` of the index as it is now.

## `cortex decision add`

Records one decision in the project's decision record and, in the same locked
operation, writes the note that carries it:

- `--note NAME` appends the stamped decision to that note. If the note does
  not exist it is created with front matter (`name`, `description`,
  `metadata.type: project`) and an index line, which needs `--description`.
  An existing note that no index line links also gets its index line, and
  also needs `--description`; without it the decision is refused
  (`description_required`) and nothing is written.
- `--one-off` records a decision that covered a single action and needs no
  note. The row says `Memory: one-off`.

The row goes to `--record` (default `coordinator/DECISIONS.md`, created when
missing) as one list item:

```text
- 2030-01-02 03:04 UTC · loop example-coordinator · Route lanes to the fictional provider. Memory: [example-routing](../example-routing.md)
```

The command cannot write a row naming a note it did not write. All the files
are locked before anything is written, and they are written in this order:
the note, the index, the record, the journal. A crash between two writes
leaves a note without its row (and, if it stops before the index, a note
`cortex check` shows as unindexed), never a row without its note. A crash
after the record and before the journal leaves the writes unjournaled; `cortex
status` then shows them as unattributed if those files were journaled before.

## `cortex check`

Lists, from paths and links only, the three structural gaps behind missing
decisions. It never judges what a note says.

| Gap | When |
| --- | --- |
| `decision_note_missing` | A decision record names a note that does not exist |
| `note_not_indexed` | A top-level note with a description that no index line links (the same rule as [`cortex index check`](cortex-index.md)'s `unindexed_note`) |
| `index_target_missing` | An index line links a file inside the memory that does not exist (`cortex index check`'s `missing_target`) |

Decision records are `--record` (repeatable) or, by default, whichever of
`coordinator/DECISIONS.md`, `coordinator/LEDGER.md` and `DECISIONS.md` exist.
A record names a note through:

- a table column headed `Memory` (each cell split on commas, `;`, `+` and
  "and"; `one-off`, `none`, `n/a` and dashes name no note);
- a `Memory:` label (capital M; a lowercase "memory:" in prose is not one), followed by note names, paths or links;
- a Markdown link to a `.md` file inside the memory, relative to the record
  (links with a scheme such as `file:` or `https:`, and absolute paths, are
  not read);
- a `[[name]]` link.

A bare name resolves to a note with that file name or front matter `name`;
a path is tried from the memory folder and then from the record's folder.
Links that leave the memory folder, and prose, are not read as names.

Exit status: `0` no gaps, `3` gaps found, `1` the check could not run, `2`
usage. Default output gives kinds, record files and line numbers; `--private`
adds note names and link targets. `--json` prints the report.

## Direct edits in `cortex status`

Direct edits keep working: no file is locked against an agent's own tools.
`cortex status` reads the journal and, for each file it has journaled,
compares the file's size and SHA-256 now with the last journaled write. A
difference is listed as an **unattributed** write (`changed`, or `missing` if
the file is gone), with the last journaled sequence number and the time it was
noticed. A later write through these commands clears it. Files never written
through them are not listed. Nothing reads the text, and no author is guessed
from a file's owner or time.

```text
  safe writes: 6 journaled; last #6 coordinator/DECISIONS.md by loop example-coordinator at 2030-01-02 03:04 UTC
  unattributed writes (1), noticed 2030-01-02 03:10 UTC:
    - coordinator/WORK.md changed since #4 (2030-01-02 03:04 UTC)
```

`--json` adds a `writes` object with the same fields.

## Platforms

Linux and macOS. On other platforms looptender has no no-follow exclusive
file lock yet, so the write commands refuse with `safe_write_unsupported` and
say to edit the file directly (which then shows as unattributed). `cortex
check` reads only and uses the same reader as `cortex index check`.

## What this is not

- Not a claim on the project or the session: those are the
  claim store (section 1 of the design), built
  separately.
- Not the wake notice of section 4 of the design, or the "other loops" list:
  both are later slices.
- Not a supervision input. No check, wake or decision reads the memory text
  or the journal.
- No state or record format changes. The journal is a new file in the memory
  folder; nothing in a loop's state directory changes, and an older build
  ignores it.
