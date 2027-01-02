# A folder that picks up goals

Status: **rules A, B and C accepted on 2027-01-02, and reworded the same day; nothing here is built or released.** The wording now in `AGENTS.md` is in [starting a goal with less asking, and what comes back](goal-start-and-return.md), which changes four things on this page: a click on the menu app or a notification also confirms and the Telegram tap is something a person turns on; a person may turn on "start without asking" for a source; Looptender appends its lines to the goal's own file or note instead of never writing it; and a goal may name a project in its first line or get a new folder. Where the two pages differ, that page and `AGENTS.md` win. The sentences quoted below are the first wording. The three sentences under [sentences in AGENTS.md](#sentences-in-agentsmd) are now in `AGENTS.md`, with three existing sentences amended to agree with them. They permit what later pull requests build; they add no behaviour by themselves. The three passages the Notes design proposes (rules D, E and F, in draft pull request #1790) are separate proposals and are not decided. Findings marked **unverified** were not tried. This page refers to `looptender start --goal`, which is in pull request #1788 and not merged.

The aim: write a goal anywhere, and Looptender picks it up and builds it. This page designs one mechanism for that, the **goal inbox**, with two parts:

- **The core**, which is the same for every source: it takes an offer of a goal, shows a person a start review, takes their confirmation, and starts the loop.
- **Sources**, which notice a goal and offer it. This page defines the **file source**: a plain folder a person chose, where they save a text file. The folder may be in iCloud Drive, Dropbox or any other synced folder, so a phone works too. The Notes source is designed separately, on the same core, in draft pull request #1790 (`docs/design/notes.md`).

A start stays a person's confirmation. No source and no check ever starts a loop by itself.

## The experience

1. Once, a person chooses a folder and a project for it.
2. They save a text file into that folder, from any device and any editor, and end it with a line that says `build it`.
3. Looptender on the computer notices that line and offers a start review at once.
4. The person confirms: a tap in their paired Telegram, a click in Studio, or a typed `yes` in a terminal.
5. A headless agent works. Progress goes to a file beside the goal.

### How many acts

| When | Acts |
| --- | --- |
| Set up, once (Telegram already paired) | 3: run the setup, choose the folder and the project, confirm the setup review |
| Each goal, after the file is saved with the ready phrase as its last line, confirmed in Telegram | 1: the tap. 2 if the goal is long and the person asks for the rest first |
| Each goal saved without the phrase | the same, after ten quiet minutes, on a review that asks "looks ready?" |
| Each goal, confirmed in Studio | 2: open the waiting review, confirm |
| Each goal, confirmed in a terminal | 2: the command that shows the waiting review, `yes` |
| Watch progress | 0 more if the folder is open; the file is beside the goal |

Not counted: pairing Telegram (existing steps), and keeping a Looptender process running on the computer (see [who notices](#who-notices)).

## The core

### What a source gets from the core

A source is a small piece of code that knows one place goals come from. The core gives every source exactly these eight things, and nothing else.

| # | What | How the core provides it |
| --- | --- | --- |
| 1 | **An offer.** | The source hands over: its own name, the device's name, a project key, the goal text, and an opaque reference only the source understands. The core stores the reference and never reads it, shows it, or sends it anywhere. |
| 2 | **A button that carries only an id.** | Each review gets a random, single-use id of at least 128 bits. A button, a Studio link and a terminal command carry that id and nothing else: no path, no project, no goal text. |
| 3 | **Voiding.** | A source may declare its open offer void, with a reason from a closed list (`changed`, `removed`, `source_off`; the core itself adds `project_not_enabled` and `project_stopped` when a confirmation is refused for those reasons). The review is withdrawn where it was shown, and the person is told why in the same place. A tap on a void review starts nothing and says why. |
| 4 | **Expiry and caps.** | An unanswered review expires. One review is open per device at a time. Reviews are capped per day. The source is told when its offer expired, was voided, was declined or was started, so it can delete what it kept. |
| 5 | **The whole goal readable before the confirmation.** | See [the review](#the-review). |
| 6 | **The start.** | With the same review, checks and caps as a coordinator launch confirmed in Studio (only a launch confirmed there may install the loop's user service): standard preset only, one launch at a time per device, capped per day, refused while a stop or pause stands, an unknown outcome holds the loop and is never retried. |
| 7 | **A signal when the loop has started,** | with the loop's name and state folder, so the source can record which goal belongs to which loop. |
| 8 | **A project choice limited to what a person enabled.** | The source passes a project key. The core accepts it only if a person enabled that project for that source on this device. Anything else is refused, not guessed. |

### When a goal is ready

One rule for every source, a note or a file, so a person learns it once. The sign that a goal is ready is in the goal itself.

**The goal is ready when its last non-empty line is the ready phrase alone.** The default phrase is `build it`.

- The comparison ignores case, spaces around the line, and one final `.` or `!`. Nothing else on the line is allowed: "now build it" and "- build it" do not count.
- The review goes out at the next look, with no quiet wait. Writing the phrase last is the person saying they are done.
- The phrase line is not part of the goal. The review shows the goal without it, and the agent never sees it.
- A person may choose another phrase at setup. It must be 2 to 40 characters on one line.

| Phrase | For | Against |
| --- | --- | --- |
| `build it` (recommended) | Short, easy on a phone, reads like what it does | Could be the honest last line of a goal. The cost is one unexpected review, which starts nothing |
| `ready to build` | Less likely to be written by accident | Longer to type on a phone |
| `/go` | Cannot be mistaken for prose | Looks like a command; autocorrect on a phone may change it |

**A forgotten phrase does not fail silently.** A goal without the phrase, unchanged for **ten minutes**, gets **one** review that asks "Looks ready?", with **Start** and **Not yet**. Ten minutes is long enough that a pause while writing rarely triggers it, and short enough that the person still remembers the goal. After Not yet, or after that review expires, the goal is not offered again until it ends with the phrase.

**Any change after a review voids it.** The source checks at the confirmation, and a changed goal starts nothing.

**What reading the last line means.** Looptender reads a goal's text to show it, and now also compares its last line with a phrase the person chose. That comparison decides only when a review is prepared. It never starts anything, grants anything or chooses a project, route or permission. The person's confirmation still decides. Rules A and B say this in those words.

### An offer's life

```text
offered -> reviewing -> confirmed -> started
                |            |-> outcome unknown (held for a person, never retried)
                |            \-> failed (a structured, definite "nothing started")
                |-> declined
                |-> expired
                \-> void (changed, removed, source off)
```

- **Offered.** A source offers a goal when it is [ready](#when-a-goal-is-ready). The core checks the offer: the source is on, the project is enabled for it, the text is valid UTF-8, not empty and within the size cap, and the day's cap on reviews is not used up. A refused offer is recorded with its reason and shown nowhere else.
- **Reviewing.** The core prepares the launch review as Studio does today: preparing writes nothing to the project and starts nothing. It fixes the review's id and a digest over everything the review shows (goal text, project, route, preset, limits, device). Offers that arrive while a review is open wait in order.
- **Confirmed.** The confirmation names the id. The core checks it is unused and unexpired, asks the source whether the offer still stands, builds the review again and compares the digest. If the route, the project's settings or the goal changed, nothing starts and a new review follows.
- **Started, outcome unknown, or failed.** The launch is the existing one. An unknown outcome holds the loop for a person, counts against the day's launches, and is never retried. The offer is closed and never offered again. An offer is **failed** only when a structured result says definitely that nothing started; anything else that is not a confirmed start is an unknown outcome. A failed offer is closed, its goal text is deleted, and it is not offered again.

An offer is kept in Looptender's own folder, never in the project and never in the inbox folder. The goal text is deleted when the offer is declined, expires, is voided or failed. A started offer's text is kept as that loop's goal.

How the record is kept, as built:

- **One record per device**, `goal-offers.json`, in Looptender's own state folder for the user, with its own version number. A record of another version, or one that cannot be read, is refused and left as it is. It is not part of any loop's saved state.
- **Text is kept only while it is needed.** The cleaned goal text is in the record while the offer waits, is under review or is confirmed. It is removed when the offer closes in any way: declined, expired, voided, failed, started, or ended with an unknown outcome. A closed offer keeps its digest, which is what "unchanged content" is compared with, and its review count. The source's reference is removed when the offer closes. A refused offer is recorded with its reason and no text.
- **The stored text must still match.** Each time the record is read, the text of every open offer is compared with its recorded digest and length. An offer whose text no longer matches is voided with the reason `record_changed`, its text is removed, and it is never shown or confirmed.
- **A terminal review also expires after 60 minutes.** A command that ends without an answer puts the offer back to waiting; a command that was killed leaves the review to expire, so the device's one open review is never held for good.
- **A confirmed offer found with no outcome is unknown.** The command that confirms keeps the record locked until the start has ended, so a later reader that finds an offer still "confirmed" knows the outcome was lost.
- **At most 20 offers wait** for a review on one device. The last 200 closed offers and 50 refusals are kept, all without text. An offer that ended with an unknown outcome is never among those removed, because it carries the notice a later review must show. When an older closed offer is removed, its reviews are added to a count kept per goal, so the per-goal limits do not depend on how many offers are kept.
- **Size.** A new offer is refused while the record is over 4 MiB. A save that closes an offer is not refused for size; closing removes text, so it only makes the record smaller. A changed goal voids its earlier offer even when the new offer is refused by admission (the source is off, goals are paused, the project is not enabled or is stopped, or a cap is reached), because the content did change. Only the waiting limit is different: that check comes before the earlier offer is voided, so an offer refused for the waiting limit changes nothing.

### The goal is a copy

The loop gets the goal **as the review showed it**. The core keeps its own copy and the loop reads that copy. A later change to the file does not reach the agent.

This differs on purpose from `looptender start --goal FILE`, where the agent reads the person's own file every turn. There the person typed the command in their own terminal, in their own project. Here the folder may be written by others (see [who can write](#who-can-write-to-the-folder)), so what the person confirmed must be exactly what the agent gets.

To change a running goal, a person uses the loop's own controls, or saves a new file.

### The goal is sent, not referenced

`start --goal` tells the agent where the person's file is, and the agent reads it. That works for a file inside the project. It does not work for a goal that lives outside the project, such as a note's text or a file in an inbox folder: a headless Claude Code cannot read there without a rule for that file, and `start --goal` refuses such a goal where no rule can be written. A read rule is the wrong tool here.

For these sources the goal's text is part of the loop's own prompt.

| Question | Answer |
| --- | --- |
| What is stored | The goal text exactly as the review showed it, in one file, `goal.md`, with its SHA-256 and the time it was captured recorded beside it |
| Where | In the loop's own folder among Looptender's files, private to the user. Never in the project, never in the inbox folder |
| When it is captured | Once, at the confirmed start, from the offer the person confirmed. If the digest differs from the reviewed one, nothing starts |
| Size | At most 64 KiB, the inbox cap. A longer goal is refused with the reason |
| How it reaches the agent | In the first message, inside the goal context, under a fixed heading that says it is the person's goal as confirmed, as plain text. Later wakes carry the short form that names the revision, as they do today when a goal is unchanged. The full text is sent again when the agent's conversation is new or was summarized, and after a move to another route |
| How the review shows it | The same text: whole when short, otherwise its first lines, its length, and a way to read all of it. The review's id is bound to its digest |
| How a changed goal gets in | Only by a person's confirmed act: a new confirmed start, or a resume that shows a review of the new text and records a new goal revision. Editing the note or the file after the start changes nothing for the running loop |
| What the agent needs | No access outside the project, on any route. No read rule is written |

This needs a new configuration key that names the stored text, and a change to how a wake is composed so the text rides in the goal context. Recording the digest with the goal may need a saved-state field, which gets its number when this is built. None of it is in `start --goal` (#1788).

It adds nothing to a prompt that is meant to change what an agent is willing to do: the text is the person's task, as the short task `init` already puts in a first message is.

### The review

The review is the coordinator launch review, produced as plain text so every surface shows the same thing. It shows:

- the source, the device, and for a file its name and age ("saved 3 hours ago");
- the project, by the name the person gave it;
- the route, the permissions and writable folders of the standard preset, and the limits;
- the goal: **whole** when it is short (up to 1,500 characters), otherwise its first lines (at most 12 whole lines within 1,500 characters), its length in lines and characters, and a way to read the rest before confirming;
- the caps, and that an unknown outcome holds.

Goal text is always shown as plain text, never as markup, links or buttons. **The text shown is the text sent.** Before anything else the core makes one cleaned text: line ends become plain line ends (including the Unicode line and paragraph separators); control characters, every invisible format character (zero-width characters, the byte-order mark, the soft hyphen, direction marks, the tag characters) and these other characters that draw nothing are removed: the variation selectors (U+FE00 to U+FE0F and U+E0100 to U+E01EF), the combining grapheme joiner (U+034F) and the Hangul fillers (U+115F, U+1160, U+3164, U+FFA0); blank lines at the start and white space at the end are dropped. That cleaned text is what the review shows, what is stored, what the digest covers and what the agent receives. The review says how many characters were removed. Removing zero-width joiners and variation selectors can change how some emoji and some scripts are drawn; that is accepted so that a review cannot hide text.

| Surface | How the review appears | How it is confirmed | Reading the rest of a long goal |
| --- | --- | --- | --- |
| Telegram (paired chat) | A message from the poller | A **Start** button | A **Show all** button sends the rest as plain messages |
| Studio (the person's own local session) | An entry under Needs you | The review's own Confirm | Shown in full |
| Terminal | `looptender goals review` prints it | Typing `yes` | Printed in the review |

Every surface confirms the same offer with the same id, and the first valid confirmation wins. The others then say it was already answered.

**A review lasts 60 minutes** in Telegram and Studio, longer than Studio's usual time because the person may be away from the computer and confirming a stale review is refused anyway. A terminal review lasts while the command waits.

### The terminal review, as built

`looptender goals review` shows the next waiting goal in a terminal and starts its loop on a typed `yes`. One source offers goals to it, [the folder of text files](#the-file-source-as-built); it is checked with fixtures only.

- It is refused from a BB thread or a supervised session, when its output is not a terminal, and when the terminal cannot throw away what was typed before the question (cooperative checks).
- The review lists the permissions first, then where the goal came from, the project and the route, then the first message in full, exactly as the agent receives it, and the limits. The goal is the last part of that message and is shown there once: whole, or its first lines with `goal` to read all of it. Any answer but `yes` declines the goal.
- Everything the review prints is plain text with nothing that controls a terminal. The goal was cleaned when it was offered. If the part Looptender adds (the working agreement, shared rules, memory and away lines) holds a character that draws nothing or controls a terminal, or a line end a terminal shows differently, no review is opened and the goal keeps waiting: the message sent is always the message shown, so it is not cleaned for display and sent as it was.
- The review says the supervisor runs in the background after the command ends. That start follows a person's typed `yes` in their own terminal, as `looptender start` does.
- On `yes` the loop is set up with the standard preset. The confirmed text is stored in the loop's state folder with its digest, [as every goal text is](../goals.md#the-goal-in-the-persons-own-words), and the first message the loop saved must match the one shown, word for word, or nothing starts. The preview is put together in a scratch folder, so it needs nothing in the state folder before the `yes`.
- A start takes a place in the device's record of coordinator launches, the one Studio uses, with the same lock and the same format: one launch at a time and six in 24 hours, counted across Studio, `start --goal` and this command. The command checks before it shows a review, and a refusal there leaves the goal waiting and uses none of its reviews. It checks again after the `yes`, before anything is written; a refusal then returns the goal to waiting, and that review is counted. The launch lock is not held while a person reads, so a review never blocks a launch from Studio.
- A start that ends without a clear result is recorded as unknown in both records, counts against the six, holds the loop for a person and is never retried. `start --goal` holds its loop the same way. If the hold itself cannot be written, the command says that the agent may be running and how to stop it, and the launch record says the loop could not be held.
- Studio reads a terminal start left started or unknown as that loop's latest launch, and says it was started from a terminal.
- Studio's own launch review does not take an offered goal yet. It builds its loop without `goal_text_file`, so a goal is confirmed there only once that review can show the same first message.

### Caps

| Cap | Proposed value | Why |
| --- | --- | --- |
| Open reviews per device | 1 | One thing to decide at a time; a tap can never be for the wrong goal |
| Reviews per day per device | 12, where a day is the last 24 hours | A folder others can write must not be able to flood the chat |
| Reviews per goal | 3 with the phrase, 1 without, counted apart, so at most 4 in all | A goal that is declined or expires three times is left alone until a person starts it by hand. A goal without the phrase is asked about once |
| Launches | The existing coordinator launch caps: one at a time per device, capped per day | One set of caps for every way a coordinator starts |
| Goal size | 64 KiB | Matches Notes; a goal is a page, not a document |

A cap that is used up refuses new offers until enough earlier reviews are more than 24 hours old, and tells the person once, not once per file.

### Details the core fixes

These follow from the rules above and are how the core's package decides. Each has a table test.

- **A goal's identity is its source and its file, not its content.** The counts per goal are kept under the source's name and the file's identity as the source gives it, so editing a goal does not reset them.
- **Never retried holds for the goal, not only for one offer.** A goal whose start ended with an unknown outcome or failed is not offered again while its content is unchanged. After the content changes it may be offered again, marked as needing a person: it starts only on a person's own yes in a review, never from the ready phrase alone, whatever switch is on. When the earlier outcome was unknown, the offer also carries a fixed flag that the earlier start may still be running; the review shows one fixed sentence saying so, the review's digest covers it, and a confirmation is refused if the review did not show it. An unknown outcome also holds for a person. A goal that started is never offered again.
- **A confirmed offer with no recorded outcome** (the process ended between the confirmation and the launch's result) reads as outcome unknown when it is next loaded, and never launches again.
- **The day's count cannot be freed by the clock.** Reviews stamped in the future, or with no time, count against the day.
- **A clock set back does not extend a review.** The review records when it opened; a confirmation at a time before that is refused. While the clock stays before the opening, the review neither confirms nor expires; that is accepted, since it ends when the clock is right again.
- **A refused confirmation does not keep the one open slot.** When the project is no longer enabled or has a standing stop, the review is void with that reason. A paused inbox leaves the review open, since a pause is lifted.
- **A stopped or paused goal uses no review.** An offer for a project with a standing stop, or while the inbox is paused, is refused when it is offered, with that reason, before any review opens, so it uses neither the goal's count nor the day's.
- **Readiness is the core's own finding.** A source does not tell the core that a goal is ready; the core reads the phrase, the quiet wait and the counts itself, and refuses a phrase that is not allowed.
- **The ready phrase** may not contain any character the cleaning removes. Runs of spaces and a non-breaking space inside the line count as one space.
- **Surfaces the code refuses for now.** The Telegram tap is in rule A, but what may start the new loop's supervisor after a tap is not decided, so the core refuses that surface with a fixed reason until that sentence is accepted. A click on the menu app or a notification, and the ready phrase as the confirmation under a "start without asking" switch, are proposals; the core takes the surface and the switch as inputs and refuses them until their rule text is in `AGENTS.md`.

### What a confirmation proves

A tap in Telegram proves that someone holding the paired Telegram account pressed the button on an unexpired review. It does not prove a person, and it does not prove presence at the computer. This is the same strength as [Resume from Telegram](../telegram.md#what-resume-from-telegram-proves-and-what-it-does-not), and it is why:

- nothing beyond the standard preset is ever granted through the inbox, on any surface;
- the button carries only a single-use id, checked again on the device;
- a message older than the poller's staleness window is not acted on;
- a confirmation from a BB thread, a supervised session or an agent's session is refused (a cooperative check).

The Studio and terminal confirmations are the ones the fifth case in `AGENTS.md` allowed before this design. The Telegram tap is new; rule A allows it. See [the sentences](#sentences-in-agentsmd).

### Stop and pause

- The inbox has its own switch per source and per device, off by default. Off means nothing is listed, read or offered.
- A person can pause the inbox. While paused, nothing is offered and a confirmation of an earlier review is refused.
- A confirmation is also refused while the chosen project has a standing stop: a loop for that project that a person stopped and did not start again.

### Who notices

Looptender installs and starts nothing for this. Noticing is one more step in a process a person already runs:

- the Telegram poller (`looptender telegram poll`), which must run anyway for a tap to arrive;
- Studio, while it is open;
- `looptender goals scan`, once, from a terminal.

A step runs at most once a minute. If none of these runs, nothing is noticed and nothing can say so. Setup states that in one line, and a late offer shows the file's age.

The command family is named `goals`, because `looptender inbox` already lists notices between loops.

## The file source

### The file source, as built

A first part of the file source is built, for macOS and Linux, and checked with offline fixtures only. It differs from the design below where it follows the later page on [starting a goal and what comes back](goal-start-and-return.md): a first line chooses the project, and a person may choose to have Looptender append a block to the goal file instead of writing a progress file beside it. Its source name is `files`.

**Turning it on.** `looptender goals folder add FOLDER [--project NAME=FOLDER]... [--default-project NAME] [--phrase TEXT] [--append-to-goal-file]`, by a person in a terminal. It is refused from a BB thread, a supervised session or a terminal below one (a cooperative check), and when the answer cannot be typed after the review is read. It shows a review of what Looptender reads and writes in the folder and turns the folder on only on a typed `yes`. One folder per device. Off by default; `looptender goals folder off` turns it off, which anyone may do, and `looptender goals folder show` prints the settings and each file's last state. Turning it off stops the scan, the reviews of goals offered from it and any further block in a goal file. It does not stop a loop that already started: while that loop runs, its supervisor keeps rewriting its progress file beside the goal, and the command says so and that stopping the loop ends it.

The folder is refused when it is a link, is reached through a link, is inside a Git working tree or a bare repository at any level above it, or holds or is inside a folder Looptender keeps its own files in. The same checks run at every scan, at every review's read and again just before anything is written after a start. A project may not hold the folder, nor the folder a project. A repository that names this folder as its working tree from somewhere else (`core.worktree`, `GIT_WORK_TREE`) leaves nothing in or above the folder to see, and is not detected.

The folder is opened once per command, checked to be the folder its path named, and everything in it is listed, read and written through that one handle, so a folder swapped for a link afterwards is not followed. The progress file beside a goal is the exception: it is made by the existing `--progress-beside` mechanism, which checks the folder by path.

Setup writes the marker file `.looptender-inbox.json` (a random inbox id, the device's name, the time) if it is not there. A marker that is already there is accepted only when this device's own record holds that marker's inbox id and the name matches, so a second device with the same host name is refused; moving a folder to another device is not built. Looptender has no device id of its own outside the optional cloud setting, so the random inbox id in the device's own record is what tells devices apart. A device that lost its record is refused too, and told to delete the marker by hand. A scan reads nothing unless the marker names this device and this inbox. Turning the folder off leaves the marker.

**One pass.** `looptender goals scan` looks at the folder once. Nothing runs it by itself yet. It starts nothing and sends nothing. Anyone may run it, an agent's session included. What a scan can write in the folder is only this, and only for a goal whose start a person confirmed: the block or progress file that could not be written when the start ended, and a block put back once.

- It lists the entries directly in the folder and takes regular files whose names end in `.txt` or `.md`, with one name, owned by the person. It skips names starting with `.` or `~`, names ending in `.progress.md`, links, subfolders, named pipes and devices, none of which is opened. A goal file with a file beside it under the name its progress file would have, which Looptender's record does not know, is not read, and the scan says so: `a.txt` and `a.md` share `a.progress.md`, and a file of the person's own with that name has the same effect.
- **Anything that is not plain text is left untouched.** A file named `.rtf`, `.rtfd`, `.doc`, `.docx`, `.odt` or `.pages` is never opened or changed, and the scan says so with how to save it as plain text. A `.txt` or `.md` file whose content starts with rich text codes is opened and read, since that is how it is found out, and then not offered and not changed. A new TextEdit document is rich text unless the person chooses Format, then Make Plain Text.
- The ready phrase is matched without regard to case, by the core, so `Build it`, as TextEdit writes a typed `build it` at the start of a line, counts.
- It reads a file's content when the file is new or its size, modification time or file numbers changed since the last look, and also while an earlier look left something that time alone changes (the ten quiet minutes, a cap). A file is opened without following a link and read up to 256 KiB.
- A goal's identity is an id Looptender gives the file at the first look. The id follows the file by its device and inode numbers, and otherwise by its name, so a rename keeps it and so does an editor that saves by writing a new file under the same name. An edit therefore does not reset the goal's review counts.
- Readiness, the caps and the counts are the core's: the source hands it the text, the time since the file was last seen to change, and the key.
- A file that is gone has its waiting offer voided as removed.

**The project.** A first non-empty line `Project: NAME` chooses among the projects a person enabled with `--project`, ignoring case, and is not part of the goal. A name nobody enabled is refused and creates nothing. A goal with no such line goes to the folder's `--default-project`. Without one it waits: making a new project folder under a home folder is not built, because setup still needs an existing Git project with a commit. The scan prints the label the new folder would get, cut to letters, digits and hyphens, at most 40 characters.

**After a start: two files, by default.** When the terminal review's start ends as started, Looptender makes the progress file beside the goal file, `NAME.progress.md`, with the mechanism `looptender start --goal --progress-beside` uses: its own structured records only, rewritten when the loop's state changes, and only while it is the plain file Looptender created. The goal file is never written. Before the progress file is made, the file under the goal's name must have the device and inode numbers, size and modification time of the last look, which the review also requires; otherwise no progress file is made, then or later, and the fixed reason `changed_since_the_review_no_progress_file` is recorded. If the progress file cannot be made, the fixed reason is recorded and it is not made later.

Two files are the default because of what an open editor does. Observed once, with TextEdit on macOS: a window that had the file open never showed a line appended from outside, also after autosave and in iCloud Drive; with unsaved edits TextEdit warned that the file had changed, and saving anyway removed the appended line. With two files each file has one writer.

**A change or an answer, with two files.** The person writes it below, in the same goal file, as in a note. At the start Looptender records the length and SHA-256 of the goal file's content as it then was, after checking that the goal in it still has the digest the person confirmed. Text after that recorded content is the person's next text, handled as text after the newest block is in a file Looptender appends to: offered under the same id scheme when it ends with the ready phrase, never without it, and nothing is offered once the recorded part no longer matches. If the file changed between the review and the start, that point cannot be recorded: the progress file is still made, the fixed reason is kept and nothing more is read from the file. A waiting change counts toward the five that may wait, as in a file Looptender appends to. The direction was approved on 2027-01-02; the rule sentence for it is proposed in this change's pull request and is not in `AGENTS.md`. A goal file with a progress file that Looptender's record does not know is still skipped.

**The block, when a person chose `--append-to-goal-file`.** The setup review then says, before the yes, that an open editor does not show Looptender's lines until the file is opened again and may save over them. When the start ends as started, Looptender appends one block at the end of the goal file:

```text
— Looptender —
Started 2027-01-02 14:02 on example-device.
Working in /fictional/example-app
To see progress, run: looptender status -c "$HOME/.config/looptender/loops/example/looptender.yaml"
— end —
```

- Every line is fixed text with values from Looptender's own records: the time the offer closed as started, the device, the project folder a person enabled, and the loop's configuration path. No agent or transcript text.
- It is appended, never written over, and never from an earlier copy: the file is opened for appending without following a link, its device and inode numbers are compared with those of the last look, its content is read again at that moment, and the block is written only if the goal in it still has the digest the person confirmed. After the write the content is read once more and must be the earlier bytes followed by the block.
- If the file changed after the review, or another file took its name, nothing is written, the fixed reason is recorded (`changed_since_the_review`, `another_file`), and the block is not added later. The loop has started all the same; `goals scan` and `goals folder show` say why the block is missing.
- Just before the write, in both modes, Looptender checks again that the folder is still on, still passes the folder checks and still holds a marker naming this device and inbox. If not, nothing is written there, the fixed reason is recorded (`folder_off_at_the_start`, `folder_not_allowed_at_the_start`, `marker_changed_at_the_start`) and nothing is written later.
- A start that ends with an unknown outcome, or does not happen, writes nothing in the folder.
- If the record was in use when the start ended, the next scan adds the block, or makes the progress file, under the same checks. The record of the goal folder and the record of offered goals each have a lock that refuses at once and never waits, so the two commands, which take them in opposite orders, cannot block each other; the worst case is this skipped write.
- Looptender records the length and SHA-256 of everything before the block, and the block's text. That record decides what is the person's text; the marking lines decide nothing in a file Looptender has a record for.

**Saved over.** An editor that had the file open may save its older copy over the block. At the next scan, when everything before the block is as recorded and the block is nowhere after it, Looptender appends the block once more, after whatever the person typed meanwhile. It does this once per block. If the block is gone again it writes nothing more and says so. A block that is still there, directly after the recorded text or further down, is never added twice.

**Text after the newest block.** In a file Looptender appended to, what follows the recorded text, without the block itself, is the person's next text. When it ends with the ready phrase it is offered to the core as a change, under the file's id with the block's number, so it has its own review counts. Without the phrase nothing is offered, whatever the wait. **A change is only offered; it is not delivered.** No review shows it and nothing starts from it, because delivering it to the loop that started, as a reply or a new goal revision, is not built. A waiting change takes one of the 20 places for waiting goals and its text is kept while it waits, so at most five wait at a time; a further one is not offered and the scan says so. The scan and `goals review` both print how many wait and how to clear one: delete the added text and scan again. "Start without asking" is not built either.

**What is refused for now.**

| Case | What happens |
| --- | --- |
| The text before the block changed | Nothing from the file is offered and a waiting change is voided. Offering the whole content for a review is not built |
| A file Looptender has no record for holds a line that is exactly the block's first line | Not offered. Here the marking line only ever refuses |
| A file over 256 KiB, not valid UTF-8, or a goal over 64 KiB | Not offered, with the reason |
| Windows | `goals folder add` and `goals scan` answer with one fixed line and read nothing. The checks need a file's device and inode numbers and an open that follows no link |

**Not built:** anything that runs the scan by itself; delivering a change or an answer, in either mode; pausing the folder; a standing stop on the project (the source always reports none, so a confirmation is not refused for it); project subfolders; the starter file; the line beside an `.rtf` file; the `Change` and `Answer` headings; a progress file for a person who turns appending off; the Studio, menu, notification and Telegram surfaces.

**The record.** `goal-files/goal-files.json` in Looptender's own state folder, version 1, with its own lock: the folder's settings, with whether a person chose appending, and, per file, the id, name, file numbers, size and times of the last look, the last state word, and for a started goal the project, the recorded length and digest, whether it started, whether progress is beside it, the block and whether it was put back. It holds no goal text. A record of another version or with a field this build does not know is refused and left as it is; then nothing is scanned and the source counts as off.

### Set up

`looptender goals folder add` (or the same form in Studio), by a person, from their own terminal or local Studio session:

1. Choose the folder. It must exist, must not be inside a Git project, and must not be a folder Looptender keeps its own files in.
2. Choose the default project, from projects already known to Looptender. Its route, permissions and limits are the standard preset, shown.
3. Confirm a setup review that says what will be read, what is sent to Telegram, the caps, and that anyone who can write the folder can offer a goal.

Setup writes one small marker file into the folder, `.looptender-inbox.json`, holding a random inbox id, the watching device's name and the time. See [two devices](#two-devices-on-the-same-folder).

### Which files count

Only regular files directly in the folder, or directly in one of its project subfolders (next section), whose names end in `.txt` or `.md`. Everything else is ignored without being read:

- names starting with `.` or `~`, and names ending in `.progress.md`;
- placeholders and partial files that sync tools leave (for example `.icloud`, `.tmp`, `.part`, `.crdownload`);
- links, folders deeper than one level, and files owned by another user of the computer;
- a file that already has a progress file beside it.

A sync tool's conflict copy ("plan (conflicted copy).txt") is a different file with a different name and is offered like any other. The review shows the file's name, so the person sees it.

### Finished or half-written

The file source uses the [one rule](#when-a-goal-is-ready): the ready phrase as the last non-empty line, or ten quiet minutes for the one "Looks ready?" review.

| Step | What is read |
| --- | --- |
| Each look | The folder's listing: each entry's name, size and modification time. |
| A file that is new or changed since the last look | Its content, once, to compare its last non-empty line with the phrase. Only a digest and whether the phrase was found are kept. |
| Offer | The content read at that look. Its SHA-256 is kept with the offer. |
| Confirmation | The file's content once more. A different digest, a missing file or a different size voids the review. |

- A file that is still arriving rarely ends with the phrase, because the phrase is written last. If a partly synced file does, the check at the confirmation compares content, so a review that went out too early cannot start half a goal: the complete file has a different digest, which voids it and brings a new review.
- "Quiet" for the fallback means the same size and modification time at every look for ten minutes.
- Looptender never writes the goal file, so the phrase stays in it. The progress file beside it is what marks the goal as taken.

A file that is not valid UTF-8, is empty or is over 64 KiB is not offered. The person is told once per file, with the reason.

**Unverified:** how each sync tool writes a file as it arrives (in place, or a temporary name and a rename), whether a file that is listed but not yet downloaded reports its final size, and whether reading such a file makes the tool download it. Until tried, a file whose content cannot be read in full is treated as not ready.

### Which project a file belongs to

- A file directly in the folder goes to the folder's default project.
- A file in a subfolder goes to the project a person enabled under that subfolder's name. `goals folder enable-project` creates the subfolder; a subfolder nobody enabled is ignored.

A file can never name a folder path, a route, a permission or a limit. Text inside the file is never read to choose a project; the only thing read from the text to decide anything is the ready phrase, and that decides only when a review is prepared. This differs from Notes, where the first line may name a project, because Notes folders cannot be nested as simply; the core sees only a project key either way.

### What is read before a person confirms

| What | When | Where it goes |
| --- | --- | --- |
| Names, sizes and modification times of entries directly in the folder and its enabled subfolders | Each scan | Kept in memory; only a digest of each is saved |
| The marker file | Each scan | Compared with this device's record |
| The content of a new or changed file | Once, to look for the ready phrase on its last line | Not kept; only a digest and whether the phrase was found |
| A ready file's content | For the offer, and once more at confirmation | A copy in Looptender's own folder until the offer is answered; sent to Telegram when that surface is on |
| Nothing else in the folder, and nothing outside it | | |

Looptender reads a file to decide two things only: whether it is valid text within the cap, and whether its last line is the ready phrase. The rest of the text is shown to the person and handed to the agent; no rule looks inside it.

When Telegram is the surface, the goal text leaves the device for Telegram. Setup says so, and the file source can be set up with Studio and the terminal only.

### Who can write to the folder

A file in the folder puts text in front of an agent that can edit a project. Who can write there therefore matters.

- **A synced folder may be shared.** Dropbox, iCloud Drive and others let a person share a folder, and a folder does not say reliably whether it is shared. Looptender cannot tell a file the owner saved from one a collaborator saved, or from one a program on the computer wrote. **The design assumes anyone may have written the file.**
- **So the review is the guard.** The person sees the whole goal, or its length and a way to read all of it, before confirming. The file's name is shown. Text is plain.
- **Nothing beyond the standard preset** can be granted from a file, a folder name or a chat.
- **The project comes from a list a person made** on the computer, never from the file.
- **Volume is capped**, per day and per goal, so a writer cannot flood the chat or wear a person down into tapping.
- **The agent is not given the inbox folder.** It is not a writable folder of any loop, and setup refuses a folder inside a project, so an agent cannot offer itself a new goal.

What this does not stop: a person who taps without reading. The review puts the first lines and the length in front of them; it cannot make them read.

### Two devices on the same folder

Both computers would see the same files. Only one may act.

- **The marker file names the watching device.** Setup on a second computer reads it, says which device already watches, and refuses unless the person moves the watch, which rewrites the marker. A device whose id is not in the marker does not scan.
- **A progress file is a claim.** When a loop starts, the progress file is created beside the goal. A file with a progress file is never offered again, on any device.
- **What remains.** The marker and the progress file reach the other device only as fast as the folder syncs. Two computers set up within the same sync delay could both watch for a while, and each review names its device. Closing that window needs something both devices reach at once, which Looptender does not have.

This is a little stronger than what Notes can do, because a folder can hold a marker that every device reads.

### Progress beside the goal

When a loop starts from `plan.txt`, Looptender writes `plan.progress.md` beside it, in the inbox folder, so it syncs to the phone with the goal. It is the progress file `start --goal` writes:

- made only from Looptender's own structured records (the agent's state, what a check did, changes Git shows, holds, a usage limit and its reset), never from transcript text or an agent's note;
- rewritten only when something changed;
- written without following links, and only while it is a plain file Looptender created;
- the goal file is never written, moved, renamed or deleted.

Because the inbox folder is not inside a project, Looptender's writes there never count as the agent's progress.

## Options for Notes, not defaults

Other signs of readiness that Notes might offer. None was tried, and each must be tried before anything is built on it.

| Option | What it would need | Assessment |
| --- | --- | --- |
| A final checklist item the person ticks | Reading whether a checklist item is ticked | **Unverified whether it can be read.** Notes gives a script a note's body as HTML, and whether a tick appears there is not known. If it does not, this option is out |
| A native Notes tag | Reading a note's tags | **Unverified.** A tag typed in the text may simply appear as text in the body, in which case it is the ready phrase under another spelling and needs no separate rule |
| Looptender adds the ready item to a new note, so nothing must be remembered | Writing into a person's note | **Not recommended.** It writes while the person may be typing, on a note that syncs between devices, so it can lose their words or make a conflict copy. It is also a new kind of write into a person's own content and would need its own sentence in `AGENTS.md`, which nobody has accepted. The ten-minute "Looks ready?" review already covers a forgotten phrase without writing anything |

## Where this and the Notes design differ

| Point | This page | Notes (#1790) | Suggested resolution |
| --- | --- | --- | --- |
| Readiness | The ready phrase, or ten quiet minutes for one "Looks ready?" review | Two quiet minutes (written before the ready phrase rule) | The phrase rule above, for both |
| Changed goal at confirmation | Content digest compared | Modification date compared | Each source checks what it can; the core only asks "does the offer still stand" |
| Choosing a project | Subfolder name | First line, "Name: …" | Source's choice; the core takes a key and checks it against the enabled list |
| Length shown whole | Up to 1,500 characters | "When short" | Fix one number in the core |
| Review lifetime | 60 minutes | Not stated | Fix one number in the core |
| Reviews per goal | 3 | 3 | Same |
| Goal shape | Free text | A title and up to 40 steps, parsed | The core carries text; steps are Notes' own, kept by Notes through its reference |
| Shared places | Cannot be detected; assumed | Shared folder and shared note refused by flag | Both keep the review as the guard |
| Two devices | Marker file in the folder | Setup choice and the first line in the note | Source's choice |
| Where the offer text is kept | By the core, deleted on expiry | By the source ("title and steps"), deleted on the core's signal | The core keeps the text; a source keeps only what its reference needs |
| Who notices | The poller, Studio or a terminal command | "While the watch is on", with the loop's background service mentioned for writes | No loop exists before the start, so noticing cannot be a loop's service; use the processes above for both |
| Stop or pause (item 6) | The inbox's own pause, and a standing stop on the project | Not defined | This page's reading, to be settled in the Notes design |

None of these changes what a source gets from the core.

## Sentences in AGENTS.md

Accepted on 2027-01-02 as written below, and added to `AGENTS.md` in the pull request that made this page say so. They are rules A, B and C. Nothing they permit is built yet.

**Rule A: the confirmation, for both sources.** An extension of the fifth case, not a sixth: what is created is the same coordinator, through the same path and against the same caps. What differs is who prepares the review and where it is confirmed. After the fifth case's sentence on what the review shows:

> The review of a coordinator launch may also be prepared from a goal that a source a person turned on for that device offers: the text of one file or note, which the review shows whole or with its length and a way to read all of it first. A source offers a goal when its last non-empty line is the ready phrase the person chose, or once after ten minutes without a change; reading that line prepares a review and decides nothing else. That review may be confirmed in the person's own local Studio session, from an ordinary terminal, or by one tap in the chat the person paired with Telegram; a button carries only a random single-use id, and a tap shows possession of the paired account, not presence. Such a launch gets the standard preset and nothing more, on every surface. One review is open per device at a time, reviews are capped per day, an unanswered review expires, and a changed or removed goal voids it. A confirmation from a BB thread or a supervised session is refused (a cooperative check), and so is one while the inbox is paused or the project has a standing stop. No check, daemon or source starts a loop nobody confirmed.

**Rule B: the folder.** After that sentence:

> When a person has set it up on a device, Looptender may list one folder that person chose, outside every project, and the project subfolders they enabled in it: the names, sizes and modification times of the entries directly inside, and one marker file of its own. It reads the content of a text file there when the file is new or changed, to compare its last non-empty line with the ready phrase the person chose, and once more at the confirmation; that comparison decides only when a review is prepared, and never starts, grants or chooses anything. It keeps a copy of a goal only while its offer is open, except that a started loop keeps its goal. It reads nothing else there, follows no link, and only the device the marker names scans. When Telegram is a surface, the goal's text is sent there, and setup says so.

**Rule C: writing beside the goal.** After the exceptions in the first Engineering rule. It covers the draft `start --goal --progress-beside` too, so one sentence serves both:

> For a loop a person started from a goal file, Looptender may write that loop's one progress file beside the goal file, and in a goal folder its one marker file, from its own structured records only and never from transcript text; it never writes, moves or deletes the goal file, follows no link, and writes nothing else there.

### Sentences amended to agree

Three existing sentences in `AGENTS.md` changed so that they do not contradict rules A to C, and rule C was added to a fourth rule without changing its words. Nothing else changed.

| Where | Before | After |
| --- | --- | --- |
| The fifth case, its first sentence | "…started only when a person confirms a review in their own local Studio session, or runs `start` from an ordinary terminal." | "…or runs `start` from an ordinary terminal, or confirms a review prepared from a goal a source offers, as described below." |
| The fifth case, the refusal from an agent's session | "…can neither prepare nor confirm it, and `start` refuses…" | "…can neither prepare nor confirm a coordinator launch, and `start` refuses…" (rules A and B now stand between this sentence and the review it referred to) |
| The fifth case, what a launch may create in a repository | "…and nothing else in a repository beyond Looptender's own files in a memory folder a person set aside." | "…beyond Looptender's own files in a memory folder a person set aside and the progress file and marker file the first rule of this section allows." |
| The first Engineering rule | No sentence changed | Rule C is added after the four exceptions. The count of exceptions is unchanged |

One sentence was left as it is: only a coordinator launch confirmed **in Studio** may install the loop's user service, so that it survives a restart. Rules A to C do not extend that. The launch review and its checks are the same on every surface, and what follows a confirmation differs:

- **Confirmed in Studio:** the loop's user service may be installed, as for any coordinator launch there.
- **Confirmed in a terminal:** the loop starts without a service, as `start --goal` does, and ends at a restart of the computer. The review and the docs say so.
- **Confirmed by a tap in Telegram:** open. See [unknown](#unknown).

### Not decided: the Notes rules

The Notes design (draft pull request #1790) proposes three more passages: the start from the Mac's Share menu (rule D), writing into the note (rule E) and reading one Notes folder (rule F). They are separate proposals. None is accepted, none is in `AGENTS.md`, and nothing on this page depends on them. Rule A's words "file or note" describe what a source may offer; a Notes source still needs its own accepted rules before it is built.

## Decisions

| # | Question | State |
| --- | --- | --- |
| 1 | **The Telegram tap** as a confirmation of a first session, with the standard preset only | Accepted on 2027-01-02, in rule A |
| 2 | **Goal text in Telegram** for the review, stated at setup | Accepted on 2027-01-02, in rule B |
| 3 | **The sentences above** | Rules A, B and C accepted on 2027-01-02, as written |
| 4 | **The ready phrase and the numbers:** `build it` as the default phrase; ten quiet minutes before the one "Looks ready?" review; 60 minutes to answer, 12 reviews a day, 3 per goal, 64 KiB | The ready phrase rule and the ten minutes are in rule A. The other numbers are this page's proposal, used as written when the core is built |
| 5 | **The copy, sent.** A goal from a source is a copy of what was reviewed, sent in the loop's own prompt, and changed only by a new confirmed start or resume | This page's proposal, used as written when the core is built |
| 6 | **One launch review.** Every start from a source, on every surface, uses the coordinator launch review, its checks and its caps; `start --goal` stays the direct path for a person in their own project | This page's proposal, with one limit: only a launch confirmed in Studio may install the loop's user service. See the sentence left as it is, above |

## Unknown

- Everything marked unverified above.
- **What starts the loop's supervisor after a tap in Telegram.** The rule on Looptender's reach allows two things to install or start Looptender and ends "nothing else installs or starts looptender". A tap arrives in the Telegram poller, not in Studio or a person's terminal, so what may start the new loop's supervisor then is not decided. It needs its own accepted sentence in `AGENTS.md` before the Telegram surface is built.
- How soon a file saved on a phone reaches the computer in each sync tool.
- Whether a phone's autocorrect or a trailing space changes the ready phrase in ways the comparison does not forgive.
- Whether the three Notes options can be read at all; see the table above.
- Whether a Telegram message can hold a 1,500-character goal with the rest of the review in one message in every case.
- Whether the poller and Studio scanning the same folder need more than the one-open-review rule to avoid offering a file twice.
- Windows: file ownership and links differ; not designed here.

## Build order

1. The core's offer store and review, with the terminal surface only.
2. The file source.
3. The Studio surface.
4. The Telegram surface.
5. The Notes source, on the same core, only after its own rules are accepted.

Each step is tested with offline fixtures and stand-in agents, and says so.
