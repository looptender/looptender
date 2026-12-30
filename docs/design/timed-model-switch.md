# A timed model switch that reverts by itself (design)

Status: **accepted 2026-12-27, stages 1 and 2 built, fixtures only.** The owner
accepted this design with the recommendation on each of the eight questions.
Stage 1 added the record, the effective route values and the pure decision.
Stage 2 adds `looptender model-switch set`, `show` and `end` for one loop on a
BB thread ([how to use it](../operations.md#a-model-for-a-while)). Headless
routes, Looptender lanes, Studio, several loops at once, the wake line and
running BB lanes are **not built**. "What exists today" below describes `main`
at 8fbfe32f, before either stage.

Owner direction, 2026-12-25: a person should be able to set a model and effort
for chosen loops for a number of hours, and Looptender should put everything
back by itself. Today a coordinator does it by hand, thread by thread, and has
to remember to undo it.

An example of the request, with fictional names: "use `example-large` at high
effort for the next 12 hours for all coordinators, and `example-large` at
medium effort for their lanes".

## Questions the owner decided

The owner accepted the recommendation on all eight on 2026-12-27.

| # | Question | Recommendation |
| --- | --- | --- |
| 1 | Who may end a switch early: only a person, or anyone, as with the away state? | **Only a person.** Looptender never ranks models, so it cannot tell a switch to a stronger model from one to a cheaper model. If an agent could end a switch, an agent could end the person's "cheaper for tonight". |
| 2 | May the person type any model name, or only pick the model of a route the loop already has? | **Type a model and effort, on the loop's current provider and account, inside the bounds that already exist** (`loop.model_policy` when set, and the device's effort ceiling). The reviewed model is the person's configuration for that window. Picking only from existing routes would not cover the owner's own request: most BB loops name no second model. |
| 3 | The loop is paused, stopped or holding for a person when the end time passes. Does Looptender put the model back anyway? | **No. It waits, and puts it back at the first check after the hold ends, before anything is sent.** Stop and pause win over every other rule. Status and a notice say that the revert is waiting, and a person's own `end` command reverts at once. |
| 4 | Should a switch change BB lanes that are already running, as the coordinator did by hand? | **Yes, in a later stage, opt-in per switch, with every lane listed in the review.** It is the first time Looptender would change a lane on a schedule, so it comes after the loop's own conversation works, and it needs a glossary change. |
| 5 | Should the agent be told, by one fixed line on a wake that is sent anyway? | **Yes.** A coordinator starts its lanes itself, so the line is the only way a lane started during the window gets the lane model. It causes no wake and no send. Without it, new BB lanes are not covered. |
| 6 | How long may a switch last? | **From 15 minutes to 72 hours, default 12 hours.** A longer change is a route change, which already has its own controls. |
| 7 | Where is it set first? | **A command first (the smallest reviewed slice), then Studio**, where the scope picker for a project or the whole device belongs. |
| 8 | The model turns out not to be offered on the account, and the first turn fails with an unclassified error. Does Looptender switch back? | **No.** An unclassified error triggers nothing, and a refusal or restriction never changes a model. The notice names the switch as a possible cause and the person ends it with one action. A model BB refuses outright is never applied. |

## What exists today

### How a route's model and effort are configured

A loop's first route is `loop.adapter` and its block in `keepgoing.yaml`
(`primary`). Its other routes are the candidates in `fallbacks.yaml`, or the
standard route list with `loop.routes: standard`
([configuration](../configuration.md), [routes](../routes.md)). Each route
names its model and effort in its own adapter block, in
`internal/config/agent.go`:

| Adapter | Keys | Read by |
| --- | --- | --- |
| `bb` | `bb.model`, `bb.reasoning`; for a new thread also `bb.child_model`, `bb.child_reasoning` | `config.Agent.Model()`, `config.BB.SuccessorModel()` |
| `claude` | `claude.model`, `claude.effort` | `internal/adapter/runner/claude.go` |
| `codex` | `codex.model`, and the route's effort | `internal/adapter/runner/codex.go` (`config.CodexEffortArgs`) |
| `cursor` (Grok Build) | `cursor.model` | `internal/adapter/runner/cursor.go` |
| `antigravity` | `antigravity.model`, `antigravity.effort` | `internal/adapter/runner/antigravity_acp_protocol.go` |

Three bounds already apply to those values:

- `loop.model_policy` lists the providers, models and efforts allowed for the
  loop and for its lanes, and refuses a change that would leave it
  ([design](model-effort-policy.md), `internal/config/model_policy.go`). It
  never moves a running conversation.
- The effort ceiling (`looptender effort-ceiling set`) is one effort level no
  loop on the device may be configured above
  ([configuration](../configuration.md#timing)).
- The configuration's own checks, for example the refusal of an Opus model on
  an Antigravity route.

### When Looptender changes a BB thread's model

The coordinator's understanding is right: **an ordinary wake never sets the
model.** `Adapter.Send` in `internal/adapter/bb/bb.go` runs `bb thread tell`
with the message and a mode, and nothing else. A BB thread's model and
reasoning level are sticky values of the thread, changed with
`bb thread update --model --reasoning-level` and applied from the thread's next
turn. Looptender runs that update in these places only:

| When | Code | Verified? |
| --- | --- | --- |
| A handoff to a route that sets `bb.model` or `bb.reasoning` | `Adapter.Activate` (`bb.go`), called from the handoff in `internal/supervise/supervise.go` | no: update, then brief |
| A handoff or switch-back to a route on the loop's own thread, once a candidate sets `bb.switch_in_place` | `Adapter.SwitchInPlace` (`internal/adapter/bb/inplace.go`), judged by `decide.InPlaceBefore` and `decide.InPlaceAfter` (`internal/decide/inplace.go`) | yes: read, update, read again |
| A switch-back to the first route | `Activate`, in `supervise.go` | no |
| A timing step between routes on the loop's own thread, and the repair of a route on record | `Activate`, in `internal/supervise/timing.go` | no |
| A model step-down at a weekly model limit, and the step back after the reset | `Adapter.SetModel`, from `tick.modelStep` and `tick.stepBack` (`internal/supervise/modelstep.go`) | the step back reads the latest turn's model first |
| A person's `retarget` | `Activate`, in `cmd/looptender/supervise.go` | no |

So a loop whose first route names no `bb.model`, which is the usual case for a
coordinator's loop, never has its model set by Looptender at all. That is why
the owner's request had to be done by hand.

The model step-down is the closest thing that exists. It changes the model of
the conversation, records the step in `model-step.json` before it changes
anything, puts the model back after a time, stands down when the conversation
is no longer on the model it set, and tells the agent with one line on its next
message. It is triggered only by a limit, changes only the model (not the
effort), and exists only for BB.

### What the other adapters can do

| Adapter | How the model reaches a turn | What a timed switch needs |
| --- | --- | --- |
| `bb` | A sticky value of the thread; `executionOptions` in `bb thread show --json` say what the next turn uses | One `bb thread update` to apply and one to revert, each at a turn boundary. No message. |
| `claude`, `codex` | An argument of each invocation (`--model`, `--effort`; `-m` and the effort arguments), built from the route for every turn | Nothing to apply or revert on the provider's side: the next turn is started with the other value. No message. |
| `cursor` (Grok Build) | `--model` on each invocation; no effort key | The same, for the model only. A switch that names an effort is refused for these routes. |
| `antigravity` | `model` and `thought_level` set with `session/set_config_option` when the runner opens or resumes the session for a turn | The same as the headless tools: the next session open asks for the other values. No message. |
| `sessionpipe` | Observed only (`config.ObservedOnly`): Looptender never sends on it and sets nothing | Not offered. |

**No adapter needs a send or a new conversation to apply or to revert a
switch.** The one message-related part of this design is optional: the line
that rides a wake Looptender sends anyway (question 5).

### Lanes today

A coordinator starts its BB lanes itself, with the model and effort it chooses.
Looptender does not create, message or supervise them
([glossary](../glossary.md)). It can count them by the model each was started
with (`bb.children.record_models`, `Adapter.ReadLaneModel` in
`internal/adapter/bb/lanemodel.go`) and it can point the coordinator at
`model_policy.lanes` in the wake. A Looptender lane (`lanes spawn --route`)
takes the model and effort of the route it names, as configured
([native lanes](../native-lanes.md)).

## The feature

### What a switch is

A **timed model switch** is a person's record that says: for this loop, on the
route it is on now, use this model and this effort until this time, then put
back what was there.

- It names a model, an effort, or both. A part it does not name is left alone.
- It is bound to one loop and to the route that loop is on when the switch is
  confirmed. It never adds, removes, reorders or switches on a route, and it
  never changes the provider, the account or the permission mode.
- It records what was there before, per part. For a headless route that is the
  configured value. For a BB thread it is what `executionOptions` reported just
  before the change, because most BB loops configure no model.
- It ends at a fixed time, from 15 minutes to 72 hours after it is confirmed.
- One switch is in force per loop. A second one replaces the first and keeps
  the first one's "before" values, so the revert still returns to what the
  person had, not to the first switch's model.

### Who may set it

Only a person, and only a person may end it early (question 1).

- **Command.** `looptender model-switch set` and `end` are refused from a
  session that carries a BB thread or supervisor marker: any variable in
  `envvar.SupervisorSession`, `LOOPTENDER_SUPERVISED_LOOP` or
  `KEEPGOING_SUPERVISED_LOOP`. This is the check other person-only commands
  use. It is a cooperative check, not proof of a person.
- **Studio.** The review and the confirmation are refused unless
  `studioAccountWho(session).Caller` is `person`, as for a move to another
  route ([person move](person-move.md#who-may-ask)). A remote session is
  refused in the first version.
- **The check.** The request reaches the loop as a file, as a person's move
  does, and the check acts on it only when a matching grant from a person's
  session exists. A file an agent wrote by hand is removed and reported.
- `model-switch show` and `status` are open to anyone.

### For which loops

| Scope | Where | How it resolves |
| --- | --- | --- |
| One loop | command, Studio | by configuration path or loop name |
| Several loops | Studio; the command with repeated `--loop` | each named |
| A project | Studio | every loop on the device whose Cortex memory pointer is that project's, the same identity [route-order profiles](route-order-profiles.md) decided on |
| Every loop on the device | Studio | every registered loop |

A scope is only a way to pick loops. The review lists every loop it resolved to
with that loop's own line, and the confirmation writes one request per loop.
There is no device-wide record that a loop added later would inherit. A loop
that cannot take the switch (another provider, outside its model policy,
observed only) is listed as refused with its reason, and the others go ahead.

### What is changed, and changed back

| Route | At the first turn boundary after confirmation | At the first turn boundary after the end time |
| --- | --- | --- |
| BB thread | Read the thread. Record what it reports. One verified `bb thread update` with the named parts. | Read the thread. Put back each part that still reports the value the switch set. |
| Headless (`claude`, `codex`, `cursor`, `antigravity`) | The next turn on that route is started with the named parts. | The next turn is started with the configured values again. |

A turn boundary is the existing definition, `atBoundary` in
`internal/decide/inplace.go`: idle or ended in error, with no queued message
and no running background agent. A turn in progress is never interrupted, so a
switch confirmed at 15:00 for 12 hours may take effect a few minutes later and
still ends at 03:00.

For a BB thread both changes use the verified path that
`bb.switch_in_place` uses: read, update, read again, and confirm that the model
and reasoning level are the ones asked for and that the provider and permission
mode did not change.

The loop's configuration files are never rewritten. The switch is a record
beside them, and the route's effective model and effort are computed from the
route and the record by one pure function. That function is used wherever an
adapter is built for the route the switch is bound to, so a headless turn, a
switch-back to that route and a repair of the route on record all see the same
values.

### Lanes

A coordinator starts its lanes itself, so there are three separate cases.

1. **Looptender lanes started during the window** (`lanes spawn --route`). The
   spawn uses the route's effective values, with the switch's lane part in
   place of its loop part. A lane that is already running is one process and is
   not changed.
2. **BB lanes started during the window.** Looptender does not start them. The
   switch reaches them only through the coordinator: one fixed line on the
   loop's wake names the lane model, the lane effort and the end time
   (question 5). It is advice to the agent, exactly as the
   [`model_policy` wake pointer](model-effort-policy.md#what-reads-it) is, and
   Looptender does not check that the agent followed it.
3. **BB lanes already running** (question 4, a later stage). When the person
   ticks it in the review, the check changes each of the loop's direct lanes
   that it verified as a direct lane on that check, on the same provider, at
   that lane's own turn boundary, with the same verified update, and records
   each lane's "before" values. At the end it puts back each lane that still
   reports the value it set. A lane that finished, moved or was changed by hand
   is left alone. The review lists the lanes by title and count, and the number
   is capped.

The lane part of a switch must fall inside `model_policy.lanes` when the loop
has one.

## The rules it keeps

| Rule (AGENTS.md) | How this design keeps it |
| --- | --- |
| Only the routes, accounts and models a person configured | The switch is itself a person's configuration: a person types the model and effort, sees them in a review and confirms. It stays on the loop's current provider and account. It is refused outside `loop.model_policy`, above the effort ceiling, or where the route's own configuration checks would refuse that model. Looptender never picks, ranks or substitutes a model. |
| Never changes an agent's permission or safety settings | Only the model and the effort are named in the update. The verified path confirms that the permission mode and the provider are unchanged after it, and treats anything else as not confirmed. Nothing is added to a prompt to change what an agent is willing to do. |
| Stop and pause win on the next check | Nothing is applied and nothing is reverted while the loop is disabled, superseded, paused, stopped, awaiting a person or completed. The gate is the one `tick.modelStep` uses. A revert that came due during a hold happens at the first check after the hold ends, before that check sends anything. |
| A refusal, policy block or restriction never causes a move | The switch is caused by a person and ended by a clock or a person, never by an error. While the route is continuing after a refusal or holding on a restriction, nothing is applied or reverted, so the next attempt after a refusal runs on the same model as the refused one. A failed turn of any class never ends a switch. |
| Creates no conversation and sends no message | Applying and reverting are a thread update or the arguments of a turn that was going to run anyway. No thread is spawned, no wake is caused and no send is reserved. The optional line rides a wake that is sent for its own reasons, as the model step-down line does. |
| The decision engine stays a pure function | One new pure function, `decide.ModelSwitch`, takes the record, the control gate, the time, the route the loop is on and what the thread reported, and returns one verdict. It has table tests. Reading the thread, running the update and saving the record live in the adapter and in `internal/supervise`. |
| Never reads transcript text to decide | The check reads `executionOptions` and the thread's state: typed fields only. |
| An unclassified error is `unknown` and triggers nothing | A failed turn after a switch is classified as before. It does not end the switch, and it is not read as "the model is not offered". |
| Never a way around a provider's safeguards | A switch stays on one account. A limit on the new model is a limit: the loop waits or hands off by the existing rules. |

Two things this design does that are new, stated plainly:

- **Looptender would change a model on a clock.** Today every model change is a
  response to a limit, a usage reading or a person's own command at that
  moment. Here a person's instruction is carried out again, hours later, with
  no person present. That is the feature, and it is why the record, the status
  line and the stand-down rules below are part of it.
- **Changing running BB lanes** (question 4) is an action on a lane. Today
  Looptender acts on a lane only to retry a failed turn or to stop one a person
  named. The glossary's Lane entry would say so in the same change.

## Edge cases

| Case | What happens |
| --- | --- |
| The loop hands off to another route during the window | The other route's own model and effort apply, unchanged: the switch is bound to the route it was set on. If the loop comes back to that route inside the window, the switch's values apply again, through the same code that sets the route's values at a switch-back. If it is still on another route at the end time, the switch ends with nothing to put back. |
| The loop hits a limit and has no other route | It waits for the reset on the same route, as today. The end time still applies: a thread that ended in error is at a turn boundary. |
| A weekly model limit, with model step-down on | The step-down changes the model, as a limit response. The switch then finds the model is not the one it set, stands down for the model and keeps its claim on the effort. At the end time the effort is put back; the model is left to the step-down's own step back. |
| Usage-aware timing steps | Timing stays while a switch is in force, with a new gate reason beside `retargeted`. A person's explicit choice outranks timing's, as it does after `retarget`. |
| The person changes the model by hand during the window | Looptender finds out when it next reads the thread, at the latest at the end time. Each part that no longer reports the value the switch set is left as the person set it, and the switch is recorded as stood down for that part. A person's later choice is never overwritten. |
| The device is off, or the supervisor is not running, at the end time | The end time is an absolute time in the record. The first check after it, however late, reverts before it sends anything. Until a check runs, nothing can revert: `status`, which reads the record and the clock, says "ended at 03:00; not put back yet: no check has run since". |
| The model is not offered on that account | When BB refuses the update and the thread is unchanged, the switch is recorded as refused, nothing is retried and the loop carries on as it was. When BB accepts it and the first turn then fails, the error is classified as usual; an unclassified error triggers nothing (question 8). The notice says the switch may be the cause, and a person ends it. |
| The loop is paused, stopped or held at the end time | Nothing is changed during the hold (question 3). Status and a notice say the revert is waiting. The revert runs at the first check after the hold ends, before any send. A person's `model-switch end` reverts at once from the command, as `retarget` sets a model from the command today. |
| The update's outcome is unknown | When applying: nothing is retried, and the switch is recorded as not confirmed; the loop is not held, because nothing is sent on the strength of it. When reverting: the update is tried again at later turn boundaries, because setting the same value twice changes nothing, for at most a day (`state.UnconfirmedFor`), and then it stands down with a notice. |
| Two overlapping switches | One per loop. The later confirmed one replaces the earlier, the review says "Replaces: example-large high until 03:00", and the "before" values of the first are kept. A device-wide switch followed by a switch for one loop changes that loop only. |
| The loop is transferred, succeeded or archived during the window | The record belongs to the loop's state directory and is not carried to a successor. The transfer preview says a switch is in force. A new conversation starts on its route's own values. |
| The route's configuration is edited during the window | The effective values are computed at each use, so an edit to a part the switch does not name applies at once, and an edit to a part it names applies after the window. |
| A lane's coordinator is not a loop | Out of scope. A switch reaches lanes only through a loop. |

## Where it lives

### Command

```sh
looptender model-switch set  --loop example-app-coordinator \
  --model example-large --effort high --for 12h [--lanes example-large:medium] [--dry-run]
looptender model-switch show --loop example-app-coordinator [--json]
looptender model-switch end  --loop example-app-coordinator
```

`set` prints the same review Studio shows and asks for confirmation; `--dry-run`
prints it and changes nothing.

### Studio

A **Model for a while…** action on a loop, and one on the Work page for a
project or the whole device. The review shows, per loop: the route, the model
and effort now, the model and effort for the window, the end time in the
person's time zone, what it goes back to, the lane line, any switch it
replaces, and each refusal with its reason. Nothing autosaves: a switch is
reviewed, like every route change.

### Status

One line in `status`, and a `modelSwitch` object in `status --json`:

```text
model: example-large high until 03:00 (in 9h), then back to example-medium medium
model: example-large high from the next turn boundary until 03:00
model: ended at 03:00; put back to example-medium medium at 03:02
model: ended at 03:00; not put back: the loop is paused
model: ended at 03:00; left on example-other: changed by hand during the window
```

Status shows what Looptender set and when. It does not prove which model
served a turn: configured is not observed, as the model policy design says.

### The record

- `model-switch.json` in the loop's state directory, mode `0600`, written
  before anything is changed, as `model-step.json` is. It holds an id, the
  route, the named model and effort, the "before" value of each part and
  whether it was configured or observed, the lane part, the times it was
  confirmed, applied, due and ended, the kind of caller (`command` or
  `studio`, never a thread) and one state from a closed list.
- `model-switch-request.json`, the person's request, read and removed by the
  next check before anything is attempted, as `move-request.json` is.
- The last 20 changes in `model-switch-changes.json`, as the timing reserve
  keeps its changes.
- A `model_switch` event in the loop's timeline and report for each change of
  state, and a notice for the menu and Studio while a switch is in force or
  waiting to be put back.
- These are files of their own, so `state.json` and `control.json` keep their
  formats and an older build ignores them. Rolling back to an older build
  while a switch is in force leaves the thread on the switch's model with
  nothing to revert it; the upgrade note says to end switches first.

## How it fits with route-order profiles

[Route-order profiles](route-order-profiles.md) answer a different question and
this design does not repeat them.

| | Route-order profile | Timed model switch |
| --- | --- | --- |
| Answers | Which routes may this loop use, and in what order, when it reaches a limit? | Which model and effort does this loop's current route use for the next few hours? |
| Lasts | Until a person changes it | Until a time, then gone |
| Kept in | `profiles:` in `routes.yaml`, `loop.route_profile` | A record in the loop's state directory |
| Moves a loop? | Only at a limit, within the profile | Never: the loop stays on its route |
| Changes a route's model? | No | Yes, for the window |

How the two fit:

- A switch never widens a profile. It adds no route and changes no order, so "a
  loop never leaves its profile" still holds.
- They share the person-only review, and the same identity for a project (the
  Cortex memory pointer). The scope picker is built once.
- A profile cannot express the owner's request: profiles pick routes from the
  standard list, and that list leaves out routes on the first route's own
  usage group, which is exactly where "the same account, a stronger model"
  lives.
- A later step could let a switch name a profile for a while ("follow
  `example-strong` until 03:00"). That needs profiles to be writable from
  Studio first, which is still open in that design. It is not part of this
  one.

The other neighbours:

- [`loop.model_policy`](model-effort-policy.md) bounds a switch and is never
  changed by one.
- The effort ceiling bounds a switch.
- Model step-down and usage-aware timing keep their own records; the edge cases
  above say which one wins.

## Staged plan

Each stage is one pull request with fictional fixtures and failing controls.

### Stage 1: the record and the decision (smallest first pull request)

No command, no adapter call and no behaviour change: nothing writes the record
yet, so nothing can reach the decision.

- `internal/state/modelswitch.go`: the record and the request, with strict
  loading (regular file, mode `0600`, owned by the user, closed list of
  states, bounded durations, model and effort names matching the existing
  patterns).
- `internal/config/modelswitch.go`: `EffectiveAgent(route, agent, window, now)`,
  a pure function that returns the route's agent with the named parts replaced
  while the switch is in force on that route. It also says whether the route
  can take the named parts: a route with no such key, or whose own
  configuration checks refuse the value, is returned unchanged with `false`.
- `internal/decide/modelswitch.go`: `decide.ModelSwitch`, pure.

Table tests for `decide.ModelSwitch` (where rows overlap, see
[How the rows are read](#how-the-rows-are-read)):

| Input | Verdict |
| --- | --- |
| Stop requested | `stopped`: nothing |
| Paused, disabled, superseded, completed or awaiting a person | `held`: nothing, whether an apply or a revert is due |
| No record | `none` |
| Request with no person's grant, unreadable or older than its expiry | `refused` |
| Named model or effort outside the model policy, above the effort ceiling, or the provider differs | `refused`, with a reason code |
| Route in a refusal continuation or a restriction | `wait_refusal`: nothing |
| Pending, loop on another route than the record's | `wait_route` |
| Pending, not at a turn boundary | `wait_boundary` |
| Pending, at a boundary, before the end time | `apply` |
| Pending, end time already passed | `expired`: nothing was applied |
| In force, before the end time, thread reports the set values | `in_force` |
| In force, a part reports another value | `stand_down` for that part only |
| End time passed, not at a boundary | `wait_boundary` |
| End time passed, at a boundary, each part still on the set value | `revert` those parts |
| End time passed, no part still on the set value | `ended_left` |
| End time passed, on another route | `ended_elsewhere` |
| Revert not confirmed, less than a day after the end time | `revert_again` |
| Revert not confirmed, a day or more after | `stand_down_unconfirmed` |
| A new confirmed request while one is in force | `replace`, keeping the first "before" values |
| Clock earlier than the time the record was confirmed | `none`: never act on a time that runs backwards |

#### How the rows are read

Writing the function showed places where the table alone was ambiguous or would
have left a model behind. Stage 1 settles them this way:

- **The clock row comes before every action**, straight after the control gate.
- **`expired` comes before `wait_route` and `wait_boundary`.** Nothing was
  applied, so there is nothing to wait for.
- **`ended_elsewhere` comes before the revert rows**, so a thread on another
  route is never changed by this switch. In force and before the end time, a
  loop on another route gives `wait_route`, not `stand_down`.
- **The bounds refuse a request or a pending switch, never one in force.** A
  policy narrowed during the window must not stop the revert.
- **A bad request does not delay a switch already on record.** The record is
  judged as if the request were absent, and the outcome carries the request's
  refusal beside the verdict. Otherwise a file an agent wrote could hold off a
  revert that is due.
- **A request is honoured for 30 minutes**, as a person's move is, and one dated
  in the future is refused.
- **`wait_read` is added**: the thread's provider, model or effort could not be
  read, so nothing is applied, reverted or stood down.
- **`apply_unconfirmed` is added**: the update's outcome was unknown and the
  thread does not report the set values. Nothing is retried. At the end time a
  part that does report the set value is put back.
- **A revert not confirmed** covers a part that reports the set value or the
  "before" value. A part that reports anything else was changed by hand and is
  left.
- **A replacement remembers what the first switch put on the thread**
  (`decide.ReplaceSwitch`). If the second switch never applies, because its end
  passes or it is refused while it waits, the first switch's values are still
  put back. A part only the first switch named stays as it is and is put back at
  the second switch's end. Nothing is kept when the first switch never applied
  or was on another route.

Table tests for `EffectiveAgent`: each adapter, a model only, an effort only,
both, an effort on a route with no effort key, another route than the
record's, before the window and after it, and a byte-for-byte control that an
agent with no record is returned unchanged.

### Stage 2: one BB loop, from the command

`model-switch set`, `show` and `end`, the person-only refusal, the verified
update at apply and revert, `status`, the event and the notice. Fixtures use a
fake `bb`. Controls: a paused loop is neither applied to nor reverted; a hand
change is not overwritten; a refused turn in between changes nothing; no send
is reserved by any path.

#### What stage 2 settled

- **New threads keep the configured values.** A successor conversation and
  replacement lanes are started with the route's own model and effort, not the
  switch's. The review says that lanes are not changed.
- **A part changed by hand is found at the next check at a turn boundary**, and
  the switch stands down for that part then.
- **`set` naming a model is refused while a model step-down is in force**,
  because the "before" value would be the step-down's model.
- **An effort is refused when the effort ceiling cannot be read.**
- **A replacement BB refuses** ends the replacement and puts back what the
  first switch changed.
- **`end` works in any control state**, because it is the person's own action.
  It changes the thread only at a turn boundary and never after a refusal or
  under a restriction; otherwise it records the end and a check puts the
  conversation back.
- **Known gap.** When the switch ends while the loop is on another route,
  nothing is put back (`ended_elsewhere`). If the route the switch was bound to
  configures no `bb.model`, a later return to it leaves the conversation on the
  switch's model. `status` and the notice say it may still be on it.
- **Not built in this stage:** the line in the transfer preview that says a
  switch is in force.

### Stage 3: headless routes and Looptender lanes

`EffectiveAgent` at the turn start for `claude`, `codex`, `cursor` and
`antigravity`, and at `lanes spawn`. Control: the argument list of a turn with
no record is byte for byte the same as today.

### Stage 4: Studio, and more than one loop

The review, the scope picker for a project and for the device, and the status
display. Core data first, then the Studio control, as for route changes.

### Stage 5: lanes and the wake line

The fixed wake line (question 5), with a byte-for-byte control that a loop
with no switch sends the same wake as today. Then running BB lanes (question
4), with the glossary change.

### What stage 1 leaves for later stages

- Stage 2 saves a pending record from an accepted request, and saves the "before"
  values and `apply_unconfirmed` before it runs an update, so a check that dies
  in between still puts the model back.
- A replacement can carry a part the new request does not name. The model policy
  and the effort ceiling are checked on the combined values.
- A record that cannot be read is an error, never "no switch". The check that
  reads it says so and changes nothing.
- On a route that starts new BB threads and names no `bb.child_model`,
  replacement lanes take the route's own model. Stage 2 decides whether they
  see the switch's model or the configured one.

### What stays open after every stage

- Nothing here has been run against a real BB, a real provider or a live loop.
  Each stage is fixture-tested until the owner tries it.
- Whether BB accepts a model name the account does not offer, and what the
  failed turn then looks like, has not been captured.
- Whether a provider treats a model change in the middle of a conversation
  differently for its usage windows is not something Looptender can read.
