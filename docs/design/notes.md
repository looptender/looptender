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
4. Progress appears in that same note, as plain lines Looptender adds below the person's text. Notes syncs
   it to every device.
5. At a usage limit, or when a person is needed, one plain line there says so.
6. To change the goal or answer a question, the person writes below Looptender's lines, in the same note,
   and ends with the ready phrase again.

Looptender writes into the goal note only while that note has no attachment, checked just before every
write, because a write destroys attachments. When the note has one, Looptender's lines go to a note of its
own beside it, and say so (see "Where Looptender writes").

Decided by the owner on 2027-01-02: a goal is ordinary text. Numbers, lists and checklists are never
required and Looptender never offers them; what Looptender adds is plain lines. A numbered list, a
checklist, a link or an image are the "what if the person uses them anyway" cases: they must survive, and a
checklist the person did write may be ticked if that proves safe, as an extra.

Acts for each goal after the note is written: **one**, the tap. Acts once, to set it up: **four** (see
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

A second try on the same note, ordinary writing put in by program and then two blocks of plain lines added
by rewriting the body:

| Question | Finding |
| --- | --- |
| Plain paragraphs | **Seen: unchanged**, as words and as stored, after both rewrites. |
| A bold word | **Seen: still bold** after both. |
| A heading (stored by Notes as larger bold text) | **Seen:** words unchanged; the stored form changed once (a line break added) and was stable on the second rewrite. |
| The ready phrase on its own last line | **Seen: still a line of its own.** |
| An image | **Seen: destroyed.** A program could attach a small image (Notes then counted 2 attachments). The image never appears in the HTML body at all. After the first body rewrite the count was still 2 but the image could no longer be exported; after the second the count was 0 and two blank lines were left where it had been. |

What this means: **AppleScript is fit for reading. Its only write replaces the whole body, and the body
does not carry attachments, so a rewrite destroys every image or other attachment in the note.** It also
converts formatting on the way in: a numbered list to bullets, a link to plain underlined words. Ordinary
paragraphs, a bold word and heading-sized text came through. That a list or a paragraph a person typed in
Notes itself behaves the same is expected, not yet seen: both tries put their text in by program.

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

## Where Looptender writes

Turning the Notes source on at setup is the person's consent to this; the setup step shows that Looptender
writes its lines into the goal note.

**Into the goal note, below the person's text**, by rewriting the body with its lines added. Just before
every write Looptender checks, and writes there only when all of these hold:

1. The note has **no attachment** (the count Notes reports is 0). One image, and it does not write there.
2. The stored body holds only what the tries showed survives a rewrite: paragraphs, bold or italic words
   and heading-sized text. A list, a checklist, a link or a table, and it does not write there.
3. The note is neither locked nor shared, and is the note the loop was started from.

**Otherwise into a note of its own, beside it.** Looptender creates one note in the same folder, named from
the goal note ("Tidy the example site · Looptender"), and its first line says why: "Looptender: the note
has an image, so these lines are kept here and your note is left as it is." From then on it writes only
there for that loop, and the goal note is read and never written. In its own note it replaces its lines
instead of piling them up. The watch ignores its own notes by their ids, and by a first line that begins
"Looptender"; they are never offered as goals.

Neither way needs a Shortcut, an extra setup act, or anything beyond the permission to control Notes.

**Advice for a goal that needs an image or a file: link to it.** Paste its address or its file path into
the note as plain text, instead of putting the image or file in the note. Then the note has no attachment,
Looptender can keep writing into it, and the agent gets something it can open. Use the plain address, not
words turned into a link: a formatted link was seen to lose its target on a rewrite. Whether a plain
address that Notes turns into a link by itself keeps working after a rewrite is not measured yet.

Two things about writing into the goal note are not measured yet, and the design carries them as open
risks: what a rewrite does to text a person typed in Notes itself (both tries put their text in by
program), and what is lost when a person is typing in the note at the moment of a write. Writing through
Shortcuts or through the Notes window stays in "Routes for writing" below as alternatives; neither is part
of this.

## Starting from the Mac (built first)

1. The Share menu item runs Looptender with the one note the person shared. It is refused from a BB thread or
   a supervised session, as `start` is (a cooperative check).
2. Looptender reads that note's text once. The goal is the whole text, without the ready phrase; the first
   line is its title. It refuses an empty note, one over the size cap, a locked note or a shared note.
3. It prepares the coordinator review a person already confirms today in their own local Studio session, with
   the goal filled in and the last project preselected. The start is the existing fifth case, with its caps
   and its hold on an unknown outcome. Nothing is loosened.
4. On confirmation it records, in the loop's own files, the note's id and the goal as read. The note is
   read again only for what the person adds below (see "Changes and answers").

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
- As a backstop, the starting device's first line changes the goal note's modification date. Any other
  device's open review for that note is then void, and a note that already carries a Looptender line is
  never offered again as a new goal. Where the lines go to Looptender's own note instead, the other device
  sees that note, whose first line names the goal note, and voids its review the same way; that is weaker,
  because it depends on reading that line.
- What remains: until that write has synced, a person who received two reviews (each names its device)
  could tap both. Closing that window needs a shared record between devices, which is not designed here.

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

Four acts. The confirmation in step 5 also shows that Looptender writes its lines into the goal note, and
into a note of its own when the goal note has an attachment. No Shortcut is needed for any of this. After
that: write a note in the folder, end it with the ready phrase, tap Start.

## How progress reaches the person

- What Looptender writes is plain lines: a separator and a first line when the loop starts ("Looptender:
  started on Example-Mac."), a progress line, and one status line when the loop's structured records
  change: a usage limit and its reset time, a hold for a person, a pause, a stop, and "working again" after
  one of those. The text is Looptender's own; a hold's note and any transcript text never reach a note.
- In the goal note the lines are added, never replaced, at most 20 per loop, and a line whose outcome is
  unknown is not written again. In Looptender's own note they are replaced in place.
- **Progress through the goal.** When the goal has several lines, the first message to the agent numbers
  them, for the agent only, and asks it to record the finished ones in `.looptender/note-progress.json` in
  the project, as `{"version":1,"done":[1,2]}`. Numbers only; Looptender accepts nothing else from that file
  and writes nothing while it is invalid. The line reads "Looptender: the agent reports 2 of 5 parts done."
  The person's words are not repeated back.
- **A line claims only what is known.** "The agent reports" is part of every progress line, and the last one
  reads "Looptender: the agent reports everything done.", not "finished". Looptender has verified nothing.
- The agent gets no access to Notes.

## Changes and answers

The direction, approved by the owner for the file source and taken over here; the exact rule sentence is
still theirs. Looptender keeps the person's note's text as it was at the confirmed start. Text the person
adds **after** that, ending with the ready phrase again, is a change to the goal or an answer to a question.
It is noticed the same way a new note is (the modification date changes, the text is read, the last line is
the phrase), and it goes through the same review before it reaches the agent. In the goal note that text
sits below Looptender's lines, which Looptender recognises as its own from its record of what it wrote. Text changed **inside** the
part that was there at the start is not a follow-up: it is shown to the person as "the earlier part changed"
and nothing is sent.

This replaces the earlier rule that the note is never read after the start. What stays: reading decides
nothing by itself, only a person's confirmation sends anything to an agent, and Looptender never reads a
note to decide a wake, a control, a route or a hold.

## Routes for writing

Seen means observed in a real try on one Mac with macOS 26.4, with text put in by program.

| Route | Proven (seen) | Inferred | Untested |
| --- | --- | --- | --- |
| **A note of Looptender's own, beside the person's** (used when the goal note has an attachment or formatting that would not survive) | A program can create a note, address it by id and rewrite it; plain lines and heading-sized text survive repeated rewrites. | Safe, because no person formats or types in it and it holds no attachment. | Nothing that blocks it. |
| **AppleScript: rewrite the goal note with lines added** (the normal way, with the checks above) | Paragraphs, a bold word, heading-sized text and the ready-phrase line survive. Every attachment is destroyed. A numbered list becomes bullets, a marked checklist a bullet, a link loses its target. | Text a person typed in Notes itself behaves like text put in by program. | Text a person typed in Notes itself; what is lost when a person types during the write. |
| **Shortcut: "Append to Note"** | Nothing yet. | It adds at the end without touching the rest. | Everything: whether generated, signed Shortcut files import; whether the rest of the note, attachments included, is unchanged; typing during a write; pointing one Shortcut at a note at run time; a background run; how long a run takes. |
| **Typing into the Notes window** | Nothing yet. | Formatting and attachments survive, since it is what a person does. | Whether it works; the prompts. Whatever the result: Notes in front, screen unlocked, the person's clipboard and keyboard taken for a moment. A fallback at most. |

A plain AppleScript append into a person's note is safe, on what has been seen, only for a note of
ordinary paragraphs with bold words or heading-sized text and **no attachment**. It is not safe for a note
with an image or any other attachment, a numbered list, a checklist or a link.

## Limits

- macOS with iCloud Notes only.
- A Mac that is asleep, off or offline does nothing and says nothing.
- A note with an image, a list, a checklist or a link gets its progress in a second note, not in itself.
- In the goal note Looptender's lines are added and never replaced, so a long run leaves several.
- The ready phrase is one more line to write; without it a goal waits ten minutes for one "Looks ready?".
- Progress is what the agent reports; Looptender verifies nothing.

## Unmeasured

- Writing that a person typed in Notes itself: how it reads, and what a body rewrite does to it. Both tries
  put their text in by program.
- Anything with Shortcuts: whether generated files sign and import, what an append leaves untouched,
  ticking a box, pointing one Shortcut at a note, a background run.
- Typing while a write happens, by any route.
- A plain address pasted into a note, which Notes links by itself: how it reads, and whether it is still
  the same text and still opens after a body rewrite.
- The macOS prompt's wording (the terminal used was already allowed), whether Notes answers a program while
  closed, how fast a change reaches another device, whether a tag shows in a note's plain text.
- Whether a move into the folder can be told apart from a late sync.

## Proposed sentences for AGENTS.md

Not applied. The owner decides this text. Main's `AGENTS.md` now has the goal-source rules for a folder of
text files. They already cover, for any source: that a source a person turned on may offer "the text of one
file or note", the ready phrase and the ten-minute rule, the review and where it may be confirmed, the
standard preset, the caps, expiry, and a changed goal voiding its review. They do not cover anything done in
Apple Notes: the permission to list and read is written only for "one folder that person chose" of files
("the names, sizes and modification times of the entries", "the content of a text file there"). So both
passages below are needed, and nothing that touches Notes is built before them.

**Reading (the Notes source).** After "only the device the marker names scans.":

> A person may also turn on Apple Notes as a source on a Mac, from a session carrying no BB thread or
> supervisor marker (a cooperative check). Looptender then asks the Notes app, and no other app, only about
> the notes that person handed to it from Notes and the notes directly inside the one Notes folder it
> created for this at setup, and about nothing else in Notes: each note's id, its creation and modification
> dates, how many attachments it has, and whether the folder or the note is shared or locked. It reads the
> text of such a note when the note is new or changed and is neither shared nor locked, to compare its last
> non-empty line with the ready phrase the person chose, and once more at the confirmation; that comparison
> decides only when a review is prepared, and never starts, grants or chooses anything. It opens no
> attachment, does not watch a shared folder, keeps a copy of a goal only while its offer is open, except
> that a started loop keeps its goal, and only the one Mac the person chose reads that folder.

**Writing (into the goal note, or a note beside it).** After the goal-file sentence in the first Engineering
rule ("...and writes nothing else there."):

> For a loop a person started from a note, Looptender may add its own plain lines at the end of that one
> note, and of no other, by reading the note's body and writing it back with those lines added, from its own
> structured records only and never from transcript text. Just before each write it checks the note: if it
> has an attachment, a list, a checklist, a link or a table, or is locked or shared, it does not write
> there; it then creates one note of its own in the same folder, says so in that note's first line, and
> writes only there for that loop. It never removes or changes a person's text, writes nothing else in
> Notes, and the agent gets no access to Notes.

Not in either passage, on purpose:

- **Changes and answers** (text a person adds below, after the start). The files source needs the same
  sentence and the owner writes it once for both.
- **The agent's progress numbers.** This design's `.looptender/note-progress.json` is not in the approved
  goal-file rule, which allows Looptender's own structured records only. The Notes source follows whatever
  record the files source uses; it does not add a second one.
- **The start from the Share menu.** "The notes that person handed to it from Notes" is what it needs; the
  confirmation is the review the landed rules already describe.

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
