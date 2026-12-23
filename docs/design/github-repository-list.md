# A GitHub repository list in Studio (design)

Status: **decided, 15 December 2026.** The owner chose as recommended on
every question (section 8). Nothing is built. No command,
configuration key, Studio page or AGENTS.md sentence changes with this
document. The AGENTS.md wording in [section 6](#6-agentsmd-wording) is a
proposal; if a question is answered yes, the pull request that builds it
applies the exact text and shows it to the owner again.

The question: since #1199 (merged), Studio's New lane dialog lists the
repositories a coordinator already tracks (`GET api/v2/work/new/options`). Could it
also list the person's GitHub repositories, and what would picking one that is
not on this device do?

Short answer: for **New lane**, a GitHub list adds nothing a lane may use,
because a lane must run in its coordinator's own local checkout. It is useful
only for **New coordinator** (picking the project), and even there a
read-only list adds discoverability, not a project the person can start
with: only a folder on the device can be chosen. The recommendation is a
static line in the project picker ("not on this device? clone it with
`gh repo clone`, then Another folder…"), which needs no new reach. Looptender
should not clone, and should not start `gh auth login` for the person; it
should show the command to run.

"New coordinator" is the Studio coordinator start in
[studio-new-coordinator.md](studio-new-coordinator.md), built in #1216 (core)
and Studio #87. Its project picker lists the repositories registered in
Cortex (`projects` in `GET api/v2/work/new/coordinator/options`, see
[Studio API](../studio-api.md#starting-a-coordinator-from-work)), plus
"Another folder…", which takes a full path typed by the person.

## 1. What exists today

### Repositories Looptender knows

A loop's repositories are those in its configuration:
`loop.progress.repositories`, otherwise the agent's working directory
(`nativelane.LoopRepos`). The core refuses any other path; on main the text is
"The chosen repository must be one tracked by the parent loop. Cross-project
launches are refused." With #1199, New lane offers exactly those
repositories, read with local `git for-each-ref` and `git symbolic-ref` and no
network. New coordinator lists the repositories registered in Cortex. Nothing
scans the disk for other checkouts.

### Every call to `gh` today

Every one is a read, uses the person's existing `gh` login on github.com, and
never logs in, asks for scopes or handles a token:

| Command or feature | `gh` call | Doc |
| --- | --- | --- |
| `pr-ready` | `gh api graphql`, `gh api --method GET repos/OWNER/NAME/…` | [pr-ready.md](../pr-ready.md): "uses an already authenticated `gh` on github.com; it never handles credentials itself" |
| `ci-wait` | `gh api -i repos/OWNER/NAME/…` (pull request, workflow runs, jobs) | [operations.md](../operations.md): "It uses the `gh` CLI, so authentication stays with `gh`." |
| PR backlog (opt-in per loop) | `gh api graphql` | [pr-backlog.md](../pr-backlog.md): "This feature neither logs in nor requests additional scopes." |
| `outcome` | `gh api graphql` | [outcomes.md](../outcomes.md) |
| PR delivery capture | fixed read-only calls | [pr-delivery.md](../pr-delivery.md) |
| `lanes` cleanup | `gh pr list --state all --json …` in the checkout | [lane-disk.md](../lane-disk.md) |

`prready`, `prbacklog` and `lanes` cleanup run `gh` with
`GH_PROMPT_DISABLED=1` and `GH_PAGER=cat`, so `gh` cannot stop to ask
anything. None of them lists the person's repositories, and none clones. Every
one is about a repository a loop already tracks.

Outside `gh`, the network retry probe (`internal/netretry`) requests
`https://api.github.com/zen` with no credentials to tell whether the network
is up. It reads nothing about the person.

### Clones and sign-ins today

- The only `git clone` is in `lanes spawn` for a Codex lane with lane Git:
  `git clone --shared --no-checkout` from the person's **local** repository
  into the lane's folder. It fetches nothing from GitHub.
- A coordinator launch from Studio (#1216) creates one detached git worktree
  of the chosen base, read from the local ref. It fetches nothing: every Git
  call it makes disallows every transport. It refuses a partial clone, so a
  repository must be fully on the device before it can be chosen; a plain
  `gh repo clone` gives one.
- AGENTS.md names these two as the only exceptions (quoted below).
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
- In **New coordinator**, the person picks the project the new
  coordinator owns. Here a GitHub list helps with finding the repository.
  Without a checkout, though, there is nothing for the coordinator to work in,
  so the start cannot go ahead until the repository is on the device.

## 3. Options

### A. No GitHub list (today)

New lane lists the coordinator's repositories. New coordinator lists the
repositories registered in Cortex, plus "Another folder…", as built. Option A
adds one static line under the picker: "Not on this device? Clone it with
`gh repo clone OWNER/NAME`, then choose it with Another folder…".

- Adds no reach, no network, no new AGENTS.md text.
- A person with a repository that is not cloned clones it themselves, then
  chooses the folder.

**Recommendation for New lane and New coordinator: A.** A GitHub list cannot
offer a lane anything it may use, and for a coordinator only a folder on the
device can be chosen.

### B. Read-only GitHub list through the existing `gh` login

In New coordinator's project picker, a second group "On GitHub" lists the
person's repositories, read with `gh repo list --json
nameWithOwner,isPrivate,isArchived,defaultBranchRef,pushedAt --limit 200` (or
the equivalent `gh api`) with `GH_PROMPT_DISABLED=1`, in the person's local
Studio session only, never from a remote session, a BB thread or a supervised
loop.

- It runs only when the person opens the project picker: no background,
  periodic or prefetch read.
- Scope: `gh repo list` with no owner lists repositories the signed-in
  account owns. Organisation repositories need one call per organisation;
  the organisations read would be those of the checkouts Looptender already
  knows. Repositories in any other organisation never appear.
- A repository whose `origin` matches a checkout Looptender already knows is
  offered as that checkout. Matching uses only `git remote get-url origin` on
  those checkouts; it does not scan the disk.
- Any other repository is labelled **not known to Looptender**, with: "If it
  is already cloned, choose its folder with Another folder…; otherwise clone it
  with `gh repo clone OWNER/NAME`, then choose it." It cannot be chosen
  directly. It is not labelled "not on this device", because a checkout
  Looptender does not know may well be on the device, and saying otherwise
  invites a second clone.
- Archived repositories are hidden unless the person asks.

What B adds over A is discoverability only. The repositories it lets a person
choose are exactly the known checkouts A already lists; everything else still
goes through Another folder…. It reads more of the person's GitHub account than
today's reads, which are all about a repository a loop already tracks, so it is
new reach of a read-only kind. It writes nothing anywhere.

**Recommendation: not now.** A's static line gives the same path with no new
reach. B is worth revisiting if people often cannot find the repository they
mean.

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
"Looptender never clones from GitHub" is simple to keep and to check.

## 4. May Looptender clone? What AGENTS.md says

AGENTS.md, Engineering, today:

> The tool supervises agent loops. Looptender never changes a project's code:
> it never edits, commits to or merges the repositories its agents work in.

> Two exceptions to the first sentence: `lanes spawn` creates a branch and a
> working tree for a Looptender lane, either a git worktree or, for a Codex
> lane with Git enabled, a repository in the lane's folder that reads the
> person's objects and writes nothing in the person's repository, and nothing
> else (no commits, pushes, merges or deletions); and confirming a coordinator
> launch (the fifth case below) creates one detached git worktree of the
> chosen base for that coordinator, and nothing else (no commits, pushes,
> merges, deletions or fetches).

> keepgoing never extends its own reach. It uses only the routes, accounts and
> devices a person configured; it never creates accounts, signs in by itself,
> copies credentials, or installs or starts itself anywhere; `accounts
> connect` starts the provider's own sign-in only when a person runs it, and
> the person completes it.

Cloning from GitHub is not one of these. It is not editing, committing or
merging, but it creates a repository that did not exist, from the network,
outside any lane. The two exceptions that create anything are limited to
"a branch and a working tree" for a lane and "one detached git worktree" for
a coordinator launch, each "and nothing else", and the launch's own list
excludes fetches. So Looptender never clones from GitHub today. Option C needs the sentence in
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
| `gh` present, not signed in to github.com | `gh auth status --hostname github.com` exits non-zero (its output, which includes a masked token line, is discarded; only the exit code is used) | "GitHub CLI is not signed in on this device. Run `gh auth login` in a terminal, then reopen this list." with Copy |
| Signed in, list read | `gh repo list` exits zero with JSON | the "On GitHub" group |
| Signed in, list failed (network, rate limit, timeout) | non-zero exit or no JSON within 10 seconds | "GitHub did not answer, so only folders on this device are listed." with Try again |

A failure never blocks the start: the local projects and "Another folder…"
are always there.

## 6. AGENTS.md wording

Option A needs none.

Option B (read-only list). One sentence, after the `accounts connect`
sentence in "never extends its own reach":

> One exception: Studio may list the person's GitHub repositories read-only,
> through the GitHub CLI login the person already has, only when the person
> opens the project picker in their own local Studio session (a cooperative
> check, not proof of a person); it is the only GitHub read that is not about
> a repository a loop already tracks, the list stays on the device, and
> Looptender never logs in to GitHub, asks for scopes or reads the token.

Option C (clone), in addition. One sentence, after the two existing
exceptions (`lanes spawn` and the coordinator launch):

> A third exception: when a person picks a GitHub repository that is not on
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

This applies only if B (or C) is chosen; A reads nothing from GitHub.

Repository names, owners and visibility read from GitHub stay on the device:

- never sent to the online service or the relay, never in reports, Telegram
  messages, push notifications, Cortex records, incident records or lane
  records, and never added to a prompt, brief or wake;
- enforced by a test in the style of #1198's cloud-payload reflection test:
  it walks every outgoing payload and record type the build has and fails if
  a field could carry the list;
- held in memory or in a file, as question 6 decides.

The repository the person picks is different. It becomes the new loop's
project, as a folder chosen with Another folder… does today, and its name leaves
the device in the same ways a project's name does today: in the loop's name
and display name, in a BB thread title where there is one, and in the online
service's payload subject to its "names" masking setting.

The relay design (decided 2026-12-14) shares per project and per member; a
repository list is not a project and is never shared.

## 8. Questions for the owner

1. **New lane stays on the coordinator's own repositories, with no GitHub list
   (option A).** Recommendation: yes. A lane cannot use any other repository.
   **Decided: yes.**
2. **New coordinator: a static line (option A) or a read-only GitHub list
   (option B).** B would list the person's own repositories and those of the
   organisations of checkouts Looptender already knows; repositories in any
   other organisation never appear. Its choosable entries are the same known
   checkouts A lists; every other entry is labelled "not known to
   Looptender" and points to Another folder… or `gh repo clone`. So B adds
   discoverability only, and needs the AGENTS.md sentence in section 6.
   Recommendation: A now; revisit B if people cannot find their repository.
   **Decided: A; revisit B only if people cannot find their repository.**
3. **Looptender clones (option C).** Recommendation: no; show `gh repo clone`
   for the person to run. **Decided: no.**
4. **Studio starts `gh auth login` for the person.** Recommendation: no; show
   the command, as in the table in section 5. **Decided: no.**
5. **If B: the privacy rules in section 7.** Recommendation: yes.
   **Does not apply: B was not chosen.**
6. **If B: where the list is held.** In the Studio process's memory for the
   open picker only, or also in a private file (mode 0600) under Looptender's
   state directory for up to an hour. Recommendation: memory only, unless the
   read proves slow; a file puts GitHub repository names on disk.
   **Does not apply: B was not chosen.**

## What was not verified

- `gh repo list` was not run for this page. Its field names
  (`nameWithOwner`, `isPrivate`, `isArchived`, `defaultBranchRef`,
  `pushedAt`) and `--limit`, and `gh auth status --hostname`, were checked
  against the help of GitHub CLI 2.93.0 only. The 200-entry limit is a
  proposal.
- Nothing was run against a real GitHub account, and no Studio was opened.
