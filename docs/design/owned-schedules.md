# Owned schedules: contract for the first slice

Status: approved by the owner on 2026-12-07 (decisions 1-3 below). Slice 1
(store, commands and executor) implements it in unreleased source; see
[owned schedules](../schedules.md). [Command jobs](#command-jobs) are added
in unreleased source. Nothing is installed or enabled by it.

This is the concrete contract the
[unified scheduling track](orchestration-policy.md#unified-automation-management-and-scheduling-planned)
asks for before runtime work, for the **Looptender-owned** side only. A
Looptender-owned schedule is a job that Looptender itself fires, on any
operating system, without BB automations, launchd, systemd timers or cron.
Federated management of existing external schedules is a separate track; this
contract never reads, imports, moves, disables or adopts one.

## What a schedule is

A schedule is a person-created job definition:

| Field | Meaning |
| --- | --- |
| `id` | Stable identity, `sch_` plus 12 random hex characters. Never reused. |
| `name` | A label of at most 80 printable characters. Not an identity. |
| `route` | The `id` of a route in the person's [standard route list](../routes.md). The schedule never stores a model, an effort or an account directory of its own; the route list remains the one place those are configured. |
| `prompt_file` | Absolute path to a regular file of at most 256 KiB. Its SHA-256 is part of the revision. |
| `workdir` | Absolute path to an existing directory. The agent runs there. |
| `trigger` | Either `cron` (five fields) with a named IANA `timezone`, or `every` (a duration) with an `anchor` (a UTC instant). |
| `missed` | `coalesce` (default) or `skip`. See [missed runs](#missed-runs-after-sleep-or-downtime). |
| `timeout` | Wall-time limit for one attempt; default 30m, at most 4h. |
| `revision` | `r` plus the first 16 hex characters of a SHA-256 over the name, prompt file path, the prompt file's SHA-256, working directory, trigger, missed policy, timeout, and the route as resolved now (provider, model, effort, account directory). Not over `id` or the revision fields. |
| `enabled_revision` | The revision a person or coordinator enabled, or empty. |

The route must be a headless-capable provider the runner already supports
(`claude-code` or `codex` today). The schedule uses the route's `model`,
`effort` and `account_dir` exactly as the person configured them, and adds no
permission, safety or budget setting of its own.

## Commands

```text
looptender schedule add --name NAME --route ROUTE --prompt-file PATH --workdir DIR
                        (--cron "M H DOM MON DOW" --timezone Area/City | --every 6h [--anchor RFC3339])
                        [--missed coalesce|skip] [--timeout 30m] [--json]
looptender schedule add --name NAME --command cortex-audit-turns --slug SLUG [--max-cost-usd 0.50]
                        (--cron "M H * * *" --timezone Area/City | --every 24h) [--missed coalesce|skip] [--timeout 30m] [--json]
looptender schedule list [--json]
looptender schedule show ID [--json]
looptender schedule enable ID --revision REV
looptender schedule disable ID
looptender schedule run-now ID --revision REV [--key KEY]
looptender schedule history ID [--limit N] [--json]
looptender schedule reconcile ID --occurrence OCC --outcome succeeded|failed|abandoned
looptender schedule tick      # one evaluation pass, then exit
looptender schedule daemon    # evaluate about once a minute until stopped
```

- `add` validates everything, prints the revision, the route it resolved and
  the next three fire times in UTC and in the schedule's time zone, and saves the
  schedule **disabled**. There is no flag to create it enabled.
- `show` prints what the revision covers: the route's provider, model, effort
  and account directory as resolved now, and the prompt file's size and
  SHA-256.
- `enable` takes the revision the caller reviewed. It refuses when the current
  revision differs (the prompt file changed, for example), so enabling always
  binds what was shown. Enabling is a person's or coordinator's explicit action;
  nothing enables a schedule on its own. Enabling is allowed when no executor
  has run recently; the terminal's output and Studio's review and result then
  say that the schedule will not fire until one runs, and name the command a
  person runs. Nothing starts an executor.
- `disable` stops future fires. It does not cancel an attempt already running.
- `run-now` records one manual occurrence, `requested`, bound to the given
  revision; the executor runs it at its next pass, before scheduled work. The
  optional key makes it idempotent: the same key twice is one occurrence
  while that occurrence is still in history. It is refused while the schedule
  is held or already has a requested or running occurrence, waits while the
  15-minute spacing is not yet met, and works on a disabled schedule.
- `reconcile` is the only way to clear an unknown outcome (below).
- `tick` and `daemon` are the executor. `tick` lets any external scheduler that
  a person already runs drive owned schedules; `daemon` needs none. Registering
  `schedule daemon` with launchd, systemd or Windows services is a later,
  optional helper, as for the loop daemon.

### Which routes a schedule may use

One check decides, in a terminal, in Studio and in the executor. It reads the
standard route list and the settings of the account folder the session would
use at that moment. An agent
schedule's route is refused when it:

| Reason code | The route |
| --- | --- |
| `route_not_listed` | is not in the standard route list. |
| `route_list_unreadable` | cannot be read, because the list cannot. |
| `route_provider_unsupported` | is not a Claude Code or Codex route. |
| `route_off` | is switched off in that list. |
| `route_metered` | is metered: an owned schedule has no spending limit. |
| `route_billing_mismatch` | declares a billing basis that does not match its account folder, or the default Claude Code folder when it names none. |
| `route_billing_unreadable` | has an account folder, or a `settings.json` in it, that cannot be read, so Looptender cannot tell whether the route is paid. The same goes for the default Claude Code folder when it names none. |

The account folder is read for a Claude Code route that names one. A folder
with no `settings.json` is fine. When the folder or the file cannot be read,
the route is refused even though it declares a subscription, because an
unattended run with no spending limit must not start on a route that may be
paid. A route that is switched off or declares `metered` gives that reason
first. Loops keep their own rule, in which unreadable settings refuse nothing.
A command job has no route and is not checked.

A Claude Code route that names no account folder, including one that enters a BB
thread in a loop, runs headless on the default login. The session inherits the
executor's environment, so its folder is the one `CLAUDE_CONFIG_DIR` names there,
or `~/.claude` when the variable is not set. The check resolves the folder the
same way, in the process that makes the check, and reads its `settings.json` and
no other folder's. The executor's own check, just before the start, therefore
reads the folder the session gets; a terminal or Studio with another
`CLAUDE_CONFIG_DIR` can answer differently. An empty or relative value is
refused as unreadable, because the folder cannot be told. A folder that does not
exist yet is fine: it holds no settings. The refusal names the file and what to
remove, never a value from it. Only the owned-schedule check refuses: loops
and `validate` still do not read the default folder for billing, and `doctor`
uses the same check [to warn](../diagnostics.md#the-default-claude-code-login).
Codex's files are not read. Whatever the route, the executor starts the session
without the variables that bill it elsewhere, `CODEX_API_KEY` included; the names
are in `internal/billingenv`.

The check applies at every step that leads to a session:

- `add`, `enable` and `run-now` give the reason and change nothing. Studio
  checks at the review and again at confirm.
- The executor checks each occurrence, requested or due, when it admits it,
  just before the session would start. The session uses the route from that
  same read. A refused occurrence starts nothing and is recorded `skipped` with
  the reason code. It has no attempt, does not count toward the daily cap or
  the spacing, is never moved to another route and never runs later. A route
  that changes once a session has started does not stop that session.

**The schedule stays enabled.** A refusal is not a hold and needs no
`reconcile`: nothing ran, so there is no outcome to settle. Each slot that
falls due while the route is refused is recorded `skipped`. When a person makes
the route usable again, the next slot runs at the revision they enabled, if
nothing the revision covers has changed; refused slots are not run. Billing and
the off switch are not part of the revision. To stop a schedule for good, use
`schedule disable`, which works whatever the route.

While its route is refused, `schedule list` and `show` give the reason and what
to do, and show no next run. Studio gives the same sentence as the schedule's
problem.

## Adding from Studio

Studio can add an agent schedule. It is the same `add`: the same validation,
revision and store, saved **disabled**. Command jobs, editing, deleting and
importing are not offered there.

- **Whose step it is.** Only a person's own local Studio session that may make
  changes can read the choices, prepare or confirm. A read-only or
  controls-only session, a session opened from a BB thread or a supervised
  session, and a remote device are refused.
- **Review, then save.** Preparing writes nothing. It fixes the schedule's `id`
  and revision and shows the name, the route as resolved, the folder, the
  prompt, the trigger with its next three runs, the missed-run rule, the time
  limit and the caps. Confirming saves exactly that. If the route, the folder
  or the prompt file changed in between, nothing is saved and the person
  reviews again. A review lasts 10 minutes, longer than Studio's usual two,
  because a prompt takes time to read and confirming starts nothing.
- **Never enabled.** No request field or path creates an enabled schedule.
  Enabling is the existing separate review, at the revision then current.
- **Never twice.** The `id` is fixed at review and confirms run one at a time,
  so repeating a confirm finds the saved schedule and adds nothing.
- **Unclear saves.** If saving reports an error, Studio reads the store back.
  Absent means not saved. Present, or unreadable, is reported as unclear, with
  the `id` to look for; nothing is retried.
- **The same routes as the terminal.** Studio does not offer a route that
  `schedule add` [would refuse](#which-routes-a-schedule-may-use), and
  gives the reason.
- **No executor.** The choices, the review and the result all say when no
  executor has run recently, and name the command a person runs. Studio
  installs and starts nothing.

### Where a typed prompt is kept

A schedule always names a prompt file. A person may name an existing one, which
Looptender reads and does not copy, or type the prompt in Studio. Typed text is
written, byte for byte as reviewed, to a file of Looptender's own:

- **Where:** `schedules/prompts/<id>.md` in the user state directory, beside
  `schedules.json` (under `LOOPTENDER_SCHEDULES_DIR` when that is set). Never
  in a project.
- **Permissions:** the file is created with mode 0600 in a folder with mode
  0700. On Windows it has the permissions of the user's own state directory.
- **When:** only when the person confirms, before the schedule is saved. If the
  schedule is then not saved, the file is removed. If the save is unclear, it
  is kept. A crash between the two leaves an unused private file, which no
  schedule names and nothing runs.
- **Afterwards:** Looptender never rewrites, sends or logs it; each run gives
  it to the provider as the prompt, as with any prompt file. A person may edit
  it; that changes the revision, so the schedule stops until it is enabled
  again. It stays until a person deletes it: no command deletes a schedule in
  this version, and disabling one keeps its prompt.

The list on the Schedules page and the occurrence history still never carry
prompt text. The review returns typed text only to the session that typed it,
and for a named file only its size and SHA-256.

## Timing

**Cron.** Five fields, minute hour day-of-month month day-of-week, with `*`,
lists, ranges and `/step`; day-of-week 0–7 with 0 and 7 both Sunday; when both
day fields are restricted, either may match (the usual cron rule). No names,
no `@daily` shortcuts, no seconds field in slice 1. A time zone is required;
`Local` and abbreviations such as `PST` are refused, so a schedule never
depends on the device's zone.

Times are evaluated on the wall clock of the named zone:

- **DST gap.** A wall time that does not exist on that day (02:30 on a
  spring-forward night) does not fire that day. It is not moved.
- **DST overlap.** A wall time that occurs twice fires once, at its first
  instant.

**Interval.** `every` is at least 15 minutes. Fires are `anchor + k × every`
in absolute time, so time zones and DST do not move them. The anchor defaults
to the moment of `add`, rounded down to the minute.

**Spacing.** Any two consecutive fires must be at least 15 minutes apart. A
cron expression that fires more often is refused at `add`. A schedule fires at
most 96 times in any 24 hours.

## Occurrences and attempts

Each fire is an **occurrence** with a durable ID derived from what it is, not
from when it was observed:

- scheduled: `<id>@<slot>`, where the slot is the fire instant in UTC
  (`sch_0123456789ab@20261208T0900Z`);
- manual: `<id>@manual-<key>`; without `--key` the key is the UTC minute of
  the request plus 4 random hex characters.

Each attempt to execute an occurrence is `<occurrence>#<n>`. Slice 1 makes at
most one attempt per occurrence and never retries.

Because a slot's ID is its instant, a repeated trigger, a second `tick`, a
restart or a clock rolled back cannot fire the same slot twice: an occurrence
already recorded is never recorded again.

Occurrence states and what they mean:

| State | Meaning |
| --- | --- |
| `requested` | A `run-now` waiting for the executor's next pass. |
| `admitted` | Recorded durably (written and flushed) before anything is started. |
| `running` | The process started; its process ID is recorded. |
| `succeeded` | The process exited 0 and the provider's structured result reports a completed turn. Not evidence of useful work. |
| `failed` | Non-zero exit, a structured error, an unclassified result, or the timeout. |
| `held` | The provider refused or the account is restricted: the schedule holds for a person. Never moves to another route. |
| `unknown` | The executor was gone while the occurrence was `admitted` or `running`, or the executor was stopped (a signal to `tick` or `daemon`) and ended the agent mid-turn. |
| `missed` | A slot passed while the executor was not running and the policy did not fire it. |
| `skipped` | A slot was not fired: overlap, an unknown outcome or a hold outstanding, a [refused route](#which-routes-a-schedule-may-use), a revision mismatch, or the 15-minute spacing. The reason is recorded. Slots that pass while a schedule is disabled are not recorded. |
| `reconciled` | A person settled an `unknown` occurrence with `reconcile`; the stated outcome is kept beside the original state. |

History keeps the last 200 occurrences per schedule. Records hold IDs, times,
exit code, structured error class and a reason code; never prompt text or
agent output.

## Concurrency and overlap

- **One device, one executor.** `tick` and `daemon` take an exclusive file lock
  in the schedule state directory for the whole pass, including the run. A
  second executor finds the lock held and does nothing. That is also how an
  executor that died is detected: an occurrence still `admitted` or `running`
  while the lock is free becomes `unknown`.
- **One run at a time per device** in slice 1. Due work waits for the current
  run to finish and is then judged by the missed-run policy. The agent runs in
  its own process group, so it can outlive an executor that died. While an
  `unknown` occurrence's recorded process is still alive, no schedule admits
  any work; once it has ended, or a person reconciles the occurrence, admission
  resumes. On Windows slice 1 cannot check the process, so this guard does not
  apply there.
- **No overlap.** A slot that falls due while an earlier occurrence of the same
  schedule is running is recorded `skipped` (`overlap`), not queued.

## Missed runs after sleep or downtime

On every pass the executor compares the slots due since its last evaluation
with the current time. A slot is **on time** when it is less than 10 minutes
old.

- `coalesce` (default): the most recent due slot fires, even if late, and every
  earlier slot in the range is recorded `missed` with a pointer to the one that
  fired. One run, not a burst.
- `skip`: only an on-time slot fires; late slots are recorded `missed`.

At most 20 `missed` records are written per pass; beyond that a single record
carries the count. No bounded catch-up policy is offered in slice 1.

A newly enabled schedule starts from the moment it is enabled: slots before
that are never missed or fired.

## Unknown outcomes and holds

- An `unknown` occurrence **holds the schedule**: later slots are recorded
  `skipped` (`unknown_outcome`) until a person runs `reconcile`. Nothing is
  retried, replayed or run elsewhere. Reconciling records the outcome and
  releases the hold; it does not run anything.
- A `held` occurrence (refusal, account restriction) holds the schedule the
  same way, and is released by `reconcile`.
- If the current revision no longer matches `enabled_revision` (the prompt file
  changed, or the route's provider, model, effort or account directory did),
  due slots are recorded `skipped` (`revision_changed`) and nothing runs until the schedule is enabled again at
  its new revision.
- A failed or timed-out occurrence does not hold; the next slot runs.

## How the executor runs a job

For each due occurrence, in order:

1. Load the route list and [check the route](#which-routes-a-schedule-may-use).
   A refused route records `skipped` with the reason.
2. Recompute the revision and compare with `enabled_revision` (manual runs:
   with the revision passed to `run-now`).
3. Record the occurrence `admitted` and flush it to disk.
4. Start the provider's headless command through the runner's existing
   provider specification, in `workdir`, with the prompt on standard input or
   as a private file as that provider expects, and the route's account
   directory in the provider's own account variable. A fresh session each
   time; nothing is resumed.
5. Record `running` with the process ID, wait for exit or the timeout (then
   stop the process group), read the outcome from the exit code and the
   provider's structured result only, and record the final state.

Each run is a new headless agent session. This is the one new kind of
conversation this contract creates; see [decision 1](#decisions-approved-by-the-owner-2026-12-07).

## Command jobs

Added for slice 3 of [decisions reach Cortex](decisions-reach-cortex.md),
whose question 4 the owner answered "command" on 2026-12-13. A command job is
a schedule with `job_kind: command`. It runs one command from a closed list
that Looptender defines, directly, with no shell and no agent session, and
creates no conversation. The list has one entry, `cortex-audit-turns`.

| Field | Meaning |
| --- | --- |
| `job_kind` | `command`. Absent or `agent` is a schedule as above. |
| `command` | A name from the closed list. |
| `slug` | A registered Cortex project. |
| `max_cost_usd` | The audit's cost cap: default 0.50, above 0 and at most 5.00. |

A command job has no `route`, `prompt_file` or `workdir`; a definition that
carries them, or an agent schedule that carries a command field, does not
resolve. Its revision covers the name, the command and its exact arguments,
the slug, the project's memory directory resolved with symbolic links
followed, the cost cap, the trigger, the missed-run policy and the timeout.
An agent schedule's revision is computed exactly as before.

Rules that apply only to command jobs:

- The trigger fires once a day: `every 24h`, or a cron expression with one
  minute, one hour and `* * *`. A project has at most one sweep job. The
  timeout is at most 30 minutes.
- `add`, `enable`, `run-now` and `reconcile` are refused for a session
  carrying `BB_THREAD_ID`, `LOOPTENDER_SUPERVISED_LOOP` or
  `KEEPGOING_SUPERVISED_LOOP`, a cooperative check. `disable` never is.
  Studio does not offer `enable` for a command job in this slice.
- An executor (`tick` or `daemon`) running in a session with one of those
  markers leaves command jobs alone: a requested occurrence stays
  `requested`, a due slot is not recorded and the schedule's evaluation point
  does not move, so nothing is spent from the caps. The pass reports the
  schedule as waiting. The next executor without the markers admits the
  request and treats the slot under the missed-run policy. Agent schedules
  are unaffected.
- The executor starts its own binary (`os.Executable`) with
  `cortex audit turns --since 24h --slug SLUG --max-cost-usd N --json`, in the
  schedule state's `run` directory, with its own environment minus BB and
  Claude Code session variables and the supervisor markers
  `LOOPTENDER_SUPERVISED_LOOP` and `KEEPGOING_SUPERVISED_LOOP`. The timeout, process group and unknown-outcome
  handling are those of an agent run.
- Success is exit 0 with the audit's JSON summary. A summary reporting
  `stoppedAtCap` is recorded `succeeded` with the reason `stopped_at_cost_cap`.
  Anything else is `failed`; there is no `held` outcome, because the audit
  reports no provider refusal as a structured class.

Every schedule kind: `disable` also records a requested, not yet started
occurrence of that schedule `skipped` (`disabled`), so a disable wins over a
pending `run-now` at the next pass. Other schedules' requests are untouched.

## Where it lives

State is a separate versioned file, never a field in a loop's `state.json`:
`schedules/schedules.json` in the user state directory (`version: 1`),
written atomically with mode 0600, beside a lock file. An older build ignores
it. `LOOPTENDER_SCHEDULES_DIR` (absolute) moves it, for tests and portable
setups. Prompts typed in Studio are private files in `prompts/` beside it; see
[where a typed prompt is kept](#where-a-typed-prompt-is-kept).

## Status and the panel

- `schedule list` is the management view: per schedule, name, enabled versus
  enabled-at-revision, trigger and time zone, next fire with its basis, last
  occurrence and outcome, and any hold or unknown with the action that clears
  it. `--json` is the stable shape the panel reads.
- The executor writes a heartbeat (`last pass` time) to the same file, so a
  list can say "no executor has run for N minutes" instead of implying health.
- Slice 2 adds a Schedules card to the panel (from `schedule list --json`), a
  line in `looptender status` when any schedule is enabled, held or has no
  live executor, and an optional service helper for `schedule daemon`.

## What slice 1 does not do

No import, adoption or transfer of BB automations, launchd jobs or any other
external schedule; no BB thread creation; no lanes; no retries; no bounded
catch-up; no cross-device dispatch; no service registration; no panel card.
It installs nothing and enables nothing.

## Decisions (approved by the owner, 2026-12-07)

1. **A new kind of conversation.** AGENTS.md said Looptender creates a
   conversation in exactly one case (an opted-in handoff). An owned schedule
   starts a fresh headless agent session on every occurrence. Proposed: amend
   that rule to add owned schedules as a second case, under the same terms it
   already sets for anything that creates a conversation: opt-in (created
   disabled, explicit enable bound to a revision), capped (96 a day, one at a
   time per device), spaced (15 minutes) and holding on an unknown outcome.
   AGENTS.md carries that amendment.
2. **The job names a route, not a loop.** The roadmap's earlier scheduled-run
   items bind a run to an existing loop. This contract binds a job to a route
   from the standard route list plus a prompt file and a working directory, as
   the 2026-12-07 direction describes, and keeps the route list as the only
   place a model or account is chosen. Loop-bound runs stay a separate item.
3. **Defaults:** `coalesce` for missed runs, no overlap, 10-minute on-time
   window, 15-minute minimum spacing, 30-minute default timeout (4h maximum),
   200 occurrences of history.
