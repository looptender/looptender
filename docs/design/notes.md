# A note as the place to write a goal and watch it get done

Status: design for a decision, with a stand-in trial. Nothing here is released, and `AGENTS.md` is unchanged.
Findings marked **seen** were observed in a real try on one scratch note, on one Mac with macOS 26.4, through
AppleScript. Findings marked **unverified** come from reading the files Notes ships with that system. The
Shortcuts half of the tries has not been run.

Scope: this source is **macOS with iCloud Notes only**. For every other system, and for any editor, the source
is a plain synced folder of text files, designed with the shared pick-up core in `docs/design/goal-inbox.md`
(a separate change). That core owns the offer of a goal, the review, its confirmation (a Telegram tap, Studio
or a terminal), caps, expiry and holds. This document defines Notes as one source on top of it and does not
define the Telegram start; it lists what Notes needs from the core.

## The experience

The target, as the owner chose it:

1. A person writes a note in ordinary words, in the one Notes folder they chose at setup (for example
   "Looptender"), on any device, and ends it with the ready phrase on a line of its own. Notes syncs it to
   the Mac.
2. Looptender on the Mac notices the new note and sends the start review to the person's paired Telegram:
   project, route, limits and the first lines of the goal.
3. The person taps **Start**. A headless agent works; Looptender wakes it between steps.
4. Progress appears in that same note as plain lines Looptender adds at the end, and Notes syncs that back
   to every device.
5. At a usage limit, or when a person is needed, one plain line says so.

Decided by the owner on 2027-01-02: a goal is ordinary text. Numbers, lists and checklists are never
required and Looptender never offers them; what Looptender adds is plain lines. A numbered list, a
checklist, a link or an image are the "what if the person uses them anyway" cases: they must survive, and a
checklist the person did write may be ticked if that proves safe, as an extra.

Acts for each goal after the note is written: **one**, the tap. Acts once, to set it up: **four to six** (see
"Setting up, once"). Both counts are as designed and **unverified** until the tries have run.

The first thing to build is the start from the Mac's Share menu ("Starting from the Mac"), because reading
one note, the review and writing progress back are all in it, and the folder path adds only the noticing
and the tap. From the Mac it is two acts for each goal: Share ▸ Start with Looptender, then Confirm.

## What Notes allows

Seen, through AppleScript, on one Mac with macOS 26.4:

| Question | Finding |
| --- | --- |
| Creating and naming one note | **Seen.** A program can create a note and gets an id back; every later read and write used that id and touched nothing else. |
| What a program reads | **Seen.** The name, a body as HTML, and a plain text. The plain text has one line per paragraph and no list marks at all: a bullet, a numbered item and a plain line read the same. Headings read as bold text of a larger size. |
| Writing formatting in | **Seen, lossy.** A numbered list written in came back as bullets, merged into the bullet list before it. A checklist written as a marked list came back as a plain bullet. Checkbox inputs came back as plain lines. A link kept its words and lost its target. Headings became bold text. |
| Writing the body back unchanged | **Seen.** The first write-back did not return the same HTML (line breaks were added after the headings); the second did. The plain text stayed the same. |
| A mark in front of a line (☐ to ☑) | **Seen.** The characters survive, and replacing one in the body works. It is a whole-body write. |
| Adding a line by writing the body plus a line | **Seen.** It works when nobody is editing. It is a whole-body write. |
| Prompts | None appeared: the terminal used had been allowed to control Notes before. The prompt's wording is still **unverified**. |

What this means: **AppleScript is fit for reading and unfit for writing into a person's note.** Its only
write replaces the whole body through the same conversion that turned a numbered list into bullets and
dropped a link's target. A person's own formatting would be damaged by any such write, and a numbered list
is what typing "1. 2. 3." produces, because Notes turns those into an automatic list.
That a list made by a person in Notes is damaged in the same way on write-back is the expected consequence,
not yet seen directly: the try wrote its lists in as HTML. Adding a line or a mark by rewriting the body is
therefore dropped from the design, including the ☐ to ☑ fallback.

Still unverified, all of it in the Shortcuts half:

| Question | Finding |
| --- | --- |
| Tick a real checklist item | **Unverified, likely yes.** Notes ships a Shortcuts action "Set Checklist Items Checked". |
| Add a line without touching the rest | **Unverified.** Notes ships "Append to Note" and "Append Checklist Item". |
| A person edits while a program writes | **Unverified** for the Shortcuts actions. A whole-body write is already ruled out. |
| How a real checklist or a person's numbered list reads | **Unverified.** |
| Handing over exactly one note | Candidates: a Shortcut shown in the Share menu, the Services menu, or a menu-bar item that takes the note selected in Notes. **Unverified.** |
| Sync to another device | Not measured here; the person looks at this. |

The largest open question is how a later write names the one note. AppleScript addresses a note by its id.
The Shortcuts actions take a note that a person picked or that arrived as input, and it is **unverified**
whether a saved id can stand in for that.

### The candidate, and what the next try must show

The candidate is: **read by AppleScript, write only through the Shortcuts actions** ("Append to Note" for a
line, "Set Checklist Items Checked" for a tick). For that to stand, the Shortcuts half must show, on a note
that holds a numbered list and a link a person made by hand:

1. After "Append to Note", the body read back is the same as before, plus the new line: the numbered list is
   still numbered, the link still has its target, real checkboxes are still checkboxes.
2. The same after a tick, with only that item changed.
3. Nothing a person types while either runs is lost or moved.
4. A Shortcut can be told which note to act on without a person picking it each time.
5. It runs from the loop's background service.

### If no write into the person's note is safe

Two fallbacks were weighed:

- **A note of Looptender's own, beside the person's (recommended fallback).** On a start Looptender creates
  one note in the same folder, named after the goal with "progress" added, and writes only there: the steps
  with ☐ and ☑, and one status line that it replaces, so it never piles up. Whole-body writes are safe in a
  note no person formats or types in, so this needs no Shortcut at all and setup stays at four acts. The
  person's note is read and never written. The cost is the heart of the experience: the checklist the person
  wrote does not tick itself; a second note does. It also needs a rule that lets Looptender create that one
  note, and the watch ignores it by its id.
- **Plain "1." lines that Notes is told not to turn into a list.** Not recommended. It asks every person to
  change a Notes setting on every device and to write in a particular way, it protects nothing else in the
  note (a link, a checklist, a heading), and a single formatted line brings the damage back.

## Starting from the Mac (built first)

1. The Share menu item runs Looptender with the one note the person shared. It is refused from a BB thread or
   a supervised session, as `start` is (a cooperative check).
2. Looptender reads that note's text once. The goal is the whole text, without the ready phrase; the first
   line is its title. It refuses an empty note, one over the size cap, a locked note or a shared note.
3. It prepares the coordinator review a person already confirms today in their own local Studio session, with
   the goal filled in and the last project preselected. The start is the existing fifth case, with its caps
   and its hold on an unknown outcome. Nothing is loosened.
4. On confirmation it records, in the loop's own files, the note's id and the goal as read. The note is
   never read again: what is added or reworded later is not part of the goal.

## Starting from the folder (the target; design only)

### How the Mac learns of a new note

At setup Looptender creates the folder itself and keeps the id Notes returns, so it never lists or reads any
other folder to find it. While the watch is on, it asks Notes, about once a minute, for three fields of each
note directly in that folder: **id, creation date, modification date**, and for whether the folder itself
is shared. No name, no text. Notes in other
folders, in subfolders, and notes created before the setup are never listed or read.

Whether Notes answers while its window is closed, and how soon a note written on the phone reaches the Mac,
are **unverified**.

### When a goal is ready: the ready phrase

One rule for both sources, a note and a text file: **a goal is ready when its last non-empty line is the
ready phrase alone.** The default phrase is "build it". Case does not matter; a list or checklist mark in
front of it and a full stop or exclamation mark after it are ignored. The review then goes out at once, with
no quiet wait. The phrase line is not part of the goal the agent gets, and Looptender leaves it in the note.

A person may change the phrase at setup. Proposed choices:

| Phrase | For | Against |
| --- | --- | --- |
| **build it** (recommended) | Two plain words, quick on a phone, unlikely to be a real last step | English only |
| go looptender | Cannot be typed by accident | Longer; reads like a command |
| ready | Shortest | The likeliest of the three to be typed as a real last line or by accident |

**A note moved into the folder** after being written elsewhere is also ready at once: moving it there is
the act. Whether a move can be told apart cannot be known for certain, because Looptender never sees the
other folders. What it can see is a note that appears in the listing for the first time with a creation date
well before that moment. A note written in the folder on a phone that was offline, or while the Mac slept,
looks the same. The proposed test is therefore narrow: the watch was running and had just listed the folder
without that note, and the note was created more than ten minutes earlier. A note that fails the test is not
lost; it falls under the other two rules. A wrong guess sends a review early, and the next edit voids it.
Whether a move changes a note's id or its modification date, and how late a phone's note can arrive, are
**unverified**.

The order: the ready phrase on the last line, or a move into the folder, gives a review at once; otherwise
one "Looks ready?" after the quiet time below.

Fallbacks, so a forgotten phrase does not fail silently:

- A goal without the phrase gets **one** "Looks ready?" review after ten minutes without an edit, with Start
  and Not yet. Not yet, or no answer before it expires, ends it: that note is offered again only when the
  phrase is added.
- Any edit after a review was prepared voids that review, with or without the phrase. Start then answers
  "the note changed", and the note is judged again from its new last line.

From the Mac's Share menu the phrase is not needed; if it is there it is left out of the goal.

### What is read before a person confirms

The phrase is in the note, so finding it means reading the note. When a listed note's modification date has
changed, and it is neither locked nor shared, Looptender reads its **plain text**, at most once per change,
to look at the last line. If the note is not ready it keeps nothing of the text, only the note's id, its
modification date and the fact that it was looked at. If it is ready it keeps the goal as read, in
its own files, until the review is tapped or expires; then they are deleted.

Reading the last line prepares a review and never starts anything: nothing is sent to an agent, no session
is opened and no loop exists until a person confirms. The tap still decides.

The review sent to Telegram carries the project's name, the route, the limits and the goal (whole when
short; see "Who can offer a goal"). That text leaves the device to Telegram; setup says so.

### Other ways to say "ready" in Notes (options, not defaults)

| Option | What it would take | Verdict |
| --- | --- | --- |
| A final checklist item the person ticks | Reading whether an item is ticked. AppleScript has no checklist, so its state is probably not readable there (**unverified**). The Shortcuts actions know a "checked" property, but a Shortcut would have to run on every look, and whether it can be asked about one note is **unknown**. | Not now. Revisit if the tries show the state is readable cheaply. |
| A native Notes tag, such as #build | AppleScript has no tags; a tag is expected to appear as plain "#build" in the text (**unverified**). If so it is the ready phrase with a # in front, and a person who prefers it sets the phrase to "#build". | Allowed as a phrase, if the text shows it. No separate mechanism. |
| Looptender adds the ready item to a new note, so nothing must be remembered | Writing into a note before any start, at the moment a person is most likely typing in it, which is exactly the write most likely to collide; it also needs the ticked state above, and it needs a new permission to write into notes no loop was started from. | Not recommended. Only worth another look if the tries show both that adding at the end never disturbs typing and that a tick can be read. |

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
- **Size is capped** at 64 KB. A larger note is not offered; the person is
  told once.
- **The person can read all of it before the tap.** A short goal is shown whole in the review. A longer one
  shows its first lines, its length ("2,340 characters") and a button that sends the rest; Start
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
   to the source when an offer expires, so the kept goal is deleted.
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
turn out to need hand-made Shortcuts, the recommendation is to drop writing into the person's note and use
a note of Looptender's own, which needs no Shortcut (see "If no write into the person's note is safe").

## How progress reaches the note

- What Looptender adds is plain lines at the end of the note, nothing else: a first line when the loop
  starts ("Looptender: started on Example-Mac."), and one line when the loop's structured records change: a
  usage limit and its reset time, a hold for a person, a pause, a stop, and "working again" after one of
  those. The text is Looptender's own; a hold's note and any transcript text never reach the note. A line
  whose outcome is unknown is not written again. At most 20 lines per loop.
- **Progress through the goal.** When the goal has several lines, the first message to the agent numbers
  them, for the agent only, and asks it to record the finished ones in `.looptender/note-progress.json` in
  the project, as `{"version":1,"done":[1,2]}`. Numbers only; Looptender accepts nothing else from that file
  and writes nothing while it is invalid. The note then gets a plain line such as "Looptender: the agent
  reports 2 of 5 parts done." The numbers never appear as a list in the note, and the person's words are not
  repeated back.
- **A line claims only what is known.** "The agent reports" is part of every progress line, and the last one
  reads "Looptender: the agent reports everything done.", not "finished". Looptender has verified nothing.
- **If the person wrote a checklist anyway**, its boxes may be ticked from the same file, as an extra, only
  if the tries show a tick is safe. A tick is repeated until it succeeds and changes nothing when the box is
  already ticked. Tying a tick to a recorded commit was considered and is not the rule, because a part such
  as "check the links" has no commit; the commit may be kept in Looptender's own records.
- Only the note the loop was started from is written. The agent gets no access to Notes.
- Looptender never deletes or rewrites the person's text. Which way of adding a line is safe is the open
  question of the next section.

## Routes for writing into the note

Seen means observed in a real try on one Mac with macOS 26.4. Round 3 of the tries, prepared and not yet
run, measures every "untested" cell below, with plain writing as the main case and a hand-made numbered
list, checklist, link and image as the extra cases.

| Route | Proven (seen) | Inferred | Untested |
| --- | --- | --- | --- |
| **AppleScript: rewrite the body with a line added** | It adds the line. Formatting written in as HTML is converted on the way in: a numbered list became bullets, a marked checklist a bullet, a link lost its target, headings became bold text. An unchanged write-back changed the HTML once, then was stable; the plain text did not change. | A numbered list, a checklist or a link the person made in Notes is damaged the same way. Plain paragraphs come through. | Whether plain paragraphs, a bold word and a heading made in Notes survive; whether a pasted image survives; what is lost when a person types during the write. |
| **Shortcut: "Append to Note"** | Nothing yet. | It adds at the end without touching the rest, because it does not rewrite the body. | Everything: whether generated, signed Shortcut files import; whether the rest of the note is unchanged; typing during a write; whether one Shortcut can be pointed at a note at run time; whether it runs from a background process; how long a run takes. |
| **Typing into the Notes window** (show the note, go to the end, paste) | Nothing yet. | Formatting survives, since it is what a person does. | Whether it works at all; the prompts. Known limits whatever the result: Notes must be in front, the screen unlocked, the person's clipboard and keyboard are taken for a moment. A fallback at most. |
| **A note of Looptender's own, beside the person's** | A program can create a note and rewrite it freely; plain lines and ☐ ☑ marks survive. | Safe, because no person formats or types in it. | Nothing that blocks it. Its cost is that progress is not in the note the person wrote. |

Which kinds of note a plain AppleScript append is safe for is not known yet. From what was seen, it is
**not** safe for a note holding a numbered list, a checklist or a link. Whether it is safe for a note of
plain paragraphs, which is now the main case, and for one holding an image, is what round 3 measures. If
plain writing survives and typing during the write loses nothing, AppleScript alone may serve the main
case with no Shortcut at all, and the other routes matter only for notes with lists, links or images.

## Limits

- The Mac must be on and signed in; Notes does the syncing.
- Lines are added, never replaced, so a long run leaves several status lines.
- A step the person rewords after the start can no longer be ticked.
- macOS with iCloud Notes only.
- A Mac that is asleep, off or offline does nothing and says nothing.
- The ready phrase is one more line to write; without it a goal waits ten minutes for one "Looks ready?".

## Unknown

- Everything marked unverified above.
- How a later write names the one note to the Shortcuts actions.
- Whether a Shortcut in the Share menu can open the review without a setting a person must turn on first.
- Whether Notes answers a program while closed, and whether listing a folder disturbs a person using Notes.
- Whether a tag shows in a note's plain text, and whether a checklist item's state can be read.

## Proposed sentences for AGENTS.md

Not applied. The owner decides this text.

**The start from the Mac.** After the fifth case's sentence on what the review shows:

> The review of a coordinator launch may be prepared from one Apple Notes note that a person hands to
> Looptender from Notes on the same device, through the Share menu or an equally direct act; Looptender reads
> that note's text once, as the goal the review shows, and never reads it again to decide anything; a
> hand-over from a BB thread or a supervised session is refused (a cooperative check), and the confirmation
> stays the review's.

**Writing into the note.** After the exceptions in the first Engineering rule:

> For a loop a person started from a note, Looptender may write into that one note, and no other: it adds
> its own plain lines at the end and may tick a checklist the note had at the start, and nothing else. What
> it writes comes only from its structured records (the loop's controls, a limit's reset time) and from a
> file of numbers the agent keeps in the project, never from transcript text or from the note; it never
> deletes or rewrites a person's text, a line whose outcome is unknown is not written again, and the agent
> gets no access to Notes.

**The folder.** After the sentences above, in the fifth case:

> When a person has set it up on a device, Looptender may create one Notes folder and, while that person
> leaves the watch on, read whether that folder is shared and the id and the creation and modification dates
> of the notes directly in it, and nothing of any other folder. Of a note there that is new or has changed,
> and is neither locked nor shared, it reads the text, once per change, to see whether its last line is the
> ready phrase and to offer the note as a goal; a note that is not ready is not kept, and the goal
> of one that is ready is kept only until that offer is answered or expires. Reading a note starts nothing: only a
> person's confirmation starts a loop. A shared folder is not watched, a shared or locked note is not read,
> and only one device watches a folder, by a person's choice.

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
The trial predates the owner's decision that a goal is ordinary text: its code still reads a title and
steps, ticks steps in the stand-in note and writes "Looptender: finished.". It is kept as the stand-in for
the progress file and the write plan, not as the final shape.

Run so far: the package and command tests; and, with the built binary in an isolated HOME, a scratch loop
whose checks wake a stand-in agent that records finished steps. `notes link` is refused from an agent's
session, as designed, so the whole chain through the built binary waits for a person to run it once.
Nothing of the folder watch or the Telegram start is built.
