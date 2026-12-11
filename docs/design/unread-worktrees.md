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
- **Bounded.** At the check where every unread worktree has been unread for `unread_worktree_checks` checks in a row (default **3**), each is treated as unchanged and the hold is taken, with a reason that says so. Holds are also deferred at most `unread_worktree_checks − 1` times since the last Git progress, whichever worktrees are unread, so worktrees that take turns being slow cannot defer it longer.

So a loop runs at most `unread_worktree_checks − 1` check intervals longer without progress than it would with every worktree readable. With the default of 3 and a five-minute interval that is ten minutes. Before this change such a loop was not supervised at all.

The rule is one pure function, `decide.UnreadHold`, with table tests:

| Timeout reached | Unread now | Some unread worktree is short of the bound in a row | Deferrals since the last Git progress | Result |
| --- | --- | --- | --- | --- |
| no | any | any | any | no hold |
| yes | none | – | any | hold |
| yes | some | yes | fewer than bound − 1 | defer the hold |
| yes | some | yes | bound − 1 | hold, unread treated as unchanged |
| yes | some | no | any | hold, unread treated as unchanged |

An unread record that cannot be read grants nothing: the hold is taken as if the bound were spent.

## Bounding the cost

- **One budget per check.** Listing every repository's worktrees and reading every worktree share the check's existing 60-second Git budget. A single worktree's reads (log, status and diff together) get at most 20 seconds of it. Worktrees are read four at a time, in a stable order: repositories as configured, worktrees as `git worktree list` lists them. When the budget is spent the rest are unread for that check and the check goes on.
- **Backoff.** A worktree whose own reads timed out is left out of the next checks while it keeps timing out: of none after the first time, one after the second, three after the third and seven after that, so a slow volume costs at most one worktree slot every eighth check. A worktree left out is unread at that check, and its run unread keeps counting. A worktree cut off by the budget or failing for another reason is tried again at the next check.
- A repository whose worktrees cannot be listed at all still fails the check, as before: without the list no worktree can be named.

## What the person sees

Positions are 1-based everywhere and follow the configuration: "repository 2 of 3 in progress.repositories" is the second entry of the list as written, and "worktree 5 of `git worktree list`" counts the main worktree as 1. Before this change one of the two paths numbered repositories in sorted order.

- `status` prints one `git:` line per unread worktree, with its path, its repository, why, and for how many checks in a row.
- `doctor` warns `progress.worktree_unread` when the same worktree has been unread for `unread_worktree_checks` checks or more, with its path and what to do: check that its volume answers, move it to a faster disk, or remove it with `git worktree remove` when it is no longer used.
- `runs.jsonl` (the run log) carries `extra.unreadWorktrees` with the path, code, positions and the run.
- The tick output, `state.json`, the check's reason and warnings, error reports, webhooks, the panel and Studio name the worktree by its positions only, never its path. A deferred hold says "the no-progress hold is deferred: N worktree(s) could not be read; see status". A hold taken at the bound says the unread worktree was treated as unchanged.

## The record

`git-unread.json` in the state directory holds, for each unread worktree, a hashed key, its path, positions, code, how many checks in a row it has been unread, how many of those were its own timeouts and how many checks backoff still leaves it out, plus the deferrals since the last Git progress. It is a file of its own, so the state format does not change and an older build ignores it. An older build reading the same loop fails the whole check on the worktree as before. The record a newer build finds after that can only make a hold come sooner, never later.

## Left out on purpose

- **Skipping worktrees on removable or network volumes.** Not done, silently or otherwise: such a worktree is exactly where a lane's work may be. No configuration key fits today. A person who wants it left out can move the worktree, or list only the repositories whose worktrees should count in `progress.repositories`. A per-path exclusion would be a separate, reviewed configuration key.
- **Reading the unread worktree with a longer timeout.** The budget is per check; a longer single timeout would bring back the cost of one slow worktree times the number of checks.
