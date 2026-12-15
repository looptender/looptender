# A GitHub repository list in Studio (design)

Status: **proposal, waiting for the owner.** Nothing is built. No command,
configuration key, Studio page or AGENTS.md sentence changes with this
document. The AGENTS.md wording in [section 6](#6-agentsmd-wording) is a
proposal; if a question is answered yes, the pull request that builds it
applies the exact text and shows it to the owner again.

The question: Studio's New lane dialog now lists the repositories a
coordinator already tracks (`GET api/v2/work/new/options`, #1199). Could it
also list the person's GitHub repositories, and what would picking one that is
not on this device do?

Short answer: for **New lane**, a GitHub list adds nothing a lane may use,
because a lane must run in its coordinator's own local checkout. It is useful
for **New coordinator** (picking the project), where it can be read-only and
offer only repositories that already have a checkout on this device. Looptender
should not clone, and should not start `gh auth login` for the person; it
should show the command to run.

## 1. What exists today

### Repositories Looptender knows

A loop's repositories are those in its configuration:
`loop.progress.repositories`, otherwise the agent's working directory
(`nativelane.LoopRepos`). New lane offers exactly those, read with local
`git for-each-ref` and `git symbolic-ref` and no network, and the core refuses
any other path ("A lane cannot work in another project's repository"). Nothing
scans the disk for other checkouts.

### Every call to `gh` today

Every one is a read, uses the person's existing `gh` login on github.com, and
never logs in, asks for scopes or handles a token:

| Command or feature | `gh` call | Doc |
| --- | --- | --- |
| `pr-ready` | `gh api graphql`, `gh api --method GET repos/OWNER/NAME/…` | [pr-ready.md](../pr-ready.md): "uses an already authenticated `gh` on github.com; it never handles credentials itself" |
| `ci-wait` | `gh pr view`, `gh run list`, `gh run view` | [operations.md](../operations.md): "It uses the `gh` CLI, so authentication stays with `gh`." |
| PR backlog (opt-in per loop) | `gh api graphql` | [pr-backlog.md](../pr-backlog.md): "This feature neither logs in nor requests additional scopes." |
| `outcome` | `gh api graphql` | [outcomes.md](../outcomes.md) |
| PR delivery capture | fixed read-only calls | [pr-delivery.md](../pr-delivery.md) |
| `lanes` cleanup | `gh pr list --state all --json …` in the checkout | [lane-disk.md](../lane-disk.md) |

`prready` and `prbacklog` run `gh` with `GH_PROMPT_DISABLED=1` and
`GH_PAGER=cat`, so `gh` cannot stop to ask anything. None of them lists the
person's repositories, and none clones.

### Clones and sign-ins today

- The only `git clone` is in `lanes spawn` for a Codex lane with lane Git:
  `git clone --shared --no-checkout` from the person's **local** repository
  into the lane's folder. It fetches nothing from GitHub. AGENTS.md names it
  as the one exception (quoted below).
- Looptender signs in to nothing by itself. `accounts connect` starts a
  provider's own sign-in (Claude Code `auth login`, Codex login) only when a
  person runs it, refuses in an agent's session, and the person completes the
  provider's flow ([accounts.md](../accounts.md),
  [live-account-journey.md](../live-account-journey.md)).
- The Telegram plan names "`gh auth login` device flow" as a handoff in a
  future `looptender onboard` ([telegram.md](../telegram.md), TG5). That is
  a planned direction, not built and not decided at this level of detail.

## 2. What picking a repository that is not on this device would do

A lane needs a local checkout. `lanes spawn` makes a git worktree, or for
Codex a shared clone, **from the coordinator's local repository**, and the
core refuses any repository the coordinator does not track. So:

- In **New lane**, a GitHub repository that is not one of the coordinator's
  own cannot be chosen, cloned or not. Listing it would only offer choices
  that are refused. A GitHub repository that *is* the coordinator's own is
  already in the list as its local checkout.
- In **New coordinator** (step 3), the person picks the project the new
  coordinator owns. Here a GitHub list helps with finding the repository.
  Without a checkout, though, there is nothing for the coordinator to work in,
  so the start cannot go ahead until the repository is on the device.

## 3. Options

### A. No GitHub list (today)

New lane lists the coordinator's repositories. New coordinator lists projects
Looptender already knows on this device, plus "Choose a folder…".

- Adds no reach, no network, no new AGENTS.md text.
- A person with a repository that is not cloned clones it themselves, then
  chooses the folder.

**Recommendation for New lane: A.** A GitHub list cannot offer a lane anything
it may use.

### B. Read-only GitHub list through the existing `gh` login, checkouts only

In New coordinator's project picker, a second group "On GitHub" lists the
person's repositories, read with `gh repo list --json
nameWithOwner,isPrivate,isArchived,defaultBranchRef,pushedAt --limit 200` (or
the equivalent `gh api`) with `GH_PROMPT_DISABLED=1`, in the person's local
Studio session only, never from a remote session, a BB thread or a supervised
loop.

- `gh repo list` with no owner lists repositories the signed-in account owns.
  Organisation repositories need one call per organisation; the
  organisations to read would be those of the checkouts Looptender already
  knows, not every organisation the login belongs to.
- A repository whose `origin` matches a checkout Looptender already knows is
  offered as that checkout.
- Any other repository shows as not on this device, with the command for the
  person to run, `gh repo clone OWNER/NAME <folder>`, then "Choose a folder…"
  to pick it once it is cloned. It cannot be chosen until then.
- Archived repositories are hidden unless the person asks.
- Matching uses only `git remote get-url origin` on the checkouts Looptender
  already knows. It does not scan the disk.

This reads more of the person's GitHub account than today's per-repository
reads (it lists every repository the login can see), so it is new reach of a
read-only kind. It writes nothing anywhere.

**Recommendation for New coordinator: B**, after step 3's first slice works
with option A.

### C. B plus a clone that Looptender runs on the person's confirm

Same list, and a repository that is not on the device offers **Clone to…**:
the person picks a folder, reviews, confirms, and Looptender runs
`gh repo clone OWNER/NAME <folder>` with the person's login.

- Saves one terminal step.
- It is the first time Looptender would fetch a repository from the network
  and create one on disk that a person did not already have. AGENTS.md does
  not allow that today (section 4).
- A failed or partial clone leaves a folder to clean up. An unknown outcome
  would have to hold and never retry, like every other action that writes.

**Recommendation: not C.** The terminal step is small, and the boundary
"Looptender never creates a repository" is simple to keep and to check.

## 4. May Looptender clone? What AGENTS.md says

AGENTS.md, Engineering, today:

> The tool supervises agent loops. Looptender never changes a project's code:
> it never edits, commits to or merges the repositories its agents work in.

> One exception to the first sentence: `lanes spawn` creates a branch and a
> working tree for a Looptender lane, either a git worktree or, for a Codex
> lane with Git enabled, a repository in the lane's folder that reads the
> person's objects and writes nothing in the person's repository, and nothing
> else (no commits, pushes, merges or deletions).

> keepgoing never extends its own reach. It uses only the routes, accounts and
> devices a person configured; it never creates accounts, signs in by itself,
> copies credentials, or installs or starts itself anywhere; `accounts
> connect` starts the provider's own sign-in only when a person runs it, and
> the person completes it.

Cloning from GitHub is not one of these. It is not editing, committing or
merging, but it creates a repository that did not exist, from the network,
outside any lane. The only exception that creates anything is `lanes spawn`,
and it is limited to "a branch and a working tree", "and nothing else". So
Looptender may not clone today. Option C needs the sentence in
[section 6](#6-agentsmd-wording).

## 5. "If not, log in"

Looptender never logs in today, and `accounts connect` is the only path that
starts a sign-in: a person runs it, it refuses in an agent's session, and the
person completes the provider's own flow.

`gh auth login` could follow the same pattern: a person presses **Sign in to
GitHub…** in their own local Studio session, Studio starts `gh auth login
--hostname github.com --web` and shows the one-time code `gh` prints, and the
person completes it in GitHub's own page. Looptender would never see, read or
keep the token, which `gh` stores in its own store.

That is acceptable only with an AGENTS.md sentence, because today the
exception names `accounts connect` and providers, and GitHub is not a route
provider. **Recommendation: do not start it.** Show the command. A person who
has a terminal open for `gh repo clone` already has one for `gh auth login`.

What the page shows, under option B (and C), all as plain lines:

| State | How it is known | What the page shows |
| --- | --- | --- |
| `gh` not found on `PATH` | the executable lookup fails | "GitHub CLI is not installed on this device, so only folders on this device are listed. Install it from cli.github.com and run `gh auth login`." |
| `gh` present, not signed in to github.com | `gh auth status --hostname github.com` exits non-zero (exit code only; no token is printed or read) | "GitHub CLI is not signed in on this device. Run `gh auth login` in a terminal, then reopen this list." with Copy |
| Signed in, list read | `gh repo list` exits zero with JSON | the "On GitHub" group |
| Signed in, list failed (network, rate limit, timeout) | non-zero exit or no JSON within 10 seconds | "GitHub did not answer, so only folders on this device are listed." with Try again |

A failure never blocks the start: the local projects and "Choose a folder…"
are always there.

## 6. AGENTS.md wording

Option A needs none.

Option B (read-only list). One sentence, after the `accounts connect`
sentence in "never extends its own reach":

> Studio may list the person's GitHub repositories read-only, through the
> GitHub CLI login the person already has, only in their own local Studio
> session; the list stays on the device, and Looptender never logs in to
> GitHub, asks for scopes or reads the token.

Option C (clone), in addition. One sentence, after the `lanes spawn`
exception:

> A second exception: when a person picks a GitHub repository that is not on
> the device and confirms in their own local Studio session, Looptender may
> clone it once, with the person's existing GitHub CLI login, into an empty
> folder the person chose, and nothing else (no commits, pushes, merges or
> deletions); agents, BB threads and supervised sessions are refused, and an
> unknown outcome holds and is never retried.

Starting `gh auth login` (not recommended). Amend the `accounts connect`
clause to read:

> `accounts connect` starts the provider's own sign-in only when a person
> runs it, and the person completes it; Studio may likewise start the GitHub
> CLI's own sign-in only when a person asks in their own local Studio
> session, and the person completes it.

## 7. Privacy

Repository names, owners and visibility read from GitHub stay on the device:

- held in the Studio process's memory for the page, or cached in a private
  file (mode 0600) under Looptender's state directory for at most an hour;
- never sent to the online service or the relay, never in reports, Telegram
  messages, push notifications, Cortex records, incident records or lane
  records, and never added to a prompt, brief or wake;
- only the repository the person picks becomes part of the new loop's
  configuration, as its local folder, the same as a folder chosen today.

The relay design (decided 2026-12-14) shares per project and per member; a
repository list is not a project and is never shared.

## 8. Questions for the owner

1. **New lane stays on the coordinator's own repositories, with no GitHub list
   (option A).** Recommendation: yes. A lane cannot use any other repository.
2. **New coordinator gets a read-only "On GitHub" group through the existing
   `gh` login, offering only repositories with a checkout on this device
   (option B), with the AGENTS.md sentence in section 6.** Recommendation: yes,
   after step 3's first slice ships with known projects and "Choose a
   folder…".
3. **Looptender clones (option C).** Recommendation: no; show `gh repo clone`
   for the person to run.
4. **Studio starts `gh auth login` for the person.** Recommendation: no; show
   the command, as in the table in section 5.
5. **The privacy rules in section 7**, including the one-hour private cache.
   Recommendation: yes.

## What was not verified

- `gh repo list` was not run for this page. Its field names
  (`nameWithOwner`, `isPrivate`, `isArchived`, `defaultBranchRef`,
  `pushedAt`) and `--limit`, and `gh auth status --hostname`, were checked
  against the help of GitHub CLI 2.93.0 only. The 200-entry limit is a
  proposal.
- Nothing was run against a real GitHub account, and no Studio was opened.
