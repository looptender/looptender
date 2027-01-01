# Looptender for people who work in VS Code (design)

Status: **proposed 2027-01-01.** Nothing here is built. It changes no rule in
AGENTS.md and no order in the [roadmap](../roadmap.md). Four
[questions](#questions-for-the-owner) are for the owner.

**Short answer.** A Claude Code or Codex chat in VS Code can very likely be
watched by Looptender today, with no new code, through
[Sessionpipe](../sessionpipe.md#observed-sessions). The vendors' own programs,
taken from their editor extensions, were run for this note and were seen
correctly. What is missing is one look at it inside the editor itself. Steering
such a chat is a separate, larger piece of work, and VS Code now has an
interface for it that did not appear in our November review.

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

## Three ways in, compared

| | 1. Watch through hooks and Sessionpipe | 2. An adapter for VS Code's Agent Host | 3. A thin Looptender extension |
| --- | --- | --- | --- |
| What the person gets | The chat's state in Studio, the menu and `status`, including when it waits for them | The same, and Looptender could send, stop and see permission requests in the chat | Loops, what needs them, and pause, stop and resume, in the editor's side bar |
| Which chats | Claude Code and Codex extensions; other agents sessionpipe hooks | Chats VS Code runs itself: Copilot, Claude, Codex. **Not** the Anthropic or OpenAI extensions' own panels | None by itself: it shows loops that exist already |
| Missing against BB | Lanes, re-prompts, retries, moving at a limit, stop. An idle wake is opt-in and was never tried on an editor chat | Usage limits with a reset time: the protocol's types have token counts and an error type, no limit or reset. Lanes. Moving to another account | Everything about the chat |
| Effort | Small: a guide and one live look. No code | Large: a new adapter, its tests, and following a protocol that says breaking changes are "inevitable" | Medium: a second code base and language, its releases and reviews |
| Main risk | Closing the chat ends the session, which holds the loop until a person resumes it | The way into an open window is described in VS Code's source, not on its documentation site, so it can change without notice | Two stores to publish in and keep current; a second, weaker Studio |
| Editors | Wherever the two extensions run. OpenAI names VS Code, Cursor and Windsurf; Anthropic names VS Code, Cursor and "other editors built on VS Code" | VS Code only, as far as is known | VS Code, and its relatives through their stores |
| Needs from the owner | One live look | A change to AGENTS.md ([question 3](#questions-for-the-owner)), a live turn | Publisher accounts and a name |

### What is new about the Agent Host

Our November review said a program could not reach the chat a person already has
open in VS Code. For chats VS Code runs itself, that is out of date. Its source
([LOCAL_ENDPOINT.md](https://github.com/microsoft/vscode/blob/1.151.1/src/vs/platform/agentHost/LOCAL_ENDPOINT.md),
in the repository since 2026-07-23) says the local agent host "exposes the Agent
Host Protocol (AHP) to other processes running as the same user". Each running
window writes a private file with its address and a random token. The
[protocol](https://microsoft.github.io/agent-host-protocol/) is at 1.1.0
(2026-11-13), MIT licensed, with a Go client. Its session and chat parts are
marked stable. It has the states we need (idle, in progress, input needed,
error) and can start a turn, cancel one and answer a tool request. None of this
was run.

Two cautions. The token gives more than reading state: on VS Code's host the
same connection can also open network connections from that computer. And
VS Code's [documentation page](https://code.visualstudio.com/docs/agents/concepts/agent-host)
still describes only hosts a person starts with `code agent host`.

### Other editors

| Editor | Way 1 | Way 2 | Extension store (way 3) |
| --- | --- | --- | --- |
| VS Code | Claude Code, Codex | Yes | Microsoft's Marketplace |
| Cursor (3.35.11 inspected) | Claude Code, Codex; also its own agent, through sessionpipe's Cursor hooks, without "waiting on a person" | No trace of VS Code's endpoint in the installed files | Its own, at `marketplace.cursorapi.com`. How an extension gets there: not verified |
| Devin Desktop (was Windsurf) | Codex names it. Claude Code: not verified | Not verified | Not verified |
| Antigravity IDE (1.107.0 inspected) | Its own hooks, through sessionpipe. The two extensions: not verified | No trace in the installed files | Open VSX |
| JetBrains | The Claude Code plugin runs the ordinary CLI in a terminal | No | Not a VS Code editor |

### What publishing an extension takes

- **Microsoft's Marketplace:** a [publisher](https://code.visualstudio.com/api/working-with-extensions/publishing-extension)
  made with a Microsoft account. The long-lived global tokens many guides use
  are retired on 2027-01-27; publishing from GitHub Actions replaces them.
- **Open VSX:** an [Eclipse account](https://github.com/eclipse/openvsx/wiki/Publishing-Extensions)
  and a signed publisher agreement. Neither page names a price.
- **Neither:** an extension can be installed by hand from a `.vsix` file.

An extension would need no new server. It can run `looptender panel list
--json`, `pause`, `stop` and `resume`. The [Studio API](../studio-api.md)
accepts only a browser session opened by `looptender studio`, so using it
directly would need a new way to sign in an extension.

## Recommendation: way 1 first

1. **Now, as documentation.** Publish a short guide for a session in VS Code.
   It is not a new feature, so the roadmap's freeze does not stop it.
2. **Then the five steps above, once, live.** Until then the guide says it has
   not been seen in the editor.
3. **No extension yet.** Studio inside VS Code's own browser may already give a
   person most of what a thin extension would. Step 4 above tells us.
4. **The Agent Host adapter is the one that could bring VS Code near BB.** Plan
   it, and build it after 1.0. Its first slice would only watch.

### What changes in the roadmap

- **K6 (IDE chats)** says there is "nothing to implement until an IDE documents
  an interface". Replace that with: VS Code's own chats have one, described in
  its source; an adapter is planned after 1.0, watching first. K6 stays after
  1.0, and `looptender session adopt` stays in it.
- **v0.8.0** already asks for live Sessionpipe checks. Add the five steps to
  them as one more live record, not as a new track.
- Nothing else moves.

## Questions for the owner

1. **May someone run the five steps in VS Code?** It needs VS Code installed
   and a few short Claude Code turns on a real account. *Recommendation: yes,
   on a computer or virtual machine you choose, before we tell people it works.*
2. **Should an Agent Host adapter be planned under K6, after 1.0, watching
   only at first?** *Recommendation: yes. Starting sooner would break the freeze
   and delay v0.8.0.*
3. **When that adapter is built, may Looptender read VS Code's local connection
   token?** AGENTS.md lets it read only named login material today.
   *Recommendation: yes, with a written exception: only for a loop a person set
   up for it, read fresh from VS Code's private file, kept in memory only, and
   used for that session's state and nothing else.*
4. **Do you want a Looptender extension in the stores?** *Recommendation: not
   now, and no publisher accounts yet. Decide after step 4 shows whether Studio
   in VS Code's browser is enough. If not, start with a `.vsix` installed by
   hand.*
