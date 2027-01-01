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
  For the wake to reach an open Claude Code chat, first tell the chat: "Run
  `sessionpipe wait` in the background and keep it running." Without it, a copy
  of the session answers and the chat shows nothing. This
  [worked once](#what-has-been-seen).
- From v0.7.0, a Claude Code chat can hand work to
  [lanes](native-lanes.md#lanes-for-an-observed-coordinator), separate agents in
  the background, once you set them up for its loop. This has not been tried
  from a chat in a real editor.

**What it cannot do yet**

- Move the chat to another model or account at a usage limit.
- Stop the agent, or send it a retry after an error.
- Watch chats that VS Code runs itself, such as Copilot.

<a id="watch-the-chat-steps"></a>

### Steps

1. [Install Looptender](install.md), and Sessionpipe 0.18.0 or later. Run
   `sessionpipe install` once. For Codex, also run `codex` in a terminal, type
   `/hooks` and trust the hooks.
2. Start a new chat. In Claude Code, ask: "Run `echo $CLAUDE_CODE_SESSION_ID`
   and show me the result." For Codex, run `sessionpipe tail --tier 0 --json` in
   the terminal while it works, and copy `session.id`.
3. In VS Code's terminal, with that id (for Codex, `codex:<id>`):

   ```sh
   looptender init --agent sessionpipe --session claude-code:<id>
   ```

4. Run `sessionpipe sink list`. Stop if the list is unavailable or the file
   has conflicting writers. Reuse an active tier-0 sink by setting
   `sessionpipe.events_file` to its private file's absolute path. For example,
   a second chat can read the same `orchard.jsonl` as the first. Only run the
   printed `sessionpipe sink add` command for an unused name and an unused
   destination in a private folder. A duplicate name replaces the existing
   sink. Then send the chat one message.
5. Run the `doctor -c …` line it prints, and do what its last line says.
6. Run the `start --foreground -c …` line it prints, with `--background` instead
   of `--foreground` to keep it running after the terminal closes. Then
   [open Studio in a tab](#studio-in-a-tab).

[A chat in VS Code](sessionpipe.md#a-chat-in-vs-code) has the details: questions
that wait for you, quitting VS Code, and Codex.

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
- **Waking an open chat:** seen once, on 2027-01-01 on macOS, with VS Code
  1.151.1, Claude Code extension 2.1.358 and Sessionpipe 0.22.1. With
  `sessionpipe wait` running in the background of the chat, Looptender's idle
  wake was answered in that same chat in 13.5 seconds, with no copy. Claude
  started `sessionpipe wait` again by itself afterwards.
- **Not seen yet:** a Codex chat in a running editor, handing over a goal from
  VS Code's terminal, and any of this page in VS Code on Windows or Linux.
