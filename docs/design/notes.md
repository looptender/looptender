# A note as the place to write a goal and watch it get done

Status: design for a decision, with a stand-in trial. Nothing here is released, and `AGENTS.md` is unchanged.
Findings marked **unverified** come from reading the files Notes ships with macOS 26.4, not from a real try.
The real tries are prepared and wait for a person to run them; this document is updated when they have run.

Scope: this source is **macOS with iCloud Notes only**. For every other system, and for any editor, the source
is a plain synced folder of text files, designed with the shared pick-up core in `docs/design/goal-inbox.md`
(a separate change). That core owns the offer of a goal, the review, its confirmation (a Telegram tap, Studio
or a terminal), caps, expiry and holds. This document defines Notes as one source on top of it and does not
define the Telegram start; it lists what Notes needs from the core.

## The experience

The target, as the owner chose it:

1. A person writes a note, a title and a checklist of steps, in the one Notes folder they chose at setup (for
   example "Looptender"), on any device. Notes syncs it to the Mac.
2. Looptender on the Mac notices the new note and sends the start review to the person's paired Telegram:
   project, route, limits and the first lines of the goal.
3. The person taps **Start**. A headless agent works; Looptender wakes it between steps.
4. The checklist in that same note ticks itself, and Notes syncs that back to every device.
5. At a usage limit, or when a person is needed, one plain line appears at the end of the note.

Acts for each goal after the note is written: **one**, the tap. Acts once, to set it up: **four to six** (see
"Setting up, once"). Both counts are as designed and **unverified** until the tries have run.

The first thing to build is the start from the Mac's Share menu ("Starting from the Mac"), because reading
one note, the review and writing progress back are all in it, and the folder path adds only the noticing
and the tap. From the Mac it is two acts for each goal: Share ▸ Start with Looptender, then Confirm.

## What Notes allows

| Question | Finding |
| --- | --- |
| Tick a real checklist item | **Unverified, likely yes.** Notes ships a Shortcuts action "Set Checklist Items Checked" (check, uncheck or toggle items of one note). AppleScript has no checklist at all. |
| Fallback if ticking fails | A mark in front of the line (☐ to ☑). It needs a whole-body write, which is the unsafe way below. |
| What a program reads | AppleScript gives a note's name, its body as HTML and a read-only plain text. Whether a checklist item differs from a bullet in either is **unverified**. |
| What is lost on write-back | AppleScript can only replace the whole body. Real checkboxes are expected to come back as plain bullets. **Unverified.** |
| A person edits while a program writes | A whole-body write replaces what the person typed since the read; expected to lose text. The Shortcuts actions change one item or add at the end, and are the candidates for a write that cannot lose a person's text. **Unverified.** |
| Handing over exactly one note | Candidates: a Shortcut shown in the Share menu, the Services menu, or a menu-bar item that takes the note selected in Notes. What the Share menu hands to a Shortcut is **unverified**. |
| Prompts | Expected: the app that runs the command asks to control "Notes" (once); Shortcuts may ask before a Shortcut uses Notes. Exact wording and app names are **unverified**. |
| Sync to another device | Not measured here; the person looks at this. |

The largest open question is how a later write names the one note. AppleScript addresses a note by its id.
The Shortcuts actions take a note that a person picked or that arrived as input, and it is **unverified**
whether a saved id can stand in for that.

## Starting from the Mac (built first)

1. The Share menu item runs Looptender with the one note the person shared. It is refused from a BB thread or
   a supervised session, as `start` is (a cooperative check).
2. Looptender reads that note's text once and parses it: the first line is the title, every other non-empty
   line is a step. It refuses a note with no steps, more than 40 steps, two steps with the same text, a locked
   note or a shared note.
3. It prepares the coordinator review a person already confirms today in their own local Studio session, with
   the goal filled in and the last project preselected. The start is the existing fifth case, with its caps
   and its hold on an unknown outcome. Nothing is loosened.
4. On confirmation it records, in the loop's own files, the note's id, the title and the steps as read. The
   note is never read again: steps added or reworded later are not part of the goal.

## Starting from the folder (the target; design only)

### How the Mac learns of a new note

At setup Looptender creates the folder itself and keeps the id Notes returns, so it never lists or reads any
other folder to find it. While the watch is on, it asks Notes, about once a minute, for three fields of each
note directly in that folder: **id, creation date, modification date**, and for whether the folder itself
is shared. No name, no text. Notes in other
folders, in subfolders, and notes created before the setup are never listed or read.

Whether Notes answers while its window is closed, and how soon a note written on the phone reaches the Mac,
are **unverified**.

### What is read before a person confirms

Only when a note is ready (next section) Looptender reads, of that one note: **locked, shared, and its plain
text**, once for that review. A locked or shared note is skipped and its text is not read. From the text it
keeps the title and the steps, in its own files, until the review is tapped or expires; an expired review's
title and steps are deleted. The review sent to Telegram carries the project's name, the route, the limits
and the goal (whole when short; see "Who can offer a goal"). That text leaves the device to Telegram; setup
says so.

### A note that is still being written

The review must not fire on half a note. Three rules were considered:

| Rule | Cost to the person | What Looptender must read to apply it |
| --- | --- | --- |
| A last line "go" | One more line each time | The text of every changing note, again and again |
| A box the person ticks | One tap, and a box in every note | Checklist state, which AppleScript cannot read |
| **No edit for two minutes** | Nothing; a two-minute wait | Only the modification date |

Recommended: **no edit for two minutes**, with one guard. The review records the note's modification date. If
the note changes before the tap, that review is void: Start answers "the note changed, a new review follows",
and a new review is sent once the note has been quiet again. So a review sent too early cannot start half a
note: the person either keeps writing, which voids it, or ignores it until it expires. A note gets at most
three reviews; after that it is left alone until a person starts it from the Mac.

### Which project a note belongs to

The folder has one default project, chosen at setup with its route, permissions and limits. A note whose
first line begins with the name of another project the person enabled for notes, followed by a colon
("Example site: tidy the footer"), goes to that project with that project's own saved settings. A name that
matches nothing is simply part of the title. A note can only choose among projects a person enabled on the
Mac; it can never name a folder path, a route or a permission.

### Who can offer a goal

A note in that folder puts text in front of an agent that can edit a project, so who can write there matters.

- **Shared folders are refused.** With each listing Looptender reads one more field, of the folder itself:
  Notes' `shared` flag. If the folder is shared, the watch stops, nothing in it is read, and the person is
  told on the Mac and in Telegram. It stays off until a person turns it on again.
- **Shared and locked notes are refused.** The note's `shared` and `password protected` flags are read
  before its text; if either is set the text is not read and the note is not offered.
- **Another person on the same Apple account** cannot be told apart from the owner by anything Notes
  reports. The guard is the review: only the paired Telegram account can confirm, and it sees the goal first.
- **Size is capped**: 64 KB, 40 steps, 300 characters a line. A larger note is not offered; the person is
  told once.
- **The person can read all of it before the tap.** A short goal is shown whole in the review. A longer one
  shows its first lines, its length ("12 steps, 2,340 characters") and a button that sends the rest; Start
  is there in both cases. Goal text is sent as plain text, never as markup.
- **Nothing beyond the standard preset** can be granted from a note or a chat.

Both flags exist in Notes' scripting dictionary; that they are reliable is **unverified**.

### What Notes needs from the goal inbox

The confirmation is the core's, defined once in `docs/design/goal-inbox.md`. Notes needs these from it:

1. An offer made of: the source and device names, the project, the goal text, and an opaque reference the
   source keeps (the note's id stays on the device and is never in a button or a message).
2. A button that carries only an opaque, random, single-use id.
3. A way for the source to declare an offer void (the note changed), with the chat told why.
4. Expiry of an untapped review, one open review per device, and a cap on reviews per day; and a signal back
   to the source when an offer expires, so the kept title and steps are deleted.
5. The whole goal readable before the tap, as above.
6. The start through the same path and caps as a confirmed Studio review, standard preset only, refused
   while a stop or a pause stands, with an unknown outcome holding the loop and never retried.
7. A signal back to the source when the loop has started, with the loop's state folder, so Notes can record
   the note for that loop and add its first line.
8. The project choice limited to projects a person enabled for the source on the device.

### Two devices on the same Apple account

Both Macs would see the folder. Only one may act:

- The watch is off by default and is turned on per device, by a person, at setup. Setup on a second device
  tells the person that only one device should watch and asks which one.
- As a backstop, the starting device's first line in the note changes the note's modification date. Any
  other device's open review for that note is then void, and a note that already carries a Looptender line
  is never offered again.
- What remains: until that line has synced, a person who received two reviews (each names its device) could
  tap both. Closing that window needs a shared record between devices, which is not designed here.

### A Mac that is asleep or off

Then nothing happens, and nothing can say so: the note sits in the folder, no review arrives, and Telegram
stays silent because the only thing that could send a message is the Mac. What the design can do:

- Setup states the expectation in one line: a review normally arrives within a few minutes; if none does,
  the Mac is asleep, off or offline.
- Setup reads the Mac's sleep setting and, if it sleeps on power, says so. Looptender changes no setting.
- When the Mac is back, notes written meanwhile are offered late, not lost, and the review gives the note's
  age ("written 3 hours ago").
- A message sent as the Mac goes to sleep ("this Mac is going to sleep; notes will wait") may be possible;
  whether it gets out in time is **unknown**.

Telling a person while the Mac is off needs something that runs elsewhere, which Looptender does not have.

### Setting up, once

On the Mac, in Studio:

1. Pair Telegram, if not paired already (existing steps; not counted below).
2. Click "Set up Notes". Looptender creates the "Looptender" folder in Notes.
3. Answer the macOS prompt that asks whether Looptender may control "Notes".
4. Choose the default project; route, permissions and limits are shown prefilled with the standard preset.
5. Confirm. The confirmation shows what will be read, what is sent to Telegram, and the caps.

Four acts, if ticking needs nothing more. It may need a Shortcut, because only Shortcuts can tick a real
checkbox. Making Shortcuts by hand is the opposite of what the owner asked for, so the smallest real setup
matters, and most of it is **unknown** until tried:

| Question | What is known |
| --- | --- |
| Can one Shortcut do every write? | Likely: one Shortcut that takes the kind of write, the note and the text, with one "If". **Unverified.** It depends on the next row. |
| Can a Shortcut be told which note, by input? | **Unknown**, and it decides the rest. If a Shortcut can only act on a note a person picked inside it, no shared Shortcut can work and real ticks would need a Shortcut per person, made by hand. |
| Can it be added with one click? | Shortcuts can share a Shortcut as an iCloud link, and a file signed for anyone can be added by a double-click. Either needs the owner's own Apple account signed in to iCloud on their Mac: they would build the Shortcut once, then copy its iCloud link, or sign the file, for each version. No developer account. What the "Add Shortcut" dialog shows, and whether the link names its author, are **unverified**. |
| Does `shortcuts run` work from the loop's background service? | **Unknown.** The service runs as the person's own launchd user service, which is the likely case to work while they are logged in; with nobody logged in it is expected to fail. Which app a macOS prompt names when a background service asks is also **unknown**. |

Best case: one more act (Add Shortcut) and perhaps one more prompt, five or six acts in all. If real ticks
turn out to need hand-made Shortcuts, the recommendation is to drop real ticks and add a line for each
finished step at the end of the note instead, which needs no Shortcut.

## How progress reaches the note

- The first message to the agent lists the steps by number and asks it to record finished steps in
  `.looptender/note-progress.json` in the project, as `{"version":1,"done":[1,2]}`. Numbers only. Looptender
  accepts nothing else from that file, and writes nothing to the note while the file is invalid.
- After each check, Looptender compares that file with its own record of what it already ticked, and ticks
  the new steps. A tick is repeated until it succeeds; it changes nothing when the step is already ticked.
- It adds one fixed line at the end when the loop's structured records change: a usage limit and its reset
  time, a hold for a person, a pause, a stop, finished, and "working again" after one of those. The text is
  Looptender's own; a hold's note and any transcript text never reach the note. A line whose outcome is
  unknown is not written again. At most 20 lines per loop.
- Only the note the loop was started from is written. The agent gets no access to Notes.
- **A tick claims only what is known.** It means "the agent reported this step done", not "verified". The
  note says so once, in the first line Looptender adds: "Looptender: started on Example-Mac. A tick means
  the agent reported that step done." The last line reads "Looptender: the agent reports every step done.",
  not "finished". No mark is added to each step.
- Tying a tick to a recorded commit was considered: the agent names a commit with each step, and Looptender
  ticks only when that commit exists in the project. It is not recommended as the rule, because a step such
  as "check the links" has no commit and would never tick. The commit may be recorded beside the step
  number in Looptender's own records, for a person who wants to look, without changing what a tick means.
- Looptender never deletes or rewrites the person's text. If the tries show that no write is safe while a
  person types, the design falls back to lines added at the end only, and says so here.

## Limits

- The Mac must be on and signed in; Notes does the syncing.
- Lines are added, never replaced, so a long run leaves several status lines.
- A step the person rewords after the start can no longer be ticked.
- macOS with iCloud Notes only.
- A Mac that is asleep, off or offline does nothing and says nothing.
- From the folder, a goal starts at the earliest two minutes after the last edit, plus the sync time.

## Unknown

- Everything marked unverified above.
- How a later write names the one note to the Shortcuts actions.
- Whether a Shortcut in the Share menu can open the review without a setting a person must turn on first.
- Whether Notes answers a program while closed, and whether listing a folder disturbs a person using Notes.
- Whether the two-minute rule is long enough for someone writing on a phone.

## Proposed sentences for AGENTS.md

Not applied. The owner decides this text.

**The start from the Mac.** After the fifth case's sentence on what the review shows:

> The review of a coordinator launch may be prepared from one Apple Notes note that a person hands to
> Looptender from Notes on the same device, through the Share menu or an equally direct act; Looptender reads
> that note's text once, as the goal the review shows, and never reads it again to decide anything; a
> hand-over from a BB thread or a supervised session is refused (a cooperative check), and the confirmation
> stays the review's.

**Writing into the note.** After the exceptions in the first Engineering rule:

> For a loop a person started from a note, Looptender may write into that one note, and no other: it ticks the
> steps the note had at the start and adds its own fixed status lines at the end, and nothing else. What it
> writes comes only from its structured records (the loop's controls, a limit's reset time) and from a file of
> step numbers the agent keeps in the project, never from transcript text or from the note; it never deletes
> or rewrites a person's text, a line whose outcome is unknown is not written again, and the agent gets no
> access to Notes.

**The folder.** After the sentences above, in the fifth case:

> When a person has set it up on a device, Looptender may create one Notes folder and, while that person
> leaves the watch on, read whether that folder is shared and the id and the creation and modification dates
> of the notes directly in it, and nothing of any other folder, to notice a new note that has not changed for
> two minutes. Of such a note it reads whether it is locked or shared and, if neither, its text once, to
> offer it as a goal; it keeps the title and steps only until that offer is answered or expires. A shared
> folder is not watched, a shared or locked note is not read, and only one device watches a folder, by a
> person's choice.

**The confirmation** (a tap in the paired Telegram) is proposed once, in `docs/design/goal-inbox.md`, for
both sources. This design's view, passed to that one: write it as an extension of the fifth case, not a
sixth. What is created is the same thing, a coordinator a person starts, through the same path and against
the same caps; a sixth case would need caps of its own and would let the two drift apart. What differs is
who prepares the review and where it is confirmed, and the sentence should say exactly that.

## The trial

`internal/notes` holds the goal parser, the progress file, the pure plan of writes and a `Writer` interface.
`looptender notes link` and `notes sync` drive it against a text file that stands in for the note.

Real: parsing, the once-only read, the record of what was written, the fixed lines, the refusal from an
agent's session. Stand-in: the note (a text file), the agent, the account, the review (a typed "yes" in a
terminal in place of Studio) and the Share menu. The Apple Notes writer replaces the stand-in behind the
same interface once the tries have run.
The trial's status lines still read as first written ("Looptender: finished."); the honest wording above
is not in the code yet.

Run so far: the package and command tests; and, with the built binary in an isolated HOME, a scratch loop
whose checks wake a stand-in agent that records finished steps. `notes link` is refused from an agent's
session, as designed, so the whole chain through the built binary waits for a person to run it once.
Nothing of the folder watch or the Telegram start is built.
