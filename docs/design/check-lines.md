# What did this loop do, and why: one line per check (design)

Status: **accepted on 2026-12-27, stage 1 built.** The owner accepted all five recommendations below. Stage 1 (`timeline --checks` and `--inputs`) was built in [#1584](https://github.com/looptender/looptender/pull/1584); stages 2 to 5 are not started. [Diagnostics](../diagnostics.md#one-line-per-check) describes the view as built. Source references are to `main` at 8fbfe32f, before stage 1.

## Questions for the owner

Decided on 2026-12-27: all five as recommended.

| # | Question | Decision, as recommended |
| --- | --- | --- |
| 1 | Which comes first: lines on the screen, or a folder to hand to someone? | **The lines.** `timeline --checks` prints one line per check from records Looptender already keeps. The folder (stage 4) is those same lines written to disk, so it cannot come first. |
| 2 | A new command, or a view of `timeline`? | **A view of `timeline`**, as the flag `--checks`. `timeline` already reads the right records without a lock and already has the time, kind and route filters. Roadmap item R7 says to extend it and not to add a second log. No second name for it. |
| 3 | Three facts about a check are not in the record `timeline` reads: what the connectivity check found, how many messages the check sent, and what rode along with them. May a later stage add them to `incidents.json` as schema 16? | **Yes, in one change, after v0.6.0 is tagged.** A v0.6.0 build refuses a schema 16 journal until `incidents.json` is moved aside, as with every earlier schema change. Stages 1 and 2 need no format change and are useful without it. |
| 4 | Who may run the view and write the folder? | **Anyone, an agent included**, like `timeline` and `build list` today: both only read. The folder is written only where the command line names a new, empty folder, and is refused inside a Git checkout or a loop's state directory. Nothing is sent anywhere; handing the folder over is a person's own act. |
| 5 | Should Studio show the lines? | **Yes, in the last stage, in a local session only**, on the loop's page, read when a person opens it. Not in a remote read, a snapshot or a cloud report. No new control. |

## Why

On 25 December 2026 a network cut was tested under a live loop. Each time someone asked why the loop had or had not acted, the answer took a hand-written script that gathered `runs.jsonl`, `status --json` snapshots, the `doctor` report and build labels, and a person had to send screenshots of the host's own retry notices. Twice a cause was given to the owner that the records later contradicted.

The repository already holds a hand-made version of the missing tool. `tools/networkcut` (`snapshot` and `judge`, test-only, in no release) reads `status --json` and `runs.jsonl` and keeps "only times, counts, true or false, and words from fixed lists" ([live check](../live-network-cut.md#judge-and-keep-the-evidence)). It exists because no released command prints that.

## What exists today

**Short answer: `timeline` already answers most of the question.** It is offline, read-only, takes no lock, reads no transcript, filters by time, kind and route, and its record of each check holds what was seen, what was done and the inputs the rule was given. This proposal adds a compact view of it, and later the three facts it lacks. It adds no new log.

| Source | What it holds | What it cannot answer |
| --- | --- | --- |
| [`status`](../operations.md#understanding-recorded-status) (`state.json`, `control.json`, the daemon) | The present: holds, the last check's state, action, reason and outcome, the next check, `network: down ... since` | Anything before the last check. It is a private report: it prints the control note and the configured thread |
| [`timeline`](../diagnostics.md#offline-incident-timeline) (`incidents.json`, `deliveries.json`, a projection of `control.json`) | History, at most 256 records and 512 KiB, in four retention tiers, with runs of identical checks folded. Per check: time, build, adapter, observation (state, error class, retry intent, source, code, HTTP status, exit code, queue and lane counts), action, outcome, cause, controls before and after, route before and after, counters, probes, and up to eight evaluations with their typed inputs | See [the gap](#the-gap) |
| [`doctor`](../diagnostics.md) | Setup and present health by check ID, including `network.check`, `supervisor.failed_checks` and build comparisons | History. It describes whether the loop can work, not what it did |
| `runs.jsonl` (`state.Event` in `internal/state/state.go`) | Every check, appended: `action`, `reason`, `state`, `target`, `outcome`, `error`, and `extra` with `warnings`, `probes`, `handoff`, `admission` and more; a `reply` event for each reply delivered | Nothing reads it back for a person (`looptender runs` shows the [run graph](../run-discovery.md), a different record). It is not shareable: it holds the loop name, the route alias, reason text and the raw text of a failed action's error |
| `tick --json` (`Result` in `internal/supervise`) | The fullest account of one check: `network`, `networkDownFor`, `replies`, `childErrorNote`, `loopMessages`, `hostSession`, `warnings` | Only at the moment it runs. It goes to the scheduler's output, which a background daemon does not keep |
| [`build list`](../operations.md#list-the-builds-in-use) | The build behind each loop's last check | History; each incident record carries its own build label |
| [Sidecars](../diagnostics.md#private-diagnostic-sidecars-and-privacy-bounds) (`error-evidence.json`, `activity-rollup.json`, `probe-history.json`) | The last errored check's evidence; counts per day; recent probes | Which check did what |
| Studio [loop diagnostics](../studio-api.md#loop-diagnostics) | Usage and pull request readings for one loop | Checks |

### The gap

Read from the source, `timeline` falls short in five ways.

1. **No line per check.** `describeIncident` in `cmd/looptender/timeline.go` writes each check as one long sentence, and the default view is the newest 40 events of every kind. Reading thirty checks across an outage means reading thirty paragraphs.
2. **The rule is mostly not printed.** Each evaluation's stage and cause are in `--json`. The text names decision inputs only for a limit wait and for an awaiting-user hold.
3. **Common causes are recorded as `other`.** `incident.Cause` in `internal/incident/record.go` turns the engine's reason into a fixed word and has no word for several: `error: <class>` (every error re-prompt), `auth error`, `error persisted after re-prompts`, `target gone`, `a more preferred route may be available`, a due route probe and the spending ceiling. The action and the observation are still recorded, so the check can be read, but the cause column says `other`.
4. **Three facts are only in `runs.jsonl` and the tick line.** What the connectivity check found (`network`: down, set aside, restored; the record has only the cause `network_down` on a check that waited). How many messages the check sent (`action` is one word; a recovery after an outage can be a turn retry, a lane notice and lane retries). What rode along: a person's reply, a lane-error notice, loop messages.
5. **Nothing can be handed over.** `incidents.json` leaves out names and text by design, but copying a state directory also copies `control.json` (the note, owner and thread IDs) and `runs.jsonl`. So people sent screenshots.

Two things stay out of reach whatever is built. Looptender records the host's retry intent only as it reads it at a check (`observation.retry`, `turnRetry`); what BB decided between two checks is BB's record. And a check that never ran leaves no line: the view can show the silence between two lines and the daemon's start and stop records, not the reason for it.

## The smallest useful thing

Two candidates were compared.

| | (a) Lines on the screen | (b) A folder to hand over |
| --- | --- | --- |
| What it is | `timeline --checks`: one line per check for one loop and a time range | The same lines and their JSON, written to a private folder |
| Needs | A second rendering of records `timeline` already loads | (a), a field list, a check of the folder, and rules for where it may be written |
| Answers "why did it not act at 09:20?" | Yes, in the terminal where the question is asked | Only after someone opens the folder |
| Risk | None beyond `timeline`'s own: it reads the same files | A file that leaves the device; it must be provably free of names and text |

**Recommendation: (a) first.** It is the smaller change, it answers the question that was asked on 25 December, and (b) is only (a) written to disk.

### The view

```sh
looptender timeline -c /private/example-loop/looptender.yaml --checks \
  --since 2030-01-02T09:00:00Z --until 2030-01-02T10:10:00Z
```

```text
orchard-notes · release prep on laptop
checks 2030-01-02T09:00:00Z to 2030-01-02T10:10:00Z; 6 lines, 1 folded check; history complete for this range

time                  saw                        did       sent                               rule
2030-01-02T09:00:04Z  active                     none      nothing                            normal / active
2030-01-02T09:10:04Z  error network, no retry    none      nothing                            network_down / network_down
2030-01-02T09:30:05Z  error network, no retry    none      nothing                            network_down / network_down
                      + 1 identical check at 09:20:04Z, folded in the record
2030-01-02T09:40:04Z  error network, no retry    reprompt  turn retry: retried; 2 lanes retried  normal / other
2030-01-02T09:50:04Z  active                     none      nothing                            normal / active
2030-01-02T10:00:04Z  idle                       wake      wake, 412 bytes of context         normal / idle

not shown: what the connectivity check found, how many messages each check sent, replies delivered (not in this record)
```

- **time** is when the check started, by the device's clock.
- **saw** is the observation as recorded: availability, state, error class and retry intent, and lane counts when there are any. A held check reads `not observed (paused)`; a failed read reads `unavailable`.
- **did** is the final action and, when it is not `succeeded`, the outcome: `reprompt (failed)`, `wake (dry run)`.
- **sent** is built only from typed fields: the action when it is a send, `turnRetry`, the lane-recovery counts, `contextBytes`, and a report's delivery outcome. An action is the supervisor's record of what it asked for, not proof that a message arrived, as `timeline` says today.
- **rule** is the stage and cause of the last evaluation in the check, with a second pair when a failed handoff or switch-back was evaluated again. `--inputs` adds the recorded inputs on a following line, for example `reprompts 1/3, backoff 5m, since last 12m`. When the engine was not called the column says why: `held before the engine`, or `not recorded` for a record from before schema 3.
- A control save, a retarget, a daemon start or stop and a refused check each get a line in the same columns, so a `pause` appears between the checks it separates.
- The line under the heading says whether the range reaches pruned history, using `filter.reachesPrunedHistory`. The last line names what this record cannot show, so a missing fact is never read as "nothing happened".

`--checks --json` adds `checkLines` to the report (timeline JSON schema 11): one object per line with `at`, `source`, `sequence`, `build`, `saw`, `did`, `sent`, `rule`, `controls`, `route`, `counters` and `folded`. `--kind`, `--target`, `--since`, `--until`, `--limit` and `--state-dir` work as they do today.

## Rules it keeps

| Rule | How |
| --- | --- |
| It never reads transcript text | It reads `incidents.json`, `deliveries.json` and the existing bounded projection of `control.json`, through the loaders `timeline` uses. Those records are written from structured sources only |
| No prompt, reply, task text, credential, token or account secret | None of those is in the records it reads. It never opens `runs.jsonl`, `state.json`, `health.json`, `goal.json`, the reply store, a session file, the configuration's task or an account folder |
| It sends nothing anywhere | No request, no subprocess, no daemon query, as `timeline` today. `-c` only locates the state directory |
| Read-only towards the loop; no lock that delays a check | It takes no lock and writes nothing in the state directory. The writers replace each file atomically, so a read gets a whole old or new file. The stage 3 fields are written in the incident append a check already makes, after the check's own work, under `incident.lock` only |
| It decides nothing | Nothing reads the view back. No line authorizes a resume, a send or a replay |

### Fields

**Included**, all from the incident and delivery records:

| Field | Values |
| --- | --- |
| Times | Check start, control save, delivery update, folded span |
| Build | A label of a recognized shape, else `unavailable` |
| Adapter | A fixed list |
| Observation | Availability, state, error class, retry intent, source, category, provider code (allowlisted tokens), HTTP status, exit code, queue, background and lane counts, awaiting-input and gone flags |
| Action, outcome, cause | Fixed lists |
| Rule | Stage, proposed action, cause, and the typed inputs: flags, counts, thresholds and durations |
| Controls before and after | Five flags |
| Control saves | Operation, caller role (`owner_thread`, `terminal` and so on), whether the owner changed |
| Routes | `primary`, or the first eight characters of a hashed alias |
| Counters | Nudges, re-prompts, lane-recovery counts, context bytes |
| Probes | Tier, pass or fail, error class |
| Deliveries | Event label, outcome, attempt count, HTTP status |
| Loop name and device | In the terminal only, with `-c`, as `timeline` prints them today |

**Left out:** reason text, error text and warnings; the task, prompt, goal and wake text; a person's reply and its ID; the control note; owner, thread, session, run and lane IDs; route aliases, models, accounts and quota groups; paths, environment values, webhook addresses and signing IDs; question IDs; everything in `runs.jsonl`.

**In the folder (stage 4), stricter:** no loop name, no device name, and each route is `primary` or `route 2`, `route 3` in order of appearance, because a hash of a guessable alias can be guessed back. Every string value is a time, a number, a build label or a word from a fixed list.

### How a person checks before sharing

- **The screen.** What `--checks` prints is the whole of it. There is no hidden field: the JSON holds the same values with their names.
- **The folder.** It holds three files: `checks.txt`, `checks.json` and `MANIFEST.txt`, which lists each file's size and SHA-256 and every field name used. `looptender timeline --verify-export <folder>` reads the folder again offline and fails on any file not in the manifest, any digest that differs and any string that is not a time, a number, a build label or a listed word. It prints what the folder still tells a reader: when the loop worked, how often it was held, how many lanes and routes it had, and which build ran.
- **A table test** holds the folder to the same rule from the other side: a journal seeded with marker strings in every text position produces a folder with none of them.

## Studio, in the last stage

The loop's page gains a **Checks** list under the last decision: the same lines from the same function, newest first. It is read when a person opens the list, in a local session, read-only sessions included. It is not part of the snapshot, the event stream, a remote read or a cloud report. A line opens to show its recorded inputs. One button, **Save a folder to share**, runs the stage 4 export into a folder the person picks and shows the `--verify-export` result. No control is added and nothing is sent.

## Staged plan

Nothing here merges before the v0.6.0 tag.

| Stage | Change | Format change |
| --- | --- | --- |
| 1 | `timeline --checks` and `--inputs`; `checkLines` in timeline JSON schema 11 | None in any stored record |
| 2 | Named causes for the reasons recorded as `other` today (error re-prompt by class, auth hold, spent re-prompts, target gone, switch-back due, probe due, spending ceiling), each from a typed field of the decision, not from its text | None: an older build reads an unknown cause as `unavailable` |
| 3 | Incident schema 16: `network` (`not_checked`, `up`, `down`, `set_aside`, `restored`), `sends` (a count), `carried` (reply count, lane-error notice, loop-message count). The view's last line shrinks | Yes. Upgrade and rollback notes as for schema 14 and 15 |
| 4 | `timeline --checks --export <new folder>` and `--verify-export` | None |
| 5 | Studio's Checks list and the save button | None |

### The first pull request's table tests

All offline, with fictional journals, in `cmd/looptender`.

| Test | Rows |
| --- | --- |
| `TestCheckLineColumns` | One incident record in, the four columns out: active and nothing done; idle and woken with context bytes; a network wait; a re-prompt with `turnRetry` `retried`, `queued` and `refused`; lane counts; an awaiting-user hold with its inputs; a handoff showing both routes; a failed switch-back with two evaluations; a held check; an unavailable observation; a dry run; a failed outcome; cause `other`; a record with decisions `unavailable`; a limit wait with its reset interval |
| `TestCheckLineOtherKinds` | A control save with each caller role, a retarget, a route-list change, a manual probe, daemon start and stop, a refused check, a delivery |
| `TestCheckLinesFolded` | A run's first and latest records with a folded count and span; a folded run whose first record was pruned; a clock that went backwards |
| `TestCheckLinesFiltersAndGaps` | `--since`, `--until`, `--target`, `--kind`, `--limit`; a range that reaches pruned history; an empty range; an unreadable journal with exit 1; `--state-dir` with no configuration and no loop name |
| `TestCheckLinesReadOnlyAndPrivate` | A state directory whose `runs.jsonl`, `control.json` note, owner IDs and task file hold marker strings: none appears in text or JSON; every file's bytes and modification time are unchanged; no lock file is created; the command runs while another process holds `tick.lock` and `incident.lock` |
| `TestCheckLinesJSONStringsAreListed` | Every string in `checkLines` is a time, a build label, a route label or a word from the fixed lists, for a journal seeded with unknown values in every enum position |
| `TestCheckLinesJourney` | The existing BB, process, Claude Code and Codex incident journeys, read back through `--checks` from a copy of `incidents.json` alone |

Each test is shown to fail without the change. Stage 1 also updates [diagnostics](../diagnostics.md#offline-incident-timeline) and the roadmap's R7 entry. The README names no `timeline` command today, so it needs no change.

## What this is not

- Not a second log, and not a reader of `runs.jsonl`.
- Not a diagnosis. It prints what was recorded and names what was not; it never says why the network failed or whether work got done.
- Not a support channel. Nothing uploads, and no folder is written unless the command line names one.
- Not a way to act. It clears no hold and resends nothing.
