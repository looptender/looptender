<a id="cortex-turn-audit-unreleased"></a>

# Cortex turn audit

In v0.5.0. The `--command cortex-audit-turns` schedule, and removing every
billing variable `doctor` warns about, are from v0.6.0.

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
   name. The call is meant to run on a Claude subscription login, not an API
   key, a named profile, federation or a cloud-provider route: every variable
   `looptender doctor` warns about for a Claude Code route
   ([billing variables](diagnostics.md#billing-variables-a-headless-turn-would-inherit))
   is removed from its environment, from the same list. Variables that list
   does not cover pass through, including `CLAUDE_CODE_OAUTH_TOKEN`, which
   Claude Code ranks above the `/login` login: when it is set, the call uses
   that token's claude.ai account, which may not be the login in the audit's
   configuration directory. `ANTHROPIC_BASE_URL` is also kept, so a gateway
   or proxy in the environment still carries the call and receives the
   subscription login's `Authorization` header. The call runs in an empty
   temporary directory, with no tools, no settings, hooks or MCP servers, and
   saves no session. The excerpts go to Claude Code on standard input. The
   audit's own fixed instructions go in a file only your user (and the
   system's administrators) can read, next to that empty directory, through
   `--system-prompt-file`, which Claude Code has had since 1.0.55. Both are
   removed when the call ends, also when it fails or runs out of time. If the
   removal keeps failing it is given up after a few tries, without a message, and if the
   audit itself is killed, they stay in the temporary directory; the file never
   holds excerpts. The model answers
   which turns hold a standing commitment or a correction, with a one-line
   claim and the words that signal it. It also marks each one **standing**
   (a rule for later sessions and other tasks) or **one-off** (about the
   current task, one file, branch, pull request, run or message).
5. **Checks memory.** A finding can be saved in a later turn of the same
   session, so each standing finding is checked against the memory directory
   as it is when the audit runs (`.proposals/` and other hidden entries are
   skipped). Every record is scored by its best window of three lines (or its
   name and description) against the claim's words, each word weighted by
   how rare it is across the records. The top 3 records scoring at least 0.3
   go with the claim to the same model in one more call, which answers
   whether one of them already states the same rule. A record that only
   shares the topic does not count. A finding with no record above 0.3 is
   unsaved without a call. If that call fails or the budget is spent, every
   standing finding counts as unsaved and the summary says so.
   **On Windows this step is not supported**, because Looptender does not read
   project memory records there. The audit says so on standard error and goes
   on. A finding already in memory is proposed again and counts as unsaved, so
   the miss rate can be too high.
6. **Writes proposals.** Each standing finding that no record covers becomes
   one file in `.proposals/turn-audit/` inside the memory directory: front
   matter with `type: proposal`, the kind, the session, the turn start and
   whether `check-turn` would have caught it, then the proposed claim and the
   cue. One-off and covered findings are counted but not written. A finding
   already proposed is not written again. `cortex recall` and the index skip
   `.proposals/`, so a proposal is never read as an accepted rule. Accept one
   by writing the memory note in your own words; delete it to reject it.
7. **Reports.** One line, and one line of JSON appended to
   `.proposals/turn-audit/runs.jsonl`:

```text
turn audit since 2030-01-01T09:00:00Z: scanned 120 turns, 70 without a memory change, sent 40 to the model in 5 calls; 6 findings (3 commitments, 3 corrections), 2 one-off, 1 already in memory, 3 unsaved: 1 caught by check-turn, misses 2, miss rate 67%; cost $0.0070 of $0.50
```

`--json` prints the same summary with the findings, each with `standing`,
`coveredByMemory` and `coveredBy`. `--dry-run` selects turns and prints the
counts, including the bytes of excerpts that would be sent, without calling a
model or writing anything. `--no-write` calls the model and reports, but
writes no proposal and no run log, for measuring a window again.
`--until RFC3339` ends the window before now, so a past day can be read
again.

## The cost cap

`--max-cost-usd` (default 0.50, at most 5.00) is enforced in code. Each call
gets the remaining budget as `--max-budget-usd`. Before the next call, the
audit estimates its cost from the cost per byte reported so far, with 50%
headroom, and stops when the estimate or the spend reaches the cap; the
summary then says how many selected turns were not sent. Claude Code checks `--max-budget-usd` after a reply, so a single call can end slightly above it and the reported total can exceed the cap by that call. A call that fails
without cost stops the run. The cost is the `total_cost_usd` that Claude Code
reports; on a subscription it is the usage the call counts against, not money.

## Miss rate

Only **unsaved** findings count toward the miss rate: standing, and not
covered by any memory record. One-off findings and findings already in memory
are reported but are not misses. Of the unsaved findings, `caughtByCheckTurn`
are the ones `check-turn` matched but nothing was saved, for example because
its hook is not installed, and `misses` are the rest: a commitment whose
wording is not on its phrase list, or a correction whose wording is not among
its cues. `missRate` is `misses` over unsaved findings and is left out when
there are none. `runs.jsonl` is where the usage report is to read it. The
current [`cortex usage report`](cortex-usage.md) does not read it yet, and a
day with no run is unknown, not zero. A proposal's cue is a candidate wording
for the phrase list.

## Running it daily

Supervision never schedules the audit. To run it every day, add a
[command schedule](schedules.md#command-schedules), which runs the audit
directly and starts no agent session:

```sh
looptender schedule add --name "Turn audit" --command cortex-audit-turns \
  --slug example-service --cron "30 21 * * *" --timezone UTC
```

It runs `cortex audit turns --since 24h --slug example-service
--max-cost-usd 0.5 --json` once a day, under the owned-schedule limits, with
`--max-cost-usd` from the schedule (0.50 by default, at most 5.00). A run
that stops at the cap is recorded as partial (`stopped_at_cost_cap`). The
schedule is saved disabled and runs only once a person enables it at the
revision they reviewed, and only while `looptender schedule daemon` or a
scheduler running `looptender schedule tick` is running ([run the
executor](schedules.md#run-the-executor)). It reads the transcripts of the
executor's own login; pass `--transcripts` by running the command yourself,
or from another scheduler, when you use several account directories.

## Boundaries

- Supervision never runs the audit. Model calls happen only when a person runs
  the command, or a schedule the person created and enabled runs it.
- It sends turn excerpts, and for the memory check short excerpts of the
  nearest memory records with their file paths, to the model through the person's own Claude Code
  login. It reads transcripts, the memory records and their modification
  times locally, writes only under `.proposals/turn-audit/`, and changes no memory
  record, settings file or hook.
- Codex and Grok Build (formerly Cursor) transcripts are not read yet.
- A session belongs to the project through its working directory, so a
  session whose working directory has since been removed (a finished
  worktree, for example) is not read.
