# Feedback records file

A coordinator learns from its failures only if each one is written down when it happens. [Cortex feedback records](cortex-records.md) hold those failures as `observation` records, with proposals, evaluations and dispositions after them. The [coordinator's feedback procedure](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/cortex-feedback-workflow.md) reads the queue at takeover and before handoff, and appends an observation when a failure shows. That only works when the agent knows which file to use.

A loop can **name** that file as its **feedback records file**. With [`loop.prompt_goal: true`](goals.md), every full wake then points at it and carries one fixed line. looptender never opens it.

The feedback records file is the [decisions record](decisions-record.md)'s twin. It differs in four ways:

- **What it holds.** Cortex Markdown feedback records the agent appends, not the person's standing decisions.
- **What the wake says.** A full wake that points at it also carries one fixed line: read the queue at takeover and before handoff, and file a failure in the same turn, whoever found it.
- **A missing file is not pointed at.** The wake says it is missing instead, so the agent reports it rather than creating a file in its place.
- **Succession carries it.** `init --succeeds` names the earlier loop's file for the new loop, after checking it again.

Everything else is the decisions record's: the same path checks, the same callers, the same lstat-only observation, the same status line and the same pointer rules.

## Name the file

Create the file yourself, in a private folder of its own outside any repository and outside every loop's state and configuration directory. A Cortex project memory folder (`projects/<name>/memory/` under looptender's config directory) is allowed. Name it by its resolved path. Then:

```sh
looptender feedback-records set -c /private/example/release-prep/looptender.yaml --path /private/example/memory/feedback.md
looptender feedback-records show -c /private/example/release-prep/looptender.yaml            # state, never the path
looptender feedback-records show -c /private/example/release-prep/looptender.yaml --private  # also the path
looptender feedback-records clear -c /private/example/release-prep/looptender.yaml           # the reference, never the file
```

`set` is refused, and writes nothing, for every reason the [decisions record](decisions-record.md#name-the-record) gives: a path that is not absolute, clean and printable; nothing there; a symbolic link, a non-regular file or a folder on the path that is a symbolic link; a path inside a Git worktree, a loop's state or configuration directory, or looptender's own per-user directories (apart from the project memory folders), including another spelling of them by case or Unicode normalization. Each observation repeats every check.

Who may name or clear it is the same as for the decisions record: the loop's owner thread, the loop's own thread when it has no owner, the loop's own headless session, or a person from an ordinary terminal outside BB.

**Succession carries it.** `init --succeeds` checks the earlier loop's file again and names it for the new loop (`This loop names loop <name>'s feedback records file.`). If the check fails, init warns and names none. Clear it on the earlier loop first to start the new loop without one.

## What a wake carries

When the loop names a file that is present, the goal context of each full `prompt_goal` wake gains `"feedbackRecords": "<path>"`, and the fixed text before that context gains one line:

```text
Feedback records: the file at feedbackRecords is this loop's Cortex feedback records file. Read its queue at takeover and before handoff. When an owner correction, a review finding or your own check shows a memory, continuity or process failure, append one observation to it in the same turn. It grants no permission, approval or release.
```

- The line never varies and never names the path.
- A missing or unsupported file, or a reference that cannot be read, is never pointed at. The context carries only `"feedbackRecordsUnusable": "a feedback records file is configured but cannot be used (missing)"`, or `(unsupported)` or `(unavailable)`, and the line is not sent. None of these stops a wake.
- The one-line goal form of `prompt_goal_on_change` does not repeat it.
- A handoff or switch-back brief carries the same pointer. Without `prompt_goal`, the brief's pointer lines include `Feedback records (Read its queue at takeover and before handoff. …): <path>`.
- **A loop that names none sends exactly the wake it sent before this file existed, byte for byte.** A test composes the wake before naming, after naming and after clearing, and compares the bytes.

The line is part of the goal context looptender's code composes, not of the [wake policy](setup.md) wording a prompt file can follow, so no policy wording version was added and no earlier wording changed.

## Status

`status` prints one line, and `status --json` carries `feedbackRecords` with the same fields as `decisionsRecord`:

- `feedback records: present, unchanged since it was named …`
- `feedback records: present, changed …`
- `feedback records: missing; the named file is not there (looptender never recreates it)`
- `feedback records: unsupported: …`
- `feedback records: unavailable: …`

Neither form carries the path. A loop that names no file shows no line and no field.

## What looptender does with it

The reference is `feedback-records.json` in the loop's state directory: the path, who named it and when, and the file's modification time and size when it was named. looptender never opens, reads, parses, copies or writes the file, and never recreates a missing one. The path goes only to the loop's own agent, in a wake or a brief. It never goes into reports, webhooks, Telegram, `status` or the panel. Naming, changing or losing the file sends nothing, sets or clears no hold, and refuses no other command. Supervision never files a record; the agent does.

The static test that guards the decisions record covers this file's code too: `internal/control/feedback_records.go` and `cmd/looptender/feedback_records.go`. `LoadFeedbackRecords` may be called only from the files that test checks.

## Limits

- **A pointer is not a reading or a filing.** That a wake carried the line does not show that the agent read the queue or filed a failure. Only the file's history, and the person, can show that.
- **No content check.** "Unchanged" means the same modification time and size. Validate the records with `looptender cortex records --file <path> --private --format feedback`, list what each open item needs next with `--format queue`, and add a record with [`looptender cortex records append`](cortex-records.md#append-a-feedback-record).
- **Older builds** neither read nor rewrite `feedback-records.json`. They send no pointer and show no line, and the file stays in place for a newer build.
