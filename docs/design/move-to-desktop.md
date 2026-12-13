# Moving a coordinator between headless and a provider's desktop app (design)

Status: **decided by the owner on 2026-12-13** ("Agtreee with all", to every
recommendation below, at 07304c90). Planned; nothing here is implemented.
Nothing here changes code, configuration, a running loop or an install. It
extends the [Move control](person-move.md) and the
[move to another harness or provider](transfer-to-headless.md) with one more
kind of destination: a headless loop whose session a person can open in the
provider's own desktop app.

Owner, 2026-12-13, while running the first headless-to-desktop switch by
script: "if this works we should we able to do transfer of coordinators to
headless to desktop apps etc from within studio". It worked. This design turns
the script into a Studio action and names the commands it needs first.

## What happened on 2026-12-13

A headless Claude Code coordinator ran with its own account folder (a
`CLAUDE_CONFIG_DIR` set on the route). Claude desktop opens only sessions in
the default Claude folder, so the session could not be opened there. A
person-run script moved the loop to the default login. It took eight steps:

1. wait, unpaused, for no running lane and an idle check;
2. `looptender pause`, then wait for a running turn to end;
3. `looptender session reset`;
4. **edit the loop's configuration by hand**: the route's `account`, remove
   `CLAUDE_CONFIG_DIR`, change `group` (no command sets a loop's account or
   login folder);
5. `looptender validate`;
6. **append a note to a file the loop's prompt tells it to read** (no command
   queued a note to a headless loop; [`looptender reply`](studio-reply.md) is
   the decided answer, being built);
7. `looptender resume`;
8. wait for the new session's id, then print the command that opens it.

What went wrong:

- **It found the daemon by its command line.** The script used the process
  list to check that a daemon ran the loop and that its environment did not
  set `CLAUDE_CONFIG_DIR`. A [build adoption](../operations.md#a-running-daemon-moves-to-the-installed-build)
  had changed the daemon's command line to `__adopt-build --handover-fd N -c
  CONFIG`, so the match failed and the script refused to start. It was fixed
  by widening the pattern, which is the wrong fix: a process list is not an
  identity ([testing: prove process identity](../testing.md)).
- **It stalled on a hold the loop set itself.** While the script waited,
  paused, for the running turn to end, that turn ran `await-user`. The script
  then saw "paused and awaiting user", correctly refused to resume, and
  stopped with the loop held and the move half done.
- **A wake raced the person.** Afterwards the person opened the new session
  in Claude desktop and worked in it. The loop's next wake resumed the same
  session from the runner. Two turns ran on one conversation at once; both
  were about to spawn the same four lanes under different ids
  ([#1103](https://github.com/looptender/looptender/issues/1103), seen twice).

What worked: the session opened in Claude desktop from the default folder; the
person worked there; the loop recorded what they decided. The next check used
the edited configuration without a supervisor restart.

## 1. Targets and their real limits

"Open in the app" means a person can see, and type into, the loop's own
headless session in the provider's app. It never means the app becomes the
loop's runner: Looptender keeps running turns with the provider's CLI.

| Target | How a session is opened | Real limit | Evidence |
| --- | --- | --- | --- |
| **Claude desktop** | `claude --desktop --resume <id>`, run from the session's working folder | Only sessions in the **default Claude folder** (`~/.claude`, `CLAUDE_CONFIG_DIR` unset). One config folder per app install; the app's own sign-in is separate from the CLI's login in that folder. | CLI reference documents `--desktop` with `--resume` ([code.claude.com, CLI reference](https://code.claude.com/docs/en/cli-reference)). Observed: a default-folder session opens (2026-12-12, 2026-12-13); a session under another folder does not, with the app signed in to either account (2026-12-12). Whether the app honours `CLAUDE_CONFIG_DIR` is **not documented**. |
| **Claude Code in a terminal** | `claude --resume <id>` with the route's own `CLAUDE_CONFIG_DIR` and folder | Any account folder. | Documented; observed. |
| **Codex app** | `codex://threads/<id>` | Only the **default Codex home** (`~/.codex`). A headless session is stored with `source=exec` and hidden from the app's list, but the link opens it. | Link observed working by the owner (2026-12-12). The link and a non-default `CODEX_HOME` are **not documented** in the app's docs. |
| **Codex in a terminal** | `codex resume <id>` (`--include-non-interactive` lists headless sessions) | Any `CODEX_HOME`. | Documented ([developer commands](https://learn.chatgpt.com/docs/developer-commands?surface=cli)). |
| **Antigravity** | CLI only, by conversation id | The app cannot open a CLI conversation. | Lane evidence 2026-12-12; **not verified from Antigravity's docs**. |
| **Grok Build** | CLI only, `--resume <id>` | The app cannot open a CLI session. | Lane evidence 2026-12-12; **not verified from xAI's docs**. |

Consequences for the move:

- **Claude Code to Claude desktop is a login move, not a provider move.** The
  route stays a headless Claude Code route; its login changes from an account
  folder to the default folder, which means the session must start again
  there (sessions live in the folder they were created in).
- **Claude Code to the Codex app is a provider move.** It is a handoff to a
  headless Codex route on the default Codex home, through the existing person
  move ([own_session mode](person-move.md#in-studio)), with the headless pieces
  of [#1053](transfer-to-headless.md). No session reset; the new route has its
  own session from its first turn.
- **A BB thread to a desktop app** is two moves: BB to headless (decided,
  slice 2 of #1053, needs the state-format install), then this one. A single
  review that chains them is a later slice.
- **The default folder is one login per device.** Several loops can be on
  it; they all draw on that account (section 6).

## 2. The missing primitives, as commands first

Each is a command a person runs from an ordinary terminal; Studio calls the
same core action. All are refused for a caller with `BB_THREAD_ID` or
`LOOPTENDER_SUPERVISED_LOOP` set, as other person-only commands are. That
check is cooperative ([operations](../operations.md)), and is stated as such.

### 2a. Change a route's account or login folder

```text
looptender route account -c FILE [--route ID] --account ENTRY_ID [--dry-run]
looptender route account -c FILE --undo
```

- **What it writes.** From one catalog entry, everything the hand edit did:
  the route's `account`, its login-folder variable (`CLAUDE_CONFIG_DIR`,
  `CODEX_HOME` or `GROK_HOME`: set to an `explicit_directory` entry's folder,
  removed for an `inherited` entry), and its `group`, which follows the entry
  as `init` and `fallbacks add` already derive it. Nothing else changes:
  permissions, tools, `PATH`, model, effort, lanes and caps stay.
- **Reviewed.** It prints the diff, the entry's label, and, for an
  `inherited` entry, "the default login of this device; every Claude Code
  session without its own folder uses it, BB threads included unless their
  project sets one". `--dry-run` stops there. Without it the command asks for
  `yes`, or takes `--expect DIGEST` (the digest the dry run printed) for a
  scripted run.
- **Validated.** The new file is validated with `validate` before it replaces
  the old one, atomically. The catalog entry must exist and be for the route's
  provider. An entry `validate` would reject is refused before anything is
  written.
- **Only when it is safe.** Refused while a turn runs on that route, while a
  check is running (exit 75), and while the loop is enabled and not paused.
  The move in section 3 is what does it on a running loop.
- **Refused for a declined route.** A refusal, policy block or account
  restriction on the current route, or a hold for one, refuses the change,
  as person move's `declined` row does. Changing the account is never a way
  around a provider's safeguards.
- **Undo.** The replaced bytes are kept as `route-account.undo.json` in the
  state directory (`0600`): the old file's digest, the new one's, and the old
  bytes. `--undo` restores them only if the file is still byte for byte what
  the command wrote; otherwise it refuses and names the backup.
- **Recorded.** A `route_account` event in `runs.jsonl`: route, old and new
  entry ids, who (`terminal` or `studio_person_local`). Never a folder path.
- **Sessions.** It does not reset the session. A headless session created
  under one login folder cannot be resumed under another, so the command says:
  "The saved session was made under the old login and cannot continue under
  the new one. Run `looptender session reset` before resuming, or use the
  move." Combined with the reset, that is section 3.

### 2b. The session reset inside a move

`session reset` exists and is unchanged. What is new is that the move runs it
inside a check (section 3), so no pause is needed and nothing races it: the
check already holds the tick lock, and reset already takes the turn lock and
refuses while a turn runs. The reset's `runs.jsonl` event records `by:
move` with the move's request id.

### 2c. Open in the app

```text
looptender session open -c FILE [--app desktop|terminal] [--claim DURATION]
```

It prints, and never runs:

- for Claude desktop: `cd <workdir> && env -u CLAUDE_CONFIG_DIR claude
  --desktop --resume <id>`;
- for the Codex app: `codex://threads/<id>`, and the terminal form;
- for the other providers: the terminal form with the route's own folder.

It refuses, with the reason, when no session is saved yet ("the first turn
after the move saves it when it ends"), when the route's login is not the
default folder for an app target, and for a BB thread target. With `--claim`
it also sets "I am in this session" (section 5) before printing. Studio shows
the same as a button that opens the link through the person's own browser or
copies the command. Looptender never starts an app, signs in, or copies a
login or session file.

### 2d. The daemon is addressed by its control channel

The script looked up the daemon in the process list. The move never does. A
daemon already serves a private, authenticated loopback endpoint
(`daemon-endpoint.json`, used by `status` and
[`daemon-shutdown`](../operations.md#shut-down-only-the-supervisor)). Two
additions:

- The daemon's answer gains `loginEnv`: the names, never the values, of the
  provider login-folder variables set in its own environment
  (`["CLAUDE_CONFIG_DIR"]`). The review refuses a move to the default folder
  when the daemon's environment would override the route's, which was the
  script's other process-list check.
- Since the move runs inside a check, the daemon checks its own environment
  again at that moment. A loop checked by ticks with no daemon gets the same
  check in the tick.

No process is found or signalled by command line, PID file or name.

## 3. The move as one reviewed action

### The control

Studio's **Move to…** gains "Open in Claude desktop (default login)" for a
headless Claude Code loop on another account folder, and "Open in the Codex
app" (a provider move, section 1). The review states the plan:

```text
Move "Example coordinator" to the default Claude login so Claude desktop can open it.
  Account     Example A (own folder) → default login: Example B (assigned by you; identity not verified)
  Waits for   no running turn, no running lane, an idle check (up to 6 h; nothing is interrupted)
  Then, in one check:
    1. starts a new conversation (session reset); the current one stays on disk, not resumable by the loop
    2. writes the route change below (backup kept; undo offered)
    3. queues your move note for the first turn of the new conversation
  Then        the next check wakes the loop in the new conversation; "Open in Claude desktop" appears when that turn ends
  Unchanged   holds, goal, send counts, lanes and caps, model, effort, permissions, ownership
  Shares      the default login with 3 other sessions on this device (2 BB threads, 1 loop)
  [diff]
  Move note   [prefilled, editable]
  [ ] First ask the loop to write its handoff (one wake, then the move waits for it to end)
```

Only a person in a local Studio session can confirm, with the same check as
every person move (`studioAccountWho(session).Caller` is `person`); remote
devices, agents, BB threads and supervised sessions are refused. The CLI form
is `looptender move --to-login ENTRY_ID -c FILE`, with the same review printed
and the same refusals.

### How it runs

Confirm writes a request and a grant, as person move does (`move-request.json`
with `kind: "login"`, the target entry, the expected configuration digest, the
reviewed route-change bytes and the move note's id). The **check** carries it
out, because only the check can see "idle" and act on it under one lock:

1. Each check reads the request. Stop wins: the request is dropped. A
   person's pause drops it too ("held"), as person move does.
2. **Not idle yet** (a turn running, a lane running or unknown, the check's
   decision is not wait, wake or nudge): the request stays waiting, nothing is
   interrupted, and Studio shows the reason ("waiting for 2 running lanes").
3. **The loop's own question.** If the loop has set `await-user` (the trial's
   stall), the request stays waiting and Studio shows the question with
   **Reply and resume…** and **Cancel the move**. It is never cleared by the
   move. Any other hold drops the request with its reason.
4. **Idle, no hold.** Under the tick lock, in this order: check the
   configuration's digest is still the reviewed one and the daemon's own
   environment (2d); reset the session (turn lock, as today); write the route
   change atomically with its backup; queue the move note as a reply bound to
   the new conversation; record `person_move` with outcome `moved_login`. The
   check then ends without waking, so the next check loads the new
   configuration.
5. **Any step fails.** Before the reset: nothing changed, request dropped with
   the reason. After the reset, before the write: the loop has a new, empty
   conversation on the old login; Studio says exactly that and offers to retry
   the route change or undo. A failure is never retried by itself.
6. **Expiry.** A request not carried out in 6 hours (question 4) is dropped
   as `expired`.

No pause, no resume, no wait loop in a script: the trial's hold-mid-move stall
cannot happen, because the move never pauses the loop.

### One owner at a time

The move does not change ownership. The loop keeps its owner and generation;
the daemon keeps running. A person typing in the desktop app is not an owner:
they are a person using the session, covered by section 5. One move request
waits at a time per loop, and a person move to another route already waiting
is replaced only by a new confirmed review that says so.

### Undo

**Undo move…** on the loop's page (and `looptender move --undo -c FILE`) is
the same action backwards: it waits for idle, resets the session again, and
restores the route from the backup if the file is still what the move wrote.
The pre-move conversation cannot be put back into the loop: reset is one-way.
Its id is kept in the move record, so a person can still open it in a
terminal under the old folder.

## 4. Context across the move

The new conversation starts cold. Conversation history does not carry, and
Looptender reads no transcript text, so it cannot summarise it.

| Carries | How |
| --- | --- |
| Cortex | The memory directory pointer in every full wake; the loop reads it first. |
| The loop's records | Same state directory: goal and revision, holds, send counts, lanes, runs, PR delivery. |
| Supervision context | Sent on the first turn after a reset, as today ([operations](../operations.md)). |
| One fixed line | Added to that context: "This is a new conversation. At TIME a person moved this loop to another login so it can be opened in an app. The previous conversation is not available here." No ids, no paths. |
| The person's move note | A [reply](studio-reply.md), delivered once with the first turn: their words, in the reply frame. Prefilled ("Continue from your work record; check what lanes are running before you start any"), editable, may be emptied. |
| The coordinator's own handoff | Optional first step in the review: a reply asking the loop to write its handoff to its work record now; the move waits for that turn to end. |

Does not carry: the conversation, tool approvals granted inside it, anything
the agent held only in context. The review says so in one line.

The note is queued after the reset, so it is bound to the conversation the
move starts. [Reply](studio-reply.md#6-races) binds a reply to the target and
owner generation, and a reset changes neither, so one addition is needed: the
move marks a reply written before it and still undelivered `not_sent_moved`,
as a handoff does, and Studio offers to send it to the new conversation.

## 5. A wake racing a person in the same session

The race ([#1103](https://github.com/looptender/looptender/issues/1103)): the
wake decision knows whether its own runner has a turn in flight, not whether
another process has the session open.

### Structured signals, per adapter

| Adapter | Signal that the session is open elsewhere | Status |
| --- | --- | --- |
| Claude Code | None documented. The CLI reference says resuming a running session opens it through `claude attach`, which suggests Claude Code knows a session's process is running; no lock, lease or way to ask is documented. Claude documents two processes writing one conversation as a hazard (desktop docs, SSH section). | **No signal.** Worth a question upstream. |
| Codex | The app-server has thread status (`thread/read` returned `notLoaded` for a headless session), but that is per app-server process; the desktop app runs its own. No documented way to ask whether another client has a thread loaded. | **No signal.** |
| Antigravity, Grok Build | No app view of CLI sessions; a terminal resume by id is the only way in. | No signal. |
| BB thread | BB reports the thread running when a person sends a turn; Looptender already waits on it. | Exists. |

A guess from file times or the process list is not a signal and is not used.

### "I am in this session"

This is the `session` kind of the one claim primitive in
[one owner at a time](one-owner-at-a-time.md). So the fallback is the only mechanism for now: a **claim** a person sets.

```text
looptender claim session -c FILE [--for 2h]
looptender claim session -c FILE --release
```

- While a claim stands, checks withhold every wake, nudge and reply for that
  target, recorded as withheld with reason `person_in_session`. It is **not a
  hold**: status and Studio show "Open elsewhere by a person until 15:40",
  nothing waits for a resume, and it never blocks stop or pause.
- It expires (default 2 hours, at most 12, question 6); Studio shows
  **Extend** and **I'm done**. On release or expiry the next check wakes as
  usual, and the supervision context is sent again because the control state
  changed.
- **Open in app** sets it in the same click, and waits for a running turn to
  end before showing the link ("a turn is running; reading is safe, typing
  races it").
- Lanes keep running; their finish waits for the next wake after the claim.
- Who may set it: a person, as for the other session controls. Releasing
  early is allowed from the session too (question 6).

## 6. Usage after the move

The loop's wakes, and its Looptender lanes on the same route, draw on the
account behind the target login:

- **Claude desktop:** the catalog's `inherited` Claude Code entry (the
  default folder). A move is refused if there is none, with "Add this
  device's default Claude login on Accounts first" (that step reads no
  credential). The label is the person's statement; the review shows "identity
  not verified" unless an account check matches.
- **Turns the person types in the app** draw on the **app's own sign-in**,
  which can be another account (observed 2026-12-12: the app opened a
  default-folder session while signed in to the other account). Which account
  a typed turn bills is **unverified**; Studio says "Turns you type in Claude
  desktop use the app's sign-in, which Looptender cannot see."
- **The router.** With subscription switching on, the default folder goes
  through the router, so a wake may land on another of the person's
  subscriptions of that provider; Studio shows the router's per-account
  readings as today.
- **Shared.** Every session on the default login shares its windows. The
  review counts them (loops and BB threads on the default folder, from
  records, never the process list).

Studio's loop page shows the route as "on *Example B* · default login" with the
account's windows and reserve, as for any route, and the Accounts page lists
the loop under that account. The account it left shows the loop under "moved
away at TIME" for a day.

## 7. Lane visibility after a move

Owner, 2026-12-13, working in a loop through Claude desktop: "hmmm should there
be nmore visibility into lanes tho? eg within claude desktop?". The session
told them its Looptender lanes are separate headless processes that do not
appear in the desktop sidebar and cannot be steered from it.

### What Studio shows today

From the source (`internal/nativelane`, `docs/studio-api.md`, Work page):

- **Shown.** Each Looptender lane's state (`running`, `settled`, `no_handoff`,
  `error`, `unknown`), outcome or error class, spawn and settle times
  (`lastAt`); on request its brief (digest only), its `report.md`, a bounded
  diff with branch, base, ahead/behind and dirty status, the cached PR
  delivery summary, and its route, model and account with quota windows.
- **Missing.** The lane's conversation. Studio has a per-lane event stream
  and reviewed actions (approve, deny, reply, queue, interrupt), but nothing
  writes a lane's `events.jsonl`, so the Transcript tab is always empty, no
  pending request ever appears, and reply, queue and interrupt were never
  delivered to a lane ([#1114](https://github.com/looptender/looptender/pull/1114)
  makes them refuse when no transcript is recorded). The lane's provider
  session id is not recorded anywhere either (the lane record has no field
  for it), so nothing can open a lane in an app or a terminal. Branch names are withheld from the snapshot. `pullRequests` reads
  `not_looked_up` in the work list until the cached delivery is joined.

### Opening a lane in the app

Lanes run headless on the loop's route, so after this move they are in the
same default folder as the coordinator, each in its own worktree.

- **Claude desktop.** `claude --desktop --resume <id>` from the lane's
  worktree should open it, by the same rule as the coordinator. The docs do
  not say whether the app lists sessions it did not start; the coordinator's
  session did not appear in the sidebar until opened. **Unverified for a
  lane.**
- **Codex app.** `codex://threads/<id>` for a lane on a Codex route
  ([#1105](https://github.com/looptender/looptender/pull/1105) runs Codex
  lanes for a Codex coordinator) in the default Codex home. Whether the app
  opens a lane's `exec` session by the link is **unverified**; the
  coordinator's opened (2026-12-12).
- **Running lane.** Typing into a running lane is the same race as #1103:
  the lane's runner and the person both write one conversation, and a lane
  has no wakes to withhold, only its single turn. Reading a **finished** lane
  is the safe case.
- **The one live check.** After a lane has settled on a default-folder route,
  the owner runs the printed `cd <lane worktree> && claude --desktop --resume
  <id>` and reports whether the app shows the lane's conversation.

### Recommendation

Studio is the place for lanes: it already shows state, report, diff and PR.
Its lane transcript and actions need a writer for `events.jsonl` before they
show or do anything (#1114). Add the lane's session id to
the lane record (captured from the runner's structured output) and an
**Open in app** link per lane, offered for settled lanes, and for running
lanes only as "read only; typing races the lane". Do not try to put lanes into
another app's sidebar: no provider documents a way for an outside program to
add to it, and doing so would mean writing into the app's own session store.
Question 9.

## 8. Where the loop runs now

Owner, 2026-12-13: "i think it should rename itself when it moves to claude
desktop or somethign like that", then "between providers". A coordinator named
"Example · Coordinator (headless Claude Code)" kept that name while the person
worked in it from Claude desktop, and they could not find it.

After any move (BB thread, headless, Claude desktop, the Codex app, another
provider) every surface should say where the loop runs now. Two shapes:

| | (a) Rewrite the display name on a move | (b) Keep the name, show the place as a label from state |
| --- | --- | --- |
| What changes | The move replaces the host part of the name: "(headless Claude Code)" becomes "(Claude desktop)". | The name stays the person's. A separate label, computed from the loop's state each time it is read, says where it runs: "BB thread · Codex", "Headless · Claude Code · default login", "Claude desktop · you, until 15:40". |
| Goes stale | Yes. A limit handoff, a switch-back or a session opened by hand changes the place without a move; each would need its own rename, and any missed one lies. | No. It is read from the target, its route and login, and the claim at the moment it is shown. |
| A name a person typed | Overwritten, or needs a parser to find the host part in free text. Breaks the [display-name contract](../operations.md#one-name-per-line-of-work): a pinned name is used as written. | Never touched. |
| Where it shows | Wherever the name shows. | Studio (beside the name, and as a filter), the menu (second line), `status` (`runs on:` line, `naming.place` in JSON), and the wake line ("Automatic looptender wake for loop Example, running headless on Claude Code: …"), so the agent also knows where it is. |

**Recommendation: (b).** It cannot go stale, it never overwrites what a person
chose, and it answers the owner's problem (finding the loop) wherever the name
is shown. The search and filter in Studio and the menu match the label as
well as the name, so "desktop" finds the loop.

### Names that already carry a host

Many names end in a bracketed host or provider, because shared rule 10 names
coordinators "<Project> · Coordinator (<provider>)". Looptender does not edit
them silently:

- Pinned and custom names are left as written.
- When a name ends in a bracketed qualifier that names a host or provider
  (the same recognition already used to trim
  [inherited automatic names](../operations.md#one-name-per-line-of-work)) and
  it disagrees with the label, Studio shows "Name says headless Claude Code;
  runs in Claude desktop" and offers **Remove "(headless Claude Code)" from
  the name**, a reviewed rename the person confirms. Nothing changes without
  that click.
- Automatic names that follow a BB title keep following it; a move away from
  BB keeps the trimmed name, as succession already does.
- The convention in shared rule 10 bakes the provider into every new name. A
  separate change to that rule (owner's word, through the Looptender
  coordinator) would drop it once the label ships. Question 10.

### Titles Looptender cannot or must not change

- **Claude desktop and the Codex app** title a session themselves, from its
  content. Looptender never writes a provider's session store, so it cannot
  rename them. What a Looptender session is titled there is not documented
  and was not checked. Finding the session goes through Studio's **Open in
  app**, not the app's sidebar.
- **A BB thread's title** belongs to BB and to whoever renames it. Looptender
  does not rename the thread it leaves (it never touches that conversation)
  and does not rename the new one; the brief tells the new thread to name
  itself by the project's convention, as today.
- **Antigravity and Grok Build** apps show no CLI sessions at all.

### The honest limit

A session a person opens in an app by hand (copying the command, or from the
app's own list) is invisible to Looptender: no provider tells it. Until the
[claim](#5-a-wake-racing-a-person-in-the-same-session) exists, the label can
only say "Headless · Claude Code · default login", never "Claude desktop".
With the claim, **Open in app** records which app, and the label says it while
the claim stands. A session opened by hand without a claim still shows as
headless, and still races wakes (#1103).

## 9. AGENTS.md

Read against every sentence of the Engineering section:

- "never ... installs or starts itself anywhere", "never signs in by itself,
  copies credentials": unchanged. Looptender prints a link or command; the
  person opens the app. The route change names a catalog entry the person
  added; no login is read or copied.
- "It uses only the routes, accounts and devices a person configured":
  unchanged; the move uses an existing catalog entry.
- "A refusal, a policy block or an account restriction ... never causes a
  move to another route, model or account": kept by the `declined` refusal in
  2a and 3.
- "Moving a loop between devices is an explicit transfer": not touched; this
  is one device.
- **Conversation creation.** A check that resets a session and then wakes
  the loop starts a new conversation on the loop's own route. Today that only
  follows a person's `session reset`; with the move, a check does the reset on
  a person's confirmed request. It is not a new conversation in the sense of
  the four cases (no new thread, lane, schedule or Ask turn; the same target),
  but it is the first time a check starts one deliberately. Proposed sentence,
  appended after "It never creates a conversation otherwise, ...":

  > A person's reset of a loop's own headless session, by `session reset` or
  > inside a move they confirmed in Studio, starts that loop's next turn in a
  > new conversation on the same route; it is not a further case.

  Question 8. The exact wording is shown again in the PR that edits AGENTS.md.

## 10. Slices

### Slice 1: "I am in this session" (#1103)

The claim (5), its decision input with table tests, status and `doctor`
lines, and `session open --claim` printing the open command. Testable with
stand-in headless agents: a claim withholds a wake, expiry and release resume
wakes, stop and pause still win. No state-format change (a new file beside
`control.json`). It is first because the race is live today on any loop a
person opens in an app.

### Slice 1b: where it runs

The derived place label (8) on `status`, `naming.place`, the wake line, the
menu and Studio, with the mismatch note and the reviewed rename. Independent
of the move; tested with fixture loops on each target kind. Can run beside
slice 1.

### Slice 2: `route account` and the daemon's `loginEnv`

The command (2a) with dry run, digest pin, validation, undo and the declined
refusal; the daemon answer field (2d). Stand-ins: fixture catalog with an
`inherited` and an `explicit_directory` entry, stand-in `claude` that records
its environment.

### Slice 3: the move in core, and the CLI

`move --to-login`: request, grant, the check's waiting and apply steps,
undo, the move note through `reply` (needs [#1102](https://github.com/looptender/looptender/pull/1102)),
the fixed context line. Stand-ins cover: busy lanes, a turn running, the loop
setting await-user while the move waits, a stop, a configuration changed
after review, a failure after reset.

### Slice 4: Studio

The review, waiting and outcome lines, **Open in app** with the claim, undo,
the usage lines. Screenshots before merge.

### Later

- Lane session ids and per-lane **Open in app** (7).
- Codex app as a target (needs headless Codex routes from #1053 slice 2).
- One review that chains BB to headless to desktop.
- A structured "open elsewhere" signal, if Claude or Codex documents one.

Each slice gets an independent review; the live trial of each is the owner's
step, and nothing here authorizes an install.

## Questions for the owner

**Decided 2026-12-13:** all ten as recommended: yes, check, wait, 6h, claim,
as proposed, on, add, studio, label. Slice 1 is the claim. Still open: the
AGENTS.md sentence in section 9 is approved in principle and its exact wording
is shown to the owner in the PR that edits AGENTS.md; the shared rule 10
change (dropping the provider from new coordinator names) is a separate change
that needs the owner's word once the label ships.


1. **Scope.** Build Claude desktop as the first app target, Codex app next,
   others only by terminal? Recommended: yes. Default: **yes**.
2. **Who carries out the move.** The check applies it at an idle moment, with
   no pause, rather than a script-like pause, reset, edit, resume? Recommended:
   the check. Default: **check**.
3. **The loop's own question mid-move.** Keep the move waiting and offer
   Reply and resume, rather than dropping it? Recommended: wait. Default:
   **wait**.
4. **How long a move waits for idle.** 6 hours, then expired. Default:
   **6h**.
5. **First slice.** Start with the claim for #1103, before the move itself?
   Recommended: yes, it protects people today. Default: **claim**.
6. **The claim.** Person sets it; default 2 hours, at most 12; the session
   itself may release it early but not set or extend it. Default: **as
   proposed**.
7. **Handoff first.** Offer "ask the loop to write its handoff first" in the
   review, off by default? Recommended: offered, on by default for
   coordinators. Default: **on**.
8. **AGENTS.md.** Add the sentence in section 9? Recommended: add, since a
   check now starts a new conversation on a person's request. Default:
   **add**.
9. **Lanes.** Studio as the place for lanes, with a per-lane Open in app link
   (settled lanes; running ones read only), and no attempt to put lanes into
   another app's sidebar? Recommended: yes. Default: **studio**.
10. **Where it runs.** Show the running place as a label derived from state
    on every surface, keep the person's name untouched, offer a reviewed
    rename where a bracketed host in the name disagrees, and change shared
    rule 10 to stop putting the provider in new names once the label ships?
    Recommended: yes, shape (b). Default: **label**.
