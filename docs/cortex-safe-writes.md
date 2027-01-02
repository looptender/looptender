<a id="safe-memory-writes-unreleased"></a>

# Safe memory writes

From v0.6.0.

Agents and people edit a project's Cortex memory with their own file tools.
When two writers do that at once, one can lose the other's change, and nobody
can tell who wrote what. A decision can also be recorded in the decision
record while the note it names is never written, so a session that starts from
`MEMORY.md` never sees it. These commands close both gaps for writers that use
them, and `cortex check` and `cortex status` show what other writers did.

They come from section 2 of the
[one owner at a time design](https://github.com/looptender/looptender/pull/1108) (`docs/design/one-owner-at-a-time.md` on that pull request), decided by the
owner on 2026-12-13. From v0.6.0, fixture-tested only.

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
or `-c looptender.yaml` for the folder the loop names (`memory-dir set`
accepts only a resolved folder, so that one has no link to resolve). Writes
take `--json`.

## What every write does

- **Stays inside the memory folder.** Paths are relative, plain names
  (letters, digits, `.`, `_`, `-`), at most eight folders deep, ending in
  `.md`. Hidden folders such as `.journal` and `.proposals` cannot be named,
  no part of the path may be a symbolic link inside the folder, and the target
  must be a regular file.
- **Names files as they are on disk.** `MEMORY.md` is refused as a note in any
  case (`memory.md` too), and so is a note named like the decision record. On a
  case-insensitive file system (macOS by default) a path whose case differs
  from the file or folder on disk is refused with `file_name_case`, so one file
  never has two names in the journal.
- **Takes the same lock as typed records.** Each file is opened without
  following links, must be a regular file, and is locked exclusively without
  waiting, as [`cortex records append`](cortex-records.md#append-a-feedback-record)
  does. A new file is not created until it is written: its folder is locked
  instead. If another writer holds the lock the command refuses with
  `file_locked`; if the file was replaced between opening and locking,
  `file_changed`. Both say to try again.
- **Refuses rather than overwrite a direct edit.** The lock is advisory, so an
  editor that does not take it (an agent's own file tools) is not held off.
  Just before replacing the file, the command checks that it is still the same
  file (device and inode) with exactly the bytes it read, and refuses with
  `file_changed` if not; a new file must still not exist, and is put in place
  with a link that fails if something appeared. A window remains between that
  check and the rename, a few system calls long: an edit landing exactly there
  is lost, and nothing records it. The lock cannot close it for writers that do
  not take it.
- **Is atomic and never truncates.** The new content is written to a private
  temporary file beside the target, synced and renamed over it, so a crash
  leaves the old file or the new one; a crash never leaves an empty new note.
  An append keeps every earlier byte and the file's line endings (CRLF stays
  CRLF). A temporary file left by a killed write (exactly
  `.<name>.write-<16 hex digits>.tmp`) is removed by the next write to the
  same file.
- **Keeps file modes.** An existing file keeps its mode; a new file is `0600`
  and a new folder `0700`.
- **Is journaled without text.** One line per changed file goes into
  `.journal/writes.jsonl` (`0600`, in a `0700` folder): sequence number,
  operation, file, SHA-256 before and after, size, time, `by` and, for a
  decision taken under one, the away id. Never the
  text. When the journal would pass 4 MiB it is rotated: the old file is kept
  as `writes-<last sequence>.jsonl` beside it, and the new one starts with the
  latest entry for each file, so sequence numbers continue and every journaled
  file keeps its unattributed-write check. Notes and the index are limited to
  2 MiB; a larger file is refused with `file_too_large`.

### Who wrote it

`by` is the shape the design fixes, shared with the accounts design:
`{kind, loop, lane, device, person}`. The command fills it from its options
and environment; it cannot verify any of it.

| Kind | When |
| --- | --- |
| `person` | No agent marker is set (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP`, `KEEPGOING_SUPERVISED_LOOP`) and neither `--lane` nor `--automation` is given. The `person` field stays empty until accounts define one. |
| `loop` | An agent marker is set. |
| `lane` | `--lane NAME`. |
| `automation` | `--automation`, for a scheduled run of the loop, such as the daily sweep. |

Every kind but `person` needs a loop: from `-c` (its configured name) or
`--loop NAME`; without one the write is refused with `by_loop_required`.
`--loop` cannot differ from the loop `-c` names (`loop_mismatch`).

This is a cooperative check, not proof of anything. The markers are
environment variables: an agent that unsets them writes as `person`, and the
loop and lane names are whatever the caller passes. The journal says who the
caller said it was. `device` is not filled yet: there is no local device
identifier to use.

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
  already link it (`duplicate_target`). A note that a marked
  [index note](cortex-index.md#a-second-index) lists already counts as indexed,
  so a line for it is refused with `listed_in_an_index_note`; `replace` refuses
  a new line for such a note the same way. To move the note back, remove its
  line from the index note first.
- `replace` is compare-and-swap. `--expect` is the digest `digest` printed
  when you read the index. If the index changed since, it is refused with
  `index_changed` and nothing is written. `--old` must match exactly one line;
  `--new` follows the same rules as `add`, ignoring the line it replaces.
- `digest` prints `sha256:<hex>` of the index as it is now.

`add` and `replace` never refuse because of size, since a refusal could lose a
decision. When the index they wrote is over or close to
[Claude Code's load limit](cortex-index.md#index-size), they print a `notice:`
line with the size, how many lines fall past the limit and what helps. `--json`
always has the size, as `indexSize`, with the same fields as
`cortex index check`. `cortex decision add` does the same when it adds an index
line.

## `cortex decision add`

Records one decision in the project's decision record and, in the same locked
operation, writes the note that carries it:

- `--note NAME` appends the stamped decision to that note. If the note does
  not exist it is created with front matter (`name`, `description`,
  `metadata.type: project`) and an index line, which needs `--description`.
  An existing note that no index line links also gets its index line, and
  also needs `--description`; without it the decision is refused
  (`description_required`) and nothing is written.
  A note that a marked [index note](cortex-index.md#a-second-index) lists
  counts as indexed, so it gets no `MEMORY.md` line and needs no description.
- `--one-off` records a decision that covered a single action and needs no
  note. The row says `Memory: one-off`.

The decision text may not itself name a note: text containing `Memory:`,
`[[` or `](` is refused with `text_names_a_note`, so the row's only note
reference is the one the command wrote. To cite a pull request or page, write
a bare URL or `#1234`; neither is read as a note. The row goes to `--record` (default
`coordinator/DECISIONS.md`, created when missing) as one list item:

```text
- 2030-01-02 03:04 UTC · loop example-coordinator · Route lanes to the fictional provider. Memory: [example-routing](../example-routing.md)
```

All the files are locked before anything is written, and they are written in
this order: the note, the index, the record, the journal. A crash between two
writes leaves a note without its row (and, if it stops before the index, a
note `cortex check` shows as unindexed), never a row without its note. A crash
after the record and before the journal leaves the writes unjournaled; `cortex
status` then shows them as unattributed if those files were journaled before.

Running the same command again is safe. If the note already ends with the
same decision text (a retry after a partial write), it is not appended again.
If the record already has a row from the same day (UTC) with the same text
and note, the command refuses with `decision_exists` and writes nothing; the
same decision recorded on a later day is a new row. An existing note that is
empty (a 0-byte file left by an older build or another tool) is written as a
new note, with front matter.

### If the model hits a limit or the turn ends

A local write already running needs no more model calls. If the process dies,
each file keeps its old or new contents. A decision can stop between the note,
index, decision row and journal. A successor should check all four before
retrying. A journal difference can also mean someone edited a file directly.
If the agent never started the write, there is no trace in memory. Verify the
decision at its source before relying on it.

### Decisions taken while a person is away

`--away ID` records that the decision was taken under a person's
[away state](away-mode.md#decisions-taken-for-you):

```sh
looptender cortex decision add --memory /private/example/memory --one-off --loop example-coordinator --away aw-7f3c --text "Merge the fictional banner change; its checks passed."
```

The id is checked against the away records and goes into the `decision`
journal line as `away`; the note and the record row are unchanged. An id no
record has is refused with `away_unknown`, and one whose scope does not cover
the loop, or a project with this memory, with `away_out_of_scope`. When the away
records, the loop registry or a loop's configuration cannot be read, so the
scope cannot be checked, the code is `away_unchecked`. In each case nothing is
written. An absence that has ended is accepted, and the summary marks the
decision "after return". The command then prints one more line, and `--json`
adds `awayEndedAt` and `awayEndedBy`:

```text
aw-7f3c ended at 2030-03-04 11:05: the person is back. Ask them as usual.
```

When the absence ended another way, the line names it instead, for example
`aw-7f3c ended at 2030-03-04 12:40 (its end time passed): the absence no longer
stands.` Without the option the line has no `away` field, and
an older build ignores the field.

From v0.7.0, a decision recorded without `--away` from an agent's session while
an absence covers that loop and this memory is still recorded, and one more line
names the id (`awayOn` with `--json`):

```text
aw-7f3c is on for this loop, and this decision was recorded without its id. If the person decided it, that is right. If you decided it for them, pass --away aw-7f3c next time; the summary lists this one without the id.
```

The id is not added by itself, because the person may have made the decision
while away was on. When the away state cannot be read or checked, the line says
that instead (`awayUnknown`).

## `cortex check`

The structural check looks for missing decisions using paths, links and
the marks on notes deliberately left out of the index. It reads the note
text to judge those marks. With a loop configuration the command also
checks the journal and reads obligation records for the wake cue.

### Coordinator startup

The startup report is new since v0.6.0.

```sh
looptender cortex check -c /private/example/looptender.yaml --startup --private
```

Run once when a coordinator starts, takes over or returns after its
conversation was summarized. Skip routine wakes. The check reads locally
without calling a model, sending a wake or writing to memory. A clean report
is `memory ok` and a newline (10 bytes). Otherwise `memory needs attention: N`
counts the action lines that follow. Check the latest handoff and relevant
decisions even after a clean result. The check cannot prove that a note
is current or that every decision was recorded.

The report includes [index size](cortex-index.md#index-size) warnings,
Markdown over [recall’s limit](cortex-recall.md), journal discrepancies and
the number of [obligations due at wake](cortex-obligations.md), including
the same deferral handling as `cortex due --at wake`. It reports when the
scan or record set prevents checking obligations. Use `--private` locally
for up to eight sorted relative paths of oversized files and up to eight
wake obligation IDs. Other names are counted. Keep private output out of shared reports.

With `-c`, omit `--startup` to include the existing detailed report after
the summary. JSON retains the structural fields and adds `startup`, including
the action lines in `attention`. A null `wakeDue` means the check could
not establish a count. The directory-only form (`--memory`) still
performs just the structural check. Only structural gaps cause exit 3.
Other warnings leave a successful check at exit 0.

### Structural gaps

| Gap | When |
| --- | --- |
| `decision_note_missing` | A decision record names a note that does not exist |
| `note_not_indexed` | A top-level note with a description that no index line links and no [index note](cortex-index.md#a-second-index) lists (the same rule as [`cortex index check`](cortex-index.md)'s `unindexed_note`), unless the note has an accepted [`left_out_of_index` mark](cortex-index.md#leaving-a-note-out-on-purpose). A marked rule, hold, decision or obligation, a mark that cannot be read, and a mark in a note over 256 KiB still count. One difference remains for unmarked notes: a note whose Cortex records are all superseded is listed here and skipped by `cortex index check` |
| `index_target_missing` | An index line links a file inside the memory that does not exist (`cortex index check`'s `missing_target`) |
| `note_empty` | A Markdown file with nothing but white space |

Decision records are `--record` (repeatable; a named record that does not
exist is refused with `record_unavailable`) or, by default, whichever of
`coordinator/DECISIONS.md`, `coordinator/LEDGER.md` and `DECISIONS.md` exist.
A record that exists but cannot be read (over 2 MiB, or not a regular file)
stops the check with `record_unreadable` rather than being skipped.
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
Links that leave the memory folder, and prose, are not read as names. Fenced
code blocks are skipped, and so are code spans, except a span holding a
single name such as `` `example-note.md` ``.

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

Linux and macOS, on a local disk. On other platforms looptender has no
no-follow exclusive file lock yet, so the write commands refuse with
`safe_write_unsupported` and say to edit the file directly (which then shows
as unattributed). `cortex check` reads only and uses the same reader as
`cortex index check`.

The lock is `flock`. On SMB shares and most FUSE mounts it holds only on one
machine; on Linux NFS it becomes a POSIX lock that needs the lock service
running. In a folder synced by iCloud Drive, Dropbox or similar, the sync
client writes without the lock, so its changes show as unattributed at best,
and a change it makes in the window described above is lost. Keep Cortex
memory on a local disk.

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
