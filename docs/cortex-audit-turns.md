# Cortex turn audit (unreleased)

[`cortex check-turn`](cortex-check-turn.md) catches standing commitments and
corrections by fixed phrases, and prefers a miss to a wrong block. The turn
audit looks for the ones it missed. Once a day, a person runs:

```sh
looptender cortex audit turns --since 24h
looptender cortex audit turns --since 24h --json --max-cost-usd 0.25 --project /private/example-service
```

It reads that day's Claude Code turns for one project, sends the few that might
hold an unsaved commitment or correction to a small model, and writes what the
model finds as proposals. It never writes a memory record.

## What it does

1. **Finds the turns.** It reads Claude Code transcripts (`*/*.jsonl`) under
   each `--transcripts DIR`, by default `$CLAUDE_CONFIG_DIR/projects` and
   `~/.claude/projects`. Pass one `--transcripts` per account directory when
   you use several. It keeps the turns that began within `--since` (a duration
   up to 744h, or an RFC 3339 time) in sessions whose working directory belongs
   to the project in the Cortex registry. The project is resolved as in
   `check-turn`: `-c` for a loop's memory directory, `--project DIR` or
   `--slug NAME` for a registered project, otherwise the working directory. A turn repeated by a resumed or forked session counts
   once.
2. **Drops turns that saved something.** A turn is skipped when it wrote under
   the memory directory (an Edit or Write tool call, or a shell command that
   names it and writes), or when a file there changed between the turn's first
   and last entry.
3. **Selects, with no model.** Of the rest, it keeps a turn when the person's
   message has a correction-like word ("why", "don't", "stop", "wrong",
   "again", "remember", …) or the agent's text has a first-person future
   ("I'll", "I will") or a standing-time word ("from now on", "always",
   "every time", "next time", …). This filter is broad on purpose.
4. **Asks a small model.** It sends only the person's message (up to 1,500
   bytes) and the agent's matching sentences (up to 1,500 bytes) of each
   selected turn, a few turns per call, to `claude -p --model
   claude-haiku-5-5` (`--model` names another). Each turn is labelled with a
   short hash of its start time and message, not a path, session ID or project
   name. The call uses the person's Claude Code login and never an API key or
   a cloud-provider route (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`,
   `CLAUDE_CODE_USE_BEDROCK` and `CLAUDE_CODE_USE_VERTEX` are removed from its
   environment), runs in an empty temporary directory that is removed
   afterwards, with no tools, no settings, hooks or MCP servers, and saves no
   session. The model answers
   which turns hold a standing commitment or a correction, with a one-line
   claim and the words that signal it.
5. **Writes proposals.** Each finding becomes one file in
   `.proposals/turn-audit/` inside the memory directory: front matter with
   `type: proposal`, the kind, the session, the turn start and whether
   `check-turn` would have caught it, then the proposed claim and the cue. A
   finding already proposed is not written again. `cortex recall` and the
   index skip `.proposals/`, so a proposal is never read as an accepted rule.
   Accept one by writing the memory note in your own words; delete it to
   reject it.
6. **Reports.** One line, and one line of JSON appended to
   `.proposals/turn-audit/runs.jsonl`:

```text
turn audit since 2030-01-01T09:00:00Z: scanned 120 turns, 70 without a memory change, sent 40 to the model in 4 calls; 3 findings (1 commitments, 2 corrections), 1 caught by check-turn, misses 2; cost $0.0060 of $0.50
```

`--json` prints the same summary with the findings. `--dry-run` selects turns
and prints the counts, including the bytes of excerpts that would be sent,
without calling a model or writing anything.

## The cost cap

`--max-cost-usd` (default 0.50, at most 5.00) is enforced in code. Each call
gets the remaining budget as `--max-budget-usd`. Before the next call, the
audit estimates its cost from the cost per byte reported so far, with 50%
headroom, and stops when the estimate or the spend reaches the cap; the
summary then says how many selected turns were not sent. Claude Code checks `--max-budget-usd` after a reply, so a single call can end slightly above it and the reported total can exceed the cap by that call. A call that fails
without cost stops the run. The cost is the `total_cost_usd` that Claude Code
reports; on a subscription it is the usage the call counts against, not money.

## Miss rate

`misses` counts findings that `check-turn` would not have caught: a commitment
whose wording is not on its phrase list, or a correction whose wording is not
among its cues. `caughtByCheckTurn` is the rest: turns `check-turn` matched
but nothing was saved, for example because its hook is not installed.
`runs.jsonl` is where the usage report is to read `misses`, for a miss rate
of `misses` over `check-turn` detections plus `misses`. The current
[`cortex usage report`](cortex-usage.md) does not read it yet, and a day with
no run is unknown, not zero. A
proposal's cue is a candidate wording for the phrase list.

## Running it daily

Nothing schedules the audit, and looptender never starts a model call on its
own. To run it every day, use any scheduler you already have, or an
[owned schedule](schedules.md). An owned schedule runs an
agent with a prompt file rather than a bare command, so its prompt asks the
agent to run the audit and report the summary line:

```sh
printf '%s\n' 'Run: looptender cortex audit turns --since 24h --project /private/example-service' \
  'Report its summary line and nothing else. Do not edit memory or the proposals.' > /private/example/turn-audit.md
looptender schedule add --name "Turn audit" --route example-small \
  --prompt-file /private/example/turn-audit.md --workdir /private/example-service \
  --cron "30 21 * * *" --timezone UTC
```

The schedule is saved disabled and runs only once you enable it at the
revision you reviewed, and only while `looptender schedule daemon` or a
scheduler running `looptender schedule tick` is running ([run the
executor](schedules.md#run-the-executor)). The agent session it starts costs more than the audit
itself; a plain scheduler that runs the command directly does not.

## Boundaries

- Supervision never runs the audit. Model calls happen only when a person runs
  the command, or a schedule the person created and enabled runs it.
- It sends turn excerpts to the model through the person's own Claude Code
  login. It reads transcripts and the memory directory's modification times
  locally, writes only under `.proposals/turn-audit/`, and changes no memory
  record, settings file or hook.
- Codex and Grok Build (formerly Cursor) transcripts are not read yet.
