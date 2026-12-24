# Run an agent inside a smolvm machine

Let an agent work inside its own virtual machine while Looptender, on your computer, keeps it going. Looptender wakes the agent when it is idle, leaves it alone while it works or the machine is paused, and holds for you when the machine is stopped or gone.

[smolvm](https://github.com/smol-machines/smolvm) runs small Linux virtual machines. Nothing of Looptender goes inside: three short scripts connect the two through the [process adapter](configuration.md#process). There is no smolvm adapter, and Looptender never creates, starts, pauses or deletes a machine.

**What has been tried.** The published scripts passed one run in a real machine on one Mac on December 23, 2026, with a stand-in for Claude Code and no key. An earlier version of the scripts was tested the same day, partly with the real Claude Code. [What was tested](#what-was-tested) lists both.

## Set it up

You need Looptender, smolvm and an Anthropic API key. The example runs Claude Code. For another agent, change `turn.sh`.

### 1. Copy the example

Copy [`examples/looptender.smolvm.yaml`](../examples/looptender.smolvm.yaml) and the [`examples/smolvm`](../examples/smolvm) folder into a private folder outside your project. From a copy of this repository:

```sh
mkdir -m 700 ~/example-loop
cp examples/looptender.smolvm.yaml ~/example-loop/looptender.yaml
cp -R examples/smolvm ~/example-loop/smolvm
chmod 600 ~/example-loop/looptender.yaml
```

| File | Runs on | What it does |
| --- | --- | --- |
| `status.sh` | your computer | Reports what the agent is doing |
| `send.sh` | your computer | Passes Looptender's prompt in and starts one turn. Refuses while a turn is unfinished. |
| `stop.sh` | your computer | Ends the running turn. The machine stays up. |
| `turn.sh` | the machine | Runs one Claude Code turn and records how it ended |

### 2. Create and start the machine

Put the key in the environment of the command that starts the machine. This reads it from a file only you can read:

```sh
smolvm machine create --name example-agent \
  --image node:22-bookworm-slim --cpus 2 --mem 2048 \
  --allow-host api.anthropic.com --allow-host registry.npmjs.org \
  --credential anthropic=ANTHROPIC_API_KEY@api.anthropic.com

ANTHROPIC_API_KEY="$(cat ~/example-keys/anthropic)" \
  smolvm machine start --name example-agent
```

The agent can reach only the hosts you allow. Add the ones your project needs.

### 3. Put the agent and your project in

```sh
smolvm machine exec --name example-agent -- npm install -g @anthropic-ai/claude-code
smolvm machine exec --name example-agent -- mkdir -p /work/project
smolvm machine exec -i --name example-agent -- sh -c 'cat > /work/turn.sh' < ~/example-loop/smolvm/turn.sh
```

Copy or clone your project into `/work/project`. `turn.sh` starts Claude Code with its default permissions, so add the `--allowedTools` your work needs to its `claude` line.

### 4. Start the loop

Set your own `prompt` and [limits](configuration.md#limits) in `looptender.yaml`, then:

```sh
looptender validate -c ~/example-loop/looptender.yaml
~/example-loop/smolvm/status.sh example-agent
looptender enable -c ~/example-loop/looptender.yaml
looptender start --background -c ~/example-loop/looptender.yaml
```

The status script should print `{"state":"idle"}` before you enable the loop. `smolvm` must be on the `PATH` of the shell or [service](services.md) that runs Looptender.

## What Looptender does

| In the machine | `status.sh` reports | Looptender |
| --- | --- | --- |
| A turn is running | `active` | Waits |
| The last turn finished | `idle` | Wakes the agent, within your limits |
| The last turn failed | `error`, class `unknown` | Prompts again, then holds, by your [error rules](configuration.md#errors) |
| The machine is paused | `pending` | Waits. Work continues after you resume it. |
| The machine is stopped, was killed or was deleted | `idle` with `gone: true` | Holds for you at once |
| The machine restarted in the middle of a turn | `idle` with `gone: true` | Holds for you at once |
| The machine cannot be reached | nothing, exit 1 | Sends nothing and counts a failed check |

**Why the script compares boot ids.** Files survive a stop and start. The agent does not. `send.sh` saves the machine's boot id with each turn, and `status.sh` compares it with the current one. Without that, a file left from before the restart would make a dead agent look busy.

**Stopped or killed?** smolvm reports both as `stopped`, so Looptender holds for both.

**Usage limits.** `turn.sh` does not tell a usage limit from any other failure. A limit reads as `unknown`, which never moves the loop to another [route](fallbacks.md).

### When the machine cannot be reached

`status.sh` exits 1 and prints nothing. In unreleased source, Looptender [reads that as a failed check](configuration.md#when-the-status-command-fails): it does not prompt the agent, `status` and `doctor` show the count, and a loop with a [`report`](configuration.md#report-yield-daemon) section that includes `error` sends [one notice per outage](operations.md#when-the-agent-cannot-be-read), after at least two failed checks in a row over at least 15 minutes, and at most one more a day while it lasts.

**On v0.5.0 and earlier, change the script first.** Those versions take exit 1 for an agent error, prompt an agent that may still be working, and then hold. Replace `cannot_read` in `status.sh` with:

```sh
cannot_read() {
  echo '{"state":"unknown"}'
  exit 0
}
```

This is safe but silent on those versions. Looptender does nothing, counts nothing and sends no notice, however long the machine is out of reach. Check on the loop yourself.

## Pause, resume and restart

Pausing keeps the agent's running turn. The key must be in the environment of **both** `start` and `resume`:

```sh
smolvm machine pause --name example-agent

ANTHROPIC_API_KEY="$(cat ~/example-keys/anthropic)" \
  smolvm machine resume --name example-agent
```

**If you forget the key on `resume`,** every request to the provider fails with `502` and `smolvm credentials: credential unavailable`. In the test, Claude Code kept retrying instead of failing, so the loop showed it as active.

**After a stop, a crash or a computer restart,** Looptender holds the loop. Start the machine with the key, clear the unfinished turn, then resume the loop:

```sh
ANTHROPIC_API_KEY="$(cat ~/example-keys/anthropic)" \
  smolvm machine start --name example-agent
smolvm machine exec --name example-agent -- rm -rf /work/turn
looptender resume -c ~/example-loop/looptender.yaml
```

Look at the project before you resume: a turn cut off part-way can leave a change half done. The next turn continues the saved conversation if an earlier turn finished; otherwise it starts a new one.

## Keys

- **The machine holds only a placeholder.** With `--credential`, smolvm puts the real key into requests to the host you named, on your computer. The agent can use the key but cannot read it.
- **Looptender does not need the key.** Leave it out of `looptender.yaml`, which [refuses key-shaped names](configuration.md#claude) under `env`.
- **Do not use `--secret-file` if you want to pause.** smolvm refuses to pause such a machine ("does not support host secret references") and leaves it running.

Option names were checked against smolvm v1.45.0: [credential substitution](https://github.com/smol-machines/smolvm/blob/v1.45.0/docs/credential-substitution.md), [pause and resume](https://github.com/smol-machines/smolvm/blob/v1.45.0/docs/pause-resume.md) and the [command reference](https://github.com/smol-machines/smolvm/blob/v1.45.0/AGENTS.md). Its documentation does not mention the key on `resume` or the `--secret-file` limit. Those come from the test, and the limit is also in the [v1.45.0 source](https://github.com/smol-machines/smolvm/blob/v1.45.0/src/portable_checkpoint.rs).

## Known limits

- **A branch is a second working copy.** If you branch a machine in the middle of a task and supervise both, both copies finish the same task and Looptender wakes both. It does not notice that they share a history.
- **Nothing starts a machine again after your computer restarts.** Start it yourself, as above.
- **Only short pauses were tried,** 25 seconds at most. Pauses of hours, and a computer that sleeps, were not. Looptender sent no notice about a paused machine.
- **Linux and Windows computers were not tried.** The scripts need a POSIX shell.

## What was tested

Both runs were on December 23, 2026, on one Mac with Apple silicon, with one machine at a time. A separate check ran Looptender itself inside a machine, as a [systemd user service](services.md#linux-systemd-user-services).

### The published scripts

The scripts and setup steps on this page ran in one real machine (`node:22-bookworm-slim`, 2 CPUs, 2048 MB) on smolvm 1.45.0. Looptender was an unreleased build (`a9e4941472a7`) with the [failed-check behaviour](#when-the-machine-cannot-be-reached) above. The agent was a stand-in for the `claude` command. The key, `--credential` and the `npm install` line were left out. The check interval and error backoff were set to 10 seconds.

| Tried | Result |
| --- | --- |
| The other setup steps, in order | Worked |
| Two wakes | One send per task; the second passed `--resume` |
| Pause for 11 seconds in the middle of a turn | `pending`, then the turn finished; nothing sent twice |
| `looptender stop` in the middle of a turn | The turn, the agent and its child process ended within 5 seconds. The machine kept running, and a later resume sent again. |
| Machine stopped in the middle of a turn, then started | Reported gone; one hold; nothing sent. The recovery steps above worked. |
| smolvm unable to answer, in two ways | Exit 1; three failed checks counted and a `doctor` warning; no send and no hold. The count cleared afterwards. |
| A turn that fails | `error`, class `unknown`; three more prompts, then a hold |
| A second send by hand in the middle of a turn | Refused |

### The earlier scripts

An earlier version of the scripts ran on smolvm 1.45.0 with a build of `main` after v0.5.0 (`3ea083971db2`). The branch check used smolvm 1.44.3.

| Tried | Agent | Result |
| --- | --- | --- |
| Pause and resume | stand-in | One send per task; no hold |
| Pause for 20 seconds during a tool call, and for 12 seconds early in a turn | Claude Code 2.1.356 | The turn finished and the next wake continued the same conversation |
| Stop and start; machine killed | stand-in | Held at once; nothing sent again |
| Network lost, agent keeps retrying | stand-in | Stayed active and finished after the network returned |
| Network lost, agent gives up | stand-in | Two more prompts, then a hold that stayed after the network returned |
| Status script timed out or printed broken JSON | stand-in | Nothing sent |
| Machine out of reach, script prints `unknown` | stand-in | Nothing sent, and nobody told |
| Machine out of reach, script exits 1 | stand-in | Two prompts to a working agent, then a hold: the behaviour described above for v0.5.0 and earlier |
| Looptender's supervisor ended and restarted while the machine was paused | stand-in | No double send |
| Branch in the middle of a task | stand-in | Both copies finished it and both were woken |

### Not tested

- With the published scripts: any real agent, the `npm install` line, the key, a killed machine, notices, and Looptender running as an installed service.
- With either version: Claude Code through a network loss, a kill or a stop; any other real agent; a pause longer than 25 seconds; more than one machine at once; Linux and Windows computers.
