# One owner at a time: coordinators, sessions and project memory (design)

Status: **decided by the owner on 2026-12-13** ("Agtreee with all", to every
recommendation below, at 07304c90). Planned; nothing here is implemented.
Companion to [moving a coordinator to a desktop app](move-to-desktop.md), whose
"I am in this session" claim this design generalises, so there is one claim
primitive, not two.

Owner, 2026-12-13: "back to the multiple coordinator probelm - wont there be
race conditiions for updating cortex etc? shuld there be visibility into other
coordinators? we're not really setup for multiple coortinaros per project".

## What is true today

Checked against `main`:

| Fact | Where |
| --- | --- |
| Typed Cortex records are written under an exclusive, non-blocking file lock on the target file, opened without following links, refused if it is not a regular file or was replaced while locked. | `cmd/looptender/cortex_records_write_unix.go` (`unix.Flock … LOCK_EX\|LOCK_NB`, `file_locked`) |
| The plain Markdown memory agents use every day (the index `MEMORY.md`, notes, `coordinator/WORK.md`, `coordinator/DECISIONS.md`) is edited directly by agents' own file tools. No lock, no record of who wrote what. | No command writes these files. |
| `cortex status` lists the loops bound to a project's memory directory (`discoverCortexLoops`). No loop is told about the others: `context --here` deliberately names only the caller's own loop ("a session does not learn about loops other than its own"). | `cmd/looptender/cortex.go`, [operations](../operations.md) |
| "One coordinator per project" is a rule written in project memories (owner, 2026-11-30: "always one coordinator", "per proj", then "maybe at some point multiple coordinators, i dont know we need to research"). Nothing enforces it. | Project memory notes |
| A second coordinator in a project is allowed by the Studio launch design only with a one-line slice the person writes (owner, 2026-12-12, question 5 of [the new-coordinator design](studio-new-coordinator.md)). Not built. | `docs/design/studio-new-coordinator.md` |

Two writers already happen:

- **One session, two drivers** ([#1103](https://github.com/looptender/looptender/issues/1103)).
  A person typed in Claude desktop while a wake resumed the same session; both
  turns were about to spawn the same four lanes. Seen twice.
- **One memory, two writers.** A daily memory sweep (a scheduled agent run)
  writes decisions into the same project memory a live coordinator writes. A
  paused BB loop and a headless trial loop for the same project, both bound to
  its memory, is a third case.

Nothing was lost so far. Nothing would say if it were.

## 1. One claim primitive

A **claim** says who is the one owner of something for now. It is not a hold:
it never stops a loop, and stop and pause always win. Two kinds, one store and
one command:

| Kind | Claims | Set by | Effect |
| --- | --- | --- | --- |
| `session` | One loop's current session, for a person ([#1103](move-to-desktop.md#5-a-wake-racing-a-person-in-the-same-session)) | A person, or **Open in app** | Wakes, nudges and replies to that session are withheld until it is released or expires. |
| `project` | The coordinator role for one project memory | A person, or a Studio coordinator launch, or the holder handing it on | Other loops bound to that memory see who holds it; a second claim is refused unless it names a scope. |

```text
looptender claim session -c FILE [--for 2h] | --release
looptender claim project -c FILE [--scope "one line the person writes"] | --release | --hand-to OTHER_CONFIG
looptender claim list --project DIR [--json]
```

Store: `claims/` beside the project's `memory/` directory, one private file per
claim (`0600`, directory `0700`), written atomically under a lock:

```json
{"kind": "project", "loop": "example-coordinator", "scope": "", "since": "2030-01-02T03:04:05Z",
 "by": {"kind": "person", "device": "example-device"}, "generation": 3}
```

A session claim lives in the loop's own state directory, since it concerns one
loop only, with the same shape.

### The project claim

**Held by a loop, not a thread.** A handoff, a person's move, a switch-back or
a move to a desktop app keeps the same loop, so the claim moves with it and
nothing has to be done. Only replacing one loop by another (for example a
headless trial loop taking over from a paused BB loop) moves the claim, with
`--hand-to`.

**A second coordinator.** When a loop asks for the claim and another live loop
holds it:

| Option | What happens |
| --- | --- |
| Refused | No second coordinator. |
| Warned | Taken anyway; both are told. |
| **Allowed with a named scope (recommended)** | Refused unless a person writes a one-line scope ("release notes for 0.6 only"). The second claim is recorded with it; both loops are shown each other and the scope. This is the rule the owner already accepted for Studio launches. |

A loop that never asks for the claim (a lane, an owned schedule, a sweep) is not
refused anything; it is shown as "not the coordinator" (section 3).

**Who can set it.** A person, from Studio or a terminal. The current holder may
hand its own claim on or release it, as an owning thread may clear its own
hold; it may not take a claim another loop holds. The checks are the
environment-based ones every person-only command uses: cooperative, not
proof.

**A stale claim.** A claim whose loop is stopped, completed, archived or not
checked for 24 hours is shown as stale in Studio and `claim list`, with
**Release** for a person. Archiving a loop releases its claims. Nothing is
released by time alone, because a coordinator can be legitimately held for a
day.

## 2. Safe memory writes

### An append command

```text
looptender cortex note append --memory DIR --file coordinator/DECISIONS.md [--stamp] < text
```

- Appends the text to one Markdown file inside the project memory, under the
  same lock and file checks as typed records (no links, regular file, same
  file while locked; `file_locked` is refused, not waited on, and the command
  says to try again).
- `--stamp` (default for `coordinator/` files) puts one line first:
  `2030-01-02 03:04 UTC · loop example-coordinator`. Readers of the file see
  who wrote it without any tool.
- Every append is journaled in `memory/.journal/writes.jsonl`: sequence
  number, file, size and SHA-256 after the write, time, `by`. Never the text.
- `by` is `{kind: person | loop | lane | automation | unattributed, loop,
  lane, device, person}`; `person` stays empty until accounts define one
  (section 6). A scheduled sweep is `automation`.

### Direct edits

Still allowed: agents' own file tools keep working, and no file is locked
against them. The journal makes them visible: when a file's size or digest no
longer matches its last journaled write, the change is shown as
**unattributed**, with the time it was noticed. Looptender never reads the text
to decide anything, and never guesses an author from the file's owner or time.

### The index without lost updates

The index is edited, not appended to, so two writers can each read it, change
one line, and write back, losing the other's line. Two commands:

```text
looptender cortex index line add --memory DIR --line TEXT
looptender cortex index line replace --memory DIR --expect DIGEST --old TEXT --new TEXT
```

`add` appends under the lock. `replace` is a compare-and-swap: it refuses if
the index's digest is not the one the caller read ("changed since you read it;
read it again"). Direct edits of the index remain possible and show as
unattributed.

## 3. Visibility

`looptender context` (both `-c` and `--here`) and Studio's project page gain
**Other loops on this project memory**, for loops bound to the same memory
directory only:

```text
Other loops on this project memory:
  example-coordinator     coordinator claim · running · headless Claude Code · last wrote DECISIONS.md 13:40
  example-sweep           automation · idle · last wrote DECISIONS.md 21:02
  example-trial (paused)  no claim · paused since 09:10
```

Name (masked as display names are), claim, state, the place label from
[move-to-desktop section 8](move-to-desktop.md#8-where-the-loop-runs-now) and
the last journaled write (file and time, never text). This deliberately
narrows the current rule that a session never learns of other loops: only
loops sharing its memory, which it already shares files with. Question 7.

A wake to a loop that does not hold the project claim, while another loop does,
carries one fixed line: "This loop is not this project's coordinator;
example-coordinator holds the claim since 2030-01-02."

## 4. A notice when someone else wrote

Each loop keeps a cursor: the last journal sequence number it was told about,
and the digests of the files it watches (`coordinator/DECISIONS.md`,
`coordinator/WORK.md`, `MEMORY.md`, its records files). At a wake, if the
journal has entries by another writer since the cursor, or a watched file
changed with no journal entry, the wake carries one fixed line:

```text
Since your last wake: loop example-sweep appended to coordinator/DECISIONS.md (21:02); MEMORY.md changed outside looptender (noticed 21:10). Read them before acting on a decision.
```

Built from the journal's metadata and file digests only. Nothing reads the
text. The cursor moves only when the send is confirmed, so a failed send
repeats the notice. Its own writes never produce a notice.

## 5. Real multi-coordinator support, and why it waits

Several coordinators working one project at once would also need:

- **Areas.** A scope that means something to tools, not only a sentence:
  paths, labels or a list of PRs a coordinator owns, checked when it spawns a
  lane or opens a PR.
- **Per-coordinator work files.** `coordinator/WORK-<loop>.md`, so the
  running handoff note is never shared.
- **Shared append-only decisions.** Every decision is an appended, identified
  record; a correction is a new record that supersedes, never an edit.
- **Messages between coordinators** ([loop messages](loop-messages.md)) for
  overlaps, and lane caps per area.
- **A person's view** of which coordinator owns which area.

It waits because the owner's rule is one coordinator per project and the
owner said "we're not really setup" for more; every two-writer case seen so
far was an accident, which sections 1 to 4 make visible or prevent; and areas
need evidence of what people actually split. The pieces above are what that
work would build on, not throwaway.

## 6. Several people, and cloud memory later

- **Several people on one repository.** Each person's coordinator is a loop
  with its own project claim and scope; `by.person` says whose. The journal
  and notice work the same with two people as with two loops.
- **Cloud memory.** The journal is the unit that syncs: append-only, ordered
  per device, merged by record id. The local file lock becomes a conditional
  write on the server (compare by digest, as `index line replace` does
  locally). `by` travels unchanged; the server adds nothing to it.
- **Accounts.** `by` is defined here; the accounts design
  (`docs/design/accounts-and-online-studio.md`, its own draft PR) adopts it
  and adds, agreed on 2026-12-13:
  - `person` is the Looptender account id (opaque, service-issued), set only
    when the write came from a person's session on a device connected to an
    account. Never a GitHub login or an email; absent otherwise.
  - `device` stays the local device id. The cloud's own device id is used only
    on the wire and never written into `by`.
  - Sync adds a signature by the device key over the whole record, outside
    `by`. The server adds and changes nothing inside it.
  - A loop or lane writing on a person's device is `loop` or `lane`, with no
    `person`: an agent never writes as the person.

## 7. AGENTS.md

No sentence changes. The notice decides from metadata, never transcript or
memory text. The memory directory is outside every repository, so the append
command does not break "never edits repositories". Claims create no
conversation and send nothing.

## 8. Slices

1. **The claim store and `claim session`**: slice 1 of the move design,
   built on this store.
2. **Journal, `cortex note append`, `index line add|replace`**, and the
   unattributed check. Testable with fixture memory folders and two stand-in
   writers racing.
3. **`claim project`, `claim list`** and the "other loops" list in `context`
   and Studio.
4. **The wake notice and the "not the coordinator" line.**

## Questions for the owner

**Decided 2026-12-13:** all eleven as recommended: one, scoped, loop, person,
yes, stamp, show, on, allow, wait, shared.


1. **One primitive.** Session and project claims share one store and one
   `claim` command? Recommended: yes. Default: **one**.
2. **A second coordinator.** Refused unless a person writes a one-line scope,
   matching the Studio launch rule? Default: **scoped**.
3. **Held by the loop.** The project claim follows the loop through handoffs
   and moves, and moves between loops only by `--hand-to`? Default: **loop**.
4. **Stale claims.** Shown as stale, released by a person or by archiving,
   never by time alone? Default: **person**.
5. **The holder hands on its own claim.** Allowed, like clearing its own hold?
   Default: **yes**.
6. **Append command.** `cortex note append` with a stamp line on `coordinator/`
   files and a journal without text? Default: **stamp**.
7. **Visibility.** Show a loop the other loops bound to the same memory, a
   narrow change to "a session never learns of other loops"? Default:
   **show**.
8. **Wake notice.** On by default for every loop bound to a project memory?
   Default: **on**.
9. **Direct edits.** Stay allowed, shown as unattributed? Default: **allow**.
10. **Several coordinators per project.** Wait until claims and notices show
    what people split? Default: **wait**.
11. **Attribution.** One `by` shape shared with the accounts design? Default:
    **shared**.
