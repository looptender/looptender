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
- `git status` shows no changed and no untracked files in it (changes inside a
  submodule are not counted). A named pipe in place of a `.gitignore` or
  `.gitattributes` file would keep Git waiting: a count still running after
  one second looks for one, stops, and the reason names it;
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
removing a worktree or cache would not free, so it is a lower bound. On Windows
a size is the file's length and hard links are not recognized: a linked file is
counted once per path and stays in the reclaimable total, so that total can be
too high. A size
that could not be read in full is shown as "at least". The thread storage
directory defaults to the parent of `$BB_THREAD_STORAGE`, else
`~/.bb/thread-storage`; `--thread-storage` names another.

The inventory removes, fetches and writes nothing. looptender never fetches,
so "in the base" is only as fresh as the last fetch or push a person made.

## Cleanup: a person frees what the inventory lists

```sh
looptender lanes cleanup -c /private/example-loop/looptender.yaml            # dry run
looptender lanes cleanup -c /private/example-loop/looptender.yaml --request  # ask a person
```

The inventory, this command and the approval of a request refuse a
configuration that changed in a folder the loop's agent may write, or whose
record cannot be read; see
[where the configuration may live](configuration.md#where-the-configuration-may-live).
Nothing is removed then, and a filed request stays pending. It can still be
rejected.

Without `--request` the command is a dry run: it lists the reclaimable
worktrees and caches, with sizes and the total, and changes nothing.

`--request` files those exact items as a pending request in looptender's
panel, beside the [handoff requests](operations.md#pending-handoff-requests-approved-in-the-panel-unreleased). Filing removes nothing,
and any caller may file one, an agent included. The request is bound by a
digest to the items it lists and expires after 24 hours.

Only a person approves it, in the same way as other person-only actions: in
a panel started outside BB (no BB thread or supervisor marker), from a window a
person opened, through a review and then a confirmation. A panel that a
conversation started, or a window opened by one, cannot approve it; anyone may
reject it. The review shows the thread storage directory, the number of
worktrees and caches, and the full path, branch, pull request and size of up
to eight worktrees (then how many more); it does not show cache paths.
The loop the request names must be registered with that configuration and
state directory, or the panel refuses it; the request's sizes must add up to
its total. On approval the panel reads the lanes again, without sizes, and frees
only the listed items that are still reclaimable; a worktree also needs the
same commit, branch and lanes working in it as in the request:

- a worktree with `git worktree remove`, never with `--force`, so Git itself
  also refuses one with changed or untracked files or one that is locked. Git
  does remove the worktree's **ignored** files with it, such as a local `.env`
  or git-ignored build output; neither the inventory nor Git counts them as
  changes. The branch and its commits stay in the repository. The worktree is
  removed through the loop's configured progress repository, not a path the
  request names. Git hooks and file-system monitors are not used. Of the
  content filters, only those in the person's own global or system Git
  settings, such as Git LFS after `git lfs install`, run, and only when they
  [stand alone](native-lanes.md#content-filters-that-stand-alone). A filter set
  only in the repository is turned off, so Git may keep a worktree whose
  filtered files were touched or just checked out. A worktree is kept, with
  the reason, when:

  - Git needs a personal filter that does not stand alone;
  - its Git folder names another shared Git folder than the repository's
    (`commondir`);
  - it has [settings of its own](https://git-scm.com/docs/git-worktree#_configuration_file)
    (`config.worktree`) other than those for a sparse checkout;
  - a Codex agent of the loop can write
    [the repository's Git folder](native-lanes.md#git-folder-outside-the-sandbox);
    here the folder of each of the loop's Codex threads counts as writable too.
    BB does not report such a thread's sandbox, so for content filters
    Looptender assumes that it can write the temporary folders (`/tmp` and
    `$TMPDIR`), and the reason says so;
  - it has a checked-out submodule, which Git itself refuses to remove;
- a cache directory, after checking again that it is a real directory named
  `gocache`, `npm-cache` or `pip-cache` in a lane's thread storage.

Anything that changed since the request is kept, and the result names each
kept item and why. Thread history, transcripts, notes and memory are never
touched. A lane whose worktree is removed can no longer continue in it.

### What a request keeps

A filed request is saved in `handoff-requests.json` in the panel's state
directory, private mode `0600`, with the other
[pending handoff requests](operations.md#pending-handoff-requests-approved-in-the-panel-unreleased).
It holds the loop's name, display name, configuration path and state
directory, a digest of its controls, the BB thread that filed it (when one
did), when the lanes were measured, the used and reclaimable totals, the
thread storage directory, and for each item its full path and size; for a
worktree also the lane threads working in it, its repository path, branch,
commit and pull request number, and for a cache the lane thread it belongs to. A
pending request is dropped after 24 hours, and an approved or rejected one an
hour after it was decided. The panel's card shows the loop, the size and the number of worktrees and
caches, and the thread that filed the request only when identifiers are
shown; the paths appear in the review a person opens. The command's own
output, with or without `--json`, prints the paths to whoever runs it. The
request is never sent anywhere. The only network use is the read-only
`gh pr list` in each progress repository, run when the lanes are measured
(inventory, dry run, `--request`) and again on approval.

## In the panel

While a lane cleanup request is pending, the overview shows two numbers:
**lane disk**, what the lanes used, and **reclaimable**, what the request
would free. Reclaimable is added up from the worktrees and caches the pending
requests list, each path once, never from a request's own total; lane disk is
the latest request of each loop. Hovering
either one shows when they were measured. They are the request's measurement,
not a live reading: the panel never runs `gh` or measures a disk to show them.
With no request pending, neither number is shown; run
`looptender lanes cleanup --request` to measure again. The request's card
below them is where a person approves or rejects it. Studio's snapshot
carries the same totals as `laneDisk` (from v0.6.0), and Studio shows them on
one line under **To review**.
