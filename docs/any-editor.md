# Start a loop from a text file, in any editor

Write what you want in a plain text file, run one command, answer one review, and close the editor. A headless agent does the work and Looptender wakes it until the goal is done.

There is nothing for any one editor in Looptender. TextEdit is only the example here; Notepad, nano, VS Code or anything else that saves plain text works the same way.

From v0.7.0. Checked so far only with offline fixtures and stand-in agents; see [what is not verified](#what-is-not-verified).

## With TextEdit

1. **Write the goal.** Open TextEdit and write what you want and how you will know it is done. A list of steps is fine.

   ```text
   Add a page that greets the visitor by name.

   1. Add the page and link it from the home page.
   2. Add a test for it.

   Done when the example tests pass.
   ```

2. **Save it as plain text** in your project's folder, for example as `plan.txt`. In TextEdit choose Format, then Make Plain Text, before you save. The agent reads the file as it is saved, so in a rich text file (`.rtf`) it would see the formatting codes around your words. The file must be UTF-8 text; Notepad's Save As offers UTF-8 as the encoding.

3. **Run one command** in Terminal, in the project's folder:

   ```sh
   looptender start --goal plan.txt
   ```

4. **Read the review and type `yes`.** The review starts with what the agent may do and which folders it may write, because one `yes` grants all of it. Then it shows the goal file, the project, which agent and login are used, the limits, and where progress is written. Type `show` to read the first message, word for word as the agent receives it. Anything other than `yes` cancels, and then nothing was written and nothing started.

5. **Close TextEdit and Terminal.** The work carries on.

## How many steps it takes

**Before the first time on a computer, about ten.** Starting from nothing:

1. [Install Looptender](install.md).
2. Install Claude Code or Codex.
3. Sign in to it.
4. Have a folder for the project.
5. Make it a Git project (`git init`).
6. Make a first commit (`git commit --allow-empty -m "Initial commit"` is enough).
7. Write the goal.
8. Save it as plain text.
9. Open a terminal in the project's folder.
10. Run the command.
11. Read the review and type `yes`.

Steps 1 to 6 are done once. Most people who already use a coding agent have done them.

**For each later goal in a project that is set up, two**, after the file is written:

| When | What you do | Count |
| --- | --- | --- |
| A new goal file | the command, then `yes` | 2 |
| A new goal file, with both Claude Code and Codex installed and no standard route list | the command, a number for the agent, then `yes`. Add `--agent claude` or `--agent codex` to the command to skip the question | 3 |
| Later, same goal file, when the agent already has a session: after a restart, or to check it is running | the command | 1 |
| Later, same goal file, when the agent never started (you cancelled, or the start failed) | the command, then `yes` to a review of what is saved | 2 |
| Later, when the loop is complete or held and you changed the goal | `looptender resume -c …`, which the command and the progress file print in full | 1 |
| To watch progress | open the progress file once | 1 |

## What the command works out

- **The project** is the folder you run the command in. If that is not a Git project, it is the goal file's folder. `--project` names another.
- **The goal file** is best kept inside the project: the agent can always read it there. Codex can also read it anywhere else. For a goal file outside the project, Claude Code is given a rule to read that one file and nothing else, and only when the file's path is plain: no spaces, commas, parentheses, quotes, colons, backslashes or `* ? [ ] { } ! #`. Otherwise the command stops before the review and tells you to move the file into the project or rename it. It also stops there for a goal outside the project with `--read-only`, on Windows, or when another route of the loop runs Claude Code. Whether Claude Code honours such a rule for a path with a space was not tried, so spaces are refused.
- **The agent** is Claude Code or Codex, whichever is installed, on the login it already has. With both installed, the program is the one the first switched-on route of your [standard route list](routes.md) belongs to; only that route's provider is looked at for this choice. With no list you are asked once.
- **Permissions.** The agent may change files in the project and mark the goal complete, the same [settings `init` offers](setup.md#let-a-headless-agent-edit-files). The review lists them exactly, first. `init` asks about these permissions as a question of its own; here the one `yes` to the review grants them, which is why they lead the review. Add `--read-only` to give none.
- **Limits** are the standard ones, and the review lists them.
- **The name** of the loop is the project folder's name and the goal file's name, for example `my-app-plan`. `--name` chooses another.

Every choice can be given as a flag, so another program can run the command up to the review. The review and the typed `yes` are always a person's, in a terminal: the command is refused from a BB thread, from a supervised session, when its input is not a terminal, and when its output does not go to the screen (with `>` or `|`), since the review would then not be seen. Whatever was typed before the question appears is thrown away.

For any other agent, or other limits, use [`looptender init`](setup.md).

## Changing the goal while it runs

Edit the goal file and save. The agent is told to read the file at the start of every turn, so your change reaches its next turn. Nothing needs restarting.

Looptender does not copy the goal and does not send its text. It checks the file once, when you start: it must be a plain text file of at most 1 MiB that is not empty. After that Looptender does not read it, and never decides anything from it. It never writes to it.

If the loop is already complete or held, save your change and run the `resume` command that the progress file shows.

## Watching progress

Looptender writes a plain text file that any editor can show. The command prints its path. On macOS, for example, this opens it in TextEdit (the folder differs on Linux and Windows; use the path the command printed):

```sh
open -e ~/Library/Application\ Support/looptender/loops/my-app-plan/progress.md
```

Its first lines say where things stand: `RUNNING`, `WAITING FOR YOU`, `PAUSED`, or `DONE` when the agent has marked the goal complete. Then come the time of the last check, when Git last showed a change, and any usage limit and when it resets. Below that is one line for each check that saw or did something new, newest first.

- **Done means the agent says so.** Looptender does not check the work. Look at the project.
- **If the file is old, Looptender is not running.** The file gives the time of the last check and says after how many minutes that time means the supervisor has stopped, with the command that starts it again.
- **Where it is.** In Looptender's own folder for the loop, not in your project.
- **Beside the goal, if you ask.** On macOS and Linux, add `--progress-beside` to the command when you first start the loop. Looptender then also writes a shorter text to `plan.progress.md` in the goal file's folder, and the review names that file.
  - **What it says.** The status, the goal file's name and one line for each change of state. It carries no folder paths and no time of the last check, and it changes only when the loop's state changes, so it does not show whether Looptender is still checking; `looptender status -c …` does.
  - **Only the file Looptender made.** It is made only when no file of that name is there; if one is, the review says it will not be written. Looptender records which file it made, with an id it puts on the file's second line, and writes only that one: a file of yours with that name, a link, or a folder reached through a link is left alone. It never deletes anything there. A goal file that is itself a link is refused with `--progress-beside`.
  - **Text you add to it is overwritten** at the next change. Changing its first two lines, or emptying it, stops Looptender from writing it.
  - **When it is not written,** `looptender status -c …` says so and why, on its `progress:` line. If Looptender cannot save its own record of the progress files, every check says so until it can.
  - **Git.** When Looptender looks for the agent's progress in Git, it leaves out changes to this one file, committed or not, for as long as it is the file Looptender made and still writes: the recorded file, with its id on the second line, and no problem recorded for it. So Looptender's own writing never counts as the agent's work. Anything else under that name counts as usual (a file of yours, a folder, or the file once Looptender has stopped writing it), and so does a commit that includes the file.
  - **To stop it,** delete the file. It is not made again.
- **What it is made from.** Only Looptender's own records: the agent's state, what a check did, changes Git shows, holds and usage limits. What a check did is one of a fixed set of sentences. Nothing the agent wrote is copied into it.
- **Only a file Looptender made.** Looptender keeps a record, in the loop's own state folder, that it made this file when you started the loop with `--goal`. Without that record it writes no progress file, so a file of yours named `progress.md` is never touched, and a loop that was not started with `--goal` has none. It also writes none when its own folder is inside a Git repository. The record is its own file, `progress-file.json` in the loop's state folder, so the state format is unchanged and an older build ignores it: after going back to an older build the progress file stops changing, and its time of the last check shows that.
- **The file is replaced, not edited,** at each check. A deleted file comes back at the next check.

**Will the editor show the new text by itself?** That depends on the editor, and it has not been tried for this page. TextEdit was not tried: the session that wrote this could not open apps. Because the file is replaced at each check, an editor may keep showing the old one; close the file and open it again.

## Stopping

On macOS, for example:

```sh
looptender stop -c ~/Library/Application\ Support/looptender/loops/my-app-plan/looptender.yaml
```

`pause` holds the loop without stopping the agent's turn. See [controls](operations.md#starting-supervision).

## A folder of goals, without naming the file each time

A first part of a second way is built: a folder you set aside, where every plain text file is a goal. You write the goal, end it with `build it` on its own last line, and the file is offered for a review. It is built for macOS and Linux and checked only with offline fixtures; nothing about TextEdit itself has been verified.

1. **Once, turn the folder on,** in Terminal. The folder must be outside every project. Name the projects a goal there may go to:

   ```sh
   looptender goals folder add ~/Goals --project example-app=~/code/example-app --default-project example-app
   ```

   It shows what Looptender will read and write in the folder and asks for a typed `yes`.

2. **Write a goal** as a `.txt` or `.md` file directly in that folder, as ordinary text. To send it to another project you enabled, make `Project: name` its first line. End with the ready phrase on its own last line:

   ```text
   Add a page that greets the visitor by name.
   Done when the example tests pass.
   build it
   ```

3. **Look for goals,** then answer the review:

   ```sh
   looptender goals scan
   looptender goals review
   ```

   The scan starts nothing. The review shows the goal and the permissions and starts the agent on a typed `yes`.

4. **After the start, progress is in a second file beside yours,** `plan.progress.md` for `plan.txt`. Looptender never writes to your file.

What to know:

- **Nothing watches the folder yet.** You run `looptender goals scan` yourself.
- **Save as plain text.** A new TextEdit document is rich text: choose Format, then Make Plain Text, and save it as `.txt`. A file whose name ends in `.rtf` is never opened or changed, and the scan says so. A `.txt` file that holds rich text all the same is read, found so, and left as it is.
- **`Build it` works too.** TextEdit capitalises the phrase at the start of a line; case does not matter.
- **A change or an answer goes below, in the same file,** ended with the ready phrase, as in a note. The scan recognises it as a change. **It is not delivered yet:** sending a change or an answer to the running loop is not built, so nothing happens with it. It takes one of the places for waiting goals until you delete it; at most five wait. Do not edit the text that was there when the loop started; then nothing more is picked up from that file.
- **One file instead of two is a choice,** `--append-to-goal-file` when you turn the folder on. Looptender then adds its lines at the end of your file. An editor that has the file open does not show them until you open the file again, and if you save, it may warn that the file changed; saving anyway removes Looptender's lines. Looptender adds them once more at the next scan and not again after that. Text you add below its lines, ended with the ready phrase, is recognised as a change. **It is not delivered yet:** sending it to the running loop is not built, so nothing happens with it, and it takes one of the places for waiting goals until you delete it; at most five wait. Do not edit the text above Looptender's lines; then nothing more is picked up from that file.
- **Turning the folder off does not stop a loop that already started.** `looptender goals folder off` stops the scan and the reviews. A running loop keeps rewriting its progress file beside the goal until you stop the loop.
- **An agent's session can run the scan.** A scan starts nothing. In the folder it can write only the progress file or the lines for a goal whose start you confirmed, when those could not be written at the start, and put Looptender's lines back once.
- **Two goals, one progress file name.** `plan.txt` and `plan.md` would both get `plan.progress.md`, so once that file is there the other goal is not read, and the scan says so. A file of your own with that name has the same effect.
- **Keep the folder out of every repository.** A folder inside a Git working tree or a bare repository is refused. A repository somewhere else that names this folder as its work tree (`core.worktree` or `GIT_WORK_TREE`) is not detected, because nothing in or above the folder shows it; do not set one up.
- **A goal that names no project needs a default project.** Making a new project folder for it is not built.
- **Not on Windows.** The commands answer with one line saying so.

The details, and everything that is not built, are in [the file source, as built](design/goal-inbox.md#the-file-source-as-built).

## Limits to know about

- **A restart of the computer ends the supervisor.** Run the same command again afterwards. It asks nothing when the agent already has a session; if the agent never started, it shows the review again. A [service](services.md) keeps checks running across restarts.
- **Starts are counted.** A start that opens an agent's first session takes a place in the device's record of coordinator launches, the same one Studio uses: one launch at a time, and six in 24 hours across Studio and the terminal. When another launch is running or the six are used, the command says so before its review and writes nothing. A start that ends without a clear result is counted too, and holds the loop for you: check it, run the same command again, then `looptender resume -c` with the path it names. Starting a loop whose agent already has a session is not counted.
- **One route.** At a usage limit the loop waits for the reset. To let another route take over, [add one](fallbacks.md) afterwards.
- **Codex cannot commit** with these permissions, and gets no network access. Claude Code can change files but is not given your tests or `git commit`.
- **The agent can edit the goal file** when it is inside the project, because it may change the project's files. It is told not to unless the file says it may.
- **Windows.** The review needs a terminal that can throw away what was typed before the question, which macOS and Linux terminals can. Elsewhere, use `looptender init --non-interactive --goal-file FILE`, then `looptender start -c`.

## What is not verified

- Tested only with offline fixtures and stand-in agents. No real Claude Code or Codex session has been started this way, and no real goal has been finished.
- Whether TextEdit or any other editor reloads the progress file by itself.
- Whether Claude Code honours a read rule for a path with a space. Such paths are refused.
- Linux and Windows have not been tried by hand.
- The goal folder's tests use plain files only. What an editor does with a file that was appended to while open was observed once, with TextEdit on macOS, and not with any other editor or system.
