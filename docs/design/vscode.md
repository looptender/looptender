# Looptender for people who work in VS Code (design)

Status: **direction decided 2027-01-01**, and a Claude Code chat was
[watched in VS Code](#seen-in-vs-code-on-2027-01-01) the same day. This page
changes no rule in AGENTS.md.

## Decided 2027-01-01

The owner decided:

- **No Looptender extension or plugin for each editor**, VS Code included.
- **No growing set of adapters, one per editor.** The Agent Client Protocol
  (ACP) already exists to connect agents and editors.
- **The BB plugin stays.**

An extension for VS Code was considered and not chosen: each editor would need
its own, kept current for good.

**Where that leaves a person in VS Code.** Looptender can watch their Claude Code
chat today, with no new code, through
[Sessionpipe](../sessionpipe.md#a-chat-in-vs-code): this was seen in a running
VS Code. Codex very likely works too; only the program inside its extension was
run. Looptender cannot steer such a chat.

## How each claim is marked

- **Seen:** in a running VS Code on macOS arm64 on 2027-01-01, with a real
  Claude Code sign-in.
- **Ran:** the vendor's real program, in a sealed scratch home with a stand-in
  model, no sign-in and no internet, on macOS arm64 on 2027-01-01.
- **Source:** the vendor's published source at a named version.
- **Page:** the vendor's documentation, read 2027-01-01.
- **Not verified:** none of these.

Cursor was not started.

## What works today

| Kind of chat | Seen by Looptender? | Evidence |
| --- | --- | --- |
| Claude Code extension | Yes: between turns, working, waiting on a person, ended | **Page:** "Hooks run in the terminal, IDE extensions, the Desktop app, and cloud sessions" ([hooks](https://code.claude.com/docs/en/hooks)); hooks are settings "that the extension shares with the CLI" ([settings](https://code.claude.com/docs/en/vs-code-settings)). **Ran:** the program inside extension 2.1.353, sessionpipe 0.22.1 and a Looptender v0.6.0 loop, from first message to a permission wait to the end. **Seen:** [below](#seen-in-vs-code-on-2027-01-01) |
| The same, in a folder the person has not trusted | Yes | **Ran:** with only the person's own settings loaded, which is what the extension then asks for; the events were the same |
| Codex extension | Yes, once the person trusts the hooks. Before that, only turn ends arrive, and the loop wrongly reads "between turns" all the time | **Ran:** the program inside extension 26.1215.41732, started as the extension starts it. A wait for a permission was not tried. The [hooks page](https://learn.chatgpt.com/docs/hooks) says where to trust them (`/hooks` in the CLI, or the desktop app) and does not mention the extension |
| Claude, run by VS Code itself | Probably | **Source** (1.151.1): it loads the person's Claude settings, where the hooks are. Not verified |
| Codex, run by VS Code itself | Probably, once trusted | **Source** (1.151.1): it uses `~/.codex` unless told otherwise. Not verified |
| Copilot, in VS Code | Perhaps | **Page:** it reads `~/.copilot/hooks/` ([hooks](https://code.visualstudio.com/docs/agent-customization/hooks)), where sessionpipe writes its Copilot CLI hooks. Not verified |

Studio opens without leaving the editor too. `looptender studio
--no-open` prints a `127.0.0.1` address, and VS Code opens such links from its
terminal in its [own browser](https://code.visualstudio.com/docs/debugtest/integrated-browser)
by default (**page**). Studio [opened in a tab there](#seen-in-vs-code-on-2027-01-01)
(**seen**), its Settings page was readable and moving between pages worked; its
controls in that tab were not tried.

### Seen in VS Code on 2027-01-01

VS Code 1.151.1, Claude Code extension 2.1.358, sessionpipe 0.22.1, Looptender
v0.6.0. Steps 1, 2, 3 and 5 below, in an empty folder, in four short turns.
Sessionpipe and its hooks were already installed. A person did step 4 the same
day, on macOS with the same VS Code and Looptender versions.

| Step | Expected | Seen |
| --- | --- | --- |
| 1. Ask for the session's id | The chat shows it | Yes, and it matched the events. No permission question: that person's settings already allowed the command |
| 2. Set up the loop | Ready to check | Yes. Before `enable`, a check says `disabled` |
| 3. Leave a question open | `waiting on a person` | Yes |
| 3. Answer, let the turn finish | `between turns` | Yes, but only once the turn ended. For the 20 seconds of work after the answer it still read `waiting on a person` |
| 4. Open Studio in VS Code | A tab that shows the loop | Studio opened in a tab inside VS Code. Its Settings page was readable with the file list, the terminal and a chat panel open, and moving between pages worked. Whether it showed the loop was not reported, and its controls were not tried |
| 5. Close the chat | Held for a person | Only when VS Code quit. Hiding the panel or starting another chat left the session running |
| 5. Open it again, send a message, resume | `between turns` | Yes. The loop stayed held until it was resumed, from a terminal, not Studio |

**The late update** comes from the events: at tier 0, sessionpipe 0.22.1 sent
nothing between the question and the end of the turn. Its
[protocol](https://github.com/spacesheep-dev/sessionpipe/blob/970809835d3b00ff64daf9e0354a48ee8d3ca0c4/spec/PROTOCOL.md) has an event for an answered
question, which it says no sender emits yet. Until one does, a long turn can look
stuck on a question already answered.

**What a new person may trip over:** broad allow rules in their Claude Code
settings mean no question appears for those tools, and VS Code reopens with an
empty chat, not the earlier one.

### Five steps to prove it

For a person with VS Code, the Claude Code extension, sessionpipe and
Looptender. Use an empty folder and no private work. It costs a few short turns.

1. Run `sessionpipe install`. In VS Code, start a new Claude Code chat and send:
   "Run `echo $CLAUDE_CODE_SESSION_ID` and show me the result." Allow it.
2. In a terminal, run `looptender init --agent sessionpipe --session
   claude-code:<id>`, then `sessionpipe sink list`. Stop if the list is
   unavailable or the file has conflicting writers. Reuse an active tier-0
   sink by setting `sessionpipe.events_file` to its private file's absolute
   path. Only run the printed `sessionpipe sink add` for an unused name and
   an unused destination in a private folder. A duplicate name replaces the
   existing sink. Run `looptender enable -c` with the printed configuration path.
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
| Watch a chat | [Sessionpipe](../sessionpipe.md#observed-sessions), for every agent it hooks, in whatever editor runs it | Works; seen in VS Code with Claude Code only |
| See loops, pause, resume and stop them | [Studio](../studio-api.md), in any browser, the editor's own included | Works; opened in a tab inside VS Code, its controls there not tried |
| Supervise fully, with no editor chat | Agents Looptender starts itself, over [ACP](acp-adoption-and-conformance.md) or headless | As the [matrix](../adapters.md#matrix) says |

A chat that is only watched gets no re-prompt, retry or move at a usage limit,
and Looptender cannot stop it. From v0.7.0 a Claude Code session can have
[lanes](../native-lanes.md#lanes-for-an-observed-coordinator) a person sets up,
not tried from an editor chat. An idle wake is opt-in. With Sessionpipe 0.22.1, a
copy of a Claude Code session open in a window answers it, and the open chat
shows nothing (seen 2027-01-01), unless `sessionpipe wait` runs in the background
of that chat. With it, the wake was
[answered in the same chat](../vscode.md#what-has-been-seen) (seen once, the same
day).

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
does not describe this way in. VS Code 1.151.1 did write that private file when
it ran here. The installed files of Cursor 3.35.11 and
Antigravity IDE 1.107.0 show no trace of it. Nothing connected to it.

## Roadmap

[K6](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent) carries
the decision. One proposal is left: v0.8.0 already asks for live Sessionpipe
checks, so count the record above as one of them, and add a Codex chat.

## Still to check

- The rest of step 4: whether the loop shows and the controls work in
  Studio's tab inside VS Code. A person has to do it, because Studio is started
  by a person.
- Codex in a running editor, including its wait for a permission.
- Cursor, Windows and Linux.
