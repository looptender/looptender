# Open a loop's session

A headless loop (Claude Code, Codex, Antigravity, or Grok Build) runs its agent with no window, so no app shows it by default. `looptender open` shows whether a turn is running now, the saved session ID, and how to open that session in the provider's own app or terminal.

> From v0.6.0.

```
looptender open -c looptender.yaml              # show the session and the ways to open it
looptender open -c looptender.yaml --json
looptender open -c looptender.yaml --pause      # a person only: pause for yourself, wait for no running turn
looptender open -c looptender.yaml --launch codex-app   # a person only
looptender open -c looptender.yaml --hand-back  # a person only: lift only the pause --pause added
```

Studio shows the same thing in a headless loop's detail, with an **Open in…** control, **Pause for me** and **Hand back**.

## What it reads

- **Turn now.** Whether a turn is running is read from the runner's turn lock when you ask, not from the observation the last check took. A first turn shows as running even though the last check said idle, and so does a turn in its first seconds, before its process has taken the lock.
- **Session.** The resume ID the runner saved after a turn. A first turn saves it only when it ends, so a loop on its first turn shows "none saved yet".
- **Where the session was saved.** At the start of every headless turn the runner records the config folder the turn ran with (`CLAUDE_CONFIG_DIR`, `CODEX_HOME` or, in print mode, `GROK_HOME`, from the route or else the supervisor's own environment; empty for the default folder) in `targets/<id>/session-home.json`. Grok Build records its `GROK_HOME` in both modes. The ways below use that record, not the configuration, because the configuration can change after the session was saved. Older builds neither write nor read the file.
- No transcript or output text is read or shown, and no login file is read.
- `status` shows the same two lines (`session:` and `turn now:`), and `runs --json` carries them as `activeTarget.turn` and `activeTarget.session`.
- Studio reads the session only while a loop's detail is open, on Overview or Work, not on every refresh. With changes off it shows the session read-only and says why its actions are not offered.

## The ways, per provider

Every way lets a person type into the session, so every way waits for the same thing: the loop is held and no turn is running ([below](#one-session-two-places)). Until then a way is listed with its reason and without its command.

| Way | Provider | Kind | Tried | Command | Rests on |
| --- | --- | --- | --- | --- | --- |
| `claude-code-terminal` | Claude Code | terminal | yes | `cd <workdir> && CLAUDE_CONFIG_DIR=<dir> claude --resume <id>`, or `env -u CLAUDE_CONFIG_DIR` on the default folder | [Sessions](https://code.claude.com/docs/en/sessions) |
| `claude-desktop` | Claude Code | app | yes | `cd <workdir> && env -u CLAUDE_CONFIG_DIR claude --desktop --resume <id>` (default config folder only, [why](#claude-desktop)) | [Desktop: coming from the CLI](https://code.claude.com/docs/en/desktop#coming-from-the-cli) |
| `codex-app` | Codex | app | yes | `open codex://threads/<id>` (default Codex home only; macOS only, withheld elsewhere) | [Codex commands](https://learn.chatgpt.com/docs/reference/commands) |
| `codex-terminal` | Codex | terminal | unverified | `cd <workdir> && CODEX_HOME=<dir> codex resume <id>`, or `env -u CODEX_HOME` on the default home | [Codex CLI commands](https://learn.chatgpt.com/docs/developer-commands?surface=cli) |
| `antigravity-terminal` | Antigravity | terminal | unverified | `cd <workdir> && agy --conversation <id>` | [Antigravity CLI reference](https://antigravity.google/docs/cli/reference/) |
| `grok-build-terminal` | Grok Build (ACP or print mode) | terminal | ACP: yes; print mode: unverified | `cd <workdir> && GROK_HOME=<dir> grok --resume <id>`, or `env -u GROK_HOME` on the default home | [Grok Build CLI](https://docs.grok.com/build/cli/headless-scripting) |

On Windows the command is printed for PowerShell (from v0.6.0): `Set-Location` instead of `cd`, and the account variable set, or removed, only until the command ends. Those commands were run in Windows PowerShell and PowerShell 7 with stand-in programs, not with a provider's own.

**Tried** means a loop's saved session was opened that way: by a person on 2026-12-12, or, for Grok Build over ACP, in a [live check](cursor.md#grok-live-check-1-0-116) on 2027-01-01. **Unverified** ways rest on the provider's documentation only, and `open`, Studio and the launch review label them so. For Antigravity nobody has yet checked that the ID the loop saves over ACP is the one `agy --conversation` accepts. `grok` 1.0.116 was checked offline on 2027-01-01, on macOS, with a scratch home, a made-up token and a stand-in model: `grok --resume <id>` showed the conversation of a session made over ACP and of one made in print mode. No print-mode loop's own session has been opened that way. With the older Cursor CLI the same command is documented and was not tried.

The route's own CLI and working directory are used. The account variable is always set or removed explicitly, in the printed command and in a launch alike, so a variable in the person's own shell cannot send the session to another folder. Other environment variables the route sets are not shown or passed; `open` says when there are any.

Not supported, and `open` says so: BB threads (open them in BB), sessions driven by status commands, Sessionpipe-observed sessions ([why, per harness](sessionpipe.md#opening-an-observed-session)) and agents defined in configuration.

**App ways need the recorded folder.** The Codex app and Claude desktop each read one folder for the whole app. They are offered only when the runner's record says the session was saved in the default folder. With no record yet (a loop whose last turn started on an older build), or a session saved under its own folder, the app way is listed and withheld with the reason, and the terminal command is the way to open it. Whether the Codex app honours a non-default `CODEX_HOME` is not verified.

### Claude desktop

What people saw on 2026-12-12:

- `CLAUDE_CONFIG_DIR=<account folder> claude --desktop --resume <id>` for a headless loop's session printed "Opening session <id> in Claude Desktop", but the app showed a different conversation. It did the same after the app was signed in to the same account as the loop.
- `claude --resume <id>` in a terminal, with the same folder, opened the session.
- `claude --desktop --resume <id>` for a command-line session in the default `~/.claude`, with no `CLAUDE_CONFIG_DIR`, opened the session in Claude desktop.

What Claude's [desktop documentation](https://code.claude.com/docs/en/desktop) says:

- `claude --desktop --resume <id>` opens a command-line session in the app. Claude Code does not move a session that is open in another terminal or still running.
- `CLAUDE_CONFIG_DIR` is a variable Desktop reads for the whole app. You set it where you set variables for dev servers (your shell profile on macOS, or the local environment editor), then quit and reopen Desktop. The installed app's own message says the same: "set CLAUDE_CONFIG_DIR in Desktop Settings", or symlink `~/.claude`.
- No setting, deep link or `--desktop` option names a config folder for one session.

So Desktop reads one config folder at a time, chosen when the app starts, and the handoff from the CLI passes the session ID only. The one documented way to open an account folder's session there is to point the whole app at that folder and reopen it. That changes Claude desktop for every session the person has, and nobody has tested it with a loop's session. Looptender does not do it, does not offer it, and never starts or quits the app.

How either app behaves when a loop and a person write to the same session at once is not verified, which is one reason nothing is offered while a turn runs.

## One session, two places

- **While a turn is running**, nothing is offered: every way, the Codex app included, lets a person type.
- **The loop must be held.** If it is not, the ways wait and say "Pause it first". A loop that is already stopped, paused, waiting for a person or held for any other reason opens on that hold: `--pause` and Studio change nothing and say the loop is already held. Lifting that hold is up to whoever set it.
- **Pause for me** (`open --pause`) is an ordinary pause with a fixed note that a person has the session open. It is added only to a loop that is not held and has no note of its own; a loop with a note is refused, so nothing a person or an agent wrote is overwritten. A running turn is not stopped: `--pause` waits, up to `--wait` (default 5 minutes), until no turn is running and no check is in progress, then lists the ways.
- **Open by you.** `--pause` also writes `person-open.json` in the loop's state directory. That file, not the note, is the record that a person has the session open, so a note someone sets later (an await-user question, a stop or a pause with a note) does not hide it: `open`, `status` and Studio keep showing "Open by you". Any change that lifts the pause, such as an ordinary `resume`, removes the file. Older builds ignore the file. If one of them lifts the pause, the file stays behind, and a later pause reads as a person's until a hand back or resume removes it.
- **Hand back** (`open --hand-back`, or **Hand back** in Studio) lifts exactly the pause `--pause` added and removes the file:
  - With the fixed note still in place, it lifts the pause and that note.
  - When a stop, an await-user, a question, a brief or episode hold or a completion set its own note meanwhile, it lifts the pause and leaves that hold and its note in place, and names the hold.
  - When the loop was paused again with a note and nothing else holds it, that newer pause stays: there is one pause, and it is now someone else's. The hand back says so.
  - `resume` still works and clears what an ordinary resume clears.
- No `control.json` field is added. Both actions go into the incident journal as `open_pause` and `open_hand_back`.

## What happens to the session ID

Your turns continue the same saved session: `claude --resume`, `codex resume`, `agy --conversation` and `grok --resume` keep the session's ID. The loop's next wake resumes that ID, so it sees your turns. If you start a new session or fork this one (for example `claude --resume <id> --fork-session`), the loop does not follow: it keeps resuming the saved ID. If the saved ID can no longer be resumed, the runner reports the session as lost and the loop holds for a person, as it does for any lost session ([runner contract](architecture.md#runner-contract)).

Tested with stand-in CLIs: after a person's turns, including a forked one, the next wake runs `--resume <saved id>`. Not tested against a live provider.

## Who can open it

Reading is open to anyone who can read the loop. Pausing for a person, launching and handing back are a person's: `open --pause`, `--launch` and `--hand-back` refuse a caller with a BB thread or a supervised-loop marker in its environment or among its parent processes, and Studio refuses a session it did not see opened by a person. Studio opens app ways only; it never opens a terminal, and never starts the menu app or Studio itself.

## First-run setup

A Claude Code config folder that has only ever been used headless may not have been through Claude Code's first-run setup (theme and welcome screens), so opening it in a terminal may show that setup before the session. Finishing it does not change the login. Looptender does not read or write the file where Claude Code records that setup, because the same file holds the login's account identity, so the terminal way for a non-default folder always carries this note.
