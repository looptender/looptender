# One goal for a project

Proposal for decision. Start with headless loops on one device. No part requires BB.

On the fictional project Orchard, the headless loop **Orchard · export** on
**cedar** finished the export fix. Every remaining roadmap item needed a
person's decision. Over nine hours the loop received 13 idle wakes. A
no-progress warning told the person what had stopped changing. The missing
question was **“What should Orchard work on next?”**

Give the person one place to answer, even if Orchard has three loops. Let
each loop keep its own assignment. Ask early when the recorded choices run
out, without declaring the project finished.

## Is the goal in the prompt?

Sometimes the only description of the work is the task in `prompt.md`.
Looptender resends that text on each ordinary wake. A recorded loop goal
lives separately in `state_dir/goal.json` and joins the prompt only with
`loop.prompt_goal`. When setup records a goal, it puts the task in private
`task.md` instead and the prompt tells the agent to read it. Think of the
prompt as the copy the agent gets. Changing that copy does not revise the
record.

## What exists today

- [Setup](../../cmd/looptender/init.go) offers `--with-goal`. The
  [short form](../../cmd/looptender/init_short.go) defaults it on and the
  interactive question suggests yes. [Setup's specification](../../cmd/looptender/init_goal.go)
  uses the loop name as title and the same task snapshot for both objective
  and acceptance references. The original input is imported once.
- [Goal commands](../../cmd/looptender/goal.go) support `goal create`,
  `revise`, `show` and [duplicates](../goal-duplicates.md). The last compares
  selected loops without following references. The [private record](../../internal/control/goal.go)
  has a stable ID, one owning loop, up to 128 dated revisions in 1 MiB,
  opaque references and one optional next action. Revision requires the
  expected ID and revision. [Completion](../goals.md) can bind to that
  pair. Recording a goal verifies no work.
- [Wake assembly](../../internal/supervise/supervise.go) calls
  [ComposeWakeOnChange](../../internal/prompt/prompt.go). With
  [prompt_goal](../configuration.md), automatic messages including nudges,
  re-prompts and handoff briefs can carry the latest specification.
  `prompt_goal_on_change` can shorten repeats in the same conversation while
  keeping the task and policy. With sharing enabled a missing or invalid
  required loop goal prevents sending. With it off, absence alone prompts
  no question. [Status](../../cmd/looptender/supervise.go) shows goal
  metadata when present. “No goal” on the [last prompt](../../cmd/looptender/prompt_status.go)
  describes what that message carried. A saved goal can still exist.
- There is already a **project** answer too. The unreleased
  [working agreement](../working-agreement.md) stores optional `goal` and
  `doneWhen` beside the preset in a person-confirmed `agreement.json`.
  [Init](../../cmd/looptender/init_agreement.go) can ask once for a registered
  Cortex project or accept `--agreement-preset` with `--goal` and
  `--done-when`. Skipping means “decide later”. This answer has no revision
  list or wake delivery. The [Studio new-coordinator design](studio-new-coordinator.md)
  proposes an optional goal and shows a known project's answer with Change.

Why easy to miss? The raw configuration defaults sharing off. Outside setup,
editing a loop goal means hand-writing a replacement JSON file of references
for each loop. Studio has no project goal editor. There is no displayed
default or reminder to supply direction. These are barriers to use. Source
alone cannot tell us how many people use goals.

## One history for the project

Extend the existing goal format and commands with a **project scope**.
Keep one private `<Cortex project>/goal.json` beside `agreement.json` and
`memory/`. Resolve the registered project as `project agreement show` does.
This keeps the record with the memory a person set aside across handoffs
without opening any memory notes, indexing goal text or writing a checkout.

Why another file? A loop record requires its owning loop. Sharing Orchard's
export record with its import loop fails that check. Electing export as the
permanent owner ties the project to a loop that can be archived. Copying a
revision to every loop would also change completion comparisons and reset
[idle spacing](../../internal/supervise/idlespacing.go), which already
includes the **loop** goal ID and revision. And a coordinator writing into
the agreement would invalidate the person's confirmation of permissions.

Reuse the private goal reader and writer's identity, ordered snapshots,
timestamps, expected-revision check and atomic replacement. Add a version
with a project binding in place of the owning loop and a project specification
in place of required file references. Keep the old decoder strict. Serialize
project writes under a project lock, recheck the binding and expected version,
and refuse links, unsafe paths and stale edits. Use mode 0600. Keep the
existing size and count bounds per history segment. Seal a full segment
privately before rotating, preserve revision numbers and refuse the write
on archival failure. Never silently drop a revision to make room for a revert.

Each bound loop reads the same project revision. A separate loop goal, when
present, still defines that loop's task and acceptance. A narrower task stays
narrow. The coordinator reconciles conflicts with the person and continues
only independent authorized work. The roadmap remains the ordered plan.
Next items can point to it. Cortex keeps reasons and decisions. Neither a
message nor a roadmap edit updates the goal automatically.

**One source during adoption.** Until a project history exists, display a
confirmed agreement answer as the current goal with its source and date.
On the first reviewed project write, preserve that answer as the first
snapshot before applying any edit. Check the agreement digest again under
the write lock. A changed or unreadable source needs review. Never substitute
a default for damage. Keep an adoption marker in private project state so a missing history
after adoption reads as unavailable. Once adopted, agreement views resolve the goal from
the project history and label old embedded answers historical. Keep the
confirmed agreement bytes intact. Future setup and agreement forms route
explicit goal edits through the same revision command. Preset changes alone
leave goals alone. Report partial saves separately. Detect a conflicting
legacy write and ask for reconciliation. Never import a loop task by guess.

## What the person sees

For Orchard, the private view could read

> **Goal · revision 7** — A reader can export a notebook and import it again.
>
> **Done when** — The round-trip test passes with an empty notebook and a full one.
>
> **Next, in order**
> 1. Verify empty notebooks — done
> 2. Choose how to handle duplicate names — waiting on you

Store a short goal (300 UTF-8 bytes) and optional done test (200 bytes, a
command if useful, never executed by Looptender). Allow up to 12 ordered
items of 160 bytes each with stable IDs and states `ready`, `waiting_person`
or `done`. Distinguish an unstarted list from an explicitly empty one.
Keep the author and UTC time of each goal, test and item, plus who last
changed each state or order and when. Unchanged fields keep their provenance.

With no stated outcome, show **Using default · Set a goal** and these exact
words in the private view and review. Keep the input empty.

> Follow the project's roadmap in order within your assigned work and
> existing permissions. Take one reviewed pull request at a time. If the
> next step needs a person, ask and continue any independent authorized
> work. If there is no plan or nothing left you can do, ask what comes next.

The default grants nothing. A bounded task takes precedence. No record is
written on skip. A loop without a registered project can preview the same
default locally. Saving a shared answer needs an explicit project binding.

## Who can change it?

A person can set, clear, reorder, correct or revert anything in the project
goal. The designated coordinator can append already authorized steps and
mark them done or waiting after checking the work. A tick on a list is no
completion declaration. Only on a person's explicit request may the
coordinator revise the outcome or done test. It may never change the
agreement, grant permission, silently replace the plan or treat another
loop's message as that request.

Every mutation creates a revision. Record the writer role, UTC time, source
surface, requesting person when applicable, and the requesting and writing
sessions by private opaque ID. For example, “Coordinator at your request
via session oak-4” is a claim. Require the bound coordinator session and a
request attribution for delegated goal changes. Refuse missing or stale
bindings, other loops and lanes. Looptender cannot tell whether the person
really asked. Session markers are cooperative and a local writer could
bypass them. Never inspect a transcript to check the claim.

Show **every revision** in Studio and `goal show --project DIR`, with
Previous and Revert in the private view. The next away digest lists each
new revision and writer with a local history reference, including changes
since reverted. Page long histories without skipping revisions. For every
edit the person did not type, including list changes, record a durable Studio
notice and notify through configured Telegram. Group delivery if needed,
retaining every revision number. Reconcile missing notices from history by
project ID and revision after restart. A person reverting copies the selected
snapshot into a new revision against the current head, preserving the
intervening history. Reverting to no stated goal restores the default.

## Commands, Studio and prompt delivery

- Keep `goal show -c CONFIG` and all existing loop operations intact. Add
  `looptender goal show --project DIR` for source, revision history and
  counts. Add `--private` for text, `--previous` for the preceding snapshot
  and `--preview` for the exact block to be sent. Accept `--slug` too.
- Use `goal set --project DIR` for guided input or private stdin,
  `goal next --project DIR` with `add|done|wait|ready|move|remove`, and
  `goal revert --project DIR --to N`. Preview edits against the current
  revision. Require its ID and number for unattended writes, or explicit
  create-only intent. Keep free text out of command arguments.
- Studio's local Project page shows the same editor, history and list.
  New coordinator uses the existing optional question once. Review shows
  the effective goal, source, affected loops and exact outgoing block.
  Require fresh review if the snapshot changed. Existing loops opt in
  individually. Show **Share project goal on ordinary wakes** in setup.
- Add a separate project summary to `status` and JSON with source
  (default, agreement, recorded or unavailable), revision, counts, sharing
  state and last included revision. Keep text and session IDs out of status,
  logs, run history, notices and outbound digests. A local history link lets
  the person compare text privately. Inclusion never proves a read.

Reuse the wake renderer after an ordinary headless wake has been chosen.
A reviewed project sharing flag works even without a loop goal. Keep
`prompt_goal` and its missing-record behaviour intact. Append the previewed
block to the normal task and loop context, even on a short loop-goal wake.
Quote each field as data, label the source and revision, include the goal,
test and first three unfinished items in order with states and a remaining
count. Bound the whole encoded block to 2,048 UTF-8 bytes. Omit whole items
to fit and count them. If the core cannot fit or the record is unavailable,
omit the block and show why locally. Preview and delivery use one renderer.
No prompt file rewrite, separate message, nudge, re-prompt, handoff or
notice-only delivery. A new revision waits for the next permitted wake.

## When to ask what comes next

Use a reporting step after the check. Inspect only list states and existing
structured idle evidence. Never infer completion from prose or elapsed time.

| Evidence | What to tell the person |
| --- | --- |
| An explicitly maintained list has no unfinished items | “Orchard has no next item. What should come next?” |
| Every unfinished item is waiting on a person | “Orchard is waiting on you. Review the next items.” |
| Three consecutive verified unchanged idle wakes on one loop, even with no list or a stale ready item | “Orchard · export on cedar has had three wakes with no visible change. Is there work left, or should you set a goal?” |

Show the list condition on save and notify at the next ordinary check of an
idle participating loop. Prefer that specific reason over the idle hint.
An untouched list alone says nothing. Count distinct finished idle wakes,
never checks spent waiting. Reuse the [idle facts](../configuration.md)
including tracked Git progress and the expected headless turn. With spacing
off use the same comparison behind idle-repeat reporting, adding verified
streak tracking for notices only. Missing facts, an error or a change break
the streak. Do not treat an active lane, a hold or an unavailable record as
evidence of exhaustion. Keep existing no-progress diagnostics separate.

Show one outstanding Studio question per project on the device. Send at
most one Telegram question per project per rolling 24 hours when configured,
once per episode across loops and restarts. Persist the episode and reserve
delivery before sending. An unknown outcome consumes that attempt. Clear
the list reason when ready work appears and the idle reason on observed
change. Acknowledge to silence the current episode. Include unresolved
questions in the away digest. This cap never hides revision notices.

In Orchard's case, without a list, the third verified repeat would raise
the question. The thirteenth would not repeat it. Idle spacing, any configured
idle hold, no-progress timeout and send caps still apply exactly as before.
No new conversation, dispatch, failover, resume or automatic completion.

## Proposed AGENTS.md sentence

Add this when implementing delivery, to distinguish project context from
the existing loop revision used in idle spacing.

> Looptender shares a project goal with an agent only as bounded, previewable prompt text, never treats it as permission, never reads transcript text and never uses the goal, its revision or its next items to decide a wake, send, control, route or hold.

## Small slices in order

1. Add project-scoped history and read-only CLI views. Test confirmed,
   absent, conflicting and damaged sources and isolation between two loops.
2. Add person edits, history, revert and agreement adoption. Test stale
   writes, interrupted saves, history rotation and unchanged permissions.
3. Add headless preview and opt-in wake delivery. Compare actual prompt
   bytes with preview and prove identical decisions and spacing with missing,
   corrupt, revised and oversized records.
4. Add Studio history, revision notices and digests. Test restart and paging.
5. Enable coordinator edits and list updates. Test attribution and revert.
6. Add the Studio editor and setup review. Test stale reviews and privacy.
7. Add exhaustion notices. Replay the 13 wakes, a waiting list, an untouched
   list, concurrent loops, missing evidence and a genuine progress reset.

Out of scope are roadmap parsing, transcript search, automatic planning,
permission changes, cross-device synchronization, changes to loop completion
or assignment rules, and creating or moving conversations.

## Owner decisions

- **G1. Where should the goal live?** Reuse goal history at project scope
  beside the agreement. Adopt the confirmed answer once and keep loop tasks.
- **G2. What should skipping mean?** Show the roadmap default above and
  leave the person's answer blank.
- **G3. Can I ask my coordinator to change it?** Yes. Allow requested edits
  with session attribution, visible history, a notice for every delegated
  change and one-step access to the previous text for revert. Allow routine
  list additions and state updates within authorized work.
- **G4. What should agents receive?** Offer reviewed sharing per loop, with
  up to 2 KiB on ordinary wakes only.
- **G5. When should I hear about a gap?** Ask on an exhausted or waiting
  list, or after three verified unchanged idle wakes. Cap Telegram questions
  at one per project per day and once per episode.

Reply **as recommended** to choose all five.
