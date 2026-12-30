# Choosing the model for each lane (design)

Status: **accepted by the owner on 2026-12-30, every question as recommended.**
The separate fix in [question 6](#questions-for-the-owner) is built, in the pull
request that adds this page: `lanes spawn` and the supervisor's start of a
requested lane refuse a route outside `model_policy.lanes` or above the effort
ceiling. None of the [slices](#slices) is built: no configuration key, command
or record proposed here exists yet. File and function names are for `main` at
b3c58ddd, before that fix.

Owner direction, 2026-12-27: how a coordinator picks the model and effort for
its lanes "is not as optimized as it could be".

**The proposal in short.** A person writes, per kind of work, the order in which
they would try models. Before starting a lane, the coordinator states the kind
of work and asks one read-only command. The command goes down the person's
order, leaves out what the existing bounds forbid or what is out of allowance,
and names the first entry left, with the reason for each one it passed over.
The coordinator still decides and still starts the lane. Later, the coordinator
can record how each lane turned out, and the command shows those counts beside
the order without ever changing it.

The questions the owner answered are [at the end](#questions-for-the-owner).

## What exists today

### Who chooses

| Kind of lane | Who picks the model | What bounds the pick |
| --- | --- | --- |
| BB lane | The coordinator, by hand, when it starts the thread | Nothing enforced. The coordinator is told `model_policy.lanes` in its wake. |
| Looptender lane (`lanes spawn --route`) | The coordinator, by naming a route of the loop; the lane takes that route's model and effort as configured | The route must be enabled and on the loop's lane provider (`internal/nativelane`, `cmd/looptender/lanes_native.go`) |
| A lane started from Studio | A person, in a review | The same routes, and a confirmation when the route is stronger than the parent loop's or cannot be compared (`cmd/looptender/studio_work_new.go`) |

The advice on how to choose is prose:
[choose each lane's model and effort](../coordinating-lanes.md#choose-each-lanes-model-and-effort-when-starting-it).
Looptender does not read it or check it.

### The bounds

- **`loop.model_policy.lanes`** lists the allowed providers, models and efforts
  ([design](model-effort-policy.md), `internal/config/model_policy.go`). It is
  an allow-list and has no order. A full `prompt_goal` wake carries it with one
  fixed line (`ModelPolicyLanesLine` in `internal/prompt/prompt.go`).
- **The effort ceiling** is one level for the device
  (`internal/config/effort_ceiling.go`), reported by `validate` and `doctor`.
- **A gap found while reading, since fixed** for `lanes spawn` and lane
  requests (see the status above; a lane a person starts from Studio is not
  checked). At b3c58ddd `lanes spawn` checked neither of them. No file
  in `internal/nativelane`, and none of the `lanes` commands, read the policy
  or the ceiling. `doctor` compares the loop's routes with
  `model_policy.loop`, and only successor lanes with `lanes`. A Looptender lane could therefore start
  outside `model_policy.lanes` with nothing said. See
  [question 6](#questions-for-the-owner).

### What is known about allowance

| Fact | Where | Limits |
| --- | --- | --- |
| A route's usage limit and its reset | the loop's usage-limit record; `lanes spawn` already defers on it (`SpentUntil` in `internal/nativelane/profile.go`) | Only limits this loop has hit |
| Each account's windows, percent used and reset times, with the age of the reading | the accounts cache (`accounts.QuotaViews`, `internal/accounts/quota.go`), including windows for one model | Needs a connected account and usage polling; not every provider reports it |
| The personal reserve of an account | `accounts.LoadReserves` (`internal/accounts/routing.go`) | Off unless a person sets it |
| When the weekly window would run out at the present rate | `internal/usageburn` | A projection; nothing in the window's first 12 hours |
| Which account a route uses | the route's `account` | A BB thread's account is chosen by BB, so for a BB lane it is often unknown |

`internal/poolplan` can already place supplied demands on routes with these
kinds of facts, but nothing calls it and it needs complete occupancy data that
nobody collects. This design does not depend on it.

### What is known about lanes that ran

| Fact | BB lane | Looptender lane |
| --- | --- | --- |
| Provider, model, effort | With `bb.children.record_models`: what it was started with, in `lane-models.json` | The route's ID only. The model is not saved at spawn, and the [lane record](../native-lanes.md#records) says so (`not_recorded_at_spawn`) |
| Kind of work | No | No |
| How its turn ended | Status only | `settled`, `no_handoff`, or `error` with a class (`internal/nativelane/settle.go`) |
| What it says it achieved | A handoff, if the coordinator imports it ([assignments](../assignments.md)) | The handoff's `complete`, `unfinished`, `waiting` or `superseded` |
| Merged, reworked or abandoned | No | No (`pullRequest` in the lane record is always `null`) |
| Tokens or cost | No | Reported by the agent for some providers, but not kept per lane |

`lane-models.json` keeps only lanes that are still direct children, so it is
not a history. [`usage-overhead`](usage-measurement.md#lane-overhead-attribution)
can already report acceptance, rework and tokens per assignment and compare two
workloads, but from a file the coordinator writes by hand.

**The gap.** Nothing connects these facts at the moment a lane is started, and
nothing keeps the kind of work or the result, so neither the coordinator nor
the person can learn from earlier lanes.

## Which inputs may inform a choice

Every input is a typed value that a person, the coordinator or a structured
source stated. Nothing is read from a brief, title, transcript or report.

| Input | Stated by | Used for |
| --- | --- | --- |
| Class of work, such as `code` or `docs` | The coordinator, as a flag on the command | Picks which of the person's orders applies |
| Order of models for that class | The person, in configuration | The only source of preference |
| Policy, effort ceiling, the loop's routes, its profile | Existing configuration | Leaves entries out |
| Limits, windows, resets, reserve | Existing records | Passes over an entry that is spent or at its reserve |
| Result of a lane: merged, reworked, abandoned | The coordinator, with a command | Shown as counts; never changes the order |
| Tokens and runner-reported cost per lane | The agent's structured result, where there is one | Shown; never changes the order |

Class names are the person's own words. Looptender attaches no meaning to them,
does not suggest a class, and cannot tell whether the coordinator named the
right one. The model policy design turned down a mapping by kind of work because
Looptender [cannot observe it](model-effort-policy.md#decisions) (D2). That is
still true. What changes is that the coordinator states it.

## The feature

### The person's order

```yaml
loop:
  lane_preferences:
    label: example-order-2030-01
    classes:
      code:
        - {provider: example-provider, model: example-model-large, effort: high}
        - {provider: example-provider, model: example-model-medium, effort: high}
      docs:
        - {provider: example-provider, model: example-model-medium, effort: medium}
        - {provider: example-provider, model: example-model-small, effort: medium}
      lookup:
        - {provider: example-provider, model: example-model-small, effort: low}
```

It is separate from `model_policy`, which stays an allow-list: the policy says
what is allowed, this says what is preferred. An entry outside the policy or
above the ceiling is reported by `validate` and `doctor`, and is never
suggested. Order is all it expresses: there are no weights or scores.

### The command

```sh
looptender lanes suggest -c /private/example/looptender.yaml --class docs [--json]
```

```text
class docs, order example-order-2030-01
  1. example-model-medium medium   passed over: weekly window for this model used up, resets 2030-01-04 09:00
  2. example-model-small medium    allowance: 62% used, read 8 minutes ago
suggestion: example-provider, example-model-small, medium (route small-docs)
This is your person's order with today's limits applied. It starts nothing and grants no permission.
```

Anyone may run it. It reads files Looptender already keeps, asks no provider,
sends nothing and writes nothing. The verdict comes from one pure function with
table tests; the first matching row wins:

| Case | Answer |
| --- | --- |
| The loop is stopped, paused, completed or held for a person | No suggestion; names the state |
| A recorded account restriction covers the loop, or a route or account in this order | No suggestion, with no passing over: a person looks first |
| The class has no order | No suggestion; lists the classes that have one |
| Entry outside `model_policy.lanes` or above the ceiling | Left out, with the reason |
| For Looptender lanes: no enabled route of the loop, inside its profile and on its lane provider, has this provider, model and effort | Left out, with the reason |
| A recorded limit whose reset is still ahead, or a current reading of a used-up window that covers this model | Passed over until the reset time |
| The account is at the person's reserve | Passed over; names the reserve |
| No reading, an old reading, or an unknown account | Keeps its place, marked "allowance unknown" |
| Otherwise | Keeps its place, with percent used, reset and age |

The suggestion is the first entry that keeps its place. When every entry is
passed over, the answer is "wait", with the earliest reset, and never a model
the person did not list. A projection that a window will run out early is
printed as a fact and passes over nothing.

### The wake line

When a loop has an order, a full `prompt_goal` wake carries the class names and
one fixed line, beside the policy line that exists today:

```text
Lane preferences: before starting a lane, run `looptender lanes suggest` with one of lanePreferences.classes. The person wrote the order. The answer is advice; it starts nothing and grants no permission.
```

It causes no wake and no send. It carries no allowance figures, because they
would be old by the time a lane starts. A loop with no order sends the same
bytes as today.

### What happened to earlier lanes (later slice)

- `lanes spawn --class docs` saves the class and the model and effort in use at
  that moment. For a BB lane the coordinator states the class with a command,
  and the model comes from `record_models`.
- When a lane's work is over, the coordinator records one of three results:
  **merged** (accepted without another lane redoing it), **reworked** (accepted
  after a lane or the coordinator redid part of it) or **abandoned**.
- The record is a private file of its own in the loop's state directory, with a
  limit on size and age and no title, brief, path or account name. `lanes.json`
  refuses unknown fields, so adding them there would lock out older builds.
- `lanes suggest` then prints counts per entry, such as "last 90 days: 11
  merged, 3 reworked, 1 abandoned", with tokens per lane where the agent
  reported them.

Three rules keep these counts honest:

1. **They are declared, not proved.** The output says the coordinator recorded
   them.
2. **They do not compare models.** Harder work tends to go to stronger models,
   so a strong model can show more rework. The output says this in one line,
   and never shows a rate, a score or a "best" model.
3. **A refusal is not a poor result.** A lane that ended in a refusal, a policy
   block or a restriction is listed apart and left out of the counts. Counting
   it would slowly steer work away from a model because it refused, which is
   the move that must never happen.

If the counts suggest a different order, a person changes the order.

Cost needs care too. On a subscription, runner-reported cost is not money
spent, and the change in an account's percentage cannot be pinned on one lane
when several run. The output gives tokens, names what is missing, and claims no
saving.

## How it fits with what is there

| Neighbour | How they fit |
| --- | --- |
| [`loop.model_policy`](model-effort-policy.md) | Bounds the suggestion. This never edits or widens it. |
| Effort ceiling | Bounds the suggestion. |
| Timed model switch ([#1554](https://github.com/looptender/looptender/pull/1554), proposed) | If it is built and has a lane part in force, that is the person's newer and more specific word. `lanes suggest` answers with the switch's lane model and its end time, still checks limits, and does not go down the order. If that model is spent, the answer is "wait". |
| [Route-order profiles](route-order-profiles.md) | A profile orders routes for the loop's own conversation at a limit. This orders models for new lanes. For Looptender lanes only routes inside the profile count, so a lane never leaves it either. |
| Usage-aware timing, model step-down | Act on the loop's own conversation. Neither reads this, and this changes neither. |
| [Free lane slots](../operations.md#free-lane-slots) | Says that a lane could start. This says on what. Neither starts one. |
| The strength table in Studio | `studioWorkModelTier` holds a built-in order of known model families and uses it only to ask a person for a confirmation. This design does not use it, so Looptender's own view of strength never reaches a suggestion. |

## What it must never do

| Rule (AGENTS.md) | How this design keeps it |
| --- | --- |
| A refusal, policy block or restriction never causes a move | A restriction in the order withholds the whole suggestion instead of passing to the next entry. The command never offers a model for work that was refused: its help and the coordinator's guide say that a refused lane goes to a person. Two limits: Looptender cannot tell that a new request is the same work under another name, and for a BB lane it sees only that the lane is in error, not that it was refused. |
| Only the routes, accounts and models a person configured | It names only entries the person listed. For Looptender lanes the entry must also be an enabled route. It adds no account, and it does not choose one. |
| Nothing is started that nobody requested | The command starts nothing. No check, daemon or wake acts on a suggestion, and `lanes spawn` does not take one as its route. |
| A lane at a limit holds and is never moved | Unchanged. A suggestion is for a new lane; a running or finished lane is not touched. |
| No decision from transcript text | Every input is typed. The class is a flag, not something read from a brief. |
| Unknown never triggers a move | An unknown allowance keeps its place in the order. |
| Looptender does not rank models | The order is the person's. Counts are shown and never reorder it. |
| No silent downgrade | An entry is passed over only for a limit or the person's own reserve, and the reason is printed. "To save usage" is not a reason. |

## Slices

Each is one pull request with fictional fixtures and failing controls.

1. **The order and the command (smallest first slice).** The
   `lane_preferences` key, `validate` and `doctor`, the pure function with its
   table tests, and `lanes suggest`. No wake change, no new record. A person
   can try it on one loop by telling the coordinator to run it. Controls: a
   restriction gives no suggestion; an unknown reading passes nothing over; a
   spent first entry is named with its reset; a loop without the key is
   unchanged. An older build refuses the new key, as with every new key.
2. **The wake line**, with a byte-for-byte test that a loop without an order
   sends the same wake.
3. **Class, model and result records**, and the counts.
4. **Tokens per lane**, where the agent reports them. The
   [native lanes design](native-lanes.md) already plans per-lane usage; this
   would read it, not build a second one.

Showing the order and the counts in Studio can follow. Slices 3 and 4 should
wait for evidence from slices 1 and 2.

## What would show it helps

"More optimized" has to mean the same work, accepted as often, with fewer lanes
stopped by a limit or redone. Fewer tokens alone is not success.

- **Before building slice 2: a replay.** Take about 30 past lane starts from
  one coordinator, kept private. For each, the coordinator writes down the
  class before seeing the suggestion. Compare the suggestion with what was
  started and with how the lane ended. If they agree nearly every time, the
  hand choice was already fine and this should stop at slice 1.
- **In use: two comparable periods on one loop**, without and with the
  suggestion. Compare lanes that ended at a usage limit, lanes redone, time
  from start to acceptance, and tokens where known. `usage-overhead` already
  refuses a comparison when useful work was lost or quality fell; use it rather
  than a new measure.
- **Is it used?** Count how often a lane was started on the suggestion. A
  coordinator that usually departs from it means the order or the classes are
  wrong.

**Reasons to remove it:** rework rises, lanes still hit limits as often, or the
person has to edit the order every few days. One coordinator over a few weeks is
a small sample and would not prove a general saving. Fixture tests show only
that the rules hold.

## Questions for the owner

The owner accepted every recommendation below on 2026-12-30.

1. **Who writes the order for each class of work?**
   Recommended: **you do, in the loop's configuration.** The coordinator may
   propose a change in its report. Letting it state its own order would mostly
   hand its present habit back to it.
2. **Is a command the coordinator runs, plus one fixed wake line pointing at
   it, the right form?**
   Recommended: **yes.** Figures inside the wake would be old when a lane
   starts, and an automatic choice would make Looptender the one deciding.
3. **Which classes should the examples and setup offer?**
   Recommended: **four: `code`, `review`, `docs` and `lookup`,** matching the
   present guide. You can rename or add to them; Looptender gives the names no
   meaning.
4. **When the first model is out of allowance, should it name your next one, or
   say "wait"?**
   Recommended: **your next one, with the reason and the reset time shown.** For
   a class where only one model will do, list only that model and the answer is
   "wait".
5. **Should an account's personal reserve also pass an entry over?**
   Recommended: **yes.** It is your setting and defaults to off. No second
   threshold is added.
6. **`lanes spawn` does not check `model_policy.lanes` or the effort ceiling
   today. Should it refuse a route outside them?**
   Recommended: **yes, as a separate fix before this feature.** A loop with
   neither set is unaffected.
7. **May the coordinator record how each lane turned out, with the counts shown
   and never used to reorder?**
   Recommended: **yes, in slice 3, after the replay.** Refused lanes stay out of
   the counts.
8. **Build slice 1 now, and decide on the rest after the replay?**
   Recommended: **yes.** It changes no wake and no record, and it is easy to
   remove if the replay shows no gain.
