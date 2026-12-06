# Lane disk

Lanes leave worktrees and build caches behind. Each lane that builds code
fills a cache, and a lane's worktree stays on disk after its pull request is
merged. With many lanes this adds up to many gigabytes. Two things keep it in
hand: lanes share one build cache per language
([shared build caches](coordinating-lanes.md#share-build-caches-across-lanes)),
and a person frees what finished lanes left behind.

## Inventory: what the lanes use and what could be freed

```sh
looptender lanes inventory -c /private/example-loop/looptender.yaml
looptender lanes inventory -c /private/example-loop/looptender.yaml --json
```

It lists, for a loop whose primary is a BB thread, every direct lane, the
worktrees of the progress repositories that a lane works in, and the caches in
each lane's thread storage, with sizes, the total used and the total that could
be freed. It reads the same BB metadata and Git state as
[`transfer inventory`](transfer.md#inventory-what-a-move-involves), plus one
`gh pr list` per progress repository, run in that repository.

A worktree is **reclaimable** only when all of these hold:

- every thread working in it is an idle lane of this loop: not the loop's own
  thread, and not a lane that is active, starting, stopping or in error;
- it is not the repository's main worktree, and it is not locked or missing;
- `git status` shows no changed and no untracked files in it;
- its branch has no open pull request and has a merged or closed one;
- its commit is that pull request's head, or is already in the comparison base,
  so nothing on it is unpushed.

A lane is reclaimable when its worktree is, and then so are its caches. Caches
are only the directories named `gocache`, `npm-cache` and `pip-cache` directly
in the lane's thread storage, the fallback names lanes are told to use. Thread
history, transcripts, notes and memory are never counted and never removed.

When pull request state cannot be read, nothing in that repository is
reclaimable and the inventory says it is incomplete (exit status 1). Sizes are
allocated space, each file counted once even when hard-linked into several
trees. The reclaimable total leaves out files with another hard link, which
removing a worktree or cache would not free, so it is a lower bound. A size
that could not be read in full is shown as "at least". The thread storage
directory defaults to the parent of `$BB_THREAD_STORAGE`, else
`~/.bb/thread-storage`; `--thread-storage` names another.

The inventory removes, fetches and writes nothing. looptender never fetches,
so "in the base" is only as fresh as the last fetch or push a person made.
