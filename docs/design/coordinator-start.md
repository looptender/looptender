# Start a coordinator: its name and its place (design)

Status: **decided by the owner on 2026-12-15**: "As recommended" for questions
2 to 6 and 8, then "agree everything" for questions 1 and 7. All eight are
answered as recommended. Slice 1 is built and carried the AGENTS.md wording
from section 5. Slice 2, a section per project, is built in the plugin. Of
slice 6, the title is built; placing the thread in the old thread's section is
not. The other slices are not.

In short:

- **Add to Looptender picks the name.** It proposes
  `Example Notes · Coordinator (Codex)` from the BB project, the role and the
  thread's provider. The person confirms or edits it, and the thread's title is
  set to match in the same step. This is slice 1.
- **One rule makes all three names:** thread title, loop name and loop ID.
- **A coordinator lands in its project's own sidebar section.** This replaces
  the owner's own choice of 2026-11-30 (question 1, decided 2026-12-15).
- **Starting one takes two choices**, the project and the provider, in BB or in
  Studio. Studio keeps its decided **Review** before **Start**.

The owner, 2026-12-15: "looptender is kinda in a weird place in bb for adding a
new coordinator - and they dont follow naming conventions", then "yea in add to
looptender we have to make it choose right now", "name*".

This page builds on two decided designs and does not reopen them:
[start a coordinator from Studio](studio-new-coordinator.md), which covers the
headless launch, its caps and its permissions, and the
[working agreement](working-agreement.md). One earlier decision is replaced: on
2026-11-30 the owner chose a single "Looptender" section holding the live
coordinators of every project. Question 1, decided 2026-12-15, replaces it with
a section per project.

Every project, loop and thread below is fictional.

## 1. Today

Read from `main` at `cd52b67a`. Plugin files are in
`integrations/bb-plugin-keepgoing/`; Go files are in `cmd/looptender/` unless a
path is given.

### What "Add to Looptender" asks for

The form has a free-text **Loop name** field (`setup-panel.tsx:701`).

| Part | What happens today | Code |
| --- | --- | --- |
| First value | `bb-` and the thread ID, until the thread is read | `setup-panel.tsx:70`, `setup-contract.ts:230` |
| Then | BB's own thread title, such as "Set up the notes repository" | `setup-panel.tsx:121`, `setup-contract.ts:244` |
| When continuing a loop | The thread's title, unless it starts with "Continue from"; then the earlier loop's name | `setup-contract.ts:250` |
| Loop ID | Made from whatever is in the name field. A trailing model or provider word is dropped. A taken ID gets a number (before plugin v0.8.0: the provider, then a number) | `setup-contract.ts:261`, `:313`, `:334` |
| Checks | Printable, at most 80 characters, and an ID can be made from it | `setup-panel.tsx:159` |
| Thread title | Not changed for a new loop. Only the **Continue existing** checklist can rename the thread | `setup-controller.ts:346`, `handoff-workflow-controller.ts:254` |

So the field is never empty, but to get the convention the person has to delete
BB's title and type the whole name. Nothing compares it with the convention or
with the project's real name. "Example Nots - Coordinator" is accepted and
becomes the permanent ID `example-nots-coordinator`.

### Every way a coordinator's loop comes into being

| Way | Thread title | Loop name | Loop ID | Where the thread lands |
| --- | --- | --- | --- | --- |
| **Add to Looptender**, new loop | Unchanged | Typed, or BB's title | From the name, or typed in Options | Moved to the "Looptender" section once the setup is saved (`server.ts:828`) |
| **Continue existing**, **Continue here** | Optional rename step | Inherited, or the thread's title | Earlier ID without a trailing provider, plus a number (before plugin v0.8.0: plus the provider, then a number) (`setup-contract.ts:361`) | As above |
| **New thread** screen switch | BB's title, made from the first message | Follows the BB title | Folder name plus 4 random characters (`new-thread-contract.ts:65`) | As above |
| The agent's add tool | Unchanged | Follows the BB title | The agent's choice, or folder plus 4 characters (`agent-add.ts:60`) | As above |
| Approved handoff, in the panel or Studio | Optional rename step afterwards | From the request, else inherited (`panel_handoff_approvals.go:656`) | From the request | **Not placed.** Only the plugin's own create step places a thread |
| `looptender init` | Unchanged | `--display-name`, else the BB title at the first check, else the ID (`init.go:112`) | Typed; the folder name is offered (`init_short.go:231`) | Not placed |
| `init --succeeds` | Unchanged | The earlier loop's name (`succession.go:105`) | Typed | Not placed |
| Attach, or move supervision here | Unchanged | The loop keeps its own | Unchanged | Not placed |
| A handoff or Studio move that creates a thread (before the title of slice 6) | `From “<old title>” · keepgoing: <loop> (continued, <token>)` (`internal/supervise/newthread.go:39`, `internal/adapter/bb/titles.go:46`) | Unchanged | Unchanged | BB's default, outside every section: `bb thread spawn` is given no `--section` (`internal/adapter/bb/spawn.go:171`) |
| By hand, pasting `start --background -c …` | Unchanged | Whatever `init` was given | Whatever `init` was given | Not placed, also after **Attach** |

What is checked is the same everywhere: an ID is 1 to 64 lowercase letters,
digits and hyphens (`init_short.go:184`), its directory must be new
(`init.go:773`), and a name is cut to 80 characters
(`internal/state/threadtitle.go:72`). Nothing checks a name's form.

### Why it lands above another project's lanes

`thread-section.ts:1` fixes one section name, "Looptender", for every project.
A child lane is left alone because BB draws it under its parent. BB sorts a
section by recent activity by default, so a coordinator that just started is at
the top, directly above the coordinator and lanes of whichever project was
active before it. Where a project is itself called Looptender, the heading also
reads as that project's name.

## 2. One naming rule

> **Project · Coordinator (Provider)**

| Name | Rule | Example |
| --- | --- | --- |
| Thread title | `Project · Coordinator (Provider)` | `Example Notes · Coordinator (Codex)` |
| Loop name | The same text | `Example Notes · Coordinator (Codex)` |
| Loop ID | `project-coordinator` | `example-notes-coordinator` |

**The facts it is built from.** None is read from a message or a transcript.

| Part | Source, in order |
| --- | --- |
| Project | The spelling a person already confirmed for this BB project; else BB's project name; else the folder's name. Studio uses its known project's name in place of BB's |
| Role | The person's choice on the form |
| Provider | The thread's `providerId`, shown as Claude Code, Codex, Antigravity or Grok Build; any other provider by BB's own name for it. For a headless loop, its first route's provider |
| Number | Loops already known in the same project, below |

**Project names.** BB often names a project after its folder, such as
`example-notes`. A name with no spaces and no capitals is split at `-` and `_`
and capitalised: "Example Notes". Any other name is used as it is.

- **The spelling can be corrected.** The project part is compared ignoring case,
  spaces, hyphens and underscores, so "Example notes" or "ExampleNotes" fits.
  The plugin remembers the confirmed spelling for that BB project's ID and
  proposes it next time.
- **A different name needs a choice.** "Field Notes" for `example-notes` is
  flagged. **Use for this project** remembers it; **Keep my name** accepts it
  for this loop only and remembers nothing, so a typo does not spread.
- **If BB's project is renamed**, the next proposal comes from the new name.
- **Looptender keeps a spelling per folder** from slice 3:
  `looptender project name set` stores it by the folder's resolved path, and
  Studio proposes it. It appears in the display name, thread title, Studio and
  the coordinator's first message; the loop ID and every report or alert that
  leaves the device keep the folder-based name. The plugin still keeps its own
  per BB project until it reads Looptender's.
- **A name with no ASCII letters or digits** is kept in the title and loop name.
  The ID uses the folder's name, or `project-` and four characters if that has
  none either.
- **Too long:** the project part is shortened, in the name at 80 characters and
  in the ID at 64. The role and number are always kept; a provider label longer
  than 24 characters is cut to 23 and "…", so the name never passes 80. A name
  equal to the rule's own proposal always fits, however the project is spelled,
  because a typed name is read from its end: the last " · Coordinator", the
  number and the provider.
- **Two projects with the same name:** the form says so and asks for a name that
  tells them apart. If the person keeps it, the ID gets four extra characters,
  and under option A both projects share a section.

**Numbers.** There are two cases, and they look different:

| Case | Name | ID |
| --- | --- | --- |
| A second coordinator at the same time | The lowest free number: `Example Notes · Coordinator 2 (Codex)` | `example-notes-coordinator-2` |
| A successor of the first | Same project and number: `Example Notes · Coordinator (Codex)` | `example-notes-coordinator-r2`, then `-r3` |
| A successor of Coordinator 2 | `Example Notes · Coordinator 2 (Codex)` | `example-notes-coordinator-2-r2` |

A successor continues the same line of work, so the loop it replaces does not
count as having taken the name. Its ID must be new, because an ID is also a
directory. The `r` keeps "second run of this coordinator" apart from
"Coordinator 2". The one-line slice the person writes for a second coordinator,
already decided, goes in its task.

Two loops in a succession can therefore share a name. Wherever a person picks a
loop, the ID is shown beside the name.

If the plugin cannot read the project's other loops, it says so and does not
claim there are none. `init` still refuses a taken ID.

**Why the ID has no provider.** A loop can move to another provider and its ID
cannot change. An ID ending in `-codex` would be wrong after the first move.
Until v0.8.0 the plugin added the provider to a successor's ID and to a new ID
that was taken. From plugin v0.8.0 no new ID holds a provider or a model: a taken ID
gets a number, a successor whose earlier ID does not follow the rule gets
`project-coordinator` again, and a provider's name stays only where it is part
of the project's own name. IDs that exist are not changed.

**When the provider changes.** A BB thread never changes provider, so its title
stays right. A loop can, so in slice 3 Looptender stores the name without the
provider and shows the provider of the route the loop is on. Built: a
coordinator's role, project and number are recorded in their own file,
`loop-role.json`, beside an unchanged `display-name.json`, and the name is shown
with the current route's provider while it still follows the rule for the
recorded project and number. A loop set up before this keeps its name as
recorded, and so does a name a person changed to anything outside the rule. A
change that only respells the project (case, spaces, hyphens or underscores)
still matches, and is then shown with the recorded spelling. A BB coordinator
records the same with `init --role coordinator --agent bb`, which writes no
coordinator profile; the plugin does not pass it yet.

**Other supervised threads.** The form's other choice is **One task**. Its
loop is named `Project · <thread title>`, for example
`Harbor Docs · Link checker`, matching the [glossary](../glossary.md#names).
The thread's title is left alone, and the ID is the project plus four
characters. Under this rule no text from a title reaches a path; today it does,
because the ID is made from the title. Lanes keep their own titles.

### If the person edits the name

The name stays editable. It is compared with the rule as it is typed, and each
difference is named with its fact:

- the project is a different name, beyond spelling, from the one BB shows;
- the separator is `-` or `—`, not `·`;
- the role is missing or misspelled;
- the provider is missing, or is not this thread's;
- the number is already taken by a live coordinator.

One button puts the proposed name back. **Keep my name** accepts the edit, and
**Use for this project** appears when the project part differs. The existing
limits (printable, 80 characters, a valid ID) still refuse. The ID
never follows a name that does not fit: it stays the one the rule gives, so a
typo cannot become permanent. Options still lets the person set another ID.

### Loops that already exist

Nothing is renamed silently. Looptender lists each coordinator whose name does
not fit, with the old and the proposed name beside it, and the person ticks
what to change.

| | Offered? | Why |
| --- | --- | --- |
| Loop name | Yes | It is one file; `looptender display-name` already changes it and nothing else |
| Thread title | Yes, as its own tick | It is the person's thread in BB |
| Loop ID | **No** | The ID is the loop's directory, its `loop.name`, and a reference in succession records and saved commands. Changing it is a migration with a stopped supervisor, and those saved commands would stop working |

The ID is not hidden: it is what `--loop NAME` takes for replies, claims,
fallbacks and routes, and alerts carry it. That makes a wrong one worth
preventing, which slice 1 does, and costly to change afterwards.

A misspelled ID therefore stays until that line of work gets its next loop,
which takes the rule's ID. A role is recorded only for coordinators set up with
`init --role coordinator` since slice 3 (Studio's launch is one); for older
loops the list can only find those whose name or ID already says
"coordinator", and says so.

## 3. Where it lands

### What BB allows

Checked against the BB 0.51.0 CLI, the plugin SDK version the plugin pins
(0.6.104), and the source of BB's Thread list plugin at 0.51.0.

- A section has an ID and a unique name, nothing else. Sections cannot hold
  sections, and a section has no groups inside it.
- A plugin can list, create, rename and delete sections, and put a thread in
  one. It can also open New thread with a section already chosen.
- **A lane is always drawn under its parent**, whatever section the lane itself
  has. Only giving the lane no parent would separate them, and then BB no
  longer wakes the coordinator when the lane finishes and Looptender no longer
  counts it as a lane.
- Sections show only when the sidebar is organized as **Custom**. **By project**
  and **By machine** ignore them.
- Section order, sort and folding belong to the person's own Thread list
  preferences. Looptender should not write those.
- **Each coordinator's lanes fold**, with the arrow on its row, in any section.
  BB remembers it per thread.
- An empty section stays until someone deletes it.

### Options, with five projects and forty lanes

![The sidebar as a coordinator landed, and two options, light](coordinator-start/sidebar-1180-light.png)

![The sidebar as a coordinator landed, and two options, dark](coordinator-start/sidebar-1180-dark.png)

| | What the owner sees | Can BB do it | Cost |
| --- | --- | --- | --- |
| **A. One section per project** (recommended, narrowly) | Five headings, each with its coordinator and lanes | Yes | Small: the placer takes a section name, and a choice of section joins the on/off setting |
| **B. One section for every project** | One heading over five coordinators, each with its lanes, in order of activity. This is today's "Looptender" section, or the same one renamed "Coordinators" | Yes | None to keep it; one rename otherwise |
| **C. One section, coordinators apart from lanes** | Five coordinators, then forty lanes | **No.** A section has no groups inside it. Folding the lanes in B gives most of it | Needs a change in BB |
| **D. Coordinators in the section, lanes under their project** | Five coordinators; lanes elsewhere | **Not without removing each lane's parent** | Breaks lane wakes and lane counts |

Folding works the same in both, so neither is shorter in a way that matters:

| Rows shown | A | B |
| --- | --- | --- |
| Everything open | 50 | 46 |
| One 20-lane project open, the other lanes folded | 30, or 26 with the other sections folded | 26 |
| All lanes folded | 10, or 5 with the sections folded | 6 |

**Recommendation: A, and it is close. Decided 2026-12-15.** The reason is the heading, not the row
count. It names the project whose lanes these are, so a new coordinator cannot
read as part of another project, and a project folds as one thing.

**What the owner would lose.** The single section was the owner's choice, and it
does one thing A cannot: one BB list of every live coordinator. Under A that list
is only in Studio's Work page. If that list matters more than the headings, keep
B: the naming rule already puts the project first on every row, and folding
keeps it short.

For a person whose own project is called Looptender, A turns the existing
section into that project's section.

Under A:

- The section is named with the rule's project part. An existing section is used
  if its name matches exactly, else if it matches ignoring case, spaces and
  hyphens; of several, the oldest. Otherwise one is created.
- The rules that hold today stay: only the thread being set up moves, a lane
  never moves, and a thread a person already put in a section stays there.
- Existing coordinators move only from the same tick list as names, one line
  each. The old section is never deleted by Looptender.
- Two settings, as built: the existing on/off switch, "Put supervised threads
  in a sidebar section", and a choice, "Which sidebar section", between **A
  section per project** (the default) and **One Looptender section**. One
  three-way setting was the first plan, but BB reads back a setting's default
  when it was never set, so a new setting could not tell "never chosen" from a
  choice and would switch placement back on for a person who had turned it off.
  Keeping the switch means a person who turned placement off keeps it off.

## 4. The start flow

The pictures assume option A for the sidebar. Nothing else in them depends on it.

### In BB: an existing thread (slice 1)

![Add to Looptender with the name proposed, light](coordinator-start/add-1180-light.png)

![Add to Looptender with the name proposed, dark](coordinator-start/add-1180-dark.png)

1. The person opens **Add to Looptender** on the thread.
2. The form shows **A coordinator** or **One task**, the proposed name, the
   title change as old → new, and the loop ID. A top-level thread starts on
   **A coordinator**; a lane starts on **One task**. Nothing has to be typed.
3. **Review setup**, then **Create setup**, as today. The review repeats the
   name and the title change. On create, the plugin saves the loop, sets the
   thread's title, then places the thread.
4. **Start background supervision** stays its own button, as today.

What the thread keeps doing defaults to "this conversation" and moves into
Options with the limits.

Two checks protect the title. It is changed only if it is still the title the
review showed; if BB or the person renamed the thread in between, the plugin
leaves it and says so. If the rename fails, the loop is still created, and the
result says the title was not changed and offers **Try again**. From its
source, BB's own title service does not overwrite a title that is already set.

An edited name that does not fit:

![A name that does not follow the convention, light](coordinator-start/add-edited-1180-light.png)

![A name that does not follow the convention, dark](coordinator-start/add-edited-1180-dark.png)

On a phone:

![Add to Looptender at 390px, light](coordinator-start/add-390-light.png)

### In BB: a new project (slice 4)

![New thread with Looptender set to coordinator, light](coordinator-start/new-thread-1180-light.png)

![New thread with Looptender set to coordinator, dark](coordinator-start/new-thread-1180-dark.png)

1. The person opens **New thread** and picks the project and provider in BB's
   own pickers.
2. They set the Looptender switch to **coordinator**. The plugin puts the
   standard lines at the top of the message box: confirm the loop, and start no
   lanes and no project work until it exists. Text the person already typed
   stays below them. All of it is visible and can be edited.
3. They press **Start coordinator**. BB creates the thread because the person
   sent the message, as it does today with **Send and start supervising**. The
   plugin sets the title and section, creates the loop and starts it.

This follows the plugin's existing setting **Add to Looptender from the New
thread screen**. On automatic, the default, the loop starts. On review first,
the button reads **Create coordinator**, the loop is created switched off, and
the person starts it from the thread's card.

**The loop comes seconds after the thread, not before it.** The plugin waits
for BB to deliver the first message before it creates a loop. The rule that a
coordinator has a loop before it gets work is kept by the message itself: its
first instruction is to confirm the loop and to start no lanes and no project
work until there is one. **That is an instruction, not a lock.** A person who
deletes those lines can have an agent working before its loop exists; the card
then says the lines are missing and offers to put them back. If setup fails,
the thread's card says it is not supervised and offers the existing next step.

### In Studio: a headless coordinator (with the decided launch)

![New coordinator in Studio, light](coordinator-start/studio-1180-light.png)

![New coordinator in Studio, dark](coordinator-start/studio-1180-dark.png)

![New coordinator in Studio at 390px, light](coordinator-start/studio-390-light.png)

The picture shows both steps side by side. Studio shows one at a time.

1. **Choose.** In **Work → New coordinator** the person picks the project and the
   provider. Everything else is filled in; **Change…** opens the other settings.
   Then they press **Review**.
2. **Review.** Studio shows everything the launch creates, starts and allows: the
   name and ID from the rule, the account and its usage, the commands and
   writable folders, what it cannot do, lanes, caps, the agreement, and **Talks
   to**, ticked. **Start** is the one confirmation. If anything shown has
   changed since it was read, Studio shows the review again in place of
   starting.

This is the launch from [the decided design](studio-new-coordinator.md), with
its **Review** then **Start**, permissions, caps and presence check unchanged.
Only the first step is shorter: its four sections become two choices. Nothing
the session gets is left out of the review. A headless coordinator has no BB
thread, so there is nothing to title or place: it appears in Studio under its
project. A BB thread from Studio stays "later", as decided, so the page points to
BB's New thread screen instead.

**Added 2026-12-22, owner direction:** the choice in step 1 can be a signed-in
Claude Code account with a model and effort instead of a standard route, for
that coordinator only. See
[An account instead of a route](studio-new-coordinator.md#an-account-instead-of-a-route).

### Who does what

| Step | Person | BB plugin, on that person's action | Looptender |
| --- | --- | --- | --- |
| Choose project and provider | Yes | | |
| Propose the name, title, ID and section | | Yes, in BB | Yes, in Studio |
| Confirm or edit them | Yes | | |
| Create the BB thread | Sends the message | | Never in this flow |
| Title that one thread | Confirms it | Yes; again only on **Try again** | |
| Place that one thread, creating its section if missing | Confirms it, except through the agent's add tool | Yes | |
| Write the loop and its name | | Asks for it | Yes |
| Start supervision | Presses start | Asks for it | Yes |
| Rename or move anything older | Ticks each line | Yes | Loop names only |

## 5. Boundaries

Quoted from AGENTS.md, with what each means here.

- "It creates a conversation in exactly four cases." **The BB flow adds none.**
  The person's own send creates the thread. The Studio launch does need a fifth
  case. The owner accepted it in principle on 2026-12-12, and its
  [quoted wording](studio-new-coordinator.md#the-proposal) is unchanged here and
  still shown to the owner before it is applied.
- "It never creates a conversation otherwise, and never stops, archives,
  re-parents or messages the conversation it leaves", with one exception since
  2026-12-31: BB's own queued retry, before a move at a usage limit. Looptender
  itself still does nothing else of this. In the plugin, a person can already tick
  **Continue existing**'s steps that rename the earlier thread "(retired)" or
  archive it; that stays, and the list of existing names adds another tick.
  AGENTS.md does not mention titles or sections; the plugin's README does, and
  says a thread is not renamed or moved when its loop ends. That stays true.
- "keepgoing never extends its own reach. It uses only the routes, accounts and
  devices a person configured". The flow uses the provider the person picked and
  adds no route. A Studio launch on an account (2026-12-22) uses an account
  the person already configured and writes nothing to the standard route list.
- "It never attaches an existing loop, touches another thread, resumes, renews
  sends, or changes routes or accounts." This is about the tool an agent may
  call. That tool keeps naming loops as it does now and **does not set titles**;
  titles are set only from the person's form. **It does place its own thread
  today, with no person confirming**, because placement follows every successful
  create (`server.ts:828`). This design keeps that and says so in the sentence
  below.
- "It never reads transcript text to make a decision." The name comes from the
  project, role, provider and loop records. A BB title is shown to the person
  and used as text in a **One task** name; it decides nothing.

Nothing here changes an agent's permissions. As everywhere in the plugin, the
marker that says "this came from the form" is cooperative, not proof of a
person.

**No AGENTS.md sentence has to change for the BB slices.** The existing text
does not cover the plugin writing a title or a section, so added wording would
make the limit explicit. It describes what ships today as well as what is
proposed. The owner approved this wording on 2026-12-15 (question 7); it is added
to AGENTS.md with slice 1, as its own commit:

> The BB plugin may set the title of the thread being put under supervision,
> only in a step the person confirms, and again only when the person asks it to
> try again. It may put that thread in a sidebar section, creating the section
> if it is missing, unless the person turned placement off; this includes a
> thread set up through the agent's add tool, where no person confirms it, and
> a thread whose handoff a person approved. It retitles, moves or archives any
> other thread only when a person ticks that action for that thread, as in
> Continue existing's steps for the earlier thread or the list of existing
> names, and never otherwise.

If question 8 is answered yes, the pull request for slice 6 also proposes the
words for the title and section of a thread a handoff creates.

## 6. Slices

Smallest first. Each is one pull request unless it says otherwise.

| Slice | What it does | Waits for | To verify live |
| --- | --- | --- | --- |
| **1. Add to Looptender picks the name** | The rule as one tested function in the plugin; the role choice; the proposed name; the check on edits; the title set on create; the same rule in **Continue existing** | Questions 2 to 4 | In a real BB: one new thread named and titled; one edited name; one title changed during the review; one failed rename |
| **2. Placement** | The section setting, with the chosen option; placement also after an approved handoff | Question 1 | One coordinator in a new section and one in an existing one; a lane stays under its parent |
| **3. The rule in Looptender itself** | `init --role coordinator` proposes and checks the same names; the name is stored without the provider and shown with the current one; a role and the project's confirmed spelling are recorded | Slice 1 | A loop moved to another provider shows the new provider |
| **4. Coordinator on the New thread screen** | The switch's coordinator choice and the standard first message | Slices 1 and 2, question 6 | One real start from an empty project to a supervised first turn. This path has never been run in a real BB |
| **5. Tidy existing names and places** | The tick list, in the plugin for titles and sections, in Studio for loop names | Slices 2 and 3, question 5 | The owner reviews the list and confirms it |
| **6. Threads a handoff creates** | The rule's title plus the recovery token, and the old thread's section, passed when the thread is created | Slice 3, question 8 | One real handoff that creates a thread |
| **7. Studio's New coordinator page** | Two choices, then the decided review and Start | That design's slice 1 | The owner starts Studio and runs one launch |

**What needs the owner.** Nobody may start the menu or Studio from a thread, so
slices 5 (loop names) and 7 need the owner to open Studio. Installing a new
plugin build and running each live check in the owner's BB needs the owner's
word. Tests with stand-ins cover the rest and do not replace those checks.

Two copies of the rule, TypeScript in slice 1 and Go in slice 3, must agree.
Both run the same table of examples from one shared fixture file.

When slice 1 ships, the plugin README's setup section and the glossary's names
gain the rule; the glossary's `project · goal` becomes the form for loops that
are not coordinators. When slice 2 ships, the README's section paragraph changes, and so
does "Retired coordinators and the Looptender section" in
[coordinating lanes](../coordinating-lanes.md), which tells people to create the
single section by hand.

## 7. Questions for the owner

Please answer 1 and 7 separately: 1 replaces a choice you made, and 7 adds to
AGENTS.md. "As recommended" covers 2 to 6 and 8.

**Decided 2026-12-15:** the owner answered "As recommended" for questions 2 to 6
and 8, then "agree everything" for questions 1 and 7. All eight are decided as
recommended. The AGENTS.md wording lands with slice 1 as its own commit, exactly
as quoted in section 5.

1. **Where does a coordinator land?** *(decided)* On 2026-11-30 you chose one "Looptender"
   section for the live coordinators of every project. Recommended, narrowly:
   replace it with one section per project. You gain a heading that names each
   project; you lose the one BB list of every coordinator. Alternative: keep one
   section, as "Looptender" or renamed "Coordinators", and let the new names do
   the work.
2. **Is this the rule?** *(decided)* Recommended: `Project · Coordinator (Provider)` for the
   title and loop, and an ID without the provider, such as
   `example-notes-coordinator`, with `-2` for a second coordinator and `-r2` for
   a successor. Alternative: the provider in the ID too, which goes out of date
   when a loop moves.
3. **What if you type a name that does not fit?** *(decided)* Recommended: say exactly what
   differs, offer the fix in one click, and still allow yours. Alternative:
   refuse it.
4. **Set the thread's title in the same step?** *(decided)* Recommended: yes, ticked, with
   the old and new title shown. Alternative: shown but not ticked.
5. **Existing loops and threads?** *(decided)* Recommended: one list where you tick what to
   rename or move; loop IDs are never changed. Alternative: leave them all as
   they are.
6. **Starting a coordinator from New thread?** *(decided)* Recommended: one button sends the
   message and follows your existing setting, which starts supervision unless you
   chose review first. The loop arrives seconds after the thread, and the
   standard lines asking the agent to wait are an instruction, not a lock.
   Alternative: always create the loop switched off, and you start it.
7. **Add the AGENTS.md wording quoted in section 5?** *(decided)* Recommended: yes, with
   slice 1. Alternative: no change; the plugin README carries the rule.
8. **Threads a handoff creates?** *(decided)* Recommended: give them the same name, plus the
   short token Looptender needs to find them again, and the old thread's
   section. Alternative: keep today's "From … continued" titles.


## Not verified

- No code was written and no thread, section, loop or setting was changed.
- BB's sidebar behaviour was read from its source and CLI help, not tried with
  test threads. How a sidebar with many sections behaves on a phone was not
  looked at.
- That BB's title service leaves an existing title alone was also only read in
  source. Slice 1's live check should set a title while BB is still making one.
- The owner's exact sequence on 2026-12-15 was not reconstructed. A thread
  reaches the "Looptender" section through the plugin's create step, or by being
  created from that section's own "+".
- The mockups are HTML drawings. The form uses the plugin's stylesheet and the
  Studio page uses Studio's, but BB's own window is approximate. The agreement
  in Studio's review depends on the working agreement, which is decided and not
  built.
