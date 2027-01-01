# Tell an idle coordinator that lane slots are free

**Decided on 2026-12-22.** From v0.6.0, opt-in and fixture-tested only: [free lane slots](../operations.md#free-lane-slots) describes what is built. Setup of a new coordinator in Studio proposes the number when its lanes are on. The owner approved all three recommendations, [listed at the end](#decided-2026-12-22).

## The gap

The coordinator **Orchard · Coordinator** has four pieces of work that could run side by side. It starts four lanes and ends its turn. Three lanes finish. The fourth runs for hours, and two more items on the coordinator's own list are ready to start.

Looptender does not wake it. While any direct lane is working, an idle coordinator gets no ordinary wake, and every check records `child work running`. The [rule](../operations.md#bb-lane-awareness) stops Looptender from interrupting a coordinator that is waiting for results. It treats one running lane like twenty: how long the coordinator has been idle and how many lanes it could run make no difference.

Nothing else catches the case. Stall nudges are for a session in a turn, and [idle spacing](../configuration.md) applies only to wakes the lane rule has already let through. The advice to open a lane while busy is in the standing wake policy, which reaches a conversation only in a wake.

## What exists already

| Mechanism | Why it does not cover this |
| --- | --- |
| [Wake for independent work](../assignments.md#opt-in-coordinator-wake-for-independent-work) (`assignment_coordination`) | The only rule that wakes an idle coordinator beside a healthy lane for ready work. It is off by default. It needs a full review of every lane, an acknowledged handoff for each, and a declaration no older than 30 minutes by default. Each ready item must already belong to an idle lane, so an item with no lane yet cannot be declared. |
| [Project goal next items](project-goal.md) | The approved wording says next items never decide a wake. This proposal keeps to it. |
| Lane caps from [`lanes enable`](../native-lanes.md) | They refuse a lane above the cap. Nothing reports unused room. They cover Looptender lanes, not BB lanes. |
| Notices for lanes in error, settled lanes, usage and load | They already wake a coordinator beside a running lane, each for its own event. Free slots are not an event. |

A coordinator that forgets its list would also forget to declare it. A fix that depends on a fresh declaration would miss the case above.

## The design

A person says how many lanes the loop is expected to keep busy:

```yaml
loop:
  progress:
    lane_slots: 4
```

When the coordinator has been idle for a while with fewer lanes than that, Looptender sends one short notice. Looptender knows the slots are free. It does not know whether any work is ready, and the notice says so:

> 1 of 4 lane slots is in use. Looptender cannot see whether other work is ready. If a separate, already authorized item is ready to start, open a lane for it. Hold back if it overlaps open work, needs a person's decision, or finished work is waiting for review. Otherwise end the turn. This is not new permission.

With a [limit on open pull requests](../pr-backlog.md), this example applies only below the limit. At the limit, finish existing work first. If the count is unknown, inspect open pull requests before expanding work.

If the loop has a current, complete [assignment record](../assignments.md), the notice also gives its count: "2 recorded assignments are ready." A count of zero does not suppress the notice, because an item with no lane yet is not in that record.

### When it is sent

All of these must hold at the same check:

1. `lane_slots` is set, and at least one lane is working but fewer than `lane_slots`.
2. The lane list is complete and verified, and no lane is waiting on a person.
3. The coordinator is idle, with no queued message and no background work.
4. Its last turn ended at least `min_wake_interval` ago (60 minutes by default), and Looptender has sent nothing for as long. An unknown turn end sends nothing.
5. The set of working lanes has changed since the last such notice.
6. For Looptender lanes, neither the running cap nor the daily cap is reached.
7. The device is not overloaded.

With no lane working, the ordinary idle wake applies as it does today. Since a decision of 2026-12-27 that wake can carry one line saying so: [tell a coordinator when it has no lanes running](no-lanes-running-line.md).

### What it costs

Condition 5 is the bound. A coordinator with nothing ready gets one notice, ends its turn, and hears nothing more until a lane starts or finishes. Condition 4 limits a loop whose lanes change often to one notice per interval. Each notice uses one send from `max_sends` and is withheld when the allowance is nearly spent. It carries the fixed text only, without the task or the policy.

The notice is recorded before it is sent. A failed or unknown send counts as sent, so a restart cannot repeat it.

### What wins over it

Stop, pause, every hold, completion, a deadline, a send, token or cost limit, a person in the session, a provider restriction, a retry in progress, the time window and a network outage all win over the notice. The notice never changes a route, starts a lane or messages one. Letting this case past the lane rule must not let a route change or an ordinary wake past it too.

Loops without lanes, and loops without the key, behave exactly as before.

### Limits

- Checks do not run while the device sleeps. A sleeping laptop delays the notice as it delays every other wake, and its local lanes stop too.
- The count is of lanes, not of useful work. Four lanes waiting for CI fill four slots.
- Only direct lanes count. BB lanes and Looptender lanes are added together.

## Alternatives

- **Wake on the normal schedule while lanes run.** Simple, and it needs no key. It would wake every coordinator that is correctly waiting, for as long as its lanes run. Not recommended.
- **Let the coordinator record a plain count of ready items.** Cheaper to keep than assignments, and the notice could name a number. It still fails when the coordinator forgets, and the count goes stale without anyone seeing. It could be added later as a better number in the same notice.
- **Turn on `assignment_coordination` more widely.** It needs no new code, but it cannot express an item that has no lane yet.
- **Show it to the person only.** Studio could say "1 of 4 slots in use, idle for 2 hours". Useful beside the notice, but by itself it leaves the person to do the prompting.

## Build and test

One pull request in Core: the key and its validation, one rule in the decision engine, a small record of the last notice, and the fixed text. Table tests cover each condition alone, every hold and cap against it, no lanes, no key, full slots, an unknown turn end and an unchanged lane set. Two sequence tests cover the bound: a coordinator with nothing ready gets one notice over a day of unchanged lanes, and a restart after an unknown send adds none. A further test proves that route changes stay withheld while a lane works.

Older builds refuse a configuration with an unknown key, so every device that reads the loop's configuration is updated before the key is added.

## Decided 2026-12-22

1. **Send the notice.** At most once per change in the set of working lanes.
2. **Only loops with `lane_slots` set get it.** Setup for a new coordinator proposes it and shows it for review. An existing coordinator gets it when a person adds the key.
3. **Setup proposes 4**, or the `lanes enable` running cap when that is lower.
