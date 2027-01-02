# A note as the place to write a goal and watch it get done

Status: design for a decision, with a stand-in trial. Nothing here is released, and `AGENTS.md` is unchanged.
Findings marked **unverified** come from reading the files Notes ships with macOS 26.4, not from a real try.
The real tries are prepared and wait for a person to run them; this document is updated when they have run.

## The experience

1. A person writes a note in Apple Notes: a title and a checklist of steps, on the Mac or the phone.
2. On the Mac they choose Share, then **Start with Looptender**. One review appears: the goal as read, the
   project folder, the agent, the limits. They confirm.
3. They close Notes. A headless agent works; Looptender wakes it between steps.
4. The checklist ticks itself, step by step, and Notes syncs that to the phone.
5. At a usage limit, or when a person is needed, one plain line appears at the end of the note.

Acts after the note is written, as designed: **two** every later time (Share ▸ Start with Looptender, then
Confirm), while the project stays the same. The first time costs more: add Looptender's Shortcut, answer the
macOS prompts, and choose the project folder in the review. The real counts are **unverified** until the tries
run, and this section will state them.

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

## How starting works

Stage 1, on the Mac:

1. The Share menu item runs Looptender with the one note the person shared. It is refused from a BB thread or
   a supervised session, as `start` is (a cooperative check).
2. Looptender reads that note's text once and parses it: the first line is the title, every other non-empty
   line is a step. It refuses a note with no steps, more than 40 steps, two steps with the same text, a locked
   note or a shared note.
3. It prepares the coordinator review a person already confirms today in their own local Studio session, with
   the goal filled in and the last project preselected. The start itself is the existing fifth case, with its
   caps (one at a time per device, capped per day) and its hold on an unknown outcome. Nothing is loosened.
4. On confirmation it records, in the loop's own files, the note's id, the title and the steps as read. The
   note is never read again: steps added or reworded later are not part of the goal.

Stage 2, from the phone (design only, not built):

1. Once, on the Mac, the person names one Notes folder and sets what a start from it uses: the project, the
   route, the permissions and the limits.
2. On the phone they write a note in that folder. Looptender on the Mac lists that one folder, and no other,
   to notice a new note that has stopped changing.
3. It reads that note once and sends the review (title, steps, project, agent, limits) to the person's paired
   Telegram account, with a Start button. The goal text leaves the device to Telegram at this step, and the
   setup says so.
4. Start, pressed by the paired account, confirms that one review, once. Same limits as a start today: one at
   a time per device, the day's launch cap, the paired account only, nothing loosened, and an unknown outcome
   holds the loop for a person and is never retried. A review nobody confirms expires, and that note's text
   is not kept.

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
- Looptender never deletes or rewrites the person's text. If the tries show that no write is safe while a
  person types, the design falls back to lines added at the end only, and says so here.

## Limits

- The Mac must be on and signed in; Notes does the syncing.
- Lines are added, never replaced, so a long run leaves several status lines.
- A step the person rewords after the start can no longer be ticked.
- Ticking is reported by the agent; a ticked step means the agent recorded it as finished, not that
  Looptender verified the work.

## Unknown

- Everything marked unverified above, and how fast a change reaches the phone.
- Whether a Shortcut in the Share menu can open the review without a setting a person must turn on first.
- Stage 2: whether a folder can be listed while Notes is closed, and how to tell that a person has finished
  writing.

## Proposed sentences for AGENTS.md

Not applied. The owner decides this text.

Stage 1, after the fifth case's sentence on what the review shows:

> The review of a coordinator launch may be prepared from one Apple Notes note that a person hands to
> Looptender from Notes on the same device, through the Share menu or an equally direct act; Looptender reads
> that note's text once, as the goal the review shows, and never reads it again to decide anything; a
> hand-over from a BB thread or a supervised session is refused (a cooperative check), and the confirmation
> stays the review's.

Stage 1, after the exceptions in the first Engineering rule:

> For a loop a person started from a note, Looptender may write into that one note, and no other: it ticks the
> steps the note had at the start and adds its own fixed status lines at the end, and nothing else. What it
> writes comes only from its structured records (the loop's controls, a limit's reset time) and from a file of
> step numbers the agent keeps in the project, never from transcript text or from the note; it never deletes
> or rewrites a person's text, a line whose outcome is unknown is not written again, and the agent gets no
> access to Notes.

Stage 2, after the stage 1 sentence on the review:

> When a person has named one Notes folder for it on a device, Looptender may list that folder's notes, and no
> other's, to notice a new one, read that note once to prepare a review, and send the review to the person's
> paired Telegram account; Start pressed there by the paired account confirms that one review, once. Such a
> start uses only the project, route, permissions and limits the person set for that folder on the device,
> loosens nothing, is one at a time per device and counts against the day's launch cap; an unknown outcome
> holds the loop for a person and is never retried, and a note nobody confirms is not kept.

## The trial

`internal/notes` holds the goal parser, the progress file, the pure plan of writes and a `Writer` interface.
`looptender notes link` and `notes sync` drive it against a text file that stands in for the note.

Real: parsing, the once-only read, the record of what was written, the fixed lines, the refusal from an
agent's session. Stand-in: the note (a text file), the agent, the account, the review (a typed "yes" in a
terminal in place of Studio) and the Share menu. The Apple Notes writer replaces the stand-in behind the
same interface once the tries have run.
