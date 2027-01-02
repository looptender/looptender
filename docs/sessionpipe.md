# Sessionpipe integration

The IN, OUT and opt-in idle-wake slices described here are included in v0.3.0.
Release availability does not certify installed artifacts, receiver/GUI/phone
acceptance or live wakes. The stricter newly read sequence validation below was
added in v0.4.0. See the dated [upstream review](#current-upstream-review-2026-11-27).

The release has two separate sessionpipe integrations:

- **IN, [observed sessions](#observed-sessions):** `adapter: sessionpipe`
  observes one agent session that sessionpipe reports, from a tier-0 file sink
  the person adds. By default the session is observed, never woken.
  [Explicit `wake_only`](#waking-an-observed-session-opt-in) is separate;
  observation alone never sends, re-prompts or stops it. A loop may also opt
  in to [reading limits from a second, tier-1 file](#limits-from-a-tier-1-file-opt-in).
  Looptender uses event metadata and the turn end reason to match turns
  and reads usage windows and the error class of a failed turn.
- **OUT, reporting:** opt-in reports to a receiver the person runs, described
  from [Setup](#setup) on. The report format is not a supervision adapter. It
  cannot observe, wake, send to, stop or own an agent session, answer a hold, or
  change routes. Supervision continues through the loop's existing adapter,
  controls, ownership and budgets. Delivery results never classify a
provider error or decide failover. Unknown, refused and restricted provider
results retain their existing handling.

<a id="observed-sessions"></a>

## Observed sessions (IN)

A loop with `adapter: sessionpipe` watches one session of any agent sessionpipe
hooks (Claude Code, Codex, Gemini CLI, Antigravity, Devin and the others its
README lists), including an interactive session looptender did not start and
cannot reach. It reads one file and runs nothing during a check. For a chat in
VS Code, start with [Using Looptender with VS Code](vscode.md).

### Try it in five minutes

You need sessionpipe 0.18.0 or later with its hooks installed
(`sessionpipe --version`; `sessionpipe install` if it was never run) and one
Claude Code session of your own that you can type into. Nothing below sends
anything to that session.

From v0.7.0, one command [inside the chat](#setting-up-from-inside-the-chat)
can identify the session and write the loop configuration. You still need
to run `sessionpipe sink list` in your own terminal before adding a sink.
If a suitable sink exists, use its private file and skip the add.

1. **Find the session's id.** In that Claude Code session, type
   `! echo $CLAUDE_CODE_SESSION_ID`. The session is `claude-code:` followed by
   the id it prints. In an editor's chat panel, which has no `!` shortcut, see
   [a chat in VS Code](#a-chat-in-vs-code). For another agent, take `session.id` from
   `sessionpipe tail --tier 0 --json` while the session runs (the text form of
   `tail` shows only the id's first characters).
2. **Check the sinks before setup.** Run `sessionpipe sink list` at a terminal.
   Stop if the list is unavailable or writers conflict. If an active tier-0
   sink already writes to a suitable private file, add `--events-file PATH`
   to the command below with that file's absolute path. Multiple loops can
   read the same file.

   ```sh
   looptender init --agent sessionpipe --session claude-code:<id>
   ```

   The loop is named after the session unless you pass `--name`:
   `observed-session-` and eight hex digits of a SHA-256 of the session id,
   for example `observed-session-b3bc2e23`, so sessions started together
   still get different names. From v0.7.0 the name leaves out the harness; a
   loop set up earlier keeps the name it has, such as
   `observed-claude-code-b3bc2e23`. It writes a
   private setup directory and prints the three commands of the steps below,
   then how to keep the checks running after the terminal closes or across
   restarts, and the `status` command (the last two from v0.7.0). The events
   file defaults to `sessionpipe-events.jsonl` inside that directory.
   Check the file and folder access lists before sharing session activity
   with the sink. Pass `--events-file PATH` to choose another file, and
   `--non-interactive` (with `--json` for a script) to be asked nothing. An id
   given without its harness is refused with the whole value to use, and plain
   `looptender init` names this command when sessionpipe is on `PATH` (both
   from v0.7.0).

   **Picking from a list (from v0.7.0).** When a tier-0 file sink already
   writes a file, pass it and leave `--session` out:

   ```sh
   looptender init --agent sessionpipe --events-file PATH
   ```

   Setup then lists the sessions in that file, newest first, and takes the
   number of one or a typed `<harness>:<id>`:

   ```text
   Sessions in the events file (ids, states and times only; titles and folders are not read):
      1. claude-code:0aaaaaaa-1111-4222-8333-444444444444  working  last seen 2026-01-01 12:04Z
      2. codex:fictional-example  idle  last seen 2026-01-01 12:01Z
   ```

   Each row is the session as sessionpipe names it, one of `working`, `idle`,
   `waiting on a person`, `error`, `ended` or `quiet` (no event within ten
   minutes, or a state that cannot be told), and the time of its last event.
   The list comes from the same reader and the same fields as supervision:
   titles, folders, branches, models and machine names are never decoded. It
   shows at most 50 sessions, from the last 4 MiB of the file, and says when
   it is partial. Setup lists nothing, and says why, when the file holds a
   line above tier 0 or of another protocol, is not a regular file, or can be
   written by other users; a typed session is still accepted then, and
   `doctor` reports the file. Nothing is listed with `--non-interactive`, and
   listing runs no sessionpipe command.
3. **Reuse or add the sink.** Skip the add if you reused a sink. From
   v0.7.0, setup can [add a new sink after your review](#letting-setup-add-the-sink)
   at a terminal. If you add it manually, run `sessionpipe sink list`
   again. Stop if it fails or writers conflict. Use an unused name and a
   new destination in a private folder. Reusing a name replaces its sink.
   Sessionpipe may first write its backlog. Looptender reads it over
   several checks.
4. **Check it.** Run the `doctor -c …` command init printed. Its checks go in
   setup order (the sessionpipe command, its version, its hooks, the sink, the
   events file) and its last line, `next`, names the first step that needs
   you and what to do. Before the session's first event after the sink was
   added, it says to send the session one message.
5. **Start it.** Run the `start --foreground -c …` command init printed, then
   use the session as usual: `looptender status -c …` in another terminal says
   whether it is working, between turns or waiting on you, and that it is
   observed, never woken. Stop with Ctrl-C, or `looptender stop -c …`, which
   ends the checks and leaves the session alone. `--foreground` ends with its
   terminal. Use `--background` to keep the checks running after it closes, or
   on macOS and Linux `enable` and then `service install` to keep them running
   across restarts; `init` prints each command.

<a id="undo-observed-setup"></a>

To undo setup, stop this loop and run `sessionpipe sink list` again.
Leave reused sinks and shared files in place. Remove a sink with
`sessionpipe sink remove NAME` only if you created it for this setup,
its name still points to the same file and no other loop uses it. Delete
the setup directory only if you created it for this loop and no other
loop or sink uses anything in it. If you cannot verify that, keep it.

To also have Looptender wake the session when it is idle, set the loop up with
[`--wake-when-idle`](#turning-wakes-on-at-setup) in step 2 instead.

<a id="letting-setup-add-the-sink"></a>

### Letting setup add the sink (from v0.7.0)

`sessionpipe sink add` changes sessionpipe's configuration, which is yours.
Setup asks separately after showing the command. Type `yes` then. It discards
earlier input, including a second answer pasted with the wake confirmation.
This needs a macOS or Linux terminal that can discard and report queued input.

- **What the file holds.** sessionpipe writes the activity of **every** agent
  session on this computer to it, not only the one you chose: states and times,
  and each session's title, folder, repository, branch, model, link and account
  id, and this computer's name. It holds no conversation text, but a title can
  be the start of a first prompt. Looptender keeps only the chosen session's
  states and times ([what it reads](#what-it-reads)). sessionpipe 0.22.1 cannot
  write less: a sink has no filter for one session or for fields. Do not add
  `--pii` to this sink: it can blank part of a session's id, and the loop then
  never finds its session.
- **Who can read it.** The file stays on this computer. On macOS and Linux setup
  checks that you own the folder and its mode excludes other accounts. An
  existing file must be a regular file you own, with one link and no group
  or other write access. Check access lists yourself and recheck access
  after changes. The events file must be separate from the configuration
  and wake text. Windows access lists are left for you to check.
- **What it changes.** One entry named `looptender` in sessionpipe's
  configuration. Setup turns on nothing else there: `sessionpipe ask on` and
  `sessionpipe control folders add` stay yours to run.
- **To undo it**, run `sessionpipe sink list` first. Only remove
  `looptender` if this setup added it, it still writes to the same file
  and no other loop uses it. Keep any shared or pre-existing file.
- **When setup does not offer it.** Without a terminal, with
  `--non-interactive`, `--json` or `--dry-run`, in a BB thread or a supervised
  session, and in the shell of a Claude Code or Codex chat. The manual steps start with a sink
  listing. In JSON, `sinkCommand` and the first entry in `next` give
  `sessionpipe sink list`. Read `limitations` for the conditions on adding one.
  A terminal that cannot discard earlier input also leaves this step to you. These checks are cooperative, not
  proof that a person is there.
- **A sink that is already there.** sessionpipe replaces a sink of the same
  name without asking, so setup first reads its list of sinks. If one named
  `looptender` writes another file, setup changes nothing and says what to do:
  that file can serve this loop too. If a sink already writes this loop's file
  at tier 0 and is active with no conflict, nothing needs adding.
  A paused sink or a higher tier on the same file blocks the add. After you
  type `yes`, setup checks the list, file access and identity of the file
  and folder again before adding the sink. Only one Looptender
  setup on this account can add a sink at a time. Other programs can still
  change Sessionpipe settings during setup.
- **The result.** Setup runs the command once, with a time limit, no shell and
  the same reduced environment as a [wake](#waking-an-observed-session-opt-in).
  It then reads the list of sinks again and says whether the sink is there, was
  not added, or that the outcome is unknown. It never tries again.

<a id="setting-up-from-inside-the-chat"></a>

### Setting up from inside the chat (from v0.7.0)

In a Claude Code or Codex chat, in an editor or a terminal, ask the agent:

> Run `looptender init --agent sessionpipe` and show me what it prints.

In Claude Code's terminal program you can also type
`! looptender init --agent sessionpipe` yourself.

- **The session.** Setup takes the chat's own session from the variable the
  agent's program sets for its commands, and says so: `CLAUDE_CODE_SESSION_ID`
  for Claude Code, `CODEX_SESSION_ID` for Codex. At a terminal it is the
  proposed answer; where no one can answer, it is used. `--session` wins. If
  both are set, or the value is not a session id, setup proposes nothing and
  asks for `--session`. Any process can set these variables, so check the id
  setup prints. In a BB thread or a supervised session they are not used.
- **The next steps** are split: the commands only you should run, in a terminal
  of your own ([`finish`](#finishing-the-setup-in-one-review), or the sink and then
  turning the loop on one by one), and the two the agent may
  run at any time (`doctor` and `status`). Setup never adds the sink from here.
- **Wakes.** Setup from a chat never turns them on, and `--wake-when-idle` is
  refused there: the refusal prints the command, with the chat's session, for
  you to run [in a terminal of your own](#turning-wakes-on-at-setup).
- **Lanes.** They are off after setup. Setup names `looptender lanes enable` as
  your step, in your own terminal
  ([lanes for an observed coordinator](native-lanes.md#lanes-for-an-observed-coordinator)).
- <a id="the-text-for-the-chat"></a>**The text for the chat.** Setup, from a chat or
  a terminal, ends with one short text to paste into the chat (`chatText` with
  `--json`). It names this loop's configuration. It has the lane commands only
  when lanes are on, so `lanes enable` prints the text again, and the
  `sessionpipe wait` line only when wakes are on and the chat is Claude Code's.
  An agent can read the same text at any time with
  [`looptender context --here`](operations.md#which-loop-supervises-this-session),
  once the loop has been enabled or checked.
- **What was checked.** Codex's variable was read in its source at 0.177.4: it
  equals the id its hooks report, also inside a subagent, where
  `CODEX_THREAD_ID` differs. This setup has not been run in a real editor chat.
  A Codex sandbox may refuse to write the setup directory; then run it in a
  terminal with `--session`.

<a id="finishing-the-setup-in-one-review"></a>

### Finishing the setup in one review (from v0.7.0)

Setup leaves a loop that is off. Run the following in your own macOS or
Linux terminal. The terminal must support discarding queued input. Type each
answer after the prompt appears. Changing the selection discards any answer
pasted with it.

```sh
looptender finish <loop>
```

It shows one review, asks once, and then does what the review lists:

1. adds the [sink](#letting-setup-add-the-sink), with the same facts and rules;
2. turns on [wakes](#waking-an-observed-session-opt-in), only if you add
   `--task-file FILE` (or `--task TEXT`) and `--max-sends N`;
3. turns on [lanes](native-lanes.md#lanes-for-an-observed-coordinator), only if
   you add `--max-active N`, `--max-per-day N`, `--lane-repo DIR` and
   `--lane-model MODEL`. It adds one Claude Code lane route. If the
   configuration already has lane routes, give only the two limits. Before
   enabling lanes, it refuses earlier requests. It reports how many requests
   were removed and how many refusals were recorded. A recording failure
   leaves lanes off and does not restore removed requests.
4. turns the loop on, records the observed session and registers the loop. If
   wakes are already configured, the review shows the session and send limit
   before you enable them. The review says which of three holds: a supervisor
   for the loop is running, its service is installed, or neither. Only with
   neither does starting the checks stay your step. With a supervisor or a
   service, and wakes configured or chosen, it says that sends may begin at
   the next check. If that changes while you read, nothing is turned on.

Before the review it reads `sessionpipe sink list`, which changes nothing, and
says so. After your `yes`, any part but the sink creates the loop's state
folder if it is missing; the review names the folder then.

- **Leaving a part out.** Type its number, and again to put it back. Only `yes`
  starts anything; every other answer changes nothing. Parts that are already
  done are not asked about again. A part whose text depends on another part is
  shown again when you leave that one out or put it back, so what you agree
  to is what is written.
- **What stays yours.** It prints, and never runs, `sessionpipe ask on`,
  `sessionpipe control folders add` and the command that keeps the checks
  running (`service install`, or `start --background` where no service can be installed). It does not
  install Sessionpipe. It runs `doctor --offline` so diagnostics do not run
  commands from the configuration. It ends with the text for the chat.
- **Where it is refused.** On Windows, before any review, with a line that
  names the system: follow the steps `init` printed there. Without a terminal,
  in a chat's own shell, in a BB thread and in a supervised session. These checks are cooperative, not proof
  that a person is there. Asking for lanes requires the same check as
  `lanes enable`. Where it cannot check the parent processes, run `finish`
  without the lane options.
- **What it does not touch.** A loop that is stopped, paused, waiting for you or
  completed. On a loop that is already on, or whose supervisor is running, it
  does not change the configuration, so wakes and lane routes are then
  [edited by hand](#waking-an-observed-session-opt-in). It replaces no sink,
  prompt or `wake.md` that is already there.
- **If a part fails,** or its outcome is unknown, it stops there, says so and
  tries nothing again. What was done before stays. If enable was saved,
  a running supervisor can act even if history, the observed session record
  or registration failed. Check `status` before continuing. Use `registry add`
  with the configuration to restore a missing registry entry.
- **Wake files.** Setup checks the new file's identity and reviewed bytes
  before changing the configuration and again before later steps. If a step
  fails, inspect any wake file left behind. Setup does not delete it, since
  someone else may have replaced it. These checks cannot prevent independent
  edits after verification.

<a id="a-chat-in-vs-code"></a>

### A chat in VS Code

The Claude Code and Codex extensions for VS Code and Cursor run the same hooks
as their command line programs, so a loop can observe a chat in the editor.
[Using Looptender with VS Code](vscode.md) has the short steps. They are the five
above, with these differences:

- **The session's id.** The Claude Code panel has no `!` shortcut. From v0.7.0,
  ask the chat to [run setup itself](#setting-up-from-inside-the-chat). In
  earlier versions, ask: "Run `echo $CLAUDE_CODE_SESSION_ID` and show me the
  result." For Codex, take `session.id` from `sessionpipe tail --tier 0 --json`.
- **Codex: trust the hooks first.** Codex
  [runs hooks only once a person trusts them](#codex-runs-hooks-only-once-trusted). Run
  `codex` in a terminal and type `/hooks`, then start a new chat in the editor.
  Until then only turn ends arrive, and the loop reads between turns even while
  Codex works or waits for you.
- **Permission questions.** The loop reads `waiting on a person` while a question
  is open. After you answer, it keeps reading that until the turn ends, even
  while Claude works: sessionpipe's tier-0 events do not say that a question was
  answered. If your Claude Code settings already allow a tool, no question
  appears, even with the panel in Manual mode.
- **Quitting VS Code ends the session**, and so does closing the chat's tab. The
  loop [waits](#a-closed-chat-waits). VS Code reopens with a new, empty chat:
  pick the earlier one under **Recent sessions** and the loop carries on once
  that chat reports again, at the latest with your next message. Hiding the Claude Code
  panel, or starting another chat in it, does not end the session.
- **Wakes.** If the loop may wake the chat (`send: wake_only`), a Claude Code
  chat [has to be listening](#a-claude-code-chat-has-to-be-listening). Type in
  the chat: "Run `sessionpipe wait` in the background and keep it running."
- **Studio inside VS Code.** Run `looptender studio --no-open` in VS Code's
  terminal and select the address it prints within 30 seconds. VS Code opens
  such links in [its own browser](https://code.visualstudio.com/docs/debugtest/integrated-browser)
  unless you changed that.
- **Chats VS Code runs itself** (Copilot, and its built-in Claude and Codex) are
  not covered here.

**What was checked, on 2027-01-01.** One Claude Code chat inside VS Code on macOS
(VS Code 1.151.1, Claude Code extension 2.1.358, sessionpipe 0.22.1, Looptender
v0.6.0): the session's id, turns, a permission question, quitting, and resuming
the loop after the chat was opened again all read as described above. Codex in a
running editor, Cursor, Windows and Linux have not been checked. Studio opened in
a tab inside VS Code the same day; its Settings page was readable and moving
between pages worked. Its controls there were not tried.

Before that, the programs inside the two extensions
(Claude Code 2.1.353, Codex 26.1215.41732), run on macOS in a scratch home with a
stand-in model and sessionpipe 0.22.1. Claude Code's start, turns, wait for a
permission and end were read correctly by a v0.6.0 loop. Codex's start, turns
and end reached sessionpipe; its wait for a permission was not tried.

<a id="watching-it-from-a-terminal"></a>

### Watching it from a terminal

`looptender status -c …` already shows what a person watching one observed
session wants; there is no separate watch command. Three of its lines:

| Line | What it says |
| --- | --- |
| `summary:` (the first line) | the loop's control and the session's state at the last check: `working`, `between turns` or `waiting on a person`, then why nothing was sent |
| `wake:` | only with [idle wakes](#waking-an-observed-session-opt-in), and only while a wake is being delivered or the next one is held after a refusal: since when, or the refusal's code and when the next attempt may be made |
| `last send attempt:` | when the last wake was attempted, or `never` |

To keep them on screen, run status again every few seconds. On macOS or Linux:

```sh
while :; do
  clear
  looptender status -c ~/path/to/looptender.yaml | grep -E '^(summary|wake|last send attempt):'
  sleep 5
done
```

On Linux, `watch -n 5 "looptender status -c ~/path/to/looptender.yaml | grep -E '^(summary|wake|last send attempt):'"`
does the same. In PowerShell:

```powershell
while ($true) {
  Clear-Host
  looptender status -c $HOME\path\to\looptender.yaml | Select-String '^(summary|wake|last send attempt):'
  Start-Sleep -Seconds 5
}
```

- **It is as fresh as the last check.** Status reads what the supervisor
  saved; it does not read the events file itself. With `start --foreground`
  running, the state changes at the next check, every 5 minutes by default.
  `loop.daemon.interval` sets that, down to `10s`. On a loop with idle wakes,
  a shorter interval also makes checks that may wake come more often, so keep
  [`progress.idle_spacing`](configuration.md#spacing-idle-wakes-that-changed-nothing)
  set there.
- **When checks stop, it says so.** The first line turns to
  `no recent check; inspect the supervisor and its scheduler` instead of
  repeating an old state.
- **It runs nothing in sessionpipe and sends nothing.**
- For a script, `status --json` has `sessionpipeWake` while a wake is
  outstanding or held, and `targetAgent.observed`.

### Set up an observed session by hand

Requires sessionpipe 0.18.0 or later with its hooks installed for the agent
(`sessionpipe install`). Run `sessionpipe sink list` first. Stop if the
list is unavailable or writers conflict. Reuse a suitable active tier-0
sink by setting `events_file` to its private file. Otherwise, check that
both the name and the destination are unused. Use an absolute path in a
private folder. Reusing a name replaces the existing sink.

```sh
sessionpipe sink add file:/home/example/.local/state/looptender-sessionpipe/events.jsonl --tier 0 --name looptender
```

On Windows use the same command with a Windows path. sessionpipe creates the
file with the first event after the sink is added. Find the session's full id
in `session.id` of `sessionpipe tail --tier 0 --json` while it runs (the text
form shows only its first characters), or in your receiver. Then:

```yaml
version: 1
loop:
  name: example-observed
  state_dir: ~/.local/state/looptender/example-observed
  adapter: sessionpipe
  sessionpipe:
    session: claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e
    events_file: /home/example/.local/state/looptender-sessionpipe/events.jsonl
    # stale_after: 10m
```

There is no `prompt`: nothing is ever sent. `doctor -c looptender.yaml` checks
the setup (below); `tick` and `daemon` then supervise it like any loop.
`looptender init --agent sessionpipe` writes the same configuration for you
and prints the sink line with your path.

`--interval` sets how often it checks (`loop.daemon.interval`, `10s` at the
least); setup prints the interval it wrote. Before this change the flag was
accepted and dropped, so the loop checked every 5 minutes whatever it was
given. The flags that only shape sends (`--wake-every`, `--stall-after`,
`--backoff`, `--max-nudges`, `--max-reprompts`, `--max-sends`) are refused,
as `--task` is, instead of being dropped: setup writes a loop that sends
nothing. With [`--wake-when-idle`](#turning-wakes-on-at-setup), `--task`,
`--task-file` and `--max-sends` apply.

### What it reads

The sink writes every session's events on this computer. looptender keeps the
lines of the one configured session and, of those, only these:

| Event (tier 0) | Reads as |
| --- | --- |
| `session.started` | idle unless a question, permission or elicitation still waits on a person or the [limits reader](#limits-from-a-tier-1-file-opt-in) retains a failed turn |
| `turn.started`, `session.heartbeat` | active (a heartbeat arrives at most once a minute while a turn runs) |
| `turn.ended` with reason `stop` or `interrupt` | idle, with the `background` count it reports |
| `turn.ended` with reason `error`, `attention.needed` of kind `error` | error, of class unknown (a loop that opted in to [limits](#limits-from-a-tier-1-file-opt-in) may read the turn's class) |
| `attention.needed` of kind `permission`, `question` or `elicitation` | waiting on a person, until `attention.cleared` or the session's next turn event |
| `attention.needed` of kind `idle` | idle |
| `session.ended`, `session.forgotten` | closed: the loop waits for the same session ([below](#a-closed-chat-waits)) |

- **A session start does not answer a question (since v0.5.0).** A later
  `session.started`, including a resume or compact hook, retains unresolved
  permission/question/elicitation attention across reader restart. The current
  [upstream attention contract](https://github.com/spacesheep-dev/sessionpipe/blob/98c4f3982235d109add3fc7cd7cd527530be9318/spec/CONTROL.md#7-attention-lifecycle)
  does not list a start hook as settlement evidence. Matching clears, turn events
  and session ends retain their existing mappings. This corrects new reads; it
  cannot reconstruct attention already discarded by an older reader's cursor.
  The ordering and continuity limits below still apply.
<a id="a-closed-chat-waits"></a>

- **A closed chat waits; it does not hold the loop.** A person closes the
  agent's program or tab, or a headless turn ends: the file holds
  `session.ended`. The loop then says "chat closed; carries on when it is
  opened again". Checks go on, no wake is sent and no requested lane is
  started; a request that waits too long expires as usual.
  - **It carries on by itself** when the same session reports one of these
    events: `session.started`, `turn.started`, `turn.ended`, or
    `attention.needed` (a permission request, a question, a form, or an idle
    or error notice). A request or question is then shown as waiting on a
    person. A `session.heartbeat`, an `attention.cleared` and a second
    `session.ended` or `session.forgotten` do not reopen it. Only an event with
    exactly this session's id counts. A new session has another id, also in
    the same folder, and changes nothing.
  - **It does not wait for ever.** When the chat has stayed closed for
    `sessionpipe.closed_hold_after` (24 hours by default, between `1h` and
    `720h`), the loop holds for a person and sends one notice, as for any
    hold: "the observed chat has stayed closed longer than
    sessionpipe.closed_hold_after". Nothing is sent to the session. This is
    what tells you when a program opened the work under a new session id,
    as VS Code does, and as a terminal agent does unless it is resumed. Open
    the same chat again, or set `sessionpipe.session` to the session that
    replaced it, then resume the loop.
    - The time runs by the clock, from the closing event's own time, and
      includes time the computer slept. A laptop shut on Friday evening with
      the chat closed finds the loop held on Monday.
    - A resume, or any other change to the loop's controls, starts the time
      again: a loop resumed while its chat is still closed waits another
      `closed_hold_after`.
    - A stop, a pause, the deadline and every hold listed next still come
      first.
    - `closed_hold_after` is a new configuration key. Configuration is read
      strictly, so an earlier build refuses a configuration that sets it.
  - **Every other hold wins and stays.** A stop, a pause, a hold for a person,
    the send limit, the deadline and a declined turn are decided
    first and are not cleared by opening the chat. With `wake_only`, provider
    restrictions, account holds and token or cost limits still apply while the
    chat is closed. If a copy answered a wake, opening the original chat alone
    does not release the wake hold. Finish a turn there or resume the loop.
    With a [limits file](#limits-from-a-tier-1-file-opt-in), a turn the
    provider refused or restricted just before the chat closed still holds
    the loop.
  - **The no-progress limit waits too.** Time between two checks that both read
    the chat as closed does not count toward
    [`no_progress_timeout`](operations.md#no-progress-timeout). After the chat
    is opened again, the loop has the time it had left. A limit already reached
    still holds the loop, and time in which the supervisor was not running is
    not added as closed time.
  - **Running lanes finish.** Give [`looptender lanes wait`](native-lanes.md)
    the lane IDs to read earlier results, even while the chat is closed.
    Without IDs it waits for a lane to end after the command starts.
  - **A loop an earlier build held** because its session ended stays held until
    a person resumes it. If resumed while the chat is closed, the loop waits
    for the same session. Opening the session alone does not clear that hold.
  - **Only observed sessions.** A BB thread or a headless session that is gone
    still holds its loop for a person.
- **Silence is unknown, never idle.** A session that has said nothing for
  `stale_after` reads unknown (except one whose last turn
  [ended at a usage limit](#limits-from-a-tier-1-file-opt-in)), so does one not yet seen, and so does the file
  while a backlog over 4 MiB is being read over several checks. None of these is
  counted or reported as an outage; an events file that cannot be read
  [is](operations.md#when-the-agent-cannot-be-read) (from v0.6.0). Some harnesses
  never send `session.ended`; silence is not proof of completion.
- **No text is kept.** Each line is decoded into a fixed set of fields:
  protocol, type, time, tier, harness name, session id and sequence, and the
  data keys `reason`, `kind`, `attention_id`, `background` and `turn_id`. Each
  value must be one of the protocol's words or an id of its character set.
  A turn or attention id is any printable characters without a space, at most
  128 (from v0.7.0; before, only letters, digits and `. _ : -`, which skipped
  Devin's permission requests, whose ids hold a `#`). An id with a space or a
  character outside ASCII is still skipped. Turn and attention ids are kept
  only as a short digest, never as written.
  The session's title (by default the first prompt, cut short), folder,
  repository, branch, model, account and every other key are never decoded,
  stored, logged or shown. Unknown and extension event types are ignored.
  With [`children: observed`](#observed-children), two more session keys,
  `parent_id` and `delegated_by`, are compared with the configured session and
  never stored.
- **Sequence validity (v0.4.0).** A newly read event must have a session
  sequence that is a nonnegative JSON integer no larger than `2^53 - 1`.
  Missing/null, negative, fractional, string and out-of-range sequences are
  skipped as malformed: they establish no state and do not refresh an older
  observation. Zero, sequence gaps and the maximum safe integer remain valid;
  repeated/lower sequences are ignored. This validates new input, not an
  audit or repair of reader state saved by an older binary.
- **Bounded attention and continuity (v0.4.0).** The reader retains at most
  16 attention ID digests. Evicting an unresolved ID, replacing/truncating a file
  after observed history, or migrating an older cursor sets a persisted uncertainty
  latch. Observation then remains **Unknown**, including after heartbeat, all
  lifecycle events, matching-ID clears, or larger sequences. It never reports
  idle or gone from that uncertain state. Known summary/fence data can remain
  internally recorded, but cannot establish settlement. No incoming event or
  supported in-band recovery clears this latch.
- **Reader compatibility.** Schema 4 associates state with the configured harness
  and session using a bounded digest of an unambiguous encoding. This is identity
  association, not authentication or sender/epoch identification. A different bound
  target does not inherit the old summary or fence. Unbound schema 2 and the private
  schema 3 preview discard unproven phase, attention IDs and turn time; any retained
  sequence is only a conservative migration barrier. Migration stays unknown even
  with complete parseable retained history. Malformed/unrecognized state fails
  unknown without rewriting it. Older binaries lose this protection; returning
  from their cursors sets uncertainty again. A loop with
  [`children: observed`](#observed-children) writes schema 5, which is schema 4
  plus the child set; a loop without the key still writes schema 4, and reads
  either without setting uncertainty. State deletion, arbitrary rollback
  and hostile mutation are not covered. Do not delete state or change identities
  as recovery: a supported continuity/recovery contract remains future work.
- **Ordering limitation.** Sessionpipe sequences are monotonic per sender, not
  globally per session. The file sink does not establish sender exclusivity and
  this adapter has no sender/epoch binding. Ordinary unlatched observation still
  has a multi-sender ordering limitation: a foreign higher-numbered lifecycle
  event can clear attention, or a lower-numbered valid event can be suppressed.
  The uncertainty latch prevents the specific overflow/migration/rotation false-idle
  paths; it does not establish general protocol safety or source-authenticated
  attention resolution.
- **Wake spacing.** Supervision, status and doctor use the configured target's
  bound reader record for early spacing release after a refused/failed/unknown
  wake. Only a valid, fully consumed, fresh, non-uncertain idle record with a
  strictly later, nonfuture turn timestamp qualifies. Missing, legacy, foreign,
  stale or otherwise unavailable evidence retains the existing interval; its
  ordinary expiry does not clear uncertainty or authorize a wake. These checks
  read saved records only and do not reobserve events or send commands. Identity
  association does not authenticate the sender or the directory-scoped ask's
  historical identity; the ordinary multi-sender limitation still applies.
- **Tier 0 only, in the events file.** Every line of the events file must say
  tier 0 and protocol 1. One that does not makes the whole file unreadable for
  this loop until it is replaced: a higher tier carries words and paths. A line
  over 64 KiB or that is not JSON is skipped. This holds for every loop,
  including one that opted in to [limits](#limits-from-a-tier-1-file-opt-in):
  tier-1 lines are read only from the separate limits file.
- **Only a regular file only you can write.** The path is checked before it is
  opened, following a link: a FIFO, device or directory is refused without
  being opened, so a check never waits on it, and on Unix the open does not
  block either. On Unix a file that group or other users can write is not read,
  since they could make the session look waiting, ended or idle (`chmod go-w`).
  On Windows mode bits do not say who can write a file, so a check does not
  refuse one; doctor's DACL check reports it.
- **Bounded and restartable.** A check reads at most 4 MiB. The reader keeps
  its position, the file's size and identity (device and inode on Unix, volume
  and file index on Windows), a hash of its first 256 bytes and the session's
  state in `targets/<id>/sessionpipe-read.json` (owner-only). A file that got
  smaller, has another identity or starts differently was replaced, rotated or
  truncated and is read again from its start. Sequence numbers already applied
  are not applied again.
- **Never the outbox, never a command.** looptender does not read sessionpipe's
  outbox, which keeps every event at full detail, and runs no sessionpipe command
  during a check.

### Observed, never woken

This is the default; a loop can opt in to [idle wakes](#waking-an-observed-session-opt-in).
Every rule that would wake, nudge, re-prompt, stop, hand off or switch the loop
records why it did not, and the reason ends "observed only: looptender never
sends to, wakes or stops this session". A closed chat [waits](#a-closed-chat-waits)
and holds nothing. `status` prints an `observed:` line and reports `task:
none`; from v0.7.0 neither it nor `doctor`, `validate` or `context` describes a
prompt, a wake policy or repeated sends for such a loop, since it has none; its JSON marks `targetAgent.observed`. The dock and panel JSON set
`observed` (and `observedWakes` when opted in to idle wakes) on the loop, and a
loop's `can` never holds `stop` for an observed target: it holds `pause` when
the loop is not paused and `resume` when a hold is set. Pause and resume change
only whether looptender checks the session; nothing is ever sent. The panel list
carries `observed`, `observedWakes` and `observedNote` on the loop's row, as the
dock does. The web panel renders a plain "Observed, never woken" (or "Observed,
wakes enabled") label on the row and loop page, shows `observedNote`
beside the routes card, labels the controls "Pause checking…" and "Resume
checking…" (with no Stop button), and states in hold advice and action previews
that resuming continues checking without sending directly. The macOS menu and BB
plugin similarly show "Observed, never woken" or "Observed, wakes enabled", omit Stop, and label pause/resume actions as checking controls.
`looptender stop` is still accepted: it ends the checks and leaves the session
alone. From v0.7.0 a stop, pause or hold also refuses the session's own
`lanes spawn` ([lanes for an observed coordinator](native-lanes.md#lanes-for-an-observed-coordinator)).

<a id="waking-an-observed-session-opt-in"></a>

### Waking an observed session (opt-in)

A loop may opt in to waking the session when it is idle:

```yaml
loop:
  adapter: sessionpipe
  prompt: Carry on with the task in this session.   # or prompt_file
  sessionpipe:
    session: claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e
    events_file: /home/example/.local/state/looptender-sessionpipe/events.jsonl
    send: wake_only
```

`init` can write this for a new loop after you read what it will send:
[turning wakes on at setup](#turning-wakes-on-at-setup).

- **Which rules apply.** With `send: wake_only` the ordinary decision rules run.
  Only an ordinary wake of an idle session, one wake after a usage limit
  resets, and the holds are acted on.
  - A nudge, a re-prompt, a child-error or assignment wake, a stop, a handoff
    and a switch-back are still never made. The reason recorded says so.
  - Idle spacing, the send limit, the deadline, pause, stop and every hold apply
    as for any loop.
  - Nothing is sent while the session waits on a person, is working, has
    background work, is in error, or reads unknown. The one exception is
    [one wake after a usage limit resets](#one-wake-after-a-limit-resets).
  - Nothing is sent while the [connectivity check](operations.md#idle-wakes-and-the-network)
    fails (from v0.6.0).
  - Nothing is sent while this computer's login session is unavailable to
    background processes.
- **Wake size.** looptender refuses a composed wake over 20,000 bytes before
  starting the ask command. This counts the final text, including any added goal
  or context text, rather than just the original task or prompt file. For UTF-8
  text, a character may occupy several bytes. Accepted stdin is passed whole;
  this check does not shorten it. Refusal wording (v0.4.0) names this local
  byte limit explicitly.
  - With `loop.prompt_goal`, the goal text counts toward this limit;
    `prompt_goal_on_change` sends the full goal only when it may be new.
    Setup refuses `--with-goal` for `--agent sessionpipe`. With
    `--wake-when-idle` it refuses a text that makes the wake too large.
  - The audited Sessionpipe 0.18.6 source separately limits ask text to 20,000
    UTF-16 code units ([text check](https://github.com/spacesheep-dev/sessionpipe/blob/a41f397d8f9ab61cfc2bf39a98cc73715d5933d1/packages/cli/src/ask.ts#L149-L151)).
    Its local daemon also bounds the decoded JSON request to 65,536 UTF-16 code
    units ([frame check](https://github.com/spacesheep-dev/sessionpipe/blob/a41f397d8f9ab61cfc2bf39a98cc73715d5933d1/packages/cli/src/control/daemon.ts#L1323)).
    JSON escaping and request metadata add size. Passing looptender's byte check
    does not guarantee downstream acceptance; encoded-request overflow remains
    unresolved. These are pinned CLI/transport constraints, not provider capacity.
- **How it is delivered.** A wake runs
  `sessionpipe ask <harness>:<id> --quiet --json --text -` with the prompt on
  stdin, in its own process group. The environment it gets carries no
  `CLAUDE_CODE_SESSION_ID`, `CODEX_SESSION_ID` or `SESSIONPIPE_ASK_CHAIN`, so
  the wake is never treated as one session asking another.
  - The command then waits for the agent's whole answer and prints one result,
    `{ask_id, session, reply, ms}`. looptender decodes `session` and nothing
    else ([below](#a-wake-answered-by-a-copy)).
<a id="a-claude-code-chat-has-to-be-listening"></a>

- **A Claude Code chat has to be listening.** Type this in the chat:
  "Run `sessionpipe wait` in the background and keep it running."
  - Before a wake to a Claude Code session, looptender runs
    `sessionpipe control status --json` and reads its `waiting` list. It sends
    only when the list names exactly this session, and looks once more just
    before it sends.
  - Otherwise nothing is sent: the session is not in the list, the service is
    not answering, the output cannot be read, or this sessionpipe's status has
    no such list (then update sessionpipe).
  - A wake held back this way is not counted as a send and holds nothing: the
    next check looks again. `status`, doctor's `wake` check and Studio say why
    and what to type.
  - **The cost.** sessionpipe's status does not say whether a process still
    has the session. So a Claude Code session whose process died without an
    end event gets no wake until it is opened again and listens.
  - Other harnesses are woken as before: sessionpipe 0.22.1 makes copies of
    Claude Code sessions only, and resumes the others in place or refuses.
  - The wait can end between the look and the send. Then sessionpipe may still
    answer from a copy, and the [copy record](#a-wake-answered-by-a-copy)
    notices it.
- **Where it lands.** sessionpipe's background service picks the first way
  the named session allows. Read from sessionpipe 0.22.1's specification and
  source (`spec/CONTROL.md` §6 and §13, `packages/cli/src/control/route.ts`
  and `daemon.ts` at tag v0.22.1); the last two rows were also
  [run against the real program](testing.md#a-wake-answered-by-a-copy):

  | The named session | The wake |
  | --- | --- |
  | Has a `sessionpipe wait` parked in it, or was started with `sessionpipe channel`, and is idle | Goes into the session itself |
  | Is mid-turn | Lands at its next Stop. looptender sends no wake to a working session, so this happens only when a turn began after the check read idle |
  | No live process holds it | A headless resume of the session, run by sessionpipe's service |
  | Claude Code, idle, held by a live process (open in a window), nothing parked in it | **A copy of the session** that sessionpipe makes (`claude -p --resume <id> --fork-session`). The copy answers; the session itself gets nothing until, by sessionpipe's specification, it is told at its next prompt what the copy was asked and answered |
  | Another harness, idle, in use | Refused. A Codex session written to in the last 90 seconds is refused with `harness` |

  looptender sends to a Claude Code session only in the first row's case, as
  said above; the rest of the table is what sessionpipe itself would do.

  An ask never takes the session's own inbox, which an earlier version of
  this page listed. Once a session has a copy, sessionpipe sends later
  messages for it to that copy until the session itself is written to again,
  and it caps how many copies it makes in a day (`copy_limit`).

<a id="a-wake-answered-by-a-copy"></a>

- **A wake answered by a copy.** looptender asks for one session and never
  for a copy. When the command's result names another session than the one
  the loop is configured for, the wake is recorded as answered by a copy:
  - **What is read.** At most the first 1 KiB of the command's standard
    output is held in memory, and only up to the end of the `session` value
    is looked at. The reply is not decoded, kept, logged or shown, and
    nothing is written to disk. A result with no `session`, with one that is
    not `<harness>:<id>`, or cut off before it, records the wake as answered,
    as before: a copy is recorded only from a session the result names.
  - **What is kept.** The outcome `copy` and when the answer came. The copy's
    ID is not kept anywhere, so nothing can be sent to it.
  - **What it holds.** That loop gets no further wake until the session's
    next turn event after the answer, read by the same rule as
    [wake spacing](#what-it-reads), or until a person runs
    `looptender resume` for the loop. Studio and the menu offer Resume only
    for a loop with a hold of its own, where it releases this one as well.
    The hold has no time limit. A resume from a BB thread or a supervised
    session does not release it (a cooperative check, not proof of a person);
    nor does `looptender resume` on Windows, where only a resume from the
    paired Telegram chat does, as for the no-progress limit. A stop, a pause, a hold on the loop and
    a usage limit are decided first and win over this one.
  - **Where it shows.** Every check records "last wake answered by a copy:
    …" and sends nothing. `status` prints it on its `wake:` line; its JSON
    has `sessionpipeWake` with `held` and `outcome: "copy"` and no `until`,
    as do the dock, the panel and Studio's snapshot. Doctor's `wake` check
    warns and says what to change.
  - **What to change.** Use the session yourself, and keep a
    `sessionpipe wait` [running in it](#a-claude-code-chat-has-to-be-listening),
    so a wake goes into the session. Without one the next wake is not sent.
  - **Limits.** The wake counts against `loop.limits.max_sends` like any
    sent wake. A one-shot `tick` that exits before the answer comes records
    no outcome, as before. Any other session ID in the result counts, so a
    Codex session sessionpipe knows under two IDs and answers under the
    other would be held as well; that was not seen. A build from before this
    change does not know the outcome `copy` and does not hold on it.
- **What counts as sent.** Send waits 3 s.
  - **Refused within that time:** the refusal's code is kept, from a fixed set
    (`ask_off`, `folder`, `harness`, `loop`, `busy`, …; anything else counts as
    `other`, and `no_daemon` means the service was not answering). The wake
    counts as not sent, and none of sessionpipe's words are kept. In the
    [stand-in check](testing.md#a-wake-delivered-to-a-stand-in-agent),
    Sessionpipe 0.22.1 refused a wake to a Codex session that had just been
    written to, with `harness`.
  - **A Claude Code chat that is not listening is not refused:** nothing is
    sent to it ([above](#a-claude-code-chat-has-to-be-listening)).
  - **Still running then:** the wake is a delivery under way.
  - **Failed without a refusal code:** whether it reached the session is
    unknown, and it is not retried at once.
- **After a wake that did not get through** (refused, failed, or of unknown
  outcome), the next waits until the session's next turn event or
  `loop.progress.min_wake_interval` after that wake (default 60 minutes),
  whichever comes first.
  - The turn event is the design's own rule: a session that has moved on can
    be woken again. The interval keeps a fixed refusal (asking turned on, a
    folder allowed) from holding an idle session for good.
  - While held, every check records "last wake refused: <code>, next attempt
    after <time> or the session's next turn", and nothing is run. `status`
    prints it on its `wake:` line (`sessionpipeWake.held` in JSON), and
    doctor's `wake` check warns with what to change. From v0.7.0 that step is
    chosen by the refusal's code, and `status` (as its next step) and Studio
    give the same one; for example `folder` says to allow the session's folder
    with `sessionpipe control folders add`. Looptender runs none of these.
  - A failed attempt, or one of unknown outcome, counts against
    `loop.limits.max_sends` like any send. A refused one does not: the send
    is reserved before sessionpipe runs and given back when sessionpipe
    refuses, since nothing reached the agent.
- **One wake at a time.** While the previous wake's command is still running
  (that is, the agent is still answering), the next is not sent.
  - The record, `targets/<id>/sessionpipe-ask.json`, holds the process ID and
    its start time, when the wake started, how it ended, the refusal code and,
    for a wake after a usage limit, when that limit ended the turn. For a wake
    a copy answered it holds when the answer came. It holds no text and no
    session ID. Non-regular, oversized, corrupt or future-dated records do not
    hold wakes pending. A process ID that now names another process does not count.
  - A check cancelled while an ask is in flight still waits in the background
    to record that ask's final outcome without overwriting any newer wake.
  - A wake over a day old no longer holds the next one back.
  - `status` prints a `wake:` line while one is outstanding, saying since
    when; its JSON has `sessionpipeWake`. The dock JSON and web panel also
    project `sessionpipeWake` on the loop while a wake is delivering or held,
    and so does Studio's [snapshot](studio-api.md#snapshot) (from v0.6.0), with
    the running time in whole minutes.
    Doctor's `wake` check warns after an hour.
- **What the command is given.** An allow-listed environment: `PATH`, `HOME`,
  the user and locale variables, `TMPDIR`, the `XDG_*` directories,
  sessionpipe's own `SESSIONPIPE_CONFIG`, `_STATE`, `_SOCKET` and `_DATA`, and
  what Windows needs to run a program. No token, no session identity and no
  test switch. Its standard error is read through a pipe: at most 4 KiB is
  kept in memory, for the refusal code, and nothing is written to disk. Its
  standard output is read the same way, 1 KiB at most, for the answering
  session's ID.
- **What you set up.** In sessionpipe: `sessionpipe ask on`, and the session's
  folder on `sessionpipe control folders`. looptender runs neither; doctor's
  `send` check says when asking is off or the service is not running.
- **Not exposed by this adapter.** looptender does not cancel a Sessionpipe
  wake or retract a delivered message. Current upstream control capability
  growth does not grant this observer stop authority.
- **Before you opt in: builds from before this change refuse the key.**
  `sessionpipe.send` is a new configuration key, and configuration is read
  strictly, so an older looptender (a daemon still running the previous
  build, or the copy a rollback restores) refuses a configuration that has
  it. Such a build stops checking that loop: it neither observes nor sends.
  Add `send: wake_only` only once every supervisor of the loop runs a build
  that has it; to go back, remove the line first, and the loop's `prompt` or
  `prompt_file` with it.

<a id="turning-wakes-on-at-setup"></a>

#### Turning wakes on at setup (from v0.7.0)

```sh
looptender init --agent sessionpipe --session claude-code:<id> \
  --wake-when-idle --task-file wake.md --max-sends 20
```

Setup asks what it asks for any observed session, then prints a review and
writes only after you type `yes` at a macOS or Linux terminal that can
discard and report queued input. Piped input, another answer or end of input
writes nothing. `--dry-run` prints the review and the configuration, asks
nothing and writes nothing.

- **What the review shows**, read from the configuration about to be written:
  the session, the whole text of the wake with its size, when and how often it
  is sent, how many times at most, the command that sends it, what is never
  sent, what you turn on in Sessionpipe, and how to stop it. Hidden characters
  in the text are shown as escapes. Setup rejects task lines starting with
  `[looptender:away id=`, which is reserved for the away notice.
- **When a wake is sent.** To a Claude Code chat, only while the chat
  [runs `sessionpipe wait`](#a-claude-code-chat-has-to-be-listening). The review shows the words to type, and setup ends with
  them ([below](#a-wake-in-an-open-chat)).
- **What it writes:** `send: wake_only`, your text as `wake.md` beside the
  configuration, `limits.max_sends` from `--max-sends`, and
  [`progress.idle_spacing`](configuration.md#spacing-idle-wakes-that-changed-nothing)
  of `first: 10m`, `max: 50m`. An idle session is then woken at the first idle
  check, after 10, 20 and 40 minutes, and every 50 minutes after that, until
  the send limit holds the loop for you. Looptender cannot see whether a wake
  changed anything, so the spacing does not start over when you use the
  session yourself.
- **What it needs:** `--task` or `--task-file`, and `--max-sends` of at least
  1. There is no default limit.
- **What it refuses:** `--non-interactive` and `--json`; a wake over 20,000
  bytes; any flag the review does not show, such as `--with-goal`,
  `--fallback`, `--deadline` or `--no-idle-spacing`; and a BB thread or a
  supervised session. That last check is cooperative: it is not proof that a
  person is there, and the configuration can still be edited by hand.
- **What you run yourself:** setup prints `sessionpipe ask on` and
  `sessionpipe control folders add <folder>` and runs neither. Until both are
  done nothing reaches the session.
  `doctor` says when asking is off. Setup ends with the
  [text to paste into the chat](#the-text-for-the-chat), which has the words for a
  chat open in a window.

It makes a new loop. To turn wakes on for a loop you already have, edit its
configuration as above. This path was run against the real program only as far
as its refusals ([what was checked](testing.md#a-wake-setup-the-real-program-refuses)).

<a id="a-wake-in-an-open-chat"></a>

#### A wake in a chat you have open

Type this in the chat once; setup prints it for you:

```text
Run `sessionpipe wait` in the background and keep it running.
```

- **While it runs,** sessionpipe hands the wake to that command, the command
  ends, and Claude Code starts a turn in the same chat, with the chat's own
  permissions. `sessionpipe control status --json` lists the session under
  `waiting` when it is ready.
- **Without it, nothing is sent,** and `status` says what to type
  ([the rule](#a-claude-code-chat-has-to-be-listening)). Sessionpipe itself would
  answer from [a copy of the session](#a-wake-answered-by-a-copy), and the chat
  would show nothing.
- **Each wake ends the command,** so it has to be started again. Claude did that
  by itself both times it was tried. If it does not, the next
  wake is not sent.
- **Closing the chat's tab ends the session** and the command with it. The loop
  then holds for a person. After reopening the chat, type the line again and run
  `resume`.
- Asking must be on and the folder allowed, as for any wake.

**Seen on 2027-01-01,** on macOS with Claude Code and sessionpipe 0.22.1. Three
wakes reached a real session, all before Looptender looked for the command first.
A copy answered
[the first](testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01). The
other two were answered in a chat open in VS Code, with `sessionpipe wait`
running in it: [one in 13.5 seconds](testing.md#sessionpipe-a-wake-into-an-open-vs-code-chat-2027-01-01),
[one in 7.8](testing.md#lanes-from-a-vs-code-chat-2027-01-01). An open Codex chat is
not known to answer a wake, and sessionpipe may refuse it: the review says so, and
setup does not print the words for it. Other agents, Linux
and Windows have not been checked.

<a id="one-wake-after-a-limit-resets"></a>

### One wake after a limit resets

From v0.7.0. A session whose last turn ended at a usage limit reads as an error
and not as idle, so the idle wake never reaches it. With `send: wake_only` and a
[`limits_file`](#limits-from-a-tier-1-file-opt-in), Looptender sends the loop's
ordinary wake text once after that limit has reset.

- **When.** The last turn ended with the harness's own usage-limit class, the
  last reading showed a spent window with a reset time, and every spent window
  has reset. The next check then sends the wake.
- **No reported reset time.** Nothing is sent. `status` says so and that the
  person has to continue the chat.
- **Once for each limit.** The wake's record keeps the time of the turn that
  ended at the limit, written before the command runs, so a restart or another
  build does not send it again. If Looptender stops between the two, the wake
  counts as used. A later turn that ends at a limit is a new limit.
  - If the previous wake record exists but cannot be read, Looptender leaves
    it alone and asks you to continue the chat yourself. Just before starting
    the command, it checks that the saved limit still names the same turn,
    every spent window has reset and the wake is still unused. If any of
    these checks fails, the command does not start.
  - An ordinary idle wake is also held back while the saved limit record
    names a limit the check did not observe, for example when the tier-1 file
    is behind the events file or cannot be read. `status` and `doctor` say
    "the saved limit record names a limit this check could not confirm, so
    this wake is not sent; the next check tries again". Nothing is counted,
    and the wake goes out at the first check that reads the file again.
  - *Answered, failed without a code, or of unknown outcome:* used. The message
    may have arrived, so it is not repeated. `status` then says the person has
    to continue the chat.
  - *Refused:* not used, because Sessionpipe says nothing reached the agent. The
    rule for [a wake that did not get through](#waking-an-observed-session-opt-in)
    applies: the next try waits for `loop.progress.min_wake_interval`.
- **Nothing is sent** if the chat has had a turn since, or after a refusal, a
  policy block, a restriction, a sign-in error or an unknown error.
- **Everything else stays in force:** stop, pause, every hold, the operating
  window, the deadline, `max_sends`, the connectivity check, child and
  background work, and at least `min_wake_interval` since the last send.
  `idle_spacing` starts over after an error, so it does not delay this wake.
- **The chat has to be listening**, as for
  [any wake to a Claude Code chat](#a-claude-code-chat-has-to-be-listening). If
  it is not, nothing is sent and the wake for this limit is not used: each check
  looks again, and the wake goes out once the chat listens. A wake that a copy
  answered all the same is used.

A session that is between turns when its window is spent is not in error, and
this wake is not for it. Like any silent session it reads unknown after
`stale_after` (10 minutes by default), so its ordinary idle wake comes after the
reset only if `stale_after` is longer than the wait.

Tested with fixture files and a stand-in for the sessionpipe command. No real
limited session has been woken.

<a id="observed-children"></a>

### Observed children (opt-in, v0.7.0)

A loop may opt in to counting the sessions the observed session's own harness
spawned for it:

```yaml
loop:
  adapter: sessionpipe
  sessionpipe:
    session: opencode:ses-parent-1
    events_file: /home/example/.local/state/looptender-sessionpipe/events.jsonl
    children: observed
```

- **What counts as a child.** A session in the same tier-0 file whose events
  name the observed session in one of two session keys:
  - `parent_id` equal to the observed session's id, on an event of the same
    harness: a subagent that is a session of its own, such as an Antigravity
    subagent or `/swarm` worker, or an OpenCode child session.
  - `delegated_by` equal to the observed session as `<harness>:<id>`: a
    session that sessionpipe's own service started or resumed to answer the
    observed session's `sessionpipe ask`. It may be of another harness.

  Only direct children count. `launched_by` and `triggered_by` are not read.
- **How a child reads.** By the [same events](#what-it-reads) as the observed
  session. A child is working while it is in a turn, reports background work,
  waits on a person, or has shown no event yet that settles it. It is settled
  after a turn that ended (`stop`, `interrupt` or `error`), an idle or error
  attention, or the end of its session.
- **What it changes.** Working children are child work, as a BB loop's working
  lanes are:
  - `status` gives "between turns, with child work running" as the reason, and
    a loop with [`send: wake_only`](#waking-an-observed-session-opt-in) is not
    woken while a child works ("child work running").
  - A working child that has said nothing for `stale_after` makes child work
    unverified, never none: the reason says so ("between turns, with child
    work unverified", or "child status unverified" for a loop that opted in to
    wakes) and the loop is not woken.
  - `timeline --checks` counts them with its existing words, "lane active"
    and "lane list incomplete".
- **Nothing is adopted, sent or created.** A child is never woken, stopped,
  messaged, retried or recorded as a Looptender lane, and it gets no
  child-error notice or report. An errored child is settled and nothing more.
  Looptender runs no sessionpipe command to learn about children.
- **Bounded.** At most 16 children are tracked. When a new one appears, the
  settled child heard from longest ago is dropped. If all 16 are working, the
  new one is not tracked and child work is unverified from then on; so is it
  after the file was replaced, rotated or truncated. No event clears that.
- **Starting over.** Remove the key, let one check run, and add it again: the
  child set is forgotten, and tracking starts with the events read after that.
  This is also the way out when a child ended without saying so (some
  harnesses never send `session.ended`), which otherwise stays unverified.
- **What is kept.** In the reader's record, for each child: a short digest of
  its harness and id, its last sequence number and event time, one state word,
  whether background work was reported, and digests of its unanswered
  attention ids. No id as written, and none of the child's other keys.
- **Limits.**
  - Claude Code and Codex report subagents as tier-1 events inside the parent
    session, not as sessions of their own. For them the `background` count is
    still all there is; `delegated_by` works for any harness.
  - Tracking starts when the key is turned on. A child already working then is
    first seen at its next event.
  - The [ordering limitation](#what-it-reads) applies to each child as it does
    to the observed session.
  - `delegated_by` is [checked against the real program](#checked-against-the-real-program).
    `parent_id` is tested only with the shape of sessionpipe's own conformance
    fixture at v0.22.1 (`conformance/tiers/opencode.json`, the
    `session-created-fork` case): at that version the program takes a parent
    from the harness's own session store, which the check does not stand in
    for. No real Antigravity or OpenCode session has been observed.
- **Before you opt in: earlier builds refuse the key and the record.**
  `sessionpipe.children` is a new configuration key, and configuration is read
  strictly, so an earlier looptender refuses a configuration that has it and
  stops checking that loop. With the key, the reader's record is schema 5,
  which an earlier build cannot interpret: the loop then reads unknown. To go
  back, remove the key and let this build run one check first, which writes
  schema 4 again.

<a id="limits-from-a-tier-1-file-opt-in"></a>

### Limits from a tier-1 file (opt-in)

Tier 0 says that a turn ended in error, not why, and carries no usage. A
person may opt in, per loop, to a second file sink at tier 1, kept separate
from the tier-0 events file:

```yaml
loop:
  adapter: sessionpipe
  sessionpipe:
    session: claude-code:8c132906-8c3f-4814-870a-afc3d05e1d2e
    events_file: sessionpipe/events.jsonl
    limits_file: sessionpipe/limits.jsonl
```

Run `sessionpipe sink list` first. Stop if the list is unavailable or the
writers conflict. Reuse an active tier-1 file sink only after checking the
file is private and separate from the tier-0 events. A duplicate name
replaces the existing sink.

For a new sink, choose an unused name and an unused path inside a private
folder. Create the file yourself first. Sessionpipe keeps the mode of an
existing file but creates a new one readable by others. This example uses
a POSIX shell and stops if the file already exists.

```sh
(umask 077 && set -C && : > /absolute/path/to/sessionpipe/limits.jsonl) &&
  sessionpipe sink add file:/absolute/path/to/sessionpipe/limits.jsonl --tier 1 --name looptender-limits
```

**What a tier-1 file holds.** For every session on this computer: tool names,
changed file paths, error text, the words of permission requests and the start
of what an ask asked, beside everything tier 0 has. That is the cost of this
opt-in: those words are on disk in a file looptender opens.

**What Looptender reads.** For the configured session, these fields supply
the error class and usage windows.

| Tier-1 field | Used for |
| --- | --- |
| `turn.ended` `data.error`, the harness's own class of an errored turn | Looked up in a fixed table (below). The string is compared and never kept; a class that is not in the table leaves nothing behind |
| `limits.observed` `data.windows`: each window's `id`, `used_percent`, `resets_at` and `window_minutes` | Telling that a window is spent (100 percent or more) and when it resets |

It also reads the envelope words the tier-0 reader reads (protocol, type, time,
tier, harness name, session id and sequence) and a turn end's `reason`, to know
which session and which turn a line belongs to. Every other field, including
`plan`, `account_id`, tool names, paths, messages, prompts and the error text
of a tool, is dropped unparsed: it is never decoded, kept, logged or shown.
The reader's record, `targets/<id>/sessionpipe-limits.json` (owner-only),
holds its position in the file, the mapped class of the last errored turn with
that turn's time and sequence number, and the last reading's windows.

With a limits file configured, the events reader also keeps the failed turn's
sequence number. The two readers match the end of the turn by sequence, even
when two turns have the same timestamp. This assumes one sender for the
session. An earlier reader record may lack the number. The reader looks for
the end within its 4 MiB read window. If an older closed record cannot be
matched safely, the reopened chat reads as unknown until a later turn. No
wake or requested lane starts from that reading. Neither record keeps the
error text. A reader cannot restore evidence an earlier build discarded.

If the limits reader cannot recover an older sequence number, the next
saving check records that result in version 2 of the limits record. Until
then, each read-only check can repeat the bounded search. An older build
can reread the file after a downgrade.

**An error notice is searched for once.** When the session reports an error
notice and no failed turn, the events reader looks back once, at the check
after the notice and over at most 4 MiB, for a failed turn it may have
missed, and keeps the result with that notice:
later checks do not search again until another error notice arrives. A
read-only look made before the first saving check repeats it.

**An events file over 4 MiB.** The look back covers the last 4 MiB. When the
end of the last turn lies before that, the reader cannot match it, and the
session reads unknown until its next turn. Nothing is sent from that
reading.

**Going back to an earlier build.** With a limits file, the events reader's
record (`sessionpipe-read.json`) names more states of a session than an
earlier build knows: a turn in progress, a failed turn, a chat closed with or
without a failed turn, a chat reopened after one, and an error notice already
searched for. The record keeps schema 4, because an earlier build can still
read it: it reads such a state as unknown and sends nothing. The next
`session.heartbeat` then reads as working, also for a chat that was closed,
and the next turn event reads as usual. An earlier build also refuses the
`limits_file` key, so remove the key before going back. Without a limits
file the record holds only states an earlier build knows. The
[rollback test](testing.md#what-the-rollback-test-covers) runs the previous
release on such a record.

**The class table.** A class maps only for the harness that sends it, and only
as written:

| Harness | Class sessionpipe carries | Reads as |
| --- | --- | --- |
| Claude Code | `rate_limit` | rate_limit |
| Claude Code | `authentication_failed` | auth |
| Codex | `usage_limit_exceeded` | rate_limit |
| Codex | `server_overloaded` | overloaded |
| Codex | `unauthorized` | auth |
| Codex | `cyber_policy` | restricted |

Anything unlisted, any other harness, and a class that is not a plain string
stay `unknown`, which triggers nothing. Claude Code reports no refusal or
policy class in a turn's error, so a declined Claude Code turn still reads as
unknown or as finished.

**What a known limit changes.** An observed loop still has no fallbacks, routes
or switch-back, so a limit never moves it. A limit gives five things:

- *The wait and the reset time.* An errored turn of class rate_limit, with a
  spent window whose reset is ahead, is recorded as a limit wait: the reason
  reads "at a usage limit that resets in …". With no spent window in the session's last reading,
  the reset time is unknown and the reason says so.
- *The limit outlasts the silence.* A session at a limit says nothing more, so
  a turn that ended at a limit goes on reading as one after `stale_after`, until
  the next turn. Closing and reopening the same chat does not reset the
  allowance or erase a used wake. Nothing is sent while the chat is closed.
  A heartbeat after reopening means work is under way and prevents a wake,
  even when the reset is due, until the session sends an idle notice
  (`attention.needed` of kind `idle`): it then reads as reopened after the
  failed turn again, and the one wake for the reset can go. A matched
  provider restriction still holds.
- *A way to carry on.* `status` and `doctor` show a command that starts a lane
  meanwhile, which you run ([how](native-lanes.md#carry-on-at-a-limit)).
- *No wake into a limit.* With `send: wake_only`, a session that is between
  turns while its last reading shows a spent window is not woken until that
  window's reset. A turn that ended well after the reading, or a later reading
  with room, clears this.
- *One wake after the reset*, with `send: wake_only` ([below](#one-wake-after-a-limit-resets)).

A reset more than 35 days ahead is not believed. When several windows are
spent, the latest reset counts.

**A declined turn holds for a person.** A class the table maps to restricted or
refused holds the loop for a person at once. The session is not woken or
re-prompted for it, and it is never read as a limit, whatever the usage windows
say. After a person's resume a restricted turn is left alone until the session
moves on. A restriction is recorded for the provider name `sessionpipe`, as any
route's restriction is recorded for its provider, so other `wake_only` observed
loops on this device hold until a person clears it.

**What is refused.**

- A limits file that says anything above tier 1, or another protocol, on any
  line: it is not read until it is replaced. Tier 2 and 3 carry prompts and
  replies.
- On Unix, a limits file that group or other users can write, or that they can
  read unless its folder, after following links, is open to its owner only: it
  is not read, and [doctor](#doctor) reports an error, not a warning. On
  Windows mode bits do not say who can read a file, so a check does not refuse
  one and doctor reports the DACL check and cannot confirm the file is private.
- The same path as `events_file`.

If the limits file is readable but the matching error has yet to arrive, the
failed turn stays unclassified across a close and reopen. No wake or requested
lane starts on that reading. A later turn supersedes it.

When the limits file is missing or refused, the loop uses tier 0 alone.
Reopening can then read as idle. Only doctor reports the file problem when
a person runs it. A check keeps no record of why the limits file was not
read. `status`, Studio and the
loop's history show nothing about it. Run doctor after opting in, and again
when a loop that should read a limit reads unknown.

**Limits of it.**

- Only the configured session's own lines are used. sessionpipe writes a
  Claude Code usage reading at most once a minute for each account folder,
  under whichever session's status line produced it, and needs its status line
  installed to produce any. A reading reported under another session is not
  used, so a session can be at a limit with no reset time known.
- Codex reports a failed turn only at the person's next prompt.
- Claude Code's class words were run through the real sessionpipe program with
  fictional hook events. No real limited turn of either harness has been
  observed, and the Codex classes are fixture-tested only.
- Usage windows are not recorded as usage readings, shown in Studio, or used
  for planning.
- A build from before this change refuses a configuration with `limits_file`,
  as with `send`: add it only once every supervisor of the loop runs a build
  that has it, and remove the line first to go back.

### Doctor

`doctor` runs only `sessionpipe --version`, `sessionpipe status --json`, `sessionpipe ask status` (with `send: wake_only`), and `sessionpipe pool --json` (for `claude-code` targets), and prints none of their raw outputs, account names or emails, the events file's path, or anything in it beyond the state its `session` check names. The checks
run in setup order, and the last, `next`, names the first one that failed
(an error before a warning) with its next step, or says every check passed:

Two of doctor's general checks do not apply to an observed loop and no longer
warn on one. `routes.single` is left out: an observed loop has no routes and
can have none. `network.check` passes without making the request on a loop
that sends nothing, and says it was not tested; with `send: wake_only` the
check is made as on any loop, since a wake waits for it.

On macOS and Linux, `doctor` checks mode bits for the events and limits
files. Check access lists and other links to the files yourself. A passing
mode check alone cannot tell you who can read the data.

| Check | Fails when |
| --- | --- |
| `agent.<id>.observed` | never: it says the target is observed, never woken |
| `agent.<id>.cli` | the `sessionpipe` command is not found (warning: the file is still checked) |
| `agent.<id>.version` | sessionpipe is older than 0.18.0 |
| `agent.<id>.hooks` | sessionpipe has no current hooks for the session's harness |
| `agent.<id>.send` | with `send: wake_only` only: asking is off in sessionpipe, or its background service is not running. It reads `sessionpipe ask status` and prints none of it ([how the page is read](#how-doctor-reads-ask-status)) |
| `agent.<id>.sink` | no file sink writes the events file, or it sends above tier 0 (warning when it is paused) |
| `agent.<id>.pool` | for `claude-code` only: `sessionpipe pool --json` shows the pool is on with its listener down (`error`, since pointed sessions get connection refused), or listening with all accounts limited, in error, or empty (`warning`). Counts and sanitized earliest reset only; no account labels, emails, UUIDs, paths or tokens are kept |
| `agent.<id>.events_file` | the file is missing (a warning when the sink is set up and only no event was written yet) or not a regular file, or other users can write it (warning when they can read it and its folder, after following links, is not open to its owner only). Windows reports the DACL check instead of mode bits |
| `agent.<id>.hooks_run` | for `codex` only: the session's last two events are turn ends with nothing of its own between them (warning), which is what arrives while Codex has [not been told to trust the hooks](#codex-runs-hooks-only-once-trusted). Unavailable until there is enough to tell |
| `agent.<id>.limits_sink` | with `limits_file` only: no file sink writes the limits file, or it sends tier 0 (no limits) or above tier 1 (prompts and replies; refused). Warning when it is paused |
| `agent.<id>.limits` | without `limits_file`, never: it says usage and error classes are not read. With it: the limits file is missing (a warning when the sink is set up), is not a regular file, or, on Unix, can be written by group or other users, or read by them while its folder, after following links, is not open to its owner only. That last one is an error, where the tier-0 events file gets a warning: looptender refuses the file. Windows reports the DACL check instead of mode bits and cannot confirm the file is private |
| `agent.primary.session` | the chat is closed, or it reads between turns, working, waiting on a person, errored or at a usage limit while the loop is held for a person (both warnings; unavailable when its state is unknown). With `limits_file` it says when the session is at a usage limit, with the time to the reset if known. It reads the events file, and the limits file where one is set, as a check does, keeps nothing, and leaves the loop's place in each where it was. Printed after the steps above and not counted by `next` |
| `agent.<id>.next` | some step above needs attention: it repeats that step's fix |

Without the `sessionpipe` command, doctor warns and still checks the file.
`--offline` runs no command; it still reads the events file for the `session`
check.

<a id="codex-runs-hooks-only-once-trusted"></a>

**Codex runs hooks only once a person trusts them.** Until then sessionpipe's
fallback, Codex's `notify`, still reports each turn's end, and nothing else. A
loop on such a session reads between turns at every check, also while Codex
works or waits on a person, and with `send: wake_only` it may try to wake a
session that is busy. `sessionpipe status` and `sessionpipe doctor` both call
such hooks current. To trust them, run `codex` in a terminal and type `/hooks`;
the Codex desktop app has Settings > Hooks. Codex asks again when the hooks
change. Checked on 2027-01-01 with the Codex program inside the VS Code
extension (0.179.0-alpha.5.1) and sessionpipe 0.22.1, in a scratch home with a
stand-in model: untrusted, a turn gave one `turn.ended`; trusted, it gave
`session.started`, `turn.started`, `turn.ended` and `session.ended`.

<a id="how-doctor-reads-ask-status"></a>

**How doctor reads `ask status`.** sessionpipe has no JSON form of this page,
so doctor reads its `ask:` and `daemon:` lines. From v0.7.0 the read allows for
what a later release might change without changing the meaning: capitals,
spacing, a mark or colour before a line, the order of lines, and anything after
the state in brackets or after punctuation. It takes exactly these states:
`ask: on`, `ask: off`, `daemon: running`, `daemon: not running`, and
`daemon: not reachable from here`, which sessionpipe prints when a sandbox
closes its socket and doctor reports as unavailable, not as stopped. It says
wakes are on only when the page has `ask: on` and `daemon: running` and
nothing that contradicts them. Any other word after `ask:` or `daemon:`, a
missing line, or two lines that disagree make the page unrecognized: doctor
reports the step as unavailable, never as ok, and prints none of the page.
Before v0.7.0 a line such as `daemon: running late` read as running.

<a id="checked-against-the-real-program"></a>

### Checked against the real program

The oldest sessionpipe this target reads is 0.18.0. The versions the observed
path was actually run against are 0.18.2 (the [first live run](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24))
and 0.22.1. `adapter check --json` lists them as `inspected`; a version from
0.18.0 that is not listed was not run.

For 0.22.1, [eighteen tests](testing.md#sessionpipe-the-real-program-in-a-scratch-home)
run the sessionpipe program itself in a scratch home, on Linux and Windows in
CI and on request anywhere:

- its tier-0 file for one fictional Claude Code session reads as idle, working,
  waiting on a person, error and gone;
- the same for Codex, Gemini CLI, Antigravity, Devin, Grok Build, Autopilot,
  Cursor, Copilot CLI and OpenCode, with hook payloads
  [shaped as sessionpipe's own conformance fixtures](testing.md#harness-payloads-and-where-their-shapes-come-from),
  as far as those fixtures go: Antigravity never reports a session's end, and
  neither Antigravity nor Cursor has a fixture for waiting on a person;
- a second fictional session whose hooks run with `SESSIONPIPE_ASKED_BY` naming
  the first carries `delegated_by` in that file and counts as
  [child work](#observed-children) while it works or waits on a person, and
  not once it answered or ended;
- doctor reads its `--version`, `status --json`, `ask status` and `pool --json`;
- doctor names [each state](testing.md#doctor-against-each-state-the-real-program-can-be-put-in)
  the program can be put in without an account: asking off, asking on with no
  service, asking on with the service running, the pool on with no account,
  and the pool on with the service stopped;
- a wake it refuses because no background service runs is recorded as
  `no_daemon`;
- with a second sink at tier 1, its `limits.observed` and `turn.ended` lines
  read as an idle session at a spent window, an errored turn at a limit with
  its reset time, and an errored turn of an unlisted class as unknown, while
  the records keep no tool name, path, message or folder from that file;
- doctor reads that tier-1 sink, and a limits file created private stays
  private once sessionpipe writes to it;
- a wake is [delivered through its control service](testing.md#a-wake-delivered-to-a-stand-in-agent)
  to a fictional Codex session whose agent is a stand-in program, and the same
  session written to a moment before is refused with `harness`. No provider
  program runs;
- a wake to a fictional Claude Code session that a live process holds is
  [answered by a copy](testing.md#a-wake-answered-by-a-copy) the control
  service makes with a stand-in program, and is recorded as answered by a
  copy; the same session with nothing holding it answers in place;
- the same open session gets no wake until a `sessionpipe wait` runs for it,
  and then the wait prints the wake and no copy is started;
- a second wake is [not started](testing.md#a-second-wake-while-the-first-is-answered)
  while that stand-in is still answering the first. Sessionpipe itself would
  queue it;
- one `tick` of a waking loop [reaches the stand-in](testing.md#a-check-that-wakes-a-session-end-to-end)
  with the loop's task, and `status` shows the `wake:` line until it answers;
- when that stand-in also [fires the session's own hooks](testing.md#a-woken-turn-that-fires-the-sessions-own-hooks)
  in the order of a `codex exec` turn, the loop reads working during the
  woken turn, then closed.

A further test runs a whole observed loop against the program: a session that
[ends and starts again](testing.md#a-session-that-ends-and-starts-again) under
the same id makes the loop wait, doctor says the chat is closed, and the loop
carries on by itself once it has started again.

Between 0.18.6 and 0.22.1 the tier-0 event types, turn-end reasons, attention
kinds and sequence rule did not change (release notes and
`proto/sessionpipe/v1/events.proto`, read 2026-12-30). Of what 0.19 to 0.22
added, this target uses only the parent ids for Antigravity subagents, and only
with [`children: observed`](#observed-children). It does not use the added
harnesses, the OTLP sink, the MCP door, skills, the Windows background service,
or triggers that start a session from a receiver's notice or a clock.

Three of these tests as they stood on December 30, 2026 (the Claude Code states,
the refused wake and doctor's reading), and a loop observing one fictional
session as a systemd user service, were also run once inside a Linux arm64
[smolvm machine](smolvm-inside.md#sessionpipe).

The [nightly canary](testing.md#the-published-sessionpipe-in-the-nightly-canary)
runs the same file and wake tests against the newest published sessionpipe, so
a release that breaks the observed path is reported the next morning. A newer
version that passes is noted and is not thereby on record as inspected.

The check runs no real agent: the payloads are fictional, no harness itself
runs, and any wake goes only to a stand-in program the test makes. A live
session of any harness but Claude Code, a child named by `parent_id`, a wake
after a real limit reset, and sessionpipe installed as a background service
remain unverified.

<a id="opening-an-observed-session"></a>

### Opening an observed session

`looptender open` offers no way to open an observed session, and says why
(the full sentence from v0.7.0). For a headless loop, [`open`](open-session.md)
prints the provider's own resume command or app link for the session Looptender
itself ran. For an observed session, each thing those ways rest on is missing:

| What a way needs | A headless loop | An observed session |
| --- | --- | --- |
| The folder the session runs in | The route's `workdir` | Not known. Tier 0 carries a folder, and it is one of the fields the reader [never decodes](#what-it-reads) |
| The account folder it was saved under (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `GROK_HOME`) | Recorded by the runner at the start of every turn | Not known. No event carries it. Under the wrong folder an app way [opened a different conversation](open-session.md#claude-desktop) |
| That nobody else has it open | The loop is held and its own turn lock is free | Not knowable. The session is usually open in the person's own terminal or app already, which is why it is observed. Tier 0 says idle or working, not whether its program still runs. Claude Code's documentation says it does not move a session that is open in another terminal or still running |
| An ID the provider's command accepts | The resume ID the runner saved | Sessionpipe's name for the session. It is not always the harness's own ID: sessionpipe 0.22.1 writes an Autopilot session's `_` as `.` |

Per harness, the provider's open path Looptender already uses for other routes:

| Harness | Open path used for a headless loop | For an observed session |
| --- | --- | --- |
| `claude-code` | `claude --resume <id>`, and `claude --desktop --resume <id>` on the default folder | Not offered: folder, account folder and whether it is open elsewhere are unknown |
| `codex` | `codex://threads/<id>` on the default home, `codex resume <id>` | Not offered: the same three |
| `antigravity` | `agy --conversation <id>`, untried even for a headless loop | Not offered: the same three, and whether sessionpipe's ID is the conversation ID is unknown |
| `grok-build` | `grok --resume <id>`, untried even for a headless loop | Not offered: the same |
| `gemini-cli`, `devin`, `autopilot`, `cursor`, `copilot-cli`, `opencode` | None: Looptender opens no session of these for any route | Not offered: there is no open path to reuse |

So no harness has a way that runs only an open path already in use and is known
to open the right conversation. `open` therefore prints the reason and no
command, `--launch` refuses every way, and Studio's API carries the same
sentence.
Open the session where it runs.

Two things would change this, and both are decisions, not fixes. Reading the
folder from tier 0 would widen [what is read](#what-it-reads). A command in
sessionpipe that opens a session by its own name would be sessionpipe's path,
not a provider's; sessionpipe 0.22.1 has none (`ask`, `tail`, `wait`, `top`,
`status`, `doctor` and its setup and service commands open no session). Tier 0
also carries a link, by sessionpipe's own description of the tier, which is not
read either: a link taken from a file another program writes is not launched.

### Not in this slice

- **Error classes and usage without the opt-in.** sessionpipe sends a turn's
  error class and its usage windows only at tier 1, which also carries tool
  names, file paths and the attention message. So for a loop that did not opt
  in to [limits](#limits-from-a-tier-1-file-opt-in), every error is unknown and
  no limit or reset is read. Reading them from tier 0 needs sessionpipe to
  offer those words or numbers there.
- **Nudges, re-prompts, stop and takeover.** Only the opt-in idle wake above
  is sent through the existing bounded ask path. This adapter exposes no
  cancel, queued nudge, re-prompt or account/session takeover. These are
  implementation and authorization limits, not a claim that current upstream
  lacks related control capabilities.
- **Child identities and states, context window and per-turn usage.** Children
  are only counted, and only with [`children: observed`](#observed-children).
- **Lanes through Sessionpipe.** From v0.7.0 an observed Claude Code session
  can have [Looptender lanes](native-lanes.md#lanes-for-an-observed-coordinator)
  on lane routes a person configures for the loop. Looptender starts and
  reads those lanes itself: none is started through `sessionpipe ask` or a
  trigger, a finished lane sends the observed session nothing, and the
  session reads the result with `looptender lanes wait`. Lanes for an
  observed Codex or other session are not built.
- **Fallbacks, routes, switch-back and timing**, which configuration refuses.
- **Live acceptance.** Observing was run once against one real headless Claude
  Code session in an isolated lab ([evidence](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)):
  started, working and ended read as expected, and doctor's steps matched.
  On 2027-01-01 wakes reached a real session
  ([a wake in an open chat](#a-wake-in-an-open-chat)): a copy of the session answered one
  ([evidence](testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01))
  and the chat itself answered [with `sessionpipe wait` running in it](design/sessionpipe-parity.md#a-wake-answered-in-the-chat-itself). The
  [real-program check](#checked-against-the-real-program) runs sessionpipe
  itself with fictional hook events and no agent. Everything else is
  tested with fixture files and a stand-in for the sessionpipe command.
- **A headless `claude -p` session cannot be woken.** It ends with its turn:
  it sends `session.ended` in the same second as `turn.ended`, so it reads as
  closed and the loop [waits](#a-closed-chat-waits). Only a session that stays open (an
  interactive one, or `claude -p --input-format stream-json` with its input
  kept open) is ever idle.
- **A session whose woken turn ends the session takes one wake.** Sessionpipe
  delivers a wake to a Codex session by running a headless turn. Its recorded
  `codex exec` hook payloads end with `SessionEnd`; with a stand-in agent
  firing hooks in that order through the real program, the check after the
  woken turn reads closed, and the loop [waits](#a-closed-chat-waits), sending
  nothing, until the session starts again
  ([test](testing.md#a-woken-turn-that-fires-the-sessions-own-hooks)). Not
  confirmed with a real Codex turn.
- **Two cases in which sessionpipe refuses a wake with `harness`** ("no Claude
  Code session … on this machine"), seen live:
  - Its background service does not know the session's Claude Code
    configuration directory. It looks in `~/.claude`, the `~/.claude-*` folders
    and its own `CLAUDE_CONFIG_DIR`, so a session run with another directory
    (BB's is one) is not found.
  - The session has never had a turn: until then Claude Code has written no
    transcript for sessionpipe to find it by.
- **A Claude Code chat that does not listen is not woken.** Looptender
  [looks first](#a-claude-code-chat-has-to-be-listening). With
  `sessionpipe wait` running in the background of an open chat, two wakes were
  answered in the chat itself on 2027-01-01, one in the
  [wake trial](design/sessionpipe-parity.md#a-wake-answered-in-the-chat-itself)
  and one in the [lanes trial](testing.md#lanes-from-a-vs-code-chat-2027-01-01). Without it sessionpipe 0.22.1 answered from a copy and the
  chat showed nothing, seen the same day before looptender looked first
  ([evidence](testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01)).
- **Sessionpipe's service must run as the person.** In the
  [first live run](testing.md#sessionpipe-observed-sessions-first-live-run-2026-11-24)
  it had the lab's own `HOME` and could not confirm the session's login, so the
  delivery failed. With the person's `HOME` it confirmed the login and
  delivered. Looptender itself may have another `HOME`, as long as it is given
  the same `SESSIONPIPE_*` variables.
- **Stopping an observed loop sends no `stop` report.** That report says a
  session was stopped, and an observed session never is; the stop ends the
  checks only.

## Setup

Run and configure your own Sessionpipe receiver separately. Supply its **origin**
(no path, query, fragment or embedded credentials) and sink bearer token through
the existing report secret environment or private secret file. HTTPS is required
except on localhost/127.0.0.1/::1. No hosted destination is selected automatically.
This change installs nothing, pairs nothing and touches no accounts or outbox.

```yaml
loop:
  # Other loop settings and the existing agent adapter remain required.
  report:
    format: sessionpipe
    scheme: bearer
    url_env: EXAMPLE_SESSIONPIPE_ORIGIN
    secret_env: EXAMPLE_SESSIONPIPE_TOKEN
    events: [await_user, complete, stop, error]
    timeout: 15s
```

Set the environment privately; do not put tokens in YAML or command arguments.
The configured URL identifies an origin such as `https://receiver.example.com`.
The receiver must publish `/.well-known/sessionpipe`, advertise protocol 1,
`events`, bearer authentication, a tier cap from 0 to 3, and a same-origin events
endpoint. Discovery is unauthenticated. Cross-origin endpoints and redirects are
refused, so discovery cannot forward the token elsewhere. Receivers requiring
authenticated discovery are not supported by this slice.

Preview without network or persistent state using the built source command:

```sh
keepgoing report test --dry-run -c looptender.yaml
```

The preview uses an all-zero example session identity and sequences 1 and 2;
event IDs are illustrative. To send a real test, explicitly run `keepgoing report
test -c looptender.yaml`. It sends an extension event, not a human attention or
an agent wake. That live command was not exercised for this implementation.

## Payload and mapping

Only tier 0 is supported. The harness is `looptender`, with a random opaque
session identity for this loop's report stream. Loop names, `report.source`,
task text, `Event.Text`, arbitrary `Event.Data`, paths, hostnames, model/account
identities, report error details and transcripts are omitted. No tier selection
can enable their transmission.

Since v0.5.0, only the initial sequence reservation includes `session.started`
with source `startup`, followed by the mapped report. Subsequent reports carry
one mapped event, including `report test` and reports from a fresh CLI process.
A process restart is not evidence that the report stream or supervised agent
resumed. The announcement describes the report stream; it asserts no provider
turn. Events have distinct ULIDs and increasing sequences. Existing streams keep
their identity and do not get another announcement when upgraded.

| Report | Sessionpipe event | Tier-0 data |
| --- | --- | --- |
| `await_user`, `error`, `child_error`, `hung_turn`, `refusal_streak` | `attention.needed` | opaque attention ID, kind `error` |
| `complete`, `stop` | `session.ended` | reason `other`; completion is a declaration, not verified task success |
| All other subscribed report types | `looptender.<type>` | empty |

Unknown Sessionpipe types must be stored by receivers, but a board may not render
their meaning. In particular, `limit_wait` remains `looptender.limit_wait`, not a
usage reading or a claim that work is running. The protocol's `limits.observed`
and attention words require tier 1, which this integration never sends. A board
can show needs-you/ended facts; it cannot explain the hold or certify work state
from this report stream. There is no periodic heartbeat, attention-answer flow,
phone push or GUI acceptance claim. Current protocol attention settlement does
not include `session.started` or custom extensions. The reviewed GUI still clears
attention on these events, independently of the sender fix; see the
[local upstream issue drafts](sessionpipe-gui-issues.md). Use looptender status as
the authority for holds. Reporting neither reads controls to reconstruct state
nor changes them; a test report never claims attention was answered.

## State and delivery limits

`sessionpipe.json` in the loop's private state directory holds schema 1, the
opaque identity and the next sequence. The existing nonwaiting `delivery` lock
serializes reservations across callers, including separate reporter instances.
Two sequences remain reserved and atomically published before each POST for
snapshot compatibility. Later single-event batches use the second reserved slot,
leaving permitted gaps (first batch sequences 1/2, then 4, 6, ...). Contention,
corrupt/oversized/nonregular state or publication failure refuses that send. Existing snapshots require non-null version, identity and next-sequence fields; defaults apply only when the file is genuinely absent. Invalid snapshots remain unchanged.
Validation since v0.5.0 also rejects duplicate fields (including escaped duplicates)
and incorrectly cased field names. Such snapshots cannot replace the identity or
roll back a sequence reservation: no POST occurs, including after restart, and
the original bytes are preserved. Field order and whitespace remain unrestricted.
Sequences consumed by failures are not reused. The initial announcement belongs
to the first reservation, not the first confirmed delivery. Discovery failure
before reservation leaves it available; a crash after reservation, body/advertised
batch-limit failure, failed POST or malformed/partial acknowledgement consumes
it. Later reports do not replay it, even if the receiver never saw a start. This
is a known loss boundary of this partial best-effort sender, not full compliance
with the protocol's start-before-other-events rule in the presence of loss.
Deduplicated acknowledgements do not cause another announcement. No new replay,
retry or durable-delivery guarantee is introduced. Retain this file across restart
and migration; do not copy the same loop state to concurrent independent owners.
Removing it starts a new report identity. Publication uses the existing private
snapshot primitives; it does not promise power-loss durability.

Discovery and POST share a maximum 15-second deadline (or the shorter configured
report timeout). Responses are bounded to 64 KiB. The actual one- or two-event
body must fit the receiver's advertised batch limits; no splitting occurs. One POST is attempted,
without redirects or automatic retry. A network failure, unexpected status,
malformed response, rejected event or acknowledgement count mismatch leaves
delivery unverified and consumes its sequence reservation. Only HTTP 202 with
accepted plus duplicate counts totaling the actual batch size, no rejected events and a valid tier
cap is recorded as HTTP accepted. No HTTP acknowledgement proves board or phone
receipt. Diagnostic history remains in `deliveries.json`; the new `protocol_failed` outcome makes older strict history readers report unavailable until upgraded (it does not change loop state); discovery/setup failure
has no POST attempt, and protocol failure is recorded separately.

This is **best-effort reporting**, not a conformant durable Sessionpipe sender:
the default best-effort mode has no outbox, cursor, indefinite backoff, replay or daily discovery cache. Authentication failures now have the report-only pause described below. It does not retry uncertain delivery;
a later report is a new event with new sequences. Discovery runs per report.
An attempted Sessionpipe POST that fails or has an uncertain acknowledgement returns the shared transport marker `report.ErrNoRetry`. Once-per-episode supervision reports persist `retryStopped: true` while retaining `sent: false` and the actual attempt count; later checks and fresh reporter instances do not repeat that episode, even after receiver recovery. A new episode starts its own accounting. A session that cannot be read is one such episode: it gets [one `error` report per outage](operations.md#when-the-agent-cannot-be-read), not one per check (from v0.6.0). Other failed checks, such as a failed send, still report at every check as new events and can still send; this is not global notification deduplication. Failures before POST remain eligible for the existing bounded episode retry, as no delivery was attempted. An accepted POST followed by diagnostic-history failure also forbids retry. Ordinary webhook backend retry behavior is unchanged.

The optional `OnceReport.retryStopped` state field is ignored by older builds; downgrade does not preserve this reporting suppression. Persistence depends on the check successfully publishing its state. A crash after POST but before that publication is not protected by an atomic delivery journal; durable episode replay/suppression remains follow-up work. Report history failure never changes loop holds or authorizes another agent send.
The existing report event subscription still applies. No delivery outcome is
used as a provider limit, refusal, policy or availability signal.

## Authentication pause and explicit resume

A POST returning HTTP 401 persists `unauthorized` in private schema-1
`sessionpipe-gate.json`. Subsequent reports, including from fresh processes or
with changed credentials, refuse discovery and POST until a person explicitly
runs:

```sh
keepgoing report resume -c looptender.yaml
```

Inspect/fix receiver credentials first. The command sends nothing, does not test
credentials, replay failed batches or retry stopped episodes, and leaves loop
holds, ownership, budgets and sequence identity unchanged. Only future reports
are enabled. It requires Sessionpipe configuration and current caller ownership,
refuses transfer fences and a running check, and rejects dry-run/extra arguments.
`status` and `doctor` show the report gate without contacting the receiver.

A separate nonwaiting `sessionpipe` lock serializes network reporting and resume;
contention refuses a report rather than waiting. Before POST the gate is atomically
published as `pending`. Exit before `client.Do` returns, or failure to publish the final gate, leaves
it closed; explicit resume is required even if delivery is unknown. On return
from `client.Do` (response headers or a transport error), a 401 retains the pause;
other results immediately return the gate to `ready`, before acknowledgement-body
validation or history publication. Pending therefore does not protect a crash
during acknowledgement/history processing. The existing no-retry-per-episode
contract still applies; this is not a durable delivery journal.
Corrupt, oversized, nonregular or missing/null/duplicate or incorrectly cased gate fields refuse network
and resume without replacing the evidence. Genuine absence means ready for
compatibility with existing state. The gate contains no URL, token, payload
or raw error. Migration fences the new lock and moves this state with the loop.

Older builds ignore the new gate. All report writers must be upgraded to retain
the pause; downgrade is not compatible with that guarantee. The guarantee uses
existing atomic snapshot primitives, not a power-loss durability claim. Discovery
failure (including unauthenticated discovery rejection) still has no POST attempt
and does not create an authentication pause. HTTP 403, 429 and 5xx do not change
provider classifications or loop authority; this slice adds no automatic retries.

## Evidence and remaining scope

The integration follows the upstream draft
[protocol v1](https://github.com/spacesheep-dev/sessionpipe/blob/06b826852a8b71b0306e47598dab719bee8fb130/spec/PROTOCOL.md),
[HTTP binding](https://github.com/spacesheep-dev/sessionpipe/blob/06b826852a8b71b0306e47598dab719bee8fb130/spec/HTTP.md)
and [privacy rules](https://github.com/spacesheep-dev/sessionpipe/blob/06b826852a8b71b0306e47598dab719bee8fb130/spec/PRIVACY.md),
rechecked from the primary public repository at `06b826852a8b71b0306e47598dab719bee8fb130` after review. The specification is licensed CC BY 4.0;
fixtures here use fictional envelopes derived from its documented shapes, with
no copied transcripts. This is a narrow integration, not full upstream
conformance certification. Initial implementation read a local fork checkout at `baf8022`; that revision is not present in the primary repository, and the original pinned public links were unavailable. The published protocol/HTTP/privacy source at `06b8268` retains the tier-0 fields and transport used here; links now name that accessible revision. The earlier roadmap research used core `8eada32` and
GUI `c7a813d`; the current protocol was rechecked before implementation.

Regression fixtures cover privacy, restart identity/sequence, reservation
contention/concurrency, corrupted state, acknowledgement mismatch and bounded
transport. See [testing](testing.md#sessionpipe-reporting-integration).
The v0.5.0 snapshot-validation fix was checked against primary core source
[`91cd277`](https://github.com/spacesheep-dev/sessionpipe/tree/91cd2779dbca2b2c47800a214056db6137fd61a5)
on 2026-12-03: [protocol §3](https://github.com/spacesheep-dev/sessionpipe/blob/91cd2779dbca2b2c47800a214056db6137fd61a5/spec/PROTOCOL.md#3-the-session-block)
still requires monotonic per-sender sequences, and [HTTP §2](https://github.com/spacesheep-dev/sessionpipe/blob/91cd2779dbca2b2c47800a214056db6137fd61a5/spec/HTTP.md#2-events-post-events)
deduplicates on harness, session identity and sequence. This check supports the
local refusal of ambiguous restart state, not renewed full protocol certification.
Installed/live receiver and GUI, physical phone, installed artifacts and upstream
conformance remain unverified. Bounded fictional GUI evidence is recorded below.
Local native fixtures ran on macOS; record exact-head hosted native
fixture execution separately in the PR, without treating it as live platform
acceptance. No subprocess or OS control is added.

**IN is separate:** the implemented adapter reads the configured tier-0 file
sink at check time through the ordinary adapter interface; it does not depend
on F8 typed intake. Never read the full-detail outbox. Tier-0 input has no usage
limits; silence is unknown, not idle. This does not expose a general ingest or
remote-control API. Default observation and explicit `wake_only` stay separate.

**BACK remains held by #233:** current upstream has signed prompt, permission,
cancel, start and pool controls, plus device enrollment. None authorizes this
integration to resume a looptender hold. At the current reviewed pin no
looptender-hold command was established. Any future proposal must recheck the
then-current contract and obtain explicit owner authorization; the OUT slice
grants no remote-answer or coordinator-message authority.

## Current upstream review (2026-11-27)

Primary release metadata and source were read at core/CLI
[`a41f397`](https://github.com/spacesheep-dev/sessionpipe/tree/a41f397d8f9ab61cfc2bf39a98cc73715d5933d1)
(package and latest published GitHub release
[0.18.6](https://github.com/spacesheep-dev/sessionpipe/releases/tag/v0.18.6)) and GUI
[`783e560`](https://github.com/spacesheep-dev/sessionpipe-gui/tree/783e560d172dd3786e446c6d8bcfd39e658912b7)
(source version 0.8.12; latest published GitHub release at capture was
[0.8.11](https://github.com/spacesheep-dev/sessionpipe-gui/releases/tag/v0.8.11)).
These are read-only source checks, not installation or execution evidence.

The v1 tier-0 event vocabulary and required nonnegative sequence contract remain
compatible with the earlier `06b8268` pin. Current proto rules bound JSON integers
to `2^53 - 1`. The registry now includes Grok Build, Copilot CLI, Droid, Kiro and
OpenCode alongside the original harnesses and Autopilot; this is upstream's
registry, not our cross-harness acceptance. CLI ask and account/pool behavior has
changed since the historical 0.18.2 lab; no new ask or account behavior was tested.

Current [HTTP](https://github.com/spacesheep-dev/sessionpipe/blob/a41f397d8f9ab61cfc2bf39a98cc73715d5933d1/spec/HTTP.md)
also permits signed-only event requests and clarifies 403/backoff behavior;
looptender's bounded bearer-only, best-effort subset remains narrower than full
sender conformance. Current GUI source implements receiver ingestion, stale and
attention readings, mobile layouts, signed controls and plugins. Its capabilities
must not be inferred from the dated research or the core receiver placeholder.
At that source-review capture, current GUI/phone rendering and receipt/notification
repetition had not been verified for this integration. The later fictional harness
below exercises a bounded receiver/UI path; notification repetition and installed/live
acceptance remain open. The dated source review above remains historical.

## Fictional GUI receiver/UI evidence (2026-11-27)

A private loopback-only harness built GUI source
[`3546732`](https://github.com/spacesheep-dev/sessionpipe-gui/tree/35467324406000d0e8989c4fe6af78aefc0bfd03)
(version 0.8.12). At this later capture,
[0.8.12](https://github.com/spacesheep-dev/sessionpipe-gui/releases/tag/v0.8.12)
was published; its tag points to `783e560`, and the source difference is README
download links. Locked dependencies and explicit server/web builds ran in a private
snapshot. The receiver used a fresh port and state, no outbox, and an empty history
home. Controls, pairing, account connections, notifications and audio were held.
No installed service, existing receiver or live agent session was used.

Fictional `await_user`, `complete` and `stop` envelopes generated by looptender's
actual tier-0 serializer each received HTTP 202 with both events accepted and no
rejects. Receiver snapshots and direct session pages showed needs-you for
`await_user` and ended for `complete`/`stop`. These are serializer-to-receiver
fixtures, not an end-to-end execution of the deployed reporter or its retry/restart
path. Separately labelled synthetic tier-0 sessions exercised working, idle,
needs-you, ended and stale readings. Four malformed sequence cases (missing, null,
negative and unsafe integer) were rejected as `bad_seq`, with no session added;
there is no invented GUI error banner for those rejected envelopes.

Thirteen private screenshots were captured and inspected at desktop 1440×900 and
responsive Chromium 390×844 viewports, using existing Chrome 158.0.8127.89.
An interrupted client event stream displayed **Reconnecting…** while retaining
cached session state; this is distinct from a stale session reading. Exact source,
lockfile, build, fixture and screenshot hashes were retained in the private evidence
manifest. Browser, listener and temporary runtime state were cleaned up. Viewport
fixtures do not establish physical-phone, native-app or WebKit acceptance, and no
screenshots or private evidence paths are published here.

**Board discoverability remains a compatibility gap.** The GUI accepted the
turn-free completion/stop declarations, and their direct detail pages displayed
**Session ended**, but its
[`isEmptySession` filter](https://github.com/spacesheep-dev/sessionpipe-gui/blob/35467324406000d0e8989c4fe6af78aefc0bfd03/shared/api.ts#L125)
left them out of the board's Done group because they contained no provider work.
The synthetic ended session with a turn was listed. HTTP acceptance, stored ended
state, direct-page visibility and board inclusion are separate evidence. A GUI-owned
compatibility decision is still needed to distinguish observer lifecycle declarations
from empty provider probes; looptender must not invent turns, names, transcript text
or a broader tier to pass that filter. No upstream fix is claimed as shipped.
BACK remains held, and this fictional evidence does not complete Sessionpipe acceptance.

## Protocol coverage matrix

| Surface | Supported and exercised | Deliberate limits / next work |
| --- | --- | --- |
| Compatibility | Protocol integer 1; current source review core/CLI 0.18.6 at `a41f397`; historical built-core 0.11.0 schema/data/privacy demo | Earlier research pins are not acceptance evidence; future incompatible integers refuse. Existing slices are in v0.3.0; no current installed-package acceptance claim. |
| Discovery | Origin-root GET, protocol/events/bearer/tier checks; same-origin endpoint; absent batch limits use 50/262144 | Per-report read, no 24-hour cache; no authenticated discovery, redirected discovery or foreign endpoint. |
| Event endpoint | POST `{events:[...]}`, content type, bearer and `sessionpipe-protocol: 1`; advertised actual event/byte bounds | No native endpoint, file sink, outbox, control or pairing endpoint. No webhook HMAC is needed for v1 bearer delivery. |
| Envelopes / fields | Protocol, ULID, fixed harness, opaque session ID, reserved seq, UTC milliseconds, tier 0, empty privacy rulesets, typed data | No source/loop/task names, transcript, arbitrary report data, account/model, machine/path/repo/title/URL or attention words. |
| Event vocabulary | `session.started`, `attention.needed`, `session.ended`; empty-data `looptender.<report>` extensions | No invented provider turns, limit readings, periodic heartbeat, attention-cleared/answer assertion, backfill or forget. Extensions may need a receiver view. |
| Authentication / errors | Explicit bearer config; token withheld from discovery and errors; HTTP/transport failures diagnostic only; persistent POST-401 pause; no redirects | Bearer-only subset: no signed-only batches or automatic reauth, login or credential copying. Default resume affects future reports only; opt-in pending mode has the separate [explicit recovery contract](#pending-report-recovery-source-only). Error classification never reaches routing. |
| Acknowledgements | Only 202; accepted+duplicates exactly the sent event count, zero rejected, valid tier; duplicate acknowledgement accepted | Invalid/oversized/missing/rejected/mismatched responses remain unverified; no automatic resend or cursor advance. |
| Restart / concurrency | Fresh CLI processes retain identity and sequences; private two-sequence reservation under nonwaiting delivery lock; separate nonwaiting report gate serializes sends/resume; rejected/corrupt state refuses send | Contention can lose a best-effort report. Default mode has no replay/outbox/indefinite retry or crash-before-POST recovery; pending mode adds only bounded explicit replay. Neither promises power-loss consistency. |
| Evidence | Native macOS fictional Go receivers, race tests, optional built-core schema/data/privacy demo; [source-built GUI 0.8.12 fictional receiver/UI fixtures](#fictional-gui-receiverui-evidence-2026-11-27) with private inspected screenshots | Completion/stop declarations remain filtered from the board despite accepted receipts and direct-page visibility. [Current GUI issue drafts](sessionpipe-gui-issues.md) distinguish sender lifecycle correction from remaining reducer, board and control-copy gaps. No installed/live receiver, physical-phone/native-app/WebKit, notification repetition or full upstream conformance certification. |
| IN | [Observed sessions](#observed-sessions): one session from a person-added tier-0 file sink, allowlisted types and words; [opt-in idle wakes](#waking-an-observed-session-opt-in) through `sessionpipe ask`; [the sessionpipe 0.22.1 program](#checked-against-the-real-program) run with fictional hook events of ten harnesses on Linux and Windows | Error classes and usage require the [limits file](#limits-from-a-tier-1-file-opt-in). No stop, nudge, re-prompt or takeover. [An open chat answered an idle wake](design/sessionpipe-parity.md#a-wake-answered-in-the-chat-itself). The reset wake was tested with fictional limits. |
| BACK | None exposed; #233 remains held | Explicit authorization is still held. Current signed harness controls and GUI plugins do not grant looptender hold authority; recheck upstream before any future proposal. |

## Repeatable local demo and upstream documentation preparation

With an existing built Sessionpipe core checkout (no installation is performed):

```sh
go build -o /tmp/example-keepgoing ./cmd/looptender
node scripts/sessionpipe-demo.mjs /tmp/example-keepgoing /path/to/sessionpipe/packages/core
```

The fixture binds an ephemeral loopback receiver, imports the actual core
batch, event-data and acknowledgement validators plus `filterEvent`, and starts two bounded
`report test` CLI processes with fictional configuration. It validates the wire
shape, tier-0 filtering, private-field exclusion and identity/sequences across
process restart, then removes its temporary state. It requires the initial
startup-plus-report batch (sequences 1/2) and the later report alone (sequence 4),
with exact two-event then one-event acknowledgements; the reserved sequence gap
does not create a repeated start. It does not start a provider,
Sessionpipe daemon or GUI. Node 20+ and already-built core dependencies are
prerequisites; no npm download or upstream build runs. Use only a trusted checkout.

Since v0.5.0, compatibility handling recognizes the generated
`validate`/`dataSchema`/`problems` API and the older
`Batch`/`BatchResponse`/`EventData` parse exports. Unknown or incomplete exports
fail before the receiver starts; validation is never disabled. To check malformed
batch, known event-data and acknowledgement rejection against each trusted build:

```sh
node scripts/sessionpipe-schema-test.mjs /path/to/sessionpipe/packages/core
```

The generated API and full two-process demo were exercised with source-built core
0.21.0 at [`91cd277`](https://github.com/spacesheep-dev/sessionpipe/tree/91cd2779dbca2b2c47800a214056db6137fd61a5)
and the v0.18.6 tag at [`80eba34`](https://github.com/spacesheep-dev/sessionpipe/tree/80eba3484b239f2ededa15cc2f3b826a25c33d98).
The older parse/shape API has an explicit export-contract fixture; it was not
validated against a runnable older package. These checks do not certify GUI
rendering, live provider behavior or full upstream conformance.

The local demo was exercised against existing core 0.11.0 artifacts; those
artifacts were not rebuilt or certified against upstream HEAD. The primary
reference receiver's source entry was still a placeholder when read. The demo
therefore uses our fixture HTTP endpoint with real core validation, not a claim
that the upstream receiver accepted events.

Since v0.5.0, OUT provides [opt-in one-slot pending recovery](#pending-report-recovery-source-only) and
explicit restart flush with the same identity, sequences and bytes, subject to
retained receiver deduplication. The default remains best effort. Automatic
worker retries, coverage beyond one pending slot and full sender conformance
remain follow-up work; the partial mode does not close those gaps. IN already
reads through the ordinary adapter; F8 remains an optional early-check direction.
BACK remains an explicit owner hold, independent of upstream capability growth.

<a id="pending-report-recovery-source-only"></a>

## Pending report recovery

Since v0.5.0, Looptender on macOS and Linux supports `loop.report.delivery: pending` with
`format: sessionpipe` and explicit bearer reporting. Omit `delivery` for the
unchanged best-effort default. Other platforms refuse pending mode before state
or secret IO. This is a one-slot partial sender, not full Sessionpipe conformance.
No worker, timer, service or automatic retry is started.

Select this mode only for a receiver preserving the qualified stored-event
deduplication contract. The source-built GUI receiver/store at
[`1a475e8`](https://github.com/spacesheep-dev/sessionpipe-gui/tree/1a475e871760bed45ca7bb2f84dc757e82cd5219)
was qualified offline for immutable tier-0 replay, lost acknowledgements,
injected partial application and process restart. Its store deduplicates on
harness/session/sequence before ordinary stored-event application. Pre-dedup
arrival hooks, startup effects and physical notifications are outside that
qualification. Silent store loss/reset can apply the same batch again, even at
the same URL. Protocol discovery supplies no receiver epoch or retention lease;
this is a conditional retained-store assumption, never exactly-once certification
for generic receivers or durable physical receipt.

Only physically present, strict valid version-1 `sessionpipe.json` **and** a
physically present ready `sessionpipe-gate.json` may upgrade. Missing, corrupt,
unsafe, pending or unauthorized evidence refuses upgrade. There is no virgin
stream setup, discard/reset or downgrade command. Keep existing valid streams;
do not manufacture records or remove runtime files to enable this mode. Version2
always refuses the old best-effort sender, even when its slot is empty.

A new subscribed report atomically reserves sequences with its immutable tier-0
body before POST. The initial startup is retained only if that original
reservation includes it. An occupied slot refuses newer reports explicitly;
they are not queued, coalesced, substituted or claimed delivered. Thus a prolonged
outage can omit later reports. Loop controls and provider work are unaffected.

```sh
looptender report flush -c looptender.yaml
```

An explicit flush checks current ownership and transfer fences and attempts at
most one discovery plus one POST within the existing caller/15-second budget.
It generates no new event, identity or sequence. Uncertain requests retain exact
bytes for conditional receiver deduplication. Backoff across invocations is2s,
10s,60s,5min, then30min;429 may require a longer wait. There is no sleeping retry
worker. Eligibility ends at24hours or16 admitted attempts; expired evidence stays
in the fixed-size slot. Clock rollback and target/endpoint changes refuse. A
pending terminal report may remain indefinitely when nobody invokes flush.

Only a full strict202 acknowledgment with all events accepted or duplicate,
zero rejected and valid tier/counts establishes HTTP acceptance. Duplicate,
case-alias, missing/null fields and extra JSON refuse. Partial rejection,
400/403/413, redirects, unsupported discovery or invalid ACK block protocol
recovery; this slice does not split, re-filter or discard events. Transport errors,
5xx and429 retain unknown outcomes. Delivery history remains diagnostic and says
receipt unverified; HTTP acceptance is not board visibility or task completion.

The v2 journal is authoritative; a valid legacy gate may only restrict it.
Status reports journal restrictions separately, so a ready legacy gate does not
hide pending authentication, protocol or expiry evidence.
Missing/invalid gates and unexpected fixed staging files block network. Durable401
blocks require `report resume`, which sends nothing, clears only authentication
restrictions and preserves payload, counters, expiry/protocol blocks and loop
holds. Legacy pending is not a correlated v2 attempt and cannot be cleared by
v2 resume. **Only durably recorded401/protocol blocks survive a crash.** If
response-block publication fails cleanly, the earlier uncertain attempt remains
unknown and may later be retried only by explicit qualified flush. Knowledge of
a response that was never persisted is not restart-stable. No witness or reset
command is supplied.

The report lock spans publication/network/finalization. Journal generation,
expected target identity/bytes and a single exclusively created0600 stage fence
cooperating publishers. Known prepublication failures remove only an
identity-proven owned stage with unchanged target. A replacement error prevents
any further network on that invocation: failure before POST prevents delivery,
while failure recording a response cannot undo an already-completed POST.
Later flush can reconcile only exact valid committed state and known stage
absence. Unknown/conflicting evidence refuses without
repair. Accepted journal state never POSTs, including after failed local clear or
history publication; explicit flush performs local settlement only.

The body is bounded to8KiB, state to16KiB and one stage to16KiB; unresolved state
is retained, not pruned by age. These bounds exclude existing gate/history files
and their legacy staging behavior. Stable cooperative local namespace is assumed,
not hostile rollback protection, remote filesystem or power-loss atomicity.
Migration uses existing report/delivery lock refusal and moves state/gate/stage
bytes together; it neither recovers a batch nor rebinds the receiver. Native
Windows migration exclusion is not promised by this Darwin/Linux mode.

Fictional native fixtures and compilation are separate from installed receiver,
GUI/phone, cold OS/reboot and live acceptance, which remain unverified. BACK#233,
IN and separate `wake_only` authorization are unchanged.
