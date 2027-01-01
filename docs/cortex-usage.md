<a id="cortex-usage-log-and-report-unreleased"></a>

# Cortex usage log and report

In v0.5.0. `cortex index propose`, which reads this log, is from v0.6.0.

The default way agents get project memory is the short `MEMORY.md` index plus
[`cortex recall`](cortex-recall.md). Improving that memory starts with knowing
how it is used: which sessions read the index before conversation history,
which recall queries find nothing, which records are retrieved often and which
never are. The usage log records this on the person's own machine, and
`cortex usage report` summarizes it.

It is off until `cortex usage enable` is run for a project. The command does
not check who runs it, so an agent with a shell can turn it on too.

## What is recorded

One line per observed event, in a private, versioned JSON Lines file:

| Event | When | Fields kept |
| --- | --- | --- |
| `index_read` | The agent reads the project's `MEMORY.md`, or runs `cortex recall` with no query (the digest). | time, session key, host, how (`read`, `cli`, `mcp`) |
| `recall` | The agent runs `cortex recall --query`, as a command or through the MCP tool. | the query text, the result count, the record IDs returned and the IDs of matching records the answer left out |
| `open` | The agent reads a record file in the project's memory directory. | the record ID |
| `due` | The agent runs `cortex due`, as a command or through the `cortex_due` MCP tool. | the obligation IDs listed, the count due, and whether it was a complete or partial `--at wake` listing |
| `history_read` | The agent reads conversation history with `bb thread show`, `get`, `log`, `messages`, `output`, `search` or `history`. | nothing else |

A record ID is the file's path relative to the memory directory, the same
path `cortex recall` prints. Every event also keeps the time (UTC, to the
second), the session key and the agent host's name (`claude-code`, not a
machine name). The session key is a one-way hash of the host's session ID,
cut to 16 hexadecimal characters. Query text is cut at 512 bytes, and an event
keeps at most 64 record IDs. Nothing else from the tool call is kept: no file
contents, no recall excerpts, no command output, no other commands.

For `cortex due` the hook reads the obligation IDs and the cue from either
output form: the `--json` object (`cue`, `items[].id`, `more`) or the text
listing. When the call listed fewer obligations than were due (`more`, or a
`--limit`), it is recorded as a partial wake listing. Output in neither form
is counted as a call with an unreadable result.

## Where it is kept

```text
<Cortex root>/<slug>/usage/cortex-usage.v1.json    opt-in setting
<Cortex root>/<slug>/usage/cortex-usage.v1.jsonl   the log
```

The directory is created `0700` and both files `0600`. It sits beside the
project's `memory` folder, not inside it, so `cortex recall`, `cortex manifest`
and linked agent folders never see it. The Cortex root is outside every Git
checkout (see [where Cortex lives](project-work.md#where-cortex-lives)).
Nothing here goes into a loop's `state.json`, and nothing is sent anywhere.

The log is bounded by age and size. Every append checks the oldest event:
when it is older than 90 days, or when the log has passed 2 MiB, the log is
rewritten without events older than 90 days, and then trimmed, oldest first,
to half the size limit. A small log therefore keeps nothing, query text
included, for more than 90 days after its next append. Appends and rewrites
hold a lock file, `cortex-usage.lock` in the same directory, so a rewrite never
loses a concurrent append. A hook that cannot take the lock within two seconds
drops its event rather than delay the tool call. A symbolic link in place of the log or its directory is refused. Lines
from a newer format version are skipped and counted, not rewritten by
`report`; a prune by this build drops them.

## Turning it on

```sh
looptender cortex usage enable --slug example-svc
looptender cortex usage status --slug example-svc
looptender cortex usage disable --slug example-svc
```

`--project DIR` works in place of `--slug`. The project must already be
registered with `cortex init`. Disabling stops recording and keeps the log. To
delete what was recorded, remove `cortex-usage.v1.jsonl` from the project's
`usage` directory; the next recorded event starts a new log.

## Hooks: how events reach the log

Recording is done by a host hook, not by the commands themselves: `cortex
recall` stays read-only and writes nothing. The hook runs after a tool call
and costs no model tokens. Print the hook settings with:

```sh
looptender cortex usage hook-settings --slug example-svc
```

`looptender cortex hook print claude-code --slug example-svc` prints this hook
together with the [check-turn](cortex-check-turn.md) `Stop` hook as one
snippet. The command calls `looptender` from the `PATH` of the shell Claude
Code runs hooks in; replace it with an absolute path if that shell does not
find it. The trailing `2>/dev/null || true` keeps a missing or older binary
from reporting a hook error after every tool call.

```json
{
  "hooks": {
    "PostToolUse": [
      {
        "hooks": [
          { "command": "looptender cortex usage hook --slug example-svc 2>/dev/null || true", "timeout": 10, "type": "command" }
        ],
        "matcher": "Read|Bash|mcp__.*__cortex_recall|mcp__.*__cortex_due"
      }
    ]
  }
}
```

Add the `hooks` entry to the project's `.claude/settings.json` or
`.claude/settings.local.json`. This covers both routes qualified in
[CXT3](cortex-delivery-qualification.md): Claude Code run directly as a CLI,
and Claude Code launched by BB, which also loads project settings. looptender
never writes these settings itself.

`cortex usage hook` reads the host's hook payload on standard input. It always
exits 0 and prints nothing, so it cannot block or change a tool call. It
records nothing when the project has not opted in, when the slug is unknown,
or when the payload is not one it understands.

The hook adapter is the only host-specific part. The log format and the
report do not depend on the host; another host needs only an adapter that
maps its tool-call events to the same five event kinds.

## The report

```sh
looptender cortex usage report [--project DIR | --slug NAME] [--since 7d|36h|2026-01-02] [--never-days 30] [--top 5] [--private] [--json]
```

Read-only. With no `--project` or `--slug` it reports every registered project
that has a usage setting. For each project:

- **Sessions**: how many sessions first touched Cortex (index, recall, a
  record or `due`) and how many first read conversation history. A session
  with neither leaves no event in the log, so the report cannot count it and
  `not observed` reads 0.
- **Reads**: index reads, record files opened, history reads.
- **Recall**: queries, and how many returned no records. Query text is shown
  only with `--private`, in text and in JSON.
- **Most and least retrieved records**, counting both "returned by recall"
  and "opened".
- **Never retrieved in N days**: records in the memory directory that no
  recall returned and no session opened in the last `--never-days` days. These
  are candidates to merge or drop, not instructions to do so. The report says
  when the log is shorter than the window. `--since` does not narrow this list.
- **Obligations**: `due` calls, obligations surfaced, and how many are
  resolved. An obligation counts as resolved when a `--at wake` call listed it
  and a later `--at wake` call that listed everything due did not. Obligations
  only ever listed by a path or command cue are not counted as resolved,
  because those calls do not list everything that is open; a partial wake
  listing never counts as the later call.

The log is also the evidence for
[`cortex index propose`](cortex-index.md#proposing-lines-from-the-usage-log),
which proposes `MEMORY.md` lines to add or remove. It is read-only and proposes
nothing while the log is off, and no removal until the log covers 60 days and 50
sessions.

## What this does not establish

The log shows tool calls the hook saw. It does not show what an agent read
inside its context from other sources, whether it used what it read, or why a
query found nothing. A session that reads history through a route without the
hook, or reads memory without a tool call, is not observed. An event the
hook could not lock in time is not recorded. The report
measures; it changes no memory file, and promoting, merging or dropping a
record stays a person's or a reviewed agent's decision.
