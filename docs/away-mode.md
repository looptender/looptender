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
  default.
- **Ends.** `--for` and `--until` set the end; at Quiet it may be at most 72
  hours after you went away. With neither, the state ends when you come back,
  or after 24 hours, whichever is first.
- **A person's step.** `afk` is refused from an agent's session, a BB thread or
  a supervised loop (the same cooperative check as `looptender reply` and
  `claim session`), and on Windows. Running it again while away extends the
  same absence and keeps its id.
- **A notice on every channel.** Starting or extending sends one `away` event
  ("Away mode on · quiet · until 18:30 · project:example-app · aw-7f3c")
  through the report channel of every loop in scope, whatever events the
  channel subscribes to, and to the paired Telegram bot. Each is reported as
  accepted by the channel, which does not prove it reached you. When no loop
  in scope has a channel, the start needs the Touch ID or password check
  ([presence helper](presence-helper.md)), and is refused where the helper is
  missing.

## Coming back

```sh
looptender back
looptender back --json
```

`back` ends the away state at once and prints the summary. Anyone may run it,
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
| Needs you | each loop's current hold in `control.json` (stop, paused, question, waiting for you, an episode or brief hold), and local enrollment requests waiting |
| Checks, sends and failures | `runs.jsonl`: checks run, wakes and other sends that succeeded, and checks that failed, with their reason code; `max_sends` as the cap |
| Holds and controls | `runs.jsonl` control events, and checks that set a hold |
| Lanes | lane records started or settled in the window, with their state and outcome |
| Decided | Cortex journal entries with op `decision` in the window, by file and writer kind |

"All clear" means nothing needs you, nothing failed and every record was
read. Lists are cut to their newest 50 rows.

## Records

The away state lives in Looptender's user state folder under `away/`, in a
private directory: `state.json` holds the current or latest absence, and
`history.jsonl` keeps every version of every absence. Both are plain files
owned by your account, so every limit here binds cooperative callers only,
as with claims; the design explains why that is enough for Quiet and not
for the levels that hand work over.
