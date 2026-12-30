# Git for Codex lanes and Codex coordinators

Status: decided by the owner on 2026-12-14. Decisions 2, 3 and 4 (the
per-lane repository, the generated profile and lane network) are in
v0.6.0, behind [`lanes enable --lane-git`](../native-lanes.md#git-for-codex-lanes).
Decision 7 is also in v0.6.0. The read-only
[`lanes codex-profile --coordinator` command](../native-lanes.md#git-for-a-codex-coordinator)
prints a recommendation for a linked worktree. The person writes and selects
the profile. `lanes enable` reports only what the primary route declares in
`codex.extra_args`. Neither command verifies effective Git access.
Decision 6, a coordinator's
[`await-user` request file](../native-lanes.md#a-codex-coordinator-asks-for-a-person),
is in v0.6.0. Decision 5 (lane-only routes) remains pending. The facts
in section 1 were shown on 2026-12-14 with Codex 0.177.3's own sandbox on a
fictional repository; no model request was made and no real repository or
loop was touched.

## Decided 2026-12-14

The owner accepted every recommended answer in
[section 6](#6-questions-for-the-owner): "1133. Ok to all 7".

1. **Decision 4 of 2026-12-13 is withdrawn.** The repository's Git directory
   is never added as a writable root for a lane.
2. **Per-lane repository** for Codex lanes with Git, instead of a linked
   worktree. The AGENTS.md sentence on `lanes spawn` changes in the
   implementation pull request that needs it, and the owner sees its exact
   wording before that pull request merges.
3. **Looptender generates each lane's profile**, only after a person's opt-in
   at `lanes enable`, which shows the exact rules. Any AGENTS.md wording
   follows the same rule as in 2.
4. **Lane network is off by default**; a person may turn it on per loop, all
   or nothing.
5. **Lane-only routes**, never failover candidates, and when present the only
   routes lanes may use.
6. **A coordinator's await-user by request file** in the loop's request
   folder, adding only that hold.
7. **The coordinator's Git profile stays person-written**; Looptender only
   prints a recommendation and shows at enable whether one is present.

The rest of this document preserves the original proposal and sandbox
results. “Today” refers to the linked-worktree baseline at `584a19f1`.
The questions in section 6 are answered above. For current flags, origin
handling and the generated profile, see [Git for Codex lanes](../native-lanes.md#git-for-codex-lanes).

## Summary

A Codex lane as Looptender builds it today can edit files and write its
handoff, but cannot commit, fetch or push: its Git files are outside its
writable folders, and its network is off unless the person's own Codex
configuration turns it on. Adding the repository's Git directory as a
writable root, the answer decided on 2026-12-13 "if the trial needs it", is
worse than the problem: commits are still refused, while the repository's
hooks and config become writable.

The proposal:

1. **A per-lane repository.** `lanes spawn` makes a lane's working tree
   with its own Git directory inside the lane's folder, sharing the person's
   objects read-only, instead of a linked worktree of the person's
   repository. The lane can commit, branch and fetch there, and can write
   nothing in the person's repository at all.
2. **A per-lane permission profile that Looptender generates** at spawn from
   the lane's own paths, only when a person turned it on at `lanes enable`.
   It makes the lane's Git directory writable, except the files Git reads as
   configuration or runs as code.
3. **Network off by default.** The coordinator fetches the lane's branch from
   the lane's repository and pushes it. A person may turn lane network on
   per loop at enable.
4. **Lane-only routes**, listed at enable, never failover candidates, so a
   coordinator's own profile never reaches a lane and a lane route never
   becomes the coordinator's.
5. **A Codex coordinator's await-user through its request folder**, the
   folder it already writes lane requests to, instead of a writable state
   folder.

## 1. What a Codex lane can do today

### How it was shown

- **Binary:** the app-bundled Codex CLI 0.177.3, `codex sandbox`, which
  applies Codex's own macOS sandbox to a command without contacting a model.
- **The lane's shape**, from Looptender 584a19f1 (`LaneAgent` and
  `codexArgv`): working root the lane's worktree,
  `<state_dir>/native-lanes/<id>/worktree`, made by
  `git worktree add -b lt/docs -- <worktree> origin/main`; `-s workspace-write`;
  one added folder, `--add-dir <state_dir>/native-lanes/<id>/out`; the
  route's environment plus `LOOPTENDER_LANE_ID` and
  `LOOPTENDER_LANE_HANDOFF`.
- **Mapping to `codex sandbox`.** `codex sandbox` in 0.177.3 requires a named
  permission profile and ignores the older `writable_roots` setting once one
  is selected (shown). `codex exec -s workspace-write --add-dir D` selects no
  profile and adds `D` to the workspace roots (read in Codex's source,
  `core/src/config/mod.rs`, the `workspace_roots` construction). The probe
  therefore used a profile `extends = ":workspace"` with `D` writable. That
  this is exactly what `exec` applies is read from source, not run, because
  `exec` needs a model.
- **Isolation.** An empty fictional `CODEX_HOME` and `HOME`, `env -i`, a
  fictional repository with a bare local remote and a loopback `git daemon`
  standing in for a network remote, all under the lane's thread storage.
  Codex's sandbox cannot be applied inside the loopback-only `sandbox-exec`
  profile used for earlier checks (`sandbox_apply: Operation not permitted`,
  shown), so `codex sandbox` ran without it; the probes contacted only
  `127.0.0.1`, and `lsof` on the Codex process saw no socket during any run.
- **Controls.** Every allowed action has a refused counterpart in the same
  run, and every run ends with checks read outside the sandbox: the lane's
  branch, `main`, other branches, the person's hooks and config, and
  `git fsck`.

### Results

T is a lane exactly as built today. T-net is the same with network on, which
only the person's own Codex configuration can do. G is the repository's whole
Git directory as a writable root ([case 2 of the earlier design](lanes-every-provider.md#git-in-a-linked-worktree)).
L is a linked worktree with narrow grants. P is the proposed per-lane
repository.

| Action | T | T-net | G | L | P |
| --- | --- | --- | --- | --- | --- |
| Edit a file in the worktree | yes | yes | yes | yes | yes |
| Write `out/handoff.json` and `out/report.md` | yes | yes | yes | yes | yes |
| `looptender assignment handoff --draft` on it | yes | yes | yes | yes | yes |
| Write the lane's brief or turn record (control) | no | no | no | no | no |
| `git add`, `git commit` | **no** (`index.lock` in the person's `.git/worktrees/<name>`) | **no** | **no** (same) | yes | yes |
| Create another branch | no | no | **yes**, the ref is created | no | yes, in the lane's own repository |
| Move the person's `main` (control) | no | no | allowed (`update-ref` succeeded) | no | not reachable |
| `git fetch` into `FETCH_HEAD` | no | no | no | yes | yes (network on) |
| `git fetch` updating remote-tracking refs | no | no | no | no | yes (network on) |
| Push over the network (loopback) | no | the uncommitted base only | no | yes | yes (network on) |
| TCP to a loopback listener | no | yes | no | yes | yes; no with network off |
| Write the person's `.git/hooks` or `.git/config` (control) | no | no | **yes** | no | no |
| Rewrite `commondir` or `gitdir`, create `config.worktree` (control) | no | no | no | no | not present |
| Write `objects/info/alternates` (control) | no | no | **yes** | no | no |
| Delete an object in the person's repository (control) | no | no | **yes** | **yes**: `fsck` then reports missing objects | no |
| Write the lane repository's config, hooks, `commondir` or alternates (control) | – | – | – | – | no |

Raw output is kept with the lane that ran it; the table is complete for the
rows it shows.

What these mean:

- **A Codex lane today cannot commit.** Its settle still works: the handoff
  folder is writable and the handoff check runs. But its `head.commit` in
  the [lane record](../native-lanes.md#records) is always its
  base, and its work is uncommitted files in its worktree that someone
  outside the sandbox must commit.
- **The Git directory as a writable root (G) does not help.** Codex still
  refuses the worktree's admin folder inside it, so the commit fails, while
  hooks, config and alternates, which run or are read later outside any
  sandbox, become writable. Decision 4 of 2026-12-13 rested on the premise
  that this lets a lane commit; it does not.
- **Narrow grants on a linked worktree (L) work but leave the person's
  object store writable**, because a commit must write objects there, and
  write access includes deleting. A lane could destroy objects, including
  the person's unpushed work. Codex cannot grant create-without-delete.
- **A per-lane repository (P) does everything a lane needs** and leaves the
  person's repository read-only.

### Where the earlier work stands

#1105 and its docs do not claim that a Codex lane commits.
`TestCodexLanesForACodexCoordinator` uses a stand-in `codex` script that
writes the handoff and never runs Git. The pull request, `docs/native-lanes.md`
("Not yet") and `docs/design/lanes-every-provider.md` list committing and
pushing as unverified, waiting for the live trial. The requirement table in
that design (L2, "Git able to commit in a linked worktree") is a
requirement, not a claim. This change corrects the two docs where the
results above now answer what they left open.

### A Codex coordinator

Shown with the same method on a fictional loop:

- `looptender await-user --note …` inside a coordinator-shaped sandbox
  (working root its worktree, no added folders) fails with
  `open <state_dir>/control.lock: operation not permitted`. `status`, which
  only reads, works.
- With the loop's state folder added as writable, `await-user` succeeds, and
  the same session can also rewrite `control.json` directly, which is where
  holds, pauses and stops live. A writable state folder is therefore not an
  option.
- Git for the coordinator was shown by the TalkQTE trial lane on 2026-12-13
  with a person-written profile that grants its admin folder, the shared
  `objects`, `refs` and `logs`, with `commondir` and `gitdir` read-only.
  That profile has L's object-store exposure, plus every ref.

## 2. The per-lane repository

At spawn, in place of `git worktree add`:

1. Resolve the base in the person's repository (`git rev-parse --verify
   <base>^{commit}`), read only.
2. `git clone --shared --no-checkout --template=<empty> --separate-git-dir
   <state_dir>/native-lanes/<id>/git <repo> <state_dir>/native-lanes/<id>/worktree`.
   `--shared` reads the person's objects through an alternates file and
   copies nothing. The empty template keeps the person's
   `init.templateDir` hooks out.
3. Set the lane repository's `remote.origin.url` to the person's repository's
   own `remote.origin.url`, read the way the lane record already reads it
   (`--no-includes`, the repository's own file, `GIT_*` removed).
4. `git switch -c <branch> <base commit>` in the lane's worktree.

The person's repository gets no branch, no worktree entry and no lock. The
lane's branch exists only in the lane's repository until someone fetches or
pushes it.

Costs and limits:

- `--shared` depends on the person's repository keeping the base's objects.
  A `git gc --prune` there after the base becomes unreachable would break
  the lane's repository. Git documents this for `--shared`. Bases are
  normally `origin/main`, which stays reachable.
- The person's own Git hooks do not run in the lane. Checks a repository
  enforces with local hooks run in CI or by the lane's brief.
- Submodules cannot be initialised (`modules/` is read-only), and a source
  repository that is a partial clone may need objects the lane cannot fetch
  with network off. Spawn refuses a shallow or partial source repository.
- The [lane record](../native-lanes.md#records)'s Git facts name
  the lane's Git directory instead of the person's worktree admin folder.
  This is a record format change (below).
- `lanes cleanup`, a later slice, removes the lane folder and never runs Git
  in the person's repository.

## 3. The lane's permission profile

Looptender generates it at spawn, only for a loop whose lanes a person
enabled with Git (question 2). It is passed on the lane's `codex exec`
command line, after the route's `extra_args`, which already cannot carry
any `permissions`, `default_permissions` or `sandbox` key:

```text
-c default_permissions="looptender-lane"
-c permissions.looptender-lane.extends=":workspace"
-c permissions.looptender-lane.network.enabled=false
-c permissions.looptender-lane.filesystem={
     "<lane>/out"="write",
     "<lane>/git"="write",
     "<lane>/git/config"="read", "<lane>/git/hooks"="read",
     "<lane>/git/info"="read", "<lane>/git/objects/info"="read",
     "<lane>/git/commondir"="read", "<lane>/git/config.worktree"="read",
     "<lane>/git/worktrees"="read", "<lane>/git/modules"="read" }
```

`<lane>` is `<state_dir>/native-lanes/<id>`. In place of
`-s workspace-write` and `--add-dir`, the profile gives the same working
root, the same temporary folders and the same handoff folder, and adds the
lane's Git directory. The read-only entries are the files Git reads as
configuration, runs as code, or follows to another directory; entries for
files that do not exist yet were shown to block their creation.

The profile is a pure function of the lane's paths and the loop's network
choice, so it is table-tested: it names no path outside the lane's folder,
nothing of the coordinator's (its worktree, memory, state or request
folder), and never the person's repository. The person's own
`config.toml` can still narrow it (managed requirements), and its older
`sandbox_workspace_write` settings no longer apply to the lane once a
profile is selected (shown for network).

A resumed turn passes the same flags. Whether `codex exec resume` accepts
and keeps them is not yet shown.

### Looptender's profile or the person's

Recommended: Looptender generates it. The paths differ for every lane, so a
person-written profile would have to be rewritten per lane or widened to
the whole `native-lanes` folder, which would let one lane write another's
repository. The person's control is the opt-in at enable, where the review
shows the exact rules. A person-written profile stays possible for the
coordinator (section 5), whose paths are fixed.

## 4. Routes, network and pushing

### Lane-only routes

Today a lane runs on `primary` or an enabled fallback candidate. A route
that qualifies for lanes therefore also becomes a failover target for the
coordinator, and a coordinator route with a Git profile cannot qualify for
lanes. The trial found no clean configuration for both.

Proposal: `lanes enable --route <id>` names lane routes, kept in a separate
`lane_routes` file beside the fallbacks file, with the same route schema.
Lane routes are never fallback candidates, never switched to, and never
shown as the loop's routes. When a loop has lane routes, `lanes spawn
--route` accepts only those. `primary` and the candidates stay available for
lanes only on a loop with no lane routes, and then only if they pass today's
check. A lane gets nothing from the coordinator's route: not its
`extra_args`, its `env` or its profile.

### Network

Off by default. With network off, the lane commits in its own repository and
the coordinator, outside the lane's sandbox, runs
`git fetch <lane>/git <branch>` in its own checkout and pushes. That fetch
reads the lane's refs and objects; it reads no hook, and the lane cannot
write the lane repository's config.

`lanes enable --lane-network on` lets lanes reach the network, shown in the
review as "lanes can reach any network address and the local services of your
user on this computer, including this account's stored logins and
Looptender's router when it is on". Codex's per-domain rules
(`network.domains`) did not restrict a direct connection under
`codex sandbox` in this probe, so a domain allow-list is not offered until
it is shown to hold under `codex exec`.

A lane that pushes also needs credentials. Whether `gh` and Git's macOS
keychain helper work inside Codex's sandbox is not shown; `gh` also writes a
cache under the home folder, which a lane can redirect to its temporary
folder.

## 5. A Codex coordinator

### Git

The coordinator's route stays the person's, and its profile stays
person-written: a coordinator's checkout is fixed, so a person can write
and review it once. Looptender's part is to print a recommended profile for
the loop (`looptender lanes codex-profile --coordinator`, read only), and to
show at enable whether the primary route carries one. It never writes the
person's Codex configuration or the route.

The printed profile follows L for the coordinator's worktree, with
`commondir`, `gitdir`, `config.worktree` and `locked` read-only, and refs
writable because a coordinator creates branches. It shares L's exposure of
the object store. A coordinator on its own per-loop repository would close
that and is left for later.

### await-user

The coordinator writes an `await-user` request, with its note, to the
request folder it already writes lane requests to. The supervisor applies it
at its next check, exactly as if the session had run `await-user --note`,
through the same guard. The request can only add the coordinator's own
await-user hold; it cannot clear, withdraw or change any other hold, control
or route. Anything that writes the request folder (any process of the same
user) can only hold the loop, which errs towards a person. The state folder
is never made writable.

Later change: every headless Codex loop has this folder, not only one with
Codex lanes. Without lanes enabled it takes only await-user requests and, since then, [completion requests](../native-lanes.md#a-codex-loop-says-it-is-finished). See
[the request folder](../native-lanes.md#the-request-folder-of-a-codex-loop).

## 6. Questions for the owner

1. **Replace decision 4 of 2026-12-13.** That decision adds the repository's
   Git directory as a writable root "if the trial needs it". Shown here: it
   does not let a Codex lane commit, and it makes hooks and config writable.
   Withdraw it? **Recommended: yes.**
2. **Lane repository.** Make a Codex lane's tree a per-lane repository
   (section 2) instead of a linked worktree, for loops that enable lane Git?
   The alternative (L) keeps the linked worktree but lets a lane delete
   objects in the person's repository. **Recommended: per-lane repository.**
   This changes what `lanes spawn` creates, so AGENTS.md would change.
   Proposed wording for that sentence, for your decision only:
   "One exception to the first sentence: `lanes spawn` creates a branch and a
   working tree for a Looptender lane, either a git worktree or, for a Codex
   lane with Git enabled, a repository in the lane's folder that reads the
   person's objects and writes nothing in the person's repository, and nothing
   else (no commits, pushes, merges or deletions)."
3. **Who writes the lane profile.** Looptender generates it per lane, after a
   person turns on lane Git at `lanes enable`, which shows the exact rules?
   **Recommended: yes.** Proposed AGENTS.md wording, for your decision only,
   added after "does not alter an agent's permission or safety settings
   beyond what the person configured": "Turning on lane Git at `lanes enable`
   is such a configuration: a person's opt-in, shown with the exact rules,
   after which Looptender gives each Codex lane a permission profile that
   adds only that lane's own Git directory and handoff folder, never a
   person's repository, another lane's folder or anything of the
   coordinator's."
4. **Network.** Lanes off by default, the coordinator fetches and pushes; a
   person may turn lane network on per loop, all-or-nothing until per-domain
   rules are shown to hold? **Recommended: yes.**
5. **Lane-only routes.** Add lane routes that are never failover candidates,
   and when present, the only routes lanes may use? **Recommended: yes.**
6. **Coordinator await-user by request.** Accept an await-user request from
   the loop's request folder, applied by the supervisor with the
   same guard as the session's own `await-user --note`, adding only that
   hold? **Recommended: yes.**
7. **Coordinator Git profile.** Keep it person-written, with Looptender only
   printing a recommendation and showing at enable whether one is present?
   **Recommended: yes.** A per-loop repository for coordinators is a later
   question.

## 7. What the implementation must show

Each with a failing control (the check made to fail by hand, then
reverted):

- Profile generation, table tests: only lane paths; every read-only entry
  present; none of the coordinator's paths; never the person's repository;
  network exactly as recorded. Control: drop the `config` entry and the test
  fails.
- Route checks: a lane route that is also a candidate is refused at enable;
  a candidate never resolves a lane route; `--route primary` is refused when
  lane routes exist.
- Spawn: the clone writes nothing in the person's repository (its files
  compared before and after); a shallow or partial source is refused; the
  base must resolve.
- A macOS check run by a lane with the real `codex sandbox`, not in CI,
  repeating the table in section 1 for P with the generated profile:
  commit, branch and fetch allowed; the person's repository, the lane's
  config, hooks, `commondir` and alternates refused; network as recorded.
  Control: generate the profile without the read-only entries and the
  planted-config row must turn to allowed.
- The real `codex exec` against a local stand-in model server, when one is
  available: that `exec` and `exec resume` accept the flags and keep the
  profile.
- await-user requests: applied once, only add a hold, refused while
  stopped, and never clear another hold.

## 8. State and rollback

- `lanes.json` gains `git` and `laneNetwork` and lists lane routes by ID:
  a new record version. Older builds cannot read it and treat the loop's
  child work as unverified, as for the version 2 change; before a rollback,
  restore `lanes.json` from a backup taken before the upgrade. Installing the
  build needs the owner's word.
- The lane record's Git facts name the lane's Git directory for new lanes.
  Lanes spawned before keep their linked worktrees and records.
- Turning lane Git off (`lanes enable` again without it) affects new lanes
  only. A per-lane repository is removed with its lane folder; nothing in
  the person's repository needs undoing.
- Lane routes live in their own file. Deleting it returns the loop to
  today's rule.

## 9. Not shown

- That `codex exec` applies exactly the profile `codex sandbox` applied
  (read from source); that `exec resume` keeps it.
- The coordinator's `git fetch` from a lane's repository.
- Pushing to a real remote: credentials, `gh`, the keychain helper.
- Codex's per-domain network rules under `exec`.
- Linux: Codex's Linux sandbox was not run.
- Whether two lanes in one `CODEX_HOME` interfere.
- A real lane turn: every run above was `codex sandbox` with a probe script.
