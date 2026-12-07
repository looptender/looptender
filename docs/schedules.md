# Owned schedules

**Unreleased, alpha.** An owned schedule is a job Looptender fires itself, on
macOS, Linux or Windows, without launchd, systemd timers, cron or any other
scheduler: a route from your [standard route list](routes.md), a prompt file
and a working directory, on a cron or interval trigger. The full contract is
in [the design](design/owned-schedules.md).

New schedules are saved **disabled**. Nothing runs until you enable one at the
revision you reviewed. Looptender never reads, imports, moves or disables a
schedule that another scheduler owns.

## Add and review

```sh
looptender schedule add --name "Example digest" --route example-large \
  --prompt-file /private/example/digest.md --workdir /private/example/repo \
  --cron "0 9 * * 1-5" --timezone Europe/Berlin
looptender schedule show sch_0123456789ab   # the route as resolved now, the prompt's size and SHA-256, the revision
looptender schedule enable sch_0123456789ab --revision r0123456789abcdef
```

- `--cron` takes five fields (minute hour day-of-month month day-of-week) and
  needs `--timezone`, an IANA name such as `Europe/Berlin` or `UTC`. A wall
  time skipped by a daylight-saving change does not fire that day; a time that
  occurs twice fires once.
- `--every 6h` fires at fixed intervals from `--anchor` (default: when you add
  it), unaffected by time zones.
- Fires are at least 15 minutes apart; a trigger that fires more often is
  refused.
- `--missed coalesce` (default) runs once for slots missed while the computer
  slept or no executor ran; `--missed skip` runs only a slot less than 10
  minutes late. Missed slots are recorded either way.
- `--timeout` (default 30m, at most 4h) ends an attempt that runs too long.

The revision covers the whole definition, including the prompt file's contents
and the route's provider, model, effort and account directory. If any of them
changes, the schedule stops running (`revision_changed`) until you enable it
again at its new revision.

## Run the executor

```sh
looptender schedule daemon   # evaluates about once a minute until stopped
looptender schedule tick     # one pass, for any scheduler you already run
```

One executor runs per state directory; a second one does nothing. Each
occurrence starts one fresh headless session of the route's provider
(`claude-code` or `codex`) in the working directory, with the route's account
directory. One attempt runs at a time; nothing is retried. The agent runs in
its own process group, so it can outlive an executor that died; on macOS and
Linux no schedule runs while such an agent is still alive, until it ends or you
reconcile its occurrence. Windows has no such check yet.

## Watch and act

```sh
looptender schedule list [--json]
looptender schedule history sch_0123456789ab [--limit 20] [--json]
looptender schedule run-now sch_0123456789ab --revision r0123456789abcdef [--key KEY]
looptender schedule disable sch_0123456789ab
looptender schedule reconcile sch_0123456789ab --occurrence OCC --outcome failed
```

- `list` shows each schedule's state, next fire, last occurrence, any hold and
  the command that clears it, and whether an executor has run recently.
- `run-now` queues one run for the executor's next pass; the same `--key`
  twice is one run while that run is still in history.
- `disable` stops future fires; a run already going continues.
- An executor that died or was stopped (a signal to `tick` or `daemon`)
  mid-run leaves its occurrence **unknown**, and a provider refusal or account
  restriction leaves it **held**. Either holds the
  schedule until you `reconcile` it with the outcome you found. Reconciling
  runs nothing.

Success means the provider's structured result reported a completed turn and
the process exited 0. It is not a judgement that the work was useful.

## Files

State is `schedules/schedules.json` (version 1) in the user state directory,
or in `LOOPTENDER_SCHEDULES_DIR` when set to an absolute path. It is separate
from every loop's `state.json`. History keeps the last 200 occurrences per
schedule: IDs, times, exit codes and reasons, never prompt text or output.

## Not yet

No service registration for `schedule daemon`, no panel card or `status` line,
no retries or bounded catch-up, no import or adoption of external schedules.
