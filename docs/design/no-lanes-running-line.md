# Tell a coordinator when it has no lanes running

Status: **accepted 2026-12-27, as recommended on all eight questions. [Stage 1](#stage-1-the-line-one-pull-request-in-core) is built ([#1586](https://github.com/looptender/looptender/pull/1586)), fixture-tested only;** stages 2 to 4 are not built. In its wake, a coordinator is told when it has no lanes running. This page settles what Looptender can say from structured state, and when. [What is built](../operations.md#no-lanes-running) is described in operations.

## Questions for the owner

The owner answered "as recommended" to all eight on 2026-12-27.

1. **A line in wakes Looptender sends anyway, and no new wake.** Recommended: yes. The line is added to an ordinary wake. It never causes a wake or a send, so it costs no send from `max_sends` and cannot wake a coordinator that is correctly waiting.
2. **Who gets it: loops with `progress.lane_slots`.** Recommended: yes. That key is already the person's statement of how many lanes a loop is expected to keep busy ([decided 2026-12-22](idle-with-ready-work.md#decided-2026-12-22)), and **New coordinator** in Studio already writes it when lanes are on. No new key. An existing coordinator gets the line when a person adds the key to its configuration; that step stays the owner's, per loop.
3. **"Work ready" is not claimed. The line states facts and says `ready=unknown`.** Recommended: yes for the first pull request. Looptender has no structured source for ready work today ([the sources compared](#work-ready-to-hand-out)). When [project goal next items](project-goal.md) exist, a later stage replaces `unknown` with their count. Not recommended: counting Cortex obligations, or a new count the coordinator keeps by hand.
4. **Quiet for 30 minutes after the last lane stopped working.** Recommended: 30 minutes, fixed in the first pull request. A coordinator that is reviewing what a lane just delivered is at zero for a good reason.
5. **The tag line is followed by one fixed sentence.** Recommended: yes. A bare tag depends on a wake policy paragraph, and a loop with its own prompt text does not have that paragraph. The sentence is composed by code and never varies.
6. **Not on stall nudges, error re-prompts or handoff briefs in the first pull request.** Recommended: ordinary wakes only. A coordinator that works serially ends a turn between items, and gets an ordinary wake there.
7. **Record lane counts at every check, to measure the effect.** Recommended: yes. Two numbers in each check's event, for every loop, with or without the key ([measurement](#how-to-tell-whether-it-works)). To get a comparison, add `lane_slots` to one or two coordinators first and to the others a week later.
8. **The AGENTS.md sentence.** Recommended: approve [the wording below](#the-rule-in-agentsmd) in principle. The pull request that builds the line shows it again.

## The gap

The coordinator **Orchard · Coordinator** on **cedar** has six separate, already authorized items. It does the first one itself, ends its turn, is woken, does the second one itself, and so on for two days. No lane runs. Each wake carries the delegation paragraphs of the wake policy. They did not change what it did.

The [free lane slots notice](../operations.md#free-lane-slots) does not cover this. It needs at least one lane working (`laneSlotsWake` in `internal/decide/laneslots.go` requires `ActiveChildren > 0`), and [its design](idle-with-ready-work.md) says: "With no lane working, the ordinary idle wake applies as it does today." The ordinary wake says nothing about lanes in numbers.

## What exists today

### The wake text

The standing wake policy is in `internal/prompt/policy_versions.go` (`policyHeads`); `CurrentWakeText` in `internal/prompt/policy.go` gives a loop that follows the policy the newest version. Three paragraphs concern delegation:

- **"At the start of substantial work…"** Assign bounded work to lanes instead of working serially; when busy, open a lane straight away for a separate, already authorized item; hold back for overlap, a person's decision or your own pending review; work that waits only for CI, a runner or a merge queue is no reason to hold back; do not manufacture parallel work.
- **"Keep each lane to one pull request or bounded task…"** One blocking wait per lane; a coordinator never polls.
- **"After a phase finishes or a lane reports completion…"** Verify, reassess, and take one concrete next action.

`reconcileChildrenParagraph` in the same file covers lanes that exist. All of it is prose, the same in every wake, and none of it reflects the loop's state at that check.

### What Looptender knows about a loop's lanes

| Source | What it holds | Code |
| --- | --- | --- |
| BB child threads | Each direct child's execution state (`active`, `idle`, `error`, `pending`, `starting`, `stopping`), whether an interaction is pending, and whether the list is complete. A child counts as working when it is `active`, or `idle` with background work counted and a turn that ended within the last hour (`BackgroundWorkWindow`). | `childWork` in `internal/adapter/bb/children.go`, filling `Observation.ActiveChildren`, `ActiveChildIDs`, `ChildrenUnverified`, `AwaitingChildren`, `ErroredChildren` and `DirectChildren` (`internal/decide/decide.go`, `internal/decide/assignment.go`) |
| Looptender lanes | `lanes.json`: `enabled`, `maxActive`, `maxPerDay`, and for each lane its state (`unknown`, `running`, `settled`, `no_handoff`, `error`), `spawnedAt` and `settledAt`. Requests waiting to start are counted from the loop's request folder. | `internal/nativelane` (`File`, `Lane`, `Settle`, `PendingCount`, `SpawnedSince`); `observeNativeLanes` in `internal/supervise/nativelanes.go` adds running lanes and waiting requests to `ActiveChildren` |
| Lane inventory | A read-only listing of a BB loop's lanes with their worktrees, pull requests and disk use, for a person. | `lanes inventory` in `cmd/looptender/lanes.go`; [lane disk](../lane-disk.md) |
| Lane progress | With `progress.lanes`: the last verified lane list as hashed keys and states, and the newest lane start or finish. | `lane-progress.json`; [lane progress](lane-progress.md) |
| Free lane slots | With `progress.lane_slots`: a digest of the working lanes the last notice was about. | `lane-slots.json`; `internal/supervise/laneslots.go`, `internal/state/laneslots.go` |
| Check history | `incidents.json` keeps `activeChildren`, `awaitingChildren`, `childrenUnverified` and `erroredChildren` for each recorded check, in a rolling file of at most 256 records. `runs.jsonl` keeps every check's action, reason and state, and no lane count. | `internal/incident/record.go`; `state.Event` in `internal/state/state.go` |

Looptender does not know about work that has no lane yet.

### Earlier proposals

- **Free lane slots** (`progress.lane_slots`, `init --lane-slots`), built in v0.6.0: one notice, as its own send, to an idle coordinator with at least one lane working and fewer than the number set. See [the design](idle-with-ready-work.md).
- **Lane progress** (`progress.lanes`, `progress.lane_extensions`), built in v0.5.0: lane activity may extend the no-progress timeout. It tells the coordinator nothing.
- **Wake for independent work** (`assignment_coordination`): wakes an idle coordinator beside a healthy lane when a declared assignment is ready. Each ready item must already belong to a lane. See [assignments](../assignments.md#opt-in-coordinator-wake-for-independent-work).
- **Idle spacing and idle hold** (`progress.idle_spacing`): space or hold idle wakes that changed nothing. They concern how often a wake is sent, not what it says.
- **Project goal next items**: approved on 2026-12-15, not built. Items have the states `ready` and `waiting_person`. See [one goal for a project](project-goal.md).
- **"Find inefficiencies"** in the [roadmap](../roadmap.md): planned, covering "idle configured capacity with authorized backlog". This line is a first part of it.

## The signal

Everything comes from the check that sends the wake. Nothing is read from a transcript, a message, a handoff file or a pull request.

### Which lanes count as working

| Lane | Counts as working | Counts as not working | Keeps the line silent |
| --- | --- | --- | --- |
| BB child thread | `active`; `idle` with background work counted and a turn that ended within the last hour | `idle` otherwise; `error` | `pending`, `starting`, `stopping`; a state this build does not know; a pending interaction; a disputed or unreadable child; an incomplete list |
| Looptender lane | `running`; a request waiting to start | `settled`, `no_handoff`, `error` | `unknown` (a start whose outcome is not known); `lanes.json` or the request folder unreadable |

These are the rules `childWork`, `observeNativeLanes` and `LanesSettledOrWorking` already apply. The line adds no new reading of a lane. The count is `ActiveChildren` of that check, and it is used only when `ChildrenUnverified` is false and `LanesSettledOrWorking` holds.

A lane in error counts as not working. [Its own notice](../operations.md#lanes-in-error) is added to the same wake, as it is today.

### Stale data

- **No cached count.** The line is composed from the observation of the check that sends the wake. If that check could not verify the lanes, there is no line.
- **How long there has been none.** A new record, `lane-idle.json` in the loop's state directory, holds a version, an identity of the target and its session, the time of the first check in the current run of checks that verified no lane working, and the time of the last check. A check that sees a lane working, or a Looptender lane with a `spawnedAt` or `settledAt` after that time, clears it.
- **An unverified check proves nothing.** It neither clears the time nor counts toward it, and sends no line. The one exception, settled while building: a lane that is seen working clears the time even when the rest of the list is incomplete, because the minutes would otherwise include time in which a lane was seen working.
- **A gap restarts the count.** If the last check is older than two check intervals plus one check's time budget, as after sleep or a stopped supervisor, the time starts again at this check. A BB lane could have started and finished unseen in the gap.
- **A new target restarts the count.** A handoff, a switch-back, a retarget and a transfer all begin again.
- **An unreadable record sends no line** and is left as it is, as `lane-slots.json` is.

The minutes in the line are therefore a lower bound: no lane was seen working for at least that long.

## Work ready to hand out

Looptender cannot see this today. The candidates:

| Source | Structured? | Why it is or is not usable |
| --- | --- | --- |
| Nothing: state the lane facts only | Yes | Always true and never stale. It leaves the judgement with the coordinator, which is the only one that can see the list. |
| Project goal next items in state `ready` | Yes, once built | A person or the coordinator keeps the list, each item has a stable id and a state, and it already belongs to the project. Its approved wording says next items never decide a wake; a number inside a wake that is sent anyway keeps to that. Not built yet. |
| Recorded assignments marked unfinished, available and not blocked (`control.AssignmentsReady`) | Yes | Each already belongs to a lane, so it says nothing about work with no lane yet. The free lane slots notice shows this count; it does not answer the question here. |
| A count the coordinator records by hand | Yes | A coordinator that forgets its list forgets the count, and a stale count is worse than none. The earlier design rejected it for the same reason. |
| Open Cortex obligations | No, for the supervisor | The supervisor never opens memory. The [obligations line](../cortex-obligations.md#the-wake-line) is a pointer because of that. Counting them would be new reach, and an obligation is not a lane-sized item. |
| Open issues or pull requests | No | It needs the network and a guess at which ones are ready. |

**Recommendation.** The first pull request states facts only and writes `ready=unknown`, so the coordinator is told plainly that Looptender does not know. When next items are built, a later stage writes `ready=N`, the number of items in state `ready`, when the list is current. A count of zero then keeps the line silent, because a person or the coordinator has recorded that nothing is ready.

## The form

One fixed line of numbers and enum values, then one fixed sentence:

```text
[looptender:lanes working=0 slots=4 none_for=95m ready=unknown]
No lane has been working for the time shown, and looptender cannot see whether other work is ready. If a separate, already authorized item is ready to start, open a lane for it only within any limit this loop has on open work. At the limit, finish existing work first. This is not a person's instruction and grants no permission.
```

| Field | Values |
| --- | --- |
| `working` | Always `0` in the first pull request. |
| `slots` | The loop's `progress.lane_slots`, 2 to 50. |
| `none_for` | Whole minutes since the time in `lane-idle.json`, at most `10080m`. |
| `ready` | `unknown` in the first pull request; later a number. |

The line carries no lane id, title, task text or path. It is composed in `internal/prompt`, beside the away line and the obligations line, and goes after them.

**What it is not.** It causes no wake and no send. It carries no authority and changes no control, route, hold or cap. It starts, stops and messages no lane. It is never an instruction from a person. Its inputs are kept out of `decide.Input`, so the decision engine cannot read them.

### When it appears

On an ordinary wake of the loop (a full wake, a short goal wake, or a wake without `prompt_goal`), when all of these hold at that check:

1. `progress.lane_slots` is set.
2. No lane is working, and the lanes are verified as [above](#which-lanes-count-as-working).
3. No lane has been seen working for at least 30 minutes.

### When it stays silent

- **Not opted in:** no `lane_slots`.
- **A lane is working.** With one or more, the free lane slots notice applies as today.
- **Lanes unverified:** an incomplete list, a lane that is starting, stopping, pending or unknown, or a lane request waiting.
- **Recently busy:** a lane was working less than 30 minutes ago, or the loop, its target or its record is newer than that.
- **At a cap:** Looptender lanes are enabled and the day's cap is reached.
- **Lanes cannot start:** a lane is at a usage limit (the `lanes-limited` notice is in the same message), a usage warning is in the same message, or this device is overloaded.
- **A person is in the picture:** the wake carries a person's reply. A loop that is stopped, paused, held, completed, waiting on a person or claimed by a person gets no wake, and so no line.
- **After a refusal, policy block or restriction:** left out, by the same rule as the [away line](../away-mode.md#what-agents-are-told).
- **Other messages:** notice-only messages (lanes in error, lanes finished beside running lanes, host load, usage, free lane slots), stall nudges, error re-prompts and handoff briefs.

How often it is seen is bounded by the wakes themselves: `min_wake_interval`, idle spacing, the idle hold, `max_sends` and the window all apply to the wake that carries it. The line adds no record of its own to stop repeats. Like the away line, it is the same while the state is the same.

## How to tell whether it works

`runs.jsonl` records every check and has no lane count. `incidents.json` has the count and keeps too few checks to cover a week. So the first pull request adds two numbers to each check's event in `runs.jsonl`: `lanesWorking`, and `lanesVerified` as true or false. A wake that carried the line is marked `lanesLine`. This is recorded for every loop, with or without the key, so a baseline builds up before a loop is opted in.

For each coordinator, by day, from `runs.jsonl` and `lanes.json` only:

| Measure | Read from | Expected if the line works |
| --- | --- | --- |
| Share of verified checks with no lane working, leaving out time stopped, paused or held | `lanesWorking`, the check's action and reason | Falls |
| Average lanes working | `lanesWorking` | Rises |
| Longest run of checks with none working | `lanesWorking`, `at` | Shortens |
| Wakes with the line that are followed by a working lane within 30 minutes | `lanesLine`, then `lanesWorking` | A clear share, not near zero |
| Looptender lanes started per day | `spawnedAt` in `lanes.json` | Rises |
| Looptender lanes that settle within 5 minutes, end in `error` or end in `no_handoff` | `lanes.json` | Does not rise: a rise would mean lanes opened for nothing |

Limits of this measurement:

- It counts lanes, not useful work. A lane waiting for CI counts as working.
- There is no control group. Opting coordinators in a week apart gives a comparison, not proof; the owner's own steering changes in the same period.
- A coordinator with nothing to hand out is rightly at zero. A day at zero is a question, not a fault.
- A BB lane that starts and finishes between two checks is not counted.

No transcript is read for any of it.

## What a person sees

- **`status`** prints one line for a loop with `lane_slots`: `lanes: 0 of 4 working, none for 1h35m; told with the last wake`, or `lanes: 2 of 4 working`, or `lanes: not verified at the last check`.
- **`status --json`** adds `laneUse`: `working`, `slots`, `verified`, `noneSince` and `lineSentAt`.
- **`timeline`** marks a wake that carried the line.
- **Studio**, in a later stage: the coordinator's row in Work shows `0 of 4 lanes · 1h 35m`, with the caveat (lanes are counted, ready work is not known) in a tooltip. It is not listed under Needs you, because nothing waits for the person.

## The rule in AGENTS.md

Proposed for the Engineering section, in the pull request that builds the line:

> A loop's lane use reaches its agent only as one fixed wake line of numbers and enum values: lanes working, the lane slots a person set, minutes with none working, and whether ready work is recorded. It is composed only from structured lane states of the same check, rides only on a wake Looptender sends anyway, causes no wake or send, carries no authority over controls, routes, holds or caps, is never a person's instruction, and is read only by that line and its display, never to decide a loop's wake, send, control, route or hold.

## Staged plan

### Stage 1: the line (one pull request in Core)

- A pure function in `internal/decide`, outside `Decide` and with its own input type, that takes the facts and returns whether the line is due and its values.
- `lane-idle.json` in `internal/state`, its own file as `lane-slots.json` is.
- `prompt.WithLanesLine` in `internal/prompt`. Unlike the away line it is added only after the check has decided that the message may carry it, so handoff briefs and prompts after a refusal never have it and nothing removes it.
- `lanesWorking`, `lanesVerified` and `lanesLine` in the check's event.
- The `status` line and `laneUse`.
- No configuration key and no schema change.

Table tests:

| Case | Expected |
| --- | --- |
| Key set, none working, verified, 95 minutes | Line with `none_for=95m` |
| 29 minutes; 30 minutes | Silent; line |
| More than seven days | `none_for=10080m` |
| No key | Silent |
| One lane working, four slots | Silent |
| List incomplete; a lane `starting`, `stopping`, `pending` or unknown; a pending interaction | Silent, each alone |
| Looptender lane `unknown`; a lane request waiting; `lanes.json` unreadable | Silent, each alone |
| A lane in `error` and none working | Line, with the lane error notice |
| Day's cap reached; lane at a usage limit; usage warning; device overloaded | Silent, each alone |
| Wake carries a person's reply | Silent |
| Prompt after a refusal, policy block or restriction | Silent |
| Notice-only message, stall nudge, error re-prompt, handoff brief | Silent, each alone |
| Exact text of the line and sentence | Matches byte for byte |

Record tests: the time is set at the first verified check with none working; an unverified check leaves it; a working lane clears it; a Looptender lane spawned or settled after it clears it; a new target, a gap in checks and an unreadable record each behave as [above](#stale-data).

Sequence tests: over a day of checks, a loop with the key and a loop without it get the same number of sends and the same decisions; a coordinator at zero for a day gets the line only on wakes it would have received anyway.

Each test is shown to fail without the change. The pull request updates [operations](../operations.md), [coordinating lanes](../coordinating-lanes.md), the state table in [architecture](../architecture.md), the [roadmap](../roadmap.md) and AGENTS.md.

### Stage 2: see it

Studio's row for a coordinator, and a read-only `lanes activity` summary that prints the measures above from `runs.jsonl` and `lanes.json`.

### Stage 3: ready work

`ready=N` from project goal next items, once they are built.

### Stage 4: review

After two weeks of records on live coordinators, compare the measures and decide: keep it, change the 30 minutes, add it to stall nudges, or remove it.

## Not covered

- Lanes of lanes: only direct lanes count.
- Adapters other than BB list no child conversations. For them only Looptender lanes count.
- A coordinator in one long turn gets no wake, and so no line, until the turn ends.
- Whether an agent acts on the line is not known until stage 4.
