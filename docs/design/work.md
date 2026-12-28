# Studio Work tab: start and run coordinators and lanes (design)

Status: design, decided 2026-12-07. The owner accepted all eight decisions
below as recommended, except decision 6, which they changed.

What is built, all tested with stand-ins only:

- **In v0.5.0:** the read-only list and detail, starting a Claude Code lane,
  lane actions that are recorded but not delivered, a lane's diff, and its
  checkpoint with a successor.
- **From v0.6.0:** starting a headless Claude Code coordinator, and Codex lanes
  for a loop that has a Codex route.
- **Not built:** see [below](#not-covered-and-not-verified).

The mockups and sections below are the design as decided, not a description of
the current pages; [Studio API](../studio-api.md#starting-a-coordinator-from-work)
describes those. The owner's request on 2026-12-07 was a way to start coordinators and
lanes from Looptender. This page describes a **Work** tab in
[Looptender Studio](own-interface.md), the core work behind it, its safety
rules and the decisions taken.

In short: Work has three views. **New** is a form that starts a coordinator or
a lane. The **list** shows every coordinator with its lanes. The **detail**
view shows a lane's brief, reports and pull request, with its actions. Studio
starts every session through a harness adapter and never shows a transcript;
it links out to the harness instead. A person confirms every launch and every
action on the same confirm path that Ask uses.

## What existed when this was decided

The state column and the harness table are kept current.

| Piece | State | What Work uses from it |
| --- | --- | --- |
| [Looptender lanes](../native-lanes.md), slice 1 (#862 design, #866) | In v0.5.0, off by default. Fixture-tested only; no real lane has run. | `lanes spawn`, `list` and `show`; the lane record (parent loop, route, worktree, brief copy, state); the settle step; the single wake to the parent. |
| [Owned schedules](owned-schedules.md), slice 1 (#861, #865) | In source. Jobs are created disabled. | The pattern for a person-started headless session: a route from the [standard route list](../routes.md), caps, spacing, and a hold on an unknown outcome. |
| [Studio API version 2](../studio-api.md) (#868, #886) | Served by the panel process on loopback. | Snapshot, events, and the two-step `prepare` → `confirm` change with person-only rules. It then covered pause, stop and resume only; it now also starts lanes and coordinators. |
| [Adapters](../adapters.md) | See the table below. | Starting a session, resuming it exactly, stopping owned work, and reading structured state and usage. |

What each harness can start and message today:

| Harness | Start a coordinator | Start a lane | Send a person's message |
| --- | --- | --- | --- |
| BB thread | No. A person creates the thread in BB and adds it to Looptender. Looptender creates a BB thread only for an opted-in `bb.new_thread` handoff. | No. BB lanes are child threads that Looptender observes and never creates. | No. Wakes reach the thread. |
| Claude Code headless | Yes, in two steps: `init` writes a disabled loop and `start` enables it. The first wake starts the session. From v0.6.0, also [from Work](../studio-api.md#starting-a-coordinator-from-work) (fixtures only). | Yes, `lanes spawn` or [from Work](../studio-api.md#starting-a-lane-from-work) (fixtures only). | No. Each wake resumes the saved session exactly. |
| Codex headless | Yes, with `init` and `start`. Not from Work. | From v0.6.0, for a loop that has a Codex route (fixtures only). | No. As Claude Code. |
| Grok Build (formerly Cursor) headless | First route only (`init --agent cursor`). It cannot be a fallback, and its errors are unclassified. | No. | No. Exact resume exists. |
| Antigravity (ACP runner) | First route only (`init --agent antigravity`). Permission requests become holds. | No. Planned for slice 3. | No. `session/resume` exists. |
| Other ACP agents | Not registered. The ACP runner is used only by Antigravity. | No. | No. |
| Agent defined in configuration | As its definition declares. | No. | No. |
| Sessionpipe (observed) | No. Observed only. | No. | No, by decision. Answering from a board, phone or panel stays held. |

The last column is about Work. From v0.6.0, `looptender reply` in a terminal
[carries a person's text](../operations.md#answering-a-waiting-loop) with the
loop's next wake.

So Studio starts headless Claude Code and Codex lanes, and headless Claude Code
coordinators. It starts nothing in BB, and no coordinator on Codex, Grok Build
or Antigravity.

## Screens

The screens use the layout the owner chose for Studio (A: labelled sidebar,
Ask docked, the right-hand detail pane on wide screens). The sidebar gains
**Work** under Overview. On a phone, the bottom tab bar shows Overview, Work,
Accounts, Memory and Ask. All data is fictional.

**List, 1440px.** Coordinators sit on shaded rows, each with its lanes
beneath it. The columns are state, route, pull request with its checks, the
last report's outcome, usage and age. Selecting a row fills the right-hand
pane.

![Work list at 1440px, light](work/work-list-1440-light.png)

![Work list at 1440px, dark](work/work-list-1440-dark.png)

**New, 1440px.** The form is on the left and the review on the right. The
review is the same confirm card that Ask shows.

![New form with its review at 1440px](work/work-new-1440-light.png)

**Phone, 390px.** The list drops to name, state and age. New is a single
column, and Review is its own screen. Detail is a page rather than a pane.

| List | New | Review | Detail |
| --- | --- | --- | --- |
| ![List at 390px](work/work-list-390-light.png) | ![New at 390px](work/work-new-390-light.png) | ![Review at 390px](work/work-review-390-light.png) | ![Detail at 390px](work/work-detail-390-light.png) |

### New

| Field | Coordinator | Lane |
| --- | --- | --- |
| Project | Required. It limits every other choice to this project's loops and repositories. | The same. |
| Start a | Coordinator | Lane |
| Parent | None. A coordinator is a top-level loop. | Required: a coordinator in the same project with lanes enabled. The form shows its caps, for example "2 of 3 running · 7 of 12 today". |
| Repository, base, branch | The repositories the loop tracks. | One of the parent's repositories, a base, and a new branch. The worktree is created under Looptender's state. |
| Brief | Typed text or a file. Typed text is saved to a file, and the file is copied when the launch is confirmed. | The same. |
| Route | One entry from the standard route list, with its current usage reading. A route that cannot start this kind of session is shown but disabled, with the reason. | The same. |
| Caps | Wakes (`max_sends`), a deadline, and a spend cap where the route reports cost. | Turns, wall time, and spend. |
| Supervision | On: an enabled loop with wakes. Off: see [decision 3](#decisions-for-the-owner). | Always on: a lane always reports to its parent once. |

**Review…** calls `prepare`. Nothing starts until **Confirm on this device**.
The review lists what will be created, the caps, what the session is given,
and what it is not given.

### List

- A tree: coordinators, then their lanes. BB child threads and Looptender
  lanes appear in the same tree, marked by harness.
- **State** uses the panel's loop states and the lane states (`running`,
  `settled`, `no_handoff`, `error`, `unknown`, `stopped`). It never parses text.
- **PR** is found from the lane's branch, which Looptender created, through
  GitHub's structured API. It shows the number and the check counts. Missing
  evidence shows a dash, never a zero.
- **Report** is the handoff outcome (`complete`, `unfinished`, `blocked`,
  `missing`).
- **Usage** is tokens and cost from the harness's structured result, summed
  over turns (native lanes slice 2). A harness without a structured reading
  shows a dash. Usage is never estimated.
- Filters: running, needs you, settled, and project.

### Detail

- **Brief:** the copied brief file and its digest, plus what the session was
  given (Cortex first, shared rules, decisions record).
- **Reports:** one line per finished turn, built from the record's fixed
  fields. **Open report.md** shows the lane's own report file read-only, on
  request (see [decision 5](#decisions-for-the-owner)).
- **Pull request and checks:** as in the list, with a link to GitHub.
- **Transcript:** a link that opens the session in its harness (BB, Claude
  Code, Codex or the Antigravity app). Studio does not show a transcript.
- **Actions:**
  - **Message…** sends a person's text to the session.
  - **Hold** and **Resume**.
  - **Stop…** for a lane is `lanes stop`. For a coordinator it is the loop's
    stop.
  - **Hand off…** is offered on coordinators only. It is the existing
    successor flow.

  Each action opens a review and needs a confirm.

## Core work needed

Each slice is its own pull request and needs its own review. Each later slice
depends on the slice above it.

1. **Work, read-only.** The snapshot gains a `work` section in a new schema
   version: coordinators, lanes from `lanes.json` and BB children, states,
   branch, handoff outcome and usage (absent until slice 2). Studio adds the
   list and detail views with no actions. No new state in `state.json`: lane
   data is already in its own versioned `lanes.json`.
2. **Native lanes slice 2**, as designed: per-lane usage from structured
   results, the Codex route, `lanes stop`, and `lanes tell` (a follow-up turn
   on the saved session).
3. **A launch API with person confirmation.** `POST api/v2/work/prepare` and
   `confirm`, with the same guard, form value, two-minute review and
   single-use confirm as loop changes. Launching is person-only: it needs a
   person's session on a panel a person started, as resume does. A remote
   device adds the passkey assertion from
   [presence-bound approvals](own-interface.md#presence-bound-approvals).
   - A lane launch calls the same code as `lanes spawn`.
   - A coordinator launch calls the same code as `init --non-interactive` and
     then `start`.
   - The confirm is refused if anything in the review has changed since it
     was prepared: the parent's control record, the caps, the route list entry
     or the brief's digest.
   - Each launch writes one record to a new, separately versioned file:
     who confirmed it, from which session, and its outcome.
4. **Pull request lookup.** Find a pull request by branch, read-only, with
   GitHub's structured fields only. It is opt-in per repository, like the
   [PR backlog safeguard](../pr-backlog.md).
5. **Message a session, per adapter.** `POST api/v2/work/<id>/message`
   through prepare and confirm.
   - Headless Claude Code and Codex: a resume of the exact saved session (the
     `lanes tell` path for lanes, and the ordinary send path for loops).
   - Antigravity: `session/resume`.
   - Grok Build: exact resume.
   - BB: needs a decision ([decision 4](#decisions-for-the-owner)).
   - Sessionpipe: never.
   - Every message counts against the loop's wake limit.
   - A message is refused while a turn is running (`send-while-working`), and
     while the session waits on a person. A message never answers a pending
     interaction or clears a hold.
6. **Hold, resume, stop and hand off from Work.** These reuse the existing
   loop controls and the successor flow. Nothing new is added for coordinators.
7. **Ask prepares launches.** Ask fills the New form or a request card, and
   the person confirms. This depends on the Ask design (pull request #887).

The order is set by what each slice proves. Slice 1 is useful by itself.
Slice 3 is the first slice that creates anything, so it comes after the
first real Claude Code lane has run (the open item in native lanes slice 1).

## Safety

### What a launch never does

- **Grants.** It never issues or uses enrollment, completion delegation or any
  other grant. It never enables lanes for a loop and never raises a cap. Those
  stay with the person, behind the presence check where one applies.
  If lanes are off for the chosen parent, the form says so and offers nothing.
- **Holds.** It never clears, withdraws or works around a hold. A launch under
  a parent that is paused, stopped, awaiting a person or at a limit is
  refused, and the review says why. It never passes
  `--accept-predecessor-hold`.
- **Authority.** It does not change what an agent may do:
  - it uses the route's own permission mode, budget and environment as the
    person configured them;
  - it adds no permission flag;
  - it adds nothing to a brief that is meant to change what the agent is
    willing to do.
  A launched session gets no Looptender authority: a lane cannot spawn lanes,
  and a coordinator gets only what `init` gives any loop.
- **Cross-project.** A launch stays inside one project. The parent, the
  repositories and the memory pointers all belong to the chosen project. A
  lane's repository must be one its parent tracks. Nothing is launched in, or
  messaged to, another project's loops. Coordinators of different projects
  stay peers whose requests carry no approval.
- **Routes.** It uses a route only as it is in the route list. It never
  creates an account, logs in, copies a credential or picks a model outside a
  route. A refusal or a policy block is never treated as a limit, and never
  moves the launch to another route.
- **Unknown outcomes.** If it cannot be confirmed that the session started, the
  launch is recorded as `unknown`. It holds its slot, is never retried, and
  shows in Needs you.

### Usage caps per launch

Every launch carries caps. The review shows them, and they can only be lower
than the limits above them:

| Cap | Coordinator | Lane |
| --- | --- | --- |
| Running at once | One loop per session (existing). | The parent's `--max-active`. |
| Per day | A Studio-wide cap on launches (6 a day, decision 7). | The parent's `--max-per-day`. |
| Turns or wakes | `max_sends`, required. | Turns, default 3. A follow-up turn counts. |
| Time | A deadline, required. | Wall time per turn (default 45m, at most 4h, like schedules). |
| Spend | Where the route reports cost, the loop's budget. | The route's budget, or lower. |
| Machine load | The admission check. | The admission check (exit 75 refuses). |

### Lanes inherit the parent's rules

A lane gets pointer lines that Looptender writes from the parent's
configuration, in the same form as in wakes. Looptender writes the pointers but
never opens the files behind them:

- **Cortex first:** the parent's memory index and `cortex recall`.
- **Shared rules:** the record named with `shared-rules set`.
- **Decisions record:** the record named with `decisions set`.
- **Feedback records:** where the parent names them.

The lane runs on its route's model and effort. A route stronger than the
parent's is allowed only when the person confirms it on the review screen
([decision 6](#decisions-for-the-owner)). The review asks for the same
confirmation when it cannot compare the two, either because it does not
recognise a Claude model's name, because both use the same provider and only
one names a model, or because a Codex route's effort is not stated or cannot be
read. When neither names a model it compares effort only. A
successor started from a lane's checkpoint is a lane of the same parent, so its
review asks by the same comparison with the parent's route.

## Decisions for the owner

Decided 2026-12-07. The owner's words were "as you recommend", for all eight
items except decision 6, which they changed as written below.

1. **Which harnesses a launch can start, at first.**
   - Decided: headless Claude Code lanes, then Codex lanes (slice 2), and
     headless coordinators on Claude Code and Codex.
   - Antigravity and Grok Build coordinators follow once their adapters gain
     fallbacks and classified errors. BB stays observed-only (see 4).
2. **Where the route comes from.**
   - Decided: the standard route list for both lanes and coordinators,
     like owned schedules, so that there is one place to configure an
     account, a model and an effort. This means `lanes spawn` learns to accept
     a route-list id beside `primary` and the loop's fallbacks.
   - (Since 2026-12-22, owner direction, a coordinator can also start on
     [an account](studio-new-coordinator.md#an-account-instead-of-a-route) with
     a listed model, for that coordinator only.)
   - There is no free model picker, in keeping with the 2026-12-01 decision
     to park model choice in the menu.
3. **What "supervision off" means for a coordinator.**
   - Decided: the loop is created and observed (state, usage, Needs you),
     but its first turn is the only send. It never wakes the session again
     until a person turns supervision on.
   - The alternative, starting a session with no loop at all, would leave
     nothing to list, cap or stop.
4. **BB launches.**
   - Decided: not now. Starting a BB thread from Studio would be a fourth
     case in which Looptender creates a conversation (`bb thread spawn`). That
     needs its own decision, and Looptender is moving away from BB-specific
     features.
   - Messaging a BB thread from Studio waits for the same decision.
5. **Showing a lane's report text.**
   - Decided: yes, on request only. The detail view renders the lane's own
     `report.md` read-only, like Memory documents. It is never in the
     snapshot, and Looptender never decides anything from it.
   - The list keeps fixed fields only.
6. **A lane on a stronger route than its parent.**
   - Decided (changed from the recommendation, which was to refuse it): it is
     allowed only when the person confirms it on the review screen. The review
     says that the route is stronger than the parent's and asks for an
     explicit confirm before the launch can be confirmed. This also covers
     the shared rule that the strongest model is kept for work the owner
     chooses to give it.
7. **The Studio-wide daily cap on coordinator launches.** Decided: 6 a day,
   changeable by a person from a terminal only.
8. **Order.**
   - Decided: slice 1 (read-only Work) now, alongside Ask's read-only Q&A.
   - Then slices 2 and 3 after one real Claude Code lane has run.
   - Then message, then Ask preparing launches.

## Not covered and not verified

- Slice 1 (read-only Work) is in v0.5.0, and tested with
  fictional fixtures and browser checks at 1440px and 390px, light and dark.
  It withholds route, repository and branch names while identifiers are off,
  and shows no usage or pull requests in the list. The
  screenshots here are static mockups with fictional data and have not been
  tested at 200% zoom or with forced colours.
- No live start of a lane or a coordinator from Work is recorded.
- Work cannot stop a lane or send it a follow-up turn: `lanes stop` and
  `lanes tell` are not built. A confirmed reply, approval or interrupt is
  recorded and [not delivered](../studio-api.md#lane-events-and-actions) to the
  lane's session. Work has no action that sends a person's text to a
  coordinator; `looptender reply` does that from a terminal.
- Coordinators on Codex, Grok Build, Antigravity or BB cannot be started from
  Work, and Ask cannot prepare a launch.
- Lanes and coordinators cannot be started from another device: remote Studio
  refuses both.
- Moving launched lanes with a loop to another device is not designed. Native
  lanes do not move yet.
