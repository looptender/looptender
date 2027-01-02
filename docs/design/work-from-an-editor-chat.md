# Working on a project from the chat in your editor (design)

Status: **proposal, 2027-01-01.** For a person who talks to Claude Code in an
editor's chat or a terminal and wants what a BB user gets. No editor extension
or adapter ([decided](vscode.md#decided-2027-01-01)); nothing here needs BB.

## The plain answer

Looptender can watch such a chat, wake it while it listens, and give it lanes.
**It does not yet carry the chat on after a usage limit.**

| | BB | Editor chat |
| --- | --- | --- |
| Start | A button on the thread and a review | The steps below |
| Woken when idle | In the thread | In the chat only while `sessionpipe wait` runs there in the background. Otherwise [nothing is sent](../sessionpipe.md#a-claude-code-chat-has-to-be-listening) |
| Lanes | A finished lane wakes the thread | The chat must wait for its lanes |
| At a limit | Another model, account or provider | Stays stopped until the person types, even after the reset ([decided](#decisions), not built: one wake after it) |

**Seen on 2027-01-01** (macOS, VS Code 1.151.1, Claude Code extension 2.1.358,
Sessionpipe 0.22.1): [three wakes](../sessionpipe.md#a-wake-in-an-open-chat)
reached a real session, before Looptender looked for the waiter first. A copy answered the first. With `sessionpipe wait`
running, the open chat answered the other two, and Claude started the command
again by itself. The same chat [started two lanes](../testing.md#lanes-from-a-vs-code-chat-2027-01-01)
and reported their results. Claude Code's
[documentation](https://code.claude.com/docs/en/tools-reference#time-limit-for-background-commands)
sets no time limit on that command in a local terminal, the desktop app or the
VS Code extension; hours of waiting were not tried.

## First minute to second day

"Main" is `ac36b3d4b`. "Branch" is written but not on main.

| When | The person does | They see | Main | Branch | Missing |
| --- | --- | --- | --- | --- | --- |
| Minute 0 | Installs Looptender, then Sessionpipe and its hooks | Two programs | Yes | | One install |
| Minute 3 | Asks the chat for its session id; runs `init` with it in a terminal | A private setup, a list of commands | Yes | Setup run in the chat finds the id | |
| Minute 5 | Runs `sink add`, `doctor`, `enable`, `service install` | `working`, `between turns`, `waiting on a person` | Yes | Setup runs `sink add` after a typed `yes` | One review for all |
| Minute 10 | Turns on wakes, `ask on`, an allowed folder | A review, then wakes | By editing the file | `init --wake-when-idle` | Wakes for a loop that exists |
| Minute 12 | Asks the chat to keep `sessionpipe wait` running | Wakes in the chat | No guide says so | Setup prints the words; a wake is sent only to a chat that listens | |
| Hour 1 | Asks for parallel work | Lanes; results through `lanes wait` | After editing `lane_routes` and `lanes enable`, and telling the chat its loop | The chat finds its loop and the lane commands | A lane route from setup |
| Hour 3 | Hits a limit | The limit and its reset in `status` | With a second, tier-1 file | | One wake after the reset; carrying on elsewhere |
| Evening | Closes the chat's tab or quits the editor | The loop [waits](../sessionpipe.md#a-closed-chat-waits): the session ended | Yes | | |
| Day 2 | Reopens that chat, sends a message | `between turns`, with no resume | Yes | | |

**A plain terminal** is the same. **Codex is watched only:** its hooks must be
trusted first, an open Codex chat is not known to answer a wake, and lanes
for one are not built. Its commands do get the right id, in `CODEX_SESSION_ID`
(source, 0.177.4).

## The shortest path recommended

1. Install Looptender and Sessionpipe (`sessionpipe install` adds the hooks).
2. In the chat, say:

   > Run `looptender init --agent sessionpipe` and show me what it prints.

   > Run `sessionpipe wait` in the background and keep it running.

   The second sentence is the one used in the trial.

3. In a terminal, run the one command the chat shows, `looptender finish <loop>`.
   **Built, except the service.** One review, one typed `yes`: the `sink add`
   command; the wake text, limit and spacing; a lane route and its caps, off
   unless chosen; turning the loop on. Then it runs `doctor`. Refused in a chat's
   own shell, a BB thread and a supervised session
   ([how it works](../sessionpipe.md#finishing-the-setup-in-one-review)).
4. Run the commands it prints: `service install`, and for wakes
   `sessionpipe ask on` and `sessionpipe control folders add <folder>`.

`finish` is needed because the two earlier slices do not add up: the chat's
shell knows the session but must not change Sessionpipe, and the person's
terminal may change it but does not know the session.

**Steps**, each one install, command, file edit or request in the chat:

| | Watched | Also woken, lanes, limit shown |
| --- | --- | --- |
| Main today | 8 | 17 |
| The chat gives the session, or setup runs `sink add`, or wakes at setup: each alone | 7, 7, 8 | 16 |
| With `finish`, service included (not built) | 4 | 9, or 6 without the limit file |
| With `finish` as built, plus `service install` | 5 | 10, or 7 without the limit file |

The 8: two installs, the id, `init`, `sink add`, `doctor`, `enable`,
`service install`. The other 9: wake edit, `ask on`, folder, `sessionpipe wait`,
lane edit, `lanes enable`, limit file, its sink, limit edit.

## Decisions

**Decided 2027-01-01:** setup may itself run
`sessionpipe sink add file:<path> --tier 0 --name looptender`, after showing it
and a typed `yes` in a terminal.

- *Changes:* one entry in Sessionpipe's `config.json`. Sessionpipe then appends
  the activity of **every** agent session on this computer to that file, not only
  this one: states and times, and each session's title, folder, repository,
  branch, model, link, account id and the computer's name. No conversation text,
  but a title can be the start of a first prompt. It starts no service and sends
  nothing away. What may still be in Sessionpipe's own outbox is written too.
- *Where:* on macOS and Linux, setup checks that you own the folder and its
  mode excludes other accounts. An existing file must be a regular file you
  own with one link and no group or other write access. On every platform,
  check access lists yourself before agreeing and after any changes.
- *Writing less* is not possible at 0.22.1: no filter for one session or for
  fields. Its `--pii` leaves titles, folders and branches, and blanks part of
  about 1 session id in 15, so a loop could not find its session.
- *Trap:* Sessionpipe replaces a sink of the same name without asking, so setup
  looks first and changes nothing if `looptender` names another file.
- *Undo:* [Check the sink list again](../sessionpipe.md#undo-observed-setup).
  Only remove a sink this setup added if it still writes to that file and
  no other loop uses it. Keep shared and pre-existing files.

Questions 1, 2, 5 and 6 were answered as recommended the same day. `finish` is
built for 1 and 2, except that it prints `service install` and does not run it:
`AGENTS.md` names the only cases in which Looptender installs its service, and
this is not one of them. Question 5 is not built.

| # | Question | Recommendation |
| --- | --- | --- |
| 1 | Build `finish`, one `yes` for several consents? | **Yes, decided.** Each part is listed and can be left out |
| 2 | May it turn lanes on? | **Yes, decided: off unless chosen**, with the text and caps of `lanes enable` |
| 3 | May the guide tell people to ask the chat for `sessionpipe wait`? | **Yes.** The trial it waited for worked |
| 4 | At a limit, may a session Looptender starts carry on the work? | **Design it next** ([stage 7](sessionpipe-parity.md#where-it-stands-2027-01-01)). It is the largest gap with BB |
| 5 | After the reset, may Looptender wake a chat whose last turn ended at that limit? | **Yes, decided: one wake, once per limit**, only on a loop whose person turned wakes on, and only on the class in the opt-in file |
| 6 | May Looptender install Sessionpipe? | **No, decided.** Setup prints the command; two installs stay |

**Not verified:** how long `sessionpipe wait` lasts in a chat; setup run from
inside an editor chat; Codex in a running editor; Cursor, Windows and Linux.
