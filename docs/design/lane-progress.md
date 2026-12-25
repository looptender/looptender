# Lane progress for coordinator loops

Since v0.5.0, opt-in, fixture-tested only.

## The gap

`loop.limits.no_progress_timeout` holds a loop when the Git fingerprint of `progress.repositories` has not changed for the timeout. A [coordinator](../glossary.md) does not commit in its own checkout. Its lanes do the work, in their own conversations and worktrees, and their pull requests merge on the remote.

A coordinator loop was held at "3 days without Git progress of 24h" on a day its lanes merged many pull requests. A person's Resume then held it again at once, because nothing the timeout reads had changed.

## What counts

With `progress.lanes: true`, these count as lane activity:

| Activity | Source | When |
| --- | --- | --- |
| A lane started | the adapter's complete, verified list of direct lanes (`DirectChildren`; BB today) | a lane not on this record's list appears already `active` |
| A lane finished a turn | the same list | a lane `active` at the previous check is `idle` now |
| A Looptender lane started | the loop's `lanes.json` | its `spawnedAt` |
| A Looptender lane finished | the loop's `lanes.json` | its `settledAt`, for `settled` and `no_handoff`; taken from the turn's own end time when its record has one |

None of the following counts:

- a lane in error, or an errored lane being retried;
- an idle lane being woken;
- a lane stopped by a person;
- a lane that appears idle, pending or stopping;
- a lane that left the list (archived) and came back;
- a lane that is only working.

Only structured state is read: execution states, lane records and turn-end times. No transcript, message text, handoff text or pull request is read.

These sources were left out on purpose:

- **Lanes' worktrees.** A Looptender lane's worktree belongs to a tracked repository, so the Git fingerprint already covers it. Reading a BB lane's worktree would be new reach.
- **Remote refs.** Only a fetch would show a merged pull request, and looptender does not fetch.
- **BB's child outcome notices.** The change in the lane list that comes with a notice is the structured fact; the notice adds nothing.

## The bound

Counting a lane turn as progress, with no limit, would remove the bound. A coordinator that only asks a lane "status?" at every wake makes the lane finish a short turn each time. The same happens with a lane stuck polling itself, or with spawning throwaway lanes. Any of these would reset the timer forever.

Lane activity therefore never resets the timer. It may only **extend** it, under two rules:

- **At most once per window.** An extension happens only at a check where the timeout is reached. It needs activity newer than the last change and within the last timeout, and it moves the timer to that activity. So the next extension is at least one timeout away.
- **A hard cap between Git changes.** `progress.lane_extensions` (default 3, at most 20) extensions are allowed before Git progresses again. When they are spent, the loop holds as it would without the key. Git progress here is exactly what resets the timer: a check whose fingerprint of `progress.repositories` differs from the previous check's, for the same repository list. That includes a Looptender lane's commits in a tracked repository. An edit to the repository list renews nothing, but the next movement in the new list does.

A loop with `progress.lanes` therefore holds after at most `lane_extensions + 1` timeouts without Git progress, whatever its lanes do. When a worktree Git could not read defers a hold, add at most `progress.unread_worktree_checks − 1` check intervals in all: [deferrals](unread-worktrees.md#the-rule) have their own budget, renewed only by Git movement and never by an extension, so the two do not stack beyond `(lane_extensions + 1) × no_progress_timeout + (unread_worktree_checks − 1) × check interval`. The default of 3 lets a coordinator with a 24h timeout run up to four days on lane activity alone. That is longer than the real held coordinator needed, and short enough to catch a coordinator its lanes keep busy without anything landing. Table tests cover a flapping lane, a poke-and-reply loop, a self-waking lane and throwaway spawns. Each one ends in a hold within that bound.

Stall nudges and the hung-turn rule are not changed: they count from the last Git progress, which the record keeps apart from the extended timer, so an extension does not move them.

## The record and when it counts

`lane-progress.json` holds:

- an identity of the target and its session;
- when this continuous record began;
- the last lane list, as hashed keys and states;
- lanes that left the list, with when they left; when the list and these together would pass 200, the oldest that left are dropped first, and a list that cannot fit at all grants nothing and leaves the record as it was;
- the newest lane activity it has seen;
- the check that held the loop;
- the extensions used, when the last one was made, the time of the last Git progress before them, and when a check last saw Git progress.

Every ordinary observation rewrites it, when the timeout is on.

The record is a fresh start that grants nothing when any of these holds:

- it names another target or session, as after a handoff, a successor taking over, or lanes re-parented to another coordinator;
- it is older than two check intervals plus one check's time budget, which covers a gap while the key was off;
- it cannot be read.

A fresh start keeps the count of extensions used, so changing the target or switching the key off and on does not renew it. Looptender lanes count only from the start of the current record.

The one exception to the age rule is the record written by the check that held the loop, as long as no progress check has run since. A Resume that does not [renew the limit](../operations.md#a-persons-resume-renews-the-no-progress-limit), however long after, compares the lanes against it. A person's Resume of this hold starts a fresh period instead (from v0.6.0): the extensions used stay used, and a lane that finished before the Resume no longer extends the timer. A lane that finished during the hold counts if it finished within the last timeout. A Looptender lane counts at its real end time.

## What the check before a hold writes

When the timeout is reached, the check first looks for activity in its records. Only if they show none does it do the following:

1. **Busy check.** It runs the busy check (`loop.yield`) and yields if that reports other work. A yield holds nothing and reads nothing.
2. **Settle Looptender lanes.** It settles them, writing `lanes.json`: each finished lane gets its state, and `settledAt` from its turn's end time where the turn record has it, otherwise the check's time.
3. **Read the lane list.** It reads the direct-lane list from the adapter (`AssignmentChildren`). This read changes nothing on the provider's side.
4. **Write the records.** It writes `lane-progress.json` with that list. If activity extends the timer, it writes `lane-progress.json` with the extension counted first and `progress.json` after, so a failed write never leaves an extension on the timer that was not counted.
5. **Hold if nothing counted.** It marks the record as taken at the hold.

Nothing is sent. A read that fails, is incomplete or comes too late grants nothing.

## Who gets it

It is off by default. Existing configurations behave exactly as before: a no-progress timeout is a bound a person chose, and widening what extends it is theirs to decide.

- **New setup:** `init --lane-progress` writes `progress.lanes: true`. Without the flag the key is not written.
- **Continuing a loop:** a loop set up with `--succeeds`, including a handoff successor, carries the continued loop's `lanes` and `lane_extensions` and nothing else.
- **Upgrade and rollback:** a binary from before these keys refuses a configuration that sets them. Remove them before going back (see [upgrading and rolling back](../operations.md#upgrading-and-rolling-back)).

## What a person sees

- **The hold reason** reads `no Git progress within loop.limits.no_progress_timeout, and no lane started or finished a turn; …`, or `…, and the lane extensions allowed without Git progress (progress.lane_extensions) are spent; …`. Both keep the `no Git progress within` prefix that history classifies by.
- **`status`** prints `last Git progress <time>; extended by lane activity until <time> (a lane finished a turn); lane extensions 1 of 3 used since the last Git progress`.
- **`status --json`** adds `lanes`, `changedBy`, `laneExtensions` (`used`, `max`), `gitChangedAt` and, while an extension is in force, `extendedUntil` to `progressAllowance`. The limit counts from `changedAt` plus any excluded time (`heldNs`, from v0.6.0). `changedBy` is one of:
  - `git`: a Git change or the start of the count;
  - `lane_started` or `lane_finished`;
  - `looptender_lane_started` or `looptender_lane_finished`;
  - `unknown`.
- **Studio** names the row **Time without Git or lane progress**, with `last: …`, how long ago Git progressed while an extension is in force, and `lane extensions n of m`. Needs you and the history label say lanes count.

## Not covered

- No live coordinator has run with the key.
- The [no-progress flag](../dock.md#the-no-progress-flag) still counts Git changes only.
- Adapters other than BB do not list direct lanes. For them, only Looptender lanes count.
- A lane that starts and finishes between two checks is not counted for that turn.
- A BB lane's turn that ended during a hold is dated at the check that saw it, because BB's list gives no end time.
