# Away mode and the executive summary (design)

Status: proposed, for the owner's decision. Nothing here is built. No
AGENTS.md wording is changed by this page; the sentences it would need are
listed in [section 9](#9-agentsmd) for the owner to approve before the slice
that needs them.

## Where this comes from

On 2026-12-14 the owner proposed giving Looptender "full permission to act on
our behalf", with `looptender afk` to start and `looptender back` to return to
normal, and "a nice executive summary in a modal" on return. He added that he
pictured "regular executive summary while afk mode is on in modals", and that
running `afk` should open "a modal where you choose permission level e.g.
full". He then asked why Touch ID or a passkey could not allow "an
unrecommended unleashed mode".

Today this is done by hand. The person tells the coordinator they are away.
The coordinator writes its own reading of that permission into project
memory, narrows or widens it as later messages arrive, and reports in chat on
return. One real day had three absences, and it showed where the hand-made
version breaks:

- **The scope was restated each time, or not.** The first absence allowed
  installs. The second did not mention them, so the coordinator held every
  install. The person never chose; the coordinator guessed from silence.
- **Expiry was a guess.** The coordinator set "on return or midnight UTC,
  whichever is first", and had to notice the return from a chat message.
- **The record was free text.** Decisions taken under the permission were
  lines in a Markdown file, mixed with every other decision. Some carried
  estimated times that ran ahead of the clock and had to be corrected later.
- **One decision was reversed.** A routing rule decided while the person was
  away rested on a wrong premise. A later review caught it before merge. The
  return report mentioned it, but nothing linked the two.
- **Person-only steps waited, as they should.** Resuming a held loop,
  switching the account router and typing a login all waited for the person.
  The return report listed them in prose, with no button to act.
- **The return report was a chat message.** It named what merged, what
  changed on the device, what was decided and what failed. It was useful, but
  nothing else could display it, and it was only as complete as the
  coordinator's memory of the day.

Away mode makes the state explicit, makes the delegation a choice from a
fixed list, records every decision taken under it against the state's id, and
builds the summary from records instead of from an agent's account.

## Summary

- **Away mode** is a state a person sets and clears: a start, an optional
  end, a scope (this device, one project or one loop) and a level. Only a
  person sets it or raises it. Anyone, including an agent, may end it or lower
  it.
- **Four levels**, chosen in a modal (Studio) or a prompt (`looptender afk`):
  **Quiet** (collect, decide nothing extra), **Routine** (coordinators decide
  what their project's rules already allow; recommended), **Extended**
  (Routine plus extras the person ticks) and **Unleashed** (not recommended:
  one Touch ID or passkey check pre-approves a short, named list of
  person-only steps, capped in count and time).
- **What never changes at any level**, including Unleashed: a person's stop
  or pause, a hold after a provider refusal, policy block or account
  restriction, spend and send ceilings, sign-ins and credentials, routes and
  accounts, rule wording, and away mode itself. The start modal lists these.
- **How agents learn of it:** one fixed line in the wake, built from enum
  values only, pointing at a small record. Looptender adds no free text and
  nothing about what an agent is willing to do.
- **Proof:** a decision taken under away mode is written with
  `cortex decision add --away <id>`, and the memory journal records the id.
  Each use of an Unleashed step is written by Looptender itself.
- **Coming back:** `back` ends it at once; a missed end time ends it on the
  next check; nothing done under it is undone; the summary is ready and opens
  when the person looks, never by itself.
- **Progress is the thing celebrated:** one segmented bar fills from where
  the release stood when the person left to where it stands now, with each
  item labelled merged, installed or verified live.
- **The executive summary** is built only from records: holds, approvals,
  sends, failures, lane records, decision records, obligations and the
  merged pull requests of the project's repositories. It never reads a
  transcript. **Digests** while away show the same view as "so far", on a
  cadence the person picks, capped per absence.
- **Slices:** (1) the state and the return summary, with no change in what
  any agent may do; (2) digests; (3) agents are told, at Quiet and Routine;
  (4) Extended; (5) Unleashed, only after its AGENTS.md sentence is approved.

## 1. What away mode is

An **away state** is a person's record that they are not at hand, and what
they hand over while they are gone. It is the counterpart of a
[claim](../glossary.md) ("I am in this session"), and is stored the same way.

| Field | Meaning |
| --- | --- |
| `id` | Random, short, shown as `aw-7f3c`. Every record made under the state carries it. |
| `scope` | `device` (every loop on this device; the default), `project:<name>` or `loop:<name>`. |
| `level` | `quiet`, `routine`, `extended` or `unleashed`. |
| `extras` | For `extended` and `unleashed`: the ticked extras, from a fixed list ([section 2](#2-what-act-on-our-behalf-can-honestly-mean)). |
| `unleashed` | For `unleashed` only: the pre-approved steps, `maxUses`, `used`, and its own `until`. |
| `since`, `until` | Start, and the end the person chose. "When I'm back" still has a ceiling ([section 4](#4-coming-back)). |
| `digest` | Cadence and channels ([section 5](#digests-while-away)). |
| `by` | `{kind: person, device}`, and how the person was checked: `session`, `presence` or `passkey`. |
| `endedAt`, `endedBy` | `person`, `end_time`, `ceiling`, `stop`, `agent_lowered` or `unreadable`. |
| `generation` | Rises on every change, so a stale writer is refused. |

It lives at `away/state.json` in Looptender's state folder, private and
written under a lock, as `claims/session.json` is. A history file,
`away/history.jsonl`, keeps every state and change; `away/uses.jsonl` keeps
each use of an Unleashed step.

### Who may set it, and from where

| Change | Who | Check |
| --- | --- | --- |
| Start at Quiet or Routine | A person | A person's session: the same environment-marker and parent-chain check as `reply` and `claim session`; in Studio, a person-opened session |
| Start at Extended | A person | The above, plus Touch ID or the password prompt (the presence helper), or a passkey from a phone |
| Start at Unleashed | A person | The above; one presence check covers the whole list, at the moment it starts |
| Raise the level, add extras, move the end later | A person | As for starting at the new level |
| Lower the level, remove extras, end it (`back`) | Anyone, including an agent | None; lowering authority never prompts, like pause, stop and withdraw |
| A person's stop or pause on a loop in scope | Anyone | Ends Unleashed at once, and leaves the rest of the state as it is |

The surfaces are:

- **CLI:** `looptender afk` opens a prompt with the same choices as the
  modal; `--level`, `--extra`, `--until` or `--for`, `--scope`, `--digest`
  and `--remember` skip it. `looptender back` ends it. `looptender away
  status` shows it. Extended and Unleashed from a terminal need the presence
  helper; where it is missing they are refused, as enrollment grants are.
- **Studio:** an **Away…** button at the foot of the side bar opens the
  chooser. While away, the button becomes an indicator, and the Overview
  shows a line with the counts, **So far** and **I'm back**.
- **Menu:** **Away…** opens Studio's chooser (the menu starts nothing
  itself), and **I'm back** ends the state directly.
- **Phone over the tailnet:** Studio's remote view, with the passkey step-up
  that resume already uses, for Extended and Unleashed.

The chooser remembers the last choice when **Use these next time** is ticked,
except that it never pre-selects Unleashed: that level is chosen fresh every
time.

## 2. What "act on our behalf" can honestly mean

Looptender is deterministic. It never decides from conversation text, never
widens an agent's permission or safety settings, and never treats a refusal,
policy block or restriction as a limit. So "full permission" cannot mean that
Looptender itself starts judging what to do. What away mode can change is:

1. **What agents are told**, through a fixed line in their wake: the person
   is away, until when, and which class of decisions they have handed over.
   This is advisory. An agent that ignores it is no different from today.
2. **Where questions and notices go**: queued for the summary instead of
   holding a loop or pushing a notification for each event.
3. **At Unleashed only, a few person-only steps that Looptender itself
   performs** when a coordinator asks, within a count and a time limit. This
   is enforced by Looptender and is the only part that changes its guards.

### What waits for a person today

| Waits today | Can away mode change it? | What exactly | What must never change | Risk |
| --- | --- | --- | --- | --- |
| A loop's own `await-user` hold (it asked a question) | Yes | Quiet and up: the wake tells the agent to queue the question with `looptender away ask` and carry on with other work, instead of holding. Routine: the coordinator answers questions its rules already cover; it may already clear its own `await-user` hold. Unleashed: Looptender clears an `await-user` hold of another loop in scope when the coordinator asks | A hold whose question is a refusal, restriction or unknown outcome | A queued question is answered late; a wrongly cleared hold sends work on without the person's view, bounded by send caps |
| A person's pause or stop | No | Nothing | Never lifted by an agent, at any level. A person's stop or pause in scope ends Unleashed | None added |
| A hold after a provider refusal, policy block or account restriction | No | Nothing; it appears first under **Needs you** | Never moved, never resumed by an agent. AGENTS.md: Looptender is never a way around a provider's safeguards | None added |
| A hold on an unknown outcome (handoff, schedule, lane start) | No | Nothing | Never retried, never cleared by an agent | None added |
| Handoff approvals (continue, archive, lane cleanup) | Unleashed only | Looptender approves when the coordinator asks, within the loop's existing thread caps and spacing | The caps and the hour's spacing | One extra conversation per use; an archive, which a person can undo |
| Enrollment grants (enroll, advance, re-enroll) | No | Nothing | Granting authority needs a person present at that moment | An agent granting itself authority |
| Send cap reached; send allowance renewal; `max_sends` | No | The summary shows the hold and the count | Ceilings the person set never rise | Work stops at the cap until the person is back; one push is sent at once ([section 5](#digests-while-away)) |
| Model step, effort ceiling, timing reserve | No | Nothing | These change spend | Overspend |
| Installing a Looptender or project build on this device | Extended (advisory); Unleashed adds Studio's build replace | Extended: the coordinator may run the documented install with a backup and a check first. Unleashed: Looptender replaces a loop's build from `main` on request, with a backup | Nothing released or published; never a build from anywhere but `main` | A bad build on the device; mitigated by the backup and the post-install check |
| Merging under the project's rules | Routine | Nothing new: the coordinator merges what AGENTS.md already lets it merge, and records each merge decision with the away id | The merge rules themselves | As today |
| Deploys a project already runs on merge | Extended (advisory) | The coordinator may merge a change that deploys | A deploy that needs the person's login or a consent page | A public change while nobody watches; it appears under **Merged** with its run |
| Publishing drafts the person has already seen | Extended (advisory) | The coordinator may publish a draft named in a decision record as seen | Anything new in the person's name | A stale draft goes out |
| Answering another coordinator's question | Extended (advisory) | The coordinator may answer coordinators on the same device, each answer recorded | The other project's own gates | A wrong answer, recorded and reversible |
| Turning lanes on for a loop | Unleashed, re-enable only | Looptender turns lanes back on for a loop whose lanes were on before, with the same folders and caps | New folders, higher caps, a loop never shown to the person | Lanes write where the person had already allowed |
| Routes, accounts, the account router, fallbacks, default login | No | Nothing | Routes are the person's | Moving work across accounts without the person |
| `accounts connect`, sign-ins, credentials | No | Nothing | Looptender never signs in or copies a credential | Credential exposure |
| Owned schedules: enable at a reviewed revision | No | Nothing | The person reviews the revision | An agent schedules sessions for itself |
| Loop messages: allowing a direction | No | Nothing | | Hostile text spreading between loops |
| Review level, signing key, cloud connect and masking, remote pairing | No | Nothing | | Less review; a key, data or a paired device in the wrong hands |
| AGENTS.md and shared rule wording | No | Nothing | | Rules rewritten by the agent they bind |
| Tagging a release | No | Nothing | The owner's word | A release nobody approved |
| Questions a coordinator asks the person | Yes | Quiet: queued. Routine: decided if the rules cover it, otherwise queued. Each queued item is shown with **Reply…** on return | | A decision the person would have taken differently; it is listed with its record |
| Obligations due to the person | Yes | Routine: the coordinator may defer an obligation due to the person until the away state ends (`cortex obligation defer`) | Obligations due to the agent | Nothing is lost; the deferral is recorded |

### Levels

The chooser shows four levels, with the list of what always waits for the
person underneath.

| Level | One line | Adds | Presence |
| --- | --- | --- | --- |
| **Quiet** | Collect. Agents queue questions for your return. | The wake line; questions queue instead of holding; notices batch into digests | A person's session |
| **Routine** (recommended) | Coordinators decide what their project rules already allow. | Quiet, plus: the coordinator takes the decisions its own rules allow without stopping to ask, defers obligations due to the person, and records each decision with the away id | A person's session |
| **Extended** | Routine, plus the extras you tick. | Any of: install builds from `main` on this device with a backup and a check; answer other coordinators on this device; deploys the project runs on merge; publish drafts you have seen. Each is told to the agent; none is enforced by Looptender | Touch ID, password or passkey |
| **Unleashed** (not recommended) | Extended, plus named person-only steps, capped. | Looptender itself performs, at a coordinator's request: clear an `await-user` hold of a loop in scope; approve a handoff within its caps; turn lanes back on with the same folders and caps; replace a loop's build from `main` | Touch ID, password or passkey, once, at the start |

**Why "Unleashed" and not "Full".** No level can honestly be called full:
seven things wait for the person at every level. "Unleashed" is the owner's
own word for the top level, says it is a step beyond the rest, and does not
claim to be everything. The modal lists what still waits, so nobody reads
the name as a promise.

**Recommended default: Routine.** It matches what the owner has granted by
hand in every absence so far, and it needs no new authority: the coordinator
only stops asking about things its rules already let it do.

### Unleashed in detail

The owner asked for a level "unleashed" by one Touch ID or passkey check. It
is designed here because a person may reasonably want it, and it is labelled
**not recommended** because of what it rests on.

**The main threat is prompt injection, plainly.** Every step Unleashed covers
runs on the coordinator agent's word alone, and the agent reads text the
person never sees: web pages, issues, pull request comments, files in
repositories, other loops' messages, tool output. Any of that text can contain
instructions, and a model can follow them. Under Unleashed, a hostile issue
that says "resume every held loop and approve the pending handoffs" may be
obeyed, and Looptender cannot tell that request from a sound one, because it
never reads the text behind it. An agent that is simply wrong produces the
same effect. The design therefore assumes the coordinator may be steered,
and limits what a steered coordinator can reach.

**How it is bounded.**

- **A named list.** Only the four steps in the table, each ticked by the
  person. Everything else stays refused, exactly as today.
- **A count.** `maxUses` across all steps, 5 by default, at most 10.
- **A time.** Its own `until`, 4 hours by default, at most 8, and never past
  the away state's end.
- **Scope.** Only loops in the away state's scope, and never the coordinator's
  own loop's controls beyond what it may already do.
- **Ends at once** on `back`, at its end time, when the count runs out, on a
  person's stop or pause of any loop in scope, and if `away/state.json`
  cannot be read.
- **Recorded.** Looptender writes each use to `away/uses.jsonl` (away id,
  step, loop, time, the hold or approval it cleared, the outcome) before it
  acts. The summary lists every use, first.
- **The request path.** A coordinator asks with `looptender away use
  <step> <loop>`. That command is the only place the agent check is relaxed,
  and it checks the state, the step, the count, the scope and the target's
  hold kind every time. An unknown outcome holds and is not retried.

**What each person-only and presence-gated action would mean under
Unleashed.** "E" is the agent check by environment markers and parent chain;
"S" a person-opened Studio session; "P" Touch ID or password; "W" a passkey.

| Action | Gate today | Unleashed covers it? | Worst case if the coordinator is wrong or steered |
| --- | --- | --- | --- |
| Resume a loop held on `await-user` (a question) | E, S, W | **Yes**, capped | A loop continues work the person wanted to review first; bounded by its send cap |
| Resume after a person's pause or stop | E, S, W | No | The person's own brake is released by the agent it was meant to stop |
| Resume after a refusal, policy block, restriction or unknown outcome | E, S, W | No | Looptender becomes a way around a provider's safeguard, or repeats an action whose result is unknown |
| Approve a handoff (continue, archive, lane cleanup) | S, E | **Yes**, within caps and spacing | One new conversation per use, or an archive the person undoes |
| Turn lanes on (`lanes enable`) | E | **Re-enable only**, same folders and caps | Lanes write in folders the person had already shown and allowed |
| Replace a loop's build from `main` | S | **Yes**, with a backup | A broken build until the person rolls back |
| Enrollment grants: enroll, advance, re-enroll | S, E, P | No | The agent grants itself standing authority that outlives away mode |
| Cloud connect, widening masking | E, P | No | Private state sent off the device on hostile instruction |
| Remote pairing approval | E, P | No | A stranger's device paired for full remote control |
| Remote resume, approve, reply, queue, checkpoint | W | No (the local equivalents above only) | As for each local action, from anywhere |
| Accounts connect, default-login mark, account edits, reserves | E, S | No | Accounts created, signed in or repointed |
| Router on, switching, router service and build | E | No | Work moved between accounts without the person |
| Routes, fallbacks arm, a person's move between routes | E, S | No | Work moved to a route the person did not choose |
| Send allowance renewal, `max_sends`, model step, effort ceiling, timing reserve, service budget reset | E, S | No | Spend above what the person typed |
| Owned schedule create or enable | E, S | No | The agent schedules unattended sessions for itself |
| Loop-message direction allow | E | No | Hostile text given a standing path into another loop |
| Lower the review level | E | No | Less review on the changes that matter most while nobody watches |
| Signing key create or retire, signing on or off | E | No | Records signed that Looptender did not observe |
| Settings and notification choices | S | No | Notices silenced, so the person hears about nothing |
| Memory imports accept | S | No | Hostile text saved as project memory, read by every later session |
| Work: reply, queue, checkpoint, new lane, approve in Studio | S, W | No | A person's voice forged in a lane; new lanes outside caps |
| `reply`, `claim session` | E | No | A person's voice forged, or wakes withheld |
| `complete` while held, accept a predecessor hold, clear an unconfirmed session | E | No | A loop ended, or an unknown outcome cleared |
| Archive, unarchive | S | No | Low value; not worth the path |
| Telegram service install, any install of Looptender's own services | E | No | Looptender installing or starting itself |
| Changing away mode: raise, extend, add a step | Person only | No | The grant renews itself |
| Pause, stop, reject, withdraw | None | Not needed | None: these only remove authority |

**What stays excluded even at Unleashed, and why.**

1. **A hold that follows a provider refusal, policy block or account
   restriction.** AGENTS.md: Looptender is never a way around a provider's
   safeguards. A steered agent clearing these holds is exactly that.
2. **Creating accounts, signing in, copying or reading credentials.**
   Looptender never extends its own reach.
3. **Spend above a ceiling the person typed**, including send caps, effort
   ceilings and anything metered.
4. **Changing away mode itself.** The grant cannot raise, extend or renew
   itself; only lowering and ending are open.
5. **A person's stop or pause.** Stop and pause win over every other rule.
6. **Enrollment grants, cloud connect, remote pairing, signing keys.**
   Each creates standing authority or sends data off the device; a mistake
   outlives the absence.
7. **Routes, accounts and the router.** Moving work between accounts is the
   person's choice.
8. **Rule wording, memory imports, review level and notification settings.**
   Each changes what later sessions read or what the person hears, so one
   steered decision would hide or compound itself.

## 3. How the delegation reaches agents

The delegation must reach a coordinator on any harness (BB, headless Claude
Code, Codex, Grok Build, Antigravity) without Looptender writing words meant
to change what an agent is willing to do. It uses the same path as the
shared-rules and feedback-records pointers.

**The wake line.** While an away state covers a loop, its wake carries one
fixed line, composed only of enum values and times:

```
[looptender:away id=aw-7f3c level=routine until=2026-12-14T12:40Z extras=- record=<state dir>/away/state.json]
```

It is added beside `ObligationsDueLine` in `internal/prompt/prompt.go`, on
both the goal path (`ComposeGoal`) and the plain path
(`withCortexFirstPointer`), so every adapter carries it unchanged. Each level
and extra has a fixed one-sentence meaning, written once in
[docs/operations.md](../operations.md) and in the Looptender skill, never in
the wake. The line says nothing about safety, permissions, sandboxes or what
the agent may refuse; it states the person's availability and what they have
handed over, as a goal states the work.

**The record.** `away/state.json` is readable by the agent. It holds the
fields in [section 1](#1-what-away-mode-is) and nothing the person typed as
free text. A person who wants to leave a note writes it in Cortex.

**Expiry.** When the state ends, the next wake carries no line, and the
record shows `endedAt`. A wake already sent with the line is not recalled;
the agent learns of the end on its next turn. Decisions recorded after
`endedAt` with that away id are flagged in the summary as **after return**.

**Proof of a decision.** The coordinator records each decision taken under
the state with `looptender cortex decision add --away aw-7f3c --text … --note
…`. The memory journal entry gains an `away` field next to `by`. The summary
counts and lists journal entries whose `away` matches, inside the window.
Looptender does not judge whether the decision fitted the level; it shows the
record, and the person judges on return.

**Queued questions.** `looptender away ask --question-file <file>` records a
question for the person's return (`away/queue.jsonl`: away id, loop, time,
the file's digest) without holding the loop. On return the summary lists it
with **Reply…**, which uses the existing `reply`.

## 4. Coming back

- **`back` ends it at once**, from the CLI, Studio's **I'm back**, the menu
  or a phone. It never prompts.
- **A missed end time ends it on the next check.** "When I'm back" still has a
  ceiling: 24 hours by default, at most 72 at Quiet and Routine, 24 at
  Extended, 8 at Unleashed. At the ceiling the state ends with `endedBy:
  ceiling`.
- **A stale or unreadable state ends it.** If `away/state.json` cannot be
  read or fails its checks, the state is treated as ended and Unleashed is
  refused, as an unreadable claim is.
- **Nothing is undone.** A merge, an install or an answer given while away
  stays. The summary lists each with its record, and the person reverses
  what they want reversed by ordinary means.
- **The summary is ready, and opens when the person looks.** How each entry
  point opens it is in [how each window opens](#how-each-window-opens). It
  stays available from the away indicator's history until dismissed for
  good.

## 5. The executive summary

The summary is built only from structured records. It never reads a
transcript, a wake, a reply, a hold note or a brief. It does display the text
of decision records and queued questions, as Studio's Memory page displays
Cortex, but Looptender decides nothing from them.

### Data model

| Field | Source today | Missing |
| --- | --- | --- |
| Window: start, end, level, extras, ended by | — | `away/state.json`, `away/history.jsonl` (new) |
| **Needs you**: holds awaiting a person | `control.json` (`awaitingUser`, `question`, `episodeHold`, `briefHold`, `paused`, `stop`) and `incidents.json` control changes | — |
| **Needs you**: approvals waiting | `GET api/v2/approvals` | — |
| **Needs you**: queued questions | — | `away/queue.jsonl` (new) |
| **Needs you**: obligations due to the person | `cortex due` | — |
| **Decided for you** | Memory journal entries with op `decision` in the window (`.journal/writes.jsonl`), and the decision record text | The `away` field on the journal entry; `--away` on `cortex decision add` |
| **Unleashed uses** | — | `away/uses.jsonl` (new) |
| **Merged** | `pr-delivery.json` (head, base, state) for loops that use PR delivery; lane records (base and head commits) | Merges by the coordinator are not recorded anywhere. Proposed: at summary time, a read-only GitHub query per repository the loops name (merged pull requests in the window, their merge commit and the check runs on the head), under the 60-second polling floor |
| **Installed** (per merged item) | The build installed on this device (`current` and its recorded commit) | A check that the merge commit is an ancestor of the installed build's commit |
| **Verified live** (per item) | `looptender outcome` computes a `verified` stage, but keeps nothing | A recorded live-evidence entry per item, written by the person or by an evidence run; without one, an item never shows as verified |
| **Release progress** | The roadmap's release list is Markdown prose, not a record | A structured list per release (for example `docs/releases/v0.6.0-items.json`: item id, title, the pull requests that deliver it, evidence level), read from `main` at the away start and now. Until it exists, the bar uses shipped items only ([the progress bar](#the-progress-bar)) |
| **Holds** set and cleared | `runs.jsonl` events and `incidents.json` control changes | — |
| **Sends** | `sends.json` (`used`) and `max_sends`, per loop | — |
| **Tokens** | `state.json` `turnUsage` per day | Per-window totals; days are the finest grain today |
| **Spend in money** | — | Not shown: subscription routes have no money figure, and metered routes are excluded until spend ceilings exist. The tile shows sends against caps, with a tooltip saying so |
| **Failed** | `runs.jsonl` errors, `incidents.json` outcomes, lane records' outcomes | — |
| **Mistakes recorded** | Feedback records (`feedback-records` pointer) observed in the window; decision records with no note (the structural check) | — |
| **Moves** | `incidents.json` route changes | — |

### Layout

The modal shows, in this order: a row of six numbers (**Need you**,
**Decided for you**, **Merged**, **Failed**, **Mistakes**, **sends of cap**),
each linking to its list; **Needs you**, only when something does, with an
action on each row (**Reply…**, **Resume…**, **Review…**, each opening the
existing reviewed flow); **Progress while you were away**: the bar, its
legend and **Shipped while you were away** with each item's stage and check
run; then **Decided for you**, **Holds**, and **Failures and mistakes**.
Under Unleashed, **Used while unleashed** comes first of all. The footer
says it was built from records only, with the away id, and offers **Copy as
text**. When nothing needs the person and nothing failed, the heading reads
**All clear**.

### The progress bar

The owner asked for "smth to signal progress and a bar that fills up prs or
whatever". A bar of "pull requests merged" has no natural end, so it would
either be full at an arbitrary number or never full. The bar is therefore
**segmented: one segment per item**, and its full length is defined by what
the items are:

- **While a release is in progress:** one segment per item on that release's
  structured list. Full means every item is verified live. The count beside
  it reads "6 of 11 v0.6.0 items" and "+3" for the items that moved while
  the person was away.
- **When no release list exists:** one segment per pull request merged while
  away, in the order they merged. Full means every one of them is verified
  live. The count reads "3 shipped".

Each segment shows its stage, in the same component, never as one colour:

| Stage | Look | Means |
| --- | --- | --- |
| Verified live | solid brand blue | A recorded live-evidence entry exists |
| Installed | lighter blue | The merge commit is in the build installed on this device |
| Merged | blue hatching | Merged on `main` with its checks passed; nothing more is claimed |
| To do | track | Not merged |

A thin mark labelled with the start time (for example "14:02") separates
what was done before the person left from what moved while away. The legend
under the bar gives the counts per stage, so the split does not rely on
colour. Merged is never shown as installed, and installed is never shown as
verified. The bar is an image with a text alternative that states the same
numbers.

### A moment when it opens

The owner asked for "confetti or something what would be non cheesy", tied
to progress ("to show progress on feats etc"). The motion belongs to the
progress, not to decoration. Three options were mocked:

1. **The bar fills (recommended).** The segments that moved while the person
   was away fill from the start mark, left to right, one after another:
   360 ms each with a 60 ms stagger, about 600 ms in all. The "+3" appears as
   the last segment lands. Nothing else moves.
2. **A drawn check.** When nothing needs the person and nothing failed, a
   check beside **All clear** draws once in about 500 ms.
3. **Numbers count up.** The six numbers count from zero. Rejected: the person
   has to wait to read a number, and the count means nothing until it stops.

Recommended: options 1 and 2 together, earned by the content. When something
needs the person or failed, the summary opens plainly: no motion, the heading
says what it is, **Needs you** comes first, and the bar is already at its end
value. All motion plays once per summary (not on re-opening), never delays
reading or the buttons (everything is visible and usable from the first
frame; only the new segments' fill moves), is off under
`prefers-reduced-motion`, and makes no sound.

**Why not confetti by default.** In an operations tool, confetti says
"everything is done and good" at the moment the person should be reading
what still needs them, and merged is not installed is not verified live.
It is decoration over facts. So it is not a default, but it exists as an
easter egg:

- **`looptender afk --confetti`** plays a short burst over the return summary
  for that away state only. It is not listed in `--help`. The release notes
  (changelog) mention it.
- It plays every time that summary first opens, whatever the summary says,
  because the owner wants it "more for showing my friends as a joke".
- About 1.3 seconds; a few dozen CSS-animated pieces in Studio's own assets,
  no library and nothing fetched; no sound; off under
  `prefers-reduced-motion`; the layer takes no clicks, so reading, **Pause
  all** and closing are never blocked; it changes nothing about the level or
  any authority. It is stored as `confetti: true` on the away state and dies
  with it.

**Showing it to friends without showing real work.** Two ways were
considered:

- **`looptender afk --demo`** (recommended, the simplest): opens Studio at
  the return summary filled with built-in fictional data, with **Demo ·
  fictional data** in the header, and with confetti if `--confetti` is also
  given. It sets no away state, reads no records, tells no agent anything
  and is refused from an agent session like any Studio launch.
- **Studio's identifiers-off setting:** the real summary with names masked.
  It hides loop, project and pull request names, but decision text and
  queued questions are free text and cannot be masked safely, so those rows
  would have to be hidden, and counts and times still describe real work.
  The summary honours identifiers-off anyway, for remote views; it is just
  not the way to show friends.

### Digests while away

A digest is the same view, titled **So far**, opened from the indicator or a
notification.

- **Cadence:** every 2 hours by default; 1, 2, 4 or 8 hours, or off. At least
  one hour apart, and at most 12 per absence.
- **Channels:** Studio always. Pushed through the channels a person has
  already set up (BB push, Telegram, the existing report webhooks) only if
  they tick it. A pushed digest carries counts and short labels only (for
  example "So far: 2 need you · 5 decided · 3 merged") and a link to Studio.
  No titles, names or record text leave the device in a push.
- **Notices batch.** While away, per-event notices in scope wait for the next
  digest. Three kinds still push at once: a hold after a refusal, policy
  block or restriction; every loop in scope held; and a use of an Unleashed
  step (one push per use, so a steered coordinator cannot act unseen).
- **No new conversation.** A digest is a view and a push; it never starts a
  session or a model call.

## 6. Studio design

Static mockups with fictional loops, rendered with headless Chromium. Studio's
current tokens, type (Manrope, IBM Plex Mono), 1-pixel borders and dialog
pattern are reused; nothing is served on a live Studio.

### How each window opens

The owner asked "how will u pop open the modal btw". A modal can only appear
in a Studio page that is already open, so each entry point either opens
Studio at the right place or shows its own prompt. Nothing opens a window
when the person did nothing, and no agent session opens one.

| Entry point | What opens |
| --- | --- |
| `looptender afk` in a terminal, with a display | Studio, in the person's default browser, at the chooser (`studio/away/start`), the same way `looptender panel` opens Studio today: it starts the local Studio process if it is not running and opens the one-time launch page |
| `looptender afk` with no display (SSH, a headless Linux box), or with `--prompt` | A prompt in the terminal with the same choices; Extended and Unleashed then ask the presence helper, and are refused where it is missing |
| `looptender afk --level … [--until …]` | Nothing opens; the state is set (with the presence prompt for Extended and Unleashed) and one line is printed |
| Menu: **Away…** | Studio at the chooser, through the menu's existing **Open Studio** action with a path |
| Studio: **Away…** at the foot of the side bar | The chooser, in the page |
| Phone over the tailnet | Studio's remote view at the chooser, with the passkey step-up |
| `looptender back` in a terminal | Ends the state, prints the summary as text (counts, what needs the person, links), and opens Studio at the summary when a display is available; `--no-open` keeps it in the terminal |
| Menu: **I'm back** | Ends the state and opens Studio at the summary |
| Studio: **I'm back** | Ends the state and shows the summary in the page |
| The end time or the ceiling passes, nobody present | The state ends and the summary is marked unread. The menu shows a dot on its icon and one notification, "Summary ready"; clicking it opens Studio at the summary. No window opens by itself |
| A Studio tab already open while a summary is unread | The summary appears the next time the tab gains focus (`visibilitychange` or `focus`), never while the person is looking elsewhere, and never by moving focus to the browser |
| A digest while away | Not a modal on an unattended device. The digest goes through the notification channels the person already set up, with a link to the summary over the tailnet when remote access is on (otherwise "open Studio on laptop"). An open Studio tab on the device only updates the indicator's count |
| An agent session | `afk` and the menu are refused. `back` and lowering work, but open nothing: no browser, no menu, no Studio, as an agent never starts the menu or Studio |

| View | 1440 px | 390 px |
| --- | --- | --- |
| Start chooser, Routine | [light](away-mode/start-1440-light.png), [dark](away-mode/start-1440-dark.png) | [light](away-mode/start-390-light.png), [dark](away-mode/start-390-dark.png) |
| Start chooser, Unleashed | [light](away-mode/start-unleashed-1440-light.png) | [dark](away-mode/start-unleashed-390-dark.png) |
| Away indicator and Overview line | [dark](away-mode/away-1440-dark.png) | [light](away-mode/away-390-light.png) |
| Digest ("So far") | | [light](away-mode/digest-390-light.png) |
| Return summary, something needs you (opens plainly, bar at its end value) | [light](away-mode/return-1440-light.png), [dark](away-mode/return-1440-dark.png) | [light](away-mode/return-390-light.png), [dark](away-mode/return-390-dark.png) |
| Return summary, all clear (end state; also the reduced-motion view) | [light](away-mode/return-clear-1440-light.png), [dark](away-mode/return-clear-1440-dark.png) | [light](away-mode/return-clear-390-light.png), [dark](away-mode/return-clear-390-dark.png) |
| The bar mid-fill and the check mid-draw | [light](away-mode/return-clear-midframe-1440-light.png) | |
| Reduced motion (bar already at its end value) | | [dark](away-mode/return-clear-reduced-390-dark.png) |
| `--confetti`, one frame | [light](away-mode/return-confetti-1440-light.png) | [dark](away-mode/return-confetti-390-dark.png) |

Choices, following the owner's stated preferences:

- **Numbers and short labels.** The summary leads with six counts; each row is
  a title and one line of metadata. Caveats (what "sends" counts, what
  "records only" means, why each item always waits) live in tooltips.
- **Calm by default.** Brand blue for the away indicator and ordinary facts.
  Amber only for **Needs you** and for the Unleashed level, the one choice
  that deserves pause. No coloured left borders; rows use 1-pixel rules.
- **Titles, not numbers.** Pull requests and loops are shown by title and
  `project · topic`; the check run is a link, not a number.
- **Fixes in the interface.** Every **Needs you** row has its action button,
  opening Studio's existing review and confirm flow.

Behaviour:

- **Dismissible and re-openable.** Escape, the close button and **Done**
  close it. The indicator, the Overview line's **So far**, and the away
  history re-open it.
- **Never blocks Stop or Pause.** The summary's header carries **Pause all**
  at every size. On a desktop, closing is one key. The start chooser changes
  nothing until it is confirmed.
- **Keyboard and screen reader.** Native `<dialog>` with `showModal()`, so
  focus is trapped and returned. The chooser's levels are a real radio group
  in a `fieldset` with a `legend`; each description is tied with
  `aria-describedby`. On opening, focus goes to the chosen level (chooser) or
  to the heading (summary), so a screen reader starts at the top. The counts
  are a list of links to their sections, each with its own heading.
- **Phone.** Both dialogs become full-screen sheets with the actions in a
  fixed footer; the level cards go two by two; rows put their buttons under
  the text.
- **Platform features.** `<dialog>`, `:focus-visible` and `100dvh` are
  Baseline widely available. `:has()` styles the selected card; without it,
  the radio still shows the choice.

Not checked: 200% zoom, forced colours, VoiceOver and TalkBack, and the
presence prompt's own window.

## 7. Safety

- **An agent setting away mode for itself.** Starting, raising, extending or
  adding steps is refused from any session that carries `BB_THREAD_ID`,
  `LOOPTENDER_SUPERVISED_LOOP` or `KEEPGOING_SUPERVISED_LOOP`, or has one in
  its parent chain, and from any Studio session not opened by a person.
  Extended and Unleashed also need the presence prompt or a passkey, which a
  command-line agent cannot satisfy. As with other person-only steps, the
  environment check is cooperative; the presence prompt is the real guard,
  which is why the two levels that add authority require it.
- **A stale state.** Every state has a ceiling, an unreadable state counts as
  ended, and the wake line disappears with it. The indicator shows the end
  time at all times.
- **Two devices.** An away state belongs to one device and covers only loops
  on that device. Studio shows it with the device's name. A loop moved to
  another device leaves the scope; the summary lists the move. Setting away
  mode across a fleet waits for the fleet.
- **A team, later.** An away state is one person's. It may cover only loops
  that person owns; it never delegates another person's loops, and a team
  member's away state shows to others as a state only.
- **The online Studio.** It may show the state only: `away.active`,
  `away.level` and `away.until`, as codes. That needs three fields added to
  the accepted field list in [accounts and online
  Studio](accounts-and-online-studio.md#3-what-leaves-the-machine); until the
  owner adds them, nothing about away mode is sent. Decision text, queued
  questions and uses are never sent.
- **A way around a provider's safeguards.** It must be impossible, and it is
  by construction: no level touches a hold that follows a refusal, policy
  block or restriction; no level changes routes, accounts or identities; the
  wake line carries no words about safety or permissions; and Looptender
  never reads the text an agent sees. A refusal while away appears first in
  the summary and is pushed at once.
- **Hostile text.** Covered in [Unleashed in detail](#unleashed-in-detail).
  At Routine and Extended the risk is the same as today's hand-made
  delegation, now recorded; at Unleashed it reaches a short list of
  Looptender's own controls, bounded by count, time and scope.

## 8. Slices

Each slice is useful alone and adds no authority before its own slice.

1. **The state and the return summary.** `afk`, `back` and `away status`;
   the record, history and ceilings; the chooser (all four levels shown,
   only Quiet and Routine selectable, neither told to agents yet); the
   indicator; the summary from existing records (holds, approvals, sends,
   failures, lane records, decision journal entries in the window). No agent
   learns anything; nothing anyone may do changes. Verify: table tests for
   the state machine and ceilings; the person-only guard against each marker;
   summary builder tests on fictional records; Studio mockup screenshots
   against the built page at 390 and 1440, light and dark, with keyboard-only
   and screen-reader passes.
2. **Digests and progress.** Cadence, caps, batching of notices, the three
   immediate pushes, counts-only pushes through existing channels with a
   link over the tailnet; the progress bar from merged pull requests and the
   installed build, and from a release's structured item list once one
   exists; `--confetti` and `--demo`. Verify: fake-clock
   tests for cadence and caps; stand-in channel receivers; proof that a push
   carries no titles.
3. **Agents are told: Quiet and Routine.** The wake line; `away ask`;
   `cortex decision add --away`; the journal's `away` field; **Decided for
   you** and queued questions in the summary; merged pull requests from a
   read-only GitHub query. Needs the AGENTS.md sentence in
   [section 9](#9-agentsmd). Verify: pointer tests on both wake paths and
   every adapter; a small behaviour batch with fictional sessions; a check
   that the line holds only enums and times.
4. **Extended.** The four advisory extras; presence or passkey at start.
   Verify: presence tests that fail closed without the helper; the wake line
   lists extras.
5. **Unleashed.** `away use`; counts, times, scope, revocation on stop and
   pause; `uses.jsonl`; immediate pushes. Only after its AGENTS.md sentence
   is approved. Verify: a refusal test for every row marked "No" in the
   table above; mutation tests on each bound; an adversarial fixture in
   which a stand-in coordinator requests excluded steps and steps beyond the
   count, all refused and recorded.
6. **The online Studio state.** Three fields, only after the owner adds them
   to the field list.

## 9. AGENTS.md

Slices 3 and 5 change what AGENTS.md promises; slices 1, 2 and 4 do not
change Looptender's authority. Proposed sentences, for the owner's approval in
principle; the exact wording is shown again in the pull request that edits
AGENTS.md:

- For slice 3: "A person's away state is carried to a loop's agent only as one
  fixed wake line of enum values and times, set and raised only by a person
  and ended or lowered by anyone; it causes no wake or send and is never read
  to decide anything."
- For slice 5: "At the Unleashed level, which a person starts with a presence
  check, Looptender may, at the coordinator's request, clear an await-user
  hold, approve a handoff within its caps, turn lanes back on with the folders
  and caps a person already allowed, or replace a loop's build from main,
  within a count and time the person set; never a person's stop or pause, a
  hold after a refusal, policy block, restriction or unknown outcome, or any
  other person-only step."

## 10. Questions for the owner

1. **Level names.** Recommended: Quiet, Routine, Extended, Unleashed, with
   the modal listing what always waits. Alternative: call the top level
   "Full" with the same list beside it.
2. **Default level.** Recommended: Routine, remembered when ticked.
   Alternative: Quiet, so delegation is always an explicit step.
3. **Presence by level.** Recommended: a person's session for Quiet and
   Routine; Touch ID, password or passkey for Extended and Unleashed.
   Alternative: presence for every level except Quiet.
4. **Build Unleashed at all.** Recommended: yes, as the last slice, with the
   four steps above, 5 uses and 4 hours by default (at most 10 and 8), ended
   by `back`, the end time or a person's stop or pause, and labelled not
   recommended. Alternative: no Unleashed; Extended is the top level, and
   person-only steps always wait.
5. **What Unleashed excludes.** Recommended: everything in the "No" rows,
   including the eight groups listed after the table. Alternative: also let
   it renew a send allowance once, up to the cap the person typed.
6. **Ceilings.** Recommended: "When I'm back" ends after 24 hours by default;
   at most 72 at Quiet and Routine, 24 at Extended, 8 at Unleashed.
   Alternative: no ceiling at Quiet.
7. **Notices while away.** Recommended: batch into digests, except a hold
   after a refusal, policy block or restriction, every loop held, and each
   Unleashed use, which push at once. Alternative: keep every per-event
   notice and add digests on top.
8. **Digests.** Recommended: every 2 hours, at most 12 per absence, Studio
   always, pushes counts-only and only where ticked. Alternative: Studio
   only, no pushes.
9. **Merged pull requests.** Recommended: a read-only GitHub query at summary
   time for the repositories the loops name. Alternative: only what agents
   record with `--away`.
10. **Lowering by agents.** Recommended: any session may end or lower away
    mode, never raise it. Alternative: only a person may change it in either
    direction.
11. **Scope.** Recommended: this device by default; one project or one loop
    as options. Alternative: per loop only.
12. **The online Studio.** Recommended: add `away.active`, `away.level` and
    `away.until` to the field list when slice 6 comes. Alternative: never
    send away state.
13. **The progress bar.** Recommended: segmented, one segment per item on the
    release's structured list (a new file per release), falling back to one
    segment per pull request merged while away; full means verified live.
    Alternative: a plain count of pull requests merged, with no bar.
14. **The opening moment.** Recommended: the bar fills and, when all is clear,
    a check draws; plain when anything needs the person or failed.
    Alternative: no motion at all.
15. **Confetti and showing friends.** Recommended: `--confetti` as an easter
    egg, always playing on that summary, named only in the changelog; and
    `--demo` with fictional data as the way to show it. Alternative: only
    identifiers-off on the real summary.
16. **`back` and windows.** Recommended: `back` opens Studio at the summary
    when a display is available; nothing opens a window on its own.
    Alternative: `back` only prints, and Studio shows the summary on next
    focus.
17. **AGENTS.md.** Recommended: approve both sentences in
    [section 9](#9-agentsmd) in principle. Alternative: approve slice 3's
    now and decide slice 5's after slices 1–4 are in use.
18. **Start.** Recommended: build slice 1 now, for v0.6.0 or v0.7.0 as the
    release plan allows. Alternative: wait until Studio S8 retires the panel.

## Not verified

- No code exists. The record names, commands and flags are proposals.
- The wake line was not tried on any harness; that every adapter carries a
  pointer line unchanged rests on how the shared-rules line works today.
- The presence helper was not run; the Unleashed start assumes it works as
  documented for enrollment grants.
- Whether a GitHub query per repository fits under the rate limit with many
  loops was not measured.
- The animation timings were set in CSS and seen only as still frames in
  headless Chromium; no one has watched them in a browser.
- Whether a browser's focus event fires as described when Studio is in a
  background tab, on each platform, was not tested.
- The mockups were not checked at 200% zoom, with forced colours, or with
  VoiceOver or TalkBack. They are static; no interaction was tested beyond
  opening and focusing the dialogs in headless Chromium.
- Nothing here was checked against a live Studio, menu or phone.
- Prompt-injection resistance of any agent was not tested. The design assumes
  none.
