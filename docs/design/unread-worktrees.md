# Worktrees Git could not read in time

Unreleased, fixture-tested only.

## The gap

`loop.limits.no_progress_timeout` and the stall rules read the Git fingerprint of every worktree of every repository in `progress.repositories`. Until this change, one worktree that Git could not read failed the whole check: "could not verify Git progress: … did not answer Git in time; no automatic provider work".

A coordinator loop tracked three repositories, one of them with about a hundred worktrees. One clean worktree on a busy external volume took over 30 seconds to answer `git status`. Every check failed whole for about two hours, so the loop was not supervised at all: no wake, no limit handling, no handoff. The message also named the repository by its place in a sorted list and the worktree without a path, so the person could not find it.

## The rule

A worktree whose read does not finish (it timed out, the check's Git budget ran out before it, Git or the file system failed on it, Git marks it prunable while its directory exists, or it was left out by backoff) is **unread** at that check. Everything else in the check runs as before: observing the session, limits, stop and pause, wakes, nudges, handoffs and lanes. Stop and pause still win on the next check, before any Git read.

An unread worktree is neither progress nor absence of progress:

- **Not progress.** It keeps the digest it had at its last read, so it can never reset the no-progress timer, the stall timer or the nudge count. A worktree never read before is left out, as before, and counts only once it is read.
- **Not absence of progress.** When the no-progress timeout is reached at a check where a worktree is unread, the loop might have progressed there. The hold is **deferred**, not taken, while that worktree has been unread for fewer than `progress.unread_worktree_checks` checks in a row.
- **Bounded.** At the check where every unread worktree has been unread for `unread_worktree_checks` checks in a row (default **3**), each is treated as unchanged and the hold is taken, with a reason that says so. Holds are also deferred at most `unread_worktree_checks − 1` times since Git last moved, whichever worktrees are unread, so worktrees that take turns being slow cannot defer it longer.
- **Only Git movement renews the deferrals.** The count of deferrals starts over only at a check whose fingerprint of `progress.repositories` differs from the previous check's for the same list: the same Git movement that resets the timer and renews [lane extensions](lane-progress.md#the-bound). A lane extension, the credit for time offline and the credit for time no check ran all move the timer, but none of them renews the deferrals. Otherwise a deferral could keep a loop alive until late lane activity arrived, the extension that followed would renew the deferrals, and the two would stack without end.

So a loop runs at most `unread_worktree_checks − 1` check intervals longer without Git progress than it would with every worktree readable. With the default of 3 and a five-minute interval that is ten minutes. Before this change such a loop was not supervised at all.

**With `progress.lanes`.** Lane extensions and deferrals each have their own budget between two Git movements, and neither renews the other. Each extension happens at a check where the timeout is reached, at most one timeout after the activity it moves the timer to; deferrals can only push such a check later by one interval each, and there are at most `unread_worktree_checks − 1` of them in all. A coordinator loop therefore holds at most `(lane_extensions + 1) × no_progress_timeout + (unread_worktree_checks − 1) × check interval` after Git last moved. With the defaults, a 24-hour timeout and a five-minute interval, that is four days and ten minutes. A test drives a lane that flips every two and every four checks while worktrees take turns being unread, and checks the hold comes within that sum; with a count renewed by each extension it came two hours late in a one-hour, half-hour-interval setup.

The rule is one pure function, `decide.UnreadHold`, with table tests:

| Timeout reached | Unread now | Some unread worktree is short of the bound in a row | Deferrals since Git last moved | Result |
| --- | --- | --- | --- | --- |
| no | any | any | any | no hold |
| yes | none | – | any | hold |
| yes | some | yes | fewer than bound − 1 | defer the hold |
| yes | some | yes | bound − 1 | hold, unread treated as unchanged |
| yes | some | no | any | hold, unread treated as unchanged |

The same function, `decide.UnreadDeferrals`, starts the count over when Git moved and spends it when the record is unknown; the check applies it as soon as progress is observed, so a check that ends early (a yield) still renews or spends it.

A record that cannot be read grants nothing: the deferrals are spent until Git next moves. A **missing** record grants nothing either once the loop's progress record shows an earlier check, because a check that reads progress always leaves the record behind, even with nothing unread. Only a fresh loop, whose first progress check this is, starts without one. Deleting the record therefore makes a hold come sooner, not later. A loop upgraded from a build without this record spends its deferrals at its first check and gets them back when Git next moves.

## Bounding the cost

- **One budget per check.** Listing every repository's worktrees and reading every worktree share the check's existing 60-second Git budget. Every repository is listed first (`git worktree list` only); then each worktree is checked and read by one of four workers. A worktree's own limit is 20 seconds for all of it together: the check that its directory exists, then log, status and diff. A git command killed at a limit is given up to 2 more seconds to exit, so a worktree can hold a worker for about 22 seconds and the budget can run about 62. When the budget is spent the rest are unread for that check and the check goes on.
- **A hung directory check is the worktree's own.** The check that a worktree's directory exists runs inside that worktree's 20 seconds, in the worker, not while listing. A hung mount therefore makes that worktree unread (and timed out, so backoff starts); it cannot use up the budget before the other repositories are listed. A worktree left out by backoff is not looked at at all.
- **Own timer, not the budget.** A worktree is *timed out* only when its own 20 seconds ran out, and only then does backoff count it. A worktree whose read was cut short because the shared budget ran out, or that was never started, is *reading unfinished* and is tried again at the next check.
- **Rotating start.** Worktrees are read in a stable order (distinct repositories as configured, worktrees as `git worktree list` lists them), but each check starts where the last one stopped: the record keeps the first worktree the last check left reading unfinished, and the next check starts there and wraps around. When slow worktrees use up the budget, the ones after them are read at the next check instead of never. A test with seven worktrees, four of them hanging and a budget that fits three, reads every worktree within six checks.
- **Backoff.** A worktree whose own reads timed out is left out of the next checks while it keeps timing out: of none after the first time, one after the second, three after the third and seven after that, so a slow volume costs at most one worktree slot every eighth check. A worktree left out is unread at that check, and its run unread keeps counting. A worktree cut off by the budget or failing for another reason is tried again at the next check.
- **No process left behind.** On Linux, macOS and the BSDs each git command runs in a process group of its own, and a timeout kills the whole group, so hooks git starts (an `fsmonitor` hook, for one) and their children end with it. A test makes a worktree's `core.fsmonitor` hook sleep and checks that neither the hook nor its child outlives the read; without the group kill both do. On Windows only git itself is killed: a hook's children may outlive it until they end on their own. Taking them down too would need a job object, left for a separate change.
- A repository whose worktrees cannot be listed at all still fails the check, as before: without the list no worktree can be named.

## What the person sees

Positions are 1-based everywhere and follow the configuration: "repository 2 of 3 in progress.repositories" is the second distinct entry of the list as written (a repository listed twice, as `repo` and `repo/`, counts once), and "worktree 5 of `git worktree list`" counts the main worktree as 1. Before this change one of the two paths numbered repositories in sorted order.

- `status` prints one `git:` line per unread worktree, with its path, its repository, why, and for how many checks in a row.
- `doctor` warns `progress.worktree_unread` when the same worktree has been unread for `unread_worktree_checks` checks or more, with its path and what to do: check that its volume answers, move it to a faster disk, or remove it with `git worktree remove` when it is no longer used.
- `runs.jsonl` (the run log) carries `extra.unreadWorktrees` with the path, code, positions and the run.
- The tick output, `state.json`, the check's reason and warnings, error reports, webhooks, the panel and Studio name the worktree by its positions only, never its path. A deferred hold says "the no-progress hold is deferred: N worktree(s) could not be read; see status". A hold taken at the bound says the unread worktree was treated as unchanged.

## The record

`git-unread.json` in the state directory holds, for each unread worktree, a hashed key, its path, positions, code, how many checks in a row it has been unread, how many of those were its own timeouts and how many checks backoff still leaves it out, plus the deferrals since Git last moved and the worktree the next check starts at. Every check that reads progress writes it, also when nothing is unread. It is a file of its own, so the state format does not change and an older build ignores it. An older build reading the same loop fails the whole check on the worktree as before. The record a newer build finds after that can only make a hold come sooner, never later.

## Left out on purpose

- **Skipping worktrees on removable or network volumes.** Not done, silently or otherwise: such a worktree is exactly where a lane's work may be. No configuration key fits today. A person who wants it left out can move the worktree, or list only the repositories whose worktrees should count in `progress.repositories`. A per-path exclusion would be a separate, reviewed configuration key.
- **An agent can make its own worktree unread**, for example with a worktree-local `core.fsmonitor` hook that sleeps. That buys at most the deferrals above, once per Git movement, and the worktree's work is not seen meanwhile; it cannot keep a loop alive longer.
- **Reading the unread worktree with a longer timeout.** The budget is per check; a longer single timeout would bring back the cost of one slow worktree times the number of checks.
