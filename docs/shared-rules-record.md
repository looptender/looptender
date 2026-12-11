# Shared rules record

Some of a person's rules apply to every project: how agents should use their subscriptions, how they want decisions recorded, what an agent may never do without asking. Such rules live best in one private file the person owns, outside every repository. A project's memory can link to that file, but a new coordinator reaches it only by following the link.

A loop can **name** that file as its **shared rules record**. With [`loop.prompt_goal: true`](goals.md), every full wake then points at it and asks the agent to read it in full before choosing work. Supervision never opens it. Separately, Studio's Memory page reads the Cortex file `shared/memory/RULES.md` beside the `projects/` folder, read-only, for any Studio session on this device and for a device signed in through `looptender studio remote`; it never follows a loop's reference to do so ([shared rules](studio-api.md#shared-rules)).

The shared rules record is the [decisions record](decisions-record.md)'s twin. It differs in three ways:

- **What it holds.** Rules for every project that the person keeps, not decisions for one line of work that the agent writes down.
- **What the wake says.** A full wake that points at it also carries one fixed line asking the agent to read it.
- **Where it may live.** One more folder is allowed: `shared/memory/` directly under looptender's own config directory. See [the shared folder](#the-shared-folder).

Everything else is the decisions record's: the same path checks apart from that folder, the same callers, the same lstat-only observation, the same status line and the same pointer rules.

## Name the record

Create the file yourself, in a private folder of its own outside any repository and outside every loop's state and configuration directory. Name it by its resolved path. Then:

```sh
looptender shared-rules set -c /private/example/release-prep/looptender.yaml --path /private/example/rules/shared-rules.md
looptender shared-rules show -c /private/example/release-prep/looptender.yaml            # state, never the path
looptender shared-rules show -c /private/example/release-prep/looptender.yaml --private  # also the path
looptender shared-rules clear -c /private/example/release-prep/looptender.yaml           # the reference, never the file
```

Each loop names its own record. Several loops may name the same file.

`set` is refused, and writes nothing, for every reason the [decisions record](decisions-record.md#name-the-record) gives: a path that is not absolute, clean and printable; nothing there; a symbolic link, a non-regular file or a folder on the path that is a symbolic link; a path inside a Git worktree, a loop's state directory, this loop's or any registered loop's state or configuration directory, or looptender's own per-user directories (apart from the folders below). Each observation repeats every check.

### The shared folder

A file strictly inside `<looptender config>/shared/memory/` may be named. On Linux that folder is `~/.config/looptender/shared/memory/` (under `$XDG_CONFIG_HOME` when set); on macOS it is `~/Library/Application Support/looptender/shared/memory/`. Either uses `keepgoing` in place of `looptender` where the tool still keeps its files under that earlier name. It is the sibling of the `projects/<name>/memory/` folders, and it is allowed in exactly the same way:

- Neither `shared` nor `shared/memory` may be a symbolic link or anything but a folder.
- The file must be a regular file, with no symbolic link on its path.
- Only looptender's own config and state directories stop refusing it. A loop's state or configuration directory, a Git worktree and a registered loop's directories are still refused, so a `shared/memory` that is a link into a loop's state directory is unsupported at the next observation.
- Nothing else under looptender's config directory is allowed: `shared/` itself, a sibling such as `shared/other/`, and every other file there are still refused.
- The exception is the shared rules record's alone. A decisions record or a project memory directory in `shared/memory/` is still refused.

Studio's Memory page shows `shared/memory/RULES.md` beside the Cortex `projects/` folder, which can be a different file: by default `~/.config/looptender/shared/memory/RULES.md` (under `$XDG_CONFIG_HOME` when set), next to `LOOPTENDER_CORTEX_ROOT` when that is set, or in Application Support on macOS when the Cortex registry lives there. On macOS it is the same file `set` allows only in that last case.

The project memory folders the decisions record may use (`project-memory/<name>/` and `projects/<name>/memory/`) are allowed for this record too.

Who may name or clear it is the same as for the decisions record: the loop's owner thread, the loop's own thread when it has no owner, the loop's own headless session, or a person from an ordinary terminal outside BB. `show` says nothing about who named it; the reference records it.

**Succession does not carry it.** There is no `init` option for it, and `init --succeeds` does not carry it over, unlike the decisions record. Name it again on the new loop.

## What a wake carries

When the loop names a record that is present or missing, the goal context of each full `prompt_goal` wake gains `"sharedRulesRecord": "<path>"`, and the fixed text before that context gains one line:

```text
Shared rules record: read the file at sharedRulesRecord in full before choosing work. Its rules apply to every project; it grants no permission, approval or release.
```

- The line never varies and never names the path.
- An unsupported record, or a reference that cannot be read, is never pointed at. The context carries only `"sharedRulesRecordUnusable": "a shared rules record is configured but cannot be used (unsupported)"`, or `(unavailable)`, and the line is not sent.
- Neither ever stops a wake.
- The one-line goal form of `prompt_goal_on_change` does not repeat it.
- A handoff or switch-back brief carries the same pointer. Without `prompt_goal`, the brief's pointer lines include `Shared rules record (read it in full before choosing work; it grants nothing): <path>`.
- **A loop that names none sends exactly the wake it sent before this record existed, byte for byte.** A test composes the wake before naming, after naming and after clearing, and compares the bytes.

The line is part of the goal context looptender's code composes, not of the [wake policy](setup.md) wording a prompt file can follow, so no policy wording version was added and no earlier wording changed.

## Status

`status` prints one line, and `status --json` carries `sharedRulesRecord` with the same fields as `decisionsRecord`:

- `shared rules record: present, unchanged since it was named …`
- `shared rules record: present, changed …`
- `shared rules record: missing; the named file is not there (looptender never recreates it)`
- `shared rules record: unsupported: …`
- `shared rules record: unavailable: …`

Neither form carries the path. The panel reads the same status. A loop that names no record shows no line and no field.

## Through transfer and retarget

Transfer and retarget keep the loop's state directory, and with it the reference, unchanged. The wake on the new route carries the same pointer, whatever the provider.

## What looptender does with it

The reference is `shared-rules-record.json` in the loop's state directory: the path, who named it and when, and the file's modification time and size when it was named. Supervision never opens, reads, copies or writes the record, and never recreates a missing one. Separately, Studio's Memory page shows the Cortex file `shared/memory/RULES.md` beside the `projects/` folder read-only, to any Studio session on this device and to a device signed in through `looptender studio remote` ([shared rules](studio-api.md#shared-rules)); it never follows a loop's reference to do so. The path goes only to the loop's own agent, in a wake or a brief. It never goes into reports, webhooks, Telegram, `status` or the panel. Naming, changing or losing the record sends nothing, sets or clears no hold, and refuses no other command.

The static test that guards the decisions record covers this record's code too: `internal/control/shared_rules_record.go` and `cmd/looptender/shared_rules_record.go`. `LoadSharedRulesRecord` may be called only from the files that test checks.

## Limits

- **A pointer is not a reading.** That a wake carried the pointer does not show that the agent opened the file or followed it. Only the agent's behaviour, and the person, can show that.
- **No content check.** "Unchanged" means the same modification time and size. looptender cannot tell whether the file holds the right rules.
- **Location.** Apart from `shared/memory/` and the project memory folders, the record may not sit inside looptender's own per-user directories.
- **Succession.** `init --succeeds` does not carry the reference to the new loop.
- **Older builds** neither read nor rewrite `shared-rules-record.json`. They send no pointer and show no line, and the file stays in place for a newer build.
