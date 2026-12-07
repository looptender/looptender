# Cortex check-turn (unreleased)

Agents say things like "from now on I'll run the docs check before every push"
in chat. The promise is lost at compaction or handoff unless it is written into
the project's Cortex memory. `looptender cortex check-turn` notices a turn that
makes such a standing commitment while nothing in Cortex changed, so the agent
records it or says it was not one.

It is opt-in. Nothing turns it on by itself, and looptender never writes to a
harness's settings.

## What it checks

For one turn, meaning the assistant text since the last real prompt:

1. It looks for first-person standing-commitment phrases, case-insensitive:
   "from now on" and "going forward" in a sentence with "I'll", "I will",
   "I won't" or "I've … and will"; "next time, I'll"; "in (the) future, I'll";
   "I'll always", "I'll never"; "I won't … again"; "won't happen again";
   "I'll remember"; "I'll make sure to always"; "I'll start doing … every/before/after";
   "noted for (the) future"; "lesson learned" with "I'll".
2. It ignores text that is not the agent's own prose: fenced and indented code,
   inline code, quoted lines (starting with `>`), and text in quotation marks,
   such as the person's own words or a reply explaining this check ("phrases
   like 'from now on'").
3. It skips promises scoped to the task at hand: "I won't push to the branch
   again", "I won't touch it again unless you ask", or one naming `#12`.
4. If a phrase matched and no file or folder under the project's Cortex memory
   directory has a modification time at or after the turn start, the result is
   `unrecorded_commitment`. Otherwise it is `ok`.

When a loop configuration is given with `-c`, the shared rules record, the
decisions record and the feedback records file that the loop names count as
memory too.

It makes no model calls and writes nothing. The rules prefer a miss to a wrong
block: one wrong block a day costs more than one missed promise.

## The core command

The core is host-neutral. Any harness or script can call it with the turn's
text and the time the turn began:

```sh
looptender cortex check-turn --text-file - --since 2030-01-02T03:04:05Z --project /private/example-service --json < reply.txt
looptender cortex check-turn --text "From now on I'll test first." --since 2030-01-02T03:04:05Z -c /private/example-loop/looptender.yaml
```

- `--text TEXT` or `--text-file FILE` (`-` for standard input, at most 16 MiB).
- `--since` is the turn start in RFC 3339.
- The memory directory comes from the existing Cortex resolver. With `-c`, it is
  the loop's named memory directory. Otherwise it is the project that
  `--project` (or the working directory) belongs to in the Cortex registry,
  found by walking up to a registered checkout; a Git worktree also matches its
  main checkout.
- `--json` prints `{"status","phrases","checkedPaths","changedPath"}`. Without
  it, one line: `ok: …` or `unrecorded commitment ("from now on"): nothing in
  <memory directory> changed since the turn began`.

| Exit | Meaning |
| --- | --- |
| 0 | `ok`: no commitment, or a memory change since the turn began |
| 1 | The check could not run (unregistered project, unreadable input) |
| 2 | Usage error |
| 3 | `unrecorded_commitment` |

## Claude Code Stop hook

`looptender cortex check-turn --hook claude-code-stop` reads the Stop hook
payload on standard input (`transcript_path`, `stop_hook_active`, `cwd`, and
`last_assistant_message` when present). It reads the transcript from the end,
back to the last `type:"user"` entry whose content is a string and that is not
`isMeta`, a compaction summary or a sidechain; that entry's timestamp is the
turn start. The project is the payload's `cwd` unless `-c` or `--project` is
given.

It prints `{"decision":"block","reason":…}` only for an unrecorded commitment.
The reason names the matched phrases and the resolved memory directory, and
says how to answer: record the commitment there, or say in one line that it is
not a standing commitment. When `stop_hook_active` is true, it always lets the
stop through, so the second stop after an answer is never blocked. Any error, a
missing transcript, an unregistered project or a malformed payload lets the stop
through too: a broken check never traps a session. Malformed transcript lines
are skipped.

Reading stops at 256 MiB from the end of the file; a longer turn passes.

### Turning it on

Print the snippet, then add it to the `hooks` section of your own Claude Code
settings (for example `.claude/settings.local.json` in a project, or the user
settings file):

```sh
looptender cortex hook print claude-code
looptender cortex hook print claude-code -c /private/example-loop/looptender.yaml
```

```json
{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "looptender cortex check-turn --hook claude-code-stop",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

To turn it off, remove that entry.

## Other harnesses

Codex and Grok Build (formerly Cursor) have no adapter yet. Once their hook
surfaces can run a command when a turn ends and can ask the agent to continue,
an adapter only needs the turn's assistant text and start time; it then calls
the core command and maps exit 3 to that harness's "continue with this message"
answer. A harness that can only notify, not block, can still show the one-line
result.

## Boundaries

- Supervision never runs this command. Checks, ticks and wakes still never read
  transcript text. Only a hook the person configured runs it, and its answer
  goes to the harness, not to the loop.
- It reads the transcript's turn and the modification times under the memory
  directory. It opens no memory file and records nothing.
- Phrase matching is a stopgap until lessons-loop detection replaces it; see the
  [roadmap](roadmap.md#cortex-memory-pack-planned).
