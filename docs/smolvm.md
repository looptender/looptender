# Run an agent inside a smolvm machine

Let an agent work inside its own virtual machine while Looptender, on your computer, keeps it going. Looptender wakes the agent when it is idle, leaves it alone while it works or the machine is paused, and holds for you when the machine is stopped or gone.

[smolvm](https://github.com/smol-machines/smolvm) runs small Linux virtual machines. Nothing of Looptender goes inside: three short scripts connect the two through the [process adapter](configuration.md#process). There is no smolvm adapter, and Looptender never creates, starts, pauses or deletes a machine. To put Looptender in the machine as well, see [Run Looptender inside a smolvm machine](smolvm-inside.md).

**What has been tried.** The published scripts passed one run in a real machine on one Mac on December 23, 2026, with a stand-in for Claude Code and no key. An earlier version of the scripts was tested the same day, partly with the real Claude Code. On December 24 a Claude subscription worked in a machine without Looptender, and the scripts ran the real Claude Code against a stand-in for its API. Later that day one loop ran the real Claude Code on a subscription for about seven and a half hours, through a 90 minute pause, with full permission in the machine: [one run](#a-real-agent-overnight), with two steps you take yourself, the [sign-in token](#use-a-claude-subscription) and the [permission choice](#run-without-permission-prompts). [What was tested](#what-was-tested) lists them all.

## Set it up

You need Looptender, smolvm and an Anthropic API key or a [Claude subscription](#use-a-claude-subscription). The example runs Claude Code. For another agent, change `turn.sh`.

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

**The image has no Git.** `node:22-bookworm-slim` comes without it, and the example does not install it. The [one run with a real agent](#a-real-agent-overnight) needed Git for its project and did this, which is what that run did and not a tested step of the published scripts. It allowed two Debian hosts as well when it created the machine (`--allow-host deb.debian.org --allow-host security.debian.org`), installed Git, then stopped the machine, removed the two hosts and started it again:

```sh
smolvm machine exec --name example-agent -- sh -c \
  'apt-get update && apt-get install -y --no-install-recommends git ca-certificates'

smolvm machine stop --name example-agent
smolvm machine update --name example-agent \
  --remove-allow-host deb.debian.org --remove-allow-host security.debian.org
ANTHROPIC_API_KEY="$(cat ~/example-keys/anthropic)" \
  smolvm machine start --name example-agent
```

`update` changes a stopped machine only. A stop ends everything running in the machine, so do this before you start the loop.

Copy or clone your project into `/work/project`. `turn.sh` starts Claude Code with its default permissions, so add the `--allowedTools` your work needs to its `claude` line, or [turn the prompts off](#run-without-permission-prompts).

### 4. Start the loop

Set your own `prompt` and [limits](configuration.md#limits) in `looptender.yaml`, then:

```sh
looptender validate -c ~/example-loop/looptender.yaml
~/example-loop/smolvm/status.sh example-agent
looptender enable -c ~/example-loop/looptender.yaml
looptender start --background -c ~/example-loop/looptender.yaml
```

The status script should print `{"state":"idle"}` before you enable the loop. `smolvm` must be on the `PATH` of the shell or [service](services.md) that runs Looptender.

## Use a Claude subscription

Claude Code in the machine can use your Claude plan instead of an API key. On your computer, make a token:

```sh
claude setup-token
```

It prints the token and does not save it. Claude's documentation says it [lasts one year](https://code.claude.com/docs/en/authentication#generate-a-long-lived-token). Keep it in a file only you can read, and name it in place of the key when you create and start the machine:

```sh
smolvm machine create --name example-agent \
  --image node:22-bookworm-slim --cpus 2 --mem 2048 \
  --allow-host api.anthropic.com --allow-host registry.npmjs.org \
  --credential claude=CLAUDE_CODE_OAUTH_TOKEN@api.anthropic.com

CLAUDE_CODE_OAUTH_TOKEN="$(cat ~/example-keys/claude-token)" \
  smolvm machine start --name example-agent
```

Give the token again on every `start` and every `resume`. smolvm takes it from the environment of that command, and its documentation says the value is never stored with the machine. A machine resumed without its key [could not reach the provider](#pause-resume-and-restart):

```sh
CLAUDE_CODE_OAUTH_TOKEN="$(cat ~/example-keys/claude-token)" \
  smolvm machine resume --name example-agent
```

Everywhere else this page puts `ANTHROPIC_API_KEY` in front of `start` or `resume`, use `CLAUDE_CODE_OAUTH_TOKEN` instead. The machine holds only a placeholder, as with a key.

**This step is yours.** You make the token, you keep it and you give it to smolvm. Looptender never creates, copies, stores or passes a credential: it does not run `claude setup-token`, does not read your token file and does not start or resume the machine. [Keys](#keys) says what a machine with the token can do, and what happens when you branch or share it.

- **Check your plan's terms.** Using the token this way must be within them. Looptender cannot tell you whether it is.
- **It uses the plan's normal limits,** shared with everything else you do on that plan.
- **Do not set an API key in the machine as well.** Claude Code [uses the key first](https://code.claude.com/docs/en/authentication#authentication-precedence), so the key is billed and not the plan.
- **Looptender does not check who pays.** Its billing checks cover the Claude Code and Codex turns it starts itself, not the process adapter. `doctor` does not mention the token or a key in the machine, and nothing holds the loop if a key is billed. `billing: metered`, with its daily spend limits, is refused for this loop. Use `max_sends` and your other [limits](configuration.md#limits).

## Run without permission prompts

This is the main reason to use a machine: the agent can install packages and run commands without asking, and what it breaks is the machine. With Claude Code's default permissions nobody is there to answer, so a command that needs approval is denied and the turn goes on without it.

The choice is yours and is off in the example. To turn it on, change the second line of your own copy, `~/example-loop/smolvm/turn.sh`:

```sh
skip_permissions=yes
```

Then copy it into the machine again, while no turn is running:

```sh
smolvm machine exec -i --name example-agent -- sh -c 'cat > /work/turn.sh' < ~/example-loop/smolvm/turn.sh
```

Any value other than `yes` leaves it off. When on, `turn.sh` starts Claude Code with `--dangerously-skip-permissions` and sets `IS_SANDBOX=1`. Without that variable, Claude Code refuses the flag for root, which is the user in this machine. The variable is described in [smolvm's documentation](https://github.com/smol-machines/smolvm/blob/v1.45.0/docs/coding-agent/README.md). Claude's own [advice](https://code.claude.com/docs/en/permission-modes#skip-all-checks-with-bypasspermissions-mode) is to run as a user other than root, so a later version may behave differently.

**The variable is there only because the agent is root.** The other way is a user in the machine that is not root, for example with the `--user` option of `smolvm machine exec`. That was not tested, and the example scripts do not do it.

**This step is yours too.** Giving the agent full permission in the machine is a choice you make in your own copy of `turn.sh`. Looptender never sets this, never changes it and never adds it to a prompt. It does not change an agent's permission settings.

**What the agent can still reach.** A machine protects the rest of your computer. It does not protect what you put in it or connect to it:

- **Your project.** The agent can change or delete all of it. If you copied it in, your original is safe until you copy the work back. If you mounted a folder with `-v`, changes reach your computer at once, including Git hooks and build scripts that you may run later. Keep a copy elsewhere and read the changes first.
- **The hosts you allow.** It can send them anything it can read, your project included. Allow as few as you can.
- **Your key or token.** It cannot read it, but it can use it for anything the provider accepts at that host, and spend with it.
- **The files in `/work`.** It can change `turn.sh` and the files `status.sh` reads, so it can report a wrong state, and it can leave a process running that `stop.sh` does not find. Looptender's limits, pause and stop are kept on your computer, outside its reach. `smolvm machine stop` ends everything in the machine.

## What Looptender does

| In the machine | `status.sh` reports | Looptender |
| --- | --- | --- |
| A turn is running | `active` | Waits |
| The last turn finished | `idle` | Wakes the agent, within your limits |
| The last turn ended and `/work/project/FINISHED` exists | `idle` with `awaitingInput: true` | Waits for you |
| The last turn failed | `error`, class `unknown` | Prompts again, then holds, by your [error rules](configuration.md#errors) |
| The machine is paused | `pending` | Waits. Work continues after you resume it. |
| The machine is stopped, was killed or was deleted | `idle` with `gone: true` | Holds for you at its next check |
| The machine restarted in the middle of a turn | `idle` with `gone: true` | Holds for you at its next check |
| The machine cannot be reached | nothing, exit 1 | Sends nothing and counts a failed check |

**Why the script compares boot ids.** Files survive a stop and start. The agent does not. `send.sh` saves the machine's boot id with each turn, and `status.sh` compares it with the current one. Without that, a file left from before the restart would make a dead agent look busy.

**Stopped or killed?** smolvm reports both as `stopped`, so Looptender holds for both.

**Usage limits.** `turn.sh` does not tell a usage limit from any other failure. A limit reads as `unknown`, which never moves the loop to another [route](fallbacks.md).

### When the machine cannot be reached

`status.sh` exits 1 and prints nothing. From v0.6.0, Looptender [reads that as a failed check](configuration.md#when-the-status-command-fails): it does not prompt the agent, `status` and `doctor` show the count, and a loop with a [`report`](configuration.md#report-yield-daemon) section that includes `error` sends [one notice per outage](operations.md#when-the-agent-cannot-be-read), after at least two failed checks in a row over at least 15 minutes, and at most one more a day while it lasts.

**On v0.5.0 and earlier, change the script first.** Those versions take exit 1 for an agent error, prompt an agent that may still be working, and then hold. Replace `cannot_read` in `status.sh` with:

```sh
cannot_read() {
  echo '{"state":"unknown"}'
  exit 0
}
```

This is safe but silent on those versions. Looptender does nothing, counts nothing and sends no notice, however long the machine is out of reach. Check on the loop yourself.

## Leave it working alone

On January 1, 2027, a real agent [worked alone in a machine](whole-computer.md#a-real-agent-on-that-desktop) until its project was done. Three things made that work well:

- **Give the work parts and a clear end.** A file in the project listed the parts. The prompt said: do the next open part, check it, tick it off, commit, end the turn.
- **Let the agent say that it is finished.** Otherwise Looptender goes on waking a finished agent until `max_sends` is used up. Tell the agent in the prompt to create `/work/project/FINISHED` when everything is done. `status.sh` then reports that the agent waits for a person. Looptender sends nothing more, and a loop with a [`report`](configuration.md#report-yield-daemon) section tells you once. **The agent writes this file, so it is the agent's word.** Nothing checks that the work is really done. To go on, delete the file.
- **Do not wait long between turns.** From v0.7.0, Looptender runs `status.sh` every 30 seconds while a turn may be running, and checks soon after it ends ([how](operations.md#early-checks-at-a-turns-end)). On v0.6.0 it sees the end at its next check, every 5 minutes by default; `daemon: {interval: 1m}` shortens that. In that run, on the older behaviour, the agent waited 24 minutes of 34. A second run with a check every minute waited 75 seconds in 24 minutes. The 30-second reads were tried with stand-ins only.

Set `max_sends`, and a spending cap for each turn with `--max-budget-usd` in `turn.sh`. **Claude Code's reported cost adds up when a conversation is resumed:** each turn's figure includes the turns before it, so do not add them together.

## Pause, resume and restart

Pausing keeps the agent's running turn. The key must be in the environment of **both** `start` and `resume`:

```sh
smolvm machine pause --name example-agent

ANTHROPIC_API_KEY="$(cat ~/example-keys/anthropic)" \
  smolvm machine resume --name example-agent
```

With a subscription, use `CLAUDE_CODE_OAUTH_TOKEN` in the same way.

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
- **Looptender does not need the key or token.** Leave it out of `looptender.yaml`, which [refuses key-shaped names](configuration.md#claude) under `env`.
- **Anything that runs in the machine can use it.** While the machine runs with your key or token, the agent, and anyone who can run a command in the machine, can make requests with it to the host you named. A token from `claude setup-token` uses your Claude plan, for as long as the token lasts.
- **A branch can use it; a copy you hand on should not.** smolvm's documentation says a branch inherits the placeholder, so treat a branch as able to use your token. It also says the value never enters the machine, its record, a checkpoint or a packed machine, so someone you give one to gets the placeholder and has to supply a value of their own. None of that was tested here: no run branched, checkpointed or packed a machine that had a token. What was tested is a search inside one running machine, which [did not find the token](#a-real-agent-overnight). How to cancel a token was not checked.
- **Do not use `--secret-file` if you want to pause.** smolvm refuses to pause such a machine ("does not support host secret references") and leaves it running.

Option names were checked against smolvm v1.45.0: [credential substitution](https://github.com/smol-machines/smolvm/blob/v1.45.0/docs/credential-substitution.md), [pause and resume](https://github.com/smol-machines/smolvm/blob/v1.45.0/docs/pause-resume.md) and the [command reference](https://github.com/smol-machines/smolvm/blob/v1.45.0/AGENTS.md). Its documentation does not mention the key on `resume` or the `--secret-file` limit. Those come from the test, and the limit is also in the [v1.45.0 source](https://github.com/smol-machines/smolvm/blob/v1.45.0/src/portable_checkpoint.rs).

## Known limits

- **A branch is a second working copy.** If you branch a machine in the middle of a task and supervise both, both copies finish the same task and Looptender wakes both. It does not notice that they share a history. [Pause the loop](smolvm-inside.md#before-you-copy-a-machine-or-save-a-checkpoint) before you branch a machine or save a checkpoint.
- **Nothing starts a machine again after your computer restarts.** Start it yourself, as above.
- **One long pause was tried,** of 90 minutes, and otherwise 25 seconds at most. A computer that sleeps was not: the Mac was kept awake. Looptender sent no notice about a paused machine.
- **Linux and Windows computers were not tried.** The scripts need a POSIX shell.

## What was tested

All runs but [one reported separately](#a-test-reported-separately) were on one Mac with Apple silicon, with one machine at a time. The first two were on December 23, 2026, and the rest on December 24. A separate check ran Looptender itself inside a machine, as a [systemd user service](services.md#linux-systemd-user-services); that setup now has [its own page](smolvm-inside.md).

### The published scripts

The scripts and setup steps on this page ran in one real machine (`node:22-bookworm-slim`, 2 CPUs, 2048 MB) on smolvm 1.45.0. Looptender was a build of `main` from before v0.6.0 (`a9e4941472a7`), with the [failed-check behaviour](#when-the-machine-cannot-be-reached) above. The agent was a stand-in for the `claude` command. The key, `--credential` and the `npm install` line were left out. The check interval and error backoff were set to 10 seconds.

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

### A Claude subscription

On December 24, 2026, with one Claude Max plan, smolvm 1.45.0 and Claude Code 2.1.357. Looptender and the scripts were not used.

| Tried | Result |
| --- | --- |
| `claude -p` with a token from `claude setup-token` | Answered |
| Pause for 5 seconds, resume, then `--resume` | Continued the same conversation |
| Search for the token in the machine's process environments, `/root/.claude`, `/tmp` and `/run` | Not found; the variable held a placeholder |

### Without permission prompts

On December 24, 2026, with the current scripts, smolvm 1.45.0 and Claude Code 2.1.357 running as root. A stand-in inside the machine answered for the API, with a made-up token and no login. It asked Claude Code to run one command that writes files.

| Tried | Result |
| --- | --- |
| The `npm install` line | Worked |
| `skip_permissions=no`, as published | The command was denied; nothing was written |
| `--dangerously-skip-permissions` without `IS_SANDBOX=1` | Refused, exit 1 |
| `skip_permissions=yes`, two turns | The command ran both times; the second turn continued the conversation |
| The same, started by one Looptender wake (a build from before v0.6.0) | The command ran and the turn finished |
| Writing to a mounted folder and to `/work/turn.sh` | Both changed; the mounted file appeared on the Mac |
| A host that was not allowed | Not reachable |
| A made-up API key set beside the made-up token | Claude Code sent the key, not the token |
| `doctor` with a key and a token in its environment | Mentioned neither |

### A real agent overnight

One run, on December 24, 2026: smolvm 1.45.0, Claude Code 2.1.358 as root in the machine, one Claude subscription, and a build of `main` after v0.5.0 (`850908c37214`). It is one run on one Mac with one version of each tool. Other versions may behave differently.

The loop had a list of 16 small coding tasks in a made-up project, a check every 25 minutes, `max_sends: 20` and a deadline. `status.sh`, `send.sh` and `stop.sh` were the published ones. `turn.sh` was an earlier version, from before the `skip_permissions` choice, with `IS_SANDBOX=1` and `--dangerously-skip-permissions` written into its `claude` line, together with a model, a spending limit for each turn and a line that logs each turn. So the published `turn.sh` with `skip_permissions=yes` has still not run against the real API.

| Tried | Result |
| --- | --- |
| Token given on `start`, by `--credential` | Every turn reached the provider |
| Full permission as root, with `IS_SANDBOX=1` | 16 turns, none failed, no command denied |
| 16 tasks over about seven and a half hours | 16 sends of the 20 allowed; one commit per task; the project's tests passed at the end; no hold |
| Pause for 90 minutes in the middle of a turn, then `resume` with the token | `pending` at three checks, nothing sent; the turn finished after the resume, and nothing was sent twice |
| Search for the token in the machine's process environments, `/root`, `/work`, `/tmp` and `/run`, at the end | Not found |

Two things differed from the steps on this page. Git was installed in the machine with `apt-get`, with `deb.debian.org` and `security.debian.org` allowed for that step and removed afterwards with `smolvm machine update --remove-allow-host` while the machine was stopped. And the machine was first started without the token, for the installs, then stopped and started with it.

### A test reported separately

Reported by a separate agent session and not repeated here. With smolvm 1.45.16, the example scripts ran unchanged on macOS arm64 with a stand-in agent. In that version `machine start` and `machine resume` warn when the credential variable is unset, and the warning names `smolvm machine credentials refresh --name NAME`.

### Not tested

- A Claude subscription under Looptender at a usage limit.
- A machine that is not given the token on `resume`, in the overnight run, which gave it both times. The `502` [above](#pause-resume-and-restart) comes from an earlier test.
- A user in the machine that is not root.
- A branch, a checkpoint or a packed machine with a key or token.
- With the published scripts: the published `turn.sh` on the real API, the key, a killed machine, notices, and Looptender running as an installed service.
- With any version: Claude Code through a network loss, a kill or a stop; any other real agent; a second long pause or a computer that sleeps; more than one machine at once; Linux and Windows computers.
