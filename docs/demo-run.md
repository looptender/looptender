# Try Looptender with a demo run

See what Looptender does at a usage limit, a network cut and a crash, on your own computer or in a virtual machine, in about a minute. You need no provider account, no key and no sign-in, and it costs nothing.

**Everything in it is simulated.** The agent is a stand-in: a short shell script that takes the place of Claude Code and works through a fictional task list. The usage limit, the network cut and the crash are simulated on a cue you give. Looptender itself is the real program and is not changed or told that this is a demo: it reads the stand-in's answers the way it reads a real agent's, and decides as it always does. Every command of the demo prints a line that says so.

**What has been tried.** The [demo's test](testing.md#demo-run) plays the whole run with a build of `main`, on one Mac and on Linux in CI. A real agent is not part of it, so it shows Looptender's side of a limit, not any provider's.

## What you need

- Looptender on your `PATH` ([install](install.md)), or the path of its executable in `LOOPTENDER_BIN`.
- Git and a POSIX shell. macOS or Linux; on Windows use WSL.
- This repository's [`examples/demo-run`](../examples/demo-run) folder.

## Play it through

```sh
examples/demo-run/demo.sh play
```

It takes about a minute and prints each stage:

1. **The stand-in works.** Looptender wakes it at each check, every 10 seconds, and it finishes one step of its list in each turn, with a commit in a scratch project.
2. **A simulated usage limit.** The stand-in answers its next turn the way Claude Code reports a usage limit: a structured limit event with a reset time 30 seconds ahead, and a result with HTTP status 429. Looptender classifies it as `rate_limit`, sends nothing more, and `status` shows `usage limit on primary (claude-code), resets <time>`.
3. **A simulated crash.** The supervisor is killed without a clean shutdown while the loop waits, and started again. The limit and its reset time are still there, because they are kept in the loop's records.
4. **The reset passes.** At the first check after the reset, Looptender sends the stand-in back to work by itself.
5. **A simulated network cut.** The demo's connectivity check fails. Looptender sends nothing and `status` shows `network down; waiting for connectivity`. When the check passes again, the work goes on.
6. **Stop.** The supervisor is stopped, the loop is stopped, and the record of every check is printed: what each check saw, what it did and what it sent.

The demo loop has one route, so at the limit it waits. A loop with [more routes](fallbacks.md) can move to another one instead.

## Give the cues yourself

```sh
examples/demo-run/demo.sh start
examples/demo-run/demo.sh watch
```

`start` sets the demo up and starts the supervisor in the background. `watch` shows the loop's state and the stand-in's last steps, refreshed every two seconds; run it in one terminal and give cues in another:

| Command | What it does |
| --- | --- |
| `limit [SECONDS]` | The stand-in answers its next turn with a simulated usage limit that resets that many seconds later (90 without a number). |
| `network-cut`, `network-back` | Makes the demo's connectivity check fail, and pass again. Your real network is not touched. |
| `kill-supervisor`, `restart-supervisor` | Kills the supervisor process the demo started, and starts it again. |
| `status`, `status --json` | Looptender's own [`status`](operations.md#understanding-recorded-status). |
| `timeline --checks` | Looptender's own record of each check. |
| `steps` | The stand-in's log and how many steps are finished. |
| `stop` | Stops the supervisor and the loop. The folder is kept. |
| `remove` | Stops the supervisor and deletes the demo folder. |

A cue takes effect at the next turn or check, so allow up to 10 seconds. The summary line of `status` rounds the wait to whole minutes, so a reset less than 30 seconds away reads `limit resets in 0s`; the `usage limit:` line gives the exact time.

The list has eight steps. When they are finished the stand-in answers each turn at once, and Looptender keeps waking it until you stop the demo.

## What it touches

Everything the demo creates is in one folder: `looptender-demo-run` in your temporary folder, or the folder you name in `DEMO_DIR`.

- **Its own home folder.** Looptender runs with `HOME` and the configuration and state folders set inside the demo folder, so the loop registry, the loop's configuration and its records are the demo's own. Your real loops, accounts and routes are not read or changed.
- **No service.** The supervisor is a background process the demo starts and records. `kill-supervisor`, `stop` and `remove` end that process and no other. Nothing starts it again after a restart of your computer.
- **No network.** The stand-in makes no connection. The connectivity check is a local command that looks for a cue file, so Looptender contacts nothing either. No port is opened.
- **Nothing added to a prompt, no permission changed.** The loop is set up by [`init`](setup.md) with its defaults. The stand-in reads the prompt Looptender sends and discards it.
- **Removal.** `remove` deletes the demo folder, and only a folder the demo created: `start` refuses a folder that already exists, and `remove` refuses one without the demo's marker file.

## How the events are simulated

| Event | What the demo does | What Looptender reads |
| --- | --- | --- |
| Usage limit | The stand-in prints a limit event with `"status":"rejected"` and a reset time, and a result with `"api_error_status":429`, then exits with an error | The structured fields, as from Claude Code. Never a refusal or a policy block |
| Network cut | A cue file makes the command in `LOOPTENDER_NET_PROBE` fail | The [connectivity check](configuration.md#network) it runs before a wake |
| Crash | `kill -KILL` on the recorded supervisor process | Its saved records, when it starts again |

An answer Looptender cannot classify is `unknown`, and `unknown` never moves a loop or counts as a limit. This was checked once by hand: with a stand-in that fails without the structured fields, the check records `unknown`, no limit and no reset time, and the demo's test fails ([testing](testing.md#demo-run)).

## What it does not show

- A real agent, a real limit or a real outage. For those see the [live checks](testing.md#live-check-switch-accounts-at-a-limit-and-return).
- A move to another route at a limit, lanes, Studio, reports or a service.
- Windows without WSL.
