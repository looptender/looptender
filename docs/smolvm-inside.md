# Run Looptender inside a smolvm machine

Put Looptender and the agent in one [smolvm](https://github.com/smol-machines/smolvm) virtual machine, so the whole setup runs there and nothing of it runs on your computer. Looptender runs as a [systemd user service](services.md#linux-systemd-user-services) in the machine and comes back by itself when the machine starts.

This is the other shape from [Run an agent inside a smolvm machine](smolvm.md), where Looptender stays on your computer and only the agent is in the machine. Choose between them by [what the agent can reach](#what-the-agent-can-reach): here the agent and Looptender share a machine, so Looptender's limits are not out of the agent's reach.

**What has been tried.** One run in one machine on one Mac on December 30, 2026, with smolvm 1.46.4, the v0.6.0 Linux archive and a build of `main`, and a stand-in for Claude Code. No real agent, key or sign-in was used. [What was tested](#what-was-tested) lists it. Since then a separate run with a real Claude Code [was reported](#a-real-claude-code-reported-separately).

## Set it up

Four commands, and your own agent and project between the third and the fourth. In the test they took 46 seconds from no machine to a running service the first time, when smolvm downloads the image, and 25 seconds after that. The stand-in agent's first turn had finished 6 seconds later. See [the timing](#setting-up-timed).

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

It took 19 to 37 seconds in the tests, nearly all of it Debian's package download. In the machine it:

- installs systemd, D-Bus, `procps`, `ca-certificates` and Git with `apt-get`, when they are missing;
- adds a user named `looptender` that is not root (give another name as a third argument);
- sets the machine's host name to the machine's name, which is the [device](glossary.md) name Looptender shows;
- copies the executable to `/usr/local/bin/looptender`, checks the copy against the original by SHA-256, and runs its `version`;
- installs `as-user`, which runs a command as that user with the user's systemd session;
- installs `machine-init`, which starts systemd and shuts it down when the machine stops;
- installs `set-up-loop`, which step 4 runs;
- starts systemd and turns on [lingering](services.md#boot-time-start-detection-and-system-unit-template) for the user, so the user's services start with the machine.

It refuses a machine that is not running and a user named `root`. It needs a Debian or Ubuntu image.

**What it does not do.** It creates no loop, installs no service, starts no agent and puts no key or sign-in in the machine. It does not create, start, stop or delete the machine. Looptender itself does none of this either: the script is an example you run.

### 3. Put the agent and your project in

Install your agent in the machine the way its own documentation says, and copy or clone your project into the user's home folder. Run every command in the machine through `as-user`:

```sh
smolvm machine exec --name example-machine -- as-user git clone https://example.com/example/project.git
```

<a id="git-and-a-power-cut"></a>**Make Git write its work to disk.** Run this once, before the agent commits anything:

```sh
smolvm machine exec --name example-machine -- git config --system core.fsync all
```

By default [Git does not wait](https://git-scm.com/docs/git-config#Documentation/git-config.txt-corefsync) for new commits to reach the disk, on any computer, so a power cut or a killed machine can lose the last seconds of work and leave the repository unreadable. An agent commits often and nobody is watching. In a reported test that cut the power seconds after a commit, 5 of 5 repositories could not be read with the defaults, and 5 of 5 were intact with this setting. Commits take a little longer. It needs Git 2.36 or later; Debian 12 has 2.39.

#### Give the agent its key

[Keys](smolvm.md#keys) and [Use a Claude subscription](smolvm.md#use-a-claude-subscription) say how smolvm keeps the real value on your computer: name it with `--credential` in step 1, allow `api.anthropic.com`, and give the value on every `start` and `resume`. The machine gets a placeholder and a certificate to trust, as environment variables. `as-user` and the service start with a clean environment, so the agent does not see them, and Claude Code fails with `SELF_SIGNED_CERT_IN_CHAIN`. Put them in a small `claude` command in front of the real one, once, after you install Claude Code and before step 4:

```sh
smolvm machine exec --name example-machine -- sh -c '
  key=ANTHROPIC_API_KEY
  claude=/home/looptender/.local/bin/claude
  eval "value=\${$key:-}"
  case $value in
    SMOL_PLACEHOLDER_*) ;;
    *) echo "no placeholder in $key; nothing written" >&2; exit 1 ;;
  esac
  [ -x "$claude" ] && [ ! -e /usr/local/bin/claude ] || {
    echo "check where claude is; nothing written" >&2; exit 1; }
  cat > /usr/local/bin/claude <<EOF
#!/bin/sh
export $key=$value
export SSL_CERT_FILE=/run/smolvm/ca-bundle.pem
export NODE_EXTRA_CA_CERTS=/run/smolvm/ca-bundle.pem
exec $claude "\$@"
EOF
  chmod 755 /usr/local/bin/claude'
```

- **Leave out `as-user` here.** Only a plain `machine exec` has smolvm's variables.
- **`claude=`** is where the real program is. `/home/looptender/.local/bin/claude` is where Claude Code's own installer puts it for that user. If yours is already at `/usr/local/bin/claude`, the command writes nothing: install it somewhere else first.
- **For a subscription token,** use `key=CLAUDE_CODE_OAUTH_TOKEN`.
- **The real key is never written in the machine.** The command writes only a value that starts with `SMOL_PLACEHOLDER_`, and refuses anything else. smolvm keeps the same placeholder for the machine's lifetime, so the file still works after a stop and start. If you change the machine's credentials, delete the file and run the command again.

Looptender's own check of that host needs smolvm's certificate too: [add it](#the-check-and-a-credential) before step 4.

Check the command before you go on. This makes one small paid request:

```sh
smolvm machine exec --name example-machine -- as-user claude -p "Say ready."
```

### 4. Set up the loop

```sh
smolvm machine exec --name example-machine -- as-user set-up-loop \
  example-machine-loop https://api.anthropic.com/ \
  --agent claude --project /home/looptender/project --task "Continue the example task."
```

`set-up-loop` takes the loop's name, the [connectivity check](#the-connectivity-check), and then whatever you would give `looptender init`. The check is an `https://` address the machine may reach, `off`, or `default` to leave it as `init` wrote it. The project must be a Git repository with at least one commit. In the machine, as the user, the script:

- runs `looptender init --non-interactive` with the name and your arguments;
- writes the check into the new configuration, under `loop:`;
- runs `doctor`, then `enable`, then `service install`, then `service status`, and prints what each prints.

It stops at the first of these that fails and says what is left to run. It refuses a loop name that already has a configuration, and it changes no configuration but the one `init` just wrote. **It starts the loop:** once the service is installed, Looptender wakes the agent at its next check, so have the agent and the task ready first. `service status` should show `boot start: ok` and `service health: ok`.

To do the same by hand, or to answer `init`'s questions yourself:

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

`init` prints the path of the configuration and the next commands. `--network-url` sets the [connectivity check](#the-connectivity-check) in a build after v0.6.0; with v0.6.0, leave it out and set the check by hand. Then start the service:

```sh
smolvm machine exec --name example-machine -- as-user sh -c '
  config=~/.config/looptender/loops/example-machine-loop/looptender.yaml
  looptender doctor -c "$config"
  looptender enable -c "$config"
  looptender service install -c "$config"
  looptender service status -c "$config"'
```

To give the machine a graphical desktop that an agent can use and you can watch and record, see [A desktop in a smolvm machine](smolvm-desktop.md).

## The connectivity check

**Without a check the machine can reach, the loop sends nothing.** `set-up-loop` asks for it for that reason. Before a wake, Looptender checks that the network is up by asking `https://api.github.com/zen`. A machine with an allow list cannot reach it, so the loop waits at "network down; waiting for connectivity". `doctor` names this as a `network.check` warning.

Point the check at a host the machine may reach, for example your provider's. `set-up-loop` writes the setting below for you. By hand, in a build after v0.6.0, `init --network-url https://api.anthropic.com/` writes it, and `init --no-network-check` turns the check off. With v0.6.0, or for a loop that exists, add this under `loop:` in the configuration, in the machine:

```yaml
    network:
        url: https://api.anthropic.com/
```

Any answer but a redirect counts as up. If that host stops answering, the loop waits and sends nothing until it answers again, as in any [network outage](operations.md#network-outages). Or add `api.github.com` to the allow list, or turn the check off with `check: "off"`. See [network](configuration.md#network). Set it before you install the service, or restart the service afterwards.

<a id="the-check-and-a-credential"></a>**A check on the host your key belongs to.** With `--credential`, smolvm answers for that host with a certificate of its own. Looptender's check trusts only the machine's system store, so it says "network down; waiting for connectivity" although the network is up, until smolvm's certificate is in that store and the loop's service has been restarted. Add it once, before step 4:

```sh
smolvm machine exec --name example-machine -- sh -c '
  cp /run/smol/credentials/ca.pem /usr/local/share/ca-certificates/smolvm.crt &&
  update-ca-certificates'
```

If the service is already running, restart it:

```sh
smolvm machine exec --name example-machine -- as-user systemctl --user restart 'org.keepgoing.loop.*'
```

Leave out `as-user` in the first command, as for the [key](#give-the-agent-its-key). That the check needs both steps was reported from a run; these two commands were not run here. Or point the check at another host the machine may reach, which smolvm leaves alone.

**A cut network, with the loop running.** When the check's host stops being reachable, the loop reads "network down; waiting for connectivity" at its next check and sends nothing. A turn that was running and needed the network fails, and its re-prompt waits with everything else. The loop keeps waiting across a machine stop and start, and smolvm keeps the allow list as you left it. When the host is back, the next check sends: 10 seconds later in the test. Looptender v0.6.0 and earlier can miss the cut while they check more often than every 90 seconds, because the check reused a connection it had open: in the test such a loop sent 11 more wakes in three minutes. That is fixed after v0.6.0, not in a release yet; with v0.6.0, use a check `command` that connects afresh, such as `curl`.

## Limit the memory the agent can use

**Do this before a real agent builds anything.** Without a limit, an agent's builds can lock up the whole machine. In a reported run, two agents compiling in a 2 GB machine did so for about 7 minutes: Linux killed nothing, and only a power cut brought the machine back. Git and Looptender's records were intact. Three plain Go builds did the same with no agent. The machine has no swap, so nothing gives when memory runs out.

With a limit on the group the builds run in, Linux ends the largest program in that group and the rest of the machine keeps answering. Looptender's unit [sets `OOMPolicy=continue`](services.md#memory-kills), so the supervisor stays up when that happens.

**Choose the number.** Take the machine's memory and leave about 500 MB for Linux, systemd and your commands: `1500M` for a 2 GB machine, `3500M` for 4 GB. The loops in the group share it. A limit keeps the machine alive; it does not make a big build fit. One package of a large Go project, Looptender's own, needs more than 1.5 GB to compile, so give such work a larger machine.

Where the limit goes depends on the kind of service. Either way, stop and start the machine afterwards, so that everything runs inside it.

**A service from `looptender service install`,** which is what this guide sets up, is a user service. systemd puts those in a group named `app.slice`, so limit that group:

```sh
smolvm machine exec --name example-machine -- as-user sh -c '
  mkdir -p ~/.config/systemd/user/app.slice.d
  printf "[Slice]\nMemoryMax=1500M\n" > ~/.config/systemd/user/app.slice.d/memory.conf'
```

After the start, this should print `MemoryMax=1572864000`:

```sh
smolvm machine exec --name example-machine -- as-user systemctl --user show app.slice -p MemoryMax
```

**Do not add a drop-in to the loop's own user service,** such as one with `Slice=`. Looptender refuses a service of its own that has a drop-in: `service status` cannot confirm it, and `service install` and `service remove` stop.

**A system service,** from [`service print-system-unit`](services.md#boot-time-start-detection-and-system-unit-template) or written by you, can have one. As root, make a group with the limit in `/etc/systemd/system/agents.slice`:

```ini
[Slice]
MemoryMax=1500M
```

Then put each loop's service in it, here for a unit named `example-loop.service`, in `/etc/systemd/system/example-loop.service.d/memory.conf`:

```ini
[Service]
Slice=agents.slice
```

[What was reported](#a-real-claude-code-reported-separately) used a group named `agents.slice`. The `app.slice` form was not run.

## Stop, start and pause

- **Stop and start.** `machine stop` shuts systemd down in the machine, so Looptender's service is stopped and not killed, and the stop took half a second in the test. The service comes back with the machine, with no login, and the loop's state is kept. In the test it was answering 15 seconds after `machine start`, and nothing was sent twice. A machine prepared before this was added still takes about 10 seconds to stop and kills the daemon: run `prepare.sh` again, then stop and start it once.
- **Pause and resume.** The machine's clock was right at once after a 100 second pause. The next check ran one check interval after the resume, not at once.
- **A machine that is killed.** When the machine's process was killed and not stopped, smolvm showed it as stopped and `machine start` brought the service back as after a stop. Looptender's own records were whole, and its count of sends was kept. What a program in the machine wrote in the last seconds before the kill was lost: the stand-in's log had lost the lines written around the kill.
- **Nothing starts the machine again** after your computer restarts. Start it yourself.

The loop's state is in the user's home folder in the machine, on the machine's own disk. Deleting the machine deletes it.

### Before you copy a machine or save a checkpoint

**Pause the loop first.** A branch or a copy has the same loop, which carries on with the same work and spends twice. A machine made from an old checkpoint repeats work that was finished after it was saved. Looptender does not notice either.

```sh
smolvm machine exec --name example-machine -- as-user looptender pause \
  -c /home/looptender/.config/looptender/loops/example-machine-loop/looptender.yaml
```

A pause does not end a turn that is running, so wait for it to finish. Then branch the machine or save the checkpoint: the copy starts with its loop paused as well. Run `looptender resume` in the one machine that should carry on. Before you resume a loop from an old checkpoint, look at what has been done since.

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

## Sessionpipe in the machine

A loop in the machine can [observe a session through sessionpipe](sessionpipe.md#observed-sessions-in) as it does on a computer. sessionpipe needs Node 20 or later, which Debian 12 does not package: install Node your own way, and add its download host and `registry.npmjs.org` to the machine's allow list while you install. Then, as the user:

```sh
smolvm machine exec --name example-machine -- as-user sh -c '
  mkdir -p ~/sessionpipe-program && cd ~/sessionpipe-program
  npm install --ignore-scripts --no-audit --no-fund sessionpipe@0.22.1
  node_modules/.bin/sessionpipe install --claude-code --no-status-line'
```

`--ignore-scripts` keeps npm from running any package's install script. The test installed the same version from this repository's lockfile with `npm ci --ignore-scripts`; the `npm install` line above was not run. Put `sessionpipe` on the user's `PATH` (a link in `/usr/local/bin`, as root), then follow [Try it in five minutes](sessionpipe.md#try-it-in-five-minutes) through `as-user`: `looptender init --agent sessionpipe --session …`, the `sessionpipe sink add` line it prints, `doctor`, and `service install` in place of `start --foreground`. The loop checks every five minutes unless `init` is given `--interval`, which v0.6.0 ignores for such a loop; `looptender tick` runs a check at once. Nothing here was run with a real agent: see [what was tested](#sessionpipe).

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

A second run needs no network when the packages are already there. Until the restart the daemon stays on the old build, and `doctor` says so. A service that v0.6.0 installed also needs [one command](services.md#memory-kills) so that a memory kill of an agent's program does not stop the supervisor. To go back, do the same with the earlier executable. Read the [upgrade notes](operations.md#upgrading-and-rolling-back) first: saved state moves one way between some versions.

## Reports, schedules and Cortex

These work in the machine as on any Linux computer. What differs is what the machine can reach and what starts after a restart.

### Reports

A report goes to an address, so that address has to be reachable from the machine:

- **A receiver outside the machine** needs its host on the allow list: `smolvm machine update --name example-loop --allow-host hooks.example.com`. Without it `looptender report test` prints `report: request failed` and exits 1, and `doctor` shows a `notifications` warning once a report has failed. The loop itself carries on: a report that cannot be delivered never stops a wake.
- **A receiver inside the machine** on `localhost` needs nothing, and plain `http` is allowed there.

Keep the address and the secret in a private file in the machine and name it in the configuration, as in [webhook reports](operations.md#webhook-reports). The service reads the file at each report; it does not get your shell's variables.

```yaml
    report:
        secret_file: /home/looptender/.config/looptender/example-report.env
```

**A report that the network is down** (`network_wait`) is sent once the connectivity check has failed for `network.verify_after`, one hour unless you set it, and only if its receiver can still be reached. A receiver outside the machine is usually cut off by the same outage; the report is then tried again at each later look, so it arrives late, or not at all when the network returns first.

### Schedules

[Owned schedules](schedules.md) need the [standard route list](routes.md) and an executor that keeps running. Looptender installs no service for the executor yet, so after a machine restart no schedule fires until you start one. A user unit does it. In the machine, as the user:

```sh
mkdir -p ~/.config/systemd/user
cat > ~/.config/systemd/user/looptender-schedules.service <<'UNIT'
[Unit]
Description=Looptender schedule executor

[Service]
ExecStart=/usr/local/bin/looptender schedule daemon
Restart=on-failure
RestartSec=30

[Install]
WantedBy=default.target
UNIT
systemctl --user daemon-reload
systemctl --user enable --now looptender-schedules.service
```

This unit is yours: Looptender does not write, check or remove it, and `doctor` does not look at it. `looptender schedule list` says whether an executor has run recently.

A route for a schedule is a headless one, so `routes add` needs `--enter headless`, and it asks before it writes:

```sh
looptender routes add --id example-claude --provider claude-code --model example-model --group example-group --enter headless
```

A slot that passes while the machine is stopped is treated as on a computer that slept: with `--missed coalesce`, the default, the executor runs once for the slots it missed when it is back. Runs start at least 15 minutes apart, so a slot that falls due sooner than that after a `run-now` is recorded `skipped (spacing)`.

### Cortex

`looptender cortex init --project DIR` keeps the project's memory in the machine, under the user's `~/.config/looptender/projects`. It lasts across `machine stop` and `start` and is lost with `machine delete`, like the rest of Looptender's files there. `looptender cortex link` skips an agent whose own folder (for Claude Code, `~/.claude`) does not exist yet; run it again after the agent's first sign-in or run.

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

### Sessionpipe

One run on December 30, 2026, in one machine (`debian:12`, 2 CPUs, 2048 MB, Linux arm64) with smolvm 1.46.4, Node 22.12.0 from nodejs.org with its checksum checked, sessionpipe 0.22.1 installed from this repository's [lockfile](../internal/testsessionpipe/program/package-lock.json) with `npm ci --ignore-scripts`, and a development build of Looptender. No agent ran: a script read the hook commands sessionpipe had written to the user's Claude Code settings and ran each with a fictional payload for one fictional session, as Claude Code would.

| Tried | Result |
| --- | --- |
| The [real-program tests](testing.md#sessionpipe-the-real-program-in-a-scratch-home), built for Linux arm64 and run in the machine against that program | `TestRealProgramTierZeroFileReadsAsEachState`, `TestRealProgramRefusesAWakeWithNoService` and `TestDoctorReadsTheRealSessionpipeProgram` passed. The fourth test reads this repository's lockfile, which is not in the machine |
| `sessionpipe install --claude-code` as the machine's user | Hooks written to the user's settings; `doctor` reported the hooks as current |
| `init --agent sessionpipe`, the printed `sink add` line, `doctor` | Command, version 0.22.1, hooks, sink and pool `ok`; the events file a warning until the first event |
| `doctor` after the first event | sessionpipe had created the events file readable by other users, inside the setup folder only the user can open. `doctor` warned about the file and named it as the step needing attention. Fixed: it now reports `ok` when the file's folder is open to its owner only, and it did in the machine with the new build |
| `enable`, `service install`, then one hook event and one check at a time | Between turns, working, waiting on a person, between turns, working, "its last turn ended in error", then the ended session held the loop for a person as gone. Nothing was sent |
| `resume` after a new session start | Between turns again |
| The state folder searched for the fictional prompt, model and folder words | None kept |
| `machine stop` and `start`, then a prompt event and a check | Service back by itself; the loop read "working" |

Two other things the run showed are fixed since: `init --agent sessionpipe` accepted `--interval 15s` and wrote no interval, without saying so; and `doctor` warned about the connectivity check and about having a single route, though this loop sends nothing. With the fix, in another machine on the same day, `--interval 15s` was written and kept by the service, and `doctor` gave neither warning.

### Reports, schedules and Cortex

A fourth run the same day, in one machine prepared the same way, with a build of `main` (`65a8292ff`). Nothing left the machine but the connectivity check and Debian packages: the report receiver was a small listener on `localhost` in the machine, and the scheduled sessions ran the stand-in. The cut that was noticed used a build in which each connectivity check opens its own connection, as `main` has done since; with the build of `65a8292ff` the same cut was not noticed and wakes carried on.

| Tried | Result |
| --- | --- |
| `report test` to the receiver in the machine, signed, with the address in a `secret_file` | Accepted; the body and the three signature headers arrived |
| The loop as a service with `events: [all]` | A `wake` report for each wake |
| The check's host cut for four and a half minutes with `verify_after: 1m`, the stand-in's turn failing without the network | A `network_wait` report one minute after the check first failed, received in the machine, and one wake, whose turn failed; a second report two minutes later; "network down; waiting for connectivity"; a re-prompt within 10 seconds of the host coming back, then wakes |
| The report address changed to a host off the allow list, with the service running | `report test`: `report: request failed`, exit 1. The next wake was still sent; `doctor` warned under `notifications` |
| `routes add` for a headless route, `schedule add --every 15m`, `show`, `enable` at the revision | Saved disabled, then enabled; `enable` said no executor had run |
| The executor as the user unit above, then `schedule run-now` | One stand-in session with the route's model and the prompt file's text; `succeeded exit 0` |
| The slot 14 minutes after that run | `skipped (spacing)` |
| `machine stop` before the next slot and `start` two and a half minutes after it | The executor's unit and the loop's service back by themselves; the missed slot ran once, one second after the start; `succeeded exit 0` |
| `cortex init`, `link`, `note append`, `index line add`, `check` and `pack preview`, on fictional notes | Worked; `link` skipped until `~/.claude` existed; the memory, its link and its journal were there after the stop and start |

### An Ubuntu image and another user

A fifth machine the same day: `ubuntu:24.04` (Ubuntu 24.04.5, arm64), with `ports.ubuntu.com` on the allow list for its packages and as the connectivity check's host, and `prepare.sh` given the user name `example-user`. The image already has a user `ubuntu`, so `example-user` got the next user number. `prepare.sh`, `init`, `doctor`, `enable` and `service install` worked as on Debian, the stand-in's first turn ran, and after `machine stop` and `start` the service was back by itself with nothing sent twice.

### A network cut, a restart and a kill with the loop running

One run on December 30, 2026, in one machine (`debian:12`, 2 CPUs, 2048 MB) with smolvm 1.46.4, set up with `set-up-loop`, check interval 30 seconds, idle spacing off, the check pointed at `deb.debian.org`. Two builds of `main` after v0.6.0: one before the connectivity check opened a connection of its own each time, one with that change. Two stand-ins for `claude`: one that only waits, and one that also asks `deb.debian.org` at the end of its turn and fails when it cannot. The cut was `smolvm machine update --remove-allow-host deb.debian.org` on the running machine, and the restore `--allow-host`.

| Tried | Result |
| --- | --- |
| Earlier build, wakes flowing every 15 seconds or so, the host cut for three minutes | 11 more wakes sent; status stayed "enabled; idle". `doctor` and `curl`, each a new process, failed at once |
| Earlier build, the host cut during a turn that needs the network | The turn failed; a re-prompt was sent 14 seconds into the cut and failed too; the loop then waited `errors.backoff`, and one re-prompt after it finished the turn |
| Later build, wakes flowing, the host cut for three minutes | "network down; waiting for connectivity" 10 seconds after the cut; nothing sent; two turns had finished 30 seconds after the restore |
| Later build, the host cut during a turn that needs the network | The turn failed when it asked the host; "network down" at that check, and no re-prompt while the cut lasted, three and a half minutes |
| `machine stop` and `start` while still cut | A daemon stop and start recorded; the allow list unchanged; "network down", nothing sent for 80 seconds |
| The host restored | The re-prompt went 10 seconds later, in the same conversation; the turn finished, and the next wake followed |
| The machine's process killed with `kill -9`, 20 seconds into a turn, then `machine start` | smolvm showed the machine stopped; service active and `boot start: ok`; one re-prompt, whose turn had finished 41 seconds after the start, and the next wake followed; the count of sends kept; `git fsck` of the project clean; the stand-in's log had lost the lines written around the kill |

### Setting up, timed

Three more runs on December 30, 2026, each from no machine, on the same Mac with smolvm 1.46.4 and the v0.6.0 `linux_arm64` archive. Each time is how long one command ran. Typing, downloading the archive and installing a real agent are not in them: the stand-in agent and an empty Git project went in with two commands that took a tenth of a second.

| Command | By hand, as this guide had it | With `set-up-loop`, image not downloaded yet | With `set-up-loop`, image downloaded |
| --- | --- | --- | --- |
| `machine create` | 0.2 s | 0.1 s | 0.0 s |
| `machine start` | 2.6 s | 21.8 s | 1.5 s |
| `prepare.sh` | 37.2 s | 22.9 s | 22.7 s |
| `init` | 0.1 s | | |
| The connectivity check, edited into the configuration | 0.0 s | | |
| `doctor`, `enable`, `service install`, `service status` | 0.5 s | | |
| `set-up-loop` | | 0.8 s | 0.5 s |
| **Commands typed**, without the agent and the project | **6** | **4** | **4** |
| **No machine to a running service** | 40.7 s | 45.7 s | 24.8 s |
| **The stand-in's first turn finished** | 46.8 s | 51.8 s | 30.9 s |

The image was already downloaded in the first run. The first turn started within a second of the service being installed, and the stand-in takes five seconds to finish one. `prepare.sh` varied from 19 to 37 seconds across all the runs, with the package download.

`set-up-loop` was also tried against what it should refuse, in the machine: a loop name that has a configuration, a run as root, an `http://` address, and an `init` that fails (a project that is not there, and a second loop for a project that has one). Each stopped with the reason and enabled nothing. With `off`, the configuration had `check: "off"` and `doctor` reported the check as off.

### A real Claude Code, reported separately

From a separate run, reported and not repeated here: Claude Code 2.1.358, supervised by Looptender in a machine of this kind, with the key given by `--credential`.

| Tried | Result |
| --- | --- |
| The steps as they were, without the `claude` command above | Claude Code failed with `SELF_SIGNED_CERT_IN_CHAIN` |
| A `claude` command that sets the placeholder and the two certificate variables | Turns ran. The command on this page does the same; its text was run only outside a machine, with stand-in values |
| Power cut seconds after a commit, five repositories each | 5 of 5 unreadable with Git's defaults; 5 of 5 intact with `core.fsync all` |
| One of the service's programs killed for memory, four tries each, in test units | With `OOMPolicy=stop` the service went down 4 of 4 times; with `continue`, none. The loop's unit [now says `continue`](services.md#memory-kills) |
| Two agents compiling in a 2 GB machine, no memory limit | The whole machine locked up for about 7 minutes; Linux killed nothing; back only after a power cut, with Git and Looptender's records intact. Three plain Go builds did the same |
| The three Go builds in a group limited to 1400 MB | The machine answered 154 of 154 checks in 154 seconds; every loop's service stayed active |
| Three loops with a real agent sharing a group with `MemoryMax=1500M`, in a 2 GB machine | In the first 8 minutes Linux killed three Go compiler processes of about 1.3 GB each in the group; all three services stayed active, with `NRestarts=0`. |
| The same kind of kill on a real loop's service with systemd's default setting | The service went down in 2 of 4 kills and then in 2 of 2 with a stand-in agent, and once with the real agent. It came back after 30 seconds |
| Three loops for 115 minutes in a 2 GB machine, with the memory limit and `OOMPolicy=continue` | Five memory kills, no service restart, and the machine answered 230 of 230 checks |
| Every turn refused at a spending limit | Each loop sent three re-prompts and then waited for a person |
| The connectivity check on the credential's host | "network down" until smolvm's certificate was in the system store and the service had been restarted |
| A copy of a machine, and an old checkpoint, with the loop not paused | The copy did the same work and spent twice; the checkpoint repeated finished work |
| The cost in `looptender status` | Several times the session's own total. [Fixed after v0.6.0](operations.md#ledger-turn-cost) |

### Not tested

- A subscription token, and the `claude` command on this page exactly as written, in a machine.
- Codex lanes, lane Git, a lane the coordinator requests through its request folder, lane records with a signature, and the caps being reached.
- Reports to a receiver outside the machine, the notification presets (Telegram, ntfy, Slack and the others), and a `network_wait` report at the default `verify_after` of one hour.
- A Codex schedule, a command schedule, a schedule added from Studio, and a real agent in a scheduled session.
- A loop bound to its Cortex memory, `cortex pack apply`, import, recall and the turn audit in the machine.
- A real agent's turn across a pause, a machine stop, a kill, a network cut or `looptender stop`.
- A cut that takes away every host, a cut longer than five minutes, and your computer's own network going away.
- Two users in one machine, an Ubuntu release other than 24.04, an Intel computer, and Linux and Windows computers as the host.
- A long run, a computer that sleeps or a packed machine.
- The memory limit on `app.slice`, the commands that add smolvm's certificate, and a loop paused before a branch or checkpoint.
- The interactive `init`, and the page Studio shows once the address is open.
- With sessionpipe: a real agent's session, a harness other than Claude Code, a delivered wake, sessionpipe's background service, and the hooks run by Claude Code itself.
- `set-up-loop` with `default`, with an agent other than `claude`, and with a build newer than v0.6.0.
