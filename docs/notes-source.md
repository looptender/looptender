# Apple Notes as a place to write goals

On a Mac, a person can write a goal as a note and have looptender offer it for a review. This page describes what is built; the rules looptender keeps for it are in [AGENTS.md](../AGENTS.md).

Reading and Looptender's own lines are built. Changes and answers written below a started goal are not recognised yet.

## Turning it on

```
looptender notes enable --project DIR [--folder NAME] [--phrase TEXT]
```

This is a person's step. It is refused from a session that carries a BB thread or supervisor marker (a cooperative check, not proof of a person), outside a terminal, and on anything but a Mac. It prints what it will do and waits for a typed `yes`. Then it creates one Notes folder, named `Looptender` unless `--folder` says otherwise, in the default Notes account, and records that folder's id, the project and the ready phrase (`build it` unless `--phrase` says otherwise) in `notes-source.json` under looptender's own state folder.

macOS may ask whether the program may control Notes. Looptender does not answer that question.

If Notes does not confirm the folder, nothing is recorded and looptender does not try again by itself; the folder may or may not exist. Turning the source off and on again keeps the same folder: a second folder is never made while one is recorded.

`looptender notes off` turns it off; anyone may. The folder and its notes stay. `looptender notes status` shows the folder's name, the project and the phrase.

## One read

```
looptender notes read
```

One read asks the Notes app, and nothing else, about the notes directly inside that one folder:

- each note's id, when it last changed, how many attachments it has, and whether the folder or the note is shared or locked;
- the text of a note, only when it is new or changed since the last read and is neither shared nor locked.

A note whose last non-empty line is the ready phrase is offered at once. A note without it is read once more when it has gone ten minutes without a change, and offered then as "looks ready?", once. Whether to offer is decided by the shared rules in `internal/goalinbox`, and the offer is kept in the same record the other sources use.

Nothing is read in a shared folder. No attachment is opened. The output is counts only: it never shows a note's name, id or text. Nothing runs this by itself yet: no check or daemon reads Notes, so a person or a schedule they own runs the command.

Only the device that turned the source on reads the folder. The same record copied to another device is refused there.

## Review and start

`looptender goals review` shows an offered note like any other offered goal, and starts its loop on a typed `yes`. Before it shows the review, looptender lists the folder again: a note that is gone, or whose text changed, is not shown, and a note that became shared or locked, or that Notes would not answer for, is left waiting. At the confirmation it reads the note's text once more and starts only what the review showed.

The review says where the goal came from, when the note last changed, and how many attached items it has that looptender does not open. A goal that needs a picture or a file should link to it as plain text.

## Looptender's lines in the note

For a loop started from a note, looptender adds one plain line at the end of that note when the loop's state changes: working, waiting for you, paused, stopping, marked done by the agent, or taken over by another loop. A line holds the time and one fixed sentence. It comes from looptender's own record of the loop's controls only; nothing an agent wrote is put in a note.

Notes gives a program no way to add to a note, only to write its whole body. So just before each write looptender lists the folder and reads the note's stored body, and writes the body back with its line added only when all of this holds:

- the note has no attachment, and is neither locked nor shared;
- its body holds nothing but paragraphs, line breaks, bold, italic, underlined and sized text. A list, a checklist, a link, a table, or anything else, and it does not write there;
- the note has not changed since it was read a moment before. If it has, nothing is written at that check and the next check tries again.

Otherwise it creates one note of its own in the same folder, whose first line says why ("Looptender: your goal note has a link, so these lines are kept here and your note is left as it is."), and from then on writes only there for that loop. The read never offers one of looptender's own notes as a goal, nor any note whose text begins "Looptender: ".

When an outcome is not known (Notes did not confirm a write or a new note), looptender stops writing lines for that loop and does not try again; the loop itself goes on. It also stops when the goal note is gone, when its own note can no longer be written safely, and after 100 lines. Nothing is written while the source is off, on another device, or while the folder is shared. `looptender notes status` says, for each loop started from a note, how many lines were written, where, and why writing stopped.

## Limits

- One folder and one project per device. A note cannot choose another project yet.
- A note handed over from the Notes share menu is not built.
- Pausing goals on a device and a project's standing stop are not built for any source yet, so this one reports neither.
- Not measured against the Notes app: the three scripts in `cmd/looptender/notes_reader.go` compile, and the date form they return was checked, but no part of this has run against Notes. The tests use a stand-in for the Notes app. Open questions a first real run answers: whether creating a folder with a name that exists is refused, whether "the notes of a folder" leaves out notes in a folder inside it, and what macOS asks.
- Text typed in Notes itself, as opposed to text put there by a program, has not been compared with what looptender reads.
- Not measured for writing: what a rewrite does to text typed in Notes itself, and what is lost if a person is typing at the moment of a write. The check that the note did not change is made inside Notes just before the write, not together with it.
- A write asks Notes up to three times, each with a 30 second limit, during a check.
