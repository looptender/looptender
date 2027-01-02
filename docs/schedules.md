# Owned schedules

**Alpha, since v0.5.0.** From v0.6.0: adding a schedule from Studio, command
schedules, the [check of a schedule's route](#when-a-route-is-refused), keeping
[billing variables](#billing-variables-in-the-executors-environment) out of its
session, and passing a Codex route's effort to its session. An owned schedule is a job Looptender fires itself, on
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

- `--route` names a route in the standard list. A route that is switched off,
  metered (an owned schedule has no spending limit), whose declared billing
  does not match its account folder (or the
  [default Claude Code login](#a-route-on-the-default-claude-code-login), if it
  names none), or whose account settings cannot be read is refused with the
  reason, and nothing is saved. The same check runs again when you enable, when
  you use `run-now` and before each run; see
  [when a route is refused](#when-a-route-is-refused).
- `--cron` takes five fields (minute hour day-of-month month day-of-week) and
  needs `--timezone`, an IANA name such as `Europe/Berlin` or `UTC`. A wall
  time skipped by a daylight-saving change does not fire that day; a time that
  occurs twice fires once.
- `--every 6h` fires at fixed intervals from `--anchor` (default: when you add
  it), unaffected by time zones.
- Fires are at least 15 minutes apart; a trigger that fires more often is
  refused.
- A single value with a step runs to the end of the field: `0 9/2 * * *` means
  9:00, 11:00 and so on to 23:00. `9/1` means every hour from 9:00 (up to
  v0.6.0 it meant 9:00 only). A schedule saved with a step of one that way does
  not run until you review it and enable it again; write `9` for 9:00 only.
- `--missed coalesce` (default) runs once for slots missed while the computer
  slept or no executor ran; `--missed skip` runs only a slot less than 10
  minutes late. Missed slots are recorded either way.
- `--timeout` (default 30m, at most 4h) ends an attempt that runs too long.

The revision covers the whole definition, including the prompt file's contents
and the route's provider, model, effort and account directory. If any of them
changes, the schedule stops running (`revision_changed`) until you enable it
again at its new revision. For a route that names no account folder, the folder
of the [default login](#a-route-on-the-default-claude-code-login) is not part of
the revision, so changing `CLAUDE_CONFIG_DIR` does not stop the schedule.

Enabling works whether or not an [executor](#run-the-executor) runs. When none
has made a pass in the last few minutes, `enable` says that the schedule will
not fire until one runs and names the command that starts one. If a run is
recorded as going, the executor may only be busy, and it says that instead.

### When a route is refused

From v0.6.0; v0.5.0 makes none of these checks. A schedule enabled in v0.5.0 on a
route that is refused here stays enabled after the upgrade, but runs nothing
until the route is usable.

If a schedule's route is switched off, becomes metered, leaves the route list
or cannot be read, the schedule starts no session on it. `enable` and `run-now`
are refused with the reason. An enabled schedule stays enabled, and each run
that falls due is recorded `skipped` with a reason such as `route_off` or
`route_metered`. Nothing moves to another route and there is nothing to
reconcile. `schedule list` and `schedule history` show the reason.

To fix it:

- **Switched off:** `looptender routes on ROUTE_ID`.
- **Metered:** a schedule cannot run on it. Add a new schedule on another route
  and disable this one, or point the route at a subscription login. A different
  account directory changes the revision, so enable the schedule again.
- **Account settings cannot be read:** correct `settings.json` in the route's
  account folder, or its permissions. If the folder is missing, restore it or
  correct the route.
- **The default login is paid or cannot be read:** see
  [below](#a-route-on-the-default-claude-code-login).
- **Anything else:** correct the route in the [standard route list](routes.md).

Once the route is usable the next slot runs; the skipped ones do not. If you
want the schedule to stay off, use `schedule disable`.

Looptender reads the `settings.json` in a Claude Code route's account folder to
tell whether the route is paid. When it cannot, no run starts, and the reason is
`route_billing_unreadable`, not the one for a metered route. A folder without a
`settings.json` is fine. A route list that cannot be read has its own reason,
`route_list_unreadable`.

#### A route on the default Claude Code login

A Claude Code route that names no account folder runs in the folder
`CLAUDE_CONFIG_DIR` names in the executor's environment, or in `~/.claude` when
that variable is not set. Looptender reads the `settings.json` there, by the
same rule and with the same two reasons, and reads no other folder:

- An API key, a key helper or a custom endpoint gives `route_billing_mismatch`.
  Remove it there, or use a route with its own subscription account folder.
  The address [subscription switching](accounts.md) writes there is accepted.
- A file that cannot be read, or a `CLAUDE_CONFIG_DIR` that is empty or not an
  absolute path, gives `route_billing_unreadable`.
- A folder that does not exist yet, or has no `settings.json`, is fine.

A terminal, Studio and the executor each use their own environment. If
`CLAUDE_CONFIG_DIR` differs between them, `enable` can accept a route that the
executor then refuses, or the reverse. The executor's check decides whether a
session starts.

A loop on such a route is not refused; `doctor`
[warns](diagnostics.md#the-default-claude-code-login) instead.

The check does not see a Console login that Claude Code stores itself, a
project's `.claude/settings.json` or managed settings. Declare such a login
`metered` on a route with its own account folder.

#### Billing variables in the executor's environment

From v0.6.0; v0.5.0 passes all of these variables on to the session.

A scheduled Claude Code session does not inherit `ANTHROPIC_API_KEY` or the
other [billing variables](diagnostics.md#billing-variables-a-headless-turn-would-inherit);
`ANTHROPIC_BASE_URL` is inherited and not checked. A scheduled Codex session does
not inherit `CODEX_API_KEY`, which Codex would use before the saved login. It
does inherit `OPENAI_API_KEY`: `codex exec` does not sign in with that variable
on its own, but a provider in Codex's `config.toml` can name it as its key.

Looptender reads neither `config.toml` nor Codex's login file for a schedule's
billing, so a Codex route is refused as metered only when it declares it.

Command schedules use no route and are not affected. The reason codes are in
[the design](design/owned-schedules.md#which-routes-a-schedule-may-use).

### Add one in Studio

**Add schedule** on Studio's Schedules page is in v0.6.0. In a
person's local Studio session that may make changes, you choose a route, a folder, a trigger and either type
the prompt or name a prompt file, then review and confirm. The schedule is
saved disabled, as from the terminal; enabling it is a separate review. Sessions
opened from a BB thread or a supervised session, read-only sessions and remote
devices cannot add one.

Studio refuses the same routes as the terminal. When no executor
has run recently it says so, because an enabled schedule then never runs; it
does not start one. A prompt you type is kept in a private file under
[Files](#files). The rules are in
[the design](design/owned-schedules.md#adding-from-studio).

## Run the executor

```sh
looptender schedule daemon   # evaluates about once a minute until stopped
looptender schedule tick     # one pass, for any scheduler you already run
```

One executor runs per state directory; a second one does nothing. Each
occurrence starts one fresh headless session of the route's provider
(`claude-code` or `codex`) in the working directory, with the route's model,
effort and account directory. A route that names no effort leaves it to that
account's own setting. Claude Code lets a `CLAUDE_CODE_EFFORT_LEVEL` variable in
the executor's environment override the route's effort
([its documentation](https://code.claude.com/docs/en/env-vars)); the same is true
of [a loop's routes](routes.md). One attempt runs at a time; nothing is retried. The agent runs in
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

Studio's **Schedules** page shows the same list: each schedule's state,
cadence, next and last run, caps and any hold. From a person's local Studio
session it enables or disables an agent schedule after a review; the review and
the result for enabling say the same about a missing executor as the terminal
does. A command schedule is enabled from the terminal.

## Command schedules

**From v0.6.0.** A command schedule runs one fixed Looptender command directly. It starts no
agent session and creates no conversation. The command comes from a closed
list that Looptender defines; this version has one, `cortex-audit-turns`, the
daily [Cortex turn audit](cortex-audit-turns.md) for one registered Cortex
project.

```sh
looptender schedule add --name "Example sweep" --command cortex-audit-turns \
  --slug example-project --cron "30 21 * * *" --timezone Europe/Berlin
looptender schedule show sch_0123456789ab
looptender schedule enable sch_0123456789ab --revision r0123456789abcdef
```

Each run starts, with no shell:

```text
looptender cortex audit turns --since 24h --slug example-project --max-cost-usd 0.5 --json
```

- **A person's step.** `add`, `enable`, `run-now` and `reconcile` of a command
  schedule are refused in a session that carries `BB_THREAD_ID`,
  `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`: BB threads and
  supervised sessions. `disable`, `list`, `show` and `history` always work.
  Studio lists a command schedule and can disable it; in this version it does
  not offer to enable one.
- **Run only by a person's executor.** A `schedule tick` or `schedule daemon`
  running in a session with one of those markers does not run a command
  schedule. It leaves a requested run requested and records nothing for a due
  slot, so nothing counts against the caps, and it prints that the schedule
  waits for an executor a person started. That executor runs the request at
  its next pass. A slot that came due meanwhile follows the missed-run policy
  when it gets there: with `coalesce` the latest due slot still runs, late;
  with `skip` a slot more than 10 minutes late is recorded `missed`. Agent
  schedules run under any executor, as before. A `schedule daemon` started in
  such a session still holds the executor lock while it runs, so a person's
  executor finds it busy: the command schedule is delayed until that daemon
  stops, but the daemon cannot run it.
- **Once a day, one per project.** The trigger is `--every 24h` or a cron
  with one minute and one hour (`30 21 * * *`). A project has at most one
  sweep schedule. The owned-schedule limits apply as for any schedule: one run
  at a time on the device, at least 15 minutes apart, at most 96 a day. A
  person's `run-now` is an extra run under the same spacing.
- **Timeout.** 30 minutes by default and at most.
- **Cost cap.** `--max-cost-usd` is 0.50 by default and at most 5.00. It is
  passed to the audit, which enforces it in code. A run that stops at the cap
  is recorded `succeeded` with the reason `stopped_at_cost_cap`: a partial day.
- **Outcome.** Read from the exit code and the audit's JSON summary only: exit
  0 with a summary is `succeeded`; anything else is `failed`. An executor that
  died or was stopped mid-run leaves it `unknown`, which holds the schedule
  until a person reconciles it. Nothing is retried.
- **What it writes.** Proposals only, under `.proposals/turn-audit/` in the
  project's memory directory, and its `runs.jsonl`. It never writes a note,
  `MEMORY.md`, the decisions record or a ledger; that limit is the audit's
  code, not a prompt.
- **What it reads, and on which login.** The environment of the executor
  that runs it, minus BB, Claude Code and supervisor session variables:
  Claude Code transcripts under `$CLAUDE_CONFIG_DIR/projects` and
  `~/.claude/projects`, and the model call on that login. Transcripts in
  other account directories are not read, because the fixed command passes no
  `--transcripts`. Run the executor with the login whose sessions you want
  swept.
- **What the revision covers.** The name, the command and its exact
  arguments, the slug, the project's memory directory as it resolves now
  (symbolic links followed), the cost cap, the trigger, the missed-run policy
  and the timeout. If the project is registered again elsewhere or its memory
  directory moves, the schedule stops (`revision_changed`) until you enable
  its new revision.

Disabling any schedule also cancels a run that was requested and has not
started: it is recorded `skipped` (`disabled`). Other schedules' requests are
untouched, and a run already going is not stopped. Studio offers disable only
for an enabled schedule, so a run requested on a disabled schedule is
cancelled from the command line with `looptender schedule disable`.

### What other programs on your account can still change

The refusal above reads environment markers. It is a cooperative check, not a
guard against a program running as you:

- a session that removes those markers is treated as a person;
- anything running as your user can edit `schedules.json` directly, including
  writing an enabled schedule with a matching revision;
- it can replace the `looptender` binary the executor starts, or put another
  `claude` earlier on the executor's `PATH`;
- it can start an executor without the markers. The login, the transcripts
  read and the `claude` that runs all come from the environment of whichever
  executor runs the schedule; the revision does not cover them;
- it can link more repositories to the project in the Cortex registry, which
  changes which sessions are read but not the revision;
- it writes the transcripts the audit reads.

What the code enforces is the closed command list, the fixed arguments, the
cost cap and the audit's proposals-only writes.

## Files

State is `schedules/schedules.json` (version 1) in the user state directory,
or in `LOOPTENDER_SCHEDULES_DIR` when set to an absolute path. It is separate
from every loop's `state.json`. History keeps the last 200 occurrences per
schedule: IDs, times, exit codes and reasons, never prompt text or output.

A prompt typed in Studio is stored as `prompts/<schedule id>.md` in the same
directory (file mode 0600, folder mode 0700). Looptender writes it once, when
you confirm, and does not change or delete it afterwards. Editing it changes
the schedule's revision, so the schedule stops until you enable it again. A
prompt file you name yourself stays where it is and is not copied.

A command schedule adds four optional fields to its entry (`job_kind`,
`command`, `slug`, `max_cost_usd`) and the reason codes `stopped_at_cost_cap`
and `disabled`. The file stays version 1. v0.5.0 reads it (checked, with the
build at `584a19f1`) but cannot resolve a command schedule, because it has
no working directory:
they run nothing for it, record its due slots `skipped`
(`revision_changed`) and refuse `run-now`. When such a build saves the file it
drops those four fields, so the schedule stays inert after you return to this
build too; disable it and add the sweep again.

## Not yet

No service registration for `schedule daemon`, no `status` line, no editing or
deleting a schedule, no retries or bounded catch-up, no import or adoption of
external schedules. On Linux a user unit you write yourself keeps the executor
running across a restart; [one that was tried in a virtual machine](smolvm-inside.md#schedules)
is in the smolvm guide.

For running one bounded **loop** check on a wake hint via `systemd` or `launchd`
without a resident `looptender daemon` (while keeping a periodic schedule as the
safety net), see [without a resident daemon](wake-hints.md#without-a-resident-daemon-e7).
