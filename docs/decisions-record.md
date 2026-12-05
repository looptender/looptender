# Decisions record

A person's standing decisions for a line of work (a scope, a priority, a boundary, an answer to a design question) need a place that outlives the conversation that heard them:

- A coordinator's ledger lives in one conversation's storage.
- Provider memory exists for some agents and not others.
- A successor, a takeover onto another provider or a new coordinator can start without either.

The **decisions record** is a file the person owns, outside every repository, where the agent writes those decisions: the person's words, the date, where they were said and what they cover. The convention is in [coordinating lanes](coordinating-lanes.md#a-decisions-record-the-loop-names).

A loop can **name** its record. looptender then keeps a reference to it and tells the agent and the person where it is. It never opens it.

Rules that apply to every project, rather than decisions for one line of work, go in a [shared rules record](shared-rules-record.md), which a loop names the same way with `looptender shared-rules set`.

## Name the record

Create the file yourself. An empty file is fine. Keep it in a private folder of its own, outside any repository and outside the loop's setup directory: for example `/private/example/decisions/` for a loop set up in `/private/example/release-prep/`. Name it by its resolved path: on macOS that means `/private/tmp/…` rather than `/tmp/…`, because `/tmp` is a symbolic link. Then:

```sh
looptender decisions set -c /private/example/release-prep/looptender.yaml --path /private/example/decisions/release-prep.md
looptender decisions show -c /private/example/release-prep/looptender.yaml            # state, never the path
looptender decisions show -c /private/example/release-prep/looptender.yaml --private  # also the path
looptender decisions clear -c /private/example/release-prep/looptender.yaml           # the reference, never the file
```

`set` is refused, and writes nothing, when the path:

- is not absolute and clean, is longer than 1024 bytes, is not valid UTF-8, or contains a character that is not graphic or a space: a newline, a tab, an escape sequence, NUL, or a format character such as a right-to-left override. The path goes into wakes and onto terminals, so it may not add lines or terminal sequences there.
- names nothing;
- is a symbolic link or not a regular file, or any folder on its path is a symbolic link. The folder path is resolved, and every refusal applies to that resolved path, so a link into a repository is refused.
- lies inside a Git worktree, meaning the file's folder or any folder above it holds a `.git` entry. A record there could be committed and published.
- lies inside a loop's state directory (a folder above it holds `control.json` or `state.json`), inside this loop's or any registered loop's state or configuration directory, or inside looptender's own per-user directories.

Every one of these checks runs again each time `status` observes the record. A record that a loop registered later now surrounds shows as `unsupported` with the reason, and is not followed.

Who may name or clear the record is judged under the control lock, as for the [successor thread](operations.md#declaring-where-the-work-went):

- the loop's owner thread;
- the loop's own thread, when the loop has no recorded owner;
- the loop's own headless session;
- a person from an ordinary terminal outside BB.

Another BB thread, and a session started by another loop's supervisor, are refused.

So the agent may name or clear its own record. That is deliberate: the record is a pointer to where the agent writes, not a hold, and naming it releases, approves or permits nothing. `by` in the reference says who named it: `person`, `supervised session`, `setup` or the BB thread. The person can see that in `decisions show` and replace or clear it.

## At setup

`init` can name the record, or create it:

```sh
looptender init ... --decisions-record /private/example/decisions/release-prep.md                            # an existing file
looptender init ... --decisions-record /private/example/decisions/release-prep.md --create-decisions-record  # create it empty
```

The preview, including `--dry-run` and `--json` (`decisionsRecord`: `path`, `source`, `from`), says which record the loop will name and how it was chosen. Every check above applies before anything is written, plus these, all against the new setup's own directory too:

- `--create-decisions-record` creates the file only after the setup is written, empty, with mode 0600 and an exclusive create, so it never replaces anything.
- On Linux and macOS the create follows no symbolic link in any component. Each folder is opened from `/` with `O_NOFOLLOW`, relative to the one before, and the file is created exclusively relative to the last. A folder swapped for a link after the checks makes the create fail, and nothing appears behind the link.
- On Windows the folder is checked again after the create. If it now resolves elsewhere, the empty file is removed, but only after `lstat` at the path shows it is the same file the create made. A swap and swap-back between the two checks is not detected.
- It is refused when something is already at the path, when the folder does not exist or is reached through a symbolic link, or when the path is inside a Git worktree, a loop's state or configuration directory, or looptender's own directories.
- After it is created, looptender never writes the file again.

The BB plugin's **Add to Looptender** form offers the same under **Options**:

- **Use a decisions record file** starts unchecked. When checked, it asks for an absolute path and offers **Create it as a new empty file**, checked by default. That is sent as `--decisions-record PATH`, with `--create-decisions-record` when creating.
- When continuing a loop, **Carry over the decisions record** starts checked. Unchecked, it sends `--no-decisions-record`. A file chosen above replaces the carried-over record.
- The preview shows the path and how it was chosen. The preview's ticket binds the choice, so changing it at creation means previewing again.
- An agent in a BB thread can make the same choices through the plugin's RPC; see [who can call the plugin's setup](../integrations/bb-plugin-keepgoing/README.md#who-can-call-the-plugins-setup). The most it can do this way is create one empty, exclusive 0600 file at a path that passes every check above, while creating a disabled setup it could create anyway.

## Through succession, transfer and retarget

- **`init --succeeds OLD`.** Without `--decisions-record`, the new loop carries over OLD's record, and the preview says `carried over from loop OLD`.
  - `--decisions-record FILE` replaces it, and `--no-decisions-record` declines it.
  - The baseline is taken when the new loop names it, so `unchanged since it was named` means unchanged since this loop started.
  - A predecessor whose record is missing or unsupported carries nothing over, with a warning that says why.
  - A two-step lineage keeps the same record.
- **Transfer and retarget** keep the loop's state directory, and with it the reference, unchanged. With `prompt_goal`, the wake and any handoff brief on the new route carry the same pointer, whatever the provider.
- **A declared successor thread** (`looptender successor`) moves nothing. Continuing the loop there is a reviewed `init --succeeds`, which carries the record as above.

## A note when the work moves or ends

These commands print one note on stderr when the loop names a record that is missing, unsupported or unavailable, or unchanged since it was named. The record is observed as `status` observes it, with every location refusal:

- `successor --thread`;
- `archive --succeeded-by`;
- `init --succeeds`, about the earlier loop's record;
- a successful `transfer preview` or `transfer apply`;
- `complete`.

```text
note: a successor thread was declared, and this loop's decisions record is unchanged since it was named 2030-01-02T03:04:05Z. Check that every standing decision is in it before the work moves on. looptender has not read it; nothing was sent, held or refused because of this.
```

An unsupported record's note gives the fixed reason, such as `it is inside a Git worktree, which could publish it`, and asks for one in a private folder of its own.

The note is the command's own output. It never names the path, keeps JSON on stdout as one object, and sends, holds, clears and refuses nothing. A loop that names no record, or whose record has changed, gets no note.

## What looptender does with it

The reference is `decisions-record.json` in the loop's state directory. It holds:

- the path;
- who named it and when;
- the **baseline**: the file's modification time and size when it was named.

That is all looptender keeps.

- **Status.** `status` prints one of these lines, and `status --json` carries `decisionsRecord`, with `state`, `reason`, `namedAt`, `changedAt` and `unchangedSinceNamed`:
  - `decisions record: present, unchanged since it was named …`
  - `decisions record: present, changed …`
  - `decisions record: missing`
  - `decisions record: unsupported: …`, for a symbolic link on the path, a non-regular file, a path inside a worktree or a loop's state directory, or a path with characters that may not be printed.
  - `decisions record: unavailable: …`, for an unreadable reference.

  Neither form carries the path. The panel reads the same status, so it gets no path either.
- **Wakes.** With [`loop.prompt_goal: true`](goals.md), the goal context each full wake carries gains `"decisionsRecord": "<path>"`. It is a pointer, like the goal's references, which looptender never reads.
  - The pointer is sent only while the record is present or missing; a missing one the agent may create. Each wake observes it the same way `status` does, with every location refusal.
  - When the record is unsupported, or the reference cannot be read, the wake carries no path. It carries only `"decisionsRecordUnusable": "a decisions record is configured but cannot be used (unsupported)"`, or `(unavailable)`, and never the reason's details.
  - Neither ever stops a wake.
  - The one-line goal form of `prompt_goal_on_change` does not repeat the pointer.
- **What it reads.** Each observation:
  - resolves the folder path, which reads symbolic-link targets, never the record;
  - runs one `lstat` on the file;
  - resolves the folder path again;
  - runs `lstat` for `.git`, `control.json` and `state.json` in each folder above;
  - compares the path with the state and configuration directories of this loop and every registered loop, and with looptender's own directories, first as written and then by file identity: the path and each existing folder above it are compared with each existing directory by `stat` (device and inode, or file ID on Windows). Another spelling of the same folder on a case-insensitive volume, such as the default on macOS, or a symbolic link to it, is inside it.

  A path whose folders are, or become, symbolic links between the two resolutions is unsupported: it is refused, not followed. Each observation repeats every check, so a swap between two observations is seen by the next one. The checks cannot bind what the agent opens later; looptender itself never opens the file. A record no one may open still shows as present.

**What it never does.** looptender never opens, reads, copies or writes the record, and never recreates a missing one. The path goes only to the loop's own agent: in the goal context of a wake and, through it, of a handoff or switch-back brief to another route. It never goes into reports, webhooks, Telegram, `status` or the panel. Naming, changing or losing the record sends nothing, sets or clears no hold, and refuses no other command.

**What is tested where.** A static test parses the code that handles the record: the two `decisions_record.go` files, and `ComposeGoal` in the prompt package.

- It fails on any reference to an imported package's member that is not on its list, under any import alias and whether called or used as a function value. That covers an open, a read, a copy, readlink, a subprocess or a helper in another package.
- It fails on a call of a same-package helper that is not on its list.
- It fails on a use of any member of package `control` that is neither declared in `internal/control/decisions_record.go` (which the check also reads) nor on a short explicit list: `CheckOwner`, `Load`, `LoadGoal`, `GoalSpec` and `SupervisedLoopVar`.
- It fails when `LoadDecisionsRecord` is called from any other file.
- The only allowed read is of the reference `decisions-record.json`.
- It does not look at method calls on values (a file handle can come only from an open, which it covers), reflection, cgo, or what the agent does with the path.
 The table tests of the observation run on Linux, macOS and Windows. The symbolic-link and unreadable-file cases run on Unix only; a junction or other reparse point on Windows is resolved by the same folder check, but no test covers it.

**Hard links.** A hard link is treated as a regular file: the record's own `lstat` cannot tell which directory the file's other names are in, so a hard link in an allowed folder to a file inside looptender's own directories, or a loop's, is accepted and pointed at like any other record. Do not name a hard link as the record.

**The limit of never reading it.** "Unchanged" means the same modification time and size. An edit that keeps both is not detected. A changed file says nothing about whether the right decision was written. Only the agent and the person can make the record true.

## Older builds

The reference is a file of its own. A build from before it neither reads nor rewrites it, and no control, state, goal or journal format changes. Such a build shows nothing in `status` and sends no pointer, and the file stays in place for a newer build. `goal.json` is unchanged, so a goal written by this build remains readable by older strict readers.
