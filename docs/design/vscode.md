# Looptender for people who work in VS Code (design)

Status: **direction decided 2027-01-01.** One
[question](#question-for-the-owner) is open. This page changes no rule in
AGENTS.md.

## Decided 2027-01-01

The owner decided:

- **No Looptender extension or plugin for each editor**, VS Code included.
- **No growing set of adapters, one per editor.** The Agent Client Protocol
  (ACP) already exists to connect agents and editors.
- **The BB plugin stays.**

An extension for VS Code was considered and not chosen: each editor would need
its own, kept current for good.

**Where that leaves a person in VS Code.** Looptender can very likely watch
their Claude Code or Codex chat today, with no new code, through
[Sessionpipe](../sessionpipe.md#a-chat-in-vs-code). The programs inside both
editor extensions were run for this note and were seen correctly. Nobody has yet
looked inside a running editor. Looptender cannot steer such a chat.

## How each claim is marked

- **Ran:** the vendor's real program, in a sealed scratch home with a stand-in
  model, no sign-in and no internet, on macOS arm64 on 2027-01-01.
- **Source:** the vendor's published source at a named version.
- **Page:** the vendor's documentation, read 2027-01-01.
- **Not verified:** none of these.

VS Code was not run: it is not installed on the computer used. Cursor was not
started.

## What works today

| Kind of chat | Seen by Looptender? | Evidence |
| --- | --- | --- |
| Claude Code extension | Yes: between turns, working, waiting on a person, ended | **Page:** "Hooks run in the terminal, IDE extensions, the Desktop app, and cloud sessions" ([hooks](https://code.claude.com/docs/en/hooks)); hooks are settings "that the extension shares with the CLI" ([settings](https://code.claude.com/docs/en/vs-code-settings)). **Ran:** the program inside extension 2.1.353, sessionpipe 0.22.1 and a Looptender v0.6.0 loop, from first message to a permission wait to the end |
| The same, in a folder the person has not trusted | Yes | **Ran:** with only the person's own settings loaded, which is what the extension then asks for; the events were the same |
| Codex extension | Yes, once the person trusts the hooks. Before that, only turn ends arrive, and the loop wrongly reads "between turns" all the time | **Ran:** the program inside extension 26.1215.41732, started as the extension starts it. A wait for a permission was not tried. The [hooks page](https://learn.chatgpt.com/docs/hooks) says where to trust them (`/hooks` in the CLI, or the desktop app) and does not mention the extension |
| Claude, run by VS Code itself | Probably | **Source** (1.151.1): it loads the person's Claude settings, where the hooks are. Not verified |
| Codex, run by VS Code itself | Probably, once trusted | **Source** (1.151.1): it uses `~/.codex` unless told otherwise. Not verified |
| Copilot, in VS Code | Perhaps | **Page:** it reads `~/.copilot/hooks/` ([hooks](https://code.visualstudio.com/docs/agent-customization/hooks)), where sessionpipe writes its Copilot CLI hooks. Not verified |

Studio can probably be used without leaving the editor too. `looptender studio
--no-open` prints a `127.0.0.1` address, and VS Code opens such links from its
terminal in its [own browser](https://code.visualstudio.com/docs/debugtest/integrated-browser)
by default (**page**). Studio in that browser: not verified.

### Five steps to prove it

For a person with VS Code, the Claude Code extension, sessionpipe and
Looptender. Use an empty folder and no private work. It costs a few short turns.

1. Run `sessionpipe install`. In VS Code, start a new Claude Code chat and send:
   "Run `echo $CLAUDE_CODE_SESSION_ID` and show me the result." Allow it.
2. In a terminal, run `looptender init --agent sessionpipe --session
   claude-code:<id>`, then the `sessionpipe sink add` line it prints, then
   `looptender enable -c` with the configuration path it printed.
3. Ask the chat to create a file, in a mode that asks first, and leave the
   question open. Run `looptender tick -c …` and `looptender status -c …`.
   **Expected:** `waiting on a person`. Answer it, let the turn finish and run
   both again. **Expected:** `between turns`.
4. In VS Code's terminal, run `looptender studio --no-open` and select the
   address within 30 seconds. **Expected:** Studio opens in an editor tab and
   shows the loop.
5. Close the chat, and run `tick` and `status`. **Expected:** the loop is held
   for a person, because the session ended. Open the same chat, send a message,
   resume the loop in Studio and run both again. **Expected:** `between turns`.

Note the four versions. For Codex, trust the hooks first (`codex`, then
`/hooks`) and take the session id from `sessionpipe tail --tier 0 --json`.

## What serves every editor

| Need | What serves it | State |
| --- | --- | --- |
| Watch a chat | [Sessionpipe](../sessionpipe.md#observed-sessions), for every agent it hooks, in whatever editor runs it | Works; not yet seen inside an editor |
| See loops, pause, resume and stop them | [Studio](../studio-api.md), in any browser, the editor's own included | Works; not tried in an editor's browser |
| Supervise fully, with no editor chat | Agents Looptender starts itself, over [ACP](acp-adoption-and-conformance.md) or headless | As the [matrix](../adapters.md#matrix) says |

A chat that is only watched gets no re-prompt, retry, lanes or move at a usage
limit, and Looptender cannot stop it. An idle wake is opt-in and was never tried
on an editor chat.

### Control inside an editor: one shared candidate

The candidate is the optional ACP go-between in the
[ACP design, Phase 3](acp-adoption-and-conformance.md#phase-3-optional-supervising-acp-proxy--sidecar-deferred):
a program between an editor and its agent that passes messages on unchanged and
shows holds and health in Studio. It is not approved. It waits until after
v0.8.0 and needs its own owner decision. As designed it mostly observes; steering
through it would be a further decision.

One go-between could serve many editors. ACP's
[client list](https://agentclientprotocol.com/get-started/clients) (read
2027-01-01) names third-party extensions for VS Code, VS Code-compatible editors
such as Cursor, Neovim and Emacs, and has entries for Zed and for JetBrains' AI
Assistant. None was tried here.

**Its limit:** a chat in Anthropic's or OpenAI's own panel does not pass through
ACP. It can only be watched.

It would be worth building only if all of these hold. **None is verified:**

- People use ACP chats in their editors, and would choose one over the vendor's
  own panel to get supervision.
- Those editors let a person put a program between the editor and the agent, and
  it works the same way in each.
- It adds something watching does not, without asking the person twice for the
  same permission.

## For the record: VS Code's Agent Host

No adapter is planned. These facts stay because they correct the November
review, which said a program could not reach a chat already open in VS Code.

For chats VS Code runs itself (Copilot, and its built-in Claude and Codex), its
source ([LOCAL_ENDPOINT.md](https://github.com/microsoft/vscode/blob/1.151.1/src/vs/platform/agentHost/LOCAL_ENDPOINT.md),
in the repository since 2026-07-23) says the local agent host "exposes the Agent
Host Protocol (AHP) to other processes running as the same user". Each window's
host writes a private file with its address and a token. The
[protocol](https://microsoft.github.io/agent-host-protocol/) (1.1.0, 2026-11-13)
can report a chat's state, start and cancel a turn and answer a tool request.
It does not reach the Anthropic or OpenAI extensions' panels. The
[documentation page](https://code.visualstudio.com/docs/agents/concepts/agent-host)
does not describe this way in. The installed files of Cursor 3.35.11 and
Antigravity IDE 1.107.0 show no trace of it. Nothing was run against it.

## Proposed roadmap wording

- **K6 (IDE chats)**, in place of "nothing to implement until an IDE documents
  an interface": no extension and no adapter per editor (decided 2027-01-01).
  Editor chats are watched through Sessionpipe. Control inside editors waits for
  the decision on the ACP go-between. `looptender session adopt` stays in K6.
- **v0.8.0** already asks for live Sessionpipe checks: add the five steps above
  as one more live record.

## Question for the owner

**May someone run the five steps in VS Code?** It needs VS Code installed and a
few short Claude Code turns on a real account. *Recommendation: yes, on a
computer or virtual machine you choose, before we tell people it works.*
