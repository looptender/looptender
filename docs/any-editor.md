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

2. **Save it as plain text** in your project's folder, for example as `plan.txt`. In TextEdit choose Format, then Make Plain Text, before you save. A rich text file (`.rtf`) is sent with its formatting codes, which the agent has to read around.

3. **Run one command** in Terminal, in the project's folder:

   ```sh
   looptender start --goal plan.txt
   ```

4. **Read the review and type `yes`.** The review shows the goal file, the project, which agent and login are used, what the agent may do and which folders it may write, the limits, and where progress is written. Type `show` to read the first message in full. Anything other than `yes` cancels, and then nothing was written and nothing started.

5. **Close TextEdit and Terminal.** The work carries on.

## How many steps it takes

After the file is written:

| When | What you do | Count |
| --- | --- | --- |
| The first time for a goal file | the command, then `yes` | 2 |
| The first time, with both Claude Code and Codex installed and no standard route list | the command, a number for the agent, then `yes`. Add `--agent claude` or `--agent codex` to the command to skip the question | 3 |
| Later, same goal file: after a restart, or to check it is running | the command | 1 |
| Later, when the loop is complete or held and you changed the goal | `looptender resume -c …`, which the command and the progress file print in full | 1 |
| To watch progress | open the progress file once | 1 |

Before the first time ever, three things must already be true. Looptender is [installed](install.md). Claude Code or Codex is installed and signed in. The project is a Git project with at least one commit.

## What the command works out

- **The project** is the folder you run the command in. If that is not a Git project, it is the goal file's folder. `--project` names another.
- **The goal file** may be inside the project or outside it. Inside is simplest: the agent can always read it there. For a goal file outside the project, Claude Code is given a rule to read that one file and nothing else.
- **The agent** is Claude Code or Codex, whichever is installed, on the login it already has. With both installed, the first route of your [standard route list](routes.md) decides; with no list you are asked once.
- **Permissions.** The agent may change files in the project and mark the goal complete, the same [settings `init` offers](setup.md#let-a-headless-agent-edit-files). The review lists them exactly. Add `--read-only` to give none.
- **Limits** are the standard ones, and the review lists them.
- **The name** of the loop is the project folder's name and the goal file's name, for example `my-app-plan`. `--name` chooses another.

Every choice can be given as a flag, so another program can run the command up to the review. The review and the typed `yes` are always a person's, in a terminal: the command is refused from a BB thread, from a supervised session and when its input is not a terminal.

For any other agent, or other limits, use [`looptender init`](setup.md).

## Changing the goal while it runs

Edit the goal file and save. The agent is told to read the file at the start of every turn, so your change reaches its next turn. Nothing needs restarting.

Looptender does not copy the goal and does not send its text. It checks the file once, when you start: it must be a plain text file of at most 1 MiB that is not empty. After that Looptender does not read it, and never decides anything from it. It never writes to it.

If the loop is already complete or held, save your change and run the `resume` command that the progress file shows.

## Watching progress

Looptender writes a plain text file that any editor can show. The command prints its path. On macOS this opens it in TextEdit:

```sh
open -e ~/Library/Application\ Support/looptender/loops/my-app-plan/progress.md
```

It says whether the agent is running, done or waiting for you, when Git last showed a change, and any usage limit and when it resets. Below that is one line for each check that saw or did something new, newest first.

- **Where it is.** In Looptender's own folder for the loop, not in your project. Looptender writes into a project only where a person set a folder aside for it, so a progress file beside the goal needs a decision first.
- **What it is made from.** Only Looptender's own records: the agent's state, what a check did, changes Git shows, holds and usage limits. Nothing the agent wrote is copied into it.
- **When it changes.** Only when a check finds something new, so it can stay the same for a long time while the agent works. `looptender status -c …` says whether checks still run.
- **To stop it,** delete the file. It is only refreshed while it exists. A loop that was not started with `--goal` has none.

**Will the editor show the new text by itself?** That depends on the editor, and it has not been tried for this page. TextEdit was not tried: the session that wrote this could not open apps. If your editor does not reload a changed file, close the file and open it again.

## Stopping

```sh
looptender stop -c ~/Library/Application\ Support/looptender/loops/my-app-plan/looptender.yaml
```

`pause` holds the loop without stopping the agent's turn. See [controls](operations.md#starting-supervision).

## Limits to know about

- **A restart of the computer ends the supervisor.** Run the same command again afterwards; it asks nothing. A [service](services.md) keeps checks running across restarts.
- **One route.** At a usage limit the loop waits for the reset. To let another route take over, [add one](fallbacks.md) afterwards.
- **Codex cannot commit** with these permissions, and gets no network access. Claude Code can change files but is not given your tests or `git commit`.
- **The agent can edit the goal file** when it is inside the project, because it may change the project's files. It is told not to unless the file says it may.
- **Windows.** The review needs a terminal that can discard input typed ahead, which macOS and Linux terminals can. Elsewhere, use `looptender init --non-interactive --goal-file FILE`, then `looptender start -c`.

## What is not verified

- Tested only with offline fixtures and stand-in agents. No real Claude Code or Codex session has been started this way, and no real goal has been finished.
- Whether TextEdit or any other editor reloads the progress file by itself.
- Linux and Windows have not been tried by hand.
