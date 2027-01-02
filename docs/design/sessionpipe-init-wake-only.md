# Setup that turns on wakes for an observed Sessionpipe session (design)

Status: **accepted on 1 January 2027, all seven recommendations, and built.**
`looptender init --agent sessionpipe --wake-when-idle` shows a review and
writes `sessionpipe.send: wake_only` after a typed `yes`.
[How to use it](../sessionpipe.md#turning-wakes-on-at-setup). This setup
itself was checked only as far as Sessionpipe's refusals. The rest of this page
is the proposal as accepted, with source references for `main` at `88073d88e`;
[what was built differently](#built-differently-from-the-proposal) comes first.

## Built differently from the proposal

The flag, the refusals, the limits and the steps are as proposed. The
review's fixed sentences changed where the proposal said more than Looptender
can know, or left something out:

- **Where a wake lands.** The proposal said a wake arrives in the open session
  as a new message. A Claude Code chat is woken only while it runs
  `sessionpipe wait`; otherwise
  [nothing is sent](../sessionpipe.md#a-claude-code-chat-has-to-be-listening). The review
  says so, and setup prints the words to type in the chat
  ([what was seen](../sessionpipe.md#a-wake-in-an-open-chat)).
- **After a refusal.** The proposal said nothing is sent after a refusal, a
  policy block or a restriction. The tier-0 file carries no error class. The
  review says that nothing is sent after a turn that ended in error, whatever
  the error, and that a refusal that ended as an ordinary turn cannot be seen.
- **Lines Looptender adds.** A wake may carry short fixed lines, such as the
  away state. The review says so. They count toward the size limit when the
  wake is sent, so a text just under the limit can be refused then.
- **Turning it off.** Removing only the `send` line leaves a configuration
  that is refused, because a loop that sends nothing may have no prompt. The
  review names both lines.
- **Hidden characters** in the text are shown as escapes, and each of its
  lines starts with `| `, so a text cannot hide or imitate part of the review.
- **Flags the review does not show** are refused with `--wake-when-idle`, such
  as `--deadline`, `--no-idle-spacing` and the WORK memory flags.
- **The text is copied** to `wake.md` in the new setup directory. Later edits
  to the original file change nothing.

The open question about spacing is answered: on an observed loop with no
repository, `idle_spacing` of 10 and 50 minutes sends at minutes 0, 10, 30,
70, 120 and 170, and a send limit of 3 holds the loop after the third
(`TestIdleSpacingSpacesAnObservedSessionsWakesWithNoRepository`).

It changes no rule in [AGENTS.md](../../AGENTS.md) and no part of the
documented [wake](../sessionpipe.md#waking-an-observed-session-opt-in): the
wake stays one per loop, opt-in, the supervisor's own bounded send through
`sessionpipe ask` on the same device, with every hold, limit and spacing rule
in force. Nothing here lets a person, a board, a phone or Studio answer or
message a session through Sessionpipe.

## Questions for the owner

All were answered as recommended. Each has a recommendation. "Otherwise" says what the other answer costs.

| # | Question | Recommendation | Otherwise |
| --- | --- | --- | --- |
| 1 | May `init` write `send: wake_only` at all? | **Yes, only behind a flag a person types**, `--wake-when-idle`. Without the flag, setup writes an observed loop exactly as today and never asks about wakes. | Today the only way is to edit the configuration by hand and add a prompt, with no review of what the wake will do. Keeping that is safe and stays the hardest path |
| 2 | Who may use the flag? | **Refuse it from a session that carries a BB thread or supervisor marker** (`BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP`, `KEEPGOING_SUPERVISED_LOOP`), as `start` refuses a loop's first session. A cooperative check, not proof of a person, and the page says so. | An agent could set up a loop that sends to a session a person is typing into. It can already do that by writing the file; the refusal keeps the easy path a person's |
| 3 | Is the review confirmed, and how? | **Yes: setup prints the review below and writes only after the person types `yes`.** With `--non-interactive` the flag is refused in the first slice. | A script can still write the configuration itself. Allowing the flag without a typed answer makes the review decorative |
| 4 | Where does the wake's text come from? | **`--task` or `--task-file`, required with the flag**, refused at setup when the composed wake would exceed the 20,000-byte limit the adapter already enforces. `--with-goal` stays refused. | Without a required text, setup would have to invent a prompt. With `--with-goal`, the goal counts toward the limit on every wake, which needs its own review line |
| 5 | Which limits does setup write? | **A send limit is required: `--max-sends N`, with no default**, and setup writes idle spacing (`first: 10m`, `max: 50m`). | Without idle spacing an idle session is woken at every check, every five minutes by default. An observed loop has no repository to show progress, so every wake reads as having changed nothing; spacing is what slows it, and the send limit is what ends it |
| 6 | Does setup run anything in sessionpipe? | **No.** It prints `sessionpipe ask on` and `sessionpipe control folders add <folder>` for the person to run, as it prints the sink line today, and `doctor` reports what is missing. | Running `ask on` installs sessionpipe's user service and allows a folder. That is the person's decision in sessionpipe, and AGENTS.md has Looptender install nothing but its own services |
| 7 | Does this need a sentence in AGENTS.md? | **No.** It adds no send, no conversation and no reach: the wake exists, and this is a reviewed way to opt one loop in. | If the owner reads it as widening what Looptender may do, the sentence comes first and this waits for it |

## What happened before this was built

- `init --agent sessionpipe` writes an observed loop: `adapter: sessionpipe`,
  the session and the events file. It refuses `--task`, `--task-file`,
  `--with-goal` and every route flag (`setupSessionpipe`,
  `cmd/looptender/init_sessionpipe.go`), and prints that the session is never
  woken.
- A wake is turned on by editing the file: add `send: wake_only` under
  `sessionpipe` and a `prompt` or `prompt_file` under `loop`
  ([Waking an observed session](../sessionpipe.md#waking-an-observed-session-opt-in)).
- Nothing shows the person what that edit means before the first wake. The
  facts are spread over the Sessionpipe page and the configuration reference:
  how often, how many, what text, into which session, and what must be turned
  on in sessionpipe.
- `doctor` then checks the result: its `send` step reads `sessionpipe ask status`.

## What is proposed

```
looptender init --agent sessionpipe --session claude-code:<id> \
  --wake-when-idle --task-file wake.md --max-sends 20
```

Setup validates as today, composes the configuration, and prints the review.
It writes only after `yes`. Any other answer, or the end of input, writes
nothing.

### The review a person sees

Every line is a fact from the configuration about to be written, or a fixed
sentence. The example uses fictional values.

```text
This loop will SEND to a session. Read before you answer.

Session:      claude-code:0aaaaaaa-1111-4222-8333-444444444444
              An observed session is usually one you have open and type into.
              A wake arrives there as a new message from looptender.
The message:  20 lines, 1,184 bytes, from wake.md (limit 20,000 bytes)
              ---
              <the text, whole>
              ---
When:         only while the session reads idle: not while it works, waits on
              you, has background work, is in error, or cannot be read.
How often:    at the first idle check, then spaced from 10 minutes up to 50,
              because looptender cannot see whether a wake changed anything.
How many:     at most 20 sends, then the loop holds for you.
How:          sessionpipe ask claude-code:<id> --quiet --text -
              on this computer. looptender never reads the answer.
Never:        no nudge, re-prompt, stop, handoff or move to another route.
              Nothing is sent after a refusal, a policy block or a restriction.
You set up:   sessionpipe ask on
              sessionpipe control folders add <the session's folder>
              looptender runs neither. Until both are done every wake is
              refused and nothing reaches the session.
Stop it:      looptender pause or stop, at any time; or remove the send line.
Older builds: a looptender from before v0.3.0 refuses this configuration and
              stops checking the loop.

Write this setup? Type yes to write it:
```

The message is shown whole, because it is what will be sent and the person
wrote it. It is the person's own file, not a transcript, and setup keeps no
copy beyond the configuration.

### What setup writes

```yaml
loop:
  adapter: sessionpipe
  prompt_file: wake.md
  sessionpipe:
    session: claude-code:0aaaaaaa-1111-4222-8333-444444444444
    events_file: <path>
    send: wake_only
  limits:
    max_sends: 20
  progress:
    idle_spacing: {first: 10m, max: 50m}
```

After writing, setup prints the same three steps as today (the sink line,
`doctor`, `start`), with the two sessionpipe commands from the review before
`doctor`.

### What it refuses

- `--wake-when-idle` without `--task` or `--task-file`, or without `--max-sends`.
- `--wake-when-idle` with `--non-interactive` or `--json`.
- `--wake-when-idle` from a session carrying a BB thread or supervisor marker.
- `--wake-when-idle` in the shell of a Claude Code or Codex chat. The refusal
  prints the command to run in a terminal instead.
- A composed wake over 20,000 bytes.
- Anything it refuses today: routes, fallbacks, a goal, memory import.

`--dry-run` prints the review and the configuration, asks nothing and writes
nothing.

## What does not change

- The reader, the tier-0 rule and what is kept.
- The wake itself: `internal/adapter/sessionpipe/send.go` is not touched.
- The decision engine. `wake_only` already runs the ordinary rules.
- Setup runs neither `sessionpipe ask on` nor `sessionpipe control folders add`.
- Studio. A Studio form for this would be its own design, since a Studio
  session started from a BB thread must not be able to confirm it.

## Order of work

All four steps are done.

1. The flag, its refusals and the review, with `--dry-run` only: nothing can be
   written yet. Tests: each refusal; the review names the session, the byte
   count, the limit and the spacing from the composed configuration, not from
   constants; a marker in the environment refuses.
2. The confirmation and the write. Tests: `yes` writes exactly the reviewed
   configuration; any other answer, and end of input, write nothing; the
   written file loads and `doctor` reports `send` for it.
3. The real-program check: a loop set up this way, against the pinned
   sessionpipe in a scratch home, has its first wake refused as `ask_off`,
   then as `folder`, with nothing delivered. A delivered wake needs a provider
   turn and stays the owner's to start.
4. Docs: the Sessionpipe page's wake section and the five-minute walkthrough.

## Not answered here

- Whether the spacing written should hold after some number of unchanged wakes
  (`idle_spacing.hold_after`). The send limit already ends the loop; a second
  stop could be added to the review later.
- A way to turn wakes on for an existing observed loop. `init` creates loops;
  changing one is the route editor's or a hand edit.
- Whether the review should show sessionpipe's present state (asking on, the
  service running). That would have setup run `sessionpipe ask status`, which
  it does not do today; `doctor` does.
