# Rehearse a usage limit, a crash and a network cut

A rehearsal you can run from a checkout of this repository, on your own computer or in a virtual machine, in about a minute. It shows what Looptender does at a usage limit, when its supervisor is killed and when the network is cut. You need no provider account, no key and no sign-in, and it costs nothing.

**This is a rehearsal: everything in it is simulated.** The agent is a stand-in, the test program the project's [scenario suite](testing.md#scenario-suite-t2) uses in the place of Claude Code. The usage limit, the crash and the network cut are simulated on a cue you give. Looptender itself is the real program, with no switch for this and no knowledge that it is rehearsing: it reads the stand-in's answers the way it reads an agent's and decides as it always does. Every command of the rehearsal prints a line that says so.

**What has been tried.** The [rehearsal's test](testing.md#rehearsal-with-simulated-events) plays the whole run with a build of `main`, on one Mac and on Linux in CI. No real agent is part of it, so it shows Looptender's side of a limit and nothing about a provider. For checks with a real agent and a real outage, see the [live network check](live-network-cut.md).

## What you need

- A checkout of this repository and the [Go toolchain](testing.md#go-toolchain). The rehearsal builds `looptender` and the stand-in from the checkout. To use a `looptender` you already have, put its path in `LOOPTENDER_BIN`.
- Git and a POSIX shell. macOS or Linux; on Windows use WSL.

## Play it through

```sh
examples/demo-run/demo.sh play
```

It takes about a minute after the build and prints each stage:

1. **The stand-in works.** Looptender wakes it at each check, every 10 seconds, and it finishes one step of a fictional list in each turn.
2. **A simulated usage limit.** The stand-in answers its next turn in the shape Claude Code reports a usage limit in: a structured limit event with a reset time 30 seconds ahead, and a result with HTTP status 429. Looptender classifies it as `rate_limit`, sends nothing more and waits. `status` shows `usage limit on primary (claude-code), resets <time>`.
3. **A simulated crash.** The supervisor is killed without a clean shutdown while the loop waits, and started again. The limit and its reset time are still there, because they are kept in the loop's records.
4. **The reset passes.** At the first check after the reset, Looptender sends the stand-in back to work by itself.
5. **A simulated network cut.** The rehearsal's connectivity check fails. Looptender sends nothing and `status` shows `network down; waiting for connectivity`. When the check passes again, the work goes on.
6. **Stop.** The supervisor is stopped, the loop is stopped, and the record of every check is printed: what each check saw, what it did and what it sent.

The rehearsal's loop has one route, so at the limit it waits. A loop with [more routes](fallbacks.md) can move to another one instead; that is not rehearsed here.

Only Claude Code's shape is rehearsed. Other agents report a limit differently, and Looptender reads each from its own structured source ([adapters](adapters.md)).

## Give the cues yourself

```sh
examples/demo-run/demo.sh start
examples/demo-run/demo.sh watch
```

`start` sets the rehearsal up and starts the supervisor in the background. `watch` shows the loop's state and the stand-in's last steps, refreshed every two seconds; run it in one terminal and give cues in another:

| Command | What it does |
| --- | --- |
| `limit [SECONDS]` | The stand-in answers its turns with a simulated usage limit until that many seconds have passed since the first such answer (90 without a number). |
| `network-cut`, `network-back` | Makes the rehearsal's connectivity check fail, and pass again. Your real network is not touched. |
| `kill-supervisor`, `restart-supervisor` | Kills the supervisor process the rehearsal started, and starts it again. |
| `status`, `status --json` | Looptender's own [`status`](operations.md#understanding-recorded-status). |
| `timeline --checks` | Looptender's own record of each check. |
| `steps` | The steps the stand-in has finished. |
| `stop` | Stops the supervisor and the loop. The folder is kept. |
| `remove` | Stops the supervisor and deletes the rehearsal folder. |

A cue takes effect at the next turn or check, so allow up to 10 seconds. The summary line of `status` rounds the wait to whole minutes, so a reset less than 30 seconds away reads `limit resets in 0s`; the `usage limit:` line gives the exact time.

The list has eight steps. When they are finished the stand-in answers each turn with nothing more to do, and Looptender keeps waking it until you stop the rehearsal.

## What it touches

Everything the rehearsal creates is in one folder: `looptender-demo-run` in your temporary folder, or the folder you name in `DEMO_DIR`.

- **Its own home folder.** Looptender runs with `HOME` and the configuration and state folders set inside the rehearsal folder, so the loop registry, the loop's configuration and its records are the rehearsal's own. Your real loops, accounts and routes are not read or changed.
- **No service.** The supervisor is a background process the rehearsal starts and records. `kill-supervisor`, `stop` and `remove` end that process and no other. Nothing starts it again after a restart of your computer.
- **No network.** The stand-in makes no connection. The connectivity check is a local command that looks for a cue file, so Looptender contacts nothing either. The supervisor opens one port on `127.0.0.1`, where it answers Looptender's own commands, such as the check that it is running.
- **Nothing added to a prompt, no permission changed.** The loop is set up by [`init`](setup.md) with its defaults. The stand-in keeps each prompt Looptender sends it in `world/sends.jsonl` in the rehearsal folder, as it does for the tests, and does nothing else with it.
- **One setting of its own.** On a busy computer Looptender [defers new work](operations.md#load-admission), so the stand-in would sit idle and the rehearsal would stall. The rehearsal turns that off in its own home folder (`defer_at: off` in `admission.yaml`). Your own setting is not read or changed.
- **Removal.** `remove` deletes the rehearsal folder, and only a folder the rehearsal created: `start` refuses a folder that already exists, and `remove` refuses one without the rehearsal's marker file.

## How the events are simulated

| Event | What the rehearsal does | What Looptender reads |
| --- | --- | --- |
| Usage limit | Sets the stand-in's `limit` mode with a reset time. The stand-in prints a limit event with `"status":"rejected"` and that time, and a result with `"api_error_status":429`, and exits with an error | The structured fields. Never a refusal or a policy block |
| Network cut | A cue file makes the command in `LOOPTENDER_NET_PROBE` fail | The [connectivity check](configuration.md#network) it runs before a wake |
| Crash | `kill -KILL` on the recorded supervisor process | Its saved records, when it starts again |

An answer Looptender cannot classify is `unknown`, and `unknown` never moves a loop or counts as a limit unless a person says so for that error.

## What it does not show

- A real agent, a real limit or a real outage.
- A move to another route at a limit, lanes, Studio, reports or a service.
- Codex, Grok Build or any agent but the Claude Code shape.
- Windows without WSL.
