# One goal for a project

**Decided on 2026-12-15.** The owner approved G1 through G6 and the two
follow-ups, G7a and G7b. G7b is approved in principle for after online
teams. Implementation is pending. Start with headless loops on one device.
No part requires BB.

On the fictional project Orchard, the headless loop **Orchard · export** on
**cedar** finished the export fix. Every remaining roadmap item needed a
person's decision. Over nine hours the loop received 13 idle wakes. A
no-progress warning told the person what had stopped changing. The missing
question was **“What should Orchard work on next?”**

Give the person one place to answer, even if Orchard has three loops. Let
each loop keep its own assignment. Ask early when the recorded choices run
out, without declaring the project finished.

## A project has a goal, a loop has a task, a lane has a brief

The project goal describes the outcome. The loop's task is its part of
that work. A **brief** is the text a coordinator gives a lane when it
starts it, including the assignment, limits and expected result. It serves
the project goal and never replaces it. For Orchard, the export loop might
give a lane the brief “Check that an empty notebook survives a round trip.”

Today [`lanes spawn --prompt-file`](../native-lanes.md) takes a prompt file
and saves the lane's prompt as private `prompt.md`. Studio's lane details
report file metadata. In the first slice that shows the text, let a person
read the saved brief in **Studio → Work → coordinator → lane → Brief** or
with `looptender lanes show -c CONFIG --brief ID`. Keep the text out of
ordinary listings. If the file is missing, say so. Never reconstruct it
from a transcript.

Add this [glossary](../glossary.md) entry with that slice. Keep existing
commands, configuration and code names, including loop `goal`, and the
[coordination guide's](../coordinating-lanes.md) use of “handoff brief”
for a transfer.

> **Brief** — The assignment a coordinator gives a lane when it starts it.
> It describes what the lane should do within the loop's task to advance
> the project goal.

## Is the goal in the prompt?

Sometimes the only description of the work is the task in `prompt.md`.
Looptender resends that text on each ordinary wake. A recorded loop goal
lives separately in `state_dir/goal.json` and joins the prompt only with
`loop.prompt_goal`. When setup records a goal, it puts the task in private
`task.md` instead and the prompt tells the agent to read it. From v0.6.0, for
a headless Claude Code agent, setup also [puts a task up to 32 KiB in the
prompt](../setup.md#optional-goal-during-setup). Think of the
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
- There is already a **project** answer too. From v0.6.0 the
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

Each bound loop starts from the same shared revision. Only the writing loop
can also see its own pending changes in a wake, as described below.

A separate loop goal still defines that loop's task and acceptance. A
narrower task stays narrow. The coordinator reconciles conflicts with the person and continues
only independent authorized work. The roadmap remains the ordered plan.
Next items can point to it. Cortex keeps reasons and decisions. Neither a
message nor a roadmap edit updates the goal automatically.

**One source during adoption.** Until a project history exists, display a
confirmed agreement answer as the current goal with its source and date.
On the first project write, preserve that confirmed answer as the first
shared snapshot before applying any edit. Without one, use the default
as the base of a first proposal. Check the agreement digest again under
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

With no stated outcome, show **Using default · Set a goal** wherever the
goal is shown. Keep the input empty. Ship this fixed text with Looptender
and send it exactly as previewed on ordinary wakes only to loops with
project goal sharing on.

> Follow your loop's task and the project's working agreement. Within those
> limits, take the next available item on the project's roadmap in order.
> Ask the person when the next item needs them or nothing is left to do.
> Continue any independent work already authorized.

The default grants nothing and never overrides the loop's prompt or the
agreement's push and merge answers. Skip writes no answer. A loop without
a registered project can preview the default locally. Saving a shared
answer needs an explicit project binding.

## Who can change it?

A person can set, clear, reorder, correct or revert anything. Any loop
explicitly bound to the registered project may propose changes. A coordinator
is one such loop for this purpose. Its role gives it no extra rights. Check
the loop's configuration, registered project binding and current session
identity at write time and again before including its proposal in a wake.
Reject missing, ambiguous or stale bindings and lane callers. A new session
does not inherit another session's pending text.

Any bound loop may propose an outcome or done test only when a person asks.
It may append already authorized steps and mark them done or waiting after
checking the work. These are proposals too. Checking off an item never
declares completion. An agent cannot change the working agreement, grant
permission or treat a message from another loop as a person's request.

Every mutation creates a revision. Record the writer role, UTC time, source
surface, requesting person when applicable, and the requesting and writing
sessions by private opaque ID. For example, “Coordinator at your request
via session oak-4” is a claim. Require request attribution for delegated
goal changes. Looptender cannot tell whether the person really asked.
Session markers are cooperative and a local writer could bypass them.
Never inspect a transcript to check the claim.

**One history, two views.** Record each agent revision as pending against
the shared revision and its own previous proposal, if any. Build its snapshot
only from those sources. It applies immediately to the writing loop's own
view, ready for its next permitted shared-goal wake. All other loops keep
the shared snapshot, including its default if unset. Even list counts and
exhaustion notices shared across loops use only the shared snapshot.

Only a person's direct edit or explicit acknowledgement changes the shared
revision. Review the entire proposed snapshot, its difference from the shared
one and affected loops in local Studio or with `goal show --project DIR
--private` and `goal accept --project DIR --revision N`. Require a person's
session as for agreement edits. Bind confirmation to the project, exact
proposal digest and shared revision under lock. Record acceptance as a new
shared revision with the person's identity and time. Keep original authors
on every field. A changed base invalidates pending copies and requires fresh review.
Rejecting or superseding a proposal removes it from future wakes and keeps
its history. Never fold pending fields silently into an edit or revert.

The alternative, immediate labelled delivery to every loop, would let an
agent put free text into another loop's prompt. Labels alone cannot meet
the [fixed pointer rule](../../AGENTS.md#engineering) for loop messages.
Acknowledging the exact text makes it a person's deliberate project edit.
No loop message permission or delivery mechanism changes.

Show **every revision** in Studio and `goal show --project DIR`, with
Previous and Revert in the private view. The next local away digest lists
each new revision, writer and review state with a local history reference,
including changes since reverted. Page long histories without skipping any.
For every delegated change, including a list edit, record a durable Studio
notice. Reconcile missing notices by project ID and revision after restart.
A person reverting copies the selected reviewed snapshot into a new shared
revision against the current head, preserving intervening history. Reverting
to no stated goal restores the default.

## Telegram and phone access

Use the [away notice privacy rules](../telegram.md) for all goal notices
and outbound digests. Configured Telegram receives only fixed text and
counts, for example “2 goal revisions await review. Open Studio.” or
“1 project needs a next step. Open Studio.” Group revision notices without
losing any local entries. Send no project, loop or device name, identifier,
session, history link or goal text. Reviewing, acknowledging or reverting a
delegated change requires Studio or the CLI for now.

Asking about or changing a goal from Telegram would require opt-in chat
steering (TG5). It is unbuilt and the [Studio remote access design](own-interface.md#remote-access)
supersedes it. Revisit that decision explicitly before building phone edits.
As with `/afk`, the paired user in the paired chat would count as the
person within a locally approved scope. The bot channel lacks end-to-end
encryption. Text typed on the phone could become prompt content for every
opted-in loop. Today's notice rules prevent showing the proposed text or
the previous version for confirmation or revert. Keep those actions local
until a separately approved chat design can show exactly what would change.

## Commands, Studio and prompt delivery

- Keep `goal show -c CONFIG` and all existing loop operations intact. Add
  `looptender goal show --project DIR` for source, revision history and
  counts. Add `--private` for text, `--previous` for the preceding snapshot
  and `--preview -c CONFIG` for a particular loop's block. Accept `--slug`
  too. Reserve private history and cross-loop previews for a person.
  Agent callers cannot request another session's pending text.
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
  state, pending review and last included revision. Keep text and session IDs out of status,
  logs, run history, notices and outbound digests. A local history link lets
  the person compare text privately. Inclusion never proves a read.

Reuse the wake renderer after an ordinary headless wake has been chosen.
A reviewed project sharing flag works even without a loop goal. Keep
`prompt_goal` and its missing-record behaviour intact. Append the previewed
block to the normal task and loop context, even on a short loop-goal wake.
Label every delivered field with its writer role, including each item and
state, and distinguish a pending proposal from a shared answer. Quote text
as data. Include source, revision, goal, test and first three unfinished
items in order with states and remaining count. Bound the encoded block to
2,048 UTF-8 bytes. Omit whole items to fit and count them. If the core cannot
fit or the record is unavailable, omit the block and show why locally.
Preview and delivery use one renderer. No prompt file rewrite, separate
message, nudge, re-prompt, handoff or notice-only delivery.

Budget up to 2 KiB extra on **every ordinary wake** by default. Offer a
separate on-change option like `prompt_goal_on_change`. After a full copy
to the same target and conversation, send only “Project goal unchanged”
with its source and revision while the exact rendered block matches.
Refresh in full on a changed default, approval, proposal, target or session,
or uncertain delivery. Preview both forms. Never reuse the loop goal's
copy record for this comparison.

A project edit never brings a wake forward. It stays out of idle facts.
[Setup spacing](../../cmd/looptender/init_idle_spacing.go) can mean a wait
of 50 minutes, longer under other gates and indefinitely while held.

## When to ask what comes next

Use a reporting step after the check. Inspect only list states and existing
structured idle evidence. Never infer completion from prose or elapsed time.

| Evidence | Local Studio question |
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
the streak. A loop without tracked repositories or with unknown turn facts
never qualifies for the idle question. Its empty-list and all-waiting
notices still apply. Do not treat an active lane, a hold or an unavailable record as
evidence of exhaustion. Keep existing no-progress diagnostics separate.

Show one outstanding Studio question per project on the device. Send at
most one Telegram question per project per rolling 24 hours when configured,
once per episode across loops and restarts. Persist the episode and reserve
delivery before sending. An unknown outcome consumes that attempt. Clear
the list reason when ready work appears and the idle reason on observed
change. A person can silence this episode with **Dismiss question** in
local Studio or `goal dismiss --project DIR` in the CLI. Dismissal accepts
no revision. Include unresolved questions in the local away digest. This
cap never hides revision notices.

In Orchard's case, without a list, the third verified repeat would raise
the question. The thirteenth would not repeat it. Idle spacing, any configured
idle hold, no-progress timeout and send caps still apply exactly as before.
No new conversation, dispatch, failover, resume or automatic completion.

## Approved AGENTS.md wording

Add with slice 3.

> Looptender shares a project goal with an opted-in loop only as bounded, previewable text in an ordinary wake. It never treats it as permission, reads transcript text or uses the project goal, its revision or its next items to decide a wake, send, control, route or hold. Notices based on next-item states and unchanged idle wakes are reporting only.

Append with slice 5.

> An agent's proposed project goal or next items may appear only in its own loop's wakes until a person reviews and acknowledges the exact revision for sharing. Every delivered field keeps its writer label. This grants no permission to send messages between loops.

## Small slices in order

1. Add project-scoped history and read-only CLI views. Test confirmed,
   absent, conflicting and damaged sources and isolation between two loops.
2. Add person edits, history, revert and agreement adoption. Test stale
   writes, interrupted saves, history rotation and unchanged permissions.
3. Add headless preview and opt-in wake delivery. Compare actual prompt
   bytes with preview and prove identical decisions and spacing with missing,
   corrupt, revised and oversized records.
4. Add Studio history, revision notices and digests. Test restart and paging.
5. Enable coordinator edits and list updates. Test attribution, revert,
   stale reviews and isolation of two loops before and after acceptance.
6. Add the Studio editor and setup review. Test stale reviews and privacy.
7. Add exhaustion notices. Replay the 13 wakes, a waiting list, an untouched
   list, concurrent loops, missing evidence and a genuine progress reset.
   Check that Telegram receives only fixed text and counts.

Out of scope are roadmap parsing, transcript search, automatic planning,
permission changes, cross-device synchronization, changes to loop completion
or assignment rules, and creating or moving conversations.

## Owner decisions on 2026-12-15

- **G1. Storage.** Keep one project goal history beside the working
  agreement. Adopt its confirmed goal once. Each loop keeps its own task.
- **G2. Default.** When a person skips the goal, show the fixed roadmap
  guidance and send it exactly as previewed to opted-in loops. The loop's
  task and working agreement still take precedence.
- **G3. Requested edits.** Any bound loop can propose a new outcome or done
  test at a person's request. Looptender cannot verify the request. The
  writing session can see its own proposal, labelled pending, on its next
  eligible wake before anyone reviews it. Only a person's edit or acceptance
  shares it with other loops. Keep writer labels, session attribution,
  notices, history and revert.
- **G4. Delivery.** Let each loop opt in to up to 2 KiB of project text on
  each ordinary wake, with an optional short form for unchanged copies.
  An edit never brings a wake forward or lifts a hold.
- **G5. Work running out.** Ask when a maintained list runs out or all
  remaining items need a person, or after three verified unchanged idle
  wakes. Without tracked repositories or known turn facts only the list
  signals apply. Limit Telegram questions to one per project per rolling
  24 hours and once per episode.
- **G6. Telegram.** Send anonymous counts only. Keep review and revert in
  Studio and the CLI. Asking about or changing a goal by phone would
  require a separate decision to revisit Telegram chat.

## Follow-up, not part of G1 to G6

**G7a. One project can cover several repositories.** Use this by default
for one person on one device with one agreement and one audience for
memory. Build it in a separate slice after the goal slices.

**G7b. Linked groups are approved in principle.** Defer groups until
online Studio supports teams, multiple people and devices. Each member's
owner must accept every shared revision before its loops receive it.
The [online Studio design](accounts-and-online-studio.md) leaves teams out
of its first scope. The Parcel example below depends on that future work.

### Why siblings look unrelated today

[awayProjectOf](../../cmd/looptender/away.go) takes the first progress
repository, cleans its folder name for display and hashes the canonical
path for scope. Two sibling repositories get different keys. Without a
usable first path there is no derived project. The [Cortex registry](../../cmd/looptender/cortex.go)
maps one canonical repository path to a unique slug and memory directory.
[Setup](../../cmd/looptender/init_memory_dir.go) can match across all tracked
repositories but cannot choose between distinct matching slugs. The
[working agreement](../../cmd/looptender/project_agreement.go) resolves a
registered path or slug to that project's folder. Its optional goal lives
there today. G1 would bind the shared goal history to the same project.

### Two ways to organize the work

| | One project with several repositories | A group of separate projects |
| --- | --- | --- |
| Example | **Orchard** has an app, interface, private export service and website. One person wants readers to export a notebook from the app and follow the instructions on the site. All four loops may read the same project notes. | **Parcel** links six service projects. The Orders team owns checkout, pricing and billing. The Delivery team owns dispatch, tracking and returns. Both need one parcel ID across the six services. Billing notes must stay with billing, and the teams have different release rules. |
| Setup | A person chooses Orchard as the display name and lists four canonical repository paths on one Cortex project record. Review the loops gaining access, one memory folder, goal and agreement before confirming. | A person creates Parcel and invites six registered projects by stable ID. Each project's owner confirms membership, the shared audience and the text its loops may receive. Each keeps its own memory, goal and working agreement. |
| Ordinary wake | The website loop keeps its documentation task. Its memory pointer names Orchard's folder. With sharing on, it receives Orchard's reviewed export goal. It gets no extra access to the private service checkout. | The tracking loop keeps its task, tracking memory pointer and opted-in tracking goal. After its owner accepts the revision, each member’s opted-in loops also receive the group goal and shared decisions, such as “Preserve the parcel ID on returns”, to read alongside local instructions. No billing notes, other member goals or sibling memory pointers travel with them. |
| Who writes | A person edits Orchard's shared goal or accepts a bound loop's proposal under G3. Ordinary memory notes stay outside the wake text. | The person responsible for Parcel writes or accepts the exact group goal and decisions. Member loops can propose changes. Only the writing session can see its pending text in a wake. A group decision cannot change a member's agreement. |
| Away and Studio | A new Orchard away scope covers all four repositories. Studio shows one project, with its loops grouped by repository. | A tracking away scope stays local. A Parcel view lists all six members, with away scope limited to the projects each person controls. Studio shows the shared goal, decisions and permitted status counts across members. Opening private details requires access to that member. |

Orchard benefits from one record because a change to the export format
affects all four repositories and everyone can read the same notes. Parcel
needs agreement on the identifier alone. Combining its records would expose
billing notes and leave two teams trying to use one release agreement.

### G7a conversion on one device

Allow each repository in only one project. Resolve each tracked path
through the registry. Paths in the same project
resolve once, regardless of order. Keep existing folder-derived names as
aliases for that project and retain the old fallback for unregistered
repositories. If an alias is ambiguous, ask for the registered slug. If
paths cross projects or conflict with an existing binding, require a person
to resolve the binding before sharing. Preserve existing opt-outs. Preview
which repositories an old alias covers when setting a new away scope.
Never merge memory folders automatically.

**Saved scope keeps its original meaning.** Save the exact repositories
or loops each scope resolves to. Keep every recorded absence, active or
past, bound to that set. Preserve the same boundary for a saved phone
scope and any project named in an Unleashed box. Never reinterpret a saved
alias as permission for more repositories. If the original set cannot be
verified, refuse reuse until the person reviews and saves it at the device.
For example, a phone scope saved for `project:orchard-app` covers only the
app. If that name now resolves to all four repositories, refuse Telegram
`/afk` with “save the phone scope again at the device”. Compare the full
set on every use, including removals and substitutions.

**Registry format decision.** Version 1 checks each entry's single
`repoPath` against its key and requires unique slugs. Use registry schema
version 2 with one stable project ID and a list of canonical paths per
project. Save a private version 1 backup before atomic conversion.

The version 1 loader returns an empty registry alongside the unsupported
version error. A writer ignoring that error could overwrite version 2.
Before shipping conversion, test every supported older build against a
private version 2 fixture. Exercise every registry writer, including new
registration and updates through `cortex init` and `cortex link`. Require
each to refuse the write. Also exercise loop `init` binding and Cortex
claims. A read failure can skip automatic binding. Verify after each case
that no path recreated the registry and its bytes are unchanged. Block
conversion if an older writer can replace it.

Before downgrading, stop registry writes and restore the matching backup
only if nothing changed since conversion. Otherwise reconcile later edits and explicitly map each
project back to one repository first. Never silently discard paths or
reassign memory on rollback.

Test before and after conversion for each affected loop. Check Cortex
memory binding, project goal and sharing, working agreement lookup,
`registry current` including ambiguous matches, Cortex claims, Studio and
status grouping, away `loop:` and `project:` matching, recorded absences,
saved phone scopes and Unleashed boxes. Preserve G5's per-project question
cap across combined histories using the latest attempt. Verify that
conversion alone leaves idle spacing unchanged.

### G7b sharing after teams are available

Allow at most one group per project.
Refuse a second membership, even through an alias. A shared decision that
conflicts with a member decision goes back to the people responsible.
The agent follows the member's restrictions and continues independent
authorized work. Looptender never compares the meaning of the texts.

Keep group content in its own record. The group owner writes or accepts
each revision for its intended audience. At joining and after **every**
change to the group goal or a shared decision, each member project's owner
must accept the exact revision for that member's loops. Bind acceptance to
the content digest, project and membership list. Adding a member requires
fresh review by all members before sharing with the expanded audience.
Recheck those bindings before delivery. Withhold unaccepted group content
without delaying the member's wake. Removal ends future group delivery.
Use the same preview and 2 KiB total project context limit, with the
member and group sections labelled separately. Require both sections
to fit at review without dropping a shared decision or member restriction.
Delivery cannot prove that an agent read it.
If Orchard's website loop must not read service notes, choose separate
projects with isolated memory access before linking them. Group membership
cannot isolate files already readable by the same local account. Carrying
private memory between separate projects is later work.
