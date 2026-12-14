# Away mode

Status: unreleased. Quiet is the only level so far; it records that you are
away and builds a summary for when you come back. It changes nothing an agent
may do, and no agent is told. The levels that hand work over are in the
[design](design/away-mode.md) and come in later slices.

## Going away

```sh
looptender afk                      # until you are back (at most 24 hours)
looptender afk --for 3h
looptender afk --until 18:30        # the next 18:30, or an RFC 3339 time
looptender afk --scope loop:example-api --scope project:example-site
```

- **Scope.** By default the away state covers the project of the current
  directory: the repository you are in, matched against the first progress
  repository of each registered loop. Name others with `--scope
  project:NAME` or `--scope loop:NAME`. It never covers the whole device by
  default. A project is the repository itself (its resolved path), not its
  folder name: two repositories both called `example-app` are two projects.
  When a name matches more than one, `--scope project:NAME` is refused; run
  `afk` from inside the one you mean.
- **Ends.** `--for` and `--until` set the end; at Quiet it may be at most 72
  hours after you went away. With neither, the state ends when you come back,
  or after 24 hours, whichever is first.
- **A person's step.** `afk` is refused from an agent's session, a BB thread or
  a supervised loop (the same cooperative check as `looptender reply` and
  `claim session`), and on Windows. Running it again while away extends the
  same absence and keeps its id.
- **A start notice through BB push.** Starting or extending sends one push
  ("Away mode started (Quiet), until 18:30 · 2 loops") through each
  [BB push](configuration.md#bb-push-reporter-unreleased-source) channel of
  the loops in scope, whatever events the channel subscribes to. The push
  carries the level, the end time (with the day, as in "Tue 15 Dec 09:00",
  when the end falls on another day, and "until you're back, at most until"
  the ceiling when no end was set), a count of loops and the device name; no
  project or loop name and no away id leave the device. Other report channels
  (Slack, Discord, ntfy, Pushover, webhooks, Sessionpipe) and Telegram get
  nothing and do not count as a channel. The Grok bot joins once it has an
  integration. A push is reported as accepted by the channel, which does not
  prove it reached you.
- **Nobody told.** When no loop in scope has BB push, the start needs the
  Touch ID or password check ([presence helper](presence-helper.md)) and is
  refused where the helper is missing. When BB push is set up but no channel
  accepts the notice, `afk` says so, records it, and asks for the same check;
  if it is not confirmed, the absence ends at once as `unseen`.

## Coming back

```sh
looptender back
looptender back --json
```

`back` ends the away state at once and prints the summary. It ends the state
before it reads anything for the summary, and returns after 20 seconds with
the state ended if the summary cannot be read by then. Anyone may run it,
an agent included, because ending away mode lowers authority; an agent's end
is recorded as `agent_lowered`. A missed end time or ceiling ends the state
the next time any `afk`, `back` or `away` command reads it, recorded as
`end_time` or `ceiling` at the moment it passed. A record that cannot be read
or checked counts as ended.

## The summary

```sh
looptender away status [--json]
looptender away summary [--id aw-7f3c] [--json]
looptender away history [--json]
```

The summary covers the loops in scope from the start of the absence to its end
(or now, while away), and is built only from records. It never reads a
transcript, a wake, a reply, a hold note or a brief, and shows no error text:
failures carry their structured reason code only.

| Part | Source |
| --- | --- |
| Needs you | each loop's current hold in `control.json` (held after a refusal or an account restriction, listed first; stop, paused, question, waiting for you, an episode or brief hold), and local enrollment requests waiting |
| Checks, sends and failures | `runs.jsonl`: checks run, wakes and other sends that succeeded, and checks that failed, with their reason code; `max_sends` as the cap |
| Holds and controls | `runs.jsonl` control events, and checks that set a hold |
| Lanes | lane records started or settled in the window, with their state and outcome |
| Decided | Cortex journal entries with op `decision` in the window, by file and writer kind, from the Cortex memory of the scope's own project only |

"All clear" means nothing needs you, nothing failed and every record was
read. Lists are cut to their newest 50 rows.

Decisions come from the Cortex memory folder that Cortex itself registers for
the project's repository, never from a folder a loop's memory setting names.
The summary reads only plain folders and regular files there: a symbolic link
at any level, a FIFO, a device or a socket is listed under "Could not read"
instead of being followed or opened, and each file is read only up to its last
2 MiB.

Each journal file passes three checks, each for a case the others miss. The
`lstat` before opening keeps a FIFO, device or socket from being opened at
all, since opening one can block or have side effects. Opening with
`O_NOFOLLOW` (on Linux and macOS) refuses a link that appears between that
check and the open. Comparing the opened file with the checked one catches a
file swapped for another regular file in that gap. A summary that takes more
than 20 seconds is cancelled and left out, not left running.

## Studio

Studio's Away page and its "I'm back" button use the same steps through the
[Studio API](studio-api.md#away): going away is a person's step in their own
local Studio session, reviewed before it starts, with the same start notice and
presence rule; ending is open to any session. Studio draws only the levels the
core lists and does not enforce Quiet itself: the core refuses any other level.
A remote device cannot read or change away mode yet.

## Records

The away state lives in Looptender's user state folder under `away/`, in a
private directory: `state.json` holds the current or latest absence, and
`history.jsonl` keeps every version of every absence. Both are plain files
owned by your account, so every limit here binds cooperative callers only,
as with claims; the design explains why that is enough for Quiet and not
for the levels that hand work over.
