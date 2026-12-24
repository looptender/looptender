# Start a coordinator from Studio (design)

Status: **decided by the owner on 2026-12-12: "yes to all"** on the ten
questions in [section 5](#5-questions-for-the-owner), each as recommended.
Target: v0.6.0. Nothing is built, and slice 1 waits for #1065 (working
agreement) and #1063 (messages between loops). No code, configuration key,
command or Studio page changes with this document, and AGENTS.md is not
edited. The AGENTS.md wording quoted in
[the safety boundary](#3-the-safety-boundary) is accepted in principle; the
pull request that applies it shows the owner the exact text again.

The owner, 2026-12-12: "im not sure what it looks like but there has to be an
easy way to spin coordinators from studio imo", after "getting off bb is
important". Then: "on existing projects or otherwise", and "decoupling from bb
is cool but having feature parity".

**Added 2026-12-22, owner direction:** a person can also start a coordinator
on a signed-in account, for that coordinator only, without first creating a
standard route. The owner asked for starting a coordinator to be very easy,
as it is in BB. Where this page says routes come only from the standard list,
that is now one of two choices; see
[An account instead of a route](#an-account-instead-of-a-route).

This builds on two decided designs and does not reopen them:

- [Work](work.md) (decided 2026-12-07): Studio's **New** form starts a
  coordinator or a lane. A coordinator launch is `init --non-interactive` then
  `start`. Routes come from the standard route list (since 2026-12-22, or from
  one signed-in account, above). Launches are capped at
  6 a day across Studio. BB launches were "not now" (Work decision 4).
- [Moving a coordinator](transfer-to-headless.md) (decided 2026-12-12):
  one **Move to…** control, slice 1 in #1064. A headless route's own session
  started by a brief is the route's session, not a created conversation
  (its question 8).

What is new here: the flow made short enough to be the normal way to start a
coordinator, the core work it needs (most of it found by adapter trial 2), the
exact safety wording, the existing-project path, and a parity table against a
coordinator in BB.

## Why now: what a headless coordinator cost on 2026-12-12

Adapter trial 2 ran a real project's coordinator as a headless Claude Code
loop with Looptender lanes and no BB. Getting it to work took:

- a setup script that ran `init` twice, then rewrote each generated
  configuration by hand to add effort, permission mode, an allow-list, a
  separate working directory and Codex sandbox options;
- a start script with six person steps (pause the old loop, add a detached
  coordinator worktree, `lanes enable`, `registry add`, `start --background`),
  plus an undo script;
- after the first turn, a second reviewed patch to the configuration, because
  the coordinator was refused on four things the task needed
  ([#1069](https://github.com/looptender/looptender/issues/1069)):
  1. the wake names looptender by its absolute path, which the
     `Bash(looptender:*)` allow rule does not match;
  2. only the working directory is writable, so project memory and lane briefs
     were refused;
  3. the turn's `PATH` came from wherever the supervisor started, so a
     messaging tool was not found;
  4. a lane's `handoff.json` sits outside its worktree, so it is refused too.

The trial also found that a loop set up by `init` and `start` is not listed
in Studio until `registry add`, that `status` says "session: missing" while
the first turn runs, and that a person cannot see or message the headless
session from any app. None of this is visible to a person who clicks a
button, so every item becomes a default the launch writes, or a row in the
[parity table](#parity-with-a-coordinator-in-bb).

## 1. The flow as a person sees it

One page in Work, **New coordinator**. Everything is prefilled; the person
changes what they want and presses **Review**, then **Start**. Four sections,
one review, one confirm.

For a project Looptender already knows, the shortest path is three clicks:
**New coordinator**, pick the project, **Review** and **Start**. For a new
folder it is the same, plus choosing the folder.

### Sketch: new folder

```text
Work › New coordinator
───────────────────────────────────────────────────────────────
1  Project      [ example-app ▾ ]      /work/example-app
                main · clean · no Cortex memory yet
                ○ Known projects  ● New folder…

2  Runs in      ● Claude Code, headless      (recommended)
                ○ Codex, headless            no lanes yet
                ○ BB thread                  needs decision 4
                ○ Grok Build · Antigravity   not yet

3  Coordinator  Claude Code · Opus 5.5 · medium   [ change ]
   Lanes        same as coordinator               [ change ]
                up to 2 at once · 6 a day

4  Agreement    ● Standard  ○ Local only  ○ Hands-off
                own branch · batch pushes · you merge
                no paid calls · no production changes
   Goal         [ optional: what done looks like       ]

                                              [ Review ]
───────────────────────────────────────────────────────────────
```

### Sketch: known project

```text
1  Project      [ example-app ▾ ]
                Cortex memory · agreement: Standard (you, 12-10)
                Coordinator: Example · Coordinator (BB) · paused

                ● Start another coordinator here
                ○ Restart Example · Coordinator     resumes its loop
                ○ Replace it with a new one          takes over, old one kept
```

Sections 2 to 4 are filled from what the project already has: the agreement
and its goal are shown read-only with **change**, and the previous
coordinator's route is the default.

### Sketch: review

```text
Review: Example · Coordinator (Claude Code, headless)
───────────────────────────────────────────────────────────────
Creates   Cortex memory for example-app (5 files)
          a loop, wakes at most 120, deadline 7 days
          a detached worktree of origin/main for the coordinator
Starts    one headless Claude Code session (Opus 5.5 · medium)
          on the account you picked · usage 34% · read 4m ago
Lanes     on · Claude Code · at most 2 running, 6 a day · told once when a slot is free
Can       git, gh, looptender, npm, node  ·  write: its worktree,
          Cortex memory, lane briefs                   [ details ]
Cannot    push to main · merge · paid calls · production
Talks to  Looptender coordinator (messages, both ways)   [x]
Launches  2 of 6 today
                                        [ Cancel ]  [ Start ]
───────────────────────────────────────────────────────────────
```

**Start** is the one confirm. After it, Work shows the coordinator with
"first turn running" and the actions in its detail pane: Pause, Stop…,
Open session, and later Message… The person goes back to what they were doing.

### Defaults

| Choice | Default | Where it comes from |
| --- | --- | --- |
| Runs in | Claude Code, headless | Shared rule 1; the only adapter with lanes today |
| Coordinator route | The first standard route on that provider, at the effort rule 1 names | Work decision 2 (standard route list, no free model picker); since 2026-12-22 a person may pick [an account](#an-account-instead-of-a-route) instead |
| Lanes | Same provider and route as the coordinator, 2 running, 6 a day | Shared rule 1, revision 17 |
| Agreement | Standard preset | [Working agreement](https://github.com/looptender/looptender/pull/1065) (#1065, proposed) |
| Pushes | Batched | #1065 question 3, the deploy cadence direction |
| Wakes and deadline | 120 wakes, 7 days | Work requires both caps; 120 is trial 2's value, 7 days is proposed |
| Talks to | Paired with the device's other coordinators, both ways | #1063 (messages between loops) |
| Restart vs. another | Restart when the project's coordinator is paused or stopped | The existing resume control |

A choice that departs from a default shows "changed" in the review.

### An account instead of a route

Owner direction, 2026-12-22. With accounts signed in but no standard route,
the launch had nothing to offer and sent the person away to set up a route.
The launch now also takes an account, a model and an effort:

- **Which accounts.** Claude Code subscription accounts in the accounts
  catalog whose last known sign-in check says signed in, whose folder exists
  and which need no review on Accounts. Any other Claude Code account is
  listed with the reason it cannot be used, never left out silently. Codex accounts are a later slice.
- **Which models and efforts.** The model list Routes' add form reads, or the
  models Ask offers when that list cannot be read. Efforts are low, medium and
  high, with medium the default. The person picks from the list; there is no
  free text.
- **For this coordinator only.** The session gets exactly the reviewed
  account folder, model and effort. The standard route list, its defaults and
  other loops are never written, and the review says so.
- **Checked twice.** The account is resolved when the review is prepared and
  again at **Start**. An account that was changed, removed, signed out or lost
  its folder in between starts nothing and asks for a new review.

On the page, **Runs on** lists the accounts and the standard routes together,
with Model and Effort beside an account, and says why any other account cannot
be used. The first standard route is preselected, or the only account when
there is no route.

The standard route stays the default when neither is chosen. Permissions,
caps, lanes, the person checks and the hold on an unknown outcome are the same
for both.

### Existing projects

A project is "known" when it has a Cortex memory directory or a registered
loop. Three cases, all from the same page:

| Case | What happens | Reuses |
| --- | --- | --- |
| **Restart** a paused or stopped coordinator | The existing **Resume** review for that loop. Nothing new is created. | Everything: same loop, session, goal, sends |
| **Replace** it with a new coordinator (other provider, or a fresh session) | A successor loop (`init --succeeds`), the old loop superseded, the new one started. For a BB loop, the [Move to…](transfer-to-headless.md) control is offered instead when it applies. | Cortex memory, agreement, decisions record, shared rules pointer. Not the old loop's sends, holds or history (as `--succeeds` today). |
| **Start another** coordinator in the same project | A second loop, refused unless the person states its slice in one line (rule 13, step 1: "supervised and alone") | Cortex memory, agreement |

A known project never gets its memory files overwritten; Cortex init only
adds what is missing.

## 2. What core must do

Mapped to today's commands. "Gap" means no command does it now.

| Step | Today | Gap and proposed change |
| --- | --- | --- |
| List known projects and their coordinators | `registry list`, `cortex status` separately | A read-only `projects` section in the Studio snapshot: Cortex projects, their loops by role and state, their agreement summary |
| Check the folder | `init` checks for a Git checkout with a commit (#1060) | Same check in `prepare`, with branch and clean state shown |
| Cortex memory | `cortex init --project DIR --slug NAME` | The five standard files from rule 13, headings only, never overwriting (#1065) |
| Working agreement | Asked in chat by the coordinator (rule 13) | `agreement.json` written from the chosen preset (#1065) |
| Coordinator task | A hand-written task file | A neutral coordinator task from a fixed template: Cortex first, rule 13 for a new project or rule 10 for a replacement, the agreement inline, no thread, provider or model named (rule 7) |
| Headless configuration | `init --non-interactive --agent claude\|codex --project --account --model --task-file --memory-dir --display-name --max-sends` | A **coordinator profile** written by `init --role coordinator` (below); today every line of it is a hand edit |
| Coordinator worktree | Hand-made with `git worktree add --detach` | Created by the launch, detached at the base, under the loop's directory. This touches a repository: see question 6 |
| Registry | `registry add`; `init` registers only BB-thread loops (#1066) | `init` registers every loop it creates, so Studio lists it (trial 2 finding) |
| Lanes | `lanes enable --max-active --max-per-day`, person-only, terminal only | The same function behind the review's Lanes line |
| Messages | `messages allow`, person-only (#1063) | The same function behind the review's Talks to line |
| Start | `start --background` | Called by the confirm. The supervisor is handed to the user's service manager, as a start from a BB thread already is, so closing Studio does not end it |
| Check before starting | `doctor`, `validate` | `doctor` checks the profile: the wake's command prefix matches the allow-list, named tools resolve on the route's `PATH`, the working directory exists (#1059). Built: the working directory, and [the allow-list](../diagnostics.md#allow-list-for-looptender-commands-unreleased). Named tools on the route's `PATH` are resolved at setup only |
| First-turn status | `status` shows the observation taken before the wake | Say "first turn running" while the runner holds the turn lock (trial 2 finding) |
| Launch record and cap | `work-launches.json` for lanes, 6 coordinator launches a day decided | Extend the record to coordinators; count every confirmed launch, including a replacement |

### The coordinator profile

What `init --role coordinator` writes for a headless route, from a fixed
template and the review's choices, with nothing inferred from transcripts:

| Item | Claude Code | Codex |
| --- | --- | --- |
| Model and effort | `model`, `effort` from the route | `model`, `model_reasoning_effort` |
| Working directory | The coordinator worktree | The same |
| Permission mode | `acceptEdits` | `sandbox: workspace-write`, network on |
| Commands | `--allowedTools` with `git`, `gh`, looptender by bare name **and** absolute path, plus the toolchains ticked in the review | Not needed: the sandbox governs |
| Writable outside the worktree | `--add-dir` for the Cortex memory directory and the loop's `briefs/` | `writable_roots` for the same |
| Lane handoff | `Edit(//<state_dir>/native-lanes/*/out/handoff.json)` and `out/report.md` rules on the lane route (the handoff folder since #1098; lanes spawned earlier used `native-lanes/*/handoff.json`) | The lane's `out/` folder, added with `--add-dir` on its first turn ([native lanes](../native-lanes.md)) |
| `PATH` | `env.PATH`: the folders of looptender, `git`, `gh` and each ticked toolchain, resolved when the review is prepared and shown in **details** | The same |
| Idle spacing | `{first: 10m, max: 50m}` (already written by `init`) | The same |

Toolchains are offered as tick boxes. They are pre-ticked only from files in
the repository root (`package.json`, `Cargo.toml`, `go.mod`, `pyproject.toml`),
and the person sees the list. The profile never adds a permission flag beyond
the list the review showed, and never a mode that skips permission checks.

## 3. The safety boundary

### What happens today

`looptender start` on a loop whose first route is headless Claude Code or
Codex begins a session: the first wake runs the CLI with no saved session ID,
so the CLI creates one. AGENTS.md does not list this among the four cases in
which Looptender creates a conversation. The move design (question 8) records
the reading: it is the route's own session, not a created conversation.

That reading holds for a loop a person set up and started. But nothing
enforces who starts it. `init` and `start` have no person-only guard; only
`lanes enable` has one. An agent in a BB thread or in a supervised session can
run `init --agent claude` and `start --background` today, and so start a
headless session with only `max_sends` as its cap. Trial 2's script added its
own refusal for exactly that reason.

### The proposal

Starting a coordinator creates a conversation, whether a person clicks in
Studio or runs `start`. It becomes a fifth stated case, and the first start of
a headless loop becomes a person's step everywhere, not only in Studio.

Proposed AGENTS.md wording, **accepted in principle by the owner on 2026-12-12 (question 1); not applied here, and shown to the owner as exact text in the pull request that applies it**:

> The fifth is a coordinator a person starts: the first session of a loop
> whose first route is a headless agent, started only when a person confirms
> a review in their own local Studio session, or runs `start` from an ordinary
> terminal. The review shows the project, the route, the permissions and
> writable folders the session is given, the working agreement, the caps and
> any lanes; the session gets nothing the review did not show. Agents, BB
> threads and supervised sessions can neither prepare nor confirm it, and
> `start` refuses a loop's first session from them. Launches are one at a time
> per device and capped per day. Loosening the working agreement beyond its
> standard preset also needs the OS presence check. An unknown outcome holds
> the loop for a person and is never retried. A coordinator launch may also
> create one detached git worktree for the coordinator, and nothing else in a
> repository.

And in the Engineering bullet that names `lanes spawn` as the one exception to
"never edits a repository", the exception becomes two: `lanes spawn`, and the
coordinator worktree above.

| Question | Proposed answer |
| --- | --- |
| Who | A person only. Studio's existing person-session check (the same as Resume and Start a lane): a local session a person opened, on a panel a person started. |
| Where | Local Studio, or `start` from an ordinary terminal. Remote Studio only after passkey approvals exist, with an assertion bound to the review. |
| Reviewed | Yes: two-step `prepare` and `confirm`, two-minute single-use form, refused on any change since the review (route, caps, agreement digest, folder state). |
| Presence | None for the Standard or Local only presets, matching Resume and Start a lane. OS presence (Touch ID or password) when the review loosens anything: the Hands-off preset, extra permissions, or a lane route stronger than the coordinator's. That follows the rule that granting authority needs presence. |
| An agent session can never | prepare or confirm a launch; start a loop's first session; enable lanes; allow a message pair; widen a profile; start Studio itself. |
| Unknown outcome | The session start cannot be confirmed: the loop holds as `unknown`, the launch counts against the day's cap, nothing is retried, and Needs you shows it with **Open session** and the existing **Reset session…**. As built, the loop is held before the start is asked for and Needs you shows it as **Start unclear** with the safe next steps ([API](../studio-api.md#starting-a-coordinator-from-work)). |
| Partial setup | Each step is idempotent and recorded in the launch record. If a step before the start fails, nothing is started, the loop stays disabled, and Work offers **Finish setup**, which reviews only the steps left. |
| Stop | Pause and Stop work from any session, as today. Stop never deletes the worktree, memory or loop. |

### Comparison

| | `start` on a headless loop today | Studio launch, proposed |
| --- | --- | --- |
| Who | Anyone who can run the CLI, including an agent | A person in their own Studio session or terminal |
| Review | None; `init` prints a plan | One review of everything written and started |
| Cap | `max_sends` only | `max_sends`, a deadline, 6 launches a day, one at a time |
| Permissions | Whatever the configuration says, often hand-edited | The coordinator profile, shown in full |
| Listed in Studio | Only after `registry add` | Always |
| Unknown outcome | Holds (existing session safety) | Holds, counted, shown in Needs you |
| AGENTS.md | Not a stated case | The fifth case |

## 4. Slices

**Slice 1, useful off BB: one Studio launch for headless Claude Code.**
New coordinator for a new folder or a known project (Start another, Restart),
Standard and Local only presets, lanes on Claude Code, the message pair line,
the coordinator profile, registry on `init`, `doctor` profile checks,
first-turn status, the launch record, and the CLI's first-start refusal for
agent sessions. Codex is offered without lanes. Depends on #1065 (agreement)
and #1063 (messages) merging first; reuses #1056 for idle cost. About four
PRs: core profile and refusal, core launch API, Studio page, docs.

What a person can do after slice 1: start a supervised, lane-running
coordinator on a new or known project with no terminal and no BB.

**Slice 2: replace and Codex.** Replace a coordinator (successor loop), and
Codex lanes (native lanes slice 2), so a Codex coordinator has lanes on its
own provider.

**Slice 3: parity.** Message… and Open session for headless coordinators
(Work slice 5 and the open-in-app work), wake-causing message pairs (#1055
slice 2), and the BB thread option if decision 4 says so.

**Waits:** Hands-off preset (needs the presence helper), remote launch
(passkeys), Grok Build and Antigravity coordinators, Ask preparing a launch,
another device.

## Parity with a coordinator in BB

The owner: "decoupling from bb is cool but having feature parity". What a
coordinator started in BB has today, against one started headless from Studio
once slice 1 lands. **Has** = works; **partial** = works with a stated gap;
**missing** = not built.

| Capability | BB coordinator today | Headless from Studio | Closed by |
| --- | --- | --- | --- |
| Lanes on its own provider | Has (child threads, any BB provider) | Partial: Claude Code yes; Codex none | Native lanes slice 2 (roadmap K9); no PR yet |
| Lanes on several providers | Has | Missing: one route list per loop, Claude Code only | Native lanes slices 2 and 3 (K9) |
| Lanes report back to the coordinator | Has (BB tells the parent when a child finishes) | Partial: the settled-lane wake exists, but the lane's handoff write is refused under today's permissions | #1069, slice 1 here |
| Message other coordinators | Has (`bb thread tell`) | Partial: reports carried at the next wake, no wake caused | #1063 (slice 1); wake-causing pairs, #1055 slice 2 |
| Messages show who sent them | Has | Partial: a headless `bb thread tell` shows as the person | #1063 names the sending loop |
| Visible session | Has (BB thread view) | Partial: `claude --resume` in a terminal works; Claude desktop opens it only for a loop on the default login ([experimental, manual](../operations.md#opening-a-headless-session-in-a-providers-app)); Studio shows state, not transcript | Open-in-app work (no PR yet); Work list (in source) |
| Steer by typing | Has | Missing | Work slice 5, Message…; no PR yet |
| Model switch in place | Has (`bb thread update`) | Partial: edit the route in the configuration; next turn uses it; no Studio control | No PR yet; proposed for slice 3 |
| Handoff to another provider | Has (`transfer`, Move to… #1064) | Partial: limit-driven handoff to a headless fallback (fixture-tested); a person's move from headless not built | [Move design](transfer-to-headless.md) option A, slices after #1064 |
| Notifications | Has (BB push to phone) | Partial: Studio browser notices for Needs you; optional Telegram alerts; no phone push | Notifications via existing channels (direction, nothing built) |
| Permission prompts | Has (asked in the thread) | Missing: a denied tool is not reported; the allow-list is fixed | #1069 for the profile; typed permission wait, no issue yet |
| Listed in an app | Has (BB sidebar) | Partial: listed in Work only after `registry add` | #1066 pattern, extended in slice 1 |
| Status while the first turn runs | Has | Missing: "session: missing" | Slice 1 here |
| Survives an app restart | Partial: a supervisor started from a thread is handed to the service manager; one started by hand inside BB dies with it | Has once the confirm hands the supervisor to the service manager | Slice 1 here, reusing the BB-thread start path |
| Idle cost | Has (idle spacing on BB counts) | Partial: spaced, never held | #1056 |
| Context compaction | Has (Claude Code in BB) | Partial: expected, since the same CLI resumes the exact session; not observed on a long headless coordinator | Live check in the next trial |

## 5. Questions for the owner

Each has a recommendation and a one-word default.

Decided by the owner on 2026-12-12: "yes to all". Every question below is
decided as recommended: 1 yes, 2 yes, 3 yes, 4 later, 5 yes, 6 worktree,
7 yes, 8 ticked, 9 keep, 10 yes.

1. **Fifth case.** Accept the quoted AGENTS.md wording, so starting a
   coordinator is a stated case that only a person can do?
   Recommended: yes. **Default: yes.**
2. **Presence.** No Touch ID for a Standard or Local only launch; Touch ID or
   password when the review loosens anything? Recommended: yes, it matches
   Resume and the grants rule. **Default: yes.**
3. **Close the CLI path.** Make `start` refuse a headless loop's first session
   from agent sessions too, not only in Studio? This changes today's behaviour
   for any agent that starts loops by itself. Recommended: yes, in slice 1.
   **Default: yes.**
4. **BB thread as a place to run.** Work decision 4 said "not now" to Studio
   creating BB threads. Keep it out until the headless parity rows are closed,
   and offer the option greyed with "start it in BB and say add looptender"
   (#1067)? Recommended: later. **Default: later.**
5. **A second coordinator in one project.** Allow it only with a one-line
   slice the person writes in the review? Recommended: yes, per rule 13
   step 1. **Default: yes.**
6. **Coordinator worktree.** Let the launch create one detached worktree for
   the coordinator (a second exception to "never edits a repository"), rather
   than running it in the person's own checkout? Recommended: worktree; trial 2
   needed it so the coordinator never touches the person's working files.
   **Default: worktree.**
7. **Toolchains.** Pre-tick toolchains only from files in the repository root,
   always shown, never added silently? Recommended: yes. **Default: yes.**
8. **Message pair by default.** Tick "Talks to" for the device's other
   coordinators, so a new coordinator stays in contact from its first turn?
   Recommended: ticked; the person can untick it. **Default: ticked.**
9. **Daily cap.** Keep 6 coordinator launches a day (Work decision 7), with
   restarts through Resume not counted and replacements counted?
   **Default: keep.**
10. **Order.** Slice 1 as described, after #1065 and #1063 merge?
    **Default: yes.**

## Not covered and not verified

- Nothing here is built; the decisions above approve the design, not an implementation. The trial evidence is from one project on one
  device on 2026-12-12; the permission findings were seen with the real
  Claude Code CLI, and the patched profile was rehearsed with stand-in agents
  only.
- The sketches are text, not tested layouts.
- Codex sandbox behaviour for writes to `writable_roots` and for lane
  handoffs has not been observed.
- Remote launch, other devices and other harnesses are out of scope.
