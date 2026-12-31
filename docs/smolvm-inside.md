# Run Looptender inside a smolvm machine

Put Looptender and the agent in one [smolvm](https://github.com/smol-machines/smolvm) virtual machine, so the whole setup runs there and nothing of it runs on your computer. Looptender runs as a [systemd user service](services.md#linux-systemd-user-services) in the machine and comes back by itself when the machine starts.

This is the other shape from [Run an agent inside a smolvm machine](smolvm.md), where Looptender stays on your computer and only the agent is in the machine. Choose between them by [what the agent can reach](#what-the-agent-can-reach): here the agent and Looptender share a machine, so Looptender's limits are not out of the agent's reach.

**What has been tried.** One run in one machine on one Mac on December 30, 2026, with smolvm 1.46.4, the v0.6.0 Linux archive and a build of `main`, and a stand-in for Claude Code. No real agent, key or sign-in was used. [What was tested](#what-was-tested) lists it.

## Set it up

You need smolvm, this repository's [`examples/smolvm-inside`](../examples/smolvm-inside) folder, and the Looptender executable for Linux: `keepgoing` from the `linux_arm64` [release archive](install.md#release-archive) on a Mac with Apple silicon, `linux_amd64` on an Intel computer. [Check the download](releases/v0.6.0.md#check-your-download) first.

### 1. Create and start the machine

```sh
smolvm machine create --name example-machine \
  --image debian:12 --cpus 2 --mem 2048 \
  --allow-host deb.debian.org --allow-host security.debian.org \
  -- sh -c 'until [ -x /usr/local/sbin/machine-init ]; do sleep 1; done; exec /usr/local/sbin/machine-init'

smolvm machine start --name example-machine
```

The last line of `create` is what the machine runs each time it starts. It waits for the file the next step installs, which starts systemd. The image has no systemd of its own. The two Debian hosts are for the packages in the next step. Add the hosts your agent and project need.

### 2. Prepare the machine

```sh
examples/smolvm-inside/prepare.sh example-machine ~/Downloads/keepgoing_0.6.0_linux_arm64/keepgoing
```

It took 19 seconds in the test. In the machine it:

- installs systemd, D-Bus, `procps`, `ca-certificates` and Git with `apt-get`, when they are missing;
- adds a user named `looptender` that is not root (give another name as a third argument);
- sets the machine's host name to the machine's name, which is the [device](glossary.md) name Looptender shows;
- copies the executable to `/usr/local/bin/looptender`, checks the copy against the original by SHA-256, and runs its `version`;
- installs `as-user`, which runs a command as that user with the user's systemd session;
- installs `machine-init`, which starts systemd and shuts it down when the machine stops;
- starts systemd and turns on [lingering](services.md#boot-time-start-detection-and-system-unit-template) for the user, so the user's services start with the machine.

It refuses a machine that is not running and a user named `root`. It needs a Debian or Ubuntu image.

**What it does not do.** It creates no loop, installs no service, starts no agent and puts no key or sign-in in the machine. It does not create, start, stop or delete the machine. Looptender itself does none of this either: the script is an example you run.

### 3. Put the agent and your project in

Install your agent in the machine the way its own documentation says, and copy or clone your project into the user's home folder. Run every command in the machine through `as-user`:

```sh
smolvm machine exec --name example-machine -- as-user git clone https://example.com/example/project.git
```

For a key or a subscription, the steps and limits in [Keys](smolvm.md#keys) and [Use a Claude subscription](smolvm.md#use-a-claude-subscription) apply: smolvm keeps the value on your computer and you give it on every `start` and `resume`. A real agent was not tried in this setup.

### 4. Set up the loop

```sh
smolvm machine exec -it --name example-machine -- as-user looptender init
```

Or without questions, for a headless Claude Code loop:

```sh
smolvm machine exec --name example-machine -- as-user looptender init \
  --agent claude --non-interactive --name example-machine-loop \
  --project /home/looptender/project --task "Continue the example task." \
  --network-url https://api.anthropic.com/
```

`init` prints the path of the configuration and the next commands. The project must be a Git repository with at least one commit. `--network-url` sets the [connectivity check](#the-connectivity-check) in a build after v0.6.0; with v0.6.0, leave it out and set the check by hand. Then start the service:

```sh
smolvm machine exec --name example-machine -- as-user sh -c '
  config=~/.config/looptender/loops/example-machine-loop/looptender.yaml
  looptender doctor -c "$config"
  looptender enable -c "$config"
  looptender service install -c "$config"
  looptender service status -c "$config"'
```

`service status` should show `boot start: ok` and `service health: ok`.

To give the machine a graphical desktop that an agent can use and you can watch and record, see [A desktop in a smolvm machine](smolvm-desktop.md).

## The connectivity check

**Without this step the loop sends nothing.** Before a wake, Looptender checks that the network is up by asking `https://api.github.com/zen`. A machine with an allow list cannot reach it, so the loop waits at "network down; waiting for connectivity". `doctor` names this as a `network.check` warning.

Point the check at a host the machine may reach, for example your provider's. In a build after v0.6.0, `init --network-url https://api.anthropic.com/` writes it, and `init --no-network-check` turns the check off. With v0.6.0, or for a loop that exists, add this under `loop:` in the configuration, in the machine:

```yaml
    network:
        url: https://api.anthropic.com/
```

Any answer but a redirect counts as up. If that host stops answering, the loop waits and sends nothing until it answers again, as in any [network outage](operations.md#network-outages). Or add `api.github.com` to the allow list, or turn the check off with `check: "off"`. See [network](configuration.md#network). Set it before you install the service, or restart the service afterwards.

## Stop, start and pause

- **Stop and start.** `machine stop` shuts systemd down in the machine, so Looptender's service is stopped and not killed, and the stop took half a second in the test. The service comes back with the machine, with no login, and the loop's state is kept. In the test it was answering 15 seconds after `machine start`, and nothing was sent twice. A machine prepared before this was added still takes about 10 seconds to stop and kills the daemon: run `prepare.sh` again, then stop and start it once.
- **Pause and resume.** The machine's clock was right at once after a 100 second pause. The next check ran one check interval after the resume, not at once.
- **Nothing starts the machine again** after your computer restarts. Start it yourself.

The loop's state is in the user's home folder in the machine, on the machine's own disk. Deleting the machine deletes it.

### In the middle of a turn

Here the agent's turn is a process the daemon started in the machine, so what happens to the machine happens to the turn.

- **A pause keeps the turn.** It carries on after the resume, and nothing is sent twice. A program in the machine that was waiting on a timer can find the time already passed: the stand-in's 90 second wait ended at the resume.
- **A machine stop ends the turn.** After the start, Looptender sees a turn that did not finish, which it treats as any [failed turn](configuration.md#errors): it prompts again in the same conversation, at once the first time. A second failure in a row waits for `errors.backoff` (10 minutes by default) first, and after `errors.max_reprompts` in a row (3 by default) the loop holds for you. A turn that finishes clears the count. Look at the project before you rely on it: a turn cut off part-way can leave a change half done.
- **`looptender stop` ends the turn too,** within 8 seconds in the test, and leaves the machine running. The loop stayed stopped across a machine stop and start. `looptender resume` then prompts again as after a failed turn.

## Lanes

[Looptender lanes](native-lanes.md) work in the machine as they do on a computer: a person enables them for the loop, and each lane gets a new branch and a worktree under the loop's state folder, in the machine.

```sh
smolvm machine exec --name example-machine -- as-user sh -c '
  config=~/.config/looptender/loops/example-machine-loop/looptender.yaml
  looptender lanes enable -c "$config" --max-active 2 --max-per-day 6 --yes
  looptender lanes spawn -c "$config" --id docs --route primary \
    --repo ~/project --base main --branch lt/docs --prompt-file ~/briefs/docs.md
  looptender lanes list -c "$config"'
```

`lanes enable` prints its review of what a lane may write. `--yes` skips its question; leave it out and add `-it` after `exec` to be asked. Looptender refuses `lanes enable` from an agent's own session, but that check relies on the session's environment, and in one machine as one user nothing else stands between the agent and the command: see [what the agent can reach](#what-the-agent-can-reach).

A machine stop ends a lane's turn with the machine. The lane is then recorded as an error, the coordinator is told once, and the lane is not started again.

## Studio from your computer

Studio in the machine listens on an address only the machine can reach, on a port that changes. To open it from your computer, create the machine with `--auto-ports` (or run `smolvm machine update --name example-machine --auto-ports` while it is stopped), then:

```sh
smolvm machine exec --name example-machine -- as-user looptender studio --read-only --no-open
```

Open the printed address in a browser on your computer within 30 seconds. `--auto-ports` publishes every port a program in the machine listens on to your computer's own loopback address, not only Studio's. In the test a second port of the machine was published as well.

## Upgrade and go back

Run `prepare.sh` again with the new executable, then restart the service:

```sh
examples/smolvm-inside/prepare.sh example-machine ~/Downloads/new/keepgoing
smolvm machine exec --name example-machine -- as-user systemctl --user restart 'org.keepgoing.loop.*'
```

A second run needs no network when the packages are already there. Until the restart the daemon stays on the old build, and `doctor` says so. To go back, do the same with the earlier executable. Read the [upgrade notes](operations.md#upgrading-and-rolling-back) first: saved state moves one way between some versions.

## What the agent can reach

A machine protects the rest of your computer. In this shape it does not protect Looptender from the agent:

- **Looptender's own files.** The agent runs as the same user as Looptender, so it can change the loop's configuration, limits and records, and run Looptender's commands. The ones that are a person's, such as `lanes enable` and `resume`, are refused from an agent's session only by a check of that session's environment, which the agent can change. Limits, pause and stop are not out of its reach, as they are when [Looptender stays on your computer](smolvm.md#run-without-permission-prompts).
- **What stays yours.** The allow list, the key or token, and `smolvm machine stop`, `pause` and `delete` are on your computer. The agent cannot change them.
- **The project, the allowed hosts and the key in use.** As in [the other setup](smolvm.md#run-without-permission-prompts).

If the limits must hold against the agent, keep Looptender on your computer.

## What was tested

One run on December 30, 2026: one Mac with Apple silicon, smolvm 1.46.4, one machine (`debian:12`, 2 CPUs, 2048 MB), the v0.6.0 `linux_arm64` archive and a build of `main` (`1bbbc535113b`). The agent was a stand-in for the `claude` command that waits five seconds and prints a finished turn. The check interval was 30 seconds.

| Tried | Result |
| --- | --- |
| The `create` command above, then `prepare.sh` with v0.6.0 | Ready in 19 seconds; `as-user looptender version` printed `v0.6.0`; the user's systemd session was running |
| `init` without questions, `doctor`, `enable`, `service install`, `service status` | Worked; `boot start: ok`, `service health: ok`, binding verified; device shown as the machine's name |
| The default connectivity check, in an earlier machine without the script | "network down; waiting for connectivity"; nothing sent |
| The check pointed at an allowed host | One turn started; the next idle wake was spaced |
| The check's host taken off the allow list while the machine ran, for four minutes, then put back (`main` build) | "network down; waiting for connectivity" at the next wake that was due, nothing sent; a turn started within 50 seconds of the host coming back |
| `machine stop` and `start` with the service installed, three times across two machines | Service back by itself; sends kept; nothing sent twice |
| Pause for 100 seconds, in the earlier machine | Clock right at once; next check one interval after the resume |
| `prepare.sh` again with the `main` build, with `deb.debian.org` off the allow list, then a service restart | Daemon moved to the `main` build; sends kept |
| The other direction, `main` to v0.6.0, in the earlier machine by hand | Daemon back on v0.6.0 and healthy |
| A later build of `main`, in another machine with the same allow list: `init --network-url` naming an allowed host, then `doctor`, `enable`, `service install` | The setting written, the configuration still readable by its owner only, `network.check` `ok`; the stand-in's first turn finished 6 seconds after the service was installed, with no edit of the configuration. `--no-network-check` wrote `check: "off"` and `doctor` reported the check off. With neither, and with an address off the allow list, `init` warned that the loop cannot wake its agent |
| Studio with `--read-only`, machine with `--auto-ports` | The printed address answered from the Mac |

### In the middle of a turn

A second run the same day, in a third machine prepared the same way, with a development build from after v0.6.0 (`7b9ce6f7a252`). The stand-in's turn took 90 seconds, the check interval was 20 seconds, and idle spacing was off so that turns followed each other.

| Tried | Result |
| --- | --- |
| Pause for 64 seconds, 52 seconds into a turn | The turn finished at the resume and the next one started; one send for each; nothing sent twice |
| `machine stop` 31 seconds into a turn, with the earlier `machine-init` | Stop took 10 seconds; no daemon stop on record. After the start, one re-prompt at once, with `--resume` and the same conversation |
| `looptender stop` 21 seconds into a turn | The turn's process was gone within 8 seconds; nothing sent in the next minute, nor after a machine stop and start |
| `machine stop` with the `machine-init` published here | Half a second; the journal shows systemd powering off, and Looptender recorded a daemon stop |
| `looptender resume`, then `machine stop` 25 seconds into the turn | After the start: "backing off after error", the second failed turn in a row; nothing sent at once |
| The same loop after the backoff | One re-prompt 10 minutes after the failure, in the same conversation; the turn finished and the next check sent an ordinary wake |

### Lanes

In the same third machine, with the same build. The stand-in played the coordinator and the lanes: as a lane it wrote one file and committed it in its worktree.

| Tried | Result |
| --- | --- |
| `lanes enable --max-active 2 --max-per-day 6 --yes` through `as-user` | Review printed; lanes enabled on the coordinator's provider |
| `lanes spawn` on the primary route | Lane running at once in a new worktree on a new branch, with its lane ID and handoff path; its commit was on the branch afterwards |
| A lane that wrote no handoff | `no_handoff`; counted as finished; record written |
| A lane that wrote a valid handoff, twice | `settled (complete)`; the coordinator's next wake had one line naming the lane and its outcome |
| `machine stop` 20 seconds into a lane's turn, then start | The lane was `error (unknown)` and announced; it was not started again; the coordinator carried on |

The scripts also have tests with a stand-in for smolvm, which run with the project's other tests. The test of `machine-init` runs on Linux only.

### Not tested

- A real agent, a key or a subscription, and `--credential` with a turn Looptender starts in the machine.
- Codex lanes, lane Git, a lane the coordinator requests through its request folder, lane records with a signature, and the caps being reached.
- Reports, schedules and Cortex in the machine, and a network outage long enough for a `network_wait` report.
- A real agent's turn across a pause, a machine stop or `looptender stop`, and a machine that is killed and not stopped.
- A user other than `looptender`, an Ubuntu image, an Intel computer, and Linux and Windows computers as the host.
- A long run, a computer that sleeps, a branch, a checkpoint or a packed machine.
- The interactive `init`, and the page Studio shows once the address is open.
