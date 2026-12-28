# Cortex check-turn

Released in v0.5.0.

Agents say things like "from now on I'll run the docs check before every push"
in chat. The promise is lost at compaction or handoff unless it is written into
the project's Cortex memory. The same holds for a person's correction ("why did
you push without asking", "I told you to keep replies short"). `looptender
cortex check-turn` notices a turn that makes such a standing commitment, or
answers such a correction, while nothing in Cortex changed, so the agent
records it or says it was not one. A [daily audit](cortex-audit-turns.md)
looks for the ones these phrases miss.

It is opt-in. Nothing turns it on by itself, and looptender never writes to a
harness's settings.

## What it checks

For one turn, meaning the assistant text since the last real prompt:

1. It looks for first-person standing-commitment phrases, case-insensitive:
   "from now on" and "going forward" in a sentence with "I'll", "I will",
   "I won't" or "I've … and will"; "next time, I'll"; "in (the) future, I'll";
   "I'll always", "I'll never"; "I won't … again"; "won't happen again";
   "I'll remember that…" or "I'll remember to always"; "I'll make sure to always"; "I'll start doing … every/before/after";
   "noted for (the) future"; "lesson learned" with "I'll".
2. It ignores text that is not the agent's own prose: fenced and indented code,
   inline code, quoted lines (starting with `>`), and text in quotation marks,
   such as the person's own words or a reply explaining this check ("phrases
   like 'from now on'").
3. It skips sentences that are not the agent's own promise: conditional or
   reported ones ("if I said…", "had I written…", "would", "you asked me to
   promise I'll…"), and sentences about the check itself (mentioning phrases,
   hooks, matches, flags or blocks).
4. A phrase and its "I'll" must be in the same clause: a sentence is split at
   ";" and at ", and", ", but" and ", so". "The job runs hourly from now on, and
   I'll check the first run" does not count.
5. It skips promises scoped to the task at hand: "I won't push to the branch
   again", "I won't touch it again unless you ask", "I'll start reviewing #12",
   "I'll remember to update the PR body after this push"; and idioms such as
   "going forward with the merge" and "I'll never know".
6. In the person's message that began the turn, it looks for corrections (see
   below).
7. If a phrase or a correction matched and no file or folder under the
   project's Cortex memory directory has a modification time at or after the
   turn start, the result is `unrecorded_commitment`, or
   `unrecorded_correction` when only a correction matched. Otherwise it is
   `ok`. A proposal written under `.proposals/` in the memory directory counts
   as a change.

### Corrections in the person's message

The cues, case-insensitive and tolerant of a missing apostrophe and common
typing slips such as "oyu" or "u":

| Cue | Matches | Does not match |
| --- | --- | --- |
| `why did you` | "why did/didn't/are/have you…" | "why does it…", "why is the build red", "why do you think…", "why would you use…", "why did we…" |
| `I told you` | "I told/asked you", "I've told you", "how many times" | "I asked you about…", "how many times does it retry" |
| `I said` | "no, I said not to…", "as I said", "like I said" | "I said yes earlier" |
| `you forgot` | "you forgot/missed/ignored/skipped", "you keep asking…", "you should have checked/asked/…", "you were supposed to" | "you keep going", "you keep track of…", "you should have received/access…" |
| `stop doing` | "stop asking me…", "please stop adding…" | "stop the job" |
| `that's wrong` | "that's wrong", "that's not what I asked", "you're wrong" | "what's wrong with…", "is it wrong?" |
| `don't … again` | "don't/never … again / anymore / from now on / every time" | "don't worry…", "don't understand…", "don't need to…" |
| `don't ever` | "don't ever…", "never do that" | "I never logged in" |
| `add a rule` | "add the rule", "make that a rule", "remember this.", "remember … next time/from now on/always" | "do you remember…", "remember to bring the slides tomorrow" |

It reads only text the person typed. It skips code, quoted text and
blockquotes as above, tagged blocks such as `<system-reminder>…</system-reminder>`,
messages longer than 2,000 bytes (pasted material), and messages that are not
the person's: messages from other agents and BB (`[bb …`), automatic wakes,
interruptions, and lane briefs (starting "You are a…", a Markdown heading,
"Task:", "Context:" and similar). A question, a request or approval with none
of these cues passes.

When a loop configuration is given with `-c`, the shared rules record, the
decisions record and the feedback records file that the loop names count as
memory too.

Only the last 256 KiB of the turn's text is checked, so the cost is bounded
however long the turn is. If the memory directory has more than 50,000 entries,
the check cannot run: exit 1 in the core command, and the hook lets the stop
through.

It makes no model calls and writes nothing. The rules prefer a miss to a wrong
block: one wrong block a day costs more than one missed promise.

## The core command

The core is host-neutral. Any harness or script can call it with the turn's
text and the time the turn began:

```sh
looptender cortex check-turn --text-file - --since 2030-01-02T03:04:05Z --slug example-service --json < reply.txt
looptender cortex check-turn --text "From now on I'll test first." --since 2030-01-02T03:04:05Z -c /private/example-loop/looptender.yaml
looptender cortex check-turn --message "why did you push without asking" --text "Sorry." --since 2030-01-02T03:04:05Z --project /private/example-service
```

- `--text TEXT` or `--text-file FILE` (`-` for standard input, at most 16 MiB):
  the assistant's text of the turn.
- `--message TEXT` or `--message-file FILE`: the person's message that began
  the turn. At least one of the assistant text and the message is needed; only
  one of them can come from standard input.
- `--since` is the turn start in RFC 3339.
- The memory directory comes from the existing Cortex resolver, with the same
  flags as `cortex usage`, `init` and `status`: `--project DIR` (a registered
  checkout) or `--slug NAME` (a registered slug). `-c` uses the loop's named
  memory directory instead. With none of them, the working directory (the
  payload's `cwd` in hook mode) is matched by walking up to a registered
  checkout; a Git worktree also matches its main checkout, so lanes in
  worktrees need no flag.
- `--json` prints `{"status","phrases","corrections","checkedPaths","changedPath"}`,
  where `corrections` lists the matched correction cues. Without it, one line:
  `ok: …`, `unrecorded commitment ("from now on"): nothing in <memory
  directory> changed since the turn began`, or `unrecorded correction ("why did
  you"): …`.

| Exit | Meaning |
| --- | --- |
| 0 | `ok`: no commitment or correction, or a memory change since the turn began |
| 1 | The check could not run (unregistered project, unreadable input) |
| 2 | Usage error |
| 3 | `unrecorded_commitment` or `unrecorded_correction` |

## Claude Code Stop hook

`looptender cortex check-turn --hook claude-code-stop` reads the Stop hook
payload on standard input (`transcript_path`, `stop_hook_active`, `cwd`, and
`last_assistant_message` when present). It reads the transcript from the end,
back to the last real prompt; that entry's timestamp is the turn start. A real
prompt is a `type:"user"` entry that is not `isMeta`, a compaction summary or a
sidechain, and whose content is a string, or a list with an image, a document
or text other than "[Request interrupted…". Tool results are never prompts. It
stops collecting text after 256 KiB, while still reading back to the prompt.
The prompt's text is the person's message. The project is the payload's `cwd` unless `-c` or `--project` is
given.

It prints `{"decision":"block","reason":…}` only for an unrecorded commitment
or correction. The reason names the matched phrases or cues and the resolved
memory directory, and says how to answer: record the commitment or the lesson
there, or say in one line that it is not a standing commitment or not a
correction. When `stop_hook_active` is true, it always lets the
stop through, so the second stop after an answer is never blocked. Any error, a
missing transcript, an unregistered project, a malformed payload, a usage error
or a crash lets the stop through too: in hook mode the command always exits 0,
because Claude Code treats exit 2 as a block. A broken check never traps a
session. Malformed transcript lines
are skipped.

Reading stops at 256 MiB from the end of the file; a longer turn passes.

### Turning it on

Print the snippet, then add it to the `hooks` section of your own Claude Code
settings (for example `.claude/settings.local.json` in a project, or the user
settings file). It is one snippet for both Cortex hooks: the `Stop` hook below,
and the [usage log](cortex-usage.md) `PostToolUse` hook for the project named
by `--slug`, or else the registered project of the working directory. With no
registered project and no `--slug`, it prints the `Stop` hook alone and says
so on standard error. With `-c`, the `Stop` hook uses the loop's memory
directory, and the usage hook is included only when `--slug` names its
project, so the two never point at different projects by accident. The usage
hook records nothing until `cortex usage enable` is run. The command only
prints; it never writes settings. Both commands call `looptender` from the
`PATH` of the shell Claude Code runs hooks in; replace it with an absolute
path if that shell does not find it. Both end in `2>/dev/null || true`, so a
missing or older binary lets the tool call or the stop through.

```sh
looptender cortex hook print claude-code
looptender cortex hook print claude-code --slug example-service
looptender cortex hook print claude-code -c /private/example-loop/looptender.yaml
looptender cortex hook print claude-code --route-account
```

From v0.7.0, `--route-account` adds a third hook, which is not a Cortex hook: at
each prompt it records which Claude directory a BB loop's own thread runs with
([accounts](accounts.md#record-it-at-each-turn)). Without the flag the snippet
does not include it.

With no registered project, the snippet is:

```json
{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "looptender cortex check-turn --hook claude-code-stop 2>/dev/null || true",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

The `2>/dev/null || true` keeps a missing or older `looptender`, one without
`check-turn`, from blocking: it fails, and the stop goes through. A block is
JSON on standard output with exit 0, so nothing is lost. To turn it off, remove
that entry.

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
  directory. It opens no memory file and records nothing. It makes no model
  call; only the separate [daily audit](cortex-audit-turns.md) does, when a
  person runs it.
- Phrase matching is a stopgap until lessons-loop detection replaces it; see the
  [roadmap](roadmap.md#cortex-memory-pack-in-progress).
