# Using Looptender with VS Code

There is no Looptender extension for VS Code, and none is planned: you use
VS Code's terminal, and Looptender Studio in a tab.

**How do you work?**

| What you want | Use |
| --- | --- |
| I talk to my agent in the editor's chat and want to keep doing that | [Watch the chat](#watch-the-chat) |
| I want to hand over a goal and let it run | [Hand over a goal](#hand-over-a-goal) |

You can use both, for different work.

<a id="watch-the-chat"></a>

## Watch the chat

You keep talking to Claude Code or Codex in its panel. Looptender watches that
one chat through [Sessionpipe](sessionpipe.md), a separate program that reports
what agent sessions are doing.

**What it adds today**

- It shows whether the agent is working, between turns or waiting for you, in
  `looptender status` and in Studio, beside your other loops.
- You can turn on [waking an idle session](sessionpipe.md#waking-an-observed-session-opt-in).
  For Claude Code, first tell the chat: "Run `sessionpipe wait` in the
  background and keep it running." A wake is
  [sent only while that runs](sessionpipe.md#a-claude-code-chat-has-to-be-listening)
  ([what has been seen](#what-has-been-seen)).
- From v0.7.0, a Claude Code chat can hand work to
  [lanes](native-lanes.md#lanes-for-an-observed-coordinator), separate agents in
  the background, once you set them up for its loop. A real chat
  in VS Code [did this](testing.md#lanes-from-a-vs-code-chat-2027-01-01).

**What it cannot do yet**

- Move the chat to another model or account at a usage limit.
- Stop the agent, or send it a retry after an error.
- Watch chats that VS Code runs itself, such as Copilot.

<a id="watch-the-chat-steps"></a>

### Steps

1. [Install Looptender](install.md), and Sessionpipe 0.18.0 or later. Run
   `sessionpipe install` once. For Codex, also run `codex` in a terminal, type
   `/hooks` and trust the hooks.
2. Start a new chat and say: "Run `looptender init --agent sessionpipe` and show
   me what it prints." From v0.7.0 setup
   [finds the chat's own session](sessionpipe.md#setting-up-from-inside-the-chat).
   This step has not been tried in a real editor chat. If it fails, and in earlier
   versions, ask Claude Code: "Run `echo $CLAUDE_CODE_SESSION_ID` and show me the
   result." For Codex, run `sessionpipe tail --tier 0 --json` in the terminal while
   it works, and copy `session.id`. Then, in VS Code's terminal (for Codex,
   `codex:<id>`):

   ```sh
   looptender init --agent sessionpipe --session claude-code:<id>
   ```

3. On macOS or Linux, run the printed `looptender finish …` command in a
   terminal that can discard queued input. [Review the sink and loop settings](sessionpipe.md#finishing-the-setup-in-one-review)
   before typing `yes`. Read the remaining steps even if the command succeeds.
   Resolve sink conflicts and complete any steps you left out. Skip steps
   already completed.

   For manual setup, run `sessionpipe sink list`. Stop if the list is
   unavailable or shows conflicting writers for the file. Reuse an active
   tier-0 sink by setting `sessionpipe.events_file` to its private file's
   absolute path. A second chat can use the same `orchard.jsonl` as the first.
   Skip the add if setup already added the sink. Only run the printed
   `sessionpipe sink add` for an unused name and a private, unused destination.
   A duplicate name [replaces the existing sink](sessionpipe.md#letting-setup-add-the-sink).
   Run the printed `enable` command.

4. Send the chat one message. Run the printed `service install` command or
   `start --background` to keep checks running.
5. Run the `doctor -c …` line it prints, and do what its last line says.
6. Setup ends with a [short text for the chat](sessionpipe.md#the-text-for-the-chat),
   which tells its agent about the loop. Paste it if you ran setup in the terminal.
   Then [open Studio in a tab](#studio-in-a-tab).

[A chat in VS Code](sessionpipe.md#a-chat-in-vs-code) has the details: questions
that wait for you, closing the chat's tab or VS Code (the loop then
[waits](sessionpipe.md#a-closed-chat-waits) for that chat to be opened again),
and Codex.

<a id="hand-over-a-goal"></a>

## Hand over a goal

You write down a goal. Looptender starts the agent, keeps it going, and can move
it to [another model or account you set up](fallbacks.md) at a usage limit. The
agent works in the background: it does not appear in the chat panel.

1. [Install Looptender](install.md), and sign in to the agent's command line
   program, such as `claude` or `codex`.
2. Open your project in VS Code. It must be a Git project with at least one
   commit. In VS Code's terminal, run `looptender init` (on Windows,
   `looptender init --advanced`).
3. Answer the questions: a name, the goal and how to check it, and the agent.
   Say yes to [letting it change files](setup.md#let-a-headless-agent-edit-files)
   if the goal needs that.
4. Run the `doctor -c …` line it prints, and fix any errors.
5. Run the `start --foreground -c …` line it prints. It stops when you close
   that terminal; `--background` instead keeps it running.
6. [Open Studio in a tab](#studio-in-a-tab) from a second terminal.

[Guided setup](setup.md) has the details.

<a id="studio-in-a-tab"></a>

## Studio in a tab

```sh
looptender studio --no-open
```

Select the link it prints within 30 seconds. It works once; run the command
again for a new one. VS Code can open it in a tab of
[its own browser](https://code.visualstudio.com/docs/debugtest/integrated-browser).
The command is there from v0.6.0, and on Windows from v0.7.0, where
[Studio is read-only apart from Ask](windows.md#studio-on-windows).

## What has been seen

- **Studio in a VS Code tab:** seen on 2027-01-01 on macOS, with VS Code 1.151.1
  and Looptender v0.6.0. It opened, its Settings page was readable with the file
  list, the terminal and a chat panel open, and moving between pages worked.
- **Not tried there:** Studio's controls, such as pause and stop, and whether it
  stays signed in.
- **Watching a chat:** one Claude Code chat was watched inside the same VS Code
  on macOS the same day ([what was seen](design/vscode.md#seen-in-vs-code-on-2027-01-01)).
- **Waking an open chat:** two wakes were answered in the open chat on the same
  day, with `sessionpipe wait` running there: one in the
  [wake trial](testing.md#sessionpipe-a-wake-into-an-open-vs-code-chat-2027-01-01) and one in the
  [lanes trial](testing.md#lanes-from-a-vs-code-chat-2027-01-01). One sent earlier, without it, was
  answered by a copy; Looptender now sends nothing then
  ([what was seen](sessionpipe.md#a-wake-in-an-open-chat)).
- **Lanes from a chat:** one Claude Code chat started two lanes and reported their
  results ([the record](testing.md#lanes-from-a-vs-code-chat-2027-01-01)).
- **Not seen yet:** a Codex chat in a running editor, handing over a goal from
  VS Code's terminal, and any of this page in VS Code on Windows or Linux.
