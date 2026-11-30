# Decisions record (unreleased)

A person's standing decisions for a line of work (a scope, a priority, a boundary, an answer to a design question) need a place that outlives the conversation that heard them:

- A coordinator's ledger lives in one conversation's storage.
- Provider memory exists for some agents and not others.
- A successor, a takeover onto another provider or a new coordinator can start without either.

The **decisions record** is a file the person owns, outside every repository, where the agent writes those decisions: the person's words, the date, where they were said and what they cover. The convention is in [coordinating lanes](coordinating-lanes.md#a-decisions-record-the-loop-names).

A loop can **name** its record. looptender then keeps a reference to it and tells the agent and the person where it is. It never opens it.

## Name the record

Create the file yourself. An empty file is fine. Keep it in a private folder outside any repository, for example next to the loop's configuration. Then:

```sh
looptender decisions set -c /private/example/looptender.yaml --path /private/example/release-prep/decisions.md
looptender decisions show -c /private/example/looptender.yaml            # state, never the path
looptender decisions show -c /private/example/looptender.yaml --private  # also the path
looptender decisions clear -c /private/example/looptender.yaml           # the reference, never the file
```

`set` is refused, and writes nothing, when the path:

- is not absolute and clean;
- names nothing;
- is a symbolic link or not a regular file;
- lies inside a Git worktree, meaning the file's folder or any folder above it holds a `.git` entry. A record there could be committed and published.

Who may name or clear the record is judged under the control lock, as for the [successor thread](operations.md#declaring-where-the-work-went-unreleased):

- the loop's owner thread;
- the loop's own thread, when the loop has no recorded owner;
- the loop's own headless session;
- a person from an ordinary terminal outside BB.

Another BB thread, and a session started by another loop's supervisor, are refused.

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
  - `decisions record: unsupported: …`, for a symbolic link, a non-regular file or a path inside a worktree.
  - `decisions record: unavailable: …`, for an unreadable reference.

  Neither form carries the path. The panel reads the same status, so it gets no path either.
- **Wakes.** With [`loop.prompt_goal: true`](goals.md), the goal context each full wake carries gains `"decisionsRecord": "<path>"`. It is a pointer, like the goal's references, which looptender never reads.
  - An unreadable reference is left out and never stops a wake.
  - The one-line goal form of `prompt_goal_on_change` does not repeat the pointer.
- **What it reads.** Each observation is `lstat` calls only: one on the file, and one per parent folder looking for a `.git` entry. A record no one may open still shows as present.

**What it never does.** looptender never opens, reads, copies or writes the record, and never recreates a missing one. The path goes only to the loop's own agent: in the goal context of a wake and, through it, of a handoff or switch-back brief to another route. It never goes into reports, webhooks, Telegram, `status` or the panel. Naming, changing or losing the record sends nothing, sets or clears no hold, and refuses no other command.

**The limit of never reading it.** "Unchanged" means the same modification time and size. An edit that keeps both is not detected. A changed file says nothing about whether the right decision was written. Only the agent and the person can make the record true.

## Older builds

The reference is a file of its own. A build from before it neither reads nor rewrites it, and no control, state, goal or journal format changes. Such a build shows nothing in `status` and sends no pointer, and the file stays in place for a newer build. `goal.json` is unchanged, so a goal written by this build remains readable by older strict readers.
