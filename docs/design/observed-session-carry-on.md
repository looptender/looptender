# Carrying on when an observed session reaches its limit

Status: **decided on 2027-01-01: option B, built with this page.** Option C is
not built. This is stage 7 of the
[Sessionpipe parity design](sessionpipe-parity.md#5-staged-order). How to use it
is in [Looptender lanes](../native-lanes.md#carry-on-at-a-limit). Tested with a
stand-in agent and fictional events; no real limited session has shown the step.

## The problem

A loop on a BB thread that reaches a usage limit moves to the next route. A
loop that observes a session through Sessionpipe waits. Since stage 5 it can
say so, with the reset time when Sessionpipe reported one, and that is all: the
work stops until the window resets.

**Decision:** a *carry-on lane*. When the observed session is at a limit,
Looptender shows the person one command that starts a
[Looptender lane](../native-lanes.md#lanes-for-an-observed-coordinator) on a
route they configured. The person runs it. The observed session stays the
loop's session and is sent nothing. This fits the third case of creating a
conversation as it is written, so AGENTS.md does not change.

## What was already there

- **The limit.** With [`limits_file`](../sessionpipe.md#limits-from-a-tier-1-file-opt-in),
  an errored turn can read as a rate limit, and its reset time is known when
  the session's own usage windows were reported. Without that file every error
  is unknown, and unknown starts nothing.
- **The route.** `loop.lane_routes`: up to eight headless Claude Code or Codex
  routes, used for lanes only. `lanes enable` shows them to the person with
  the folders, network access and caps.
- **The start.** `lanes spawn` from a person's terminal, with a brief, a base
  commit, a new branch and a worktree of its own.
- **The guards.** Running and daily caps, the load check, the stop check just
  before the start, and the unknown-outcome hold.
- **The return.** The lane's branch, handoff document and report, read with
  `lanes wait` and `lanes show`.

What was missing is the link: nothing told the person at the limit that they
had this, or gave them the command.

## Options

| | What starts the work | Fits the five cases? |
| --- | --- | --- |
| **A. Move the loop** to a headless route, as a handoff | A check | **No, not as written.** The first case names one kind of handoff, to a candidate with `bb.new_thread`, which creates a BB thread. Configuration also refuses fallbacks for an observed loop. The person's session would stop being the loop's session, and coming back would need a send to it |
| **B. A carry-on lane the person starts** (decided) | The person, with `lanes spawn` | **Yes**, the third case |
| **C. A carry-on lane a check starts**, once per limit, after a standing opt-in (not built) | A check | **No.** The third case says "No check or daemon starts a lane nobody requested" |

B comes first because it needs no new authority, and because C would use all
of it. A is not proposed: it gives up the session the person chose to work in.

## What was built

One step, in `status` (as its next step and as `carryOn` in JSON), `doctor`
(`lanes.carry_on`) and Studio's data (`carryOn`), when all of these hold:

1. the last check read the observed session at a rate limit, and that check is
   recent;
2. lanes are enabled and the loop has at least one lane route;
3. the loop is enabled, and not stopped, paused, held or completed;
4. no lane of the loop is running, requested or unknown.

```text
next step: The observed session is at a usage limit that resets at 2030-01-01T15:00:00Z.
  To carry on meanwhile, write a brief and start a lane on a route with its own limit.
  It starts from the last commit; uncommitted changes stay behind.
  Brief: /private/example/example-observed-carry-on.md (not written yet).
  Start it from a terminal of your own:
  looptender lanes spawn --id carry-on-1 --route lane-docs --repo /work/example-app
  --base HEAD --branch lt/carry-on-1
  --prompt-file /private/example/example-observed-carry-on.md
  -c /private/example/looptender.yaml
```

It is one line in `status`, so the command can be copied whole. With no known
reset time it says so. It is not shown once a known reset time has passed, nor
at a refusal, a restriction or an unknown error. The limit is read from the
check's structured record, never from its words.

- **Condition 2 does not hold:** the step says what is missing and gives no
  command (`needs_setup`).
- **Every lane route is at a limit Looptender has on record:** it says so and
  gives no command (`routes_spent`). Otherwise it names the first route that is
  not.
- **Studio** shows a ready command with a Copy button only on the local
  device with identifiers visible. The command names paths and a route.
  Copying it starts nothing.

It adds no configuration key, saved record, report or send. Looptender prints
the command and never runs it.

### A place for the brief

The brief is what a limited person is missing, so it has a fixed place:
`<loop name>-carry-on.md` beside the loop's configuration. `lanes enable` names
it, and the person can ask the session to keep it up to date while it works.
Looptender checks only whether the file is there and when it changed, so the
step can say "last changed …". It does not read it until the person runs the
command, which copies it as any lane's brief. The session needs its own
permission to write there; Looptender grants none.

## What the person is shown and must allow

- **Beforehand, once:** the tier-1 file, with what it holds; the lane routes;
  and the `lanes enable` review. All three exist.
- **At the limit:** the route by its name and the reset time. The person
  starts each lane, so each start is its own permission.
- **The brief is the person's.** Looptender does not read the session, so it does
  not know the task. The person writes the brief, or asks the session to keep
  [one up to date](#a-place-for-the-brief) before it reaches a limit.
- **The account is the person's to choose.** Looptender does not know which
  account the observed session uses. A lane route on the same account would
  probably meet the same limit, so the step says "a route with its own limit"
  and does not claim that any route has one.
- **Uncommitted work stays behind.** The lane starts from a commit. The step
  and the docs say so.

## How the work returns

The loop's session never changed, so nothing switches back. The lane ends with
a branch and a handoff document. After the reset the person opens their session
and asks it to read `looptender lanes show … carry-on-1`, then reviews and
merges the branch as they would any lane's. Looptender does not merge, and
sends the observed session nothing about the lane.

On a loop with `send: wake_only`, a running lane counts as child work, so the
session is not given an idle wake while the lane works. Once the lane ends, the
ordinary idle wake can come, or the
[one wake after the limit resets](../sessionpipe.md#one-wake-after-a-limit-resets).
Neither mentions the lane; that would be stage 4, which is not built.

## If the person types in the observed session meanwhile

Nothing breaks, and nothing is stopped. The lane has its own worktree and
branch, so the two do not write the same files. They can do the same work
twice, or make changes that conflict when the branch is merged. Looptender
cannot tell, because it reads neither session. `status` already shows the
running lane. The step disappears once a check sees the session working again.

Looptender does not stop the lane because the session is back: the person
started it, and half-finished work is worth less than a finished branch.

## When the outcome is unknown

The existing lane rule applies. A start that cannot be confirmed is an
`unknown` lane. It holds its slot, counts toward both caps and is never started
again. Condition 4 then hides the step, so Looptender does not suggest a second
start while the first may be running. The person looks at the lane with
`lanes show` first. There is still no command that releases an unknown lane.

An unknown state of the *session* is not a limit, and shows no step.

## AGENTS.md

**For what was built: no sentence changes.** A person requests the
lane with `lanes spawn`, which is the third case.

Option C would change one sentence. Today it begins:

> No check or daemon starts a lane nobody requested; a request names only one
> of the loop's own repositories, …

It would begin:

> No check or daemon starts a lane nobody requested, except one carry-on lane
> for each usage limit of an observed session, where a person turned that on
> for the loop after a review of its route, repository, brief and caps: the
> loop's supervisor starts it only at a structured usage limit, under the same
> control-record check, caps and unknown-outcome rule as a requested lane; a
> request names only one of the loop's own repositories, …

This page does not ask for that change. It is worth asking for only if people
use the first version and the limits they miss are the ones at night.

## Not in this design

- An editor extension, or an adapter for each editor or harness.
- Reading the observed session's transcript, folder or account.
- Any send to the observed session, or any lane through Sessionpipe.
- Lanes for an observed Codex or other session: today `lanes enable` accepts
  an observed Claude Code session only, so this step covers only that.

## Still open

- The VS Code trial started ordinary lanes. Starting a carry-on lane during
  a real observed usage limit remains unverified.
- Whether the branch `lt/carry-on-N` already exists is not checked: if it does,
  `lanes spawn` refuses, starts nothing and says so.
