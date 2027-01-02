# Starting a goal with less asking, and what comes back (design)

Status: **proposal for a decision. Nothing here is accepted, built or released, and `AGENTS.md` is unchanged.** This page proposes changes to rules A, B and C of the [goal folder design](goal-inbox.md), which were accepted on 2027-01-02, and two new sentences. Until each sentence here is accepted as written, the accepted text stands. Findings marked **unverified** were not tried.

The direction this page works out, decided in substance and not yet as rule text:

1. **Telegram is optional.** It is for a person who wants pings or a tap from the phone, and no part of the ordinary flow.
2. **One click on the computer.** The default confirmation of a goal's review is a click on Looptender's menu app, or on a system notification it posts ("Start building Greeting page?"). Studio and a terminal still work.
3. **Start without asking.** A switch only a person turns on, off by default, for one source. With it on, the ready phrase as the last line of a goal is the confirmation, and there is no second act.
4. **What comes back goes where the person wrote.** Progress, results, the agent's question and the person's typed answer appear in the progress file beside a goal file, or in blocks Looptender appends to the note, in the order things happened. The person's own text is never edited.

Points 3 and 4 open real risks. This page names them and proposes limits. It also covers three questions that follow: where the result is and how a person sees it, where a project that does not exist yet goes, and how a person continues a goal in the same note or file.

## The proposed sentences

Each is shown against the text `AGENTS.md` has today. Changed words are in bold in the "after" text.

### Rule A: the confirmation

Before (accepted):

> The review of a coordinator launch may also be prepared from a goal that a source a person turned on for that device offers: the text of one file or note, which the review shows whole or with its length and a way to read all of it first. A source offers a goal when its last non-empty line is the ready phrase the person chose, or once after ten minutes without a change; reading that line prepares a review and decides nothing else. That review may be confirmed in the person's own local Studio session, from an ordinary terminal, or by one tap in the chat the person paired with Telegram; a button carries only a random single-use id, and a tap shows possession of the paired account, not presence. Such a launch gets the standard preset and nothing more, on every surface. One review is open per device at a time, reviews are capped per day, an unanswered review expires, and a changed or removed goal voids it. A confirmation from a BB thread or a supervised session is refused (a cooperative check), and so is one while the inbox is paused or the project has a standing stop. No check, daemon or source starts a loop nobody confirmed.

After (proposed):

> The review of a coordinator launch may also be prepared from a goal that a source a person turned on for that device offers: the text of one file or note, which the review shows whole or with its length and a way to read all of it first. A source offers a goal when its last non-empty line is the ready phrase the person chose, or once after ten minutes without a change; reading that line prepares a review and, **except under the switch described next,** decides nothing else. That review may be confirmed in the person's own local Studio session, from an ordinary terminal, **or by one click on Looptender's menu app or on a system notification it posts on that device; where the person paired Telegram and turned that surface on, also** by one tap in that chat. A button **or notification** carries only a random single-use id; **a click shows someone at that device,** and a tap shows possession of the paired account, not presence. **A person may turn on "start without asking" for one source on one device. It is off by default, turned on only in the person's own local Studio session or from an ordinary terminal after a review that states what follows, and refused from a BB thread or a supervised session (a cooperative check). While it is on, the ready phrase as the last non-empty line of a goal in that source is the confirmation and no review waits; a goal without the phrase never starts this way. This does not show that the person wrote the phrase: whoever can write to that source can start work from it. Every such start is recorded with its source, the goal's digest and the time, and the person is told on the device and where they wrote.** Such a launch gets the standard preset and nothing more, on every surface **and under the switch**. One review is open **and one such start runs** per device at a time, reviews **and starts** are capped per day **and per goal**, an unanswered review expires, and a changed or removed goal voids it. A confirmation from a BB thread or a supervised session is refused (a cooperative check), and so is one, **and any start under the switch,** while the inbox is paused or the project has a standing stop; **an unknown outcome holds and is never retried**. No check, daemon or source starts a loop nobody confirmed **or, under the switch, whose goal does not end with the ready phrase, and no agent session Looptender starts is given a source's folder or note to write**.

### Rule B: what is read

One clause is added, for [choosing a project](#where-a-new-project-goes).

Before (accepted), second sentence:

> It reads the content of a text file there when the file is new or changed, to compare its last non-empty line with the ready phrase the person chose, and once more at the confirmation; that comparison decides only when a review is prepared, and never starts, grants or chooses anything.

After (proposed):

> It reads the content of a text file there when the file is new or changed, to compare its last non-empty line with the ready phrase the person chose **and to see whether its first non-empty line names a project the person enabled**, and once more at the confirmation; **outside the "start without asking" switch** that comparison decides only when a review is prepared, and never starts **or grants** anything; **a first line can choose only among projects the person enabled, and otherwise chooses nothing**.

### Rule C: what Looptender writes back

Before (accepted):

> For a loop a person started from a goal file, Looptender may write that loop's one progress file beside the goal file, and in a goal folder its one marker file, from its own structured records only and never from transcript text; it never writes, moves or deletes the goal file, follows no link, and writes nothing else there.

After (proposed):

> For a loop a person started from a goal file **or note**, Looptender may write that loop's one progress file beside the goal file, **or append blocks of its own at the end of that note,** and in a goal folder its one marker file; it never writes, moves or deletes the goal file, **only ever appends at the end of a note and never changes, moves or removes anything already in it,** follows no link, and writes nothing else there. **A block in a note begins and ends with fixed lines that mark it as Looptender's, and after a run finishes Looptender may append one fixed heading with an empty first item as the place for the person's next request. What it writes comes from its own structured records, from a copy of the person's own handled request in the progress file, and, in two fixed places, from text the loop's agent supplies through a structured report: result lines (a short sentence, a path or a link) and one question for the person. Text an agent supplies is limited in length and number, has control and direction characters removed, is written as plain text, and is labelled as the agent's; Looptender never makes a link of it and never reads transcript text for it. Nothing Looptender wrote, in a block or in the progress file, is ever read as a person's instruction, as a goal or as the ready phrase: what counts as the person's text is decided from Looptender's own record of what it appended, never from the marking lines. Text a person adds after Looptender's newest block, ending with the ready phrase, is a new request for the same project: confirmed like a first goal, then delivered once under the reply rule while the loop is working or waiting, or as a new goal revision when it has finished.**

The part about a note also needs the Notes design's own rules (draft pull request #1790), which are not decided. Accepting this sentence does not accept them.

### The reach rule: what starts the new loop's supervisor

Today only a launch confirmed in Studio may install a loop's user service and start its supervisor, and the rule ends "nothing else installs or starts looptender". A click on a notification, a tap, and a start under the switch all need something to start the supervisor.

Before (accepted), the second exception:

> …and confirming a coordinator launch in Studio (the fifth case below) may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; nothing else installs or starts looptender.

After (proposed):

> …and **a coordinator launch confirmed as the fifth case below allows, on any of its surfaces or under its "start without asking" switch,** may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; **the noticing of a goal and the confirmation are handled only by a process a person already runs on that device (the menu app, Studio, the Telegram poller or a command in a terminal), and Looptender installs or starts nothing to do that;** nothing else installs or starts looptender.

What this means in practice: a note written on a phone starts work only while one of those processes runs on the computer. The natural one is the menu app, which a person can already set to open at login. No new background service is proposed. Whether a person may install one at setup, as a reviewed step, is an [open choice](#open-choices).

### A new sentence: a new project's folder

After the exceptions in the first Engineering rule, beside rule C:

> When a person has set it up on a device, a confirmed start of a goal that names no existing project may create one new, empty folder directly inside the one home folder that person chose for things built from goals, outside every existing project and apart from every goal folder, named from the goal's first line, and run `git init` in it with no commit. It never uses a folder that already exists, follows no link, creates nothing else there, and never renames, moves or deletes such a folder afterwards. The loop gets that folder as its project and, under the standard preset, as the only folder its agent may write.

## Start without asking

### What it gives up

With the switch off, a person reads the goal before anything starts. With it on, nobody does. The ready phrase becomes the whole decision, and the phrase is only text. So the question is who can put that text there.

| Who could write the phrase | How | What limits it |
| --- | --- | --- |
| The person, on any of their devices | The intended use | Nothing to limit |
| The person, by accident | "build it" as the honest last line of unfinished notes | The start is recorded and announced at once, with how to stop it. A longer phrase can be chosen at setup |
| Someone a folder or note is shared with | Synced folders and notes can be shared, and a folder does not say reliably that it is | Setup refuses the switch for a note or Notes folder that reports it is shared. For a plain folder Looptender cannot tell, and setup says so in those words |
| Another of the person's devices, or an account signed in to the same sync service | Anything that syncs into the source | Not distinguishable from the person. Stated at setup |
| A program on the computer | Any program running as the person can write a file in the folder | Not preventable. The standard preset, the caps and the record are the limits |
| An agent Looptender started | By writing a goal into the source | No agent session is given a source's folder or note to write, the folder must be outside every project, and nothing Looptender wrote, in a block or a progress file, is ever read as a goal or the phrase |
| An agent a person runs themselves, with broad access | By writing the file as any program could | Not preventable by Looptender. Same limits as a program |

A start under the switch shows that someone who could write to the source ended a goal with the phrase. It shows nothing about who.

### The limits proposed

| Limit | Value | Why |
| --- | --- | --- |
| Where it applies | One source on one device, each turned on separately | A folder only the person writes can have it while a shared one does not |
| What a start gets | The standard preset only: its fixed permissions, its limit of wakes and its deadline | Nothing a writer puts in a goal can widen what the agent may do |
| Starts at a time | One per device; others wait in order | Same as a confirmed launch |
| Starts a day | The existing launch cap for the device (6 today), shared with every other way a coordinator starts | One set of caps |
| Starts per goal | One per ready-phrase line. A handled phrase never starts anything twice | A sync that replays a file cannot start it again |
| Goal size, text checks | As for a review: 64 KiB, valid text, not empty | Unchanged |
| Changed while starting | The content is read again just before the start. A different digest starts nothing and waits for the phrase again | A half-synced file cannot start half a goal |
| Stop and pause | A paused inbox or a standing stop on the project starts nothing, and that is checked just before the start | Stop and pause win |
| Unknown outcome | Holds the loop for a person, counts against the day, never retried | Unchanged |
| The quiet-minutes question | Never starts anything under the switch. It stays a review a person answers | Only the phrase is the confirmation |
| Where the project comes from | An enabled project, or a new empty folder in the home folder. Never a path from the goal | A writer cannot aim an agent at an arbitrary folder |

### Turning it on

- Only in the person's own local Studio session or from an ordinary terminal, after a review that lists the table above in short form, including "whoever can write here can start work".
- Refused from a BB thread, a supervised session or a process one started. This is a cooperative check of markers, not proof of a person.
- **Recommended:** where the device has an operating-system presence check (Touch ID or the account password), turning the switch on also needs it. Turning it off never does.
- Turning it off is one act, open to anyone, and takes effect before the next start.

### Seeing afterwards what was started and why

- **Where the person wrote:** the first line Looptender writes says so, for example "Started 14:02 on example-mac because this file ended with build it. Working in ~/Looptender/greeting-page."
- **On the device:** a system notification when the menu app runs, and an entry in Studio.
- **In a record:** each start under the switch is saved with the source, the goal's digest, the time, and "confirmed by: ready phrase". The record holds no goal text.
- **In a notice**, when the person paired Telegram and turned notices on.

## One click on the computer

The menu app already posts system notifications. The proposal: when a review is ready, it posts one that says "Start building *title*?", where the title is the goal's first line, cut to a short length. A click opens the review in the menu app, with the whole goal readable, and one more click there starts it. A notification's own button may start directly only when the goal was short enough to be shown whole in the notification.

- The notification and the button carry the review's single-use id and nothing else.
- A click shows that someone at the unlocked device clicked. It does not show who, and a program that can drive the screen could click too. The standard preset and the caps are the limits, as for a tap.
- The menu app is opened by the person. A menu app or Studio started from an agent's session cannot confirm (the existing cooperative check).
- **Unverified:** whether a notification can carry a button that reaches the menu app when it was quit, and how much goal text each system shows.

## What comes back

### What is written, and from what

| Line | Made from | Limits |
| --- | --- | --- |
| Started, working, waiting for you, paused, done, a usage limit and its reset | Looptender's own records, in fixed sentences | As today |
| Where the work is | The project folder's path, from Looptender's configuration | One line |
| **Result lines** | Text the agent supplies in a structured report | At most 5 lines kept, newest last; each at most 300 characters on one line |
| **A question** | Text the agent supplies in a structured report, when the loop is waiting for a person | One open question; at most 1,000 characters |

For agent-supplied text:

- It arrives only through a fixed report file in the loop's own folder, with named fields. Transcript text is never read for it.
- Control characters and hidden direction marks are removed. Line breaks inside a result line are removed.
- It is written as plain text under a fixed label, "The agent reports:" or "The agent asks:". Looptender adds no markup and makes no link.
- A link is kept only if it is `http` or `https` and fits the length. It is written as text. **Some apps turn any address into something tappable by themselves; Looptender cannot stop that.** The label tells the person the address came from the agent. An agent can report a misleading address, and this is the main risk of showing agent text at all.
- None of it is ever read back: not as an instruction, not as a goal, not as the ready phrase, not to decide anything.

### The person's answer

A question and its answer sit in the order they happened. Looptender appends a block with the question, then the fixed heading "Answer" with an empty line under it. The person types there and ends with the ready phrase. That is the same act as a [follow-up](#changing-or-continuing-a-goal-in-the-same-note-or-file), and it is handled the same way: the new text is delivered once as a reply under the existing reply rule. The reply carries no authority over controls, holds or caps, and is never read to decide anything.

The reply rule today refuses a reply from an agent's session. A reply read from a note or a file cannot be checked that way, so the same honest statement applies as for the phrase: whoever can write to the source can answer. With the switch off, the answer waits for the same one-click confirmation as a goal.

## Where the result is and how you see it

Nothing in this section is built. Four ways, in the order recommended.

| | What the person gets | What exists today | What it needs from the rules |
| --- | --- | --- | --- |
| **(a) The folder** | The result is files in the loop's project folder on the computer. The note or progress file names that folder | `start --goal` (not merged) prints the project; nothing writes it beside a goal | Nothing beyond rule C: the path is Looptender's own record |
| **(b) A link the agent reports** | For a goal or project that asks for it, the agent deploys a preview with the person's own hosting account and permissions, and reports the address as a result line | Agents can already do this where their permissions allow. Looptender shows none of it | The agent-supplied text in proposed rule C. Looptender itself never deploys and never changes project code; the standard preset gives an agent no network access on some routes, so this works only where the person's project settings allow it |
| **(c) A page served on the computer**, reached from the phone over the person's private network | The person opens the built page on their phone | [Remote Studio](../studio-remote.md) already serves Studio over a tailnet with passkeys, opt-in and off by default. It does not serve project files | A new sentence: serving a project's files is new reach. It would have to be opt-in per project, off by default, on the private network only, read-only, and behind the same sign-in |
| **(d) A public tunnel to localhost** | An address anyone can open | Nothing | Not proposed. It publishes unreviewed work and whatever else the local server exposes to anyone with the address, through a third party, and Looptender would be extending its own reach |

**Recommendation:** (a) first, since it needs nothing new. Then (b), as agent-reported links under the limits above. Then (c) as an opt-in with its own sentence and design. (d) is not offered.

## Where a new project goes

The accepted page routes a goal only to a project Looptender already knows. A goal that is about something new needs a folder.

### The home folder

- At setup the person chooses one **home folder** for things built from goals. The proposed default is `~/Looptender`, shown and changeable.
- It must be outside every existing project, must not be a goal folder or inside one, and must not be a folder Looptender keeps its own files in.
- It is not synced by Looptender and not watched. It is only where new folders are made.

### The new folder

At a confirmed start of a goal that names no existing project, Looptender creates one new, empty folder directly in the home folder and starts the loop with it as the project.

| Question | Proposal |
| --- | --- |
| The name | From the goal's first non-empty line: lower case; letters and digits kept; everything else becomes a hyphen; repeated hyphens become one; none at either end; at most 40 characters. A line that leaves nothing gives `goal` |
| A name that exists | A number is added: `greeting-page-2`, up to `-99`, then the start is refused with the reason. An existing folder is never used, empty or not |
| Names never used | `.` and `..`, names starting with a dot, and the names Windows reserves |
| Links | None followed. If the home folder or the new path is a link, the start is refused |
| Git | Looptender runs `git init` in the new folder, and makes no commit. Supervision reads progress from Git, and under the standard preset the agent is not given `git init` or `git commit`. **Unverified:** whether progress reading works in a repository with no commit yet |
| What the agent may write | That folder only, under the standard preset |
| What the review shows | The full path of the folder that will be created, before the confirmation. Under the switch, the first line written back shows it |
| How many a day | Inside the existing start caps; no separate number |
| Afterwards | The note or progress file names the path. The person may rename, move or delete the folder like any other; Looptender never does. A loop whose folder is gone holds for a person |

### How a goal chooses

| The goal | Where it goes |
| --- | --- |
| Says nothing | A new project in the home folder |
| First non-empty line is `Project: example-app` | The project a person enabled under that name on this device. The line is not part of the goal |
| Is in a project subfolder of a goal folder | That project, as the accepted page says |
| Names a project nobody enabled | Refused, with a line saying so. Never a new project, so a typing mistake does not create one |

This replaces two things. The accepted page sends a file directly in the folder to the folder's **default project**; here a person may still set a default project for a folder at setup, and otherwise the default is a new project. The Notes draft proposes a first line "Name: …"; `Project:` is recommended for both sources, because "Name" reads as the name of the thing to build.

Reading the first line to choose a project is a second thing read from a goal's text to decide something. It can choose only among projects the person enabled, and the proposed rule B says so.

### What stays refused

- A path, a route, a permission or a limit named in a goal.
- A new folder anywhere but directly in the home folder.
- Using, emptying or deleting an existing folder.
- A commit, a remote, a push, or any file in the new folder written by Looptender.

## Changing or continuing a goal in the same note or file

The accepted page says an edit after the start changes nothing for the running loop, and a changed goal gets in only by a person's confirmed act. That stays. This section adds the act.

### The rule

A note reads from top to bottom in the order things happened: the goal, Looptender's block for it, the next request, Looptender's block for that, and so on.

- **Looptender only appends.** It writes at the end of the note and never changes, moves or removes anything above, its own earlier blocks included.
- **A block** begins with one fixed line and ends with another, so a reader sees which lines are Looptender's. A block holds few lines: started and where, results, a question, done. Looptender does not append a line for every check.
- **The place to write next.** When a run finishes, Looptender appends the heading `Change` with an empty first item, `1. `. When the agent asks something, it appends `Answer` with an empty line. The person writes there and ends with the ready phrase.
- **What counts as the person's text** is everything after the end of what Looptender last appended. Looptender knows where that is from its own record: the length and digest of the note up to that point. The marking lines decide nothing. So a person, or anyone else, who types a line that looks like a block's first line gains nothing by it, and a ready phrase inside a block is never a confirmation.
- **The new request is ready** when its own last non-empty line is the ready phrase, or gets the one "Looks ready?" review after ten quiet minutes. An empty `1. ` is not a request.
- **Confirmation** is the same as for a first goal: a review and one click, or the phrase alone when "start without asking" is on.

### When the note is not as Looptender left it

| What the person did | What Looptender does |
| --- | --- |
| Wrote the request under the newest heading | Handles it |
| Wrote after the newest block but not under a heading, or removed the heading | Handles it the same way: the heading is a convenience, not a rule |
| Wrote a request somewhere above, edited earlier text, or deleted a block | The note no longer begins with what Looptender recorded, so it can no longer tell its own lines from the person's by its record. Nothing starts by itself, also with "start without asking" on. The whole note is offered as a review a person must confirm; the review leaves out lines between marking lines, says the earlier text changed, and shows what would be sent. After a confirmation Looptender records the note as it is and carries on appending |
| Typed while Looptender was about to append | Looptender reads the note again just before it writes and appends after whatever is there. The person's new text is then above that block and is handled as the text after the previous block |
| Deleted everything Looptender wrote | As for an edit: a review, and nothing by itself |

### What happens, by the loop's state

| The loop is | What the new request becomes |
| --- | --- |
| Working, or idle with work left | A reply, delivered once with the next wake under the reply rule. The goal's revision does not change |
| Waiting for a person with a question | The same: a reply. This is how a question is answered |
| Finished | A resume with a new goal revision: the new request, with the earlier requests given as context and marked as earlier. Counted as a start against the day's cap |
| Held for a person (an unknown outcome, a refusal, a restriction, a stop or a pause) | Refused. One line is written saying why and that the loop's own controls are needed |
| Gone (its folder or its records were removed) | Refused with a line. A new note or file starts fresh |

### What the agent receives

The new lines, as the request. When it is a new revision, the earlier requests follow as context under a fixed heading, oldest first, all within the 64 KiB cap. The phrase lines are never included, and nothing Looptender wrote is.

### Caps

- Each confirmed follow-up counts as one review (12 a day per device). A follow-up that becomes a new revision also counts as one start.
- Replies from a source are capped at the review cap as well, so a writer cannot flood a loop.
- Per round, the per-goal caps apply again: three reviews with the phrase, one without.

### A note, after a question and a change

```text
Greeting page

Add a page that greets the visitor by name.
Done when the example tests pass.
build it

— Looptender —
Started 14:02 on example-mac. Working in ~/Looptender/greeting-page.
The agent asks: Should the name come from the address or from a form?
— end —

Answer
From a form.
build it

— Looptender —
Answer sent 14:09.
The agent reports: Page added at pages/greeting, tests pass.
Done 14:31. The agent says the goal is complete; Looptender did not check the work.
— end —

Change
1. Make the greeting depend on the time of day.
2. Keep the tests passing.
build it

— Looptender —
New request taken 16:10 (revision 2). Working.
— end —
```

The goal, both headings' contents and the three phrase lines are the person's. The blocks, and the two heading lines `Answer` and `Change` with their empty first line, are appended by Looptender. Nothing was ever changed above the end.

**Unverified, and the main doubt for Notes:** whether Looptender can append to a note while the person is typing in it without losing their words or making a conflict copy. Appending only at the end, and only a few times per run, lowers the chance and does not remove it. The accepted page advised against writing into a note for this reason. It must be tried before this is built; if it fails, a note gets a separate progress note, which reads as the text-file case below does.

### A text file: two files, and the progress file reads as the conversation

Now that order matters, there are two ways for a text file.

| | One file that reads as the conversation | Goal file and progress file (recommended) |
| --- | --- | --- |
| How it reads | Exactly as the note above | The progress file reads as the note above, because Looptender copies each handled request into it in order. The goal file holds only the person's text |
| Where the person writes | At the end of the one file | At the end of the goal file |
| The danger | A plain-text editor keeps its own copy of the file. When the person saves, what Looptender appended meanwhile is overwritten without a warning, and a sync tool may make a conflict copy. Notes merges edits; a text file does not | None of that: each file has one writer |
| What rule C would need | "It never writes the goal file" would become "it only appends to the goal file" | Nothing changes: it never writes the goal file |

**Recommendation:** two files. One writer per file is what keeps a person's words safe in a plain file, and the progress file still gives the conversation in order. The one-file way stays an [open choice](#open-choices).

`greeting.txt`, which only the person writes:

```text
Add a page that greets the visitor by name.
Done when the example tests pass.
build it

From a form.
build it

Change
1. Make the greeting depend on the time of day.
2. Keep the tests passing.
build it
```

`greeting.progress.md`, which only Looptender writes, and which is never read back:

```text
WORKING

You wrote (14:02):
  Add a page that greets the visitor by name.
  Done when the example tests pass.

Started 14:02 on example-mac because greeting.txt ended with build it.
Project: ~/Looptender/greeting-page
The agent asks: Should the name come from the address or from a form?
To answer, add your answer at the end of greeting.txt and end with build it.

You wrote (14:09):
  From a form.

Answer sent 14:09.
The agent reports: Page added at pages/greeting, tests pass.
Done 14:31. The agent says the goal is complete; Looptender did not check the work.
To change something, add it at the end of greeting.txt and end with build it.

You wrote (16:10):
  Change
  1. Make the greeting depend on the time of day.
  2. Keep the tests passing.

New request taken 16:10 (revision 2).
```

In the goal file the same record rule applies: what counts as new is the text after the last handled phrase line, known from the recorded length and digest of the file up to it. If the earlier text was edited, the whole file is offered as a review a person must confirm.

## The risks, in plain words

| Risk | Limit chosen | What remains |
| --- | --- | --- |
| Someone other than the person writes a goal and it starts | Switch off by default, per source; refused for shared notes; standard preset; caps; every start announced | With the switch on, anyone who can write to the source can start capped, standard-preset work in the person's name |
| A goal starts by accident | Announced at once with how to stop it; a longer phrase can be chosen | Some work may be done before the person sees the notice |
| An agent starts more agents | No agent session gets a source to write; Looptender's own text is never read as a goal | An agent a person runs with wide access can write the folder like any program |
| An agent shows the person a misleading link or sentence | Length limits, plain text, a fixed label, no markup | The person may still follow a bad address |
| Someone else answers the agent's question | Same confirmation as a goal; a reply has no authority over controls | With the switch on, a writer to the source can steer the work within the project |
| A new folder lands somewhere unexpected | Only directly in one home folder, never an existing folder, no links, path shown first | None known |
| Writing into a note loses the person's words | Appending only, at the end, a few times per run; to be tried first | Unverified; may rule out writing into a note |
| Looptender's own lines are taken for the person's | What is the person's is decided from Looptender's record of what it appended, never from the marking lines; a changed note needs a person's confirmation | A person who edits old text gets a review instead of an automatic start |

## Open choices

1. **The sentences** for rules A, B and C, the reach rule and the new-project folder: as written, or changed.
2. **Start without asking:** accept it with the limits above? Refuse it for shared notes, as proposed?
3. **The presence check** to turn the switch on (recommended), or the cooperative check alone.
4. **A notification's button** starting directly for a short goal, or always opening the review first (two clicks).
5. **What notices a goal:** only processes a person already runs, as proposed, or also a small service a person installs at setup as a reviewed step. The second needs its own sentence.
6. **The home folder's default,** `~/Looptender`, and `git init` by Looptender with no commit.
7. **`Project:` as the first line,** for both sources, and a new project when a goal says nothing.
8. **A follow-up while the loop works** becomes a reply (recommended), rather than waiting for the loop to finish or being refused.
9. **A text file:** two files with a progress file that reads as the conversation (recommended), or one file Looptender appends to, which changes "never writes the goal file".
10. **The headings** Looptender appends as the place to write: `Change` with an empty first item, and `Answer`.
11. **Numbers:** 5 result lines of 300 characters, one question of 1,000 characters, a 40-character folder name.
12. **How the result is seen:** (a), then (b), then (c) as an opt-in with its own design; (d) not offered.

## Undecided, whatever is chosen

- The Notes rules in draft pull request #1790. Writing into a note needs them.
- Serving a project's files to the phone, option (c): its own sentence and design.
- Windows: notifications, file ownership and links are not designed.
- Everything marked unverified above.
