# Lane progress for coordinator loops

Unreleased, fixture-tested only.

## The gap

`loop.limits.no_progress_timeout` holds a loop when the Git fingerprint of `progress.repositories` has not changed for the timeout. A [coordinator](../glossary.md) does not commit in its own checkout: its lanes do the work, in their own conversations and worktrees, and their pull requests merge on the remote. A coordinator loop was held at "3 days without Git progress of 24h" on a day its lanes merged many pull requests, and a person's Resume held it again at once, because nothing the timeout reads had changed. Stall nudges read the same fingerprint.

## What counts

With `progress.lanes: true`, a check counts as progress, besides a Git change:

| Evidence | Source | Counted when |
| --- | --- | --- |
| A lane started | the adapter's verified list of direct lanes (`DirectChildren`, complete) | a lane not in the previous verified list appears, in any state but error |
| A lane finished a turn | the same list | a lane listed `active` before is `idle` now |
| A Looptender lane started | the loop's `lanes.json` | its `spawnedAt` |
| A Looptender lane finished | the loop's `lanes.json` | its `settledAt`, for `settled` and `no_handoff` |

Nothing else counts. A lane that goes into error, an errored lane retried, an idle lane woken, a lane stopped by a person, a lane archived, and a lane that stays in one long turn are not progress. A coordinator that keeps waking with no lane starting or finishing is held as before. Only structured state is read: execution states and lane records. No transcript, message text, handoff text or pull request is read.

Left out on purpose:

- **Lanes' worktrees.** A Looptender lane's worktree is a worktree of a tracked repository, so the existing fingerprint already covers it when the repository is in `progress.repositories`. A BB lane's worktree is not known to looptender without new reach.
- **Remote refs.** A merged pull request changes a remote ref, which only a fetch would show. looptender does not fetch, and adding it is new reach for a weaker signal than a lane finishing.
- **Lane outcome notices.** BB's child outcome notice is a sequence on the coordinator's own thread; the roster change that comes with it is the structured fact, so the notice adds nothing.
- **A lane being active.** Counting a lane that is merely working would let one stuck lane keep a coordinator alive indefinitely. Only the start and the end of a turn count.

## How it is measured

The progress check still comes first in a check, before any observation of the session. It reads two local records: `lane-progress.json` (the last verified roster, as hashed lane keys and states, and the newest lane evidence a check saw) and `lanes.json`. When either holds lane evidence newer than the last change in `progress.json`, that change time moves forward to it. It never moves back, never past the last observation, and offline time is still credited as before.

When the timeout is reached on those records, a loop that counts lanes looks once more before it holds: it settles its Looptender lanes from their local turn records, and reads the direct-lane roster from the adapter if the adapter can list it (the same read-only listing the [assignment revalidation](../assignments.md) uses; BB today). New evidence clears the hold; an unreadable, incomplete or late read does not, since unknown evidence never grants time. So a person who resumes a loop after a lane has started or finished is not held again at once, and one who resumes with nothing new is.

After each ordinary observation, the check records the roster it saw and the lane evidence in it. Stall nudges use the same evidence: a lane starting or finishing a turn resets the nudge count and the time since progress, as a Git change does.

## Who gets it

Off by default. An existing configuration behaves exactly as before: a no-progress timeout is a bound a person chose, and widening what resets it is theirs to decide. Turning it on is one line, `progress.lanes: true`.

A new setup writes `progress.lanes: true`, because a new loop that has lanes is a coordinator and one that has none is not affected. `init --no-lane-progress` leaves it out. Setup does not guess from a loop's history whether it coordinates, and no command adds the key to an existing configuration.

A binary from before this key refuses a configuration that sets it.

## What a person sees

- A hold reads `no Git progress within loop.limits.no_progress_timeout, and no lane started or finished a turn; …`. It keeps the `no Git progress within` prefix that history and Studio classify by.
- `status` prints `last verified progress <time>, a lane finished a turn` (or which other evidence counted), and `status --json` adds `lanes: true` and `changedBy` to `progressAllowance`: `git` (a Git change or the start of the count), `lane_started`, `lane_finished`, `looptender_lane_started`, `looptender_lane_finished`, or `unknown` when the lane record cannot be read.
- Studio's limit row is named **Time without Git or lane progress** and adds `last: <evidence>`.

## Not covered

- No live coordinator has run with the key.
- The [no-progress flag](../dock.md#the-no-progress-flag) still counts Git changes only.
- Adapters other than BB do not list direct lanes; for them only Looptender lanes count.
- A lane that starts and finishes between two checks is counted once, as started.
