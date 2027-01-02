# Ask prepares simple tasks

Status: **accepted on 2027-01-02; nothing here is built.** The owner accepted sentence A in variant A1, left the Start at login rule as it is (B1), and took the recommendation in each of the six design choices: 1a with 1b for resume, 2a, 3a, 4a, 5a and 6a. Sentence A is added to `AGENTS.md` by pull request #1819; it permits what later pull requests build and adds no behaviour by itself. This page extends the [Ask design](ask.md) that was decided on 2026-12-07. The choices are in [what the owner decided](#what-the-owner-decided). Everything here was read in the source and documents of both repositories (core `141873cee`, Studio's `main` on 2027-01-02); nothing was tried in a running Studio.

The aim: a person types a plain sentence in Studio's Ask panel, such as "pause Example Notes" or "put Opus before Codex on my coordinators", and gets a card in the panel that says exactly what will change, with one **Confirm** and one **Cancel**. Ask still changes nothing. The person's click does, through the same review every Studio button uses.

## What is there today

Ask already prepares some changes. What it lacks is range and feel.

| Part | Today |
| --- | --- |
| The turn | One headless session with Ask's nine read-only tools and nothing else. It has no session value and cannot call a `prepare` or `confirm` path. |
| The request | The answer is one JSON object. It may carry one `prepare` object or one `setup` object, never both. |
| The closed list | `internal/ask/proposal.go` decodes `prepare` strictly (an unknown field drops it) and accepts: a loop's `pause`, `stop`, `resume`, `follow_standard`, `own`; an account's `set_account_reserve` and `set_default_route_order`. Each is checked against the live snapshot: the loop exists, is not archived, and lists the action in `can` or `routeCan`. |
| Fallbacks | `setup` carries only the person's own words. The core finds the coordinators and the models, asks one question when a name is unclear, and shows ticks for several coordinators. It covers a whole new list and one change to a list: add first, add last, put before another step (which also moves a step), remove; lanes go along, stay or get their own model; going back after a reset. |
| The card | The core writes the card's title, paths and bodies. Model text is never a payload. Studio checks the paths against two patterns before it shows a card. |
| The review | **Review & confirm** on the card opens Studio's review dialog, which calls the existing `prepare` from the person's session and shows the core's own lines. **Confirm** there calls `confirm`. Fallbacks open the fallbacks review the same way. |
| Binding | The review's form value is single use, expires after two minutes, and is bound to the session, the action, the target and the record the core read. A record that changed in between answers `review_again` and changes nothing. |
| Who is refused | Ask answers a person's local Studio session only. A Studio opened by a BB thread or a supervised session, a read-only Studio, Studio pages served from a folder and remote Studio get no Ask. On Windows an answer never carries a request. Each `prepare` and `confirm` keeps its own refusals on top. |

So the question that started this, "can you reorder a route's models", is already covered: it is the fallbacks form with "put before". What the person met was an answer that opened with what Ask cannot do, a button that leaves the panel for a dialog, and a short list of other things Ask can prepare.

Three gaps were found while reading:

- The Ask design says a confirm that Ask prepared is recorded with the origin `studio-ask`. No such origin is written today.
- A card's "Confirmed" mark lives only in the page. After a reload the card offers the review again. The core then answers from the current records, so nothing is repeated wrongly, but the card does not say what happened.
- A change to lanes alone ("lanes stay where they are") cannot be asked for without naming a model: the form is left out and Ask asks which models.

## Inventory: what a person can change in Studio

One row per change. "Ask today" is what the closed list accepts now. "Rules" says whether `AGENTS.md` as written lets Ask prepare it: **silent** means `AGENTS.md` says nothing against it and the only limit is the Ask design's own list, which the owner decided; **needs words** means a sentence in `AGENTS.md` names who may make that change and does not name a review Ask prepared.

### Loops

| Change | Review step today | Ask today | Request Ask would emit | The card shows | Refused | Rules |
| --- | --- | --- | --- | --- | --- | --- |
| Pause one loop | `loops/<key>/prepare`, `confirm` | yes | `pause` with the loop | state now, then paused; what a pause withholds | nobody for the change; Ask itself is a person's session only | silent |
| Pause every loop | `loops/all/prepare` | no: the Ask design says no batches | `pause`, all | each loop that pauses, and each left out with the reason | as above | silent; design choice 2 |
| Pause several named loops | none: no review takes a list of loops | no | `pause` with names | one row per loop | as above | silent; needs a core review for a list |
| Stop one loop | `loops/<key>/prepare` | yes | `stop` with the loop | what a stop does to the running turn, lanes kept or stopped | as above | silent |
| Resume | `loops/<key>/prepare` | yes | `resume` with the loop | the core's resume review | agent sessions, a Studio an agent opened, the loop's own conversation | silent; stays as decided, not widened |
| Treat an error as a limit | `resume` with `asLimit` | no | none | none | as resume | excluded: it is a person's own answer |
| Archive, unarchive | `loops/<key>/prepare` | no, and a test drops it | `archive` with the loop | the loop and what archiving hides | non-person, controls-only, remote | silent; second set |
| Follow the default list, or own list | `loops/<key>/prepare` | yes | `follow_standard`, `own` | the list before and after | non-person, controls-only, remote | silent |
| Move to another route now | `move`, `move_to` | no | none | none | non-person, remote | excluded: it may create a conversation |
| Renew a person's moves | `renew_person_moves` | no | none | none | non-person | excluded: renews a cap |
| Open a loop's session, pause for it, hand back | `open_session`, `open_pause`, `open_hand_back` | no | none | none | non-person | excluded: lets a person type into a session; hand back lifts a pause |
| Names and placement | coordinator names, sidebar section | no | none | none | a person ticks each one | excluded: the rules ask for a tick per thread |

### Fallbacks and routes

| Change | Review step today | Ask today | Request Ask would emit | The card shows | Refused | Rules |
| --- | --- | --- | --- | --- | --- | --- |
| Reorder, add or remove steps, one or several coordinators | `limits/prepare`, `confirm` | yes, the `setup` form | the person's words | each coordinator's list before and after, ticks | non-person, read-only, remote, BB thread, supervised session | silent |
| The default list | `limits/prepare` with `default` | yes | the person's words | the list and who follows it | as above | silent |
| Lanes go along or stay | a step's `lanes` in `limits/prepare` | only together with a model | `lanes` alone, `same` or `keep` | each step's lane sentence before and after | as above | silent |
| Lanes on another provider | `lanes: new-provider`, set per step | no | none | none | agent sessions | excluded: it can start a new session on another account |
| A step's permission, network, folders, account | the fallbacks editor | never taken from an answer | none | none | as above | excluded: may loosen permissions or choose an account |
| Moving before the limit (`switchAt`) | the fallbacks editor, `routes/prepare` | no | none | none | as above | second set: it changes when usage is spent |
| Turn a step off or on | `routes/prepare` `off`, `on` | no | `step_off`, `step_on` with the person's words | the list before and after | as above | silent |
| Check the steps now | `limits/check/prepare` | no | none | none | as above | excluded: it sends real requests |
| Add a route | `routes/prepare` `add` | no | none | none | as above | second set: it names an account |
| Send allowance | `routes/prepare` `set_send_allowance` | no, and the Ask design lists it as never | `send_allowance` lower only | the allowance before and after, sends used | as above | silent; design choice 4 |
| Renew the send allowance | Studio | no | none | none | a person only | excluded: renews a cap |
| Timing switch and reserve | `routes/prepare` `timing_off`, `timing_on`, `set_timing_reserve` | no | none | none | as above | second set |

### Accounts

| Change | Review step today | Ask today | Request Ask would emit | The card shows | Refused | Rules |
| --- | --- | --- | --- | --- | --- | --- |
| Personal reserve | `accounts/prepare` | yes | `set_account_reserve` | the reserve before and after | lowering is person-only | silent |
| Link the Accounts order to the default list | `accounts/prepare` | yes | `set_default_route_order` | the order that would be written | non-person | silent |
| Account order | `accounts/prepare` `set_account_order` | no, and a test drops it | none | none | non-person | second set |
| Connect, sign in again, remove, default login, subscription switching, router set, clear or narrow a hold, check sign-in, read usage, use the current program, review a selection, usage updates | `accounts/prepare` and the one-click paths | no | none | none | non-person, remote | excluded: accounts, logins and holds |

### Caps, lanes and starts

| Change | Review step today | Ask today | Request Ask would emit | The card shows | Refused | Rules |
| --- | --- | --- | --- | --- | --- | --- |
| Lane caps, turning lanes on | `lanes enable` | no, and the Ask design lists it as never | none | none | a person | excluded: raises a cap and grants folders |
| Start a coordinator or a lane | Work's New forms | no | none | none | agent sessions | excluded: creates a conversation |
| Checkpoint and handoff, lane actions, replies | Work | no | none | none | per action | excluded: answers or steers a conversation |
| Approvals and grants | `approvals/prepare` | no | none | none | non-person; presence for grants | excluded: answers an approval |
| Lane cleanup | Work | no | none | none | a person approves | excluded: deletes worktrees |

### Schedules, away, settings, memory

| Change | Review step today | Ask today | Request Ask would emit | The card shows | Refused | Rules |
| --- | --- | --- | --- | --- | --- | --- |
| Disable a schedule | `schedules/prepare` | no | `schedule_disable` with its name | the schedule, its next run, that none runs after | non-person, controls-only, remote | silent; design choice 5 |
| Enable, add or run a schedule | `schedules/prepare`, `add/prepare` | no | none | none | as above | excluded: each occurrence starts a session |
| End away ("I'm back") | `away/prepare` `end` | no | `away_end` | the absence that ends | nobody: ending lowers | silent; design choice 5 |
| Start away, raise its level | `away/prepare` `start` | no | none | none | agent sessions; presence in some cases | excluded: hands over decisions |
| Start at login, off | `settings/prepare` | no | `start_at_login` off | the setting before and after | read-only and remote Studio | silent: the rules let anyone turn it off; design choice 5 |
| Start at login, on | `settings/prepare` | no | `start_at_login` on | as above | agent sessions, a Studio an agent opened | **needs words**: the rule lists where a person may turn it on |
| Notice kinds, browser notices, quiet | `settings/prepare` | no: the Ask design lists settings as never | `notices` with the kind | the switch before and after | non-person, controls-only, remote | silent; second set |
| Identifiers switch, Work order and hiding | in the page, no review | no | an `open` pointer at most | nothing changes | none | silent |
| Ask's own routes, caps and history | `ask/settings` | never | none | none | Ask and agents | excluded: Ask does not change itself |
| Memory records, shared rules, decisions, skills, imports | Memory and Skills pages, terminal | never | none | none | per page | excluded: text an agent later reads as rules |
| Installs, services, builds, a move between devices, the signing key, Telegram pairing, the goal folder | terminal or their own reviews | never | none | none | a person | excluded: reach and authority |

## The first set

Chosen for low risk and frequent use. Each one lowers, reorders or withholds; none adds reach.

| # | Task | State | What is new |
| --- | --- | --- | --- |
| 1 | Reorder, add or remove fallback steps for one or several coordinators, or the default list | built | the card is the review, in the panel |
| 2 | Lanes go along or stay, without naming a model | partly built | a `lanes`-only change of the fallbacks form; `same` and `keep` only |
| 3 | Turn a fallback step off or on | not built | the same form, two more changes |
| 4 | Pause one loop | built | the card is the review |
| 5 | Pause several loops or all of them | core has `all` | lifts "no batches" for pause; a list of named loops needs a core review for a list |
| 6 | Stop one loop | built | the card is the review, with the lanes choice the review offers |
| 7 | Follow the default list, or take an own list | built | the card is the review |
| 8 | Raise or lower an account's personal reserve | built | the card is the review |
| 9 | Lower a loop's send allowance | not built | lower only; a raise from Ask is dropped |
| 10 | End away | not built | a new kind |
| 11 | Disable a schedule | not built | a new kind |
| 12 | Turn Start at login off | not built | a new kind |
| 13 | Open the right page with the fix preselected | not built | a pointer that changes nothing |

Resume stays as it is: one loop, the full review dialog, every refusal it has. It does not get the one-click card and is not widened.

### Excluded by default

Each class gets a test that a request of that class is dropped before the answer is stored.

| Class | Examples | Why |
| --- | --- | --- |
| Creates a conversation | start a coordinator or a lane, enable, add or run a schedule, move a loop now, lanes on another provider, check the steps now | Every conversation case in `AGENTS.md` is started by a person's own deliberate act on its own review. A sentence in a chat is too easy to steer. |
| Loosens a permission | a step's permission, network or folders, a working agreement, a permission mode | A loosened permission needs the presence check where the rules ask for it, and a person should read the exact rules, not a summary. |
| Raises a cap or an effort | send allowance up, lane caps, new-thread caps, an effort above the owner's ceiling | Caps exist to stop runaway work. Ask lowers them or leaves them. |
| Resumes or renews | treat an error as a limit, renew the send allowance, renew a person's moves, hand a session back | Each restarts sending. Resume of one loop stays as decided, unchanged. |
| Accounts, logins and holds | connect, sign in again, remove, default login, subscription switching, clear a hold | A refusal or restriction holds for a person, and Looptender never signs in by itself. |
| Answers a prompt or an approval | permission prompts, handoff approvals, grants, lane approve, deny and reply, a person's reply to a loop | These are the person's own words or decisions. Ask must not word them. |
| Starts or raises away | start, a higher level, extras | It hands decisions to agents. |
| Changes Ask | its routes, caps, history | Ask does not set its own limits. |
| Writes what agents read as rules | memory records, shared rules, decisions, skills, the starter rules | A steered answer must not become a rule. |
| Reach and authority | installs, services, builds, transfers, the signing key, Telegram pairing, the goal folder, lane cleanup | Each has its own person-only step in `AGENTS.md`. |

## How it feels

> **Person:** pause example notes
>
> **Ask:** Example Notes is working. This pauses it.
>
> | Pause Example Notes | |
> | --- | --- |
> | Now | Working · last wake 09:12 |
> | After | Paused. No wake is sent until you resume. The running turn finishes. |
> | | **Pause** · Cancel |

- **One or two lines, then the card.** The answer says what Ask understood. It does not open with what Ask cannot do.
- **The card is the core's review.** Every word on it is the core's: the title, the before and after, the caveats. The model's text is above it, never in it.
- **Before and after.** Each row names one thing that changes, what it is now and what it becomes. A row that does not change says so.
- **One Confirm, one Cancel.** The button carries the review's own word ("Pause", "Save", "Stop"). Cancel drops the review and the card says "Not changed".
- **Nothing without the click.** Showing the card changes nothing. Closing the panel, reloading or asking another question changes nothing.
- **Ambiguous names ask once.** "Pause notes" with Example Notes and Example Notes Archive gets one question with the real choices as buttons. A choice is sent as the next question. If that is still unclear, Ask says where to do it and shows no card. Nothing is guessed: a name that matches no loop is not matched to the nearest one.
- **Several loops in one card.** One row per loop, each with a tick, as the fallbacks form has. Loops that cannot take the change are listed unticked with the reason. One Confirm saves the ticked ones, and the result names each loop's outcome.
- **A card that went stale says so.** After two minutes, or when a record changed, the card says "This changed since it was shown" and offers **Show again**, which asks the core for a fresh review. It never confirms the old one.
- **What Ask will not prepare** gets one sentence and a link that opens the page where a person does it, with the loop or the section already chosen.

An example with several loops:

> **Person:** put opus 5.6 before codex on my coordinators
>
> **Ask:** Two coordinators change. Example Docs already has this order.
>
> | Opus 5.6 before Codex | Before | After |
> | --- | --- | --- |
> | ☑ Example API | Codex 6.3 Astra, Opus 5.6 | Opus 5.6, Codex 6.3 Astra |
> | ☑ Example Notes | Codex 6.3 Astra, Opus 5.6 | Opus 5.6, Codex 6.3 Astra |
> | ☐ Example Docs | Opus 5.6, Codex 6.3 Astra | already this order |
> | | **Save** · Cancel | |

## How a request becomes a change

```text
person's sentence
  -> Ask turn (read-only tools; output is one JSON object)
  -> core: strict decode, closed list, checked against the records read now
  -> Studio page: path and shape check
  -> page calls prepare with the person's session value
  -> core's review (single use, two minutes, bound to what it read)
  -> person clicks Confirm
  -> core: confirm, every check again, or "review again"
```

### The model's output is only a request

- **A closed list.** The request names one task from a list in the core, with a fixed set of fields for that task. The decode is strict: an unknown task, an unknown field, a list where one value belongs, or trailing text drops the whole request, and the answer is shown without a card.
- **No free-form action.** There is no field for a path, a command, a body or a sentence to show on the card. The core builds the `prepare` body from the checked fields.
- **Names are the person's words.** For a loop, a model, an effort or a schedule, the model copies what the person typed. The core matches it against the records, as the fallbacks form does today. A value that appears only in a tool result, a loop's title or a memory record cannot name a target the person did not type.
- **Direction is checked in the core.** "Lower only" is a comparison the core makes against the saved value. A request that would raise is dropped, whatever the model said.
- **Never from a tool result.** The turn is told that tool results are data. The core does not rely on that: a steered request still has to be on the list, match the person's words, and be confirmed by the person on a card in the core's words.
- **One request per answer.** Several loops are one request with a list, not several requests.

### What a card is bound to

A card is the core's review, so it is bound the way every Studio review is:

| Bound to | How |
| --- | --- |
| The session | The review's form value works only in the Studio session that asked for it. |
| The request | The action, the target and every value. A `confirm` with another body answers `review_again`. |
| What was shown | The core keeps a digest or a revision of each record it read for the review: a loop's control record, a fallbacks list's revision, `notify-settings.json`, a schedule's definition, the saved reserve. `confirm` reads them again under the record's lock. Any difference answers `review_again` and changes nothing. |
| Time | Two minutes, single use. |

For several loops the binding is per loop and the save is all or nothing, as the fallbacks review is today: one coordinator that changed since the review stops the whole save with `changed`.

A review that Ask prepared also carries the origin `studio-ask` into the record the change writes, with the exchange's id, so the history shows which path started it. The Ask design asked for this and it is not written today.

### Who is refused

Nothing changes here. Ask answers a person's local Studio session only, and each `prepare` and `confirm` keeps the refusals it has: a Studio opened by a BB thread or a supervised session, a read-only or controls-only Studio where the change needs more, remote Studio, and the presence check where the button path asks for it. A stop or a pause that came first wins at `confirm`, as it does for the button.

Some changes on the list are open to any local session by the rules: pause and stop, ending away, and turning Start at login off. The card does not widen that: Ask itself is still a person's session only.

## What the owner decided

### Sentences for AGENTS.md

`AGENTS.md` today constrains the Ask turn and says nothing about what an answer may ask Studio to show. The proposals are written as exact sentences. **Decided on 2027-01-02: A1 and B1.** Nothing in `AGENTS.md` is edited by this pull request; #1819 adds sentence A.

| # | Where | Proposed words | Variants | Recommendation |
| --- | --- | --- | --- | --- |
| A | Engineering, after the fourth conversation case, as a sentence of its own | "An Ask answer may carry one request from a closed list Looptender defines, which Studio shows as a review of that change in Looptender's own words. A request is not a tool and changes nothing: the core checks it against that list and the device's current records before it is shown, and the change is made only when a person confirms the review in their own local Studio session, with every check, refusal and presence check the same change has elsewhere in Studio. A request names its targets only in words the person typed. No request creates a conversation, loosens a permission, raises a cap or an effort, renews anything, changes an account, a login or a hold, answers a prompt or an approval, starts or raises an away state, writes memory or rules, or changes Ask itself." | **A1** as written. **A2** add "or resumes a loop" to the last sentence, which removes today's resume card. **A3** no sentence; the boundary stays in `docs/ask.md` only. | **A1.** The boundary is real today and lives only in a design page. Writing it in `AGENTS.md` keeps a later change from widening it unnoticed. Resume stays as the owner decided on 2026-12-07. |
| B | Engineering, the Start at login exception: "a person may turn on Start at login for the menu app on macOS, in the menu, in Studio or by answering the setup question that is asked once" | "a person may turn on Start at login for the menu app on macOS, in the menu, in Studio, also by confirming there a review Ask prepared, or by answering the setup question that is asked once" | **B1** no change: Ask prepares only turning it off, which the rules already let anyone do. **B2** the words above: Ask may prepare turning it on too. | **B1.** Turning it on is done once per install and extends reach. It is not worth a rule change. |


### Design choices

These change the Ask design the owner decided on 2026-12-07. They need no words in `AGENTS.md`. **Decided on 2027-01-02: the recommendation in every row.**

| # | Choice | Variants | Recommendation |
| --- | --- | --- | --- |
| 1 | **One click.** Today: a card, **Review & confirm**, a dialog, **Confirm**. | **1a** The page asks the core for the review as soon as the answer arrives, so the card is the review and has **Confirm** and **Cancel**. **1b** The card has **Review**; the review then opens in the card, in the panel, with **Confirm** and **Cancel**. | **1a** for the first set, **1b** for resume. With 1a an answer causes a `prepare` call that no click asked for. The documents say each `prepare` on the first set writes nothing; the build checks that for each one with a test, and a task whose `prepare` writes anything stays on 1b. The person still reads the core's words before the one click. |
| 2 | **Several loops.** The Ask design says no batches. | **2a** One card may hold up to 16 loops for pause and for fallbacks, each with a tick. **2b** Keep one loop per card except fallbacks, which already has ticks. | **2a.** "Pause everything" is the sentence a person types in a hurry. |
| 3 | **Stop.** | **3a** Stop gets the one-click card like pause. **3b** Stop keeps the dialog. | **3a.** Stop must stay frictionless, and its review has two lines by design. |
| 4 | **Caps downward.** The Ask design lists send allowances as never prepared. | **4a** Ask may prepare lowering a loop's send allowance, never raising or renewing it. **4b** Leave it out. | **4a**, with the direction checked in the core. Lane caps stay out either way. |
| 5 | **New kinds.** The Ask design names the kinds that get cards. | **5a** Add: end away, disable a schedule, Start at login off, turn a fallback step off or on, lanes alone. **5b** Add only the fallbacks ones. | **5a.** Each lowers or withholds, and each has a review already. |
| 6 | **Settings.** The Ask design lists settings as never prepared. | **6a** Keep that, except the named switch Start at login off. **6b** Also notice kinds and quiet notices. | **6a** now; 6b is the second set. |

## The slice that needed no decision

These stay inside the Ask design as it was before this page and the `AGENTS.md` of that day. They are built first.

| # | Slice | Where | Why no decision is needed |
| --- | --- | --- | --- |
| 1 | After **Review & confirm**, the review opens in the card with **Confirm** and **Cancel**, instead of a dialog (choice 1b for every card) | Studio | The Ask design says "the card becomes that review". Same paths, same checks. |
| 2 | A pointer that opens a page with the loop or section chosen: `open`, from a closed list of pages and sections, with a loop the core matched | core and Studio | It changes nothing. Answers already link loops, records and accounts. |
| 3 | A test that drops a request for each excluded class, on the validator as it is | core | Tests only. |
| 4 | The turn's instructions say what Ask can prepare first, so an answer does not open with "I cannot change anything" | core | It changes wording, not what is accepted. |
| 5 | Lanes alone (`same` or `keep`) in the fallbacks form | core | The form already changes lanes, in the same review; only "no model named" is new. |
| 6 | The card keeps its outcome after a reload | core and Studio | It stores the outcome the core returned with the exchange, as the Ask design's history already describes. |

Everything else in the first set needed a choice, and each is now decided: the one-click card (1), several loops (2), lowering a send allowance (4), and the new kinds (5).

## Build order after the decisions

1. The request list in the core: one `task` object with the first set, table tests for each accepted request and each dropped one, and a refusal test per excluded class.
2. Before and after rows in the reviews that lack them (pause, stop, send allowance, Start at login, away, schedules), written by the core.
3. A review for a list of loops, all or nothing, for pause.
4. The origin `studio-ask` and the exchange id in the records a confirm writes.
5. Studio: the card as the review, ticks, **Show again**, the outcome after a reload.
6. One run on fictional loops with a stand-in agent, then a person's check in a live Studio session.

## Not in this design

- Ask on a remote device, and confirming a card from there.
- Ask on Windows, where Studio refuses these changes.
- Providers other than Claude Code for the Ask turn.
- Undo. A card says how to reverse a change where the review already does.
