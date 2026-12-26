# Looptender's files on Windows

This page says who can read what Looptender writes on Windows, and what it does
not support there. For installing, see [install](install.md).

## Who can read Looptender's files

On macOS and Linux, Looptender makes its folders and files private to you
(`0700` and `0600`). Where other pages give those modes, they describe macOS and
Linux only.

**On Windows, Looptender sets no permissions.** A new file or folder gets the
permissions of the folder it is created in. So it is as private as that folder,
and no more.

| Where the files are | Who can open them |
| --- | --- |
| Under `%AppData%` or `%LOCALAPPDATA%`, the default | You, `SYSTEM` and the administrators of the computer |
| In a new folder at the top of a drive, such as `C:\looptender-example` | Every account on the computer can read them, and every signed-in account can change them |

Both rows were read from new folders on Windows Server 2022. If the permissions
on your computer were changed, yours can differ. Check with `icacls`:

```powershell
icacls "$env:APPDATA\looptender"
```

Keep the default folders. Some of these files are secrets, such as the Telegram
bot token (`token.env`) and the hosted service's keys (`cloud\device-secret`).
`init --directory`, a configuration outside your profile and the environment
variables that move Looptender's folders can all put files somewhere else.

### Make another folder private

To keep a loop outside your profile, limit its folder to yourself and `SYSTEM`.
Stop the loop first, and use the folder's own path:

```powershell
$folder = "C:\looptender-example"
icacls $folder /inheritance:r /grant:r "${env:USERNAME}:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F"
icacls "$folder\*" /reset /T
```

The first `icacls` command removes the permissions the folder got from the
drive. The second makes the files already in it follow the folder. Files created
later follow it too. This was run on Windows Server 2022.

## Checks that are not made on Windows

On macOS and Linux, Looptender refuses some files and folders that other users
can open. On Windows it reads no permissions for these, so it uses them as they
are:

- the Telegram token file, `token.env` ([Telegram](telegram.md#the-token));
- the [standard route list](routes.md#the-file), `routes.yaml`;
- a loop's `claims` folder, which holds a person's
  [session claim](operations.md#a-person-in-the-loops-session). Setting a claim is
  not supported on Windows;
- a new coordinator's `briefs` folder ([setup](setup.md#scripted-setup)).

`looptender doctor` reports that Windows mode bits do not show whether a file is
private, and reads [whether an access list exists](diagnostics.md#windows-dacl-metadata).
It does not say who can open the file.

## Programs installed as `.cmd` files

npm installs an agent's command line tool on Windows as a `.cmd` file, and
Windows runs that through `cmd.exe`. Looptender starts such a program from any
folder, also one with a space, `,`, `&` or a bracket in its name, and passes each
argument exactly as it is. No argument runs as a command. This covers agents'
turns, probes, version, sign-in and usage reads, `bb`, `sessionpipe`, `git`,
`gh`, Tailscale and the commands in a loop's configuration.

`cmd.exe` cannot take a line break or another control character in an argument,
or a command line over 8,191 characters. Looptender then starts nothing:

- A turn is reported as not started, with the reason, in `status` and `doctor`.
  No send is counted. Correct the argument, for example in `extra_args`.
- `looptender cortex audit turns` says that Claude Code was not started, and why.
  This happens only for a `--model` value `cmd.exe` cannot take: the audit's
  instructions, which have line breaks, are in a file.

Prompts, wakes and messages with line breaks are not affected: they are not
arguments. This was tested on Windows Server 2022 with stand-in programs in the
form npm installs, not with a real agent.

## Studio on Windows

From v0.7.0, `looptender studio` (or `looptender panel`) serves
[Looptender Studio](dock.md) on Windows. It is read-only and runs in the
terminal that started it:

```powershell
looptender studio
```

It opens no browser. Open the address it prints in a browser on the same
computer. Each address works once, within 30 seconds; press Enter in the
terminal for a new one. After that the page needs the session cookie the address
gave your browser, and a request from another site or for another host name is
refused, as on macOS and Linux.

Press Ctrl-C to stop Studio. It also stops 30 minutes after the last page stops
reading from it (`--idle` changes that). Stopping it leaves your loops running.

Every change is refused in this Studio: pause, stop and resume, accounts, routes,
settings, schedules, approvals, away mode, skill documents, starting lanes or
coordinators, and [Ask](ask.md). Use `looptender` commands in a terminal instead,
for example `looptender pause`. Usage reads you already turned on for an account
still run while Studio is open; `--offline` turns them off for that run.

Changes need checks that do not exist on Windows yet: who opened a session, a
channel that other accounts on the computer cannot use, and the operating
system's presence check.

## Not supported on Windows

| What | What happens instead |
| --- | --- |
| Changes from Looptender Studio, and Ask | Studio is [read-only](#studio-on-windows). `--allow-changes` starts nothing, and the page refuses every change. |
| `status` and `stop` for `looptender studio` and `looptender panel` | They are refused: there is no background process. Press Ctrl-C in Studio's terminal. |
| [Importing a conversation's context](cortex-import.md) into project memory | The request is refused and nothing is recorded. |
| Comparing [turn audit](cortex-audit-turns.md) findings with project memory | The audit runs and says so. A finding already in memory is proposed again. |
| Renaming a coordinator from the [names list](operations.md#one-name-per-line-of-work), and undoing it | The list gives the reason and offers no rename. Set a name with `looptender display-name`. |
| [Background services](services.md) for a loop or for the [Telegram poller](telegram.md) | Nothing is installed. Use `start --background` or a scheduler for a loop, and run `looptender telegram poll` in a terminal. |
| [Subscription switching](design/router.md) | It is not available. Looptender writes no address into a provider's settings and reads no login for it. |
| [Local claim enrollment](operations.md#local-claim-enrollment-unreleased-macos-and-linux) | A request can be filed. Approving it is refused and nothing is written. |
| [`looptender usage-overhead`](design/usage-measurement.md) | It reads no files. `--export` exits 1; a report says the export is missing or unreadable. |
| Reading a [login file](accounts.md#explicit-status-check) to show whether it is missing or expired | Nothing is shown from the file. Run `looptender accounts check --id ID`. |

This is not a complete list. Other pages name their own limits on Windows, and
the [evidence matrix](evidence.md) says what has been tested there.
