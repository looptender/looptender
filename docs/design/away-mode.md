# Away mode and the executive summary (design)

Status: decided on 2026-12-14, every question as recommended; see
[Decided (2026-12-14)](#decided-2026-12-14). Slices 1 to 3 are
being built; [away mode](../away-mode.md) says what is in. Revised
on 2026-12-14 after an independent review; the changes are listed in
[revisions](#revisions). No AGENTS.md wording is changed by this page; every
conflict with it, and the wording each would need, is in
[section 9](#9-agentsmd).

**Amendment decided on 2026-12-15:** Unleashed becomes a list of tick boxes. The
[next section](#amendment-unleashed-as-tick-boxes) is its one-screen summary and
[section 11](#11-unleashed-as-tick-boxes) the detail. The owner decided
[questions 20 to 24](#1111-questions-for-the-owner-20-to-25) as recommended and
answered question 25 with "box 9 waits": a build merged while the person is away
always waits. Where the text decided on 2026-12-14 and section 11 differ about
Unleashed, section 11 applies; Quiet, Routine and Extended are unchanged.

**Additions decided on 2026-12-15:** seven additions after the first night of
use, Telegram first, are in
[section 12](#12-additions-after-the-first-night-of-use). The owner agreed the
direction, then answered questions 26 to 34 "as recommended", including the
pre-approvals never list and the new first sentence of sentence A, and question
35, what `/afk` from Telegram covers, "as recommended by you". Nothing in
section 12 is built.

## Amendment: Unleashed as tick boxes

Decided on 2026-12-15. Nothing here is built.

Choosing Unleashed opens a list of boxes, one per kind of access. Nothing is
ticked for you. Each box says the worst that can happen and has a limit. You
confirm once with Touch ID or your password. Anything without a ticked box
waits for you.

| Who holds the limit | Can be put back, or is capped | Cannot be fully undone |
| --- | --- | --- |
| **Provider**: the outside service refuses | Paid test runs up to an amount | A larger amount |
| **Signed helper, only if no other login or token here can do the same thing**: untested | Deploy a website with no data and no sign-in | Redeploy a service; run a database migration |
| **Cooperative**: an agent running as you could get the same effect without Looptender | Resume a loop that held itself; turn lanes back on; renew a send allowance once; install the build from before you left; write to one folder | Publish a pre-release; write to more folders. |

- **The main risk.** Agents can merge while you are away, so a deploy box puts
  code no person has read on a public service. If it passes the health check it
  stays live until you are back, and leaked or changed data cannot be undone.
- **A box is not a fence.** It limits what Looptender does when asked, not what
  an agent does with its own shell.
- **The signed helper's limit needs your help.** It holds only if you give it a
  scoped token that nothing else can read, and leave no broader login on the
  device: no provider command-line tool or browser signed in, no other token,
  and no CI that deploys or migrates on merge or on a run an agent can start.
  Set-up asks you to confirm this. That is your statement; Looptender cannot
  prove it.
- **New authority.** Looptender would act on an outside service for the first
  time, with a narrow token you made for that purpose, never with your login.
- **Never a box:** installing a build merged while you are away, refused, blocked
  or restricted work (it waits for you at every level), getting around a
  provider's safeguards, new accounts or keys, signing in as you, and the limits
  themselves.
- **Not soon.** Every box waits for slice 5, which is blocked until the owner
  has his own Apple developer account, and is macOS only. Routine and Extended
  need neither, and should come first.

**Decided:** [questions 20 to 25](#1111-questions-for-the-owner-20-to-25), on
2026-12-15.

### Pick a level

"Told" means the agent is asked and could ignore it. The three words for who
holds a limit are those in the table above.

| Level | Agents may | Still waits for you | Worst case | Who holds the limits |
| --- | --- | --- | --- | --- |
| **Quiet** | Carry on as today and queue questions for your return | Everything that waits today | As today: work stops on a question, or an agent merges something wrong where your project rules let it merge | Told (from slice 3; today no agent is told). Adds no authority |
| **Routine** (recommended for most days) | Also take the decisions your project rules already allow, without stopping to ask | Everything that waits today | A wrong decision or a bad merge you find on return. If your project deploys on merge, that merge may already be live | Told. Looptender does not check a decision against your rules; it lists the recorded ones |
| **Extended** | Also the extras you tick: answer other coordinators in the scope, merge changes that deploy, publish drafts you have seen | Everything that waits today, and extras you did not tick | A bad change on a public site, or a stale draft published in your name, for hours | Told, extras included. The Touch ID check at the start proves a person only at that moment |
| **Unleashed** (not recommended) | Also ask Looptender for the actions whose boxes you ticked | Every unticked box, and the [list that has no box](#116-what-has-no-box) | The worst case written on each box you ticked. The highest: hostile code live on your service until you are back, or, if the build you left ready was not read, running as you | Provider for spending; signed helper (untested) for deploys and migration, only if no other login or token on the device can do the same; cooperative for every other box, the pre-release included, and for who reviewed |

At Quiet, Routine and Extended, Looptender clears no refusal, policy or
restriction hold, continues no such work, changes no agent's permission or
safety settings, and covers only the projects in the scope. Those stay true at
Unleashed too, except that a ticked folder box adds exactly the folder you
named. What an agent does with its own shell is limited by its provider's
sandbox and your settings, not by the level.

## Decided (2026-12-14)

The 19 [questions](#10-questions-for-the-owner) were put to the owner with
"I recommend all as recommended", noting that Unleashed shrinks to two
pre-approved steps built last, after its state is sealed, and that a yes lets
slices 1 and 2 start. The owner answered:

> As recommended

So every question takes its recommended answer:

- The levels are Quiet, Routine, Extended and Unleashed. The default is
  Quiet until slice 3 lands, and Routine after that.
- [Slices](#8-slices) 1 (the state and the return summary) and 2 (digests and
  progress) may start now.
- Unleashed is built last, as slice 6, only after the away state is sealed in
  slice 5. Its first boxes are the two steps in [Unleashed in
  detail](#unleashed-in-detail). On 2026-12-15 it became the [box
  list](#11-unleashed-as-tick-boxes), which adds more.
- No AGENTS.md wording changes here. Sentence A and sentence B in
  [section 9](#9-agentsmd) go into the implementation pull request that needs
  each one, quoted in full for review before that pull request opens.

## Where this comes from

On 2026-12-14 the owner proposed giving Looptender "full permission to act on
our behalf", with `looptender afk` to start and `looptender back` to return to
normal, and "a nice executive summary in a modal" on return. He added that he
pictured "regular executive summary while afk mode is on in modals", and that
running `afk` should open "a modal where you choose permission level e.g.
full". He then asked: "why cant we allow things like touch id etc or passkey
for like an unrecommended unleashed mode".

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
  end, a scope (the current project by default, or one loop) and a level.
  Only a person sets it or raises it. Anyone, an agent included, may end it
  or lower it.
- **Four levels**, chosen in a modal (Studio) or a prompt (`looptender afk`):
  **Quiet** (collect, decide nothing extra), **Routine** (coordinators decide
  what their project's rules already allow; recommended), **Extended**
  (Routine plus advisory extras the person ticks) and **Unleashed** (not
  recommended: one Touch ID or password check pre-approves the boxes the person
  ticks, capped in count and time, and only once the away state is sealed).
- **Ten things wait for the person at Quiet, Routine and Extended:** a person's
  stop or pause; holds after a refusal, policy block or restriction; spend
  and send ceilings; sign-ins and credentials; routes and accounts; rule
  wording; installs; handoff approvals and lane cleanup; grants, keys and
  pairing; and away mode itself. The chooser lists them. At Unleashed a box can
  cover a few of these, such as the build left ready; [section
  11.6](#116-what-has-no-box) lists what still has no box.
- **How agents learn of it:** one fixed line in the wake, built from enum
  values only, pointing at a small record by a fixed relative name.
  Looptender adds no free text and nothing about what an agent is willing to
  do.
- **Proof:** a decision taken under away mode is written with
  `cortex decision add --away <id>`, and the memory journal records the id.
  Each use of an Unleashed step is written by Looptender itself.
- **Honest limits:** until the away state is sealed against a process running
  as the person, every cap and every check on who is asking binds cooperative
  callers only. Unleashed waits for that seal.
- **Coming back:** `back` ends it at once; a missed end time ends it on the
  next check; nothing done under it is undone; the summary is ready and opens
  when the person looks, never by itself.
- **Progress is the thing celebrated:** one segmented bar fills from where
  the work stood when the person left to where it stands now, with each item
  labelled merged, installed (Looptender's own builds only) or verified live,
  and who recorded the evidence.
- **The executive summary** is built only from records. It never reads a
  transcript. **Digests** while away reach the person through BB push or the
  Grok bot with a link to Studio, on a cadence they pick, capped per absence.
- **Slices:** (1) the state and the return summary, and (2) digests and
  progress, are buildable now; (3) agents told at Quiet and Routine;
  (4) Extended; (5) the sealed away state; (6) Unleashed, built last, behind
  slice 5; (7) the state in the online Studio.

## 1. What away mode is

An **away state** is a person's record that they are not at hand, and what
they hand over while they are gone. It is the counterpart of a
[claim](../glossary.md) ("I am in this session"), and is stored the same way.

| Field | Meaning |
| --- | --- |
| `id` | Random, short, shown as `aw-7f3c`. Every record made under the state carries it. |
| `scope` | `project:<name>` (the default: the project the person is in when they start it) or `loop:<name>`. Several projects only when the person names each one. Never the whole device by default. |
| `level` | `quiet`, `routine`, `extended` or `unleashed`. |
| `extras` | For `extended` and `unleashed`: the ticked extras, from a fixed list ([section 2](#2-what-act-on-our-behalf-can-honestly-mean)). |
| `unleashed` | For `unleashed` only: the pre-approved steps, `maxUses`, `used`, its own `until`, and the lane folders shown to the person at the start. |
| `since`, `until` | Start, and the end the person chose. "When I'm back" still has a ceiling ([section 4](#4-coming-back)). |
| `digest` | Cadence and channels ([digests while away](#digests-while-away)). |
| `by` | `{kind: person, device}`, and how the person was checked: `session` or `presence`. |
| `endedAt`, `endedBy` | `person`, `end_time`, `ceiling`, `stop`, `agent_lowered` or `unreadable`. |
| `generation` | Rises on every change, so a stale cooperative writer is refused. |
| `loops` | For a project scope: the loops whose project could be read at the start, each by registration id with whether the scope covered it. It decides only whether a loop whose configuration later changed or cannot be read is reported ([which loops were covered](../away-mode.md#which-loops-were-covered-at-the-start)). |

It lives at `away/state.json` in Looptender's state folder, private and
written under a lock, as `claims/session.json` is. A history file,
`away/history.jsonl`, keeps every state and change; `away/uses.jsonl` keeps
each use of an Unleashed step.

**These are plain files owned by the person's account.** Any process running
as that account can rewrite them, exactly as it can rewrite `control.json`
([the presence helper's threat model](../presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)).
`generation` stops only cooperative writers. So, until slice 5 seals the
state, every limit on this page (scope, level, extras, ceilings) binds
cooperative callers only. That is acceptable for Quiet, Routine and Extended,
which add no authority that Looptender enforces. It is not acceptable for
Unleashed, where the state file would itself be the credential: a process
that writes `{level: unleashed, used: 0}` would have Looptender act and
record the act as legitimate, and could delete lines from `uses.jsonl` so
they never reach the summary.

### Who may set it, and from where

| Change | Who | Check |
| --- | --- | --- |
| Start at Quiet or Routine | A person | A person's session: the same environment-marker and parent-chain check as `reply` and `claim session`; in Studio, a person-opened session. Plus the presence prompt when no push channel is configured, because the start would then batch notices with nothing reaching the person ([digests](#digests-while-away)) |
| Start at Extended | A person, on the device | The above, plus Touch ID or the password prompt (the presence helper) |
| Start at Unleashed | A person, on the device | The above, once, at the start, and only when a push channel accepted a test notice. Acceptance shows the service took the notice, not that a phone received it |
| Raise the level, add extras, move the end later | A person, on the device for Extended and Unleashed | As for starting at the new level |
| Lower the level, remove extras, end it (`back`) | Anyone, an agent included | None; lowering authority never prompts, like pause, stop and withdraw |
| A person's stop or pause of a loop in scope | Anyone | Ends Unleashed at once, and leaves the rest of the state as it is |

Starting, raising or extending away mode, at any level, sends one notice on
every configured channel ("Away mode on · Routine · until 19:40 · example-app"),
so a start the person did not make cannot pass unseen.

The surfaces are:

- **CLI:** `looptender afk` opens Studio's chooser, or a terminal prompt with
  the same choices ([how each window opens](#how-each-window-opens));
  `--level`, `--extra`, `--until` or `--for`, `--scope`, `--digest` and
  `--remember` skip both. `looptender back` ends it. `looptender away status`
  shows it. Extended and Unleashed from a terminal need the presence helper;
  where it is missing they are refused, as enrollment grants are.
- **Studio:** an **Away…** button at the foot of the side bar opens the
  chooser. While away, the button becomes an indicator, and the Overview
  shows a line with the counts, **So far** and **I'm back**.
- **Menu:** **Away…** opens Studio's chooser (the menu starts nothing
  itself), and **I'm back** ends the state directly. A menu started from an
  agent's thread runs with an agent's reduced authority; its **Away…** item
  then says "Open the menu yourself to go away" instead of failing silently.
- **Phone over the tailnet:** may start Quiet or Routine, end it, and lower
  it. Starting or raising to Extended or Unleashed from a phone is refused:
  it raises authority remotely, while answering a loop from a phone is still
  held ([answering from Studio](studio-reply.md)) and the relay asks for a
  fresh passkey for each resume or approval. Those rules are the owner's to
  change together, not here.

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
3. **At Unleashed only, the steps whose boxes the person ticked, which
   Looptender itself performs** when a coordinator asks, within a count and a time limit, and
   only after the state is sealed. This is the only part that changes
   Looptender's guards.

### What waits for a person today

| Waits today | Can away mode change it? | What exactly | What must never change | Risk |
| --- | --- | --- | --- | --- |
| A hold the loop asked for itself (`await-user`, origin `owner_request`) | Yes | Quiet and up: the wake tells the agent to queue its question with `looptender away ask` and carry on, instead of holding. Routine: the owning coordinator may already clear its own hold. Unleashed: Looptender clears such a hold on another loop of the same project, at that project's coordinator's request ([Unleashed](#unleashed-in-detail)) | Any hold that is not of this exact kind | A queued question answered late; a hold cleared that the person wanted to read first, bounded by the send cap |
| Every other `await-user` hold: refusal streaks, restrictions, the send cap, deadlines, auth errors, a lost session, an error budget spent (`episodeHold`), an unconfirmed brief (`briefHold`, an unknown outcome) | No | Nothing. These all set `awaitingUser`, and only refusal and restriction carry a structured question kind; the rest differ only in note text, some of it the agent's own, which Looptender never reads to decide | Never cleared by an agent | None added |
| A person's pause or stop | No | Nothing | Never lifted by an agent, at any level. A person's stop or pause in scope ends Unleashed | None added |
| A hold after a provider refusal, policy block or account restriction | No | Nothing; it appears first under **Needs you** and pushes at once | Never moved, never resumed by an agent. AGENTS.md: Looptender is never a way around a provider's safeguards | None added |
| Handoff approval, **continue** | No | Nothing. Continue creates no conversation: it writes and registers a new, switched-off loop whose name, folder, thread, provider, task and idle spacing come from the request the agent filed. That reaches routes and providers, which no level touches | Always waits for the person | — |
| Handoff approval, **lane cleanup** | No | Nothing. It runs `git worktree remove` and deletes cache folders; that cannot be undone | Always waits for the person | — |
| Handoff approval, **archive** | No | Nothing | Always waits for the person | — |
| Enrollment grants (enroll, advance, re-enroll) | No | Nothing | Granting authority needs a person present at that moment | An agent granting itself authority |
| Send cap reached; send allowance renewal; `max_sends` | No | The hold pushes at once and leads the summary | Ceilings the person set never rise, except that at Unleashed one send allowance can be renewed once under [its box](#113-the-boxes) | Work stops at the cap until the person is back |
| Model step, effort ceiling, timing reserve, service budget reset | No | Nothing | These change spend | Overspend |
| Installing any build on the device, Looptender's or a project's | No | Unleashed, under its box: the one build left ready before the person went away ([box 4](#the-first-list-in-detail)). Nothing else ([why](#why-installs-wait)) | Any other install waits for the person, a build merged while away always | — |
| Merging under the project's rules | Routine | Nothing new: the coordinator merges what the project's rules already let it merge, and records each merge decision with the away id | The merge rules themselves | As today |
| Deploys a project already runs on merge | Extended (advisory) | The coordinator may merge a change that deploys | A deploy that needs the person's login or a consent page | A public change while nobody watches; it appears under **Shipped** with its run |
| Publishing drafts the person has already seen | Extended (advisory) | The coordinator may publish a draft named in a decision record as seen | Anything new in the person's name | A stale draft goes out |
| Answering another coordinator's question | Extended (advisory) | The coordinator may answer coordinators of projects in the away state's scope, each answer recorded. With the default one-project scope it reaches only that project's own coordinators | Never a project outside the scope; the other coordinator's own gates; nothing reaches another loop's controls | A wrong answer, recorded and reversible |
| Turning lanes on for a loop (`lanes enable`) | Unleashed, re-enable only | Looptender turns lanes back on for a loop in scope whose lanes were switched off from an agent session (never by the owner from Studio or his own terminal), with the folders shown at the start of away mode, and switches them off again when Unleashed ends | New folders, higher caps, a loop a person switched off | Lanes write where the person had already allowed, until Unleashed ends |
| Routes, accounts, the account router, fallbacks, default login | No | Nothing | Routes are the person's | Moving work across accounts without the person |
| `accounts connect`, sign-ins, credentials | No | Nothing | Looptender never signs in or copies a credential | Credential exposure |
| Owned schedules: create or enable | No | Nothing | The person reviews the revision | An agent schedules sessions for itself |
| Loop messages: allowing a direction | No | Nothing | | Hostile text spreading between loops |
| Review level, signing key, cloud connect and masking, remote pairing | No | Nothing | | Less review; a key, data or a paired device in the wrong hands |
| AGENTS.md and shared rule wording | No | Nothing | | Rules rewritten by the agent they bind |
| Tagging a release | No | Nothing | The owner's word | A release nobody approved |
| Questions a coordinator asks the person | Yes | Quiet: queued. Routine: decided if the rules cover it, otherwise queued. Each queued item is shown with **Reply…** on return | | A decision the person would have taken differently; it is listed with its record |
| Obligations due to the person | Yes | Routine: the coordinator may defer an obligation due to the person until the away state ends (`cortex obligation defer`) | Obligations due to the agent | Nothing is lost; the deferral is recorded |

#### Why installs wait

(Decided. [Section 11.3](#113-the-boxes) has a box for the build left ready
before the person went away. The reasons below are why a build merged while they
are away always waits, decided again on 2026-12-15.)

Under Routine a coordinator may merge to `main`. If away mode then let it
install a build from `main`, a steered or mistaken coordinator could merge a
change and have it installed, and the new build would be the very code that
enforces stop, pause, refusal holds and the caps on this page. A running
daemon moves to the build installed at its path between checks
([a running daemon moves to the installed build](../operations.md#a-running-daemon-moves-to-the-installed-build)),
so this would take effect without anyone present. That is Looptender extending its own reach, which AGENTS.md rules
out ("nothing else installs or starts looptender"). The same chain applies to
a project's own builds that run with the person's rights. So no level
installs a build merged while the person is away. The one exception to installs
waiting is box 4, the build fixed before they left. Studio's existing build replace does not build from `main` at
all: it copies the running panel's own executable over a loop's check build.
It stays a person's action too.

### Levels

The chooser shows four levels, with the things that wait for the person
underneath.

| Level | One line | Adds | Check at start |
| --- | --- | --- | --- |
| **Quiet** | Collect. Agents queue questions for your return. | The wake line; questions queue instead of holding; notices batch into digests | A person's session (and presence if no push channel) |
| **Routine** (recommended) | Coordinators decide what their project rules already allow. | Quiet, plus: the coordinator takes the decisions its own rules allow without stopping to ask, defers obligations due to the person, and records each decision with the away id | As Quiet |
| **Extended** | Routine, plus the extras you tick. | Any of: answer other coordinators in the scope; deploys the project runs on merge; publish drafts you have seen. Each is told to the agent; none is enforced by Looptender | Touch ID or password, on the device |
| **Unleashed** (not recommended) | Extended, plus the [boxes you tick](#113-the-boxes), capped. Needs a sealed state. | Looptender itself performs, at the project coordinator's request, what is ticked. The first two boxes: clear a hold a loop asked for itself; turn lanes back on with the folders shown at the start, off again at the end | Touch ID or password, once, on the device; a push channel that accepted a test notice |

**Why "Unleashed" and not "Full".** No level can honestly be called full:
some things wait for the person at every level. "Unleashed" is the owner's own
word for the top level, says it is a step beyond the rest, and does not
claim to be everything. The chooser lists what still waits, so nobody reads
the name as a promise.

**Recommended default: Quiet until slice 3 lands, Routine after.** Until
agents are told (slices 1 and 2), Quiet is the only level offered. Routine
matches what the owner has granted by
hand in every absence so far, and it needs no new authority: the coordinator
only stops asking about things its rules already let it do.

### Unleashed in detail

This is the design decided on 2026-12-14. [Section
11](#11-unleashed-as-tick-boxes), decided on 2026-12-15, widens
it; where the two differ, section 11 applies.

The owner asked: "why cant we allow things like touch id etc or passkey for
like an unrecommended unleashed mode". Here is the honest answer.

**The first two boxes.** One Touch ID or password check, on the device, when away
mode starts. It lets the project's coordinator ask Looptender, while he is
away, to do two things that today only he can do:

1. **Clear a hold a loop asked for itself**, on another loop of the same
   project. The test is the one `DecideSelfResume` already applies:
   `awaitingOrigin.kind` is `owner_request`, and `question`, `episodeHold`
   and `briefHold` are all empty. Never by reading note text. Never a
   person's pause or stop, a refusal, a restriction, the send cap, an
   unknown outcome or an error budget.
2. **Turn a loop's lanes back on**, in scope, if they were not switched off
   by the owner from Studio or his own terminal, with the folders recorded and shown when away mode started, and
   switch them off again when Unleashed ends. Not new folders, not higher
   caps. Lanes today record neither of the two facts this needs, so both are
   new fields:
   - **The folders.** `nativelane.Enable` stores only the caps and the
     provider; a lane's writable folders are resolved from the loop's
     configuration each time a lane starts. The away state gains, per loop,
     the set of folders shown to the person at the start. Every lane start
     under Unleashed compares the folders resolved from the loop's
     configuration with that set and refuses on any difference, so a
     configuration changed while the person is away cannot widen them.
   - **Who switched lanes off.** `nativelane.Disable` sets `enabled` to
     false with no record of the caller, and `lanes disable` accepts any
     caller. The lane state gains `disabledBy`: `person` or `agent`, from the
     cooperative environment-marker check. A switch-off made from an agent
     session's shell is recorded as an agent switch-off, even when a person
     typed it there, so Unleashed may turn those lanes back on. A switch-off
     the owner makes from Studio or his own terminal is his, recorded as
     `person`, and always stays off; so does a loop with no record, whose
     lanes were switched off before the field existed.

   **What outlives the absence.** Switching lanes off keeps lanes that are
   already running. Lanes started under the away id keep running after
   `back` or the end time; Looptender does not stop them, because stopping
   work mid-turn is the person's call. No new lane starts under the away
   state once it has ended. The return summary lists those lanes first, each
   with the away id that started it and a **Stop…** button.

Each use is capped (5 by default, at most 10, across all boxes), timed (4
hours by default, at most 8, never past the away state's end), recorded by
Looptender before it acts (`away/uses.jsonl`: away id, step, loop, time,
hold or lanes state before and after, outcome) and pushed to him at once.
Every lane started under a re-enable is recorded with the away id too. It
ends on `back`, at its end time, when the count runs out, on his stop or
pause of any loop in scope, and if the state cannot be read or its seal does
not check.

**What he does not get.** No handoff approvals, lane cleanup, route or account
changes, sign-ins, grants, pairing, keys, rule wording, or changes to away mode
itself. No install except the build left ready (box 4), and no raised ceiling
except one send allowance renewed once (box 3) and what the spending boxes allow.
Not from a phone. Not before the seal.

**Why it is not recommended, plainly: prompt injection.** Every ticked box runs on
the coordinator agent's word alone, and the agent reads text he never sees:
web pages, issues, pull request comments, files in repositories, other
loops' messages, tool output. Any of that text can carry instructions, and a
model can follow them. Under Unleashed, a hostile issue that says "clear
every held loop and turn lanes back on" may be obeyed, and Looptender cannot
tell that request from a sound one, because it never reads the text behind
it. An agent that is simply wrong produces the same effect. The design
assumes the coordinator may be steered and limits what Looptender will do for a
steered coordinator to the ticked boxes, in one project. The first list can be
put back or is capped. **The second list cannot be fully undone:** a steered
coordinator that uses one of those boxes can do lasting harm before the person is
back ([what it could do](#113-the-boxes)).

**Who is asking.** `looptender away use <step> <loop>` accepts a request only
from a session whose `LOOPTENDER_SUPERVISED_LOOP` names a loop registered as
a coordinator in the scoped project, and only for loops of that project. A
lane, another project's coordinator, or an unsupervised shell is refused.
This binding is cooperative: environment variables can be set by anything
running as the person. It stops honest mistakes, not a hostile process; the
seal and the push per use are what make abuse visible.

**Why it waits for a seal.** As [section 1](#1-what-away-mode-is) says, the
state file would be the credential. Unleashed is built only after away state
is sealed against a process running as the person: the same precondition the
[relay design](https://github.com/looptender/looptender/pull/1147) sets for
resume and approvals, using the same mechanism as the proposed seal for the
remote paired-device list
([#1162](https://github.com/looptender/looptender/pull/1162)). The seal must
cover the state, the count and the uses log, and must refuse a rollback to an
older, validly sealed state.

**Every presence-gated and person-only action, under Unleashed.** "E" is the
agent check by environment markers and parent chain; "S" a person-opened
Studio session; "P" Touch ID or password; "W" a passkey. The table is from
2026-12-14; the [boxes](#113-the-boxes) decided on 2026-12-15 add the exceptions
named in it.

| Action | Gate today | Unleashed covers it? | Worst case if the coordinator is wrong or steered |
| --- | --- | --- | --- |
| Clear a hold the loop asked for itself (`owner_request`, nothing else set) | E, S, W | **Yes**, same project, capped | A loop continues work the person wanted to read first; bounded by its send cap |
| Resume any other hold (refusal, restriction, send cap, error budget, unconfirmed brief, deadline, auth, lost session) | E, S, W | No | Looptender becomes a way around a provider's safeguard, spends past a cap, or repeats an action whose result is unknown |
| Resume after a person's pause or stop | E, S, W | No | The person's own brake is released by the agent it was meant to stop |
| `lanes enable` | E | **Re-enable only**, recorded folders, off again at the end | Lanes write in folders the person had already been shown, until Unleashed ends |
| Handoff approve: continue | S, E | No | A new loop registered with a provider, task and folder from the agent's request |
| Handoff approve: lane cleanup | S, E | No | Worktrees and caches deleted for good |
| Handoff approve: archive | S, E | No | A conversation archived on the agent's word |
| Studio build replace; any install | S | No, except the build left ready, under [box 4](#the-first-list-in-detail) | The guarded agent chooses the code that guards it |
| Enrollment grants: enroll, advance, re-enroll | S, E, P | No | The agent grants itself standing authority that outlives away mode |
| Cloud connect, widening masking | E, P | No | Private state sent off the device on hostile instruction |
| Remote pairing approval | E, P | No | A stranger's device paired for remote control |
| Remote resume, approve, reply, queue, checkpoint | W | No | As for each local action, from anywhere |
| Accounts connect, default-login mark, account edits, reserves | E, S | No | Accounts created, signed in or repointed |
| Router on, switching, router service and build | E | No | Work moved between accounts without the person |
| Routes, fallbacks arm, a person's move between routes | E, S | No | Work moved to a route the person did not choose |
| Send allowance renewal, `max_sends`, model step, effort ceiling, timing reserve, service budget reset | E, S | No, except one send allowance renewal under [box 3](#113-the-boxes) | Spend above what the person typed |
| Owned schedule create or enable | E, S | No | The agent schedules unattended sessions for itself |
| Loop-message direction allow | E | No | Hostile text given a standing path into another loop |
| Lower the review level | E | No | Less review while nobody watches |
| Signing key create or retire, signing on or off | E | No | Records signed that Looptender did not observe |
| Settings and notification choices | S | No | Notices silenced, so the person hears about nothing |
| Memory imports accept | S | No | Hostile text saved as project memory, read by every later session |
| Work: reply, queue, checkpoint, new lane, approve in Studio | S, W | No | A person's voice forged in a lane; new lanes outside caps |
| `reply`, `claim session` | E | No | A person's voice forged, or wakes withheld |
| `complete` while held, accept a predecessor hold, clear an unconfirmed session | E | No | A loop ended, or an unknown outcome cleared |
| Archive, unarchive | S | No | Low value; not worth the path |
| Telegram service install, any install of Looptender's services | E | No | Looptender installing or starting itself |
| Changing away mode: raise, extend, add a step | Person only | No | The grant renews itself |
| Pause, stop, reject, withdraw | None | Not needed | None: these only remove authority |

## 3. How the delegation reaches agents

The delegation must reach a coordinator on any harness (BB, headless Claude
Code, Codex, Grok Build, Antigravity) without Looptender writing words meant
to change what an agent is willing to do. It uses the same path as the
shared-rules and feedback-records pointers.

**The wake line.** While an away state covers a loop, its wake carries one
fixed line, composed only of enum values and times, with the record named by
a fixed relative name like the other pointers, never an absolute path:

```
[looptender:away id=aw-7f3c level=routine until=2026-12-14T12:40Z extras=- record=away/state.json]
```

`looptender away status --json` prints the record for an agent that wants it.
The line is added beside `ObligationsDueLine` in `internal/prompt/prompt.go`,
on both the goal path (`ComposeGoal`) and the plain path
(`withCortexFirstPointer`), so every adapter carries it unchanged. Each level
and extra has a fixed one-sentence meaning, written once in
[docs/operations.md](../operations.md) and in the Looptender skill, never in
the wake. The line says nothing about safety, permissions, sandboxes or what
the agent may refuse; it states the person's availability and what they have
handed over, as a goal states the work.

**The record.** `away/state.json` holds the fields in
[section 1](#1-what-away-mode-is) and nothing the person typed as free text.
A person who wants to leave a note writes it in Cortex.

**Expiry.** When the state ends, the next wake carries no line, and the
record shows `endedAt`. A wake already sent with the line is not recalled;
the agent learns of the end on its next turn. Decisions recorded after
`endedAt` with that away id are flagged in the summary as **after return**.

**Proof of a decision.** The coordinator records each decision taken under
the state with `looptender cortex decision add --away aw-7f3c --text … --note
…`. The memory journal entry gains an `away` field next to `by`. The summary
counts and lists journal entries whose `away` matches, inside the window.
Looptender does not judge whether the decision fitted the level; it shows the
record, and the person judges on return. Like the journal itself, the field
is cooperative until the state is sealed.

**Queued questions.** `looptender away ask --question-file <file>` records a
question for the person's return (`away/queue.jsonl`: away id, loop, time,
the file's digest) without holding the loop. On return the summary lists it
with **Reply…**, which uses the existing `reply`.

## 4. Coming back

- **`back` ends it at once**, from the CLI, Studio's **I'm back**, the menu
  or a phone. It never prompts. Lanes that Unleashed turned back on are
  switched off again in the same step.
- **A missed end time ends it on the next check.** "When I'm back" still has a
  ceiling: 24 hours by default, at most 72 at Quiet and Routine, 24 at
  Extended, 8 at Unleashed. At the ceiling the state ends with `endedBy:
  ceiling`.
- **A stale or unreadable state ends it.** If `away/state.json` cannot be
  read or fails its checks (its seal, once slice 5 exists), the state is
  treated as ended and Unleashed is refused, as an unreadable claim is.
- **Nothing is undone.** A merge, a deploy or an answer given while away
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
| **Unleashed uses**, and lanes started under the away id still running | — | `away/uses.jsonl` (new); the away id on each lane record (new) |
| **Merged** | `pr-delivery.json` (head, base, state) for loops that use PR delivery; lane records (base and head commits) | Merges by the coordinator are not recorded anywhere. Proposed: at summary time, a read-only GitHub query per repository the loops name (merged pull requests in the window, their merge commit and the check runs on the head), under the 60-second polling floor |
| **Installed** (per merged item, Looptender's own repository only) | Each loop's `recordedBuild`: the build its last check ran, not the binary at the install path ([operations](../operations.md)) | A full commit for the recorded build (dev labels keep only seven characters) and an ancestry check against the merge commit. A project that is not Looptender has no installed stage |
| **Verified live** (per item) | `looptender outcome` computes a `verified` stage, but keeps nothing | A recorded live-evidence entry per item that says who wrote it: the person, an evidence run, or an agent. The bar shows the writer; an agent's entry reads "verified (agent)" |
| **Release progress** | The roadmap's release list is Markdown prose, not a record | A structured list per release (for example `docs/releases/v0.6.0-items.json`: item id, title, the pull requests that deliver it), read from `main` at the commit current when away mode started and pinned there: items added, removed or reworded on `main` while away do not change the bar's length. Until it exists, the bar uses shipped items only ([the progress bar](#the-progress-bar)) |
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
Under Unleashed, **Used while unleashed** comes first of all, led by **Lanes still running**: each lane started under the away id that has not finished, with that id and a **Stop…** button. The footer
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
| Verified live | solid brand blue | A recorded live-evidence entry exists; its writer is shown, and an agent's entry is labelled so |
| Installed | lighter blue | Looptender's own repository only: the merge commit is in the build the loops' last checks ran |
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
  given. It sets no away state, reads no records and tells no agent
  anything. It has its own agent check and refuses an agent session. (Studio
  launches are not refused today; an agent-opened Studio runs with reduced
  authority, and agents never starting the menu or Studio is a working rule,
  not a guard.)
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
- **Channels:** BB push and the Grok bot, the two the owner named on
  2026-12-05. BB push exists as a report channel today; the Grok bot has no
  integration yet, so it is offered only once one exists. Studio keeps every
  digest. A pushed digest carries counts and short labels only (for example
  "So far: 2 need you · 5 decided · 3 merged") and a link to the summary
  over the tailnet when remote access is on. No titles, names or record text
  leave the device in a push.
- **Notices batch.** While away, per-event notices in scope wait for the next
  digest. Six kinds still push at once: away mode starting, rising or being
  extended; a hold after a refusal, policy block or restriction; a send-cap
  hold; a hold over a metered route's spend (added 2026-12-14); every loop in
  scope held; and each use of an Unleashed step, so a
  steered coordinator cannot act unseen.
- **With no push channel,** a start at any level needs the presence prompt,
  and Unleashed cannot start at all: a push per use that reaches nobody
  watches nothing. The test notice at Unleashed's start proves only that
  the channel accepted the send, not that the person's phone received it.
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
| `looptender afk` with no display (SSH, a headless Linux box), or with `--prompt` | A prompt in the terminal with the same choices; Extended and Unleashed then ask the presence helper, and are refused where it is missing. Over SSH the prompt appears on the Mac's own screen, so someone at the desk who knows the login password could confirm it (not tested) |
| `looptender afk --level … [--until …]` | Nothing opens; the state is set (with the presence prompt for Extended and Unleashed) and one line is printed |
| Menu: **Away…** | Studio at the chooser, through the menu's existing **Open Studio** action with a path |
| Studio: **Away…** at the foot of the side bar | The chooser, in the page |
| Phone over the tailnet | Studio's remote view at the chooser, offering Quiet and Routine only, plus **I'm back** and lowering |
| `looptender back` in a terminal | Ends the state, prints the summary as text (counts, what needs the person, links), and opens Studio at the summary when a display is available; `--no-open` keeps it in the terminal |
| Menu: **I'm back** | Ends the state and opens Studio at the summary |
| Studio: **I'm back** | Ends the state and shows the summary in the page |
| The end time or the ceiling passes, nobody present | The state ends and the summary is marked unread. The menu shows a dot on its icon and one notification, "Summary ready"; clicking it opens Studio at the summary. No window opens by itself |
| A Studio tab already open while a summary is unread | The summary appears the next time the tab gains focus (`visibilitychange` or `focus`), never while the person is looking elsewhere, and never by moving focus to the browser |
| A digest while away | Not a modal on an unattended device. The digest goes through BB push or the Grok bot, with a link to the summary over the tailnet when remote access is on (otherwise "open Studio on laptop"). An open Studio tab on the device only updates the indicator's count |
| An agent session | `afk` and `--demo` are refused by their own person check. `back` and lowering work, but open nothing: no browser, no menu, no Studio. A menu an agent started runs with reduced authority, and its **Away…** item says to open the menu yourself |

| View | 1440 px | 390 px |
| --- | --- | --- |
| Start chooser, Routine (as from slice 3; in slices 1 and 2 the chooser offers only Quiet, which is then the default) | [light](away-mode/start-1440-light.png), [dark](away-mode/start-1440-dark.png) | [light](away-mode/start-390-light.png), [dark](away-mode/start-390-dark.png) |
| Start chooser, Unleashed, as drawn on 2026-12-14 with two steps; the [box list](#11-unleashed-as-tick-boxes) replaces it | [light](away-mode/start-unleashed-1440-light.png) | [dark](away-mode/start-unleashed-390-dark.png) |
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
- **Slice 1 offers Quiet only.** Until slice 3 tells agents, the other levels
  show in the chooser as "later", not selectable, so nobody picks Routine
  believing an agent was told.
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
  That check is cooperative. For Quiet and Routine, what stands behind it is
  the start notice on every channel, so a start the person did not make is
  seen; with no channel, the presence prompt. For Extended and Unleashed, the
  presence prompt on the device. The presence prompt proves a person only at
  the moment it is answered; after that, until the seal exists, the state is
  a file a same-user process can rewrite ([section 1](#1-what-away-mode-is)).
- **Who is asking for an Unleashed step.** Only the registered coordinator
  loop of the scoped project, for that project's loops. Cooperative, as
  stated in [Unleashed](#unleashed-in-detail).
- **A stale state.** Every state has a ceiling, an unreadable state counts as
  ended, and the wake line disappears with it. The indicator shows the end
  time at all times.
- **What outlives the absence.** Lanes that Unleashed started keep running
  after `back` or the end time, until they finish or the person stops them;
  Looptender does not stop work mid-turn on its own. Lanes are switched off
  at the end, so no new lane starts, and the return summary lists the
  running ones first with their away id and **Stop…**. Nothing else
  outlives it: no step creates a grant, a loop, a key, a schedule or a
  route.
- **Two devices.** An away state belongs to one device and covers only loops
  on that device, in the projects named. Studio shows it with the device's
  name. A loop moved to another device leaves the scope; the summary lists
  the move. Setting away mode across a fleet waits for the fleet.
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
  block or restriction, because Unleashed clears only holds whose origin is
  the loop's own request and that carry no question; no level changes routes,
  accounts or identities; the wake line carries no words about safety or
  permissions; and Looptender never reads the text an agent sees. A refusal
  while away appears first in the summary and is pushed at once.
- **Hostile text.** Covered in [Unleashed in detail](#unleashed-in-detail).
  At Routine and Extended the risk is the same as today's hand-made
  delegation, now recorded; at Unleashed it reaches two of Looptender's own
  controls in one project, bounded by count, time and scope.

## 8. Slices

Each slice is useful alone and adds no authority before its own slice.
Slices 1 and 2 are buildable now.

1. **The state and the return summary (buildable now).** `afk`, `back` and
   `away status`; the record, history and ceilings; the start notice; the
   chooser, with Quiet selectable and the other levels shown as "later"; the
   indicator; the summary from existing records (holds, approvals, sends,
   failures, lane records, decision journal entries in the window). No agent
   learns anything. Verify: table tests for the state machine and ceilings;
   the person-only guard against each marker; summary builder tests on
   fictional records; the built page against the mockups at 390 and 1440,
   light and dark, with keyboard-only and screen-reader passes.
2. **Digests and progress (buildable now).** Cadence, caps, batching, the
   six immediate pushes, counts-only pushes through BB push; the progress
   bar from merged pull requests, Looptender's `recordedBuild`, evidence
   entries with their writer, and a release's pinned item list once one
   exists; `--confetti` and `--demo`. Verify: fake-clock tests for cadence
   and caps; a stand-in push receiver; proof that a push carries no titles;
   tests that a non-Looptender project never shows "installed" and that an
   item list changed on `main` mid-absence does not change the bar.
3. **Agents told: Quiet and Routine.** The wake line; `away ask`;
   `cortex decision add --away`; the journal's `away` field; **Decided for
   you** and queued questions in the summary. Needs sentence A in
   [section 9](#9-agentsmd). Verify: pointer tests on both wake paths and
   every adapter; a check that the line holds only enums, times and the
   fixed record name; a small behaviour batch with fictional sessions.
4. **Extended.** The three advisory extras; presence at start, on the
   device only. Needs sentence A to name the extras (as drafted). Verify:
   presence tests that fail closed without the helper; refusal from a remote
   session; the wake line lists extras.
5. **The sealed away state.** Seal `away/state.json`, the count and
   `uses.jsonl` against a process running as the person, with the mechanism
   chosen for the paired-device list
   ([#1162](https://github.com/looptender/looptender/pull/1162)), including
   rollback refusal. Verify: tamper, rollback and deletion fixtures, each
   refused.
6. **Unleashed (decided 2026-12-14; after slice 5).** `away use` for the two
   steps; the coordinator binding; counts, times, scope; the folder set
   recorded at the start and compared at every lane start; `disabledBy` on
   the lane state; revocation on stop, pause, `back` and expiry, with lanes
   switched off and no new lane started; running lanes listed first in the
   summary with their away id; `uses.jsonl`; the test notice at start. Needs
   sentence B. Verify: a refusal test for every row marked "No" in the
   table; a test for every hold kind other than a bare `owner_request`; a
   lane re-enable refused where `disabledBy` is `person` or missing, and
   allowed where it is `agent`; a lane start
   refused after the loop's configuration is changed mid-absence to add a
   folder; no lane start after `back` or expiry, and lanes already running
   left running and listed; mutation tests on each bound; an adversarial fixture in which a
   stand-in coordinator, a lane and another project's coordinator request
   excluded steps and steps beyond the count, all refused and recorded.
7. **The online Studio state.** Three fields, only after the owner adds them
   to the field list.

**Decided on 2026-12-15** (question 20). Slice 6 is split, each part in
its own pull request with its own AGENTS.md sentence, all after slice 5:

- **6a. The box list**, with the two decided steps as its first boxes: nothing
  ticked, the summary, the acknowledgement, the per-box count, the return
  summary order. Verify: a remembered choice never ticks a box; a box added,
  widened or extended without a new presence check is refused.
- **6b. Renew a send allowance once; paid test runs; write to one folder.**
  Verify: a second renewal, a key whose remaining limit is above the amount or
  that resets, a folder on the refused list and a link out of it are each
  refused; every box is refused for a loop with a refusal, policy, restriction
  or unknown-outcome hold.
- **6c. Named outside actions: the website first, then one service.** Needs a
  trial of the helper ([11.2](#112-named-outside-actions)) before any product
  code. Verify against a stand-in provider: each gate refused on its own by the
  helper while Looptender's program claims it passed; rollback on a failed
  health check; a failed rollback; a stop before a deploy, which sends nothing;
  a stop after a deploy, where a failed health check still puts the old version
  back once and no new deploy starts; an unknown outcome held and never
  retried; a box whose set-up confirmation is missing shown as cooperative; and
  a token that never appears in a log, argument, record or agent's environment.
- **6d. Install the build from before you left.** Verify: any other file digest,
  or a higher state format, is refused; a new build that starts and then never
  finishes a check is replaced by the old one.
- **6e. The pre-release, migration, larger-spend and more-folders boxes**, one
  at a time, each only after 6a to 6d have been used for real. No box
  is built for a build merged while away: it always waits (question 25).

The push for an action that cannot be undone, at every level, joins slice
3, where agents are first told of away mode.

## 9. AGENTS.md

AGENTS.md is not edited here. Each conflict below is named with proposed
wording, for the owner to approve in principle before the slice that needs
it; the exact wording is shown again in the pull request that edits
AGENTS.md.

| Slice | Conflict with AGENTS.md today | Proposed wording |
| --- | --- | --- |
| 3, 4 | A new line in every wake under away mode. AGENTS.md lists what rides a wake (a loop message's pointer line, a person's reply) and says Looptender "adds nothing to a prompt meant to change what an agent is willing to do" | **A.** "A person's away state reaches a loop's agent only as one fixed wake line of enum values, times, the away state's opaque id and a fixed record name, naming the level and the advisory extras the person ticked. It is set and raised only by a person, ended or lowered by anyone, causes no wake or send, carries no authority over controls, routes or holds, and is read only by away mode's own features (that line, notices and digests, questions, decision records, the summary and its display), never to decide a loop's wake, send, control, route or hold." |
| 6 | Looptender clears a hold at an agent's request. Today only the owning thread may clear a hold it asked for itself, and a person clears the rest; a message from another loop "cannot change controls, routes or holds" | **B.** "While a person's sealed away state is at the Unleashed level, which they started with a presence check on the device, Looptender may, at the request of the scoped project's coordinator loop and within a count and time the person set, clear another loop's hold in that project whose origin is that loop's own request and that carries no question, error-budget hold or unconfirmed brief, and turn that loop's lanes back on, refusing any lane start whose folders differ from those shown at the start, and switching lanes off again when Unleashed ends; lanes already running keep running until they finish or a person stops them. Never a person's stop or pause, a hold after a refusal, policy block, restriction or unknown outcome, or any other person-only step." |
| 6 | Lanes are "opt-in per loop by a person, who is shown the folders the lane may write" | Covered by B: the folders are shown to the person at the start of away mode, recorded (a new field) and compared at every lane start; re-enable only where lanes were switched off from an agent session (`disabledBy` is `agent`, a new field resting on the cooperative check); a switch-off the owner made from Studio or his own terminal, or no record, is refused. |
| — | Dropped, and why: handoff **continue** would register a loop with a provider and task from the agent's request; **lane cleanup** deletes worktrees; **archive** conflicts with "never stops, archives, re-parents or messages the conversation it leaves". Build replace and installs conflict with "nothing else installs or starts looptender" | No wording: these stay the person's at every level, except the build left ready, whose box has its own wording in [section 11.9](#119-agentsmd-wording). |
| 1, 2 | None. The state, the summary, digests through existing channels and the read-only GitHub query add no authority and create no conversation | — |

## 10. Questions for the owner

Questions 1 to 19 are decided. Questions 20 to 25 belong to the amendment, are
decided too, and are in [section 11.11](#1111-questions-for-the-owner-20-to-25).

1. **Level names.** Recommended: Quiet, Routine, Extended, Unleashed, with
   the chooser listing the ten things that always wait. Alternative: call the
   top level "Full" with the same list beside it.
2. **Default level.** Recommended: Quiet until slice 3 lands, Routine after,
   remembered when ticked. Alternative: Quiet always, so delegation is always
   an explicit step.
3. **Presence by level.** Recommended: a person's session for Quiet and
   Routine when a push channel will carry the start notice, presence
   otherwise; Touch ID or password on the device for Extended and Unleashed.
   Alternative: presence for every start.
4. **Unleashed.** Recommended: build it, as you asked, but only as slice 6,
   after the away state is sealed (slice 5), with two steps: clear a hold a
   loop asked for itself, in the coordinator's own project, and re-enable
   lanes with the folders shown at the start and compared at every lane
   start, switched off at the end (running lanes keep running and are listed
   first on return). A lane switch-off made from an agent session's shell
   counts as the agent's, so Unleashed may turn those lanes back on; one you
   make from Studio or your own terminal is yours and always stays off. 5
   uses and 4 hours by default (at most 10 and 8); a
   push channel that accepted a test notice; local only. You get those two
   steps without being asked, each pushed to you.
   (Changed on 2026-12-15: the [box list](#11-unleashed-as-tick-boxes) adds more
   boxes, among them the build left ready and capped spend.)
   You do not get installs, handoffs, lane cleanup, routes, accounts,
   sign-ins, grants, keys, spend or rule changes at any level. Alternative:
   no Unleashed; Extended is the top level and person-only steps always
   wait.
5. **What Unleashed excludes.** Recommended: everything in the "No" rows.
   Alternative: also let it renew a send allowance once, up to the cap you
   typed.
6. **Ceilings.** Recommended: "When I'm back" ends after 24 hours by default;
   at most 72 at Quiet and Routine, 24 at Extended, 8 at Unleashed.
   Alternative: no ceiling at Quiet.
7. **Notices while away.** Recommended: batch into digests, except the five
   that push at once. Alternative: keep every per-event notice and add
   digests on top.
8. **Digests.** Recommended: every 2 hours, at most 12 per absence, through
   BB push (and the Grok bot once it has an integration), counts only.
   Alternative: Studio only, no pushes (then a start needs presence and
   Unleashed is unavailable).
9. **Merged pull requests.** Recommended: a read-only GitHub query at summary
   time for the repositories the loops name. Alternative: only what agents
   record with `--away`.
10. **Lowering by agents.** Recommended: any session may end or lower away
    mode, never raise it. Alternative: only a person may change it.
11. **Scope.** Recommended: the current project by default; one loop, or
    projects named one by one, as options; never the whole device by
    default. Alternative: per loop only.
12. **Phones.** Recommended: a phone may start Quiet or Routine, lower and
    end; Extended and Unleashed are local only until the owner decides phone
    answering and the relay's passkey rule together. Alternative: allow
    Extended from a phone with a passkey.
13. **The online Studio.** Recommended: add `away.active`, `away.level` and
    `away.until` to the field list when slice 7 comes. Alternative: never
    send away state.
14. **The progress bar.** Recommended: segmented, one segment per item on a
    release's structured list pinned at the start, falling back to one per
    pull request merged while away; "installed" only for Looptender's own
    repository; evidence shows who wrote it. Alternative: a plain count of
    pull requests merged, with no bar.
15. **The opening moment.** Recommended: the bar fills and, when all is clear,
    a check draws; plain when anything needs you or failed. Alternative: no
    motion at all.
16. **Confetti and showing friends.** Recommended: `--confetti` as an easter
    egg, always playing on that summary, named only in the changelog; and
    `--demo` with fictional data as the way to show it. Alternative: only
    identifiers-off on the real summary.
17. **`back` and windows.** Recommended: `back` opens Studio at the summary
    when a display is available; nothing opens a window on its own.
    Alternative: `back` only prints, and Studio shows the summary on next
    focus.
18. **AGENTS.md.** Recommended: approve sentence A in principle now, and
    decide sentence B with question 4. Alternative: decide both after slices
    1 and 2 are in use.
19. **Start.** Recommended: build slices 1 and 2 now, for v0.6.0 or v0.7.0 as
    the release plan allows. Alternative: wait until Studio S8 retires the
    panel.

## 11. Unleashed as tick boxes

Proposed on 2026-12-14 and decided by the owner on 2026-12-15: questions 20 to 24
as recommended, and question 25 in the owner's own words, "box 9 waits". Nothing
here is built.

**Where it comes from.** Owner direction, 2026-12-14: a list of tick boxes with
suitable warnings, including actions named in advance on outside services.

This section reads that as: act alone on what can be put back or is capped;
offer more to a person who chooses it knowingly; wait for everything else.

### 11.1 The list

The four level names stay. Choosing Unleashed opens the list.

- **Nothing is ticked by default.** "Use these next time" may remember the
  scope, end time, digests and the limits last typed. It never ticks a box and
  never selects Unleashed.
- **One box per kind of access.** Each shows a label, the worst case, who holds
  its limit and, where one makes sense, a limit to type. A named outside action
  shows up only after the person set it up, one box per action.
- **A summary before starting** lists every ticked box with its limit and
  target, then the [acknowledgement](#115-the-acknowledgement).
- **One presence check** (Touch ID or password, on the device) covers exactly
  what is ticked. Its prompt names the boxes. Adding a box, raising a limit or
  moving the end later needs a new check; unticking never does.
- **Limits.** Each box has its own count. The decided limits stay, over all
  boxes together: 5 uses by default and 10 at most, 4 hours by default and 8 at
  most. Whichever limit is reached first wins.
- **Held work stays held.** Work that was refused, blocked or restricted waits
  for the person at every level. While a loop has a refusal, policy,
  restriction or unknown-outcome hold, Looptender refuses every box request
  from or about it. Looptender never continues such work itself, and offers no
  box for doing so. It cannot see everything an agent does, or recognise the
  same work moved to another loop, so agents are told not to; that part is not
  checked.
- **On return, the summary says first which boxes were ticked and which were
  used:** outside actions first, then lanes still running, then the rest. A
  ticked box nobody used is shown as "not used".

**Who holds a limit.** Each box says one of three things:

- **Provider:** the outside service itself refuses to go past it. It holds
  whatever happens on the device.
- **Signed helper (untested):** Looptender's small signed program from slice 5
  checks it and keeps the only copy of the token. This holds **only if no other
  login or token on the device can do the same thing** ([what you must
  do](#112-named-outside-actions)); otherwise the limit is cooperative. None of
  this has been built or tried.
- **Cooperative:** Looptender refuses, but an agent running as you could get
  the same effect without Looptender.

**What the sealed away state stops, and what it does not.** It stops an agent
from quietly ticking a box, raising a count or erasing a use in the away
record. It does not protect anything else. Looptender's own program is not
hardened ([what a seal can
do](paired-list-integrity.md#what-a-seal-can-and-cannot-achieve)), and a loop's
control, lane and send records are plain files an agent running as you can
write directly ([threat
model](../presence-helper.md#threat-model-an-agent-on-the-same-mac-as-the-same-user)).
So the limits on boxes 1 to 4 stay cooperative even after slice 5. So does box
10: an agent using your GitHub login can publish without the helper.

| The box list | 1440 px | 390 px |
| --- | --- | --- |
| As it opens, nothing ticked | [light](away-mode/boxes-1440-light.png), [dark](away-mode/boxes-1440-dark.png) | [light](away-mode/boxes-390-light.png), [dark](away-mode/boxes-390-dark.png) |
| Two boxes ticked, with typed limits, the summary and the acknowledgement | [light](away-mode/boxes-ticked-1440-light.png) | [dark](away-mode/boxes-ticked-390-dark.png) |

The images are drawn tall to show the whole list; on a real screen it scrolls
and the footer stays in view. The 390 px images show a narrow window on the
device itself: a phone still cannot start Unleashed. They show the twelve
boxes; a build merged while away is listed under "No box for these".

### 11.2 Named outside actions

A named outside action is one thing, on one target, that the person set up
before leaving. The first would be "deploy a website", then "redeploy a
service".

**What authority is new.** Today Looptender runs agents, provider tools and
one command from a closed list (an audit that only proposes). It runs no
project command and changes nothing outside the device beyond the notices and
routes a person configured. Unleashed adds exactly three things:

1. Holding a token for a service that is not an agent provider.
2. Calling that service's interface to change what it runs: put one build
   live, and put the previous one back.
3. Doing so when an agent asks, inside a ticked box.

It would still not run a project's commands. The project's own CI makes the
build, without the token, and that finished build is sent. If Looptender ran
the project's deploy script instead, code an agent had merged could read the
token.

**The token.** The person creates it at the provider, for this one purpose,
with the fewest permissions and an expiry. It is never a login session, and
Looptender never creates, widens or renews one. It is kept outside every
repository.

Where it is kept matters. A file or ordinary Keychain item that Looptender can
read, an agent running as the person can read too, as [lane signing
keys](../native-lanes.md#who-can-reach-the-key) already show. So the design
is that the signed helper holds the token, makes the calls itself and never
hands the token out. The person types or pastes it **into the helper's own
window**, never into Studio or a terminal.

**What the person must do for the helper's limit to hold.** The helper guards
its own token, not the service. For boxes 7, 8 and 11 its limit holds only if
nothing else on the device can deploy or migrate there:

- the token is scoped to this purpose, and only the helper can read it: no copy
  in a file, a password manager an agent can open, or CI;
- no broader login is on the device: no provider command-line tool or browser
  signed in, and no other token for that account;
- no CI deploys or migrates on merge, or on a run an agent can start.

Set-up lists these and asks the person to confirm them. The confirmation is
their statement, not something Looptender can prove, and it can stop being true
later. Without it, the box is shown as cooperative.

**What the helper must check itself,** before it deploys, without taking
Looptender's word for it. For a migration the fixed file's digest replaces the
last five rows:

| Gate | How the helper checks it | What that proves |
| --- | --- | --- |
| Box ticked, count, end time, target | Its own sealed record | Holds unless the helper itself is defeated |
| Stop | Its own record of a stop, read just before the call | No new deploy after a stop that reached the helper. A stop written only to a loop's file can be rewritten by an agent |
| Commit | Reads GitHub: on the default branch, and later than the one live | That it was merged. Not that a person merged it |
| CI result | Reads GitHub: the named check runs passed on that exact commit, made by the CI app and the workflow file named at set-up | That those checks ran and passed. The tests and build scripts are code an agent could have merged |
| Build digest | Compares the build it is about to send with the digest CI recorded for that commit | That this is what CI built. Not that it is safe |
| Paths that need a person | Reads GitHub's list of files changed since the live commit | No change to migrations, service configuration or CI files |
| Review | Reads the review from GitHub itself: in a fixed form, naming the exact reviewed commit, with nothing left open | That such a review is there. **Not who wrote it:** agents use the person's GitHub login, so who reviewed is cooperative |

A rollback passes none of these gates and needs none: it can only put back,
once, the version the helper recorded as live just before that deploy.

A check run, not a commit status: GitHub lets only its Apps create check runs,
while a commit status can be posted with the person's own login.

These stay **cooperative**, because the helper cannot check them: who reviewed;
which loop is asking; whether a loop is held after a refusal; and anything about
what the code does.

This is a much larger helper than today's, which asks for Touch ID, answers
and exits. It would need network access, its own window and storage, and a
read-only GitHub token for private repositories. If it cannot be built or
fails its trial, the outside-action boxes are not offered.

**Worked example: redeploy the cloud service.**

1. **Set-up, before any absence, by a person with a presence check.** Name it
   (`example-api`) and pick the provider, the repository (`example-app`), the
   health address (`https://api.example.com/health`), the CI app, workflow file
   and checks, and the paths that always need a person. Type the token into the
   helper's window. The helper confirms that it can read the service's current
   version, and shows what else the token can reach. Confirm that no other
   login, token or CI can deploy it.
2. **The box,** under "Cannot be fully undone": "Redeploy example-api, up to 2
   times. Worst case: hostile code that passes the health check stays live until
   you are back. It can read and change whatever the service can, and leaked or
   changed data cannot be undone." Unticked.
3. **The request.** The project's coordinator runs `looptender away use deploy
   example-api --commit <sha>`. It supplies the commit and nothing else.
4. **The gates.** Looptender refuses early if a loop is stopped, paused or
   held. The helper then checks every gate in the table above. If one fails or
   cannot be read, nothing is sent and the refusal is recorded.
5. **The use is counted, then the push goes out, then the call is made:**
   "Deploying · example-api · 1 of 2 · laptop". The push carries the name the
   person gave the action, which set-up says will leave the device. If no
   channel accepts the push, nothing is deployed.
6. **The check after.** For 10 minutes the helper reads the health address:
   status code and running commit only. Three failures in a row, or the wrong
   commit, count as failed. This finds broken code. Hostile code can answer
   "healthy".
7. **Rollback.** On a failure it puts back the version that was live before,
   checks it, pushes "Put back", and closes the box for this absence. Neither
   the end time nor a stop prevents this. If the rollback fails, or the result
   of any call is unknown, the box closes, the person is pushed at once, and
   nothing is tried again.
8. **A stop after the deploy.** No new deploy starts. The helper finishes the
   10-minute check of the deploy already made, and a failure still triggers the
   one rollback in step 7. So pressing stop cannot keep a broken version live.
   If the check passes, the new version stays live, and a push says so with the
   provider's link. An agent could still end the helper's process, and then
   nothing is put back. This is [question
   24](#1111-questions-for-the-owner-20-to-25).
9. **The summary.** First item on return: "example-api deployed 15:12, put back
   15:19, health check failed", with the commit, its checks, its review and a
   link to the provider's page.

**What a scoped token does not limit**, with one provider as the example. All
from its own pages ([sources](#1112-sources)):

- Cloudflare tokens can be limited to chosen accounts, by permission, by
  network address and by expiry date. By default they do not expire.
- The permission to change Workers applies to an account. The published list
  shows no per-service choice, so a token for one service can probably
  overwrite every Worker in that account. Set-up must say so. Keeping the
  service in an account of its own is the way to narrow it.
- Database access is a separate permission, so a deploy token need not have
  it. The deployed code still has whatever database access the service has.

**What an automatic rollback does not undo.**

- Anything the bad version did while live: data written, changed or leaked,
  messages sent, payments taken, and secrets the service could read.
- Connected storage. Cloudflare says connected resources "will not be changed
  during a rollback", and refuses some rollbacks, such as after a Durable
  Object class change or when a connected store has been deleted.
- What visitors already saw or downloaded.

### 11.3 The boxes

The rule: a box belongs on the first list when its effect can be put back or is
capped, even if the agent asking is hostile. Otherwise it is on the second list,
and waits for the person unless that box itself is ticked. Numbers are fixed
names, not an order.

**First list: can be put back, or is capped**

| # | Box | Worst case | Limit you type | Why this side | Limit held by | Recommendation |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | Resume a loop that held itself | It carries on with work you wanted to read first, up to its send cap | Times: 3, at most 10 | You can stop it, and its sends are capped. What it did meanwhile stays | Cooperative | Offer (already decided) |
| 2 | Turn lanes back on | Lanes write in folders you were shown and spend usage. Lanes already running carry on after you are back, until they finish or you stop them | None; the loop's lane caps apply | No new lanes after the end. Never if you switched them off | Cooperative | Offer (already decided) |
| 3 | Renew a send allowance once | One more full allowance is used for nothing, on one loop | Which loop; once | Capped at the number you set. Used sends do not come back | Cooperative | Offer |
| 4 | Install the build from before you left | A bug in it stops supervision until you are back. If nobody read it, the [worst case of unread code](#why-box-9-waits) applies | The exact built file, by its digest, fixed when you leave; once | You can look at it before leaving, and the old build is kept | Cooperative | Offer, with the [checks below](#the-first-list-in-detail) |
| 5 | Paid test runs, up to an amount | All of it is spent and shows nothing. A steered agent can send private project text to that provider as "test data" | US dollars: 10, at most 25 | The money is capped. Text that was sent is not recalled | Provider, only for a key that meets the [two conditions](#the-first-list-in-detail); otherwise not offered | Offer |
| 6 | Write to one folder | Files there are changed or deleted, or one is planted that you open later. Running lanes keep access after you are back | One folder | A copy is made first, so contents can be put back, unless the copy is deleted too | Cooperative. Codex's sandbox holds a Codex lane to its folders, but not an agent without a sandbox | Offer, for sandboxed lanes only |
| 8 | Deploy a website with no data and no sign-in | A hostile page stays up until you are back. It can mislead visitors, ask them for passwords or offer harmful downloads | One named site; times: 2, at most 3 | The old page can be put back, and there is no data behind it to lose | Signed helper (untested), only if [no other login or token here can deploy it](#112-named-outside-actions); the provider holds what the token can reach | Offer, once the helper is proved |

#### The first list in detail

**Box 4, the build from before you left.**

- "Before you left" does not mean read. Agents may have merged it earlier the
  same day. The box shows what changed since the installed build, and whether a
  person marked it as read. That mark is cooperative. An unread build carries
  [box 9's warning](#why-box-9-waits) in the same words.
- What is fixed is the built file's SHA-256 digest, not only its commit. The
  build exists before the person leaves. It is refused if it raises the saved
  state format, because then going back is not safe.
- **What switches back.** Today a daemon keeps its build if the new one cannot
  be started, and a new build that fails its own start checks returns to the
  old one
  ([operations](../operations.md#a-running-daemon-moves-to-the-installed-build)).
  Neither helps if the new build starts and then breaks. So, before
  switching, the old build starts a small watcher, itself the old build, that
  puts the old build back if no check has finished within 15 minutes. If the
  watcher is gone too, supervision stays off until the person returns, and no
  push can say so. None of this stops a hostile build.

**Box 5, paid test runs.** A provider limit holds the typed amount only when
both are true: what is left on the key is no more than the amount typed, and
the limit does not reset. An OpenRouter key can be asked both:
`limit_remaining` (null means no limit) and `limit_reset` (null means it never
resets). Looptender would refuse the box otherwise. By default OpenRouter does
not count cost charged to a provider key of your own that you linked there, so
a key used that way is refused too. Anthropic offers limits that are monthly
and per workspace, so they reset; such a key does not qualify. Nor should the
default workspace be relied on: Anthropic says a limit there "might not count
or stop some usage", including Claude Code when someone signs in with a Console
account and uses that workspace. Other providers were not checked.

**Box 6, one folder.**

- The copy is kept in Looptender's own state folder, for 30 days. An agent
  running as the person can delete it, so it protects against mistakes, not
  malice. A folder above 1 GB is refused.
- Refused: the home folder, Looptender's own folders, anything that runs by
  itself, folders holding credentials, and any folder containing a link that
  leads out of it. Links are looked for at the start and before each lane
  starts; one made during a lane is not noticed until the next.
- When away mode ends, new lanes no longer get the folder. Lanes already running
  keep it until they finish.

**Box 8, a website.** "No data and no sign-in" is the person's statement at
set-up; nothing checks it. A site that shares its domain with a service where
people sign in does not qualify, because a hostile page may reach that
sign-in. Anything else counts as a service and uses box 7.

**Second list: cannot be fully undone**

Never ticked for you, shown apart under "Cannot be fully undone". There is
no box 9: see [why it waits](#why-box-9-waits).

| # | Box | Worst case | Limit you type | Why this side | Limit held by | Recommendation |
| --- | --- | --- | --- | --- | --- | --- |
| 7 | Redeploy the cloud service | Hostile code that passes the health check stays live until you are back. It can read and change whatever the service can. Leaked or changed data cannot be undone | One named service; times: 2, at most 3 | Rollback catches broken code only. Hostile code can answer "healthy" | Signed helper (untested), only if [no other login or token here can deploy it](#112-named-outside-actions); the provider holds what the token can reach. Who reviewed is cooperative | Offer, after box 8 has worked for real |
| 10 | Publish a pre-release | A bad or hostile build, or a secret inside it, goes public, and copies cannot be recalled. Its `v*` tag can also start workflows, which may publish more | One version, with its commit and every file's digest fixed when you leave; once | npm, for one, never lets a version be used again, even after it is unpublished | Cooperative: an agent using your GitHub login can publish without the helper | Offer, under the conditions below |
| 11 | Run a database migration | Data is lost or damaged, and the service is down until you are back | One service; one migration file, fixed by its digest before you leave; once | Restoring an earlier copy also drops everything written since | Signed helper (untested), only if [no other login or token here can migrate it](#112-named-outside-actions); the provider holds what its separate database token can reach. A deployed service can also change its own database | Offer only where the provider can restore to a point in time. Never part of a deploy, never restored automatically |
| 12 | Spend more than 25 US dollars | The whole amount is spent for nothing, and private project text may be sent to the provider | US dollars; the key must meet box 5's two conditions | Too much to lose quietly; it does not come back | Provider; otherwise not offered | Offer |
| 13 | Write to more folders | As box 6, across everything you list, including other projects' work | Each folder by name; box 6's refusals apply | Copies may be too large to make, so some changes may be final | Cooperative, as box 6 | Offer, for sandboxed lanes only |

**Box 10, a pre-release.** The files already exist as a draft when the person
leaves, and the helper compares every digest again just before publishing. That
limits only what Looptender publishes: an agent using the person's GitHub login
can publish any release without it. A GitHub token that can publish a release
can also change the repository's files. Set-up lists the workflows the tag
would start. In this repository, pushing any `v*` tag runs
[`release.yml`](../../.github/workflows/release.yml), which builds, signs and
publishes a full release, not a pre-release. So the box is refused where a tag
starts a workflow that publishes, and this repository could not use it today.

**What a steered agent could do with the second list.** A web page, issue or
file can carry instructions, and an agent may follow them. Suppose it does:

- **7, service:** merge a small, plausible change that copies customer data out
  and still answers "healthy".
- **10, pre-release:** through the box, nothing new in the files, which are
  fixed; anything hidden in them before you left goes public. With your GitHub
  login it can publish something else without the box.
- **11, migration:** it cannot change the file you fixed. It can choose the
  worst moment, or first deploy code that does not fit the result.
- **12, spend:** send private project text to the paid provider, or just burn
  the amount.
- **13, folders:** plant a script or a settings file that another project runs
  later.

The gates slow this down and the push makes it visible. None of them detects
it.

#### Why box 9 waits

Box 9 would have installed a build merged while you are away. The owner decided
on 2026-12-15 that it always waits, so no box is built.

Its worst case: code no person has read runs as you on this device. It can read
your files and logins, send them away, and remove every limit on this page. The
new build is also the code that would have to switch back, so nothing limits it
once it runs. A steered agent could merge a small, plausible change and own your
account from then on. [Question 25](#1111-questions-for-the-owner-20-to-25) has
the arguments both ways, and [why installs
wait](#why-installs-wait) the longer reasons.

### 11.4 Stop and the push

**A stop outside the agents' reach.** Stop and pause today are written to a
file an agent running as the person can rewrite. For Unleashed the design
adds two:

1. **Stop closes the boxes in the signed helper.** Anyone may close them.
   Opening them again needs a new presence check, so an agent cannot. No new
   deploy or migration starts. One thing may still follow: if a deploy already
   made fails its health check, the helper puts the old version back, once. This
   binds boxes 7, 8 and 11, as far as no other login can do the same thing. For
   box 10 it stops only Looptender's own publishing. It depends on slice 5.
2. **Revoke the token at the provider.** It works from any phone or computer,
   even when the device is off or taken over. Every outside-action push and
   the summary carry the link. The token's expiry is the fallback. Revoking also
   prevents a rollback, so look at the service first if you can.

Neither ends an agent's turn already running, recalls what was sent, or helps
once a hostile build is installed. For that, switch the device off and change
your passwords.

**What pushes at once, at every level:**

- away mode starting, rising or being extended, and each use of a box;
- a hold after a refusal, policy block or restriction;
- a spent send limit;
- every loop in scope being held;
- a loop finishing;
- a session waiting on a prompt when nothing else is running;
- an action that cannot be undone.

Everything else that waits, including a request with no ticked box, is in the
next digest and the return summary. Digests and some of these pushes are being
built separately; this page decides the list, not their state.

For the last kind, Looptender can speak only for actions it takes itself. At
Routine and Extended an agent acts with its own tools, so it would be told to
record such a step with `cortex decision add --away <id> --cannot-undo` before
taking it, and Looptender pushes when it sees the record. That part is
cooperative. The push says "An action that cannot be undone", the count and the
device; it carries no text an agent wrote.

### 11.5 The acknowledgement

Shown under the summary, above the Touch ID button, with one box to tick:

> While you are away, agents can do what is ticked above without asking you.
> Some of it cannot be undone. Choosing these boxes is up to you.
> [Licence: No Liability](../../LICENSE#no-liability)

It is practical, not legal. It points to the licence's "No Liability" clause
and adds no promise, waiver or term of its own. Code that carries other terms
keeps them: the bundled Apache-2.0 material has its own disclaimer
([text](../../LICENSES/Apache-2.0.txt)).

The away state records it under the seal: the time, the version of the wording
shown, and a digest of the boxes and limits. Changing what is ticked needs a
new one.

### 11.6 What has no box

The old list of ten things that always wait splits into three.

**(a) Yours to risk: your machine, repositories, services and credit.** The
design offers a box where the worst case and a limit can be stated.

| Item | Worst case | Can a limit be stated? | Recommendation |
| --- | --- | --- | --- |
| The build you left behind, send renewal, spend, publishing | See boxes 3, 4, 5, 10 and 12 | Yes | Offer, as above |
| A build merged while away | [Unread code runs as you](#why-box-9-waits) | Only "once" | Always wait (decided) |
| Cleaning up finished lanes | Work left only in a lane's folder is lost | Yes: finished lanes with nothing uncommitted, moved aside for 7 days instead of deleted | Offer later, in that form |
| Deleting other data | It is gone, with any backup that followed it | Not in general: "this folder" or "that table" says nothing about what it is worth | Wait |
| Force-pushing | Other people's commits disappear from a branch | Yes: one named branch, never the default one, the old commit saved first | Wait. Agents already push their own branches under your project rules, so a box adds risk and little use |
| Payments | Money leaves, often for good | Not yet: no payment method with a limit set by its issuer was checked | Wait. Metered use is covered by boxes 5 and 12 |
| Account router (switching subscriptions) | Work runs on a subscription you did not mean to use, and uses it up | Yes: only between accounts you already set up, where the router is already installed, off again at the end | Offer later, in that form. Never to install it, add an account or change the order, and never for a loop with a refusal, policy, restriction or unknown-outcome hold |
| Handoff continue, and archive | A new loop starts from an agent's request, or a conversation is filed away | Partly | Wait. Little is lost by waiting |

**(b) Not only yours to risk.** Recommended: no box, at any level.

| Item | Why it stays out | AGENTS.md sentence it would break |
| --- | --- | --- |
| Clearing a hold after a refusal, policy block or restriction, or Looptender continuing that work some other way | The provider has said no or restricted the account. A person must read why; clearing it unread can cost the account | "A refusal, a policy block or an account restriction is not a limit: it never causes a move to another route, model or account, and the loop holds for a person." |
| Anything that gets round a provider's safeguards | It affects the provider and other people, and no limit makes it safe | "keepgoing is never a way around a provider's safeguards." |
| Creating accounts, keys or identities | They outlive the absence, and can be used to dodge a provider's limits | "keepgoing does not create, rotate or disguise identities to avoid a provider's limits or enforcement" and "it never creates accounts, signs in by itself, copies credentials, or installs or starts itself anywhere" |
| Signing in as you to a third party | A login can do everything you can, with no limit and no way to tell you from the agent. A scoped token does the job without it | The second sentence above, and "`accounts connect` starts the provider's own sign-in only when a person runs it, and the person completes it" |

**(c) The limits themselves.** Recommended: no box. Lifting a person's stop or
pause; away mode itself; rule wording; enrollment grants and device pairing;
the review level; paths for messages between loops; schedules; signing keys;
clearing a hold whose outcome is unknown. Each would let an agent remove the
limits every other box relies on, or make its access outlive the absence.

### 11.7 What remains

Said plainly, with everything above built:

- **Agents can merge while you are away.** A deploy box puts agent-merged code
  on a public service with no person looking first. If it is hostile and looks
  healthy, it stays there until you are back.
- **The same can already happen without Unleashed.** If a project deploys when
  something is merged, its own rules may let an agent's merge go live today,
  with none of these gates. Extended only says so to the agent.
- **A box is not a fence.** An agent with a shell can do what your account can,
  whatever is ticked. Boxes limit Looptender, not the agent.
- **One forgotten login undoes the helper's limit.** If a provider tool is still
  signed in, or CI deploys on merge, an agent can deploy past every gate here.
  Looptender cannot tell.
- **Most limits on the first list are cooperative,** and stay so after slice 5.
  The seal protects the away record, not the loops' own files or Looptender's
  program.
- **A push reaches you after the fact,** and only if your phone is on and you
  look.
- **macOS only,** and not before the owner has his own Apple developer account
  ([why](paired-list-integrity.md#decided-2026-12-14)).

### 11.8 What would make an absence more productive sooner

None of the boxes can ship soon. Routine (slice 3) and Extended (slice 4) need
no seal, and cover the most common reason work stops: an agent waiting for an
answer its rules already give. Those are built first. A project
that wants deploys sooner can let its own CI deploy on merge, knowing the
second point in 11.7, and that the limits on its deploy boxes would then be
cooperative.

### 11.9 AGENTS.md wording

Approved in principle on 2026-12-15 (question 20 e). AGENTS.md is not edited
here. Each sentence goes into the pull request that needs it and is shown to the
owner again there. The list is closed: the wording names every box, and a new box
needs a new decision by the owner and a new sentence. Being on the list allows
nothing: each slice adds its own boxes to the "Available now" sentence, so no box
is allowed before it is built. Box 9 has no wording here, because it always
waits.

**Sentence A will need an exception, not yet approved.** As approved for Routine
and Extended on 2026-12-15, it says the away state "carries no authority over
controls, routes or holds" and is never read "to decide a loop's wake, send,
control, route or hold". Unleashed uses the state to clear a hold, turn lanes on
and renew a send allowance, so sentences B and C would contradict it. Slice 6a
must add an exception to A, such as "except as the Unleashed sentences allow",
and the owner approves its wording in that pull request.

| Slice | AGENTS.md or sentence B today | Wording approved in principle |
| --- | --- | --- |
| 6a | Sentence B ends: "Never a person's stop or pause, a hold after a refusal, policy block, restriction or unknown outcome, or any other person-only step." | **B unchanged,** with neither exception |
| 6a | Nothing covers boxes | **C.** "At the Unleashed level a person may tick boxes. Only these may ever be offered: resume a loop that held itself; turn lanes back on; renew one loop's send allowance once; install the build fixed when the person left; paid test runs up to an amount; write to one folder; deploy a named website with no data and no sign-in; redeploy a named service; publish one fixed pre-release; run one fixed database migration; spend a larger amount; write to more folders. Any other box needs a new decision by the owner and a new sentence here. A box on this list is allowed only once it is also named in the next sentence. Available now: resume a loop that held itself; turn lanes back on. No box is ticked by default or remembered as ticked. One presence check on the device covers exactly the boxes shown with it, and adding or widening one needs another. Boxes last 4 hours by default and at most 8, and allow 5 uses in all by default and at most 10. Looptender acts under a box only while the sealed away state holds and only when the scoped project's coordinator loop asks (a cooperative check), counts each use before it acts, pushes each use to the person, and never retries an unknown outcome. While a loop has a hold after a refusal, policy block, restriction or unknown outcome, no box acts for it. Looptender never continues refused, blocked or restricted work itself and offers no box for doing so; it cannot see everything an agent does, so agents are told not to continue that work another way. No box exists for clearing such a hold; lifting a person's stop or pause; getting around a provider's safeguards; creating accounts, keys or identities; signing in as the person; installing a build merged while the person is away; changing away mode, rule wording, enrollment grants, device pairing, the review level, message paths between loops, schedules or signing keys." |
| 6b | Sentence B's ending, as above | **B, its last sentence replaced:** "Never a person's stop or pause, or a hold after a refusal, policy block, restriction or unknown outcome; and no other person-only step except renewing one loop's send allowance once, where the person ticked that box." |
| 6b | C's "Available now" sentence | Add: "renew one loop's send allowance once; paid test runs up to an amount; write to one folder" |
| 6c | C's "Available now" sentence | Add: "deploy a named website with no data and no sign-in". In a later pull request, once that has worked for real, add: "redeploy a named service" |
| 6d | Sentence B's ending, as replaced in 6b | **B, its last sentence replaced again:** "Never a person's stop or pause, or a hold after a refusal, policy block, restriction or unknown outcome; and no other person-only step except renewing one loop's send allowance once, or installing the build fixed when the person left, each only where the person ticked that box." |
| 6d | C's "Available now" sentence | Add: "install the build fixed when the person left" |
| 6e | C's "Available now" sentence | Each box is added by name in the pull request that builds it, not before |
| 6b | The plugin sentence says an agent using the add tool "never attaches an existing loop, touches another thread, resumes, renews sends, or changes routes or accounts". It binds that tool, used from a BB thread. It does not cover `away use`, but a reader could take it that way | Unchanged, followed by: "That binds the add tool; a renewal or resume under a ticked Unleashed box follows the box's own rules." |
| 6b, 6e (folders) | "Looptender adds no writable folder to a lane beyond those shown when lanes were enabled, and adds only the loop's request folder to that loop's Codex sessions, with or without lanes" | "Looptender adds no writable folder to a lane beyond those shown when lanes were enabled and, for lanes that run in their provider's sandbox only, a folder the person named in an Unleashed box; new lanes no longer get that folder once the away state ends, and lanes already running keep it until they finish. It adds only the loop's request folder to that loop's Codex sessions, with or without lanes" |
| 6b, 6e (folders) | Lane Git gives a Codex lane a profile that adds "only that lane's own Git directory and handoff folder" | "only that lane's own Git directory and handoff folder, and a folder the person named in an Unleashed box" |
| 6c, 6e (outside actions) | "It uses only the routes, accounts and devices a person configured; it never creates accounts, signs in by itself, copies credentials, or installs or starts itself anywhere" | Unchanged, followed by **D.** "Looptender's signed helper may hold a narrowly scoped token that a person created for one named outside action and typed into the helper's own window after a presence check. Looptender never creates, widens, renews or reveals such a token, keeps it outside every repository, log, command argument and agent environment, and uses it only for that action, under a ticked box. Before each use the helper itself checks the box, count, time, target and stop; for a deploy it also checks the commit, the named CI results, the build's digest, that no path kept for a person changed, and that a review of that commit is recorded. It cannot check who reviewed: that is cooperative. These checks limit only the helper's own token. They hold only if no other login or token on the device, and no CI an agent can start or merge into, can do the same thing; the person is asked to confirm that at set-up, which is their statement and not proof, and without it the limit is called cooperative. It runs no project command. A failed health check after a deploy puts the previous version back, once." |
| 6c | "Looptender never changes a project's code: it never edits, commits to or merges the repositories its agents work in." | Unchanged. A deploy changes what a service runs, not the repository |
| 6c | "Stop and pause win over every other rule on the next check." | Unchanged, followed by: "One exception: after a stop, a failed health check may still put back, once, the version that was live before a deploy already made under an Unleashed box. No new deploy or other use of a box starts after a stop." Question 24 was decided as recommended |
| 6d (install) | "nothing else installs or starts looptender" | "nothing else installs or starts looptender, except that under its Unleashed box Looptender may once install the one build whose file digest was fixed when the person left; it keeps the previous build, refuses a higher state format, and puts the previous build back if no check finishes. A build merged after the person left is never installed while they are away" |
| 6e (pre-release) | "Looptender never changes a project's code", as above; publishing a draft can make GitHub create its tag | Add to that sentence's exceptions: "Under its Unleashed box, Looptender's helper may publish one draft pre-release whose version, commit and file digests were fixed when the person left, which creates that version's tag; never a stable release, and never where that tag starts a workflow that publishes. This limits only Looptender: an agent using the person's GitHub login can publish without it." |
| 6e (migration) | Nothing covers it | Add to D: "A database migration has its own box and its own token, under the same condition about other logins, runs only the file whose digest the person fixed beforehand, and is never part of a deploy or undone automatically." |
| — | The sentences quoted in [11.6 (b)](#116-what-has-no-box) | Unchanged |

Two offers in 11.6 marked "later" (lane clean-up, the router) are not worded
here. Each would need its own proposal and decision.

### 11.10 Other choices made here

- **Away mode on a phone** stays as decided: no boxes from a phone.
- **Another device** is not covered: boxes apply to the device they were ticked
  on.
- **Set-up of an outside action** is refused in an agent's session, as routes
  are, and does nothing until its box is ticked.

### 11.11 Questions for the owner (20 to 25)

**All six are decided (2026-12-15).** The owner answered questions 20 to 24 "as
recommended", and question 25 in their own words: "box 9 waits". Each is kept
below as it was asked.

**20. The list.** *Decided 2026-12-15, as recommended.* Recommended: Unleashed becomes the box list. Why: you choose
each access instead of one large yes. Alternative: keep the two decided steps
only. Details, each answered the same way unless you say otherwise:

- a. Nothing ticked, one presence check, the acknowledgement in 11.5.
- b. The decided limits, now over all boxes: 5 uses by default, 10 at most; 4
  hours by default, 8 at most.
- c. Stop also closes the boxes in the helper (question 24 has the one
  exception), and each outside push carries a link to revoke the token.
- d. Pushes at once for the kinds in 11.4; the rest in digests.
- e. Order: Routine and Extended, then slice 5, then 6a to 6e. The closed
  wording in 11.9 is approved in principle and shown again in each pull request.
- f. A lawyer is asked before any release offers the second list to other
  people. The licence's "No Liability" clause is general, and this page gives
  no legal opinion on whether it covers boxes like these.

**21. The boxes.** *Decided 2026-12-15, as recommended.* Recommended: offer the twelve below, each unticked. Why: you
decide each time, with the worst case in view. Alternative: name any that should
always wait.

- a. Boxes 1 to 6 and 8, the first list.
- b. Box 7, redeploy the service: yes, after box 8 has worked for real. Hostile
  code could stay live until you are back.
- c. Box 10, a pre-release: yes, with version, commit and files fixed when you
  leave. Its limit is cooperative. Not usable in this repository today.
- d. Box 11, a database migration: yes, one fixed file, only with point-in-time
  restore.
- e. Box 12, larger spend: yes, only with a key the provider itself caps.
- f. Box 13, more folders: yes, for sandboxed lanes only.

**22. Outside actions and the token.** *Decided 2026-12-15, as recommended.* Recommended: the signed helper holds the
token, makes the checks in 11.2 itself, and runs only actions built into
Looptender. Why: anywhere else, an agent can read the token and skip the gates.
This helps only if no other login on the device can do the same thing.
Alternative: the project's own CI deploys, which is sooner, but none of
Looptender's limits apply.

- a. The token is typed into the helper's own window.
- b. No project command is run. Alternative: one command you type at set-up,
  which works with any provider but could leak the token.
- c. The helper reads the review from GitHub, and who reviewed is labelled
  cooperative. Alternative: require approval from a separate GitHub account,
  which is stronger but one more account for you to set up.
- d. For boxes 7, 8 and 11, set-up asks you to confirm that no other login,
  token or CI can do the same thing. Without that, the box is shown as
  cooperative. Alternative: refuse the box without it.

**23. What never gets a box.** *Decided 2026-12-15, as recommended.* Recommended: the list in 11.6. Why: these either
harm others or remove the limits the boxes rely on. Alternative: name any in
(a) you want offered.

- a. Yours to risk: lane clean-up and router switching later, in narrow forms;
  deleting data, force-pushing, payments and handoffs wait.
- b. Not only yours to risk: no box, ever, and Looptender never continues held
  work another way.
- c. The limits themselves: no box.

**24. What may still happen after you press stop?** *Decided 2026-12-15, as recommended.* It is asked on its own
because the first two choices are exceptions to "stop and pause win".

- **Recommended: no new deploy starts, but a failed health check may still put
  back the version before a deploy already made,** once. Why: otherwise an agent
  could press stop to keep a bad version live.
- Alternative: only a rollback that has already started may finish. A stop
  pressed between a deploy and its rollback then leaves the new version live.
- Alternative: stop ends everything at once, and you finish by hand. A rollback
  cut halfway can leave the service broken.

None of them catches hostile code that answers "healthy".

**25. Box 9: install a build merged while you are away?** *Decided
2026-12-15. The owner: "box 9 waits".* Recommended: it
**always waits**, and no box is built. The independent reviewer recommends the
same. The owner was asked to answer in their own words: "box 9 waits" or
"offer box 9".

- *For always waiting.* This is code no person has read, running as you. An
  agent steered by one bad web page could own your account from then on, and
  nothing on this page would still hold. Box 4 covers most of the need: you
  leave a build ready and it can be installed while you are away.
- *For offering it.* It is your own machine and your risk to take. It would be
  unticked, carry the strongest warning, work once per absence and push to you.
  An agent running as you could already install a build without Looptender, so
  the box makes it easier and more likely rather than newly possible.

### 11.12 Sources

Each page was fetched on 2026-12-14. Nothing else about providers is claimed.

| Claim | Source |
| --- | --- |
| Cloudflare tokens can be limited to chosen accounts, by permission, address and expiry | [Create API token](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/) |
| They do not expire by default | [Restrict tokens](https://developers.cloudflare.com/fundamentals/api/how-to/restrict-tokens/) |
| Workers Scripts permissions are account permissions, scope `com.cloudflare.api.account`; D1 (database) is separate | [API token permissions](https://developers.cloudflare.com/fundamentals/api/reference/permissions/). That no per-service choice exists is inferred from this list, not tested |
| A Workers rollback does not change connected resources, and some rollbacks are refused | [Rollbacks](https://developers.cloudflare.com/workers/versions-and-deployments/rollbacks/) |
| Restoring a D1 database overwrites it in place | [Time Travel and backups](https://developers.cloudflare.com/d1/reference/time-travel/). That writes made since are lost follows from this |
| An OpenRouter key can have its own credit limit, which leaves out linked provider keys by default; `GET /api/v1/key` returns `limit_remaining` (null if unlimited) and `limit_reset` (null if it never resets) | [Limits](https://openrouter.ai/docs/api_reference/limits), [management keys](https://openrouter.ai/docs/guides/overview/auth/management-api-keys) |
| Anthropic spend limits are monthly, per organization or workspace; requests are refused at the limit; a limit on the default workspace "might not count or stop some usage" | [Rate limits](https://platform.claude.com/docs/en/api/rate-limits) |
| An npm version can never be reused, even after unpublishing | [npm unpublish policy](https://docs.npmjs.com/policies/unpublish) (read from its source file) |
| On GitHub, creating a release and changing repository files both use the "Contents: write" permission; posting a commit status is an ordinary write permission | [Permissions data](https://github.com/github/docs/blob/main/src/github-apps/data/fpt-2022-11-28/fine-grained-pat-permissions.json) |
| Only GitHub Apps can create check runs | [Check runs](https://docs.github.com/en/rest/checks/runs) |
| Pushing a tag starts workflows that listen for it | [Events that trigger workflows](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#push). That publishing a draft counts as such a push was not tested |

## 12. Additions after the first night of use

**Decided on 2026-12-15** (owner direction): the owner agreed every item below.
They later made Telegram the primary channel, so that away mode does not depend
on BB and works on a headless device. They then answered questions 26 to 34
"as recommended", after seeing the never list in
[12.3](#123-named-pre-approvals-with-limits) and the new first sentence of
sentence A in [12.9](#129-agentsmd-sentences) in full, and
[question 35](#1210-questions-for-the-owner-26-to-35), what `/afk` from
Telegram covers, "as recommended by you". Nothing here is built.

**Evidence.** One long night of coordination, with the person away for parts
of it:

- About a dozen decisions were put to them in chat.
- Several were answered "as recommended".
- Several were buried under later messages.
- They gave three separate "yes" answers for the same kind of sealed, reviewed
  stage.
- Away mode sends only through BB push, so on a device with a Telegram pairing
  and no BB push channel, none of its notices reach a phone.

**Order.** Telegram ([12.1](#121-telegram-is-the-away-channel)) is built first
after their answer: without it, away mode cannot reach a person whose only phone
channel is Telegram. The rest follow in
the order of the subsections.

### 12.1 Telegram is the away channel

**What exists today.** Outgoing alerts go to a paired bot in `alerts` mode, and
`looptender telegram test` sends one. Inbound commands, buttons and replies
need the poller (`telegram poll`, or its service). A device can be paired
without running it: then alerts arrive and nothing inbound is answered.

**What it does**

- Telegram becomes the primary channel for these four:
  - **the start notice:** start, extend and raise;
  - **the immediate pushes:** completion; a hold after a refusal or restriction;
    the send cap; a metered-spend hold; any notice while every loop is held;
  - **the digests;**
  - **a short return summary.**
- BB push becomes one optional channel among the configured report channels.
  Slack, Discord, ntfy and Pushover are covered by
  [question 29](#1210-questions-for-the-owner-26-to-35).
- **The pairing is the person.** A Telegram message counts only from the paired
  user in the paired private chat, as for Pause, Stop and Resume
  ([telegram](../telegram.md#threat-model-and-security-invariants)).
  Everything else is ignored.

**What it never does**

- **No refusal content.** Nothing about what was refused leaves the device:
  only that a loop needs the person.
- **No names by default.** No project or loop name and no away id leave the
  device unless the person opts in ([question 26](#1210-questions-for-the-owner-26-to-35)).
- **No messages to the agent.** A Telegram message never wakes or sends to a
  loop, except a reply from the paired person under the reply sentence
  ([question 28](#1210-questions-for-the-owner-26-to-35)).
- **Nothing inbound without the poller.** When the poller is not running,
  Telegram is outgoing only: `away status` and `afk` say "Telegram: outgoing
  only, no poller running".

**Where away mode depends on BB today**

| Today | On a headless device with no BB, after this |
| --- | --- |
| The start notice goes only through BB push. | It goes to Telegram, then to every other configured channel that accepts it. |
| "Nobody told": with no BB push in scope, a start needs Touch ID or the password. The helper is macOS only, so a headless Linux or Windows device with no BB push cannot start away mode at all. When BB push is set up but no channel accepts the notice, the absence starts and then ends at once as `unseen` unless the check is confirmed. | A notice Telegram accepted counts as told ([question 27](#1210-questions-for-the-owner-26-to-35)). With no channel set up, the presence check still applies: refused where the helper is missing. With channels set up but none accepting, it starts and ends at once as `unseen`, as today. |
| Extended always needs the presence check, whatever the channels. | Unchanged. A headless Linux or Windows device can never start or extend Extended, even with Telegram accepting the notice. |
| Digests and immediate pushes go only through BB push. | Through Telegram, then the other channels. |
| Held notices are counted only from BB push events. | Counted from every channel's away events. |

Nothing in away mode may need BB to be installed.

**Mockup: the start notice in Telegram (default content)**

```text
Looptender
Away mode started (Routine), until Tue 15 Dec 09:00 · 2 loops
Device: example-device
[End now]  [Lower to Quiet]
```

The two buttons work only while the poller runs. Without it, the message
carries no buttons.

**How this compares with ordinary alerts.** Ordinary Telegram alerts already
send the loop name, event type, cause, route label and the report sentence, with
paths masked ([telegram](../telegram.md#modes-and-privacy-boundaries)). Away
notices send less. A loop that already reports to Telegram keeps its ordinary
alerts. During a digest cadence those alerts are held and counted like BB push
notices are today, unless the person chooses otherwise
([question 26](#1210-questions-for-the-owner-26-to-35)).

### 12.2 One-tap answers

**What it does**

- **What a queued question carries:**
  - its recommended answer;
  - what waits on it: loops in the scope, by their keys, and pull request
    numbers, or "nothing waits";
  - a mark when it needs the person's own words.
- **Order.** The return list and Studio order questions by what they block, then
  by time.
- **One tap.** Reply offers "As recommended" in one tap, in Studio and in
  Telegram; a BB thread is at most one more place. "Answer all as recommended"
  skips every question marked as needing words.
- **Tied to what the person saw.** The tap carries the question's id and the
  digest of the question and recommendation as shown. If the question changed
  since, the tap is refused with "This question changed; look again", and
  nothing is sent. "Answer all as recommended" checks each question the same
  way.
- **What the answer is.** It is a [reply](../operations.md#answering-a-waiting-loop)
  under the reply sentence: `As recommended: "…"`, quoting the recommendation
  as it was shown, delivered once with the next wake. The decision record
  therefore shows which recommendation was approved.

**What it never does**

- No answer covers a question marked as needing words.
- An answer is never read by Looptender to decide anything.
- "What waits" is the agent's claim, shown as "the agent says", and is not
  checked.
- **What Telegram shows.** The question and its recommendation are agent text.
  By default Telegram shows only counts:

  ```text
  3 questions · 2 block work · 1 needs your words
  ```

  So one tap there needs the text opt-in
  ([question 30](#1210-questions-for-the-owner-26-to-35)). Without it,
  Telegram's button opens nothing and says "Answer in Studio".

**Mockup: Studio's question list**

```text
Questions (3)
1  Blocks 2 loops, PR #101    Which tag format?      Recommended: v0.6.0   [As recommended] [Reply…]
2  Blocks PR #102             Merge after the seal?  Recommended: yes      [As recommended] [Reply…]
3  Nothing waits · needs your words   What should the page say?                  [Reply…]
[Answer 1 and 2 as recommended]
```

### 12.3 Named pre-approvals with limits

**What it does**

- **The list.** When starting Extended at the device, the person picks up to
  five entries from a fixed list of repeatable step kinds. Each entry has a
  count (at most 5) and an end (at most the absence's end). For example: "the
  judge stage of an independently reviewed seal, at most 3 times, until I am
  back". They are offered only at the Extended level, so they share its
  presence check, and like its extras they are advisory.
- **What enters the list.** A kind enters the fixed list only when the owner
  approves its wording in a reviewed change, and only for a step they have
  already approved one at a time. Looptender cannot check that while the person
  is away; it is the rule for adding a kind.
- **What agents are told.** The wake line names each entry by its fixed kind,
  count and end ([12.9](#129-agentsmd-sentences) has the wording this needs).
- **Each use.** The agent writes a decision record citing the entry. Each record
  pushes at once ("Pre-approval used: seal judge stage, 1 of 3") and shows in the
  return summary. When the count is reached, the entry is spent and the line
  drops it.

**What it never does: these can never be pre-approved**

Pre-approvals are cooperative and have no sealed state, so they are weaker than
Unleashed boxes. Their never list is therefore at least as wide as the decided
"no box" list in [11.6 (b) and (c)](#116-what-has-no-box), plus the items after
it:

- clearing a hold after a refusal, policy block, account restriction or unknown
  outcome, or continuing that work some other way;
- lifting a person's stop or pause;
- anything that gets round a provider's safeguards;
- creating accounts, keys or identities, or signing in as the person anywhere;
- away mode itself, device pairing, enrollment grants, the review level, paths
  for messages between loops, schedules and signing keys;
- AGENTS.md wording, or any change to a rule an agent follows;
- an install, a build replace, starting a service, or anything Looptender
  installs or starts;
- anything at the Unleashed level, or any Unleashed box;
- a route, account, credential or spend ceiling, or approving a metered route;
- a release, tag or publication beyond what an Extended extra already names;
- deleting or archiving anything, and force-pushing;
- a payment, which 11.6 (a) says waits;
- continuing a handoff or starting a new loop from an agent's request, which
  11.6 (a) also says waits.

**Honest limit.** Like Extended, this is a cooperative check: Looptender cannot
see the step itself, only the agent's record of it. A count that an agent ignores
is not stopped, only recorded.

The rule stays safe while two things hold:

- each kind is narrower than an Extended extra;
- the push on each use lets the person end it at once.

The push comes from the agent's record, so a use the agent does not record
pushes nothing.

Recommended: offer them at the Extended level as advisory entries, not waiting
for the sealed state. If the owner wants them enforced, they wait for slice 5
(the sealed state), as Unleashed does
([question 31](#1210-questions-for-the-owner-26-to-35)).

**Mockup: chooser, after Extended's extras**

```text
Pre-approved while away (from a fixed list)
[x] Judge stage of an independently reviewed seal   at most [3]   until [I'm back]
[ ] Merge a pull request whose checks passed and that a reviewer approved   at most [ ]
Never offered: AGENTS.md wording, installs, anything after a refusal, Unleashed.
```

### 12.4 Money and allowance in the return summary

**What it does**

- **API spend per route** against its stops, from `spend.json` and the route's
  metered limits.
- **Subscription usage per account,** read at the start and at the return, from
  the usage readings the Accounts page already polls.
- **"Not read"** wherever there is no reading in that window.

**What it never does**

- Estimate or extrapolate.
- Read a provider page or a transcript.
- Show a balance it was not given.
- Send account names: they leave the device only with the names opt-in.

**Mockup**

```text
Money and allowance
API      route example-api   3.20 of 10.00 USD stop   (estimated by Looptender)
Account  account-a   week 41% → 63%    account-b   not read
```

### 12.5 Waiting on something outside

**What it does**

- **A separate group.** The summary and Studio list "Waiting on something
  outside" apart from "Needs you", from three sources:
  - **quota windows:** the limit wait with its reset time;
  - **timers:** `looptender wait` conditions;
  - **a new agent-declared wait kind, `outside`,** from a closed list: CI
    runner, merge queue, provider status. It is shown as "the agent says".

**What it never does**

- Looptender does not read CI or GitHub.
- A declared wait never lifts a hold or changes a check.

**Mockup**

```text
Needs you (1)                         Waiting on something outside (2)
example-loop  held after a refusal    PR #103  CI runner (the agent says), since 21:10
                                      example-lane  quota window, resets 23:00
```

### 12.6 Typed /afk and /back

The BB-thread slash command is dropped. Telegram `/afk` and `/back` are built
as described here ([user docs](../away-mode.md#from-telegram)). As built, the
start sets the record's `by.check` to `telegram`, which carries the 12-hour
ceiling; a Telegram extend keeps the absence's `by` and sets `telegramAt`, and an
extend at the device replaces `by`.

**What it does**

- `/afk` and `/back` work in the Telegram bot, the CLI (already built) and
  Studio (Quiet and Routine already built).
- **In the bot:**
  - `/afk` may start Quiet or Routine when nothing is active, and extend an
    absence at Quiet or Routine. An absence started from Telegram ends at most
    12 hours after its start, however often Telegram extends it. An absence
    started at the device keeps its own ceiling; an extend from Telegram can
    move its end to at most 12 hours after the extend, within that ceiling, and
    never shortens it: when the absence already ends later than that, the extend
    leaves the end alone and the reply says so. An
    absence started from Telegram and later extended at the device takes the
    device's ceiling, since an extend at the device is the person's own step
    (decided by the coordinator, 2026-12-15);
  - `/back` ends;
  - `/afk quiet` lowers.

**Changed by the owner, 2027-01-01.** A length the person types may be up to 24
hours, as in `/afk --24h`; `/afk` alone keeps the 12 hours above. With a length, an absence started from
Telegram ends at most 24 hours after its start, and an extend of one started at
the device moves its end to at most 24 hours after the extend, within that
absence's own ceiling. A length past the limit of the running absence is cut to
it, not refused, and the reply says so. Levels, phone scope, refusals and caps
are unchanged.

**What it never does**

- Raising an active level, starting or extending Extended, ticking a
  pre-approval, or anything else that needs the presence check today stays at
  the device. On a headless Linux or Windows device that cannot be met, so
  Extended is never available there.
- **Telegram:** only the paired user in the paired chat is the person there.
  Every other sender is ignored.
- **CLI:** an agent cannot start or raise through it, because the existing
  cooperative check refuses a session that carries a BB thread or supervisor
  marker.
- **Without the poller** the bot does nothing, and `/afk` there gets no answer.
  `away status` says so.

**What `/afk` from Telegram covers.** On the CLI the scope defaults to the
current directory's project, and Studio's start takes exactly one project the
person picks from Studio's own list, so neither has a gap. A Telegram message
has no current directory, the bot lists no projects, and names do not go to
Telegram by default. [Question 35](#1210-questions-for-the-owner-26-to-35)
settles it. The recommended answer:

- **A saved phone scope.** It is set once at the device, in the CLI or Studio,
  for example `looptender away phone-scope --scope project:example-site --scope
  loop:example-api`. It is a fixed list of named projects and loops as at the
  moment it is saved. "Every current loop on this device" (`--scope all`, as
  built) is offered only as a way to fill that list, which is then shown and saved as
  names, so a new coordinator never joins it without a step at the device.
- **Setting it is the person's step.** Setting or changing the phone scope is
  done only at the device, and is refused from an agent's session, a BB thread
  or a supervised loop, the way `afk` is. That is a cooperative check, not proof
  of a person. `away status` and Studio show the scope and when it was last
  changed.
- **Using it.** `/afk` from Telegram uses exactly that scope. With none saved, it
  refuses and says to set one at the device. Telegram can never widen it.
- **The one absence.** A device has one absence at a time; a start while one
  stands extends it. So `/back` and Lower from Telegram act on that one absence,
  whoever started it and whatever its scope. Ending and lowering are open to
  anyone. A Telegram `/afk` while an absence stands extends it and keeps that
  absence's scope: it never swaps in the phone scope.
- **The reply** shows which absence it means without names: level, end, where
  it was started and counts. For example: "Away, Routine, until 18:30 · started
  at the device 21:04 · 3 projects · 7 loops".

**Threat.** Today every start needs a local session. With this, whoever holds
the paired Telegram account could hand over Routine decisions for up to 72
hours from anywhere. Three things limit that:

- lowering and ending are open to anyone, from any channel;
- the start notice goes to every configured channel;
- a shorter ceiling for an absence started from Telegram, 12 hours from its
  start, which extends from Telegram cannot stretch, is proposed in
  [question 34](#1210-questions-for-the-owner-26-to-35).

Pairing is the same proof that Telegram Resume relies on, and it carries the
same limit: a program on the device that reads the bot token can speak as the
bot, but cannot send a message as the paired user.

### 12.7 Quieter chat while away

Guidance for coordinators in
[coordinating lanes](../coordinating-lanes.md), not enforcement.

- **While away:** a coordinator holds routine reports for the digest. It writes
  to the person's thread only for what needs them or what failed.
- **On the return:** it writes one short summary, pointing to the record.

Looptender does not read or stop a coordinator's messages. This is a habit,
written down.

### 12.8 Slices

1. **Telegram as the away channel.** The start notice, immediate pushes, digests
   and summary; `away status` saying whether the channel is outgoing only. BB
   push becomes optional.
2. **The `/afk`, `/back` and lower commands, and buttons in the bot.**
3. **One-tap answers:** the question fields, the order and the Studio buttons.
4. **Waiting on something outside,** and money and allowance in the summary.
5. **Named pre-approvals,** after the owner approves the exact list.
6. **The coordinating-lanes guidance.** Docs only; can land at any time.

### 12.9 AGENTS.md sentences

**Sentence A** (away mode), today:

> A person's away state reaches a loop's agent only as one fixed wake line of
> enum values, times, the away state's opaque id and a fixed record name, naming
> the level and the advisory extras the person ticked. It is set and raised only
> by a person, ended or lowered by anyone, causes no wake or send, carries no
> authority over controls, routes or holds, and is read only by away mode's own
> features (that line, notices and digests, questions, decision records, the
> summary and its display), never to decide a loop's wake, send, control, route
> or hold.

- **Telegram:** needs no change. A notice to the person is not a send to a loop,
  and "set and raised only by a person" holds when the bot accepts a start only
  from the paired person and refuses any raise.
- **Pre-approvals** need the line to name them. A count is an integer, which the
  first clause does not allow today. Proposed new wording of the first
  sentence, with the rest of sentence A unchanged:

  > A person's away state reaches a loop's agent only as one fixed wake line of
  > enum values, counts, times, the away state's opaque id and a fixed record
  > name, naming the level, the advisory extras the person ticked and the
  > advisory pre-approvals the person chose from a fixed list, each with a count
  > and an end.

  The alternative leaves counts off the line, so the agent learns a kind is
  pre-approved but not how often. That needs no change to the first clause, but
  agents would then have to read the count from the record.

- **"Waiting on something outside"** and **one-tap answers** are summary and
  question features already in the list. No change.

**The reply sentence**, today:

> A person's reply to a loop, waiting or not, is delivered once, quoted and
> unchanged apart from a trailing line ending and soft hyphens, with
> Looptender's next wake or ordinary error re-prompt to that loop. It never rides
> a re-prompt after a refusal, policy block or restriction, overrides nothing
> except idle spacing, carries no authority over controls, holds or caps, is
> never read to decide anything, and is refused from an agent's session (a
> cooperative check).

- It names no channel, so an answer from Telegram is "a person's reply" when it
  comes from the paired person through the poller. The poller runs outside any
  agent's session, which is a cooperative check: it refuses to start in a BB
  thread or a supervised session. Today that check misses
  `KEEPGOING_SUPERVISED_LOOP`; slice 2 adds it.
- "As recommended" fits it unchanged: fixed text, delivered once, read by
  nothing.
- No change is needed, but the owner should confirm this reading
  ([question 28](#1210-questions-for-the-owner-26-to-35)).

### 12.10 Questions for the owner (26 to 35)

**Questions 26 to 34 are decided (2026-12-15).** The owner answered them "as
recommended", after the never list for question 31 and the full wording for
question 32 were put to them. Each is kept below as it was asked. The owner
answered question 35 "as recommended by you", the same day.

**26. What Telegram carries.** *Decided 2026-12-15, as recommended.* Recommended: the same minimal content as the BB
push (level, end, loop count, device name).

- Project and loop names are an opt-in in `afk` and Studio, off by default.
- While a digest cadence is set, ordinary Telegram alerts from loops in the
  scope are held and counted like BB push notices.

Alternative: send names by default, as ordinary alerts already do.

**27. Does an accepted Telegram message count as "somebody told"?** *Decided 2026-12-15, as recommended.*
Recommended: yes, as an accepted BB push does today.

- Telegram reports acceptance, not that they read it. The same is true of BB push.
- Without this, a headless device always needs the presence check, and a
  headless Linux device can never start.

**28. Buttons and replies from Telegram.** *Decided 2026-12-15, as recommended.* Recommended, all while the poller runs:

- End and Lower are allowed: lowering is open to anyone.
- Raise is never allowed.
- A queued question may be answered from Telegram as a person's reply, which
  the reply sentence already covers.

**29. The other channels (Slack, Discord, ntfy, Pushover).** *Decided 2026-12-15, as recommended.* Recommended: they
get the same minimal start notice, immediate pushes and digests. They are
outgoing only and never accept a command.

**30. Question text on Telegram.** *Decided 2026-12-15, as recommended.* Recommended: off by default. With it off,
Telegram shows counts and sends them to Studio to answer. Turning it on lets them
answer in one tap from the phone, and Telegram's servers see the question and
recommendation.

**31. Pre-approvals.** *Decided 2026-12-15, as recommended.* Recommended: offer them only at the Extended level, as
advisory entries, with the never list above approved word for word.
Alternative: wait for the sealed state.

**32. Pre-approvals in the wake line.** *Decided 2026-12-15, as recommended.* Recommended: approve the new first
sentence of sentence A quoted in 12.9, which adds counts and calls
pre-approvals advisory. Alternative: leave counts off the line.

**33. The `outside` wait kind.** *Decided 2026-12-15, as recommended.* Recommended: an agent-declared kind from a
closed list, shown as "the agent says". Alternative: show only quota windows and
timers, which Looptender reads itself.

**34. Telegram `/afk`.** *Decided 2026-12-15, as recommended.* Recommended:

- it may start Quiet or Routine, and extend an absence at those levels;
- an absence started from Telegram ends at most 12 hours after its start
  instead of 72, and extends from Telegram never move it past that;
- an extend from Telegram of an absence started at the device moves its end to
  at most 12 hours after the extend, within that absence's own ceiling;
- raising, and starting or extending Extended, need the device.

Alternative: Telegram may only end and lower.

*Changed by the owner, 2027-01-01:* a typed length may be up to 24 hours instead
of 12; see [12.6](#126-typed-afk-and-back).

**35. What `/afk` from Telegram covers.** *Decided 2026-12-15, "as recommended
by you".* Recommended: a saved phone scope, as described in
[12.6](#126-typed-afk-and-back).

- It is set once at the device (CLI or Studio) as a fixed list of names, shown
  in `away status` and Studio with when it was last changed, and never widened
  from Telegram.
- `/afk` from Telegram uses exactly that scope and replies with counts only,
  with no names unless names are opted in.
- With no saved scope, it refuses and says to set one at the device.

Alternative A: `/afk` from Telegram covers every loop on the device. It is
simple, but the page says an absence never covers the whole device by default,
and it would hand Routine decisions to projects the person did not think about.

Alternative B: the bot lists projects as buttons to pick from. That needs names
on Telegram, so it works only with the names opt-in.

### 12.11 Friendlier project names

A note for later, not a decision. Today a project's name is its repository
folder's base name, such as `example-app`, which is not always the name a
person uses for it. When `afk` or `away phone-scope` is given a project name
that matches nothing, the refusal lists the names that exist.

The smallest form that would let a person choose a friendlier name:

- **Set only by a person, at the device.** One command or Studio field per
  project, refused from an agent's session like `afk`. It lives in
  Looptender's own per-device configuration, keyed by the project's
  repository key, never in the repository.
- **A label, not an identity.** Away records and the phone scope keep the
  repository key, so renaming a project never changes what an absence or the
  phone scope covers. `--scope project:NAME` would accept the label or the
  folder name.
- **Unique on the device.** A label that matches another project's label or
  folder name is refused, so no name can point at two projects.
- **Off away notices by default.** A label is a project name, so away
  notices carry it only with the names opt-in (question 26). The bot's
  `/status` cards already show loop names, and a project's folder name when
  live loops in different projects share a name; a label would replace that
  folder name there, since the card names the project anyway.
- **Shown with the folder name.** Studio and the CLI show the label, with the
  folder name beside it or on hover, so the label never hides which
  repository is meant.

Not decided: whether labels follow a loop when it moves to another device,
and whether Cortex and Studio's other pages use them too.

### 12.12 An agent's note to the phone

Decided 2026-12-16: the owner answered questions 36 to 40 as recommended
(owner direction, 2026-12-15: an agent should be able to send the person a
short Telegram note when something is worth knowing now). Nothing is built
yet; before the first code slice the owner sees the exact sentence agents are
given, below. This is the smallest form that keeps the rules above. Questions 36 to
40 follow.

**The form: an urgent question.** No new channel or record. An agent marks a
question as urgent:

```sh
looptender away ask --urgent --question-file note.txt -c looptender.yaml
```

The note is queued like any other question (local, private, shown in full only
to a person's session), so it is in `back` and the summary as well. The flag
adds only one Telegram line, chosen from a fixed list:

> Away mode (Routine): a loop has an urgent question · 1 waiting · Device:
> example-device

- **Who may send.** Only what may run `away ask` today: an agent in a loop
  covered by the current away state, from that loop's own session (a
  cooperative check, as for `ask`). No loop outside the scope, no lane in its
  own right (a lane asks its coordinator, which decides whether to send),
  nothing when not away, and never from Studio or a schedule. A person
  present needs no note: the ordinary notices already reach them.
- **What leaves the device.** By default only the fixed line: the level, a
  count, the device name. No loop or project name, no text, no away id
  (question 26). The note text goes only with a new per-absence opt-in,
  **Note text on Telegram**, ticked by the person at `afk` or in Studio. It
  is offered only when the names opt-in is on as well, because an agent
  writes what it likes and its text can carry loop and project names; with
  names off, the box is not offered, and turning names off during an
  absence turns note text off with it. The text then goes only after these
  checks of its shape, in this order:
  1. It must be one line of at most 200 characters after spaces are joined.
     Longer, multi-line text is refused for Telegram but still queued, and the
     phone gets the fixed line.
  2. It is refused, not redacted, when the secret patterns Looptender already
     uses for the work log (`worklog.Redact`) would change it. The phone gets
     the fixed line with "text withheld"; the note stays local.
  3. Local paths are masked (`displayname.MaskLocalPaths`) and control and
     invisible characters refused, as `ask` refuses them today.
  4. It goes as plain text, never parsed as Markdown or HTML, with no links
     previewed and no buttons beyond the ones the bot already has.
- **What it is never used for.** A note carries no authority. It cannot
  resume, answer, approve or change a hold, route or control; a tap on it
  opens nothing but the bot's existing `/status` card. Only its shape is
  checked, to decide whether the text may go; nothing reads it to decide a
  wake, send, control, route or hold.
- **Refusal content.** A loop held after a refusal, a policy block or an
  account restriction already sends its own fixed notice, and its notes are
  queued, not sent. Beyond that, Looptender cannot tell whether a note's text
  describes a refusal (a refused sub-step, a lane's refused turn, a
  paraphrase of an earlier one) without reading its meaning, which it must
  not do. So with the text opt-in on, "nothing about what was refused leaves
  the device" holds only as far as the agent follows it: a cooperative rule,
  not an enforced one. The wake line itself stays values only, as AGENTS.md
  requires. The instruction goes where agents are told what that line means:
  the keepgoing skill's away paragraph and [operations](../operations.md#when-the-person-is-away),
  right after the sentence on how to queue a question, and the
  [coordinating-lanes](../coordinating-lanes.md) guidance. The sentence is:

  > Never describe a refusal, a policy block or an account restriction in a
  > note, not even in paraphrase: an urgent question
  > (`looptender away ask --urgent`) may send its text to the person's phone,
  > and Looptender does not read it to check.

  With the default, the fixed line only, the rule stays enforced.
- **What stops it becoming a spam channel.**
  - At most **1 urgent note per loop per hour** and **4 per loop per
    absence**; over that, the note is queued as an ordinary question and
    counted in the next digest.
  - Notes share the 24-a-absence and 3-a-minute Telegram limits for immediate
    notices, and **may not use the last 6** kept for refusal, restriction and
    spend holds. A loop's notes can never crowd those out.
  - The same text twice from one loop is one note, as for questions today.
  - Every note sent is counted in `away status`, the digest and the summary
    ("3 urgent notes from 2 loops"), so a noisy loop is visible.
  - **A new `/quiet` command** in the bot (and a Studio switch) turns urgent notes back
    into ordinary questions for the rest of the absence. Lowering is open to
    anyone, like the other lowering commands; turning notes back on is the
    person's, at the device.
  - The coordinating-lanes guidance says what earns a note: something that
    needs the person before the return and that they can act on. Progress,
    completions and "FYI" go in the digest.
- **Failure.** A note Telegram does not confirm is not sent again; it stays
  queued and is counted like other unconfirmed notices. With no Telegram
  pairing, `--urgent` queues the question and says no note was sent.
- **Docs the slice changes.** [away mode](../away-mode.md) gains the flag,
  the caps and `/quiet`; [Telegram](../telegram.md)'s list of what the bot
  receives gains "an agent's note text, only with the per-absence opt-in";
  coordinating lanes gains the two instructions above.

**Questions for the owner (36 to 40).** *Decided 2026-12-16: all five as
recommended.* Each is kept below as it was asked.

36. **The form.** On the phone: "a loop has an urgent question · 1
    waiting"; the full note waits in `back`. What could go wrong: little; a
    note is never lost because it is also a question. Recommended: an urgent
    question (`away ask --urgent`), not a separate notify command.
37. **Note text.** On the phone: the agent's own one-line note, under the
    fixed line. What could go wrong: the text can name loops and projects, so
    it is offered only when names are on; and keeping refusal details out
    then relies on the agent following its rule, because Looptender does not
    judge meaning. Turning text on also adds one instruction to the
    approved wake-line wording: never describe a refusal in a note.
    Recommended: off by default, a tick box per absence that needs the names
    box and turns off with it.
    *Corrected after the decision:* the instruction goes in what agents are
    told about the line, not in the line, which AGENTS.md keeps values only;
    the exact sentence is under **Refusal content**.
38. **The caps.** On the phone: at most one note per loop an hour, four per
    loop per absence. What could go wrong: a fifth urgent thing waits for the
    digest. Recommended: those caps, inside the existing 24 and never using
    the 6 kept for refusal and spend holds.
39. **Outside away mode.** On the phone: nothing, unless you are away. What
    could go wrong: a note you would have wanted while present goes to the
    usual notices instead. Recommended: away mode only, for now.
40. **Lanes.** On the phone: notes come only from coordinators. What could
    go wrong: a lane's urgent point waits for its coordinator's next turn.
    Recommended: lanes ask their coordinator, which decides.

Not verified: none of this is built. The secret patterns were written for the
work log and were not checked against short free text; the Telegram limits
above are the ones in [away mode](../away-mode.md#digests-while-away) today.

## 13. The away state on every message

Owner direction, 2027-01-01: an agent must always know whether the person is
away, also when the person writes to it. The line in [section 3](#3-how-the-delegation-reaches-agents)
rides only a Looptender wake, so a busy coordinator, one a person writes to
directly, or one whose context was just summarized can hold an old belief for
hours.

**Two facts, kept apart.** The away state is what the person set, and the only
authority. That a person wrote is a separate fact. It is not proof of a return
(they may write from a phone), so it never ends the state. It makes the agent
look, and ask once.

### 13.1 What the agent sees

| State, read from `away/state.json` at that moment | Fixed text |
| --- | --- |
| On, and it covers this loop | The same line as on a wake |
| The same, and a person wrote | That line, then: "The person wrote this message while their away state is on: answer them now as present for this message, ask once in this absence whether they are back, and end the state only on their word, with `looptender back`." |
| Off, ended, past its end, or for other loops only | `[looptender:away state=none]`, so an old belief that the person is away is corrected too |
| The record, the configuration or the loop's project cannot be read | `[looptender:away state=unknown]`, then: "The away state could not be read: treat the person as neither away nor back, and take no decision on their behalf." |

Nothing is cached and reading writes nothing. An unreadable state still hands
over nothing; it is only no longer called "not away".

### 13.2 How it gets there

**Built: the agent asks.** `looptender away line -c looptender.yaml --from
person` prints the text above, on any harness with a shell and with no hook.
`--from` is the caller's own statement of who wrote. The skill and
[operations](../operations.md#when-the-person-is-away) tell agents to run it
when a person writes and after a summary or a resume. This is an instruction,
not a guarantee: an agent can forget it.

**Built: an opt-in Claude Code hook prints it.** `looptender away hook print
claude-code` prints two entries for the person to add to Claude Code's settings,
as with the [route-account hook](../accounts.md#record-it-at-each-turn).
Looptender never writes them.

- `UserPromptSubmit`, for every turn.
- `SessionStart`, for a conversation that starts, resumes or was summarized.
  Nobody is known to have written there, so it prints the line alone.

Each entry says which event it is in its own command and gives the command no
input, so the prompt field is never opened. The command finds the loop from the
session records and reads the away state at that moment. It writes nothing,
always exits 0 and stops itself after 4 seconds. When the state cannot be read,
or reading stalls, it prints `[looptender:away state=unknown]` alone: the
sentence in 13.4 allows one added sentence, and only for a person's message.

It prints nothing for a session it cannot tie to one loop: a lane, a thread the
loop has left, a superseded loop, a thread several loops claim, or session
records it cannot read. In BB the active route must name the requesting
thread, the configured primary must match any transfer binding, and any
recorded owner must match the thread. The hook checks again after looking
up the turn. A pending transfer or ownership move suppresses the line.
It also prints nothing in a Claude Code session outside
BB that Looptender did not start, because a folder alone does not show that a
session is the loop's.

**Who started the turn.** In BB, the newest `client/turn/requested` event has
`initiator`. `user` alone does **not** mean a person. Looptender sends with the
thread identity removed, so BB records its wakes as `user`, with a
`senderUserId`; the first turn of a thread an agent spawned was also seen as
`user`. The hook asks BB only while the state is on, and decides:

| The newest request | Taken as |
| --- | --- |
| `agent` | Another agent |
| `user`, sent with `tell`, and Looptender's own record has a send to the agent in the 2 minutes before it | Looptender |
| `user`, sent with `tell`, and no such send | A person |
| `system`, a spawned first turn, any other source, a request over a minute old, or anything that cannot be read | Unknown |

Only a person's message gets the sentence. **No new record was needed:**
Looptender already saves each send in `sends.json` before it makes it, with or
without `max_sends`, and the last one in `state.json`. (An earlier version of
this page said otherwise.)

The 2 minutes cover the time between the start of a check, which is what the
record holds, and its send. Two errors remain. A person who writes within 2
minutes of a wake gets the line without the question. A check that takes longer
than that before it sends can have its wake taken for a person's message, and
the agent then asks a question nobody prompted. In both cases the state itself
is right. A script that runs `bb thread tell` outside a thread also looks like a
person.

Looptender asks for the thread's log, and BB returns whole events. Only the type,
time, `initiator` and `source` are decoded; the text is neither decoded nor kept.

| Where | At a person's message | After a summary or resume | Guaranteed |
| --- | --- | --- | --- |
| Any harness, no hook | The agent runs `away line` | The same, or the next wake | No |
| Claude Code in a loop's BB thread, with the hook | The line, and the sentence when it is clear a person wrote | The line | Only while the hook is installed, hooks are not turned off, and `looptender` is found and finishes in time. A message that joins a running turn is not checked |
| Claude Code that Looptender starts headless, with the hook | Looptender starts every turn; the line | The line | The same |
| Claude Code opened by hand outside BB | The agent runs `away line` | The same | No |
| Codex, Grok Build, Gemini CLI and others with hooks | No hook is built; the agent runs `away line` | The same | No |
| The BB plugin | Cannot: `message.dispatch` may let a message go, hold or reject it, not add to it | `agents.configure` instructions apply only when a provider session is built, so they would go stale | No |
| Antigravity and other harnesses with no hook | The agent runs `away line` | The same | No |

Even where the line is delivered, what the agent does with it is not guaranteed.
The plugin must not put the state in its instructions: that would be the stale
copy this section removes.

`doctor` reports whether both entries are in the settings files it reads: the
account folder's `settings.json` and the project's `.claude` settings. For a BB
route it can say so only from that route's own thread. It does not ask Claude
Code whether the hook runs.

### 13.3 A decision recorded without the away id

`looptender cortex decision add` without `--away`, from an agent's session,
while a state covers that loop and memory: the decision is recorded as before
and one line names the id. A state that cannot be read or checked says so.

The notice is safer than adding the id. A person can write while away is on and
decide something themselves; adding the id would record their own decision as
one taken for them. Only the agent knows which it was. The cost is that the
entry already written keeps no id; the summary still lists it.

### 13.4 The AGENTS.md sentence

Approved by the owner on 2027-01-01 and in AGENTS.md, word for word. The first
sentence on this read:

> A person's away state reaches a loop's agent only as one fixed wake line of
> enum values, times, the away state's opaque id and a fixed record name, naming
> the level and the advisory extras the person ticked.

It now reads, with every later sentence unchanged:

> A person's away state reaches a loop's agent only as one fixed line of enum
> values, times, the away state's opaque id and a fixed record name, naming the
> level and the advisory extras the person ticked, or saying that no away state
> covers the loop or that it could not be read: on a wake, when the agent asks
> for it, when its conversation starts, resumes or was summarized, and on a turn
> someone else started, where, if that was a person, one fixed sentence may
> follow telling the agent to answer them as present for that message, ask once
> whether they are back and end the state only on their word; for this
> Looptender reads who started the turn and never the message.

"Causes no wake or send" stays true: the line joins a turn that already exists.

### 13.5 Verified and not verified

Claude Code 2.1.354 on macOS was run on 2027-01-01 against a fake endpoint, in
the [sandboxed check](../testing.md#the-real-claude-code-against-a-fake-endpoint),
with a stand-in for `looptender`. With the two printed entries in its settings,
the text of both reached the model's request on a first turn and on a resumed
one. After `/compact` the older lines were gone from the request and the text of
the new `SessionStart` was there.

Not verified:

- The hook in a thread BB drives: that BB's Claude sessions load the settings
  file, and that the hook sees `BB_THREAD_ID` there. If either is false, it
  prints nothing.
- That BB always records the request before the hook asks. In three turns of one
  thread the request came first, by 7 ms to 4 s.
- A message that joins a running turn, an automatic summary, and Windows.
- Whether agents follow the line, the sentence or the instruction.

## Not verified

- No code exists. The record names, commands and flags are proposals.
- The wake line was not tried on any harness; that every adapter carries a
  pointer line unchanged rests on how the shared-rules line works today.
- The presence helper was not run, and not tried over SSH, where its prompt
  would appear on the Mac's own screen.
- No sealing mechanism was chosen or tested; slice 5 depends on the
  paired-list design, which is itself undecided. Keychain access control as a
  sealing key store was not checked.
- Whether a GitHub query per repository fits under the rate limit with many
  loops was not measured.
- The animation timings were set in CSS and seen only as still frames in
  headless Chromium; no one has watched them in a browser.
- Whether a browser's focus event fires as described when Studio is in a
  background tab, on each platform, was not tested.
- The mockups were not checked at 200% zoom, with forced colours, or with
  VoiceOver or TalkBack.
- Nothing here was checked against a live Studio, menu or phone.
- Prompt-injection resistance of any agent was not tested. The design assumes
  none.
- For the amendment: no token was created, no provider was called and
  no deploy, rollback or migration was run. The provider facts come from the
  pages in [section 11.12](#1112-sources) only. Whether a signed helper can
  hold a provider token, read GitHub and make the calls itself is untested, as
  is everything the paired-list spike covers. The box list was not checked at
  200% zoom, with forced colours or with a screen reader.

## Revisions

2026-12-14, after an independent review of the first draft:

- Installs and Studio's build replace left every level; Unleashed no longer
  approves handoffs. Continue, lane cleanup and archive are described as the
  code does them and always wait.
- Unleashed's hold step is limited to the `DecideSelfResume` test, never note
  text. Lane re-enable needs two new fields, the folders shown at the start
  (compared at every lane start) and `disabledBy` (cooperative: an agent
  session's switch-off may be reversed, the owner's own never); lanes it
  started keep running after the end and lead the return summary; no new
  lane starts after the end.
- After the delta review: "answer other coordinators" is limited to the
  scope; the default is Quiet until slice 3 lands; the Unleashed test notice
  is described as proving only that the channel accepted it.
- Unleashed waits for a sealed away state (new slice 5) and is an owner
  decision; the page says the lower levels' limits bind cooperative callers
  only until then.
- Scope defaults to the current project; Unleashed requests are bound to the
  project's coordinator loop, stated as cooperative.
- A notice on every channel when away mode starts, rises or is extended; the
  send-cap hold pushes at once; Unleashed needs a push channel that accepted a test notice;
  Extended and Unleashed are local only.
- The progress bar takes "installed" from `recordedBuild` and only for
  Looptender's own repository, shows who wrote evidence, and pins the item
  list at the start.
- Channels are BB push and the Grok bot; the wake line names the record by a
  fixed relative name; `--demo` has its own agent check; slice 1 offers Quiet
  only; counts and slices agree with the chooser and the roadmap.

2026-12-14, amendment proposed:

- Added the one-screen summary and **Pick a level** at the top, [section
  11](#11-unleashed-as-tick-boxes), questions 20 to 25 and the
  box-list mockups. Slices 6a to 6e are proposed under slice 6.
- The decided sections are unchanged apart from pointers to the amendment.
- After an independent review of the amendment: every box names who holds its
  limit (provider, signed helper, cooperative); redeploying a service moved to
  "Cannot be fully undone"; the helper, not Looptender's main program, makes
  the checks before a token is used; no box acts for or continues refused,
  blocked or restricted work; the proposed AGENTS.md list is closed and names
  each box; a build merged while away is recommended to always wait and is
  asked on its own; what may follow a stop is also asked on its own; the
  decided default of 5 uses is kept, now over all boxes; questions grouped into
  20 to 25.
- After a second review: the pre-release box is cooperative; the signed
  helper's limit on the website, service and migration boxes holds only if no
  other login or token on the device can do the same thing, which set-up asks
  the person to confirm; after a stop, a failed health check may still put back
  a deploy already made (question 24); the AGENTS.md wording claims only what
  Looptender can check about refused work, and allows each box only in the
  slice that builds it.

2026-12-15, amendment decided:

- Questions 20 to 24 are decided as recommended, and question 25 as "box 9
  waits". Box 9 left the offered list; its worst case and the reasons stay under
  [Why box 9 waits](#why-box-9-waits).
- Section 11 applies where it differs from the 2026-12-14 text about Unleashed.
  The older lines that said Unleashed has only two steps, that both can be put
  back, or that installs wait at every level are corrected. The build left ready
  is the one install exception.
- Section 11.9 says that sentence A needs an exception before slice 6a.

2026-12-15, section 12: seven additions after the first night of use, agreed in
direction by the owner. Telegram becomes the primary away channel and BB push an
optional one. Questions 26 to 34 decided as recommended on 2026-12-15;
question 35 (what `/afk` from Telegram covers) added and decided the same day,
"as recommended by you". The saved phone scope is a fixed list of names, set
only at the device; a Telegram extend never shortens an absence.

2026-12-16, proposed:

- Section 12.11, a note on friendlier project names (not a decision), and
  section 12.12, an agent's note to the phone, with questions 36 to 40.

2026-12-16, decided:

- The owner answered questions 36 to 40 as recommended.
- Corrected after the decision, not decided by the owner: where the
  instruction goes. Section 12.12 now gives the exact sentence agents are
  told and places it in the instructions about the wake line, not in the line
  itself, which stays values only. The owner sees the sentence and its place
  before the first code slice.

2027-01-01, proposed:

- Section 13, the away state on every message. `away line` and the notice for a
  decision without an away id are built.

2027-01-01, approved:

- The owner approved the AGENTS.md sentence in 13.4. The opt-in Claude Code hook
  in 13.2 is built. Corrected: telling Looptender's own sends apart needs no new
  record.
