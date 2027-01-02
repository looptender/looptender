# Starting a goal with less asking, and what comes back (design)

Status: **sentences 1, 2, 3 and 5 accepted on 2027-01-02, as written; [the fixes for the contradictions a review found](#contradictions-found-in-review) accepted on 2027-01-02, as written (rows i-a, 1, 2, 4 and 6, and row 3 in variant 3b); sentence 4 accepted on 2027-01-02 in variant 2; nothing here is built or released.** The four accepted sentences (rule A reworded, rule B's choice of a project by a first line, rule C with appending and agent-supplied text, and a new project's folder) and the accepted fixes are in `AGENTS.md`, and so is sentence 4. They permit what later pull requests build; they add no behaviour by themselves. Sentence 4, on what may start a new loop's supervisor after a confirmation outside Studio and what notices a goal, is accepted in variant 2 and is in [the reach rule](#the-reach-rule-what-starts-the-new-loops-supervisor). What is still true: none of it is built. The watching service, the click on the menu app or a notification, the tap in Telegram and the switch do not exist yet, and the "start without asking" switch waits on [choice 3](#choices), the presence check for turning it on. Findings marked **unverified** were not tried.

The direction this page works out, decided in substance and not yet as rule text:

1. **Telegram is optional.** It is for a person who wants pings or a tap from the phone, and no part of the ordinary flow.
2. **One click on the computer.** The default confirmation of a goal's review is a click on Looptender's menu app, or on a system notification it posts ("Start building Greeting page?"). Studio and a terminal still work.
3. **Start without asking.** A switch only a person turns on, off by default, for one source. With it on, the ready phrase as the last line of a goal is the confirmation, and there is no second act.
4. **What comes back goes where the person wrote.** Progress, results, the agent's question and the person's typed answer appear in blocks Looptender appends to the note or file, in the order things happened. The person's own text is never edited.

Points 3 and 4 open real risks. This page names them and proposes limits. It also covers what follows from them: where the result is and how a person sees it, where a project that does not exist yet goes, how a person continues a goal or asks a question in the same note or file, and what must be tested before a text file is promised the same experience as a note.

## The proposed sentences

Each is shown against the text `AGENTS.md` had before. Changed words are in bold in the "after" text. The "after" text of rules A, B and C and of the new project's folder is what this pull request puts into `AGENTS.md`; the reach rule has variant 2, accepted on 2027-01-02. Of the two amended sentences in the next table, the first was accepted on 2027-01-02 (row i-a below) and the second was withdrawn: that sentence is back to the wording on `main` (row i-b below).

### Sentences amended to agree

| Where | Before | After | Why |
| --- | --- | --- | --- |
| The fifth case, its first sentence | "…or confirms a review prepared from a goal a source offers, as described below." | "…or confirms a review prepared from a goal a source offers, or has turned on \"start without asking\" for that source, as described below." | Under the switch the ready phrase is the confirmation, and no review is confirmed |
| The fifth case, what a launch may create in a repository | "…and the progress file and marker file the first rule of this section allows." | "…and what the first rule of this section allows Looptender to write in a goal file or beside it." | Rule C now allows appended blocks and, where appending is off, a progress file; a goal file may be inside a project. A review found this widening contradicts the first Engineering sentence; see [fix i-b and fix 1](#contradictions-found-in-review) |

The rule on a person's reply was left as it is. It refuses a reply from an agent's session; text read from a note or a file cannot be checked that way, and rule C says it is delivered under that rule and carries no more authority than a reply has.

### Contradictions found in review

A review of the four accepted sentences against the rest of `AGENTS.md` found the points below. Each row gives the smallest change that removes the contradiction by narrowing what is allowed, never by widening it. The four accepted sentences stay word for word as accepted: every fix is a sentence added beside them or a change to another sentence.

**Accepted on 2027-01-02, as written: rows i-a, 1, 2, 4 and 6, and row 3 in variant 3b.** Their "after" texts are in `AGENTS.md`, character for character. Row i-b needed no approval: the sentence is as on `main`. Row 3a was not chosen.

| # | What contradicts | Where the fix goes | Before | After |
| --- | --- | --- | --- | --- |
| i-a | The fifth case says a coordinator is "started only when a person confirms a review…". Under "start without asking" no review is confirmed. This pull request amended that sentence, and the amendment was not on the page that was accepted | The fifth case, its first sentence | "…or runs `start` from an ordinary terminal, or confirms a review prepared from a goal a source offers, as described below." | "…or runs `start` from an ordinary terminal, or confirms a review prepared from a goal a source offers, **or has turned on \"start without asking\" for that source,** as described below." (as this pull request has it; with fix 2 the switch's own review is what "described below" points to) |
| i-b | This pull request also widened what a launch may write in a repository, to "what the first rule of this section allows Looptender to write in a goal file or beside it". That was not on the accepted page | The fifth case, the sentence on what a launch may create in a repository | "…and what the first rule of this section allows Looptender to write in a goal file or beside it." (this pull request) | "…and the progress file and marker file the first rule of this section allows." (as on `main`; with fix 1 nothing more is written in a repository, so no amendment is needed) |
| 1 | Rule C lets Looptender append blocks to "a goal file". `start --goal FILE` accepts a file inside a project repository, which the first Engineering sentence forbids editing, and its agent reads that file as its goal every turn, so it would read appended agent-supplied text as its goal | A new sentence right after rule C | (no sentence) | "**Looptender appends only to a goal file or note that is outside every project repository, in a place the person set aside for goals, and never to a file an agent is told to read as its goal; for a goal file inside a repository, or one its agent reads, it writes only that loop's progress file beside it.**" |
| 2 | Under the switch there is no review, yet the fifth case says "the session gets no permission, writable folder or instruction the review did not show" | A new sentence right after rule A | (no sentence) | "**Under \"start without asking\", the review the person read when they turned the switch on stands in for the launch review: it shows the route, the standard preset's permissions and writable folders, the caps and the projects a goal there may choose, and a session started under the switch gets no permission or writable folder beyond what it showed, and no instruction beyond Looptender's fixed first message and the goal's own text, which nobody was shown before the start.**" |
| 3a | Rule C delivers text added after the newest block "under the reply rule". The reply rule is about a person's reply and refuses one from an agent's session; under the switch the text comes from whoever can write the source | The reply rule, one sentence added at its end | "…and is refused from an agent's session (a cooperative check). Details are in docs/operations.md." | "…and is refused from an agent's session (a cooperative check). **Text added to a goal file or note after Looptender's newest block is a person's reply only when a person confirmed it in a review, on a surface that may confirm a first goal; the ready phrase under \"start without asking\" never makes it a reply, and such text waits for that confirmation.** Details are in docs/operations.md." |
| 3b | The same contradiction, fixed so that the switch still does its work for a follow-up. Choose 3a or 3b | The reply rule, two sentences added at its end | "…and is refused from an agent's session (a cooperative check). Details are in docs/operations.md." | "…and is refused from an agent's session (a cooperative check). **Text added to a goal file or note after Looptender's newest block is a person's reply only when a person confirmed it in a review, on a surface that may confirm a first goal. Under \"start without asking\", added text that ends with the ready phrase is delivered once as further goal text for that loop, under the fixed heading of the goal's text and with the standing of the goal's first text, never as a person's reply: it carries no authority over controls, holds or caps, overrides nothing, not idle spacing either, rides only a wake Looptender sends anyway or, for a loop that has finished, the one start the switch allows for it, and is counted against the switch's caps on starts per device per day and per goal and against the loop's own cap on sends.** Details are in docs/operations.md." |
| 4 | Rule A accepts one click on the menu app. The menu rule says a menu opened at an agent's request carries no person authority, and rule A does not exclude it | The menu rule, in the rule on Looptender's reach | "…it shows state and notices, may pause and stop, and opens Studio only as a session that is refused every person-only action, until a person passes the presence check in that menu or quits it and opens it themselves;" | "…it shows state and notices, may pause and stop, **never confirms a goal's review, by a click in it or on a notification it posts,** and opens Studio only as a session that is refused every person-only action, until a person passes the presence check in that menu or quits it and opens it themselves;" |
| 6 | Rule B says a first line "can choose only among projects the person enabled, and otherwise chooses nothing". The new-folder sentence names a folder from the goal's first line | A new sentence right after the new-folder sentence | (no sentence) | "**Rule B's limit wins: a first line never chooses a folder. Where it names a project the person enabled, that project is used and no folder is created; otherwise the new folder's name is only a label made from that line, cut to letters, digits and hyphens, and it can name nothing outside the home folder.**" |

Rows 3a and 3b are two answers to the same point. Row 3b was chosen on 2027-01-02.

| | 3a | 3b |
| --- | --- | --- |
| A follow-up in the note while "start without asking" is on | Waits for a person's confirmation in a review, every time | Delivered without a second act, as more goal text |
| What the agent is told it is | A person's reply, once confirmed | The person's goal text, as plain text that grants no permission; never a person's reply |
| Who can cause it | Only a person who confirms | Whoever can write to that source, as for the first goal under the switch |
| Relative to rule C as accepted | Narrower: rule C would deliver it under the reply rule once "confirmed like a first goal", which under the switch is the phrase alone | Narrower: the same text is delivered, but without a reply's standing, without a reply's one privilege (overriding idle spacing), and counted against the switch's caps |
| What the switch is then for | First goals only | First goals and follow-ups |

Under 3b, the caps that count added text are the ones rule A already sets for the switch, starts per device per day and per goal, and the loop's own cap on sends. It adds no wake of its own for a loop that is working or waiting: it goes with the next wake Looptender sends anyway.

Two further points from that review need no rule text here:

- **The switch has only a cooperative check.** Turning on "start without asking" is refused from a BB thread or a supervised session by a cooperative check, while the fifth case says anything a review loosens beyond the standard preset needs the OS presence check. Whether the switch needs that check is choice 3 below, and it is still open. Until it is decided, the switch is not built.
- **With fix 1, a goal started with `start --goal FILE` keeps today's behaviour:** a progress file beside the goal file, and the goal file never written. Appending is for goals that come from a goal folder or a note, where the agent is sent a stored copy and never reads the file.

### Rule A: the confirmation

Before (accepted):

> The review of a coordinator launch may also be prepared from a goal that a source a person turned on for that device offers: the text of one file or note, which the review shows whole or with its length and a way to read all of it first. A source offers a goal when its last non-empty line is the ready phrase the person chose, or once after ten minutes without a change; reading that line prepares a review and decides nothing else. That review may be confirmed in the person's own local Studio session, from an ordinary terminal, or by one tap in the chat the person paired with Telegram; a button carries only a random single-use id, and a tap shows possession of the paired account, not presence. Such a launch gets the standard preset and nothing more, on every surface. One review is open per device at a time, reviews are capped per day, an unanswered review expires, and a changed or removed goal voids it. A confirmation from a BB thread or a supervised session is refused (a cooperative check), and so is one while the inbox is paused or the project has a standing stop. No check, daemon or source starts a loop nobody confirmed.

After (accepted on 2027-01-02, in `AGENTS.md`):

> The review of a coordinator launch may also be prepared from a goal that a source a person turned on for that device offers: the text of one file or note, which the review shows whole or with its length and a way to read all of it first. A source offers a goal when its last non-empty line is the ready phrase the person chose, or once after ten minutes without a change; reading that line prepares a review and, **except under the switch described next,** decides nothing else. That review may be confirmed in the person's own local Studio session, from an ordinary terminal, **or by one click on Looptender's menu app or on a system notification it posts on that device; where the person paired Telegram and turned that surface on, also** by one tap in that chat. A button **or notification** carries only a random single-use id; **a click shows someone at that device,** and a tap shows possession of the paired account, not presence. **A person may turn on "start without asking" for one source on one device. It is off by default, turned on only in the person's own local Studio session or from an ordinary terminal after a review that states what follows, and refused from a BB thread or a supervised session (a cooperative check). While it is on, the ready phrase as the last non-empty line of a goal in that source is the confirmation and no review waits; a goal without the phrase never starts this way. This does not show that the person wrote the phrase: whoever can write to that source can start work from it. Every such start is recorded with its source, the goal's digest and the time, and the person is told on the device and where they wrote.** Such a launch gets the standard preset and nothing more, on every surface **and under the switch**. One review is open **and one such start runs** per device at a time, reviews **and starts** are capped per day **and per goal**, an unanswered review expires, and a changed or removed goal voids it. A confirmation from a BB thread or a supervised session is refused (a cooperative check), and so is one, **and any start under the switch,** while the inbox is paused or the project has a standing stop; **an unknown outcome holds and is never retried**. No check, daemon or source starts a loop nobody confirmed **or, under the switch, whose goal does not end with the ready phrase, and no agent session Looptender starts is given a source's folder or note to write**.

### Rule B: what is read

One clause is added, for [choosing a project](#where-a-new-project-goes).

Before (accepted), second sentence:

> It reads the content of a text file there when the file is new or changed, to compare its last non-empty line with the ready phrase the person chose, and once more at the confirmation; that comparison decides only when a review is prepared, and never starts, grants or chooses anything.

After (accepted on 2027-01-02, in `AGENTS.md`):

> It reads the content of a text file there when the file is new or changed, to compare its last non-empty line with the ready phrase the person chose **and to see whether its first non-empty line names a project the person enabled**, and once more at the confirmation; **outside the "start without asking" switch** that comparison decides only when a review is prepared, and never starts **or grants** anything; **a first line can choose only among projects the person enabled, and otherwise chooses nothing**.

### Rule C: what Looptender writes back

Before (accepted):

> For a loop a person started from a goal file, Looptender may write that loop's one progress file beside the goal file, and in a goal folder its one marker file, from its own structured records only and never from transcript text; it never writes, moves or deletes the goal file, follows no link, and writes nothing else there.

After (accepted on 2027-01-02, in `AGENTS.md`):

> For a loop a person started from a goal file **or note**, Looptender may **append blocks of its own at the end of that file or note,** and in a goal folder **write** its one marker file, **one starter file at setup, and one fixed line in a file of its own beside a file it cannot read; where the person turned appending off, it writes that loop's one progress file beside the goal file instead. It only ever appends at the end of a goal file or note: it never changes, moves or removes anything already there, never replaces the file, and never moves or deletes it. It reads the content again just before it appends, and if the content changed it appends to the new content or holds, and never overwrites.** It follows no link, and writes nothing else there. **A block begins and ends with fixed lines that mark it as Looptender's, and may be followed by one fixed heading with a started list as the place for the person's next request or answer. What it writes comes from its own structured records and, in fixed places, from text the loop's agent supplies through a structured report: result lines (a short sentence, a path or a link), an answer, and one question for the person. Text an agent supplies is limited in length and number, has control and direction characters removed, is written as plain text, and is labelled as the agent's; Looptender never makes a link of it and never reads transcript text for it. Nothing Looptender wrote is ever read as a person's instruction, as a goal or as the ready phrase: what counts as the person's text is decided from Looptender's own record of what it appended, never from the marking lines. Text a person adds after Looptender's newest block, ending with the ready phrase, is a new request or an answer for the same project: confirmed like a first goal, then delivered once under the reply rule while the loop is working or waiting, or as a new goal revision when it has finished. Nothing is picked up from such text without the ready phrase.**

The accepted sentence says Looptender "never writes, moves or deletes the goal file". This proposal changes "never writes" to "only appends, never edits or moves what is above", for files as for notes, so that a text file gives the same experience as a note.

The part about a note also needs the Notes design's own rules (draft pull request #1790), which are not decided. Accepting this sentence does not accept them.

### The reach rule: what starts the new loop's supervisor

Before this change, only a launch confirmed in Studio could install a loop's user service and start its supervisor, and the list of exceptions ends "nothing else installs or starts looptender". A click on a notification, a tap, and a start under the switch all need something to start the supervisor.

The rule had four exceptions: the router service, a coordinator launch confirmed in Studio, Start at login for the menu app, and opening the menu app at an agent's request. Both variants change only the second one. The other three, and the sentences on a menu opened at an agent's request, stay word for word as they are; the "…" in the quotes below stands for them and must not be dropped when a variant is put into `AGENTS.md`.

Before (as on `main`), the second exception and the words around it:

> Four exceptions: … ; confirming a coordinator launch in Studio (the fifth case below) may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; a person may turn on Start at login for the menu app on macOS, … ; and on macOS an agent's session may ask Looptender to open the menu app, … ; nothing else installs or starts looptender.

**Accepted on 2027-01-02: variant 2, in `AGENTS.md`.** Variant 1 was the other one considered and was not chosen; the two differ only in what does the noticing. The accepted words were written against the rule as it stood with two exceptions, so two mechanical changes were made to fit the rule with four: "Four exceptions" reads "Five exceptions", and the word "and" before "turning a source on" is left out, because two more exceptions follow it in the list. No other word differs from what was accepted.

**Variant 1 (not chosen): only a process the person already runs.**

> Four exceptions: … ; **a coordinator launch confirmed as the fifth case below allows, on any of its surfaces or under its "start without asking" switch,** may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; **the noticing of a goal and the confirmation are handled only by a process a person already runs on that device (the menu app, Studio, the Telegram poller or a command in a terminal), and Looptender installs or starts nothing to do that;** a person may turn on Start at login for the menu app on macOS, … ; and on macOS an agent's session may ask Looptender to open the menu app, … ; nothing else installs or starts looptender.

In plain words: a goal confirmed outside Studio may start its loop properly. Nothing new is installed. A note written on a phone starts work only while the menu app, Studio, the poller or a terminal command is running on the computer; once Telegram is optional, that means the menu app must be open.

**Variant 2 (accepted): one small watching service, installed when a source is turned on.**

> **Five** exceptions: … ; **a coordinator launch confirmed as the fifth case below allows, on any of its surfaces or under its "start without asking" switch,** may install that loop's user service (launchd or systemd) and start its supervisor, so it survives a restart; **turning a source on, which only a person does in their own local Studio session or from an ordinary terminal after a review that shows it, and which is refused from a BB thread or a supervised session (a cooperative check), may install one per-user watching service for that device (launchd or systemd) that notices goals and does nothing else: it reads only what the folder rule allows, starts nothing except through a launch confirmed as the fifth case allows, and is removed when the last source on that device is turned off;** a person may turn on Start at login for the menu app on macOS, … ; and on macOS an agent's session may ask Looptender to open the menu app, … ; nothing else installs or starts looptender.

In plain words: turning a source on also installs one small background service for that person's account. It looks at the chosen folder or notes and offers what is ready, so a note from the phone works with no app open, also after a restart of the computer. It can start nothing by itself: a start still needs a confirmation, or the phrase under "start without asking". Turning the last source off removes it.

| | Variant 1 | Variant 2 |
| --- | --- | --- |
| A note from the phone starts work | Only while the menu app or another of the person's processes runs | Whenever the person is logged in on the computer |
| What is installed | Nothing | One per-user service, by a reviewed step a person takes |
| New reach | None | A fifth exception: one more thing Looptender may install, beside the router service, a loop's service and the menu app's start at login |
| With "start without asking" | Starts happen only while something is open, which limits surprise and also limits use | Starts can happen any time the computer is on, so the switch's limits carry the whole weight |
| After a restart | The person opens the menu app again, or set it to open at login | Nothing to do |

**Why variant 2.** The aim is that a person writes anywhere and the work starts. Under variant 1 that depends on an app the person must remember to keep open, and it fails silently when the app is closed. The service is narrow: it only notices, a person installs it in a reviewed step, and removing the last source removes it. The cost is one more thing running and one more exception in the reach rule. Under variant 2 the setup review must say plainly that goals are noticed whenever the person is logged in.

**An open question, not in the rule: refusing a menu an agent asked for.** The accepted words refuse turning a source on from a BB thread or a supervised session. A stricter variant would also refuse it from a menu an agent asked for, reading "refused from a BB thread, a supervised session and a menu an agent asked for (a cooperative check)". The rule already says such a menu carries no person authority and opens Studio only as a session refused every person-only action, so the stricter words would state that here too. They are proposed and need the owner's yes; it is [choice 15](#choices).

**Unverified** for variant 2: whether a per-user service may read a folder in iCloud Drive or the person's notes without a permission prompt that only an app can show, on current macOS. If it cannot, variant 2 works for plain folders only and the menu app is still needed for the rest.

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
| **An answer** | Text the agent supplies in a structured report, when the goal was a question | One per run; at most 1,000 characters |
| **A question** | Text the agent supplies in a structured report, when the loop is waiting for a person | One open question; at most 1,000 characters |

For agent-supplied text:

- It arrives only through a fixed report file in the loop's own folder, with named fields. Transcript text is never read for it.
- Control characters and hidden direction marks are removed. Line breaks inside a result line are removed.
- It is written as plain text under a fixed label, "The agent reports:" or "The agent asks:". Looptender adds no markup and makes no link.
- A link is kept only if it is `http` or `https` and fits the length. It is written as text. **Some apps turn any address into something tappable by themselves; Looptender cannot stop that.** The label tells the person the address came from the agent. An agent can report a misleading address, and this is the main risk of showing agent text at all.
- None of it is ever read back: not as an instruction, not as a goal, not as the ready phrase, not to decide anything.

### A question and its answer

A question follows the same flow as everything else. It appears in Looptender's block where it came up. Looptender then appends the heading `Answer`. The person writes under it and ends with the ready phrase on its own last line. The work continues in a new Looptender block below. While it waits, the loop is held for the person, as today.

- **An answer is sent only when the ready phrase is there.** There is no pick-up after a pause, and no "Looks ready?" question for an answer.
- The answer is delivered once as a reply under the existing reply rule. It carries no authority over controls, holds or caps, and is never read to decide anything.
- The reply rule today refuses a reply from an agent's session. A reply read from a note or a file cannot be checked that way, so the same honest statement applies as for the phrase: whoever can write to the source can answer. With "start without asking" off, the answer waits for the same one-click confirmation as a goal.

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

## One convention, in a note and in a file

A note and a text file work the same way and look the same. Each is one conversation, read from top to bottom in the order things happened.

### What the person writes

Whatever the person writes, a first goal, a change or an answer, is ordinary text, ended by the ready phrase on its own last line. The default phrase is `build it`.

- **No shape is asked for.** Decided on 2027-01-02: there is no numbered list. Looptender neither requires nor offers numbers or any other layout, and reads none to decide anything. A person who likes lists may write one; it is text like any other.
- **A first line `Project: name`** sends the conversation to an existing project a person enabled. No such line means a [new project folder](#where-a-new-project-goes).
- **The ready phrase is what sends it.** A change or an answer is never picked up without it.
- **"Looks ready?" after ten quiet minutes** is kept only for a first goal, and only while "start without asking" is off. That is the case where a person new to this forgets the phrase, and the question costs one click. It is never asked for a change or an answer, where a half-written line must not be sent. Dropping it altogether is an [open choice](#open-choices).

### What Looptender writes

- **It only appends.** It writes at the end of the note or file and never changes, moves or removes anything above, its own earlier blocks included.
- **A block** begins with one fixed line and ends with another, so a reader sees which lines are Looptender's. A block holds few lines: started and where, its own status lines for that loop, results or an answer, a question, done. Looptender does not append a line for every check.
- **The place to write next.** When a run finishes, Looptender appends the heading `Change` on a line of its own. When the agent asks something, it appends `Answer`. The person writes under the heading.
- **What counts as the person's text** is everything after the end of what Looptender last appended. Looptender knows where that is from its own record: the length and digest of the content up to that point. The marking lines decide nothing. So anyone who types a line that looks like a block's first line gains nothing by it, and a ready phrase inside a block is never a confirmation. A heading with nothing under it is not a request.
- **Confirmation** of a change is the same as for a first goal: a review and one click, or the phrase alone when "start without asking" is on.

### When the note or file is not as Looptender left it

| What happened | What Looptender does |
| --- | --- |
| The person wrote under the newest heading | Handles it |
| The person wrote after the newest block but not under a heading, or removed the heading | Handles it the same way: the heading is a convenience |
| The content changed between Looptender's read and its append | It never overwrites. It reads again and appends after whatever is there now. The person's new text is then above that block and is handled as the text after the previous block |
| Looptender's newest block is gone and everything before it is intact (an editor saved its older copy over it) | It appends that block again, once. If it disappears again, it holds and says so in Studio and on the device, and stops appending until a person looks |
| The person wrote somewhere above, edited earlier text, or deleted an earlier block | The content no longer begins with what Looptender recorded, so it can no longer tell its own lines from the person's by its record. Nothing starts by itself, also with "start without asking" on. The whole content is offered as a review a person must confirm; the review leaves out lines between marking lines, says the earlier text changed, and shows what would be sent. After a confirmation Looptender records the content as it is and carries on appending |
| The file was replaced by a sync tool's conflict copy | The copy is a different file and is treated as a new conversation only if it ends with the ready phrase after text Looptender never handled; the review shows its name |

### What happens, by the loop's state

| The loop is | What the new request becomes |
| --- | --- |
| Working, or idle with work left | A reply, delivered once with the next wake under the reply rule. The goal's revision does not change |
| Waiting for a person with a question | The same: a reply. This is how a question is answered |
| Finished | A resume with a new goal revision: the new request, with the earlier requests given as context and marked as earlier. Counted as a start against the day's cap |
| Held for a person for another reason (an unknown outcome, a refusal, a restriction, a stop or a pause) | Refused. One line is appended saying why and that the loop's own controls are needed |
| Gone (its folder or its records were removed) | Refused with a line. A new note or file starts fresh |

### What the agent receives

The new text, as the request. When it is a new revision, the earlier requests follow as context under a fixed heading, oldest first, all within the 64 KiB cap. The phrase lines and a `Project:` line are never included, and nothing Looptender wrote is.

### Caps

- Each confirmed change or answer counts as one review (12 a day per device). A change that becomes a new revision also counts as one start.
- Replies from a source are capped at the review cap as well, so a writer cannot flood a loop.
- Per round, three reviews with the phrase. The one review without the phrase exists only for a first goal.

### Worked example: a note, or a text file, after a question and a change

The same text is what a note in Notes and a file `greeting.txt` opened in TextEdit would show.

```text
Add a greeting page.
It greets the visitor by name.
Done when the example tests pass.
build it

— Looptender —
Started 14:02 on example-mac. Working in ~/Looptender/add-a-greeting-page.
The agent asks: Should the name come from the address or from a form?
Waiting for you.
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
Make the greeting depend on the time of day.
Keep the tests passing.
build it

— Looptender —
New request taken 16:10 (revision 2). Working.
— end —
```

The three pieces of text and the three phrase lines are the person's. The blocks, and the heading lines `Answer` and `Change`, are appended by Looptender. Nothing above the end was ever changed.

### Worked example: a question about an existing project

A question is a goal whose result is an answer. There is one phrase and one path: the note is handed to an agent, under the same confirmation, preset and caps as any goal.

```text
Project: example-app
What is the status of this project?
build it

— Looptender —
Started 09:15 on example-mac. Working in the project example-app.
Looptender's own records: no other loop for this project is running; last check 09:15.
The agent answers: The main branch builds. Two tasks in the plan are open: the sign-in page and its tests.
Done 09:19. The agent says the goal is complete; Looptender did not check the work.
— end —

Change
```

- The answer comes back as agent-supplied text, under the same sentence and limits as result lines and questions.
- Looptender's block may always include its own structured status lines for that loop and project. They come from its records, not from an agent.
- Because it is a goal, the agent has the standard preset and could change files. Nothing here guarantees that a question changes nothing; the person sees what the agent reports and what Git shows.

A possible later option, not part of this proposal: a person could ask for a read-only run, in which the agent is given no permission to write. It would need its own way to be asked for and its own sentence.

## Text files: the same experience as Notes

**Built so far:** a first part, [the file source as built](goal-inbox.md#the-file-source-as-built), checked with offline fixtures only. It differs from this section in one way, after experiments 2 to 5 below were tried once with TextEdit on macOS: an open window never showed a line appended from outside, and saving over it removed the line. So **two files are the default**, the goal file and the progress file beside it, and one file is a choice a person makes when turning the folder on, with that warning shown first. With one file, a change or an answer written below Looptender's block is recognised; delivering it is not built. With two files nothing added to the goal file after the start is read: the rule for that is not written yet. The rest of this section is the design as first written.

The text-file case is not a lesser variant. It is one watched folder, the twin on disk of the Notes folder, with one file per conversation and the same shape in the file itself.

Decided on 2027-01-02, after [what was observed in TextEdit](#what-was-observed-in-textedit): the default for a folder of text files is two files, and one file that reads as the conversation is something a person chooses, with a warning. Notes are not covered by those observations.

| | One file that reads as the conversation (a person's explicit choice) | Goal file and a separate progress file (the default for text files) |
| --- | --- | --- |
| When | Only where the person chose it for the folder, after a warning about stale windows and conflicting saves | Unless the person chose appending |
| How it reads | As the worked example above | The goal file holds the person's text; the progress file beside it holds Looptender's lines |
| What Looptender writes in the goal file | Appends at the end only | Nothing |

### Plain text first

TextEdit saves rich text (`.rtf`) by default, and the accepted page reads only `.txt` and `.md`. The proposal is plain text first:

- **A starter file.** Setup puts one file in the watched folder, a `.txt` with one short example of a goal in plain text and the ready phrase on its last line. Opening or duplicating it in TextEdit stays plain text, so nobody has to find Format, then Make Plain Text.
- **An `.rtf` file is noticed by its name and never opened or modified.** Looptender answers it with one fixed line in a `.txt` of its own beside it, saying how to make the file plain text. It writes that line once per file.
- **Appending to rich text is not offered.** In the [observation below](#what-was-observed-in-textedit), a line appended to an `.rtf` landed outside its formatting. Appending properly would mean writing inside the formatting codes, before the closing brace, in a file whose structure another program owns. That is editing, not appending. Reading rich text is a later option and is not designed here.

### What must be tested before this is promised

Experiments 1 to 5 were run once on 2027-01-02 with TextEdit; [what they showed](#what-was-observed-in-textedit) is below the table. Experiments 6 to 9 were not run.

| # | Experiment | What it decides |
| --- | --- | --- |
| 1 | Open the starter `.txt` in TextEdit, type, save. Duplicate it and save the copy | Whether the file stays plain text and keeps its `.txt` name |
| 2 | With a file open in TextEdit and **no unsaved edits**, append a line to it from Terminal | Whether TextEdit shows the new text by itself, and how soon |
| 3 | With a file open and **unsaved edits**, append a line from Terminal, then save in TextEdit | Whether TextEdit warns that the file changed, keeps both, or silently saves its older copy over the appended line |
| 4 | Repeat 3 with autosave: type, wait without saving, append from Terminal | Whether autosave writes the older copy over the appended line, and whether Versions keeps the lost text |
| 5 | Repeat 2 to 4 with the folder in iCloud Drive | Whether sync adds a delay, a conflict copy or a second prompt |
| 6 | Edit the same file in the Files app on a phone while it is open in TextEdit on the computer | What each side shows, and whether a conflict copy appears |
| 7 | Save a file on the phone and time how long until the computer's folder has its final content | How late a start can be, and whether a half-arrived file is ever readable |
| 8 | Set up the same folder on two computers within a minute | How long the marker file takes to reach the other computer, which is the window in which both would watch |
| 9 | Repeat 2 to 4 with one other common editor | Whether the answers are TextEdit's or general |

What Looptender does whatever the answers are: it never overwrites, it reads again just before it appends, it appends a lost block once more and then holds, and a changed beginning always needs a person's confirmation.

### What was observed in TextEdit

Observed once on 2027-01-02, on macOS 26.4 (25E246) with TextEdit 1.20 (415), in two scratch folders with fictional content: one ordinary folder and one in iCloud Drive. A line was appended to each file from outside TextEdit while the file was open in it. These are observations on one computer with its existing TextEdit settings, not guarantees.

| # | Observed | What it means |
| --- | --- | --- |
| 1 | The starter `.txt`, and a duplicate of it, were saved as plain text and kept the `.txt` name | The starter file works |
| 2 | With no unsaved edits, the appended line was on disk at once, and the open window still showed the old content 6 seconds and 329 seconds later. Closing the window kept the line | An open window does not show what Looptender appends |
| 3 | With unsaved edits, saving brought a warning that the file was changed by another application, with three choices. It came in every trial | There is no automatic merge |
| 3, Save Anyway | The file on disk had the editor's text, without the appended line | The appended line is lost from the file |
| 3, Revert | The file on disk and the window had the appended line, and the unsaved edit was discarded from the document | The person's unsaved words are lost from the file |
| 3, Save As | The new file had the editor's text. The original lost the appended line as well, and its modification time went back to the value before the append | The appended line is in neither file |
| 4 | TextEdit saved by itself about 30 seconds after an edit. A line appended after that save stayed on disk and did not appear in the window 9 and 40 seconds later. A line appended before it brought the same warning, for autosave, with the same three choices and the same results for Save Anyway and Save As | Autosave does not make the window current |
| 4, Versions | The warning says the other text is kept as a version. The version browser showed only the current document | Recovery from Versions is not verified |
| 5 | In the iCloud Drive folder: the same stale window, the same warning, autosave after about 30 seconds, no extra prompt and no conflict copy. The file's status was "Waiting to Upload" | The local behaviour is the same. What happens after upload, and on a second device, is **not verified** |
| Rich text | A new TextEdit document was rich text by default and was saved as `.rtf`. A line appended to it landed after the closing brace of the formatting, and did not appear in the window | Appending to an `.rtf` file puts text outside its structure |
| The ready phrase | Typing `build it` at the start of a line became `Build it` | The phrase is still recognised: the comparison as built ignores case, treats runs of spaces as one, and allows one full stop or exclamation mark after the phrase |

Not observed: switching to another app and back, a second editor (experiment 9), and the experiments with a phone or a second computer (6 to 8).

**Consequence, decided on 2027-01-02.** For a folder of text files the default is two files with one writer each: the goal file, which only the person writes, and the progress file beside it, which only Looptender writes. Appending to the goal file itself is an explicit choice a person makes for a folder, shown with a warning that an open window goes stale and that two of TextEdit's three choices at a conflict lose Looptender's lines. Looptender leaves `.rtf` files untouched: it never opens, appends to or modifies one, as [plain text first](#plain-text-first) says. The rule text is unchanged: rule C allows both, and speaks of a person turning appending off; which of the two a folder starts with is a setting, not a permission.

### iCloud Drive and two devices

A watched folder in iCloud Drive makes the same files reachable from the phone's Files app. Sync delay matters in three places:

- **A goal arrives late.** The block's first line states when the file was saved and when it was started.
- **The marker file,** which names the one device that watches, reaches another computer only after a sync. Two computers set up within that delay could both watch for a while. The accepted page states this window and it stays.
- **Looptender's appended block** reaches the phone after a sync, so a person on the phone may write before they see it. The rule for changed content covers it: Looptender appends after whatever is there and never overwrites.

## The risks, in plain words

| Risk | Limit chosen | What remains |
| --- | --- | --- |
| Someone other than the person writes a goal and it starts | Switch off by default, per source; refused for shared notes; standard preset; caps; every start announced | With the switch on, anyone who can write to the source can start capped, standard-preset work in the person's name |
| A goal starts by accident | Announced at once with how to stop it; a longer phrase can be chosen | Some work may be done before the person sees the notice |
| An agent starts more agents | No agent session gets a source to write; Looptender's own text is never read as a goal | An agent a person runs with wide access can write the folder like any program |
| An agent shows the person a misleading link or sentence | Length limits, plain text, a fixed label, no markup | The person may still follow a bad address |
| Someone else answers the agent's question | Same confirmation as a goal; a reply has no authority over controls | With the switch on, a writer to the source can steer the work within the project |
| A new folder lands somewhere unexpected | Only directly in one home folder, never an existing folder, no links, path shown first | None known |
| Writing into a note or file loses the person's words, or Looptender's lines | Appending only, at the end, a few times per run; never overwriting; a lost block appended once more, then a hold; nine experiments to run first | Unverified; may make two files the default for text files, or rule out writing into a note |
| A question changes something | None: a question is a goal, with the standard preset | The agent may change files when asked only a question. A read-only run is a possible later option |
| Looptender's own lines are taken for the person's | What is the person's is decided from Looptender's record of what it appended, never from the marking lines; a changed note needs a person's confirmation | A person who edits old text gets a review instead of an automatic start |

## Choices

| # | Choice | State |
| --- | --- | --- |
| 1 | The sentences | Rules A, B and C and the new project's folder accepted on 2027-01-02, as written. [The fixes found in review](#contradictions-found-in-review) accepted on 2027-01-02: rows i-a, 1, 2, 4 and 6, and row 3 in variant 3b. The reach sentence: variant 2 accepted on 2027-01-02 |
| 2 | Start without asking, with its limits | Accepted, in rule A. Refusing it for notes that report they are shared is this page's proposal, used as written when it is built |
| 3 | The presence check to turn the switch on | Open. The switch has only a cooperative check today, while other loosening needs the OS presence check; the switch is not built until this is decided |
| 4 | A notification's button starting directly for a short goal, or always opening the review first | Open |
| 5 | What notices a goal: only processes a person already runs, or one small watching service (recommended) | One small watching service (variant 2) accepted on 2027-01-02, in the reach rule |
| 6 | The home folder's default, `~/Looptender`, and `git init` by Looptender with no commit | `git init` with no commit is accepted, in the new sentence. The default name is open |
| 7 | `Project:` as the first line, and a new project when a goal says nothing | Accepted, in rule B and the new sentence |
| 8 | A follow-up while the loop works becomes a reply | Accepted, in rule C. Under "start without asking" it is delivered as further goal text and never as a reply (row 3b, accepted on 2027-01-02) |
| 9 | A text file is one file that reads as the conversation; two files only when a person turns appending off | Both are allowed by rule C. Decided on 2027-01-02, after [what was observed in TextEdit](#what-was-observed-in-textedit): two files are the default for text files, and appending to the goal file is a person's explicit choice, shown with a warning |
| 10 | The headings `Change` and `Answer` | A fixed heading is accepted, in rule C. On 2027-01-02 the numbered-list convention was dropped: the heading is a plain line with no started number, and a person writes ordinary text. Rule C still says the heading comes "with a started list"; those words are as accepted and are not changed here. The two heading words are this page's proposal |
| 11 | Numbers: 5 result lines of 300 characters, one question and one answer of 1,000 characters, a 40-character folder name | Open; rule C says only that agent-supplied text is limited |
| 12 | How the result is seen: the folder, then links the agent reports, then an opt-in page with its own design; no public tunnel | The folder's path and agent-reported links are allowed by rule C. Serving a page is open and needs its own sentence |
| 13 | "Looks ready?" kept for a first goal only while "start without asking" is off | Rule A keeps the one question after ten minutes. Limiting it to a first goal is this page's proposal |
| 14 | Plain text first: the starter file, and one fixed line beside an `.rtf` file | Accepted, in rule C |
| 15 | Turning a source on is also refused from a menu an agent asked for | Open. Proposed as a stricter variant of the reach sentence; not in the rule |

## Undecided, whatever is chosen

- The Notes rules in draft pull request #1790. Writing into a note needs them.
- Serving a project's files to the phone, option (c): its own sentence and design.
- Windows: notifications, file ownership and links are not designed.
- Everything marked unverified above.
