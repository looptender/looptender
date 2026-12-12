# Open a loop's session

A headless loop (Claude Code, Codex, Antigravity, or Grok Build on the ACP transport) runs its agent with no window, so no app shows it by default. `looptender open` shows whether a turn is running now, the saved session ID, and how to open that session in the provider's own app or terminal.

> Unreleased, planned for 0.6. Do not rely on it before then.

```
looptender open -c looptender.yaml            # show the session and the ways to open it
looptender open -c looptender.yaml --json
looptender open -c looptender.yaml --pause    # a person only: pause for yourself, wait for no running turn
looptender open -c looptender.yaml --launch codex-app   # a person only
looptender resume -c looptender.yaml          # hand the session back
```

Studio shows the same thing in a headless loop's detail, with an **Open in…** control.

## What it reads

- **Turn now.** Whether a turn is running is read from the runner's turn lock when you ask, not from the observation the last check took. A first turn shows as running even though the last check said idle.
- **Session.** The resume ID the runner saved after a turn. A first turn saves it only when it ends, so a loop on its first turn shows "none saved yet".
- No transcript or output text is read or shown. For a Claude Code route, `open` reads one field of the config folder's `.claude.json` (`hasCompletedOnboarding`, see [first-run setup](#first-run-setup)); the rest of that file is not kept or shown.
- `status` shows the same two lines (`session:` and `turn now:`), and `runs --json` carries them as `activeTarget.turn` and `activeTarget.session`.

## The ways, per provider

Each way is either **view** (opening it sends nothing) or **continue** (it lets you type into the session).

| Way | Provider | Kind | Use | Command | Rests on |
| --- | --- | --- | --- | --- | --- |
| `claude-code-terminal` | Claude Code | terminal | continue | `cd <workdir> && CLAUDE_CONFIG_DIR=<dir> claude --resume <id>` | [Sessions](https://code.claude.com/docs/en/sessions) |
| `claude-desktop` | Claude Code | app | continue | `cd <workdir> && claude --desktop --resume <id>` (default config folder only, [why](#claude-desktop)) | [Desktop: coming from the CLI](https://code.claude.com/docs/en/desktop#coming-from-the-cli) |
| `codex-app` | Codex | app | view | `open codex://threads/<id>` (default login only) | [Codex commands](https://learn.chatgpt.com/docs/reference/commands) |
| `codex-terminal` | Codex | terminal | continue | `cd <workdir> && CODEX_HOME=<dir> codex resume <id>` | [Codex CLI commands](https://learn.chatgpt.com/docs/developer-commands?surface=cli) |
| `antigravity-terminal` | Antigravity | terminal | continue | `cd <workdir> && agy --conversation <id>` | [Antigravity CLI reference](https://antigravity.google/docs/cli/reference/) |
| `grok-build-terminal` | Grok Build (ACP transport) | terminal | continue | `cd <workdir> && GROK_HOME=<dir> grok --resume <id>` | [Grok Build CLI](https://docs.grok.com/build/cli/headless-scripting) |

The route's own CLI, working directory and account variable are used. Other environment variables the route sets are not shown or passed; `open` says when there are any.

Not supported, and `open` says so: BB threads (open them in BB), Grok Build on the print transport, sessions driven by status commands, Sessionpipe-observed sessions and agents defined in configuration.

**Default login only.** On 2026-12-12 the owner opened a headless Codex session in the Codex app with `codex://threads/<id>` on the default Codex home. Whether the Codex app honours a non-default `CODEX_HOME` is not verified. On a route with its own Codex home, the app way is listed but withheld; use the terminal command.

### Claude desktop

Claude desktop is offered only when the loop's route keeps its sessions in the default config folder: no `CLAUDE_CONFIG_DIR`, or one that names `~/.claude`. The launch removes `CLAUDE_CONFIG_DIR` from the environment it inherits, so a variable in the person's own shell cannot point it elsewhere. On a route with its own config folder, the way is listed and withheld, and the terminal command is the way to continue the session.

What people saw on 2026-12-12:

- `CLAUDE_CONFIG_DIR=<account folder> claude --desktop --resume <id>` for a headless loop's session printed "Opening session <id> in Claude Desktop", but the app showed a different conversation. It did the same after the app was signed in to the same account as the loop.
- `claude --resume <id>` in a terminal, with the same folder, opened the session.
- `claude --desktop --resume <id>` for a command-line session in the default `~/.claude`, with no `CLAUDE_CONFIG_DIR`, opened the session in Claude desktop.

What Claude's [desktop documentation](https://code.claude.com/docs/en/desktop) says:

- `claude --desktop --resume <id>` opens a command-line session in the app. Claude Code does not move a session that is open in another terminal or still running, which is one more reason a continue way waits for no running turn.
- `CLAUDE_CONFIG_DIR` is a variable Desktop reads for the whole app. You set it where you set variables for dev servers (your shell profile on macOS, or the local environment editor), then quit and reopen Desktop. The installed app's own message says the same: "set CLAUDE_CONFIG_DIR in Desktop Settings", or symlink `~/.claude`.
- No setting, deep link or `--desktop` option names a config folder for one session.

So Desktop reads one config folder at a time, chosen when the app starts. The handoff from the CLI passes the session ID only, and an app reading another folder shows something else. The one documented way to open an account folder's session there is to point the whole app at that folder and reopen it. That changes Claude desktop for every session the person has, and nobody has tested it with a loop's session. Looptender does not do it, does not offer it, and never starts or quits the app.

## One session, two places

- **While a turn is running**, only view ways are offered, and they say "view only". Continue ways are withheld.
- **To continue the session yourself**, pause the loop first: `open --pause` (or **Pause for me** in Studio). This is an ordinary pause with a fixed note that a person has the session open. A running turn is not stopped: `--pause` waits, up to `--wait` (default 5 minutes), until no turn is running and no check is in progress, then lists the ways. While paused, the loop does not wake the session.
- **To hand it back**, resume the loop. Resume is a person's, as always, and clears the note. Nothing is renewed or cleared beyond what an ordinary resume does.
- A view way is offered even when the loop is not paused, with the note that the loop may wake the session while you look.

## What happens to the session ID

Your turns continue the same saved session: `claude --resume`, `codex resume`, `agy --conversation` and `grok --resume` keep the session's ID. The loop's next wake resumes that ID, so it sees your turns. If you start a new session or fork this one (for example `claude --resume <id> --fork-session`), the loop does not follow: it keeps resuming the saved ID. If the saved ID can no longer be resumed, the runner reports the session as lost and the loop holds for a person, as it does for any lost session ([runner contract](architecture.md#runner-contract)).

Tested with stand-in CLIs: after a person's turns, including a forked one, the next wake runs `--resume <saved id>`. Not tested against a live provider.

## Who can open it

Reading is open to anyone who can read the loop. Pausing for a person and launching are a person's: `open --pause` and `open --launch` refuse a caller with a BB thread or a supervised-loop marker in its environment or among its parent processes, and Studio refuses a session it did not see opened by a person. Studio opens app ways only; it never opens a terminal, and never starts the menu app or Studio itself.

## First-run setup

A Claude Code config folder that has only ever been used headless has not been through Claude Code's first-run setup (theme and welcome screens). Opening it interactively shows that setup before the session. Claude Code records completion as `hasCompletedOnboarding` (with `lastOnboardingVersion`) in the folder's `.claude.json`, or in `~/.claude.json` when `CLAUDE_CONFIG_DIR` is not set. The theme itself is `theme` in the folder's `settings.json`. Neither key is documented by Anthropic.

Looptender does not set these keys: `.claude.json` also holds the login's account identity, and Looptender does not write a file that carries a login. Instead `open` and Studio read that one field and, when setup has not been done, say so before you open the session. Finish the setup once; it does not change the login.
