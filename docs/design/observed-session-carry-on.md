# Carrying on when an observed session reaches its limit

Status: **proposed on 2027-01-01, nothing built.** This is stage 7 of the
[Sessionpipe parity design](sessionpipe-parity.md#5-staged-order), which asked
for a page of its own. What follows is read from the code and docs on `main`;
none of it was run.

## The problem

A loop on a BB thread that reaches a usage limit moves to the next route. A
loop that observes a session through Sessionpipe waits. Since stage 5 it can
say so, with the reset time when Sessionpipe reported one, and that is all: the
work stops until the window resets.

**Recommendation:** a *carry-on lane*. When the observed session is at a limit,
Looptender shows the person one command that starts a
[Looptender lane](../native-lanes.md#lanes-for-an-observed-coordinator) on a
route they configured. The person runs it. The observed session stays the
loop's session and is sent nothing. This fits the third case of creating a
conversation as it is written, so AGENTS.md does not change.

## What `main` already has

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

What is missing is the link: nothing tells the person at the limit that they
have this, or gives them the command.

## Options

| | What starts the work | Fits the five cases? |
| --- | --- | --- |
| **A. Move the loop** to a headless route, as a handoff | A check | **No, not as written.** The first case names one kind of handoff, to a candidate with `bb.new_thread`, which creates a BB thread. Configuration also refuses fallbacks for an observed loop. The person's session would stop being the loop's session, and coming back would need a send to it |
| **B. A carry-on lane the person starts** (recommended) | The person, with `lanes spawn` | **Yes**, the third case |
| **C. A carry-on lane a check starts**, once per limit, after a standing opt-in | A check | **No.** The third case says "No check or daemon starts a lane nobody requested" |

B comes first because it needs no new authority, and because C would use all
of it. A is not proposed: it gives up the session the person chose to work in.

## The smallest first version

One new step, shown by `status`, `doctor` and Studio when all of these hold:

1. the last check read the observed session at a rate limit;
2. lanes are enabled and the loop has at least one lane route;
3. the loop is enabled, and not stopped, paused, held or completed;
4. no lane of the loop is running, requested or unknown.

```text
next: the observed session is at a usage limit that resets in 3h10m. To carry on
      meanwhile, write a brief and start a lane on a route with its own limit:
      looptender lanes spawn -c /private/example/looptender.yaml --id carry-on-1 \
        --route lane-docs --repo /work/example-app --base HEAD \
        --branch lt/carry-on-1 --prompt-file BRIEF.md
```

With no known reset time, the line says so instead of giving one. When lanes
are not enabled, or there is no lane route, it points to the setup section. At
a refusal, a restriction or an unknown error it is not shown.

It adds no configuration key, saved record, report or send. Looptender prints
the command and never runs it.

## What the person is shown and must allow

- **Beforehand, once:** the tier-1 file, with what it holds; the lane routes;
  and the `lanes enable` review. All three exist.
- **At the limit:** the route by its name and the reset time. The person
  starts each lane, so each start is its own permission.
- **The brief is the person's.** An observed loop has no prompt and Looptender
  does not read the session, so it does not know the task. The person writes
  the brief, or asks the session to keep one up to date before it reaches a
  limit.
- **The account is the person's to choose.** Looptender does not know which
  account the observed session uses. A lane route on the same account would
  probably meet the same limit, so the step says "a route with its own limit"
  and does not claim that any route has one.
- **Uncommitted work stays behind.** The lane starts from a commit. The setup
  docs must say this: changes in the session's folder that were not committed
  are not in the lane.

## How the work returns

The loop's session never changed, so nothing switches back. The lane ends with
a branch and a handoff document. After the reset the person opens their session
and asks it to read `looptender lanes show … carry-on-1`, then reviews and
merges the branch as they would any lane's. Looptender does not merge, and
sends the observed session nothing about the lane.

On a loop with `send: wake_only`, a running lane counts as child work, so the
session is not given an idle wake while the lane works. Once the lane ends, the
ordinary idle wake can come. It does not mention the lane; that would be
stage 4, which is still held.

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

**For the recommended version: no sentence changes.** A person requests the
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

## Checks before it is called done

- Table tests for when the step appears: each of the four conditions failing
  alone; a limit with and without a reset time; refusal, restriction and
  unknown; an unknown lane.
- A test that the printed command parses and starts a lane with a stand-in
  agent.
- Still open after that: no real limited turn of an observed session has been
  seen, and no real observed session has started a lane.

## Question for the owner

Build option B as described, with no AGENTS.md change? **Recommended: yes.**
